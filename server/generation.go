package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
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
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const generationQuota = 1 << 30

var generationID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

type generationReference struct {
	Asset       string `json:"asset"`
	Description string `json:"description"`
}

type generationAction struct {
	VideoMode   string                `json:"videoMode"`
	References  []generationReference `json:"references"`
	Description string                `json:"description"`
	Prompt      string                `json:"prompt"`
	FirstPrompt string                `json:"firstPrompt,omitempty"`
	LastPrompt  string                `json:"lastPrompt,omitempty"`
	First       string                `json:"first"`
	Last        string                `json:"last"`
	Linked      bool                  `json:"linked"`
	Text        string                `json:"text"`
	SpokenText  string                `json:"spokenText"`
	Speed       float64               `json:"speed"`
}

type generationDraft struct {
	Name           string                      `json:"name"`
	Work           string                      `json:"work"`
	Profile        string                      `json:"profile"`
	Sources        string                      `json:"sources"`
	Reference      string                      `json:"reference"`
	PrepareStyle   string                      `json:"prepareStyle,omitempty"`
	Subject        string                      `json:"subject"`
	CharacterBrief string                      `json:"characterBrief"`
	Constraints    string                      `json:"constraints"`
	Base           string                      `json:"base"`
	ImagePrompt    string                      `json:"imagePrompt"`
	VoiceSample    string                      `json:"voiceSample"`
	VoiceID        string                      `json:"voiceId"`
	Consent        bool                        `json:"consent"`
	Background     string                      `json:"background"`
	Resolution     string                      `json:"resolution"`
	FPS            int                         `json:"fps"`
	Size           int                         `json:"size"`
	Similarity     float64                     `json:"similarity"`
	Budget         int                         `json:"budgetCents"`
	Actions        map[string]generationAction `json:"actions"`
}

