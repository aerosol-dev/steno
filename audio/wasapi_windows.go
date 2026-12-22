//go:build windows

// Windows capture: WASAPI shared-mode microphone or render-endpoint
// loopback. The capture thread is locked to one OS thread, initializes COM
// in the multithreaded apartment and converts the shared mix format to the
// project wire format (16 kHz mono s16le).
package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

const (
	loopbackPrefix    = "loopback:"
	wasapiBufferTicks = 1_000_000 // 100 ms in REFERENCE_TIME units
	wasapiPollEvery   = 10 * time.Millisecond
)

// WAVEFORMATEXTENSIBLE subtypes. The SubFormat GUID starts at byte 24 of
// the 40-byte WAVEFORMATEXTENSIBLE structure: 18-byte WAVEFORMATEX, two-byte
// valid-bits union, alignment padding, four-byte channel mask, then GUID.
var (
	ksDataFormatSubtypePCM = ole.GUID{
		Data1: 0x00000001, Data2: 0x0000, Data3: 0x0010,
		Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71},
	}
	ksDataFormatSubtypeFloat = ole.GUID{
		Data1: 0x00000003, Data2: 0x0000, Data3: 0x0010,
		Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71},
	}
)

type wasapiSubFormat uint8

const (
	wasapiSubFormatUnknown wasapiSubFormat = iota
	wasapiSubFormatPCM
	wasapiSubFormatFloat
)

var (
	qpcKernel32 = syscall.NewLazyDLL("kernel32.dll")
	procQPC     = qpcKernel32.NewProc("QueryPerformanceCounter")
	procQPCFreq = qpcKernel32.NewProc("QueryPerformanceFrequency")
)

func queryQPC100() uint64 {
	var counter, freq int64
	if ok, _, _ := procQPC.Call(uintptr(unsafe.Pointer(&counter))); ok == 0 {
		return 0
	}
	if ok, _, _ := procQPCFreq.Call(uintptr(unsafe.Pointer(&freq))); ok == 0 || freq <= 0 {
		return 0
	}
	ticks := uint64(counter)
	f := uint64(freq)
	return ticks/f*10_000_000 + ticks%f*10_000_000/f
}

// loopbackAligner inserts silence when WASAPI render loopback produces no
// packets during silence, so the system channel stays aligned with the
// continuous microphone channel. WASAPI loopback packet qpcPosition is in
// 100 ns units.
type loopbackAligner struct {
	startQPC100    uint64
	emittedSamples int64
	dstRate        int
}

func newLoopbackAligner(rate int) *loopbackAligner {
	if rate <= 0 {
		rate = 16000
	}
	return &loopbackAligner{startQPC100: queryQPC100(), dstRate: rate}
}

func (a *loopbackAligner) padBefore(qpcPosition uint64) []byte {
	if a == nil || a.startQPC100 == 0 || qpcPosition == 0 || qpcPosition <= a.startQPC100 {
		return nil
	}
	delta := qpcPosition - a.startQPC100
	target := int64(delta) * int64(a.dstRate) / 10_000_000
	if target <= a.emittedSamples {
		return nil
	}
	gap := target - a.emittedSamples
	// Ignore sub-10ms jitter so ordinary packet timestamp rounding does
	// not insert tiny clicks between every packet.
	if gap < int64(a.dstRate/100) {
		return nil
	}
	a.emittedSamples = target
	return make([]byte, int(gap)*2)
}

func (a *loopbackAligner) addOutput(pcm []byte) {
	if a != nil {
		a.emittedSamples += int64(len(pcm) / 2)
	}
}

func comInit() (func(), error) {
	err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED)
	if err != nil {
		if oe, ok := err.(*ole.OleError); ok {
			switch oe.Code() {
			case 1: // S_FALSE: already initialized on this thread
				return ole.CoUninitialize, nil
			case 0x80010106: // RPC_E_CHANGED_MODE
				return func() {}, nil
			}
		}
		return nil, fmt.Errorf("audio: CoInitializeEx: %w", err)
	}
	return ole.CoUninitialize, nil
}

