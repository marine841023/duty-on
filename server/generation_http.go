package main

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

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
		generationPromptPreview(w, r)
		return
	}
	app.genMu.Lock()
	defer app.genMu.Unlock()
	project, err := app.loadGeneration(uid, character)
	if err != nil {
		generationError(w, 500, err.Error())
		return
	}
	switch op {
	case "asset":
		app.generationAssetRequest(w, r, uid, project)
	case "upload":
		app.generationUploadRequest(w, r, uid, project)
	case "project":
		app.generationProjectRequest(w, r, uid, project)
	case "estimate", "submit":
		app.generationJobRequest(w, r, uid, project, op)
	case "cancel", "select", "remove", "resume":
		app.generationJobUpdate(w, r, uid, project, op)
	case "publish":
		app.generationPublish(w, r, uid, project)
	}
}

func generationPromptPreview(w http.ResponseWriter, r *http.Request) {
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
}

func (app *App) generationProjectRequest(w http.ResponseWriter, r *http.Request, uid string, project *generationProject) {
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
	if err := validateGenerationDraft(project, input.Draft, generationModels(settings)); err != nil {
		generationError(w, 400, err.Error())
		return
	}
	project.Draft = input.Draft
	project.Rev++
	app.writeSavedGeneration(w, uid, project)
}

func (app *App) writeSavedGeneration(w http.ResponseWriter, uid string, project *generationProject) {
	if err := app.saveGeneration(uid, project); err != nil {
		if errors.Is(err, errInsufficientCredits) {
			generationError(w, 402, err.Error())
			return
		}
		generationError(w, 500, "保存生成项目失败")
		return
	}
	writeJSON(w, 200, project)
}
