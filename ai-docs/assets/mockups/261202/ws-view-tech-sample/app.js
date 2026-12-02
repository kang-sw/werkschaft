/**
 * app.js — Portable UI controller for Werkschaft <ws:view> Technical Engineering
 * Article Sample (reusing the exact approved ws-view-orbital-v2 engine).
 */
(function (global) {
  'use strict';

  const api = global.WsTechSampleApi;

  const HOVER_OPEN_MS = 100;
  const HOVER_CLOSE_MS = 200;

  const WIDTH_PRESETS = {
    880: { host: 'whiteboard', label: 'Werkschaft Whiteboard Panel', px: '880px' },
    480: { host: 'chat', label: 'Werkschaft Chat Bubble', px: '480px' },
    320: { host: 'companion', label: 'Companion Messenger', px: '320px' }
  };

  const state = {
    viewMode: 'article', // 'article' | 'plain'
    stageWidth: 880,
    dslOpen: false,
    depthMode: 'standard', // 'intuition' (핵심만) | 'standard' (설명 펼치기) | 'deep' (상세)
    deepOpenMap: { store: true, ui: false, safety: false },
    mermaidScene: 'all',
    mermaidSelected: 'f1',
    termOpenId: null,
    termPinned: false,
    termAnchorEl: null
  };

  let activePopoverEl = null;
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

  function renderRichInline(text, terms) {
    const escaped = escapeHtml(text);
    return escaped
      .replace(/\{\{em:(danger|accent|ok|warn)\|([^}]+)\}\}/g, function (_m, tone, body) {
        return '<span class="v-em v-em-' + tone + '">' + body + '</span>';
      })
      .replace(/\{\{term:([a-zA-Z0-9_-]+)\}\}/g, function (_m, id) {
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
      '<span>구현 상세·계약 보기: ' + escapeHtml(deep.summary) + '</span>' +
      '</span>' +
      '<span class="deep-badge">' + escapeHtml(deep.badge) + '</span>' +
      '</button>' +
      '<div class="deep-panel"><div class="deep-clip"><div class="deep-body">' +
      (deep.codeBlock ? '<pre class="deep-code">' + escapeHtml(deep.codeBlock) + '</pre>' : '') +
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
     Embedded <v:mermaid> Flow (Shared Trunk -> Fast-Pass OR SSE Banner)
     ======================================================================== */
  function buildMermaidElement(flowData) {
    const shell = document.createElement('section');
    shell.className = 'mmd-shell';
    shell.setAttribute('aria-label', flowData.title);

    const allNodes = flowData.shared.concat(
      flowData.branches[0].nodes,
      flowData.branches[1].nodes
    );

    function renderTile(node, focusSet, selectedId) {
      const dim = !focusSet.has(node.id);
      const sel = node.id === selectedId;
      return (
        '<button type="button" class="mmd-tile tone-' + node.tone + '" ' +
        'data-mmd-node="' + node.id + '" data-dim="' + (dim ? 'true' : 'false') + '" data-selected="' + (sel ? 'true' : 'false') + '">' +
        '<div class="mmd-tile-top">' +
        '<span class="mmd-tile-title-row"><i class="mmd-tile-dot"></i><span class="mmd-tile-title">' + escapeHtml(node.title) + '</span></span>' +
        '<span class="mmd-tile-badge">' + escapeHtml(node.badge) + '</span>' +
        '</div>' +
        '<span class="mmd-tile-sub">' + escapeHtml(node.summary) + '</span>' +
        '</button>'
      );
    }

    function renderArrow(tone, active) {
      return (
        '<div class="mmd-arrow tone-' + tone + '" data-flow="' + (active ? 'active' : 'idle') + '" data-dim="' + (active ? 'false' : 'true') + '" aria-hidden="true">' +
        '<svg viewBox="0 0 22 14"><path class="mmd-arrow-path" d="M 1 7 L 17 7 M 13 3.5 L 18 7 L 13 10.5"/></svg>' +
        '</div>'
      );
    }

    function renderInner() {
      const activeScene = flowData.scenes.find(function (s) { return s.id === state.mermaidScene; }) || flowData.scenes[0];
      const focusSet = new Set(activeScene.focus);
      const selectedNode = allNodes.find(function (n) { return n.id === state.mermaidSelected; }) || allNodes[0];

      const trunkActive = focusSet.has('m1') && focusSet.has('m2');

      shell.innerHTML =
        '<div class="mmd-topbar">' +
        '<div class="mmd-title-wrap">' +
        '<span class="mmd-eyebrow">&lt;v:mermaid&gt; REQUEST FLOW</span>' +
        '<strong class="mmd-title">' + escapeHtml(flowData.title) + '</strong>' +
        '</div>' +
        '<div class="mmd-scene-bar" role="group" aria-label="실행 경로 필터">' +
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
        '<div class="mmd-trunk-row">' +
        renderTile(flowData.shared[0], focusSet, selectedNode.id) +
        renderArrow('blue', trunkActive) +
        renderTile(flowData.shared[1], focusSet, selectedNode.id) +
        '</div>' +
        '<div class="mmd-branches">' +
        flowData.branches
          .map(function (br) {
            const brActive = focusSet.has(br.nodes[0].id) && focusSet.has(br.nodes[1].id);
            return (
              '<div class="mmd-branch-box">' +
              '<span class="mmd-branch-lbl ' + br.labelClass + '">' + escapeHtml(br.label) + '</span>' +
              '<div class="mmd-branch-row">' +
              renderTile(br.nodes[0], focusSet, selectedNode.id) +
              renderArrow(br.tone, brActive) +
              renderTile(br.nodes[1], focusSet, selectedNode.id) +
              '</div>' +
              '</div>'
            );
          })
          .join('') +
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
     Floating Hover / Pin Popover & 320px Inline Micro-Card (<v:term>)
     ======================================================================== */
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
      '<pre class="term-code-box">' + term.codeHtml + '</pre>' +
      '<p class="term-pop-def">' + escapeHtml(term.definition) + '</p>' +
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

    el.stageBody.querySelectorAll('.term-inline-card').forEach(function (card) {
      card.remove();
    });

    if (state.stageWidth <= 360) {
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
    const popW = Math.min(400, Math.max(240, hostRect.width - 16));
    activePopoverEl.style.width = popW + 'px';

    let left = chipRect.left - hostRect.left + chipRect.width / 2 - popW / 2;
    left = Math.max(4, Math.min(hostRect.width - popW - 4, left));
    const top = chipRect.bottom - hostRect.top + 6;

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
    activePopoverEl.setAttribute('aria-label', '심볼·용어 지식 팝오버');
    activePopoverEl.hidden = true;
    rootEl.appendChild(activePopoverEl);

    activePopoverEl.addEventListener('mouseenter', function () {
      if (hoverCloseTimer) { global.clearTimeout(hoverCloseTimer); hoverCloseTimer = null; }
    });

    activePopoverEl.addEventListener('mouseleave', function () {
      scheduleHoverClose();
    });

    rootEl.addEventListener('mouseover', function (e) {
      if (state.stageWidth <= 360) return;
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
      if (sameChip && state.termPinned) closeTermPopover();
      else openTermForChip(chip, true);
    });
  }

  /* ========================================================================
     Depth Lock & Deep Rail Sync (핵심만 / 설명 펼치기 / 상세)
     ======================================================================== */
  function syncDepthUi() {
    const deepKeys = Object.keys(api.getDeeps().data);
    let openCount = 0;
    deepKeys.forEach(function (k) { if (state.deepOpenMap[k]) openCount++; });

    el.depthSticky.hidden = state.viewMode !== 'article';

    if (state.depthMode === 'intuition') {
      el.depthLockBadge.textContent = '🔒 핵심만';
      el.depthLockBadge.dataset.locked = 'collapsed';
    } else if (state.depthMode === 'deep') {
      el.depthLockBadge.textContent = '🔒 상세 고정';
      el.depthLockBadge.dataset.locked = 'expanded';
    } else {
      el.depthLockBadge.textContent = '설명 펼치기';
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
        deepKeys.forEach(function (k) { state.deepOpenMap[k] = k === 'store'; });
      }
    }
    syncDepthUi();
  }

  /* ========================================================================
     View Renderers
     ======================================================================== */
  function renderArticleView() {
    const article = api.getArticle().data;
    const terms = api.getTerms().data;
    const deeps = api.getDeeps().data;
    const flowData = api.getMermaidFlow().data;
    const surfaces = api.getSurfaceCompare().data;
    const hooks = api.getRevokeHooks().data;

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
        cmpEl.className = 'compare-grid-3';
        cmpEl.setAttribute('aria-label', '520px 세션 팬 vs 360px 컴패니언 메신저 vs 셸 폴백 비교');
        cmpEl.innerHTML = surfaces
          .map(function (s) {
            return (
              '<div class="v-card tone-' + s.tone + '">' +
              '<div class="v-card-head">' +
              '<h3 class="v-card-title">' + escapeHtml(s.title) + '</h3>' +
              '<span class="v-badge"><i class="v-badge-dot"></i>' + escapeHtml(s.badge) + '</span>' +
              '</div>' +
              '<div class="cmp-kv-list">' +
              s.rows
                .map(function (r) {
                  return (
                    '<div class="cmp-kv-item">' +
                    '<span class="cmp-kv-k">' + escapeHtml(r.k) + '</span>' +
                    '<span class="cmp-kv-v">' + escapeHtml(r.v) + '</span>' +
                    '</div>'
                  );
                })
                .join('') +
              '</div>' +
              '</div>'
            );
          })
          .join('');
        sec.appendChild(cmpEl);
      } else if (beat.embedAfter === 'steps') {
        const stepsEl = document.createElement('section');
        stepsEl.className = 'steps-grid';
        stepsEl.setAttribute('aria-label', '4대 즉시 회수 훅');
        stepsEl.innerHTML = hooks
          .map(function (hk) {
            return (
              '<div class="step-card tone-' + hk.tone + '">' +
              '<div class="step-num">' + escapeHtml(hk.num) + '</div>' +
              '<div>' +
              '<div class="step-head">' +
              '<h3 class="step-title">' + escapeHtml(hk.title) + '</h3>' +
              '<span class="step-badge">' + escapeHtml(hk.badge) + '</span>' +
              '</div>' +
              '<p class="step-desc">' + escapeHtml(hk.desc) + '</p>' +
              '</div>' +
              '</div>'
            );
          })
          .join('');
        sec.appendChild(stepsEl);
      }

      beatsStack.appendChild(sec);
    });

    const callout = document.createElement('aside');
    callout.className = 'v-callout tone-' + article.callout.tone;
    callout.innerHTML =
      '<span class="v-callout-title">' + escapeHtml(article.callout.title) + '</span>' +
      '<p class="v-callout-text">' + escapeHtml(article.callout.text) + '</p>';
    beatsStack.appendChild(callout);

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

  function renderPlainMarkdownView() {
    const html = api.getPlainMarkdownHtml().data.html;
    el.stageBody.innerHTML =
      '<div class="plain-diag">' +
      '<strong>비교 기준 — 기존 평문 마크다운 응답:</strong> ' +
      '같은 아키텍처 내용을 기존 Werkschaft <code>.md</code>(<code>h1..h6 = inherit</code>, <code>6px</code> 여백, <code>word-break: normal</code>, 호버 칩·심화 접기 없음)로 출력했을 때의 밀도입니다.' +
      '</div>' +
      '<div class="plain-md">' + html + '</div>';
    syncDepthUi();
  }

  /* ========================================================================
     Chrome Synchronization & Init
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
    syncChromeAndDsl();
    if (state.viewMode === 'plain') renderPlainMarkdownView();
    else renderArticleView();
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
