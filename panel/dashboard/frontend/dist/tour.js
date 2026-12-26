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
  let modelProgressHandler = null;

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

  // ensureTargetVisible puts the target near the top of the scrolling page
  // so the card can sit below it without covering it.
  function ensureTargetVisible(target) {
    const main = document.getElementById('main');
    const card = document.getElementById('tourCard');
    if (!main || !target) return;
    const pad = 24;
    const gap = 14;
    const cardHeight = card ? card.offsetHeight : 240;
    const r = target.getBoundingClientRect();
    // Leave room below the target for the card, not just the target itself.
    if (r.top < pad || r.bottom + gap + cardHeight > window.innerHeight - pad) {
      main.scrollTop += Math.round(r.top - pad);
    }
  }

  // placeCard floats the card around the target. It sits below the target and
  // zigzags left, right or center per step, so it moves both vertically and
  // laterally. The welcome step sits top center and the final step sits in the
  // middle of the window.
  function placeCard(target) {
    const card = document.getElementById('tourCard');
    if (!card) return;
    if (window.innerWidth <= 1100) {
      card.style.top = '';
      card.style.left = '';
      return;
    }
    const pad = 24;
    const gap = 14;
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const cw = card.offsetWidth;
    const ch = card.offsetHeight;
    let x = (vw - cw) / 2;
    let y = pad;
    if (target) {
      const r = target.getBoundingClientRect();
      const align = (steps[index] && steps[index].align) || 'center';
      if (align === 'left') x = r.left;
      else if (align === 'right') x = r.right - cw;
      else x = r.left + r.width / 2 - cw / 2;
      y = r.bottom + gap;
      if (y + ch > vh - pad) {
        const above = r.top - ch - gap;
        y = above >= pad ? above : vh - ch - pad;
      }
    } else if (index === steps.length - 1) {
      x = (vw - cw) / 2;
      y = (vh - ch) / 2;
    }
    x = Math.max(pad, Math.min(vw - cw - pad, x));
    y = Math.max(pad, Math.min(vh - ch - pad, y));
    card.style.left = Math.round(x) + 'px';
    card.style.top = Math.round(y) + 'px';
  }

  function highlight(selector) {
    clearHighlight();
    const target = selector ? document.querySelector(selector) : null;
    if (target) {
      target.classList.add('tour-target');
      highlighted = target;
      ensureTargetVisible(target);
    }
    placeCard(target);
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
    title.textContent = step.title;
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
    modelProgressHandler = null;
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
    modelProgressHandler = null;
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

  function formatModelSize(bytes) {
    const n = Number(bytes) || 0;
    if (n <= 0) return '';
    const mb = n / (1024 * 1024);
    return mb >= 1024 ? (mb / 1024).toFixed(1) + ' GB' : Math.round(mb) + ' MB';
  }

  function recommendedModel(ctx) {
    const d = (ctx.settings && ctx.settings.dictation) || {};
    const models = d.models || [];
    const lang = String(d.language || 'en').toLowerCase();
    const english = lang === 'en' || lang.startsWith('en-') || lang.startsWith('en_');
    const id = english ? 'parakeet-unified-en-0.6b' : 'parakeet-tdt-0.6b-v3';
    return models.find((m) => m.id === id) || models.find((m) => !m.installed) || models[0] || null;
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
    const grip = deps.el('span', 'tour-bar-grip');
    for (let i = 0; i < 6; i++) grip.appendChild(deps.el('i'));
    top.appendChild(grip);
    top.appendChild(deps.el('span', 'tour-bar-dot'));
    top.appendChild(deps.el('span', 'tour-bar-phase', 'Listening'));
    top.appendChild(deps.el('span', 'tour-bar-spacer'));
    const wave = deps.el('span', 'tour-bar-wave');
    for (let i = 0; i < 8; i++) wave.appendChild(deps.el('i'));
    top.appendChild(wave);
    top.appendChild(deps.el('span', 'tour-bar-time', '0:02'));
    top.appendChild(deps.el('span', 'tour-bar-close', '✕'));
    mock.appendChild(top);
    mock.appendChild(deps.el('div', 'tour-bar-placeholder', 'listening…'));
    return mock;
  }

  const STEPS = [
    {
      id: 'welcome',
      title: 'Welcome to steno',
      body: 'steno turns speech into text and records meetings, all on this device.',
      points: ['A hotkey controls dictation anywhere.', 'This tour takes about a minute.'],
    },
    {
      id: 'model',
      when: (ctx) => !!(ctx.home && ctx.home.modelReady === false),
      page: 'home',
      target: '.readiness-panel',
      align: 'left',
      title: 'Download a model',
      render: (body, ctx) => {
        const entry = recommendedModel(ctx);
        body.appendChild(deps.el('p', 'tour-copy', 'Dictation needs a speech model. Download this one:'));
        if (!entry) {
          body.appendChild(deps.el('p', 'tour-note', 'Open Settings > Dictation to choose a model.'));
          return;
        }
        const card = deps.el('div', 'tour-model');
        card.appendChild(deps.el('strong', '', entry.name));
        if (entry.description) card.appendChild(deps.el('span', 'tour-model-desc', entry.description));
        const meta = [
          formatModelSize(entry.sizeBytes),
          (entry.languages || []).length + ((entry.languages || []).length === 1 ? ' language' : ' languages'),
        ].filter(Boolean).join(', ');
        if (meta) card.appendChild(deps.el('span', 'tour-model-meta', meta));
        body.appendChild(card);
        const row = deps.el('div', 'tour-model-actions');
        const btn = deps.el('button', 'primary', 'Download');
        btn.type = 'button';
        const status = deps.el('span', 'tour-model-status');
        row.appendChild(btn);
        row.appendChild(status);
        body.appendChild(row);
        const language = (ctx.settings && ctx.settings.dictation && ctx.settings.dictation.language) || 'en';
        btn.addEventListener('click', async () => {
          btn.disabled = true;
          status.textContent = 'starting...';
          modelProgressHandler = (p) => {
            if (!p || p.modelId !== entry.id) return;
            status.textContent = p.percent >= 0
              ? p.percent + '%'
              : formatModelSize(p.done) + ' / ' + formatModelSize(p.total);
          };
          try {
            const err = await window.go.main.App.DownloadModel(entry.id, language);
            if (err) {
              status.textContent = err;
              btn.disabled = false;
            } else {
              status.textContent = 'Downloaded';
              btn.textContent = 'Downloaded';
              if (ctx.home) {
                ctx.home.modelReady = true;
                ctx.home.modelName = entry.name;
              }
            }
          } catch (e) {
            status.textContent = String(e);
            btn.disabled = false;
          }
          modelProgressHandler = null;
        });
      },
    },
    {
      id: 'dictation',
      page: 'home',
      target: '.readiness-panel',
      align: 'left',
      title: 'Dictate anywhere',
      body: 'Click where you want the text. Press {hotkey}, speak, then press it again to paste.',
      points: (ctx) => {
        const out = ['Cancel with the X on the bar.'];
        const home = ctx.home || {};
        const settings = ctx.settings || {};
        const dict = settings.dictation || {};
        const env = settings.env || {};
        if (dict.holdSupported) out.push('Hold to talk is in Settings > Dictation.');
        if (env.canAutoHotkey === false) out.push('Add the shortcut first in Settings > Dictation.');
        if (home.modelReady === false) out.push('Download a dictation model from the setup checklist first.');
        if (home.microphoneReady === false) out.push('Connect a microphone: set a default input in your system sound settings.');
        return out;
      },
    },
    {
      id: 'cleanup',
      pane: 'cleanup',
      target: '#sec-cleanup .panel',
      align: 'right',
      title: 'AI cleanup',
      body: 'Optional. Your AI provider tidies filler words and punctuation.',
      points: ['Sends text, never audio.', 'Keys stay in the system keyring.'],
    },
    {
      id: 'meetings',
      page: 'meetings',
      target: '#meetingCard',
      align: 'center',
      title: 'Record meetings',
      body: 'Records your mic and computer audio, then transcribes on this device.',
      points: ['You show as Me, the computer audio as Other.', 'Start from here or the reminder.'],
    },
    {
      id: 'calendar',
      page: 'calendar',
      target: '.calendar-side .panel',
      align: 'right',
      title: 'Get reminded',
      body: 'Add a calendar to be asked to record when a meeting starts. Optional.',
      points: (ctx) => {
        const out = [];
        const settings = ctx.settings || {};
        if (settings.meetings && settings.meetings.autoDetectSupported) {
          out.push('steno can also ask when a call uses your mic. Turn it on in Settings > Meetings.');
        }
        return out;
      },
    },
    {
      id: 'history',
      page: 'history',
      target: '#page-history .split-layout',
      align: 'left',
      title: 'Where your text goes',
      body: 'Dictations are saved here. Meetings stay on the Meetings page.',
      points: ['Turn saving off in Settings > History.', 'If AI cleanup fails, the raw text is pasted.'],
    },
    {
      id: 'try',
      page: 'home',
      title: 'The dictation bar',
      render: (body, ctx) => {
        body.appendChild(keycaps(ctx));
        body.appendChild(barPreview());
        body.appendChild(deps.el('p', 'tour-note', 'Press the hotkey whenever you want to try the real bar. Closing the window keeps steno in the tray. Replay this tour with ? in the sidebar.'));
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
    if (window.runtime && window.runtime.EventsOn) {
      window.runtime.EventsOn('model-progress', (p) => {
        if (modelProgressHandler) modelProgressHandler(p);
      });
    }
  }

  window.Tour = {
    init: init,
    start: start,
    isActive: () => active,
  };
})();
