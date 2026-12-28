/* View layer. Talks only to MockApi. */
(function () {
  'use strict';
  var api = window.MockApi;
  var DUBS = [['ko', '한국어'], ['en', 'English'], ['ja', '日本語'], ['zh-Hans', '简体中文']];
  var CC = [['off', 'Off'], ['en', 'English'], ['ko', '한국어'], ['ja', '日本語'], ['zh-Hans', '简体中文'], ['zh-Hant', '繁體中文'],
    ['es', 'Español'], ['fr', 'Français'], ['de', 'Deutsch'], ['pt-BR', 'Português (BR)'], ['ru', 'Русский'], ['it', 'Italiano']];
  var LANG_KO = { en: '영어', ko: '한국어', ja: '일본어', 'zh-Hans': '중국어 간체', 'zh-Hant': '중국어 번체', fr: '프랑스어', de: '독일어' };
  var STEPS = [
    ['기본', ['하네스 설정', '워크플로우 & 화이트보드', '컴패니언 & 투어']],
    ['심화', ['플레이북 티어 라우팅', '컴팩션 & 컨텍스트', '워크트리 관리', '리뷰 & 품질 게이트']]
  ];
  var PATHS = {
    play: 'M7 4v16l13-8z', pause: 'M6 4h4v16H6zM14 4h4v16h-4z',
    sound: 'M3 9h4l5-5v16l-5-5H3zM15 8a5 5 0 0 1 0 8v-2a3 3 0 0 0 0-4zM17 4a9 9 0 0 1 0 16v-2a7 7 0 0 0 0-12z',
    muted: 'M3 9h4l5-5v16l-5-5H3zM15 10l1.5-1.5 2 2 2-2L22 10l-2 2 2 2-1.5 1.5-2-2-2 2L15 14l2-2z',
    expand: 'M3 3h7v2H5v5H3zM14 3h7v7h-2V5h-5zM3 14h2v5h5v2H3zM19 14h2v7h-7v-2h5z',
    shrink: 'M8 3h2v7H3V8h5zM14 3h2v5h5v2h-7zM3 14h7v7H8v-5H3zM14 14h7v2h-5v5h-2z'
  };
  var IDLE_MS = 2500;

  var s = {
    view: 'step', step: 0, load: 'idle', manifest: null, videoId: 'product-tour',
    dub: 'ko', cc: 'off', autoCc: false, locale: 'ko', cues: null, sampleCc: false,
    t: 0, playing: false, started: false, volume: 0.8, muted: false, expanded: false,
    idle: false, seeking: false, count: 3, one: 'show', width: 1440, foldRn: false
  };
  var gen = 0, capGen = 0, tickTimer = null, idleTimer = null, toastTimer = null, P = null;

  function $(id) { return document.getElementById(id); }
  function el(tag, cls, txt) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (txt != null) n.textContent = txt;
    return n;
  }
  function btn(cls, txt, fn) {
    var b = el('button', cls, txt);
    b.type = 'button';
    if (fn) b.addEventListener('click', fn);
    return b;
  }
  function icon(name) {
    var span = el('span', 'ico');
    span.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="' + PATHS[name] + '"/></svg>';
    return span;
  }
  function clock(sec) {
    var v = Math.floor(sec), r = v % 60;
    return Math.floor(v / 60) + ':' + (r < 10 ? '0' : '') + r;
  }
  function videos() { return s.manifest ? s.manifest.videos.slice(0, s.count) : []; }
  function video() { return videos().filter(function (v) { return v.id === s.videoId; })[0] || videos()[0]; }
  function duration() { var v = video(); return v.sample ? v.durationSec : v.variants[s.dub].durationSec; }

  /* ---- locale matching ---- */
  function matchLocale(loc) {
    var hasDub = DUBS.some(function (d) { return d[0] === loc; });
    s.dub = hasDub ? loc : 'en';
    s.cc = hasDub || loc === 'en' ? 'off' : loc;
    s.autoCc = s.cc !== 'off';
  }

  /* ---- contents ---- */
  function renderToc() {
    var intro = $('toc-intro');
    intro.textContent = '';
    var ib = btn('wob-toc-item wob-intro-item', null, openIntro);
    ib.title = 'Intro · 제품 투어';
    ib.setAttribute('aria-label', 'Intro · 제품 투어');
    var n = el('span', 'wob-toc-n');
    n.appendChild(icon('play'));
    ib.appendChild(n);
    ib.appendChild(el('span', 'wob-toc-text', 'Intro'));
    if (s.view === 'intro') ib.setAttribute('aria-current', 'page');
    intro.appendChild(ib);

    var groups = $('toc-groups'), i = 0;
    groups.textContent = '';
    STEPS.forEach(function (g) {
      groups.appendChild(el('p', 'wob-toc-label', g[0]));
      var ol = el('ol', 'wob-toc-list');
      g[1].forEach(function (label) {
        var k = i++, li = el('li', 'wob-toc-li');
        var b = btn('wob-toc-item', null, function () { openStep(k); });
        b.appendChild(el('span', 'wob-toc-n', String(k + 1)));
        b.appendChild(el('span', 'wob-toc-text', label));
        b.title = label;
        if (s.view === 'step' && s.step === k) b.setAttribute('aria-current', 'step');
        li.appendChild(b);
        ol.appendChild(li);
      });
      groups.appendChild(ol);
    });
  }

  /* ---- guide step (placeholder of the real chapters) ---- */
  function renderStep() {
    var label = STEPS[0][1].concat(STEPS[1][1])[s.step];
    var basic = s.step < 3;
    $('crumb').textContent = (basic ? '기본' : '심화') + ' · 7단계 중 ' + (s.step + 1) + '단계';
    var body = $('body');
    var box = el('div', 'wob-step');
    if (s.step === 0) {
      box.appendChild(el('h3', 'wob-step-title', '에이전트 하네스 확인'));
      box.appendChild(el('p', 'wob-step-lead', 'Werkschaft는 각 코딩 에이전트의 CLI로 에이전트를 실행합니다. 준비된 하네스가 하나만 있어도 세션을 시작할 수 있습니다.'));
      var cards = el('div', 'wob-cards');
      [['C', 'Claude Code', '준비 완료', 'ok'], ['X', 'Codex', '로그인 필요', 'warn'], ['A', 'Antigravity', '미설치', '']].forEach(function (h) {
        var c = el('div', 'wob-card'), head = el('div', 'wob-card-head'), chip = el('span', 'wob-chip', h[2]);
        chip.dataset.tone = h[3];
        head.appendChild(el('span', 'wob-glyph', h[0]));
        head.appendChild(el('span', 'wob-card-name', h[1]));
        head.appendChild(chip);
        c.appendChild(head);
        cards.appendChild(c);
      });
      box.appendChild(cards);
    } else {
      box.appendChild(el('h3', 'wob-step-title', label));
      box.appendChild(el('p', 'wob-step-lead', '이 단계의 내용은 이번 목업 범위가 아닙니다.'));
    }
    body.appendChild(box);
    var foot = $('foot');
    if (s.step > 0) foot.appendChild(btn('wob-btn wob-ghost', '이전', function () { openStep(s.step - 1); }));
    foot.appendChild(btn('wob-btn wob-ghost', '설정에서 열기', function () { toast('설정 화면으로 이동 (모의)'); }));
    foot.appendChild(el('span', 'wob-foot-sp'));
    if (s.step < 6) foot.appendChild(btn('wob-btn wob-primary', '다음 단계', function () { openStep(s.step + 1); }));
  }

  /* ---- intro page ---- */
  function renderIntro() {
    $('crumb').textContent = '소개 · 제품 투어';
    var body = $('body');
    var foot = $('foot');
    foot.appendChild(el('span', 'foot-note', '영상은 재생을 눌러야 내려받습니다.'));
    foot.appendChild(el('span', 'wob-foot-sp'));
    foot.appendChild(btn('wob-btn wob-primary', '1단계로 설정 시작', function () { openStep(0); }));

    if (s.load === 'loading') {
      var sk = el('div', 'intro');
      sk.setAttribute('aria-busy', 'true');
      sk.appendChild(el('div', 'sk sk-tabs'));
      var f = el('div', 'sk sk-frame');
      f.appendChild(el('span', 'wob-loading', '영상 목록과 포스터를 불러오는 중…'));
      sk.appendChild(f);
      var row = el('div', 'sk-row');
      for (var i = 0; i < 3; i++) row.appendChild(el('div', 'sk sk-card'));
      sk.appendChild(row);
      body.appendChild(sk);
      return;
    }
    if (s.load === 'error') {
      var err = el('div', 'intro-err');
      err.setAttribute('role', 'alert');
      err.appendChild(el('h3', 'wob-step-title', '영상 정보를 불러오지 못했습니다'));
      err.appendChild(el('p', 'wob-step-lead', '응답 시간이 초과되었거나 오프라인입니다. 다시 시도하거나 외부 브라우저에서 볼 수 있습니다.'));
      var acts = el('div', 'wob-step-acts');
      acts.appendChild(btn('wob-btn wob-primary', '재시도', function () {
        api.setFault(null);
        $('mk-state').value = 'ready';
        load();
      }));
      acts.appendChild(btn('wob-btn wob-ghost', '외부 브라우저로 열기', function () { toast(api.openExternal()); }));
      err.appendChild(acts);
      body.appendChild(err);
      return;
    }

    if (!videos().some(function (v) { return v.id === s.videoId; })) s.videoId = 'product-tour';
    var v = video();
    var wrap = el('div', 'intro');
    var strip = s.count > 1 || s.one === 'show';
    wrap.classList.toggle('no-strip', !strip);

    var top = el('div', 'intro-top');
    var tabs = el('div', 'dubs');
    tabs.setAttribute('role', 'group');
    tabs.setAttribute('aria-label', '음성 언어');
    tabs.appendChild(el('span', 'dubs-lbl', '음성'));
    DUBS.forEach(function (d) {
      var b = btn('dub', d[1], function () { pickDub(d[0]); });
      b.lang = d[0];
      b.setAttribute('aria-pressed', String(s.dub === d[0]));
      if (!v.sample) b.appendChild(el('span', 'dur', clock(v.variants[d[0]].durationSec)));
      tabs.appendChild(b);
    });
    top.appendChild(tabs);
    var auto = el('span', 'auto-cc', (s.dub === 'en' ? '영어 음성 · ' : '') + (LANG_KO[s.cc] || s.cc) + ' 자막 자동 켜짐');
    auto.hidden = !s.autoCc;
    top.appendChild(auto);
    wrap.appendChild(top);

    var holder = el('div', 'player-holder');
    holder.appendChild(buildPlayer(v));
    wrap.appendChild(holder);

    if (strip) {
      var list = el('div', 'strip');
      list.setAttribute('role', 'list');
      list.setAttribute('aria-label', '영상 목록');
      videos().forEach(function (item) {
        var card = btn('vcard', null, function () { pickVideo(item.id); });
        card.setAttribute('aria-pressed', String(item.id === v.id));
        var th = el('span', 'vthumb' + (item.sample ? ' tone-' + item.tone : ''));
        if (!item.sample) {
          var img = el('img');
          img.alt = '';
          img.src = item.variants[s.dub].poster;
          th.appendChild(img);
        } else th.appendChild(icon('play'));
        th.appendChild(el('span', 'vdur', clock(item.sample ? item.durationSec : item.variants[s.dub].durationSec)));
        card.appendChild(th);
        var txt = el('span', 'vtxt');
        txt.appendChild(el('span', 'vtitle', item.title));
        if (item.sample) txt.appendChild(el('span', 'vsample', '샘플 (향후 추가 예시)'));
        txt.appendChild(el('span', 'vsum', item.summary));
        card.appendChild(txt);
        card.title = item.title;
        list.appendChild(card);
      });
      wrap.appendChild(list);
    }
    body.appendChild(wrap);
    syncPlayer();
  }

  function buildPlayer(v) {
    var root = el('div', 'player');
    root.tabIndex = 0;
    root.setAttribute('role', 'group');
    root.setAttribute('aria-label', v.title + ' 플레이어');
    var screen = el('div', 'screen' + (v.sample ? ' tone-' + v.tone : ''));
    if (!v.sample) {
      var img = el('img');
      img.alt = v.title + ' 포스터';
      img.src = v.variants[s.dub].poster;
      screen.appendChild(img);
    } else {
      screen.appendChild(el('span', 'screen-title', v.title));
      screen.appendChild(el('span', 'vsample', '샘플 (향후 추가 예시)'));
    }
    screen.addEventListener('click', togglePlay);
    root.appendChild(screen);
    var sim = el('span', 'sim-chip', '시뮬레이션 재생 · 영상 파일 없음');
    root.appendChild(sim);
    var big = btn('bigplay', null, togglePlay);
    big.setAttribute('aria-label', '재생');
    big.appendChild(icon('play'));
    root.appendChild(big);

    var cap = el('div', 'caption');
    var capSample = el('span', 'cap-sample', '샘플 자막');
    root.appendChild(capSample);
    root.appendChild(cap);

    var controls = el('div', 'controls');
    var seek = el('input', 'seek');
    seek.type = 'range';
    seek.min = 0;
    seek.step = 1;
    seek.setAttribute('aria-label', '재생 위치');
    seek.addEventListener('input', function () { s.t = Number(seek.value); s.started = true; poke(); syncPlayer(); });
    seek.addEventListener('pointerdown', function () { s.seeking = true; poke(); });
    var row = el('div', 'ctrl-row');
    var play = btn('cbtn', null, togglePlay);
    var mute = btn('cbtn', null, function () {
      if (s.volume === 0) { s.volume = 0.8; s.muted = false; } else s.muted = !s.muted;
      syncPlayer();
    });
    var vol = el('input', 'volume');
    vol.type = 'range';
    vol.min = 0;
    vol.max = 1;
    vol.step = 0.05;
    vol.setAttribute('aria-label', '음량');
    vol.addEventListener('input', function () { s.volume = Number(vol.value); s.muted = false; syncPlayer(); });
    var time = el('span', 'time');
    var cc = el('select', 'cc');
    cc.setAttribute('aria-label', '자막 언어');
    CC.forEach(function (c) {
      var o = el('option', null, c[0] === 'off' ? 'CC Off' : 'CC ' + c[1]);
      o.value = c[0];
      cc.appendChild(o);
    });
    cc.value = s.cc;
    cc.addEventListener('focus', poke);
    cc.addEventListener('blur', poke);
    cc.addEventListener('change', function () {
      s.cc = cc.value;
      s.autoCc = false;
      var a = document.querySelector('.auto-cc');
      if (a) a.hidden = true;
      cc.blur();
      loadCues();
      poke();
    });
    var full = btn('cbtn', null, toggleExpand);
    [play, mute, vol, time, cc, full].forEach(function (n) { row.appendChild(n); });
    controls.appendChild(seek);
    controls.appendChild(row);
    root.appendChild(controls);

    ['pointermove', 'pointerdown', 'keydown', 'focusin'].forEach(function (type) { root.addEventListener(type, poke); });
    root.addEventListener('keydown', function (e) {
      if (e.target !== root) return;
      if (e.key === ' ' || e.key === 'k') { e.preventDefault(); togglePlay(); }
      if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
        e.preventDefault();
        s.t = Math.max(0, Math.min(duration(), s.t + (e.key === 'ArrowRight' ? 5 : -5)));
        syncPlayer();
      }
    });

    P = { root: root, big: big, sim: sim, cap: cap, capSample: capSample, controls: controls, seek: seek, play: play, mute: mute, vol: vol, time: time, cc: cc, full: full, drawn: {} };
    return root;
  }

  function setIcon(node, key, name, label) {
    if (P.drawn[key] === name) return;
    P.drawn[key] = name;
    node.textContent = '';
    node.appendChild(icon(name));
    node.title = label;
    node.setAttribute('aria-label', label);
  }

  function syncPlayer() {
    if (!P || !P.root.isConnected || !s.manifest) return;
    var d = duration(), silent = s.muted || s.volume === 0;
    s.t = Math.min(s.t, d);
    P.seek.max = d;
    P.seek.value = s.t;
    P.time.textContent = clock(s.t) + ' / ' + clock(d);
    P.seek.setAttribute('aria-valuetext', P.time.textContent);
    P.vol.value = s.muted ? 0 : s.volume;
    setIcon(P.play, 'play', s.playing ? 'pause' : 'play', s.playing ? '일시정지' : '재생');
    setIcon(P.mute, 'mute', silent ? 'muted' : 'sound', silent ? '음소거 해제' : '음소거');
    setIcon(P.full, 'full', s.expanded ? 'shrink' : 'expand', s.expanded ? '전체 화면 끝내기' : '전체 화면');
    P.big.hidden = s.playing;
    P.sim.hidden = !s.started;
    var cue = null;
    if (s.cc !== 'off' && s.cues) {
      /* Before playback, preview the first cue on the poster. */
      var at = s.started ? s.t : (s.cues[0] ? s.cues[0][0] : 0);
      cue = s.cues.filter(function (c) { return at >= c[0] && at < c[1]; })[0];
    }
    P.cap.textContent = cue ? cue[2] : '';
    P.cap.lang = s.cc;
    P.cap.hidden = !cue;
    P.capSample.hidden = !(cue && s.sampleCc);
    var pinned = !s.playing || s.seeking || document.activeElement === P.cc;
    var hide = s.idle && !pinned;
    P.root.classList.toggle('is-idle', hide);
    P.root.classList.toggle('is-playing', s.playing);
    P.controls.inert = hide;
    P.root.classList.toggle('is-expanded', s.expanded);
    $('app').classList.toggle('player-expanded', s.expanded);
  }

  /* Any activity shows the playbar and restarts the idle countdown. */
  function poke() {
    s.idle = false;
    clearTimeout(idleTimer);
    idleTimer = setTimeout(function () {
      s.idle = true;
      var a = document.activeElement;
      /* Hand focus back to the player before the bar becomes inert. */
      if (P && s.playing && a !== P.cc && P.controls.contains(a)) P.root.focus({ preventScroll: true });
      syncPlayer();
    }, IDLE_MS);
    syncPlayer();
  }

  function setPlaying(on) {
    s.playing = on;
    clearInterval(tickTimer);
    if (on) tickTimer = setInterval(function () {
      if (!s.seeking) s.t += 0.25;
      if (s.t >= duration()) { s.t = duration(); setPlaying(false); }
      syncPlayer();
    }, 250);
    poke();
  }
  function togglePlay() {
    if (!s.playing) {
      if (!s.started) api.openMedia();
      s.started = true;
      if (s.t >= duration()) s.t = 0;
    }
    setPlaying(!s.playing);
  }
  function toggleExpand() {
    s.expanded = !s.expanded;
    syncPlayer();
    if (P) P.root.focus({ preventScroll: true });
    poke();
  }
  function stopPlayback() {
    setPlaying(false);
    s.t = 0;
    s.started = false;
    s.expanded = false;
    $('app').classList.remove('player-expanded');
  }

  function loadCues() {
    var my = ++capGen;
    s.cues = null;
    syncPlayer();
    if (s.cc === 'off' || s.load !== 'ready') return;
    api.getCaptions(video().id, s.dub, s.cc).then(function (r) {
      if (my !== capGen) return;
      if (!r.ok) { toast('자막을 불러오지 못했습니다'); return; }
      s.cues = r.data.cues;
      s.sampleCc = r.data.sample;
      syncPlayer();
    });
  }

  function pickDub(d) {
    if (d === s.dub) return;
    stopPlayback();
    s.dub = d;
    s.autoCc = false;
    render();
    loadCues();
  }
  function pickVideo(id) {
    if (id === video().id) return;
    stopPlayback();
    s.videoId = id;
    render();
    loadCues();
  }

  function load() {
    var my = ++gen;
    s.load = 'loading';
    render();
    api.getVideoManifest().then(function (r) {
      if (my !== gen) return null;
      if (!r.ok) { s.load = 'error'; render(); return null; }
      s.manifest = r.data;
      return api.getPosters().then(function (p) {
        if (my !== gen) return;
        s.load = p.ok ? 'ready' : 'error';
        render();
        loadCues();
      });
    });
  }

  function openIntro() {
    if (s.view === 'intro') return;
    s.view = 'intro';
    if (s.load === 'ready') { render(); loadCues(); }
    else load();
    $('mk-state').value = 'ready';
  }
  function openStep(k) {
    stopPlayback();
    s.view = 'step';
    s.step = k;
    $('mk-state').value = 'default';
    render();
  }

  /* ---- shell ---- */
  function renderRn() {
    var rail = s.width > 760 ? 280 : 0;
    var narrow = s.width - rail - 32 < 960;
    var folded = narrow || (s.foldRn && s.view === 'intro');
    $('rn-slot').hidden = folded;
    $('rn-badge').hidden = !folded;
    if (!folded) $('rn-pop').hidden = true;
  }
  function rnCard() {
    var c = el('div', 'rn-card'), head = el('div', 'rn-head');
    head.appendChild(el('h3', null, '새 소식'));
    c.appendChild(head);
    window.FIX_RELEASE_NOTES.forEach(function (n) {
      var item = el('div', 'rn-item');
      item.appendChild(el('b', null, n[0]));
      item.appendChild(el('p', null, n[1]));
      c.appendChild(item);
    });
    return c;
  }

  function render() {
    renderToc();
    $('body').textContent = '';
    $('body').className = 'wob-body' + (s.view === 'intro' ? ' is-intro' : '');
    $('foot').textContent = '';
    P = null;
    if (s.view === 'intro') renderIntro(); else renderStep();
    renderRn();
  }

  function toast(msg) {
    var t = $('toast');
    t.textContent = msg;
    t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.hidden = true; }, 2800);
  }

  function fit() {
    var area = $('mk-area'), app = $('app');
    var k = Math.min(1, (area.clientWidth - 24) / s.width);
    var h = Math.max(720, (area.clientHeight - 24) / k);
    app.style.width = s.width + 'px';
    app.style.height = h + 'px';
    app.style.transform = 'scale(' + k + ')';
    app.style.marginLeft = Math.max(12, (area.clientWidth - s.width * k) / 2) + 'px';
    app.style.marginBottom = (h * (k - 1)) + 'px';
  }

  function setState(v) {
    gen++;
    stopPlayback();
    api.setFault(null);
    s.manifest = null;
    s.load = 'idle';
    s.videoId = 'product-tour';
    matchLocale(s.locale);
    if (v === 'default') {
      api.reset();
      openStep(0);
      return;
    }
    s.view = 'intro';
    api.setFault(v === 'loading' ? 'hold' : v === 'error' ? 'offline' : null);
    load();
  }

  $('mk-theme').addEventListener('change', function (e) { document.documentElement.dataset.theme = e.target.value; });
  $('mk-width').addEventListener('change', function (e) { s.width = Number(e.target.value); fit(); renderRn(); });
  $('mk-state').addEventListener('change', function (e) { setState(e.target.value); });
  $('mk-locale').addEventListener('change', function (e) {
    s.locale = e.target.value;
    stopPlayback();
    matchLocale(s.locale);
    render();
    loadCues();
  });
  $('mk-count').addEventListener('change', function (e) { s.count = Number(e.target.value); stopPlayback(); render(); loadCues(); });
  $('mk-one').addEventListener('change', function (e) { s.one = e.target.value; stopPlayback(); render(); loadCues(); });
  $('mk-rn').addEventListener('change', function (e) { s.foldRn = e.target.checked; renderRn(); });
  $('rn-badge').addEventListener('click', function () { $('rn-pop').hidden = !$('rn-pop').hidden; });
  $('rn-slot').appendChild(rnCard());
  $('rn-pop').appendChild(rnCard());
  document.addEventListener('keydown', function (e) {
    if (e.key !== 'Escape') return;
    $('rn-pop').hidden = true;
    if (s.expanded) toggleExpand();
  });
  document.addEventListener('pointerup', function () { if (s.seeking) { s.seeking = false; poke(); } });
  document.addEventListener('pointercancel', function () { if (s.seeking) { s.seeking = false; poke(); } });
  window.addEventListener('resize', fit);

  api.onRequest(function (log) {
    var net = $('mk-net');
    var names = { manifest: '매니페스트', posters: '포스터', captions: '자막', media: 'MP4' };
    var kinds = log.filter(function (k, i) { return log.indexOf(k) === i; }).map(function (k) { return names[k]; });
    net.dataset.on = String(log.length > 0);
    net.textContent = log.length ? '모의 원격 요청 ' + log.length + '건 · ' + kinds.join(' · ') : '원격 요청 0건';
  });
  /* Warm the local poster files so a late first click still works inside the
     host's short-lived preview capability; this is not a modelled request. */
  DUBS.forEach(function (d) { new Image().src = './assets/werkschaft-tour-' + d[0] + '.jpg'; });
  matchLocale(s.locale);
  render();
  fit();
})();
