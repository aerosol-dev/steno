const dot = document.getElementById('dot');
const stateEl = document.getElementById('state');
const timerEl = document.getElementById('timer');
const confirmedEl = document.getElementById('confirmed');
const partialEl = document.getElementById('partial');

function setState(phase) {
  dot.className = 'dot ' + ({ recording: 'rec', loading: 'load', finalizing: 'fin', done: 'ok', error: 'err' }[phase] || 'load');
  const labels = { recording: 'live', loading: 'loading model…', finalizing: 'finalizing…', done: 'done', error: 'error' };
  stateEl.textContent = labels[phase] || phase;
}

window.runtime.EventsOn('state', s => setState(s.phase));
window.runtime.EventsOn('live', snapshot => {
  const idx = snapshot.length; // simple split: engine emits confirmed+tail as one string
  confirmedEl.textContent = snapshot;
  partialEl.textContent = '';
});
window.runtime.EventsOn('elapsed', s => { timerEl.textContent = s + 's'; });
window.runtime.EventsOn('done', d => {
  setState(d.error ? 'error' : 'done');
  if (d.error) { partialEl.textContent = '⚠ ' + d.error; return; }
  confirmedEl.textContent = d.text || '(nothing heard)';
  partialEl.textContent = d.pasted === 'true' ? ' ✓ pasted' : '';
});
document.getElementById('finish').addEventListener('click', () => window.go.main.App.Finish());
