package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func generationCall(t *testing.T, handler http.Handler, token, operation string, input any) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return call(handler, "POST", "/api/generation/"+operation+"?character=pet", token, data)
}

func generationDecode(t *testing.T, response *httptest.ResponseRecorder, expected int, target any) {
	t.Helper()
	if response.Code != expected {
		t.Fatalf("status %d, want %d: %s", response.Code, expected, response.Body)
	}
	if target != nil {
		if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
			t.Fatal(err)
		}
	}
}

func generationWorkerCall(handler http.Handler, operation, query, lease string, input any) *httptest.ResponseRecorder {
	data, _ := json.Marshal(input)
	request := httptest.NewRequest("POST", "/api/generation/worker/"+operation+query, bytes.NewReader(data))
	request.Header.Set("Authorization", "Bearer worker-secret")
	request.Header.Set("X-Worker-Lease", lease)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func generationSetup(t *testing.T) (*App, http.Handler, string, string, *generationProject) {
	t.Helper()
	t.Setenv("GENERATION_WORKER_TOKEN", "worker-secret")
	t.Setenv("ARK_API_KEY", "test-key")
	t.Setenv("ARK_MODEL", "test-model")
	t.Setenv("GENERATION_ALLOWED_USERS", "creator")
	app, handler := testApp(t)
	token := account(t, handler, "creator")
	uid := app.store.tokens[token].UID
	assertCredits(t, app.store, uid, 0)
	order, err := app.store.reserveTopup(uid, 50)
	if err != nil {
		t.Fatal(err)
	}
	if err = app.store.settleTopup(order.ID, map[string]string{"trxstatus": "0000", "trxcode": "VSP501", "trxamt": "5000", "trxid": "fixture-payment"}); err != nil {
		t.Fatal(err)
	}
	project := newGenerationProject("pet")
	project.Draft.Name = "测试角色"
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	generationDecode(t, generationWorkerCall(handler, "claim", "", "", nil), 200, nil)
	return app, handler, token, uid, project
}

func generationSubmit(t *testing.T, handler http.Handler, token, id string, count int) *generationProject {
	t.Helper()
	input := generationRequest{Kind: "rewrite", State: "sleeping", Count: count, Idempotency: id}
	var quote struct {
		Quote string `json:"quote"`
	}
	generationDecode(t, generationCall(t, handler, token, "estimate", input), 200, &quote)
	input.Quote = quote.Quote
	var project generationProject
	generationDecode(t, generationCall(t, handler, token, "submit", input), 200, &project)
	return &project
}

func TestResearchTracePersistsOnFailure(t *testing.T) {
	app, handler, token, uid, project := generationSetup(t)
	project.Jobs = []*generationJob{{ID: "job", Request: generationRequest{Kind: "research"}, Status: "running", Lease: "test-lease", Until: time.Now().Add(time.Minute)}}
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	query := "?" + url.Values{"uid": {uid}, "character": {"pet"}, "job": {"job"}}.Encode()
	reply := "unparseable"
	trace := generationResearchTrace{Queries: []string{"角色 作品"}, Reply: &reply}
	update := map[string]any{"researchTrace": trace}
	generationDecode(t, generationWorkerCall(handler, "update", query, "bad-lease", update), 409, nil)
	generationDecode(t, generationWorkerCall(handler, "update", query, "test-lease", map[string]any{"researchTrace": generationResearchTrace{UserInput: strings.Repeat("a", 80001)}}), 400, nil)
	generationDecode(t, generationWorkerCall(handler, "update", query, "test-lease", update), 200, nil)
	generationDecode(t, generationWorkerCall(handler, "update", query, "test-lease", map[string]string{"status": "failed", "error": "invalid JSON"}), 200, nil)
	generationDecode(t, call(handler, "GET", "/api/generation/project?character=pet", token, nil), 200, &project)
	job := project.Jobs[0]
	if job.ResearchTrace == nil || job.ResearchTrace.Reply == nil || *job.ResearchTrace.Reply != reply || job.Text != "" || job.Status != "failed" {
		t.Fatal("lost failure trace or promoted diagnostics to output")
	}
}

func TestRewriteRequiresSearch(t *testing.T) {
	_, handler, token, _, _ := generationSetup(t)
	settings := generationTaskSettings(map[string]string{"ARK_API_KEY": "test-search-key"}, "rewrite", "")
	if settings["ARK_API_KEY"] != "test-search-key" {
		t.Fatal("rewrite worker missing search credentials")
	}
	t.Setenv("ARK_API_KEY", "")
	input := generationRequest{Kind: "rewrite", State: "sleeping", Count: 1, Idempotency: "requires-search"}
	for _, op := range []string{"estimate", "submit"} {
		generationDecode(t, generationCall(t, handler, token, op, input), 503, nil)
	}
}

func TestGenerationRevisionIsolationAndUploads(t *testing.T) {
	_, handler, token, _, project := generationSetup(t)
	other := account(t, handler, "other")
	var isolated generationProject
	generationDecode(t, call(handler, "GET", "/api/generation/project?character=pet", other, nil), 200, &isolated)
	if isolated.Draft.Name != "" {
		t.Fatal("draft leaked across accounts")
	}
	project.Draft.Profile = "人物资料"
	data, _ := json.Marshal(map[string]any{"rev": 0, "draft": project.Draft})
	generationDecode(t, call(handler, "PUT", "/api/generation/project?character=pet", token, data), 200, nil)
	generationDecode(t, call(handler, "PUT", "/api/generation/project?character=pet", token, data), 412, nil)
	generationDecode(t, call(handler, "POST", "/api/generation/upload?character=pet&name=bad.png", token, []byte("not an image")), 400, nil)
	frame := image.NewRGBA(image.Rect(0, 0, 2, 2))
	frame.Set(0, 0, color.RGBA{R: 255, A: 255})
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, frame); err != nil {
		t.Fatal(err)
	}
	var asset generationAsset
	generationDecode(t, call(handler, "POST", "/api/generation/upload?character=pet&name=frame.png", token, imageData.Bytes()), 201, &asset)
	generationDecode(t, call(handler, "GET", "/api/generation/asset?character=pet&id="+asset.ID, other, nil), 404, nil)
	response := call(handler, "GET", "/api/generation/asset?character=pet&id="+asset.ID, token, nil)
	if response.Code != 200 || !bytes.Equal(response.Body.Bytes(), imageData.Bytes()) {
		t.Fatal("asset bytes changed")
	}
	if response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("private asset cached")
	}
	project.Draft.Base = asset.ID
	data, _ = json.Marshal(map[string]any{"rev": 1, "draft": project.Draft})
	generationDecode(t, call(handler, "PUT", "/api/generation/project?character=pet", token, data), 200, nil)
	generationDecode(t, call(handler, "DELETE", "/api/generation/asset?character=pet&id="+asset.ID, token, nil), 409, nil)
	generationDecode(t, call(handler, "GET", "/api/generation/project?character=..", token, nil), 400, nil)
}

