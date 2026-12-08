package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func assertCredits(t *testing.T, store *Store, uid string, want int) {
	t.Helper()
	got, err := store.creditBalance(uid)
	if err != nil || got != want {
		t.Fatalf("credits %d, want %d, error %v", got, want, err)
	}
}

func TestZeroBalanceCanCreateCharacterButNotSubmitAI(t *testing.T) {
	app, handler, _, _, _ := generationSetup(t)
	token := account(t, handler, "newcreator")
	uid := app.store.tokens[token].UID
	generationDecode(t, call(handler, "PUT", "/api/sync/config", token, []byte(`{"customCharacters":[{"id":"pet","name":"手动角色"}]}`)), 200, nil)
	var saved struct {
		Config struct{ CustomCharacters []struct{ ID string } }
	}
	generationDecode(t, call(handler, "GET", "/api/sync/config", token, nil), 200, &saved)
	if len(saved.Config.CustomCharacters) != 1 || saved.Config.CustomCharacters[0].ID != "pet" {
		t.Fatal("manual character not persisted")
	}
	project := newGenerationProject("pet")
	project.Draft.Name = "手动角色"
	data, err := json.Marshal(map[string]any{"rev": 0, "draft": project.Draft})
	if err != nil {
		t.Fatal(err)
	}
	generationDecode(t, call(handler, "PUT", "/api/generation/project?character=pet", token, data), 200, nil)
	input := generationRequest{Kind: "rewrite", State: "sleeping", Count: 1, Idempotency: "unfunded"}
	var quote struct {
		Quote      string
		CreditCost int
		Credits    int
	}
	generationDecode(t, generationCall(t, handler, token, "estimate", input), 200, &quote)
	if quote.Credits != 0 || quote.CreditCost <= 0 {
		t.Fatalf("unexpected quote: %+v", quote)
	}
	input.Quote = quote.Quote
	generationDecode(t, generationCall(t, handler, token, "submit", input), 402, nil)
	project, err = app.loadGeneration(uid, "pet")
	if err != nil || len(project.Jobs) != 0 {
		t.Fatal("unfunded job persisted", err)
	}
	assertCredits(t, app.store, uid, 0)
}

func TestCreditsTopupPersistenceAndIsolation(t *testing.T) {
	app, handler, token, uid, _ := generationSetup(t)
	assertCredits(t, app.store, uid, 500)
	generationSubmit(t, handler, token, "first", 3)
	assertCredits(t, app.store, uid, 494)
	store, err := OpenStore(app.store.dir)
	if err != nil {
		t.Fatal(err)
	}
	assertCredits(t, store, uid, 494)
	other := account(t, handler, "different")
	assertCredits(t, store, app.store.tokens[other].UID, 0)
	var profile struct {
		Credits int `json:"credits"`
	}
	generationDecode(t, call(handler, "GET", "/api/profile", token, nil), 200, &profile)
	if profile.Credits != 494 {
		t.Fatal("profile balance mismatch")
	}
}

func TestCreditsIdempotencyRefundAndDeletion(t *testing.T) {
	app, handler, token, uid, _ := generationSetup(t)
	project := generationSubmit(t, handler, token, "once", 1)
	request := project.Jobs[0].Request
	generationDecode(t, generationCall(t, handler, token, "submit", request), 200, nil)
	assertCredits(t, app.store, uid, 498)
	generationDecode(t, generationCall(t, handler, token, "cancel", map[string]string{"id": project.Jobs[0].ID}), 200, &project)
	assertCredits(t, app.store, uid, 500)
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	assertCredits(t, app.store, uid, 500)
	generationDecode(t, generationCall(t, handler, token, "remove", map[string]string{"id": project.Jobs[0].ID}), 200, nil)
	generationDecode(t, generationCall(t, handler, token, "submit", request), 200, nil)
	assertCredits(t, app.store, uid, 500)
	project = generationSubmit(t, handler, token, "paid-failure", 1)
	project.Jobs[0].Status = "failed"
	project.Jobs[0].Billing = "uncertain"
	project.Jobs[0].RemoteID = "remote-task"
	if err := app.saveGeneration(uid, project); err != nil {
		t.Fatal(err)
	}
	generationDecode(t, generationCall(t, handler, token, "resume", map[string]string{"id": project.Jobs[0].ID}), 200, &project)
	assertCredits(t, app.store, uid, 498)
	generationDecode(t, generationCall(t, handler, token, "cancel", map[string]string{"id": project.Jobs[0].ID}), 200, &project)
	assertCredits(t, app.store, uid, 498)
	generationDecode(t, generationCall(t, handler, token, "remove", map[string]string{"id": project.Jobs[0].ID}), 200, nil)
	assertCredits(t, app.store, uid, 498)
}

