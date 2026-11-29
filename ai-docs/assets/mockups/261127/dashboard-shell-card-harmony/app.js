(() => {
  'use strict';

  const root = document.documentElement;
  const variantDescEl = document.getElementById('m-variant-desc');
  const themeLblEl = document.getElementById('m-theme-lbl');
  const compToggleBtn = document.getElementById('m-comp-toggle');
  const compLblEl = document.getElementById('m-comp-lbl');
  const railToggleBtn = document.getElementById('m-rail-toggle');
  const railToggleLbl = railToggleBtn ? railToggleBtn.querySelector('[data-rail-toggle-lbl]') : null;
  const splitter = document.getElementById('rail-splitter');
  const usageTrigger = document.getElementById('usage-trigger');
  const popover = document.getElementById('usage-popover');
  const closePopBtn = document.getElementById('up-close');

  const VARIANT_META = {
    before: {
      desc: '현재 쉘: 0 0 8px 8px 매달린 탭 + -34px 돌출 플로팅 레일 + 네온 활성 링',
      defaultWidth: 274
    },
    d: {
      desc: 'D안: 무경계 외곽 쉘(#111216) → 12px 스테이지 웰 → 기존 12px 카드 3단 동심원 조화',
      defaultWidth: 280
    },
    e: {
      desc: 'E안: 일체형 플랫 타이틀바 + 동일 Y선 정렬 12px 토널 아일랜드(레일·대화·보드)',
      defaultWidth: 276
    },
    f: {
      desc: 'F안: 0px 직각 IDE 쉘 + 내부 카드 8px 곡률·1px 림·32px 헤더 스트립 조율',
      defaultWidth: 280
    }
  };

  const SLOTS = {
    default: {
      label: '기본 · work',
      short: 'work',
      metrics: { 'cl-wk': 81, 'co-wk': 14, 'wk-5h': 12, 'wk-wk': 46 }
    },
    secondary: {
      label: '보조 · personal',
      short: 'personal',
      metrics: { 'cl-wk': 22, 'co-wk': 5, 'wk-5h': 4, 'wk-wk': 18 }
    },
    team: {
      label: '예비 · team',
      short: 'team',
      metrics: { 'cl-wk': 49, 'co-wk': 28, 'wk-5h': 9, 'wk-wk': 31 }
    }
  };

  let railWidth = VARIANT_META.d.defaultWidth;

  function applyRailWidth(px) {
    railWidth = Math.max(220, Math.min(360, Math.round(px)));
    root.style.setProperty('--rail-w', `${railWidth}px`);
  }

  function closePopover() {
    if (!popover || popover.hidden) return;
    popover.hidden = true;
    if (usageTrigger) usageTrigger.setAttribute('aria-expanded', 'false');
  }

  function openPopover() {
    if (!popover || !usageTrigger) return;
    const rect = usageTrigger.getBoundingClientRect();
    const popW = 318;
    const vw = window.innerWidth;
    popover.hidden = false;
    let left = rect.left + (rect.width - popW) / 2;
    if (left < 10) left = 10;
    if (left + popW > vw - 10) left = vw - popW - 10;
    popover.style.left = `${Math.round(left)}px`;
    popover.style.top = `${Math.round(rect.bottom + 6)}px`;
    usageTrigger.setAttribute('aria-expanded', 'true');
  }

  function setVariant(v) {
    if (!VARIANT_META[v]) return;
    closePopover();
    root.setAttribute('data-variant', v);
    applyRailWidth(VARIANT_META[v].defaultWidth);

    document.querySelectorAll('[data-set-variant]').forEach((tab) => {
      const on = tab.dataset.setVariant === v;
      tab.classList.toggle('is-on', on);
      tab.setAttribute('aria-selected', on ? 'true' : 'false');
    });

    document.querySelectorAll('[data-hl-variant]').forEach((row) => {
      row.classList.toggle('is-active', row.dataset.hlVariant === v);
    });

    if (variantDescEl) variantDescEl.textContent = VARIANT_META[v].desc;
  }

  function setTheme(theme) {
    const next = theme === 'light' ? 'light' : 'dark';
    root.setAttribute('data-theme', next);
    if (themeLblEl) themeLblEl.textContent = next === 'dark' ? 'Dark' : 'Light';
    const btn = document.getElementById('m-theme-toggle');
    if (btn) btn.setAttribute('aria-pressed', next === 'light' ? 'true' : 'false');
  }

  function setCompanion(on) {
    root.setAttribute('data-companion', on ? 'on' : 'off');
    if (compToggleBtn) {
      compToggleBtn.classList.toggle('is-on', on);
      compToggleBtn.setAttribute('aria-pressed', on ? 'true' : 'false');
    }
    if (compLblEl) compLblEl.textContent = on ? '컴패니언 ON' : '컴패니언 OFF';
  }

  function setRailCollapsed(collapsed) {
    root.setAttribute('data-rail-collapsed', collapsed ? 'true' : 'false');
    if (railToggleBtn) railToggleBtn.setAttribute('aria-pressed', collapsed ? 'true' : 'false');
    if (railToggleLbl) railToggleLbl.textContent = collapsed ? '레일 펼치기' : '레일 접기';
  }

  function toggleRail() {
    setRailCollapsed(root.getAttribute('data-rail-collapsed') !== 'true');
  }

  function selectSession(row) {
    if (!row) return;
    document.querySelectorAll('.rail .rs').forEach((el) => {
      const on = el === row;
      el.classList.toggle('cur', on);
      if (on) el.setAttribute('aria-current', 'page');
      else el.removeAttribute('aria-current');
    });

    const name = row.dataset.name || '기능 2';
    const seq = row.dataset.seq || '#42';
    const parent = row.dataset.parent || '';
    const ws = row.dataset.ws || 'devenv';

    const nameEl = document.getElementById('top-session-name');
    const seqEl = document.getElementById('top-session-seq');
    const wsEl = document.getElementById('top-ws-name');
    const parentBtn = document.getElementById('btn-parent');
    const parentNameEl = document.getElementById('top-parent-name');
    const parentInlineEl = document.getElementById('top-parent-inline');
    const crumbSep = document.getElementById('top-crumb-sep');
    const ctxEl = document.getElementById('chat-session-ctx');

    if (nameEl) nameEl.textContent = name;
    if (seqEl) seqEl.textContent = seq;
    if (wsEl) wsEl.textContent = ws;
    if (ctxEl) ctxEl.textContent = `${name} · ${seq}`;

    const hasParent = Boolean(parent);
    if (parentBtn) parentBtn.style.display = hasParent ? '' : 'none';
    if (crumbSep) crumbSep.style.display = hasParent ? '' : 'none';
    if (parentNameEl && hasParent) parentNameEl.textContent = parent;
    if (parentInlineEl && hasParent) parentInlineEl.textContent = parent;
  }

  function selectSlot(slotKey) {
    const slot = SLOTS[slotKey];
    if (!slot) return;

    document.querySelectorAll('.slot-pill').forEach((btn) => {
      const on = btn.dataset.slot === slotKey;
      btn.classList.toggle('is-on', on);
      btn.setAttribute('aria-checked', on ? 'true' : 'false');
    });

    const caption = document.getElementById('up-slot-caption');
    if (caption) caption.textContent = `활성 슬롯: ${slot.label}`;
    const chip = document.getElementById('top-slot-chip');
    if (chip) chip.textContent = slot.short;

    Object.entries(slot.metrics).forEach(([k, val]) => {
      document.querySelectorAll(`[data-u="${k}"]`).forEach((el) => { el.textContent = `${val}%`; });
      document.querySelectorAll(`[data-up-val="${k}"]`).forEach((el) => { el.textContent = `${val}%`; });
      document.querySelectorAll(`[data-up-bar="${k}"]`).forEach((bar) => {
        bar.style.width = `${Math.max(3, val)}%`;
      });
    });
  }

  // Event bindings
  document.querySelectorAll('[data-set-variant]').forEach((tab) => {
    tab.addEventListener('click', () => setVariant(tab.dataset.setVariant));
  });

  const themeBtn = document.getElementById('m-theme-toggle');
  if (themeBtn) {
    themeBtn.addEventListener('click', () => {
      setTheme(root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark');
    });
  }

  if (compToggleBtn) {
    compToggleBtn.addEventListener('click', () => {
      setCompanion(root.getAttribute('data-companion') !== 'on');
    });
  }

  if (railToggleBtn) railToggleBtn.addEventListener('click', toggleRail);
  document.querySelectorAll('[data-action="toggle-rail"]').forEach((btn) => {
    btn.addEventListener('click', toggleRail);
  });

  // Workspace expand/collapse
  document.querySelectorAll('.rws > .wsbar').forEach((bar) => {
    bar.addEventListener('click', () => {
      const ws = bar.closest('.rws');
      if (!ws) return;
      const collapsed = ws.classList.toggle('is-col');
      bar.setAttribute('aria-expanded', collapsed ? 'false' : 'true');
    });
  });

  // Fold buttons visual toggle
  document.querySelectorAll('.rfh').forEach((btn) => {
    btn.addEventListener('click', () => {
      const expanded = btn.getAttribute('aria-expanded') === 'true';
      document.querySelectorAll('.rfh').forEach((b) => b.setAttribute('aria-expanded', 'false'));
      if (!expanded) btn.setAttribute('aria-expanded', 'true');
    });
  });

  // Unregistered workspaces disclosure
  const unregBtn = document.getElementById('btn-unreg');
  const unregList = document.getElementById('unreg-list');
  if (unregBtn && unregList) {
    unregBtn.addEventListener('click', () => {
      const next = unregList.hidden;
      unregList.hidden = !next;
      unregBtn.setAttribute('aria-expanded', next ? 'true' : 'false');
    });
  }

  // Session selection & parent jump
  document.querySelectorAll('.rail .rs').forEach((row) => {
    row.addEventListener('click', () => selectSession(row));
  });
  const parentBtn = document.getElementById('btn-parent');
  if (parentBtn) {
    parentBtn.addEventListener('click', () => {
      const mainRow = document.querySelector('.rail .rs[data-session-id="main"]');
      if (mainRow) selectSession(mainRow);
    });
  }

  // Interactive policy (1710) option highlight
  const pickedLbl = document.getElementById('policy-picked-lbl');
  document.querySelectorAll('.popt').forEach((opt) => {
    opt.addEventListener('click', () => {
      document.querySelectorAll('.popt').forEach((o) => o.classList.toggle('is-picked', o === opt));
      const key = opt.dataset.opt || 'd';
      if (pickedLbl) pickedLbl.textContent = `선택됨: ${key}${key === 'd' ? ' (추천)' : ''}`;
    });
  });

  // Usage popover
  if (usageTrigger) {
    usageTrigger.addEventListener('click', (e) => {
      e.stopPropagation();
      if (popover && !popover.hidden) closePopover();
      else openPopover();
    });
  }
  if (closePopBtn) closePopBtn.addEventListener('click', closePopover);
  document.querySelectorAll('.slot-pill').forEach((btn) => {
    btn.addEventListener('click', () => selectSlot(btn.dataset.slot));
  });
  document.addEventListener('click', (e) => {
    if (!popover || popover.hidden) return;
    if (popover.contains(e.target) || (usageTrigger && usageTrigger.contains(e.target))) return;
    closePopover();
  });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape') closePopover(); });
  window.addEventListener('resize', () => { if (popover && !popover.hidden) openPopover(); });

  // Draggable rail splitter (220px–360px across D, E, F)
  if (splitter) {
    let startX = 0;
    let startW = railWidth;
    let dragging = false;

    splitter.addEventListener('pointerdown', (e) => {
      if (root.getAttribute('data-variant') === 'before') return;
      dragging = true;
      startX = e.clientX;
      startW = railWidth;
      splitter.classList.add('is-dragging');
      document.body.classList.add('is-resizing');
      splitter.setPointerCapture(e.pointerId);
    });
    splitter.addEventListener('pointermove', (e) => {
      if (!dragging) return;
      applyRailWidth(startW + (e.clientX - startX));
    });
    const endDrag = (e) => {
      if (!dragging) return;
      dragging = false;
      splitter.classList.remove('is-dragging');
      document.body.classList.remove('is-resizing');
      if (e && splitter.hasPointerCapture(e.pointerId)) splitter.releasePointerCapture(e.pointerId);
    };
    splitter.addEventListener('pointerup', endDrag);
    splitter.addEventListener('pointercancel', endDrag);
    splitter.addEventListener('keydown', (e) => {
      if (e.key === 'ArrowLeft') { e.preventDefault(); applyRailWidth(railWidth - 12); }
      if (e.key === 'ArrowRight') { e.preventDefault(); applyRailWidth(railWidth + 12); }
    });
  }

  // Query param hooks for headless Chrome verification
  const params = new URLSearchParams(window.location.search);
  const qVariant = params.get('variant');
  const qTheme = params.get('theme');
  const qComp = params.get('comp');
  const qPop = params.get('pop');
  const qScrollEnd = params.get('scrollend');

  root.classList.add('is-booting');
  setVariant(VARIANT_META[qVariant] ? qVariant : 'd');
  setTheme(qTheme === 'light' ? 'light' : 'dark');
  setCompanion(qComp !== 'off');
  // Force style flush so initial query-driven state paints without mid-transition lag
  void root.offsetWidth;
  root.classList.remove('is-booting');

  if (qPop === '1') {
    requestAnimationFrame(() => openPopover());
  }
  if (qScrollEnd === '1') {
    const rlist = document.getElementById('rlist');
    if (rlist) requestAnimationFrame(() => { rlist.scrollTop = rlist.scrollHeight; });
  }
})();
