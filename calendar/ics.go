package calendar

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Parse reads VEVENT blocks from an ICS document. Recurring events are
// counted and skipped in this slice rather than expanded.
func Parse(data []byte, src Source) ([]Event, int, error) {
	lines := unfoldICS(string(data))
	var events []Event
	skipped := 0
	var block []icsProp
	inEvent := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.EqualFold(trimmed, "BEGIN:VEVENT") {
			inEvent = true
			block = block[:0]
			continue
		}
		if strings.EqualFold(trimmed, "END:VEVENT") {
			if inEvent {
				event, skip, err := parseVEvent(block, src)
				if err != nil {
					// One bad event must not discard the rest of the calendar.
					skipped++
				} else if skip {
					skipped++
				} else {
					events = append(events, event)
				}
			}
			inEvent = false
			block = block[:0]
			continue
		}
		if !inEvent || trimmed == "" {
			continue
		}
		block = append(block, parseICSProp(line))
	}
	sortEvents(events)
	return events, skipped, nil
}

type icsProp struct {
	name   string
	params map[string]string
	value  string
}

func unfoldICS(data string) []string {
	raw := strings.Split(strings.ReplaceAll(data, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(raw))
	for _, line := range raw {
		if line == "" {
			continue
		}
		if (line[0] == ' ' || line[0] == '\t') && len(out) > 0 {
			out[len(out)-1] += line[1:]
			continue
		}
		out = append(out, line)
	}
	return out
}

func parseICSProp(line string) icsProp {
	i := strings.Index(line, ":")
	if i < 0 {
		return icsProp{name: strings.ToUpper(strings.TrimSpace(line))}
	}
	head := line[:i]
	value := line[i+1:]
	parts := strings.Split(head, ";")
	p := icsProp{name: strings.ToUpper(strings.TrimSpace(parts[0])), value: value}
	for _, part := range parts[1:] {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if p.params == nil {
			p.params = map[string]string{}
		}
		p.params[strings.ToUpper(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"`)
	}
	return p
}

func unescapeICSText(s string) string {
	s = strings.ReplaceAll(s, `\n`, "\n")
	s = strings.ReplaceAll(s, `\N`, "\n")
	s = strings.ReplaceAll(s, `\,`, ",")
	s = strings.ReplaceAll(s, `\;`, ";")
	s = strings.ReplaceAll(s, `\\`, `\`)
	return strings.TrimSpace(s)
}

func parseICSDate(value string, params map[string]string) (time.Time, bool, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false, fmt.Errorf("empty date")
	}
	if len(value) == 8 && !strings.Contains(value, "T") {
		t, err := time.ParseInLocation("20060102", value, time.Local)
		return t, true, err
	}
	loc := time.Local
	if tzid := params["TZID"]; tzid != "" {
		if l, err := time.LoadLocation(tzid); err == nil {
			loc = l
		}
	}
	if strings.HasSuffix(value, "Z") {
		t, err := time.Parse("20060102T150405Z", value)
		return t, false, err
	}
	for _, layout := range []string{"20060102T150405", "20060102T1504"} {
		if t, err := time.ParseInLocation(layout, value, loc); err == nil {
			return t, false, nil
		}
	}
	return time.Time{}, false, fmt.Errorf("bad date %q", value)
}

// parseICSDuration handles the PnWnDTnHnMnS subset used by calendars.
func parseICSDuration(value string) (time.Duration, bool) {
	value = strings.TrimSpace(strings.ToUpper(value))
	if value == "" || value[0] != 'P' {
		return 0, false
	}
	var total time.Duration
	num := ""
	inTime := false
	for _, r := range value[1:] {
		switch {
		case r == 'T':
			inTime = true
		case r >= '0' && r <= '9':
			num += string(r)
		case r == 'W' || r == 'D' || r == 'H' || r == 'M' || r == 'S':
			n, err := strconv.Atoi(num)
			if err != nil {
				return 0, false
			}
			num = ""
			switch r {
			case 'W':
				total += time.Duration(n) * 7 * 24 * time.Hour
			case 'D':
				total += time.Duration(n) * 24 * time.Hour
			case 'H':
				if !inTime {
					return 0, false
				}
				total += time.Duration(n) * time.Hour
			case 'M':
				if !inTime {
					return 0, false
				}
				total += time.Duration(n) * time.Minute
			case 'S':
				if !inTime {
					return 0, false
				}
				total += time.Duration(n) * time.Second
			}
		default:
			return 0, false
		}
	}
	return total, true
}

var joinHosts = []string{
	"zoom.us", "zoom.com", "teams.microsoft.com", "teams.live.com",
	"meet.google.com", "discord.gg", "discord.com", "webex.com",
	"whereby.com", "meet.jit.si", "bluejeans.com", "chime.aws",
}

func isJoinURL(u string) bool {
	lower := strings.ToLower(u)
	for _, host := range joinHosts {
		if strings.Contains(lower, host) {
			return true
		}
	}
	return false
}

func findJoinURL(values ...string) string {
	var fallback string
	for _, value := range values {
		if value == "" {
			continue
		}
		for _, field := range strings.Fields(value) {
			candidate := strings.Trim(field, `<>",.;()[]{}`)
			if !strings.HasPrefix(candidate, "https://") && !strings.HasPrefix(candidate, "http://") {
				continue
			}
			if fallback == "" {
				fallback = candidate
			}
			if isJoinURL(candidate) {
				return candidate
			}
		}
	}
	return fallback
}

func parseVEvent(props []icsProp, src Source) (Event, bool, error) {
	var (
		start, end  time.Time
		hasStart    bool
		hasEnd      bool
		allDay      bool
		duration    time.Duration
		hasDuration bool
		summary     string
		location    string
		description string
		url         string
		googleJoin  string
		uid         string
		cancelled   bool
		recurring   bool
	)
	for _, prop := range props {
		switch prop.name {
		case "DTSTART":
			t, ad, err := parseICSDate(prop.value, prop.params)
			if err != nil {
				return Event{}, false, err
			}
			start, allDay, hasStart = t, ad, true
		case "DTEND":
			t, _, err := parseICSDate(prop.value, prop.params)
			if err != nil {
				return Event{}, false, err
			}
			end, hasEnd = t, true
		case "DURATION":
			if d, ok := parseICSDuration(prop.value); ok {
				duration, hasDuration = d, true
			}
		case "SUMMARY":
			summary = unescapeICSText(prop.value)
		case "LOCATION":
			location = unescapeICSText(prop.value)
		case "DESCRIPTION":
			description = unescapeICSText(prop.value)
		case "URL":
			url = strings.TrimSpace(prop.value)
		case "X-GOOGLE-CONFERENCE":
			googleJoin = strings.TrimSpace(prop.value)
		case "UID":
			uid = unescapeICSText(prop.value)
		case "STATUS":
			cancelled = strings.EqualFold(strings.TrimSpace(prop.value), "CANCELLED")
		case "RRULE", "RECURRENCE-ID":
			recurring = true
		}
	}
	if !hasStart {
		return Event{}, true, nil
	}
	if cancelled || recurring {
		return Event{}, true, nil
	}
	if !hasEnd {
		switch {
		case hasDuration:
			end = start.Add(duration)
		case allDay:
			end = start.Add(24 * time.Hour)
		default:
			end = start.Add(time.Hour)
		}
	}
	if end.Before(start) {
		end = start
	}
	if summary == "" {
		summary = "Untitled event"
	}
	if uid == "" {
		uid = fmt.Sprintf("%s-%d", src.ID, start.Unix())
	}
	return Event{
		ID:          src.ID + ":" + uid + ":" + strconv.FormatInt(start.Unix(), 10),
		SourceID:    src.ID,
		SourceLabel: src.Label,
		Title:       summary,
		Start:       start,
		End:         end,
		AllDay:      allDay,
		Location:    location,
		JoinURL:     findJoinURL(url, googleJoin, location, description),
		Description: description,
		UID:         uid,
	}, false, nil
}

func sortEvents(events []Event) {
	sort.SliceStable(events, func(i, j int) bool {
		return events[i].Start.Before(events[j].Start)
	})
}
