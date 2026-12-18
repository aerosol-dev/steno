// steno dashboard - modules as pages.
// Bindings (window.go.main.App.*):
//   State() / SetDictation(on) / OpenDictationBar()
//   LoadSettings()
//   SaveCleanup(input) / SaveDictation(input) / SaveAdvanced(input) / SaveDanger(input)
//   ApplyHotkey(hotkey) / FetchModels(url, apiKey) / TestCleanup(sample, url, model, apiKey)

const $ = (id) => document.getElementById(id);

let view = null; // last LoadSettings() result

// ---------------- navigation ----------------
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
  if (onSettings) {
    updateAnchorHighlight();
  }
  $('main').scrollTop = 0;
}

document.querySelectorAll('.nav-item[data-page]').forEach((b) => {
  b.addEventListener('click', () => {
    if (b.dataset.page === 'settings' && b.classList.contains('active')) {
      $('main').scrollTo({ top: 0, behavior: 'smooth' });
      return;
    }
    showPage(b.dataset.page);
  });
});

document.querySelectorAll('.soon-card').forEach((b) => {
  b.addEventListener('click', () => showPage(b.dataset.jump));
});

// Settings sub-anchors: click scrolls to the card, scroll highlights it.
document.querySelectorAll('.nav-child').forEach((b) => {
  b.addEventListener('click', () => {
    const card = $(b.dataset.anchor);
    if (!card) return;
    if (card.tagName === 'DETAILS') card.open = true;
    card.scrollIntoView({ behavior: 'smooth', block: 'start' });
    setActiveAnchor(b.dataset.anchor);
  });
});

function setActiveAnchor(id) {
  document.querySelectorAll('.nav-child').forEach((b) => {
    b.classList.toggle('active', b.dataset.anchor === id);
  });
}

const anchorIDs = ['sec-cleanup', 'sec-dictation', 'sec-advanced', 'sec-danger'];
function updateAnchorHighlight() {
  if (!$('page-settings').classList.contains('active')) return;
  let current = anchorIDs[0];
  const mainTop = $('main').getBoundingClientRect().top;
  for (const id of anchorIDs) {
    const el = $(id);
    if (!el) continue;
    const rect = el.getBoundingClientRect();
    if (rect.top - mainTop <= 90) current = id;
  }
  setActiveAnchor(current);
}
$('main').addEventListener('scroll', updateAnchorHighlight);

// ---------------- home: dictation ----------------
function renderDictation(st) {
  const running = !!st.resident;
  $('dictOn').checked = running;
  $('residentPill').className = 'pill ' + (running ? 'on' : 'off');
  $('residentText').textContent = running ? 'on' : 'off';

  if (st.hotkey) {
    const keys = st.hotkey.split('+').map((s) => s.trim()).filter(Boolean);
    const el = $('hotkeyKeys');
    el.innerHTML = '';
    keys.forEach((k, i) => {
      if (i) {
        const plus = document.createElement('span');
        plus.textContent = '+';
        el.appendChild(plus);
      }
      const kbd = document.createElement('kbd');
      kbd.textContent = k.toUpperCase();
      el.appendChild(kbd);
    });
  }

  if (st.error) {
    setStatus($('dictStatus'), st.error, 'err');
  } else {
    setStatus($('dictStatus'), running
      ? 'Resident bar running, hotkey toggles a session.'
      : 'Resident bar is off. The hotkey only works while steno is open.', running ? 'ok' : '');
  }
}

async function refreshState() {
  try {
    const st = await window.go.main.App.State();
    renderDictation(st);
  } catch (e) {
    setStatus($('dictStatus'), 'state: ' + e, 'err');
  }
}

$('dictOn').addEventListener('change', async (e) => {
  setStatus($('dictStatus'), e.target.checked ? 'warming dictation bar...' : 'stopping dictation bar...');
  try {
    const st = await window.go.main.App.SetDictation(e.target.checked);
    renderDictation(st);
  } catch (err) {
    setStatus($('dictStatus'), 'toggle failed: ' + err, 'err');
    refreshState();
  }
});

$('openBar').addEventListener('click', async () => {
  const btn = $('openBar');
  btn.disabled = true;
  setStatus($('dictStatus'), 'opening dictation bar...');
  try {
    const st = await window.go.main.App.OpenDictationBar();
    renderDictation(st);
  } catch (err) {
    setStatus($('dictStatus'), 'open failed: ' + err, 'err');
  } finally {
    btn.disabled = false;
  }
});