func runCOM[T any](fn func() (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		cleanup, err := comInit()
		if err != nil {
			ch <- result{err: err}
			return
		}
		defer cleanup()
		v, err := fn()
		ch <- result{value: v, err: err}
	}()
	r := <-ch
	return r.value, r.err
}

func splitDevice(device string) (loopback bool, id string) {
	device = strings.TrimSpace(device)
	if strings.HasPrefix(device, loopbackPrefix) {
		return true, strings.TrimPrefix(device, loopbackPrefix)
	}
	return false, device
}

func newDeviceEnumerator() (*wca.IMMDeviceEnumerator, error) {
	var enumerator *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(
		wca.CLSID_MMDeviceEnumerator,
		0,
		wca.CLSCTX_ALL,
		wca.IID_IMMDeviceEnumerator,
		&enumerator,
	); err != nil {
		return nil, fmt.Errorf("audio: create device enumerator: %w", err)
	}
	if enumerator == nil {
		return nil, errors.New("audio: device enumerator is nil")
	}
	return enumerator, nil
}

func deviceID(device *wca.IMMDevice) (string, error) {
	var id string
	if err := device.GetId(&id); err != nil {
		return "", err
	}
	if strings.TrimSpace(id) == "" {
		return "", errors.New("audio: empty endpoint id")
	}
	return id, nil
}

func deviceFriendlyName(device *wca.IMMDevice, fallback string) string {
	var store *wca.IPropertyStore
	if err := device.OpenPropertyStore(wca.STGM_READ, &store); err != nil || store == nil {
		return fallback
	}
	defer store.Release()
	var pv wca.PROPVARIANT
	if err := store.GetValue(&wca.PKEY_Device_FriendlyName, &pv); err != nil {
		return fallback
	}
	if pv.VT == ole.VT_LPWSTR || pv.VT == ole.VT_BSTR {
		if name := strings.TrimSpace(pv.String()); name != "" {
			return name
		}
		return fallback
	}
	_ = ole.VariantClear(&pv.VARIANT)
	return fallback
}

type endpointInfo struct {
	id        string
	label     string
	isDefault bool
}

func enumerateEndpoints(flow uint32) ([]endpointInfo, error) {
	return runCOM(func() ([]endpointInfo, error) {
		enumerator, err := newDeviceEnumerator()
		if err != nil {
			return nil, err
		}
		defer enumerator.Release()

		defaultID := ""
		if def, err := defaultEndpointDevice(enumerator, flow); err == nil && def != nil {
			if id, idErr := deviceID(def); idErr == nil {
				defaultID = id
			}
			def.Release()
		}

		var collection *wca.IMMDeviceCollection
		if err := enumerator.EnumAudioEndpoints(flow, wca.DEVICE_STATE_ACTIVE, &collection); err != nil {
			return nil, fmt.Errorf("audio: enumerate endpoints: %w", err)
		}
		defer collection.Release()
		var count uint32
		if err := collection.GetCount(&count); err != nil {
			return nil, err
		}
		out := make([]endpointInfo, 0, count)
		for i := uint32(0); i < count; i++ {
			var dev *wca.IMMDevice
			if err := collection.Item(i, &dev); err != nil || dev == nil {
				continue
			}
			id, idErr := deviceID(dev)
			if idErr != nil {
				dev.Release()
				continue
			}
			label := deviceFriendlyName(dev, id)
			out = append(out, endpointInfo{id: id, label: label, isDefault: id == defaultID})
			dev.Release()
		}
		return out, nil
	})
}