func TestGenerationPrepareValidationAndSelection(t *testing.T) {
	app, handler, token, uid, project := generationSetup(t)
	t.Setenv("IMAGE_PROVIDER", "aliyun")
	t.Setenv("DASHSCOPE_API_KEY", "test-ali-key")
	project.Assets["original"] = generationAsset{ID: "original", MIME: "image/png"}
	project.Assets["prepared"] = generationAsset{ID: "prepared", MIME: "image/png"}
	project.Draft.Reference = "original"
	project.Draft.CharacterBrief = "无耳朵的机器人"
	project.Draft.Constraints = "不使用桌椅"
	project.Draft.Subject = "右侧角色"
	project.Draft.PrepareStyle = "chibi"
	project.Draft.Name = ""
	settings, err := app.generationSettings()
	if err != nil {
		t.Fatal(err)
	}
	models := generationModels(settings)
	if err := validateGenerationDraft(project, project.Draft, models); err != nil {
		t.Fatal(err)
	}
	if _, err := generationEstimate(project, generationRequest{Kind: "rewrite", State: "alert", Count: 1}); err == nil {
		t.Fatal("online character research requires a name")
	}
	input := generationRequest{Kind: "prepare", Target: "base", Count: 1, Idempotency: "prepare-once"}
	if cost, err := generationEstimate(project, input); err != nil || cost != 52 {
		t.Fatalf("prepare without image prompt: cost %d, error %v", cost, err)
	}
	for _, field := range []string{"reference", "subject", "brief", "constraints", "style"} {
		invalid := project.Draft
		switch field {
		case "reference":
			invalid.Reference = "another-project-asset"
		case "style":
			invalid.PrepareStyle = "unknown"
		case "subject":
			invalid.Subject = strings.Repeat("x", 1201)
		case "brief":
			invalid.CharacterBrief = strings.Repeat("x", 18001)
		case "constraints":
			invalid.Constraints = strings.Repeat("x", 6001)
		}
		if validateGenerationDraft(project, invalid, models) == nil {
			t.Fatalf("accepted invalid %s", field)
		}
	}
	invalidRequest := input
	invalidRequest.Target = "working:first"
	if _, err := generationEstimate(project, invalidRequest); err == nil {
		t.Fatal("prepare accepted a non-base target")
	}
	missing := newGenerationProject("pet")
	if _, err := generationEstimate(missing, input); err == nil {
		t.Fatal("prepare accepted a missing reference")
	}
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	var quote struct {
		Quote string `json:"quote"`
	}
	generationDecode(t, generationCall(t, handler, token, "estimate", input), 200, &quote)
	input.Quote = quote.Quote
	generationDecode(t, generationCall(t, handler, token, "submit", input), 200, &project)
	job := project.Jobs[0]
	if job.Models["image"] != "qwen-image-3.0-pro" || job.CreditCost != 6 || job.Estimate != 52 {
		t.Fatal("prepare must use Bailian at the 2K reference price")
	}
	var preview map[string]string
	generationDecode(t, generationCall(t, handler, token, "prompt-preview", map[string]any{"draft": project.Draft}), 200, &preview)
	if job.Snapshot.PrepareStyle != "chibi" || !strings.Contains(job.ImagePrompt, "Q 版") || job.ImagePrompt != preview["prepare"] || strings.Contains(preview["image"], "基准图风格") {
		t.Fatal("style must match the preview and the submitted reference job only")
	}
	if job.Snapshot.Reference != "original" || job.Snapshot.CharacterBrief != "无耳朵的机器人" {
		t.Fatal("prepare snapshot lost original or user description")
	}
	var claim struct {
		UID       string        `json:"uid"`
		Character string        `json:"character"`
		Lease     string        `json:"lease"`
		Job       generationJob `json:"job"`
	}
	generationDecode(t, generationWorkerCall(handler, "claim", "", "", nil), 200, &claim)
	if claim.Job.ID != job.ID || claim.Job.Request.Kind != "prepare" {
		t.Fatal("worker did not claim the prepare task")
	}
	query := "?" + url.Values{"uid": {claim.UID}, "character": {claim.Character}, "job": {claim.Job.ID}}.Encode()
	generationDecode(t, generationWorkerCall(handler, "update", query, claim.Lease, map[string]string{"status": "succeeded"}), 400, nil)
	generationDecode(t, generationWorkerCall(handler, "update", query, claim.Lease, map[string]string{"status": "succeeded", "output": "prepared"}), 200, nil)
	generationDecode(t, call(handler, "GET", "/api/generation/project?character=pet", token, nil), 200, &project)
	if project.Jobs[0].Status != "succeeded" {
		t.Fatal("worker completion was not persisted")
	}
	generationDecode(t, generationCall(t, handler, token, "select", map[string]any{"id": job.ID, "key": "base:image", "rev": project.Rev + 1}), 412, nil)
	generationDecode(t, generationCall(t, handler, token, "select", map[string]any{"id": job.ID, "key": "base:image", "rev": project.Rev}), 200, &project)
	if project.Draft.Base != "prepared" || project.Draft.Reference != "original" || project.Selected["base:image"] != job.ID {
		t.Fatal("selection must update base while preserving original")
	}
	workerSettings := generationTaskSettings(map[string]string{"PACKY_API_KEY": "packy", "DASHSCOPE_API_KEY": "ali", "ARK_API_KEY": "ark", "MINIMAX_API_KEY": "video"}, "prepare", job.Models["image"])
	if workerSettings["PACKY_API_KEY"] != "" || workerSettings["DASHSCOPE_API_KEY"] != "ali" || workerSettings["ARK_API_KEY"] != "" || workerSettings["MINIMAX_API_KEY"] != "" {
		t.Fatal("prepare worker credentials must be limited to Bailian")
	}
}

