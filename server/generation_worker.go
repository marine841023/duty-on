package main

import (
	"crypto/hmac"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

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
