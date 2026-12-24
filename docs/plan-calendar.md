# Plan: calendar integration

Status: scoped, not implemented. Tracked in #88.

## Goal

Know the user's upcoming meetings so steno can prefill the meeting prompt,
meeting title and join link. Everything is read and cached on this device.
Nothing is uploaded by steno.

## Sources

| Source | Auth | Update latency | Notes |
| --- | --- | --- | --- |
| ICS URL | none, the URL itself may be secret | provider controlled, often minutes to hours | Smallest useful slice |
| Local `.ics` file or folder | none | instant on file change | Fully offline |
| OS calendar bridge | none in steno, the desktop owns the account | desktop sync schedule | Evolution Data Server on Linux, appointments API on Windows |
| CalDAV | app password or basic auth | server sync schedule, usually fast | Needs a server, user and password |
| OAuth provider API | OAuth | near real-time with incremental sync | Google Calendar, Microsoft Graph. Most work and most setup |

## ICS sync behavior

An ICS subscription is a snapshot. The provider decides when to regenerate
it, so polling faster does not force newer data. Google's private ICS address
can lag minutes to hours behind an edit. Outlook published calendars have
their own schedule.

There is no server-side date range for ICS. A subscription URL is a static
file, HTTP byte ranges do not map to event dates, and provider-specific
query parameters would break some signed feed URLs. The mitigation is
conditional requests (a 304 answer carries no body) plus client-side
filtering: only events that ended within 15 weeks of the current week are
kept, so stale term events never reach memory or the UI. True server-side
ranges would need a CalDAV source kind with time-range REPORT, which stays
out of scope for the ICS-first design.

What steno should do:

- Poll every 1 to 5 minutes while the app is open. Do not poll faster by
  default.
- Send `If-None-Match` and `If-Modified-Since` from the last response, so a
  frequent poll is cheap and a `304` keeps the cache.
- Refresh immediately when the dashboard opens, when the next event is within
  a few minutes, and when a meeting prompt looks up its event.
- Keep the last good parse on failure and show a short per-source error.
- Back off exponentially on repeated failures, capped at the normal interval.
- Cache parsed events locally so a slow refresh never blocks the prompt.

If near real-time is required later, that needs an OAuth provider API with
incremental sync, and push notifications for true real-time.

In-app copy, later: a short line under the calendar settings saying updates
can lag a few minutes because the calendar provider controls the refresh.

## Multiple calendars

Sources are a list, not a single setting. The data model should support:

```text
CalendarSource
  id            stable local id
  label         user-visible name, default from the calendar name
  kind          ics_url | ics_file | caldav | os
  location      URL or path
  enabled       bool
  color         optional accent for the event list
  lastSyncAt
  lastError
```

Behavior:

- Add a new source from Settings, edit its label, enable or disable it, and
  remove it.
- Several sources can be active at once. Merge their events into one timeline.
- Deduplicate by iCal `UID`, start time and recurrence id. Keep the source
  label and color on the merged event.
- One failing source never hides events from the others.
- Refresh sources independently with jitter, not all at the same instant.
- Keep a bounded event window, for example the current week plus the next
  seven days, and prune older cached rows.

Storage options:

- Source metadata in `config.json`, cached events in local SQLite.
- Secret ICS URLs and CalDAV passwords belong in the OS keyring, not in
  plain config. A private ICS URL is a secret.
- The cache is local and never leaves the device.

## Event handling

- Recurring events and exceptions.
- All-day events.
- Time zones, using each event's start and end zone.
- Cancelled events.
- Events with no join link.
- Several events at the same time. Show all and let the user choose.
- A meeting already in progress is marked current.

## UI

Calendar is its own sidebar module, not a Settings pane. Sidebar order:
Home, Meetings, Calendar, History, Settings.

- Calendar page:
  - A month grid with event markers, today highlighted, and previous / next
    month navigation.
  - A day panel under the calendar when a day is clicked, with the events in
    time order. Each event expands inline for its time range, source,
    location, description and clickable links.
  - Source management in the same page: a compact list, Add calendar and
    Edit calendars buttons, rename, enable or disable, remove, and last sync
    plus per-source errors.
  - A meeting action from an event can arrive after the first read-only
    slice.
- Home: next meeting, or the current one.
- Meeting prompt: calendar title and join link, editable before recording.
- In-app help: one short note about provider lag and local storage. Later.

## First slice acceptance

- Calendar appears in the sidebar between Meetings and History.
- The page shows a month grid and an upcoming list from merged sources.
- Add several ICS sources by URL or local file.
- Enable, disable, rename and remove each source from the Calendar page.
- Show the next few merged events and mark the current one.
- The meeting prompt uses the calendar title and join link.
- Meeting-time ping: a prompt (and tray notification when the dashboard is
  hidden) offers to record when a timed event begins, once per event.
  Dismissal is remembered for that event, a detected-call prompt wins over
  the ping, and nothing pings while recording. Toggled by
  meetings.calendar_prompt.
- Adaptive polling uses conditional requests and keeps the last good data.
- Per-source errors are visible without blocking other sources.
- No calendar data leaves the device.

## Open questions

- Store secret ICS URLs in the keyring from day one, or keep the first slice
  file-only and add URLs with keyring support together?
- Event window size.
- Show attendees or only title, time and join link.
- Whether calendar events should feed meeting notes.
- Whether the meeting action lives in the first slice or the next one.
- Month grid in the first slice, or only a grouped upcoming list.
- OAuth provider support after the ICS slice proves useful.
