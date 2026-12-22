//go:build windows

package meetingdetect

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
	"golang.org/x/sys/windows"
)

var (
	user32MeetDetect             = syscall.NewLazyDLL("user32.dll")
	procGetWindowTextLengthW     = user32MeetDetect.NewProc("GetWindowTextLengthW")
	procGetWindowTextW           = user32MeetDetect.NewProc("GetWindowTextW")
	enumWindowsCollectMu         sync.Mutex
	enumWindowsHwnds             []windows.HWND
	enumWindowsCallback          = windows.NewCallback(collectEnumWindow)
	ignoreWindowsSystemAudioBins = map[string]bool{
		"audiodg":                 true,
		"svchost":                 true,
		"system":                  true,
		"registry":                true,
		"dwm":                     true,
		"shellexperiencehost":     true,
		"systemsettings":          true,
		"searchhost":              true,
		"startmenuexperiencehost": true,
		"lockapp":                 true,
	}
)

func collectEnumWindow(hwnd windows.HWND, lparam uintptr) uintptr {
	_ = lparam
	enumWindowsHwnds = append(enumWindowsHwnds, hwnd)
	return 1
}

func probe(ctx context.Context) Snapshot {
	var s Snapshot
	if ctx.Err() != nil {
		return s
	}
	s.Windows = probeWindows(ctx)
	if ctx.Err() == nil {
		s.Audio = probeAudio(ctx)
	}
	return s
}

func probeWindows(ctx context.Context) []WindowSignal {
	enumWindowsCollectMu.Lock()
	defer enumWindowsCollectMu.Unlock()
	enumWindowsHwnds = enumWindowsHwnds[:0]
	if err := windows.EnumWindows(enumWindowsCallback, nil); err != nil {
		enumWindowsHwnds = nil
		return nil
	}
	hwnds := append([]windows.HWND(nil), enumWindowsHwnds...)
	enumWindowsHwnds = enumWindowsHwnds[:0]
	self := os.Getpid()
	cache := map[uint32]procInfo{}
	out := make([]WindowSignal, 0, len(hwnds))
	for _, hwnd := range hwnds {
		if ctx.Err() != nil {
			break
		}
		if !windows.IsWindowVisible(hwnd) {
			continue
		}
		title := windowTitle(hwnd)
		if title == "" {
			continue
		}
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || pid == 0 {
			continue
		}
		if int(pid) == self {
			continue
		}
		info, ok := cache[pid]
		if !ok {
			info = processInfo(pid)
			cache[pid] = info
		}
		if info.ignore || info.binary == "" {
			continue
		}
		out = append(out, WindowSignal{
			Class:  windowClassName(hwnd),
			Title:  title,
			PID:    int(pid),
			Binary: info.binary,
		})
	}
	return out
}

func windowTitle(hwnd windows.HWND) string {
	n, _, _ := procGetWindowTextLengthW.Call(uintptr(hwnd))
	if n == 0 {
		return ""
	}
	buf := make([]uint16, int(n)+1)
	copied, _, _ := procGetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if copied == 0 {
		return ""
	}
	return strings.TrimSpace(windows.UTF16ToString(buf[:copied]))
}

