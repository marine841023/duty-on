package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

func (app *App) generationJobRequest(w http.ResponseWriter, r *http.Request, uid string, project *generationProject, op string) {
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
	app.writeSavedGeneration(w, uid, project)
}

func (app *App) generationJobUpdate(w http.ResponseWriter, r *http.Request, uid string, project *generationProject, op string) {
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
	app.writeSavedGeneration(w, uid, project)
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