func TestGenerationPackyAvailabilityPricingAndSnapshot(t *testing.T) {
	t.Setenv("IMAGE_PROVIDER", "packy")
	app, handler, token, uid, project := generationSetup(t)
	t.Setenv("PACKY_API_KEY", "")
	t.Setenv("DASHSCOPE_API_KEY", "voice-only-key")
	project.Draft.ImagePrompt = "全身机器人"
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	input := generationRequest{Kind: "image", Target: "base", Count: 2, Idempotency: "packy-images"}
	var quote struct {
		Quote      string `json:"quote"`
		CreditCost int    `json:"creditCost"`
	}
	generationDecode(t, generationCall(t, handler, token, "estimate", input), 200, &quote)
	if quote.CreditCost != 2 {
		t.Fatal("two images must cost two credits", quote)
	}
	input.Quote = quote.Quote
	generationDecode(t, generationCall(t, handler, token, "submit", input), 503, nil)
	assertCredits(t, app.store, uid, 500)
	t.Setenv("PACKY_API_KEY", "packy-image-key")
	t.Setenv("DASHSCOPE_API_KEY", "")
	var status struct {
		Providers map[string]bool `json:"providers"`
	}
	generationDecode(t, call(handler, "GET", "/api/generation/status", token, nil), 200, &status)
	if !status.Providers["image"] || status.Providers["speech"] || status.Providers["clone"] {
		t.Fatal("image and voice availability must be independent")
	}
	generationDecode(t, generationCall(t, handler, token, "submit", input), 200, &project)
	assertCredits(t, app.store, uid, 498)
	for _, job := range project.Jobs {
		if job.Models["image"] != "gpt-image-2.6-flare" || job.Estimate != 10 || job.CreditCost != 1 {
			t.Fatal("image model or price snapshot incorrect")
		}
	}
	t.Setenv("IMAGE_PROVIDER", "aliyun")
	t.Setenv("PACKY_IMAGE_MODEL", "gpt-image-2.6-sunburst")
	var claim struct {
		Job      generationJob     `json:"job"`
		Settings map[string]string `json:"settings"`
	}
	generationDecode(t, generationWorkerCall(handler, "claim", "", "", nil), 200, &claim)
	if claim.Job.Models["image"] != "gpt-image-2.6-flare" || claim.Settings["PACKY_API_KEY"] != "packy-image-key" || claim.Settings["DASHSCOPE_API_KEY"] != "" {
		t.Fatal("claim must preserve the submitted model and isolate Packy credentials")
	}
}

