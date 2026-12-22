//go:build windows

package notify

import "testing"

func TestWindowsNotificationTitle(t *testing.T) {
	cases := []struct {
		opts Options
		want string
	}{
		{Options{Title: "Meeting detected"}, "Meeting detected"},
		{Options{AppName: "steno", Body: "x"}, "steno"},
		{Options{Title: "  ", AppName: " steno "}, "steno"},
		{Options{Body: "x"}, "steno"},
	}
	for _, tc := range cases {
		if got := windowsNotificationTitle(tc.opts); got != tc.want {
			t.Errorf("windowsNotificationTitle(%+v) = %q, want %q", tc.opts, got, tc.want)
		}
	}
}

func TestWindowsNotificationCloseStaleIsNoop(t *testing.T) {
	oldGen := winNotifyGen
	n := &windowsNotification{gen: oldGen}
	if err := n.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := (*windowsNotification)(nil).Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}
