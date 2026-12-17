package main

import (
	"context"

	"steno"
	"steno/engine/cli"
)

// bridgeTranscriber reuses the cli bridge engine for the overlay's final
// decode (parakeet-cli: ~90ms on GPU). Lives in the panel because
// engine/cli is shared and the overlay is its only consumer here.
type bridgeTranscriber struct{ command string }

func (b bridgeTranscriber) Transcribe(ctx context.Context, pcm []byte, format steno.AudioFormat) (steno.Transcript, error) {
	eng := &cli.Engine{Command: b.command}
	return eng.Transcribe(ctx, pcm, format)
}
