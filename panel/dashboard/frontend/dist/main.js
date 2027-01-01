// steno dashboard - modules as pages.
// Bindings (window.go.main.App.*):
//   State() / SetDictation(on) / OpenDictationBar() / ResetBarPosition()
//   LoadSettings()
//   SaveCleanup(input) / SetCleanupEnabled(enabled) / SaveDictation(input) / SaveHistory(input) / SaveMeetings(input) / SaveAdvanced(input) / SaveDanger(input)
//   ApplyHotkey(hotkey) / FetchModels(url, apiKey, gatewayId) / TestCleanup(sample, url, model, apiKey, style, bullets, gatewayId)
//   ListHistory(query, limit) / GetHistory(id) / DeleteHistory(id)
//   StartMeeting(title) / StopMeeting() / MeetingPreviewState() / SummarizeMeeting(fromStart)
//   ListMeetings(limit) / GetMeeting(id) / DeleteMeeting(id) / RetryMeetingTranscribe(id) / ExportMeeting(id, format)

const $ = (id) => document.getElementById(id);

// ---------------- appearance ----------------
const themeMedia = window.matchMedia ? window.matchMedia('(prefers-color-scheme: light)') : null;
let themeSetting = 'system';
let lastBarTheme = '';

function resolvedTheme() {
  if (themeSetting === 'dark' || themeSetting === 'light') return themeSetting;
  return themeMedia && themeMedia.matches ? 'light' : 'dark';
}

const appearanceButtons = Array.from(document.querySelectorAll('.appearance-btn'));

function renderAppearance() {
  appearanceButtons.forEach((btn) => {
    const active = btn.dataset.themeValue === themeSetting;
    btn.classList.toggle('active', active);
    btn.setAttribute('aria-pressed', String(active));
  });
}

function applyTheme() {
  const theme = resolvedTheme();
  document.documentElement.dataset.theme = theme;
  document.documentElement.style.colorScheme = theme;
  renderAppearance();
  try {
    localStorage.setItem('steno-theme', theme);
  } catch (e) {
    // Cache is best effort, the config remains the source of truth.
  }
  if (window.runtime && window.runtime.WindowSetBackgroundColour) {
    if (theme === 'light') window.runtime.WindowSetBackgroundColour(250, 249, 245, 255);
    else window.runtime.WindowSetBackgroundColour(13, 15, 19, 255);
  }
  if (theme !== lastBarTheme) {
    lastBarTheme = theme;
    try {
      const api = window.go && window.go.main && window.go.main.App;
      if (api && api.SetBarTheme) Promise.resolve(api.SetBarTheme(theme)).catch(() => {});
    } catch (e) {
      // The bar may not be running yet. It resolves the theme on start.
    }
  }
}

if (themeMedia) {
  const onSchemeChange = () => {
    if (themeSetting === 'system') applyTheme();
  };
  if (themeMedia.addEventListener) themeMedia.addEventListener('change', onSchemeChange);
  else if (themeMedia.addListener) themeMedia.addListener(onSchemeChange);
}

let view = null; // last LoadSettings() result
let cleanupProviders = []; // configured LLM provider profiles
let dictionaryEntries = [];
let dictionarySuggestions = [];
let dictionarySuggestionsLoaded = false;
let dismissedSuggestions = new Set();
try {
  dismissedSuggestions = new Set(JSON.parse(localStorage.getItem('steno-dict-dismissed') || '[]'));
} catch (e) {
  dismissedSuggestions = new Set();
}
let editingDictionaryIndex = -1;
let modelCatalog = [];
let modelCatalogById = {};
const PROVIDER_PRESETS = [
  { id: 'custom', label: 'Custom OpenAI-compatible', url: '', modelPlaceholder: 'e.g. deepseek-v4.1-flash', hint: 'Any OpenAI-compatible /v1 endpoint with a /models list.' },
  { id: 'openai', label: 'OpenAI', url: 'https://api.openai.com/v1', modelPlaceholder: 'gpt-4.1-mini', hint: 'OpenAI API key. List models shows available models.' },
  { id: 'cloudflare', label: 'Cloudflare AI Gateway', url: 'https://api.cloudflare.com/client/v4/accounts/<account_id>/ai/v1', modelPlaceholder: '@cf/meta/llama-3.1-8b-instruct', hint: 'Replace <account_id>. Token needs Workers AI Read or AI Gateway Run. Billed through Cloudflare.' },
  { id: 'openrouter', label: 'OpenRouter', url: 'https://openrouter.ai/api/v1', modelPlaceholder: 'openai/gpt-4.1-mini', hint: 'OpenRouter API key. Model IDs use provider/model.' },
  { id: 'groq', label: 'Groq', url: 'https://api.groq.com/openai/v1', modelPlaceholder: 'llama-3.3-70b-versatile', hint: 'Groq API key.' },
  { id: 'mistral', label: 'Mistral', url: 'https://api.mistral.ai/v1', modelPlaceholder: 'mistral-small-latest', hint: 'Mistral API key.' },
  { id: 'ollama', label: 'Ollama', url: 'http://localhost:11434/v1', modelPlaceholder: 'llama3.2', keyOptional: true, hint: 'Local Ollama server. API key optional.' },
  { id: 'lmstudio', label: 'LM Studio', url: 'http://localhost:1234/v1', modelPlaceholder: 'local-model', keyOptional: true, hint: 'Local LM Studio server. API key optional.' },
];

// ---------------- navigation ----------------
const SETTINGS_PANE_TITLES = {
  cleanup: 'AI cleanup',
  dictation: 'Dictation',
  dictionary: 'Dictionary',
  history: 'History',
  meetings: 'Meetings',
  advanced: 'Advanced',
};
const SETTINGS_PANE_SUBTITLES = {
  cleanup: 'Optional. Uses your own AI provider.',
  dictation: 'Hotkey, speech model and bar.',
  dictionary: 'Teach steno your words.',
  history: 'What gets kept.',
  meetings: 'Audio, reminders and notes.',
  advanced: 'Defaults suit most people.',
};
let currentSettingsPane = 'cleanup';

function showSettingsPane(name) {
  if (!SETTINGS_PANE_TITLES[name]) name = 'cleanup';
  currentSettingsPane = name;
  document.querySelectorAll('.settings-pane').forEach((pane) => {
    pane.classList.toggle('active', pane.dataset.settingsPane === name);
  });
  document.querySelectorAll('.nav-child').forEach((b) => {
    b.classList.toggle('active', b.dataset.settingsPage === name);
  });
  $('settingsTitle').textContent = SETTINGS_PANE_TITLES[name];
  $('settingsSubtitle').textContent = SETTINGS_PANE_SUBTITLES[name] || '';
  if (name === 'dictionary' && !dictionarySuggestionsLoaded && typeof scanDictionarySuggestions === 'function') {
    scanDictionarySuggestions();
  }
}

function showPage(name) {
  document.querySelectorAll('.page').forEach((p) => {
    p.classList.toggle('active', p.id === 'page-' + name);
  });
  document.querySelectorAll('.nav-item[data-page]').forEach((b) => {
    b.classList.toggle('active', b.dataset.page === name);
  });
  const onSettings = name === 'settings';
  $('settingsChildren').classList.toggle('open', onSettings);
  $('settingsNav').classList.toggle('open', onSettings);
  $('settingsNav').setAttribute('aria-expanded', String(onSettings));
  if (onSettings) showSettingsPane(currentSettingsPane);
  if (name === 'home' && typeof refreshHome === 'function') refreshHome();
  if (name === 'meetings' && typeof refreshMeetingState === 'function') {
    refreshMeetingState();
    refreshMeetingsList();
  }
  if (name === 'history' && typeof refreshHistory === 'function') {
    refreshHistory();
  }
  if (name === 'calendar' && typeof loadCalendar === 'function') {
    loadCalendar();
  }
  $('main').scrollTop = 0;
}

document.querySelectorAll('.nav-item[data-page]').forEach((b) => {
  b.addEventListener('click', () => {
    if (b.dataset.page === 'settings' && b.classList.contains('active')) {
      $('main').scrollTo({
        top: 0,
        behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth',
      });
      return;
    }
    showPage(b.dataset.page);
  });
});

document.querySelectorAll('.nav-child').forEach((b) => {
  b.addEventListener('click', () => {
    currentSettingsPane = b.dataset.settingsPage || 'cleanup';
    showPage('settings');
  });
});

function enableArrowNavigation(container, selector) {
  if (!container) return;
  container.addEventListener('keydown', (e) => {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return;
    const items = [...container.querySelectorAll(selector)].filter((item) => item.offsetParent !== null && !item.disabled);
    const idx = items.indexOf(document.activeElement);
    if (idx < 0 || !items.length) return;
    e.preventDefault();
    let next = idx;
    if (e.key === 'ArrowDown') next = (idx + 1) % items.length;
    else if (e.key === 'ArrowUp') next = (idx - 1 + items.length) % items.length;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = items.length - 1;
    items[next].focus();
  });
}

enableArrowNavigation(document.querySelector('.sidebar nav'), '.nav-item, .nav-child');
enableArrowNavigation($('historyList'), '.history-item');
enableArrowNavigation($('meetingList'), '.meeting-item');

document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape') return;
  const details = [...document.querySelectorAll('details[open]')].find((d) => d.contains(document.activeElement));
  if (!details) return;
  e.preventDefault();
  details.open = false;
  const summary = details.querySelector('summary');
  if (summary) summary.focus();
});

// ---------------- helpers ----------------
function setStatus(el, msg, kind) {
  if (!el) return;
  if (!el.hasAttribute('role')) el.setAttribute('role', kind === 'err' ? 'alert' : 'status');
  el.setAttribute('aria-live', kind === 'err' ? 'assertive' : 'polite');
  el.textContent = msg || '';
  el.className = 'status' + (kind ? ' ' + kind : '');
}

function openExternal(url) {
  if (url && window.runtime && window.runtime.BrowserOpenURL) window.runtime.BrowserOpenURL(url);
}

function el(tag, cls, text) {
  const n = document.createElement(tag);
  if (cls) n.className = cls;
  if (text !== undefined) n.textContent = text;
  return n;
}

// ---------------- custom select (auto-school kit pattern) ----------------
// Trigger button + listbox: chevron rotates while open, selected option is
// highlighted, keyboard arrows/Home/End/Enter/Escape work like a native list.
function makeSelect(root, onChange) {
  const trigger = root.querySelector('.select-trigger');
  const valueEl = root.querySelector('.select-value');
  const list = root.querySelector('.listbox');
  let options = [];
  let value = '';
  let active = -1;
  let open = false;

  function labelFor(v) {
    const o = options.find((x) => x.value === v);
    return o ? o.label : (v || '');
  }

  function render() {
    list.innerHTML = '';
    options.forEach((o, i) => {
      const li = el('li', 'opt' + (o.disabled ? ' disabled' : ''), o.label);
      li.id = list.id + '-opt-' + i;
      li.setAttribute('role', 'option');
      li.setAttribute('aria-selected', String(o.value === value));
      if (o.disabled) li.setAttribute('aria-disabled', 'true');
      li.addEventListener('click', (e) => {
        e.stopPropagation();
        if (o.disabled) return;
        pick(o.value);
        close();
        trigger.focus();
      });
      li.addEventListener('mouseenter', () => {
        if (!o.disabled) setActive(i, false);
      });
      list.appendChild(li);
    });
  }

  function setActive(i, scroll) {
    if (i < 0 || i >= options.length) return;
    if (options[i].disabled) return;
    active = i;
    [...list.children].forEach((li, idx) => li.classList.toggle('active', idx === i));
    trigger.setAttribute('aria-activedescendant', list.id + '-opt-' + i);
    if (scroll) list.children[i].scrollIntoView({ block: 'nearest' });
  }

  function step(dir) {
    if (!options.length) return;
    let i = active;
    for (let n = 0; n < options.length; n++) {
      i = (i + dir + options.length) % options.length;
      if (!options[i].disabled) {
        setActive(i, true);
        return;
      }
    }
  }

  function pick(v) {
    value = v;
    trigger.setAttribute('aria-selected', 'true');
    valueEl.textContent = labelFor(v);
    render();
    if (onChange) onChange(v);
  }

  function openList() {
    if (open || !options.length) return;
    open = true;
    trigger.setAttribute('aria-expanded', 'true');
    list.hidden = false;
    render();
    let start = options.findIndex((o) => o.value === value && !o.disabled);
    if (start < 0) start = options.findIndex((o) => !o.disabled);
    setActive(start, true);
  }

  function close() {
    if (!open) return;
    open = false;
    trigger.setAttribute('aria-expanded', 'false');
    list.hidden = true;
    trigger.removeAttribute('aria-activedescendant');
    active = -1;
    [...list.children].forEach((li) => li.classList.remove('active'));
  }

  trigger.addEventListener('click', (e) => {
    e.stopPropagation();
    if (open) close(); else openList();
  });

  trigger.addEventListener('keydown', (e) => {
    switch (e.key) {
      case 'ArrowDown':
      case 'ArrowUp':
        e.preventDefault();
        if (!open) {
          openList();
        } else {
          step(e.key === 'ArrowDown' ? 1 : -1);
        }
        break;
      case 'Home':
        if (open) { e.preventDefault(); setActive(0, true); }
        break;
      case 'End':
        if (open) { e.preventDefault(); setActive(options.length - 1, true); }
        break;
      case 'Enter':
      case ' ':
        e.preventDefault();
        if (!open) {
          openList();
        } else if (active >= 0 && !options[active].disabled) {
          pick(options[active].value);
          close();
        }
        break;
      case 'Escape':
        if (open) { e.preventDefault(); close(); }
        break;
    }
  });

  list.addEventListener('keydown', (e) => trigger.dispatchEvent(new KeyboardEvent('keydown', { key: e.key, bubbles: false })));

  document.addEventListener('click', () => close());

  return {
    setOptions(opts, selected) {
      options = opts || [];
      value = selected !== undefined && selected !== '' ? selected : (options[0] ? options[0].value : '');
      render();
      valueEl.textContent = labelFor(value);
      trigger.setAttribute('aria-selected', 'true');
    },
    setValue(v) {
      value = v;
      render();
      valueEl.textContent = labelFor(v);
    },
    getValue() {
      return value;
    },
    close,
  };
}

// ---------------- home: dictation ----------------
function renderDictation(st) {
  const running = !!st.resident;
  $('dictOn').checked = running;
  $('residentPill').className = 'pill ' + (running ? 'on' : 'off');
  $('residentText').textContent = running ? 'On' : 'Off';
  $('residentHint').textContent = running ? 'Ready for the hotkey' : 'Turn on to use the hotkey';

  if (st.hotkey) {
    const keys = st.hotkey.split('+').map((s) => s.trim()).filter(Boolean);
    const k = $('hotkeyKeys');
    k.innerHTML = '';
    keys.forEach((key, i) => {
      if (i) k.appendChild(el('span', '', '+'));
      k.appendChild(el('kbd', '', key.toUpperCase()));
    });
  }

  const hotkey = st.hotkey || 'SUPER + SHIFT + D';
  const hold = $('holdToTalk').checked && !$('holdToTalk').disabled;
  const head = document.querySelector('#page-home .page-head p');
  if (head) {
    head.textContent = hold
      ? 'Hold the hotkey to talk, or tap to start and tap again to paste.'
      : 'Press the hotkey to start. Press it again to paste.';
  }
  if (st.error) {
    setStatus($('dictStatus'), st.error, 'err');
  }
}

