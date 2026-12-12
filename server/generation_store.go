package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type generationDisk struct {
	Project     *generationProject `json:"project"`
	Leases      map[string]string  `json:"leases"`
	Submissions map[string]bool    `json:"submissions"`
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
