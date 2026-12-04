(function (global) {
  "use strict";

  // ============================================================================
  // Floating KakaoTalk-Style Companion Messenger Popup
  // ============================================================================
  // Mounted directly under document.body (position: fixed) so .rail overflow
  // never clips it and Variant D resizable rail widths (220px..360px+) anchor
  // cleanly beside #rail-companion-slot.
  // ============================================================================

  const POPUP_DEFAULT_W = 360;
  const POPUP_DEFAULT_H = 540;

  function mdApi() {
    return global.WsCompanionMessengerMd || global.WsCompanion?.messengerMd || {};
  }

  function makeSvg(doc, nameOrPaths) {
    const api = mdApi();
    const paths = typeof nameOrPaths === "string" ? (api.ICONS?.[nameOrPaths] || []) : nameOrPaths;
    return api.makeSvg(doc, paths);
  }

  function clamp(v, lo, hi) {
    return Math.min(Math.max(v, lo), hi);
  }

  function t(key, fallback, ...args) {
    let text = fallback;
    if (typeof global.wsT === "function") {
      const resolved = global.wsT(key, ...args);
      if (resolved && resolved !== key) text = resolved;
    }
    if (args.length && text === fallback) {
      let idx = 0;
      text = text.replace(/%[sd]/g, () => String(args[idx++] ?? ""));
    }
    return text;
  }

  function computePopupRect(anchorRect, viewport, popupSize) {
    return mdApi().computePopupRect(anchorRect, viewport, popupSize);
  }

  function formatTime(ms) { return mdApi().formatTime ? mdApi().formatTime(ms) : ""; }
  function statusForSnapshot(snap) { return mdApi().statusForSnapshot(snap, t); }
  function toneMeta(tone) { return mdApi().toneMeta ? mdApi().toneMeta(tone) : null; }
  function patchChildren(parent, next) { return mdApi().patchChildren(parent, next); }

  function renderMarkdownInto(doc, container, text) {
    const md = mdApi();
    if (typeof md.renderMarkdownInto === "function") {
      md.renderMarkdownInto(doc, container, text);
      return;
    }
    container.textContent = String(text == null ? "" : text);
  }

  function createMessengerController() {
    // All mutable popup state lives on S so the control half (messenger-control.js)
    // shares it with this file; F receives the control half's functions.
    const S = {
      mounted: false,
      opts: null,
      cancel: null,
      openState: false,
      pinned: false,
      tier1Open: false,
      sending: false,
      fetchedOnce: false,
      snapshot: {
        seq: 0,
        state: "laptop_ambient",
        posture: "laptop",
        phoneFaceDown: false,
        pendingApproval: null,
        messages: [],
        unreadClient: 0,
        unreadAgent: 0,
        tier1Summary: [],
        rotationMeta: { turns: 0, maxTurns: 20, summaryCap: 10 }
      },
      brainMode: false,
      brainInfo: null,
      brainError: "",
      brainLoading: false,
      mountedBrainRid: "",
      // brainLegacy is true only when the daemon genuinely lacks the Brain route
      // (404); only then may the legacy /api/companion/phone/* routes run.
      brainDenied: false,
      brainLegacy: false,
      popup: null, caret: null, statusDot: null, nameEl: null, subtitleEl: null,
      popoutBtn: null, tier1Btn: null, tier1Dot: null, pinBtn: null, settingsBtn: null, closeBtn: null,
      tier1Strip: null, tier1Metrics: null, tier1SummaryEl: null, tier1ResetBtn: null,
      brainWrap: null, brainFrame: null, brainFallbackEl: null, brainFallbackMsg: null, brainRetryBtn: null,
      threadEl: null, typingEl: null, typingLabel: null, composerEl: null,
      inputEl: null, sendBtn: null,
      // the shared compact composer instance (null in the plain fallback)
      cc: null,
      // the panel's resize grips (null when the resize module is absent)
      resizer: null,
      // WsInput instance owning inputEl (null in the plain-textarea fallback)
      inputApi: null
    };
    const F = {};
    const localCardStatus = new Map();
    // per-key rendered thread nodes
    const nodeCache = new Map();

    function docRef() {
      return S.opts?.document || (typeof document !== "undefined" ? document : null);
    }

    function fetchImpl() {
      return S.opts?.fetch || (typeof fetch === "function" ? fetch.bind(global) : null);
    }

    function buildDom(doc) {
      S.popup = doc.createElement("section");
      S.popup.id = "companion-messenger";
      S.popup.className = "ws-cm-popup is-closed";
      S.popup.setAttribute("role", "dialog");
      S.popup.setAttribute("aria-modal", "false");
      S.popup.setAttribute("aria-hidden", "true");
      S.popup.setAttribute("aria-label", t("js.companion.messenger.title", "Companion"));

      S.caret = doc.createElement("div");
      S.caret.className = "ws-cm-caret";
      S.caret.setAttribute("aria-hidden", "true");

      // Header
      const header = doc.createElement("header");
      header.className = "ws-cm-header";

      const avatarWrap = doc.createElement("div");
      avatarWrap.className = "ws-cm-avatar";
      avatarWrap.append(makeSvg(doc, "avatar"));
      S.statusDot = doc.createElement("span");
      S.statusDot.className = "ws-cm-status-dot";
      S.statusDot.dataset.state = "laptop";
      avatarWrap.append(S.statusDot);

      const meta = doc.createElement("div");
      meta.className = "ws-cm-head-meta";
      const nameRow = doc.createElement("div");
      nameRow.className = "ws-cm-name-row";
      const channelHash = doc.createElement("span");
      channelHash.className = "ws-cm-channel-hash";
      channelHash.setAttribute("aria-hidden", "true");
      channelHash.textContent = "#";
      S.nameEl = doc.createElement("strong");
      S.nameEl.className = "ws-cm-name";
      S.nameEl.textContent = t("js.companion.messenger.title", "Companion");
      const rolePill = doc.createElement("span");
      rolePill.className = "ws-cm-role-pill";
      rolePill.textContent = "Co-Lead";
      nameRow.append(channelHash, S.nameEl, rolePill);
      S.subtitleEl = doc.createElement("div");
      S.subtitleEl.className = "ws-cm-subtitle";
      meta.append(nameRow, S.subtitleEl);

      const actions = doc.createElement("div");
      actions.className = "ws-cm-head-actions";

      S.popoutBtn = doc.createElement("button");
      S.popoutBtn.type = "button";
      S.popoutBtn.className = "ws-cm-ibtn";
      S.popoutBtn.dataset.action = "open-full-tab";
      S.popoutBtn.title = t("js.companion.messenger.open_full_tab", "Open in full tab");
      S.popoutBtn.setAttribute("aria-label", S.popoutBtn.title);
      S.popoutBtn.hidden = true;
      S.popoutBtn.append(makeSvg(doc, "external"));

      S.tier1Btn = doc.createElement("button");
      S.tier1Btn.type = "button";
      S.tier1Btn.className = "ws-cm-ibtn";
      S.tier1Btn.dataset.action = "toggle-tier1";
      S.tier1Btn.setAttribute("aria-pressed", "false");
      S.tier1Btn.setAttribute("aria-expanded", "false");
      S.tier1Btn.title = t("js.companion.messenger.tier1_toggle", "Tier-1 summary");
      S.tier1Btn.setAttribute("aria-label", S.tier1Btn.title);
      S.tier1Btn.append(makeSvg(doc, "layers"));
      S.tier1Dot = doc.createElement("span");
      S.tier1Dot.className = "ws-cm-ibtn-dot";
      S.tier1Dot.hidden = true;
      S.tier1Btn.append(S.tier1Dot);

      S.pinBtn = doc.createElement("button");
      S.pinBtn.type = "button";
      S.pinBtn.className = "ws-cm-ibtn";
      S.pinBtn.dataset.action = "toggle-pin";
      S.pinBtn.setAttribute("aria-pressed", "false");
      S.pinBtn.title = t("js.companion.messenger.pin", "Pin popup");
      S.pinBtn.setAttribute("aria-label", S.pinBtn.title);
      S.pinBtn.append(makeSvg(doc, "pin"));

      S.settingsBtn = doc.createElement("button");
      S.settingsBtn.type = "button";
      S.settingsBtn.className = "ws-cm-ibtn";
      S.settingsBtn.dataset.action = "open-settings";
      S.settingsBtn.title = t("js.companion.settings", "Companion settings");
      S.settingsBtn.setAttribute("aria-label", S.settingsBtn.title);
      S.settingsBtn.append(makeSvg(doc, "gear"));
      if (!S.opts?.openSettings) S.settingsBtn.hidden = true;

      S.closeBtn = doc.createElement("button");
      S.closeBtn.type = "button";
      S.closeBtn.className = "ws-cm-ibtn ws-cm-close";
      S.closeBtn.dataset.action = "close-messenger";
      S.closeBtn.title = t("js.companion.messenger.close", "Close messenger (Esc)");
      S.closeBtn.setAttribute("aria-label", S.closeBtn.title);
      S.closeBtn.append(makeSvg(doc, "close"));

      actions.append(S.popoutBtn, S.tier1Btn, S.pinBtn, S.settingsBtn, S.closeBtn);
      header.append(avatarWrap, meta, actions);

      // Compact Brain Frame Container (/s/<brainRid>?frame=1&compact=1)
      S.brainWrap = doc.createElement("div");
      S.brainWrap.className = "ws-cm-brain-wrap";
      S.brainWrap.hidden = true;

      S.brainFallbackEl = doc.createElement("div");
      S.brainFallbackEl.className = "ws-cm-brain-fallback";
      S.brainFallbackEl.setAttribute("role", "status");
      S.brainFallbackEl.hidden = true;
      S.brainFallbackMsg = doc.createElement("span");
      S.brainFallbackMsg.className = "ws-cm-brain-fallback-msg";
      S.brainRetryBtn = doc.createElement("button");
      S.brainRetryBtn.type = "button";
      S.brainRetryBtn.className = "ws-cm-brain-retry";
      S.brainRetryBtn.dataset.action = "retry-brain";
      S.brainRetryBtn.textContent = t("js.companion.messenger.brain_retry", "Retry");
      S.brainFallbackEl.append(S.brainFallbackMsg, S.brainRetryBtn);

      // Tier-1 BoundedRotation Summary Strip
      S.tier1Strip = doc.createElement("div");
      S.tier1Strip.className = "ws-cm-tier1-strip";
      S.tier1Strip.hidden = true;
      const t1Head = doc.createElement("div");
      t1Head.className = "ws-cm-tier1-head";
      const t1Badge = doc.createElement("span");
      t1Badge.className = "ws-cm-tier1-badge";
      t1Badge.textContent = "Tier-1 · BoundedRotation";
      S.tier1Metrics = doc.createElement("span");
      S.tier1Metrics.className = "ws-cm-tier1-metrics";
      S.tier1ResetBtn = doc.createElement("button");
      S.tier1ResetBtn.type = "button";
      S.tier1ResetBtn.className = "ws-cm-tier1-reset";
      S.tier1ResetBtn.textContent = t("js.companion.messenger.tier1_reset", "Reset");
      t1Head.append(t1Badge, S.tier1Metrics, S.tier1ResetBtn);
      S.tier1SummaryEl = doc.createElement("div");
      S.tier1SummaryEl.className = "ws-cm-tier1-summary";
      S.tier1Strip.append(t1Head, S.tier1SummaryEl);

      // Scrollable Thread
      S.threadEl = doc.createElement("div");
      S.threadEl.className = "ws-cm-thread";
      S.threadEl.setAttribute("role", "log");
      S.threadEl.setAttribute("aria-live", "polite");

      // Typing / Choreography Indicator
      S.typingEl = doc.createElement("div");
      S.typingEl.className = "ws-cm-typing";
      S.typingEl.hidden = true;
      const dots = doc.createElement("span");
      dots.className = "ws-cm-typing-dots";
      dots.setAttribute("aria-hidden", "true");
      dots.append(doc.createElement("i"), doc.createElement("i"), doc.createElement("i"));
      S.typingLabel = doc.createElement("span");
      S.typingEl.append(dots, S.typingLabel);

      // Composer Footer
      S.composerEl = doc.createElement("footer");
      S.composerEl.className = "ws-cm-composer";
      const ph = t("js.companion.messenger.placeholder", "Message… (Enter to send)");
      global.removeEventListener?.("message", replyMessage);
      global.addEventListener?.("message", replyMessage);
      if (global.MutationObserver && doc.documentElement) {
        replyThemeObserver?.disconnect();
        replyThemeObserver = new global.MutationObserver(() => replyFrames.forEach(replyTheme));
        replyThemeObserver.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
      }
      const sendTitle = t("js.companion.messenger.send", "Send message");
      if (global.WsCompactComposer) {
        // the shared compact card (also the Tracker chat's): well, send, mic
        S.cc = global.WsCompactComposer.create(doc, {
          rootClass: "ws-cm-cc", placeholder: ph, label: ph, sendLabel: sendTitle,
          toolbar: { mic: true, harness: false, model: false, effort: false, ctx: false },
          onSend: () => F.sendMessage(),
          onMic: () => S.inputApi?.voice?.toggle?.()
        });
        S.inputEl = S.cc.ta; S.sendBtn = S.cc.sendBtn;
        S.composerEl.append(S.cc.el);
      } else {
        const well = doc.createElement("div");
        well.className = "ws-cm-input-well";
        S.inputEl = doc.createElement("textarea");
        S.inputEl.className = "ws-cm-input";
        S.inputEl.rows = 1;
        S.inputEl.placeholder = ph;
        S.inputEl.setAttribute("aria-label", ph);
        S.sendBtn = doc.createElement("button");
        S.sendBtn.type = "button";
        S.sendBtn.className = "ws-cm-send-btn";
        S.sendBtn.title = sendTitle;
        S.sendBtn.setAttribute("aria-label", sendTitle);
        S.sendBtn.append(makeSvg(doc, "send"));
        well.append(S.inputEl, S.sendBtn);
        S.composerEl.append(well);
      }
      const sendLbl = doc.createElement("span");
      sendLbl.className = "ws-cm-send-lbl";
      sendLbl.setAttribute("aria-hidden", "true");
      sendLbl.textContent = t("js.delivery.send", "Send");
      S.sendBtn.append(sendLbl);
      S.sendBtn.disabled = true;

      S.popup.append(S.caret, header, S.brainFallbackEl, S.brainWrap, S.tier1Strip, S.threadEl, S.typingEl, S.composerEl);
      doc.body.append(S.popup);
    }

    function syncInputSize() {
      if (!S.inputEl) return;
      // With WsInput the visible field is the capsule editor, sized by CSS
      // (min/max-height + overflow); only the plain textarea needs a measure.
      if (!S.inputApi) {
        S.inputEl.style.height = "auto";
        const nextH = clamp(S.inputEl.scrollHeight || 28, 28, 92);
        S.inputEl.style.height = nextH + "px";
      }
      if (S.sendBtn) S.sendBtn.disabled = S.sending || !S.inputEl.value.trim();
    }

    // Attaches the shared WsInput primitive (capsule editor + live markdown
    // via WsMdEditor, list continuation, IME composition guard) to the
    // composer textarea. global.WsInput is resolved here, at mount time, so
    // script order never matters; a missing WsInput leaves the plain textarea
    // with its own Enter handler (see mount()).
    function attachWsInput() {
      const WsInput = global.WsInput;
      if (!S.inputEl || !WsInput || typeof WsInput.attach !== "function") return null;
      try {
        return WsInput.attach(S.inputEl, {
          // Messenger chat convention: Enter sends, Shift+Enter adds a line.
          keymap: () => "enter-send",
          voice: true,
          features: {
            markdown: true,
            capsules: true,
            mentions: false,
            topics: false,
            slash: false,
            imagePaste: false,
            longPaste: false,
            listContinuation: true,
            bangMode: false,
            autoGrow: true
          },
          onChange: () => { syncInputSize(); },
          onSubmit: () => { F.sendMessage(); },
          // voice may bind after mount (script order): reveal the mic then
          onVoiceReady: voice => {
            S.cc?.setMicAvailable(true);
            voice?.onLive?.(on => S.cc?.setMicLive(on));
          }
        });
      } catch (_) {
        return null;
      }
    }

    function resetComposer() {
      if (S.inputApi && typeof S.inputApi.setValue === "function") S.inputApi.setValue("");
      else if (S.inputEl) S.inputEl.value = "";
    }

    function readPopupPlacement() {
      if (!S.popup || !S.mounted) return null;
      if (S.popup.hasAttribute("data-settings-docked")) return { dockWidth: (S.resizer?.size()?.width || POPUP_DEFAULT_W) + "px" };
      const vw = global.innerWidth || 1280;
      const vh = global.innerHeight || 800;
      const sz = S.resizer?.size();
      const viewport = { width: vw, height: vh };
      const size = { width: sz?.width || POPUP_DEFAULT_W, height: sz?.height || POPUP_DEFAULT_H };
      // The host may lay the popup out from its trigger's place (above a
      // floating entry, stretched on a phone); otherwise it sits beside the anchor.
      const placed = typeof S.opts?.placePopup === "function" ? S.opts.placePopup(viewport, size) : null;
      const rect = placed || computePopupRect(typeof S.opts?.getAnchorRect === "function" ? S.opts.getAnchorRect() : null, viewport, size);
      return rect;
    }
    function applyPopupPlacement(rect) {
      if (!rect || !S.popup || !S.mounted) return;
      if (rect.dockWidth) {
        const parent = S.popup.parentElement;
        if (parent.style.getPropertyValue("--ws-cm-dock-width") !== rect.dockWidth) parent.style.setProperty("--ws-cm-dock-width", rect.dockWidth);
        return;
      }
      for (const key of ["left", "top", "width", "height"]) {
        const value = rect[key] + "px";
        if (S.popup.style[key] !== value) S.popup.style[key] = value;
      }
      if (S.caret) {
        if (S.caret.dataset.side !== rect.caretSide) S.caret.dataset.side = rect.caretSide;
        const bottom = rect.caretBottom + "px";
        if (S.caret.style.bottom !== bottom) S.caret.style.bottom = bottom;
      }
    }
    let popupPlacement = null;
    function reposition() { popupPlacement = null; applyPopupPlacement(readPopupPlacement()); }
    function repositionPhased() {
      const popup = S.popup, cancel = S.cancel;
      if (popupPlacement && popupPlacement.popup === popup && popupPlacement.cancel === cancel) return;
      const pending = popupPlacement = { popup, cancel };
      const current = () => popupPlacement === pending && S.mounted && S.popup === popup && S.cancel === cancel && !cancel?.signal.aborted;
      const read = () => {
        if (!current()) return;
        const rect = readPopupPlacement();
        const write = () => { if (current()) { popupPlacement = null; applyPopupPlacement(rect); } };
        if (typeof global.wsWritePhase === "function") global.wsWritePhase(write);
        else write();
      };
      if (typeof global.wsReadPhase === "function") global.wsReadPhase(read);
      else if (global.requestAnimationFrame) global.requestAnimationFrame(read);
      else read();
    }

    function renderConfirmCard(doc, card) {
      return mdApi().renderConfirmCard(doc, card, localCardStatus, t, render);
    }

    function isBrainActive() {
      return S.brainMode && !!(S.brainInfo && S.brainInfo.replyId);
    }

    function render() {
      if (!S.popup || !S.mounted) return;
      const doc = docRef();
      const st = statusForSnapshot(S.snapshot);
      const activeBrain = isBrainActive();
      if (S.statusDot) S.statusDot.dataset.state = st.dot;
      if (S.subtitleEl && !activeBrain) S.subtitleEl.textContent = st.subtitle;

      const summaries = Array.isArray(S.snapshot.tier1Summary) ? S.snapshot.tier1Summary : [];
      if (S.tier1Dot) S.tier1Dot.hidden = summaries.length === 0;
      if (S.tier1Metrics) {
        const turns = S.snapshot.rotationMeta?.turns ?? 0;
        const maxTurns = S.snapshot.rotationMeta?.maxTurns ?? 20;
        S.tier1Metrics.textContent = t("js.companion.messenger.tier1_turns", "Turns %d/%d", turns, maxTurns);
      }
      if (S.tier1SummaryEl) {
        S.tier1SummaryEl.replaceChildren();
        if (summaries.length === 0) {
          const empty = doc.createElement("p");
          empty.className = "ws-cm-tier1-empty";
          empty.textContent = t("js.companion.messenger.tier1_empty", "No Tier-1 summary entries yet.");
          S.tier1SummaryEl.append(empty);
        } else {
          for (const line of summaries) {
            const p = doc.createElement("p");
            p.className = "ws-cm-tier1-line";
            p.textContent = "• " + String(line);
            S.tier1SummaryEl.append(p);
          }
        }
      }

      if (S.typingEl && S.typingLabel) {
        S.typingEl.hidden = activeBrain || !st.typing;
        if (!activeBrain) S.typingLabel.textContent = st.typing;
      }

      if (S.threadEl) {
        const wasNearBottom = (S.threadEl.scrollHeight - S.threadEl.scrollTop - S.threadEl.clientHeight) < 48;
        const msgs = Array.isArray(S.snapshot.messages) ? S.snapshot.messages : [];
        const pendingApproval = S.snapshot.pendingApproval && S.snapshot.pendingApproval.requestId ? S.snapshot.pendingApproval : null;
        // Patch by key: each row (and the empty/echo blocks) is cached with a
        // signature of everything it displays. A typing/state-only snapshot
        // re-uses the same nodes, so unchanged bubbles are neither re-parsed
        // as Markdown nor re-inserted (which would replay the entry animation).
        const used = new Set();
        const keyed = (key, sig, build) => {
          used.add(key);
          const hit = nodeCache.get(key);
          if (hit && hit.sig === sig) return hit.node;
          const node = build();
          nodeCache.set(key, { sig, node });
          return node;
        };
        const nextNodes = [];
        if (msgs.length === 0 && !pendingApproval) {
          nextNodes.push(keyed("empty", "empty", () => {
            const empty = doc.createElement("div");
            empty.className = "ws-cm-empty";
            empty.textContent = t("js.companion.messenger.empty", "Send a quick note — it buzzes your companion's desk smartphone.");
            return empty;
          }));
        } else {
          let prevSender = "";
          let prevDayKey = "";
          const formatDate = mdApi().formatDate;
          msgs.forEach((msg, idx) => {
            const isUser = msg.sender === "user";
            const isCont = prevSender === msg.sender;
            prevSender = msg.sender;
            const day = typeof formatDate === "function" ? formatDate(msg.createdAt, t) : { key: "", label: "" };
            const showDate = !!(day.key && day.key !== prevDayKey);
            if (day.key) prevDayKey = day.key;
            const card = msg.confirmCard && typeof msg.confirmCard === "object" ? msg.confirmCard : null;
            const sig = JSON.stringify([
              msg.sender, isCont, showDate ? day.label : "", msg.text || "", msg.tone || "", msg.createdAt || 0,
              card ? [card, localCardStatus.get(card.id) || ""] : null
            ]);
            nextNodes.push(keyed("m:" + (msg.id || "#" + idx), sig, () => {
              const row = doc.createElement("div");
              row.className = "ws-cm-msg " + (isUser ? "user" : "ai") + (isCont ? " is-cont" : "") + (showDate ? " has-date-divider" : "");

              if (showDate) {
                const divider = doc.createElement("div");
                divider.className = "ws-cm-date-divider";
                const pill = doc.createElement("span");
                pill.textContent = day.label;
                divider.append(pill);
                row.append(divider);
              }

              const av = doc.createElement("div");
              av.className = "ws-cm-msg-av" + (isUser ? " user-av" : "") + (isCont ? " is-cont" : "");
              if (!isCont) {
                if (isUser) av.textContent = "U";
                else av.append(makeSvg(doc, "avatar"));
              }
              row.append(av);

              const timeText = formatTime(msg.createdAt);
              const col = doc.createElement("div");
              col.className = "ws-cm-msg-col";
              if (!isCont) {
                const senderRow = doc.createElement("div");
                senderRow.className = "ws-cm-sender-row";
                const sender = doc.createElement("span");
                sender.className = "ws-cm-sender";
                sender.textContent = isUser ? t("js.extchat.you", "You") : t("js.companion.messenger.title", "Companion");
                const inlineTime = doc.createElement("time");
                inlineTime.className = "ws-cm-inline-time";
                inlineTime.textContent = timeText;
                senderRow.append(sender, inlineTime);
                col.append(senderRow);
              }

              const line = doc.createElement("div");
              line.className = "ws-cm-bubble-line";
              const bubbleBox = doc.createElement("div");
              bubbleBox.className = "ws-cm-bubble-box";
              const bubble = doc.createElement("div");
              bubble.className = "ws-cm-bubble ws-cm-md";
              renderMarkdownInto(doc, bubble, msg.text || "");
              hydrateMath(bubble);
              hydrateReply(bubble, msg);
              const inMeta = doc.createElement("span");
              inMeta.className = "ws-cm-inbubble-meta";
              const inTime = doc.createElement("time");
              inTime.className = "ws-cm-inbubble-time";
              inTime.textContent = timeText;
              inMeta.append(inTime);
              if (isUser) {
                // Decision (2125): one optional "sent" check only; no read label, no double check.
                const check = makeSvg(doc, "check");
                check.setAttribute("class", "ws-cm-i ws-cm-sent-check");
                inMeta.append(check);
              }
              bubbleBox.append(bubble, inMeta);

              const outMeta = doc.createElement("span");
              outMeta.className = "ws-cm-out-meta";
              const time = doc.createElement("time");
              time.className = "ws-cm-time";
              time.textContent = timeText;
              outMeta.append(time);
              line.append(bubbleBox, outMeta);
              col.append(line);

              const tm = !isUser ? toneMeta(msg.tone) : null;
              if (tm) {
                const pills = doc.createElement("div");
                pills.className = "ws-cm-meta-pills";
                const pill = doc.createElement("span");
                pill.className = "ws-cm-react-pill" + (tm.cls ? " " + tm.cls : "");
                pill.textContent = tm.label;
                pills.append(pill);
                col.append(pills);
              }
              if (card) col.append(renderConfirmCard(doc, card));
              row.append(col);
              return row;
            }));
          });
        }
        if (pendingApproval) {
          const echoSig = JSON.stringify([pendingApproval.requestId, pendingApproval.tool || "", pendingApproval.summary || ""]);
          nextNodes.push(keyed("echo", echoSig, () => {
          const echo = doc.createElement("div");
          echo.className = "ws-cm-pause-echo";
          echo.setAttribute("role", "status");
          echo.setAttribute("data-request-id", pendingApproval.requestId);

          const head = doc.createElement("div");
          head.className = "ws-cm-pause-head";
          head.append(makeSvg(doc, "shield"));
          const title = doc.createElement("span");
          title.className = "ws-cm-pause-title";
          title.textContent = t("js.companion.messenger.approval_paused_title", "Waiting for 1-click approval");
          head.append(title);
          if (pendingApproval.tool) {
            const tool = doc.createElement("span");
            tool.className = "ws-cm-pause-tool";
            tool.textContent = pendingApproval.tool;
            head.append(tool);
          }
          echo.append(head);

          if (pendingApproval.summary) {
            const sum = doc.createElement("p");
            sum.className = "ws-cm-pause-summary";
            sum.textContent = pendingApproval.summary;
            echo.append(sum);
          }
          const hint = doc.createElement("p");
          hint.className = "ws-cm-pause-hint";
          hint.textContent = t("js.companion.messenger.approval_paused_hint", "Approve or deny in the top confirmation banner to continue.");
          echo.append(hint);
          return echo;
          }));
        }
        for (const key of [...nodeCache.keys()]) {
          if (!used.has(key)) nodeCache.delete(key);
        }
        patchChildren(S.threadEl, nextNodes);
        for (const frame of replyFrames) if (!frame.isConnected) replyFrames.delete(frame);
        if (wasNearBottom || msgs.length <= 2 || Boolean(pendingApproval)) {
          S.threadEl.scrollTop = S.threadEl.scrollHeight;
        }
      }
      syncInputSize();
    }

    // On-demand KaTeX MathML hydration for Companion Messenger bubbles.
    // Zero script fetch when no unrendered .ws-math placeholder is present.
    let mathLoading = false;
    function hasUnrenderedMath(root) {
      if (!root) return false;
      if (root.nodeType === 1 && typeof root.matches === "function" && root.matches(".ws-math:not([data-math-rendered])")) {
        return true;
      }
      if (typeof root.querySelector === "function" && root.querySelector(".ws-math:not([data-math-rendered])")) {
        return true;
      }
      if (typeof root.all === "function") {
        return root.all().some(el => (el.className || "").split(/\s+/).includes("ws-math") && !el.hasAttribute?.("data-math-rendered"));
      }
      return false;
    }
    function hydrateMath(root) {
      const doc = docRef();
      if (!doc || !global.wbKatexFile || !hasUnrenderedMath(root)) return;
      if (global.katex) {
        if (global.WsMath && typeof global.WsMath.render === "function") {
          global.WsMath.render(root);
        } else if (typeof global.wbMath === "function") {
          global.wbMath();
        }
        return;
      }
      if (mathLoading) return;
      const head = doc.head || doc.body || doc.documentElement;
      if (!head || typeof doc.createElement !== "function") return;
      mathLoading = true;
      const s = doc.createElement("script");
      s.src = global.wbKatexFile;
      s.onload = () => {
        mathLoading = false;
        if (typeof global.wbMath === "function") global.wbMath();
        else if (global.WsMath && typeof global.WsMath.render === "function") global.WsMath.render(doc);
      };
      s.onerror = () => {
        mathLoading = false;
        if (typeof s.remove === "function") s.remove();
        else if (s.parentNode) s.parentNode.removeChild(s);
      };
      head.append(s);
    }

    // Server-render authored views; user messages keep the plain Markdown path.
    const replyFrames = new Set();
    let replyThemeObserver = null;
    function hydrateReply(bubble, message) {
      if (message.sender !== "companion" || !/^<ws:view(?:\s|>)/m.test(message.text || "") || !message.id) return;
      fetchImpl()("/api/companion/phone/render?message=" + encodeURIComponent(message.id), { signal: S.cancel?.signal })
        .then(r => { if (!r.ok) throw new Error("reply render"); return r.json(); })
        .then(result => {
          if (!bubble.isConnected || typeof result.html !== "string") return;
          bubble.innerHTML = result.html;
          bubble.querySelectorAll("div.doc-frame").forEach(p => {
            const frame = bubble.ownerDocument.createElement("iframe");
            frame.className = "ws-cm-doc";
            frame.setAttribute("data-doc-key", p.getAttribute("data-doc-key") || "");
            frame.setAttribute("sandbox", p.getAttribute("data-sandbox") || "");
            frame.setAttribute("srcdoc", p.getAttribute("data-srcdoc") || "");
            frame.style.cssText = "display:block;width:100%;border:0;height:240px";
            frame.addEventListener("load", () => {
              replyTheme(frame);
            });
            replyFrames.add(frame);
            p.replaceWith(frame);
          });
          hydrateMath(bubble);
        }).catch(() => {});
    }
    function replyTheme(frame) {
      frame.contentWindow?.postMessage({ wbDoc: "theme", docKey: frame.getAttribute("data-doc-key"),
        theme: docRef().documentElement.getAttribute("data-theme") === "light" ? "light" : "dark" }, "*");
    }
    function replyMessage(event) {
      for (const frame of replyFrames) {
        if (!frame.isConnected) { replyFrames.delete(frame); continue; }
        if (event.source !== frame.contentWindow || event.data?.docKey !== frame.getAttribute("data-doc-key")) continue;
        if (event.data.wbDoc === "height" && Number.isFinite(event.data.height) && event.data.height >= 0 && event.data.height < 100000) {
          frame.style.height = Math.ceil(event.data.height) + "px";
          replyTheme(frame);
        }
      }
    }

    function dispose() {
      popupPlacement = null;
      mathLoading = false;
      global.removeEventListener?.("message", replyMessage);
      replyFrames.clear();
      replyThemeObserver?.disconnect();
      replyThemeObserver = null;
      F.releaseSettingsPopup?.();
      S.cancel?.abort();
      S.cancel = null;
      try { S.inputApi?.destroy?.(); } catch (_) { /* best effort */ }
      S.inputApi = null;
      try { S.cc?.destroy?.(); S.resizer?.destroy?.(); } catch (_) { /* best effort */ }
      S.cc = S.resizer = null;
      nodeCache.clear();
      S.popup?.remove?.();
      S.popup = S.caret = S.statusDot = S.nameEl = S.subtitleEl = null;
      S.popoutBtn = S.tier1Btn = S.tier1Dot = S.pinBtn = S.settingsBtn = S.closeBtn = null;
      S.tier1Strip = S.tier1Metrics = S.tier1SummaryEl = S.tier1ResetBtn = null;
      S.brainWrap = S.brainFrame = S.brainFallbackEl = S.brainFallbackMsg = S.brainRetryBtn = null;
      S.threadEl = S.typingEl = S.typingLabel = S.composerEl = S.inputEl = S.sendBtn = null;
      S.brainMode = false;
      S.brainInfo = null;
      S.brainError = "";
      S.brainLoading = false;
      S.brainDenied = false;
      S.brainLegacy = false;
      S.mountedBrainRid = "";
      S.cmTheme = undefined;
      S.openState = false;
      S.mounted = false;
    }

    Object.assign(F, global.WsCompanionMessengerControl.install({
      S, t, statusForSnapshot, docRef, fetchImpl, render, reposition, repositionPhased, syncInputSize,
      resetComposer, buildDom, attachWsInput, isBrainActive, dispose
    }));

    return {
      mount: F.mount,
      dispose,
      open: F.open,
      close: F.close,
      toggle: F.toggle,
      keyboardToggle: F.keyboardToggle,
      beginSettings: F.beginSettings,
      endSettings: F.endSettings,
      syncSettings: F.syncSettings,
      settingsShortcut: F.settingsShortcut,
      settingsFocus: F.settingsFocus,
      reposition, repositionPhased,
      applySnapshot: F.applySnapshot,
      syncTheme: F.syncTheme,
      syncAppearance: F.syncAppearance,
      syncMessengerTheme: F.syncMessengerTheme,
      onBrainChanged: F.onBrainChanged,
      isMounted() { return S.mounted; },
      isOpen() { return S.openState; },
      isPinned() { return S.pinned; },
      // True once the daemon refused this viewer the Brain (401/403): a remote
      // viewer, whose loopback-only companion write routes answer 404.
      isBrainDenied() { return S.brainDenied; },
      getState() { return { open: S.openState, pinned: S.pinned, tier1Open: S.tier1Open, brainMode: S.brainMode, brainInfo: S.brainInfo, snapshot: S.snapshot }; },
      computePopupRect
    };
  }


  const controller = createMessengerController();
  global.WsCompanionMessenger = controller;
  if (global.WsCompanion) {
    global.WsCompanion.messenger = controller;
    global.WsCompanion.computePopupRect = computePopupRect;
  }
})(window);
