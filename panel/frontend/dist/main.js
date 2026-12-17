const dot = document.getElementById('dot');
const stateEl = document.getElementById('state');
const timerEl = document.getElementById('timer');
const confirmedEl = document.getElementById('confirmed');
const partialEl = document.getElementById('partial');
const waveCanvas = document.getElementById('wave');
const wctx = waveCanvas.getContext('2d');

let bars = new Array(12).fill(0.08);
let target = new Array(12).fill(0.08);

function setState(phase) {
  dot.className = 'dot ' + ({
    recording: 'rec', loading: 'load', finalizing: 'fin',
    done: 'done', error: 'err',
  }[phase] || 'load');
  const labels = {
    recording: 'live', loading: 'loading…', finalizing: 'finalizing…',
    done: 'delivered ✓', error: 'error',
  };
  stateEl.textContent = labels[phase] || phase;
}

function drawWave() {
  wctx.clearRect(0, 0, waveCanvas.width, waveCanvas.height);
  const bw = 4, gap = 2;
  bars.forEach((h, i) => {
    const bh = Math.max(2, h * waveCanvas.height);
    wctx.fillStyle = `rgba(78, 222, 163, ${0.35 + h * 0.6})`;
    wctx.fillRect(i * (bw + gap), (waveCanvas.height - bh) / 2, bw, bh);
  });
}
setInterval(() => {
  bars = bars.map((v, i) => v + (target[i] - v) * 0.3);
  drawWave();
}, 50);

window.runtime.EventsOn('state', s => setState(s.phase));
window.runtime.EventsOn('wave', arr => { target = arr; });
window.runtime.EventsOn('live', d => {
  confirmedEl.textContent = d.confirmed || '';
  partialEl.textContent = d.partial || '';
});
window.runtime.EventsOn('done', d => {
  confirmedEl.textContent = d.text || '(nothing heard)';
  partialEl.textContent = d.pasted === 'true' ? '  ✓ pasted' : '';
});

document.getElementById('finish').addEventListener('click', () => window.go.main.App.Finish());
