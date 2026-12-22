// Package engines builds steno engines by name - the single registry the
// CLI and resident app consult. Adding an engine = adding a case here
// (plus its package), nothing else changes.
package engines

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"steno"
	"steno/asrworker"
	"steno/config"
	"steno/engine/cli"
	parakeetengine "steno/engine/parakeet"
	whisperengine "steno/engine/whispercpp"
	"steno/model"
	"steno/platform"
)

// Valid reports whether name is a known local engine.
func Valid(name string) bool {
	return name == "parakeet" || name == "whispercpp"
}

func parakeetModelPath(cfg *config.Config) (string, error) {
	r, err := model.ResolveConfig(cfg)
	if err != nil {
		return "", err
	}
	return r.Path, nil
}

// Build constructs an engine by name from config defaults.
func Build(cfg *config.Config, name string) (steno.Engine, error) {
	switch name {
	case "parakeet":
		path, err := parakeetModelPath(cfg)
		if err != nil {
			return nil, err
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
	return platform.SiblingBinary("steno-asr-worker")
}

// BuildDictationASR builds the resident dictation engine: per-module
// dictation_device / global asr.device selects GPU auto through the ASR
// worker with CPU fallback; cpu uses in-process CPU directly.
func BuildDictationASR(cfg *config.Config) (steno.Engine, error) {
	name := cfg.Asr.Dictation
	if name == "" {
		name = "parakeet"
	}
	if name != "parakeet" {
		return Build(cfg, name)
	}
	path, err := parakeetModelPath(cfg)
	if err != nil {
		return nil, err
	}
	return BuildDictationASRPath(cfg, path)
}

// BuildDictationASRPath is BuildDictationASR with an already-resolved model
// path, used by the resident bar after it logs the selected catalog entry.
func BuildDictationASRPath(cfg *config.Config, modelPath string) (steno.Engine, error) {
	name := cfg.Asr.Dictation
	if name == "" {
		name = "parakeet"
	}
	if name != "parakeet" {
		return Build(cfg, name)
	}
	fallback := parakeetengine.New(modelPath, cfg.Language)
	if cfg.Asr.DictationBackend() != "cpu" {
		if wp := WorkerPath(); wp != "" {
			return asrworker.NewEngine(wp, modelPath, cfg.Asr.DictationBackend(), fallback), nil
		}
	}
	return fallback, nil
}

func BuildMeetings(cfg *config.Config) (steno.Engine, error) {
	if cfg.Asr.Meetings == "cloud" {
		return nil, errors.New("meetings cloud ASR arrives with phase 2 (Ingest v2)")
	}
	name := cfg.Asr.Meetings
	if name == "" {
		name = "parakeet"
	}
	if name != "parakeet" {
		return Build(cfg, name)
	}
	path, err := parakeetModelPath(cfg)
	if err != nil {
		return nil, err
	}
	fallback := parakeetengine.New(path, cfg.Language)
	if cfg.Asr.MeetingsBackend() != "cpu" {
		if wp := WorkerPath(); wp != "" {
			return asrworker.NewEngine(wp, path, cfg.Asr.MeetingsBackend(), fallback), nil
		}
	}
	return fallback, nil
}
