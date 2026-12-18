// steno-live overlay UI: one bar, four phases (loading → recording →
// finalizing → done), driven by backend events.
//
// Transcript rendering: the live snapshot is diffed word-by-word against
// what is already on screen. Words that survive a re-decode keep their
// DOM spans (no re-animation); NEW words materialize with a fade/slide
// ("word-in"); the in-flight tail renders dim + italic. As the transcript
// wraps to more lines, the bar grows downward (App.ResizeBar binding).

const dotEl = document.getElementById('dot');
const phaseEl = document.getElementById('phase');
const textEl = document.getElementById('text');
const confirmedEl = document.getElementById('confirmed');
const partialEl = document.getElementById('partial');
const timerEl = document.getElementById('timer');
const waveCanvas = document.getElementById('wave');
const wctx = waveCanvas.getContext('2d');
const barEl = document.getElementById('bar');

let phase = 'loading';
let prevSnapshot = '';
let elapsed = 0;

const HEADER_H = 52;   // #toprow fixed height
const LINE_H = 18;     // approx transcript line height (12.5px * 1.4)
const PAD_BOTTOM = 12;
const MAX_LINES = 6;

// ── word-by-word rendering ───────────────────────────────────
// confirmedEl / partialEl hold word <span>s. We diff word arrays:
//   - shared prefix: spans kept as-is (never re-animate)
//   - new words: appended with class "new" (entrance animation)
//   - revised tail: rebuilt without animation (they're still in flux)
function renderWords(snapshot) {
  const words = snapshot.split(/\s+/).filter(Boolean);
  const old = [...confirmedEl.children, ...partialEl.children].map(el => el.textContent);
  // word-level common prefix
  let pfx = 0;
  while (pfx < old.length && pfx < words.length && old[pfx] === words[pfx]) pfx++;

  // keep the shared prefix in confirmed; the rest becomes partial (tail)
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
  if (words.length > 0) textEl.classList.remove('empty');
  updateSize();
}

function updateSize() {
  try {
    // measure the transcript BLOCK (spans are inline — their scrollHeight is 0)
    textEl.classList.add('open');
    textEl.style.maxHeight = 'none';
    const lines = Math.min(MAX_LINES, Math.max(1, Math.ceil(textEl.scrollHeight / LINE_H)));
    textEl.style.maxHeight = (lines * LINE_H) + 'px';
    const h = HEADER_H + lines * LINE_H + PAD_BOTTOM + 2;
    window.go.main.App.ResizeBar(h);
  } catch (e) {
    window.go.main.App.Probe('updateSize fail: ' + e);
  }
}

// ── waveform ─────────────────────────────────────────────────
const NBARS = 8;
let bars = new Array(NBARS).fill(0.1);
let targets = new Array(NBARS).fill(0.1);

// Real voice levels arrive from the backend (RMS of the mic, ~25Hz).
// Per-bar texture is a tiny deterministic wiggle on top of the true level —
// the MOTION is the signal, not random noise.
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
  phaseEl.classList.toggle('rec', p === 'recording');
  barEl.classList.toggle('recording', p === 'recording');
  if (p === 'idle') {
    confirmedEl.innerHTML = '';
    partialEl.innerHTML = '';
    if (!expandPref) textEl.classList.add('empty');
    textEl.classList.remove('open');
    timerEl.textContent = '0:00';
    applyHeight();
    return;
  }
  if (p === 'loading' || p === 'recording') {
    // re-trigger the settle animation on every session start
    barEl.classList.remove('enter');
    void barEl.offsetWidth;
    barEl.classList.add('enter');
    prevSnapshot = '';
    confirmedEl.innerHTML = '';
    partialEl.innerHTML = '';
    elapsed = 0;
    timerEl.textContent = '0:00';
    applyHeight(); // sessions ALWAYS open the transcript area
  }
  if (p === 'done') {
    textEl.classList.remove('empty');
    textEl.classList.add('open');
  }
}

const fmtTime = (s) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;

// ── backend events ───────────────────────────────────────────
window.runtime.EventsOn('state', (s) => setPhase((s && s.phase) || 'loading'));
window.runtime.EventsOn('live', (d) => {
  // real sessions send a snapshot string; preview sends {confirmed, partial}
  if (typeof d === 'string') renderWords(d);
  else {
    confirmedEl.innerHTML = '';
    partialEl.innerHTML = '';
    for (const w of (d.confirmed || '').split(/\s+/).filter(Boolean)) {
      const sp = document.createElement('span');
      sp.className = 'w';
      sp.textContent = w;
      confirmedEl.appendChild(sp);
    }
    for (const w of (d.partial || '').split(/\s+/).filter(Boolean)) {
      const sp = document.createElement('span');
      sp.className = 'w new';
      sp.textContent = w;
      partialEl.appendChild(sp);
    }
    updateSize();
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
  if (d.text) {
    const sp = document.createElement('span');
    sp.className = 'w';
    sp.textContent = d.text;
    confirmedEl.appendChild(sp);
  } else {
    confirmedEl.textContent = d.error || '(nothing heard)';
  }
  updateSize();
});
window.runtime.EventsOn('final', (d) => {
  setPhase('done');
  confirmedEl.textContent = d.text || '';
  updateSize();
});

// ── expand toggle ──────────────────────────────────────────
// Compact pill (54px, status only) ⇄ expanded (210px, transcript area).
// Recording ALWAYS expands (you want to see your words); idle collapses
// back to whatever the expand button last chose.
let expandPref = false;

function applyHeight() {
  const busy = (phase === 'loading' || phase === 'recording' || phase === 'finalizing' || phase === 'done');
  const open = busy || expandPref;
  textEl.classList.toggle('open', open);
  if (open) textEl.classList.remove('empty');
  else if (!confirmedEl.textContent) textEl.classList.add('empty');
  window.go.main.App.ResizeBar(open ? 210 : 54);
  document.getElementById('expand').textContent = expandPref ? '\u25B4' : '\u25BE';
}

document.getElementById('expand').addEventListener('click', () => {
  expandPref = !expandPref;
  applyHeight();
});

// ✕ = cancel the running session, or close when idle (binding decides)
document.getElementById('quit').addEventListener('click', () => {
  window.go.main.App.Quit();
});