// defaultEndpointRoles prefers the Windows communications device for
// capture (what voice chat and dictation use) and falls back to multimedia
// and console roles. The second GetDefaultAudioEndpoint parameter is ERole,
// not DEVICE_STATE_ACTIVE.
func defaultEndpointRoles(flow uint32) []uint32 {
	if flow == uint32(wca.ECapture) {
		return []uint32{uint32(wca.ECommunications), uint32(wca.EMultimedia), uint32(wca.EConsole)}
	}
	return []uint32{uint32(wca.EMultimedia), uint32(wca.EConsole)}
}

func defaultEndpointDevice(enumerator *wca.IMMDeviceEnumerator, flow uint32) (*wca.IMMDevice, error) {
	var lastErr error
	for _, role := range defaultEndpointRoles(flow) {
		var device *wca.IMMDevice
		err := enumerator.GetDefaultAudioEndpoint(flow, role, &device)
		if err == nil && device != nil {
			return device, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no default endpoint")
	}
	return nil, fmt.Errorf("audio: default endpoint: %w", lastErr)
}

func defaultEndpointID(flow uint32) (string, error) {
	return runCOM(func() (string, error) {
		enumerator, err := newDeviceEnumerator()
		if err != nil {
			return "", err
		}
		defer enumerator.Release()
		device, err := defaultEndpointDevice(enumerator, flow)
		if err != nil {
			return "", err
		}
		defer device.Release()
		return deviceID(device)
	})
}

func selectEndpoint(enumerator *wca.IMMDeviceEnumerator, flow uint32, id string) (*wca.IMMDevice, error) {
	if strings.TrimSpace(id) == "" {
		return defaultEndpointDevice(enumerator, flow)
	}
	var collection *wca.IMMDeviceCollection
	if err := enumerator.EnumAudioEndpoints(flow, wca.DEVICE_STATE_ACTIVE, &collection); err != nil {
		return nil, fmt.Errorf("audio: enumerate endpoints: %w", err)
	}
	defer collection.Release()
	var count uint32
	if err := collection.GetCount(&count); err != nil {
		return nil, err
	}
	for i := uint32(0); i < count; i++ {
		var device *wca.IMMDevice
		if err := collection.Item(i, &device); err != nil || device == nil {
			continue
		}
		got, err := deviceID(device)
		if err == nil && got == id {
			return device, nil
		}
		device.Release()
	}
	return nil, fmt.Errorf("audio: endpoint not found: %s", id)
}

type captureSession struct {
	stopCh   chan struct{}
	stopOnce sync.Once
	done     chan struct{}
	mu       sync.Mutex
	err      error
}

func startCapture(ctx context.Context, opts Options, sink func([]byte) error) (*captureSession, error) {
	opts.fillDefaults()
	if opts.SampleRate != 16000 || opts.Channels != 1 {
		return nil, fmt.Errorf("audio: WASAPI capture outputs 16 kHz mono, got %d Hz %d channels", opts.SampleRate, opts.Channels)
	}
	s := &captureSession{
		stopCh: make(chan struct{}),
		done:   make(chan struct{}),
	}
	ready := make(chan error, 1)
	var readyOnce sync.Once
	sendReady := func(err error) {
		readyOnce.Do(func() { ready <- err })
	}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := runWasapiCapture(ctx, opts, sink, s.stopCh, sendReady)
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
		close(s.done)
		sendReady(err)
	}()
	if err := <-ready; err != nil {
		<-s.done
		return nil, err
	}
	return s, nil
}

