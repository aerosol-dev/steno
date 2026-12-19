// steno-asr-worker runs Parakeet in a dedicated subprocess so the Wails
// GTK/WebKit UI process never loads the Vulkan backend directly. It loads
// the model once, announces ready on stdout, then serves newline-delimited
// JSON transcription requests over stdin/stdout.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"steno"
	"steno/asrworker"
	"steno/config"
	parakeet "steno/engine/parakeet"
)

func loadEngine(modelPath string, useGPU bool) (steno.Transcriber, steno.Engine, error) {
	eng := parakeet.NewWithOptions(modelPath, "", useGPU)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tx, err := eng.Load(ctx)
	if err != nil {
		return nil, nil, err
	}
	return tx, eng, nil
}

func main() {
	modelPath := flag.String("model", "", "parakeet model path")
	device := flag.String("device", "auto", "inference device: auto | gpu | cpu")
	flag.Parse()
	if *modelPath == "" {
		*modelPath = config.DefaultParakeetModelPath()
	}
	if *modelPath == "" {
		asrworker.WriteReadyError(fmt.Errorf("missing model path"), os.Stdout)
		os.Exit(1)
	}

	useGPU := *device != string(asrworker.BackendCPU)
	backend := string(asrworker.BackendCPU)
	if useGPU {
		backend = string(asrworker.BackendGPU)
		if *device == string(asrworker.BackendAuto) {
			backend = string(asrworker.BackendAuto)
		}
	}
	tx, eng, err := loadEngine(*modelPath, useGPU)
	if err != nil && useGPU {
		// Explicit CPU fallback: no GPU/Vulkan capability must still work.
		tx, eng, err = loadEngine(*modelPath, false)
		backend = string(asrworker.BackendCPU)
	}
	if err != nil {
		asrworker.WriteReadyError(err, os.Stdout)
		fmt.Fprintln(os.Stderr, "steno-asr-worker:", err)
		os.Exit(1)
	}
	defer func() { _ = eng.Unload() }()
	if err := asrworker.Server(tx, backend, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "steno-asr-worker:", err)
		os.Exit(1)
	}
}
