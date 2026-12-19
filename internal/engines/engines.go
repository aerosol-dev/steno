// Package engines builds steno engines by name - the single registry both
// the CLI and the daemon consult. Adding an engine = adding a case here
// (plus its package), nothing else changes.
package engines

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"steno"
	"steno/asrworker"
	"steno/config"
	"steno/engine/cli"
	parakeetengine "steno/engine/parakeet"
	whisperengine "steno/engine/whispercpp"
)

// Valid reports whether name is a known local engine.
func Valid(name string) bool {
	return name == "parakeet" || name == "whispercpp"
}

// Build constructs an engine by name from config defaults.
func Build(cfg *config.Config, name string) (steno.Engine, error) {
	switch name {
	case "parakeet":
		path := cfg.Asr.ParakeetModelPath
		if path == "" {
			path = config.DefaultParakeetModelPath()
		}
		return parakeetengine.New(path, cfg.Language), nil
	case "whispercpp":
		path := cfg.ModelPath
		if path == "" {
			path = config.DefaultModelPath()
		}
		return whisperengine.New(path, cfg.Language), nil
	}
	return nil, fmt.Errorf("unknown engine %q", name)
}

// BuildDictation: the VERIFIED working path is the cli bridge (parakeet-cli
// subprocess). In-process cgo engines (parakeet/whispercpp) are available
// via config when bridge command is empty.
func BuildDictation(cfg *config.Config) (steno.Engine, error) {
	if strings.TrimSpace(cfg.Engine.Command) != "" {
		return &cli.Engine{Command: cfg.Engine.Command}, nil
	}
	return Build(cfg, cfg.Asr.Dictation)
}

// WorkerPath locates the steno-asr-worker helper: an explicit env override,
// otherwise the sibling binary next to the current executable (bin/ on host,
// /app/bin inside Flatpak).
func WorkerPath() string {
	if p := strings.TrimSpace(os.Getenv("STENO_ASR_WORKER")); p != "" {
		return p
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "steno-asr-worker")
}

// BuildDictationASR builds the resident dictation engine: per-module
// dictation_device / global asr.device selects GPU auto through the ASR
// worker with CPU fallback; cpu uses in-process CPU directly.
func BuildDictationASR(cfg *config.Config) (steno.Engine, error) {
	name := cfg.Asr.Dictation
	if name == "" {
		name = "parakeet"
	}
	fallback, err := Build(cfg, name)
	if err != nil {
		return nil, err
	}
	if name == "parakeet" && cfg.Asr.DictationBackend() != "cpu" {
		if wp := WorkerPath(); wp != "" {
			model := cfg.Asr.ParakeetModelPath
			if model == "" {
				model = config.DefaultParakeetModelPath()
			}
			return asrworker.NewEngine(wp, model, cfg.Asr.DictationBackend(), fallback), nil
		}
	}
	return fallback, nil
}

func BuildMeetings(cfg *config.Config) (steno.Engine, error) {
	if cfg.Asr.Meetings == "cloud" {
		return nil, errors.New("meetings cloud ASR arrives with phase 2 (Ingest v2)")
	}
	fallback, err := Build(cfg, cfg.Asr.Meetings)
	if err != nil {
		return nil, err
	}
	if cfg.Asr.Meetings == "parakeet" && cfg.Asr.MeetingsBackend() != "cpu" {
		if wp := WorkerPath(); wp != "" {
			model := cfg.Asr.ParakeetModelPath
			if model == "" {
				model = config.DefaultParakeetModelPath()
			}
			return asrworker.NewEngine(wp, model, cfg.Asr.MeetingsBackend(), fallback), nil
		}
	}
	return fallback, nil
}
