package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

type providerField struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Default string `json:"default"`
	Secret  bool   `json:"secret"`
}

type providerDefinition struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	URL    string          `json:"url"`
	Fields []providerField `json:"fields"`
}

var providerDefinitions = []providerDefinition{
	{"ark", "火山方舟 · 角色与文案", "https://console.volcengine.com/ark", []providerField{
		{"ARK_API_KEY", "API Key", "", true}, {"ARK_KEY_LABEL", "密钥备注名称（可选）", "", false},
		{"ARK_BASE_URL", "API 地址", "https://ark.cn-beijing.volces.com/api/v3", false},
		{"ARK_MODEL", "模型 / 推理接入点 ID", "", false}, {"ARK_VISION", "支持图片理解（true / false）", "false", false},
	}},
	{"packy", "Packy · 备用图片接口", "https://slb-v1.api.fan", []providerField{
		{"PACKY_API_KEY", "API Key", "", true},
		{"PACKY_BASE_URL", "API 地址（与绘画技能一致）", "https://slb-v1.api.fan", false},
		{"PACKY_IMAGE_MODEL", "图像模型", "gpt-image-2.6-flare", false},
	}},
	{"aliyun", "阿里百炼 · 角色图片与 CosyVoice 语音", "https://bailian.console.aliyun.com/", []providerField{
		{"DASHSCOPE_API_KEY", "API Key", "", true}, {"DASHSCOPE_WORKSPACE_ID", "业务空间 ID（可选）", "", false},
		{"DASHSCOPE_REGION", "地域", "cn-beijing", false}, {"DASHSCOPE_BASE_URL", "API 地址（可选，留空自动选择）", "", false},
		{"COSYVOICE_MODEL", "CosyVoice 模型", "cosyvoice-v3.5-plus", false},
		{"ALI_TTS_MODEL", "备选通用语音模型（仅记录，克隆配音仍使用 CosyVoice）", "", false},
	}},
	{"minimax", "MiniMax · H3 视频", "https://platform.minimaxi.com/", []providerField{
		{"MINIMAX_API_KEY", "API Key", "", true}, {"MINIMAX_BASE_URL", "API 地址", "https://api.minimax.cn", false},
		{"MINIMAX_VIDEO_MODEL", "视频模型", "MiniMax-H3-Lite", false},
	}},
}

type providerDocument struct {
	Rev    uint64            `json:"rev"`
	Values map[string]string `json:"values"`
}

type providerUpdate struct {
	Rev      uint64            `json:"rev"`
	Values   map[string]string `json:"values"`
	ClearKey bool              `json:"clearKey"`
}

var errProviderConflict = errors.New("参数已被其他管理员修改，请重新读取")

func providerDefinitionFor(id string) (providerDefinition, bool) {
	for _, definition := range providerDefinitions {
		if definition.ID == id {
			return definition, true
		}
	}
	return providerDefinition{}, false
}

func (s *Store) providerDBPath() string { return filepath.Join(s.dir, "settings", "providers.db") }