func TestGenerationBudgetIdempotencyAndQuote(t *testing.T) {
	app, handler, token, uid, _ := generationSetup(t)
	project := generationSubmit(t, handler, token, "once", 3)
	if len(project.Jobs) != 3 || generationReserved(project) != 60 {
		t.Fatal("incorrect reservation")
	}
	generationDecode(t, generationCall(t, handler, token, "submit", project.Jobs[0].Request), 200, &project)
	if len(project.Jobs) != 3 {
		t.Fatal("duplicate paid jobs")
	}
	project.Draft.Budget = 60
	project.Draft.Profile = "changed"
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	stale := project.Jobs[0].Request
	stale.Idempotency = "new"
	stale.Count = 1
	generationDecode(t, generationCall(t, handler, token, "submit", stale), 409, nil)
	var quote struct {
		Quote string `json:"quote"`
	}
	generationDecode(t, generationCall(t, handler, token, "estimate", stale), 200, &quote)
	stale.Quote = quote.Quote
	generationDecode(t, generationCall(t, handler, token, "submit", stale), 200, &project)
	generationDecode(t, generationCall(t, handler, token, "cancel", map[string]string{"id": project.Jobs[0].ID}), 200, &project)
	if generationReserved(project) != 60 {
		t.Fatal("queued cancellation did not release reservation")
	}
	project.Jobs[1].Status = "failed"
	project.Jobs[1].Billing = "uncertain"
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	generationDecode(t, generationCall(t, handler, token, "remove", map[string]string{"id": project.Jobs[1].ID}), 200, &project)
	if project.ArchivedCost != 20 || generationReserved(project) != 60 {
		t.Fatal("deleting history bypassed budget")
	}
}