let homeData = null;

function renderHome(h) {
  homeData = h || {};
  const modelReady = !!h.modelReady;
  $('homeModel').textContent = h.modelName || 'Dictation model';
  const modelState = $('homeModelState');
  modelState.textContent = modelReady ? 'Installed' : 'Not downloaded';
  modelState.className = 'readiness-state ' + (modelReady ? 'ok' : 'warn');

  const micReady = !!h.microphoneReady;
  $('homeMic').textContent = h.microphoneName || 'Default microphone';
  const micState = $('homeMicState');
  micState.textContent = micReady ? 'Ready' : 'Unavailable';
  micState.className = 'readiness-state ' + (micReady ? 'ok' : 'warn');

  const cleanup = !!h.cleanupEnabled;
  $('homeCleanup').textContent = cleanup ? 'On' : 'Off';
  const providerName = (typeof view !== 'undefined' && view && view.cleanup && view.cleanup.provider) || '';
  const cleanupState = $('homeCleanupState');
  cleanupState.textContent = cleanup ? (providerName || 'Enabled') : 'Optional';
  cleanupState.className = 'readiness-state ' + (cleanup ? 'ok' : '');

  const nextMeeting = h.nextMeeting;
  $('homeMeetingPanel').classList.toggle('hidden', !nextMeeting);
  if (nextMeeting) {
    $('homeMeetingTitle').textContent = nextMeeting.title || 'Meeting';
    const start = new Date(nextMeeting.start);
    const day = start.toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' });
    $('homeMeetingWhen').textContent = nextMeeting.allDay ? day + ', all day' : day + ', ' + fmtCalendarTime(nextMeeting.start);
    $('homeMeetingSource').textContent = nextMeeting.sourceLabel || '';
    const join = $('homeMeetingJoin');
    join.dataset.url = nextMeeting.joinUrl || '';
    join.classList.toggle('hidden', !nextMeeting.joinUrl);
  }

  const steps = [];
  if (!modelReady) {
    steps.push({ title: 'Download a speech model', hint: (h.modelName || 'A model') + ', in Settings > Dictation.', page: 'dictation', action: 'Open dictation settings' });
  }
  if (!micReady) {
    steps.push({ title: 'Connect a microphone', hint: 'Set a default input in your system sound settings.' });
  }
  if (!h.hotkey) {
    steps.push({ title: 'Set a hotkey', hint: 'Choose a shortcut to start dictation.', page: 'dictation', action: 'Open dictation settings' });
  }
  if (typeof view !== 'undefined' && view && view.env && view.env.canAutoHotkey === false) {
    steps.push({ title: 'Add the shortcut', hint: 'Your desktop needs it added by hand.', page: 'dictation', action: 'Show how' });
  }
  const checklist = $('homeChecklist');
  checklist.innerHTML = '';
  $('homeChecklistPanel').classList.toggle('hidden', !steps.length);
  steps.forEach((step, idx) => {
    const row = el('div', 'checklist-item');
    row.append(el('span', 'checklist-mark', String(idx + 1)));
    const copy = el('div', 'checklist-copy');
    copy.append(el('strong', '', step.title), el('span', '', step.hint));
    if (step.action) {
      const btn = el('button', 'ghost small', step.action);
      btn.type = 'button';
      btn.addEventListener('click', () => {
        currentSettingsPane = step.page;
        showPage('settings');
      });
      row.append(copy, btn);
    } else {
      row.append(copy);
    }
    checklist.append(row);
  });

  const dictBox = $('homeRecentDictation');
  dictBox.innerHTML = '';
  const recent = h.recentDictation;
  if (recent) {
    const btn = el('button', 'recent-entry');
    btn.type = 'button';
    btn.append(el('span', 'recent-title', recent.title || 'Dictation'));
    btn.append(el('span', 'recent-snippet', recent.text || '(empty)'));
    btn.append(el('span', 'recent-meta', [fmtMeetingDate(recent.startedAt), fmtMeetingDuration(recent.durationMs)].filter(Boolean).join(', ')));
    btn.addEventListener('click', async () => {
      showPage('history');
      await refreshHistory();
      await selectHistory(recent.id, false);
    });
    dictBox.append(btn);
  } else {
    dictBox.append(el('p', 'recent-empty', 'Press the hotkey and speak. Text shows up here.'));
  }

  const meetBox = $('homeRecentMeeting');
  meetBox.innerHTML = '';
  const meeting = h.recentMeeting;
  if (meeting) {
    const btn = el('button', 'recent-entry');
    btn.type = 'button';
    btn.append(el('span', 'recent-title', meeting.title || '(untitled meeting)'));
    btn.append(el('span', 'recent-meta', [
      fmtMeetingDate(meeting.startedAt),
      fmtMeetingDuration(meeting.durationMs),
      meetingStatusLabel(meeting.status),
    ].filter(Boolean).join(', ')));
    btn.addEventListener('click', async () => {
      showPage('meetings');
      await refreshMeetingsList();
      await selectMeeting(meeting.id, false);
    });
    meetBox.append(btn);
  } else {
    meetBox.append(el('p', 'recent-empty', 'No meetings yet.'));
  }
}

async function refreshHome() {
  try {
    const h = await window.go.main.App.Home();
    if (h && h.error) {
      setStatus($('dictStatus'), h.error, 'err');
      return;
    }
    renderHome(h || {});
  } catch (e) {
    // Home stays usable with the state already rendered.
  }
}

$('homeHistoryOpen').addEventListener('click', () => showPage('history'));
$('homeMeetingsOpen').addEventListener('click', () => showPage('meetings'));
$('homeMeetingOpen').addEventListener('click', () => showPage('calendar'));
$('homeMeetingJoin').addEventListener('click', (e) => {
  e.preventDefault();
  openExternal(e.currentTarget.dataset.url);
});

async function refreshState() {
  try {
    const st = await window.go.main.App.State();
    renderDictation(st);
  } catch (e) {
    setStatus($('dictStatus'), 'Status check failed: ' + e, 'err');
  }
}

$('dictOn').addEventListener('change', async (e) => {
  setStatus($('dictStatus'), '');
  setStatus($('dictStatus'), e.target.checked ? 'turning on...' : 'turning off...');
  try {
    const st = await window.go.main.App.SetDictation(e.target.checked);
    renderDictation(st);
    if (!st.error) setStatus($('dictStatus'), '');
  } catch (err) {
    setStatus($('dictStatus'), 'toggle failed: ' + err, 'err');
    refreshState();
  }
});

