//go:build linux

package uinput

import (
	"os"
	"regexp"
	"strconv"
	"testing"
)

// TestEvdevCodesAgainstKernelHeader parses the SYSTEM's
// input-event-codes.h and verifies every mapped key matches the kernel's
// keycode. Guards against hand-typed table typos forever ("m"→39 was
// KEY_SEMICOLON - a real bug that shipped).
func TestEvdevCodesAgainstKernelHeader(t *testing.T) {
	raw, err := os.ReadFile("/usr/include/linux/input-event-codes.h")
	if err != nil {
		t.Skip("kernel headers not installed")
	}
	re := regexp.MustCompile(`#define\s+KEY_([A-Z0-9_]+)\s+(0x[0-9a-fA-F]+|\d+)`)
	header := map[string]uint16{}
	for _, m := range re.FindAllStringSubmatch(string(raw), -1) {
		v, err := strconv.ParseUint(m[2], 0, 16)
		if err != nil {
			continue
		}
		header[m[1]] = uint16(v)
	}
	if len(header) == 0 {
		t.Skip("no KEY_ defines found in header")
	}

	// shared key name → expected kernel constant (bare name: the regex
	// strips the KEY_ prefix)
	checks := map[string]string{
		"a": "A", "b": "B", "c": "C", "d": "D", "e": "E",
		"f": "F", "g": "G", "h": "H", "i": "I", "j": "J",
		"k": "K", "l": "L", "m": "M", "n": "N", "o": "O",
		"p": "P", "q": "Q", "r": "R", "s": "S", "t": "T",
		"u": "U", "v": "V", "w": "W", "x": "X", "y": "Y",
		"z": "Z", "1": "1", "2": "2", "3": "3", "4": "4",
		"5": "5", "6": "6", "7": "7", "8": "8", "9": "9",
		"0": "0", "space": "SPACE", "enter": "ENTER",
		"period": "DOT", "comma": "COMMA", "slash": "SLASH",
		"semicolon": "SEMICOLON", "apostrophe": "APOSTROPHE",
		"bracketleft": "LEFTBRACE", "bracketright": "RIGHTBRACE",
		"backslash": "BACKSLASH", "minus": "MINUS", "equal": "EQUAL",
		"grave": "GRAVE",
	}
	for name, kernelName := range checks {
		kv, ok := header[kernelName]
		if !ok {
			t.Fatalf("kernel header missing %s", kernelName)
		}
		if evdevCodes[name] != kv {
			t.Errorf("evdevCodes[%q] = %d, kernel says %s = %d", name, evdevCodes[name], kernelName, kv)
		}
	}
}
