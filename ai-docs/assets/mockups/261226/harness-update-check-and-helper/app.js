/* app.js — rev3 UI for the bottom-left 업데이트 popover. Talks only to window.UpdateApi. */
(function () {
  const $ = (s, r) => (r || document).querySelector(s);
  const root = document.documentElement;
  const frame = $('#frame'), pop = $('#upop'), gmenu = $('#gmenu'), upbtn = $('#upbtn'), gear = $('#gear'), cnt = $('#upcnt');
  const opt = { os: 'win', env: 'desktop', state: 'avail', width: 'd', theme: 'dark' };
  let st = null;
  const ui = { checking: false, confirm: null, busy: {}, copied: null, fail: null, canary: null };
  const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
  const ICON_REFRESH = '<svg viewBox="0 0 24 24"><path d="M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7"/></svg>';
  const CHECK = '<svg viewBox="0 0 24 24"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>';
  const hb = (n, sm) => '<span class="hb' + (sm ? ' sm' : '') + '" data-h="' + n + '" role="img" aria-label="' + n + '"></span>';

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

  /* 1. Desktop Shell — primary always tracks the stable release; canary is a quiet one-shot link. */
  function desktopCard() {
    const d = st.desktop, b = ui.busy.desktop, c = d.canary;
    let main;
    if (ui.checking) {
      return '<section class="card" aria-label="데스크톱 쉘"><h4 class="card-t">데스크톱 쉘</h4><div class="row"><span class="nm">정식 빌드</span><span class="sp"><span class="mut">확인 중…</span></span></div></section>';
    }
    if (d.phase === 'latest') {
      main = '<div class="row"><span class="nm">정식 빌드</span><span class="vs"><b>v' + d.current + '</b> · 정식 최신</span><span class="sp"><span class="mut">' + CHECK + '</span></span></div>';
    } else {
      const act = d.phase === 'ready'
        ? '<button class="act" data-a="d-restart"' + (b ? ' disabled' : '') + '>' + (b ? '재시작 중…' : '재시작') + '</button>'
        : '<button class="act" data-a="d-download"' + (b ? ' disabled' : '') + '>' + (b ? '받는 중…' : '다운로드 후 재시작') + '</button>';
      main = '<div class="row"><span class="nm">정식 빌드</span><span class="vs">v' + d.current + ' → <b>v' + d.latest + '</b></span><span class="sp">' + act + '</span></div>' +
        (b === 'download' ? '<div class="bar go" style="--dur:1.5s"><i></i></div>' : '');
    }
    let can;
    if (ui.canary === 'confirm') {
      can = '<div class="plan"><div class="q">v' + esc(c.version) + '을(를) 한 번만 받아 설치합니다.</div>정식 빌드 추적은 그대로 유지돼요.<div class="btns"><button class="act ghost" data-a="c-cancel">취소</button><button class="act" data-a="c-go">받기</button></div></div>';
    } else if (ui.canary === 'busy') {
      can = '<div class="plan"><div class="bar go" style="--dur:1.5s"><i></i></div>v' + esc(c.version) + ' 받는 중…</div>';
    } else if (ui.canary === 'ready' || c.phase === 'ready') {
      can = '<div class="plan"><div class="q">v' + esc(c.version) + ' 준비됨</div>재시작하면 적용돼요.<div class="btns"><button class="act ghost" data-a="c-cancel">나중에</button><button class="act" data-a="c-restart">재시작</button></div></div>';
    } else {
      can = '<div class="under"><button class="lnk" data-a="c-open">최신 canary로 업데이트</button></div>';
    }
    return '<section class="card" aria-label="데스크톱 쉘"><h4 class="card-t">데스크톱 쉘</h4>' + main + can + '</section>';
  }

  /* 2. Harnesses */
  function harnessRow(h) {
    if (ui.checking) return '<div class="row"><span class="sp" style="margin:0">' + hb(h.name) + '</span><span class="nm">' + h.label + '</span><span class="sp"><span class="mut">확인 중…</span></span></div>';
    if (!pending(h)) {
      return '<div class="row slim dim">' + hb(h.name) + '<span class="nm">' + h.label + '</span><span class="vs">' + h.current + '</span><span class="sp"><span class="mut">최신</span></span></div>';
    }
    const busy = ui.busy[h.name];
    const head = (right) => '<div class="row">' + hb(h.name) + '<span class="nm">' + h.label + '</span><span class="vs">' + h.current + ' → <b>' + h.latest + '</b></span><span class="sp">' + right + '</span></div>';
    if (busy) {
      return head('<span class="mut">' + (busy === 'stop' ? '세션 중단 중…' : '업데이트 중…') + '</span>') +
        '<div class="bar go" style="--dur:' + (busy === 'stop' ? '.9s' : '1.5s') + '"><i></i></div>';
    }
    if (ui.fail === h.name) {
      return head('<button class="act" data-a="h-retry" data-n="' + h.name + '">다시 시도</button>') +
        '<div class="sub">실행 파일이 아직 사용 중이에요. 잠시 후 다시 시도하면 대부분 해결됩니다. 세션은 그대로 유지돼요.</div>';
    }
    if (opt.os === 'win') {
      if (ui.confirm === h.name) {
        const list = h.sessions.length ? h.sessions.map((s) => '<div class="sess">' + hb(h.name, true) + esc(s) + '</div>').join('') : '<div class="sub">영향받는 세션 없음</div>';
        return head('') + '<div class="plan"><div class="q">아래 세션을 잠시 멈춘 뒤 업데이트합니다.</div>' + list +
          '<div class="btns"><button class="act ghost" data-a="h-cancel">취소</button><button class="act" data-a="h-go" data-n="' + h.name + '">중단 후 업데이트</button></div></div>';
      }
      return head('<button class="act" data-a="h-confirm" data-n="' + h.name + '">중단 후 업데이트</button>');
    }
    const copied = ui.copied === h.name;
    return head('<button class="act' + (copied ? ' ghost' : '') + '" data-a="h-copy" data-n="' + h.name + '">' + (copied ? '복사됨 ✓' : '명령 복사') + '</button>') +
      '<div class="cmd">' + esc(h.cmd) + '</div>';
  }
  function harnessCard() {
    return '<section class="card" aria-label="하네스"><h4 class="card-t">하네스</h4>' + st.harnesses.map(harnessRow).join('') + '</section>';
  }

  /* 3. Daemon */
  function daemonCard() {
    const dm = st.daemon, b = ui.busy.daemon;
    let right = '<span class="mut">최신</span>';
    if (opt.env === 'web') right = '';
    else if (ui.checking) right = '<span class="mut">확인 중…</span>';
    else if (dm.pending) right = '<button class="act" data-a="dm-restart"' + (b ? ' disabled' : '') + '>' + (b ? '재시작 중…' : '재시작') + '</button>';
    return '<section class="card" aria-label="데몬"><h4 class="card-t">데몬</h4><div class="row"><span class="nm">ws-mcp</span><span class="vs">v' + dm.version + '</span><span class="sp">' + right + '</span></div>' +
      (opt.env === 'web' ? '<div class="sub">웹에서는 버전만 표시됩니다.</div>' : '') + '</section>';
  }

  function packCard() {
    const p = st.packs;
    const txt = ui.checking ? '확인 중…' : (p.updatable ? p.updatable + '개 업데이트 가능 · 총 ' + p.total + '개' : '모두 최신 · 총 ' + p.total + '개');
    return '<section class="card" aria-label="컴패니언 팩"><div class="row"><span class="nm">컴패니언 팩</span><span class="vs">' + txt + '</span><span class="sp"><button class="lnk" data-a="packs" style="opacity:.9">설정에서 보기 →</button></span></div></section>';
  }

  function render() {
    if (!st) return;
    badge();
    let h = '<div class="uphd"><h3>업데이트</h3><span class="chk">' + (ui.checking ? '확인 중…' : rel(st.checkedAt)) + '</span><button class="ibtn' + (ui.checking ? ' spin' : '') + '" data-a="check" aria-label="지금 확인" title="지금 확인">' + ICON_REFRESH + '</button></div>';
    if (st.checkError && opt.state === 'error') h += '<div class="notice">일부 항목을 확인하지 못했어요.<button class="act ghost" data-a="check">다시 확인</button></div>';
    if (opt.env === 'desktop') h += desktopCard();
    h += harnessCard() + daemonCard() + packCard();
    pop.innerHTML = h;
    place();
  }

  function place() {
    const fr = frame.getBoundingClientRect();
    const place1 = (el, btn) => {
      if (el.hidden) return;
      if (fr.width <= 600) { el.style.left = (fr.left + 8) + 'px'; el.style.width = (fr.width - 16) + 'px'; }
      else { el.style.width = ''; el.style.left = Math.max(8, btn.getBoundingClientRect().left - 4) + 'px'; }
    };
    place1(pop, upbtn); place1(gmenu, gear);
  }

  function toggle(el, btn, other, obtn) {
    const open = el.hidden;
    other.hidden = true; obtn.setAttribute('aria-expanded', 'false');
    el.hidden = !open; btn.setAttribute('aria-expanded', String(open));
    if (open) { if (el === pop) render(); else place(); }
  }
  upbtn.addEventListener('click', (e) => { e.stopPropagation(); toggle(pop, upbtn, gmenu, gear); });
  gear.addEventListener('click', (e) => { e.stopPropagation(); toggle(gmenu, gear, pop, upbtn); });
  document.addEventListener('click', (e) => {
    if (e.target.closest('.rpop') || e.target.closest('#shell-bottom') || e.target.closest('#pv')) return;
    pop.hidden = gmenu.hidden = true; upbtn.setAttribute('aria-expanded', 'false'); gear.setAttribute('aria-expanded', 'false');
  });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape') { pop.hidden = gmenu.hidden = true; upbtn.setAttribute('aria-expanded', 'false'); gear.setAttribute('aria-expanded', 'false'); } });

  async function refresh() { const r = await UpdateApi.getStatus(); if (r.ok) st = r.data; render(); }
  async function check() {
    if (ui.checking && opt.state !== 'checking') return;
    ui.checking = true; render();
    const r = await UpdateApi.checkNow();
    if (r.ok) st = r.data;
    ui.checking = opt.state === 'checking'; render();
  }

  gmenu.addEventListener('click', (e) => e.stopPropagation());
  pop.addEventListener('click', async (e) => {
    e.stopPropagation();
    const b = e.target.closest('[data-a]'); if (!b || b.disabled) return;
    const a = b.dataset.a, n = b.dataset.n;
    if (a === 'check') return check();
    if (a === 'd-download') { ui.busy.desktop = 'download'; render(); await UpdateApi.desktopAction('download'); ui.busy.desktop = null; return refresh(); }
    if (a === 'd-restart') { ui.busy.desktop = 'restart'; render(); await UpdateApi.desktopAction('restart'); ui.busy.desktop = null; return refresh(); }
    if (a === 'c-open') { ui.canary = 'confirm'; return render(); }
    if (a === 'c-cancel') { ui.canary = null; return render(); }
    if (a === 'c-go') { ui.canary = 'busy'; render(); await UpdateApi.desktopAction('canary-download'); ui.canary = 'ready'; return refresh(); }
    if (a === 'c-restart') { ui.canary = null; st.desktop.canary.phase = 'idle'; render(); return; }
    if (a === 'dm-restart') { ui.busy.daemon = 1; render(); await UpdateApi.restartDaemon(); ui.busy.daemon = null; return refresh(); }
    if (a === 'h-confirm') { ui.confirm = n; ui.fail = null; return render(); }
    if (a === 'h-cancel') { ui.confirm = null; return render(); }
    if (a === 'h-copy') { ui.copied = n; render(); try { const h = st.harnesses.find((x) => x.name === n); navigator.clipboard && navigator.clipboard.writeText(h.cmd).catch(() => {}); } catch (_) {} setTimeout(() => { ui.copied = null; render(); }, 2000); return; }
    if (a === 'h-go' || a === 'h-retry') {
      ui.confirm = null; ui.fail = null;
      if (a === 'h-go') { ui.busy[n] = 'stop'; render(); await UpdateApi.stopHarness(n); }
      ui.busy[n] = 'update'; render();
      const r = await UpdateApi.runUpdate(n);
      ui.busy[n] = null; if (!r.ok) ui.fail = n;
      return refresh();
    }
  });

  document.getElementById('pv').addEventListener('click', async (e) => {
    const b = e.target.closest('button'); if (!b) return;
    const g = b.parentElement, k = g.dataset.k, v = b.dataset.v;
    g.querySelectorAll('button').forEach((x) => x.classList.toggle('on', x === b));
    opt[k] = v;
    if (k === 'width') { frame.classList.toggle('m', v === 'm'); place(); return; }
    if (k === 'theme') { root.dataset.theme = v; return; }
    if (k === 'state') {
      ui.confirm = null; ui.fail = null; ui.busy = {}; ui.copied = null; ui.canary = null;
      ui.checking = v === 'checking';
      const r = await UpdateApi.setScenario(v === 'checking' ? 'avail' : v); if (r.ok) st = r.data;
    } else { ui.confirm = null; ui.copied = null; }
    render();
  });
  window.addEventListener('resize', place);

  (async function init() { const r = await UpdateApi.setScenario('avail'); if (r.ok) st = r.data; badge(); })();
})();
