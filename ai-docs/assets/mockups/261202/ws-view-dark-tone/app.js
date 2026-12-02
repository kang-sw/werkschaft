(() => {
  'use strict';

  const PRESETS = {
    before: {
      pill: 'Before',
      title: '현재 프로덕션 (ws-view.css · messenger.css)',
      tokens: 'linear-gradient · specular .085 · ring 62~78% · neon em'
    },
    'option-a': {
      pill: 'Option A · 추천',
      title: '무광 토널 정석 (Pure Matte Tonal)',
      tokens: 'flat #25272c · specular none · 10~14% wash · canonical tokens'
    },
    'option-b': {
      pill: 'Option B',
      title: '미세 헤어라인 (Whisper Hairline)',
      tokens: 'flat #23252a · 7% neutral hairline · 2px muted accent'
    },
    'option-c': {
      pill: 'Option C',
      title: '편집형 초저노이즈 (Editorial Paper-Dark)',
      tokens: 'flat #222429 · shadow none · neutral chips until hover'
    }
  };

  const TERMS = {
    worktree: {
      title: 'worktree.acquire',
      tag: 'MCP · POOL',
      tone: 'blue',
      def: '유휴 풀에서 체크아웃을 재사용하거나 새 워크트리를 생성하고 <code>impl/*</code> 브랜치와 세션 키를 바인딩합니다.'
    },
    watermark: {
      title: '리뷰 워터마크 (review watermark)',
      tag: 'GATE · LEDGER',
      tone: 'purple',
      def: '<code>develop</code> 리뷰 트랙의 마지막 통과(pass/concern) 커밋 범위를 기록하여 릴리스 게이트가 미검토 이력을 탐지하도록 합니다.'
    }
  };

  const state = {
    viewMode: 'side-by-side',
    selectedOption: 'option-a',
    host: 'whiteboard',
    theme: 'dark',
    popoverOpen: false,
    forceHover: false
  };

  const appEl = document.getElementById('mk-app');
  const stageEl = document.getElementById('mk-stage');
  const templateEl = document.getElementById('wsv-showcase-template');
  const presetLabelEl = document.getElementById('mk-preset-label');
  const btnPopover = document.getElementById('btn-toggle-popover');
  const btnHover = document.getElementById('btn-toggle-hover');

  let resizeObserver = null;

  function buildHostFrame(host, showcaseFragment) {
    if (host === 'whiteboard') {
      const panel = document.createElement('div');
      panel.className = 'mk-host-whiteboard';
      panel.innerHTML = `
        <div class="mk-wb-tbar">
          <div class="mk-wb-tname">
            <span>261202 · 다크 테마 &lt;ws:view&gt; 표면 톤 감사</span>
          </div>
          <div class="mk-wb-chips">
            <span class="mk-chip policy">설계 결정 1</span>
            <span class="mk-chip ok">시각 비교</span>
          </div>
        </div>
        <div class="mk-wb-doc-body"></div>
      `;
      panel.querySelector('.mk-wb-doc-body').appendChild(showcaseFragment);
      return panel;
    }

    if (host === 'chat') {
      const well = document.createElement('div');
      well.className = 'mk-host-chat';
      well.innerHTML = `
        <div class="mk-chat-msg-user">
          <div class="mk-chat-mh"><b>사용자</b> · 20:44</div>
          <div class="mk-chat-user-bub">다크 테마에서 &lt;ws:view&gt; 카드 광택과 테두리를 줄인 비교안을 보여줘.</div>
        </div>
        <div class="mk-chat-msg-lead">
          <div class="mk-chat-mh"><b>Lead</b> · 방금 전</div>
          <div class="mk-chat-lead-bub"></div>
        </div>
      `;
      well.querySelector('.mk-chat-lead-bub').appendChild(showcaseFragment);
      return well;
    }

    // Companion Messenger Popup
    const wrap = document.createElement('div');
    wrap.className = 'mk-host-messenger-wrap';
    wrap.innerHTML = `
      <div class="ws-cm-popup">
        <div class="ws-cm-header">
          <div class="ws-cm-avatar">
            W
            <span class="ws-cm-status-dot"></span>
          </div>
          <div class="ws-cm-head-meta">
            <div class="ws-cm-name-row">
              <span class="ws-cm-name">Werkschaft Lead</span>
              <span class="ws-cm-role-pill">LEAD</span>
            </div>
            <div class="ws-cm-subtitle">boxlike-chess-truth · 작업 진행 중</div>
          </div>
        </div>
        <div class="ws-cm-thread">
          <div class="ws-cm-msg user">
            <div class="ws-cm-bubble">메신저 팝업 외곽 림과 내부 카드 톤을 함께 확인하고 싶어요.</div>
          </div>
          <div class="ws-cm-msg ai">
            <div class="ws-cm-sender">Lead</div>
            <div class="ws-cm-bubble"></div>
          </div>
        </div>
        <div class="ws-cm-footer">
          <div class="ws-cm-input-mock">메시지를 입력하세요…</div>
          <div class="ws-cm-send-mock">전송</div>
        </div>
      </div>
    `;
    wrap.querySelector('.ws-cm-msg.ai .ws-cm-bubble').appendChild(showcaseFragment);
    return wrap;
  }

  function fixSvgMarkerIds(root, paneIdx) {
    const arrowId = `wsv-arrow-p${paneIdx}`;
    const activeId = `wsv-arrow-active-p${paneIdx}`;
    const m1 = root.querySelector('#wsv-arrow');
    const m2 = root.querySelector('#wsv-arrow-active');
    if (m1) m1.id = arrowId;
    if (m2) m2.id = activeId;

    root.querySelectorAll('[marker-end]').forEach((el) => {
      const val = el.getAttribute('marker-end');
      if (val === 'url(#wsv-arrow)') {
        el.setAttribute('marker-end', `url(#${arrowId})`);
      } else if (val === 'url(#wsv-arrow-active)') {
        el.setAttribute('marker-end', `url(#${activeId})`);
      }
    });
  }

  function applyPopoverState(paneEl, open, termKey) {
    const popover = paneEl.querySelector('.wsv-term-popover');
    const chips = paneEl.querySelectorAll('.wsv-term-chip');
    if (!popover) return;

    if (!open) {
      popover.hidden = true;
      chips.forEach((c) => c.setAttribute('data-open', 'false'));
      return;
    }

    const key = termKey || 'worktree';
    const data = TERMS[key] || TERMS.worktree;
    popover.className = `wsv-popover wsv-term-popover wsv-tone-${data.tone}`;
    popover.querySelector('[data-pop-title]').textContent = data.title;
    popover.querySelector('[data-pop-tag]').textContent = data.tag;
    popover.querySelector('[data-pop-def]').innerHTML = `<p>${data.def}</p>`;
    popover.hidden = false;

    chips.forEach((c) => {
      c.setAttribute('data-open', c.dataset.term === key ? 'true' : 'false');
    });
  }

  function applyHoverPreview(paneEl) {
    const restCard = paneEl.querySelector('[data-compare-card="rest"]');
    if (restCard) {
      restCard.classList.toggle('is-force-hover', state.forceHover);
    }
  }

  function fitCanvasWorld(canvasMain) {
    const world = canvasMain.querySelector('.wsv-cam-world');
    if (!world) return;
    const zoomUser = Number(world.dataset.userZoom || '1');
    const padX = 20;
    const availW = Math.max(220, canvasMain.clientWidth - padX);
    const availH = Math.max(150, canvasMain.clientHeight - 78);
    const fitScale = Math.min(1, availW / 640, availH / 210);
    const totalScale = fitScale * zoomUser;
    const tx = Math.max(8, (canvasMain.clientWidth - 640 * totalScale) / 2);
    const ty = Math.max(46, (canvasMain.clientHeight - 210 * totalScale) / 2 + 4);
    world.style.transform = `translate(${tx.toFixed(1)}px, ${ty.toFixed(1)}px) scale(${totalScale.toFixed(3)})`;
    const label = canvasMain.querySelector('[data-zoom-label]');
    if (label) label.textContent = `${Math.round(zoomUser * 100)}%`;
  }

  function wirePaneInteractions(paneEl) {
    // 1. Term chips & popover
    paneEl.querySelectorAll('.wsv-term-chip').forEach((chip) => {
      chip.addEventListener('click', () => {
        const popover = paneEl.querySelector('.wsv-term-popover');
        const isAlreadyOpen = !popover.hidden && chip.getAttribute('data-open') === 'true';
        applyPopoverState(paneEl, !isAlreadyOpen, chip.dataset.term);
      });
    });

    const closeBtn = paneEl.querySelector('[data-action="close-popover"]');
    if (closeBtn) {
      closeBtn.addEventListener('click', () => applyPopoverState(paneEl, false));
    }

    // 2. Compare cards selection toggle
    const compareCards = paneEl.querySelectorAll('[data-compare-card]');
    compareCards.forEach((card) => {
      card.addEventListener('click', () => {
        compareCards.forEach((c) => c.setAttribute('data-ws-active', c === card ? 'true' : 'false'));
      });
    });

    // 3. Steps beats
    const beats = paneEl.querySelectorAll('.wsv-beat');
    beats.forEach((beat) => {
      beat.addEventListener('click', () => {
        beats.forEach((b) => b.setAttribute('data-ws-active', b === beat ? 'true' : 'false'));
      });
    });

    // 4. Mermaid scene buttons & node tiles & zoom
    const sceneBtns = paneEl.querySelectorAll('.wsv-scene-btn');
    sceneBtns.forEach((btn) => {
      btn.addEventListener('click', () => {
        sceneBtns.forEach((b) => b.setAttribute('data-ws-active', b === btn ? 'true' : 'false'));
      });
    });

    const tiles = paneEl.querySelectorAll('.wsv-tile');
    tiles.forEach((tile) => {
      tile.addEventListener('click', () => {
        tiles.forEach((t) => {
          const isTarget = t === tile;
          t.setAttribute('data-ws-active', isTarget ? 'true' : 'false');
          const slot = t.closest('.wsv-slot-item');
          if (slot) slot.classList.toggle('wsv-slot-dim', !isTarget);
        });
      });
    });

    const canvasMain = paneEl.querySelector('.wsv-canvas-main');
    const world = paneEl.querySelector('.wsv-cam-world');
    if (canvasMain && world) {
      world.dataset.userZoom = '1';
      paneEl.querySelectorAll('[data-zoom]').forEach((btn) => {
        btn.addEventListener('click', () => {
          let z = Number(world.dataset.userZoom || '1');
          const action = btn.dataset.zoom;
          if (action === 'in') z = Math.min(1.4, z + 0.15);
          else if (action === 'out') z = Math.max(0.7, z - 0.15);
          else z = 1;
          world.dataset.userZoom = z.toFixed(2);
          fitCanvasWorld(canvasMain);
        });
      });

      let dockIdx = 2;
      const dots = paneEl.querySelectorAll('.wsv-story-dot');
      const dockLabel = paneEl.querySelector('[data-dock-label]');
      const updateDock = () => {
        dots.forEach((d, i) => d.classList.toggle('is-active', i + 1 === dockIdx));
        if (dockLabel) dockLabel.textContent = `${dockIdx} / 3 · Fit`;
        tiles.forEach((t, i) => t.setAttribute('data-ws-active', i + 1 === dockIdx ? 'true' : 'false'));
      };
      paneEl.querySelectorAll('[data-dock]').forEach((btn) => {
        btn.addEventListener('click', () => {
          dockIdx = btn.dataset.dock === 'prev' ? (dockIdx <= 1 ? 3 : dockIdx - 1) : (dockIdx >= 3 ? 1 : dockIdx + 1);
          updateDock();
        });
      });
    }
  }

  function createPane(presetKey, paneIdx) {
    const meta = PRESETS[presetKey];
    const pane = document.createElement('section');
    pane.className = 'mk-pane';
    pane.dataset.preset = presetKey;

    const bar = document.createElement('div');
    bar.className = 'mk-pane-bar';
    bar.innerHTML = `
      <div class="mk-pane-title-wrap">
        <span class="mk-pane-pill">${meta.pill}</span>
        <span class="mk-pane-title">${meta.title}</span>
      </div>
      <span class="mk-pane-tokens">${meta.tokens}</span>
    `;
    pane.appendChild(bar);

    const frag = templateEl.content.cloneNode(true);
    fixSvgMarkerIds(frag, paneIdx);
    const framed = buildHostFrame(state.host, frag);
    pane.appendChild(framed);

    wirePaneInteractions(pane);
    applyPopoverState(pane, state.popoverOpen, 'worktree');
    applyHoverPreview(pane);
    return pane;
  }

  function renderStage() {
    if (resizeObserver) resizeObserver.disconnect();
    stageEl.innerHTML = '';

    const list = state.viewMode === 'side-by-side'
      ? ['before', state.selectedOption === 'before' ? 'option-a' : state.selectedOption]
      : [state.selectedOption];

    list.forEach((presetKey, idx) => {
      stageEl.appendChild(createPane(presetKey, idx));
    });

    resizeObserver = new ResizeObserver((entries) => {
      for (const entry of entries) {
        fitCanvasWorld(entry.target);
      }
    });
    stageEl.querySelectorAll('.wsv-canvas-main').forEach((cm) => {
      fitCanvasWorld(cm);
      resizeObserver.observe(cm);
    });
  }

  function syncControls() {
    document.documentElement.setAttribute('data-theme', state.theme);
    appEl.setAttribute('data-view-mode', state.viewMode);
    appEl.setAttribute('data-host', state.host);
    appEl.setAttribute('data-selected-option', state.selectedOption);

    const isSingle = state.viewMode === 'single';
    presetLabelEl.textContent = isSingle ? '표시할 프리셋' : '비교할 선택안';
    document.querySelectorAll('.mk-only-single').forEach((btn) => {
      btn.hidden = !isSingle;
    });

    if (!isSingle && state.selectedOption === 'before') {
      state.selectedOption = 'option-a';
    }

    document.querySelectorAll('[data-action="view-mode"]').forEach((btn) => {
      btn.setAttribute('aria-pressed', String(btn.dataset.value === state.viewMode));
    });
    document.querySelectorAll('[data-action="preset"]').forEach((btn) => {
      btn.setAttribute('aria-pressed', String(btn.dataset.value === state.selectedOption));
    });
    document.querySelectorAll('[data-action="host"]').forEach((btn) => {
      btn.setAttribute('aria-pressed', String(btn.dataset.value === state.host));
    });
    document.querySelectorAll('[data-action="theme"]').forEach((btn) => {
      btn.setAttribute('aria-pressed', String(btn.dataset.value === state.theme));
    });
    document.querySelectorAll('[data-matrix-preset]').forEach((card) => {
      card.classList.toggle('is-active', card.dataset.matrixPreset === state.selectedOption);
    });

    btnPopover.setAttribute('aria-pressed', String(state.popoverOpen));
    btnHover.setAttribute('aria-pressed', String(state.forceHover));
  }

  // Event wiring
  document.querySelectorAll('.mk-seg-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const { action, value } = btn.dataset;
      if (action === 'view-mode') state.viewMode = value;
      else if (action === 'preset') state.selectedOption = value;
      else if (action === 'host') state.host = value;
      else if (action === 'theme') state.theme = value;
      syncControls();
      renderStage();
    });
  });

  document.querySelectorAll('[data-matrix-preset]').forEach((card) => {
    card.addEventListener('click', () => {
      const preset = card.dataset.matrixPreset;
      if (preset === 'before' && state.viewMode === 'side-by-side') {
        state.viewMode = 'single';
      }
      state.selectedOption = preset;
      syncControls();
      renderStage();
    });
  });

  btnPopover.addEventListener('click', () => {
    state.popoverOpen = !state.popoverOpen;
    syncControls();
    stageEl.querySelectorAll('.mk-pane').forEach((p) => {
      applyPopoverState(p, state.popoverOpen, 'worktree');
    });
  });

  btnHover.addEventListener('click', () => {
    state.forceHover = !state.forceHover;
    syncControls();
    stageEl.querySelectorAll('.mk-pane').forEach(applyHoverPreview);
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && state.popoverOpen) {
      state.popoverOpen = false;
      syncControls();
      stageEl.querySelectorAll('.mk-pane').forEach((p) => applyPopoverState(p, false));
    }
  });

  syncControls();
  renderStage();
})();
