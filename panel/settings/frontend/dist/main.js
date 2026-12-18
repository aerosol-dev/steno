// steno settings — dashboard UI. Talks to the Go bindings:
//   window.go.main.App.Load()        → SettingsView
//   window.go.main.App.Save(input)   → "" | error string
//   window.go.main.App.TestCleanup() → cleaned text | "error: …"

const $ = (id) => document.getElementById(id);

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

async function load() {
  try {
    const v = await window.go.main.App.Load();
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

async function save(clearKey) {
  const btn = $('save');
  btn.disabled = true;
  setStatus($('status'), 'saving…');
  try {
    const err = await window.go.main.App.Save({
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
      await load();
    }
  } catch (e) {
    setStatus($('status'), 'save failed: ' + e, 'err');
  } finally {
    btn.disabled = false;
  }
}

async function test() {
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

$('save').addEventListener('click', () => save(false));
$('clearKey').addEventListener('click', () => save(true));
$('test').addEventListener('click', test);
$('enabled').addEventListener('change', () => {
  setStatus($('status'), '');
});

load();