func TestGenerationRegisteredAccountAccess(t *testing.T) {
	_, handler, token, _, _ := generationSetup(t)
	t.Setenv("GENERATION_ALLOWED_USERS", "")
	generationSubmit(t, handler, token, "registered", 1)
	generationDecode(t, generationCall(t, handler, token, "estimate", generationRequest{Kind: "design", Count: 1}), 400, nil)
	generationDecode(t, call(handler, "GET", "/api/generation/project?character=pet", token, nil), 200, nil)
}

func TestGenerationDeletedHistoryKeepsIdempotency(t *testing.T) {
	app, handler, token, uid, _ := generationSetup(t)
	project := generationSubmit(t, handler, token, "deleted-submission", 1)
	original := project.Jobs[0].Request
	generationDecode(t, generationCall(t, handler, token, "cancel", map[string]string{"id": project.Jobs[0].ID}), 200, &project)
	generationDecode(t, generationCall(t, handler, token, "remove", map[string]string{"id": project.Jobs[0].ID}), 200, &project)
	if len(project.Jobs) != 0 {
		t.Fatal("cancelled history was not removed")
	}
	generationDecode(t, generationCall(t, handler, token, "submit", original), 200, &project)
	if len(project.Jobs) != 0 {
		t.Fatal("deleted submission was charged again")
	}
	stored, err := app.loadGeneration(uid, "pet")
	if err != nil || !stored.Submissions[original.Idempotency] {
		t.Fatal("idempotency ledger was not persisted", err)
	}
}

