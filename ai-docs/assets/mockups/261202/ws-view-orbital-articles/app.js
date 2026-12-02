/**
 * app.js — Portable UI controller for the Werkschaft <ws:view> Editorial &
 * Readability Mockup (interactive-mock mode).
 *
 * Consumes window.WsArticleMockApi and window.WsOrbitalVisualizer with zero
 * direct coupling to fixture internals or external network resources.
 */
(function (global) {
  'use strict';

  const api = global.WsArticleMockApi;
  const orbitalVis = global.WsOrbitalVisualizer;

  const WIDTH_PRESETS = {
    880: { host: 'whiteboard', label: 'Werkschaft Whiteboard Panel', px: '880px' },
    480: { host: 'chat', label: 'Werkschaft Chat Bubble', px: '480px' },
    320: { host: 'companion', label: 'Companion Messenger', px: '320px' }
  };

  const state = {
    activeProto: 'a',
    stageWidth: 880,
    dslOpen: false,
    orbital: {
      orbital: '2pz',
      mode: 'quantum',
      showNodes: true
    },
    // Prototype A
    tufteActiveId: null,
    tufteInlineOpen: Object.create(null),
    // Prototype B
    lensMode: 'popover', // 'popover' | 'inline'
    lensOpenId: null,
    // Prototype C
    depthMode: 'standard', // 'intuition' | 'standard' | 'deep'
    deepOpenMap: { schrodinger: true },
    // Prototype D
    splitActiveBeat: 'beat-2',
    splitNarrowGlobal: 'prose', // 'prose' | 'rigor' | 'both'
    splitBeatView: Object.create(null)
  };

  let activeOrbitalHandle = null;
  let activeCleanupFns = [];

  const el = {
    protoTabs: document.getElementById('proto-tabs'),
    widthSeg: document.getElementById('width-seg'),
    dslToggle: document.getElementById('dsl-toggle'),
    dslDrawer: document.getElementById('dsl-drawer'),
    dslCode: document.getElementById('dsl-code'),
    dslClose: document.getElementById('dsl-close'),
    protoTitle: document.getElementById('proto-meta-title'),
    protoDesc: document.getElementById('proto-meta-desc'),
    protoTags: document.getElementById('proto-meta-tags'),
    stageOuter: document.getElementById('stage-outer'),
    stageFrame: document.getElementById('stage-frame'),
    stageHostName: document.getElementById('stage-host-name'),
    stageHostDim: document.getElementById('stage-host-dim'),
    stageBody: document.getElementById('stage-body')
  };

  function escapeHtml(str) {
    return String(str)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  /** Lightweight deterministic syntax highlighter for <ws:view> DSL preview */
  function highlightDsl(raw) {
    return raw
      .split('\n')
      .map(function (line) {
        const escaped = escapeHtml(line);
        if (/^\s*&lt;!--/.test(escaped)) {
          return '<span class="tok-cmt">' + escaped + '</span>';
        }
        return escaped
          .replace(/(&lt;\/?[a-zA-Z0-9:_-]+)((?:(?!&gt;).)*?)(&gt;)/g, function (_m, open, attrs, close) {
            const coloredAttrs = attrs.replace(
              /([a-zA-Z0-9_-]+)=(&quot;.*?&quot;)/g,
              '<span class="tok-attr">$1</span>=<span class="tok-str">$2</span>'
            );
            return '<span class="tok-tag">' + open + '</span>' + coloredAttrs + '<span class="tok-tag">' + close + '</span>';
          })
          .replace(/`([^`]+)`/g, '<span class="tok-code">`$1`</span>');
      })
      .join('\n');
  }

  /** Custom crisp inline SVG mini diagrams for Prototype B knowledge cards */
  function renderMiniSvg(kind) {
    if (kind === 'spiral') {
      return (
        '<svg viewBox="0 0 120 76" aria-hidden="true">' +
        '<circle cx="60" cy="38" r="28" fill="none" stroke="rgba(154,162,178,0.28)" stroke-dasharray="3 3"/>' +
        '<path d="M 88 38 C 88 55 72 64 56 61 C 40 58 34 44 39 30 C 44 19 58 16 68 23 C 75 29 73 41 64 43 C 58 44 56 39 60 38" fill="none" stroke="#f0797e" stroke-width="1.8" stroke-linecap="round"/>' +
        '<circle cx="60" cy="38" r="4" fill="#e0a84a"/>' +
        '<circle cx="88" cy="38" r="3.2" fill="#5b9bf0"/>' +
        '<text x="8" y="14" fill="#e0a84a" font-size="8.5" font-family="monospace">τ ≈ 10⁻¹¹s</text>' +
        '</svg>'
      );
    }
    if (kind === 'standing') {
      return (
        '<svg viewBox="0 0 120 76" aria-hidden="true">' +
        '<circle cx="60" cy="38" r="23" fill="none" stroke="rgba(154,162,178,0.25)" stroke-dasharray="2 3"/>' +
        '<path d="M 86 38 Q 83 54 71 60 Q 59 66 47 59 Q 35 53 34 38 Q 35 23 47 17 Q 59 10 71 16 Q 83 22 86 38 Z" fill="rgba(91,155,240,0.10)" stroke="#5b9bf0" stroke-width="1.8"/>' +
        '<circle cx="60" cy="38" r="3.5" fill="#e0a84a"/>' +
        '<text x="7" y="13" fill="#5b9bf0" font-size="8.5" font-family="monospace">2πr = nλ</text>' +
        '</svg>'
      );
    }
    if (kind === 'born') {
      return (
        '<svg viewBox="0 0 120 76" aria-hidden="true">' +
        '<line x1="12" y1="60" x2="108" y2="60" stroke="rgba(154,162,178,0.35)" stroke-width="1"/>' +
        '<path d="M 14 60 C 32 60 40 16 60 16 C 80 16 88 60 106 60 Z" fill="rgba(165,123,240,0.22)" stroke="#a57bf0" stroke-width="1.8"/>' +
        '<text x="51" y="12" fill="#a57bf0" font-size="9" font-family="monospace">|ψ|²</text>' +
        '<text x="38" y="71" fill="#9aa2b2" font-size="8" font-family="sans-serif">90% 발견 영역</text>' +
        '</svg>'
      );
    }
    if (kind === 'nodes') {
      return (
        '<svg viewBox="0 0 120 76" aria-hidden="true">' +
        '<ellipse cx="60" cy="21" rx="16" ry="13" fill="rgba(91,155,240,0.26)" stroke="#5b9bf0" stroke-width="1.4"/>' +
        '<ellipse cx="60" cy="55" rx="16" ry="13" fill="rgba(165,123,240,0.26)" stroke="#a57bf0" stroke-width="1.4"/>' +
        '<line x1="14" y1="38" x2="106" y2="38" stroke="#e0a84a" stroke-width="1.6" stroke-dasharray="4 3"/>' +
        '<text x="79" y="34" fill="#e0a84a" font-size="8" font-family="monospace">Node=0</text>' +
        '<text x="57" y="24" fill="#e6e8ee" font-size="9" font-family="monospace">+</text>' +
        '<text x="57" y="58" fill="#e6e8ee" font-size="9" font-family="monospace">−</text>' +
        '</svg>'
      );
    }
    // uncertainty
    return (
      '<svg viewBox="0 0 120 76" aria-hidden="true">' +
      '<path d="M 10 54 Q 26 54 34 22 Q 42 54 58 54" fill="none" stroke="#5b9bf0" stroke-width="1.7"/>' +
      '<path d="M 62 46 Q 74 26 86 46 Q 98 62 110 40" fill="none" stroke="#5cc46a" stroke-width="1.7"/>' +
      '<text x="17" y="15" fill="#5b9bf0" font-size="8.2" font-family="monospace">좁은 Δx</text>' +
      '<text x="70" y="15" fill="#5cc46a" font-size="8.2" font-family="monospace">넓은 Δp</text>' +
      '<text x="27" y="70" fill="#9aa2b2" font-size="8.2" font-family="monospace">Δx·Δp ≥ ℏ/2</text>' +
      '</svg>'
    );
  }

  function renderKvHtml(kvList) {
    if (!kvList || !kvList.length) return '';
    return (
      '<div class="art-kv-list">' +
      kvList
        .map(function (row) {
          const cls = ['art-kv-v'];
          if (row.mono) cls.push('is-mono');
          if (row.tone) cls.push('is-' + row.tone);
          return (
            '<div class="art-kv">' +
            '<span class="art-kv-k">' + escapeHtml(row.k) + '</span>' +
            '<span class="' + cls.join(' ') + '">' + escapeHtml(row.v) + '</span>' +
            '</div>'
          );
        })
        .join('') +
      '</div>'
    );
  }

  function clearActiveScene() {
    if (activeOrbitalHandle) {
      activeOrbitalHandle.destroy();
      activeOrbitalHandle = null;
    }
    activeCleanupFns.forEach(function (fn) {
      try { fn(); } catch (_e) { /* noop */ }
    });
    activeCleanupFns = [];
  }

  function mountFigureIn(parentEl) {
    const host = document.createElement('div');
    host.className = 'orb-host';
    parentEl.appendChild(host);
    activeOrbitalHandle = orbitalVis.mount(host, api, state.orbital, function (next) {
      state.orbital = next;
    });
  }

  function renderArticleHeader(article) {
    return (
      '<header class="art-header">' +
      '<span class="art-eyebrow">' + escapeHtml(article.eyebrow) + '</span>' +
      '<h1 class="art-h1">' + escapeHtml(article.title) + '</h1>' +
      '<p class="art-subtitle">' + escapeHtml(article.subtitle) + '</p>' +
      '</header>'
    );
  }

  /* ========================================================================
     Renderer: BEFORE (Current Werkschaft .md Baseline)
     ======================================================================== */
  function renderBefore() {
    const res = api.getBeforeMarkdownHtml();
    const html = res.ok ? res.data.html : '';
    el.stageBody.innerHTML =
      '<div class="before-diag">' +
      '<strong>현행 Werkschaft .md 기준선:</strong> ' +
      '<code>h1..h6 { font-size: inherit }</code>, <code>13.5px/1.5</code>, 문단 간격 <code>6px</code>, ' +
      '<code>word-break: normal</code>(한글 단어 중간 줄바꿈), 직관과 수식이 한 덩어리로 섞인 상태입니다.' +
      '</div>' +
      '<div class="before-md">' + html + '</div>';
  }

  /* ========================================================================
     Renderer: PROTOTYPE A — Tufte Sidenotes + Narrow Auto Inline Popover
     ======================================================================== */
  function renderProtoA(article, techById) {
    const root = document.createElement('article');
    root.className = 'art-root';
    root.innerHTML = renderArticleHeader(article);

    const narrowHint = document.createElement('div');
    narrowHint.className = 'tufte-narrow-hint';
    narrowHint.innerHTML =
      '좁은 화면 모드: 우측 여백 노트가 자동으로 숨겨집니다. 본문 속 번호 배지(<strong>¹</strong>~<strong>⁵</strong>)를 누르면 바로 아래에 수식 카드가 제자리에서 열립니다.';
    root.appendChild(narrowHint);

    const grid = document.createElement('div');
    grid.className = 'tufte-grid';

    const mainCol = document.createElement('div');
    mainCol.className = 'tufte-main';

    const marginCol = document.createElement('aside');
    marginCol.className = 'tufte-margin';
    marginCol.setAttribute('aria-label', '수식 및 심화 사이드노트');

    article.beats.forEach(function (beat, idx) {
      const tech = techById[beat.techId];
      const h2 = document.createElement('h2');
      h2.className = 'art-h2';
      h2.textContent = beat.heading;
      mainCol.appendChild(h2);

      const p = document.createElement('p');
      p.className = 'art-p';
      const anchorPhrase = beat.plainAnchorText;
      const parts = beat.intuition.split(anchorPhrase);
      const anchorBtnHtml =
        '<button type="button" class="tufte-anchor-btn tone-' + tech.tone + '" ' +
        'data-note-id="' + tech.id + '" aria-label="사이드노트 ' + tech.num + ': ' + escapeHtml(tech.shortTitle) + '">' +
        tech.num + '</button>';

      if (parts.length === 2) {
        p.innerHTML =
          escapeHtml(parts[0]) +
          '<span class="tufte-span-hi tone-' + tech.tone + '" data-span-id="' + tech.id + '">' +
          escapeHtml(anchorPhrase) + '</span>' +
          anchorBtnHtml +
          escapeHtml(parts[1]);
      } else {
        p.innerHTML = escapeHtml(beat.intuition) + anchorBtnHtml;
      }
      mainCol.appendChild(p);

      // Narrow-width in-place inline expansion card
      const inlineBox = document.createElement('div');
      inlineBox.className = 'tufte-inline-note tone-' + tech.tone;
      inlineBox.dataset.inlineId = tech.id;
      inlineBox.dataset.open = state.tufteInlineOpen[tech.id] ? 'true' : 'false';
      inlineBox.innerHTML =
        '<div class="tufte-inline-head">' +
        '<div class="tufte-sn-head" style="margin:0"><span class="tufte-sn-num">' + tech.num + '</span>' +
        '<span class="tufte-sn-title">' + escapeHtml(tech.shortTitle) + '</span></div>' +
        '<button type="button" class="tufte-inline-close" data-close-inline="' + tech.id + '">닫기</button>' +
        '</div>' +
        '<div class="math-block is-compact">' + tech.equationHtml + '</div>' +
        '<div>' + escapeHtml(tech.rigor) + '</div>';
      mainCol.appendChild(inlineBox);

      // Wide-width aligned margin sidenote
      const noteEl = document.createElement('div');
      noteEl.className = 'tufte-sidenote tone-' + tech.tone;
      noteEl.dataset.sidenoteId = tech.id;
      noteEl.setAttribute('tabindex', '0');
      noteEl.innerHTML =
        '<div class="tufte-sn-head">' +
        '<span class="tufte-sn-num">' + tech.num + '</span>' +
        '<span class="tufte-sn-title">' + escapeHtml(tech.shortTitle) + '</span>' +
        '</div>' +
        '<div class="math-block is-compact">' + tech.equationHtml + '</div>' +
        '<div>' + escapeHtml(tech.rigor) + '</div>';
      marginCol.appendChild(noteEl);

      // Embed interactive orbital visualizer right after Beat 4 (shapes & nodes)
      if (idx === 3) {
        mountFigureIn(mainCol);
      }
    });

    grid.appendChild(mainCol);
    grid.appendChild(marginCol);
    root.appendChild(grid);
    el.stageBody.innerHTML = '';
    el.stageBody.appendChild(root);

    // Sync highlight helpers
    function setHighlight(id) {
      state.tufteActiveId = id;
      grid.querySelectorAll('[data-note-id]').forEach(function (n) {
        n.setAttribute('data-hi', n.dataset.noteId === id ? 'true' : 'false');
      });
      grid.querySelectorAll('[data-span-id]').forEach(function (n) {
        n.setAttribute('data-hi', n.dataset.spanId === id ? 'true' : 'false');
      });
      grid.querySelectorAll('[data-sidenote-id]').forEach(function (n) {
        n.setAttribute('data-hi', n.dataset.sidenoteId === id ? 'true' : 'false');
      });
    }

    // Align margin sidenotes vertically to their exact anchor lines with zero overlap
    function layoutSidenotes() {
      const marginVisible = global.getComputedStyle(marginCol).display !== 'none';
      if (!marginVisible) return;
      const gridRect = grid.getBoundingClientRect();
      let cursorBottom = 0;
      const gap = 10;

      marginCol.querySelectorAll('.tufte-sidenote').forEach(function (noteEl) {
        const id = noteEl.dataset.sidenoteId;
        const anchor = mainCol.querySelector('.tufte-anchor-btn[data-note-id="' + id + '"]');
        if (!anchor) return;
        const aRect = anchor.getBoundingClientRect();
        const desiredTop = Math.max(0, Math.round(aRect.top - gridRect.top - 10));
        const top = Math.max(desiredTop, cursorBottom);
        noteEl.style.top = top + 'px';
        cursorBottom = top + noteEl.offsetHeight + gap;
      });
      marginCol.style.minHeight = cursorBottom + 'px';
    }

    grid.addEventListener('mouseover', function (e) {
      const target = e.target.closest('[data-note-id], [data-sidenote-id]');
      if (!target) return;
      setHighlight(target.dataset.noteId || target.dataset.sidenoteId);
    });

    grid.addEventListener('mouseout', function (e) {
      if (!e.target.closest('[data-note-id], [data-sidenote-id]')) return;
      setHighlight(null);
    });

    grid.addEventListener('click', function (e) {
      const closeBtn = e.target.closest('[data-close-inline]');
      if (closeBtn) {
        const id = closeBtn.dataset.closeInline;
        state.tufteInlineOpen[id] = false;
        const box = mainCol.querySelector('.tufte-inline-note[data-inline-id="' + id + '"]');
        if (box) box.dataset.open = 'false';
        return;
      }

      const anchorBtn = e.target.closest('.tufte-anchor-btn');
      if (anchorBtn) {
        const id = anchorBtn.dataset.noteId;
        const isNarrow = global.getComputedStyle(marginCol).display === 'none';
        if (isNarrow) {
          const nextOpen = !state.tufteInlineOpen[id];
          state.tufteInlineOpen[id] = nextOpen;
          const box = mainCol.querySelector('.tufte-inline-note[data-inline-id="' + id + '"]');
          if (box) box.dataset.open = nextOpen ? 'true' : 'false';
        } else {
          setHighlight(id);
        }
        return;
      }

      const sideEl = e.target.closest('.tufte-sidenote');
      if (sideEl) {
        setHighlight(sideEl.dataset.sidenoteId);
      }
    });

    const ro = new ResizeObserver(function () {
      layoutSidenotes();
    });
    ro.observe(grid);
    ro.observe(mainCol);

    const onStageTrans = function () { layoutSidenotes(); };
    el.stageOuter.addEventListener('transitionend', onStageTrans);
    activeCleanupFns.push(function () {
      ro.disconnect();
      el.stageOuter.removeEventListener('transitionend', onStageTrans);
    });

    global.requestAnimationFrame(function () {
      layoutSidenotes();
      global.setTimeout(layoutSidenotes, 280);
    });
  }

  /* ========================================================================
     Renderer: PROTOTYPE B — Inline Knowledge Chips + Popover / Micro-Card
     ======================================================================== */
  function renderProtoB(article, techById) {
    const root = document.createElement('article');
    root.className = 'art-root lens-wrap';
    root.innerHTML = renderArticleHeader(article);

    const bar = document.createElement('div');
    bar.className = 'lens-bar';
    bar.innerHTML =
      '<span class="lens-bar-hint">본문 속 점선 <strong>지식 칩</strong>을 눌러 수식·원리·미니 도식을 제자리에서 확인하세요.</span>' +
      '<div class="depth-seg" role="group" aria-label="렌즈 표시 방식">' +
      '<button type="button" class="depth-btn" data-lens-mode="popover">플로팅 팝오버</button>' +
      '<button type="button" class="depth-btn" data-lens-mode="inline">인라인 카드</button>' +
      '</div>';
    root.appendChild(bar);

    article.beats.forEach(function (beat, idx) {
      const tech = techById[beat.techId];
      const h2 = document.createElement('h2');
      h2.className = 'art-h2';
      h2.textContent = beat.heading;
      root.appendChild(h2);

      const p = document.createElement('p');
      p.className = 'art-p';
      const chipHtml =
        '<button type="button" class="lens-chip tone-' + tech.tone + '" data-chip-id="' + tech.id + '">' +
        '<span>' + escapeHtml(tech.chipText) + '</span>' +
        '<span class="lens-chip-tag">[' + escapeHtml(tech.chipTag) + ']</span>' +
        '</button>';

      const parts = beat.intuition.split(beat.plainAnchorText);
      if (parts.length === 2) {
        p.innerHTML = escapeHtml(parts[0]) + chipHtml + escapeHtml(parts[1]);
      } else {
        p.innerHTML = escapeHtml(beat.intuition) + ' ' + chipHtml;
      }
      root.appendChild(p);

      // Slot for inline micro-card
      const inlineSlot = document.createElement('div');
      inlineSlot.className = 'lens-inline-slot';
      inlineSlot.dataset.inlineSlot = tech.id;
      root.appendChild(inlineSlot);

      if (idx === 3) {
        mountFigureIn(root);
      }
    });

    // Floating frosted-glass popover
    const popover = document.createElement('div');
    popover.className = 'lens-popover';
    popover.setAttribute('role', 'dialog');
    popover.setAttribute('aria-label', '지식 칩 상세');
    popover.hidden = true;
    root.appendChild(popover);

    el.stageBody.innerHTML = '';
    el.stageBody.appendChild(root);

    function buildLensBodyHtml(tech) {
      return (
        '<div class="lens-card-head">' +
        '<span class="lens-card-title"><i class="lens-card-dot"></i>' + escapeHtml(tech.shortTitle) + '</span>' +
        '<button type="button" class="tufte-inline-close" data-lens-close="true">닫기</button>' +
        '</div>' +
        '<div class="math-block is-compact">' + tech.equationHtml + '</div>' +
        '<div class="lens-card-grid">' +
        '<p class="lens-card-desc">' + escapeHtml(tech.intuition) + ' ' + escapeHtml(tech.rigor) + '</p>' +
        '<div class="lens-mini-svg-box">' + renderMiniSvg(tech.miniSvg) + '</div>' +
        '</div>'
      );
    }

    function syncLensUi() {
      const effectiveMode = state.stageWidth <= 360 ? 'inline' : state.lensMode;

      bar.querySelectorAll('[data-lens-mode]').forEach(function (btn) {
        btn.setAttribute('data-active', btn.dataset.lensMode === state.lensMode ? 'true' : 'false');
      });

      root.querySelectorAll('.lens-chip').forEach(function (btn) {
        btn.setAttribute('data-open', btn.dataset.chipId === state.lensOpenId ? 'true' : 'false');
      });

      // Clear inline slots & hide popover first
      root.querySelectorAll('.lens-inline-slot').forEach(function (slot) {
        slot.innerHTML = '';
      });
      popover.hidden = true;

      if (!state.lensOpenId) return;
      const tech = techById[state.lensOpenId];
      if (!tech) return;

      if (effectiveMode === 'inline') {
        const slot = root.querySelector('.lens-inline-slot[data-inline-slot="' + tech.id + '"]');
        if (slot) {
          slot.innerHTML = '<div class="lens-card-content tone-' + tech.tone + '">' + buildLensBodyHtml(tech) + '</div>';
        }
      } else {
        const chipBtn = root.querySelector('.lens-chip[data-chip-id="' + tech.id + '"]');
        if (!chipBtn) return;
        popover.className = 'lens-popover tone-' + tech.tone;
        popover.innerHTML = buildLensBodyHtml(tech);
        popover.hidden = false;

        const wrapRect = root.getBoundingClientRect();
        const chipRect = chipBtn.getBoundingClientRect();
        const popW = Math.min(390, Math.max(240, wrapRect.width - 12));
        popover.style.width = popW + 'px';

        let left = chipRect.left - wrapRect.left + chipRect.width / 2 - popW / 2;
        left = Math.max(4, Math.min(wrapRect.width - popW - 4, left));
        const top = chipRect.bottom - wrapRect.top + 8;

        popover.style.left = Math.round(left) + 'px';
        popover.style.top = Math.round(top) + 'px';
      }
    }

    bar.addEventListener('click', function (e) {
      const btn = e.target.closest('[data-lens-mode]');
      if (!btn) return;
      state.lensMode = btn.dataset.lensMode;
      syncLensUi();
    });

    root.addEventListener('click', function (e) {
      if (e.target.closest('[data-lens-close]')) {
        state.lensOpenId = null;
        syncLensUi();
        return;
      }
      const chip = e.target.closest('.lens-chip');
      if (chip) {
        const id = chip.dataset.chipId;
        state.lensOpenId = state.lensOpenId === id ? null : id;
        syncLensUi();
      }
    });

    const onDocClick = function (e) {
      if (!state.lensOpenId) return;
      if (e.target.closest('.lens-chip') || e.target.closest('.lens-popover') || e.target.closest('.lens-card-content') || e.target.closest('[data-lens-mode]')) {
        return;
      }
      if (state.lensMode === 'popover' && state.stageWidth > 360) {
        state.lensOpenId = null;
        syncLensUi();
      }
    };

    const onKeyDown = function (e) {
      if (e.key === 'Escape' && state.lensOpenId) {
        state.lensOpenId = null;
        syncLensUi();
      }
    };

    document.addEventListener('click', onDocClick);
    document.addEventListener('keydown', onKeyDown);
    const ro = new ResizeObserver(function () {
      if (state.lensOpenId) syncLensUi();
    });
    ro.observe(root);

    activeCleanupFns.push(function () {
      document.removeEventListener('click', onDocClick);
      document.removeEventListener('keydown', onKeyDown);
      ro.disconnect();
    });

    syncLensUi();
  }

  /* ========================================================================
     Renderer: PROTOTYPE C — Indented Deep Rail + Global Depth Slider
     ======================================================================== */
  function renderProtoC(article, techById) {
    const root = document.createElement('article');
    root.className = 'art-root rail-wrap';
    root.dataset.depth = state.depthMode;
    root.innerHTML = renderArticleHeader(article);

    const toolbar = document.createElement('div');
    toolbar.className = 'depth-toolbar';
    toolbar.innerHTML =
      '<div class="depth-label">' +
      '<span>읽기 깊이 조절</span>' +
      '<span class="depth-count" id="depth-count-pill"></span>' +
      '</div>' +
      '<div class="depth-seg" role="group" aria-label="전역 읽기 깊이">' +
      '<button type="button" class="depth-btn" data-depth-val="intuition">직관만</button>' +
      '<button type="button" class="depth-btn" data-depth-val="standard">표준(선택 펼침)</button>' +
      '<button type="button" class="depth-btn" data-depth-val="deep">심화 전체</button>' +
      '</div>';
    root.appendChild(toolbar);

    article.beats.forEach(function (beat, idx) {
      const tech = techById[beat.techId];
      const h2 = document.createElement('h2');
      h2.className = 'art-h2';
      h2.textContent = beat.heading;
      root.appendChild(h2);

      const p = document.createElement('p');
      p.className = 'art-p';
      p.textContent = beat.intuition;
      root.appendChild(p);

      const rail = document.createElement('div');
      rail.className = 'deep-rail tone-' + tech.tone;
      rail.dataset.railId = tech.id;
      rail.innerHTML =
        '<button type="button" class="deep-rail-trigger" data-rail-toggle="' + tech.id + '">' +
        '<span class="deep-rail-left">' +
        '<span class="deep-caret">▸</span>' +
        '<span class="deep-rail-text">수식·원리 깊게 보기: ' + escapeHtml(tech.railTitle) + '</span>' +
        '</span>' +
        '<span class="deep-rail-pill">' + escapeHtml(tech.chipTag) + '</span>' +
        '</button>' +
        '<div class="deep-rail-panel">' +
        '<div class="deep-rail-clip">' +
        '<div class="deep-rail-body">' +
        '<div class="math-block">' + tech.equationHtml + '</div>' +
        '<p class="art-p" style="font-size:13px;margin-bottom:8px;">' + escapeHtml(tech.rigor) + '</p>' +
        renderKvHtml(tech.kv) +
        '</div>' +
        '</div>' +
        '</div>';
      root.appendChild(rail);

      if (idx === 3) {
        mountFigureIn(root);
      }
    });

    el.stageBody.innerHTML = '';
    el.stageBody.appendChild(root);

    function syncDepthUi() {
      root.dataset.depth = state.depthMode;
      let openCount = 0;
      const total = article.beats.length;

      root.querySelectorAll('.deep-rail').forEach(function (rail) {
        const id = rail.dataset.railId;
        const isOpen = !!state.deepOpenMap[id];
        if (isOpen) openCount++;
        rail.dataset.open = isOpen ? 'true' : 'false';
        const btn = rail.querySelector('.deep-rail-trigger');
        if (btn) btn.setAttribute('aria-expanded', isOpen ? 'true' : 'false');
      });

      const countEl = root.querySelector('#depth-count-pill');
      if (countEl) {
        countEl.textContent = '심화 ' + openCount + '/' + total + ' 펼침';
      }

      toolbar.querySelectorAll('.depth-btn').forEach(function (btn) {
        btn.setAttribute('data-active', btn.dataset.depthVal === state.depthMode ? 'true' : 'false');
      });
    }

    toolbar.addEventListener('click', function (e) {
      const btn = e.target.closest('.depth-btn');
      if (!btn) return;
      const mode = btn.dataset.depthVal;
      state.depthMode = mode;
      if (mode === 'intuition') {
        article.beats.forEach(function (b) { state.deepOpenMap[b.techId] = false; });
      } else if (mode === 'deep') {
        article.beats.forEach(function (b) { state.deepOpenMap[b.techId] = true; });
      } else {
        // standard: keep selective or open schrodinger if none open
        const anyOpen = article.beats.some(function (b) { return !!state.deepOpenMap[b.techId]; });
        if (!anyOpen || article.beats.every(function (b) { return !!state.deepOpenMap[b.techId]; })) {
          article.beats.forEach(function (b) { state.deepOpenMap[b.techId] = b.techId === 'schrodinger'; });
        }
      }
      syncDepthUi();
    });

    root.addEventListener('click', function (e) {
      const trigger = e.target.closest('[data-rail-toggle]');
      if (!trigger) return;
      const id = trigger.dataset.railToggle;
      state.deepOpenMap[id] = !state.deepOpenMap[id];
      const openCount = article.beats.filter(function (b) { return !!state.deepOpenMap[b.techId]; }).length;
      if (openCount === 0) state.depthMode = 'intuition';
      else if (openCount === article.beats.length) state.depthMode = 'deep';
      else state.depthMode = 'standard';
      syncDepthUi();
    });

    syncDepthUi();
  }

  /* ========================================================================
     Renderer: PROTOTYPE D — 2-Column "직관 ↔ 엄밀" Synchronized Split
     ======================================================================== */
  function renderProtoD(article, techById) {
    const root = document.createElement('article');
    root.className = 'art-root';
    root.innerHTML = renderArticleHeader(article);

    const headBar = document.createElement('div');
    headBar.className = 'split-head-bar';
    headBar.innerHTML =
      '<div class="split-col-lbl"><i class="split-col-dot"></i>좌측 트랙 · 일상어 직관</div>' +
      '<div class="split-col-lbl"><i class="split-col-dot is-rigor"></i>우측 트랙 · 공식 수식 &amp; 양자수</div>';
    root.appendChild(headBar);

    const narrowGlobal = document.createElement('div');
    narrowGlobal.className = 'split-narrow-global';
    narrowGlobal.innerHTML =
      '<span>좁은 화면 트랙:</span>' +
      '<div class="depth-seg" role="group" aria-label="좁은 화면 트랙 전환">' +
      '<button type="button" class="depth-btn" data-split-global="prose">직관</button>' +
      '<button type="button" class="depth-btn" data-split-global="rigor">수식</button>' +
      '<button type="button" class="depth-btn" data-split-global="both">함께</button>' +
      '</div>';
    root.appendChild(narrowGlobal);

    const beatsWrap = document.createElement('div');
    beatsWrap.className = 'split-beats';

    article.beats.forEach(function (beat, idx) {
      const tech = techById[beat.techId];
      const beatEl = document.createElement('section');
      beatEl.className = 'split-beat tone-' + tech.tone;
      beatEl.dataset.beatId = beat.id;
      beatEl.dataset.view = state.splitBeatView[beat.id] || state.splitNarrowGlobal;
      if (state.splitActiveBeat === beat.id) {
        beatEl.dataset.active = 'true';
      }

      beatEl.innerHTML =
        '<div class="split-beat-pills">' +
        '<span class="split-col-lbl" style="font-size:10px;">BEAT 0' + (idx + 1) + '</span>' +
        '<div class="depth-seg">' +
        '<button type="button" class="depth-btn" data-beat-view="prose" data-target-beat="' + beat.id + '">직관</button>' +
        '<button type="button" class="depth-btn" data-beat-view="rigor" data-target-beat="' + beat.id + '">수식</button>' +
        '</div>' +
        '</div>' +
        '<div class="split-prose-col">' +
        '<h2 class="split-beat-title">' + escapeHtml(beat.heading) + '</h2>' +
        '<p>' + escapeHtml(beat.intuition) + '</p>' +
        '</div>' +
        '<div class="split-rigor-col">' +
        '<div class="split-rigor-head">' +
        '<span class="split-rigor-title">' + escapeHtml(tech.shortTitle) + '</span>' +
        '<span class="dsl-tag-pill">' + escapeHtml(tech.chipTag) + '</span>' +
        '</div>' +
        '<div class="math-block is-compact">' + tech.equationHtml + '</div>' +
        '<p class="split-rigor-text">' + escapeHtml(tech.rigor) + '</p>' +
        renderKvHtml(tech.kv) +
        '</div>';

      beatsWrap.appendChild(beatEl);

      if (idx === 3) {
        mountFigureIn(beatsWrap);
      }
    });

    root.appendChild(beatsWrap);
    el.stageBody.innerHTML = '';
    el.stageBody.appendChild(root);

    function syncSplitUi() {
      narrowGlobal.querySelectorAll('[data-split-global]').forEach(function (btn) {
        btn.setAttribute('data-active', btn.dataset.splitGlobal === state.splitNarrowGlobal ? 'true' : 'false');
      });

      beatsWrap.querySelectorAll('.split-beat').forEach(function (beatEl) {
        const bid = beatEl.dataset.beatId;
        const v = state.splitBeatView[bid] || state.splitNarrowGlobal;
        beatEl.dataset.view = v;
        beatEl.dataset.active = state.splitActiveBeat === bid ? 'true' : 'false';
        beatEl.querySelectorAll('[data-beat-view]').forEach(function (b) {
          b.setAttribute('data-active', b.dataset.beatView === v ? 'true' : 'false');
        });
      });
    }

    narrowGlobal.addEventListener('click', function (e) {
      const btn = e.target.closest('[data-split-global]');
      if (!btn) return;
      state.splitNarrowGlobal = btn.dataset.splitGlobal;
      state.splitBeatView = Object.create(null);
      syncSplitUi();
    });

    beatsWrap.addEventListener('click', function (e) {
      const pill = e.target.closest('[data-beat-view]');
      if (pill) {
        state.splitBeatView[pill.dataset.targetBeat] = pill.dataset.beatView;
        syncSplitUi();
        return;
      }
      const beatEl = e.target.closest('.split-beat');
      if (beatEl) {
        state.splitActiveBeat = beatEl.dataset.beatId;
        syncSplitUi();
      }
    });

    beatsWrap.addEventListener('mouseover', function (e) {
      const beatEl = e.target.closest('.split-beat');
      if (!beatEl || state.splitActiveBeat === beatEl.dataset.beatId) return;
      state.splitActiveBeat = beatEl.dataset.beatId;
      syncSplitUi();
    });

    syncSplitUi();
  }

  /* ========================================================================
     Renderer: PROTOTYPE E — Full Article Primitives + Backlink Footnotes
     ======================================================================== */
  function renderProtoE(article, techItems, techById) {
    const root = document.createElement('article');
    root.className = 'art-root';

    // 1. <v:lead> Conclusion-first editorial hero
    const leadHtml =
      renderArticleHeader(article) +
      '<section class="prim-lead" id="fn-origin-larmor">' +
      '<div class="prim-lead-kicker">핵심 결론 · &lt;v:lead&gt;</div>' +
      '<p class="prim-lead-text">' +
      escapeHtml(article.leadConclusion) +
      '<button type="button" class="fn-ref" data-fn-jump="larmor" aria-label="각주 1 이동">1</button>' +
      '</p>' +
      '</section>';

    // 2. <v:metric> 4-stat key-number strip
    const metricsHtml =
      '<section class="prim-metrics" aria-label="핵심 물리 수치">' +
      article.metrics
        .map(function (m) {
          return (
            '<div class="metric-card tone-' + m.tone + '">' +
            '<span class="metric-label">' + escapeHtml(m.label) + '</span>' +
            '<span class="metric-val">' + escapeHtml(m.value) + '</span>' +
            '<span class="metric-sub">' + escapeHtml(m.sub) + '</span>' +
            '</div>'
          );
        })
        .join('') +
      '</section>';

    // 3. <v:compare> Bohr vs Quantum Orbital
    const cmp = article.compare;
    const compareHtml =
      '<h2 class="art-h2" style="margin-top:8px;">왜 교과서의 행성 궤도를 내려놓아야 할까?</h2>' +
      '<section class="prim-compare">' +
      [cmp.left, cmp.right]
        .map(function (side) {
          return (
            '<div class="compare-card tone-' + side.tone + '">' +
            '<div class="compare-head">' +
            '<h3 class="compare-title">' + escapeHtml(side.title) + '</h3>' +
            '<span class="compare-badge">' + escapeHtml(side.badge) + '</span>' +
            '</div>' +
            '<ul class="compare-list">' +
            side.points.map(function (pt) { return '<li>' + escapeHtml(pt) + '</li>'; }).join('') +
            '</ul>' +
            '</div>'
          );
        })
        .join('') +
      '</section>';

    // 4. <v:steps> 3-step walkthrough
    const stepsHtml =
      '<h2 class="art-h2">3단계로 이해하는 오비탈 확률 구름</h2>' +
      '<section class="prim-steps">' +
      article.steps
        .map(function (st) {
          const tech = techById[st.refId];
          return (
            '<div class="step-card tone-' + st.tone + '" id="fn-origin-' + st.refId + '">' +
            '<div class="step-num">' + escapeHtml(st.num) + '</div>' +
            '<div>' +
            '<h3 class="step-title">' + escapeHtml(st.title) + '</h3>' +
            '<p class="step-summary">' +
            escapeHtml(st.summary) +
            '<button type="button" class="fn-ref" data-fn-jump="' + st.refId + '" aria-label="각주 ' + tech.num + ' 이동">' + tech.num + '</button>' +
            '</p>' +
            '</div>' +
            '</div>'
          );
        })
        .join('') +
      '</section>';

    root.innerHTML = leadHtml + metricsHtml + compareHtml + stepsHtml;

    // 5. Embedded interactive <v:figure> Orbital Simulator
    mountFigureIn(root);

    // 6. Concluding uncertainty beat
    const uncBeat = article.beats[4];
    const uncSec = document.createElement('section');
    uncSec.id = 'fn-origin-uncertainty';
    uncSec.style.marginTop = '8px';
    uncSec.innerHTML =
      '<h2 class="art-h2">' + escapeHtml(uncBeat.heading) + '</h2>' +
      '<p class="art-p">' +
      escapeHtml(uncBeat.intuition) +
      '<button type="button" class="fn-ref" data-fn-jump="uncertainty" aria-label="각주 5 이동">5</button>' +
      '</p>';
    root.appendChild(uncSec);

    // 7. Clean bottom <v:footnotes> with smooth backlink return
    const fnSec = document.createElement('section');
    fnSec.className = 'prim-footnotes';
    fnSec.setAttribute('aria-label', '수식 및 물리적 근거 각주');
    fnSec.innerHTML =
      '<h3 class="prim-fn-heading">수식·물리적 근거 각주 (&lt;v:footnotes backlink="true"&gt;)</h3>' +
      '<ol class="prim-fn-list">' +
      techItems
        .map(function (tech) {
          return (
            '<li class="prim-fn-item tone-' + tech.tone + '" id="fn-item-' + tech.id + '">' +
            '<span class="prim-fn-idx">[' + tech.num + ']</span>' +
            '<div>' +
            '<div class="prim-fn-head">' +
            '<span class="prim-fn-title">' + escapeHtml(tech.railTitle) + '</span>' +
            '<button type="button" class="fn-backlink" data-fn-back="' + tech.id + '">↩ 본문으로</button>' +
            '</div>' +
            '<div class="math-block is-compact">' + tech.equationHtml + '</div>' +
            '<p class="prim-fn-desc">' + escapeHtml(tech.rigor) + '</p>' +
            '</div>' +
            '</li>'
          );
        })
        .join('') +
      '</ol>';
    root.appendChild(fnSec);

    el.stageBody.innerHTML = '';
    el.stageBody.appendChild(root);

    function flashEl(node, cls) {
      if (!node) return;
      node.scrollIntoView({ behavior: 'smooth', block: 'center' });
      node.classList.remove(cls);
      void node.offsetWidth;
      node.classList.add(cls);
      global.setTimeout(function () {
        node.classList.remove(cls);
      }, 1500);
    }

    root.addEventListener('click', function (e) {
      const jump = e.target.closest('[data-fn-jump]');
      if (jump) {
        const target = root.querySelector('#fn-item-' + jump.dataset.fnJump);
        flashEl(target, 'is-flash');
        return;
      }
      const back = e.target.closest('[data-fn-back]');
      if (back) {
        const origin = root.querySelector('#fn-origin-' + back.dataset.fnBack);
        flashEl(origin, 'fn-origin-flash');
      }
    });
  }

  /* ========================================================================
     Shell Synchronization & Rendering
     ======================================================================== */
  function syncChromeAndDsl() {
    const protos = api.getPrototypes().data;
    const current = protos.find(function (p) { return p.id === state.activeProto; }) || protos[0];

    el.protoTabs.querySelectorAll('.proto-tab').forEach(function (btn) {
      const active = btn.dataset.proto === state.activeProto;
      btn.setAttribute('data-active', active ? 'true' : 'false');
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
    });

    el.widthSeg.querySelectorAll('.width-btn').forEach(function (btn) {
      const active = Number(btn.dataset.width) === state.stageWidth;
      btn.setAttribute('data-active', active ? 'true' : 'false');
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    });

    const wp = WIDTH_PRESETS[state.stageWidth] || WIDTH_PRESETS[880];
    el.stageOuter.style.setProperty('--stage-w', state.stageWidth + 'px');
    el.stageFrame.dataset.host = wp.host;
    el.stageHostName.textContent = wp.label;
    el.stageHostDim.textContent = wp.px;

    el.protoTitle.textContent = current.title;
    el.protoDesc.textContent = current.tagline;
    el.protoTags.innerHTML = current.proposedTags
      .map(function (t) { return '<span class="dsl-tag-pill">' + escapeHtml(t) + '</span>'; })
      .join('');

    el.dslToggle.setAttribute('aria-expanded', state.dslOpen ? 'true' : 'false');
    el.dslDrawer.dataset.open = state.dslOpen ? 'true' : 'false';

    const dslRes = api.getDslSnippet(state.activeProto);
    if (dslRes.ok) {
      el.dslCode.innerHTML = highlightDsl(dslRes.data.source);
    }
  }

  function renderActivePrototype() {
    clearActiveScene();
    syncChromeAndDsl();

    const article = api.getArticle().data;
    const techItems = api.getTechItems().data;
    const techById = Object.create(null);
    techItems.forEach(function (t) { techById[t.id] = t; });

    if (state.activeProto === 'before') {
      renderBefore();
    } else if (state.activeProto === 'a') {
      renderProtoA(article, techById);
    } else if (state.activeProto === 'b') {
      renderProtoB(article, techById);
    } else if (state.activeProto === 'c') {
      renderProtoC(article, techById);
    } else if (state.activeProto === 'd') {
      renderProtoD(article, techById);
    } else if (state.activeProto === 'e') {
      renderProtoE(article, techItems, techById);
    }
  }

  function init() {
    const protos = api.getPrototypes().data;
    el.protoTabs.innerHTML = protos
      .map(function (p) {
        return (
          '<button type="button" role="tab" class="proto-tab" data-proto="' + p.id + '">' +
          '<span>' + escapeHtml(p.short) + '</span>' +
          '<span class="proto-tab-badge">' + escapeHtml(p.badge) + '</span>' +
          '</button>'
        );
      })
      .join('');

    el.protoTabs.addEventListener('click', function (e) {
      const btn = e.target.closest('.proto-tab');
      if (!btn || btn.dataset.proto === state.activeProto) return;
      state.activeProto = btn.dataset.proto;
      renderActivePrototype();
    });

    el.widthSeg.addEventListener('click', function (e) {
      const btn = e.target.closest('.width-btn');
      if (!btn) return;
      const w = Number(btn.dataset.width);
      if (w === state.stageWidth) return;
      state.stageWidth = w;
      syncChromeAndDsl();
      // Re-sync Prototype B popover/inline preference on width change
      if (state.activeProto === 'b') {
        renderActivePrototype();
      }
    });

    el.dslToggle.addEventListener('click', function () {
      state.dslOpen = !state.dslOpen;
      syncChromeAndDsl();
    });

    el.dslClose.addEventListener('click', function () {
      state.dslOpen = false;
      syncChromeAndDsl();
    });

    renderActivePrototype();
  }

  init();
})(window);
