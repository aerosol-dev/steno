package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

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
	path, err := wailsruntime.SaveFileDialog(a.ctx, wailsruntime.SaveDialogOptions{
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
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return MeetingExportResult{Error: "write export: " + err.Error()}
	}
	return MeetingExportResult{Path: path}
}
