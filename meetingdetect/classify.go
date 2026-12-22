package meetingdetect

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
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
			classes:  []string{"teams", "teams-for-linux", "microsoft teams", "ms-teams", "rusty-teams", "io.github.danieldaeschle.rustyteams"},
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
	callTitleWord      = regexp.MustCompile(`(?i)\b(call|meeting|voice|huddle|webinar|conference)\b`)
	meetTitlePrefix    = regexp.MustCompile(`(?i)^Meet\s*-\s*(.+)$`)
	meetCode           = regexp.MustCompile(`(?i)\b[a-z]{3}-[a-z]{4}-[a-z]{3}\b`)

	ignoreWindowClasses = map[string]bool{
		"steno": true, "steno-live": true, "steno-dashboard": true, "steno-meetbar": true,
		"steno-settings": true, "dev.aerosol.steno": true,
	}
	ignoreAudioBinaries = map[string]bool{
		"pw-record": true, "parec": true, "pacat": true, "pw-cat": true,
		"steno": true, "steno-live": true, "steno-dashboard": true, "steno-meetbar": true,
		"steno-asr-worker": true,
	}
	genericAudioNames = map[string]bool{
		"webrtc voiceengine": true, "pipewire": true, "wireplumber": true,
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

func windowsForApp(s Snapshot, spec *appSpec, pid int) []WindowSignal {
	var out []WindowSignal
	for _, w := range s.Windows {
		if w.Hidden || ignoreWindowClasses[normalized(w.Class)] {
			continue
		}
		classMatch := matchesAny(w.Class, spec.classes) || containsAny(w.Class, spec.binaries)
		binaryMatch := w.Binary != "" && (matchesAny(w.Binary, spec.binaries) || matchesAny(w.Binary, spec.classes))
		pidMatch := pid > 0 && w.PID == pid
		if !classMatch && !binaryMatch && !pidMatch {
			continue
		}
		out = append(out, w)
	}
	sort.SliceStable(out, func(i, j int) bool {
		iPID := pid > 0 && out[i].PID == pid
		jPID := pid > 0 && out[j].PID == pid
		if iPID != jPID {
			return iPID
		}
		iBin := out[i].Binary != "" && matchesAny(out[i].Binary, spec.binaries)
		jBin := out[j].Binary != "" && matchesAny(out[j].Binary, spec.binaries)
		if iBin != jBin {
			return iBin
		}
		return len(out[i].Title) > len(out[j].Title)
	})
	return out
}

func windowForApp(s Snapshot, spec *appSpec, pid int) (WindowSignal, bool) {
	wins := windowsForApp(s, spec, pid)
	if len(wins) == 0 {
		return WindowSignal{}, false
	}
	return wins[0], true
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

func compactID(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func humanizeID(s string) string {
	s = strings.TrimSpace(filepath.Base(s))
	if (strings.Contains(s, ".") && strings.HasPrefix(s, "io.")) || strings.Count(s, ".") >= 3 {
		parts := strings.Split(s, ".")
		s = parts[len(parts)-1]
	}
	s = strings.TrimSuffix(s, ".exe")
	var b strings.Builder
	var prev rune
	for i, r := range s {
		if i > 0 && unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		prev = r
	}
	fields := strings.FieldsFunc(b.String(), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for i, f := range fields {
		runes := []rune(strings.ToLower(f))
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
		}
		fields[i] = string(runes)
	}
	return strings.Join(fields, " ")
}

func slugify(label string) string {
	fields := strings.FieldsFunc(strings.ToLower(label), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(fields) == 0 {
		return ""
	}
	return strings.Join(fields, "-")
}

func classMatchesAudio(class, binary, name string) bool {
	c := compactID(class)
	if c == "" {
		return false
	}
	for _, raw := range []string{binary, name} {
		if genericAudioNames[normalized(raw)] {
			continue
		}
		v := compactID(filepath.Base(strings.TrimSpace(raw)))
		if v == "" {
			continue
		}
		if c == v {
			return true
		}
		if len(v) >= 4 && len(c) >= 4 && (strings.Contains(c, v) || strings.Contains(v, c)) {
			return true
		}
	}
	return false
}

func genericWindowForAudio(s Snapshot, audio AudioSignal) (WindowSignal, bool) {
	type scored struct {
		win   WindowSignal
		score int
	}
	var candidates []scored
	for _, w := range s.Windows {
		if w.Hidden || ignoreWindowClasses[normalized(w.Class)] {
			continue
		}
		pidMatch := audio.PID > 0 && w.PID == audio.PID
		classMatch := classMatchesAudio(w.Class, audio.Binary, audio.Name)
		binaryMatch := w.Binary != "" && audio.Binary != "" && normalized(w.Binary) == normalized(audio.Binary)
		titleMatch := false
		if bin := normalized(filepath.Base(strings.TrimSpace(audio.Binary))); len(bin) >= 4 && !ignoreAudioBinaries[bin] {
			titleMatch = strings.Contains(normalized(w.Title), bin)
		}
		if !pidMatch && !classMatch && !binaryMatch && !titleMatch {
			continue
		}
		score := len(w.Title)
		if classMatch {
			score += 10000
		}
		if binaryMatch {
			score += 15000
		}
		if pidMatch {
			score += 20000
		}
		candidates = append(candidates, scored{win: w, score: score})
	}
	if len(candidates) == 0 {
		return WindowSignal{}, false
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})
	return candidates[0].win, true
}

func genericCallCandidate(s Snapshot, audio AudioSignal) (Result, bool) {
	win, hasWin := genericWindowForAudio(s, audio)
	rawLabel := ""
	if hasWin {
		rawLabel = strings.TrimSpace(win.Class)
	}
	if rawLabel == "" {
		rawLabel = audio.Name
	}
	if genericAudioNames[normalized(rawLabel)] || rawLabel == "" {
		rawLabel = audio.Binary
	}
	if genericAudioNames[normalized(rawLabel)] || rawLabel == "" {
		return Result{}, false
	}
	label := humanizeID(rawLabel)
	key := slugify(label)
	if label == "" || key == "" {
		return Result{}, false
	}
	spec := appSpec{key: key, label: label}
	title := label
	confidence := 0.70
	reason := fmt.Sprintf("%s microphone stream", label)
	if hasWin && callTitleWord.MatchString(win.Title) {
		title = strings.TrimSpace(win.Title)
		confidence = 0.80
		reason = fmt.Sprintf("%s microphone stream and call window title", label)
	}
	return candidate(&spec, title, reason, confidence), true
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
// are merely open. Unknown apps holding the microphone become a generic
// low-confidence call candidate (window class/name label), so wrappers like
// Rusty Teams work without adding each one to the catalog.
func Classify(s Snapshot) Result {
	var best Result
	for _, audio := range s.Audio {
		if ignoreAudioProc(audio.Binary, audio.Name) {
			continue
		}
		spec := lookupApp(audio.Binary, audio.Name)
		if spec == nil {
			if cand, ok := genericCallCandidate(s, audio); ok && better(cand, best) {
				best = cand
			}
			continue
		}
		if spec == &browserSpec {
			siteFound := false
			for _, win := range windowsForApp(s, spec, audio.PID) {
				if key, label, clean, ok := browserSite(win.Title); ok {
					site := browserSpec
					site.key, site.label = key, label
					reason := fmt.Sprintf("%s microphone stream with matching browser tab", label)
					cand := candidate(&site, clean, reason, 0.86)
					if better(cand, best) {
						best = cand
					}
					siteFound = true
					break
				}
			}
			if !siteFound {
				cand := candidate(&browserSpec, "", "browser microphone active, meeting page not recognized", 0.45)
				if better(cand, best) {
					best = cand
				}
			}
			continue
		}
		win, hasWin := windowForApp(s, spec, audio.PID)
		title := spec.label
		confidence := 0.90
		reason := fmt.Sprintf("%s microphone stream", spec.label)
		if hasWin && titleMatch(win, spec) {
			title = win.Title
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