func TestCreditsInsufficientRollsBackProjectAndLedger(t *testing.T) {
	app, handler, token, uid, original := generationSetup(t)
	spent := newGenerationProject("other")
	spent.Jobs = []*generationJob{{ID: "spent", CreditCost: 499}}
	if err := app.saveGeneration(uid, spent); err != nil {
		t.Fatal(err)
	}
	assertCredits(t, app.store, uid, 1)
	input := generationRequest{Kind: "rewrite", State: "sleeping", Count: 2, Idempotency: "insufficient"}
	var quote struct {
		Quote   string `json:"quote"`
		Cost    int    `json:"creditCost"`
		Credits int    `json:"credits"`
	}
	generationDecode(t, generationCall(t, handler, token, "estimate", input), 200, &quote)
	if quote.Cost != 4 || quote.Credits != 1 {
		t.Fatal("incorrect quote", quote)
	}
	input.Quote = quote.Quote
	generationDecode(t, generationCall(t, handler, token, "submit", input), 402, nil)
	project, err := app.loadGeneration(uid, "pet")
	if err != nil || len(project.Jobs) != len(original.Jobs) || project.Submissions[input.Idempotency] {
		t.Fatal("rejected submission was persisted", err)
	}
	assertCredits(t, app.store, uid, 1)
	err = app.store.creditTransaction(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("ledger")).Stats().KeyN != 1 {
			t.Fatal("rolled back charge left ledger entries")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	spent.Jobs[0].Billing = "released"
	if err := app.saveGeneration(uid, spent); err != nil {
		t.Fatal(err)
	}
	generationDecode(t, generationCall(t, handler, token, "submit", input), 200, nil)
	assertCredits(t, app.store, uid, 496)
}

func TestCreditsConcurrentProjectsShareWallet(t *testing.T) {
	app, _, _, uid, _ := generationSetup(t)
	var wait sync.WaitGroup
	results := make(chan error, 2)
	for _, character := range []string{"first", "second"} {
		wait.Add(1)
		go func(character string) {
			defer wait.Done()
			project := newGenerationProject(character)
			project.Jobs = []*generationJob{{ID: "job", CreditCost: 300}}
			results <- app.saveGeneration(uid, project)
		}(character)
	}
	wait.Wait()
	close(results)
	succeeded, rejected := 0, 0
	for err := range results {
		if err == nil {
			succeeded++
		} else if errors.Is(err, errInsufficientCredits) {
			rejected++
		} else {
			t.Fatal(err)
		}
	}
	if succeeded != 1 || rejected != 1 {
		t.Fatal("concurrent balance check failed", succeeded, rejected)
	}
	assertCredits(t, app.store, uid, 200)
}

func TestCreditsLegacyMigrationKeepsRecoveryAndNoRetroactiveCharge(t *testing.T) {
	app, _, _, uid, _ := generationSetup(t)
	legacy := newGenerationProject("legacy")
	legacy.Jobs = []*generationJob{{ID: "old-job", Request: generationRequest{Kind: "design", Idempotency: "old-submit"}, Lease: "lease-secret", Estimate: 100}}
	disk := generationDisk{Project: legacy, Leases: map[string]string{"old-job": "lease-secret"}, Submissions: map[string]bool{"deleted-submit": true}}
	data, _ := json.Marshal(disk)
	dir := app.generationPath(uid, "legacy")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := app.loadGeneration(uid, "legacy")
	if err != nil || loaded.Jobs[0].Lease != "lease-secret" || !loaded.Submissions["deleted-submit"] || !loaded.Submissions["old-submit"] {
		t.Fatal("legacy recovery metadata lost", err)
	}
	loaded.Draft.Name = "new-database-value"
	if err := app.saveGeneration(uid, loaded); err != nil {
		t.Fatal(err)
	}
	loaded, err = app.loadGeneration(uid, "legacy")
	if err != nil || loaded.Draft.Name != "new-database-value" {
		t.Fatal("legacy JSON overwrote database", err)
	}
	assertCredits(t, app.store, uid, 500)
}

func TestCreditPricingRoundsEachCandidateAndFreeProcessing(t *testing.T) {
	for _, sample := range []struct{ cents, count, want int }{{2, 1, 1}, {6, 3, 3}, {50, 1, 5}, {130, 1, 13}, {143, 1, 15}, {0, 3, 0}} {
		if got := generationCreditCost(sample.cents, sample.count); got != sample.want {
			t.Fatalf("pricing %+v: %d", sample, got)
		}
	}
}
