// steno dashboard - modules as pages.
// Bindings (window.go.main.App.*):
//   State() / SetDictation(on) / OpenDictationBar()
//   LoadSettings() / SaveSettings(input) / TestCleanup(sample)

const $ = (id) => document.getElementById(id);

// ---------------- navigation ----------------
function showPage(name) {
  document.querySelectorAll('.page').forEach((p) => {
    p.classList.toggle('active', p.id === 'page-' + name);
  });
  document.querySelectorAll('.nav-item').forEach((b) => {
    b.classList.toggle('active', b.dataset.page === name);
  });
}

document.querySelectorAll('.nav-item').forEach((b) => {
  b.addEventListener('click', () => showPage(b.dataset.page));
});
document.querySelectorAll('.soon-card').forEach((b) => {
  b.addEventListener('click', () => showPage(b.dataset.jump));
});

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
      ? 'Resident bar running - hotkey toggles a session.'
      : 'Resident bar is off - turn it on or press “Open dictation bar”.', running ? 'ok' : '');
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
  setStatus($('dictStatus'), e.target.checked ? 'starting dictation bar…' : 'stopping dictation bar…');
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
  setStatus($('dictStatus'), 'opening dictation bar…');
  try {
    const st = await window.go.main.App.OpenDictationBar();
    renderDictation(st);
  } catch (err) {
    setStatus($('dictStatus'), 'open failed: ' + err, 'err');
  } finally {
    btn.disabled = false;
  }
});

// ---------------- settings module ----------------
function setStatus(el, msg, kind) {
  el.textContent = msg || '';
  el.className = 'status' + (kind ? ' ' + kind : '');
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

async function loadSettings() {
  try {
    const v = await window.go.main.App.LoadSettings();
    $('configPath').textContent = v.configPath || '';
    $('enabled').checked = !!v.cleanupEnabled;
    $('url').value = v.url || '';
    $('model').value = v.model || '';
    renderKeyState(!!v.keyStored);
    if (v.error) {
      setStatus($('status'), 'config: ' + v.error, 'err');
    }
  } catch (e) {
    setStatus($('status'), 'load failed: ' + e, 'err');
  }
}

async function saveSettings(clearKey) {
  const btn = $('save');
  btn.disabled = true;
  setStatus($('status'), 'saving…');
  try {
    const err = await window.go.main.App.SaveSettings({
      cleanupEnabled: $('enabled').checked,
      url: $('url').value.trim(),
      model: $('model').value.trim(),
      apiKey: $('apikey').value,
      clearKey: !!clearKey,
    });
    if (err) {
      setStatus($('status'), err, 'err');
    } else {
      $('apikey').value = '';
      setStatus($('status'), 'saved', 'ok');
      await loadSettings();
    }
  } catch (e) {
    setStatus($('status'), 'save failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

async function testCleanup() {
  const btn = $('test');
  const res = $('result');
  btn.disabled = true;
  setStatus($('testStatus'), 'running…');
  res.textContent = '';
  res.className = 'result';
  try {
    const out = await window.go.main.App.TestCleanup($('sample').value);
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

$('save').addEventListener('click', () => saveSettings(false));
$('clearKey').addEventListener('click', () => saveSettings(true));
$('test').addEventListener('click', testCleanup);

// ---------------- boot ----------------
loadSettings();
refreshState();
setInterval(refreshState, 2000);