func (s *Store) providerCipher(create bool) (cipher.AEAD, error) {
	path := os.Getenv("PROVIDER_MASTER_KEY_FILE")
	if path == "" {
		path = filepath.Join(s.dir, "secrets", "provider.key")
	}
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && create {
		if _, dbErr := os.Stat(s.providerDBPath()); !errors.Is(dbErr, os.ErrNotExist) {
			return nil, errors.New("参数数据库已存在但主密钥缺失，请恢复原主密钥")
		}
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		var file *os.File
		file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			_, err = file.Write(key)
			if err == nil {
				err = file.Sync()
			}
			closeErr := file.Close()
			if err == nil {
				err = closeErr
			}
		} else if errors.Is(err, os.ErrExist) {
			key, err = os.ReadFile(path)
		}
	}
	if err != nil || len(key) != 32 {
		return nil, errors.New("无法读取参数加密主密钥（需要原始 32 字节文件）")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func decodeProviderDocument(tx *bolt.Tx, aead cipher.AEAD) (providerDocument, error) {
	document := providerDocument{Values: map[string]string{}}
	bucket := tx.Bucket([]byte("providers-v1"))
	if bucket == nil {
		return document, nil
	}
	sealed := bucket.Get([]byte("settings"))
	if len(sealed) < aead.NonceSize()+aead.Overhead() {
		return document, errors.New("参数数据库内容无效")
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte("dutyon/providers/v1"))
	if err != nil {
		return document, errors.New("参数解密失败，请检查主密钥与数据库是否配套")
	}
	if err = json.Unmarshal(plain, &document); err != nil || document.Values == nil {
		return document, errors.New("参数数据库内容无效")
	}
	return document, nil
}

func (s *Store) loadProviderDocument() (providerDocument, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if _, err := os.Stat(s.providerDBPath()); errors.Is(err, os.ErrNotExist) {
		return providerDocument{Values: map[string]string{}}, nil
	} else if err != nil {
		return providerDocument{}, err
	}
	aead, err := s.providerCipher(false)
	if err != nil {
		return providerDocument{}, err
	}
	db, err := bolt.Open(s.providerDBPath(), 0600, &bolt.Options{ReadOnly: true, Timeout: time.Second})
	if err != nil {
		return providerDocument{}, err
	}
	defer db.Close()
	var document providerDocument
	err = db.View(func(tx *bolt.Tx) error {
		var decodeErr error
		document, decodeErr = decodeProviderDocument(tx, aead)
		return decodeErr
	})
	return document, err
}

func providerValues(document providerDocument) map[string]string {
	values := map[string]string{}
	for _, definition := range providerDefinitions {
		for _, field := range definition.Fields {
			value := field.Default
			if env, exists := os.LookupEnv(field.Key); exists {
				value = env
			}
			if stored, exists := document.Values[field.Key]; exists {
				value = stored
			}
			values[field.Key] = value
		}
	}
	return values
}

func validateProviderValues(values map[string]string) error {
	for key, value := range values {
		if len(value) > 4096 || strings.ContainsAny(value, "\r\n\x00") {
			return errors.New("参数过长或包含非法字符")
		}
		if strings.HasSuffix(key, "BASE_URL") && value != "" {
			parsed, err := url.Parse(value)
			if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Port() != "" {
				return errors.New("API 地址必须是受支持平台的 HTTPS 地址，不含端口、凭据和查询参数")
			}
			suffixes := map[string][]string{"ARK_BASE_URL": {"volces.com"}, "PACKY_BASE_URL": {"api.fan"}, "DASHSCOPE_BASE_URL": {"aliyuncs.com"}, "MINIMAX_BASE_URL": {"minimax.cn", "minimaxi.com"}}[key]
			allowed := false
			for _, suffix := range suffixes {
				if parsed.Hostname() == suffix || strings.HasSuffix(parsed.Hostname(), "."+suffix) {
					allowed = true
				}
			}
			if !allowed {
				return errors.New("API 地址域名不属于对应供应商")
			}
		}
	}
	if value := values["ARK_VISION"]; value != "true" && value != "false" {
		return errors.New("图片理解选项必须为 true 或 false")
	}
	if model := values["PACKY_IMAGE_MODEL"]; model != "gpt-image-2.6-flare" && model != "gpt-image-2.6-sunburst" {
		return errors.New("图像模型必须为 gpt-image-2.6-flare 或 gpt-image-2.6-sunburst")
	}
	if model := values["MINIMAX_VIDEO_MODEL"]; model != "MiniMax-H3" && model != "MiniMax-H3-Lite" && model != "MiniMax-H3-Highspeed" && model != "MiniMax-H3-Max" {
		return errors.New("视频模型必须为受支持的 MiniMax H3 模型")
	}
	return nil
}

func (s *Store) saveProvider(id string, input providerUpdate) error {
	definition, ok := providerDefinitionFor(id)
	if !ok {
		return errors.New("供应商不存在")
	}
	fields := map[string]providerField{}
	for _, field := range definition.Fields {
		fields[field.Key] = field
	}
	for key := range input.Values {
		if _, ok := fields[key]; !ok {
			return errors.New("存在不属于此供应商的字段")
		}
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	aead, err := s.providerCipher(true)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(s.providerDBPath()), 0700); err != nil {
		return err
	}
	db, err := bolt.Open(s.providerDBPath(), 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		document, err := decodeProviderDocument(tx, aead)
		if err != nil {
			return err
		}
		if document.Rev != input.Rev {
			return errProviderConflict
		}
		for key, value := range input.Values {
			value = strings.TrimSpace(value)
			if fields[key].Secret && value == "" {
				continue
			}
			document.Values[key] = value
		}
		if input.ClearKey {
			for _, field := range definition.Fields {
				if field.Secret {
					document.Values[field.Key] = ""
				}
			}
		}
		if err = validateProviderValues(providerValues(document)); err != nil {
			return err
		}
		document.Rev++
		plain, err := json.Marshal(document)
		if err != nil {
			return err
		}
		nonce := make([]byte, aead.NonceSize())
		if _, err = rand.Read(nonce); err != nil {
			return err
		}
		sealed := aead.Seal(nonce, nonce, plain, []byte("dutyon/providers/v1"))
		bucket, err := tx.CreateBucketIfNotExists([]byte("providers-v1"))
		if err != nil {
			return err
		}
		return bucket.Put([]byte("settings"), sealed)
	})
}

