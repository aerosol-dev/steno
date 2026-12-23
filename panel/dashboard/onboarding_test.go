package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"steno/config"
)

func onboardingTestPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "onboarding.json")
}

// onboardingTestDataDir points config.DefaultDataDir at a temp root.
func onboardingTestDataDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("LOCALAPPDATA", root)
	case "darwin":
		t.Setenv("HOME", root)
	default:
		t.Setenv("XDG_DATA_HOME", root)
	}
	return root
}

func TestOnboardingMissingFileIsNew(t *testing.T) {
	st := loadOnboardingFile(onboardingTestPath(t))
	if st.Status != onboardingNew || st.Step != 0 || st.Version != onboardingVersion {
		t.Fatalf("state = %+v, want new", st)
	}
}

func TestOnboardingMalformedFileIsNew(t *testing.T) {
	path := onboardingTestPath(t)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := loadOnboardingFile(path)
	if st.Status != onboardingNew || st.Step != 0 {
		t.Fatalf("state = %+v, want new", st)
	}
}

func TestOnboardingRoundTrip(t *testing.T) {
	path := onboardingTestPath(t)
	want := onboardingState{Version: onboardingVersion, Status: onboardingInProgress, Step: 4, UpdatedAt: "2026-12-22T17:00:00Z"}
	if err := saveOnboardingFile(path, want); err != nil {
		t.Fatal(err)
	}
	got := loadOnboardingFile(path)
	if got != want {
		t.Fatalf("state = %+v, want %+v", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestApplyOnboardingAction(t *testing.T) {
	st := newOnboardingState()
	st, err := applyOnboardingAction(st, "progress", 3)
	if err != nil || st.Status != onboardingInProgress || st.Step != 3 {
		t.Fatalf("progress = %+v, err=%v", st, err)
	}
	st, err = applyOnboardingAction(st, "progress", -5)
	if err != nil || st.Step != 0 {
		t.Fatalf("clamp low = %+v, err=%v", st, err)
	}
	st, err = applyOnboardingAction(st, "progress", 999)
	if err != nil || st.Step != onboardingMaxStep {
		t.Fatalf("clamp high = %+v, err=%v", st, err)
	}
	st, err = applyOnboardingAction(st, "finish", 3)
	if err != nil || st.Status != onboardingDone || st.Step != 0 {
		t.Fatalf("finish = %+v, err=%v", st, err)
	}
	st, err = applyOnboardingAction(st, "progress", 2)
	if err != nil || st.Status != onboardingDone || st.Step != 0 {
		t.Fatalf("progress after finish = %+v, err=%v", st, err)
	}
	st, err = applyOnboardingAction(st, "skip", 0)
	if err != nil || st.Status != onboardingSkipped {
		t.Fatalf("skip = %+v, err=%v", st, err)
	}
	if _, err := applyOnboardingAction(st, "bogus", 0); err == nil {
		t.Fatal("bogus action succeeded")
	}
}

func TestOnboardingVersionMismatch(t *testing.T) {
	old := onboardingState{Version: onboardingVersion - 1, Status: onboardingInProgress, Step: 5}
	if got := normalizeOnboarding(old); got.Step != 0 || got.Status != onboardingInProgress {
		t.Fatalf("in_progress mismatch = %+v, want step 0", got)
	}
	done := onboardingState{Version: onboardingVersion - 1, Status: onboardingDone, Step: 0}
	if got := normalizeOnboarding(done); got.Status != onboardingDone {
		t.Fatalf("done mismatch = %+v, want done kept", got)
	}
}

func TestOnboardingView(t *testing.T) {
	if v := onboardingView(newOnboardingState()); !v.Show || v.Status != onboardingNew {
		t.Fatalf("new view = %+v", v)
	}
	if v := onboardingView(onboardingState{Status: onboardingInProgress, Step: 2}); !v.Show || v.Step != 2 {
		t.Fatalf("in progress view = %+v", v)
	}
	if v := onboardingView(onboardingState{Status: onboardingDone}); v.Show {
		t.Fatalf("done view = %+v, want hidden", v)
	}
	if v := onboardingView(onboardingState{Status: onboardingSkipped}); v.Show {
		t.Fatalf("skipped view = %+v, want hidden", v)
	}
}

func TestSaveOnboardingBinding(t *testing.T) {
	onboardingTestDataDir(t)
	a := &App{}
	if err := a.SaveOnboarding("progress", 3); err != "" {
		t.Fatalf("progress error = %q", err)
	}
	path, err := onboardingFilePath()
	if err != nil {
		t.Fatal(err)
	}
	if st := loadOnboardingFile(path); st.Status != onboardingInProgress || st.Step != 3 {
		t.Fatalf("saved = %+v", st)
	}
	if err := a.SaveOnboarding("finish", 0); err != "" {
		t.Fatalf("finish error = %q", err)
	}
	if err := a.SaveOnboarding("progress", 1); err != "" {
		t.Fatalf("progress after finish error = %q", err)
	}
	if st := loadOnboardingFile(path); st.Status != onboardingDone || st.Step != 0 {
		t.Fatalf("after finish = %+v", st)
	}
	if err := a.SaveOnboarding("nope", 0); err == "" {
		t.Fatal("invalid action succeeded")
	}
}

func TestSaveAppearance(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := &App{}
	if err := a.SaveAppearance("light"); err != "" {
		t.Fatalf("SaveAppearance(light) = %q", err)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.Theme != config.ThemeLight {
		t.Fatalf("ui.theme = %q, want light", cfg.UI.Theme)
	}
	if err := a.SaveAppearance("sepia"); err == "" {
		t.Fatal("invalid theme accepted")
	}
}
