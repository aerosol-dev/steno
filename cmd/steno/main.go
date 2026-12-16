// steno is the control CLI for the steno daemon.
//
// Phase 0: it only reports version and prints resolved config — enough to
// learn the CLI skeleton. Subcommands arrive as the daemon grows:
//   steno record    (invoked by the compositor hotkey bind)
//   steno meet start|stop
//   steno scope <path>
//
// Go lessons in this file: the flag package's FlagSet-per-subcommand
// pattern, exit-code conventions, and why main() stays tiny (parse args,
// dispatch, handle fatal errors — logic lives in functions you can test).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"steno/internal/config"
)

// version is set at build time via ldflags:
//   go build -ldflags "-X steno/main.version=$(git describe --tags)"
// (release engineering step wires this up properly later; the var must
// exist now or the linker flag has nothing to target).
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

// run returns the process exit code instead of calling os.Exit deep in
// logic — os.Exit skips deferred functions, so keep it at the very edge.
func run(args []string) int {
	if len(args) == 0 {
		usage()
		return 2 // conventional: usage error
	}

	switch args[0] {
	case "version":
		fmt.Println(version)
		return 0

	case "config":
		fs := flag.NewFlagSet("config", flag.ContinueOnError)
		configPath := fs.String("config", "", "path to config.json (default: ~/.config/steno/config.json)")
		fs.Parse(args[1:]) //nolint:errcheck — flag.ContinueOnError already prints usage
		if err := showConfig(*configPath); err != nil {
			fmt.Fprintln(os.Stderr, "steno:", err)
			return 1
		}
		return 0

	case "help", "-h", "--help":
		usage()
		return 0
	}

	fmt.Fprintf(os.Stderr, "steno: unknown command %q\n\n", args[0])
	usage()
	return 2
}

func showConfig(path string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(cfg)
}

func usage() {
	fmt.Print(`steno — local speech-to-text (dictation + meetings)

Usage:
  steno <command> [flags]

Commands:
  version          print version
  config [-config path]   print resolved configuration

Flags are per-command: "steno config -h" for command-specific flags.
`)
}
