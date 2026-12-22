// steno dashboard walkthrough. The step engine is independent of main.js
// state: main.js passes the navigation and context helpers in init().
(function () {
  'use strict';

  let deps = null;
  let steps = [];
  let index = 0;
  let active = false;
  let replay = false;
  let opener = null;
  let highlighted = null;

  function reducedMotion() {
    return !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
  }

  function context() {
    return (deps && deps.context && deps.context()) || {};
  }

  function stepList() {
    const ctx = context();
    return STEPS.filter((s) => !s.when || s.when(ctx));
  }

  function clearHighlight() {
    if (!highlighted) return;
    highlighted.classList.remove('tour-target');
    highlighted = null;
  }

  function highlight(selector) {
    clearHighlight();
    if (!selector) return;
    const target = document.querySelector(selector);
    if (!target) return;
    target.classList.add('tour-target');
    highlighted = target;
    // The ring is immediate. Scrolling waits one frame so the page or pane
    // switch has been laid out before the target is measured.
    requestAnimationFrame(() => {
      if (highlighted !== target) return;
      try {
        target.scrollIntoView({ block: 'center', inline: 'nearest', behavior: reducedMotion() ? 'auto' : 'smooth' });
      } catch (e) {
        target.scrollIntoView();
      }
    });
  }

  function save(action, step) {
    try {
      const api = window.go && window.go.main && window.go.main.App;
      if (!api || !api.SaveOnboarding) return;
      Promise.resolve(api.SaveOnboarding(action, step)).catch(() => {});
    } catch (e) {
      // State persistence is best effort. The tour still works in-session.
    }
  }

  function renderStep(step, ctx) {
    const title = document.getElementById('tourTitle');
    const body = document.getElementById('tourBody');
    title.textContent = step.title;
    body.innerHTML = '';
    if (step.render) {
      step.render(body, ctx);
    } else {
      const text = typeof step.body === 'function' ? step.body(ctx) : (step.body || '');
      body.appendChild(document.createTextNode(text));
    }
    document.getElementById('tourProgress').textContent = (index + 1) + ' / ' + steps.length;
    document.getElementById('tourBack').disabled = index === 0;
    document.getElementById('tourNext').textContent = index === steps.length - 1 ? 'Done' : 'Next';
    const announce = document.getElementById('tourAnnounce');
    if (announce) announce.textContent = 'Step ' + (index + 1) + ' of ' + steps.length + ': ' + step.title;
  }

  function enterStep(next) {
    if (next < 0 || next >= steps.length) return;
    index = next;
    const step = steps[index];
    clearHighlight();
    if (step.pane) {
      deps.showPage('settings');
      deps.showSettingsPane(step.pane);
    } else if (step.page) {
      deps.showPage(step.page);
    }
    renderStep(step, context());
    highlight(step.target);
    save('progress', index);
    document.getElementById('tourCard').focus();
  }

  function close(returnHome) {
    if (!active) return;
    active = false;
    clearHighlight();
    document.getElementById('tourOverlay').classList.add('hidden');
    if (returnHome) deps.showPage('home');
    if (opener && document.contains(opener) && opener.focus) {
      opener.focus();
    } else if (returnHome) {
      const first = document.querySelector('.nav-item[data-page="home"]');
      if (first) first.focus();
    }
    opener = null;
  }

  function pause() {
    if (!active) return;
    save('progress', index);
    close(false);
  }

  function skip() {
    if (!active) return;
    save('skip', 0);
    close(false);
  }

  function finish() {
    if (!active) return;
    save('finish', 0);
    close(true);
  }

  function next() {
    if (!active) return;
    if (index >= steps.length - 1) {
      finish();
      return;
    }
    enterStep(index + 1);
  }

  function back() {
    if (!active) return;
    enterStep(index - 1);
  }

  function meetingPromptOpen() {
    const prompt = document.getElementById('meetingPrompt');
    return !!(prompt && !prompt.classList.contains('hidden'));
  }

  function start(options) {
    if (!deps || active) return;
    const opts = options || {};
    if (opts.auto && meetingPromptOpen()) return;
    opener = document.activeElement;
    replay = !!opts.replay;
    steps = stepList();
    if (!steps.length) return;
    active = true;
    index = Math.max(0, Math.min(steps.length - 1, opts.step || 0));
    document.getElementById('tourOverlay').classList.remove('hidden');
    enterStep(index);
  }

  function trapFocus(event) {
    if (!active) return;
    if (event.key === 'Escape') {
      event.preventDefault();
      pause();
      return;
    }
    if (event.key !== 'Tab') return;
    const card = document.getElementById('tourCard');
    const focusable = Array.from(card.querySelectorAll(
      'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
    )).filter((node) => node.offsetParent !== null);
    if (!focusable.length) return;
    const first = focusable[0];
    const last = focusable[focusable.length - 1];
    if (document.activeElement === card) {
      event.preventDefault();
      (event.shiftKey ? last : first).focus();
      return;
    }
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  }

  function keycaps(ctx) {
    const row = deps.el('div', 'keys tour-keys');
    const keys = String(ctx.hotkey || 'SUPER + SHIFT + D').split('+').map((s) => s.trim()).filter(Boolean);
    keys.forEach((key, i) => {
      if (i) row.appendChild(deps.el('span', '', '+'));
      row.appendChild(deps.el('kbd', '', key.toUpperCase()));
    });
    return row;
  }

  function barPreview() {
    const mock = deps.el('div', 'tour-bar-mock');
    mock.setAttribute('aria-hidden', 'true');
    const top = deps.el('div', 'tour-bar-top');
    top.appendChild(deps.el('span', 'tour-bar-dot'));
    top.appendChild(deps.el('span', 'tour-bar-phase', 'Listening'));
    const wave = deps.el('span', 'tour-bar-wave');
    for (let i = 0; i < 8; i++) wave.appendChild(deps.el('i'));
    top.appendChild(wave);
    top.appendChild(deps.el('span', 'tour-bar-time', '0:03'));
    mock.appendChild(top);
    mock.appendChild(deps.el('div', 'tour-bar-text', 'This is what the dictation bar looks like.'));
    return mock;
  }

  const STEPS = [
    {
      id: 'welcome',
      title: 'Welcome to steno',
      body: 'Dictate anywhere and record meetings, all on this device. This tour takes about a minute.',
    },
    {
      id: 'dictation',
      page: 'home',
      target: '.readiness-panel',
      title: 'Dictate with a hotkey',
      body: (ctx) => {
        let text = 'Press ' + (ctx.hotkey || 'the hotkey') + ' to start, and again to stop and paste. The bar shows what it hears.';
        const home = ctx.home || {};
        if (home.modelReady === false) text += ' Download a dictation model from the setup checklist first.';
        if (home.microphoneReady === false) text += ' Choose a working microphone from the setup checklist.';
        return text;
      },
    },
    {
      id: 'cleanup',
      pane: 'cleanup',
      target: '#sec-cleanup .panel',
      title: 'Optional AI cleanup',
      body: 'Clean up filler words and punctuation with your own AI provider. Text only, never audio. Keys stay in the system keyring.',
    },
    {
      id: 'meetings',
      page: 'meetings',
      target: '#meetingCard',
      title: 'Record meetings',
      body: 'Capture your microphone and system audio, then transcribe locally. Detection can offer to start when a call begins, when available.',
    },
    {
      id: 'history',
      page: 'history',
      target: '#page-history .split-layout',
      title: 'History stays local',
      body: 'Completed dictations and meetings are saved in local SQLite. Change or turn off saving in Settings > History.',
    },
    {
      id: 'try',
      page: 'home',
      title: 'Try it',
      render: (body, ctx) => {
        body.appendChild(keycaps(ctx));
        body.appendChild(barPreview());
        body.appendChild(deps.el('p', 'tour-note', 'Press the hotkey whenever you want to try the real bar.'));
      },
    },
  ];

  function init(dependencies) {
    deps = dependencies;
    document.getElementById('tourNext').addEventListener('click', next);
    document.getElementById('tourBack').addEventListener('click', back);
    document.getElementById('tourSkip').addEventListener('click', skip);
    const overlay = document.getElementById('tourOverlay');
    overlay.addEventListener('keydown', trapFocus);
    overlay.addEventListener('mousedown', (event) => {
      if (event.target === overlay) pause();
    });
  }

  window.Tour = {
    init: init,
    start: start,
    isActive: () => active,
  };
})();
