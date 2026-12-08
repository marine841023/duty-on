package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderEncryptionAndKeyLifecycle(t *testing.T) {
	t.Setenv("PROVIDER_MASTER_KEY_FILE", "")
	t.Setenv("ARK_API_KEY", "environment-key")
	app, _ := testApp(t)
	secret := "database-test-secret"
	if err := app.store.saveProvider("ark", providerUpdate{Values: map[string]string{"ARK_API_KEY": secret, "ARK_MODEL": "test-model"}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(app.store.providerDBPath())
	if err != nil || bytes.Contains(data, []byte(secret)) || bytes.Contains(data, []byte("test-model")) {
		t.Fatal("database must encrypt all provider fields")
	}
	reopened, err := OpenStore(app.store.dir)
	if err != nil {
		t.Fatal(err)
	}
	document, err := reopened.loadProviderDocument()
	if err != nil || providerValues(document)["ARK_API_KEY"] != secret {
		t.Fatal("encrypted settings did not survive reopening")
	}
	if err = reopened.saveProvider("ark", providerUpdate{Rev: 0}); !errors.Is(err, errProviderConflict) {
		t.Fatal("stale revision must be rejected")
	}
	if err = reopened.saveProvider("ark", providerUpdate{Rev: 1, Values: map[string]string{"ARK_API_KEY": ""}}); err != nil {
		t.Fatal(err)
	}
	document, _ = reopened.loadProviderDocument()
	if providerValues(document)["ARK_API_KEY"] != secret {
		t.Fatal("empty key input must preserve saved key")
	}
	if err = reopened.saveProvider("ark", providerUpdate{Rev: 2, ClearKey: true}); err != nil {
		t.Fatal(err)
	}
	document, _ = reopened.loadProviderDocument()
	if providerValues(document)["ARK_API_KEY"] != "" {
		t.Fatal("clearing the database key must override environment fallback")
	}
	keyPath := filepath.Join(app.store.dir, "secrets", "provider.key")
	original, _ := os.ReadFile(keyPath)
	if err = os.WriteFile(keyPath, bytes.Repeat([]byte{42}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.loadProviderDocument(); err == nil {
		t.Fatal("wrong encryption key accepted")
	}
	if err = os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if err = reopened.saveProvider("ark", providerUpdate{Rev: 3}); err == nil {
		t.Fatal("missing master key must not be silently replaced")
	}
	if err = os.WriteFile(keyPath, original, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestProviderAuthorizationAndTaskIsolation(t *testing.T) {
	t.Setenv("PROVIDER_MASTER_KEY_FILE", "")
	t.Setenv("GENERATION_ADMIN_USERS", "creator")
	app, handler, token, uid, _ := generationSetup(t)
	other := account(t, handler, "visitor")
	for _, method := range []string{"GET", "PUT"} {
		generationDecode(t, call(handler, method, "/api/admin/providers", other, nil), 403, nil)
	}
	generationDecode(t, call(handler, "POST", "/api/admin/providers/test?provider=ark", other, nil), 403, nil)
	secret := "private-ark-key"
	input, _ := json.Marshal(providerUpdate{Values: map[string]string{"ARK_API_KEY": secret, "ARK_MODEL": "database-model"}})
	generationDecode(t, call(handler, "PUT", "/api/admin/providers?provider=ark", token, input), 200, nil)
	if err := app.store.saveProvider("minimax", providerUpdate{Rev: 1, Values: map[string]string{"MINIMAX_API_KEY": "unrelated-video-secret"}}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/admin/providers", "/api/generation/status"} {
		response := call(handler, "GET", path, token, nil)
		generationDecode(t, response, 200, nil)
		if strings.Contains(response.Body.String(), secret) || strings.Contains(response.Body.String(), "unrelated-video-secret") {
			t.Fatal("browser API exposed a provider key")
		}
	}
	t.Setenv("ARK_API_KEY", "")
	project := generationSubmit(t, handler, token, "database-only", 1)
	if project.Jobs[0].Models["text"] != "database-model" {
		t.Fatal("job did not use database model")
	}
	claim := generationWorkerCall(handler, "claim", "", "", nil)
	generationDecode(t, claim, 200, nil)
	if !strings.Contains(claim.Body.String(), secret) || strings.Contains(claim.Body.String(), "unrelated-video-secret") {
		t.Fatal("worker did not receive only the relevant provider credentials")
	}
	data, err := app.store.readGenerationProject(uid, "pet")
	if err != nil || bytes.Contains(data, []byte(secret)) {
		t.Fatal("project snapshot must not persist provider credentials", err)
	}
	if len(generationTaskSettings(map[string]string{"MINIMAX_API_KEY": "secret"}, "process", "")) != 0 {
		t.Fatal("local processing must not receive provider credentials")
	}
}

func TestPackyProviderConfigurationAndCredentialIsolation(t *testing.T) {
	t.Setenv("IMAGE_PROVIDER", "packy")
	t.Setenv("PROVIDER_MASTER_KEY_FILE", "")
	t.Setenv("GENERATION_ADMIN_USERS", "creator")
	app, handler, token, _, _ := generationSetup(t)
	secret := "private-packy-key"
	input, _ := json.Marshal(providerUpdate{Values: map[string]string{"PACKY_API_KEY": secret}})
	generationDecode(t, call(handler, "PUT", "/api/admin/providers?provider=packy", token, input), 200, nil)
	data, err := os.ReadFile(app.store.providerDBPath())
	if err != nil || bytes.Contains(data, []byte(secret)) {
		t.Fatal("Packy credentials must be encrypted", err)
	}
	for _, path := range []string{"/api/admin/providers", "/api/generation/status"} {
		response := call(handler, "GET", path, token, nil)
		generationDecode(t, response, 200, nil)
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("browser API exposed Packy credentials")
		}
	}
	settings, err := app.generationSettings()
	if err != nil || settings["PACKY_API_KEY"] != secret || generationModels(settings)["image"] != "gpt-image-2.6-flare" {
		t.Fatal("Packy defaults or saved key missing", err)
	}
	settings["DASHSCOPE_API_KEY"] = "private-voice-key"
	for _, kind := range []string{"prepare", "image", "clone", "speech", "video", "rewrite", "process"} {
		worker := generationTaskSettings(settings, kind, generationModels(settings)["image"])
		imageTask := kind == "prepare" || kind == "image"
		if (worker["PACKY_API_KEY"] == secret) != imageTask {
			t.Fatalf("incorrect Packy credential isolation for %s", kind)
		}
		if imageTask && worker["DASHSCOPE_API_KEY"] != "" {
			t.Fatal("image task received voice credentials")
		}
	}
	if err := app.store.saveProvider("packy", providerUpdate{Rev: 1, ClearKey: true}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACKY_API_KEY", "environment-key")
	settings, err = app.generationSettings()
	if err != nil || settings["PACKY_API_KEY"] != "" {
		t.Fatal("cleared Packy key must disable the environment fallback", err)
	}
}

func TestPackyProviderValidation(t *testing.T) {
	for _, base := range []string{"https://slb-v1.api.fan", "https://slb-v1.api.fan/v1/"} {
		values := providerValues(providerDocument{Values: map[string]string{"PACKY_BASE_URL": base}})
		if err := validateProviderValues(values); err != nil {
			t.Fatal(base, err)
		}
	}
	for _, base := range []string{"http://slb-v1.api.fan", "https://api.fan.evil.example", "https://localhost", "https://127.0.0.1", "https://user:secret@slb-v1.api.fan", "https://slb-v1.api.fan:443", "https://slb-v1.api.fan?key=secret"} {
		values := providerValues(providerDocument{Values: map[string]string{"PACKY_BASE_URL": base}})
		if validateProviderValues(values) == nil {
			t.Fatal("accepted unsafe Packy base URL", base)
		}
	}
	for _, model := range []string{"gpt-image-2.6-flare", "gpt-image-2.6-sunburst", "gpt-image-2", "qwen-image-3.0"} {
		values := providerValues(providerDocument{Values: map[string]string{"PACKY_IMAGE_MODEL": model}})
		valid := model == "gpt-image-2.6-flare" || model == "gpt-image-2.6-sunburst"
		if (validateProviderValues(values) == nil) != valid {
			t.Fatal("unexpected Packy model validation", model)
		}
	}
}

func TestGenerationReferencesValidation(t *testing.T) {
	project := newGenerationProject("pet")
	project.Assets["reference"] = generationAsset{ID: "reference", MIME: "image/png"}
	action := project.Draft.Actions["working"]
	action.Prompt = "轻轻挥手后回位"
	action.References = []generationReference{{Asset: "reference", Description: "角色与服装"}}
	project.Draft.Actions["working"] = action
	if err := validateGenerationDraft(project, project.Draft, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := generationEstimate(project, generationRequest{Kind: "video", State: "working", Count: 1}); err == nil {
		t.Fatal("references alone must not authorize a new video")
	}
	action.References = append(action.References, action.References[0])
	project.Draft.Actions["working"] = action
	if err := validateGenerationDraft(project, project.Draft, nil); err == nil {
		t.Fatal("duplicate references accepted")
	}
	action.References = []generationReference{{Asset: "foreign"}}
	project.Draft.Actions["working"] = action
	if err := validateGenerationDraft(project, project.Draft, nil); err == nil {
		t.Fatal("foreign asset accepted")
	}
}

func TestGenerationVideoModelPricing(t *testing.T) {
	project := newGenerationProject("pet")
	project.Draft.Base = "base"
	action := project.Draft.Actions["working"]
	action.Prompt = "轻轻挥手后回位"
	action.First = "base"
	for index := 0; index < 9; index++ {
		action.References = append(action.References, generationReference{Asset: string(rune('a' + index))})
	}
	project.Draft.Actions["working"] = action
	for _, test := range []struct {
		model      string
		resolution string
		cost       int
	}{
		{"MiniMax-H3-Lite", "768P", 130},
		{"MiniMax-H3-Lite", "480P", 80},
		{"MiniMax-H3", "2K", 400},
		{"MiniMax-H3-Highspeed", "768P", 200},
		{"MiniMax-H3-Max", "768P", 250},
	} {
		project.Draft.Resolution = test.resolution
		cost, err := generationEstimate(project, generationRequest{Kind: "video", State: "working", Count: 2}, map[string]string{"video": test.model})
		if err != nil || cost != test.cost*2 {
			t.Fatalf("%s %s: cost=%d err=%v", test.model, test.resolution, cost, err)
		}
	}
	project.Draft.Resolution = "2K"
	if _, err := generationEstimate(project, generationRequest{Kind: "video", State: "working", Count: 1}, map[string]string{"video": "MiniMax-H3-Lite"}); err == nil {
		t.Fatal("Lite must reject 2K")
	}
}
