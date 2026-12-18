package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	sys "steno/sys/parakeet"
)

func main() {
	model := flag.String("model", os.Getenv("HOME")+"/.local/share/steno/models/ggml-parakeet-tdt-0.6b-v3-q8_0.bin", "model path")
	pcm := flag.String("pcm", "/tmp/amb.pcm", "pcm file")
	cpu := flag.Bool("cpu", false, "disable GPU")
	flag.Parse()

	fmt.Println("loading model…")
	m, err := sys.Load(*model, sys.Options{UseGPU: !*cpu})
	if err != nil {
		fmt.Println("load:", err)
		os.Exit(1)
	}
	defer func() { _ = m.Close() }()
	fmt.Println("loaded ✓")

	raw, err := os.ReadFile(*pcm)
	if err != nil {
		fmt.Println("pcm:", err)
		os.Exit(1)
	}
	fmt.Println("pcm bytes:", len(raw), "→ transcribing (gpu=", !*cpu, ")…")
	_ = *cpu // gpu toggle needs a sys option; wired below if supported
	segs, err := m.Transcribe(context.Background(), raw, 16000)
	if err != nil {
		fmt.Println("transcribe err:", err)
		os.Exit(1)
	}
	for _, s := range segs {
		fmt.Printf("[%v-%v] %s\n", s.Start, s.End, s.Text)
	}
	fmt.Println("done ✓")
}
