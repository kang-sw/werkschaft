/* app.js — Rig Studio Wave 2 view-only UI: timeline lanes, Active Now diagnostics, onion-skin toolbar.
 * All data comes through window.MockRigApi (see mock-api.js); no CRUD / property editing exists by design. */
(function () {
  'use strict';
  var API = window.MockRigApi, PV = API.Preview;
  var $ = function (id) { return document.getElementById(id); };
  var CH_COLOR = { ik: 'var(--ch-ik)', prop: 'var(--ch-prop)', look: 'var(--ch-look)', expr: 'var(--ch-expr)', blend: 'var(--ch-blend)', root: 'var(--ch-root)' };
  var S = { clip: null, t: 0.6, fps: 30, sel: null, selEff: null, pulse: null, playing: false, raf: 0, last: 0,
    onion: { on: true, preset: 'pm1', opacity: 50, step: 6 } };
  var toastTimer = 0, pulseTimer = 0;

  function f2(x) { return x.toFixed(2); }
  function at(c) { return '@' + f2(c) + 's'; }
  function cueById(id) { return S.clip.cues.filter(function (c) { return c.id === id; })[0]; }

  // One-line diagnostic per kind (Korean). Answers: "왜 여기서 IK 편집이 안 되지?"
  function diag(it) {
    switch (it.kind) {
      case 'editable': return '편집 가능 · 3D 핸들 활성';
      case 'inherited': return '이전 ' + at(it.from) + '에서 유지 중 · 클릭 시 ' + at(it.from) + ' 점프';
      case 'osc': return 'osc 표현식 구동 (읽기 전용) · ' + it.cue.osc;
      case 'dur': return 'dur 구간 진행 중 (u=' + f2(it.u) + ') · 시작점(' + at(it.from) + ')에서 편집';
      case 'lock': return '상위 IK 잠금 · FK 덮어쓰기 경고';
      default: return 'JSON 큐 · 3D 핸들 없음 — 에이전트가 편집';
    }
  }
  function toast(msg) {
    var n = $('toast'); n.textContent = msg; n.classList.add('on');
    clearTimeout(toastTimer); toastTimer = setTimeout(function () { n.classList.remove('on'); }, 1800);
  }

  // ── Seek / selection ──
  function seek(t) { S.t = PV.snap(t, S.fps); update(); }
  function select(cue, opts) {
    S.sel = cue ? cue.id : null; S.selEff = cue ? cue.effector : null;
    if (opts && opts.pulse && cue && cue.effector) {
      S.pulse = cue.effector; clearTimeout(pulseTimer);
      pulseTimer = setTimeout(function () { S.pulse = null; update(); }, 1900);
    }
  }
  function activate(it) { // row/bar activation: edit in place when editable, else jump to source @t
    var c = it.cue;
    if (it.kind === 'editable') { select(c, { pulse: true }); update(); toast(c.target + ' 3D 핸들 선택됨 — 뷰포트에서 포징'); return; }
    if (it.kind === 'lock') { select(c, { pulse: true }); update(); toast('상위 IK 잠금 — FK로 덮어쓰면 잠금이 해제됩니다'); return; }
    select(c, { pulse: true }); S.t = PV.snap(c.t, S.fps); update(); toast(at(c.t) + '로 이동');
  }
  function itemForCue(c) { return PV.activeAt(S.t, S.fps).items.filter(function (i) { return i.cue.id === c.id; })[0] || { cue: c, kind: 'inherited', from: c.t }; }

  // ── Timeline ──
  function buildTimeline() {
    var clip = S.clip, labels = $('tlLabels'), lanes = $('lanes'), ruler = $('ruler');
    labels.textContent = ''; lanes.textContent = ''; ruler.textContent = '';
    for (var q = 0; q <= clip.dur + 1e-6; q += 0.25) {
      var tick = document.createElement('span'); tick.textContent = f2(q); tick.style.left = (q / clip.dur * 100) + '%'; ruler.appendChild(tick);
    }
    clip.lanes.forEach(function (ln) {
      var lab = document.createElement('div'); lab.className = 'w2-lab'; lab.style.setProperty('--chc', CH_COLOR[ln.ch]);
      lab.innerHTML = '<span class="w2-ch">' + ln.ch + '</span><span>' + ln.label + '</span>'; labels.appendChild(lab);
      var row = document.createElement('div'); row.className = 'w2-lane'; row.dataset.lane = ln.id; row.style.setProperty('--chc', CH_COLOR[ln.ch]);
      clip.cues.filter(function (c) { return c.lane === ln.id; }).forEach(function (c) {
        var b = document.createElement('button'); b.type = 'button';
        b.className = 'w2-bar ' + (c.lock ? 'lock ' : '') + (c.osc ? 'osc' : c.mode === 'hold' ? 'hold' : 'dur');
        b.dataset.cue = c.id;
        b.style.left = (c.t / clip.dur * 100) + '%'; b.style.width = ((c.end - c.t) / clip.dur * 100) + '%';
        var tail = c.mode === 'dur' && c.ease ? '<span class="tail" style="width:' + Math.min(100, c.ease / (c.end - c.t) * 100) + '%"></span>' : '';
        b.innerHTML = '<span class="dia"></span><span class="tx">' + c.label + '</span>' + tail;
        b.title = c.label + ' · ' + at(c.t) + (c.mode === 'dur' ? ' → ' + at(c.end) + ' (dur ' + f2(c.dur) + 's)' : ' → ' + at(c.end) + ' (유지)') + (c.osc ? ' · osc' : '') + (c.lock ? ' · 상위 잠금' : '');
        b.addEventListener('click', function (e) { e.stopPropagation(); S.t = PV.snap(c.t, S.fps); select(c, { pulse: true }); update(); toast(at(c.t) + '로 이동 · ' + c.label); });
        row.appendChild(b);
      });
      lanes.appendChild(row);
    });
    var drawerH = 84 + clip.lanes.length * 22 + 36;
    $('drawer').style.height = drawerH + 'px';
  }
  function drawTimeline(act) {
    var pct = S.t / S.clip.dur * 100;
    $('playhead').style.left = pct + '%';
    $('flag').textContent = '@' + f2(S.t) + ' · f' + PV.frameOf(S.t, S.fps);
    $('ruler').style.setProperty('--fw', S.fps ? (100 / (S.clip.dur * S.fps)) + '%' : '100%');
    var ids = {}; act.items.forEach(function (i) { ids[i.cue.id] = 1; });
    document.querySelectorAll('.w2-bar').forEach(function (b) {
      b.classList.toggle('act', !!ids[b.dataset.cue]); b.classList.toggle('sel', b.dataset.cue === S.sel);
    });
    $('tlTime').innerHTML = '<b>' + f2(S.t) + '</b> / ' + f2(S.clip.dur) + 's · f' + PV.frameOf(S.t, S.fps);
    document.querySelectorAll('#snapSeg [data-fps]').forEach(function (b) { b.setAttribute('aria-pressed', String(+b.dataset.fps === S.fps)); });
  }

  // ── Inspector (read-only) ──
  function row(it) {
    var c = it.cue, b = document.createElement('button'); b.type = 'button';
    b.className = 'w2-row' + (c.id === S.sel ? ' sel' : ''); b.dataset.cue = c.id; b.style.setProperty('--chc', CH_COLOR[c.ch]);
    b.innerHTML = '<span class="w2-r1"><span class="w2-ch">' + c.ch + '</span><span class="w2-lbl"></span><span class="w2-src"></span></span><span class="w2-badge k-' + it.kind + '"></span>';
    b.querySelector('.w2-lbl').textContent = c.label;
    b.querySelector('.w2-src').textContent = '@' + f2(it.from);
    b.querySelector('.w2-badge').textContent = diag(it);
    b.addEventListener('click', function () { activate(it); });
    return b;
  }
  function section(body, title, items, empty) {
    var h = document.createElement('div'); h.className = 'w2-sec'; h.innerHTML = '<span></span><span class="n">' + items.length + '</span>'; h.firstChild.textContent = title; body.appendChild(h);
    if (!items.length) { var e = document.createElement('div'); e.className = 'w2-empty'; e.textContent = empty; body.appendChild(e); }
    items.forEach(function (it) { body.appendChild(row(it)); });
  }
  function drawInspector(act) {
    var body = $('inspBody'); body.textContent = '';
    $('inspTime').textContent = '@' + f2(S.t) + 's';
    var sm = act.summary, why = document.createElement('div'); why.className = 'w2-why ' + sm.kind;
    if (sm.kind === 'ok') why.innerHTML = '<span>✔</span><span><b>이 프레임은 IK 키프레임입니다.</b> 3D 핸들을 드래그해 바로 포징할 수 있어요.</span>';
    else if (sm.kind === 'none') { why.innerHTML = '<span>ⓘ</span><span><b>이 프레임엔 IK 키가 없어 핸들이 잠겨 있습니다.</b> 가장 가까운 시작점 <button type="button">' + at(sm.from) + '</button>에서 편집하세요.</span>'; why.querySelector('button').addEventListener('click', function () { seek(sm.from); }); }
    else why.innerHTML = '<span>ⓘ</span><span><b>활성 IK 큐 없음.</b> 에이전트에게 IK 키 추가를 요청하세요.</span>';
    body.appendChild(why);
    section(body, '현재 키프레임 (' + at(S.t) + ')', act.current, '이 프레임에서 시작하는 큐 없음');
    section(body, '이전에서 유지 중 (Inherited Active)', act.inherited, '유지 중인 큐 없음');
    var h = $('hint');
    h.textContent = sm.kind === 'ok' ? '3D 핸들을 잡아 포징 (K로 키 기록)' : sm.kind === 'none' ? 'IK 키 없음 — 인스펙터에서 시작점으로 점프' : 'IK 큐 없음';
  }

  function update() {
    var act = PV.activeAt(S.t, S.fps);
    drawTimeline(act); drawInspector(act);
    window.W2Stage.render($('stage'), { t: S.t, fps: S.fps, onion: S.onion, active: act, selEffector: S.selEff, selCue: S.sel, pulse: S.pulse });
  }

  // ── Interaction wiring ──
  function wire() {
    var grid = $('grid'), drag = false;
    function tFromEvent(e) { var r = $('lanes').getBoundingClientRect(); return (e.clientX - r.left) / r.width * S.clip.dur; }
    grid.addEventListener('pointerdown', function (e) {
      if (e.target.closest('.w2-bar')) return;
      drag = true; grid.setPointerCapture(e.pointerId); stop(); seek(tFromEvent(e));
    });
    grid.addEventListener('pointermove', function (e) { if (drag) seek(tFromEvent(e)); });
    grid.addEventListener('pointerup', function () { drag = false; });
    grid.addEventListener('pointercancel', function () { drag = false; });

    $('stage').addEventListener('click', function (e) {
      var h = e.target.closest('.st-hdl'); if (!h) return;
      var it = PV.activeAt(S.t, S.fps).items.filter(function (i) { return i.cue.effector === h.dataset.eff; })[0];
      if (it) activate(it); else toast('이 프레임에는 해당 핸들의 활성 큐가 없습니다');
    });
    $('snapSeg').addEventListener('click', function (e) {
      var b = e.target.closest('[data-fps]'); if (!b) return;
      S.fps = +b.dataset.fps; S.t = PV.snap(S.t, S.fps); update();
    });
    var o = S.onion;
    function syncOnion() {
      $('onion').dataset.off = (o.on && o.preset !== 'off') ? '0' : '1';
      $('onionToggle').setAttribute('aria-pressed', String(o.on && o.preset !== 'off'));
      document.querySelectorAll('#onionPreset [data-p]').forEach(function (b) { b.setAttribute('aria-pressed', String(b.dataset.p === (o.on ? o.preset : 'off'))); });
      document.querySelectorAll('#onionStep [data-s]').forEach(function (b) { b.setAttribute('aria-pressed', String(+b.dataset.s === o.step)); });
      $('legend').hidden = !(o.on && o.preset !== 'off');
      $('onionOpVal').textContent = o.opacity + '%';
    }
    $('onionToggle').addEventListener('click', function () { if (o.on && o.preset !== 'off') o.on = false; else { o.on = true; if (o.preset === 'off') o.preset = 'pm1'; } syncOnion(); update(); });
    $('onionPreset').addEventListener('click', function (e) {
      var b = e.target.closest('[data-p]'); if (!b) return;
      o.preset = b.dataset.p; o.on = o.preset !== 'off'; syncOnion(); update();
    });
    $('onionStep').addEventListener('click', function (e) { var b = e.target.closest('[data-s]'); if (!b) return; o.step = +b.dataset.s; syncOnion(); update(); });
    $('onionOpacity').addEventListener('input', function (e) { o.opacity = +e.target.value; syncOnion(); update(); });
    syncOnion();

    function step(n) { stop(); var fps = S.fps || 30; seek(S.t + n / fps); }
    $('btnPrev').addEventListener('click', function () { step(-1); });
    $('btnNext').addEventListener('click', function () { step(1); });
    $('btnPlay').addEventListener('click', function () { S.playing ? stop() : play(); });
    document.addEventListener('keydown', function (e) {
      if (e.target.matches('input')) return;
      if (e.key === 'ArrowLeft') { step(-1); e.preventDefault(); }
      else if (e.key === 'ArrowRight') { step(1); e.preventDefault(); }
      else if (e.key === ' ') { S.playing ? stop() : play(); e.preventDefault(); }
    });
    $('btnTheme').addEventListener('click', function () {
      var next = $('app').dataset.theme === 'dark' ? 'light' : 'dark';
      $('app').dataset.theme = next; document.documentElement.dataset.theme = next;
    });
  }
  function play() {
    S.playing = true; $('btnPlay').textContent = '⏸'; S.last = performance.now();
    if (S.t >= S.clip.dur - 1e-6) S.t = 0;
    (function tick(now) {
      if (!S.playing) return;
      S.t += (now - S.last) / 1000; S.last = now;
      if (S.t >= S.clip.dur) S.t = 0;
      S.t = PV.snap(S.t, S.fps); update(); S.raf = requestAnimationFrame(tick);
    })(S.last);
  }
  function stop() { S.playing = false; cancelAnimationFrame(S.raf); $('btnPlay').textContent = '▶'; }

  function boot() {
    $('loading').hidden = false; $('error').hidden = true; $('main').hidden = true;
    var fail = S.failOnce; S.failOnce = false;
    API.loadClip({ fail: fail }).then(function (res) {
      $('loading').hidden = true;
      if (!res.ok) { $('error').hidden = false; $('errText').textContent = res.error.message + ' (' + res.error.code + ')'; return; }
      S.clip = res.data.clip; $('main').hidden = false;
      if (!S.wired) { wire(); S.wired = true; }
      buildTimeline(); update();
    });
  }
  $('btnRetry').addEventListener('click', boot);
  S.failOnce = /[?&]fail=1/.test(location.search); // ?fail=1 demos the error state; retry loads normally
  boot();
})();
