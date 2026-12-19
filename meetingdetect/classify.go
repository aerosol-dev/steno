package meetingdetect

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type appSpec struct {
	key      string
	label    string
	classes  []string
	binaries []string
	titles   []*regexp.Regexp
	browser  bool
}

var (
	appSpecs = []appSpec{
		{
			key:      "zoom",
			label:    "Zoom",
			classes:  []string{"zoom", "zoom-client", "us.zoom.zoom"},
			binaries: []string{"zoom", "zoom-client", "zoom.us"},
			titles: []*regexp.Regexp{
				regexp.MustCompile(`(?i)\bzoom\s+(meeting|webinar)\b`),
				regexp.MustCompile(`(?i)\bzoom\s+workplace\b`),
			},
		},
		{
			key:      "teams",
			label:    "Microsoft Teams",
			classes:  []string{"teams", "teams-for-linux", "microsoft teams", "ms-teams"},
			binaries: []string{"teams", "teams-for-linux", "teams.exe", "ms-teams", "ms-teams.exe"},
			titles: []*regexp.Regexp{
				regexp.MustCompile(`(?i)\b(microsoft\s+)?teams\b.*\b(meeting|call)\b`),
				regexp.MustCompile(`(?i)\b(meeting|call)\b.*\b(microsoft\s+)?teams\b`),
			},
		},
		{
			key:      "discord",
			label:    "Discord",
			classes:  []string{"discord", "discord-phoenix", "discord-canary", "discord-ptb", "vesktop", "vesktop-bin"},
			binaries: []string{"discord", "discord-phoenix", "discord-canary", "discord-ptb", "discordptb", "vesktop"},
			titles: []*regexp.Regexp{
				regexp.MustCompile(`(?i)\b(voice|call|screen\s*share|screen\s*sharing|stage)\b`),
			},
		},
		{
			key:      "slack",
			label:    "Slack",
			classes:  []string{"slack", "slack-desktop"},
			binaries: []string{"slack", "slack.exe"},
			titles: []*regexp.Regexp{
				regexp.MustCompile(`(?i)\bhuddle\b`),
			},
		},
	}

	browserSpec = appSpec{
		key:      "browser-call",
		label:    "Browser call",
		classes:  []string{"firefox", "firefox-esr", "librewolf", "zen", "chrome", "google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "brave-browser", "brave", "microsoft-edge", "microsoft-edge-stable", "msedge", "vivaldi", "vivaldi-stable", "opera"},
		binaries: []string{"firefox", "firefox-esr", "librewolf", "zen", "zen-browser", "chrome", "google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "brave", "brave-browser", "msedge", "microsoft-edge", "microsoft-edge-stable", "vivaldi", "vivaldi-stable", "opera"},
		browser:  true,
	}

	stripBrowserSuffix = regexp.MustCompile(`(?i)\s*-\s*(?:Google Chrome|Brave|Microsoft Edge|Safari|Mozilla Firefox|Firefox|Arc|Vivaldi|Zen Browser|Zen|Chromium)\s*$`)
	meetTitlePrefix    = regexp.MustCompile(`(?i)^Meet\s*-\s*(.+)$`)
	meetCode           = regexp.MustCompile(`(?i)\b[a-z]{3}-[a-z]{4}-[a-z]{3}\b`)

	ignoreWindowClasses = map[string]bool{
		"steno": true, "steno-live": true, "steno-dashboard": true, "steno-meetbar": true,
		"steno-settings": true, "dev.aerosol.steno": true,
	}
	ignoreAudioBinaries = map[string]bool{
		"pw-record": true, "parec": true, "pacat": true, "pw-cat": true,
		"steno": true, "steno-live": true, "steno-dashboard": true, "steno-meetbar": true,
		"steno-asr-worker": true, "stenod": true,
	}
)

func normalized(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func matchesAny(value string, list []string) bool {
	v := normalized(value)
	if v == "" {
		return false
	}
	for _, item := range list {
		if v == normalized(item) {
			return true
		}
	}
	return false
}

func containsAny(value string, list []string) bool {
	v := normalized(value)
	if v == "" {
		return false
	}
	for _, item := range list {
		if strings.Contains(v, normalized(item)) {
			return true
		}
	}
	return false
}

func lookupApp(binary, name string) *appSpec {
	values := []string{binary, name}
	for i := range appSpecs {
		spec := &appSpecs[i]
		for _, v := range values {
			if matchesAny(v, spec.binaries) || matchesAny(v, spec.classes) || containsAny(v, spec.binaries) {
				return spec
			}
		}
	}
	for _, v := range values {
		if matchesAny(v, browserSpec.binaries) || containsAny(v, browserSpec.binaries) {
			return &browserSpec
		}
	}
	return nil
}

func ignoreAudioProc(binary, name string) bool {
	bin := normalized(filepath.Base(strings.TrimSpace(binary)))
	appName := normalized(name)
	if ignoreAudioBinaries[bin] || ignoreAudioBinaries[appName] {
		return true
	}
	return strings.Contains(bin, "steno") || strings.Contains(appName, "steno")
}

func windowForApp(s Snapshot, spec *appSpec, pid int) (WindowSignal, bool) {
	var candidates []WindowSignal
	for _, w := range s.Windows {
		if w.Hidden || ignoreWindowClasses[normalized(w.Class)] {
			continue
		}
		classMatch := matchesAny(w.Class, spec.classes) || containsAny(w.Class, spec.binaries)
		pidMatch := pid > 0 && w.PID == pid
		if !classMatch && !pidMatch {
			continue
		}
		candidates = append(candidates, w)
	}
	if len(candidates) == 0 {
		return WindowSignal{}, false
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		iMatch := pid > 0 && candidates[i].PID == pid
		jMatch := pid > 0 && candidates[j].PID == pid
		if iMatch != jMatch {
			return iMatch
		}
		return len(candidates[i].Title) > len(candidates[j].Title)
	})
	return candidates[0], true
}

func browserSite(title string) (key, label, clean string, ok bool) {
	clean = strings.TrimSpace(stripBrowserSuffix.ReplaceAllString(strings.TrimSpace(title), ""))
	if clean == "" {
		return "", "", "", false
	}
	if m := meetTitlePrefix.FindStringSubmatch(clean); m != nil {
		return "google-meet", "Google Meet", clean, true
	}
	lower := strings.ToLower(clean)
	if meetCode.MatchString(clean) && strings.Contains(lower, "meet") {
		return "google-meet", "Google Meet", clean, true
	}
	if strings.Contains(lower, "google meet") {
		return "google-meet", "Google Meet", clean, true
	}
	if strings.Contains(lower, "zoom meeting") || strings.Contains(lower, "zoom webinar") {
		return "zoom-web", "Zoom Web", clean, true
	}
	if strings.Contains(lower, "microsoft teams") && (strings.Contains(lower, "meeting") || strings.Contains(lower, "call")) {
		return "teams-web", "Teams Web", clean, true
	}
	return "", "", "", false
}

func titleMatch(w WindowSignal, spec *appSpec) bool {
	for _, re := range spec.titles {
		if re.MatchString(w.Title) {
			return true
		}
	}
	return false
}

func candidate(spec *appSpec, title, reason string, confidence float64) Result {
	return Result{
		Detected:   confidence >= ConfidenceThreshold,
		App:        spec.key,
		Label:      spec.label,
		Title:      title,
		Confidence: confidence,
		Reason:     reason,
	}
}

func better(cand, best Result) bool {
	if !best.Detected {
		if cand.Detected {
			return true
		}
		if best.App == "" {
			return true
		}
	}
	if cand.Confidence != best.Confidence {
		return cand.Confidence > best.Confidence
	}
	if cand.Detected != best.Detected {
		return cand.Detected
	}
	return cand.App < best.App
}

// Classify evaluates microphone owners first, then uses window titles for
// the meeting title and browser site. Native call apps require an active
// microphone stream, matching OpenWhisper and avoiding prompts for apps that
// are merely open.
func Classify(s Snapshot) Result {
	var best Result
	for _, audio := range s.Audio {
		if ignoreAudioProc(audio.Binary, audio.Name) {
			continue
		}
		spec := lookupApp(audio.Binary, audio.Name)
		if spec == nil {
			continue
		}
		if spec == &browserSpec {
			win, hasWin := windowForApp(s, spec, audio.PID)
			if hasWin {
				if key, label, clean, ok := browserSite(win.Title); ok {
					site := browserSpec
					site.key, site.label = key, label
					reason := fmt.Sprintf("%s microphone stream with matching browser tab", label)
					cand := candidate(&site, clean, reason, 0.86)
					if better(cand, best) {
						best = cand
					}
					continue
				}
			}
			cand := candidate(&browserSpec, "", "browser microphone active, meeting page not recognized", 0.45)
			if better(cand, best) {
				best = cand
			}
			continue
		}
		win, hasWin := windowForApp(s, spec, audio.PID)
		title := ""
		if hasWin {
			title = win.Title
		}
		confidence := 0.90
		reason := fmt.Sprintf("%s microphone stream", spec.label)
		if hasWin && titleMatch(win, spec) {
			confidence = 0.95
			reason = fmt.Sprintf("%s microphone stream and %s window title", spec.label, spec.key)
		}
		cand := candidate(spec, title, reason, confidence)
		if better(cand, best) {
			best = cand
		}
	}
	if best.Detected {
		return best
	}
	if best.App != "" {
		return best
	}
	return Result{Reason: "no active call microphone stream"}
}