func (app *App) providerAdmin(uid string) bool {
	user, ok := app.store.FindUserByID(uid)
	if !ok {
		return false
	}
	for _, name := range strings.Split(os.Getenv("GENERATION_ADMIN_USERS"), ",") {
		if strings.TrimSpace(name) == user.Name {
			return true
		}
	}
	return false
}

func (app *App) providerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/admin/status", app.requireAuth(method("GET", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]bool{"admin": app.providerAdmin(r.Context().Value(uidKey{}).(string))})
	})))
	mux.HandleFunc("/api/admin/providers", app.requireAuth(app.handleProviders))
	mux.HandleFunc("/api/admin/providers/test", app.requireAuth(method("POST", app.handleProviderTest)))
}

func (app *App) handleProviders(w http.ResponseWriter, r *http.Request) {
	if !app.providerAdmin(r.Context().Value(uidKey{}).(string)) {
		generationError(w, 403, "仅参数管理员可访问")
		return
	}
	switch r.Method {
	case "GET":
		document, err := app.store.loadProviderDocument()
		if err != nil {
			generationError(w, 503, "无法读取平台配置，请检查数据库和主密钥")
			return
		}
		values := providerValues(document)
		rows := []map[string]any{}
		for _, definition := range providerDefinitions {
			public := map[string]string{}
			configured := false
			source := "未配置"
			for _, field := range definition.Fields {
				if field.Secret {
					configured = values[field.Key] != ""
					if _, ok := document.Values[field.Key]; ok {
						source = "数据库"
					} else if configured {
						source = "环境变量"
					}
					continue
				}
				public[field.Key] = values[field.Key]
			}
			rows = append(rows, map[string]any{"definition": definition, "values": public, "keyConfigured": configured, "keySource": source})
		}
		writeJSON(w, 200, map[string]any{"rev": document.Rev, "providers": rows})
	case "PUT":
		var input providerUpdate
		if readJSON(w, r, &input, 32<<10) != nil {
			return
		}
		if err := app.store.saveProvider(r.URL.Query().Get("provider"), input); err != nil {
			if errors.Is(err, errProviderConflict) {
				generationError(w, 409, err.Error())
			} else {
				generationError(w, 400, "保存失败，请检查参数、数据库及主密钥")
			}
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	default:
		w.Header().Set("Allow", "GET, PUT")
		generationError(w, 405, "method not allowed")
	}
}

func (app *App) configureProviderFromInput(id string, input io.Reader) error {
	var update providerUpdate
	decoder := json.NewDecoder(io.LimitReader(input, 32<<10))
	if err := decoder.Decode(&update); err != nil {
		return errors.New("输入必须是包含 values 的 JSON")
	}
	document, err := app.store.loadProviderDocument()
	if err != nil {
		return err
	}
	update.Rev = document.Rev
	return app.store.saveProvider(id, update)
}

func (app *App) testProviderConnection(ctx context.Context, id string) error {
	if id != "ark" {
		return errors.New("当前连接测试支持火山方舟，其他平台请通过实际生成验证")
	}
	document, err := app.store.loadProviderDocument()
	if err != nil {
		return errors.New("无法读取平台配置")
	}
	values := providerValues(document)
	if values["ARK_API_KEY"] == "" || values["ARK_MODEL"] == "" {
		return errors.New("请先保存 API Key 和模型 ID")
	}
	if err = validateProviderValues(values); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"model": values["ARK_MODEL"], "messages": []map[string]string{{"role": "user", "content": "这是连接测试。只输出 JSON：{\"ok\":true}"}}, "response_format": map[string]string{"type": "json_object"}, "max_tokens": 256})
	request, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(values["ARK_BASE_URL"], "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return errors.New("API 地址无效")
	}
	request.Header.Set("Authorization", "Bearer "+values["ARK_API_KEY"])
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return errors.New("连接失败或超时，请检查服务地址与网络")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("供应商返回 HTTP %d，请检查 Key、模型权限、套餐与额度", response.StatusCode)
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result) != nil || len(result.Choices) == 0 {
		return errors.New("接口返回格式不兼容")
	}
	var value map[string]any
	if json.Unmarshal([]byte(result.Choices[0].Message.Content), &value) != nil || value["ok"] != true {
		return errors.New("连接成功，但模型未返回预期 JSON，可能需要调整模型或输出限制")
	}
	return nil
}

