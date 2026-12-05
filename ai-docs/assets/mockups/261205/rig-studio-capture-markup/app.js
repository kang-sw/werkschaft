(function () {
  'use strict';
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  var NS = 'http://www.w3.org/2000/svg';
  var app = $('#app'), body = $('#body');
  var S = {
    clip: 'coffee', clips: [], keys: [], dur: 3.35, t: 1.14, playing: false, loop: true, speed: 1,
    mode: 'timeline', vmode: 'chips', sel: null, bone: 'RightHand', rot: {}, autokey: true, tool: 'rot',
    space: 'local', cam: 'full', insp: false, ai: true, lib: false, staged: null, undo: [], redo: [],
    o: { grid: true, bones: false, pip: false }, prop: 'laptop', slot: 280,
    giz: { ik: true, pole: true, look: true, prop: true }, clipObj: null
  };
  var API = window.MockApi;

  /* ---------- skeleton: 55 joints ---------- */
  var J = {}, order = [];
  function add(n, x, y) { J[n] = [x, y]; order.push(n); }
  add('Hips', 300, 215); add('Spine', 300, 188); add('Chest', 300, 162); add('UpperChest', 300, 146);
  add('Neck', 300, 126); add('Head', 300, 100); add('Jaw', 300, 112); add('LeftEye', 291, 94); add('RightEye', 309, 94);
  [['Left', -1], ['Right', 1]].forEach(function (p) {
    var s = p[0], d = p[1], X = function (v) { return 300 + d * v; };
    add(s + 'Shoulder', X(18), 140); add(s + 'UpperArm', X(36), 150); add(s + 'LowerArm', X(48), 192);
    add(s + 'Hand', X(28), 232);
    add(s + 'UpperLeg', X(16), 225); add(s + 'LowerLeg', X(18), 298); add(s + 'Foot', X(20), 358); add(s + 'Toes', X(28), 372);
    ['Thumb', 'Index', 'Middle', 'Ring', 'Little'].forEach(function (f, i) {
      for (var k = 1; k <= 3; k++) add(s + f + k, X(28 + (i - 2) * 4 + (i === 0 ? -d * 3 : 0)) , 232 + 5 * k);
    });
  });
  function el(tag, attrs, parent) {
    var e = document.createElementNS(NS, tag);
    for (var k in attrs) e.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(e);
    return e;
  }
  function line(a, b, parent) { return el('line', { x1: J[a][0], y1: J[a][1], x2: J[b][0], y2: J[b][1], class: 'f-line' }, parent); }

  function buildFig() {
    var fig = $('#fig');
    el('ellipse', { cx: 300, cy: 372, rx: 70, ry: 8, fill: 'rgba(0,0,0,.28)' }, fig);
    ['Left', 'Right'].forEach(function (s) {
      line(s + 'UpperLeg', s + 'LowerLeg', fig); line(s + 'LowerLeg', s + 'Foot', fig); line(s + 'Foot', s + 'Toes', fig);
      line(s + 'Shoulder', s + 'UpperArm', fig); line(s + 'UpperArm', s + 'LowerArm', fig); line(s + 'LowerArm', s + 'Hand', fig);
    });
    el('path', { d: 'M278 136 Q300 128 322 136 L318 205 Q300 232 282 205 Z', class: 'f-body' }, fig);
    el('rect', { x: 294, y: 120, width: 12, height: 14, rx: 4, class: 'f-body' }, fig);
    el('ellipse', { cx: 300, cy: 98, rx: 22, ry: 25, class: 'f-body' }, fig);
    el('circle', { cx: 291, cy: 94, r: 2.2, fill: 'var(--wb-dim)' }, fig); el('circle', { cx: 309, cy: 94, r: 2.2, fill: 'var(--wb-dim)' }, fig);
    ['Left', 'Right'].forEach(function (s) { el('circle', { cx: J[s + 'Hand'][0], cy: J[s + 'Hand'][1] + 4, r: 8, class: 'f-body' }, fig); });
    var pl = el('g', { class: 'p-laptop' }, fig);
    el('path', { d: 'M262 262 L338 262 L346 276 L254 276 Z' }, pl); el('path', { d: 'M268 262 L274 232 L326 232 L332 262 Z' }, pl);
    var pp = el('g', { class: 'p-phone' }, fig);
    el('rect', { x: 352, y: 214, width: 14, height: 26, rx: 3, transform: 'rotate(12 359 227)' }, pp);
  }
  function buildBones() {
    var bg = el('g', { id: 'bones' }, $('#stage'));
    order.slice(0, 55).forEach(function (n) { el('circle', { cx: J[n][0], cy: J[n][1], r: 2.6, class: 'bone' }, bg); });
  }
  function setVis(sel, on) { $$(sel).forEach(function (e) { e.style.display = on ? '' : 'none'; }); }

  var vbs = { full: [0, 0, 600, 400], upper: [210, 70, 180, 120], face: [255, 60, 90, 60], lh: [225, 195, 80, 53], rh: [295, 195, 80, 53] };
  var camNames = { full: '전신', upper: '상반신', face: '얼굴', lh: '왼손', rh: '오른손' };
  var curVB = vbs.full.slice(), vbRaf = 0;
  function setCam(k) {
    S.cam = k; $('#camLbl').textContent = camNames[k];
    var from = curVB.slice(), to = vbs[k], t0 = performance.now();
    cancelAnimationFrame(vbRaf);
    (function step(now) {
      var p = Math.min(1, (now - t0) / 220), e = 1 - Math.pow(1 - p, 3);
      curVB = from.map(function (v, i) { return v + (to[i] - v) * e; });
      $('#stage').setAttribute('viewBox', curVB.join(' '));
      if (p < 1) vbRaf = requestAnimationFrame(step);
    })(t0);
  }
  function buildStage() {
    var st = $('#stage'), g = el('g', {}, st), gx;
    for (var i = -6; i <= 6; i++) {
      el('line', { x1: 300 + i * 40, y1: 372, x2: 300 + i * 110, y2: 420, class: 'f-grid' }, g);
    }
    for (var r = 0; r < 6; r++) el('line', { x1: 40 - r * 28, y1: 372 + r * r * 1.6 + r * 2, x2: 560 + r * 28, y2: 372 + r * r * 1.6 + r * 2, class: 'f-grid' }, g);
    el('line', { x1: 300, y1: 20, x2: 300, y2: 380, class: 'f-cross', 'stroke-dasharray': '2 6' }, st);
    el('use', { href: '#fig' }, st);
    gx = el('g', { class: 'g-ik' }, st);
    ['Left', 'Right'].forEach(function (s) { el('circle', { cx: J[s + 'Hand'][0], cy: J[s + 'Hand'][1] + 4, r: 12 }, gx); });
    gx = el('g', { class: 'g-pole' }, st);
    ['Left', 'Right'].forEach(function (s) { el('circle', { cx: J[s + 'LowerArm'][0] + (s === 'Left' ? -12 : 12), cy: J[s + 'LowerArm'][1], r: 4 }, gx); });
    gx = el('g', { class: 'g-look' }, st);
    el('path', { d: 'M300 94 L300 40' }, gx); el('circle', { cx: 300, cy: 38, r: 6 }, gx);
    gx = el('g', { class: 'g-prop' }, st);
    el('rect', { x: 250, y: 228, width: 100, height: 52, rx: 6 }, gx);
    el('circle', { id: 'hl', r: 9, class: 'insp-hl' }, st);
    hl();
  }
  function hl() { var p = J[S.bone] || J.RightHand, h = $('#hl'); if (h) { h.setAttribute('cx', p[0]); h.setAttribute('cy', p[1]); } }

  /* ---------- helpers ---------- */
  var toastT;
  function toast(m) { var t = $('#toast'); t.textContent = m; t.hidden = false; clearTimeout(toastT); toastT = setTimeout(function () { t.hidden = true; }, 1600); }
  function fmt(n) { return (Math.round(n * 100) / 100).toFixed(2); }
  function setSave(s) { var e = $('#saveSt'); e.dataset.s = s; e.textContent = { ok: '저장됨', busy: '저장 중…', dirty: '변경됨', err: '저장 실패 · 재시도' }[s]; }
  var saveT;
  function dirty() {
    setSave('dirty'); clearTimeout(saveT);
    saveT = setTimeout(function () {
      setSave('busy');
      API.call('keys.save', { id: S.clip, keys: S.keys }).then(function (r) { setSave(r.ok ? 'ok' : 'err'); });
    }, 500);
  }
  function snap() { S.undo.push(JSON.stringify(S.keys)); if (S.undo.length > 30) S.undo.shift(); S.redo = []; }
  function sorted() { S.keys.sort(function (a, b) { return a.t - b.t; }); }
  function selKey() { return S.keys.filter(function (k) { return k.id === S.sel; })[0]; }

  /* ---------- render ---------- */
  function classes() {
    app.classList.toggle('o-grid', S.o.grid); app.classList.toggle('o-bones', S.o.bones);
    app.classList.toggle('o-laptop', S.prop === 'laptop' || S.prop === 'both');
    app.classList.toggle('o-phone', S.prop === 'phone' || S.prop === 'both');
    ['ik', 'pole', 'look', 'prop'].forEach(function (k) { app.classList.toggle('g-' + k, S.giz[k]); });
    app.classList.toggle('show-insp', S.insp); body.classList.toggle('no-chat', !S.ai);
    $('#inspBtn').classList.toggle('on', S.insp); $('#aiBtn').classList.toggle('on', S.ai);
    setVis('#bones', S.o.bones);
    setVis('#fig .p-laptop', S.prop === 'laptop' || S.prop === 'both');
    setVis('#fig .p-phone', S.prop === 'phone' || S.prop === 'both');
    $('#pip').hidden = !S.o.pip;
    var f = $('#frame'); f.style.height = S.slot + 'px'; f.style.width = Math.round(S.slot * 0.75) + 'px';
    $$('#popLayer .sw[data-k]').forEach(function (b) { var v = !!S.o[b.dataset.k]; b.classList.toggle('on', v); b.setAttribute('aria-checked', v); });
    $$('#gizChips .chip').forEach(function (b) { b.classList.toggle('on', S.giz[b.dataset.k]); });
    $$('#propSeg button').forEach(function (b) { b.classList.toggle('on', b.dataset.v === S.prop); });
    $$('#slotSeg button').forEach(function (b) { b.classList.toggle('on', +b.dataset.v === S.slot); });
    $$('.vp-bar [data-act=tool]').forEach(function (b) { b.classList.toggle('on', b.dataset.v === S.tool); });
    $('#spaceBtn').textContent = S.space === 'local' ? '로컬' : '월드';
    $('#speedBtn').textContent = S.speed.toFixed(1) + '× ▾';
    var c = S.clipObj || {}, lk = !!c.locked;
    $('#lockBtn').classList.toggle('on', lk); $('#addKeyBtn').disabled = lk; $('#addKeyBtn').style.opacity = lk ? .45 : 1;
    var lb = $('#lockBadge'); lb.innerHTML = '<svg class="ic" viewBox="0 0 14 14"><rect x="2.5" y="6" width="9" height="6" rx="1.5"/><path d="' + (lk ? 'M4.5 6V4.5a2.5 2.5 0 015 0V6' : 'M4.5 6V4.5a2.5 2.5 0 014.8-1') + '"/></svg>' + (lk ? '잠김' : '열림'); lb.classList.toggle('locked', lk);
    $('#visItem').textContent = c.hidden ? '공개로 전환' : '비공개로 전환';
    $('#vmodeItem').textContent = S.vmode === 'chips' ? '행 보기로 전환' : '칩 보기로 전환';
    $('#playBtn').textContent = S.playing ? '❚❚' : '▶'; $('#loopBtn').classList.toggle('on', S.loop);
    $$('#modeTabs button').forEach(function (b) { b.classList.toggle('on', b.dataset.mode === S.mode); });
    $('#libCar').textContent = S.lib ? '▾' : '▸'; $('#libList').hidden = !S.lib;
    $('#cHint').textContent = S.staged ? '4분할 첨부됨' : '첨부 없음';
  }
  function renderClips() {
    var h = '';
    S.clips.forEach(function (c) {
      h += '<div class="clip' + (c.id === S.clip ? ' cur' : '') + '" data-id="' + c.id + '"><span class="nm">' + c.name + '</span>' +
        (c.hidden ? '<span class="v">비공개</span>' : '') + '<span class="v">v' + c.v + '</span>' +
        '<button class="ib" data-pop="clip" data-id="' + c.id + '" title="클립 메뉴">⋯</button></div>';
    });
    $('#clipList').innerHTML = h;
  }
  function pct(t) { return (t / S.dur * 100).toFixed(2) + '%'; }
  function renderTimeline() {
    var b = $('#tlBody');
    if (S.mode !== 'timeline') {
      b.innerHTML = '<div class="tl-empty"><b>' + (S.mode === 'calib' ? '캘리브레이션' : '상태 머신') + '</b>이 모드의 본문이 여기에 표시됩니다 (이 목업에서는 생략).</div>';
      return;
    }
    var ticks = '', i;
    for (i = 0; i <= Math.floor(S.dur * 2); i++) ticks += '<div class="tick" style="left:' + pct(i / 2) + '">' + (i / 2).toFixed(1) + '</div>';
    var lanes = '', labs = '';
    if (S.vmode === 'chips') {
      lanes = '<div class="lane">' + S.keys.map(function (k) {
        return '<div class="kf' + (k.id === S.sel ? ' sel' : '') + '" data-k="' + k.id + '" style="left:' + pct(k.t) + '" title="' + k.n + '">' + fmt(k.t) + 's</div>';
      }).join('') + '</div>';
      labs = '<span>키</span>';
    } else {
      ['머리', '오른손', '소품'].forEach(function (nm, ci) {
        labs += '<span>' + nm + '</span>';
        lanes += '<div class="lane">' + S.keys.filter(function (k) { return k.ch.indexOf(ci) >= 0; }).map(function (k) {
          return '<div class="kf dot' + (k.id === S.sel ? ' sel' : '') + '" data-k="' + k.id + '" style="left:' + pct(k.t) + '" title="' + k.n + ' ' + fmt(k.t) + 's"></div>';
        }).join('') + '</div>';
      });
    }
    b.innerHTML = '<div class="tl-grid"><div class="tl-lab">' + labs + '</div><div class="tl-lanes" id="lanes"><div class="ruler">' + ticks + '</div>' + lanes + '<div class="head" id="head"></div></div></div>';
    head();
  }
  function head() {
    var h = $('#head'); if (h) h.style.left = pct(S.t);
    $('#timeLbl').textContent = fmt(S.t) + ' / ' + fmt(S.dur) + 's';
  }
  function renderBones() {
    var sel = $('#boneSel');
    if (!sel.options.length) order.slice(0, 55).forEach(function (n) { sel.add(new Option(n, n)); });
    sel.value = S.bone;
    var r = S.rot[S.bone] || (S.rot[S.bone] = [0, 0, 0]);
    $('#xyz').innerHTML = ['X', 'Y', 'Z'].map(function (a, i) {
      return '<div class="xr"><b>' + a + '</b><input type="range" min="-180" max="180" value="' + r[i] + '" data-i="' + i + '"><label class="num"><input type="number" value="' + r[i] + '" data-i="' + i + '"></label></div>';
    }).join('');
  }
  function renderKf() {
    var k = selKey();
    $('#kfEmpty').hidden = !!k; $('#kfBody').hidden = !k;
    $('#kfTitle').textContent = k ? '선택 키프레임 (' + fmt(k.t) + 's)' : '선택 키프레임';
    if (k) { $('#kfT').value = fmt(k.t); $('#kfEase').value = k.e; }
    var lk = !!(S.clipObj && S.clipObj.locked);
    $$('#kfBody input, #kfBody select, #kfBody .btn, #kfBody .danger, #xyz input').forEach(function (e) { e.disabled = lk; });
  }
  function all() { classes(); renderTimeline(); renderKf(); }

  /* ---------- data ---------- */
  function loadClip(id) {
    S.clip = id; S.sel = null; S.t = 0; S.playing = false;
    return API.call('clip.get', { id: id }).then(function (r) {
      if (!r.ok) return toast(r.error.message);
      S.clipObj = r.data.clip; S.keys = r.data.keys; S.dur = r.data.clip.dur;
      $('.ctx').textContent = r.data.clip.name + ' · clip/v' + r.data.clip.v;
      renderClips(); all(); head();
    });
  }
  function refreshClips() { return API.call('clip.list').then(function (r) { S.clips = r.data; renderClips(); }); }

  /* ---------- popovers ---------- */
  var openPop = null, openAnchor = null;
  function closePop() {
    if (openPop) openPop.hidden = true;
    if (openAnchor) openAnchor.classList.remove('open');
    openPop = openAnchor = null;
  }
  function showPop(id, anchor) {
    var wasSame = openPop && openPop.id === 'pop-' + id && openAnchor === anchor;
    closePop(); if (wasSame) return;
    var p = $('#pop-' + id); p.hidden = false; anchor.classList.add('open');
    var r = anchor.getBoundingClientRect(), w = p.offsetWidth, h = p.offsetHeight;
    var x = Math.max(8, Math.min(r.left, innerWidth - w - 8));
    var y = r.bottom + 6; if (y + h > innerHeight - 8) y = Math.max(8, r.top - h - 6);
    p.style.left = x + 'px'; p.style.top = y + 'px';
    openPop = p; openAnchor = anchor; openPop.dataset.id = anchor.dataset.id || '';
  }

  /* ---------- actions ---------- */
  var A = {
    undo: function () { if (!S.undo.length) return toast('되돌릴 작업이 없습니다'); S.redo.push(JSON.stringify(S.keys)); S.keys = JSON.parse(S.undo.pop()); all(); dirty(); },
    redo: function () { if (!S.redo.length) return toast('다시 실행할 작업이 없습니다'); S.undo.push(JSON.stringify(S.keys)); S.keys = JSON.parse(S.redo.pop()); all(); dirty(); },
    theme: function () { var l = document.documentElement.dataset.theme !== 'light'; document.documentElement.dataset.theme = l ? 'light' : 'dark'; toast(l ? '라이트 모드' : '다크 모드'); },
    ai: function () { S.ai = !S.ai; classes(); },
    insp: function () { S.insp = !S.insp; classes(); },
    lib: function () { S.lib = !S.lib; classes(); },
    tool: function (e, d) { S.tool = d.v; classes(); },
    space: function () { S.space = S.space === 'local' ? 'world' : 'local'; classes(); },
    cam: function (e, d) { setCam(d.v); closePop(); },
    opt: function (e, d) { S.o[d.k] = !S.o[d.k]; classes(); if (d.flip) closePop(); },
    giz: function (e, d) { S.giz[d.k] = !S.giz[d.k]; classes(); },
    prop: function (e, d) { S.prop = d.v; classes(); },
    slot: function (e, d) { S.slot = +d.v; classes(); },
    speed: function (e, d) { S.speed = +d.v; classes(); closePop(); },
    toast: function (e, d) { toast(d.m); closePop(); },
    play: function () { S.playing = !S.playing; if (S.playing && S.t >= S.dur) S.t = 0; classes(); },
    loop: function () { S.loop = !S.loop; classes(); },
    mode: function (e, d) { S.mode = d.mode; classes(); renderTimeline(); },
    lock: function () { toggleLock(); },
    vis: function () { closePop(); var v = !S.clipObj.hidden; API.call('clip.patch', { id: S.clip, patch: { hidden: v } }).then(function (r) { S.clipObj = r.data; refreshClips(); classes(); toast(v ? '비공개로 전환됨' : '공개로 전환됨'); }); },
    vmode: function () { S.vmode = S.vmode === 'chips' ? 'rows' : 'chips'; closePop(); classes(); renderTimeline(); },
    delClip: function () { closePop(); delClip(S.clip); },
    clipDel: function () { var id = openPop && openPop.dataset.id; closePop(); delClip(id); },
    clipConv: function () { var id = openPop.dataset.id; closePop(); API.call('clip.convert', { id: id }).then(function () { refreshClips(); toast('v2로 변환했습니다'); }); },
    newClip: function () { API.call('clip.create').then(function (r) { refreshClips().then(function () { loadClip(r.data.id); }); }); },
    packSw: function () { closePop(); toast('팩을 전환했습니다'); },
    autokey: function (e) { S.autokey = !S.autokey; e.classList.toggle('on', S.autokey); e.setAttribute('aria-checked', S.autokey); },
    addKey: function () { if (S.clipObj.locked) return; snap(); var k = { id: 'k' + Date.now(), t: +fmt(S.t), n: '키', ch: [1], e: 'inout' }; S.keys.push(k); sorted(); S.sel = k.id; all(); dirty(); },
    kfPrev: function () { stepKey(-1); }, kfNext: function () { stepKey(1); },
    kfDup: function () { var k = selKey(); if (!k) return; snap(); var n = Object.assign({}, k, { id: 'k' + Date.now(), t: Math.min(S.dur, +fmt(k.t + 0.2)) }); S.keys.push(n); sorted(); S.sel = n.id; all(); dirty(); },
    kfDel: function () { snap(); S.keys = S.keys.filter(function (k) { return k.id !== S.sel; }); S.sel = null; all(); dirty(); },
    kfLoop: function () { snap(); var k = selKey(); k.t = S.keys[0].t === k.t ? 0 : S.dur; sorted(); all(); dirty(); toast('루프 경계에 맞췄습니다'); },
    zoomIn: function () { stepZoom(1.25); },
    zoomOut: function () { stepZoom(1/1.25); },
    zoomReset: function () { resetZoom(false); },
    markup: function () { enterMarkup(); },
    cancelMarkup: function () { if (!inkBusy) exitMarkup(); },
    attachMarkup: function () { attachCapture(true); },
    inkTool: function (e,d) { inkTool = d.v; inkControls(); },
    inkColor: function (e,d) { inkColor = d.v; inkTool = 'pencil'; inkControls(); },
    inkClear: function () { if (inkBusy) return; inkSnap(); inkCtx.clearRect(0,0,1024,1024); },
    inkUndo: function () { if (inkBusy || !inkHistory.length) return; inkCtx.putImageData(inkHistory.pop(),0,0); },
    closePreview: function () { $('#capturePreview').close(); },
    stage4: function (e,d) { closePop(); if (!inkBusy && !inkActive) { drawSheet(!!(d && d.v === 'noprop')); attachCapture(false); } },
    unstage: function () { S.staged = null; $('#attach').hidden = true; classes(); },
    send: function () { send(); }
  };
  function toggleLock() {
    API.call('clip.patch', { id: S.clip, patch: { locked: !S.clipObj.locked } }).then(function (r) { S.clipObj = r.data; all(); toast(r.data.locked ? '클립을 잠갔습니다' : '잠금 해제'); });
  }
  function delClip(id) {
    API.call('clip.delete', { id: id }).then(function () {
      toast('클립을 삭제했습니다'); refreshClips().then(function () { if (id === S.clip && S.clips.length) loadClip(S.clips[0].id); });
    });
  }
  function stepKey(d) {
    var i = S.keys.findIndex(function (k) { return k.id === S.sel; }), n = S.keys[i + d];
    if (n) { S.sel = n.id; S.t = n.t; renderTimeline(); renderKf(); }
  }
  function send() {
    var t = $('#cin').value.trim(); if (!t && !S.staged) return;
    var m = $('#msgs'), d = document.createElement('div'); d.className = 'msg me'; d.textContent = t || '(4분할 첨부)';
    if (S.staged) S.staged.forEach(function (ref) { d.appendChild(thumbnail(ref)); });
    m.appendChild(d); var att = !!S.staged; $('#cin').value = ''; A.unstage(); m.scrollTop = 1e6;
    API.call('chat.send', { text: t, attached: att }).then(function (r) { var a = document.createElement('div'); a.className = 'msg ai'; a.textContent = r.data.text; m.appendChild(a); m.scrollTop = 1e6; });
  }

  /* ---------- events ---------- */
  document.addEventListener('click', function (e) {
    var t = e.target.closest('[data-pop],[data-act]');
    if (t && t.dataset.pop) { e.stopPropagation(); showPop(t.dataset.pop, t); return; }
    if (t && t.dataset.act && A[t.dataset.act]) {
      var keep = ['opt', 'giz', 'prop', 'slot', 'tool'].indexOf(t.dataset.act) >= 0;
      A[t.dataset.act](t, t.dataset); if (!keep && !t.closest('.pop')) closePop(); return;
    }
    if (!e.target.closest('.pop')) closePop();
    var c = e.target.closest('.clip[data-id]'); if (c && !e.target.closest('.ib')) { loadClip(c.dataset.id); return; }
    var k = e.target.closest('.kf');
    if (k) { S.sel = k.dataset.k; S.t = selKey().t; if (!S.insp) { S.insp = true; classes(); } renderTimeline(); renderKf(); return; }
    var ln = e.target.closest('#lanes');
    if (ln) { var r = ln.getBoundingClientRect(); S.t = Math.max(0, Math.min(S.dur, (e.clientX - r.left) / r.width * S.dur)); head(); }
  });
  $('#saveSt').addEventListener('click', function () { if (this.dataset.s === 'err') dirty(); });
  $('#boneSel').addEventListener('change', function () { S.bone = this.value; renderBones(); hl(); });
  $('#xyz').addEventListener('input', function (e) {
    var i = +e.target.dataset.i, v = +e.target.value; S.rot[S.bone][i] = v;
    $$('#xyz [data-i="' + i + '"]').forEach(function (n) { if (n !== e.target) n.value = v; });
    if (S.autokey && S.sel) dirty(); else setSave('dirty');
  });
  $('#kfT').addEventListener('change', function () { var k = selKey(); snap(); k.t = Math.max(0, Math.min(S.dur, +this.value)); sorted(); S.t = k.t; all(); dirty(); });
  $('#kfEase').addEventListener('change', function () { snap(); selKey().e = this.value; dirty(); });
  $('#cin').addEventListener('keydown', function (e) { if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); send(); } });
  document.addEventListener('keydown', function (e) {
    if (inkActive || /INPUT|TEXTAREA|SELECT/.test(e.target.tagName)) return;
    var m = { Escape: closePop, e: function () { A.tool(0, { v: 'rot' }); }, w: function () { A.tool(0, { v: 'mov' }); }, r: function () { setCam('full'); }, k: A.addKey, i: A.insp, ' ': function () { e.preventDefault(); A.play(); } };
    if (m[e.key]) m[e.key]();
  });
  var last = performance.now();
  (function tick(now) {
    var dt = (now - last) / 1000; last = now;
    if (S.playing && !inkActive) { S.t += dt * S.speed; if (S.t >= S.dur) { if (S.loop) S.t = 0; else { S.t = S.dur; S.playing = false; classes(); } } head(); }
    requestAnimationFrame(tick);
  })(last);


  /* Frozen bitmap and ink have independent lifetimes; the stage never receives drawing events. */
  var inkActive = false, inkBusy = false, inkTool = 'pencil', inkColor = '#ef4444';
  var inkCanvas = $('#ink'), inkCtx = inkCanvas.getContext('2d'), sheet = $('#snapshot');
  var inkHistory = [], pointer = null, previousPoint;
  var markupStage = $('#markupStage'), sheetView = $('.sheet');
  var zoom = {s:1,x:0,y:0}, goal = {s:1,x:0,y:0}, zoomFrame = 0;
  var spaceHeld = false, panPointer = null, panPoint = null, gestureScale = 1;
  function clampView(v) {
    var bx = Math.max(0,(sheetView.offsetWidth*v.s-markupStage.clientWidth)/2);
    var by = Math.max(0,(sheetView.offsetHeight*v.s-markupStage.clientHeight)/2);
    v.x = Math.max(-bx,Math.min(bx,v.x)); v.y = Math.max(-by,Math.min(by,v.y));
  }
  function renderZoom() {
    sheetView.style.transform = 'translate(-50%, -50%) translate('+zoom.x+'px,'+zoom.y+'px) scale('+zoom.s+')';
    var badge=$('#zoomReset'); badge.hidden=goal.s<=1.01; badge.textContent=Math.round(goal.s*100)+'% ↺';
    markupStage.classList.toggle('can-pan',spaceHeld && zoom.s>1.01);
    markupStage.classList.toggle('panning',panPointer!==null);
  }
  function animateZoom() {
    zoomFrame=0;
    var moving=Math.abs(goal.s-zoom.s)>.0001 || Math.abs(goal.x-zoom.x)>.02 || Math.abs(goal.y-zoom.y)>.02;
    ['s','x','y'].forEach(function(k){zoom[k]=moving?zoom[k]+(goal[k]-zoom[k])*.24:goal[k];});
    renderZoom(); if(moving)zoomFrame=requestAnimationFrame(animateZoom);
  }
  function scheduleZoom(){if(!zoomFrame)zoomFrame=requestAnimationFrame(animateZoom);}
  function settleZoom(){cancelAnimationFrame(zoomFrame);zoomFrame=0;zoom=Object.assign({},goal);renderZoom();}
  function resetZoom(immediate) {
    goal={s:1,x:0,y:0}; if(immediate)settleZoom();else scheduleZoom();
  }
  function zoomAt(factor,cx,cy) {
    if(!inkActive || inkBusy || pointer!==null || panPointer!==null)return;
    var r=markupStage.getBoundingClientRect(), x=cx-r.left-r.width/2,y=cy-r.top-r.height/2;
    var next=Math.max(1,Math.min(4,goal.s*factor)), ratio=next/goal.s;
    goal={s:next,x:x-(x-goal.x)*ratio,y:y-(y-goal.y)*ratio};
    clampView(goal);scheduleZoom();renderZoom();
  }
  function stepZoom(factor){var r=markupStage.getBoundingClientRect();zoomAt(factor,r.left+r.width/2,r.top+r.height/2);}
  markupStage.addEventListener('wheel',function(e){
    e.preventDefault();
    var delta=e.deltaY*(e.deltaMode===1?16:e.deltaMode===2?markupStage.clientHeight:1);
    zoomAt(Math.exp(Math.max(-.3,Math.min(.3,-delta*(e.ctrlKey?.01:.002)))),e.clientX,e.clientY);
  },{passive:false});
  markupStage.addEventListener('contextmenu',function(e){e.preventDefault();});
  markupStage.addEventListener('gesturestart',function(e){e.preventDefault();gestureScale=e.scale||1;},{passive:false});
  markupStage.addEventListener('gesturechange',function(e){
    e.preventDefault();var r=markupStage.getBoundingClientRect(), value=e.scale||1;
    zoomAt(value/gestureScale,Number.isFinite(e.clientX)?e.clientX:r.left+r.width/2,Number.isFinite(e.clientY)?e.clientY:r.top+r.height/2);gestureScale=value;
  },{passive:false});
  markupStage.addEventListener('gestureend',function(e){e.preventDefault();gestureScale=1;},{passive:false});
  markupStage.addEventListener('pointerdown',function(e){
    if(!(spaceHeld && e.button===0 || e.button===1 || e.button===2))return;
    e.preventDefault();e.stopPropagation();
    if(inkBusy || pointer!==null || panPointer!==null || goal.s<=1.01)return;
    settleZoom();panPointer=e.pointerId;panPoint=[e.clientX,e.clientY];
    markupStage.setPointerCapture(panPointer);renderZoom();
  },true);
  markupStage.addEventListener('pointermove',function(e){
    if(e.pointerId!==panPointer)return;
    goal.x+=e.clientX-panPoint[0];goal.y+=e.clientY-panPoint[1];panPoint=[e.clientX,e.clientY];
    clampView(goal);settleZoom();
  });
  function endPan(e){
    if(e && e.pointerId!==panPointer)return;
    var id=panPointer;panPointer=null;panPoint=null;
    if(id!==null && markupStage.hasPointerCapture(id))markupStage.releasePointerCapture(id);
    renderZoom();
  }
  ['pointerup','pointercancel','lostpointercapture'].forEach(function(type){markupStage.addEventListener(type,endPan);});
  document.addEventListener('keyup',function(e){if(e.code==='Space'){spaceHeld=false;renderZoom();}});
  window.addEventListener('blur',function(){spaceHeld=false;endPan();});
  new ResizeObserver(function(){clampView(goal);settleZoom();}).observe(markupStage);
  function inkSnap() { inkHistory.push(inkCtx.getImageData(0,0,1024,1024)); if (inkHistory.length > 20) inkHistory.shift(); }
  function inkControls() {
    inkCanvas.classList.toggle('eraser', inkTool === 'eraser');
    $$('#markup [data-act=inkTool]').forEach(function(b) { var on = b.dataset.v === inkTool; b.classList.toggle('on',on); b.setAttribute('aria-pressed',on); });
    $$('#markup [data-act=inkColor]').forEach(function(b) { var on = b.dataset.v === inkColor; b.classList.toggle('on',on); b.setAttribute('aria-pressed',on); });
  }
  function drawSheet(hideProps) {
    var c = sheet.getContext('2d');
    c.fillStyle = '#16181d'; c.fillRect(0,0,1024,1024);
    c.fillStyle = '#e7e7e4'; c.font = '600 18px system-ui';
    c.fillText((S.clipObj ? S.clipObj.name : S.clip) + ' · ' + fmt(S.t) + 's' + (hideProps ? ' · No Props' : ''),16,29);
    c.fillStyle = '#a2a6ad'; c.font = '14px system-ui'; c.fillText(new Date().toLocaleString('sv-SE'),790,29);
    ['Current Perspective','Front','Side','Top'].forEach(function(label,i) {
      var x = i%2*512, y = 48+Math.floor(i/2)*488;
      c.fillStyle = '#a2a6ad'; c.font='500 14px system-ui'; c.fillText(label,x+12,y+17);
      c.save(); c.beginPath(); c.rect(x,y+24,512,464); c.clip();
      c.translate(x+256,y+260);
      c.fillStyle = '#20232b'; c.beginPath(); c.ellipse(0,150,100,12,0,0,Math.PI*2); c.fill();
      c.strokeStyle='#68738b'; c.fillStyle='#414959'; c.lineWidth=19; c.lineCap='round'; c.lineJoin='round';
      function path(points) { c.beginPath(); points.forEach(function(p,j){ if(j) c.lineTo(p[0],p[1]); else c.moveTo(p[0],p[1]); }); c.stroke(); }
      if(i===3) {
        c.beginPath(); c.ellipse(0,-20,31,37,0,0,Math.PI*2); c.fill(); c.stroke();
        path([[-46,12],[0,24],[46,12]]); path([[-46,12],[-65,64],[-32,78]]); path([[46,12],[66,64],[32,78]]);
        path([[-15,34],[-19,62]]); path([[15,34],[21,62]]);
      } else {
        c.save(); if(i===0) c.transform(.88,.12,-.10,.94,0,0); if(i===2) c.scale(.48,1);
        path([[-18,22],[-23,86],[-25,145],[-36,151]]); path([[18,22],[23,86],[25,145],[39,151]]);
        path([[-29,-65],[-52,-13],[-29,22]]); path([[29,-65],[53,-13],[30,22]]);
        c.beginPath(); c.moveTo(-28,-75); c.quadraticCurveTo(0,-87,28,-75); c.lineTo(23,20); c.quadraticCurveTo(0,38,-23,20); c.closePath(); c.fill(); c.stroke();
        path([[0,-95],[0,-78]]);
        c.beginPath(); c.ellipse(0,-118,24,29,0,0,Math.PI*2); c.fill(); c.stroke();
        c.fillStyle='#a2a6ad'; c.beginPath(); c.arc(i===2?17:-9,-121,2,0,7); c.fill(); if(i!==2){c.beginPath();c.arc(9,-121,2,0,7);c.fill();}
        c.restore();
      }
      if(!hideProps && S.prop !== 'none') { c.fillStyle='#343b49'; c.strokeStyle='#8b94a7'; c.lineWidth=2; c.fillRect(-49,37,98,38); c.strokeRect(-49,37,98,38); }
      c.restore();
    });
  }
  function enterMarkup() {
    if (inkBusy || inkActive) return;
    closePop(); drawSheet(false); inkCtx.clearRect(0,0,1024,1024); inkHistory=[];
    resetZoom(true); inkTool='pencil'; inkColor='#ef4444'; inkActive=true; $('#markup').hidden=false; app.classList.add('marking'); inkControls();
  }
  function exitMarkup() {
    if(pointer!==null && inkCanvas.hasPointerCapture(pointer)) inkCanvas.releasePointerCapture(pointer);
    pointer=null; spaceHeld=false; endPan(); resetZoom(true); inkActive=false; $('#markup').hidden=true; app.classList.remove('marking');
    inkCtx.clearRect(0,0,1024,1024); inkHistory=[]; $('[data-act=markup]').focus();
  }
  function thumbnail(ref) {
    var b=document.createElement('button'); b.className='capture-thumb'; b.title='클릭하여 원본 확대';
    var im=document.createElement('img'); im.src=ref.dataURL; im.alt=ref.annotated?'마킹된 4-View':'깨끗한 4-View';
    b.appendChild(im); b.addEventListener('click',function(){ $('#previewImage').src=ref.dataURL; $('#capturePreview').showModal(); }); return b;
  }
  async function attachCapture(marked) {
    if(inkBusy) return;
    inkBusy=true; $('#attachMarkup').disabled=true; $('#attachMarkup').textContent='첨부 중…';
    try {
      var r=await API.call('POST /api/companion/studio/capture',{snapshot:sheet,ink:marked?inkCanvas:null,clipKey:S.clip,playheadS:S.t});
      if(!r.ok) throw new Error(r.error.message);
      r=await API.call('POST attach-ref',{captureId:r.data.id});
      if(!r.ok) throw new Error(r.error.message);
      S.staged=S.staged||[]; S.staged.push(r.data); S.ai=true; classes();
      var a=$('#attach'); a.hidden=false; a.innerHTML='<button class="x" data-act="unstage" title="첨부 제거">✕</button>';
      S.staged.forEach(function(ref){a.appendChild(thumbnail(ref));});
      if(marked) exitMarkup(); toast('4-View를 채팅에 첨부했습니다');
    } catch(err) { toast('첨부 실패 · 다시 시도: '+err.message); }
    finally { inkBusy=false; $('#attachMarkup').disabled=false; $('#attachMarkup').textContent='첨부 ↵'; }
  }
  function point(e){var r=inkCanvas.getBoundingClientRect();return [(e.clientX-r.left)*1024/r.width,(e.clientY-r.top)*1024/r.height];}
  function segment(p,q) {
    var scale=1024/inkCanvas.getBoundingClientRect().width;
    inkCtx.globalCompositeOperation=inkTool==='eraser'?'destination-out':'source-over';
    inkCtx.strokeStyle=inkColor; inkCtx.fillStyle=inkColor; inkCtx.lineWidth=(inkTool==='eraser'?36:3.5)*scale; inkCtx.lineCap='round'; inkCtx.lineJoin='round';
    inkCtx.beginPath(); inkCtx.moveTo(p[0],p[1]); inkCtx.lineTo(q[0],q[1]); inkCtx.stroke();
    if(p[0]===q[0]&&p[1]===q[1]){inkCtx.beginPath();inkCtx.arc(p[0],p[1],inkCtx.lineWidth/2,0,Math.PI*2);inkCtx.fill();}
    inkCtx.globalCompositeOperation='source-over';
  }
  inkCanvas.addEventListener('pointerdown',function(e){if(inkBusy||pointer!==null||e.button!==0)return;e.preventDefault();settleZoom();inkSnap();pointer=e.pointerId;inkCanvas.setPointerCapture(pointer);previousPoint=point(e);segment(previousPoint,previousPoint);});
  inkCanvas.addEventListener('pointermove',function(e){if(e.pointerId!==pointer)return;(e.getCoalescedEvents?e.getCoalescedEvents():[e]).forEach(function(ev){var p=point(ev);segment(previousPoint,p);previousPoint=p;});});
  ['pointerup','pointercancel','lostpointercapture'].forEach(function(type){inkCanvas.addEventListener(type,function(e){if(e.pointerId===pointer)pointer=null;});});
  document.addEventListener('keydown',function(e){
    if(!inkActive)return;
    if(/INPUT|TEXTAREA|SELECT/.test(e.target.tagName))return;
    var key=e.key.toLowerCase();
    if(e.code==='Space' || ['0','+','=','-'].indexOf(key)>=0){
      e.preventDefault();e.stopImmediatePropagation();
      if(e.code==='Space'){spaceHeld=true;renderZoom();}
      else if(key==='0')resetZoom(false);
      else stepZoom(key==='-'?1/1.25:1.25);
      return;
    }
    if(['p','b','e','enter','escape','z'].indexOf(key)<0)return;
    e.preventDefault();e.stopImmediatePropagation();
    if(inkBusy)return;
    if(key==='p'||key==='b'){inkTool='pencil';inkControls();}
    if(key==='e'){inkTool='eraser';inkControls();}
    if(key==='z'&&(e.ctrlKey||e.metaKey))A.inkUndo();
    if(key==='enter')attachCapture(true);
    if(key==='escape')exitMarkup();
  },true);

  /* ---------- init ---------- */
  buildFig(); buildStage(); buildBones();
  $('#libList').innerHTML = '';
  API.call('library.list').then(function (r) { $('#libList').innerHTML = r.data.map(function (n) { return '<div class="clip"><span class="nm">' + n + '</span></div>'; }).join(''); });
  renderBones();
  
  refreshClips().then(function () { return loadClip('coffee'); });
  classes();
})();
