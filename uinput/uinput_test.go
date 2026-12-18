package uinput

import (
	"strings"
	"testing"
	"time"
)

func TestKeymapCoversLettersAndDigits(t *testing.T) {
	for r := 'a'; r <= 'z'; r++ {
		if _, ok := keyName(r); !ok {
			t.Errorf("missing lowercase %q", r)
		}
	}
	for r := '0'; r <= '9'; r++ {
		if _, ok := keyName(r); !ok {
			t.Errorf("missing digit %q", r)
		}
	}
	for _, r := range []rune{'.', ',', '!', '?', ':', '-', '(', ')', '"'} {
		if _, ok := keyName(r); !ok {
			t.Errorf("missing punctuation %q", r)
		}
	}
}

func TestSupported(t *testing.T) {
	if !Supported("Hello, world! (test) 42") {
		t.Error("common sentence should be fully supported")
	}
	if Supported("unicode: é ñ 漢字") {
		t.Error("non-US runes should be unsupported (US keymap)")
	}
}

// countingDev records taps so Type() logic is testable without hardware.
type countingDev struct {
	taps []string
}

func (c *countingDev) tap(name string, shift bool, gap time.Duration) error {
	if shift {
		c.taps = append(c.taps, "LSHIFT")
	}
	c.taps = append(c.taps, name)
	return nil
}

func (c *countingDev) chord(mods []string, key string) error {
	for _, m := range mods {
		c.taps = append(c.taps, strings.ToUpper(m))
	}
	c.taps = append(c.taps, key)
	return nil
}

func (c *countingDev) close() error { return nil }

func TestTypeSequence(t *testing.T) {
	dev := &countingDev{}
	typer := &Typer{dev: dev}
	if err := typer.Type("Hi!", 0); err != nil {
		t.Fatal(err)
	}
	want := []string{"LSHIFT", "h", "i", "LSHIFT", "1"}
	if len(dev.taps) != len(want) {
		t.Fatalf("taps = %v, want %v", dev.taps, want)
	}
	for i, w := range want {
		if dev.taps[i] != w {
			t.Errorf("tap[%d] = %q, want %q", i, dev.taps[i], w)
		}
	}
}
