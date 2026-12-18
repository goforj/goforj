package generate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// generateAndSyncDependencies remembers unpublished imports across separate build processes.
// Explicit generate commands refresh dependencies even when their outputs are unchanged.
func generateAndSyncDependencies(input generationInput, selection GenerationSelection, tidy moduleTidyRunner, explicit bool) (generationRun, error) {
	root := input.projectDir
	path := filepath.Join(root, "_data", "forj", "pending-generation.json")
	var pending GenerationSelection
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &pending); err != nil {
			return generationRun{}, fmt.Errorf("read pending generation: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return generationRun{}, err
	}

	run, err := runGenerationLifecycle(input, selection)
	if err == nil && (!run.dependencyTaskRan || !(explicit || run.dependencyFilesChanged || pending.any())) {
		return run, nil
	}

	selection = mergeDependencySelections(selection, pending)
	if err == nil {
		if _, err = syncGeneratedModuleRequirements(root, selection); err == nil {
			err = tidy(root)
		}
		if err == nil && pending.any() {
			err = os.Remove(path)
		}
	}
	if err != nil && run.dependencyFilesChanged {
		if saveErr := savePendingGeneration(path, selection); saveErr != nil {
			return run, errors.Join(err, saveErr)
		}
	}
	return run, err
}

// mergeDependencySelections keeps pending drivers pinned even if a retry selects fewer resources.
func mergeDependencySelections(a, b GenerationSelection) GenerationSelection {
	return GenerationSelection{
		Feature:      a.Feature || b.Feature,
		Notification: a.Notification || b.Notification,
		Search:       a.Search || b.Search,
		Storage:      a.Storage || b.Storage,
		Cache:        a.Cache || b.Cache,
		Mail:         a.Mail || b.Mail,
		Queue:        a.Queue || b.Queue,
		Events:       a.Events || b.Events,
		Database:     a.Database || b.Database,
	}
}

// savePendingGeneration records only resource flags, keeping connection settings out of build state.
func savePendingGeneration(path string, selection GenerationSelection) error {
	data, err := json.Marshal(selection)
	if err != nil {
		return err
	}
	_, err = writeGeneratedJSON(path, data)
	return err
}
