package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"steno/config"
)

// Onboarding tour state. This is UI state, not user configuration, so it
// lives in its own file under the per-OS data dir instead of config.json.

const (
	onboardingVersion = 1
	onboardingMaxStep = 20

	onboardingNew        = "new"
	onboardingInProgress = "in_progress"
	onboardingDone       = "done"
	onboardingSkipped    = "skipped"
)

type onboardingState struct {
	Version   int    `json:"version"`
	Status    string `json:"status"`
	Step      int    `json:"step"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// OnboardingView is the walkthrough part of the Home payload.
type OnboardingView struct {
	Show   bool   `json:"show"`
	Status string `json:"status"`
	Step   int    `json:"step"`
}

var onboardingWarnOnce sync.Once

func newOnboardingState() onboardingState {
	return onboardingState{Version: onboardingVersion, Status: onboardingNew}
}

func onboardingFilePath() (string, error) {
	dir, err := config.DefaultDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "onboarding.json"), nil
}

func clampOnboardingStep(step int) int {
	if step < 0 {
		return 0
	}
	if step > onboardingMaxStep {
		return onboardingMaxStep
	}
	return step
}

func normalizeOnboarding(st onboardingState) onboardingState {
	switch st.Status {
	case onboardingNew, onboardingInProgress, onboardingDone, onboardingSkipped:
	default:
		return newOnboardingState()
	}
	if st.Version != onboardingVersion {
		st.Version = onboardingVersion
		if st.Status == onboardingInProgress {
			st.Step = 0
		}
	}
	if st.Status == onboardingInProgress {
		st.Step = clampOnboardingStep(st.Step)
	} else {
		st.Step = 0
	}
	return st
}

func loadOnboardingFile(path string) onboardingState {
	st := newOnboardingState()
	buf, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			onboardingWarnOnce.Do(func() {
				fmt.Fprintf(os.Stderr, "steno: onboarding state: %v\n", err)
			})
		}
		return st
	}
	if err := json.Unmarshal(buf, &st); err != nil {
		onboardingWarnOnce.Do(func() {
			fmt.Fprintf(os.Stderr, "steno: onboarding state: %v\n", err)
		})
		return newOnboardingState()
	}
	return normalizeOnboarding(st)
}

func saveOnboardingFile(path string, st onboardingState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".onboarding-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	buf, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		_ = tmp.Close()
		return err
	}
	buf = append(buf, '\n')
	if _, err := tmp.Write(buf); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// applyOnboardingAction is the pure state transition behind SaveOnboarding.
func applyOnboardingAction(st onboardingState, action string, step int) (onboardingState, error) {
	switch strings.TrimSpace(action) {
	case "progress":
		if st.Status != onboardingNew && st.Status != onboardingInProgress {
			return st, nil
		}
		st.Status = onboardingInProgress
		st.Step = clampOnboardingStep(step)
	case "finish":
		st.Status = onboardingDone
		st.Step = 0
	case "skip":
		st.Status = onboardingSkipped
		st.Step = 0
	default:
		return st, fmt.Errorf("unknown onboarding action %q", action)
	}
	st.Version = onboardingVersion
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return st, nil
}

func currentOnboarding() onboardingState {
	path, err := onboardingFilePath()
	if err != nil {
		return newOnboardingState()
	}
	return loadOnboardingFile(path)
}

func onboardingView(st onboardingState) OnboardingView {
	return OnboardingView{
		Show:   st.Status == onboardingNew || st.Status == onboardingInProgress,
		Status: st.Status,
		Step:   st.Step,
	}
}

// SaveOnboarding records walkthrough progress. Actions are progress, finish
// and skip. Progress is ignored once the tour is done or skipped, so an
// abandoned replay does not start auto-opening.
func (a *App) SaveOnboarding(action string, step int) string {
	path, err := onboardingFilePath()
	if err != nil {
		return err.Error()
	}
	st, err := applyOnboardingAction(loadOnboardingFile(path), action, step)
	if err != nil {
		return err.Error()
	}
	if err := saveOnboardingFile(path, st); err != nil {
		return err.Error()
	}
	return ""
}