$('resetBarPosition').addEventListener('click', async () => {
  const btn = $('resetBarPosition');
  btn.disabled = true;
  setStatus($('resetBarPositionStatus'), 'resetting...');
  try {
    const err = await window.go.main.App.ResetBarPosition();
    if (err) setStatus($('resetBarPositionStatus'), err, 'err');
    else setStatus($('resetBarPositionStatus'), 'reset', 'ok');
  } catch (e) {
    setStatus($('resetBarPositionStatus'), 'reset failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
});

$('openBar').addEventListener('click', async () => {
  const btn = $('openBar');
  btn.disabled = true;
  setStatus($('dictStatus'), 'starting...');
  try {
    const st = await window.go.main.App.OpenDictationBar();
    renderDictation(st);
    if (!st.error) setStatus($('dictStatus'), '');
  } catch (err) {
    setStatus($('dictStatus'), 'open failed: ' + err, 'err');
  } finally {
    btn.disabled = false;
  }
});

// ---------------- settings controls ----------------
const languageSelect = makeSelect($('languageSelect'), () => { updateModelStatus(); queueDictationSave(); });
const calendarKindSelect = makeSelect($('calendarKindSelect'), updateCalendarLocationPlaceholder);
calendarKindSelect.setOptions([
  { value: 'ics_url', label: 'Link (ICS)' },
  { value: 'ics_file', label: 'File (.ics)' },
], 'ics_url');
function resetCalendarKind() {
  calendarKindSelect.setOptions([
    { value: 'ics_url', label: 'Link (ICS)' },
    { value: 'ics_file', label: 'File (.ics)' },
  ], 'ics_url');
  updateCalendarLocationPlaceholder();
}
const dictModelSelect = makeSelect($('dictModelSelect'), () => { updateModelStatus(); queueDictationSave(); });
const historyModeSelect = makeSelect($('historyModeSelect'), () => saveHistorySettings());
const cleanupStyleSelect = makeSelect($('cleanupStyleSelect'), () => queueCleanupOptionsSave());
const providerSelect = makeSelect($('providerSelect'), (v) => onProviderPicked(v));
const providerPresetSelect = makeSelect($('providerPresetSelect'), (v) => onProviderPresetPicked(v));
providerPresetSelect.setOptions(PROVIDER_PRESETS.map((p) => ({ value: p.id, label: p.label })), 'custom');
const dictationDeviceSelect = makeSelect($('dictationDeviceSelect'), () => queueDictationSave());
$('meetingSettingsOpen').addEventListener('click', () => {
  currentSettingsPane = 'meetings';
  showPage('settings');
});
$('holdToTalk').addEventListener('change', () => queueDictationSave());
const microphoneSelect = makeSelect($('microphoneSelect'), () => queueMeetingsSave());
const meetingsDeviceSelect = makeSelect($('meetingsDeviceSelect'), () => queueMeetingsSave());
const systemAudioSelect = makeSelect($('systemAudioSelect'), () => queueMeetingsSave());
const finalizeSelect = makeSelect($('finalizeSelect'), () => queueAdvancedSave());
// Cleanup model combobox: editable input + suggestions from the endpoint.
let comboModels = [];
let comboActive = -1;
let comboOpen = false;

function renderCombo() {
  const list = $('modelComboList');
  const q = $('model').value.trim().toLowerCase();
  const items = comboModels.filter((m) => !q || m.toLowerCase().includes(q));
  list.innerHTML = '';
  comboActive = -1;
  if (!items.length) {
    list.hidden = true;
    $('model').setAttribute('aria-expanded', 'false');
    comboOpen = false;
    return;
  }
  items.forEach((m, i) => {
    const li = el('li', 'opt', m);
    li.id = 'modelCombo-opt-' + i;
    li.setAttribute('role', 'option');
    li.setAttribute('aria-selected', String(m === $('model').value));
    li.addEventListener('click', (e) => {
      e.stopPropagation();
      $('model').value = m;
      closeCombo();
    });
    li.addEventListener('mouseenter', () => setComboActive(i));
    list.appendChild(li);
  });
  list.hidden = false;
  $('model').setAttribute('aria-expanded', 'true');
  comboOpen = true;
  return items;
}

function setComboActive(i) {
  const list = $('modelComboList');
  if (i < 0 || i >= list.children.length) return;
  comboActive = i;
  [...list.children].forEach((li, idx) => li.classList.toggle('active', idx === i));
  $('model').setAttribute('aria-activedescendant', list.children[i].id);
  list.children[i].scrollIntoView({ block: 'nearest' });
}

function closeCombo() {
  comboOpen = false;
  $('modelComboList').hidden = true;
  $('model').setAttribute('aria-expanded', 'false');
  $('model').removeAttribute('aria-activedescendant');
  comboActive = -1;
}

$('model').addEventListener('focus', () => {
  if (comboModels.length) renderCombo();
});
$('model').addEventListener('input', () => {
  if (comboModels.length) renderCombo();
});
$('model').addEventListener('keydown', (e) => {
  const list = $('modelComboList');
  const n = list.children.length;
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    if (!comboOpen) {
      if (comboModels.length) { e.preventDefault(); renderCombo(); }
      return;
    }
    if (!n) return;
    e.preventDefault();
    let i = comboActive;
    const dir = e.key === 'ArrowDown' ? 1 : -1;
    for (let k = 0; k < n; k++) {
      i = (i + dir + n) % n;
      setComboActive(i);
      break;
    }
  } else if (e.key === 'Enter') {
    if (comboOpen && comboActive >= 0) {
      e.preventDefault();
      $('model').value = list.children[comboActive].textContent;
      closeCombo();
    }
  } else if (e.key === 'Escape') {
    closeCombo();
  }
});
document.addEventListener('click', (e) => {
  if (!$('modelCombo').contains(e.target)) closeCombo();
});

// ---------------- settings: load ----------------
function renderHotkeySection(v) {
  const env = v.env || {};
  $('hotkeyInput').value = v.dictation.hotkey || '';
  const showFlatpakHyprland = env.flatpak && env.desktop === 'Hyprland';
  $('flatpakHotkey').classList.toggle('hidden', !showFlatpakHyprland);
  if (showFlatpakHyprland) {
    $('flatpakAutostart').textContent = v.dictation.flatpakAutostart || '';
    $('flatpakHotkeyStatus').textContent = '';
  }
  const envParts = [];
  if (env.flatpak) envParts.push('Flatpak');
  if (env.desktop && env.desktop !== 'unknown') envParts.push(env.desktop);
  if (env.hotkeyBackend) envParts.push(env.hotkeyBackend);
  $('hotkeyEnv').textContent = env.canAutoHotkey ? 'Works in any app while steno is open.' : 'Automatic hotkey not available.';
  $('hotkeyEnv').title = envParts.join(', ');

  $('hotkeyNote').classList.toggle('hidden', !env.hotkeyNote);
  $('hotkeyNote').textContent = env.hotkeyNote || '';

  if (env.canAutoHotkey) {
    $('hotkeyEditRow').classList.remove('hidden');
    $('hotkeyReadonly').classList.add('hidden');
  } else {
    $('hotkeyEditRow').classList.add('hidden');
    $('hotkeyReadonly').classList.remove('hidden');
    const keys = (v.dictation.hotkey || '').split('+').map((s) => s.trim()).filter(Boolean);
    const k = $('hotkeyReadonly');
    k.innerHTML = '';
    keys.forEach((key, i) => {
      if (i) k.appendChild(el('span', '', '+'));
      k.appendChild(el('kbd', '', key.toUpperCase()));
    });
  }
}

function providerByName(name) {
  return cleanupProviders.find((p) => p.name === name) || null;
}

function providerSummaryText(name) {
  if (name === '__add__') {
    const n = $('providerName').value.trim();
    return n ? 'New provider: ' + n : 'New provider';
  }
  const url = $('url').value.trim();
  if (!url) return 'Not configured';
  const model = $('model').value.trim();
  const p = providerByName(name);
  const key = $('apikey').value.trim() ? 'key entered' : (p && p.keyStored ? 'key saved' : 'no key');
  return [url, model, key].filter(Boolean).join(', ');
}

function updateProviderSummary() {
  $('providerSummary').textContent = providerSummaryText(providerSelect.getValue());
}

function setProviderEditor(open) {
  $('providerEditor').classList.toggle('hidden', !open);
  $('editProvider').textContent = open ? 'Close' : 'Edit';
}

function providerPreset(id) {
  return PROVIDER_PRESETS.find((p) => p.id === id) || PROVIDER_PRESETS[0];
}

function isCloudflareURL(url) {
  return /\/accounts\/[^/]+\/ai\/v1\/?$/i.test((url || '').trim());
}

function inferProviderPreset(url) {
  const u = (url || '').trim().replace(/\/+$/, '');
  if (!u) return 'custom';
  if (isCloudflareURL(u)) return 'cloudflare';
  const hit = PROVIDER_PRESETS.find((p) => p.url && p.url.replace(/\/+$/, '') === u);
  return hit ? hit.id : 'custom';
}

function syncGatewayField() {
  const show = isCloudflareURL($('url').value) || providerPresetSelect.getValue() === 'cloudflare';
  $('gatewayField').classList.toggle('hidden', !show);
}

function applyProviderPreset(id, fillURL) {
  const preset = providerPreset(id);
  providerPresetSelect.setValue(preset.id);
  if (fillURL && preset.url) $('url').value = preset.url;
  $('model').placeholder = preset.modelPlaceholder;
  $('providerPresetHint').textContent = preset.hint;
  syncGatewayField();
}

function onProviderPresetPicked(id) {
  applyProviderPreset(id, true);
  updateProviderSummary();
}

function loadProviderForm(name) {
  const adding = name === '__add__';
  const p = providerByName(name);
  $('providerName').value = adding ? '' : (p ? p.name : name);
  const url = adding ? '' : (p ? p.url || '' : '');
  $('url').value = url;
  $('model').value = adding ? '' : (p ? p.model || '' : '');
  $('cfGatewayId').value = adding ? '' : (p && p.gatewayId ? p.gatewayId : '');
  applyProviderPreset(adding ? 'custom' : inferProviderPreset(url), false);
  $('apikey').value = '';
  $('apikey').placeholder = !adding && p && p.keyStored ? 'key saved' : 'API key';
  $('clearKey').disabled = adding || !(p && p.keyStored);
  $('modelsState').textContent = '';
  comboModels = [];
  closeCombo();
  updateProviderSummary();
}

async function saveCleanupProviderSelection(name) {
  setStatus($('cleanupStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SetCleanupProvider(name);
    if (err) {
      setStatus($('cleanupStatus'), err, 'err');
      if (view && view.cleanup) {
        providerSelect.setValue(view.cleanup.provider || '');
        loadProviderForm(view.cleanup.provider || '');
      }
      return;
    }
    if (view && view.cleanup) view.cleanup.provider = name;
    setStatus($('cleanupStatus'), 'saved', 'ok');
  } catch (e) {
    setStatus($('cleanupStatus'), 'save failed: ' + e, 'err');
  }
}

function onProviderPicked(v) {
  loadProviderForm(v);
  if (v === '__add__') {
    setProviderEditor(true);
    $('providerName').focus();
  } else if (v) {
    saveCleanupProviderSelection(v);
  }
}

function isEnglishLanguage(lang) {
  const base = String(lang || '').trim().toLowerCase().split(/[-_]/)[0];
  return !base || base === 'en';
}

function autoModelID(lang) {
  return isEnglishLanguage(lang) ? 'parakeet-unified-en-0.6b' : 'parakeet-tdt-0.6b-v3';
}

const LANGUAGE_NAMES = {
  bg: 'Bulgarian', hr: 'Croatian', cs: 'Czech', da: 'Danish', nl: 'Dutch',
  en: 'English', et: 'Estonian', fi: 'Finnish', fr: 'French', de: 'German',
  el: 'Greek', hu: 'Hungarian', it: 'Italian', lv: 'Latvian', lt: 'Lithuanian',
  mt: 'Maltese', pl: 'Polish', pt: 'Portuguese', ro: 'Romanian', ru: 'Russian',
  sk: 'Slovak', sl: 'Slovenian', es: 'Spanish', sv: 'Swedish', uk: 'Ukrainian',
};

function languageName(code) {
  return LANGUAGE_NAMES[code] || code;
}

function catalogLanguages() {
  const seen = new Set();
  modelCatalog.forEach((m) => (m.languages || []).forEach((l) => seen.add(l)));
  return [...seen].sort((a, b) => languageName(a).localeCompare(languageName(b)));
}

function renderLanguageOptions(current) {
  const codes = catalogLanguages();
  const raw = String(current || '').trim().toLowerCase().split(/[-_]/)[0];
  const opts = codes.map((code) => ({ value: code, label: languageName(code) }));
  let value = codes.includes(raw) ? raw : 'en';
  if (raw && !codes.includes(raw)) {
    opts.unshift({ value: raw, label: raw + ' (unsupported)', disabled: true });
    value = raw;
  }
  languageSelect.setOptions(opts, value);
}

function selectedCatalogModel() {
  const sel = dictModelSelect.getValue();
  const id = (!sel || sel === 'auto') ? autoModelID(languageSelect.getValue()) : sel;
  return modelCatalogById[id] || null;
}

function formatModelSize(bytes) {
  return Math.round(Number(bytes || 0) / (1024 * 1024)) + ' MB';
}

function updateModelStatus(clearStatus) {
  const sel = dictModelSelect.getValue() || 'auto';
  const model = selectedCatalogModel();
  const desc = $('dictModelDescription');
  if (!model) {
    desc.textContent = 'No model available.';
    return;
  }
  if (sel === 'auto') {
    desc.textContent = 'English uses Parakeet Unified English. Other languages use Parakeet v3.';
  } else {
    desc.textContent = model.description || '';
  }
  const lang = languageSelect.getValue();
  const supported = !model || !(model.languages || []).length || (model.languages || []).includes(lang);
  $('languageWarning').classList.toggle('hidden', supported);
  if (!supported) {
    $('languageWarningText').textContent = model.name + ' does not support ' + languageName(lang) + '.';
  }
  const installed = !!model.installed;
  $('modelMissing').classList.toggle('hidden', installed);
  $('modelPresent').classList.toggle('hidden', !installed);
  $('modelMissingLabel').textContent = model.name + ' not installed';
  $('downloadModel').textContent = 'Download (' + formatModelSize(model.sizeBytes) + ')';
  if (clearStatus) {
    setStatus($('downloadStatus'), '');
    setStatus($('modelStatus'), '');
  }
}


async function loadSettings() {
  try {
    const v = await window.go.main.App.LoadSettings();
    view = v;
    if (v.error) {
      setStatus($('cleanupStatus'), 'Settings file error: ' + v.error, 'err');
    }

    // cleanup
    $('enabled').checked = !!v.cleanup.enabled;
    cleanupStyleSelect.setOptions([
      { value: 'professional', label: 'Professional' },
      { value: 'natural', label: 'Natural' },
      { value: 'super_casual', label: 'Super casual' },
    ], v.cleanup.style || 'professional');
    $('summarizeBullets').checked = !!v.cleanup.summarizeBullets;
    cleanupProviders = (v.cleanup.providers || []).slice();
    const providerOpts = cleanupProviders.map((p) => ({ value: p.name, label: p.name }));
    const activeProvider = v.cleanup.provider || '';
    if (!activeProvider) {
      providerOpts.unshift({ value: '', label: 'No provider configured', disabled: true });
    }
    providerOpts.push({ value: '__add__', label: '+ Add provider...' });
    providerSelect.setOptions(providerOpts, activeProvider);
    loadProviderForm(activeProvider);
    setProviderEditor(false);

    // dictionary
    dictionaryEntries = (v.dictionary || []).slice();
    renderDictionary();
    resetDictionaryForm();

    // dictation
    renderHotkeySection(v);
    modelCatalog = (v.dictation.models || []).slice();
    modelCatalogById = {};
    modelCatalog.forEach((m) => { modelCatalogById[m.id] = m; });
    renderLanguageOptions(v.dictation.language);
    const currentModel = v.dictation.model || 'auto';
    dictModelSelect.setOptions(
      [{ value: 'auto', label: 'Auto' }].concat(
        modelCatalog.map((m) => ({ value: m.id, label: m.name }))
      ),
      currentModel
    );
    dictationDeviceSelect.setOptions([
      { value: 'auto', label: 'Auto' },
      { value: 'gpu', label: 'GPU' },
      { value: 'cpu', label: 'CPU' },
    ], v.dictation.device || 'auto');
    updateModelStatus(true);

    // history: save destination (off / local / cloud stub)
    const historyView = v.history || {};
    historyModeSelect.setOptions([
      { value: 'off', label: 'Off' },
      { value: 'local', label: 'On this device' },
      { value: 'cloud', label: 'Cloud (coming soon)', disabled: true },
    ], historyView.mode || 'local');

    // meetings: microphone input + system audio output monitor
    const meetings = v.meetings || {};
    const micDevices = meetings.microphoneDevices || [];
    const micOpts = [{ value: '', label: 'Default microphone' }];
    micDevices.forEach((d) => {
      micOpts.push({
        value: d.id,
        label: (d.label || d.id) + (d.default ? ' (default)' : ''),
      });
    });
    const currentMic = meetings.microphoneDevice || '';
    if (currentMic && !micDevices.some((d) => d.id === currentMic)) {
      micOpts.push({ value: currentMic, label: currentMic + ' (unavailable)' });
    }
    microphoneSelect.setOptions(micOpts, currentMic);
    const audioDevices = meetings.systemAudioDevices || [];
    const audioOpts = [{ value: '', label: 'Default computer audio' }];
    audioDevices.forEach((d) => {
      audioOpts.push({
        value: d.id,
        label: (d.label || d.id) + (d.default ? ' (default)' : ''),
      });
    });
    const currentAudio = meetings.systemAudioDevice || '';
    if (currentAudio && !audioDevices.some((d) => d.id === currentAudio)) {
      audioOpts.push({ value: currentAudio, label: currentAudio + ' (unavailable)' });
    }
    systemAudioSelect.setOptions(audioOpts, currentAudio);
    meetingsDeviceSelect.setOptions([
      { value: 'auto', label: 'Auto' },
      { value: 'gpu', label: 'GPU' },
      { value: 'cpu', label: 'CPU' },
    ], meetings.device || 'auto');
    $('micMutedByDefault').checked = !!meetings.micMutedByDefault;
    const detectSupported = !!meetings.autoDetectSupported;
    $('meetingAutoDetect').checked = detectSupported && !!meetings.autoDetect;
    $('meetingAutoDetect').disabled = !detectSupported;
    $('meetingAutoDetect').title = detectSupported ? '' : 'Not available on this OS yet';
    $('calendarPrompt').checked = meetings.calendarPrompt !== false;
    $('meetingCleanupEnabled').checked = !!meetings.cleanupEnabled;
    $('meetingNotesEnabled').checked = !!meetings.notesEnabled;
    $('systemAudioHint').textContent = meetings.devicesError
      ? 'Could not list output devices (' + meetings.devicesError + '). Default follows your speakers or headphones.'
      : 'Default follows your speakers or headphones.';

    // advanced
    $('engineCommand').value = v.advanced.engineCommand || '';
    $('whisperModelPath').value = v.advanced.whisperModelPath || '';
    $('debug').checked = !!v.advanced.debug;
    finalizeSelect.setOptions([
      { value: 'batch', label: 'Re-check whole recording (most accurate)' },
      { value: 'stream', label: 'Keep live text (fastest)' },
    ], v.advanced.finalize === 'stream' ? 'stream' : 'batch');
    themeSetting = v.theme || 'system';
    applyTheme();

    // bar visibility
    const holdSupported = !!v.dictation.holdSupported;
    $('holdToTalk').checked = holdSupported && !!v.dictation.holdToTalk;
    $('holdToTalk').disabled = !holdSupported;
    $('holdToTalk').title = holdSupported ? '' : 'Needs a hotkey backend that reports key release (Hyprland)';
    const holdHint = $('holdToTalkHint');
    holdHint.textContent = holdSupported ? '' : 'Needs Hyprland for now.';
    holdHint.classList.toggle('hidden', holdSupported);
    $('barKeepVisibleWhenIdle').checked = !!v.dictation.keepBarVisibleWhenIdle;

    // danger
    $('graceMs').value = v.danger.graceMs;
    $('vadSensitivity').value = v.danger.vadSensitivity;
    $('livePreviewMs').value = v.danger.livePreviewMs || '';
  } catch (e) {
    setStatus($('cleanupStatus'), 'load failed: ' + e, 'err');
  }
}

// ---------------- dictionary ----------------
function renderDictionary() {
  const list = $('dictionaryList');
  list.innerHTML = '';
  $('dictionaryEmpty').classList.toggle('hidden', dictionaryEntries.length > 0);
  dictionaryEntries.forEach((entry, i) => {
    const row = el('div', 'dict-row');
    const main = el('div', 'dict-main');
    main.appendChild(el('div', 'dict-term', entry.term || ''));
    if (entry.variants && entry.variants.length) {
      main.appendChild(el('div', 'dict-variants', 'sounds like: ' + entry.variants.join(', ')));
    }
    row.appendChild(main);
    const edit = el('button', 'ghost', 'Edit');
    edit.type = 'button';
    edit.addEventListener('click', () => editDictionaryEntry(i));
    const remove = el('button', 'ghost', 'Remove');
    remove.type = 'button';
    remove.addEventListener('click', () => removeDictionaryEntry(i));
    row.appendChild(edit);
    row.appendChild(remove);
    list.appendChild(row);
  });
}

function resetDictionaryForm() {
  editingDictionaryIndex = -1;
  $('dictTerm').value = '';
  $('dictVariants').value = '';
  $('saveDictionaryEntry').textContent = 'Add term';
  $('cancelDictionaryEdit').classList.add('hidden');
  setStatus($('dictionaryStatus'), '');
}

function editDictionaryEntry(i) {
  const entry = dictionaryEntries[i];
  if (!entry) return;
  editingDictionaryIndex = i;
  $('dictTerm').value = entry.term || '';
  $('dictVariants').value = (entry.variants || []).join(', ');
  $('saveDictionaryEntry').textContent = 'Update term';
  $('cancelDictionaryEdit').classList.remove('hidden');
  setStatus($('dictionaryStatus'), '');
  $('dictTerm').focus();
}

async function persistDictionary(next, okMsg) {
  setStatus($('dictionaryStatus'), 'saving...');
  try {
    const res = await window.go.main.App.SaveDictionary({ entries: next });
    if (res && res.error) {
      setStatus($('dictionaryStatus'), res.error, 'err');
      return false;
    }
    dictionaryEntries = (res && res.entries) || [];
    renderDictionary();
    const known = new Set();
    dictionaryEntries.forEach((entry) => {
      known.add(String(entry.term || '').toLowerCase());
      (entry.variants || []).forEach((v) => known.add(String(v).toLowerCase()));
    });
    dictionarySuggestions = dictionarySuggestions.filter((s) => {
      if (known.has(String(s.term || '').toLowerCase())) return false;
      return !(s.variants || []).some((v) => known.has(String(v).toLowerCase()));
    });
    renderDictionarySuggestions();
    setStatus($('dictionaryStatus'), okMsg, 'ok');
    return true;
  } catch (e) {
    setStatus($('dictionaryStatus'), String(e), 'err');
    return false;
  }
}

async function saveDictionaryEntry() {
  const term = $('dictTerm').value.trim();
  if (!term) {
    setStatus($('dictionaryStatus'), 'Enter the correct spelling', 'err');
    $('dictTerm').focus();
    return;
  }
  const variants = $('dictVariants').value
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
  const entry = { term, variants };
  const next = dictionaryEntries.map((e) => ({ term: e.term, variants: (e.variants || []).slice() }));
  if (editingDictionaryIndex >= 0 && editingDictionaryIndex < next.length) {
    next[editingDictionaryIndex] = entry;
  } else {
    next.push(entry);
  }
  const btn = $('saveDictionaryEntry');
  btn.disabled = true;
  const saved = await persistDictionary(next, editingDictionaryIndex >= 0 ? 'updated' : 'added');
  btn.disabled = false;
  if (saved) resetDictionaryForm();
}

async function removeDictionaryEntry(i) {
  const next = dictionaryEntries
    .filter((_, idx) => idx !== i)
    .map((e) => ({ term: e.term, variants: (e.variants || []).slice() }));
  if (await persistDictionary(next, 'removed') && editingDictionaryIndex === i) {
    resetDictionaryForm();
  }
}

$('saveDictionaryEntry').addEventListener('click', saveDictionaryEntry);
$('cancelDictionaryEdit').addEventListener('click', resetDictionaryForm);

function suggestionKey(s) {
  return (String(s.term || '') + '|' + (s.variants || []).join(',')).toLowerCase();
}

function appendSuggestionRow(box, s, dismissed) {
  const row = el('div', 'suggest-row' + (dismissed ? ' dismissed' : ''));
  const main = el('div', 'suggest-main');
  main.appendChild(el('strong', '', s.term || ''));
  if (s.variants && s.variants.length) {
    main.appendChild(el('span', 'suggest-variants', 'sounds like: ' + s.variants.join(', ')));
  }
  row.appendChild(main);
  row.appendChild(el('span', 'suggest-count', String(s.count || 0)));
  const add = el('button', 'ghost small', 'Add');
  add.type = 'button';
  add.addEventListener('click', () => addDictionarySuggestion(s));
  row.appendChild(add);
  if (dismissed) {
    const restore = el('button', 'ghost small', 'Restore');
    restore.type = 'button';
    restore.addEventListener('click', () => restoreDictionarySuggestion(s));
    row.appendChild(restore);
  } else {
    const dismiss = el('button', 'ghost small', 'Dismiss');
    dismiss.type = 'button';
    dismiss.addEventListener('click', () => dismissDictionarySuggestion(s));
    row.appendChild(dismiss);
  }
  box.appendChild(row);
}

function renderDictionarySuggestions() {
  const box = $('dictionarySuggestions');
  if (!box) return;
  box.innerHTML = '';
  const visible = [];
  const dismissed = [];
  dictionarySuggestions.forEach((s) => {
    if (dismissedSuggestions.has(suggestionKey(s))) dismissed.push(s);
    else visible.push(s);
  });
  const empty = $('dictionarySuggestionsEmpty');
  if (empty) empty.classList.toggle('hidden', !dictionarySuggestionsLoaded || visible.length > 0 || dismissed.length > 0);
  visible.forEach((s) => appendSuggestionRow(box, s, false));
  if (dismissed.length) {
    const details = el('details', 'suggest-dismissed');
    const summary = el('summary', '');
    summary.appendChild(document.createTextNode('Previously dismissed'));
    summary.appendChild(el('span', 'suggest-dismissed-count', String(dismissed.length)));
    details.appendChild(summary);
    dismissed.forEach((s) => appendSuggestionRow(details, s, true));
    box.appendChild(details);
  }
}

async function scanDictionarySuggestions() {
  const btn = $('scanDictionarySuggestions');
  if (btn) btn.disabled = true;
  setStatus($('dictionarySuggestionsStatus'), 'scanning...');
  try {
    const res = await window.go.main.App.SuggestDictionaryTerms(50);
    if (res && res.error) {
      setStatus($('dictionarySuggestionsStatus'), res.error, 'err');
      return;
    }
    dictionarySuggestions = (res && res.suggestions) || [];
    dictionarySuggestionsLoaded = true;
    const scanned = (res && res.scanned) || 0;
    let msg = scanned ? 'Scanned ' + scanned + ' dictations' : 'No corrected dictations yet';
    if (!scanned && view && view.cleanup && !view.cleanup.enabled) msg = 'Suggestions need dictation cleanup on.';
    setStatus($('dictionarySuggestionsStatus'), msg, 'ok');
    renderDictionarySuggestions();
  } catch (e) {
    setStatus($('dictionarySuggestionsStatus'), 'scan failed: ' + e, 'err');
  } finally {
    if (btn) btn.disabled = false;
  }
}

async function addDictionarySuggestion(s) {
  const next = dictionaryEntries.map((e) => ({ term: e.term, variants: (e.variants || []).slice() }));
  next.push({ term: s.term, variants: (s.variants || []).slice() });
  if (await persistDictionary(next, 'added')) {
    dictionarySuggestions = dictionarySuggestions.filter((x) => suggestionKey(x) !== suggestionKey(s));
    renderDictionarySuggestions();
  }
}

function saveDismissedSuggestions() {
  try {
    localStorage.setItem('steno-dict-dismissed', JSON.stringify(Array.from(dismissedSuggestions)));
  } catch (e) {
    // Dismissal is a convenience, not required state.
  }
}

function dismissDictionarySuggestion(s) {
  dismissedSuggestions.add(suggestionKey(s));
  saveDismissedSuggestions();
  renderDictionarySuggestions();
}

function restoreDictionarySuggestion(s) {
  dismissedSuggestions.delete(suggestionKey(s));
  saveDismissedSuggestions();
  renderDictionarySuggestions();
}

$('scanDictionarySuggestions').addEventListener('click', scanDictionarySuggestions);


// ---------------- calendar ----------------
let calendarState = { sources: [], events: [] };
let calendarMonth = new Date();
let calendarLoading = false;
let calendarEditMode = false;
let calendarRemoveArmed = '';
let calendarRemoveTimer = null;

function startOfDay(d) {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate());
}

function calendarGridRange() {
  const first = new Date(calendarMonth.getFullYear(), calendarMonth.getMonth(), 1);
  const start = new Date(first);
  start.setDate(1 - first.getDay());
  const end = new Date(start);
  end.setDate(start.getDate() + 42);
  return [start.getTime(), end.getTime()];
}

function applyCalendarView(view) {
  const data = view || {};
  calendarState = { sources: data.sources || [], events: data.events || [] };
  if (data.error) setStatus($('calendarStatus'), data.error, 'err');
  renderCalendar();
}

async function loadCalendar() {
  if (calendarLoading) return;
  calendarLoading = true;
  try {
    const range = calendarGridRange();
    applyCalendarView(await window.go.main.App.Calendar(range[0], range[1]));
  } catch (e) {
    setStatus($('calendarStatus'), 'calendar load failed: ' + e, 'err');
  } finally {
    calendarLoading = false;
  }
}

async function refreshCalendar() {
  const btn = $('calendarRefresh');
  btn.disabled = true;
  setStatus($('calendarStatus'), 'refreshing...');
  try {
    const range = calendarGridRange();
    applyCalendarView(await window.go.main.App.RefreshCalendars(range[0], range[1]));
    setStatus($('calendarStatus'), '');
  } catch (e) {
    setStatus($('calendarStatus'), 'refresh failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

function eventsForDay(day) {
  const start = startOfDay(day).getTime();
  const end = start + 24 * 60 * 60 * 1000;
  return calendarState.events.filter((ev) => {
    const s = new Date(ev.start).getTime();
    const e = new Date(ev.end).getTime();
    return e > start && s < end;
  }).sort((a, b) => new Date(a.start) - new Date(b.start));
}

function fmtCalendarTime(iso) {
  const d = new Date(iso);
  return String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0');
}

let calendarSelectedDay = null;
let calendarExpandedEvent = '';

function appendLinkified(container, text) {
  const re = /(https?:\/\/[^\s<>"']+)/g;
  let last = 0;
  let match;
  while ((match = re.exec(text))) {
    if (match.index > last) container.appendChild(document.createTextNode(text.slice(last, match.index)));
    let url = match[0];
    let trail = '';
    while (/[),.;!?]$/.test(url)) {
      trail = url.slice(-1) + trail;
      url = url.slice(0, -1);
    }
    const a = el('a', 'calendar-inline-link', url);
    a.href = url;
    a.rel = 'noreferrer';
    a.addEventListener('click', (e) => {
      e.preventDefault();
      openExternal(url);
    });
    container.appendChild(a);
    if (trail) container.appendChild(document.createTextNode(trail));
    last = match.index + match[0].length;
  }
  if (last < text.length) container.appendChild(document.createTextNode(text.slice(last)));
}

function calendarJoinLink(url) {
  const a = el('a', 'calendar-join-link', 'Join meeting');
  a.href = url;
  a.rel = 'noreferrer';
  a.addEventListener('click', (e) => {
    e.preventDefault();
    openExternal(url);
  });
  return a;
}

function renderCalendarDayPanel() {
  const panel = $('calendarDayPanel');
  if (!panel) return;
  if (!calendarSelectedDay) {
    panel.classList.add('hidden');
    return;
  }
  panel.classList.remove('hidden');
  $('calendarDayTitle').textContent = calendarSelectedDay.toLocaleDateString(undefined, {
    weekday: 'long', month: 'long', day: 'numeric',
  });
  const events = eventsForDay(calendarSelectedDay);
  $('calendarDayMeta').textContent = events.length === 1 ? '1 event' : events.length + ' events';
  const list = $('calendarDayList');
  list.innerHTML = '';
  if (!events.length) {
    list.appendChild(el('p', 'hint', 'No events.'));
    return;
  }
  events.forEach((ev) => {
    const details = el('details', 'calendar-day-event');
    details.open = calendarExpandedEvent === ev.id;
    details.addEventListener('toggle', () => {
      if (details.open) calendarExpandedEvent = ev.id;
      else if (calendarExpandedEvent === ev.id) calendarExpandedEvent = '';
    });
    const summary = el('summary', 'calendar-day-summary');
    summary.appendChild(el('span', 'calendar-day-time', ev.allDay ? 'All day' : fmtCalendarTime(ev.start)));
    summary.appendChild(el('span', 'calendar-day-title', ev.title || 'Event'));
    if (ev.sourceLabel) summary.appendChild(el('span', 'calendar-day-source', ev.sourceLabel));
    details.appendChild(summary);

    const body = el('div', 'calendar-day-detail');
    body.appendChild(el('div', 'calendar-day-when',
      ev.allDay ? 'All day' : fmtCalendarTime(ev.start) + ' - ' + fmtCalendarTime(ev.end)));
    if (ev.location) {
      const row = el('div', 'calendar-day-meta');
      appendLinkified(row, ev.location);
      body.appendChild(row);
    }
    if (ev.description) {
      const desc = el('div', 'calendar-day-desc');
      appendLinkified(desc, ev.description);
      body.appendChild(desc);
    }
    const actions = el('div', 'calendar-day-actions');
    if (ev.joinUrl) actions.appendChild(calendarJoinLink(ev.joinUrl));
    const startBtn = el('button', 'ghost small', 'Start meeting');
    startBtn.type = 'button';
    startBtn.addEventListener('click', () => {
      $('meetingTitle').value = ev.title || '';
      showPage('meetings');
      startMeeting();
    });
    actions.appendChild(startBtn);
    body.appendChild(actions);
    details.appendChild(body);
    list.appendChild(details);
  });
}

function selectCalendarDay(day, expandedID) {
  const panel = $('calendarDayPanel');
  const wasHidden = !panel || panel.classList.contains('hidden');
  calendarSelectedDay = day;
  calendarExpandedEvent = expandedID || '';
  renderCalendarDayPanel();
  if (wasHidden && panel) {
    const reduce = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    requestAnimationFrame(() => panel.scrollIntoView({ block: 'nearest', behavior: reduce ? 'auto' : 'smooth' }));
  }
}

function renderCalendarGrid() {
  const grid = $('calendarGrid');
  grid.innerHTML = '';
  $('calendarMonth').textContent = calendarMonth.toLocaleDateString(undefined, { month: 'long', year: 'numeric' });
  const first = new Date(calendarMonth.getFullYear(), calendarMonth.getMonth(), 1);
  const start = new Date(first);
  start.setDate(1 - first.getDay());
  const today = new Date();
  for (let i = 0; i < 42; i++) {
    const day = new Date(start);
    day.setDate(start.getDate() + i);
    const cell = el('div', 'calendar-day');
    if (day.getMonth() !== calendarMonth.getMonth()) cell.classList.add('outside');
    if (day.getFullYear() === today.getFullYear() && day.getMonth() === today.getMonth() && day.getDate() === today.getDate()) {
      cell.classList.add('today');
    }
    cell.appendChild(el('span', 'calendar-day-num', String(day.getDate())));
    const dayEvents = eventsForDay(day);
    dayEvents.slice(0, 3).forEach((ev) => {
      const chip = el('button', 'calendar-chip', ev.title || 'Event');
      chip.type = 'button';
      chip.title = (ev.title || 'Event') + (ev.allDay ? ' (all day)' : ' ' + fmtCalendarTime(ev.start));
      chip.addEventListener('click', (e) => {
        e.stopPropagation();
        selectCalendarDay(day, ev.id);
      });
      cell.appendChild(chip);
    });
    if (dayEvents.length > 3) cell.appendChild(el('span', 'calendar-more', '+' + (dayEvents.length - 3)));
    cell.addEventListener('click', () => selectCalendarDay(day));
    grid.appendChild(cell);
  }
}

async function updateCalendarSource(src, patch) {
  try {
    const label = patch.label !== undefined ? patch.label : src.label;
    const enabled = patch.enabled !== undefined ? patch.enabled : src.enabled;
    const view = await window.go.main.App.UpdateCalendarSource(src.id, label, enabled, src.color || '');
    if (view && view.error) {
      setStatus($('calendarSourceStatus'), view.error, 'err');
      return;
    }
    applyCalendarView(view);
  } catch (e) {
    setStatus($('calendarSourceStatus'), 'update failed: ' + e, 'err');
  }
}

async function removeCalendarSource(src) {
  if (calendarRemoveArmed !== src.id) {
    calendarRemoveArmed = src.id;
    renderCalendarSources();
    clearTimeout(calendarRemoveTimer);
    calendarRemoveTimer = setTimeout(() => {
      calendarRemoveArmed = '';
      renderCalendarSources();
    }, 3000);
    return;
  }
  calendarRemoveArmed = '';
  clearTimeout(calendarRemoveTimer);
  try {
    const view = await window.go.main.App.RemoveCalendarSource(src.id);
    if (view && view.error) setStatus($('calendarSourceStatus'), view.error, 'err');
    applyCalendarView(view);
  } catch (e) {
    setStatus($('calendarSourceStatus'), 'remove failed: ' + e, 'err');
  }
}

function calendarSourceMeta(src) {
  const st = src.status || {};
  let meta = src.kind === 'ics_url' ? 'Link (ICS)' : 'File (.ics)';
  if (!src.enabled) meta += ', off';
  if (!src.hasLocation) meta += ', no saved location';
  else if (st.error) meta += ', ' + st.error;
  else {
    meta += ', ' + calendarSyncLabel(st.lastSync);
    if (st.events) meta += ', ' + st.events + ' events';
    if (st.tzFallbacks) meta += ', ' + st.tzFallbacks + ' with unknown time zone';
  }
  return meta;
}

function calendarSyncLabel(iso) {
  const t = new Date(iso).getTime();
  if (!iso || !isFinite(t) || t <= 0) return 'not synced yet';
  const d = new Date(t);
  const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  if (d.toDateString() === new Date().toDateString()) return 'synced ' + time;
  const day = d.toLocaleDateString([], { month: 'short', day: 'numeric' });
  return 'synced ' + day + ' ' + time;
}

function renderCalendarSources() {
  const list = $('calendarSourceList');
  list.innerHTML = '';
  $('calendarSourceEmpty').classList.toggle('hidden', calendarState.sources.length > 0);
  $('calendarEditToggle').textContent = calendarEditMode ? 'Done' : 'Edit calendars';
  $('calendarEditToggle').classList.toggle('active', calendarEditMode);
  $('calendarEditToggle').classList.toggle('hidden', calendarState.sources.length === 0);
  calendarState.sources.forEach((src) => {
    const st = src.status || {};
    const row = el('div', 'calendar-source' + (calendarEditMode ? ' editing' : ''));
    if (!calendarEditMode) {
      const main = el('div', 'calendar-source-main');
      main.appendChild(el('div', 'calendar-source-name', src.label || 'Calendar'));
      main.appendChild(el('div', 'calendar-source-meta' + (st.error ? ' err' : ''), calendarSourceMeta(src)));
      row.appendChild(main);
      list.appendChild(row);
      return;
    }
    const editRow = el('div', 'calendar-source-edit-row');
    const sw = el('label', 'switch');
    const cb = document.createElement('input');
    cb.type = 'checkbox';
    cb.checked = !!src.enabled;
    cb.addEventListener('change', () => updateCalendarSource(src, { enabled: cb.checked }));
    sw.appendChild(cb);
    sw.appendChild(el('span', 'slider'));
    editRow.appendChild(sw);

    const label = el('input', 'calendar-source-label');
    label.value = src.label || 'Calendar';
    label.setAttribute('aria-label', 'Calendar name');
    label.addEventListener('change', () => updateCalendarSource(src, { label: label.value }));
    label.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        e.preventDefault();
        label.blur();
      }
    });
    editRow.appendChild(label);

    const remove = el('button', 'ghost small', calendarRemoveArmed === src.id ? 'Click again' : 'Remove');
    remove.type = 'button';
    remove.addEventListener('click', () => removeCalendarSource(src));
    editRow.appendChild(remove);
    row.appendChild(editRow);
    row.appendChild(el('div', 'calendar-source-meta' + (st.error ? ' err' : ''), calendarSourceMeta(src)));
    list.appendChild(row);
  });
}

function renderCalendar() {
  renderCalendarGrid();
  renderCalendarDayPanel();
  renderCalendarSources();
}

function shiftCalendarMonth(delta) {
  calendarMonth = new Date(calendarMonth.getFullYear(), calendarMonth.getMonth() + delta, 1);
  loadCalendar();
}

async function addCalendarSource() {
  const label = $('calendarLabel').value.trim();
  const kind = calendarKindSelect.getValue();
  const location = $('calendarLocation').value.trim();
  if (!location) {
    setStatus($('calendarSourceStatus'), 'Enter a URL or file path', 'err');
    return;
  }
  const btn = $('addCalendarSource');
  btn.disabled = true;
  setStatus($('calendarSourceStatus'), 'adding...');
  try {
    const view = await window.go.main.App.AddCalendarSource({ label, kind, location });
    if (view && view.error) {
      setStatus($('calendarSourceStatus'), view.error, 'err');
      return;
    }
    $('calendarLabel').value = '';
    $('calendarLocation').value = '';
    resetCalendarKind();
    $('calendarAddForm').classList.add('hidden');
    setStatus($('calendarSourceStatus'), 'added', 'ok');
    applyCalendarView(view);
    refreshCalendar();
  } catch (e) {
    setStatus($('calendarSourceStatus'), 'add failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

$('calendarRefresh').addEventListener('click', refreshCalendar);
$('calendarPrev').addEventListener('click', () => shiftCalendarMonth(-1));
$('calendarNext').addEventListener('click', () => shiftCalendarMonth(1));
$('calendarToday').addEventListener('click', () => {
  calendarMonth = new Date();
  loadCalendar();
});
$('calendarAddToggle').addEventListener('click', () => {
  const form = $('calendarAddForm');
  const show = form.classList.contains('hidden');
  if (show) resetCalendarKind();
  form.classList.toggle('hidden', !show);
  if (show) $('calendarLabel').focus();
});
$('calendarEditToggle').addEventListener('click', () => {
  calendarEditMode = !calendarEditMode;
  renderCalendarSources();
});
$('cancelCalendarSource').addEventListener('click', () => {
  $('calendarAddForm').classList.add('hidden');
  setStatus($('calendarSourceStatus'), '');
});
$('addCalendarSource').addEventListener('click', addCalendarSource);
function updateCalendarLocationPlaceholder() {
  const byKind = calendarKindSelect.getValue() === 'ics_file';
  $('calendarLocationLabel').textContent = byKind ? 'File path' : 'Link';
  $('calendarLocation').placeholder = byKind
    ? '/home/you/calendar.ics'
    : 'https://example.com/calendar.ics';
}
$('calendarDayClose').addEventListener('click', () => {
  calendarSelectedDay = null;
  calendarExpandedEvent = '';
  renderCalendarDayPanel();
});

// ---------------- settings: save handlers ----------------
async function saveCleanup(clearKey) {
  const btn = $('saveCleanup');
  btn.disabled = true;
  const selectedProvider = providerSelect.getValue();
  const providerName = $('providerName').value.trim();
  if (!providerName) {
    setStatus($('cleanupStatus'), 'Provider name is required', 'err');
    btn.disabled = false;
    return;
  }
  setStatus($('cleanupStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SaveCleanup({
      enabled: $('enabled').checked,
      provider: selectedProvider === '__add__' ? '' : selectedProvider,
      providerName: providerName,
      url: $('url').value.trim(),
      model: $('model').value.trim(),
      style: cleanupStyleSelect.getValue(),
      summarizeBullets: $('summarizeBullets').checked,
      apiKey: $('apikey').value,
      clearKey: !!clearKey,
      gatewayId: $('cfGatewayId').value.trim(),
      keyOptional: !!providerPreset(providerPresetSelect.getValue()).keyOptional,
    });
    if (err) {
      setStatus($('cleanupStatus'), err, 'err');
    } else {
      $('apikey').value = '';
      await loadSettings();
      setStatus($('cleanupStatus'), 'saved', 'ok');
      refreshHome();
    }
  } catch (e) {
    setStatus($('cleanupStatus'), 'save failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

async function fetchModels() {
  const btn = $('fetchModels');
  btn.disabled = true;
  $('modelsState').textContent = 'fetching...';
  try {
    const res = await window.go.main.App.FetchModels($('url').value.trim(), $('apikey').value, $('cfGatewayId').value.trim());
    if (res.error) {
      $('modelsState').textContent = res.error;
      return;
    }
    comboModels = res.models || [];
    $('modelsState').textContent = comboModels.length + ' models';
    if (!$('model').value && comboModels.length) {
      $('model').value = comboModels[0];
    }
    renderCombo();
    $('model').focus();
  } catch (e) {
    $('modelsState').textContent = String(e);
  } finally {
    btn.disabled = false;
  }
}

async function testCleanup() {
  const btn = $('test');
  const res = $('result');
  btn.disabled = true;
  setStatus($('testStatus'), 'running...');
  res.textContent = '';
  res.className = 'result';
  try {
    const out = await window.go.main.App.TestCleanup(
      $('sample').value, $('url').value.trim(), $('model').value.trim(),
      $('apikey').value, cleanupStyleSelect.getValue(), $('summarizeBullets').checked,
      $('cfGatewayId').value.trim()
    );
    if (out.startsWith('error: ')) {
      res.textContent = out.slice(7);
      res.className = 'result err';
      setStatus($('testStatus'), 'failed', 'err');
    } else {
      res.textContent = out;
      setStatus($('testStatus'), 'done', 'ok');
    }
  } catch (e) {
    res.textContent = String(e);
    res.className = 'result err';
    setStatus($('testStatus'), 'failed', 'err');
  } finally {
    btn.disabled = false;
  }
}

function fmtMB(n) {
  return (n / (1024 * 1024)).toFixed(1) + ' MB';
}

if (window.runtime && window.runtime.EventsOn) {
  window.runtime.EventsOn('model-progress', (p) => {
    const st = $('downloadStatus');
    if (!st || !p) return;
    let msg = 'downloading';
    if (p.percent >= 0) msg += ' ' + p.percent + '%';
    if (p.total > 0) {
      msg += ' (' + fmtMB(p.done) + ' / ' + fmtMB(p.total) + ')';
    } else if (p.done > 0) {
      msg += ' (' + fmtMB(p.done) + ')';
    }
    st.textContent = msg;
    st.className = 'status';
  });
}

async function downloadModel() {
  const btn = $('downloadModel');
  btn.disabled = true;
  setStatus($('downloadStatus'), 'starting download...');
  const chosenLang = languageSelect.getValue();
  const chosenModel = dictModelSelect.getValue();
  const chosenDevice = dictationDeviceSelect.getValue();
  try {
    const err = await window.go.main.App.DownloadModel(chosenModel, chosenLang);
    if (err) {
      setStatus($('downloadStatus'), err, 'err');
    } else {
      await loadSettings();
      languageSelect.setValue(chosenLang);
      dictModelSelect.setValue(chosenModel);
      dictationDeviceSelect.setValue(chosenDevice);
      updateModelStatus(true);
      await saveDictation();
      await refreshHome();
      setStatus($('downloadStatus'), 'downloaded', 'ok');
    }
  } catch (e) {
    setStatus($('downloadStatus'), 'download failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

async function deleteModel() {
  const btn = $('deleteModel');
  btn.disabled = true;
  setStatus($('modelStatus'), 'deleting...');
  try {
    const err = await window.go.main.App.DeleteModel(dictModelSelect.getValue(), languageSelect.getValue());
    if (err) {
      setStatus($('modelStatus'), err, 'err');
    } else {
      await loadSettings();
      await refreshState();
      await refreshHome();
    }
  } catch (e) {
    setStatus($('modelStatus'), 'delete failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

async function copyText(text, statusEl) {
  try {
    await navigator.clipboard.writeText(text || '');
    setStatus(statusEl, 'copied', 'ok');
  } catch (e) {
    setStatus(statusEl, 'copy failed', 'err');
  }
}

let dictationSaveTimer = null;
function queueDictationSave() {
  if (!view) return;
  if (dictationSaveTimer) clearTimeout(dictationSaveTimer);
  dictationSaveTimer = setTimeout(saveDictation, 220);
}

async function saveDictation() {
  if (!view) return;
  setStatus($('dictationStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SaveDictation({
      language: languageSelect.getValue(),
      model: dictModelSelect.getValue(),
      device: dictationDeviceSelect.getValue(),
      holdToTalk: !$('holdToTalk').disabled && $('holdToTalk').checked,
    });
    if (err) {
      setStatus($('dictationStatus'), err, 'err');
    } else {
      setStatus($('dictationStatus'), 'saved', 'ok');
      refreshHome();
    }
  } catch (e) {
    setStatus($('dictationStatus'), 'save failed: ' + e, 'err');
  }
}

async function applyHotkey() {
  const btn = $('applyHotkey');
  btn.disabled = true;
  setStatus($('hotkeyStatus'), 'applying...');
  try {
    const res = await window.go.main.App.ApplyHotkey($('hotkeyInput').value);
    if (res && res.error) {
      setStatus($('hotkeyStatus'), res.error, 'err');
    } else {
      const label = res && (res.detail || res.backend);
      setStatus($('hotkeyStatus'), 'hotkey set', 'ok');
    }
  } catch (e) {
    setStatus($('hotkeyStatus'), 'apply failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

let cleanupOptionsTimer = null;
function queueCleanupOptionsSave() {
  if (!view) return;
  if (cleanupOptionsTimer) clearTimeout(cleanupOptionsTimer);
  cleanupOptionsTimer = setTimeout(saveCleanupOptions, 180);
}

async function saveCleanupOptions() {
  setStatus($('cleanupStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SetCleanupOptions({
      style: cleanupStyleSelect.getValue(),
      summarizeBullets: $('summarizeBullets').checked,
    });
    if (err) {
      setStatus($('cleanupStatus'), err, 'err');
      return;
    }
    if (view && view.cleanup) {
      view.cleanup.style = cleanupStyleSelect.getValue();
      view.cleanup.summarizeBullets = $('summarizeBullets').checked;
    }
    setStatus($('cleanupStatus'), 'saved', 'ok');
  } catch (e) {
    setStatus($('cleanupStatus'), 'save failed: ' + e, 'err');
  }
}

async function saveHistorySettings() {
  if (!view) return;
  setStatus($('historySettingsStatus'), 'saving...');
  try {
    const mode = historyModeSelect.getValue();
    const err = await window.go.main.App.SaveHistory({ mode });
    if (err) {
      setStatus($('historySettingsStatus'), err, 'err');
    } else {
      if (view && view.history) view.history.mode = mode;
      setStatus($('historySettingsStatus'), 'saved', 'ok');
    }
  } catch (e) {
    setStatus($('historySettingsStatus'), 'save failed: ' + e, 'err');
  }
}

let meetingsSaveTimer = null;
function queueMeetingsSave() {
  if (!view) return;
  if (meetingsSaveTimer) clearTimeout(meetingsSaveTimer);
  meetingsSaveTimer = setTimeout(saveMeetings, 180);
}

async function saveMeetings() {
  setStatus($('meetingsStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SaveMeetings({
      microphoneDevice: microphoneSelect.getValue(),
      systemAudioDevice: systemAudioSelect.getValue(),
      micMutedByDefault: $('micMutedByDefault').checked,
      autoDetect: !$('meetingAutoDetect').disabled && $('meetingAutoDetect').checked,
      device: meetingsDeviceSelect.getValue(),
      cleanupEnabled: $('meetingCleanupEnabled').checked,
      calendarPrompt: $('calendarPrompt').checked,
      notesEnabled: $('meetingNotesEnabled').checked,
    });
    if (err) {
      setStatus($('meetingsStatus'), err, 'err');
    } else {
      setStatus($('meetingsStatus'), 'saved', 'ok');
      refreshHome();
    }
  } catch (e) {
    setStatus($('meetingsStatus'), 'save failed: ' + e, 'err');
  }
}

let advancedSaveTimer = null;
function queueAdvancedSave() {
  if (!view) return;
  if (advancedSaveTimer) clearTimeout(advancedSaveTimer);
  advancedSaveTimer = setTimeout(saveAdvanced, 220);
}

async function saveTheme(value) {
  themeSetting = value || 'system';
  applyTheme();
  try {
    const err = await window.go.main.App.SaveAppearance(themeSetting);
    setStatus($('appearanceStatus'), err || '', err ? 'err' : '');
  } catch (e) {
    setStatus($('appearanceStatus'), 'save failed', 'err');
  }
}

appearanceButtons.forEach((btn) => {
  btn.addEventListener('click', () => saveTheme(btn.dataset.themeValue));
});

async function saveAdvanced() {
  setStatus($('advancedStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SaveAdvanced({
      engineCommand: $('engineCommand').value.trim(),
      whisperModelPath: $('whisperModelPath').value.trim(),
      debug: $('debug').checked,
      finalize: finalizeSelect.getValue(),
    });
    setStatus($('advancedStatus'), err ? err : 'saved', err ? 'err' : 'ok');
  } catch (e) {
    setStatus($('advancedStatus'), 'save failed: ' + e, 'err');
  }
}

let dangerSaveTimer = null;
function queueDangerSave() {
  if (!view) return;
  if (dangerSaveTimer) clearTimeout(dangerSaveTimer);
  dangerSaveTimer = setTimeout(saveDanger, 220);
}

async function saveDanger() {
  setStatus($('dangerStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SaveDanger({
      graceMs: parseInt($('graceMs').value, 10) || 0,
      vadSensitivity: parseFloat($('vadSensitivity').value),
      livePreviewMs: $('livePreviewMs').value.trim() ? (parseInt($('livePreviewMs').value, 10) || 0) : 0,
    });
    setStatus($('dangerStatus'), err ? err : 'saved', err ? 'err' : 'ok');
  } catch (e) {
    setStatus($('dangerStatus'), 'save failed: ' + e, 'err');
  }
}

$('enabled').addEventListener('change', async (e) => {
  const want = e.target.checked;
  e.target.disabled = true;
  setStatus($('cleanupStatus'), want ? 'enabling...' : 'disabling...');
  try {
    const err = await window.go.main.App.SetCleanupEnabled(want);
    if (err) {
      e.target.checked = !want;
      setStatus($('cleanupStatus'), err, 'err');
      const noProvider = err.indexOf('no AI provider') !== -1 || err.indexOf('provider') !== -1;
      if (want && noProvider) {
        providerSelect.setValue('__add__');
        loadProviderForm('__add__');
        setProviderEditor(true);
      }
      return;
    }
    if (view && view.cleanup) view.cleanup.enabled = want;
    setStatus($('cleanupStatus'), want ? 'enabled' : 'disabled', 'ok');
    refreshHome();
  } catch (err) {
    e.target.checked = !want;
    setStatus($('cleanupStatus'), 'toggle failed: ' + err, 'err');
  } finally {
    e.target.disabled = false;
  }
});

$('editProvider').addEventListener('click', () => {
  const open = $('providerEditor').classList.contains('hidden');
  setProviderEditor(open);
  if (open && providerSelect.getValue() === '__add__') $('providerName').focus();
});
['url', 'model', 'apikey', 'providerName'].forEach((id) => {
  $(id).addEventListener('input', updateProviderSummary);
});
$('url').addEventListener('input', () => {
  applyProviderPreset(inferProviderPreset($('url').value), false);
});
$('saveCleanup').addEventListener('click', () => saveCleanup(false));
$('clearKey').addEventListener('click', () => saveCleanup(true));
$('fetchModels').addEventListener('click', fetchModels);
$('test').addEventListener('click', testCleanup);
$('summarizeBullets').addEventListener('change', queueCleanupOptionsSave);
$('downloadModel').addEventListener('click', downloadModel);
$('deleteModel').addEventListener('click', deleteModel);
$('copyAutostart').addEventListener('click', () => copyText($('flatpakAutostart').textContent, $('flatpakHotkeyStatus')));
$('applyHotkey').addEventListener('click', applyHotkey);
$('barKeepVisibleWhenIdle').addEventListener('change', async (e) => {
  const want = e.target.checked;
  e.target.disabled = true;
  setStatus($('dictationStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SetKeepBarVisibleWhenIdle(want);
    if (err) {
      if (!err.startsWith('saved,')) e.target.checked = !want;
      setStatus($('dictationStatus'), err, 'err');
    } else {
      if (view && view.dictation) view.dictation.keepBarVisibleWhenIdle = want;
      setStatus($('dictationStatus'), 'saved', 'ok');
    }
  } catch (err) {
    e.target.checked = !want;
    setStatus($('dictationStatus'), 'save failed: ' + err, 'err');
  } finally {
    e.target.disabled = false;
  }
});
['micMutedByDefault', 'meetingAutoDetect', 'calendarPrompt', 'meetingCleanupEnabled', 'meetingNotesEnabled'].forEach((id) => {
  $(id).addEventListener('change', queueMeetingsSave);
});
['engineCommand', 'whisperModelPath'].forEach((id) => $(id).addEventListener('change', queueAdvancedSave));
$('debug').addEventListener('change', queueAdvancedSave);
['graceMs', 'vadSensitivity', 'livePreviewMs'].forEach((id) => $(id).addEventListener('change', queueDangerSave));
$('resetGrace').addEventListener('click', () => {
  if (view) {
    $('graceMs').value = view.danger.defaultGraceMs;
    saveDanger();
  }
});
$('resetVad').addEventListener('click', () => {
  if (view) {
    $('vadSensitivity').value = view.danger.defaultVadSensitivity;
    saveDanger();
  }
});
$('resetLivePreview').addEventListener('click', () => {
  if (view) {
    $('livePreviewMs').value = view.danger.defaultLivePreviewMs || '';
    saveDanger();
  }
});

// ---------------- history ----------------
let historyItems = [];
let selectedHistoryID = '';
let selectedHistoryDetail = null;
let historyShowingRaw = false;
let historyDeleteArmed = false;
let historyDeleteTimer = null;
let historySearchTimer = null;
let historySearchSeq = 0;

function historySnippet(text) {
  const t = String(text || '').replace(/\s+/g, ' ').trim();
  if (t.length <= 180) return t;
  return t.slice(0, 177).trimEnd() + '...';
}

function resetHistoryDeleteArm() {
  historyDeleteArmed = false;
  if (historyDeleteTimer) {
    clearTimeout(historyDeleteTimer);
    historyDeleteTimer = null;
  }
  $('historyDetailDelete').textContent = 'Delete';
}

function highlightHistoryItem() {
  document.querySelectorAll('.history-item').forEach((item) => {
    item.classList.toggle('active', item.dataset.id === selectedHistoryID);
  });
}

function renderHistoryList() {
  const box = $('historyList');
  box.innerHTML = '';
  const query = $('historySearch').value.trim();
  $('historyEmpty').classList.toggle('hidden', historyItems.length > 0);
  const emptyMsg = query ? 'No matches.' : ((view && view.history && view.history.mode === 'off') ? 'Saving is off.' : 'Press the hotkey and speak. Text shows up here.');
  $('historyEmpty').textContent = emptyMsg;
  historyItems.forEach((item) => {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'history-item' + (item.id === selectedHistoryID ? ' active' : '');
    btn.dataset.id = item.id;
    const top = el('div', 'row history-item-top');
    top.append(el('span', 'history-item-snippet', historySnippet(item.text)));
    if (item.syncState === 'pending') {
      top.append(el('span', 'badge none', 'Pending cloud'));
    }
    const meta = el('span', 'history-item-meta', [
      fmtMeetingDate(item.startedAt),
      fmtMeetingDuration(item.durationMs),
    ].filter(Boolean).join(', '));
    btn.append(top, meta);
    btn.addEventListener('click', () => selectHistory(item.id, true));
    box.append(btn);
  });
}

async function refreshHistory() {
  const query = $('historySearch').value.trim();
  const seq = ++historySearchSeq;
  try {
    const res = await window.go.main.App.ListHistory(query, 100);
    if (seq !== historySearchSeq) return;
    if (res && res.error) {
      setStatus($('historyStatus'), 'Could not load history: ' + res.error, 'err');
      return;
    }
    historyItems = (res && Array.isArray(res.dictations)) ? res.dictations : [];
    const hint = $('historyPageHint');
    if (hint) {
      const mode = view && view.history ? view.history.mode : 'local';
      hint.textContent = mode === 'off'
        ? 'Saving is off. Turn it on in Settings > History.'
        : 'Your dictations, saved on this device.';
    }
    renderHistoryList();
  } catch (e) {
    if (seq === historySearchSeq) setStatus($('historyStatus'), 'list dictations failed: ' + e, 'err');
  }
}

function renderHistoryDetail() {
  const detail = selectedHistoryDetail;
  if (!detail) return;
  $('historyDetailCard').classList.remove('hidden');
  $('historyDetailEmpty').classList.add('hidden');
  $('historyDetailTitle').textContent = detail.title || 'Dictation';
  $('historyDetailMeta').textContent = [
    fmtMeetingDate(detail.startedAt),
    fmtMeetingDuration(detail.durationMs),
  ].filter(Boolean).join(', ');
  const seg = (detail.segments && detail.segments[0]) || {};
  const cleaned = seg.text || '';
  const raw = seg.rawText || '';
  const differs = raw.trim() !== '' && raw.trim() !== cleaned.trim();
  if (!differs) historyShowingRaw = false;
  const shown = historyShowingRaw && differs ? raw : cleaned;
  $('historyDetailText').textContent = shown || '(empty)';
  $('historyTextToggle').classList.toggle('hidden', !differs);
  $('historyShowCleaned').classList.toggle('active', !historyShowingRaw);
  $('historyShowRaw').classList.toggle('active', historyShowingRaw);
  $('historyDetailSync').classList.toggle('hidden', detail.syncState !== 'pending');
}

async function selectHistory(id, reveal) {
  if (!id) return;
  selectedHistoryID = id;
  resetHistoryDeleteArm();
  highlightHistoryItem();
  try {
    const res = await window.go.main.App.GetHistory(id);
    if (res && res.error) {
      setStatus($('historyStatus'), 'open dictation: ' + res.error, 'err');
      return;
    }
    selectedHistoryDetail = res.detail;
    historyShowingRaw = false;
    renderHistoryDetail();
    setStatus($('historyDetailStatus'), '');
  } catch (e) {
    setStatus($('historyStatus'), 'open dictation failed: ' + e, 'err');
  }
}

async function copyHistoryDetail() {
  if (!selectedHistoryDetail) return;
  await copyText($('historyDetailText').textContent, $('historyDetailStatus'));
}

async function copyLastHistory() {
  try {
    const res = await window.go.main.App.ListHistory('', 1);
    if (res && res.error) {
      setStatus($('historyStatus'), res.error, 'err');
      return;
    }
    const list = (res && res.dictations) || [];
    if (!list.length) {
      setStatus($('historyStatus'), 'No dictations yet.', '');
      return;
    }
    await copyText(list[0].text, $('historyStatus'));
  } catch (e) {
    setStatus($('historyStatus'), 'copy failed: ' + e, 'err');
  }
}

async function deleteHistory() {
  if (!selectedHistoryID) return;
  if (!historyDeleteArmed) {
    historyDeleteArmed = true;
    $('historyDetailDelete').textContent = 'Click again to delete';
    historyDeleteTimer = setTimeout(resetHistoryDeleteArm, 3000);
    return;
  }
  const id = selectedHistoryID;
  resetHistoryDeleteArm();
  try {
    const err = await window.go.main.App.DeleteHistory(id);
    if (err) {
      setStatus($('historyDetailStatus'), 'delete failed: ' + err, 'err');
      return;
    }
    selectedHistoryID = '';
    selectedHistoryDetail = null;
    $('historyDetailCard').classList.add('hidden');
    $('historyDetailEmpty').classList.remove('hidden');
    await refreshHistory();
    refreshHome();
    setStatus($('historyStatus'), 'dictation deleted', 'ok');
  } catch (e) {
    setStatus($('historyDetailStatus'), 'delete failed: ' + e, 'err');
  }
}

$('historySearch').addEventListener('input', () => {
  if (historySearchTimer) clearTimeout(historySearchTimer);
  historySearchTimer = setTimeout(refreshHistory, 150);
});
$('historyRefresh').addEventListener('click', refreshHistory);
$('historyCopyLast').addEventListener('click', copyLastHistory);
$('historyDetailCopy').addEventListener('click', copyHistoryDetail);
$('historyDetailDelete').addEventListener('click', deleteHistory);
$('historyShowCleaned').addEventListener('click', () => {
  historyShowingRaw = false;
  renderHistoryDetail();
});
$('historyShowRaw').addEventListener('click', () => {
  historyShowingRaw = true;
  renderHistoryDetail();
});

// ---------------- meetings ----------------
let meetingRecording = false;
let meetingSaving = false;
let meetingRetrying = false;
let meetingMicMuted = false;
let meetingStartedAt = 0;
let meetingTimer = null;
let meetingSavedTimer = null;
let selectedMeetingID = '';
let deleteArmed = false;
let deleteTimer = null;
let meetingSummaries = [];
let meetingSummaryBusy = false;
let selectedMeetingStatus = '';
let selectedMeetingSummaries = [];

function fmtMeetingTime(ms) {
  const total = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(total / 3600);
  const m = String(Math.floor((total % 3600) / 60)).padStart(2, '0');
  const s = String(total % 60).padStart(2, '0');
  return h > 0 ? h + ':' + m + ':' + s : m + ':' + s;
}

function fmtMeetingDuration(ms) {
  return fmtMeetingTime(ms || 0);
}

function fmtMeetingDate(iso) {
  if (!iso) return '';
  const d = new Date(iso);
  if (isNaN(d.getTime())) return String(iso);
  return d.toLocaleString([], {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function meetingStatusLabel(status) {
  if (status === 'completed') return 'saved';
  if (status === 'failed') return 'needs transcription';
  if (status === 'recording') return 'recording';
  return status || 'unknown';
}

function setMeter(channel, level) {
  const pct = Math.max(0, Math.min(100, Math.round((level || 0) * 100)));
  const meter = channel === 'me' ? $('meMeter') : $('otherMeter');
  const val = channel === 'me' ? $('meLevelVal') : $('otherLevelVal');
  if (!meter || !val) return;
  meter.style.width = pct + '%';
  val.textContent = pct + '%';
  val.className = 'badge' + (pct > 0 ? '' : ' none');
}

function clearMeetingMeters() {
  setMeter('me', 0);
  setMeter('other', 0);
}

function setMeetingBadge(state, label) {
  const pill = $('meetingPill');
  if (!pill) return;
  pill.className = 'meeting-state ' + state;
  $('meetingState').textContent = label;
}

function setMeetingProgress(visible) {
  $('meetingProgress').classList.toggle('hidden', !visible);
}

function setDetailProgress(visible) {
  $('meetingDetailProgress').classList.toggle('hidden', !visible);
}

function setMeetingsNavRecording(on) {
  $('meetingsNavDot').classList.toggle('hidden', !on);
}

function renderMeetingSummaryList(containerID, summaries, highlightLastFinal) {
  const box = $(containerID);
  if (!box) return;
  box.innerHTML = '';
  const list = summaries || [];
  list.forEach((sum, idx) => {
    const isFinal = !!highlightLastFinal && idx === list.length - 1;
    const item = el('div', 'meeting-summary-item' + (isFinal ? ' final' : ''));
    const head = el('div', 'row');
    const start = fmtMeetingTime(sum.rangeStartMs || 0);
    const end = fmtMeetingTime(sum.rangeEndMs || 0);
    head.append(el('span', 'meeting-summary-range', start + ' - ' + end));
    if (isFinal) {
      head.append(el('span', 'badge final-badge', 'Final'));
    }
    const text = el('div', 'meeting-summary-text');
    text.innerHTML = notesMarkdownHTML(sum.text || '');
    item.append(head, text);
    box.append(item);
  });
}

function renderLiveSummaries() {
  const box = $('meetingSummaryList');
  if (!box) return;
  const has = meetingSummaries.length > 0;
  box.classList.toggle('hidden', !has);
  if (has) {
    renderMeetingSummaryList('meetingSummaryList', meetingSummaries, false);
  }
}

function syncMeetingSummaryButtons() {
  const disabled = meetingSummaryBusy || !meetingRecording || meetingSaving;
  if ($('meetingSummaryNew')) $('meetingSummaryNew').disabled = disabled;
  if ($('meetingSummaryAll')) $('meetingSummaryAll').disabled = disabled;
}

async function summarizeMeeting(fromStart) {
  if (meetingSummaryBusy) return;
  meetingSummaryBusy = true;
  syncMeetingSummaryButtons();
  setStatus($('meetingSummaryStatus'), 'summarizing...');
  try {
    const res = await window.go.main.App.SummarizeMeeting(!!fromStart);
    if (res && Array.isArray(res.summaries)) meetingSummaries = res.summaries;
    if (res && res.error) {
      setStatus($('meetingSummaryStatus'), res.error, 'err');
    } else {
      renderLiveSummaries();
      setStatus($('meetingSummaryStatus'), 'saved', 'ok');
    }
  } catch (e) {
    setStatus($('meetingSummaryStatus'), 'summary failed: ' + e, 'err');
  } finally {
    meetingSummaryBusy = false;
    syncMeetingSummaryButtons();
  }
}

let liveTimelineStick = true;

function renderMeetingTimeline(containerID, segments, emptyText, followBottom) {
  const box = $(containerID);
  if (!box) return;
  const prevScroll = box.scrollTop;
  box.innerHTML = '';
  const list = segments || [];
  if (!list.length) {
    box.append(el('p', 'hint', emptyText || 'No transcript yet'));
    if (followBottom) {
      box.scrollTop = box.scrollHeight;
    }
    return;
  }
  list.forEach((seg) => {
    const row = el('div', 'meeting-seg' + (seg.provisional ? ' provisional' : ''));
    const channel = seg.channel === 'me' ? 'me' : 'other';
    const badge = el('span', 'seg-channel' + (channel === 'other' ? ' other' : ''), channel === 'me' ? 'Me' : 'Other');
    const time = el('span', 'seg-time', fmtMeetingTime(seg.t0Ms || 0));
    const text = el('span', 'seg-text', seg.text || '');
    row.append(badge, time, text);
    box.append(row);
  });
  if (followBottom) {
    if (liveTimelineStick) {
      box.scrollTop = box.scrollHeight;
    } else {
      box.scrollTop = prevScroll;
    }
  }
}

function renderMeetingState(st) {
  const rec = !!(st && st.recording);
  meetingRecording = rec;
  if (rec) meetingSaving = false;
  meetingMicMuted = !!(rec && st && st.micMuted);
  $('meetingStart').classList.toggle('hidden', rec || meetingSaving);
  $('meetingStart').disabled = false;
  $('meetingMute').classList.toggle('hidden', !rec || meetingSaving);
  $('meetingMute').classList.toggle('active', meetingMicMuted);
  $('meetingMute').disabled = false;
  $('meetingMute').textContent = meetingMicMuted ? 'Unmute mic' : 'Mute mic';
  $('micMutedBadge').classList.toggle('hidden', !(rec && meetingMicMuted));
  $('meetingStop').classList.toggle('hidden', !rec || meetingSaving);
  $('meetingStop').disabled = false;
  $('meetingTitle').disabled = rec || meetingSaving;
  $('meetingCard').classList.toggle('recording', rec);
  $('meetingCard').classList.toggle('saving', meetingSaving);
  setMeetingsNavRecording(rec);
  $('meetingSummarySection').classList.toggle('hidden', !rec || meetingSaving);
  if (rec) {
    meetingSummaries = (st && Array.isArray(st.summaries)) ? st.summaries.slice() : [];
    renderLiveSummaries();
  }
  syncMeetingSummaryButtons();
  $('meetingHeading').textContent = rec && st && st.title ? st.title : 'New meeting';
  if (rec) {
    setMeetingBadge('recording', 'Recording');
    setMeetingProgress(false);
  } else if (!meetingSaving) {
    setMeetingBadge('idle', 'Ready');
    setMeetingProgress(false);
  }
  if (st && st.microphoneDevice) {
    $('meetingMicDevice').textContent = st.microphoneDevice;
  } else {
    $('meetingMicDevice').textContent = 'Default microphone';
  }
  if (st && st.systemDevice) {
    $('meetingSystemDevice').textContent = st.systemDevice;
  } else {
    $('meetingSystemDevice').textContent = 'Default computer audio';
  }
  if (rec) {
    meetingStartedAt = st.startedAtMillis || Date.now();
    if (meetingTimer) clearInterval(meetingTimer);
    const tick = () => {
      if (!meetingRecording) return;
      $('meetingElapsed').textContent = fmtMeetingTime(Date.now() - meetingStartedAt);
    };
    tick();
    meetingTimer = setInterval(tick, 200);
  } else if (!meetingSaving) {
    if (meetingTimer) {
      clearInterval(meetingTimer);
      meetingTimer = null;
    }
    $('meetingElapsed').textContent = '00:00';
  }
  if (st && st.error) {
    setStatus($('meetingStatus'), st.error, 'err');
  }
  if (rec) {
    renderMeetingTimeline('meetingLiveTimeline', (st && st.segments) || [], 'Listening...', true);
  } else if (!meetingSaving) {
    renderMeetingTimeline('meetingLiveTimeline', [], 'No transcript yet');
  }
}

async function toggleMeetingMute() {
  const next = !meetingMicMuted;
  $('meetingMute').disabled = true;
  try {
    const st = await window.go.main.App.SetMeetingMicMuted(next);
    if (st.error) {
      setStatus($('meetingStatus'), st.error, 'err');
      return;
    }
    renderMeetingState(st);
  } catch (e) {
    setStatus($('meetingStatus'), 'mute failed: ' + e, 'err');
  } finally {
    $('meetingMute').disabled = false;
  }
}

async function refreshMeetingState() {
  try {
    const st = await window.go.main.App.MeetingPreviewState();
    renderMeetingState(st);
  } catch (e) {
    setStatus($('meetingStatus'), 'meeting state: ' + e, 'err');
  }
}

async function startMeetingWith(call) {
  if (meetingSavedTimer) {
    clearTimeout(meetingSavedTimer);
    meetingSavedTimer = null;
  }
  meetingSaving = false;
  meetingRecording = false;
  $('meetingStart').disabled = true;
  setStatus($('meetingStatus'), '');
  setMeetingBadge('saving', 'Starting');
  setMeetingProgress(true);
  $('meetingMute').classList.add('hidden');
  $('micMutedBadge').classList.add('hidden');
  clearMeetingMeters();
  liveTimelineStick = true;
  renderMeetingTimeline('meetingLiveTimeline', [], 'Listening...', true);
  $('meetingElapsed').textContent = '00:00';
  try {
    const st = await call();
    renderMeetingState(st);
    if (st.error) {
      setMeetingBadge('failed', 'Failed');
      setMeetingProgress(false);
    }
  } catch (e) {
    setMeetingBadge('failed', 'Failed');
    setMeetingProgress(false);
    setStatus($('meetingStatus'), 'start failed: ' + e, 'err');
    $('meetingStart').disabled = false;
  }
}

async function startMeeting() {
  return startMeetingWith(() =>
    window.go.main.App.StartMeeting($('meetingTitle').value || ''));
}

function applyMeetingPrompt(p) {
  const box = $('meetingPrompt');
  if (!box) return;
  if (!p || !p.app) {
    box.classList.add('hidden');
    return;
  }
  $('meetingPromptHeading').textContent = p.source === 'calendar' ? 'Meeting starting' : (p.label || 'Meeting') + ' call detected';
  $('meetingPromptTitle').value = p.title || '';
  box.classList.remove('hidden');
}

async function refreshMeetingPrompt() {
  try {
    applyMeetingPrompt(await window.go.main.App.MeetingPromptState());
  } catch (e) {
    // Keep the last known prompt if the first fetch fails.
  }
}

async function acceptMeetingPrompt() {
  const title = $('meetingPromptTitle').value.trim();
  applyMeetingPrompt(null);
  $('meetingTitle').value = title;
  const pending = startMeetingWith(() => window.go.main.App.AcceptMeetingPrompt(title));
  showPage('meetings');
  return pending;
}

async function dismissMeetingPrompt() {
  applyMeetingPrompt(null);
  try {
    await window.go.main.App.DismissMeetingPrompt();
  } catch (e) {
    // The backend state already suppresses this call on dismiss.
  }
}

function beginMeetingSavingUI() {
  if (meetingSaving) return;
  meetingSaving = true;
  meetingRecording = false;
  $('meetingStart').classList.add('hidden');
  $('meetingStop').disabled = true;
  $('meetingStop').classList.add('hidden');
  $('meetingMute').classList.add('hidden');
  $('micMutedBadge').classList.add('hidden');
  $('meetingTitle').disabled = true;
  if (meetingTimer) {
    clearInterval(meetingTimer);
    meetingTimer = null;
  }
  clearMeetingMeters();
  $('meetingCard').classList.remove('recording');
  $('meetingCard').classList.add('saving');
  $('meetingSummarySection').classList.add('hidden');
  syncMeetingSummaryButtons();
  setMeetingBadge('saving', 'Saving');
  setMeetingProgress(true);
}

async function applyMeetingStopResult(res) {
  res = res || {};
  meetingSaving = false;
  setMeetingProgress(false);
  $('meetingCard').classList.remove('saving');
  await refreshMeetingState();
  await refreshMeetingsList();
  if (res.error) {
    renderMeetingTimeline('meetingLiveTimeline', [], 'See saved meeting below.');
    setMeetingBadge('failed', 'Failed');
    setStatus($('meetingStatus'), res.error, 'err');
    if (res.sessionId) await selectMeeting(res.sessionId, true);
    return;
  }
  renderMeetingTimeline('meetingLiveTimeline', [], 'Saved below.');
  setMeetingBadge('saved', 'Saved');
  setStatus($('meetingStatus'), res.notice || 'saved', 'ok');
  $('meetingTitle').value = '';
  if (res.sessionId) await selectMeeting(res.sessionId, true);
  if (meetingSavedTimer) clearTimeout(meetingSavedTimer);
  meetingSavedTimer = setTimeout(() => {
    if (!meetingRecording && !meetingSaving) setMeetingBadge('idle', 'Ready');
  }, 4000);
}

async function stopMeeting() {
  if (meetingSaving) return;
  beginMeetingSavingUI();
  try {
    const res = await window.go.main.App.StopMeeting();
    await applyMeetingStopResult(res);
  } catch (e) {
    meetingSaving = false;
    setMeetingProgress(false);
    $('meetingCard').classList.remove('saving');
    setMeetingBadge('failed', 'Failed');
    setStatus($('meetingStatus'), 'stop failed: ' + e, 'err');
    await refreshMeetingState();
    await refreshMeetingsList();
  } finally {
    $('meetingStop').disabled = false;
  }
}

function highlightMeetingItem() {
  document.querySelectorAll('.meeting-item').forEach((item) => {
    item.classList.toggle('active', item.dataset.id === selectedMeetingID);
  });
}

async function refreshMeetingsList() {
  const container = $('meetingList');
  try {
    const res = await window.go.main.App.ListMeetings(50);
    if (res.error) {
      setStatus($('meetingStatus'), 'list meetings: ' + res.error, 'err');
      return;
    }
    const meetings = res.meetings || [];
    container.innerHTML = '';
    $('meetingListEmpty').classList.toggle('hidden', meetings.length > 0);
    meetings.forEach((m) => {
      const item = document.createElement('button');
      item.type = 'button';
      item.className = 'meeting-item' + (m.id === selectedMeetingID ? ' active' : '');
      item.dataset.id = m.id;
      const title = el('span', 'meeting-item-title', m.title || '(untitled meeting)');
      const metaText = [
        fmtMeetingDate(m.startedAt),
        fmtMeetingDuration(m.durationMs),
        meetingStatusLabel(m.status),
      ].filter(Boolean).join(', ');
      const meta = el('span', 'meeting-item-meta', metaText);
      item.append(title, meta);
      item.addEventListener('click', () => selectMeeting(m.id, true));
      container.append(item);
    });
  } catch (e) {
    setStatus($('meetingStatus'), 'list meetings failed: ' + e, 'err');
  }
}

async function selectMeeting(id, reveal) {
  if (!id) return;
  selectedMeetingID = id;
  resetDeleteArm();
  highlightMeetingItem();
  try {
    const res = await window.go.main.App.GetMeeting(id);
    if (res.error) {
      setStatus($('meetingStatus'), 'open meeting: ' + res.error, 'err');
      return;
    }
    renderMeetingDetail(res.detail);
  } catch (e) {
    setStatus($('meetingStatus'), 'open meeting failed: ' + e, 'err');
  }
}

let selectedMeetingNotes = '';
let meetingNotesEditing = false;

function escapeHTML(s) {
  return String(s || '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

function notesInline(s) {
  let t = escapeHTML(s);
  t = t.replace(/`([^`]+)`/g, '<code>$1</code>');
  t = t.replace(/\*\*(.+?)\*\*/g, '<strong>$1</strong>');
  t = t.replace(/\*([^*]+)\*/g, '<em>$1</em>');
  return t;
}

function notesMarkdownHTML(md) {
  const lines = String(md || '').replace(/\r/g, '').split('\n');
  let html = '';
  let listType = null;
  const closeList = () => {
    if (listType) {
      html += '</' + listType + '>';
      listType = null;
    }
  };
  lines.forEach((line) => {
    const raw = line.trim();
    if (!raw) {
      closeList();
      return;
    }
    let m = raw.match(/^(#{1,4})\s+(.*)$/);
    if (m) {
      closeList();
      html += '<h4>' + notesInline(m[2]) + '</h4>';
      return;
    }
    m = raw.match(/^\*\*([^*]+)\*\*:?$/);
    if (m) {
      closeList();
      html += '<h4>' + notesInline(m[1]) + '</h4>';
      return;
    }
    m = raw.match(/^[-*]\s+(.*)$/);
    if (m) {
      if (listType !== 'ul') {
        closeList();
        html += '<ul>';
        listType = 'ul';
      }
      html += '<li>' + notesInline(m[1]) + '</li>';
      return;
    }
    m = raw.match(/^\d+[.)]\s+(.*)$/);
    if (m) {
      if (listType !== 'ol') {
        closeList();
        html += '<ol>';
        listType = 'ol';
      }
      html += '<li>' + notesInline(m[1]) + '</li>';
      return;
    }
    closeList();
    html += '<p>' + notesInline(raw) + '</p>';
  });
  closeList();
  return html || '<p class="hint">No notes yet</p>';
}

function updateFinalNotesHighlight() {
  const on = selectedMeetingStatus === 'completed' && selectedMeetingNotes.trim() !== '';
  $('meetingNotesBlock').classList.toggle('final', on);
  $('meetingNotesFinalBadge').classList.toggle('hidden', !on);
  return on;
}

function renderMeetingNotes(notes) {
  selectedMeetingNotes = notes || '';
  $('meetingNotes').value = selectedMeetingNotes;
  $('meetingNotesRendered').innerHTML = notesMarkdownHTML(selectedMeetingNotes);
  updateFinalNotesHighlight();
  $('meetingNotesRegenerate').textContent = selectedMeetingNotes ? 'Rewrite' : 'Write with AI';
  resetNotesArm();
}

let notesArmed = false;
let notesArmTimer = null;
function resetNotesArm() {
  notesArmed = false;
  if (notesArmTimer) clearTimeout(notesArmTimer);
  notesArmTimer = null;
  if (selectedMeetingNotes) $('meetingNotesRegenerate').textContent = 'Rewrite';
}

function renderDetailSummaries() {
  const section = $('meetingDetailSummariesSection');
  const has = selectedMeetingSummaries.length > 0;
  section.classList.toggle('hidden', !has);
  if (!has) {
    $('meetingDetailSummaries').innerHTML = '';
    updateFinalNotesHighlight();
    return;
  }
  const finalNotesOn = updateFinalNotesHighlight();
  renderMeetingSummaryList(
    'meetingDetailSummaries',
    selectedMeetingSummaries,
    selectedMeetingStatus === 'completed' && !finalNotesOn
  );
}

function setMeetingNotesEditing(on) {
  meetingNotesEditing = !!on;
  $('meetingNotesEditor').classList.toggle('hidden', !meetingNotesEditing);
  $('meetingNotesRendered').classList.toggle('hidden', meetingNotesEditing);
  $('meetingNotesEdit').textContent = meetingNotesEditing ? 'Cancel' : 'Edit';
  if (meetingNotesEditing) {
    $('meetingNotes').focus();
  } else {
    $('meetingNotes').value = selectedMeetingNotes;
  }
}

function renderMeetingDetail(detail) {
  if (!detail) return;
  selectedMeetingID = detail.id;
  $('meetingDetailCard').classList.remove('hidden');
  $('meetingDetailEmpty').classList.add('hidden');
  $('meetingDetailTitle').textContent = detail.title || '(untitled meeting)';
  const metaParts = [
    fmtMeetingDate(detail.startedAt),
    fmtMeetingDuration(detail.durationMs),
    meetingStatusLabel(detail.status),
  ];
  $('meetingDetailMeta').textContent = metaParts.filter(Boolean).join(', ');
  $('meetingRetry').classList.toggle('hidden', detail.status !== 'failed');
  $('meetingRetry').disabled = false;
  $('meetingExportMarkdown').disabled = false;
  $('meetingExportText').disabled = false;
  setDetailProgress(false);
  resetDeleteArm();
  const segs = detail.segments || [];
  const msg = detail.status === 'failed'
    ? 'Not transcribed. Audio is kept, so use Retry transcription.'
    : 'No speech detected in this meeting.';
  renderMeetingTimeline('meetingDetailTranscript', segs, msg);
  selectedMeetingStatus = detail.status || '';
  selectedMeetingSummaries = Array.isArray(detail.summaries) ? detail.summaries.slice() : [];
  renderMeetingNotes(detail.notes || '');
  renderDetailSummaries();
  setMeetingNotesEditing(false);
  $('meetingNotesRegenerate').disabled = !segs.length;
  setStatus($('meetingNotesStatus'), '');
  setStatus($('meetingDetailStatus'), '');
  highlightMeetingItem();
}

async function saveMeetingNotes() {
  if (!selectedMeetingID) return;
  const btn = $('meetingSaveNotes');
  btn.disabled = true;
  setStatus($('meetingNotesStatus'), 'saving...');
  try {
    const value = $('meetingNotes').value.trim();
    const err = await window.go.main.App.SaveMeetingNotes(selectedMeetingID, value);
    if (err) {
      setStatus($('meetingNotesStatus'), err, 'err');
    } else {
      renderMeetingNotes(value);
      renderDetailSummaries();
      setMeetingNotesEditing(false);
      setStatus($('meetingNotesStatus'), 'saved', 'ok');
    }
  } catch (e) {
    setStatus($('meetingNotesStatus'), 'save failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

async function regenerateMeetingNotes() {
  if (!selectedMeetingID) return;
  const btn = $('meetingNotesRegenerate');
  if (selectedMeetingNotes && !notesArmed) {
    notesArmed = true;
    btn.textContent = 'Click again to rewrite';
    if (notesArmTimer) clearTimeout(notesArmTimer);
    notesArmTimer = setTimeout(resetNotesArm, 3000);
    return;
  }
  resetNotesArm();
  btn.disabled = true;
  setStatus($('meetingNotesStatus'), 'generating...');
  try {
    const res = await window.go.main.App.GenerateMeetingNotes(selectedMeetingID);
    if (res.error) {
      setStatus($('meetingNotesStatus'), res.error, 'err');
    } else {
      renderMeetingNotes(res.notes || '');
      renderDetailSummaries();
      setMeetingNotesEditing(false);
      setStatus($('meetingNotesStatus'), 'saved', 'ok');
    }
  } catch (e) {
    setStatus($('meetingNotesStatus'), 'generate failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

async function retryMeeting() {
  if (!selectedMeetingID || meetingRetrying) return;
  meetingRetrying = true;
  $('meetingRetry').disabled = true;
  setDetailProgress(true);
  setStatus($('meetingDetailStatus'), '');
  try {
    const res = await window.go.main.App.RetryMeetingTranscribe(selectedMeetingID);
    await refreshMeetingsList();
    if (res.detail) renderMeetingDetail(res.detail);
    if (res.error) {
      setStatus($('meetingDetailStatus'), res.error, 'err');
    } else {
      setStatus($('meetingDetailStatus'), res.notice || 'transcribed', 'ok');
    }
  } catch (e) {
    setStatus($('meetingDetailStatus'), 'retry failed: ' + e, 'err');
  } finally {
    meetingRetrying = false;
    setDetailProgress(false);
    if (!$('meetingRetry').classList.contains('hidden')) {
      $('meetingRetry').disabled = false;
    }
  }
}

let meetingExporting = false;

async function exportMeeting(format) {
  if (!selectedMeetingID || meetingExporting) return;
  meetingExporting = true;
  const mdBtn = $('meetingExportMarkdown');
  const txtBtn = $('meetingExportText');
  mdBtn.disabled = true;
  txtBtn.disabled = true;
  setStatus($('meetingDetailStatus'), 'exporting...');
  try {
    const res = await window.go.main.App.ExportMeeting(selectedMeetingID, format);
    if (res && res.error) {
      setStatus($('meetingDetailStatus'), res.error, 'err');
    } else if (res && res.cancelled) {
      setStatus($('meetingDetailStatus'), '');
    } else if (res && res.path) {
      setStatus($('meetingDetailStatus'), 'exported: ' + res.path, 'ok');
    }
  } catch (e) {
    setStatus($('meetingDetailStatus'), 'export failed: ' + e, 'err');
  } finally {
    meetingExporting = false;
    mdBtn.disabled = false;
    txtBtn.disabled = false;
  }
}

function resetDeleteArm() {
  deleteArmed = false;
  if (deleteTimer) {
    clearTimeout(deleteTimer);
    deleteTimer = null;
  }
  $('meetingDelete').textContent = 'Delete meeting';
}

async function deleteMeeting() {
  if (!selectedMeetingID) return;
  if (!deleteArmed) {
    deleteArmed = true;
    $('meetingDelete').textContent = 'Click again to delete';
    deleteTimer = setTimeout(resetDeleteArm, 3000);
    return;
  }
  const id = selectedMeetingID;
  resetDeleteArm();
  try {
    const err = await window.go.main.App.DeleteMeeting(id);
    if (err) {
      setStatus($('meetingStatus'), 'delete failed: ' + err, 'err');
      return;
    }
    selectedMeetingID = '';
    $('meetingDetailCard').classList.add('hidden');
    $('meetingDetailEmpty').classList.remove('hidden');
    await refreshMeetingsList();
    refreshHome();
    setStatus($('meetingStatus'), 'meeting deleted', 'ok');
  } catch (e) {
    setStatus($('meetingStatus'), 'delete failed: ' + e, 'err');
  }
}

if (window.runtime && window.runtime.EventsOn) {
  window.runtime.EventsOn('meeting-level', (p) => {
    if (meetingRecording && p && p.channel) {
      setMeter(p.channel, p.level || 0);
    }
  });
  window.runtime.EventsOn('meeting-live', (p) => {
    if (!meetingRecording || !p) return;
    if (p.error) {
      setStatus($('meetingStatus'), 'live: ' + p.error, 'err');
      return;
    }
    renderMeetingTimeline('meetingLiveTimeline', p.segments || [], 'Listening...', true);
  });
  window.runtime.EventsOn('meeting-progress', (p) => {
    if (!p) return;
    const stage = p.stage || '';
    if (stage === 'stopping' && !meetingRetrying) {
      beginMeetingSavingUI();
    }
    if (meetingSaving) {
      setMeetingProgress(true);
      if (stage === 'stopping') setMeetingBadge('saving', 'Saving');
      else if (stage === 'transcribing') setMeetingBadge('saving', 'Transcribing');
      else if (stage === 'cleanup') setMeetingBadge('saving', 'Finishing');
      else if (stage === 'ai_cleanup') setMeetingBadge('saving', 'Cleaning text');
      else if (stage === 'ai_notes') setMeetingBadge('saving', 'Writing notes');
    } else if (meetingRetrying) {
      setDetailProgress(true);
      let msg = 'Transcribing...';
      if (stage === 'cleanup') msg = 'Finishing...';
      else if (stage === 'ai_cleanup') msg = 'Cleaning text...';
      else if (stage === 'ai_notes') msg = 'Writing notes...';
      setStatus($('meetingDetailStatus'), msg);
    }
  });
  window.runtime.EventsOn('meeting-state', (st) => {
    if (!st || meetingSaving) return;
    renderMeetingState(st);
  });
  window.runtime.EventsOn('meeting-saved', async (res) => {
    await applyMeetingStopResult(res || {});
    refreshHome();
  });
  window.runtime.EventsOn('meeting-prompt', (p) => {
    applyMeetingPrompt(p && p.prompt);
  });
}

$('meetingLiveTimeline').addEventListener('scroll', () => {
  const box = $('meetingLiveTimeline');
  liveTimelineStick = box.scrollHeight - box.scrollTop - box.clientHeight < 28;
});

$('meetingStart').addEventListener('click', startMeeting);
$('meetingSummaryNew').addEventListener('click', () => summarizeMeeting(false));
$('meetingSummaryAll').addEventListener('click', () => summarizeMeeting(true));
$('meetingPromptStart').addEventListener('click', acceptMeetingPrompt);
$('meetingPromptDismiss').addEventListener('click', dismissMeetingPrompt);
$('meetingMute').addEventListener('click', toggleMeetingMute);
$('meetingStop').addEventListener('click', stopMeeting);
$('meetingsRefresh').addEventListener('click', refreshMeetingsList);
$('meetingRetry').addEventListener('click', retryMeeting);
$('meetingSaveNotes').addEventListener('click', saveMeetingNotes);
$('meetingNotesRegenerate').addEventListener('click', regenerateMeetingNotes);
$('meetingNotesEdit').addEventListener('click', () => setMeetingNotesEditing(!meetingNotesEditing));
$('meetingNotesCancel').addEventListener('click', () => {
  setMeetingNotesEditing(false);
  setStatus($('meetingNotesStatus'), '');
});
$('meetingDelete').addEventListener('click', deleteMeeting);
$('meetingExportMarkdown').addEventListener('click', () => exportMeeting('markdown'));
$('meetingExportText').addEventListener('click', () => exportMeeting('text'));

// ---------------- boot ----------------
if (window.Tour) {
  window.Tour.init({
    el: el,
    showPage: showPage,
    showSettingsPane: showSettingsPane,
    context: () => ({
      home: homeData || {},
      settings: view || {},
      hotkey: (homeData && homeData.hotkey) || (view && view.dictation && view.dictation.hotkey) || '',
    }),
  });
  $('tourReplay').addEventListener('click', () => window.Tour.start({ replay: true }));
$('docsLink').addEventListener('click', (e) => {
  e.preventDefault();
  openExternal(e.currentTarget.href);
});
}

async function boot() {
  await Promise.all([loadSettings(), refreshHome()]);
  if (homeData) renderHome(homeData);
  if (!window.Tour) return;
  const prompt = $('meetingPrompt');
  const promptOpen = prompt && !prompt.classList.contains('hidden');
  if (homeData && homeData.onboarding && homeData.onboarding.show && !promptOpen && !meetingRecording) {
    window.Tour.start({ step: homeData.onboarding.step || 0, auto: true });
  }
}

refreshState();
refreshMeetingState();
refreshMeetingsList();
refreshMeetingPrompt();
boot();
setInterval(refreshState, 2000);
setInterval(() => {
  if ($('page-home').classList.contains('active')) refreshHome();
}, 10000);
setInterval(() => {
  if ($('page-calendar').classList.contains('active')) loadCalendar();
}, 60000);
