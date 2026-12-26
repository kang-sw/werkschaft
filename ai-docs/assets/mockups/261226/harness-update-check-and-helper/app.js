/* UI layer. Talks only to window.HarnessApi (mock-api.js) via { ok, data, error } envelopes. */
(function () {
  'use strict';
  const api = window.HarnessApi;
  const $ = (id) => document.getElementById(id);
  const vp = $('vp');
  let data = null;
  let scenario = 'detected';
  const ui = { pop: false, menu: false, dockPop: false, fold: 'line', foldOpen: false, checking: false, toast: '' };
  const jobs = {}; // name -> { phase: idle|consent|running|manual|done|error, steps: [state], err, label }

  const STEPS = {
    auto: (h) => ['세션 트리 중단', '바이너리 잠금 해제 검증', h.installer + ' 업데이트 실행', '바이너리 재스캔'],
    manual: () => ['세션 트리 중단', '바이너리 잠금 해제 검증', '직접 업데이트 (사용자)', '재스캔'],
  };
  const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
  const needs = (h) => h.current !== h.latest;
  const job = (n) => jobs[n] || (jobs[n] = { phase: 'idle', steps: [], err: null });
  const pending = () => data ? data.harnesses.filter((h) => needs(h) || ['running', 'manual', 'error'].includes(job(h.name).phase)) : [];
  const ago = (ms) => { const h = Math.floor(ms / 3600e3); return h < 1 ? Math.max(1, Math.floor(ms / 60e3)) + '분 전' : h + '시간 전'; };
  const next = () => { const left = data.ttlMs - (Date.now() - data.checkedAt); return Math.max(1, Math.ceil(left / 3600e3)) + '시간 후'; };

  function toast(msg) { ui.toast = msg; render(); setTimeout(() => { if (ui.toast === msg) { ui.toast = ''; render(); } }, 1600); }

  /* ---------- flows ---------- */
  async function runSteps(h, manual) {
    const j = job(h.name);
    const names = manual ? STEPS.manual(h) : STEPS.auto(h);
    j.steps = names.map(() => 'pending'); j.err = null; j.phase = 'running'; j.manual = manual;
    j.steps[0] = 'run'; render();
    const stop = await api.stopHarness(h.name, { consent: true });
    if (!stop.ok) { if (stop.error.code === 'binary_locked') { j.steps[0] = 'done'; j.steps[1] = 'fail'; } else j.steps[0] = 'fail'; j.phase = 'error'; j.err = stop.error; render(); return; }
    j.steps[0] = 'done'; j.steps[1] = 'done';
    if (manual) { j.steps[2] = 'wait'; j.phase = 'manual'; render(); return; }
    j.steps[2] = 'run'; render();
    const up = await api.runUpdate(h.name);
    if (!up.ok) { j.steps[2] = 'fail'; j.phase = 'error'; j.err = up.error; render(); return; }
    j.steps[2] = 'done'; j.steps[3] = 'run'; render();
    const rs = await api.rescan(h.name);
    j.steps[3] = rs.ok ? 'done' : 'fail'; j.phase = rs.ok ? 'done' : 'error'; if (!rs.ok) j.err = rs.error;
    await refresh(); render();
  }
  async function finishManual(h) {
    const j = job(h.name); j.steps[2] = 'done'; j.steps[3] = 'run'; j.phase = 'running'; render();
    const rs = await api.rescan(h.name);
    j.steps[3] = 'done'; j.phase = rs.ok ? 'done' : 'error'; await refresh(); render();
  }
  async function refresh() { const r = await api.getStatus(); if (r.ok) data = r.data; }

  /* ---------- render ---------- */
  function chipSvg() { return ''; }
  function renderChip() {
    const n = pending().length;
    const anyErr = pending().some((h) => job(h.name).phase === 'error');
    const chip = $('chip');
    chip.hidden = n === 0 && !ui.pop;       // zero clutter when nothing to update
    if (n === 0 && !ui.pop) chip.hidden = true;
    $('chipn').textContent = String(n);
    if (anyErr) chip.setAttribute('data-err', ''); else chip.removeAttribute('data-err');
    chip.setAttribute('aria-expanded', String(ui.pop));
    $('gdot').hidden = n === 0;
  }

  function itemHtml(h) {
    const j = job(h.name);
    const upd = needs(h);
    const inst = h.installer ? `<span class="tag">${esc(h.installer)}${h.oneClick ? ' · 원클릭' : ''}</span>` : '<span class="tag warn">직접 설치/미확인</span>';
    const ver = upd ? `<span class="hu-ver">${esc(h.current)} → <b>${esc(h.latest)}</b></span>` : `<span class="hu-ver"><b>${esc(h.latest)}</b></span>`;
    const head = `<div class="hu-row"><span class="hu-name">${esc(h.name)}</span>${ver}<span class="hu-sp"></span>${inst}</div>`;
    const sess = h.sessions.length + h.subagents.length;
    const sub = `<div class="hu-sub">활성 세션 ${h.sessions.length}개 · 서브에이전트 ${h.subagents.length}개 · <span style="font-family:var(--wb-mono)">${esc(h.binPath)}</span></div>`;
    let body = '';
    if (j.phase === 'idle' && upd) {
      body = sub + `<div class="hu-btns">` + (h.oneClick
        ? `<button class="btn pri" data-act="consent" data-n="${h.name}">중단 후 업데이트</button>`
        : `<button class="btn warn" data-act="consent" data-n="${h.name}">세션 중단 (수동 업데이트)</button>`) +
        `<button class="btn ghost" data-act="notes" data-n="${h.name}">릴리스 노트</button></div>` +
        (h.oneClick ? '' : `<div class="note">설치 수단을 확인할 수 없어 자동 업데이트하지 않습니다. 중단 → 직접 업데이트 → 재스캔 순서로 진행합니다.</div>`);
    } else if (j.phase === 'consent') {
      const names = h.sessions.map((s) => `<li>${esc(s.title)}</li>`).join('') + (h.subagents.length ? `<li>서브에이전트: ${h.subagents.map(esc).join(', ')}</li>` : '');
      body = `<div class="consent"><span class="em">${esc(h.name)} 프로세스 트리를 중단합니다 (${sess}개 영향)</span><ul>${names || '<li>영향받는 세션 없음</li>'}</ul>
        <span>대화는 닫히지 않고 중단 후 다음 메시지 시 재개됩니다.</span></div>
        <div class="hu-btns"><button class="btn pri" data-act="go" data-n="${h.name}">동의하고 ${h.oneClick ? '진행' : '중단'}</button><button class="btn ghost" data-act="cancel" data-n="${h.name}">취소</button></div>`;
    } else {
      const names = j.manual || !h.oneClick ? STEPS.manual(h) : STEPS.auto(h);
      const ic = { pending: '', run: '', done: '✓', fail: '!', wait: '…' };
      body = `<ol class="steps">${names.map((nm, i) => `<li data-s="${j.steps[i] || 'pending'}"><span class="ic">${ic[j.steps[i] || 'pending']}</span>${i + 1}. ${esc(nm)}</li>`).join('')}</ol>`;
      if (j.phase === 'manual') {
        const cmd = `# 예시 — 설치한 방식대로 ${h.name} ${h.latest} 로 교체\ncurl -L -o "${h.binPath}" <릴리스 URL>/${h.name}-${h.latest}-windows-x64.exe`;
        body += `<div class="note">세션은 중단되었고 바이너리 잠금이 풀렸습니다. 아래 위치/명령으로 직접 업데이트한 뒤 재스캔하세요.</div>
          <div class="cmd"><code>${esc(cmd).replace(/\n/g, '<br>')}</code><button class="btn mini" data-act="copy" data-n="${h.name}">복사</button></div>
          <div class="hu-btns"><button class="btn pri" data-act="rescan" data-n="${h.name}">업데이트 완료 · 재스캔</button><button class="btn ghost" data-act="cancel" data-n="${h.name}">나중에</button></div>`;
      } else if (j.phase === 'error') {
        const e = j.err || {}; const d = e.detail;
        body += `<div class="errbox"><span class="k">${esc(e.message || '실패')}</span>` +
          (d ? `<span class="m">PID ${d.pid} · ${esc(d.process)}<br>${esc(d.path)}</span>` : '') + `</div>
          <div class="hu-btns"><button class="btn pri" data-act="retry" data-n="${h.name}">잠금 해제 후 재시도</button><button class="btn" data-act="manualfb" data-n="${h.name}">수동 업데이트로 전환</button><button class="btn ghost" data-act="cancel" data-n="${h.name}">닫기</button></div>`;
      } else if (j.phase === 'done') {
        body += `<div class="hu-sub" style="color:var(--wb-ok);font-weight:700">${esc(h.name)} ${esc(h.latest)} 업데이트 완료 · 대화는 다음 메시지에서 재개됩니다.</div>`;
      }
    }
    return `<div class="hu-item" data-h="${h.name}">${head}${body}</div>`;
  }

  function renderPop() {
    const portal = $('portal');
    if (!ui.pop) { portal.innerHTML = ''; return; }
    const list = data.harnesses;
    const act = list.filter((h) => needs(h) || job(h.name).phase !== 'idle');
    const ok = list.filter((h) => !act.includes(h));
    const okHtml = ok.length === 0 ? '' : (ui.fold === 'line'
      ? ok.map((h) => `<div class="hu-item slim"><span class="hu-name">${esc(h.name)}</span><span class="hu-ver"><b>${esc(h.latest)}</b></span><span class="hu-sp"></span><span class="tag ok">최신</span></div>`).join('')
      : `<button class="btn ghost mini fold" data-act="fold">${ui.foldOpen ? '▾' : '▸'} 최신 ${ok.length}개 (${ok.map((h) => esc(h.name) + ' ' + esc(h.latest)).join(', ')})</button>`);
    portal.innerHTML = `<div class="hu-pop" role="dialog" aria-label="하네스 업데이트">
      <div class="hu-hd"><span class="hu-title">하네스 업데이트</span><span class="hu-count">${pending().length}</span><button class="hu-x" data-act="close" aria-label="닫기">✕</button></div>
      <div class="hu-cache"><span>${data.autoCheck ? '24시간 캐시 · ' + ago(Date.now() - data.checkedAt) + ' 확인 · 다음 ' + next() : '자동 확인 꺼짐 · 마지막 ' + ago(Date.now() - data.checkedAt)}</span><span class="sp"></span>
        <button class="btn mini" data-act="check" ${ui.checking ? 'disabled' : ''}>${ui.checking ? '확인 중…' : '지금 다시 확인'}</button></div>
      <div class="hu-list">${act.map(itemHtml).join('')}${ui.fold === 'fold' && ui.foldOpen ? ok.map((h) => `<div class="hu-item slim"><span class="hu-name">${esc(h.name)}</span><span class="hu-ver"><b>${esc(h.latest)}</b></span><span class="hu-sp"></span><span class="tag ok">최신</span></div>`).join('') : ''}${okHtml}</div>
    </div>`;
  }

  function renderMenu() {
    const m = $('gmenu');
    m.hidden = !ui.menu; $('gbtn').setAttribute('aria-expanded', String(ui.menu));
    if (!ui.menu) return;
    const n = pending().length;
    const sum = n ? `업데이트 ${n}건 있음 · ${ago(Date.now() - data.checkedAt)} 확인` : `모두 최신 · ${ago(Date.now() - data.checkedAt)} 확인`;
    m.innerHTML = `<div class="gt">설정</div><button disabled style="opacity:.55"><span class="gmain">테마<span class="gs">다크</span></span></button>
      <div class="gt gt2">하네스 버전</div>
      <button data-act="menu-open"><span class="gmain">하네스 버전<span class="gs">${sum}</span></span><span class="gbadge ${n ? '' : 'ok'}">${n ? n + '건' : '최신'}</span></button>
      <button data-act="check" ${ui.checking ? 'disabled' : ''}><span class="gmain">${ui.checking ? '확인 중…' : '지금 확인'}<span class="gs">다음 자동 확인 ${data.autoCheck ? next() : '—'}</span></span></button>
      <button role="switch" aria-checked="${data.autoCheck}" data-act="auto"><span class="gmain">24시간마다 자동 확인<span class="gs">끄면 수동 확인만 · 원격 조회 없음</span></span><span class="tg"></span></button>`;
  }

  function render() {
    $('dock').hidden = !(scenario === 'coexist' || vp.hasAttribute('data-dockforce'));
    $('talert').hidden = scenario !== 'coexist';
    vp.setAttribute('data-w', scenario === 'coexist' ? 'narrow' : 'wide');
    if (scenario === 'coexist') vp.setAttribute('data-dock', ''); else vp.removeAttribute('data-dock');
    $('dockpop').hidden = !ui.dockPop; $('dockbtn').setAttribute('aria-expanded', String(ui.dockPop));
    renderChip(); renderPop(); renderMenu();
    let t = vp.querySelector('.toast'); if (t) t.remove();
    if (ui.toast) { t = document.createElement('div'); t.className = 'toast'; t.textContent = ui.toast; vp.appendChild(t); }
  }

  /* ---------- events ---------- */
  document.addEventListener('click', async (ev) => {
    const el = ev.target.closest('[data-act]');
    const inside = (id) => ev.target.closest('#' + id);
    if (inside('chip')) { ui.pop = !ui.pop; ui.menu = false; ui.dockPop = false; return render(); }
    if (inside('gbtn')) { ui.menu = !ui.menu; if (ui.menu) { ui.pop = false; ui.dockPop = false; } return render(); }
    if (inside('dockbtn')) { ui.dockPop = !ui.dockPop; if (ui.dockPop) { ui.pop = false; ui.menu = false; } return render(); }
    if (!el) {
      if (!ev.target.closest('.hu-pop') && !ev.target.closest('.gmenu') && !ev.target.closest('.dc-grant-pop') && !ev.target.closest('.sw')) {
        ui.pop = ui.menu = ui.dockPop = false; render();
      }
      return;
    }
    const n = el.dataset.n; const h = n && data.harnesses.find((x) => x.name === n);
    switch (el.dataset.act) {
      case 'close': ui.pop = false; break;
      case 'fold': ui.foldOpen = !ui.foldOpen; break;
      case 'menu-open': ui.menu = false; ui.pop = true; break;
      case 'consent': job(n).phase = 'consent'; break;
      case 'cancel': Object.assign(job(n), { phase: 'idle', steps: [], err: null }); break;
      case 'go': render(); await runSteps(h, !h.oneClick); return;
      case 'retry': render(); await runSteps(h, job(n).manual); return;
      case 'manualfb': render(); await runSteps(h, true); return;
      case 'rescan': await finishManual(h); return;
      case 'copy': try { navigator.clipboard.writeText(el.closest('.cmd').innerText); } catch (e) { /* sandbox */ } return toast('명령을 복사했습니다');
      case 'notes': return toast('릴리스 노트는 새 탭에서 열립니다 (목업)');
      case 'auto': await api.setAutoCheck(!data.autoCheck); await refresh(); break;
      case 'check': ui.checking = true; render(); await api.checkNow(); await refresh(); ui.checking = false; toast('확인 완료 · 방금 확인'); return;
    }
    render();
  });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape') { ui.pop = ui.menu = ui.dockPop = false; render(); } });

  async function setScenario(sc) {
    scenario = sc;
    Object.keys(jobs).forEach((k) => delete jobs[k]);
    const r = await api.setScenario(sc === 'coexist' || sc === 'error' ? sc : sc);
    data = r.data;
    ui.menu = ui.dockPop = false; ui.pop = sc === 'detected' || sc === 'error' || sc === 'coexist'; ui.menu = sc === 'none';
    document.querySelectorAll('[data-sc]').forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.sc === sc)));
    $('note').textContent = {
      detected: '칩은 #slot-bot-right 안 사용량 필(.bu) 앞에 위치. 팝오버는 fixed 포털(우측 14px, 바 위 12px)이라 .bot-right overflow 에 잘리지 않음. “중단 후 업데이트”(claude) / “세션 중단 (수동 업데이트)”(codex) 를 눌러 흐름 확인.',
      none: '업데이트 없음: 우하단 칩은 완전히 숨김(hidden). 글로벌 메뉴(.gmenu)에는 버전 요약·지금 확인·24시간 자동 확인 토글이 남음 (데스크톱/브라우저 공통).',
      error: '잠금 실패: claude 의 “중단 후 업데이트”를 눌러보세요. 단계 2에서 외부 프로세스(PID)가 바이너리를 잡고 있어 실패 → “잠금 해제 후 재시도” 시 성공.',
      coexist: '좁은 폭(520px) + 권한 폴백 도크 + .talert 동시 표시. 업데이트 팝오버는 도크 위로 쌓이고(겹침 없음) 도크 팝오버와는 상호 배타적으로 열림. 좁은 폭에서 칩은 아이콘+수로 압축.',
    }[sc];
    render();
  }
  document.getElementById('sw').addEventListener('click', (e) => {
    const b = e.target.closest('button'); if (!b) return;
    const set = (attr, fn) => { document.querySelectorAll('[' + attr + ']').forEach((x) => x.setAttribute('aria-pressed', String(x === b))); fn(b.getAttribute(attr)); };
    if (b.dataset.sc) setScenario(b.dataset.sc);
    else if (b.dataset.theme) set('data-theme', (v) => { document.documentElement.setAttribute('data-theme', v); });
    else if (b.dataset.chip) set('data-chip', (v) => { vp.setAttribute('data-chip', v); });
    else if (b.dataset.fold) set('data-fold', (v) => { ui.fold = v; ui.foldOpen = false; render(); });
  });

  setScenario('detected');
})();