func (s *captureSession) resultErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *captureSession) stop() error {
	s.stopOnce.Do(func() { close(s.stopCh) })
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func runWasapiCapture(ctx context.Context, opts Options, sink func([]byte) error, stopCh <-chan struct{}, ready func(error)) error {
	cleanup, err := comInit()
	if err != nil {
		return err
	}
	defer cleanup()

	enumerator, err := newDeviceEnumerator()
	if err != nil {
		return err
	}
	defer enumerator.Release()

	loopback, endpointID := splitDevice(opts.Device)
	flow := uint32(wca.ECapture)
	if loopback {
		flow = uint32(wca.ERender)
	}
	device, err := selectEndpoint(enumerator, flow, endpointID)
	if err != nil {
		return err
	}
	defer device.Release()

	var client *wca.IAudioClient
	if err := device.Activate(wca.IID_IAudioClient, wca.CLSCTX_ALL, nil, &client); err != nil {
		return fmt.Errorf("audio: activate audio client: %w", err)
	}
	if client == nil {
		return errors.New("audio: audio client is nil")
	}
	defer client.Release()

	var wfx *wca.WAVEFORMATEX
	if err := client.GetMixFormat(&wfx); err != nil || wfx == nil {
		if err != nil {
			return fmt.Errorf("audio: get mix format: %w", err)
		}
		return errors.New("audio: mix format is nil")
	}
	format := parseWasapiMixFormat(wfx)
	downmix := "mono"
	preamp := "unity"
	if format.channels > 1 {
		downmix = "peak"
	}
	if !loopback {
		preamp = "agc(max 40x)"
	}
	if Debugf != nil {
		epID, _ := deviceID(device)
		epName := deviceFriendlyName(device, epID)
		Debugf("audio: capture endpoint %q (%s) tag=%#x cbSize=%d channels=%d rate=%d bits=%d block=%d subformat=%d downmix=%s preamp=%s",
			epName, epID, wfx.WFormatTag, wfx.CbSize, wfx.NChannels, wfx.NSamplesPerSec, wfx.WBitsPerSample, wfx.NBlockAlign, format.subFormat, downmix, preamp)
	}
	flags := uint32(0)
	if loopback {
		flags |= wca.AUDCLNT_STREAMFLAGS_LOOPBACK
	}
	if err := client.Initialize(
		wca.AUDCLNT_SHAREMODE_SHARED,
		flags,
		wca.REFERENCE_TIME(wasapiBufferTicks),
		0,
		wfx,
		nil,
	); err != nil {
		ole.CoTaskMemFree(uintptr(unsafe.Pointer(wfx)))
		return fmt.Errorf("audio: initialize audio client: %w", err)
	}
	ole.CoTaskMemFree(uintptr(unsafe.Pointer(wfx)))

	isFloat, err := format.isFloat()
	if err != nil {
		return err
	}
	converter, err := newPCMConverter(format.rate, format.channels, format.bits, isFloat, opts.SampleRate)
	if err != nil {
		return err
	}
	converter.EnableDCBlock()
	if format.channels > 1 {
		converter.SetPeakDownmix(true)
	}
	if !loopback {
		converter.EnableAGC()
	}
	if format.blockAlign != format.channels*(format.bits/8) {
		return fmt.Errorf("audio: unsupported mix block align %d for %d channels of %d-bit", format.blockAlign, format.channels, format.bits)
	}

	var capture *wca.IAudioCaptureClient
	if err := client.GetService(wca.IID_IAudioCaptureClient, &capture); err != nil {
		return fmt.Errorf("audio: get capture client: %w", err)
	}
	if capture == nil {
		return errors.New("audio: capture client is nil")
	}
	defer capture.Release()

	var aligner *loopbackAligner
	if loopback {
		aligner = newLoopbackAligner(opts.SampleRate)
	}
	if err := client.Start(); err != nil {
		return fmt.Errorf("audio: start capture: %w", err)
	}
	defer client.Stop()
	var peak int
	rawSink := sink
	sink = func(pcm []byte) error {
		for i := 0; i+1 < len(pcm); i += 2 {
			v := int(int16(binary.LittleEndian.Uint16(pcm[i : i+2])))
			if v < 0 {
				v = -v
			}
			if v > peak {
				peak = v
			}
		}
		return rawSink(pcm)
	}
	defer func() {
		if Debugf != nil {
			Debugf("audio: capture peak sample %d (%.4f full scale)", peak, float64(peak)/32768)
		}
	}()
	ready(nil)

	ticker := time.NewTicker(wasapiPollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stopCh:
			if tail := converter.Flush(); len(tail) > 0 {
				if err := sink(tail); err != nil {
					return err
				}
			}
			return nil
		default:
		}
		if err := drainCapturePackets(capture, converter, format.blockAlign, sink, aligner); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stopCh:
			if tail := converter.Flush(); len(tail) > 0 {
				if err := sink(tail); err != nil {
					return err
				}
			}
			return nil
		case <-ticker.C:
		}
	}
}

