// Package engines builds steno engines by name — the single registry both
// the CLI and the daemon consult. Adding an engine = adding a case here
// (plus its package), nothing else changes.
package engines

import (
	"errors"
	"fmt"

	"steno"
	parakeetengine "steno/engine/parakeet"
	whisperengine "steno/engine/whispercpp"
	"steno/internal/config"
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

// BuildDictation / BuildMeetings are sugar over Build with asr selection.
func BuildDictation(cfg *config.Config) (steno.Engine, error) {
	return Build(cfg, cfg.Asr.Dictation)
}

func BuildMeetings(cfg *config.Config) (steno.Engine, error) {
	if cfg.Asr.Meetings == "cloud" {
		return nil, errors.New("meetings cloud ASR arrives with phase 2 (Ingest v2)")
	}
	return Build(cfg, cfg.Asr.Meetings)
}