// ---------------- helpers ----------------
function setStatus(el, msg, kind) {
  el.textContent = msg || '';
  el.className = 'status' + (kind ? ' ' + kind : '');
}

function basename(p) {
  const parts = String(p || '').split('/');
  return parts[parts.length - 1] || p;
}

function renderKeyState(stored) {
  const b = $('keyState');
  if (stored) {
    b.textContent = 'stored in keyring';
    b.className = 'badge';
  } else {
    b.textContent = 'no key stored';
    b.className = 'badge none';
  }
}

// ---------------- settings: load ----------------
function fillModels(models, current) {
  const sel = $('modelPath');
  sel.innerHTML = '';
  const list = models && models.length ? models.slice() : [];
  if (current && !list.includes(current)) list.push(current);
  if (!list.length) {
    const opt = document.createElement('option');
    opt.value = current || '';
    opt.textContent = current ? basename(current) : '(no models found)';
    sel.appendChild(opt);
    return;
  }
  list.forEach((p) => {
    const opt = document.createElement('option');
    opt.value = p;
    opt.textContent = basename(p);
    opt.title = p;
    sel.appendChild(opt);
  });
  sel.value = current || list[0];
}

function fillDatalist(models) {
  const dl = $('modelOptions');
  dl.innerHTML = '';
  (models || []).forEach((id) => {
    const opt = document.createElement('option');
    opt.value = id;
    dl.appendChild(opt);
  });
}

function renderHotkeySection(v) {
  const env = v.env || {};
  $('hotkeyEnv').textContent = env.desktop && env.desktop !== 'unknown'
    ? env.desktop + ' (' + env.os + ')'
    : env.os;

  $('hotkeyInput').value = v.dictation.hotkey || '';
  if (env.canAutoHotkey) {
    $('hotkeyEditRow').classList.remove('hidden');
    $('hotkeyReadonly').classList.add('hidden');
    $('hotkeyNote').classList.add('hidden');
  } else {
    $('hotkeyEditRow').classList.add('hidden');
    $('hotkeyReadonly').classList.remove('hidden');
    $('hotkeyNote').classList.remove('hidden');
    $('hotkeyNote').textContent = env.hotkeyNote || '';
    const keys = (v.dictation.hotkey || '').split('+').map((s) => s.trim()).filter(Boolean);
    const el = $('hotkeyReadonly');
    el.innerHTML = '';
    keys.forEach((k, i) => {
      if (i) {
        const plus = document.createElement('span');
        plus.textContent = '+';
        el.appendChild(plus);
      }
      const kbd = document.createElement('kbd');
      kbd.textContent = k.toUpperCase();
      el.appendChild(kbd);
    });
  }
}

async function loadSettings() {
  try {
    const v = await window.go.main.App.LoadSettings();
    view = v;
    $('configPath').textContent = v.configPath || '';
    if (v.error) {
      setStatus($('cleanupStatus'), 'config: ' + v.error, 'err');
    }

    // cleanup
    $('enabled').checked = !!v.cleanup.enabled;
    $('url').value = v.cleanup.url || '';
    $('model').value = v.cleanup.model || '';
    renderKeyState(!!v.cleanup.keyStored);

    // dictation
    renderHotkeySection(v);
    $('language').value = v.dictation.language || 'en';
    fillModels(v.dictation.models, v.dictation.modelPath);

    // advanced
    $('engineCommand').value = v.advanced.engineCommand || '';
    $('whisperModelPath').value = v.advanced.whisperModelPath || '';
    $('debug').checked = !!v.advanced.debug;
    $('asrMode').value = v.advanced.asrMode === 'cloud' ? 'cloud' : 'local';
    $('asrDictation').textContent = v.advanced.asrDictation || '';
    $('asrMeetings').textContent = v.advanced.asrMeetings || '';

    // danger
    $('graceMs').value = v.danger.graceMs;
    $('vadSensitivity').value = v.danger.vadSensitivity;
  } catch (e) {
    setStatus($('cleanupStatus'), 'load failed: ' + e, 'err');
  }
}

