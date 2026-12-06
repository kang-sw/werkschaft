/* app.js — Wave 2 view-only behaviours layered on the production Rig Studio shell DOM.
 * Reads everything through window.MockRigApi (mock-api.js). No cue CRUD / property forms exist by design.
 * Sections: deck · timeline (Mount A) · Active Now (Mount B) · onion + popovers (Mount C) · shell chrome · Mount Map. */
(function () {
  'use strict';
  var API = window.MockRigApi, P = API.Preview;
  var $ = function (id) { return document.getElementById(id); };
  var S = { clip: null, clips: [], t: 0.6, fps: 30, sel: null, selEff: null, pulse: null, playing: false, raf: 0, last: 0,
    compact: false, scope: 'all', filter: '', anFilter: 'all', onion: { on: false, n: 1, stride: 6 }, mm: false };
  var toastTimer = 0, pulseTimer = 0, lane = {};

  function f2(x) { return x.toFixed(2); }
  function at(x) { return '@' + f2(x) + 's'; }
  function cue(id) { return S.clip.cues.filter(function (c) { return c.id === id; })[0]; }
  function laneOf(c) { return lane[c.lane]; }
  function node(tag, cls, txt) { var n = document.createElement(tag); if (cls) n.className = cls; if (txt != null) n.textContent = txt; return n; }
  function toast(msg) {
    var n = $('toast'); n.textContent = msg; n.classList.add('rs-show');
    clearTimeout(toastTimer); toastTimer = setTimeout(function () { n.classList.remove('rs-show'); }, 1900);
  }

  // ── Pane ① deck (production: S.author.renderDeck) ──
  function renderDeck() {
    var rs = $('railScroll'); rs.textContent = '';
    [['clip/v2', 'v2'], ['legacy · read-only', 'v1']].forEach(function (g) {
      var items = S.clips.filter(function (c) { return c.fmt === g[1]; });
      var sec = node('div', 'rs-deck-sec'), h = node('div', 'rs-deck-sec-h'); h.appendChild(node('span', '', g[0])); h.appendChild(node('span', 'rs-deck-pill', String(items.length))); sec.appendChild(h);
      items.forEach(function (c) {
        var b = node('button', 'rs-deck-item' + (c.sel ? ' rs-sel' : '')), body = node('span', 'rs-deck-item-body'), row = node('span', 'rs-deck-item-row');
        b.type = 'button'; row.appendChild(node('span', 'rs-deck-name', c.key)); row.appendChild(node('span', 'rs-fmt rs-fmt-' + c.fmt, c.fmt));
        body.appendChild(row); body.appendChild(node('span', 'rs-deck-sub', c.sub)); b.appendChild(body);
        b.addEventListener('click', function () { toast(c.fmt === 'v2' ? 'mockup: desk_reach_laptop 클립만 로드됩니다' : 'v1 클립은 읽기 전용 · Convert 필요'); });
        sec.appendChild(b);
      });
      rs.appendChild(sec);
    });
  }

  // ── Mount A: timeline ──
  function matches(c) {
    var q = S.filter.trim().toLowerCase(); if (!q) return true;
    return (c.label + ' ' + c.lane + ' ' + laneOf(c).label + ' ' + (c.osc || '')).toLowerCase().indexOf(q) >= 0;
  }
  function cueTip(c) {
    var d = c.dur > 0 ? ' → ' + at(c.end) + ' · dur ' + f2(c.dur) + 's' : ' · 유지 → ' + at(c.end);
    return '<b></b><br><span class="m">' + laneOf(c).label + ' · at ' + at(c.at).slice(1) + d + (c.osc ? ' · osc ' + c.osc : '') + (c.lock ? ' · IK 잠금' : '') + '</span>';
  }
  var tip;
  function showTip(e, c) {
    if (!tip) { tip = node('div', 'w2-tip'); document.body.appendChild(tip); }
    tip.innerHTML = cueTip(c); tip.querySelector('b').textContent = c.label; tip.hidden = false;
    var x = Math.min(e.clientX + 12, window.innerWidth - tip.offsetWidth - 8), y = e.clientY - tip.offsetHeight - 12;
    tip.style.left = Math.max(8, x) + 'px'; tip.style.top = (y < 8 ? e.clientY + 18 : y) + 'px';
  }
  function hideTip() { if (tip) tip.hidden = true; }
  function pct(t) { return (t / S.clip.dur * 100) + '%'; }
  function clickCue(c, ev) {
    ev.stopPropagation(); S.t = P.snap(c.at, S.fps); select(c, true); update(); toast(at(c.at) + '로 이동 · ' + c.label);
  }
  function buildTimeline() {
    var clip = S.clip, rl = $('ruler'), ln = $('lane'), labs = $('w2Labels'), lanes = $('w2Lanes'), wr = $('w2Ruler');
    [rl, ln, labs, lanes, wr].forEach(function (n) { n.textContent = ''; });
    for (var q = 0; q <= clip.dur + 1e-6; q += 0.25) {
      var s = node('span', 'rs-tick', f2(q) + 's'); s.style.left = pct(q); rl.appendChild(s);
      var s2 = node('span', '', f2(q)); s2.style.left = pct(q); wr.appendChild(s2);
    }
    // compact production track: one chip per distinct `at` (production .rs-kfc strip)
    var groups = {};
    clip.cues.forEach(function (c) { (groups[c.at] = groups[c.at] || []).push(c); });
    Object.keys(groups).forEach(function (k) {
      var g = groups[k], b = node('button', 'rs-kfc w2-c', g.length > 1 ? '◆' + g.length : '◆');
      b.type = 'button'; b.style.left = pct(+k); b.dataset.at = k;
      b.title = g.map(function (c) { return c.label; }).join(' · ');
      b.addEventListener('click', function (e) { e.stopPropagation(); S.t = P.snap(+k, S.fps); update(); toast(at(+k) + '로 이동'); });
      ln.appendChild(b);
    });
    // expanded 8-lane grid
    clip.lanes.forEach(function (l) {
      lane[l.id] = l;
      var lab = node('div', 'w2-lab', l.label); lab.dataset.laneId = l.id; lab.style.setProperty('--chc', l.color); labs.appendChild(lab);
      var row = node('div', 'w2-lane'); row.dataset.lane = l.id; row.dataset.laneId = l.id; row.style.setProperty('--chc', l.color);
      clip.cues.filter(function (c) { return c.lane === l.id; }).forEach(function (c) {
        if (!c.span) { var h = node('span', 'w2-hold'); h.dataset.cue = c.id; h.style.left = pct(c.at); h.style.width = ((c.end - c.at) / clip.dur * 100) + '%'; row.appendChild(h); }
        var el;
        if (c.span) { el = node('button', 'w2-cue w2-span' + (c.osc ? ' osc' : '') + (c.lock ? ' lock' : ''), c.label); el.style.width = ((c.end - c.at) / clip.dur * 100) + '%'; }
        else el = node('button', 'w2-cue w2-dia');
        el.type = 'button'; el.dataset.cue = c.id; el.style.left = pct(c.at);
        el.setAttribute('aria-label', c.label + ' ' + at(c.at));
        el.addEventListener('click', function (e) { clickCue(c, e); });
        el.addEventListener('pointermove', function (e) { showTip(e, c); });
        el.addEventListener('pointerleave', hideTip);
        el.addEventListener('focus', function () { var r = el.getBoundingClientRect(); showTip({ clientX: r.left, clientY: r.top }, c); });
        el.addEventListener('blur', hideTip);
        row.appendChild(el);
      });
      lanes.appendChild(row);
    });
  }
  function drawTimeline(act) {
    var f = S.t / S.clip.dur;
    $('playhead').style.left = 'calc(44px + (100% - 88px) * ' + f + ')'; $('playhead').style.marginLeft = '-1px';
    $('w2Playhead').style.setProperty('--f', f);
    $('w2Flag').textContent = at(S.t) + ' · f' + P.frameOf(S.t, S.fps);
    $('tlTime').innerHTML = '<b>' + f2(S.t) + '</b> / ' + f2(S.clip.dur) + 's';
    var on = {}; act.items.forEach(function (i) { on[i.cue.id] = 1; });
    document.querySelectorAll('.w2-cue, .w2-hold').forEach(function (n) {
      var c = cue(n.dataset.cue);
      n.classList.toggle('act', !!on[c.id]); n.classList.toggle('sel', n.classList.contains('w2-cue') && c.id === S.sel); n.classList.toggle('dim', !matches(c));
    });
    var laneOn = {}; act.items.forEach(function (i) { laneOn[i.cue.lane] = 1; }); if (S.sel && cue(S.sel)) laneOn[cue(S.sel).lane] = 1;
    document.querySelectorAll('#w2Grid [data-lane-id]').forEach(function (n) { n.classList.toggle('w2-off', S.scope === 'active' && !laneOn[n.dataset.laneId]); });
    document.querySelectorAll('#lane .rs-kfc').forEach(function (n) { n.classList.toggle('rs-sel', S.sel && cue(S.sel) && String(cue(S.sel).at) === n.dataset.at); });
    document.querySelectorAll('#w2Snap [data-fps]').forEach(function (b) { b.setAttribute('aria-pressed', String(+b.dataset.fps === S.fps)); });
  }
  function setCompact(on) { // opt-in 1-row summary fallback; multi-row lanes are the default
    S.compact = on;
    $('track').hidden = !on; $('w2Timeline').hidden = on; $('drawerV2Body').hidden = !on;
    $('btnCompact').setAttribute('aria-pressed', String(on)); $('btnCompact').querySelector('.rs-lbl').textContent = on ? '레인' : '컴팩트';
    $('btnCompact').title = on ? '멀티 행 레인으로 돌아가기' : '1행 요약 트랙으로 접기 (선택 사항)';
    $('btnLaneScope').hidden = on; $('drawerTrackWrap').classList.toggle('w2-compact', on);
    if (S.mm) setTimeout(mmDraw, 50);
  }
  function setScope(s) {
    S.scope = s; $('btnLaneScope').setAttribute('aria-pressed', String(s === 'active'));
    $('laneScopeLbl').textContent = s === 'active' ? '활성 레인만' : '전체 8레인';
    $('w2Grid').classList.toggle('w2-scope-active', s === 'active');
  }
  function seekFrom(e, el) { var r = el.getBoundingClientRect(); S.t = P.snap((e.clientX - r.left) / r.width * S.clip.dur, S.fps); update(); }

  // ── Selection + Mount B: Active Now ──
  function select(c, pulse) {
    S.sel = c ? c.id : null; S.selEff = c && c.eff ? c.eff : null;
    if (pulse && S.selEff) { S.pulse = S.selEff; clearTimeout(pulseTimer); pulseTimer = setTimeout(function () { S.pulse = null; update(); }, 1900); }
  }
  function diag(it) {
    var c = it.cue;
    switch (it.kind) {
      case 'editable': return '키 시점 · 3D 핸들로 편집 가능';
      case 'inherited': return at(it.from) + '에서 유지 중 · 클릭 → 소유 큐로 이동';
      case 'dur': return 'dur 구간 진행 중 (u=' + f2(it.u) + ') · 시작점 ' + at(it.from) + '에서 편집';
      case 'lock': return 'IK 잠금 — FK로 덮어쓰면 해제됩니다';
      case 'osc': return 'osc 수식이 구동 중 (읽기 전용) · ' + c.osc;
      case 'overridden': return 'osc「' + it.by.label + '」가 소유 → 이 큐는 가려짐';
      default: return 'JSON 큐 · 3D 핸들 없음 — Studio Agent가 편집';
    }
  }
  var KLAB = { editable: '편집 가능', inherited: '유지', dur: 'dur', lock: '잠금', osc: 'osc', overridden: '가려짐', json: 'JSON', none: '큐 없음' };
  function jumpToCue(c) { // read-only: highlight + move playhead to owning cue (never edits)
    S.t = P.snap(c.at, S.fps); select(c, true);
    if (S.compact) setCompact(false);
    update();
    var n = document.querySelector('.w2-cue[data-cue="' + c.id + '"]'); if (n && n.scrollIntoView) n.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    toast('소유 큐: ' + c.label + ' · ' + at(c.at));
  }
  function drawActive(act) {
    $('w2AnTime').textContent = at(S.t) + ' · f' + P.frameOf(S.t, S.fps) + ' · ' + S.fps + 'fps';
    var sm = act.summary, why = $('w2Why'); why.className = 'w2-why ' + sm.kind; why.textContent = '';
    var ic = node('span', '', sm.kind === 'ok' ? '✔' : sm.kind === 'none' || sm.kind === 'empty' ? 'ⓘ' : '⚠'), tx = node('span');
    if (sm.kind === 'ok') tx.innerHTML = '<b>IK 키 시점입니다.</b> 3D 핸들을 드래그해 바로 포징할 수 있어요.';
    else if (sm.kind === 'lock') { tx.innerHTML = '<b>IK/FK 편집 불가 — 잠금.</b> 큐 <button type="button"></button>가 이 구간을 소유합니다.'; tx.querySelector('button').textContent = sm.it.cue.label; tx.querySelector('button').addEventListener('click', function () { jumpToCue(sm.it.cue); }); }
    else if (sm.kind === 'osc') { tx.innerHTML = '<b>osc가 채널을 구동 중.</b> <button type="button"></button> 구간에서는 핸들 편집이 막힙니다.'; tx.querySelector('button').textContent = sm.it.cue.label; tx.querySelector('button').addEventListener('click', function () { jumpToCue(sm.it.cue); }); }
    else if (sm.kind === 'none') { tx.innerHTML = '<b>이 프레임엔 IK 키가 없어 핸들이 잠겨 있습니다.</b> 시작점 <button type="button"></button>에서 편집하세요.'; tx.querySelector('button').textContent = at(sm.from); tx.querySelector('button').addEventListener('click', function () { S.t = P.snap(sm.from, S.fps); update(); }); }
    else tx.innerHTML = '<b>활성 IK 큐 없음.</b> Studio Agent에게 IK 키 추가를 요청하세요.';
    why.appendChild(ic); why.appendChild(tx);

    var own = $('w2Own'); own.textContent = '';
    Object.keys(act.own).forEach(function (k) {
      var it = act.own[k], lab = { rHand: 'R손', lHand: 'L손', lFoot: 'L발', hips: '골반', gaze: '시선' }[k];
      var b = node('button', 'w2-chip ' + (it ? it.kind : 'none') + (S.selEff === k ? ' sel' : '')); b.type = 'button';
      b.appendChild(node('i')); b.appendChild(node('span', '', lab + ' · ' + KLAB[it ? it.kind : 'none']));
      b.addEventListener('click', function () { if (it) jumpToCue(it.cue); else toast(lab + ': 이 프레임엔 활성 큐 없음'); });
      own.appendChild(b);
    });
    var list = $('w2AnList'); list.textContent = '';
    var items = act.items.filter(function (i) { return S.anFilter === 'all' || i.cue.lane === 'ik' || i.cue.lane === 'osc' || i.cue.lane === 'look'; });
    if (!items.length) list.appendChild(node('div', 'rs-insp-empty', '표시할 활성 큐 없음'));
    items.forEach(function (it) {
      var c = it.cue, b = node('button', 'w2-row' + (c.id === S.sel ? ' sel' : '')); b.type = 'button'; b.style.setProperty('--chc', laneOf(c).color);
      var r1 = node('span', 'w2-r1'); r1.appendChild(node('span', 'dot')); r1.appendChild(node('span', 'ln', c.lane)); r1.appendChild(node('span', 'lb', c.label)); r1.appendChild(node('span', 'at', at(c.at)));
      var r2 = node('span', 'w2-r2'); r2.appendChild(node('span', 'k ' + it.kind, KLAB[it.kind])); r2.appendChild(document.createTextNode(diag(it)));
      b.appendChild(r1); b.appendChild(r2); b.addEventListener('click', function () { jumpToCue(c); }); list.appendChild(b);
    });
    // Selection card (read-only text, no inputs)
    var sc = S.sel ? cue(S.sel) : null;
    $('w2SelBadge').textContent = sc ? '읽기 전용' : '—'; $('w2SelBadge').className = 'rs-lock-badge' + (sc && sc.lock ? ' rs-locked' : '');
    $('w2SelText').textContent = sc ? laneOf(sc).label + ' · ' + sc.label + ' · at ' + f2(sc.at) + 's' + (sc.span ? ' · dur ' + f2(sc.dur) + 's' : '') : '핸들 또는 큐를 선택하세요';
    $('stripIdentity').textContent = sc ? (sc.eff ? ({ rHand: 'R손', lHand: 'L손', lFoot: 'L발', hips: '골반', gaze: '시선' }[sc.eff]) + ' · ' + sc.lane.toUpperCase() : sc.label) : 'R손 · IK';
    $('vpHint').textContent = sm.kind === 'ok' ? '3D 핸들을 잡아 포징 (K로 키 기록)' : sm.kind === 'none' ? 'IK 키 없음 — Inspector에서 시작점으로 이동' : sm.kind === 'lock' ? 'IK 잠금 구간 — 핸들 편집 불가' : sm.kind === 'osc' ? 'osc 구동 구간 — 핸들 편집 불가' : 'IK 큐 없음';
  }

  function update() {
    var act = P.activeAt(S.t, S.fps);
    drawTimeline(act); drawActive(act);
    var chips = $('inspBody'); chips.textContent = '';
    var cs = node('div', 'rs-chips'); act.items.slice(0, 6).forEach(function (i) { cs.appendChild(node('span', '', i.cue.lane + ' · ' + i.cue.label)); }); chips.appendChild(cs);
    window.W2Stage.render($('studioCanvas'), { t: S.t, fps: S.fps, onion: S.onion, active: act, selEffector: S.selEff, selCue: S.sel, pulse: S.pulse });
  }

  // ── Mount C: onion + popovers (shared #studioPopLayer) ──
  var openPop = null;
  function closePop() { if (openPop) { openPop.pop.hidden = true; openPop.btn.setAttribute('aria-expanded', 'false'); openPop.btn.classList.remove('rs-open'); openPop = null; } }
  function togglePop(btn) {
    var pop = $(btn.dataset.pop), was = openPop && openPop.pop === pop; closePop(); if (was) return;
    pop.hidden = false; var r = btn.getBoundingClientRect();
    pop.style.top = (r.bottom + 6) + 'px'; pop.style.left = Math.max(8, Math.min(r.left, window.innerWidth - pop.offsetWidth - 8)) + 'px';
    btn.setAttribute('aria-expanded', 'true'); btn.classList.add('rs-open'); openPop = { pop: pop, btn: btn };
  }
  function syncOnion() {
    var o = S.onion;
    $('btnOnion').setAttribute('aria-pressed', String(o.on)); $('onionSwitch').setAttribute('aria-checked', String(o.on));
    document.querySelectorAll('#onionN [data-n]').forEach(function (b) { b.setAttribute('aria-pressed', String(+b.dataset.n === o.n)); });
    document.querySelectorAll('#onionStride [data-s]').forEach(function (b) { b.setAttribute('aria-pressed', String(+b.dataset.s === o.stride)); });
    $('w2OnionLegend').hidden = !o.on;
  }

  // ── Shell chrome + wiring ──
  function wire() {
    document.querySelectorAll('[data-pop]').forEach(function (b) { b.addEventListener('click', function (e) { e.stopPropagation(); togglePop(b); }); });
    document.addEventListener('click', function (e) { if (openPop && !openPop.pop.contains(e.target)) closePop(); });
    document.addEventListener('keydown', function (e) { if (e.key === 'Escape') closePop(); });
    function group(id, attr, cb) {
      $(id).addEventListener('click', function (e) { var b = e.target.closest('[' + attr + ']'); if (b) cb(b); });
    }
    function pressed(id, attr, v) { document.querySelectorAll('#' + id + ' [' + attr + ']').forEach(function (b) { b.setAttribute('aria-pressed', String(b.getAttribute(attr) === v)); }); }
    group('segXformMode', 'data-xform-mode', function (b) { pressed('segXformMode', 'data-xform-mode', b.dataset.xformMode); });
    group('stripXform', 'data-strip-mode', function (b) { pressed('stripXform', 'data-strip-mode', b.dataset.stripMode); });
    group('stripSlot', 'data-strip-slot', function (b) { pressed('stripSlot', 'data-strip-slot', b.dataset.stripSlot); });
    $('btnXformSpace').addEventListener('click', function () { var b = $('btnXformSpace'); b.textContent = b.textContent === 'Local' ? 'World' : 'Local'; });
    var sw = [['btnStudioBackdrop', ['', '#2a3a2e', '#1f2a44', '#3a2a3a']], ['btnCamMenu', null]];
    var bi = 0; $('btnStudioBackdrop').addEventListener('click', function () { bi = (bi + 1) % sw[0][1].length; var v = sw[0][1][bi]; $('btnStudioBackdrop').style.setProperty('--rsa-backdrop', v || 'var(--rs-stage-bg)'); $('vp').style.background = v || ''; });
    ['btnQuadCapture', 'btnQuadCaptureMenu', 'btnStudioMarkup', 'btnPipToggle', 'btnLoop', 'btnSpeed', 'btnDrawerMore', 'btnNewV2Clip', 'vrmDropZone', 'packPill', 'btnSave', 'studioAmbient'].forEach(function (id) {
      var n = $(id); if (n) n.addEventListener('click', function () { toast('production control — mockup stand-in'); });
    });
    $('btnThemeToggle').addEventListener('click', function () {
      var nx = $('studioApp').dataset.theme === 'dark' ? 'light' : 'dark'; $('studioApp').dataset.theme = nx; document.documentElement.dataset.theme = nx;
      $('btnThemeToggle').setAttribute('aria-pressed', String(nx === 'light'));
    });
    function inspector(open) { $('studioInspectorPane').hidden = !open; $('btnInspectorToggle').setAttribute('aria-expanded', String(open)); if (S.mm) setTimeout(mmDraw, 50); }
    $('btnInspectorToggle').addEventListener('click', function () { inspector($('studioInspectorPane').hidden); });
    $('btnInspectorClose').addEventListener('click', function () { inspector(false); });
    function chat(open) { $('studioApp').classList.toggle('rsa-chat-collapsed', !open); $('studioChatToggle').setAttribute('aria-pressed', String(open)); $('studioChatToggle').classList.toggle('rs-on', open); if (S.mm) setTimeout(mmDraw, 50); }
    $('studioChatToggle').addEventListener('click', function () { chat($('studioApp').classList.contains('rsa-chat-collapsed')); });
    $('studioChatCollapse').addEventListener('click', function () { chat(false); });
    group('drawerTabs', 'data-drawer-tab', function (b) {
      document.querySelectorAll('#drawerTabs button').forEach(function (x) { var on = x === b; x.classList.toggle('rs-on', on); x.setAttribute('aria-selected', String(on)); });
      if (b.dataset.drawerTab !== 'timeline') toast('mockup: Timeline 탭만 Wave 2 대상');
    });

    // Mount A
    $('btnCompact').addEventListener('click', function () { setCompact(!S.compact); });
    $('btnLaneScope').addEventListener('click', function () { setScope(S.scope === 'all' ? 'active' : 'all'); update(); });
    group('w2Snap', 'data-fps', function (b) { S.fps = +b.dataset.fps; S.t = P.snap(S.t, S.fps); update(); });
    $('w2Filter').addEventListener('input', function (e) { S.filter = e.target.value; update(); });
    var drag = null;
    function bind(el, rectEl) {
      el.addEventListener('pointerdown', function (e) { if (e.target.closest('.w2-cue, .rs-kfc')) return; drag = rectEl; el.setPointerCapture(e.pointerId); stop(); seekFrom(e, rectEl); });
      el.addEventListener('pointermove', function (e) { if (drag === rectEl) seekFrom(e, rectEl); });
      el.addEventListener('pointerup', function () { drag = null; }); el.addEventListener('pointercancel', function () { drag = null; });
    }
    bind($('w2Area'), $('w2Lanes')); bind($('track'), $('lane'));

    // Mount C
    $('btnOnion').addEventListener('click', function () { S.onion.on = !S.onion.on; syncOnion(); update(); });
    $('onionSwitch').addEventListener('click', function () { S.onion.on = !S.onion.on; syncOnion(); update(); });
    group('onionN', 'data-n', function (b) { S.onion.n = +b.dataset.n; S.onion.on = true; syncOnion(); update(); });
    group('onionStride', 'data-s', function (b) { S.onion.stride = +b.dataset.s; S.onion.on = true; syncOnion(); update(); });
    // Mount B
    group('w2AnFilter', 'data-f', function (b) { S.anFilter = b.dataset.f; pressed('w2AnFilter', 'data-f', b.dataset.f); update(); });
    // stage handle click -> Active Now owner
    $('studioCanvas').addEventListener('click', function (e) {
      var h = e.target.closest('.st-hdl'); if (!h) return;
      var it = P.activeAt(S.t, S.fps).own[h.dataset.eff];
      if (it) { select(it.cue, true); update(); toast(diag(it)); } else toast('이 프레임에는 해당 핸들의 활성 큐가 없습니다');
    });
    // transport
    $('btnPlay').addEventListener('click', function () { S.playing ? stop() : play(); });
    document.addEventListener('keydown', function (e) {
      if (e.target.matches('input')) return;
      var fps = S.fps || 30;
      if (e.key === 'ArrowLeft') { stop(); S.t = P.snap(S.t - 1 / fps, S.fps); update(); e.preventDefault(); }
      else if (e.key === 'ArrowRight') { stop(); S.t = P.snap(S.t + 1 / fps, S.fps); update(); e.preventDefault(); }
      else if (e.key === ' ') { S.playing ? stop() : play(); e.preventDefault(); }
    });
    $('btnMountMap').addEventListener('click', function () { S.mm = !S.mm; $('btnMountMap').setAttribute('aria-pressed', String(S.mm)); mmDraw(); });
    window.addEventListener('resize', function () { if (S.mm) mmDraw(); });
    syncOnion();
  }
  function play() {
    S.playing = true; $('btnPlay').textContent = '⏸'; S.last = performance.now();
    if (S.t >= S.clip.dur - 1e-6) S.t = 0;
    (function tick(now) {
      if (!S.playing) return;
      S.t += (now - S.last) / 1000; S.last = now; if (S.t >= S.clip.dur) S.t = 0;
      S.t = P.snap(S.t, S.fps); update(); S.raf = requestAnimationFrame(tick);
    })(S.last);
  }
  function stop() { S.playing = false; cancelAnimationFrame(S.raf); $('btnPlay').textContent = '▶'; }

  // ── Mount Map (default OFF): dashed outlines + real DOM/CSS insertion callouts ──
  var MM = [
    { sel: function () { return $('drawerTrackWrap'); }, color: '#fb923c', pos: 'above',
      t: 'A · Bottom Drawer — #drawerTrackWrap',
      l: ['companion-rig-studio.tmpl L204: section#studioDrawer.rs-drawer > .rs-drawer-body > .rs-track-wrap#drawerTrackWrap', '#drawerTrackWrap 이 1행 트랙 + 하단 빈 공간을 대체: 기존 #studioDrawer 높이(232px) 안에 기본값으로 멀티 행 레인 타임라인(ruler + 8 lanes + 연속 playhead) 배치', '선택 사항: #btnCompact(.rs-drawer-bar, ⋯ 왼쪽)로 1행 컴팩트 트랙 fallback · #btnLaneScope 칩으로 전체 8레인 ⇄ 활성 레인만', 'CSS: .rs-drawer 높이 불변 · wave2.css .w2-*'] },
    { sel: function () { return $('btnCompact'); }, color: '#fb923c', pos: 'above-left', t: null },
    { sel: function () { return $('w2ActiveNow'); }, color: '#22d3ee', pos: 'left',
      t: 'B · Inspector — #studioInspectorProperties',
      l: ['tmpl L175: aside#studioInspectorPane > .rs-inspector-scroll > section.rs-inspector-properties#studioInspectorProperties', '기존 .rs-insp-sec 카드들 뒤에 section.rs-insp-sec 하나 추가 (읽기 전용, 입력 폼 없음)', 'CSS: layout.css .rs-insp-sec/.rs-sec-t/.rs-lock-badge 재사용'] },
    { sel: function () { return $('w2OnionGroup'); }, color: '#f472b6', pos: 'below',
      t: 'C · Viewport toolbar — #studioViewportToolbar',
      l: ['tmpl L102: div.rs-vp-bar#studioViewportToolbar — #btnViewMenu 뒤 .rs-grow 다음, #btnStudioBackdrop 앞에 삽입', '.rsa-capture-split 패턴(버튼 + .rs-chev-btn) 재사용 · 옵션 팝오버는 #studioPopLayer 에 .rs-pop 으로 추가', 'ghost 렌더는 stage 모듈(dashboard-companion-rig-studio-stage.js) 표시 전용 오버레이'] }
  ];
  function mmDraw() {
    var L = $('mmLayer'); L.textContent = ''; if (!S.mm) return;
    MM.forEach(function (m) {
      var el = m.sel(); if (!el || el.offsetParent === null && el.getClientRects().length === 0) return;
      var r = el.getBoundingClientRect(); if (!r.width) return;
      var box = node('div', 'w2-mm-box'); box.style.cssText = '--mm:' + m.color + ';left:' + (r.left - 3) + 'px;top:' + (r.top - 3) + 'px;width:' + (r.width + 6) + 'px;height:' + (r.height + 6) + 'px';
      L.appendChild(box);
      if (!m.t) return;
      var tag = node('div', 'w2-mm-tag'); tag.style.setProperty('--mm', m.color); tag.appendChild(node('b', '', m.t));
      m.l.forEach(function (s) { tag.appendChild(node('span', '', s)); }); L.appendChild(tag);
      var w = tag.offsetWidth, h = tag.offsetHeight, x, y;
      if (m.pos === 'above') { x = r.left; y = r.top - h - 8; }
      else if (m.pos === 'left') { x = r.left - w - 10; y = r.top + 40; }
      else { x = r.right - w; y = r.bottom + 10; }
      tag.style.left = Math.max(8, Math.min(x, window.innerWidth - w - 8)) + 'px'; tag.style.top = Math.max(8, y) + 'px';
    });
  }

  function boot(fail) {
    toast('클립 로딩…');
    API.loadClip({ fail: fail }).then(function (res) {
      if (!res.ok) { toast(res.error.message + ' (' + res.error.code + ') — 재시도'); setTimeout(function () { boot(false); }, 1300); return; }
      S.clip = res.data.clip; S.clips = res.data.clips;
      renderDeck(); buildTimeline(); setCompact(false); setScope('all'); S.sel = null; update();
    });
  }
  wire();
  boot(/[?&]fail=1/.test(location.search));
  // Optional deep-link for reviewers: ?view=lanes,onion,mm,light,t=1.1 (all default OFF without it)
  (function () {
    var m = /[?&]view=([^&]*)/.exec(location.search); if (!m) return;
    setTimeout(function () {
      m[1].split(',').forEach(function (v) {
        if (v === 'notrans') { var st = document.createElement('style'); st.textContent = '*{transition:none!important}'; document.head.appendChild(st); }
        else if (v === 'compact') setCompact(true);
        else if (v === 'active') setScope('active');
        else if (v === 'onion') { S.onion.on = true; syncOnion(); }
        else if (v === 'mm') $('btnMountMap').click();
        else if (v === 'light') $('btnThemeToggle').click();
        else if (v === 'pop') togglePop($('btnOnionMenu'));
        else if (v.indexOf('t=') === 0) S.t = P.snap(parseFloat(v.slice(2)), S.fps);
      });
      update(); if (S.mm) setTimeout(mmDraw, 250);
    }, 400);
  })();
})();
