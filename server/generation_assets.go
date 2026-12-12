package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (app *App) generationUploadRequest(w http.ResponseWriter, r *http.Request, uid string, project *generationProject) {
	select {
	case app.fileSlots <- struct{}{}:
		defer func() { <-app.fileSlots }()
	default:
		generationError(w, 429, "上传繁忙，请稍后再试")
		return
	}
	asset, err := app.generationUpload(w, r, uid, project)
	if err != nil {
		generationError(w, 400, err.Error())
		return
	}
	if err = app.saveGeneration(uid, project); err != nil {
		generationError(w, 500, "保存素材失败")
		return
	}
	writeJSON(w, 201, asset)
}

func (app *App) generationUpload(w http.ResponseWriter, r *http.Request, uid string, project *generationProject) (generationAsset, error) {
	var asset generationAsset
	if len(project.Assets) >= 800 {
		return asset, errors.New("素材数已达上限")
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 50<<20))
	if err != nil || len(data) == 0 {
		return asset, errors.New("文件为空或超过 50 MiB")
	}
	name := filepath.Base(strings.ReplaceAll(r.URL.Query().Get("name"), "\\", "/"))
	ext := strings.ToLower(filepath.Ext(name))
	types := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".wav": "audio/wav", ".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".flac": "audio/flac", ".m4a": "audio/mp4", ".mp4": "video/mp4", ".zip": "application/zip"}
	typeName := types[ext]
	if typeName == "" || len(name) > 240 {
		return asset, errors.New("文件类型不支持；图片请使用 PNG、JPG 或 GIF")
	}
	worker := strings.HasPrefix(r.URL.Path, "/api/generation/worker/")
	if !worker && (strings.HasPrefix(typeName, "video/") || ext == ".zip") {
		return asset, errors.New("此入口只接受图片与音频")
	}
	if strings.HasPrefix(typeName, "image/") {
		info, format, decodeErr := image.DecodeConfig(bytes.NewReader(data))
		if decodeErr != nil || info.Width > 8192 || info.Height > 8192 || int64(info.Width)*int64(info.Height) > 20000000 || info.Width < 1 || info.Height < 1 {
			return asset, errors.New("图片无效或尺寸超过限制")
		}
		if format == "jpeg" {
			typeName = "image/jpeg"
		} else {
			typeName = "image/" + format
		}
	} else if typeName != "application/zip" {
		detected := http.DetectContentType(data)
		valid := strings.HasPrefix(detected, "audio/") || strings.HasPrefix(detected, "video/") || bytes.HasPrefix(data, []byte("fLaC")) || bytes.HasPrefix(data, []byte("ID3")) || (len(data) > 2 && data[0] == 255 && data[1]&224 == 224)
		if !valid {
			return asset, errors.New("音视频文件头无效")
		}
		if strings.HasPrefix(typeName, "audio/") && strings.HasPrefix(detected, "video/") && typeName != "audio/mp4" {
			return asset, errors.New("声音文件类型不匹配")
		}
	}
	var used int64
	_ = filepath.WalkDir(filepath.Join(app.store.dir, "generation", uid), func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr == nil && !entry.IsDir() {
			if info, err := entry.Info(); err == nil {
				used += info.Size()
			}
		}
		return nil
	})
	if used+int64(len(data)) > generationQuota {
		return asset, errors.New("生成空间不足（1 GiB），请先删除未使用素材")
	}
	id, err := randHex(16)
	if err != nil {
		return asset, err
	}
	dir := filepath.Join(app.generationPath(uid, project.Character), "assets")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return asset, err
	}
	if err = atomicWrite(filepath.Join(dir, id), data); err != nil {
		return asset, err
	}
	asset = generationAsset{ID: id, Name: name, MIME: typeName, Size: int64(len(data)), Created: time.Now().UTC()}
	project.Assets[id] = asset
	return asset, nil
}

