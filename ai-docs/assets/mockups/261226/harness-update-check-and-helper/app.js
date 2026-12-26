/* app.js — UI for the bottom-left 업데이트 popover. Talks only to window.UpdateApi. */
(function () {
  const $ = (s, r) => (r || document).querySelector(s);
  const frame = $('#frame'), pop = $('#upop'), gmenu = $('#gmenu'), upbtn = $('#upbtn'), gear = $('#gear'), cnt = $('#upcnt');
  const opt = { os: 'win', env: 'desktop', state: 'avail', width: 'd' };
  let st = null;
  const ui = { checking: false, confirm: null, busy: {}, copied: null, fail: null, desk: null };
  const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
  const ICON_REFRESH = '<svg viewBox="0 0 24 24"><path d="M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7"/></svg>';

  function rel(ts) {
    const m = Math.round((Date.now() - ts) / 60000);
    if (m < 1) return '방금 확인';
    if (m < 60) return m + '분 전 확인';
    return Math.round(m / 60) + '시간 전 확인';
  }
  const pending = (h) => h.current !== h.latest;
  function count() {
    if (!st) return 0;
    let n = st.harnesses.filter(pending).length;
    if (opt.env === 'desktop' && st.desktop.phase !== 'latest') n++;
    if (st.daemon.pending) n++;
    return n + st.packs.updatable;
  }
  function badge() {
    const n = count();
    cnt.hidden = n === 0; cnt.textContent = n;
    upbtn.setAttribute('aria-label', n ? '업데이트 ' + n + '개 가능' : '업데이트');
  }

  function desktopRow() {
    const d = st.desktop, b = ui.busy.desktop;
    let right;
    if (d.phase === 'latest') right = '<span class="mut">최신</span>';
    else if (d.phase === 'ready') right = '<button class="act" data-a="d-restart">' + (b ? '재시작 중…' : '재시작') + '</button>';
    else right = '<button class="act" data-a="d-download"' + (b ? ' disabled' : '') + '>' + (b ? '받는 중…' : '다운로드') + '</button>';
    const sh = (v) => v.replace('0.57.0-', '');
    const vs = d.phase === 'latest' ? sh(d.current) : sh(d.current) + ' → ' + sh(d.latest);
    return '<div class="sec"><div class="sec-t">데스크톱 쉘</div>' +
      '<div class="row"><span class="nm">v0.57.0</span><span class="vs">' + esc(vs) + '</span><span class="sp">' + right + '</span></div>' +
      '<div class="sub">' + (d.channel === 'canary' ? '카나리 채널 · <button class="lnk" data-a="d-stable">안정판 복귀</button>' : '안정판 채널 · <button class="lnk" data-a="d-canary">카나리</button>') + '</div></div>';
  }

  function harnessRow(h) {
    if (!pending(h)) return '<div class="row dim"><span class="nm">' + h.name + '</span><span class="vs">' + h.current + '</span><span class="sp"><span class="mut">최신</span></span></div>';
    const vs = h.current + ' → ' + h.latest;
    const busy = ui.busy[h.name];
    let right, extra = '';
    if (busy) {
      right = '<span class="mut">' + (busy === 'stop' ? '세션 일시 중단…' : '업데이트 중…') + '</span>';
      extra = '<div class="plan"><div class="bar ind"><i></i></div>' + (busy === 'stop' ? '실행 중인 세션을 안전하게 멈추고 있습니다.' : '새 버전을 설치하고 있습니다.') + '</div>';
    } else if (ui.fail === h.name) {
      right = '<button class="act" data-a="h-retry" data-n="' + h.name + '">다시 시도</button>';
      extra = '<div class="sub">실행 파일이 아직 사용 중이에요. 잠시 후 다시 시도하면 대부분 해결됩니다. 세션은 그대로 이어서 쓸 수 있습니다.</div>';
    } else if (opt.os === 'win') {
      right = '<button class="act" data-a="h-confirm" data-n="' + h.name + '">중단 후 업데이트</button>';
      if (ui.confirm === h.name) {
        const l = h.sessions.length ? h.sessions.map((s) => '<li>' + esc(s) + '</li>').join('') : '<li>실행 중인 세션 없음</li>';
        extra = '<div class="plan">업데이트하는 동안 아래 세션이 잠시 멈추고, 끝나면 이어서 재개됩니다.<ul>' + l + '</ul>' +
          '<div class="btns"><button class="lnk" data-a="h-cancel">취소</button><button class="act" data-a="h-go" data-n="' + h.name + '">진행</button></div></div>';
        right = '';
      }
    } else {
      right = '<button class="act" data-a="h-copy" data-n="' + h.name + '">' + (ui.copied === h.name ? '복사됨' : '명령 복사') + '</button>';
      extra = ui.copied === h.name ? '<div class="sub"><code>' + esc(h.cmd) + '</code></div>' : '';
    }
    return '<div class="row"><span class="nm">' + h.name + '</span><span class="vs">' + vs + '</span><span class="sp">' + right + '</span></div>' + extra;
  }

  function render() {
    if (!st) return;
    const wasHidden = pop.hidden;
    let h = '<div class="uph"><h2>업데이트</h2><span class="when">' + (ui.checking ? '확인 중…' : rel(st.checkedAt)) + '</span>' +
      '<button class="ib' + (ui.checking ? ' spin' : '') + '" data-a="recheck" title="다시 확인" aria-label="다시 확인">' + ICON_REFRESH + '</button></div>';
    if (opt.env === 'desktop') h += desktopRow();
    h += '<div class="sec"><div class="sec-t">하네스 · claude · agy · codex</div>' + st.harnesses.map(harnessRow).join('') + '</div>';
    h += '<div class="sec"><div class="sec-t">데몬 · 런타임</div><div class="row"><span class="nm">ws-mcp</span><span class="vs">' + st.daemon.version + '</span><span class="sp">' +
      (opt.env === 'web' || !st.daemon.pending ? '<span class="mut">최신</span>' : '<span class="mut">대기 중 · 재시작 필요</span><button class="act" data-a="daemon">' + (ui.busy.daemon ? '재시작 중…' : '재시작') + '</button>') + '</span></div></div>';
    h += '<div class="sec"><div class="sec-t">컴패니언 · 애셋 팩</div><div class="row"><span class="mut">' +
      (st.packs.updatable ? '공식 팩 ' + st.packs.updatable + '개 업데이트 가능' : '모두 최신') + '</span><span class="sp"><button class="lnk" data-a="packs">설정에서 보기 →</button></span></div></div>';
    pop.innerHTML = h; pop.hidden = wasHidden; badge();
  }

  async function load(scn) {
    ui.confirm = null; ui.fail = null; ui.copied = null; ui.busy = {};
    const r = await UpdateApi.setScenario(scn === 'updating' ? 'avail' : scn);
    st = r.data; render();
    if (scn === 'updating') { ui.busy.claude = 'update'; render(); setTimeout(async () => { const r2 = await UpdateApi.runUpdate('claude'); ui.busy = {}; if (r2.ok) st = r2.data; render(); }, 100); }
  }

  const set = (el, on) => el.setAttribute('aria-expanded', on ? 'true' : 'false');
  function toggle(which) {
    const p = which === 'up' ? pop : gmenu, o = which === 'up' ? gmenu : pop;
    o.hidden = true; set(upbtn, false); set(gear, false);
    p.hidden = !p.hidden;
    set(which === 'up' ? upbtn : gear, !p.hidden);
    if (which === 'up' && !p.hidden) { p.style.left = (upbtn.getBoundingClientRect().left - frame.getBoundingClientRect().left - (frame.classList.contains('m') ? 0 : 280) - 4) + 'px'; place(); }
    if (which === 'gear') place();
  }
  function place() {
    const f = frame.getBoundingClientRect(), st0 = $('.stage').getBoundingClientRect();
    [[pop, upbtn], [gmenu, gear]].forEach(([p, b]) => {
      const bl = b.getBoundingClientRect().left - st0.left;
      const max = st0.width - p.offsetWidth - 8;
      p.style.left = Math.max(8, Math.min(bl - 4, max < 8 ? 8 : max)) + 'px';
    });
  }
  upbtn.onclick = () => toggle('up');
  gear.onclick = () => toggle('gear');
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape') { pop.hidden = gmenu.hidden = true; set(upbtn, false); set(gear, false); } });

  pop.addEventListener('click', async (e) => {
    const b = e.target.closest('[data-a]'); if (!b) return;
    const a = b.dataset.a, n = b.dataset.n;
    if (a === 'recheck') { ui.checking = true; render(); const r = await UpdateApi.checkNow(); ui.checking = false; st = r.data; render(); }
    else if (a === 'd-download') { ui.busy.desktop = 1; render(); st = (await UpdateApi.desktopAction('download')).data; ui.busy.desktop = 0; render(); }
    else if (a === 'd-restart') { ui.busy.desktop = 1; render(); st = (await UpdateApi.desktopAction('restart')).data; ui.busy.desktop = 0; render(); }
    else if (a === 'd-stable' || a === 'd-canary') { st.desktop.channel = a === 'd-stable' ? 'stable' : 'canary'; render(); }
    else if (a === 'h-confirm') { ui.confirm = n; ui.fail = null; render(); }
    else if (a === 'h-cancel') { ui.confirm = null; render(); }
    else if (a === 'h-go' || a === 'h-retry') {
      ui.confirm = null; ui.fail = null; ui.busy[n] = 'stop'; render();
      await UpdateApi.stopHarness(n); ui.busy[n] = 'update'; render();
      const r = await UpdateApi.runUpdate(n); ui.busy = {};
      if (r.ok) st = r.data; else ui.fail = n;
      render();
    }
    else if (a === 'h-copy') { const h = st.harnesses.find((x) => x.name === n); try { navigator.clipboard && navigator.clipboard.writeText(h.cmd).catch(() => {}); } catch (_) {} ui.copied = n; render(); setTimeout(() => { if (ui.copied === n) { ui.copied = null; render(); } }, 2500); }
    else if (a === 'daemon') { ui.busy.daemon = 1; render(); st = (await UpdateApi.restartDaemon()).data; ui.busy = {}; render(); }
    else if (a === 'packs') { pop.hidden = true; set(upbtn, false); }
  });

  $('#pv').addEventListener('click', (e) => {
    const b = e.target.closest('button'); if (!b) return;
    const g = b.parentElement, k = g.dataset.k;
    g.querySelectorAll('button').forEach((x) => x.classList.toggle('on', x === b));
    opt[k] = b.dataset.v;
    if (k === 'width') { frame.classList.toggle('m', opt.width === 'm'); place(); }
    if (k === 'state') load(opt.state); else render();
  });

  load('avail');
  window.__mock = { opt, open: () => { if (pop.hidden) toggle('up'); } };
})();