func TestGenerationWorkerRecoveryAndSignedMedia(t *testing.T) {
	app, handler, token, uid, _ := generationSetup(t)
	generationSubmit(t, handler, token, "job", 1)
	var claim struct {
		UID       string        `json:"uid"`
		Character string        `json:"character"`
		Lease     string        `json:"lease"`
		Job       generationJob `json:"job"`
	}
	generationDecode(t, generationWorkerCall(handler, "claim", "", "", nil), 200, &claim)
	query := "?" + url.Values{"uid": {claim.UID}, "character": {claim.Character}, "job": {claim.Job.ID}}.Encode()
	generationDecode(t, generationWorkerCall(handler, "update", query, "wrong", map[string]string{"phase": "submitting"}), 409, nil)
	generationDecode(t, generationWorkerCall(handler, "update", query, claim.Lease, map[string]string{"phase": "submitting"}), 200, nil)
	project, err := app.loadGeneration(uid, "pet")
	if err != nil {
		t.Fatal(err)
	}
	project.Jobs[0].Until = time.Now().Add(-time.Second)
	if err = app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	generationDecode(t, generationWorkerCall(handler, "claim", "", "", nil), 200, nil)
	project, _ = app.loadGeneration(uid, "pet")
	if project.Jobs[0].Status != "needs_review" {
		t.Fatal("uncertain paid request was retried")
	}
	project.Jobs[0].Status = "running"
	project.Jobs[0].RemoteID = "remote-123"
	if err = app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	generationDecode(t, generationWorkerCall(handler, "claim", "", "", nil), 200, &claim)
	if claim.Job.RemoteID != "remote-123" || claim.Lease == "" {
		t.Fatal("remote job did not resume")
	}
	generationDecode(t, generationWorkerCall(handler, "update", query, claim.Lease, map[string]string{"status": "succeeded"}), 400, nil)
	generationDecode(t, generationWorkerCall(handler, "update", query, claim.Lease, map[string]string{"status": "succeeded", "text": `{"actions":{}}`}), 200, nil)
	assetID := "asset123"
	assetDir := filepath.Join(app.generationPath(uid, "pet"), "assets")
	if err = os.MkdirAll(assetDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(assetDir, assetID), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	project, _ = app.loadGeneration(uid, "pet")
	project.Assets[assetID] = generationAsset{ID: assetID, Name: "private.wav", MIME: "audio/wav"}
	if err = app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	expires := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	value := uid + "/pet/" + assetID + "/" + expires
	mediaQuery := url.Values{"uid": {uid}, "character": {"pet"}, "id": {assetID}, "expires": {expires}, "signature": {generationSignature(value)}}
	response := call(handler, "GET", "/api/generation/media?"+mediaQuery.Encode(), "", nil)
	if response.Code != 200 || response.Body.String() != "private" {
		t.Fatal("signed media unavailable", response.Code)
	}
	mediaQuery.Set("character", "other")
	generationDecode(t, call(handler, "GET", "/api/generation/media?"+mediaQuery.Encode(), "", nil), 403, nil)
}

func TestGenerationPublicationValidatesAllStatesAndRevision(t *testing.T) {
	app, handler, token, uid, project := generationSetup(t)
	config := map[string]any{"customCharacters": []any{map[string]any{"id": "pet", "name": "old", "sleeping": "", "working": "", "alert": ""}}}
	rev, err := app.store.SaveConfig(uid, config, "")
	if err != nil {
		t.Fatal(err)
	}
	assetDir := filepath.Join(app.generationPath(uid, "pet"), "assets")
	if err = os.MkdirAll(assetDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(assetDir, "gif"), []byte("GIF89a"), 0600); err != nil {
		t.Fatal(err)
	}
	project.Assets["gif"] = generationAsset{ID: "gif", Name: "out.gif", MIME: "image/gif", Size: 6}
	for _, state := range STATESForTest() {
		job := &generationJob{ID: state, Request: generationRequest{Kind: "video", State: state}, Status: "succeeded", Output: "gif"}
		project.Jobs = append(project.Jobs, job)
		project.Selected[state+":video"] = job.ID
	}
	delete(project.Selected, "alert:video")
	if err = app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	generationDecode(t, generationCall(t, handler, token, "publish", map[string]string{"rev": rev}), 400, nil)
	manifest, _ := app.store.Manifest(uid)
	if len(manifest) != 0 {
		t.Fatal("invalid publication wrote sync files")
	}
	project.Selected["alert:video"] = "alert"
	if err := os.WriteFile(filepath.Join(assetDir, "voice"), []byte("sound"), 0600); err != nil {
		t.Fatal(err)
	}
	project.Assets["voice"] = generationAsset{ID: "voice", Name: "welcome.wav", MIME: "audio/wav", Size: 5}
	project.Jobs = append(project.Jobs, &generationJob{ID: "online-voice", Request: generationRequest{Kind: "speech", State: "welcome"}, Status: "succeeded", Output: "voice"})
	project.Selected["welcome:speech"] = "online-voice"
	if err = app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	generationDecode(t, generationCall(t, handler, token, "publish", map[string]string{"rev": "stale"}), 412, nil)
	generationDecode(t, generationCall(t, handler, token, "publish", map[string]string{"rev": rev}), 200, nil)
	config, _, err = app.store.LoadConfig(uid)
	if err != nil {
		t.Fatal(err)
	}
	character := config["customCharacters"].([]any)[0].(map[string]any)
	if !strings.HasPrefix(character["alert"].(string), "gen_pet_alert_") {
		t.Fatal("published config missing animation")
	}
	if voices := config["stateAudio"].(map[string]any)["pet"].(map[string]any); voices["welcome"] != "gen_pet_welcome_voice/桌宠上线.wav" {
		t.Fatal("welcome speech missing from published character", voices)
	}
	generationDecode(t, generationCall(t, handler, token, "remove", map[string]string{"id": "alert"}), 409, nil)
}

func STATESForTest() []string { return []string{"sleeping", "working", "alert"} }

func TestGenerationClaimConsumesBodyBeforeLargeResponse(t *testing.T) {
	app, handler, token, uid, project := generationSetup(t)
	project.Draft.Profile = strings.Repeat("角色资料", 400)
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	generationSubmit(t, handler, token, "claim-body-test", 1)
	invalid := httptest.NewRequest("POST", "/api/generation/worker/claim", strings.NewReader("{} {}"))
	invalid.Header.Set("Authorization", "Bearer worker-secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, invalid)
	generationDecode(t, response, 400, nil)
	project, err := app.loadGeneration(uid, "pet")
	if err != nil || project.Jobs[0].Status != "queued" {
		t.Fatal("malformed claim consumed a task", err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	request, err := http.NewRequest("POST", server.URL+"/api/generation/worker/claim", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	request.Close = true
	request.Header.Set("Authorization", "Bearer worker-secret")
	result, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer result.Body.Close()
	data, err := io.ReadAll(result.Body)
	if err != nil || result.StatusCode != 200 || len(data) < 4096 || !json.Valid(data) {
		t.Fatalf("incomplete claim response: status=%d bytes=%d error=%v", result.StatusCode, len(data), err)
	}
}

func TestBaseRegionQuote(t *testing.T) {
	app, handler, token, uid, project := generationSetup(t)
	project.Draft.Base = "base"
	project.Assets["base"] = generationAsset{ID: "base", MIME: "image/png"}
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	input := generationRequest{Kind: "image", Target: "base", Source: "base", Count: 1, Instruction: "围巾改为红色", Region: &editRegion{10, 20, 3000, 6000}}
	estimate := func() string {
		var out struct{ Quote, ImagePrompt string }
		generationDecode(t, generationCall(t, handler, token, "estimate", input), 200, &out)
		if !strings.Contains(out.ImagePrompt, input.Instruction) {
			t.Fatal(out.ImagePrompt)
		}
		return out.Quote
	}
	first := estimate()
	input.Region.Right++
	if first == estimate() {
		t.Fatal("selection missing from quote")
	}
	input.Source = "old"
	generationDecode(t, generationCall(t, handler, token, "estimate", input), 400, nil)
	input.Source = "base"
	input.Region.Left = input.Region.Right
	generationDecode(t, generationCall(t, handler, token, "estimate", input), 400, nil)
}

func TestDrawRequiresChosenFramesAndUsesSidePrompt(t *testing.T) {
	p := newGenerationProject("pet")
	p.Draft.Base = "base"
	p.Assets["base"] = generationAsset{MIME: "image/png"}
	for state, a := range p.Draft.Actions {
		a.VideoMode, a.Prompt = "references", "循环"
		a.FirstPrompt, a.LastPrompt = "睁眼起身", "闭眼坐好"
		r := generationRequest{Kind: "video", State: state, Count: 3}
		for _, tc := range []struct {
			first, last string
			linked, ok  bool
		}{
			{"", "", true, false}, {"first", "", true, true}, {"first", "", false, false}, {"first", "last", false, true},
		} {
			a.First, a.Last, a.Linked = tc.first, tc.last, tc.linked
			p.Draft.Actions[state] = a
			_, err := generationEstimate(p, r)
			if (err == nil) != tc.ok {
				t.Fatalf("%s %+v: %v", state, tc, err)
			}
		}
		for side, want := range map[string]string{"first": a.FirstPrompt, "last": a.LastPrompt} {
			req := generationRequest{Kind: "image", Target: state + ":" + side, Count: 2}
			if _, err := generationEstimate(p, req); err != nil {
				t.Fatal(err)
			}
			prompt := imageJobPrompt(p.Draft, req)
			if strings.Contains(prompt, a.FirstPrompt) != (side == "first") || !strings.Contains(prompt, want) {
				t.Fatalf("wrong %s prompt: %s", side, prompt)
			}
		}
	}
}

func TestAdoptedAnimationEvidence(t *testing.T) {
	const source = "https://example.org/work"
	draft := generationDraft{Name: "满穗", Work: "饿殍 明末千里行", Profile: "满穗是《饿殍：明末千里行》的女主角。另有《其他作品》。", Sources: source}
	text, _ := json.Marshal(map[string]string{"profile": draft.Profile, "sources": source})
	prev := &generationJob{Request: generationRequest{Kind: "research"}, Snapshot: generationDraft{Name: "满穗", Work: "饿殍 明末万里行"}, Status: "succeeded", Text: string(text), ResearchTrace: &generationResearchTrace{UserInput: `{"searchEvidence":[{"id":"S2","url":"https://example.org/work","excerpt":"角色资料"},{"id":"S3","url":"https://example.org/other","excerpt":"未采纳"}]}`}}
	project := &generationProject{Jobs: []*generationJob{prev}}
	job := &generationJob{Request: generationRequest{Kind: "rewrite", Target: "prompt"}, Snapshot: draft}
	rows := adoptedPromptEvidence(project, job)
	if len(rows) != 1 || rows[0].ID != "P1" || rows[0].URL != source {
		t.Fatalf("wrong dossier references: %+v", rows)
	}
	for _, change := range []func(*generationDraft){func(d *generationDraft) { d.Work = "其他作品" }, func(d *generationDraft) { d.Name = "新角色" }, func(d *generationDraft) { d.Profile = "自行填写" }, func(d *generationDraft) { d.Sources = "" }} {
		job.Snapshot = draft
		change(&job.Snapshot)
		if len(adoptedPromptEvidence(project, job)) != 0 {
			t.Fatal("accepted unrelated or altered dossier")
		}
	}
}

func TestVoicePreviewLifecycle(t *testing.T) {
	app, handler, token, uid, project := generationSetup(t)
	t.Setenv("DASHSCOPE_API_KEY", "test-voice")
	project.Draft.Consent, project.Draft.VoiceSample = true, "sample"
	project.Draft.Actions["welcome"] = generationAction{Text: "我的上线词", SpokenText: "  我的读音  ", Speed: 1.3}
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	balance, err := app.store.creditBalance(uid)
	if err != nil {
		t.Fatal(err)
	}
	submit := func(kind, source, key string, cost int) {
		t.Helper()
		input := generationRequest{Kind: kind, Source: source, Count: 1, Idempotency: key}
		var quote struct {
			Quote      string
			CreditCost int
		}
		generationDecode(t, generationCall(t, handler, token, "estimate", input), 200, &quote)
		if quote.CreditCost != cost {
			t.Fatalf("quoted %d, want %d", quote.CreditCost, cost)
		}
		input.Quote = quote.Quote
		for i := 0; i < 2; i++ {
			generationDecode(t, generationCall(t, handler, token, "submit", input), 200, &project)
		}
	}
	submit("clone", "", "cancel-bundle", 6)
	if len(project.Jobs) != 5 {
		t.Fatal("duplicate bundle", len(project.Jobs))
	}
	generationDecode(t, generationCall(t, handler, token, "cancel", map[string]string{"id": project.Jobs[0].ID}), 200, &project)
	if got, err := app.store.creditBalance(uid); err != nil || got != balance {
		t.Fatalf("cancelled bundle balance %d, want %d: %v", got, balance, err)
	}
	submit("clone", "", "preview-bundle", 6)
	parent := project.Jobs[5]
	for _, j := range project.Jobs[6:] {
		if j.Status != "waiting_voice" || j.PreviewOf != parent.ID {
			t.Fatal("incorrect preview dependency", j.ID)
		}
	}
	var claim struct {
		Job   generationJob
		Lease string
	}
	update := func(id string, fields map[string]string) {
		t.Helper()
		generationDecode(t, generationWorkerCall(handler, "claim", "", "", nil), 200, &claim)
		if claim.Job.ID != id {
			t.Fatalf("claimed %q, expected %q", claim.Job.ID, id)
		}
		q := "?" + url.Values{"uid": {uid}, "character": {"pet"}, "job": {id}}.Encode()
		generationDecode(t, generationWorkerCall(handler, "update", q, claim.Lease, fields), 200, nil)
	}
	update(parent.ID, map[string]string{"status": "succeeded", "voiceId": "new-voice"})
	project, err = app.loadGeneration(uid, "pet")
	if err != nil {
		t.Fatal(err)
	}
	for i, state := range voiceScenes {
		j := project.Jobs[6+i]
		a := j.Snapshot.Actions[state]
		if j.Request.State != state || j.Status != "queued" || j.Snapshot.VoiceID != "new-voice" {
			t.Fatalf("bad queued preview %s", state)
		}
		if state == "welcome" {
			if a.Text != "我的上线词" || a.SpokenText != "我的读音" || a.Speed != 1.3 {
				t.Fatal("custom line changed", a)
			}
		} else if a.Text != sampleLines[state] || a.Speed != 1 {
			t.Fatal("missing fallback", state)
		}
	}
	project.Assets["audio"] = generationAsset{ID: "audio", MIME: "audio/wav", Name: "demo.wav"}
	if err = app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	update(project.Jobs[6].ID, map[string]string{"status": "failed", "error": "one preview failed"})
	update(project.Jobs[7].ID, map[string]string{"status": "succeeded", "output": "audio"})
	generationDecode(t, generationCall(t, handler, token, "select", map[string]string{"id": project.Jobs[7].ID, "key": "sleeping:speech"}), 200, &project)
	submit("previews", parent.ID, "existing-voice", 4)
	if len(project.Jobs) != 14 || project.Jobs[13].Status != "queued" || project.Jobs[13].Snapshot.VoiceID != "new-voice" {
		t.Fatal("existing voice batch missing or duplicated")
	}
}
