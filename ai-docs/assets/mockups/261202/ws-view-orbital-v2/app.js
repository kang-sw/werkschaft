/**
 * app.js — Portable UI controller for Werkschaft <ws:view> Orbital Articles v2.
 *
 * Implements:
 *  - Dyslexia-friendly structured bullets + <v:em> semantic highlights
 *  - <v:term> inline chips with hover-intent open (~100ms), hover-bridge close (~200ms),
 *    click-to-pin, Escape/outside-click dismiss, and 320px inline micro-card fallback
 *  - <v:deep> indented rails + Sticky Global Depth Lock (핵심만 / 선택 / 심화 고정)
 *  - Shipped <ws:view> diagram primitives (<v:mermaid> tile flowchart, <v:card> compare,
 *    <v:callout>, interactive <v:figure> HiDPI orbital canvas)
 *  - Verbatim Before/After comparison view + 3-width container simulator + DSL drawer
 */
(function (global) {
  'use strict';

  const api = global.WsOrbitalV2Api;
  const orbitalVis = global.WsOrbitalVisualizer;

  const HOVER_OPEN_MS = 100;
  const HOVER_CLOSE_MS = 200;

  const WIDTH_PRESETS = {
    880: { host: 'whiteboard', label: 'Werkschaft Whiteboard Panel', px: '880px' },
    480: { host: 'chat', label: 'Werkschaft Chat Bubble', px: '480px' },
    320: { host: 'companion', label: 'Companion Messenger', px: '320px' }
  };

  const state = {
    viewMode: 'synthesis', // 'synthesis' | 'compare'
    stageWidth: 880,
    dslOpen: false,
    depthMode: 'standard', // 'intuition' | 'standard' | 'deep'
    deepOpenMap: { larmor: true, schrodinger: false, nodes: false, uncertainty: false },
    mermaidScene: 'all',
    mermaidSelected: 'c3',
    orbital: { orbital: '2pz', mode: 'quantum', showNodes: true },
    // Term popover state
    termOpenId: null,
    termPinned: false,
    termAnchorEl: null
  };

  let activeOrbitalHandle = null;
  let hoverOpenTimer = null;
  let hoverCloseTimer = null;

  const el = {
    viewSeg: document.getElementById('view-seg'),
    widthSeg: document.getElementById('width-seg'),
    dslToggle: document.getElementById('dsl-toggle'),
    dslDrawer: document.getElementById('dsl-drawer'),
    dslCode: document.getElementById('dsl-code'),
    dslClose: document.getElementById('dsl-close'),
    stageOuter: document.getElementById('stage-outer'),
    stageFrame: document.getElementById('stage-frame'),
    stageHostName: document.getElementById('stage-host-name'),
    stageHostDim: document.getElementById('stage-host-dim'),
    depthSticky: document.getElementById('depth-sticky'),
    depthLockBadge: document.getElementById('depth-lock-badge'),
    depthCount: document.getElementById('depth-count'),
    depthSeg: document.getElementById('depth-seg'),
    stageBody: document.getElementById('stage-body')
  };

  function escapeHtml(str) {
    return String(str)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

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

  function renderMiniSvg(kind) {
    if (kind === 'spiral') {
      return (
        '<svg viewBox="0 0 110 70" aria-hidden="true">' +
        '<circle cx="55" cy="35" r="26" fill="none" stroke="rgba(154,162,178,0.28)" stroke-dasharray="3 3"/>' +
        '<path d="M 81 35 C 81 51 66 59 51 56 C 36 53 31 40 36 27 C 41 17 53 15 62 21 C 69 27 67 38 59 40 C 54 41 52 36 55 35" fill="none" stroke="#f0797e" stroke-width="1.8" stroke-linecap="round"/>' +
        '<circle cx="55" cy="35" r="3.8" fill="#e0a84a"/>' +
        '<circle cx="81" cy="35" r="3" fill="#5b9bf0"/>' +
        '<text x="5" y="13" fill="#e0a84a" font-size="8" font-family="monospace">τ≈10<tspan dy="-3" font-size="6">-11</tspan><tspan dy="3">s</tspan></text>' +
        '</svg>'
      );
    }
    if (kind === 'standing') {
      return (
        '<svg viewBox="0 0 110 70" aria-hidden="true">' +
        '<circle cx="55" cy="35" r="21" fill="none" stroke="rgba(154,162,178,0.25)" stroke-dasharray="2 3"/>' +
        '<path d="M 79 35 Q 76 50 65 56 Q 54 61 43 55 Q 32 49 31 35 Q 32 21 43 15 Q 54 9 65 14 Q 76 20 79 35 Z" fill="rgba(91,155,240,0.11)" stroke="#5b9bf0" stroke-width="1.8"/>' +
        '<circle cx="55" cy="35" r="3.2" fill="#e0a84a"/>' +
        '<text x="6" y="12" fill="#5b9bf0" font-size="8" font-family="monospace">2πr = nλ</text>' +
        '</svg>'
      );
    }
    if (kind === 'born') {
      return (
        '<svg viewBox="0 0 110 70" aria-hidden="true">' +
        '<line x1="10" y1="54" x2="100" y2="54" stroke="rgba(154,162,178,0.35)" stroke-width="1"/>' +
        '<path d="M 12 54 C 28 54 36 14 55 14 C 74 14 82 54 98 54 Z" fill="rgba(165,123,240,0.24)" stroke="#a57bf0" stroke-width="1.8"/>' +
        '<text x="46" y="11" fill="#a57bf0" font-size="8.5" font-family="monospace">|ψ|²</text>' +
        '<text x="33" y="65" fill="#9aa2b2" font-size="7.5" font-family="sans-serif">90% 발견 영역</text>' +
        '</svg>'
      );
    }
    if (kind === 'nodes') {
      return (
        '<svg viewBox="0 0 110 70" aria-hidden="true">' +
        '<ellipse cx="55" cy="19" rx="15" ry="12" fill="rgba(91,155,240,0.26)" stroke="#5b9bf0" stroke-width="1.3"/>' +
        '<ellipse cx="55" cy="51" rx="15" ry="12" fill="rgba(165,123,240,0.26)" stroke="#a57bf0" stroke-width="1.3"/>' +
        '<line x1="12" y1="35" x2="98" y2="35" stroke="#e0a84a" stroke-width="1.6" stroke-dasharray="4 3"/>' +
        '<text x="72" y="31" fill="#e0a84a" font-size="7.5" font-family="monospace">Node=0</text>' +
        '<text x="52" y="22" fill="#e6e8ee" font-size="9" font-family="monospace">+</text>' +
        '<text x="52" y="54" fill="#e6e8ee" font-size="9" font-family="monospace">−</text>' +
        '</svg>'
      );
    }
    if (kind === 'quantum') {
      return (
        '<svg viewBox="0 0 110 70" aria-hidden="true">' +
        '<rect x="8" y="10" width="28" height="22" rx="5" fill="rgba(91,155,240,0.16)" stroke="#5b9bf0"/>' +
        '<rect x="41" y="10" width="28" height="22" rx="5" fill="rgba(165,123,240,0.16)" stroke="#a57bf0"/>' +
        '<rect x="74" y="10" width="28" height="22" rx="5" fill="rgba(92,196,106,0.16)" stroke="#5cc46a"/>' +
        '<text x="19" y="25" fill="#e6e8ee" font-size="10" font-family="monospace">n</text>' +
        '<text x="52" y="25" fill="#e6e8ee" font-size="10" font-family="monospace">l</text>' +
        '<text x="82" y="25" fill="#e6e8ee" font-size="10" font-family="monospace">mₗ</text>' +
        '<text x="14" y="48" fill="#9aa2b2" font-size="8" font-family="sans-serif">크기</text>' +
        '<text x="47" y="48" fill="#9aa2b2" font-size="8" font-family="sans-serif">모양</text>' +
        '<text x="80" y="48" fill="#9aa2b2" font-size="8" font-family="sans-serif">방향</text>' +
        '</svg>'
      );
    }
    return (
      '<svg viewBox="0 0 110 70" aria-hidden="true">' +
      '<path d="M 8 50 Q 23 50 31 20 Q 39 50 53 50" fill="none" stroke="#5b9bf0" stroke-width="1.7"/>' +
      '<path d="M 57 42 Q 68 24 79 42 Q 90 56 102 36" fill="none" stroke="#5cc46a" stroke-width="1.7"/>' +
      '<text x="14" y="14" fill="#5b9bf0" font-size="7.8" font-family="monospace">좁은 Δx</text>' +
      '<text x="64" y="14" fill="#5cc46a" font-size="7.8" font-family="monospace">넓은 Δp</text>' +
      '<text x="23" y="64" fill="#9aa2b2" font-size="7.8" font-family="monospace">Δx·Δp ≥ ℏ/2</text>' +
      '</svg>'
    );
  }

  /** Renders inline text supporting {{em:tone|text}} and {{term:id}} tokens */
  function renderRichInline(text, terms) {
    const escaped = escapeHtml(text);
    return escaped
      .replace(/\{\{em:(danger|accent|ok|warn)\|([^}]+)\}\}/g, function (_m, tone, body) {
        return '<span class="v-em v-em-' + tone + '">' + body + '</span>';
      })
      .replace(/\{\{term:([a-z0-9_-]+)\}\}/g, function (_m, id) {
        const t = terms[id];
        if (!t) return '';
        return (
          '<button type="button" class="term-chip tone-' + t.tone + '" data-term-id="' + t.id + '">' +
          '<i class="term-chip-dot" aria-hidden="true"></i>' +
          '<span>' + escapeHtml(t.label) + '</span>' +
          '</button>'
        );
      });
  }

  function renderKvHtml(kvList) {
    if (!kvList || !kvList.length) return '';
    return (
      '<div class="kv-list">' +
      kvList
        .map(function (row) {
          const cls = ['kv-v'];
          if (row.mono) cls.push('is-mono');
          if (row.tone) cls.push('is-' + row.tone);
          return (
            '<div class="kv-row">' +
            '<span class="kv-k">' + escapeHtml(row.k) + '</span>' +
            '<span class="' + cls.join(' ') + '">' + escapeHtml(row.v) + '</span>' +
            '</div>'
          );
        })
        .join('') +
      '</div>'
    );
  }

  function renderDeepRailHtml(deep) {
    const isOpen = !!state.deepOpenMap[deep.id];
    return (
      '<div class="deep-rail tone-' + deep.tone + '" data-deep-id="' + deep.id + '" data-open="' + (isOpen ? 'true' : 'false') + '">' +
      '<button type="button" class="deep-trigger" data-deep-toggle="' + deep.id + '" aria-expanded="' + (isOpen ? 'true' : 'false') + '">' +
      '<span class="deep-trigger-left">' +
      '<span class="deep-caret">▸</span>' +
      '<span>수식·원리 깊게 보기: ' + escapeHtml(deep.summary) + '</span>' +
      '</span>' +
      '<span class="deep-badge">' + escapeHtml(deep.badge) + '</span>' +
      '</button>' +
      '<div class="deep-panel"><div class="deep-clip"><div class="deep-body">' +
      '<div class="math-block">' + deep.equationHtml + '</div>' +
      '<ul class="deep-notes">' +
      deep.notes.map(function (n) { return '<li>' + escapeHtml(n) + '</li>'; }).join('') +
      '</ul>' +
      renderKvHtml(deep.kv) +
      '</div></div></div>' +
      '</div>'
    );
  }

  function renderBlocksHtml(blocks, terms) {
    return blocks
      .map(function (blk) {
        return (
          '<div class="beat-block">' +
          '<p class="beat-lead">' + renderRichInline(blk.lead, terms) + '</p>' +
          '<ul class="scannable-list">' +
          blk.bullets
            .map(function (b) {
              return '<li data-bullet-item="true">' + renderRichInline(b, terms) + '</li>';
            })
            .join('') +
          '</ul>' +
          '</div>'
        );
      })
      .join('');
  }

  /* ========================================================================
     Embedded Shipped <v:mermaid> Causal Flowchart
     ======================================================================== */
  function buildMermaidElement(flowData) {
    const shell = document.createElement('section');
    shell.className = 'mmd-shell';
    shell.setAttribute('aria-label', flowData.title);

    function renderInner() {
      const activeScene = flowData.scenes.find(function (s) { return s.id === state.mermaidScene; }) || flowData.scenes[0];
      const focusSet = new Set(activeScene.focus);
      const selectedNode = flowData.nodes.find(function (n) { return n.id === state.mermaidSelected; }) || flowData.nodes[0];

      const classical = flowData.nodes.filter(function (n) { return n.track === 'classical'; });
      const quantum = flowData.nodes.filter(function (n) { return n.track === 'quantum'; });

      function renderTrackRow(nodes, trackTone) {
        return nodes
          .map(function (node, idx) {
            const dim = !focusSet.has(node.id);
            const sel = node.id === selectedNode.id;
            const tile =
              '<button type="button" class="mmd-tile tone-' + node.tone + '" ' +
              'data-mmd-node="' + node.id + '" data-dim="' + (dim ? 'true' : 'false') + '" data-selected="' + (sel ? 'true' : 'false') + '">' +
              '<div class="mmd-tile-top">' +
              '<span class="mmd-tile-title-row"><i class="mmd-tile-dot"></i><span class="mmd-tile-title">' + escapeHtml(node.title) + '</span></span>' +
              '<span class="mmd-tile-badge">' + escapeHtml(node.badge) + '</span>' +
              '</div>' +
              '<span class="mmd-tile-sub">' + escapeHtml(node.summary) + '</span>' +
              '</button>';

            if (idx === nodes.length - 1) return tile;
            const edgeActive = focusSet.has(node.id) && focusSet.has(nodes[idx + 1].id);
            const arrow =
              '<div class="mmd-arrow tone-' + trackTone + '" data-flow="' + (edgeActive ? 'active' : 'idle') + '" data-dim="' + (edgeActive ? 'false' : 'true') + '" aria-hidden="true">' +
              '<svg viewBox="0 0 24 16"><path class="mmd-arrow-path" d="M 2 8 L 19 8 M 15 4 L 20 8 L 15 12"/></svg>' +
              '</div>';
            return tile + arrow;
          })
          .join('');
      }

      shell.innerHTML =
        '<div class="mmd-topbar">' +
        '<div class="mmd-title-wrap">' +
        '<span class="mmd-eyebrow">SHIPPED &lt;v:mermaid&gt; CAUSAL FLOW</span>' +
        '<strong class="mmd-title">' + escapeHtml(flowData.title) + '</strong>' +
        '</div>' +
        '<div class="mmd-scene-bar" role="group" aria-label="인과 경로 필터">' +
        flowData.scenes
          .map(function (sc) {
            return (
              '<button type="button" class="mmd-scene-btn" data-mmd-scene="' + sc.id + '" data-active="' +
              (sc.id === state.mermaidScene ? 'true' : 'false') + '">' + escapeHtml(sc.label) + '</button>'
            );
          })
          .join('') +
        '</div>' +
        '</div>' +
        '<div class="mmd-tracks">' +
        '<div class="mmd-track">' +
        '<span class="mmd-track-lbl is-classical">고전 전자기학 경로 (실패)</span>' +
        '<div class="mmd-row">' + renderTrackRow(classical, 'red') + '</div>' +
        '</div>' +
        '<div class="mmd-track">' +
        '<span class="mmd-track-lbl is-quantum">양자 정상파 경로 (실재)</span>' +
        '<div class="mmd-row">' + renderTrackRow(quantum, 'blue') + '</div>' +
        '</div>' +
        '</div>' +
        '<div class="mmd-detail-bar tone-' + selectedNode.tone + '">' +
        '<span class="mmd-detail-tag">' + escapeHtml(selectedNode.title) + '</span>' +
        '<span>' + escapeHtml(selectedNode.detail) + '</span>' +
        '</div>';
    }

    shell.addEventListener('click', function (e) {
      const scBtn = e.target.closest('[data-mmd-scene]');
      if (scBtn) {
        state.mermaidScene = scBtn.dataset.mmdScene;
        const sc = flowData.scenes.find(function (s) { return s.id === state.mermaidScene; });
        if (sc && sc.focus.length && sc.focus.indexOf(state.mermaidSelected) === -1) {
          state.mermaidSelected = sc.focus[sc.focus.length - 1];
        }
        renderInner();
        return;
      }
      const nodeBtn = e.target.closest('[data-mmd-node]');
      if (nodeBtn) {
        state.mermaidSelected = nodeBtn.dataset.mmdNode;
        renderInner();
      }
    });

    renderInner();
    return shell;
  }

  /* ========================================================================
     Floating Hover / Pin Popover & 320px Inline Micro-Card Controller (<v:term>)
     ======================================================================== */
  let activePopoverEl = null;

  function clearTermTimers() {
    if (hoverOpenTimer) { global.clearTimeout(hoverOpenTimer); hoverOpenTimer = null; }
    if (hoverCloseTimer) { global.clearTimeout(hoverCloseTimer); hoverCloseTimer = null; }
  }

  function buildTermCardInnerHtml(term, pinned, isInline) {
    return (
      '<div class="term-pop-head">' +
      '<span class="term-pop-title-row"><i class="term-pop-dot"></i><span class="term-pop-title">' + escapeHtml(term.title) + '</span>' +
      '<span class="term-pop-tag">' + escapeHtml(term.tag) + '</span></span>' +
      '<div class="term-pop-actions">' +
      (pinned && !isInline ? '<span class="term-pin-pill">고정됨</span>' : '') +
      '<button type="button" class="term-pop-close" data-term-close="true">닫기</button>' +
      '</div>' +
      '</div>' +
      '<div class="math-block is-compact">' + term.formulaHtml + '</div>' +
      '<div class="term-pop-grid">' +
      '<p class="term-pop-def">' + escapeHtml(term.definition) + '</p>' +
      '<div class="term-mini-svg">' + renderMiniSvg(term.miniSvg) + '</div>' +
      '</div>' +
      (!isInline
        ? '<div class="term-pop-hint">' + (pinned ? '칩을 다시 누르거나 Esc 키로 고정 해제' : '클릭하면 카드 고정 · 포인터를 올려 계속 보기') + '</div>'
        : '')
    );
  }

  function closeTermPopover() {
    clearTermTimers();
    state.termOpenId = null;
    state.termPinned = false;
    state.termAnchorEl = null;

    el.stageBody.querySelectorAll('.term-chip').forEach(function (c) {
      c.setAttribute('data-open', 'false');
      c.setAttribute('data-pinned', 'false');
    });
    el.stageBody.querySelectorAll('.term-inline-card').forEach(function (card) {
      card.remove();
    });
    if (activePopoverEl) {
      activePopoverEl.setAttribute('data-visible', 'false');
      activePopoverEl.hidden = true;
    }
  }

  function openTermForChip(chipEl, pinned) {
    const termId = chipEl.dataset.termId;
    const terms = api.getTerms().data;
    const term = terms[termId];
    if (!term) return;

    state.termOpenId = termId;
    state.termPinned = !!pinned;
    state.termAnchorEl = chipEl;

    el.stageBody.querySelectorAll('.term-chip').forEach(function (c) {
      const match = c === chipEl;
      c.setAttribute('data-open', match ? 'true' : 'false');
      c.setAttribute('data-pinned', match && state.termPinned ? 'true' : 'false');
    });

    // Remove any existing inline cards
    el.stageBody.querySelectorAll('.term-inline-card').forEach(function (card) {
      card.remove();
    });

    const isCompanion = state.stageWidth <= 360;
    if (isCompanion) {
      if (activePopoverEl) {
        activePopoverEl.setAttribute('data-visible', 'false');
        activePopoverEl.hidden = true;
      }
      const bulletLi = chipEl.closest('li') || chipEl.parentElement;
      if (bulletLi) {
        const inlineCard = document.createElement('div');
        inlineCard.className = 'term-inline-card tone-' + term.tone;
        inlineCard.innerHTML = buildTermCardInnerHtml(term, true, true);
        bulletLi.appendChild(inlineCard);
      }
      return;
    }

    if (!activePopoverEl) return;
    activePopoverEl.className = 'term-popover tone-' + term.tone;
    activePopoverEl.innerHTML = buildTermCardInnerHtml(term, state.termPinned, false);
    activePopoverEl.hidden = false;

    const anchorHost = activePopoverEl.offsetParent || el.stageBody;
    const hostRect = anchorHost.getBoundingClientRect();
    const chipRect = chipEl.getBoundingClientRect();
    const popW = Math.min(370, Math.max(240, hostRect.width - 16));
    activePopoverEl.style.width = popW + 'px';

    let left = chipRect.left - hostRect.left + chipRect.width / 2 - popW / 2;
    left = Math.max(4, Math.min(hostRect.width - popW - 4, left));
    const top = chipRect.bottom - hostRect.top + 6;

    // Flip above if close to bottom of long stage body? Keep below unless it clips viewport
    activePopoverEl.style.left = Math.round(left) + 'px';
    activePopoverEl.style.top = Math.round(top) + 'px';

    global.requestAnimationFrame(function () {
      if (activePopoverEl && !activePopoverEl.hidden) {
        activePopoverEl.setAttribute('data-visible', 'true');
      }
    });
  }

  function scheduleHoverClose() {
    if (state.termPinned) return;
    if (hoverOpenTimer) { global.clearTimeout(hoverOpenTimer); hoverOpenTimer = null; }
    if (hoverCloseTimer) global.clearTimeout(hoverCloseTimer);
    hoverCloseTimer = global.setTimeout(function () {
      if (!state.termPinned) closeTermPopover();
    }, HOVER_CLOSE_MS);
  }

  function attachTermInteractions(rootEl) {
    activePopoverEl = document.createElement('div');
    activePopoverEl.className = 'term-popover';
    activePopoverEl.setAttribute('role', 'dialog');
    activePopoverEl.setAttribute('aria-label', '용어 지식 팝오버');
    activePopoverEl.hidden = true;
    rootEl.appendChild(activePopoverEl);

    activePopoverEl.addEventListener('mouseenter', function () {
      if (hoverCloseTimer) { global.clearTimeout(hoverCloseTimer); hoverCloseTimer = null; }
    });

    activePopoverEl.addEventListener('mouseleave', function () {
      scheduleHoverClose();
    });

    rootEl.addEventListener('mouseover', function (e) {
      if (state.stageWidth <= 360) return; // Companion 320px uses tap-to-inline
      const chip = e.target.closest('.term-chip');
      if (!chip) return;
      if (hoverCloseTimer) { global.clearTimeout(hoverCloseTimer); hoverCloseTimer = null; }
      if (state.termPinned && state.termAnchorEl !== chip) return;
      if (state.termOpenId === chip.dataset.termId && state.termAnchorEl === chip) return;

      if (hoverOpenTimer) global.clearTimeout(hoverOpenTimer);
      hoverOpenTimer = global.setTimeout(function () {
        openTermForChip(chip, false);
      }, HOVER_OPEN_MS);
    });

    rootEl.addEventListener('mouseout', function (e) {
      if (state.stageWidth <= 360) return;
      const chip = e.target.closest('.term-chip');
      if (!chip) return;
      const toEl = e.relatedTarget;
      if (toEl && (chip.contains(toEl) || (activePopoverEl && activePopoverEl.contains(toEl)))) {
        return;
      }
      scheduleHoverClose();
    });

    rootEl.addEventListener('click', function (e) {
      if (e.target.closest('[data-term-close]')) {
        closeTermPopover();
        return;
      }
      const chip = e.target.closest('.term-chip');
      if (!chip) return;
      clearTermTimers();
      const sameChip = state.termAnchorEl === chip && state.termOpenId === chip.dataset.termId;
      if (state.stageWidth <= 360) {
        if (sameChip) closeTermPopover();
        else openTermForChip(chip, true);
        return;
      }
      if (sameChip && state.termPinned) {
        closeTermPopover();
      } else {
        openTermForChip(chip, true);
      }
    });
  }

  /* ========================================================================
     Depth Lock & Deep Rail Sync
     ======================================================================== */
  function syncDepthUi() {
    const deepKeys = Object.keys(api.getDeeps().data);
    let openCount = 0;
    deepKeys.forEach(function (k) {
      if (state.deepOpenMap[k]) openCount++;
    });

    const showSticky = state.viewMode === 'synthesis';
    el.depthSticky.hidden = !showSticky;

    if (state.depthMode === 'intuition') {
      el.depthLockBadge.textContent = '🔒 핵심 잠금';
      el.depthLockBadge.dataset.locked = 'collapsed';
    } else if (state.depthMode === 'deep') {
      el.depthLockBadge.textContent = '🔒 심화 고정';
      el.depthLockBadge.dataset.locked = 'expanded';
    } else {
      el.depthLockBadge.textContent = '선택 펼침';
      el.depthLockBadge.dataset.locked = 'free';
    }

    el.depthCount.textContent = openCount + '/' + deepKeys.length + ' 열림';

    el.depthSeg.querySelectorAll('.depth-btn').forEach(function (btn) {
      btn.setAttribute('data-active', btn.dataset.depth === state.depthMode ? 'true' : 'false');
    });

    const artRoot = el.stageBody.querySelector('.art-root');
    if (artRoot) artRoot.dataset.depth = state.depthMode;

    el.stageBody.querySelectorAll('.deep-rail').forEach(function (rail) {
      const id = rail.dataset.deepId;
      const open = !!state.deepOpenMap[id];
      rail.dataset.open = open ? 'true' : 'false';
      const btn = rail.querySelector('.deep-trigger');
      if (btn) btn.setAttribute('aria-expanded', open ? 'true' : 'false');
    });
  }

  function applyGlobalDepth(mode) {
    const deepKeys = Object.keys(api.getDeeps().data);
    state.depthMode = mode;
    if (mode === 'intuition') {
      deepKeys.forEach(function (k) { state.deepOpenMap[k] = false; });
    } else if (mode === 'deep') {
      deepKeys.forEach(function (k) { state.deepOpenMap[k] = true; });
    } else {
      const any = deepKeys.some(function (k) { return !!state.deepOpenMap[k]; });
      const all = deepKeys.every(function (k) { return !!state.deepOpenMap[k]; });
      if (!any || all) {
        deepKeys.forEach(function (k) { state.deepOpenMap[k] = k === 'larmor'; });
      }
    }
    syncDepthUi();
  }

  /* ========================================================================
     View Renderers
     ======================================================================== */
  function renderSynthesisView() {
    const article = api.getArticle().data;
    const terms = api.getTerms().data;
    const deeps = api.getDeeps().data;
    const flowData = api.getMermaidFlow().data;
    const cmp = api.getCompareCards().data;

    const root = document.createElement('article');
    root.className = 'art-root';
    root.dataset.depth = state.depthMode;

    const header = document.createElement('header');
    header.className = 'art-header';
    header.innerHTML =
      '<span class="art-eyebrow">' + escapeHtml(article.eyebrow) + '</span>' +
      '<h1 class="art-h1">' + escapeHtml(article.title) + '</h1>' +
      '<p class="art-subtitle">' + escapeHtml(article.subtitle) + '</p>';
    root.appendChild(header);

    const beatsStack = document.createElement('div');
    beatsStack.className = 'beats-stack';

    article.beats.forEach(function (beat) {
      const sec = document.createElement('section');
      sec.className = 'beat-section';
      sec.id = beat.id;

      const deep = deeps[beat.deepId];
      sec.innerHTML =
        '<div class="beat-head">' +
        '<span class="beat-num">' + escapeHtml(beat.num) + '</span>' +
        '<h2 class="beat-title">' + escapeHtml(beat.title) + '</h2>' +
        '</div>' +
        '<div class="beat-prose-box">' + renderBlocksHtml(beat.blocks, terms) + '</div>' +
        (deep ? renderDeepRailHtml(deep) : '');

      if (beat.embedAfter === 'mermaid') {
        sec.appendChild(buildMermaidElement(flowData));
      } else if (beat.embedAfter === 'compare') {
        const cmpEl = document.createElement('section');
        cmpEl.className = 'compare-grid';
        cmpEl.setAttribute('aria-label', '보어 궤도 vs 오비탈 구름 비교');
        cmpEl.innerHTML = [cmp.left, cmp.right]
          .map(function (card) {
            return (
              '<div class="v-card tone-' + card.tone + '">' +
              '<div class="v-card-head">' +
              '<h3 class="v-card-title">' + escapeHtml(card.title) + '</h3>' +
              '<span class="v-badge"><i class="v-badge-dot"></i>' + escapeHtml(card.badge) + '</span>' +
              '</div>' +
              '<ul class="v-card-list">' +
              card.bullets.map(function (pt) { return '<li>' + escapeHtml(pt) + '</li>'; }).join('') +
              '</ul>' +
              '</div>'
            );
          })
          .join('');
        sec.appendChild(cmpEl);
      } else if (beat.embedAfter === 'orbital') {
        const orbHost = document.createElement('div');
        sec.appendChild(orbHost);
        activeOrbitalHandle = orbitalVis.mount(orbHost, api, state.orbital, function (next) {
          state.orbital = next;
        });
      } else if (beat.embedAfter === 'callout') {
        const callout = document.createElement('aside');
        callout.className = 'v-callout tone-' + article.callout.tone;
        callout.innerHTML =
          '<span class="v-callout-title">' + escapeHtml(article.callout.title) + '</span>' +
          '<p class="v-callout-text">' + escapeHtml(article.callout.text) + '</p>';
        sec.appendChild(callout);
      }

      beatsStack.appendChild(sec);
    });

    root.appendChild(beatsStack);

    el.stageBody.innerHTML = '';
    el.stageBody.appendChild(root);
    attachTermInteractions(root);

    root.addEventListener('click', function (e) {
      const trig = e.target.closest('[data-deep-toggle]');
      if (!trig) return;
      const id = trig.dataset.deepToggle;
      state.deepOpenMap[id] = !state.deepOpenMap[id];
      const deepKeys = Object.keys(deeps);
      const count = deepKeys.filter(function (k) { return !!state.deepOpenMap[k]; }).length;
      if (count === 0) state.depthMode = 'intuition';
      else if (count === deepKeys.length) state.depthMode = 'deep';
      else state.depthMode = 'standard';
      syncDepthUi();
    });

    syncDepthUi();
  }

  function renderCompareBenchmarkView() {
    const bench = api.getBenchmark().data;
    const terms = api.getTerms().data;
    const deep = api.getDeeps().data[bench.deepId];

    const root = document.createElement('article');
    root.className = 'art-root';
    root.innerHTML =
      '<header class="art-header">' +
      '<span class="art-eyebrow">BEFORE vs AFTER · DYSLEXIA-FRIENDLY BENCHMARK</span>' +
      '<h1 class="art-h1">원문 비교 — 줄글 서술 vs 간결 개조식 + 시맨틱 강조</h1>' +
      '<p class="art-subtitle">난독증이 있는 독자도 1초 만에 핵심 모순을 포착할 수 있다면, 모든 독자에게 가장 편한 구조입니다. 아래 우측 카드의 칩 호버와 심화 레일을 직접 눌러 비교해 보세요.</p>' +
      '</header>' +
      '<section class="bench-grid">' +
      '<div class="bench-panel is-before">' +
      '<div class="bench-head"><h2 class="bench-title">' + escapeHtml(bench.beforeTitle) + '</h2></div>' +
      '<div class="bench-tags">' +
      bench.beforeStats.map(function (s) { return '<span class="bench-pill">' + escapeHtml(s) + '</span>'; }).join('') +
      '</div>' +
      '<div class="bench-wall">' + escapeHtml(bench.beforeText) + '</div>' +
      '</div>' +
      '<div class="bench-panel is-after">' +
      '<div class="bench-head"><h2 class="bench-title">' + escapeHtml(bench.afterTitle) + '</h2></div>' +
      '<div class="bench-tags">' +
      bench.afterStats.map(function (s) { return '<span class="bench-pill">' + escapeHtml(s) + '</span>'; }).join('') +
      '</div>' +
      '<div class="bench-after-body">' +
      renderBlocksHtml(bench.afterBlocks, terms) +
      renderDeepRailHtml(deep) +
      '</div>' +
      '</div>' +
      '</section>';

    el.stageBody.innerHTML = '';
    el.stageBody.appendChild(root);
    attachTermInteractions(root);

    root.addEventListener('click', function (e) {
      const trig = e.target.closest('[data-deep-toggle]');
      if (!trig) return;
      const id = trig.dataset.deepToggle;
      state.deepOpenMap[id] = !state.deepOpenMap[id];
      syncDepthUi();
    });

    syncDepthUi();
  }

  /* ========================================================================
     Chrome Synchronization & Initialization
     ======================================================================== */
  function syncChromeAndDsl() {
    el.viewSeg.querySelectorAll('[data-view]').forEach(function (btn) {
      const active = btn.dataset.view === state.viewMode;
      btn.setAttribute('data-active', active ? 'true' : 'false');
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
    });

    el.widthSeg.querySelectorAll('[data-width]').forEach(function (btn) {
      const active = Number(btn.dataset.width) === state.stageWidth;
      btn.setAttribute('data-active', active ? 'true' : 'false');
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    });

    const wp = WIDTH_PRESETS[state.stageWidth] || WIDTH_PRESETS[880];
    el.stageOuter.style.setProperty('--stage-w', state.stageWidth + 'px');
    el.dslDrawer.style.setProperty('--stage-w', state.stageWidth + 'px');
    el.stageFrame.dataset.host = wp.host;
    el.stageHostName.textContent = wp.label;
    el.stageHostDim.textContent = wp.px;

    el.dslToggle.setAttribute('aria-expanded', state.dslOpen ? 'true' : 'false');
    el.dslDrawer.dataset.open = state.dslOpen ? 'true' : 'false';

    const dslRes = api.getDslSnippet(state.viewMode);
    if (dslRes.ok) {
      el.dslCode.innerHTML = highlightDsl(dslRes.data.source);
    }
  }

  function renderCurrentView() {
    closeTermPopover();
    if (activeOrbitalHandle) {
      activeOrbitalHandle.destroy();
      activeOrbitalHandle = null;
    }
    syncChromeAndDsl();
    if (state.viewMode === 'compare') renderCompareBenchmarkView();
    else renderSynthesisView();
  }

  function init() {
    el.viewSeg.addEventListener('click', function (e) {
      const btn = e.target.closest('[data-view]');
      if (!btn || btn.dataset.view === state.viewMode) return;
      state.viewMode = btn.dataset.view;
      renderCurrentView();
    });

    el.widthSeg.addEventListener('click', function (e) {
      const btn = e.target.closest('[data-width]');
      if (!btn) return;
      const w = Number(btn.dataset.width);
      if (w === state.stageWidth) return;
      state.stageWidth = w;
      closeTermPopover();
      syncChromeAndDsl();
    });

    el.depthSeg.addEventListener('click', function (e) {
      const btn = e.target.closest('[data-depth]');
      if (!btn) return;
      applyGlobalDepth(btn.dataset.depth);
    });

    el.dslToggle.addEventListener('click', function () {
      state.dslOpen = !state.dslOpen;
      syncChromeAndDsl();
    });

    el.dslClose.addEventListener('click', function () {
      state.dslOpen = false;
      syncChromeAndDsl();
    });

    document.addEventListener('click', function (e) {
      if (!state.termOpenId) return;
      if (e.target.closest('.term-chip') || e.target.closest('.term-popover') || e.target.closest('.term-inline-card')) {
        return;
      }
      closeTermPopover();
    });

    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape' && state.termOpenId) {
        closeTermPopover();
      }
    });

    renderCurrentView();
  }

  init();
})(window);
