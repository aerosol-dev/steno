package runtimedir

import (
	"path/filepath"
	"testing"
)

func TestDirFor(t *testing.T) {
	if got := dirFor("linux", "/run/user/1000", `C:\unused`, "/tmp"); got != filepath.Join("/run/user/1000", "steno") {
		t.Fatalf("linux xdg = %q", got)
	}
	if got := dirFor("linux", "", `C:\unused`, "/tmp"); got != filepath.Join("/tmp", "steno") {
		t.Fatalf("linux fallback = %q", got)
	}
	if got := dirFor("windows", `C:\unused`, `C:\Users\me\AppData\Local`, `C:\Temp`); got != filepath.Join(`C:\Users\me\AppData\Local`, "steno", "run") {
		t.Fatalf("windows local = %q", got)
	}
	if got := dirFor("windows", "", "", `C:\Temp`); got != filepath.Join(`C:\Temp`, "steno") {
		t.Fatalf("windows fallback = %q", got)
	}
}