// ---------------- settings: save handlers ----------------
async function saveCleanup(clearKey) {
  const btn = $('saveCleanup');
  btn.disabled = true;
  setStatus($('cleanupStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SaveCleanup({
      enabled: $('enabled').checked,
      url: $('url').value.trim(),
      model: $('model').value.trim(),
      apiKey: $('apikey').value,
      clearKey: !!clearKey,
    });
    if (err) {
      setStatus($('cleanupStatus'), err, 'err');
    } else {
      $('apikey').value = '';
      await loadSettings();
      setStatus($('cleanupStatus'), 'saved', 'ok');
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
    const res = await window.go.main.App.FetchModels($('url').value.trim(), $('apikey').value);
    if (res.error) {
      $('modelsState').textContent = res.error;
      return;
    }
    fillDatalist(res.models);
    $('modelsState').textContent = res.models.length + ' models';
    if (!$('model').value && res.models.length) {
      $('model').value = res.models[0];
    }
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
      $('sample').value, $('url').value.trim(), $('model').value.trim(), $('apikey').value
    );
    if (out.startsWith('error: ')) {
      res.textContent = out.slice(7);
      res.className = 'result err';
      setStatus($('testStatus'), 'failed', 'err');
    } else {
      res.textContent = out;
      setStatus($('testStatus'), 'ok', 'ok');
    }
  } catch (e) {
    res.textContent = String(e);
    res.className = 'result err';
    setStatus($('testStatus'), 'failed', 'err');
  } finally {
    btn.disabled = false;
  }
}

async function saveDictation() {
  const btn = $('saveDictation');
  btn.disabled = true;
  setStatus($('dictationStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SaveDictation({
      language: $('language').value.trim(),
      modelPath: $('modelPath').value,
    });
    if (err) {
      setStatus($('dictationStatus'), err, 'err');
    } else {
      setStatus($('dictationStatus'), 'saved (bar restarts on model or language change)', 'ok');
    }
  } catch (e) {
    setStatus($('dictationStatus'), 'save failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

async function applyHotkey() {
  const btn = $('applyHotkey');
  btn.disabled = true;
  setStatus($('hotkeyStatus'), 'applying...');
  try {
    const err = await window.go.main.App.ApplyHotkey($('hotkeyInput').value);
    if (err) {
      setStatus($('hotkeyStatus'), err, 'err');
    } else {
      setStatus($('hotkeyStatus'), 'applied', 'ok');
    }
  } catch (e) {
    setStatus($('hotkeyStatus'), 'apply failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

async function saveAdvanced() {
  const btn = $('saveAdvanced');
  btn.disabled = true;
  setStatus($('advancedStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SaveAdvanced({
      engineCommand: $('engineCommand').value.trim(),
      whisperModelPath: $('whisperModelPath').value.trim(),
      debug: $('debug').checked,
    });
    setStatus($('advancedStatus'), err ? err : 'saved', err ? 'err' : 'ok');
  } catch (e) {
    setStatus($('advancedStatus'), 'save failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

async function saveDanger() {
  const btn = $('saveDanger');
  btn.disabled = true;
  setStatus($('dangerStatus'), 'saving...');
  try {
    const err = await window.go.main.App.SaveDanger({
      graceMs: parseInt($('graceMs').value, 10) || 0,
      vadSensitivity: parseFloat($('vadSensitivity').value),
    });
    setStatus($('dangerStatus'), err ? err : 'saved', err ? 'err' : 'ok');
  } catch (e) {
    setStatus($('dangerStatus'), 'save failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

$('saveCleanup').addEventListener('click', () => saveCleanup(false));
$('clearKey').addEventListener('click', () => saveCleanup(true));
$('fetchModels').addEventListener('click', fetchModels);
$('test').addEventListener('click', testCleanup);
$('saveDictation').addEventListener('click', saveDictation);
$('applyHotkey').addEventListener('click', applyHotkey);
$('saveAdvanced').addEventListener('click', saveAdvanced);
$('saveDanger').addEventListener('click', saveDanger);
$('resetGrace').addEventListener('click', () => {
  if (view) $('graceMs').value = view.danger.defaultGraceMs;
});
$('resetVad').addEventListener('click', () => {
  if (view) $('vadSensitivity').value = view.danger.defaultVadSensitivity;
});

// ---------------- boot ----------------
loadSettings();
refreshState();
setInterval(refreshState, 2000);