type wasapiMixFormat struct {
	rate       int
	channels   int
	bits       int
	blockAlign int
	tag        uint16
	subFormat  wasapiSubFormat
}

// parseWasapiMixFormat reads WAVEFORMATEXTENSIBLE's SubFormat GUID instead
// of guessing from the bit depth. Interpreting 32-bit PCM as float makes
// normal speech nearly silent and only very loud peaks decode.
func parseWasapiMixFormat(wfx *wca.WAVEFORMATEX) wasapiMixFormat {
	f := wasapiMixFormat{
		rate:       int(wfx.NSamplesPerSec),
		channels:   int(wfx.NChannels),
		bits:       int(wfx.WBitsPerSample),
		blockAlign: int(wfx.NBlockAlign),
		tag:        wfx.WFormatTag,
	}
	if f.tag == 0xFFFE && wfx.CbSize >= 22 {
		guid := *(*ole.GUID)(unsafe.Add(unsafe.Pointer(wfx), 24))
		switch guid {
		case ksDataFormatSubtypePCM:
			f.subFormat = wasapiSubFormatPCM
		case ksDataFormatSubtypeFloat:
			f.subFormat = wasapiSubFormatFloat
		}
	}
	return f
}

func (f wasapiMixFormat) isFloat() (bool, error) {
	switch f.tag {
	case 3: // WAVE_FORMAT_IEEE_FLOAT
		return true, nil
	case 1: // WAVE_FORMAT_PCM
		return false, nil
	case 0xFFFE: // WAVE_FORMAT_EXTENSIBLE
		switch f.subFormat {
		case wasapiSubFormatFloat:
			return true, nil
		case wasapiSubFormatPCM:
			return false, nil
		}
		return false, fmt.Errorf("audio: unsupported WASAPI extensible subformat bits=%d", f.bits)
	}
	return false, fmt.Errorf("audio: unsupported WASAPI mix format tag=%#x bits=%d", f.tag, f.bits)
}

func drainCapturePackets(capture *wca.IAudioCaptureClient, converter *pcmConverter, blockAlign int, sink func([]byte) error, aligner *loopbackAligner) error {
	for {
		var next uint32
		if err := capture.GetNextPacketSize(&next); err != nil {
			return fmt.Errorf("audio: capture packet size: %w", err)
		}
		if next == 0 {
			return nil
		}
		var data *byte
		var frames, flags uint32
		var devicePos, qpcPos uint64
		if err := capture.GetBuffer(&data, &frames, &flags, &devicePos, &qpcPos); err != nil {
			return fmt.Errorf("audio: capture buffer: %w", err)
		}
		if pad := aligner.padBefore(qpcPos); len(pad) > 0 {
			if err := sink(pad); err != nil {
				_ = capture.ReleaseBuffer(frames)
				return err
			}
		}
		var pcm []byte
		size := int(frames) * blockAlign
		if flags&wca.AUDCLNT_BUFFERFLAGS_SILENT != 0 || data == nil || size == 0 {
			pcm = make([]byte, size)
		} else {
			pcm = unsafe.Slice(data, size)
		}
		out := converter.Feed(pcm)
		aligner.addOutput(out)
		if len(out) > 0 {
			if err := sink(out); err != nil {
				_ = capture.ReleaseBuffer(frames)
				return err
			}
		}
		if err := capture.ReleaseBuffer(frames); err != nil {
			return fmt.Errorf("audio: release capture buffer: %w", err)
		}
	}
}
