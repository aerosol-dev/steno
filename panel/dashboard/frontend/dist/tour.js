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

  // placeCard keeps the card in the right rail and moves it vertically to
  // the target's center. Steps without a target sit top, and the last step
  // sits bottom, so the card visibly travels through the tour.
  function placeCard(target) {
    const card = document.getElementById('tourCard');
    if (!card) return;
    if (window.innerWidth <= 1100) {
      card.style.top = '';
      return;
    }
    const pad = 24;
    const height = card.offsetHeight;
    const maxTop = Math.max(pad, window.innerHeight - height - pad);
    let top = pad;
    if (target) {
      const r = target.getBoundingClientRect();
      top = Math.round(r.top + r.height / 2 - height / 2);
    } else if (index === steps.length - 1) {
      top = maxTop;
    }
    card.style.top = Math.max(pad, Math.min(maxTop, top)) + 'px';
  }

  function highlight(selector) {
    clearHighlight();
    const target = selector ? document.querySelector(selector) : null;
    if (target) {
      target.classList.add('tour-target');
      highlighted = target;
    }
    placeCard(target);
    if (!target) return;
    // The ring is immediate. Scrolling waits one frame so the page or pane
    // switch has been laid out.
    requestAnimationFrame(() => {
      if (highlighted !== target) return;
      try {
        target.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: reducedMotion() ? 'auto' : 'smooth' });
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

  function renderBody(body, step, ctx) {
    const raw = typeof step.body === 'function' ? step.body(ctx) : (step.body || '');
    const parts = String(raw).split('{hotkey}');
    const copy = deps.el('p', 'tour-copy');
    parts.forEach((part, i) => {
      if (part) copy.appendChild(document.createTextNode(part));
      if (i < parts.length - 1) copy.appendChild(keycaps(ctx, 'tour-inline-keys', 'span'));
    });
    body.appendChild(copy);
    const points = typeof step.points === 'function' ? step.points(ctx) : step.points;
    if (points && points.length) {
      const list = deps.el('ul', 'tour-points');
      points.forEach((point) => list.appendChild(deps.el('li', '', point)));
      body.appendChild(list);
    }
  }

  function animateStep(direction) {
    const card = document.getElementById('tourCard');
    if (!card) return;
    card.classList.remove('tour-step-next', 'tour-step-back', 'tour-step-open');
    void card.offsetWidth;
    card.classList.add(direction === 'back' ? 'tour-step-back' : direction === 'open' ? 'tour-step-open' : 'tour-step-next');
  }

  function renderStep(step, ctx) {
    const title = document.getElementById('tourTitle');
    const body = document.getElementById('tourBody');
    const kicker = document.getElementById('tourKicker');
    title.textContent = step.title;
    if (kicker) kicker.textContent = step.kicker || '';
    body.innerHTML = '';
    if (step.render) {
      step.render(body, ctx);
    } else {
      renderBody(body, step, ctx);
    }
    document.getElementById('tourProgress').textContent = (index + 1) + ' / ' + steps.length;
    const fill = document.getElementById('tourProgressFill');
    if (fill) fill.style.width = Math.round(((index + 1) / steps.length) * 100) + '%';
    document.getElementById('tourBack').disabled = index === 0;
    document.getElementById('tourNext').textContent = index === steps.length - 1 ? 'Done' : 'Next';
    const announce = document.getElementById('tourAnnounce');
    if (announce) announce.textContent = 'Step ' + (index + 1) + ' of ' + steps.length + ': ' + step.title;
  }

  function enterStep(next) {
    if (next < 0 || next >= steps.length) return;
    const prev = index;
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
    animateStep(prev === index ? 'open' : next < prev ? 'back' : 'next');
    highlight(step.target);
    save('progress', index);
    document.getElementById('tourCard').focus();
  }

  function close(returnHome) {
    if (!active) return;
    active = false;
    clearHighlight();
    const overlay = document.getElementById('tourOverlay');
    overlay.classList.add('hidden');
    document.body.classList.remove('tour-open');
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
    document.body.classList.add('tour-open');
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

  function keycaps(ctx, extraClass, tag) {
    const row = deps.el(tag || 'div', 'keys tour-keys' + (extraClass ? ' ' + extraClass : ''));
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
      kicker: 'Getting started',
      title: 'Welcome to steno',
      body: 'steno turns speech into text and records meetings, all on this device.',
      points: ['A hotkey controls dictation anywhere.', 'This tour takes about a minute.'],
    },
    {
      id: 'dictation',
      kicker: 'Dictation',
      page: 'home',
      target: '.readiness-panel',
      title: 'Speak, then press again',
      body: 'Press {hotkey} to start, and again to stop and paste.',
      points: (ctx) => {
        const out = ['The bar shows what it hears.'];
        const home = ctx.home || {};
        if (home.modelReady === false) out.push('Download a dictation model from the setup checklist first.');
        if (home.microphoneReady === false) out.push('Choose a working microphone from the setup checklist.');
        return out;
      },
    },
    {
      id: 'cleanup',
      kicker: 'Optional',
      pane: 'cleanup',
      target: '#sec-cleanup .panel',
      title: 'AI cleanup',
      body: 'Polish filler words and punctuation with your own AI provider.',
      points: ['Text only, never audio.', 'Keys stay in the system keyring.', 'Optional. Skip it if you do not use it.'],
    },
    {
      id: 'meetings',
      kicker: 'Meetings',
      page: 'meetings',
      target: '#meetingCard',
      title: 'Mic and system audio',
      body: 'Capture your microphone and system audio, then transcribe locally.',
      points: ['Both channels are captured separately.', 'Detection can offer to start when a call begins, when available.'],
    },
    {
      id: 'history',
      kicker: 'Privacy',
      page: 'history',
      target: '#page-history .split-layout',
      title: 'History stays local',
      body: 'Completed dictations and meetings are saved in local SQLite.',
      points: ['Change or turn off saving in Settings > History.', 'Raw text is kept when cleanup fails.'],
    },
    {
      id: 'try',
      kicker: 'Try it',
      page: 'home',
      title: 'The dictation bar',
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
    window.addEventListener('resize', () => placeCard(highlighted));
  }

  window.Tour = {
    init: init,
    start: start,
    isActive: () => active,
  };
})();
