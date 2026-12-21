//go:build windows

package audio

import "testing"

func TestSplitDevice(t *testing.T) {
	if loop, id := splitDevice(""); loop || id != "" {
		t.Fatalf("empty = loop=%v id=%q", loop, id)
	}
	if loop, id := splitDevice("loopback:{endpoint}"); !loop || id != "{endpoint}" {
		t.Fatalf("loopback = loop=%v id=%q", loop, id)
	}
	if loop, id := splitDevice("{capture}"); loop || id != "{capture}" {
		t.Fatalf("capture = loop=%v id=%q", loop, id)
	}
}

func TestWasapiMixFormat(t *testing.T) {
	cases := []struct {
		tag   uint16
		bits  int
		float bool
		ok    bool
	}{
		{3, 32, true, true},
		{1, 16, false, true},
		{1, 32, false, true},
		{0xFFFE, 32, true, true},
		{0xFFFE, 16, false, true},
		{9, 16, false, false},
	}
	for _, tc := range cases {
		isFloat, err := (wasapiMixFormat{tag: tc.tag, bits: tc.bits}).isFloat()
		if (err == nil) != tc.ok || (tc.ok && isFloat != tc.float) {
			t.Errorf("tag=%#x bits=%d -> isFloat=%v err=%v", tc.tag, tc.bits, isFloat, err)
		}
	}
}
