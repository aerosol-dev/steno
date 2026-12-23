const $ = (id) => document.getElementById(id);
const phaseLabels = {
  recording: 'Recording',
  stopping: 'Saving',
  transcribing: 'Transcribing',
  cleanup: 'Finishing',
  ai_cleanup: 'Cleaning text',
  ai_notes: 'Writing notes',
  error: 'Dashboard unavailable',
};

let current = { active: false, recording: false, phase: 'idle', micMuted: false, startedAtMillis: 0, elapsedMs: 0 };
let polling = false;
let closing = false;
let errorCount = 0;

const themeMedia = window.matchMedia ? window.matchMedia('(prefers-color-scheme: light)') : null;
let themeSetting = 'system';

function api() {
  return window.go.main.App;
}

function applyTheme() {
  const light = themeSetting === 'light' || (themeSetting === 'system' && themeMedia && themeMedia.matches);
  document.documentElement.dataset.theme = light ? 'light' : 'dark';
  try {
    const app = api();
    if (app && app.SetWindowBackground) Promise.resolve(app.SetWindowBackground(light)).catch(() => {});
  } catch (e) {
    // The window background is cosmetic.
  }
}

async function loadTheme() {
  try {
    themeSetting = (await api().Theme()) || 'system';
  } catch (e) {
    themeSetting = 'system';
  }
  applyTheme();
}

if (themeMedia) {
  const onScheme = () => {
    if (themeSetting === 'system') applyTheme();
  };
  if (themeMedia.addEventListener) themeMedia.addEventListener('change', onScheme);
  else if (themeMedia.addListener) themeMedia.addListener(onScheme);
}

function fmtElapsed(ms) {
  const total = Math.max(0, Math.floor(ms / 1000));
  const m = String(Math.floor(total / 60)).padStart(2, '0');
  const s = String(total % 60).padStart(2, '0');
  return m + ':' + s;
}

function updateTimer(st) {
  let ms = st.elapsedMs || 0;
  if (st.recording && st.startedAtMillis) {
    ms = Math.max(0, Date.now() - st.startedAtMillis);
  }
  $('timer').textContent = fmtElapsed(ms);
}

function setMeter(id, level) {
  const pct = Math.max(0, Math.min(100, Math.round((level || 0) * 100)));
  $(id).style.width = pct + '%';
}

function render(st) {
  current = st;
  const phase = st.phase || (st.recording ? 'recording' : 'stopping');
  const rec = !!st.recording;
  $('bar').classList.toggle('recording', rec);
  $('bar').classList.toggle('saving', !rec && phase !== 'idle' && phase !== 'error');
  $('dot').className = 'dot ' + (phase === 'error' ? 'error' : (rec ? 'recording' : 'saving'));
  $('phase').textContent = phaseLabels[phase] || 'Recording';
  const title = st.title || '';
  $('title').textContent = title;
  $('title').classList.toggle('hidden', !title);
  $('muteBtn').classList.toggle('hidden', !rec);
  $('stopBtn').classList.toggle('hidden', !rec);
  $('muteBtn').disabled = !rec;
  $('stopBtn').disabled = !rec;
  $('muteBtn').classList.toggle('active', !!st.micMuted);
  $('muteBtn').textContent = st.micMuted ? 'Unmute mic' : 'Mute mic';
  $('micMutedBadge').classList.toggle('hidden', !st.micMuted);
  $('progress').classList.toggle('hidden', rec);
  setMeter('micMeter', st.micLevel || 0);
  setMeter('sysMeter', st.systemLevel || 0);
  updateTimer(st);
}

async function closeSelf() {
  if (closing) return;
  closing = true;
  try {
    await api().CloseBar();
  } catch (e) {
    // closing anyway
  }
}

async function poll() {
  if (polling || closing) return;
  polling = true;
  try {
    const st = await api().State();
    if (!st || st.phase === 'error') {
      errorCount += 1;
      if (errorCount >= 6) await closeSelf();
      return;
    }
    errorCount = 0;
    if (!st.active) {
      await closeSelf();
      return;
    }
    render(st);
  } catch (e) {
    errorCount += 1;
    if (errorCount >= 6) await closeSelf();
  } finally {
    polling = false;
  }
}

async function toggleMute() {
  if (!current.recording) return;
  $('muteBtn').disabled = true;
  try {
    await api().SetMicMuted(!current.micMuted);
    await poll();
  } catch (e) {
    $('muteBtn').disabled = false;
  }
}

async function stopMeeting() {
  if (!current.recording) return;
  $('stopBtn').disabled = true;
  $('muteBtn').disabled = true;
  try {
    await api().StopMeeting();
    await poll();
  } catch (e) {
    $('stopBtn').disabled = false;
    $('muteBtn').disabled = false;
  }
}

async function openDashboard() {
  try {
    await api().OpenDashboard();
  } catch (e) {
    // dashboard focuses itself when reachable
  }
}

$('closeBtn').addEventListener('click', closeSelf);
$('muteBtn').addEventListener('click', toggleMute);
$('stopBtn').addEventListener('click', stopMeeting);
$('openBtn').addEventListener('click', openDashboard);

setInterval(() => {
  if (current.active) updateTimer(current);
}, 200);
setInterval(poll, 150);
loadTheme();
poll();
