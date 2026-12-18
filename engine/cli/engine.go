// Package cli implements steno.Transcriber on top of an external
// transcription command (the phase-1 "bridge" engine).
//
// It exists so dictation is testable before the in-process Parakeet engine
// (engine/parakeet + sys/whispercpp) lands. The default command is
// "hyprwhspr transcribe {{.file}}", which speaks to the user's existing
// hyprwhspr installation and its Parakeet model.
//
// Go lessons here: the adapter pattern (making one interface out of
// something that wasn't built for it), os.CreateTemp + defer-cleanup, why
// we split a command ourselves instead of going through a shell, and the
// compile-time check that this type satisfies steno.Transcriber.
package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"steno"
	"steno/audio"
)

// Engine transcribes via an external command containing a {{.file}}
// placeholder, e.g. "hyprwhspr transcribe {{.file}}".
type Engine struct {
	Command string
}

// Compile-time checks: the bridge engine satisfies BOTH interfaces,
// Transcribe does the work; Load/Unload are no-ops (a subprocess has no
// model lifecycle to manage).
var (
	_ steno.Transcriber = (*Engine)(nil)
	_ steno.Engine      = (*Engine)(nil)
)

// Load implements steno.Engine: nothing to load (subprocess per call).
func (e *Engine) Load(ctx context.Context) (steno.Transcriber, error) { return e, nil }

// Unload implements steno.Engine: nothing to free.
func (e *Engine) Unload() error { return nil }

// Loaded implements steno.Engine: always ready.
func (e *Engine) Loaded() bool { return true }

// Name implements steno.Engine.
func (e *Engine) Name() string { return "cli" }

// buildArgs splits the configured command into argv, substituting filePath
// into the argument that carries the {{.file}} placeholder.
//
// We deliberately do NOT run this through a shell: shell=True style
// execution would make every character of the command an injection surface
// and would force quoting rules on users. Splitting on spaces is simple and
// safe; the trade-off (no quoted arguments) is acceptable for v1 and
// documented in the config docs.
func buildArgs(command, filePath string) ([]string, error) {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return nil, errors.New("engine: empty command")
	}
	replaced := false
	for i, f := range fields {
		if strings.Contains(f, "{{.file}}") {
			fields[i] = strings.ReplaceAll(f, "{{.file}}", filePath)
			replaced = true
		}
	}
	if !replaced {
		return nil, errors.New(`engine: command is missing the {{.file}} placeholder`)
	}
	return fields, nil
}

// noisePrefixes are stdout lines emitted by bridge tools that are not
// transcript content. Narrow by design: a too-clever filter eats real text.
var noisePrefixes = []string{
	"Configuration loaded from",
}

func filterOutput(s string) string {
	var keep []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, "\r")
		noisy := false
		for _, p := range noisePrefixes {
			if strings.HasPrefix(line, p) {
				noisy = true
				break
			}
		}
		if !noisy && strings.TrimSpace(line) != "" {
			keep = append(keep, line)
		}
	}
	return strings.Join(keep, "\n")
}

// Transcribe implements steno.Transcriber.
//
// The CLI contract is file-based, so PCM is wrapped into a temp WAV, handed
// to the command, and deleted afterwards. defer os.Remove is the cleanup
// idiom: it runs even when the error return happens early.
func (e *Engine) Transcribe(ctx context.Context, pcm []byte, format steno.AudioFormat) (steno.Transcript, error) {
	if err := ctx.Err(); err != nil {
		return steno.Transcript{}, err
	}

	tmp, err := os.CreateTemp("", "steno-*.wav")
	if err != nil {
		return steno.Transcript{}, fmt.Errorf("engine: temp file: %w", err)
	}
	path := tmp.Name()
	defer func() { _ = os.Remove(path) }() // runs on every exit path

	if err := audio.WriteWAV(tmp, pcm, format.SampleRate, format.Channels); err != nil {
		_ = tmp.Close()
		return steno.Transcript{}, fmt.Errorf("engine: write temp wav: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return steno.Transcript{}, fmt.Errorf("engine: write temp wav: %w", err)
	}

	argv, err := buildArgs(e.Command, path)
	if err != nil {
		return steno.Transcript{}, err
	}

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var out bytes.Buffer
	cmd.Stdout = &out
	// Tool chatter (progress bars etc.) goes to our stderr; transcript is stdout.
	if err := cmd.Run(); err != nil {
		return steno.Transcript{}, fmt.Errorf("engine: %s failed: %w", argv[0], err)
	}

	text := filterOutput(out.String())
	if strings.TrimSpace(text) == "" {
		return steno.Transcript{}, errors.New("engine: transcription produced no text (was anyone speaking?)")
	}

	dur := time.Duration(len(pcm)/2) * time.Second / time.Duration(format.SampleRate)
	return steno.Transcript{
		Text:     strings.TrimSpace(text),
		Duration: dur,
		Segments: []steno.Segment{{Text: text, Speaker: "Me"}},
	}, nil
}

// Describe is a convenience for logs/UI.
func (e *Engine) Describe() string {
	return "cli engine: " + filepath.Base(strings.Fields(e.Command + " ")[0])
}
