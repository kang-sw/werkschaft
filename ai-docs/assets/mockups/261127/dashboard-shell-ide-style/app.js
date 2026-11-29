(() => {
  'use strict';

  const root = document.documentElement;
  const variantDescEl = document.getElementById('m-variant-desc');
  const themeLblEl = document.getElementById('m-theme-lbl');
  const railToggleBtn = document.getElementById('m-rail-toggle');
  const railToggleLbl = railToggleBtn ? railToggleBtn.querySelector('[data-rail-toggle-lbl]') : null;
  const splitter = document.getElementById('rail-splitter');
  const popover = document.getElementById('usage-popover');
  const closePopBtn = document.getElementById('up-close');

  const VARIANT_META = {
    before: {
      desc: '현재 쉘: 12px 플로팅 레일(-44px 단차) + 0 0 8px 8px 매달린 탭 + 네온 활성 링',
      defaultWidth: 274
    },
    a: {
      desc: 'A안 · VS Code / Cursor: 통합 36px 타이틀바 + 하단 24px 상태바(사용량 이동) + 플러시 익스플로러',
      defaultWidth: 268
    },
    b: {
      desc: 'B안 · JetBrains New UI: 좌측 42px 액티비티 바 + 38px 통합 헤더 + 도킹 도구 창',
      defaultWidth: 264
    },
    c: {
      desc: 'C안 · Visual Studio / Zed: 34px 연속 정밀 그리드 + 0px 외곽 여백 + 수직 분할선 정렬',
      defaultWidth: 276
    }
  };

  const SLOTS = {
    default: {
      label: '기본 · work',
      short: '기본',
      custom: false,
      metrics: { 'cl-wk': 81, 'co-wk': 0, 'ag-gem-5h': 3, 'ag-gem-wk': 53, 'ag-cg-wk': 35 }
    },
    secondary: {
      label: '보조 · personal',
      short: '보조',
      custom: true,
      metrics: { 'cl-wk': 24, 'co-wk': 12, 'ag-gem-5h': 1, 'ag-gem-wk': 18, 'ag-cg-wk': 9 }
    },
    team: {
      label: '예비 · team',
      short: '예비',
      custom: true,
      metrics: { 'cl-wk': 47, 'co-wk': 5, 'ag-gem-5h': 6, 'ag-gem-wk': 29, 'ag-cg-wk': 14 }
    }
  };

  let activeTrigger = null;
  let railWidth = VARIANT_META.a.defaultWidth;

  function applyRailWidth(px) {
    railWidth = Math.max(220, Math.min(360, Math.round(px)));
    root.style.setProperty('--rail-w', `${railWidth}px`);
  }

  function closePopover() {
    if (!popover || popover.hidden) return;
    popover.hidden = true;
    document.querySelectorAll('[data-usage-trigger]').forEach((btn) => {
      btn.setAttribute('aria-expanded', 'false');
    });
    activeTrigger = null;
  }

  function positionPopover(trigger) {
    if (!popover || !trigger) return;
    const rect = trigger.getBoundingClientRect();
    const popW = 316;
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const openUp = trigger.dataset.usageTrigger === 'bottom';

    popover.hidden = false;
    const popH = popover.offsetHeight || 260;

    let left = rect.right - popW;
    if (left < 10) left = Math.max(10, rect.left);
    if (left + popW > vw - 10) left = vw - popW - 10;

    let top;
    if (openUp) {
      top = Math.max(10, rect.top - popH - 6);
    } else {
      top = Math.min(vh - popH - 10, rect.bottom + 6);
    }

    popover.style.left = `${Math.round(left)}px`;
    popover.style.top = `${Math.round(top)}px`;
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

    if (variantDescEl) {
      variantDescEl.textContent = VARIANT_META[v].desc;
    }
  }

  function setTheme(theme) {
    const next = theme === 'light' ? 'light' : 'dark';
    root.setAttribute('data-theme', next);
    if (themeLblEl) themeLblEl.textContent = next === 'dark' ? 'Dark' : 'Light';
    const btn = document.getElementById('m-theme-toggle');
    if (btn) btn.setAttribute('aria-pressed', next === 'light' ? 'true' : 'false');
  }

  function setRailCollapsed(collapsed) {
    root.setAttribute('data-rail-collapsed', collapsed ? 'true' : 'false');
    if (railToggleBtn) railToggleBtn.setAttribute('aria-pressed', collapsed ? 'true' : 'false');
    if (railToggleLbl) railToggleLbl.textContent = collapsed ? '레일 펼치기' : '레일 접기';
    document.querySelectorAll('.jb-act-btn[data-action="toggle-rail"]').forEach((btn) => {
      btn.classList.toggle('is-active', !collapsed);
      btn.setAttribute('aria-pressed', !collapsed ? 'true' : 'false');
    });
  }

  function toggleRail() {
    const isCollapsed = root.getAttribute('data-rail-collapsed') === 'true';
    setRailCollapsed(!isCollapsed);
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

    document.querySelectorAll('[data-slot-pill-mini]').forEach((el) => {
      el.textContent = slot.short;
    });
    document.querySelectorAll('[data-usage-trigger]').forEach((btn) => {
      btn.dataset.slotActive = slot.custom ? 'custom' : 'default';
    });

    Object.entries(slot.metrics).forEach(([k, val]) => {
      document.querySelectorAll(`[data-u="${k}"]`).forEach((el) => {
        el.textContent = `${val}%`;
      });
      document.querySelectorAll(`[data-up-val="${k}"]`).forEach((el) => {
        el.textContent = `${val}%`;
      });
      document.querySelectorAll(`[data-up-bar="${k}"]`).forEach((bar) => {
        bar.style.width = `${Math.max(2, val)}%`;
      });
    });
  }

  // Variant tabs
  document.querySelectorAll('[data-set-variant]').forEach((tab) => {
    tab.addEventListener('click', () => setVariant(tab.dataset.setVariant));
  });

  // Theme toggles
  const mThemeBtn = document.getElementById('m-theme-toggle');
  if (mThemeBtn) {
    mThemeBtn.addEventListener('click', () => {
      setTheme(root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark');
    });
  }
  document.querySelectorAll('[data-action="toggle-theme"]').forEach((btn) => {
    btn.addEventListener('click', () => {
      setTheme(root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark');
    });
  });

  // Rail collapse toggles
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

  // Fold buttons visual toggle (보관 / 삭제됨)
  document.querySelectorAll('.rfh').forEach((btn) => {
    btn.addEventListener('click', () => {
      const expanded = btn.getAttribute('aria-expanded') === 'true';
      document.querySelectorAll('.rfh').forEach((b) => b.setAttribute('aria-expanded', 'false'));
      if (!expanded) btn.setAttribute('aria-expanded', 'true');
    });
  });

  // Session selection & Parent jump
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

  // Usage popover triggers
  document.querySelectorAll('[data-usage-trigger]').forEach((btn) => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      if (activeTrigger === btn && !popover.hidden) {
        closePopover();
        return;
      }
      activeTrigger = btn;
      document.querySelectorAll('[data-usage-trigger]').forEach((b) => {
        b.setAttribute('aria-expanded', b === btn ? 'true' : 'false');
      });
      positionPopover(btn);
    });
  });

  if (closePopBtn) closePopBtn.addEventListener('click', closePopover);

  document.querySelectorAll('.slot-pill').forEach((btn) => {
    btn.addEventListener('click', () => selectSlot(btn.dataset.slot));
  });

  document.addEventListener('click', (e) => {
    if (!popover || popover.hidden) return;
    if (popover.contains(e.target)) return;
    if (activeTrigger && activeTrigger.contains(e.target)) return;
    closePopover();
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') closePopover();
  });

  window.addEventListener('resize', () => {
    if (activeTrigger && popover && !popover.hidden) {
      positionPopover(activeTrigger);
    }
  });

  // Draggable vertical rail splitter (A, B, C)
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
      if (e && splitter.hasPointerCapture(e.pointerId)) {
        splitter.releasePointerCapture(e.pointerId);
      }
    };

    splitter.addEventListener('pointerup', endDrag);
    splitter.addEventListener('pointercancel', endDrag);

    splitter.addEventListener('keydown', (e) => {
      if (e.key === 'ArrowLeft') { e.preventDefault(); applyRailWidth(railWidth - 12); }
      if (e.key === 'ArrowRight') { e.preventDefault(); applyRailWidth(railWidth + 12); }
    });
  }

  // Optional query params for headless screenshot verification (?variant=a&theme=dark&pop=1)
  const params = new URLSearchParams(window.location.search);
  const qVariant = params.get('variant');
  const qTheme = params.get('theme');
  const qCollapsed = params.get('collapsed');
  const qPop = params.get('pop');

  setVariant(VARIANT_META[qVariant] ? qVariant : 'a');
  setTheme(qTheme === 'light' ? 'light' : 'dark');
  setRailCollapsed(qCollapsed === '1');

  if (qPop === '1') {
    const v = root.getAttribute('data-variant');
    const trig = document.querySelector(v === 'a' ? '[data-usage-trigger="bottom"]' : '[data-usage-trigger="top"]');
    if (trig) {
      activeTrigger = trig;
      trig.setAttribute('aria-expanded', 'true');
      requestAnimationFrame(() => positionPopover(trig));
    }
  }
})();
