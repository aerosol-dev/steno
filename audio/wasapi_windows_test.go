//go:build windows

package audio

import (
	"testing"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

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
		sub   wasapiSubFormat
		float bool
		ok    bool
	}{
		{3, 32, wasapiSubFormatUnknown, true, true},
		{1, 16, wasapiSubFormatUnknown, false, true},
		{1, 32, wasapiSubFormatUnknown, false, true},
		{0xFFFE, 32, wasapiSubFormatFloat, true, true},
		{0xFFFE, 32, wasapiSubFormatPCM, false, true},
		{0xFFFE, 16, wasapiSubFormatPCM, false, true},
		{0xFFFE, 32, wasapiSubFormatUnknown, false, false},
		{9, 16, wasapiSubFormatUnknown, false, false},
	}
	for _, tc := range cases {
		isFloat, err := (wasapiMixFormat{tag: tc.tag, bits: tc.bits, subFormat: tc.sub}).isFloat()
		if (err == nil) != tc.ok || (tc.ok && isFloat != tc.float) {
			t.Errorf("tag=%#x bits=%d sub=%v -> isFloat=%v err=%v", tc.tag, tc.bits, tc.sub, isFloat, err)
		}
	}
}

func TestParseWasapiExtensibleSubFormat(t *testing.T) {
	var layout wca.WAVEFORMATEX
	if unsafe.Offsetof(layout.CbSize) != 16 {
		t.Fatalf("WAVEFORMATEX CbSize offset = %d, want 16", unsafe.Offsetof(layout.CbSize))
	}
	cases := []struct {
		name string
		guid ole.GUID
		want wasapiSubFormat
	}{
		{"pcm", ksDataFormatSubtypePCM, wasapiSubFormatPCM},
		{"float", ksDataFormatSubtypeFloat, wasapiSubFormatFloat},
		{"unknown", *ole.NewGUID("{11111111-2222-3333-4444-555555555555}"), wasapiSubFormatUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := make([]byte, 40)
			wfx := (*wca.WAVEFORMATEX)(unsafe.Pointer(&buf[0]))
			wfx.WFormatTag = 0xFFFE
			wfx.NChannels = 1
			wfx.NSamplesPerSec = 48000
			wfx.NBlockAlign = 4
			wfx.WBitsPerSample = 32
			wfx.CbSize = 22
			*(*ole.GUID)(unsafe.Pointer(&buf[24])) = tc.guid
			got := parseWasapiMixFormat(wfx)
			if got.tag != 0xFFFE || got.bits != 32 || got.channels != 1 || got.rate != 48000 {
				t.Fatalf("parsed format = %+v", got)
			}
			if got.subFormat != tc.want {
				t.Fatalf("subformat = %v, want %v", got.subFormat, tc.want)
			}
		})
	}
}

func TestDefaultEndpointRolesPreferCommunicationsCapture(t *testing.T) {
	roles := defaultEndpointRoles(uint32(wca.ECapture))
	if len(roles) != 3 || roles[0] != uint32(wca.ECommunications) || roles[1] != uint32(wca.EMultimedia) || roles[2] != uint32(wca.EConsole) {
		t.Fatalf("capture roles = %v", roles)
	}
	roles = defaultEndpointRoles(uint32(wca.ERender))
	if len(roles) != 2 || roles[0] != uint32(wca.EMultimedia) || roles[1] != uint32(wca.EConsole) {
		t.Fatalf("render roles = %v", roles)
	}
}

func TestLoopbackAlignerPadsSilenceGap(t *testing.T) {
	a := &loopbackAligner{startQPC100: 1_000_000, dstRate: 16000}
	// One second after stream start: 10,000,000 QPC units (100 ns each).
	pad := a.padBefore(11_000_000)
	if len(pad) != 32000 {
		t.Fatalf("pad bytes = %d, want 32000", len(pad))
	}
	if a.emittedSamples != 16000 {
		t.Fatalf("emitted samples = %d, want 16000", a.emittedSamples)
	}
	// Tiny gaps are ignored so packet timestamp jitter does not add clicks.
	small := &loopbackAligner{startQPC100: 1_000_000, dstRate: 16000}
	if got := small.padBefore(1_000_000 + 50*625); got != nil {
		t.Fatalf("small gap padded %d bytes", len(got))
	}
	// Output samples advance the timeline even without qpc padding.
	small.addOutput(make([]byte, 1000))
	if small.emittedSamples != 500 {
		t.Fatalf("addOutput emitted = %d, want 500", small.emittedSamples)
	}
}
