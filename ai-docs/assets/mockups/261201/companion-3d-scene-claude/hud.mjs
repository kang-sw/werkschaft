// HUD view layer. Pure DOM: renders app state into the static markup in
// index.html and turns user input into intent callbacks. It never talks to
// mock-api.js or the renderer directly, so it can be swapped for the
// production dashboard component tree without touching scene code.

const ICON = {
  play: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M5 3.5v9l7.5-4.5z" fill="currentColor"/></svg>',
  pause: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M4.5 3.5h2.6v9H4.5zM8.9 3.5h2.6v9H8.9z" fill="currentColor"/></svg>',
};

export function createHud(doc = document) {
  const $ = (s) => doc.querySelector(s);
  const $$ = (s) => Array.from(doc.querySelectorAll(s));
  const el = {
    boot: $('#boot'), bootMsg: $('#boot-msg'), hud: $('#hud'), toggle: $('#hud-toggle'), reopen: $('#hud-reopen'),
    save: $('#save-chip'), scene: $('#seg-scene'), tod: $('#seg-tod'), stylize: $('#rng-stylize'), stylizeVal: $('#val-stylize'),
    elevSec: $('#sec-elevator'), play: $('#btn-play'), levels: $('#seg-level'), elev: $('#rng-elev'), elevRead: $('#elev-readout'),
    presets: $('#seg-preset'), parallax: $('#rng-parallax'), parallaxVal: $('#val-parallax'), resetCam: $('#btn-resetcam'),
    layout: $('#seg-layout'), companion: $('#seg-companion'), vrmBtn: $('#btn-vrm'), vrmFile: $('#vrm-file'),
    vrmClear: $('#btn-vrm-clear'), vrmName: $('#vrm-name'), stats: $('#stats'), toasts: $('#toasts'),
    caption: $('#caption'), capScene: $('#cap-scene'), capTime: $('#cap-time'), capLevel: $('#cap-level'),
    drop: $('#drop-veil'), dockName: $('#dock-name'), dockState: $('#dock-state'),
  };
  let H = null;           // intent handlers
  let elevDragging = false;

  // ---- fatal / boot -----------------------------------------------------
  function boot(msg) { if (el.bootMsg) el.bootMsg.textContent = msg; }
  function bootDone() { if (el.boot) el.boot.classList.add('gone'); }
  function fatal(msg) {
    if (!el.boot) return;
    el.boot.classList.remove('gone');
    el.boot.classList.add('fatal');
    boot(msg);
  }
  window.addEventListener('error', (e) => { if (!document.body.dataset.ready) fatal(`Failed to start: ${e.message || e.error}`); });
  window.addEventListener('unhandledrejection', (e) => {
    const m = e.reason?.message || String(e.reason);
    if (!document.body.dataset.ready) fatal(`Failed to start: ${m}`); else toast(m, 'error');
  });

  // ---- toasts -------------------------------------------------------------
  function toast(msg, kind = 'info', ms = 3200) {
    const t = doc.createElement('div');
    t.className = `toast ${kind}`;
    t.setAttribute('role', kind === 'error' ? 'alert' : 'status');
    t.textContent = msg;
    el.toasts.appendChild(t);
    requestAnimationFrame(() => t.classList.add('in'));
    setTimeout(() => { t.classList.remove('in'); setTimeout(() => t.remove(), 260); }, ms);
  }

  // ---- segmented controls -------------------------------------------------
  function fillSeg(host, items, onPick) {
    host.textContent = '';
    for (const it of items) {
      const b = doc.createElement('button');
      b.type = 'button'; b.dataset.id = it.id; b.textContent = it.label;
      if (it.title) b.title = it.title;
      b.addEventListener('click', () => onPick(it.id));
      host.appendChild(b);
    }
  }
  function markSeg(host, id) {
    for (const b of host.children) {
      const on = b.dataset.id === String(id);
      b.classList.toggle('on', on);
      b.setAttribute('aria-pressed', on ? 'true' : 'false');
    }
  }
  function setBusy(host, id, busy) {
    const b = Array.from(host.children).find((x) => x.dataset.id === id);
    if (b) b.classList.toggle('busy', !!busy);
  }

  // ---- build from catalog --------------------------------------------------
  function build(catalog, handlers) {
    H = handlers;
    fillSeg(el.scene, catalog.scenes.map((s) => ({ id: s.id, label: s.id === 'colosseum' ? 'Colosseum lift' : 'Moraine Lake', title: s.label })), (id) => H.onScene(id));
    fillSeg(el.tod, catalog.timesOfDay.map((t) => ({ id: t.id, label: t.id === 'day' ? 'Daylight' : t.id === 'golden' ? 'Golden' : 'Blue', title: t.label })), (id) => H.onTod(id));
    fillSeg(el.layout, catalog.layouts.map((l) => ({ id: l.id, label: l.id === 'wide' ? 'Wide cinematic' : 'Docked 240×280', title: l.label })), (id) => H.onLayout(id));
    fillSeg(el.companion, catalog.companionModes.map((m) => ({ id: m, label: m[0].toUpperCase() + m.slice(1), title: m === 'auto' ? 'On in the docked slot, off in wide' : `Companion ${m}` })), (id) => H.onCompanion(id));
    fillSeg(el.levels, catalog.elevator.levels.map((l, i) => ({ id: String(i), label: l.id, title: l.label })), (id) => H.onLevel(Number(id)));

    el.stylize.addEventListener('input', () => H.onStylize(Number(el.stylize.value) / 100));
    el.parallax.addEventListener('input', () => H.onParallax(Number(el.parallax.value) / 100));
    el.elev.addEventListener('pointerdown', () => { elevDragging = true; });
    const endDrag = () => { if (elevDragging) { elevDragging = false; H.onElevation(Number(el.elev.value) / 1000, false); } };
    el.elev.addEventListener('pointerup', endDrag);
    el.elev.addEventListener('change', endDrag);
    el.elev.addEventListener('input', () => H.onElevation(Number(el.elev.value) / 1000, true));
    el.play.addEventListener('click', () => H.onAutoRide());
    el.resetCam.addEventListener('click', () => H.onResetCam());
    const setOpen = (open) => H.onHud(open);
    el.toggle.addEventListener('click', () => setOpen(false));
    el.reopen.addEventListener('click', () => setOpen(true));
    el.vrmBtn.addEventListener('click', () => el.vrmFile.click());
    el.vrmFile.addEventListener('change', () => { const f = el.vrmFile.files?.[0]; if (f) H.onVrmFile(f); el.vrmFile.value = ''; });
    el.vrmClear.addEventListener('click', () => H.onVrmClear());
    for (const b of $$('[data-layout-target]')) b.addEventListener('click', () => H.onLayout(b.dataset.layoutTarget));

    // drag & drop anywhere
    let depth = 0;
    const hasFiles = (e) => Array.from(e.dataTransfer?.types || []).includes('Files');
    window.addEventListener('dragenter', (e) => { if (!hasFiles(e)) return; e.preventDefault(); depth++; el.drop.classList.add('on'); });
    window.addEventListener('dragover', (e) => { if (hasFiles(e)) e.preventDefault(); });
    window.addEventListener('dragleave', () => { depth = Math.max(0, depth - 1); if (!depth) el.drop.classList.remove('on'); });
    window.addEventListener('drop', (e) => {
      if (!hasFiles(e)) return;
      e.preventDefault(); depth = 0; el.drop.classList.remove('on');
      const f = e.dataTransfer.files?.[0];
      if (f) H.onVrmFile(f);
    });
  }

  function setPresets(presets, active) {
    fillSeg(el.presets, presets.map((p) => ({ id: p.id, label: p.label })), (id) => H.onPreset(id));
    markSeg(el.presets, active);
  }

  // ---- state -> DOM ----------------------------------------------------------
  function render(s) {
    markSeg(el.scene, s.scene);
    markSeg(el.tod, s.tod);
    markSeg(el.layout, s.layout);
    markSeg(el.companion, s.companion);
    markSeg(el.presets, s.cameraPreset);
    el.stylize.value = String(Math.round(s.stylize * 100));
    el.stylizeVal.textContent = s.stylize < 0.08 ? 'Anime' : s.stylize > 0.92 ? 'Real' : `${Math.round(s.stylize * 100)}%`;
    el.parallax.value = String(Math.round(s.parallax * 100));
    el.parallaxVal.textContent = `${Math.round(s.parallax * 100)}%`;
    el.play.innerHTML = s.autoRide ? ICON.pause : ICON.play;
    el.play.title = s.autoRide ? 'Pause auto-ride (Space)' : 'Play auto-ride (Space)';
    el.play.setAttribute('aria-pressed', s.autoRide ? 'true' : 'false');
    el.elevSec.hidden = !s.hasElevator;
    el.hud.classList.toggle('closed', !s.hudOpen);
    el.reopen.hidden = s.hudOpen;
    document.body.dataset.layout = s.layout;
    document.body.dataset.scene = s.scene;
    document.body.dataset.tod = s.tod;
    el.capScene.textContent = s.sceneTitle || '';
    el.capTime.textContent = s.todLabel || '';
  }

  let lastElevKey = '';
  function setElevator({ frac, y, levelId, levelLabel, dir, target }) {
    if (!elevDragging) el.elev.value = String(Math.round(frac * 1000));
    const arrow = dir > 0 ? '▲' : dir < 0 ? '▼' : '■';
    const key = `${y.toFixed(1)}|${levelId}|${dir}|${target}`;
    if (key === lastElevKey) return;
    lastElevKey = key;
    el.elevRead.textContent = `${arrow} ${levelId} · ${levelLabel} · ${y.toFixed(1)} m`;
    el.capLevel.textContent = `${arrow} ${levelId}`;
    markSeg(el.levels, String(target));
  }
  function clearElevator() { el.capLevel.textContent = ''; lastElevKey = ''; }

  function setStats({ fps, w, h, pr }) {
    el.stats.textContent = `${fps.toFixed(0).padStart(3, ' ')} fps · ${w}×${h} · ${pr.toFixed(2)}x`;
  }
  const SAVE_TEXT = { idle: 'in-memory', saving: 'saving…', saved: 'saved', error: 'save failed', conflict: 'resynced' };
  function setSave(state, rev) {
    el.save.dataset.state = state;
    el.save.textContent = `${SAVE_TEXT[state] || state}${rev ? ` · r${rev}` : ''}`;
    el.save.title = `Prefs ${SAVE_TEXT[state] || state}${rev ? ` (revision ${rev})` : ''} · mock-api.js, in memory only`;
  }
  function setVrm({ state, name }) {
    el.vrmName.dataset.state = state;
    el.vrmName.textContent = state === 'loading' ? `Loading ${name}…` : state === 'loaded' ? name : state === 'error' ? `Failed: ${name}` : 'Stand-in bust (no .vrm)';
    el.vrmClear.hidden = state !== 'loaded';
    el.vrmBtn.disabled = state === 'loading';
    el.dockName.textContent = state === 'loaded' ? name.replace(/\.vrm$/i, '') : 'Companion';
  }
  function setDockState(text) { el.dockState.textContent = text; }

  return { boot, bootDone, fatal, toast, build, setPresets, render, setElevator, clearElevator, setStats, setSave, setVrm, setBusy: (id, b) => setBusy(el.scene, id, b), setDockState, el, $$ };
}
