/* UI state + card layout. Drawing lives in render.js, data in rig.js. */
(function () {
  'use strict';
  const D = { clip: 'phone', view: 'q34', light: '0', mode: 'key', solo: 'grid' };
  const SL = { jr: 5.5, bw: 2.6, ta: .9, ghost: .22, legend: true };
  const DEF = Object.assign({}, SL);
  try { (location.hash || '').slice(1).split('&').forEach(kv => { const [k, v] = kv.split('='); if (k in D) D[k] = v; }); } catch (e) { /* sandbox */ }

  const sw = c => '<i class="sw" style="background:' + c + '"></i>';
  const META = {
    cur: { n: '① 현행 기준선', tag: 'Current', rows: [
      ['본', sw('#38bdf8') + sw('#fb923c') + sw('#e2f8f0') + 'L/R/C 컬러 스틱 2.75px + 5.75px 헤일로'],
      ['조인트', '2px 점 (헤일로 3.5px)'], ['궤적', '본과 동일 팔레트 · 실선 1.5→3px, 알파 .12→1'],
      ['마커', sw('#f43f5e') + '반전 링 3.5px · 범례 없음']],
      p: '본과 궤적이 같은 색·같은 실선이라 구분이 어렵습니다 (skeletal-trace-render.ts 그대로).' },
    a: { n: '② 옵션 A · 중립 본 + 링 조인트 + 대시 궤적', tag: 'Option A', rows: [
      ['본', '무채색 실선 (다크: 은백 / 라이트: 슬레이트) + 적응형 헤일로'],
      ['조인트', '속 빈 원형 링 + L/R/C 코어 점 ' + sw('#60a5fa') + sw('#f472b6') + sw('#e2e8f0')],
      ['궤적', sw('#22d3ee') + sw('#f59e0b') + sw('#c084fc') + '비비드 · 오래된 구간 대시 → 끝 테이퍼 실선'],
      ['마커', 't0 열린 원 · t1 쉐브론 · ' + sw('#ff2bd6') + '반전 링 · 하단 범례']],
      p: '구조(무채색 실선+링)와 움직임(유채색 대시)을 선 스타일 자체로 분리합니다.' },
    b: { n: '③ 옵션 B · 쿨 메탈 + 비드 조인트 + 시간 히트맵', tag: 'Option B', rows: [
      ['본', sw('#cbd5e1') + sw('#93c5fd') + sw('#e2e8f0') + '쿨 슬레이트/아이스블루 실선'],
      ['조인트', '계층 가중 구형 비드 6.5 / 5 / 3.5px · 이중 링 + 하이라이트'],
      ['궤적', sw('#6366f1') + sw('#d946ef') + sw('#fb7185') + sw('#fbbf24') + 't0→t1 시간 그라디언트 (본 색과 무관)'],
      ['마커', '곡선 위 쉐브론 · ' + sw('#ff2bd6') + '반전 링 · 그라디언트 범례']],
      p: '궤적 색이 곧 시간이라 방향/속도를 색만으로 읽을 수 있고, 비드가 물리적 피벗처럼 보입니다.' },
    c: { n: '④ 옵션 C · 테이퍼 본 + 소켓 + 모션 패스', tag: 'Option C', rows: [
      ['본', '블렌더식 쐐기: 부모 쪽 넓고 자식 쪽 가늘게 · 두 면 음영 + 외곽선'],
      ['조인트', '소켓 링 5.5px · L ' + sw('#7dd3fc') + 'R ' + sw('#fbbf24') + 'C ' + sw('#f1f5f9') + '림 + 중심 핀'],
      ['궤적', sw('#34d399') + sw('#fb7185') + sw('#fbbf24') + '가는 점선 호 + 스텝마다 비드 (t0 작게→t1 크게)'],
      ['마커', 't0 열린 링 · t1 화살촉 · ' + sw('#ff2bd6') + '반전 링 · 하단 범례']],
      p: '본이 부모→자식 방향을 갖고 궤적은 프레임 눈금처럼 읽혀 가장 "리깅 툴" 같습니다.' },
  };
  const stage = document.getElementById('stage'), cards = {}, outs = {};
  Object.keys(META).forEach(id => {
    const m = META[id], el = document.createElement('article');
    el.className = 'card'; el.dataset.s = id;
    el.innerHTML = '<header>' + m.n + '<small>' + m.tag + '</small></header><div class="body"><div class="cv"><canvas></canvas></div><div class="info">' +
      '<h4>스펙</h4><ul>' + m.rows.map(r => '<li><span class="k">' + r[0] + '</span><span>' + r[1] + '</span></li>').join('') + '</ul><p>' + m.p + '</p></div></div>';
    el.addEventListener('click', () => set('solo', D.solo === id ? 'grid' : id));
    stage.appendChild(el);
    cards[id] = { el, cv: el.querySelector('canvas'), box: el.querySelector('.cv') };
  });
  // Order: 현행, A, B, C in 2x2.
  let queued = false;
  function schedule() { if (!queued) { queued = true; requestAnimationFrame(() => { queued = false; paint(); }); } }
  function paint() {
    const data = TR.build(D.clip, D.view, D.mode), o = Object.assign({ light: D.light === '1' }, SL);
    Object.keys(cards).forEach(id => {
      const k = cards[id], r = k.box.getBoundingClientRect();
      if (!r.width) return;
      const dpr = window.devicePixelRatio || 1, px = Math.round(r.width * dpr);
      if (k.cv.width !== px) { k.cv.width = px; k.cv.height = px; }
      const ctx = k.cv.getContext('2d'); ctx.setTransform(px / 512, 0, 0, px / 512, 0, 0);
      TRR.draw(ctx, data, id, o);
    });
    document.getElementById('clipnote').textContent = TR.CLIPS[D.clip].label + ' · t0 0.00s → t1 ' + TR.CLIPS[D.clip].dur.toFixed(2) + 's · 12 steps';
  }
  function syncSeg() {
    document.querySelectorAll('.seg').forEach(s => s.querySelectorAll('button').forEach(b => b.classList.toggle('on', b.dataset.v === String(D[s.dataset.k]))));
    stage.classList.toggle('solo', D.solo !== 'grid');
    Object.keys(cards).forEach(id => cards[id].el.classList.toggle('cur', D.solo === id));
  }
  function set(k, v) { D[k] = v; syncSeg(); schedule(); setTimeout(schedule, 30); }
  document.querySelectorAll('.seg').forEach(s => s.addEventListener('click', e => { const b = e.target.closest('button'); if (b) set(s.dataset.k, b.dataset.v); }));
  ['jr', 'bw', 'ta', 'ghost'].forEach(id => {
    const inp = document.getElementById(id), out = inp.nextElementSibling;
    const sync = () => { SL[id] = +inp.value; out.textContent = id === 'jr' || id === 'bw' ? inp.value + 'px' : (+inp.value).toFixed(2); };
    inp.addEventListener('input', () => { sync(); schedule(); }); sync(); outs[id] = [inp, sync];
  });
  const lg = document.getElementById('legend');
  lg.addEventListener('click', () => { SL.legend = !SL.legend; lg.classList.toggle('on', SL.legend); schedule(); });
  document.getElementById('reset').addEventListener('click', () => {
    Object.keys(outs).forEach(id => { outs[id][0].value = DEF[id]; outs[id][1](); });
    SL.legend = true; lg.classList.add('on'); schedule();
  });
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape') set('solo', 'grid');
    else if ('1234'.includes(e.key) && e.key) set('solo', ['cur', 'a', 'b', 'c'][+e.key - 1]);
  });
  const ro = new ResizeObserver(schedule);
  ro.observe(stage); Object.keys(cards).forEach(id => ro.observe(cards[id].box));
  syncSeg(); schedule();
})();
