// steno-live overlay UI: one fixed expanded bar, phases (loading → recording
// → finalizing → done → idle), driven by backend events.
//
// Transcript: word-by-word diff rendering. Words that survive a re-decode
// keep their DOM spans (no re-animation); NEW words materialize (fade/slide
// "word-in"); the in-flight tail renders dim italic. The text area is
// scrollable and pinned to the bottom while words arrive. The window is
// always the same expanded size — no runtime resizing (Wayland compositors
// ignore client resizes on mapped GTK3 windows).

const dotEl = document.getElementById('dot');
const phaseEl = document.getElementById('phase');
const textEl = document.getElementById('text');
const confirmedEl = document.getElementById('confirmed');
const partialEl = document.getElementById('partial');
const timerEl = document.getElementById('timer');
const waveCanvas = document.getElementById('wave');
const wctx = waveCanvas.getContext('2d');
const barEl = document.getElementById('bar');

let phase = ''; // '' so the first state event applies the idle DOM classes
let prevSnapshot = '';
let elapsed = 0;

// ── word-by-word rendering ───────────────────────────────────
function renderWords(snapshot) {
  const words = snapshot.split(/\s+/).filter(Boolean);
  const old = [...confirmedEl.children, ...partialEl.children].map(el => el.textContent);
  let pfx = 0;
  while (pfx < old.length && pfx < words.length && old[pfx] === words[pfx]) pfx++;

  confirmedEl.innerHTML = '';
  partialEl.innerHTML = '';
  for (let i = 0; i < words.length; i++) {
    const sp = document.createElement('span');
    sp.className = 'w';
    sp.textContent = words[i];
    if (i >= pfx) {
      sp.classList.add(i >= old.length ? 'new' : 'tail');
    }
    (i < pfx ? confirmedEl : partialEl).appendChild(sp);
  }
  prevSnapshot = snapshot;
  textEl.classList.toggle('empty', words.length === 0);
  scrollToBottom();
}

// Pin to the newest words — but only when the reader is already at the
// bottom (don't yank them away if they scrolled up to read).
function scrollToBottom(force) {
  const nearBottom = textEl.scrollHeight - textEl.scrollTop - textEl.clientHeight < 40;
  if (force || nearBottom) textEl.scrollTop = textEl.scrollHeight;
}

// ── waveform ─────────────────────────────────────────────────
const NBARS = 8;
let bars = new Array(NBARS).fill(0.1);
let targets = new Array(NBARS).fill(0.1);

// Real voice levels arrive from the backend (RMS of the mic, ~25Hz).
let liveLevel = 0;
window.runtime.EventsOn('level', (v) => { liveLevel = typeof v === 'number' ? v : 0; });

function retarget() {
  if (phase === 'recording') {
    const t = Date.now() / 90;
    targets = targets.map((_, i) => {
      const wiggle = 0.75 + 0.25 * Math.sin(t + i * 1.7);
      return Math.max(0.08, Math.min(1, liveLevel * wiggle));
    });
  } else if (phase === 'finalizing') {
    targets = targets.map(() => 0.06);
  } else {
    targets = targets.map((_, i) => 0.12 + 0.06 * Math.sin(Date.now() / 500 + i));
  }
}
setInterval(retarget, 50);

function drawWave() {
  const w = waveCanvas.width, h = waveCanvas.height;
  wctx.clearRect(0, 0, w, h);
  const bw = 4, gap = 3;
  bars = bars.map((v, i) => v + (targets[i] - v) * (phase === 'recording' ? 0.35 : 0.08));
  bars.forEach((b, i) => {
    const bh = Math.max(3, b * (h - 4));
    const a = phase === 'recording' ? 0.35 + b * 0.65 : 0.28;
    wctx.fillStyle = `rgba(78, 222, 163, ${a})`;
    const x = i * (bw + gap), y = (h - bh) / 2;
    wctx.beginPath();
    if (wctx.roundRect) wctx.roundRect(x, y, bw, bh, 2);
    else wctx.rect(x, y, bw, bh);
    wctx.fill();
  });
  requestAnimationFrame(drawWave);
}
drawWave();

// ── phase handling ───────────────────────────────────────────
const LABELS = {
  loading: 'loading', recording: 'live', finalizing: 'finalizing',
  done: 'delivered', error: 'error', idle: 'steno',
};

function setPhase(p) {
  if (p === phase) return;
  phase = p;
  dotEl.className = p;
  phaseEl.textContent = LABELS[p] || p;
  phaseEl.classList.toggle('rec', p === 'recording' || p === 'finalizing');
  barEl.classList.toggle('recording', p === 'recording' || p === 'finalizing');

  if (p === 'idle') {
    confirmedEl.innerHTML = '';
    partialEl.innerHTML = '';
    textEl.classList.add('empty'); // no placeholder outside recording (CSS gates it)
    timerEl.textContent = '0:00';
    prevSnapshot = '';
    return;
  }
  if (p === 'loading' || p === 'recording') {
    barEl.classList.remove('enter');
    void barEl.offsetWidth;
    barEl.classList.add('enter');
    confirmedEl.innerHTML = '';
    partialEl.innerHTML = '';
    textEl.classList.add('empty');
    prevSnapshot = '';
    elapsed = 0;
    timerEl.textContent = '0:00';
    textEl.scrollTop = 0;
  }
}

const fmtTime = (s) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;

// ── backend events ───────────────────────────────────────────
window.runtime.EventsOn('state', (s) => setPhase((s && s.phase) || 'idle'));
window.runtime.EventsOn('live', (d) => {
  // real sessions send a snapshot string; preview sends {confirmed, partial}
  if (typeof d === 'string') renderWords(d);
  else {
    confirmedEl.innerHTML = '';
    partialEl.innerHTML = '';
    const words = [];
    for (const w of (d.confirmed || '').split(/\s+/).filter(Boolean)) {
      words.push(w);
      const sp = document.createElement('span');
      sp.className = 'w';
      sp.textContent = w;
      confirmedEl.appendChild(sp);
    }
    for (const w of (d.partial || '').split(/\s+/).filter(Boolean)) {
      words.push(w);
      const sp = document.createElement('span');
      sp.className = 'w new';
      sp.textContent = w;
      partialEl.appendChild(sp);
    }
    textEl.classList.toggle('empty', words.length === 0);
    scrollToBottom();
  }
});
// portal hotkey status: error chips the phase label so a dead key is visible
window.runtime.EventsOn('hotkey', (d) => {
  if (d && d.ok === false) {
    phaseEl.textContent = 'no hotkey';
    phaseEl.classList.add('rec');
    dotEl.className = 'error';
  }
});
window.runtime.EventsOn('elapsed', (s) => {
  elapsed = s;
  timerEl.textContent = fmtTime(s);
});
window.runtime.EventsOn('done', (d) => {
  setPhase('done');
  phaseEl.textContent = d.error ? 'error' : 'delivered';
  dotEl.className = d.error ? 'error' : 'done';
  confirmedEl.innerHTML = '';
  partialEl.innerHTML = '';
  const sp = document.createElement('span');
  sp.className = 'w';
  sp.textContent = d.text || d.error || '(nothing heard)';
  confirmedEl.appendChild(sp);
  textEl.classList.remove('empty');
  scrollToBottom(true);
});
window.runtime.EventsOn('final', (d) => {
  setPhase('done');
  confirmedEl.textContent = d.text || '';
  textEl.classList.remove('empty');
  scrollToBottom(true);
});

// ✕ = cancel the running session, or close when idle (binding decides)
document.getElementById('quit').addEventListener('click', () => {
  window.go.main.App.Quit();
});