func (app *App) generationAssetRequest(w http.ResponseWriter, r *http.Request, uid string, project *generationProject) {
	id := r.URL.Query().Get("id")
	asset, ok := project.Assets[id]
	if !ok {
		generationError(w, 404, "素材不存在")
		return
	}
	if r.Method == "DELETE" {
		draftData, _ := json.Marshal(project.Draft)
		if strings.Contains(string(draftData), id) {
			generationError(w, 409, "素材仍被草稿引用")
			return
		}
		for _, job := range project.Jobs {
			snapshot, _ := json.Marshal(job.Snapshot)
			if job.Output == id || job.Original == id || job.Master == id || job.Request.Source == id || strings.Contains(string(snapshot), id) {
				generationError(w, 409, "素材仍被候选或任务引用，请保留以便恢复")
				return
			}
		}
		if err := os.Remove(filepath.Join(app.generationPath(uid, project.Character), "assets", id)); err != nil {
			generationError(w, 500, "删除失败")
			return
		}
		delete(project.Assets, id)
		if app.saveGeneration(uid, project) != nil {
			generationError(w, 500, "保存失败")
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	w.Header().Set("Content-Type", asset.MIME)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": asset.Name}))
	http.ServeFile(w, r, filepath.Join(app.generationPath(uid, project.Character), "assets", id))
}

func generationSignature(value string) string {
	mac := hmac.New(sha256.New, []byte(os.Getenv("GENERATION_WORKER_TOKEN")))
	_, _ = mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func (app *App) handleGenerationMedia(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	uid, character, id := query.Get("uid"), query.Get("character"), query.Get("id")
	expires, err := strconv.ParseInt(query.Get("expires"), 10, 64)
	value := uid + "/" + character + "/" + id + "/" + query.Get("expires")
	if os.Getenv("GENERATION_WORKER_TOKEN") == "" || err != nil || expires < time.Now().Unix() || expires > time.Now().Add(25*time.Hour).Unix() || !generationID.MatchString(uid) || !generationID.MatchString(character) || !generationID.MatchString(id) || !hmac.Equal([]byte(query.Get("signature")), []byte(generationSignature(value))) {
		generationError(w, 403, "素材链接无效或已过期")
		return
	}
	app.genMu.Lock()
	defer app.genMu.Unlock()
	project, err := app.loadGeneration(uid, character)
	if err != nil {
		generationError(w, 404, "素材不存在")
		return
	}
	app.generationAssetRequest(w, r, uid, project)
}

func (app *App) generationPublish(w http.ResponseWriter, r *http.Request, uid string, project *generationProject) {
	var input struct {
		Rev string `json:"rev"`
	}
	if readJSON(w, r, &input, 4096) != nil {
		return
	}
	config, current, err := app.store.LoadConfig(uid)
	if err != nil {
		generationError(w, 500, "读取设置失败")
		return
	}
	if input.Rev == "" || current != input.Rev {
		generationError(w, 412, "角色设置已变化，请刷新后重新发布")
		return
	}
	characters, _ := config["customCharacters"].([]any)
	var character map[string]any
	for _, raw := range characters {
		candidate, _ := raw.(map[string]any)
		if candidate["id"] == project.Character {
			character = candidate
			break
		}
	}
	if character == nil {
		generationError(w, 409, "角色已被删除，请重新创建角色")
		return
	}
	audio, _ := config["stateAudio"].(map[string]any)
	if audio == nil {
		audio = map[string]any{}
		config["stateAudio"] = audio
	}
	voices, _ := audio[project.Character].(map[string]any)
	if voices == nil {
		voices = map[string]any{}
		audio[project.Character] = voices
	}
	published := map[string]string{}
	type publication struct {
		name  string
		asset generationAsset
	}
	pending := []publication{}
	for _, state := range voiceScenes {
		for _, kind := range []string{"video", "speech"} {
			if state == "welcome" && kind == "video" {
				continue
			}
			selected := project.Selected[state+":"+kind]
			if selected == "" {
				existing, _ := character[state].(string)
				if kind == "video" && existing == "" {
					generationError(w, 400, "请先选择三种状态的主动画")
					return
				}
				continue
			}
			var asset generationAsset
			for _, job := range project.Jobs {
				if job.ID == selected && job.Status == "succeeded" && !job.Cancel {
					asset = project.Assets[job.Output]
					break
				}
			}
			if asset.ID == "" || (kind == "video" && asset.MIME != "image/gif") || (kind == "speech" && !strings.HasPrefix(asset.MIME, "audio/")) {
				generationError(w, 400, "选中素材无效")
				return
			}
			stem := "gen_" + project.Character + "_" + state + "_" + asset.ID
			name := stem + filepath.Ext(asset.Name)
			if kind == "speech" {
				name = stem + "/" + selectedSpeechName(state, asset.Name)
			}
			if _, readErr := os.Stat(filepath.Join(app.generationPath(uid, project.Character), "assets", asset.ID)); readErr != nil {
				generationError(w, 409, "素材缺失，未发布")
				return
			}
			pending = append(pending, publication{name: name, asset: asset})
			if kind == "video" {
				character[state] = name
			} else {
				voices[state] = name
			}
			published[state+":"+kind] = selected
		}
	}
	for _, item := range pending {
		data, readErr := os.ReadFile(filepath.Join(app.generationPath(uid, project.Character), "assets", item.asset.ID))
		if readErr != nil {
			generationError(w, 409, "素材读取失败，原配置保留")
			return
		}
		if err = app.store.WriteFile(uid, "animations/"+item.name, data); err != nil {
			generationError(w, 409, "同步空间不足或写入失败，原配置保留；已上传文件可在无归属文件中清理")
			return
		}
	}
	if strings.TrimSpace(project.Draft.Name) != "" {
		character["name"] = project.Draft.Name
	}
	rev, err := app.store.SaveConfig(uid, config, input.Rev)
	if errors.Is(err, errConfigConflict) {
		generationError(w, 412, "设置发生冲突，候选已保留，请刷新后重试")
		return
	}
	if err != nil {
		generationError(w, 500, "发布失败，候选已保留")
		return
	}
	project.Published = append(project.Published, published)
	if err = app.saveGeneration(uid, project); err != nil {
		generationError(w, 500, "配置已发布，但保存发布记录失败，请刷新检查")
		return
	}
	writeJSON(w, 200, map[string]string{"rev": rev})
}
