(function (global) {
  "use strict";

  const api = global.MockBoardApi;
  const BoardPopupComposer = global.BoardPopupComposer;

  let sessionState = null;
  let popup = null;
  let toastTimer = null;
  let activeTriggerKey = null;
  let activeSelectionRange = null;

  function qs(sel, root) {
    return (root || document).querySelector(sel);
  }

  function qsa(sel, root) {
    return Array.prototype.slice.call((root || document).querySelectorAll(sel));
  }

  function escapeHtml(str) {
    return String(str == null ? "" : str)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function showToast(msg, tone) {
    const el = qs("#bpc-toast");
    if (!el) return;
    el.textContent = msg;
    el.setAttribute("data-tone", tone || "info");
    el.hidden = false;
    el.classList.remove("is-show");
    void el.offsetWidth;
    el.classList.add("is-show");
    if (toastTimer) global.clearTimeout(toastTimer);
    toastTimer = global.setTimeout(() => {
      el.classList.remove("is-show");
      el.hidden = true;
    }, 2600);
  }

  function buildTargetSpec(kind, extra) {
    const board = sessionState.board;
    if (kind === "topic-note") {
      return {
        targetKey: "topic:" + board.topicKey,
        kind: "topic-note",
        topic: board.topicKey,
        itemId: "",
        badge: "주제 메모",
        title: board.topicLabel,
        quote: "",
        placeholder: "주제 전체에 대한 메모나 후속 지시를 입력하세요…",
        stageLabel: "메모 반영"
      };
    }
    if (kind === "item-note") {
      return {
        targetKey: "item:" + board.policy.id,
        kind: "item-note",
        topic: board.topicKey,
        itemId: board.policy.id,
        badge: "(" + board.policy.id + ") 메모",
        title: board.policy.title,
        quote: "",
        placeholder: "질문 (" + board.policy.id + ") 선택 근거 또는 보충 코멘트…",
        stageLabel: "메모 반영"
      };
    }
    if (kind === "check-reject") {
      return {
        targetKey: "check:" + board.check.id + ":reject",
        kind: "check-reject",
        topic: board.topicKey,
        itemId: board.check.id,
        badge: "(" + board.check.id + ") 거절 사유",
        title: board.check.title,
        quote: "",
        placeholder: "거절(×) 사유를 입력하거나 마이크로 말하세요…",
        stageLabel: "거절 반영"
      };
    }
    if (kind === "check-note") {
      return {
        targetKey: "check:" + board.check.id + ":note",
        kind: "check-note",
        topic: board.topicKey,
        itemId: board.check.id,
        badge: "(" + board.check.id + ") 메모",
        title: board.check.title,
        quote: "",
        placeholder: "체크 항목 (" + board.check.id + ") 메모 입력…",
        stageLabel: "메모 반영"
      };
    }
    if (kind === "mention") {
      const quote = (extra && extra.quote) || board.defaultSimQuote;
      return {
        targetKey: "mention:" + board.panelAnchorId,
        kind: "mention",
        topic: board.topicKey,
        itemId: "",
        badge: "@멘션 코멘트",
        title: "#" + board.panelAnchorId + " · " + board.panelTitle,
        quote: quote,
        placeholder: "선택한 텍스트에 덧붙일 코멘트를 입력하세요…",
        stageLabel: "멘션 반영"
      };
    }
    return null;
  }

  function findTriggerElement(targetKey) {
    if (!targetKey) return null;
    if (targetKey.indexOf("topic:") === 0) {
      return qs('[data-bpc-trigger="topic-note"]');
    }
    if (targetKey.indexOf("item:") === 0) {
      return qs('[data-bpc-trigger="item-note"]');
    }
    if (targetKey.indexOf(":reject") > 0) {
      return qs('[data-bpc-trigger="check-reject"]');
    }
    if (targetKey.indexOf(":note") > 0) {
      return qs('[data-bpc-trigger="check-note"]');
    }
    if (targetKey.indexOf("mention:") === 0) {
      return qs("#btn-sim-mention");
    }
    return null;
  }

  function openPopupFor(kind, triggerEl, opts) {
    opts = opts || {};
    const spec = buildTargetSpec(kind, opts);
    if (!spec) return;
    const existing = api.getDraft(spec.targetKey);
    if (existing) {
      spec.initialText = existing.text || "";
      spec.staged = Boolean(existing.staged);
      if (existing.quote && !opts.quote) spec.quote = existing.quote;
    } else {
      spec.initialText = "";
      spec.staged = false;
    }
    activeTriggerKey = spec.targetKey;
    syncActiveTriggerHighlight();
    popup.open(spec, triggerEl || findTriggerElement(spec.targetKey), opts);
  }

  function syncActiveTriggerHighlight() {
    qsa("[data-bpc-trigger]").forEach((btn) => {
      const k = btn.getAttribute("data-bpc-key");
      const isActive = popup && popup.isOpen() && activeTriggerKey === k;
      btn.setAttribute("aria-expanded", isActive ? "true" : "false");
      btn.classList.toggle("is-bpc-active", isActive);
    });
  }

  function renderPendingPillHtml(draft) {
    if (!draft) return "";
    const text = (draft.text || "").trim();
    if (!text && draft.kind !== "mention") return "";
    const isReject = draft.kind === "check-reject";
    const isMention = draft.kind === "mention";
    const statusText = isReject
      ? "거절 사유"
      : isMention
        ? (draft.staged ? "멘션 반영됨" : "멘션 임시저장")
        : (draft.staged ? "반영됨" : "임시저장");
    const ico = isReject ? "#ico-x" : isMention ? "#ico-quote" : "#ico-pen";
    const preview = text || (draft.quote ? "“" + draft.quote + "”" : "");

    return [
      '<button type="button" class="bpc-pending-pill' + (isReject ? " is-reject" : "") + (draft.staged ? " is-staged" : "") + '"',
      ' data-bpc-pill="' + escapeHtml(draft.kind) + '"',
      ' data-bpc-key="' + escapeHtml(draft.targetKey) + '"',
      ' title="클릭하여 작성 중이던 메모 다시 열기">',
      '  <svg class="i"><use href="' + ico + '"/></svg>',
      '  <span class="bpc-pill-tag">' + escapeHtml(statusText) + '</span>',
      '  <span class="bpc-pill-preview">' + escapeHtml(preview) + '</span>',
      '</button>'
    ].join("");
  }

  function renderPendingPills() {
    const drafts = api.getAllDrafts();
    const map = {};
    drafts.forEach((d) => { map[d.targetKey] = d; });

    const openKey = popup && popup.isOpen() ? popup.getTargetKey() : null;
    const topicSlot = qs("#slot-pill-topic");
    const policySlot = qs("#slot-pill-policy");
    const checkSlot = qs("#slot-pill-check");
    const mentionSlot = qs("#slot-pill-mention");

    const topicDraft = map["topic:" + sessionState.board.topicKey];
    if (topicSlot) {
      topicSlot.innerHTML = topicDraft && openKey !== topicDraft.targetKey ? renderPendingPillHtml(topicDraft) : "";
    }

    const itemDraft = map["item:" + sessionState.board.policy.id];
    if (policySlot) {
      policySlot.innerHTML = itemDraft && openKey !== itemDraft.targetKey ? renderPendingPillHtml(itemDraft) : "";
    }

    const checkRej = map["check:" + sessionState.board.check.id + ":reject"];
    const checkNote = map["check:" + sessionState.board.check.id + ":note"];
    if (checkSlot) {
      const pieces = [];
      if (checkRej && openKey !== checkRej.targetKey) pieces.push(renderPendingPillHtml(checkRej));
      if (checkNote && openKey !== checkNote.targetKey) pieces.push(renderPendingPillHtml(checkNote));
      checkSlot.innerHTML = pieces.join("");
    }

    const mentionDraft = map["mention:" + sessionState.board.panelAnchorId];
    if (mentionSlot) {
      mentionSlot.innerHTML = mentionDraft && openKey !== mentionDraft.targetKey ? renderPendingPillHtml(mentionDraft) : "";
    }

    qsa("[data-bpc-pill]").forEach((pillEl) => {
      pillEl.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        const kind = pillEl.getAttribute("data-bpc-pill");
        openPopupFor(kind, pillEl);
      });
    });
  }

  function renderComposerChips() {
    const container = qs("#composer-chips");
    if (!container) return;
    const chips = [];
    const board = sessionState.board;
    const drafts = api.getAllDrafts();

    if (board.policy.selectedOption) {
      chips.push(
        '<span class="achip">' +
        '  <b>(' + escapeHtml(board.policy.id) + ')</b>' +
        '  <span>' + escapeHtml(board.policy.selectedOption) + '</span>' +
        '</span>'
      );
    }
    if (board.check.status === "ok") {
      chips.push(
        '<span class="achip is-ok">' +
        '  <b>(' + escapeHtml(board.check.id) + ')</b>' +
        '  <span>ok</span>' +
        '</span>'
      );
    } else if (board.check.status === "no") {
      chips.push(
        '<span class="achip is-no">' +
        '  <b>(' + escapeHtml(board.check.id) + ')</b>' +
        '  <span>no (거절)</span>' +
        '</span>'
      );
    }

    drafts.forEach((d) => {
      const trimmed = (d.text || "").trim();
      if (!trimmed && d.kind !== "mention") return;
      if (d.kind === "topic-note") {
        chips.push(
          '<button type="button" class="achip tchip" data-chip-jump="topic-note" title="보드 주제 메모 다시 열기">' +
          '  <b>주제 메모</b>' +
          '  <span class="anote">' + escapeHtml(trimmed) + '</span>' +
          '</button>'
        );
      } else if (d.kind === "mention") {
        const quoteShort = (d.quote || "").slice(0, 20) + ((d.quote || "").length > 20 ? "…" : "");
        chips.push(
          '<button type="button" class="achip mchip" data-chip-jump="mention" title="멘션 코멘트 다시 열기">' +
          '  <b>#' + escapeHtml(board.panelAnchorId) + '</b>' +
          '  <span class="anote">“' + escapeHtml(quoteShort) + '”' + (trimmed ? " · " + escapeHtml(trimmed) : "") + '</span>' +
          '</button>'
        );
      } else {
        const lbl = d.kind === "check-reject" ? "(" + d.itemId + ") 거절" : "(" + d.itemId + ") 메모";
        chips.push(
          '<button type="button" class="achip tchip' + (d.kind === "check-reject" ? " is-no" : "") + '" data-chip-jump="' + escapeHtml(d.kind) + '" title="보드 메모 다시 열기">' +
          '  <b>' + escapeHtml(lbl) + '</b>' +
          '  <span class="anote">' + escapeHtml(trimmed) + '</span>' +
          '</button>'
        );
      }
    });

    container.innerHTML = chips.join("");
    qsa("[data-chip-jump]", container).forEach((el) => {
      el.addEventListener("click", () => {
        const kind = el.getAttribute("data-chip-jump");
        openPopupFor(kind);
      });
    });
  }

  function renderConversation() {
    const stream = qs("#convo-stream");
    if (!stream) return;
    stream.innerHTML = sessionState.conversation.map((m) => {
      return [
        '<article class="msg ' + (m.role === "user" ? "user" : "fromlead") + '">',
        '  <div class="mh"><b>' + escapeHtml(m.author) + '</b><span>' + escapeHtml(m.clock) + '</span></div>',
        '  <div class="bub">' + escapeHtml(m.text).replace(/\n/g, "<br>") + '</div>',
        '</article>'
      ].join("");
    }).join("");
    stream.scrollTop = stream.scrollHeight;
  }

  function renderBoard() {
    const root = qs("#board-root");
    if (!root) return;
    const b = sessionState.board;
    const isOk = b.check.status === "ok";
    const isNo = b.check.status === "no";

    root.innerHTML = [
      '<section class="topic" data-topic="' + escapeHtml(b.topicKey) + '">',
      '  <div class="tophead">',
      '    <div class="tbar">',
      '      <span class="wb-state-pill discuss"><svg class="i"><use href="#ico-discuss"/></svg><span>' + escapeHtml(sessionState.session.stage) + '</span></span>',
      '      <span class="tlead"><span class="tname">' + escapeHtml(b.topicLabel) + '</span></span>',
      '      <time class="tago">' + escapeHtml(sessionState.session.updatedClock) + '</time>',
      '      <span class="chip policy" title="열린 질문 1건">?</span>',
      '      <button type="button" class="btn mini tnote-toggle" data-bpc-trigger="topic-note" data-bpc-key="topic:' + escapeHtml(b.topicKey) + '" title="주제 메모 열기 (BoardPopupComposer)" aria-label="주제 메모" aria-expanded="false">',
      '        <svg class="i"><use href="#ico-pen"/></svg>',
      '      </button>',
      '      <button type="button" class="btn wb-topic-hold" title="대기 보류"><svg class="i"><use href="#ico-pause"/></svg></button>',
      '      <button type="button" class="btn mini wb-topic-close" title="주제 닫기"><svg class="i"><use href="#ico-x"/></svg></button>',
      '    </div>',
      '    <div class="bpc-pill-slot tophead-slot" id="slot-pill-topic"></div>',
      '    <div class="tsub"><span class="evi lead">L</span><span>' + escapeHtml(b.recap) + '</span></div>',
      '  </div>',

      '  <div class="tbody">',
      '    <!-- Selectable Panel Doc -->',
      '    <article class="entry-panel">',
      '      <div class="ep-head">',
      '        <span class="ep-id">#' + escapeHtml(b.panelAnchorId) + '</span>',
      '        <span class="ep-title">' + escapeHtml(b.panelTitle) + '</span>',
      '        <button type="button" class="ep-sim-btn" id="btn-sim-mention" data-bpc-trigger="mention" data-bpc-key="mention:' + escapeHtml(b.panelAnchorId) + '">',
      '          <svg class="i"><use href="#ico-quote"/></svg>',
      '          <span>텍스트 드래그 멘션 시뮬레이션</span>',
      '        </button>',
      '      </div>',
      '      <div class="ep-body bpc-selectable-doc" id="selectable-doc" title="문장을 드래그하여 멘션 코멘트 팝업을 열 수 있습니다">',
      b.panelParagraphs.map((p) => '        <p data-para-id="' + escapeHtml(p.id) + '">' + escapeHtml(p.text) + '</p>').join("\n"),
      '      </div>',
      '      <div class="bpc-pill-slot panel-slot" id="slot-pill-mention"></div>',
      '    </article>',

      '    <!-- Policy Question (2350) -->',
      '    <div class="card policy" id="item-' + escapeHtml(b.policy.id) + '" data-id="' + escapeHtml(b.policy.id) + '">',
      '      <div class="cbar">',
      '        <span class="head"><span class="id">(' + escapeHtml(b.policy.id) + ')</span><span class="cls">policy</span><span class="title">' + escapeHtml(b.policy.title) + '</span></span>',
      '        <button type="button" class="btn mini note-toggle" data-bpc-trigger="item-note" data-bpc-key="item:' + escapeHtml(b.policy.id) + '" title="항목 메모 열기 (BoardPopupComposer)" aria-label="항목 메모" aria-expanded="false">',
      '          <svg class="i"><use href="#ico-pen"/></svg>',
      '        </button>',
      '      </div>',
      '      <div class="cbody">',
      '        <div class="ctx">' + escapeHtml(b.policy.rationale) + '</div>',
      '        <div class="opts stack">',
      b.policy.options.map((opt) => {
        const pressed = b.policy.selectedOption === opt.letter;
        return [
          '<button type="button" class="opt' + (opt.recommended ? " rec" : "") + '" data-opt="' + escapeHtml(opt.letter) + '" aria-pressed="' + (pressed ? "true" : "false") + '">',
          '  <span class="k">' + escapeHtml(opt.letter) + (opt.recommended ? '<svg class="i"><use href="#ico-star"/></svg>' : "") + '</span>',
          '  <span class="opt-txt">' + escapeHtml(opt.text) + '</span>',
          '</button>'
        ].join("");
      }).join("\n"),
      '        </div>',
      '        <div class="bpc-pill-slot item-slot" id="slot-pill-policy"></div>',
      '      </div>',
      '    </div>',

      '    <!-- Check Item (2351) -->',
      '    <div class="checks">',
      '      <div class="chead"><span>CHECKS</span><span class="prog">' + (isOk || isNo ? "1/1" : "0/1") + '</span></div>',
      '      <div class="ckrow' + (isOk ? " staged" : "") + (isNo ? " is-no" : "") + '" id="item-' + escapeHtml(b.check.id) + '">',
      '        <div class="ckrow-main">',
      '          <label class="ck">',
      '            <input type="checkbox" id="chk-2351-ok"' + (isOk ? " checked" : "") + '>',
      '            <span class="atext">',
      '              <span class="head"><span class="id">(' + escapeHtml(b.check.id) + ')</span><span class="title">' + escapeHtml(b.check.title) + '</span></span>',
      '              <span class="why">' + escapeHtml(b.check.rationale) + '</span>',
      '            </span>',
      '          </label>',
      '          <div class="ck-actions">',
      '            <button type="button" class="btn mini no-toggle" id="btn-2351-no" data-bpc-trigger="check-reject" data-bpc-key="check:' + escapeHtml(b.check.id) + ':reject" aria-pressed="' + (isNo ? "true" : "false") + '" title="거절(×) 및 거절 사유 팝업 열기" aria-label="거절 및 사유 입력">',
      '              <svg class="i"><use href="#ico-x"/></svg>',
      '            </button>',
      '            <button type="button" class="btn mini note-toggle" data-bpc-trigger="check-note" data-bpc-key="check:' + escapeHtml(b.check.id) + ':note" title="항목 메모 열기 (BoardPopupComposer)" aria-label="항목 메모" aria-expanded="false">',
      '              <svg class="i"><use href="#ico-pen"/></svg>',
      '            </button>',
      '          </div>',
      '        </div>',
      '        <div class="bpc-pill-slot check-slot" id="slot-pill-check"></div>',
      '      </div>',
      '    </div>',
      '  </div>',
      '</section>'
    ].join("\n");

    wireBoardInteractions();
    renderPendingPills();
    syncActiveTriggerHighlight();
  }

  function wireBoardInteractions() {
    // Pen triggers (Topic note, Policy 2350 note, Check 2351 note)
    qsa('[data-bpc-trigger="topic-note"], [data-bpc-trigger="item-note"], [data-bpc-trigger="check-note"]').forEach((btn) => {
      btn.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        const kind = btn.getAttribute("data-bpc-trigger");
        const key = btn.getAttribute("data-bpc-key");
        if (popup.isOpen() && popup.getTargetKey() === key) {
          popup.close({ keepDraft: true, staged: false, reason: "toggle-btn" });
          return;
        }
        openPopupFor(kind, btn);
      });
    });

    // Policy (2350) Option buttons
    qsa(".opt[data-opt]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const letter = btn.getAttribute("data-opt");
        const res = await api.setPolicyOption(letter);
        if (res.ok) {
          sessionState.board.policy.selectedOption = res.selectedOption;
          qsa(".opt[data-opt]").forEach((b) => {
            b.setAttribute("aria-pressed", b.getAttribute("data-opt") === res.selectedOption ? "true" : "false");
          });
          renderComposerChips();
        }
      });
    });

    // Check (2351) OK checkbox
    const chkOk = qs("#chk-2351-ok");
    if (chkOk) {
      chkOk.addEventListener("change", async () => {
        const next = chkOk.checked ? "ok" : "open";
        const res = await api.setCheckStatus(next);
        if (res.ok) {
          sessionState.board.check.status = res.status;
          if (res.status === "ok" && popup.isOpen() && popup.getTargetKey() === "check:2351:reject") {
            popup.close({ keepDraft: true, staged: false, reason: "ok-checked" });
          }
          renderBoard();
          renderComposerChips();
        }
      });
    }

    // Check (2351) Reject (×) button
    const btnNo = qs("#btn-2351-no");
    if (btnNo) {
      btnNo.addEventListener("click", async (e) => {
        e.preventDefault();
        e.stopPropagation();
        const currentlyNo = sessionState.board.check.status === "no";
        const nextStatus = currentlyNo ? "open" : "no";
        const res = await api.setCheckStatus(nextStatus);
        if (res.ok) {
          sessionState.board.check.status = res.status;
          // Re-render check visual state without losing popup anchor
          const row = qs("#item-2351");
          const okBox = qs("#chk-2351-ok");
          const prog = qs(".checks .prog");
          if (row) {
            row.classList.remove("staged");
            row.classList.toggle("is-no", res.status === "no");
          }
          if (okBox) okBox.checked = false;
          if (prog) prog.textContent = res.status === "no" ? "1/1" : "0/1";
          btnNo.setAttribute("aria-pressed", res.status === "no" ? "true" : "false");
          renderComposerChips();

          if (res.status === "no") {
            openPopupFor("check-reject", btnNo);
          } else if (popup.isOpen() && popup.getTargetKey() === "check:2351:reject") {
            popup.close({ keepDraft: true, staged: false, reason: "reject-cleared" });
          }
        }
      });
    }

    // Simulated Drag Mention button
    const simBtn = qs("#btn-sim-mention");
    if (simBtn) {
      simBtn.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        const docEl = qs("#selectable-doc");
        const targetPara = qs('[data-para-id="p2"]', docEl);
        let anchorRect = simBtn.getBoundingClientRect();
        if (targetPara && targetPara.firstChild && window.getSelection) {
          const range = document.createRange();
          const textNode = targetPara.firstChild;
          const endIdx = Math.min(textNode.textContent.length, 48);
          range.setStart(textNode, 0);
          range.setEnd(textNode, endIdx);
          const sel = window.getSelection();
          sel.removeAllRanges();
          sel.addRange(range);
          const rects = range.getClientRects();
          if (rects.length) {
            anchorRect = rects[rects.length - 1];
          }
        }
        openPopupFor("mention", null, {
          quote: sessionState.board.defaultSimQuote,
          anchorRect
        });
      });
    }

    // Real text selection inside .bpc-selectable-doc
    const docEl = qs("#selectable-doc");
    if (docEl) {
      docEl.addEventListener("mouseup", (e) => {
        // Never hijack selection if popup is already open and user accidentally drags outside
        const sel = window.getSelection ? window.getSelection() : null;
        if (!sel || sel.isCollapsed || !sel.rangeCount) return;
        const range = sel.getRangeAt(0);
        if (!docEl.contains(range.commonAncestorContainer)) return;
        const text = sel.toString().trim();
        if (text.length < 3) return;
        const rects = range.getClientRects();
        const endRect = rects.length ? rects[rects.length - 1] : range.getBoundingClientRect();
        activeSelectionRange = range;
        openPopupFor("mention", null, {
          quote: text,
          anchorRect: endRect
        });
      });
    }
  }

  function wireTopbarControls() {
    // Option A / B / C switcher
    qsa("[data-layout-opt]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const opt = btn.getAttribute("data-layout-opt");
        qsa("[data-layout-opt]").forEach((b) => {
          const on = b === btn;
          b.classList.toggle("is-active", on);
          b.setAttribute("aria-selected", on ? "true" : "false");
        });
        popup.setButtonLayout(opt);
        if (!popup.isOpen()) {
          openPopupFor("item-note");
        } else {
          popup.reposition();
        }
        const optLabels = {
          A: "Option A: × 닫기 + 휴지통 나란히",
          B: "Option B: ∨ 접기 + 휴지통",
          C: "Option C: × 단독 → 내용 입력 시 휴지통 페이드인"
        };
        showToast(optLabels[opt] || opt, "info");
      });
    });

    // Dark / Light theme toggle
    const themeBtn = qs("#btn-theme-toggle");
    const themeLbl = qs("#theme-label");
    if (themeBtn) {
      themeBtn.addEventListener("click", () => {
        const root = document.documentElement;
        const isLight = root.getAttribute("data-theme") === "light";
        const next = isLight ? "dark" : "light";
        root.setAttribute("data-theme", next);
        themeBtn.setAttribute("aria-pressed", next === "light" ? "true" : "false");
        if (themeLbl) themeLbl.textContent = next === "light" ? "다크" : "라이트";
      });
    }

    // Reset Demo
    const resetBtn = qs("#btn-reset-demo");
    if (resetBtn) {
      resetBtn.addEventListener("click", async () => {
        if (popup.isOpen()) {
          popup.close({ keepDraft: false, reason: "reset" });
        }
        const res = await api.resetSessionState();
        if (res.ok) {
          sessionState = res.data;
          if (window.getSelection) window.getSelection().removeAllRanges();
          renderConversation();
          renderBoard();
          renderComposerChips();
          openPopupFor("item-note", null, { preventFocus: true });
          showToast("초기 데모 상태로 복원되었습니다", "info");
        }
      });
    }

    // Main Reference Composer Send
    const sendBtn = qs("#btn-main-send");
    const ctext = qs("#main-ctext");
    async function sendTurn() {
      if (popup.isOpen()) {
        popup.close({ keepDraft: true, staged: true, reason: "send-turn" });
      }
      const res = await api.submitTurn(ctext ? ctext.value : "");
      if (!res.ok) {
        showToast("전송할 메시지나 보드 답변이 없습니다", "warn");
        return;
      }
      if (ctext) ctext.value = "";
      const fresh = await api.fetchSessionState();
      if (fresh.ok) sessionState = fresh.data;
      renderConversation();
      renderBoard();
      renderComposerChips();
      showToast("대화 컴포저 + 보드 메모/답변이 함께 전송되었습니다", "ok");
    }
    if (sendBtn) sendBtn.addEventListener("click", sendTurn);
    if (ctext) {
      ctext.addEventListener("keydown", (e) => {
        if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
          e.preventDefault();
          sendTurn();
        }
      });
    }

    // Reference Composer Mic demo feedback
    const refMic = qs("#ref-cvox");
    if (refMic) {
      refMic.addEventListener("click", () => {
        showToast("좌측은 비교 참고용 메인 컴포저(#1)입니다. 우측 보드 팝업(#2) 마이크를 눌러보세요.", "info");
      });
    }
  }

  async function init() {
    const res = await api.fetchSessionState();
    if (!res.ok) return;
    sessionState = res.data;

    popup = new BoardPopupComposer({
      layout: "A",
      createVoiceStream: (opts) => api.createMockVoiceStream(opts),
      onDraftInput: () => {},
      onSave: async ({ target, text, staged, reason }) => {
        await api.saveDraft({
          targetKey: target.targetKey,
          kind: target.kind,
          topic: target.topic,
          itemId: target.itemId,
          badge: target.badge,
          title: target.title,
          quote: target.quote,
          text,
          staged
        });
        renderPendingPills();
        renderComposerChips();
        if (reason === "cmd-enter" || reason === "stage-btn") {
          if (text.trim() || target.kind === "mention") {
            showToast(target.badge + " 임시 반영 완료 (좌측 컴포저 캡슐 동기화)", "ok");
          }
        }
      },
      onDelete: async (target) => {
        await api.deleteDraft(target.targetKey);
        activeTriggerKey = null;
        syncActiveTriggerHighlight();
        renderPendingPills();
        renderComposerChips();
        showToast(target.badge + " 내용이 비워졌습니다", "info");
      },
      onClose: () => {
        activeTriggerKey = null;
        syncActiveTriggerHighlight();
        renderPendingPills();
      },
      onOutsideClickIgnored: (_target, layout) => {
        const closeGlyph = layout === "B" ? "∨" : "×";
        showToast("작성 중 바깥 클릭 무시 — 닫기(" + closeGlyph + ") 또는 Esc로 접기", "nudge");
      },
      getAnchorRect: (target) => {
        if (target.kind === "mention" && activeSelectionRange) {
          const rects = activeSelectionRange.getClientRects();
          if (rects.length) return rects[rects.length - 1];
        }
        const el = findTriggerElement(target.targetKey);
        return el ? el.getBoundingClientRect() : null;
      }
    });

    wireTopbarControls();
    renderConversation();
    renderBoard();
    renderComposerChips();

    // Open Policy (2350) popup cleanly on first load so owner immediately sees:
    // 1) Embedded dimmed circular mic on line 1
    // 2) Topic's pending-note preview pill
    // 3) Option A/B/C close vs trash comparison
    global.requestAnimationFrame(() => {
      openPopupFor("item-note", null, { preventFocus: true });
    });
  }

  document.addEventListener("DOMContentLoaded", init);
})(window);
