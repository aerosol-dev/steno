package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"steno/internal/filedialog"
	"steno/meetings"
	"steno/store"
)

// MeetingExportResult is returned by the native-dialog export binding.
// Cancelled is true when the user dismisses the save dialog.
type MeetingExportResult struct {
	Path      string `json:"path,omitempty"`
	Error     string `json:"error,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
}

// meetingExportPayload loads one meeting and renders the selected format
// from the current stored transcript, notes and summaries. It is separate
// from the native dialog so formatting and storage behavior can be tested
// headlessly.
func (a *App) meetingExportPayload(id, format string) (content, defaultName, ext string, err error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", "", "", errors.New("meeting id required")
	}
	format, err = meetings.NormalizeExportFormat(format)
	if err != nil {
		return "", "", "", err
	}
	st, err := a.openStore()
	if err != nil {
		return "", "", "", err
	}
	detail, err := st.GetSession(context.Background(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", "", "", errors.New("meeting not found")
		}
		return "", "", "", err
	}
	if detail.Kind != store.KindMeeting {
		return "", "", "", errors.New("session is not a meeting")
	}
	if format == meetings.ExportFormatMarkdown {
		content = meetings.ExportMarkdown(detail)
		ext = ".md"
	} else {
		content = meetings.ExportText(detail)
		ext = ".txt"
	}
	return content, meetings.ExportFilename(detail, format), ext, nil
}

// ExportMeeting opens a native save dialog for a saved meeting and writes
// either Markdown (notes + summaries + transcript) or plain text (transcript).
func (a *App) ExportMeeting(id, format string) MeetingExportResult {
	content, defaultName, ext, err := a.meetingExportPayload(id, format)
	if err != nil {
		return MeetingExportResult{Error: err.Error()}
	}
	if a.ctx == nil {
		return MeetingExportResult{Error: "export dialog unavailable"}
	}
	display := "Markdown (*.md)"
	pattern := "*.md"
	if ext == ".txt" {
		display = "Text (*.txt)"
		pattern = "*.txt"
	}

	// Prefer the desktop portal so the desktop's own file picker is used
	// (GTK on GNOME, Qt/Dolphin-style on KDE, etc.) and Flatpak needs no
	// broad home permission. Fall back to the Wails GTK dialog when no
	// portal service is available.
	path, portalErr := filedialog.Save(a.ctx, filedialog.Options{
		Title:       "Export meeting",
		DefaultName: defaultName,
		Filters:     []filedialog.Filter{{Name: display, Pattern: pattern}},
	})
	usedPortal := portalErr == nil
	switch {
	case errors.Is(portalErr, filedialog.ErrCancelled):
		return MeetingExportResult{Cancelled: true}
	case portalErr != nil && !errors.Is(portalErr, filedialog.ErrUnavailable):
		if errors.Is(portalErr, context.Canceled) || errors.Is(portalErr, context.DeadlineExceeded) {
			return MeetingExportResult{Error: "export dialog: " + portalErr.Error()}
		}
		return MeetingExportResult{Error: "export dialog: " + portalErr.Error()}
	case portalErr != nil:
		path, err = wailsruntime.SaveFileDialog(a.ctx, wailsruntime.SaveDialogOptions{
			DefaultFilename:      defaultName,
			Title:                "Export meeting",
			Filters:              []wailsruntime.FileFilter{{DisplayName: display, Pattern: pattern}},
			CanCreateDirectories: true,
		})
		if err != nil {
			return MeetingExportResult{Error: "export dialog: " + err.Error()}
		}
		path = strings.TrimSpace(path)
		if path == "" {
			return MeetingExportResult{Cancelled: true}
		}
		if filepath.Ext(path) == "" {
			path += ext
		}
	}
	path = strings.TrimSpace(path)
	if path == "" {
		if usedPortal {
			return MeetingExportResult{Error: "export dialog: portal returned an empty path"}
		}
		return MeetingExportResult{Cancelled: true}
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return MeetingExportResult{Error: "write export: " + err.Error()}
	}
	return MeetingExportResult{Path: path}
}
