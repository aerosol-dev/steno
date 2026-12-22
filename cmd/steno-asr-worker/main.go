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
	"strings"
	"time"

	"steno"
	"steno/asrworker"
	"steno/config"
	parakeet "steno/engine/parakeet"
	"steno/model"
	systranscribe "steno/sys/transcribe"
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
		if cfg, err := config.Load(""); err == nil {
			if resolved, rerr := model.ResolveConfig(cfg); rerr == nil {
				*modelPath = resolved.Path
			}
		}
		if *modelPath == "" {
			*modelPath = config.DefaultParakeetModelPath()
		}
	}
	if *modelPath == "" {
		asrworker.WriteReadyError(fmt.Errorf("missing model path"), os.Stdout)
		os.Exit(1)
	}

	hasGPU := systranscribe.HasGPU()
	useGPU := *device != string(asrworker.BackendCPU) && hasGPU
	backend := string(asrworker.BackendCPU)
	if useGPU {
		backend = string(asrworker.BackendGPU)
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
	if b, ok := eng.(interface{ Backend() string }); ok {
		if actual := strings.ToLower(strings.TrimSpace(b.Backend())); actual != "" {
			fmt.Fprintf(os.Stderr, "steno-asr-worker: model backend %s\n", actual)
			if strings.Contains(actual, "vulkan") || strings.Contains(actual, "cuda") || strings.Contains(actual, "metal") || strings.Contains(actual, "rocm") {
				backend = string(asrworker.BackendGPU)
			} else {
				backend = string(asrworker.BackendCPU)
			}
		}
	}
	defer func() { _ = eng.Unload() }()
	if err := asrworker.Server(tx, backend, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "steno-asr-worker:", err)
		os.Exit(1)
	}
}