type generationAsset struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	MIME    string    `json:"mime"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
}

type editRegion struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Right  int `json:"right"`
	Bottom int `json:"bottom"`
}

type generationRequest struct {
	Region      *editRegion `json:"region,omitempty"`
	Kind        string      `json:"kind"`
	State       string      `json:"state"`
	Target      string      `json:"target"`
	Source      string      `json:"source"`
	Instruction string      `json:"instruction"`
	Count       int         `json:"count"`
	Idempotency string      `json:"idempotency"`
	Quote       string      `json:"quote"`
}

type generationResearchTrace struct {
	Queries   []string `json:"queries"`
	Outcomes  []string `json:"outcomes"`
	System    string   `json:"system,omitempty"`
	UserInput string   `json:"userInput,omitempty"`
	Reply     *string  `json:"reply,omitempty"`
}

func (t *generationResearchTrace) valid() bool {
	if len(t.Queries) > 4 || len(t.Outcomes) > len(t.Queries) || len(t.System) > 4096 || len(t.UserInput) > 80000 || (t.Reply != nil && len(*t.Reply) > 40000) {
		return false
	}
	for _, q := range t.Queries {
		if len(q) > 1500 {
			return false
		}
	}
	for _, outcome := range t.Outcomes {
		if len(outcome) > 128 {
			return false
		}
	}
	return true
}

type characterEvidence struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	Excerpt string `json:"excerpt"`
}

var firstWorkTitle = regexp.MustCompile(`《([^《》]+)》`)
var workSeparators = regexp.MustCompile(`[[:space:]：《》:·]+`)

func promptTaskSettings(settings map[string]string, job *generationJob) map[string]string {
	result := generationTaskSettings(settings, job.Request.Kind, job.Models["image"])
	if job.Request.Kind == "rewrite" && job.Request.Target == "prompt" && settings["ARK_VISION"] != "true" {
		for _, key := range []string{"DASHSCOPE_API_KEY", "DASHSCOPE_BASE_URL", "DASHSCOPE_WORKSPACE_ID", "DASHSCOPE_REGION"} {
			result[key] = settings[key]
		}
	}
	return result
}

// Recover the cited snippets for the exact dossier the user adopted, within this project.
func adoptedPromptEvidence(project *generationProject, job *generationJob) []characterEvidence {
	if job.Request.Kind != "rewrite" || job.Request.Target != "prompt" {
		return nil
	}
	d := job.Snapshot
	if d.Profile == "" || d.Sources == "" {
		return nil
	}
	for _, prev := range project.Jobs {
		if prev.Request.Kind != "research" || prev.Status != "succeeded" || prev.ResearchTrace == nil || strings.TrimSpace(prev.Snapshot.Name) != strings.TrimSpace(d.Name) {
			continue
		}
		var result struct{ Profile, Sources string }
		if json.Unmarshal([]byte(prev.Text), &result) != nil || result.Profile != d.Profile || result.Sources != d.Sources {
			continue
		}
		work := workSeparators.ReplaceAllString(d.Work, "")
		if work != workSeparators.ReplaceAllString(prev.Snapshot.Work, "") {
			// A corrected title must be the one explicitly identifying this character in the opening statement.
			opening, _, _ := strings.Cut(d.Profile, "。")
			title := firstWorkTitle.FindStringSubmatch(opening)
			if len(title) < 2 || !strings.Contains(opening, d.Name) || work == "" || workSeparators.ReplaceAllString(title[1], "") != work {
				continue
			}
		}
		var input struct{ SearchEvidence []characterEvidence }
		if json.Unmarshal([]byte(prev.ResearchTrace.UserInput), &input) != nil {
			continue
		}
		var cited []characterEvidence
		for n, url := range strings.Split(result.Sources, "\n") {
			for _, row := range input.SearchEvidence {
				if row.URL == url && url != "" && row.Excerpt != "" {
					row.ID = "P" + strconv.Itoa(n+1)
					cited = append(cited, row)
					break
				}
			}
		}
		if len(cited) > 0 {
			return cited
		}
	}
	return nil
}

type generationJob struct {
	PreviewOf     string                   `json:"previewOf,omitempty"`
	ImagePrompt   string                   `json:"imagePrompt,omitempty"`
	ResearchTrace *generationResearchTrace `json:"researchTrace,omitempty"`
	ID            string                   `json:"id"`
	Request       generationRequest        `json:"request"`
	Snapshot      generationDraft          `json:"snapshot"`
	Models        map[string]string        `json:"models"`
	Status        string                   `json:"status"`
	Phase         string                   `json:"phase"`
	RemoteID      string                   `json:"remoteId"`
	Output        string                   `json:"output"`
	Original      string                   `json:"original"`
	Master        string                   `json:"master"`
	Text          string                   `json:"text"`
	VoiceID       string                   `json:"voiceId"`
	Error         string                   `json:"error"`
	Estimate      int                      `json:"estimateCents"`
	CreditCost    int                      `json:"creditCost"`
	Billing       string                   `json:"billing"`
	Cancel        bool                     `json:"cancel"`
	Lease         string                   `json:"-"`
	Until         time.Time                `json:"leaseUntil"`
	Created       time.Time                `json:"created"`
	Updated       time.Time                `json:"updated"`
}

type generationProject struct {
	Character    string                     `json:"character"`
	Rev          int                        `json:"rev"`
	Draft        generationDraft            `json:"draft"`
	Assets       map[string]generationAsset `json:"assets"`
	Jobs         []*generationJob           `json:"jobs"`
	Selected     map[string]string          `json:"selected"`
	Published    []map[string]string        `json:"published"`
	ArchivedCost int                        `json:"archivedCostCents"`
	Submissions  map[string]bool            `json:"-"`
}

type generationDisk struct {
	Project     *generationProject `json:"project"`
	Leases      map[string]string  `json:"leases"`
	Submissions map[string]bool    `json:"submissions"`
}

const bailianImageModel = "qwen-image-3.0-pro"

func imageProvider() string {
	return generationEnv("IMAGE_PROVIDER", "aliyun")
}

func imageBackend(settings map[string]string) (model string, configured bool) {
	switch imageProvider() {
	case "aliyun":
		return bailianImageModel, settings["DASHSCOPE_API_KEY"] != ""
	case "packy":
		return settings["PACKY_IMAGE_MODEL"], settings["PACKY_API_KEY"] != ""
	default:
		return "", false
	}
}

func generationModels(settings map[string]string) map[string]string {
	model, _ := imageBackend(settings)
	return map[string]string{"text": settings["ARK_MODEL"], "image": model, "video": settings["MINIMAX_VIDEO_MODEL"], "speech": settings["COSYVOICE_MODEL"]}
}

func generationEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func (app *App) generationAllowed(uid string) bool {
	_, ok := app.store.FindUserByID(uid)
	return ok
}

var voiceActionNames = map[string]string{"welcome": "桌宠上线", "sleeping": "空闲中", "working": "忙碌中", "alert": "需要确认"}

func selectedSpeechName(state, original string) string {
	return voiceActionNames[state] + filepath.Ext(original)
}

var voiceScenes = []string{"welcome", "sleeping", "working", "alert"}
var sampleLines = map[string]string{
	"welcome": "你好，我上线啦！今天也一起加油吧。", "sleeping": "忙完啦，我在这里陪你休息一会儿。",
	"working": "开工啦，我陪你一起专心做事。", "alert": "有件事需要你确认一下哦。",
}

func previewLine(draft generationDraft, state string) generationAction {
	a := draft.Actions[state]
	a.Text = strings.TrimSpace(a.Text)
	a.SpokenText = strings.TrimSpace(a.SpokenText)
	if a.Text == "" {
		a.Text = sampleLines[state]
	}
	if a.Speed == 0 {
		a.Speed = 1
	}
	return a
}

func newGenerationProject(character string) *generationProject {
	actions := map[string]generationAction{}
	for _, state := range []string{"sleeping", "working", "alert"} {
		actions[state] = generationAction{VideoMode: "frames", References: []generationReference{}, Linked: true, Speed: 1}
	}
	return &generationProject{Character: character, Draft: generationDraft{Budget: 4500, Background: "green", Resolution: "768P", FPS: 15, Size: 480, Similarity: 0.18, Actions: actions}, Assets: map[string]generationAsset{}, Selected: map[string]string{}, Jobs: []*generationJob{}, Published: []map[string]string{}, Submissions: map[string]bool{}}
}

func (app *App) generationPath(uid, character string) string {
	return filepath.Join(app.store.dir, "generation", uid, character)
}

func (app *App) loadGeneration(uid, character string) (*generationProject, error) {
	data, err := app.store.readGenerationProject(uid, character)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		data, err = os.ReadFile(filepath.Join(app.generationPath(uid, character), "project.json"))
	}
	if errors.Is(err, os.ErrNotExist) {
		return newGenerationProject(character), nil
	}
	if err != nil {
		return nil, err
	}
	var disk generationDisk
	if err = json.Unmarshal(data, &disk); err != nil || disk.Project == nil {
		return nil, errors.New("生成项目损坏，不能覆盖")
	}
	disk.Project.Submissions = disk.Submissions
	if disk.Project.Submissions == nil {
		disk.Project.Submissions = map[string]bool{}
	}
	for _, job := range disk.Project.Jobs {
		job.Lease = disk.Leases[job.ID]
		disk.Project.Submissions[job.Request.Idempotency] = true
	}
	return disk.Project, nil
}

func (app *App) saveGeneration(uid string, project *generationProject) error {
	// Resolve dependent speech jobs in the same transaction as the clone result.
	clones := map[string]*generationJob{}
	for _, j := range project.Jobs {
		if j.Request.Kind == "clone" {
			clones[j.ID] = j
		}
	}
	for _, j := range project.Jobs {
		if j.Status != "waiting_voice" {
			continue
		}
		parent := clones[j.PreviewOf]
		if parent == nil || parent.Cancel || parent.Status == "cancelled" || parent.Status == "failed" || parent.Status == "needs_review" {
			j.Status, j.Phase, j.Billing = "cancelled", "cancelled", "released"
		} else if parent.Status == "succeeded" {
			j.Snapshot.VoiceID = parent.VoiceID
			j.Status, j.Phase = "queued", "queued"
		}
	}
	leases := map[string]string{}
	for _, job := range project.Jobs {
		if job.Lease != "" {
			leases[job.ID] = job.Lease
		}
	}
	data, err := json.Marshal(generationDisk{Project: project, Leases: leases, Submissions: project.Submissions})
	if err != nil {
		return err
	}
	dir := app.generationPath(uid, project.Character)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return app.store.saveGenerationProject(uid, project, data)
}

func generationError(w http.ResponseWriter, code int, message string) {
	writeJSON(w, code, map[string]string{"error": message})
}

func (app *App) generationRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/generation/status", app.requireAuth(method("GET", app.handleGenerationStatus)))
	mux.HandleFunc("/api/generation/media", method("GET", app.handleGenerationMedia))
	mux.HandleFunc("/api/generation/worker/", app.handleGenerationWorker)
	for _, path := range []string{"project", "upload", "asset", "prompt-preview", "estimate", "submit", "cancel", "select", "publish", "remove", "resume"} {
		mux.HandleFunc("/api/generation/"+path, app.requireAuth(app.handleGeneration))
	}
}

func (app *App) handleGenerationStatus(w http.ResponseWriter, r *http.Request) {
	settings, err := app.generationSettings()
	if err != nil {
		generationError(w, 503, "无法读取平台配置，请联系管理员")
		return
	}
	ali := settings["DASHSCOPE_API_KEY"] != ""
	worker := os.Getenv("GENERATION_WORKER_TOKEN") != ""
	app.genMu.Lock()
	lastSeen := app.genWorkerAt
	app.genMu.Unlock()
	credits, err := app.store.creditBalance(r.Context().Value(uidKey{}).(string))
	if err != nil {
		generationError(w, 503, "读取积分失败，请稍后重试")
		return
	}
	_, imageReady := imageBackend(settings)
	writeJSON(w, 200, map[string]any{"credits": credits, "creditCents": creditCents, "providers": map[string]bool{"text": settings["ARK_API_KEY"] != "" && settings["ARK_MODEL"] != "", "image": imageReady, "video": settings["MINIMAX_API_KEY"] != "", "clone": ali, "speech": ali}, "workerConfigured": worker, "workerOnline": worker && time.Since(lastSeen) < 90*time.Second, "models": generationModels(settings), "searchEnabled": settings["ARK_API_KEY"] != "" && settings["ARK_MODEL"] != "", "publicURLConfigured": strings.HasPrefix(os.Getenv("GENERATION_PUBLIC_URL"), "https://"), "quotaBytes": generationQuota, "sampleLines": sampleLines})
}

func (app *App) handleGeneration(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(uidKey{}).(string)
	character := r.URL.Query().Get("character")
	if !generationID.MatchString(character) {
		generationError(w, 400, "角色 ID 无效")
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/api/generation/")
	allowed := map[string]string{"project": "GET, PUT", "asset": "GET, DELETE", "upload": "POST", "prompt-preview": "POST", "estimate": "POST", "submit": "POST", "cancel": "POST", "select": "POST", "publish": "POST", "remove": "POST", "resume": "POST"}[op]
	if !strings.Contains(", "+allowed+", ", ", "+r.Method+", ") {
		w.Header().Set("Allow", allowed)
		generationError(w, 405, "method not allowed")
		return
	}
	if op == "prompt-preview" {
		var input struct {
			Draft       generationDraft `json:"draft"`
			Instruction string          `json:"instruction"`
		}
		if readJSON(w, r, &input, 144<<10) != nil {
			return
		}
		if _, ok := prepareStyleDirections[input.Draft.PrepareStyle]; !ok {
			generationError(w, 400, "请选择有效的基准图风格")
			return
		}
		prompts := map[string]string{}
		for _, kind := range []string{"prepare", "image"} {
			prompts[kind] = imageJobPrompt(input.Draft, generationRequest{Kind: kind, Target: "base", Instruction: input.Instruction})
		}
		writeJSON(w, 200, prompts)
		return
	}
	app.genMu.Lock()
	defer app.genMu.Unlock()
	project, err := app.loadGeneration(uid, character)
	if err != nil {
		generationError(w, 500, err.Error())
		return
	}
	if op == "asset" {
		app.generationAssetRequest(w, r, uid, project)
		return
	}
	if op == "upload" {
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
		return
	}
	if op == "project" {
		if r.Method == "GET" {
			writeJSON(w, 200, project)
			return
		}
		var input struct {
			Rev   int             `json:"rev"`
			Draft generationDraft `json:"draft"`
		}
		if readJSON(w, r, &input, 128<<10) != nil {
			return
		}
		if input.Rev != project.Rev {
			generationError(w, 412, "草稿已在其他页面修改，请重新打开后合并")
			return
		}
		settings, settingsErr := app.generationSettings()
		if settingsErr != nil {
			generationError(w, 503, "无法读取平台配置，请联系管理员")
			return
		}
		if err = validateGenerationDraft(project, input.Draft, generationModels(settings)); err != nil {
			generationError(w, 400, err.Error())
			return
		}
		project.Draft = input.Draft
		project.Rev++
	} else if op == "estimate" || op == "submit" {
		var input generationRequest
		if readJSON(w, r, &input, 16<<10) != nil {
			return
		}
		if input.Kind == "design" {
			generationError(w, 400, "请分别编辑角色资料，并在当前步骤生成形象、动画或配音")
			return
		}
		if op == "submit" {
			if !app.generationAllowed(uid) {
				generationError(w, 403, "账号不可用，请重新登录")
				return
			}
			if !generationID.MatchString(input.Idempotency) {
				generationError(w, 400, "缺少有效的幂等键")
				return
			}
			if project.Submissions[input.Idempotency] {
				writeJSON(w, 200, project)
				return
			}
		}
		settings, settingsErr := app.generationSettings()
		if settingsErr != nil {
			generationError(w, 503, "无法读取平台配置，请联系管理员")
			return
		}
		if (input.Kind == "research" || input.Kind == "rewrite") && (settings["ARK_API_KEY"] == "" || settings["ARK_MODEL"] == "") {
			generationError(w, 503, "角色文案必须联网查证，请联系管理员配置方舟文本模型与 Key")
			return
		}
		if input.Kind == "rewrite" && input.Target == "prompt" && settings["ARK_VISION"] != "true" && settings["DASHSCOPE_API_KEY"] == "" {
			generationError(w, 503, "动画提示词需要读取基准图，请配置百炼视觉服务")
			return
		}
		models := generationModels(settings)
		cost, err := generationEstimate(project, input, models)
		if err != nil {
			generationError(w, 400, err.Error())
			return
		}
		if input.Kind == "video" && ((models["video"] != "MiniMax-H3" && project.Draft.Resolution == "2K") || (models["video"] == "MiniMax-H3" && project.Draft.Resolution == "480P")) {
			generationError(w, 400, "当前视频模型不支持此分辨率，请选择 768P 或调整平台模型")
			return
		}
		imagePrompt := imageJobPrompt(project.Draft, input)
		quoteFields := []any{imagePrompt, project.Draft, input.Kind, input.State, input.Target, input.Source, input.Instruction, input.Count, cost, models}
		if input.Region != nil {
			quoteFields = append(quoteFields, input.Region)
		}
		quoteData, _ := json.Marshal(quoteFields)
		digest := sha256.Sum256(quoteData)
		quote := hex.EncodeToString(digest[:])
		creditCost := generationCreditCost(cost, input.Count)
		slots := input.Count
		if input.Kind == "clone" || input.Kind == "previews" {
			slots, creditCost = input.Count*len(voiceScenes), input.Count*len(voiceScenes)*generationCreditCost(2, 1)
			if input.Kind == "clone" {
				slots += input.Count
				creditCost += input.Count * generationCreditCost(20, 1)
			}
		}
		if op == "estimate" {
			balance, err := app.store.creditBalance(uid)
			if err != nil {
				generationError(w, 503, "读取积分失败，请稍后重试")
				return
			}
			writeJSON(w, 200, map[string]any{"quote": quote, "imageModel": models["image"], "imagePrompt": imagePrompt, "estimateCents": cost, "creditCost": creditCost, "credits": balance, "creditCents": creditCents})
			return
		}
		if input.Quote != quote {
			generationError(w, 409, "参数或报价变化，请重新确认费用")
			return
		}
		if len(project.Jobs)+slots > 180 {
			generationError(w, 409, "候选任务已达上限，请清理或另建角色")
			return
		}
		provider := input.Kind
		if provider == "research" || provider == "design" || provider == "rewrite" {
			provider = "text"
		}
		if provider == "previews" {
			provider = "speech"
		}
		if provider == "prepare" {
			provider = "image"
		}
		_, imageReady := imageBackend(settings)
		available := map[string]bool{"text": settings["ARK_API_KEY"] != "" && models["text"] != "", "image": imageReady, "video": settings["MINIMAX_API_KEY"] != "", "clone": settings["DASHSCOPE_API_KEY"] != "", "speech": settings["DASHSCOPE_API_KEY"] != "", "process": true}
		if !available[provider] || os.Getenv("GENERATION_WORKER_TOKEN") == "" {
			generationError(w, 503, "平台生成服务暂不可用，请稍后重试或联系管理员")
			return
		}
		if time.Since(app.genWorkerAt) > 90*time.Second {
			generationError(w, 503, "平台生成服务暂时离线，请稍后重试；草稿已保留")
			return
		}
		var snapshot generationDraft
		encoded, _ := json.Marshal(project.Draft)
		_ = json.Unmarshal(encoded, &snapshot)
		if input.Kind == "video" {
			action := snapshot.Actions[input.State]
			action.VideoMode = "frames"
			snapshot.Actions[input.State] = action
		}
		if input.Kind == "speech" {
			snapshot.Actions[input.State] = previewLine(snapshot, input.State)
		}
		for candidate := 0; candidate < input.Count; candidate++ {
			id, err := randHex(16)
			if err != nil {
				generationError(w, 500, "创建任务失败")
				return
			}
			now := time.Now().UTC()
			job := &generationJob{ID: id, ImagePrompt: imagePrompt, Request: input, Snapshot: snapshot, Models: models, Status: "queued", Phase: "queued", Estimate: cost / input.Count, CreditCost: creditCost / input.Count, Billing: "reserved_estimate", Created: now, Updated: now}
			if input.Kind == "previews" {
				queueVoicePreviews(project, previewVoice(project, input.Source), snapshot, job)
				continue
			}
			project.Jobs = append(project.Jobs, job)
			if input.Kind == "clone" {
				job.Estimate, job.CreditCost = 20, generationCreditCost(20, 1)
				queueVoicePreviews(project, job, snapshot, job)
			}
		}
		project.Submissions[input.Idempotency] = true
	} else if op == "cancel" || op == "select" || op == "remove" || op == "resume" {
		var input struct {
			ID  string `json:"id"`
			Key string `json:"key"`
			Rev int    `json:"rev"`
		}
		if readJSON(w, r, &input, 4096) != nil {
			return
		}
		var job *generationJob
		for _, item := range project.Jobs {
			if item.ID == input.ID {
				job = item
				break
			}
		}
		if job == nil {
			generationError(w, 404, "任务不存在")
			return
		}
		if op == "resume" {
			if (job.Status != "failed" && job.Status != "needs_review") || job.Cancel || (job.Original == "" && job.RemoteID == "" && job.Request.Kind != "process") {
				generationError(w, 409, "此任务没有可安全继续的远程 ID 或原视频，请先核对供应商记录")
				return
			}
			if os.Getenv("GENERATION_WORKER_TOKEN") == "" || time.Since(app.genWorkerAt) > 90*time.Second {
				generationError(w, 503, "Worker 离线")
				return
			}
			job.Status = "queued"
			job.Phase = "queued"
			job.Error = ""
			job.Updated = time.Now().UTC()
		} else if op == "remove" {
			if job.Status == "running" || job.Status == "queued" || job.Status == "waiting_voice" {
				generationError(w, 409, "请先取消任务")
				return
			}
			for _, selected := range project.Selected {
				if selected == job.ID {
					generationError(w, 409, "请先选择其他主版本")
					return
				}
			}
			for _, record := range project.Published {
				for _, selected := range record {
					if selected == job.ID {
						generationError(w, 409, "已发布的候选需要保留以便回退")
						return
					}
				}
			}
			for index, item := range project.Jobs {
				if item.ID == job.ID {
					if job.Billing != "released" {
						project.ArchivedCost += job.Estimate
					}
					project.Jobs = append(project.Jobs[:index], project.Jobs[index+1:]...)
					break
				}
			}
		} else if op == "cancel" {
			if job.Status != "queued" && job.Status != "running" {
				generationError(w, 409, "任务已结束")
				return
			}
			job.Cancel = true
			if job.Status == "queued" {
				job.Status = "cancelled"
				if job.RemoteID == "" && job.Original == "" && job.Phase == "queued" {
					job.Billing = "released"
				}
			}
		} else {
			key := job.Request.State + ":" + job.Request.Kind
			if job.Request.Kind == "process" {
				key = job.Request.State + ":video"
			}
			if job.Request.Kind == "image" || job.Request.Kind == "prepare" {
				key = job.Request.Target + ":image"
			}
			if job.Status != "succeeded" || job.Cancel || input.Key != key {
				generationError(w, 400, "该候选尚不可选用")
				return
			}
			if job.Request.Kind == "image" || job.Request.Kind == "prepare" || job.Request.Kind == "clone" {
				if input.Rev != project.Rev {
					generationError(w, 412, "草稿已变化，请刷新后选用")
					return
				}
				if job.Request.Kind == "clone" {
					project.Draft.VoiceID = job.VoiceID
				} else if job.Request.Target == "base" {
					project.Draft.Base = job.Output
				} else {
					parts := strings.Split(job.Request.Target, ":")
					action := project.Draft.Actions[parts[0]]
					if parts[1] == "first" {
						action.First = job.Output
					} else {
						action.Last = job.Output
						action.Linked = false
					}
					project.Draft.Actions[parts[0]] = action
				}
				project.Rev++
			}
			if job.Request.Kind == "speech" {
				asset, ok := project.Assets[job.Output]
				if !ok || voiceActionNames[job.Request.State] == "" {
					generationError(w, 400, "配音素材无效")
					return
				}
				asset.Name = selectedSpeechName(job.Request.State, asset.Name)
				project.Assets[job.Output] = asset
			}
			project.Selected[key] = job.ID
		}
	} else if op == "publish" {
		app.generationPublish(w, r, uid, project)
		return
	}
	if err = app.saveGeneration(uid, project); err != nil {
		if errors.Is(err, errInsufficientCredits) {
			generationError(w, 402, err.Error())
			return
		}
		generationError(w, 500, "保存生成项目失败")
		return
	}
	writeJSON(w, 200, project)
}

func previewVoice(project *generationProject, id string) *generationJob {
	for _, j := range project.Jobs {
		if j.ID == id && j.Request.Kind == "clone" && j.Status == "succeeded" && !j.Cancel && j.VoiceID != "" {
			return j
		}
	}
	return nil
}

func queueVoicePreviews(project *generationProject, parent *generationJob, snapshot generationDraft, batch *generationJob) {
	actions := make(map[string]generationAction, len(voiceScenes))
	for _, state := range voiceScenes {
		actions[state] = previewLine(snapshot, state)
	}
	snapshot.Actions, snapshot.VoiceID = actions, parent.VoiceID
	for _, state := range voiceScenes {
		status := "waiting_voice"
		if parent.Status == "succeeded" {
			status = "queued"
		}
		project.Jobs = append(project.Jobs, &generationJob{ID: batch.ID + "_" + state, PreviewOf: parent.ID,
			Request: generationRequest{Kind: "speech", State: state, Count: 1, Idempotency: batch.Request.Idempotency}, Snapshot: snapshot, Models: parent.Models,
			Status: status, Phase: status, Estimate: 2, CreditCost: generationCreditCost(2, 1), Billing: "reserved_estimate", Created: batch.Created, Updated: batch.Created})
	}
}

func generationReserved(project *generationProject) int {
	reserved := project.ArchivedCost
	for _, job := range project.Jobs {
		if job.Billing != "released" {
			reserved += job.Estimate
		}
	}
	return reserved
}

func validateGenerationDraft(project *generationProject, draft generationDraft, models map[string]string) error {
	if len(draft.Name) > 240 || len(draft.Work) > 600 || len(draft.Profile) > 18000 || len(draft.Sources) > 12000 || len(draft.ImagePrompt) > 18000 || len(draft.Subject) > 1200 || len(draft.CharacterBrief) > 18000 || len(draft.Constraints) > 6000 {
		return errors.New("草稿字段过长")
	}
	if _, ok := prepareStyleDirections[draft.PrepareStyle]; !ok {
		return errors.New("请选择有效的基准图风格")
	}
	if draft.Background != "green" && draft.Background != "blue" {
		return errors.New("请选择绿色或蓝色背景")
	}
	if draft.Resolution != "480P" && draft.Resolution != "768P" && draft.Resolution != "2K" {
		return errors.New("视频规格无效")
	}
	if draft.FPS < 10 || draft.FPS > 24 || draft.Size < 240 || draft.Size > 640 || draft.Similarity < 0.01 || draft.Similarity > 0.5 {
		return errors.New("后处理参数无效")
	}
	welcome, hasWelcome := draft.Actions["welcome"]
	if hasWelcome && (len(welcome.Text) > 1200 || len(welcome.SpokenText) > 1200 || welcome.Speed < 0.5 || welcome.Speed > 2) {
		return errors.New("上线配音参数无效")
	}
	if len(draft.Actions) != 3 && !(hasWelcome && len(draft.Actions) == 4) {
		return errors.New("必须包含三种动作")
	}
	for _, state := range []string{"sleeping", "working", "alert"} {
		action, ok := draft.Actions[state]
		if !ok || len(action.Prompt) > 20000 || len(action.FirstPrompt) > 6000 || len(action.LastPrompt) > 6000 || len(action.Description) > 6000 || len(action.Text) > 1200 || len(action.SpokenText) > 1200 || action.Speed < 0.5 || action.Speed > 2 {
			return errors.New("动作或语音参数无效")
		}
		if (action.VideoMode != "" && action.VideoMode != "frames" && action.VideoMode != "references") || len(action.References) > 9 {
			return errors.New("视频模式无效，参考图片最多 9 张")
		}
		seen := map[string]bool{}
		for _, reference := range action.References {
			if reference.Asset == "" || !strings.HasPrefix(project.Assets[reference.Asset].MIME, "image/") || seen[reference.Asset] || len(reference.Description) > 1200 {
				return errors.New("参考图不属于当前项目、重复或说明过长")
			}
			seen[reference.Asset] = true
		}
		for _, id := range []string{action.First, action.Last} {
			if id != "" && !strings.HasPrefix(project.Assets[id].MIME, "image/") {
				return errors.New("首尾帧不属于当前项目或格式无效")
			}
		}
	}
	if draft.Base != "" && !strings.HasPrefix(project.Assets[draft.Base].MIME, "image/") {
		return errors.New("基准图无效")
	}
	if draft.Reference != "" && !strings.HasPrefix(project.Assets[draft.Reference].MIME, "image/") {
		return errors.New("原始参考图不属于当前项目或格式无效")
	}
	if draft.VoiceSample != "" && !strings.HasPrefix(project.Assets[draft.VoiceSample].MIME, "audio/") {
		return errors.New("声音素材无效")
	}
	if draft.VoiceID != "" {
		found := false
		for _, job := range project.Jobs {
			if job.Status == "succeeded" && job.VoiceID == draft.VoiceID && job.Models["speech"] == models["speech"] {
				found = true
			}
		}
		if !found {
			return errors.New("音色尚未创建，或与当前合成模型不兼容")
		}
	}
	return nil
}

func generationFrames(draft generationDraft, state string) (string, string) {
	action := draft.Actions[state]
	first := action.First
	last := action.Last
	if action.Linked {
		last = first
	}
	return first, last
}

// An empty style keeps the original appearance for existing drafts.
var prepareStyleDirections = map[string]string{
	"":          "原画风。沿用参考图的线条、上色、材质和身体比例。",
	"realistic": "写实版。用符合该物种或角色设定的自然比例重绘，表现皮肤、毛发、织物或金属的真实纹理，以柔和光线塑造体积，保留原本的年龄感和神态。",
	"chibi":     "Q 版。放大头部、缩短躯干和四肢，以圆润的轮廓和简洁色块重新设计。把最有辨识度的五官、花纹或关键配饰画清楚，让角色缩小后仍容易认出。",
	"anime":     "动漫插画版。以清晰线稿和分层赛璐璐色块重新绘制，提炼五官和服装褶皱，让发型、服装剪影和标志性配饰清楚可辨。",
}

// imageJobPrompt is shared by the price confirmation and the worker job snapshot.
func imageJobPrompt(d generationDraft, r generationRequest) string {
	if r.Kind != "prepare" && r.Kind != "image" {
		return ""
	}
	if r.Region != nil {
		return "输入图为基准图选区的局部特写。按要求编辑这个局部，保持原有构图、位置、比例、画风和边缘衔接，保留画布上的补边。\n修改要求：" + strings.TrimSpace(r.Instruction)
	}
	var lines []string
	if r.Kind == "prepare" {
		subject := strings.TrimSpace(d.Subject)
		if subject == "" {
			subject = "原图最主要角色"
		}
		lines = append(lines, "从参考原图提取单一角色，目标："+subject+"。移除原背景、文字、场景和其他人物。保留能辨认角色的五官特征、发型、服装、配色、物种和标志性配饰。使用符合该角色身体结构的自然静止姿势，全身居中，四周留安全边距。缺失部位仅按可见部分合理补全。")
	}
	for _, item := range [][2]string{{"角色", d.Name}, {"作品 / 版本", d.Work}, {"用户描述", d.CharacterBrief}, {"已确认的档案", d.Profile}, {"形象设计提示词", d.ImagePrompt}, {"用户限制", d.Constraints}, {"本次要求", r.Instruction}} {
		if strings.TrimSpace(item[1]) != "" {
			lines = append(lines, item[0]+"："+item[1])
		}
	}
	if r.Kind == "prepare" {
		lines = append(lines, "基准图风格："+prepareStyleDirections[d.PrepareStyle], "以所选风格决定头身比例、线条与材质表现，以参考原图确定角色身份。")
	}
	if state, side, ok := strings.Cut(r.Target, ":"); ok {
		action := d.Actions[state]
		title, prompt := "首帧", action.FirstPrompt
		if side == "last" {
			title, prompt = "尾帧", action.LastPrompt
		}
		lines = append(lines, "输入参考图是当前选用的角色基准图。以图中角色的外观、比例、画风和构图为准，依据对应帧的描述调整姿势和神态。", "动作设计："+action.Description, "动画提示词："+action.Prompt, "只画一个静止姿势。"+title+"提示词："+prompt)
	}
	bg := "绿色 #00FF00"
	if d.Background == "blue" {
		bg = "蓝色 #0000FF"
	}
	lines = append(lines, "保持角色身份、服装、物种和身体结构。不要添加未经指定的肢体或场景道具。完整角色居中，统一纯"+bg+"背景，无渐变、阴影或文字。")
	return strings.Join(lines, "\n")
}

// The worker sends one 2K output request per candidate, with at most one reference.
func imageEstimate(draft generationDraft, input generationRequest, model string) (int, error) {
	switch model {
	case "gpt-image-2.6-flare", "gpt-image-2.6-sunburst":
		return 10, nil
	case bailianImageModel:
		reference := draft.Base
		if input.Kind == "prepare" {
			reference = draft.Reference
		}
		if reference != "" {
			return 52, nil
		}
		return 50, nil
	default:
		return 0, errors.New("图片模型没有可用报价")
	}
}

func generationEstimate(project *generationProject, input generationRequest, modelOptions ...map[string]string) (int, error) {
	if input.Count < 1 || input.Count > 3 || len(input.Instruction) > 6000 {
		return 0, errors.New("候选数量应为 1–3，修改要求不超过 2000 字")
	}
	if r := input.Region; r != nil {
		if input.Kind != "image" || input.Target != "base" || input.Source == "" || input.Source != project.Draft.Base || !strings.HasPrefix(project.Assets[input.Source].MIME, "image/") {
			return 0, errors.New("请重新选择当前项目的基准图并框选修改位置")
		}
		if r.Left < 0 || r.Top < 0 || r.Right > 10000 || r.Bottom > 10000 || r.Left >= r.Right || r.Top >= r.Bottom || strings.TrimSpace(input.Instruction) == "" {
			return 0, errors.New("请框选有效区域并填写局部修改要求")
		}
	}
	action, validState := project.Draft.Actions[input.State]
	validState = validState && input.State != "welcome"
	cost := 0
	switch input.Kind {
	case "research", "design", "rewrite":
		if strings.TrimSpace(project.Draft.Name) == "" {
			return 0, errors.New("请先填写用于联网查证的角色名称")
		}
		if input.Kind == "rewrite" && !validState {
			return 0, errors.New("动作无效")
		}
		if input.Kind == "rewrite" && input.Target == "prompt" && !strings.HasPrefix(project.Assets[project.Draft.Base].MIME, "image/") {
			return 0, errors.New("请先在第二步选用角色基准图，再生成动画提示词")
		}
		cost = 20
	case "prepare":
		if input.Target != "base" || project.Draft.Reference == "" || !strings.HasPrefix(project.Assets[project.Draft.Reference].MIME, "image/") {
			return 0, errors.New("请先上传当前项目的角色原图，整理目标必须为基准图")
		}
	case "image":
		if input.Target != "base" && input.Target != "sleeping:first" && input.Target != "sleeping:last" && input.Target != "working:first" && input.Target != "working:last" && input.Target != "alert:first" && input.Target != "alert:last" {
			return 0, errors.New("图片目标无效")
		}
		if state, side, ok := strings.Cut(input.Target, ":"); ok {
			if !strings.HasPrefix(project.Assets[project.Draft.Base].MIME, "image/") {
				return 0, errors.New("请先在第二步选用角色基准图，再抽首尾帧")
			}
			frame := project.Draft.Actions[state]
			if (side == "first" && strings.TrimSpace(frame.FirstPrompt) == "") || (side == "last" && strings.TrimSpace(frame.LastPrompt) == "") {
				return 0, errors.New("请填写对应的首帧或尾帧提示词")
			}
		}
		if input.Target == "base" && input.Region == nil && strings.TrimSpace(project.Draft.ImagePrompt) == "" && strings.TrimSpace(project.Draft.Profile) == "" {
			return 0, errors.New("请填写图片提示词")
		}
	case "video":
		first, last := generationFrames(project.Draft, input.State)
		if !validState || first == "" || last == "" || strings.TrimSpace(action.Prompt) == "" {
			return 0, errors.New("请先填写动画提示词并选用首帧和尾帧，再抽动画候选")
		}
		model := "MiniMax-H3-Lite"
		if len(modelOptions) > 0 {
			model = modelOptions[0]["video"]
		}
		rates := map[string]map[string]int{
			"MiniMax-H3":           {"768P": 50, "2K": 80},
			"MiniMax-H3-Lite":      {"480P": 16, "768P": 26},
			"MiniMax-H3-Highspeed": {"480P": 26, "768P": 40},
			"MiniMax-H3-Max":       {"480P": 33, "768P": 50},
		}
		rate := rates[model][project.Draft.Resolution]
		if rate == 0 {
			return 0, errors.New("视频模型不支持当前分辨率")
		}
		cost = rate * 5
	case "clone":
		if !project.Draft.Consent || project.Draft.VoiceSample == "" {
			return 0, errors.New("请上传声音并确认素材授权")
		}
		cost = 20 + 2*len(voiceScenes)
	case "previews":
		parent := previewVoice(project, input.Source)
		if input.Count != 1 || parent == nil || (len(modelOptions) > 0 && modelOptions[0]["speech"] != parent.Models["speech"]) {
			return 0, errors.New("请选择可用的音色版本")
		}
		cost = 2 * len(voiceScenes)
	case "speech":
		if sampleLines[input.State] == "" || project.Draft.VoiceID == "" {
			return 0, errors.New("请先选用音色并选择配音场景")
		}
		cost = 2
	case "process":
		if !validState || !strings.HasPrefix(project.Assets[input.Source].MIME, "video/") {
			return 0, errors.New("请选择本项目的原视频")
		}
	default:
		return 0, errors.New("生成类型无效")
	}
	if input.Kind == "image" || input.Kind == "prepare" {
		model := bailianImageModel
		if len(modelOptions) > 0 {
			model = modelOptions[0]["image"]
		}
		var err error
		cost, err = imageEstimate(project.Draft, input, model)
		if err != nil {
			return 0, err
		}
	}
	return cost * input.Count, nil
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

func (app *App) handleGenerationWorker(w http.ResponseWriter, r *http.Request) {
	secret := os.Getenv("GENERATION_WORKER_TOKEN")
	provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if secret == "" || subtle.ConstantTimeCompare([]byte(secret), []byte(provided)) != 1 {
		generationError(w, 403, "worker authentication failed")
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/api/generation/worker/")
	if (op == "asset" && r.Method != "GET") || (op != "asset" && r.Method != "POST") {
		generationError(w, 405, "method not allowed")
		return
	}
	if op == "claim" {
		var input struct{}
		if readJSON(w, r, &input, 4096) != nil {
			return
		}
	}
	app.genMu.Lock()
	defer app.genMu.Unlock()
	app.genWorkerAt = time.Now()
	if op == "claim" {
		settings, settingsErr := app.generationSettings()
		if settingsErr != nil {
			generationError(w, 503, "provider settings unavailable")
			return
		}
		users, _ := os.ReadDir(filepath.Join(app.store.dir, "generation"))
		for _, user := range users {
			if !user.IsDir() || !generationID.MatchString(user.Name()) {
				continue
			}
			projects, _ := os.ReadDir(filepath.Join(app.store.dir, "generation", user.Name()))
			sort.Slice(projects, func(left, right int) bool { return projects[left].Name() < projects[right].Name() })
			for _, entry := range projects {
				if !entry.IsDir() || !generationID.MatchString(entry.Name()) {
					continue
				}
				project, err := app.loadGeneration(user.Name(), entry.Name())
				if err != nil {
					continue
				}
				for _, job := range project.Jobs {
					if job.Status != "queued" && !(job.Status == "running" && time.Now().After(job.Until)) {
						continue
					}
					if job.Phase != "queued" && job.RemoteID == "" && job.Original == "" && job.Request.Kind != "process" {
						job.Status = "needs_review"
						job.Error = "上次提交结果不确定，请核对供应商账单后再创建新任务"
						job.Billing = "uncertain"
						_ = app.saveGeneration(user.Name(), project)
						continue
					}
					if job.Cancel && job.RemoteID == "" {
						job.Status = "cancelled"
						if job.Phase == "queued" && job.Original == "" {
							job.Billing = "released"
						}
						_ = app.saveGeneration(user.Name(), project)
						continue
					}
					job.Lease, _ = randHex(24)
					job.Status = "running"
					job.Until = time.Now().Add(5 * time.Minute)
					job.Updated = time.Now().UTC()
					if app.saveGeneration(user.Name(), project) != nil {
						generationError(w, 500, "claim persistence failed")
						return
					}
					urls := map[string]string{}
					expires := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10)
					for id := range project.Assets {
						value := user.Name() + "/" + entry.Name() + "/" + id + "/" + expires
						query := url.Values{"uid": {user.Name()}, "character": {entry.Name()}, "id": {id}, "expires": {expires}, "signature": {generationSignature(value)}}
						urls[id] = strings.TrimRight(os.Getenv("GENERATION_PUBLIC_URL"), "/") + "/api/generation/media?" + query.Encode()
					}
					writeJSON(w, 200, map[string]any{"uid": user.Name(), "character": entry.Name(), "lease": job.Lease, "job": job, "assets": project.Assets, "urls": urls, "adoptedEvidence": adoptedPromptEvidence(project, job), "settings": promptTaskSettings(settings, job)})
					return
				}
			}
		}
		writeJSON(w, 200, map[string]any{})
		return
	}
	uid, character, jobID := r.URL.Query().Get("uid"), r.URL.Query().Get("character"), r.URL.Query().Get("job")
	if !generationID.MatchString(uid) || !generationID.MatchString(character) {
		generationError(w, 400, "invalid project")
		return
	}
	project, err := app.loadGeneration(uid, character)
	if err != nil {
		generationError(w, 500, "load failed")
		return
	}
	var job *generationJob
	for _, candidate := range project.Jobs {
		if candidate.ID == jobID {
			job = candidate
			break
		}
	}
	if job == nil || job.Status != "running" || job.Lease == "" || !hmac.Equal([]byte(job.Lease), []byte(r.Header.Get("X-Worker-Lease"))) || time.Now().After(job.Until) {
		generationError(w, 409, "lease expired")
		return
	}
	job.Until = time.Now().Add(5 * time.Minute)
	job.Updated = time.Now().UTC()
	switch op {
	case "asset":
		app.generationAssetRequest(w, r, uid, project)
		return
	case "upload":
		asset, uploadErr := app.generationUpload(w, r, uid, project)
		if uploadErr != nil {
			generationError(w, 400, uploadErr.Error())
			return
		}
		if app.saveGeneration(uid, project) != nil {
			generationError(w, 500, "save failed")
			return
		}
		writeJSON(w, 201, asset)
		return
	case "update":
		var input struct {
			ResearchTrace *generationResearchTrace `json:"researchTrace"`
			Phase         string                   `json:"phase"`
			RemoteID      string                   `json:"remoteId"`
			Output        string                   `json:"output"`
			Original      string                   `json:"original"`
			Master        string                   `json:"master"`
			Text          string                   `json:"text"`
			VoiceID       string                   `json:"voiceId"`
			Status        string                   `json:"status"`
			Error         string                   `json:"error"`
		}
		if readJSON(w, r, &input, 128<<10) != nil {
			return
		}
		if input.Output != "" && project.Assets[input.Output].ID == "" || input.Original != "" && project.Assets[input.Original].ID == "" || input.Master != "" && project.Assets[input.Master].ID == "" {
			generationError(w, 400, "unknown output")
			return
		}
		if len(input.Text) > 64000 || len(input.Error) > 2000 {
			generationError(w, 400, "output too long")
			return
		}
		if input.ResearchTrace != nil {
			if (job.Request.Kind != "research" && !(job.Request.Kind == "rewrite" && job.Request.Target == "prompt")) || !input.ResearchTrace.valid() {
				generationError(w, 400, "invalid research trace")
				return
			}
			job.ResearchTrace = input.ResearchTrace
		}
		if input.Phase != "" {
			job.Phase = input.Phase
		}
		if input.RemoteID != "" {
			job.RemoteID = input.RemoteID
		}
		if input.Output != "" {
			job.Output = input.Output
		}
		if input.Original != "" {
			job.Original = input.Original
		}
		if input.Master != "" {
			job.Master = input.Master
		}
		if input.Text != "" {
			job.Text = input.Text
		}
		if input.VoiceID != "" {
			job.VoiceID = input.VoiceID
		}
		if input.Status != "" {
			if input.Status != "succeeded" && input.Status != "failed" && input.Status != "needs_review" {
				generationError(w, 400, "invalid status")
				return
			}
			if input.Status == "succeeded" {
				kind := job.Request.Kind
				mimeType := project.Assets[job.Output].MIME
				valid := ((kind == "research" || kind == "design" || kind == "rewrite") && json.Valid([]byte(job.Text))) || (kind == "clone" && job.VoiceID != "") || ((kind == "image" || kind == "prepare") && strings.HasPrefix(mimeType, "image/")) || ((kind == "video" || kind == "process") && mimeType == "image/gif") || (kind == "speech" && strings.HasPrefix(mimeType, "audio/"))
				if !valid {
					generationError(w, 400, "incomplete result")
					return
				}
			}
			job.Status = input.Status
			job.Error = input.Error
			job.Lease = ""
			job.Billing = "estimated_unsettled"
			if input.Status == "needs_review" || input.Status == "failed" {
				job.Billing = "uncertain"
			}
			if job.Cancel {
				job.Status = "cancelled"
			}
		}
	default:
		generationError(w, 404, "unknown worker operation")
		return
	}
	if app.saveGeneration(uid, project) != nil {
		generationError(w, 500, "save failed")
		return
	}
	writeJSON(w, 200, map[string]any{"cancel": job.Cancel, "ok": true})
}
