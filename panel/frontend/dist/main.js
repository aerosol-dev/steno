// steno-live overlay UI: one bar, four phases (loading → recording →
// finalizing → done), driven by backend events. The transcript tail is
// diffed client-side: everything before the newest change renders as
// confirmed (solid), the in-flight tail renders dim + italic.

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
let lastStateAt = 0;

// ── transcript diff ──────────────────────────────────────────
function renderLive(snapshot) {
  const s = snapshot || '';
  // longest common prefix, snapped back to a word boundary so words don't
  // split across the confirmed/partial styles mid-edit
  let i = 0;
  const n = Math.min(prevSnapshot.length, s.length);
  while (i < n && prevSnapshot[i] === s[i]) i++;
  while (i > 0 && s[i - 1] !== ' ') i--;
  confirmedEl.textContent = s.slice(0, i);
  partialEl.textContent = s.slice(i);
  prevSnapshot = s;
  textEl.classList.toggle('empty', s.length === 0);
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
    // rounded bars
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
  if (p === 'loading' || p === 'recording') {
    // re-trigger the settle animation on every session start
    barEl.classList.remove('enter');
    void barEl.offsetWidth;
    barEl.classList.add('enter');
    prevSnapshot = '';
    confirmedEl.textContent = '';
    partialEl.textContent = '';
    textEl.classList.add('empty');
    elapsed = 0;
    timerEl.textContent = '0:00';
  }
  if (p === 'done') {
    textEl.classList.remove('empty');
  }
}

const fmtTime = (s) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;

// ── backend events ───────────────────────────────────────────
window.runtime.EventsOn('state', (s) => setPhase((s && s.phase) || 'loading'));
window.runtime.EventsOn('live', (d) => {
  // real sessions send a snapshot string; preview sends {confirmed, partial}
  if (typeof d === 'string') renderLive(d);
  else {
    confirmedEl.textContent = d.confirmed || '';
    partialEl.textContent = d.partial || '';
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
  confirmedEl.textContent = d.error ? d.error : (d.text || '(nothing heard)');
  partialEl.textContent = '';
});
window.runtime.EventsOn('final', (d) => {
  setPhase('done');
  confirmedEl.textContent = d.text || '';
});

// ✕ = cancel the running session, or close when idle (binding decides)
document.getElementById('quit').addEventListener('click', () => {
  window.go.main.App.Quit();
});
