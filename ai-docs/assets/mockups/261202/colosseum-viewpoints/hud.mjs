// DOM-only HUD: pills, segmented controls, scroll scrubber, mock #rlist,
// telemetry, caption, toasts. Knows nothing about three.js; app.mjs feeds it
// state through render()/setTelemetry()/setScrub() and receives intents
// through the handlers passed to build().

const RL_TITLES = [
  'feat · companion lift viewpoints', 'review · scene cascades', 'bug · petals inside cabin', 'chore · rsrc mirror sync',
  'research · docked framing', 'feat · rlist virtual scroll', 'refactor · tod presets', 'docs · dashboard style',
  'feat · whiteboard panels', 'bug · resize jitter', 'review · shader warmup', 'feat · scroll ascent curve',
];
const RL_META = ['2m', '5m', '11m', '24m', '38m', '1h', '2h', '3h', '5h', '1d'];

export function createHud(doc) {
  const $ = (id) => doc.getElementById(id);
  const el = {
    boot: $('boot'), bootMsg: $('bootMsg'), vpPills: $('vpPills'), todSeg: $('todSeg'),
    viewportSeg: $('viewportSeg'), overlaySeg: $('overlaySeg'), dirSeg: $('dirSeg'),
    guides: $('guides'), sweep: $('sweep'), tele: $('tele'), save: $('save'), toasts: $('toasts'),
    rlist: $('rlist'), rlPct: $('rlPct'), slotDim: $('slotDim'),
    track: $('scrubTrack'), fill: $('scrubFill'), ghost: $('scrubGhost'), thumb: $('scrubThumb'),
    capId: $('capId'), capName: $('capName'), capEn: $('capEn'), capKo: $('capKo'),
  };
  let H = {};
  const segs = {};
  const teleDd = {};
  let rlUser = 0; // ms timestamp of the last user-driven rlist scroll
  let rlSet = -1; // last scrollTop written by setScrub

  function boot(msg) { el.boot.classList.remove('done', 'fatal'); el.bootMsg.textContent = msg; }
  function bootDone() { el.boot.classList.add('done'); }
  function fatal(msg) { el.boot.classList.remove('done'); el.boot.classList.add('fatal'); el.bootMsg.textContent = msg; }

  function toast(msg, kind = 'info', ms = 3200) {
    const t = doc.createElement('div');
    t.className = `toast ${kind}`; t.textContent = msg;
    el.toasts.appendChild(t);
    setTimeout(() => t.remove(), ms);
  }

  function seg(host, items, onPick) {
    host.textContent = '';
    const btns = new Map();
    for (const it of items) {
      const b = doc.createElement('button');
      b.type = 'button'; b.textContent = it.label; b.dataset.id = it.id;
      if (it.detail) b.title = it.detail;
      b.addEventListener('click', () => onPick(it.id));
      host.appendChild(b); btns.set(it.id, b);
    }
    return { set(id) { for (const [k, b] of btns) { b.classList.toggle('on', k === id); b.setAttribute('aria-pressed', String(k === id)); } } };
  }

  function buildRlist() {
    const frag = doc.createDocumentFragment();
    for (let i = 0; i < 42; i++) {
      const r = doc.createElement('div'); r.className = 'rl-row';
      const d = doc.createElement('span'); d.className = `dot${i % 7 === 0 ? ' run' : i % 5 === 2 ? ' wait' : ''}`;
      const t = doc.createElement('span'); t.className = 't'; t.textContent = RL_TITLES[i % RL_TITLES.length];
      const m = doc.createElement('span'); m.className = 'm'; m.textContent = RL_META[Math.min(RL_META.length - 1, Math.floor(i / 4))];
      r.append(d, t, m); frag.appendChild(r);
    }
    el.rlist.textContent = ''; el.rlist.appendChild(frag);
    el.rlist.addEventListener('scroll', () => {
      if (rlSet >= 0 && Math.abs(el.rlist.scrollTop - rlSet) <= 1) return; // our own sync echo
      rlSet = -1;
      const max = el.rlist.scrollHeight - el.rlist.clientHeight;
      if (max <= 0) return;
      rlUser = performance.now();
      H.onRlist?.(el.rlist.scrollTop / max);
    }, { passive: true });
  }

  function buildScrub() {
    let drag = null;
    const valueAt = (e) => {
      const r = el.track.getBoundingClientRect();
      return Math.min(1, Math.max(0, (e.clientY - r.top - 10) / Math.max(1, r.height - 20)));
    };
    el.track.addEventListener('pointerdown', (e) => {
      drag = e.pointerId; el.track.setPointerCapture(e.pointerId); el.track.classList.add('dragging');
      H.onScrub?.(valueAt(e), true);
    });
    el.track.addEventListener('pointermove', (e) => { if (drag === e.pointerId) H.onScrub?.(valueAt(e), true); });
    const end = (e) => {
      if (drag !== e.pointerId) return;
      drag = null; el.track.classList.remove('dragging');
      H.onScrub?.(valueAt(e), false);
    };
    el.track.addEventListener('pointerup', end);
    el.track.addEventListener('pointercancel', end);
  }

  function build(catalog, viewpoints, handlers) {
    H = handlers;
    el.vpPills.textContent = '';
    segs.vp = new Map();
    viewpoints.forEach((vp, i) => {
      const b = doc.createElement('button');
      b.type = 'button'; b.className = 'vp-pill'; b.setAttribute('role', 'tab');
      b.title = `${vp.name} (${i + 1})`;
      const k = doc.createElement('span'); k.className = 'k'; k.textContent = vp.id;
      const n = doc.createElement('span'); n.className = 'n'; n.textContent = vp.short;
      b.append(k, n);
      b.addEventListener('click', () => H.onVp?.(vp.id));
      el.vpPills.appendChild(b); segs.vp.set(vp.id, b);
    });
    segs.tod = seg(el.todSeg, catalog.tods, (id) => H.onTod?.(id));
    segs.viewport = seg(el.viewportSeg, catalog.viewports, (id) => H.onViewport?.(id));
    segs.overlay = seg(el.overlaySeg, catalog.overlays, (id) => H.onOverlay?.(id));
    segs.dir = seg(el.dirSeg, catalog.directions, (id) => H.onDir?.(id));
    el.guides.addEventListener('change', () => H.onGuides?.(el.guides.checked));
    el.sweep.addEventListener('change', () => H.onSweep?.(el.sweep.checked));
    buildRlist();
    buildScrub();
  }

  function render(S, vp, dims) {
    for (const [id, b] of segs.vp) { b.classList.toggle('on', id === S.vp); b.setAttribute('aria-selected', String(id === S.vp)); }
    segs.tod.set(S.tod); segs.viewport.set(S.viewport); segs.overlay.set(S.overlay); segs.dir.set(S.direction);
    el.guides.checked = !!S.guides; el.sweep.checked = !!S.autoSweep;
    const b = doc.body.dataset;
    b.viewport = S.viewport; b.overlay = S.overlay; b.guides = S.guides ? '1' : '0';
    if (vp) {
      el.capId.textContent = vp.id; el.capName.textContent = vp.name;
      el.capEn.textContent = vp.en; el.capKo.textContent = vp.ko;
    }
    if (dims) el.slotDim.textContent = `${dims.w} × ${dims.h}`;
  }

  function setTelemetry(rows) {
    for (const [k, v, hi] of rows) {
      let dd = teleDd[k];
      if (!dd) {
        const dt = doc.createElement('dt'); dt.textContent = k;
        dd = doc.createElement('dd'); el.tele.append(dt, dd); teleDd[k] = dd;
      }
      if (dd.textContent !== v) dd.textContent = v;
      dd.classList.toggle('hi', !!hi);
    }
  }

  // target = where the user asked to be, current = the damped lift position.
  function setScrub(target, current) {
    const h = Math.max(0, el.track.clientHeight - 20);
    el.thumb.style.top = `${10 + target * h}px`;
    el.ghost.style.top = `${10 + current * h}px`;
    el.fill.style.height = `${current * h}px`;
    el.track.setAttribute('aria-valuenow', String(Math.round(target * 100)));
    el.rlPct.textContent = `${Math.round(target * 100)}%`;
    if (performance.now() - rlUser > 400) {
      const max = el.rlist.scrollHeight - el.rlist.clientHeight;
      const want = Math.round(target * max);
      if (max > 0 && Math.abs(el.rlist.scrollTop - want) > 1) { el.rlist.scrollTop = want; rlSet = el.rlist.scrollTop; }
    }
  }

  function setSave(state, rev) {
    el.save.className = `save ${state}`;
    el.save.textContent = `prefs · ${state} · rev ${rev}`;
  }

  return { boot, bootDone, fatal, toast, build, render, setTelemetry, setScrub, setSave, el };
}