func windowClassName(hwnd windows.HWND) string {
	buf := make([]uint16, 256)
	n, err := windows.GetClassName(hwnd, &buf[0], int32(len(buf)))
	if err != nil || n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

type procInfo struct {
	binary string
	ignore bool
}

func processInfo(pid uint32) procInfo {
	if pid == 0 {
		return procInfo{ignore: true}
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return procInfo{ignore: true}
	}
	defer func() { _ = windows.CloseHandle(h) }()
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil || size == 0 {
		return procInfo{ignore: true}
	}
	bin := processBaseName(windows.UTF16ToString(buf[:size]))
	if bin == "" || ignoreAudioProc(bin, bin) {
		return procInfo{ignore: true}
	}
	return procInfo{binary: bin}
}

func processBaseName(path string) string {
	path = strings.TrimSpace(path)
	if i := strings.LastIndexAny(path, `\/`); i >= 0 {
		path = path[i+1:]
	}
	path = strings.ToLower(path)
	return strings.TrimSuffix(path, ".exe")
}

func ignoreWindowsSystemAudio(binary string) bool {
	return ignoreWindowsSystemAudioBins[strings.ToLower(strings.TrimSpace(binary))]
}

func newWindowsDeviceEnumerator() (*wca.IMMDeviceEnumerator, error) {
	var enumerator *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(
		wca.CLSID_MMDeviceEnumerator,
		0,
		wca.CLSCTX_ALL,
		wca.IID_IMMDeviceEnumerator,
		&enumerator,
	); err != nil {
		return nil, err
	}
	if enumerator == nil {
		return nil, fmt.Errorf("meetingdetect: device enumerator is nil")
	}
	return enumerator, nil
}

func winCOMInit() (func(), error) {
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
		return nil, err
	}
	return ole.CoUninitialize, nil
}

func probeAudio(ctx context.Context) []AudioSignal {
	results := make(chan []AudioSignal, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		cleanup, err := winCOMInit()
		if err != nil {
			results <- nil
			return
		}
		defer cleanup()
		results <- collectAudioSessions(ctx)
	}()
	select {
	case out := <-results:
		return out
	case <-ctx.Done():
		return nil
	}
}

func collectAudioSessions(ctx context.Context) []AudioSignal {
	enumerator, err := newWindowsDeviceEnumerator()
	if err != nil {
		return nil
	}
	defer enumerator.Release()

	var collection *wca.IMMDeviceCollection
	if err := enumerator.EnumAudioEndpoints(uint32(wca.ECapture), wca.DEVICE_STATE_ACTIVE, &collection); err != nil || collection == nil {
		return nil
	}
	defer collection.Release()

	var deviceCount uint32
	if err := collection.GetCount(&deviceCount); err != nil {
		return nil
	}
	seen := map[uint32]bool{}
	var out []AudioSignal
	for i := uint32(0); i < deviceCount; i++ {
		if ctx.Err() != nil {
			break
		}
		var device *wca.IMMDevice
		if err := collection.Item(i, &device); err != nil || device == nil {
			continue
		}
		collectDeviceMicSessions(device, seen, &out)
		device.Release()
	}
	return out
}

func collectDeviceMicSessions(device *wca.IMMDevice, seen map[uint32]bool, out *[]AudioSignal) {
	var manager *wca.IAudioSessionManager2
	if err := device.Activate(wca.IID_IAudioSessionManager2, wca.CLSCTX_ALL, nil, &manager); err != nil || manager == nil {
		return
	}
	defer manager.Release()

	var sessions *wca.IAudioSessionEnumerator
	if err := manager.GetSessionEnumerator(&sessions); err != nil || sessions == nil {
		return
	}
	defer sessions.Release()

	var count int
	if err := sessions.GetCount(&count); err != nil {
		return
	}
	for i := 0; i < count; i++ {
		var ctrl *wca.IAudioSessionControl
		if err := sessions.GetSession(i, &ctrl); err != nil || ctrl == nil {
			continue
		}
		var state uint32
		if err := ctrl.GetState(&state); err != nil || state != wca.AudioSessionStateActive {
			ctrl.Release()
			continue
		}
		var asc2 *wca.IAudioSessionControl2
		if err := ctrl.PutQueryInterface(wca.IID_IAudioSessionControl2, &asc2); err != nil || asc2 == nil {
			ctrl.Release()
			continue
		}
		var pid uint32
		if err := asc2.GetProcessId(&pid); err == nil && pid != 0 && !seen[pid] {
			info := processInfo(pid)
			if info.binary != "" && !info.ignore && !ignoreWindowsSystemAudio(info.binary) {
				seen[pid] = true
				*out = append(*out, AudioSignal{
					PID:    int(pid),
					Binary: info.binary,
					Name:   info.binary,
				})
			}
		}
		asc2.Release()
		ctrl.Release()
	}
}