func (app *App) handleProviderTest(w http.ResponseWriter, r *http.Request) {
	if !app.providerAdmin(r.Context().Value(uidKey{}).(string)) {
		generationError(w, 403, "仅参数管理员可访问")
		return
	}
	select {
	case app.authSlots <- struct{}{}:
		defer func() { <-app.authSlots }()
	default:
		generationError(w, 429, "连接测试繁忙，请稍后再试")
		return
	}
	if err := app.testProviderConnection(r.Context(), r.URL.Query().Get("provider")); err != nil {
		generationError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"message": "连接及 JSON 输出测试通过；测试调用可能消耗少量模型额度，图片理解仍需单独验证。"})
}

func (app *App) generationSettings() (map[string]string, error) {
	document, err := app.store.loadProviderDocument()
	if err != nil {
		return nil, err
	}
	return providerValues(document), nil
}

func generationTaskSettings(settings map[string]string, kind, imageModel string) map[string]string {
	providers := map[string][]string{"research": {"ark"}, "design": {"ark"}, "rewrite": {"ark"}, "clone": {"aliyun"}, "speech": {"aliyun"}, "video": {"minimax"}}[kind]
	result := map[string]string{}
	if kind == "image" || kind == "prepare" {
		switch imageModel {
		case bailianImageModel, "qwen-image-2.1-turbo":
			for _, k := range []string{"DASHSCOPE_API_KEY", "DASHSCOPE_BASE_URL", "DASHSCOPE_WORKSPACE_ID", "DASHSCOPE_REGION"} {
				result[k] = settings[k]
			}
		case "gpt-image-2.6-flare", "gpt-image-2.6-sunburst":
			providers = []string{"packy"}
		}
	}
	for _, id := range providers {
		definition, _ := providerDefinitionFor(id)
		for _, field := range definition.Fields {
			result[field.Key] = settings[field.Key]
		}
	}
	return result
}
