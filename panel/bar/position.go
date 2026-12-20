package bar

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"steno/config"
)

const barPositionFile = "bar-position.ini"

// Position is the saved top-left corner of the native dictation bar in
// compositor layout coordinates.
type Position struct {
	X int
	Y int
}

// PositionFile is the persisted geometry for the native dictation bar.
// The GTK bar owns the file format; the dashboard uses this path to clear
// the saved position when the bar is not running.
func PositionFile() string {
	dir, err := config.DefaultDataDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, barPositionFile)
}

// LoadPosition reads the saved bar position. Missing or malformed files
// return ok=false so the bar falls back to its default top-center spot.
func LoadPosition() (Position, bool) {
	p := PositionFile()
	if p == "" {
		return Position{}, false
	}
	f, err := os.Open(p)
	if err != nil {
		return Position{}, false
	}
	defer func() { _ = f.Close() }()
	var pos Position
	var haveX, haveY bool
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "[") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "x":
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return Position{}, false
			}
			pos.X, haveX = n, true
		case "y":
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return Position{}, false
			}
			pos.Y, haveY = n, true
		}
	}
	if !haveX || !haveY {
		return Position{}, false
	}
	return pos, true
}

// SavePosition writes the bar top-left position atomically.
func SavePosition(pos Position) error {
	p := PositionFile()
	if p == "" {
		return fmt.Errorf("bar position path unavailable")
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".bar-position-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := fmt.Fprintf(tmp, "# steno dictation bar position\nx=%d\ny=%d\n", pos.X, pos.Y); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, p)
}

// ResetPositionFile removes the saved bar position. Missing file is fine.
func ResetPositionFile() error {
	p := PositionFile()
	if p == "" {
		return nil
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
