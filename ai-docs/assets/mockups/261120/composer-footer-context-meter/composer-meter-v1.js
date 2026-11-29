(() => {
  const HARNESS = {
    claude: { label: 'Claude', permSupported: true, permTip: '',
      models: [['opus-4.6', '200K/1M'], ['sonnet-4.6', '200K/1M'], ['haiku-4.5', '200K']],
      efforts: [['low', 'fast'], ['medium', 'balanced'], ['high', 'deep'], ['max', 'full']],
      perms: [['default', 'ask'], ['acceptEdits', 'edits'], ['plan', 'read-only'], ['bypassPermissions', 'auto']] },
    codex: { label: 'Codex', permSupported: true, permTip: '',
      models: [['gpt-5.4', '1M'], ['gpt-5.3-codex', '400K'], ['o4-mini', '200K']],
      efforts: [['low', 'quick'], ['medium', 'standard'], ['high', 'deep'], ['xhigh', 'max']],
      perms: [['suggest', 'ask'], ['auto-edit', 'workspace'], ['full-auto', 'sandbox'], ['danger-full', 'unrestricted']] },
    agy: { label: 'AGY', permSupported: true, permTip: '',
      models: [['gemini-4-hydrogen', '1M'], ['claude-opus-4.6', '1M'], ['gemini-3.5-flash', '1M']],
      efforts: [['low', 'fast'], ['medium', 'balanced'], ['high', 'deep']],
      perms: [['ask', 'prompt'], ['workspace-write', 'edits'], ['full-auto', 'auto']] },
    pi: { label: 'Pi', permSupported: false, permTip: 'Pi has no native permission mode',
      models: [['pi-sonnet-4.6', '200K'], ['pi-opus-4.6', '1M'], ['pi-local-qwen', '128K']],
      efforts: [['off', 'none'], ['minimal', 'lite'], ['medium', 'std'], ['high', 'deep']],
      perms: [['n/a', 'fixed']] }
  };
  const S = {
    theme: 'dark', width: 'normal', harness: 'claude', role: 'lead', tokens: 51293,
    openPop: null,
    sel: {
      claude: { model: 'opus-4.6', effort: 'high', perm: 'acceptEdits' },
      codex:  { model: 'gpt-5.4', effort: 'high', perm: 'auto-edit' },
      agy:    { model: 'gemini-4-hydrogen', effort: 'high', perm: 'workspace-write' },
      pi:     { model: 'pi-sonnet-4.6', effort: 'medium', perm: 'n/a' }
    }
  };
  const CHEV = '<svg class="chev" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M3 4.5 6 7.5 9 4.5"/></svg>';
  const LOCK = '<svg class="lock" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="2.5" y="5.5" width="7" height="5" rx="1.2"/><path d="M4 5.5V4a2 2 0 1 1 4 0v1.5"/></svg>';
  const fmtTok = n => n == null ? '?' : n >= 1000000 ? (n / 1000000).toFixed(n % 1000000 === 0 ? 1 : 2) + 'M' : n >= 1000 && n % 1000 === 0 ? (n / 1000) + 'K' : n.toLocaleString('en-US');
  const limits = () => S.role === 'child' ? { soft: 90000, hard: 150000, native: 1000000 } : { soft: 110000, hard: 180000, native: 1000000 };

  function meterHtml(opts) {
    const { cur, soft, hard, native, compact, label } = opts;
    const unknown = cur == null;
    const n1 = Math.round(soft + (hard - soft) / 3);
    const n2 = Math.round(soft + (2 * (hard - soft)) / 3);
    const pct = unknown ? null : Math.round((cur / hard) * 100);
    const fillPct = unknown ? 0 : Math.min(100, Math.max(0, (cur / hard) * 100));
    const cls = unknown ? 'unknown' : cur > hard ? 'crit' : cur >= soft ? 'warn' : '';
    const flag = unknown ? 'Unknown' : cur > hard ? 'Over Hard' : cur >= n2 ? 'Nudge 2/3' : cur >= n1 ? 'Nudge 1/3' : cur >= soft ? 'Soft Crossed' : '';
    const pSoft = (soft / hard) * 100, pN1 = (n1 / hard) * 100, pN2 = (n2 / hard) * 100;
    const nativeSpan = native && native !== hard ? `<span class="sb-native"> (${fmtTok(native)})</span>` : '';
    const tip = `<div class="ctx-tip" role="tooltip"><div class="ctx-tip-grid">
      <span>Current</span><span>${unknown ? 'Unknown' : fmtTok(cur)}</span>
      <span>Soft advisory</span><span>${fmtTok(soft)}</span>
      <span>Nudge 1/3</span><span>${fmtTok(n1)}</span>
      <span>Nudge 2/3</span><span>${fmtTok(n2)}</span>
      <span>Hard compact</span><span>${fmtTok(hard)}</span>
      <span>Native window</span><span>${fmtTok(native || hard)}</span>
    </div></div>`;
    return `<div class="r-ctx${compact ? ' is-compact' : ''}">
      <div class="sb-ctx ${cls}" tabindex="0" aria-label="${label || 'Context usage'}">
        <span class="sb-pct">${unknown ? '?' : pct + '%'}</span>
        <div class="sb-bar" aria-hidden="true">
          <i class="fill" style="width:${fillPct.toFixed(1)}%"></i>
          <u class="m-soft" style="left:${pSoft.toFixed(1)}%" title="Soft ${fmtTok(soft)}"></u>
          <u class="m-tick" style="left:${pN1.toFixed(1)}%" title="Nudge 1/3 ${fmtTok(n1)}"></u>
          <u class="m-tick" style="left:${pN2.toFixed(1)}%" title="Nudge 2/3 ${fmtTok(n2)}"></u>
        </div>
        <span class="sb-tok">${unknown ? '? / ' + fmtTok(hard) : fmtTok(cur) + ' / ' + fmtTok(hard)}${nativeSpan}</span>
        ${flag ? `<span class="sb-flag">${flag}</span>` : ''}
      </div>${tip}
    </div>`;
  }

  function footerPillsHtml(hKey, role, interactive) {
    const h = HARNESS[hKey], sel = S.sel[hKey], isChild = role === 'child';
    const childTip = 'Child settings are fixed at spawn (read-only preview)';
    const slots = [
      { key: 'model', label: 'Model', val: sel.model, dis: isChild, tip: isChild ? childTip : 'Switch model', opts: h.models },
      { key: 'effort', label: 'Effort', val: sel.effort, dis: isChild, tip: isChild ? childTip : 'Switch reasoning effort', opts: h.efforts },
      { key: 'perm', label: 'Permission', val: sel.perm, dis: isChild || !h.permSupported, tip: isChild ? childTip : (h.permSupported ? 'Switch permission mode' : h.permTip), opts: h.perms }
    ];
    return slots.map(sl => {
      const open = interactive && !sl.dis && S.openPop === sl.key;
      const pop = open ? `<div class="fpop" role="listbox" aria-label="${sl.label}">${
        `<div class="fpop-hd">${h.label} ${sl.label}</div>` +
        sl.opts.map(([v, sub]) => `<button type="button" class="fpop-opt" data-slot="${sl.key}" data-val="${v}" role="option" aria-selected="${v === sl.val}"><span>${v}</span><span class="fpop-sub">${sub}</span></button>`).join('')
      }</div>` : '';
      return `<div class="fpill-wrap"><button type="button" class="fpill"${interactive ? ` data-pop="${sl.key}"` : ''} aria-expanded="${open}"${sl.dis ? ' disabled' : ''} title="${sl.tip}"><span class="pk">${sl.label}</span><span class="pv">${sl.val}</span>${sl.dis ? LOCK : CHEV}</button>${pop}</div>`;
    }).join('');
  }

  function renderPrimary() {
    const lim = limits(), shell = document.getElementById('primary-shell');
    shell.className = 'composer-shell' + (S.width === 'narrow' ? ' w-narrow' : S.width === 'rail' ? ' w-rail' : '');
    const isChild = S.role === 'child';
    document.getElementById('primary-ctx').innerHTML = meterHtml({ cur: S.tokens, ...lim, compact: S.width !== 'normal', label: 'Primary context meter' });
    document.getElementById('primary-pills').innerHTML = footerPillsHtml(S.harness, S.role, true);
    document.getElementById('primary-role-tag').textContent = isChild ? 'CHILD READ-ONLY' : HARNESS[S.harness].label.toUpperCase() + ' LEAD';
    const ta = document.getElementById('primary-input'), send = document.getElementById('primary-send');
    ta.disabled = isChild; send.disabled = isChild;
    ta.placeholder = isChild ? 'Child session preview — input and footer controls locked' : `Message ${HARNESS[S.harness].label} lead...`;
    document.getElementById('slider-val').textContent = `${fmtTok(S.tokens)} / ${fmtTok(lim.hard)}`;
    document.getElementById('stage-meta').innerHTML = `<span>Role: <strong>${isChild ? 'Child Preview (worker thresholds)' : 'Lead (editable)'}</strong></span><span>Soft: <strong>${fmtTok(lim.soft)}</strong></span><span>Hard: <strong>${fmtTok(lim.hard)}</strong></span><span>Native: <strong>${fmtTok(lim.native)}</strong></span>`;
  }

  function renderGallery() {
    const states = [
      ['Normal', '28% — below soft', { cur: 51293, soft: 110000, hard: 180000, native: 1000000 }],
      ['Soft Crossed', '66% — warn glow', { cur: 118800, soft: 110000, hard: 180000, native: 1000000 }],
      ['Past 1/3 & 2/3', '84% — past 1/3, near 2/3', { cur: 151200, soft: 110000, hard: 180000, native: 1000000 }],
      ['Overflow', '105% — clamped crit', { cur: 189000, soft: 110000, hard: 180000, native: 1000000 }],
      ['Hard == Native', '45% — no parenthetical', { cur: 90000, soft: 120000, hard: 200000, native: 200000 }],
      ['Unknown', '? — uninitialized', { cur: null, soft: 110000, hard: 180000, native: 1000000 }],
      ['Narrow / Rail', '66% — native hidden', { cur: 118800, soft: 110000, hard: 180000, native: 1000000, compact: true }]
    ];
    document.getElementById('state-gallery').innerHTML = states.map(([t, s, o]) => `<div class="srow"><div class="srow-lbl">${t}<small>${s}</small></div><div class="${o.compact ? 'srow-compact' : ''}">${meterHtml(o)}</div></div>`).join('');
    const frows = [
      ['Claude', 'Lead editable', 'claude', 'lead'],
      ['Codex', 'Lead editable', 'codex', 'lead'],
      ['AGY', 'Lead editable', 'agy', 'lead'],
      ['Pi', 'Perm disabled + lock', 'pi', 'lead'],
      ['Child Preview', 'All 3 pills locked', 'claude', 'child']
    ];
    document.getElementById('foot-gallery').innerHTML = frows.map(([t, s, h, r]) => `<div class="frow"><div class="srow-lbl">${t}<small>${s}</small></div><div class="fpills">${footerPillsHtml(h, r, false)}</div></div>`).join('');
    document.getElementById('after-demo-ctx').innerHTML = meterHtml({ cur: 51293, soft: 110000, hard: 180000, native: 1000000 });
    document.getElementById('after-demo-pills').innerHTML = footerPillsHtml('claude', 'lead', false);
  }

  function syncButtons() {
    document.documentElement.dataset.theme = S.theme;
    document.querySelectorAll('[data-bind]').forEach(b => {
      b.setAttribute('aria-pressed', String(S[b.dataset.bind] === b.dataset.val));
    });
  }

  document.addEventListener('click', e => {
    const b = e.target.closest('[data-bind]');
    if (b) { S[b.dataset.bind] = b.dataset.val; S.openPop = null; syncButtons(); renderPrimary(); return; }
    const popBtn = e.target.closest('[data-pop]');
    if (popBtn && !popBtn.disabled) {
      const k = popBtn.dataset.pop;
      S.openPop = S.openPop === k ? null : k;
      renderPrimary();
      return;
    }
    const opt = e.target.closest('.fpop-opt');
    if (opt) {
      S.sel[S.harness][opt.dataset.slot] = opt.dataset.val;
      S.openPop = null;
      renderPrimary();
      return;
    }
    if (S.openPop && !e.target.closest('.fpill-wrap')) { S.openPop = null; renderPrimary(); }
  });
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape' && S.openPop) { S.openPop = null; renderPrimary(); }
  });
  document.getElementById('tok-slider').addEventListener('input', e => {
    S.tokens = Number(e.target.value);
    renderPrimary();
  });
  syncButtons(); renderPrimary(); renderGallery();
})();
