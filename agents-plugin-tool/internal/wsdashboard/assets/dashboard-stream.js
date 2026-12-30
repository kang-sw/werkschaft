  // --- stream ----------------------------------------------------------------
  const consentBanner = doc.querySelector("[data-openai-consent]");
  let consentPrompt = 0, consentLocal = false, dismissedConsentPrompt = 0;
  let consentResize, consentBannerHeight = "", consentBannerPending = "", consentBannerDirty = false;
  const consentPhaseOwner = {};

  function setConsentBannerHidden(hidden) {
    consentBanner.hidden = hidden;
    if (hidden) {
      root.removeAttribute("data-account-banner");
      consentResize?.disconnect();
      consentBannerDirty = false;
      consentBannerHeight = "";
      consentBannerPending = "";
      if (typeof window !== "undefined" && window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) {
        window.wsLayoutScheduler.cancelOwner(consentPhaseOwner);
      }
      root.style.removeProperty("--account-banner-height");
    } else {
      root.setAttribute("data-account-banner", "");
      if (typeof ResizeObserver === "function") {
        consentResize ||= new ResizeObserver((entries) => {
          if (consentBanner.hidden) return;
          const pageHidden = (typeof shHidden !== "undefined" && shHidden) || (typeof docHidden === "function" ? docHidden() : !!(typeof doc !== "undefined" && doc && doc.hidden));
          if (pageHidden) { consentBannerDirty = true; return; }
          const entry = entries && entries[0];
          const bbs = entry && entry.borderBoxSize;
          const box = bbs && (Array.isArray(bbs) || bbs.length ? bbs[0] : bbs);
          const rawH = box && typeof box.blockSize === "number" ? box.blockSize : (entry && entry.contentRect && typeof entry.contentRect.height === "number" ? entry.contentRect.height : 0);
          if (!(rawH > 0)) return;
          const next = Math.ceil(rawH) + "px";
          if (next === (consentBannerPending || consentBannerHeight)) return;
          consentBannerPending = next;
          wsWritePhase(() => {
            consentBannerPending = "";
            if (consentBanner.hidden || next === consentBannerHeight) return;
            consentBannerHeight = next;
            root.style.setProperty("--account-banner-height", next);
          }, { owner: consentPhaseOwner, key: "height" });
        });
        consentResize.observe(consentBanner, {box: "border-box"});
      }
    }
  }

  function showOpenAIConsent(event) {
    if (!consentBanner || !event || !Number.isSafeInteger(event.prompt) || typeof event.local !== "boolean") return;
    const {prompt, local} = event;
    if (prompt === consentPrompt && local === consentLocal) return;
    consentPrompt = prompt;
    consentLocal = local;
    setConsentBannerHidden(!prompt || prompt === dismissedConsentPrompt);
    consentBanner.replaceChildren();
    doc.dispatchEvent(new CustomEvent("ws-openai-consent", {detail: event}));
    if (consentBanner.hidden) return;

    function item(tag, className, key) {
      const node = doc.createElement(tag);
      node.className = className;
      node.textContent = wsT(key);
      return node;
    }
    const copy = doc.createElement("div");
    copy.className = "account-banner-copy";
    copy.append(item("strong", "", "js.account.banner_title"), item("p", "", "js.account.banner_description"));
    consentBanner.append(copy);
    if (!local) {
      copy.append(item("p", "account-banner-local", "js.account.banner_local_hint"));
      return;
    }
    const link = item("a", "account-link", "js.account.banner_openai_link");
    link.href = "/settings?section=account&provider=openai";
    copy.append(link);
    const controls = doc.createElement("div");
    controls.className = "account-banner-controls";
    consentBanner.append(controls);
    const error = item("p", "account-banner-error", "js.account.banner_failed");
    error.hidden = true;
    error.setAttribute("role", "alert");
    copy.append(error);

    function action(key, allowed, primary) {
      const node = item("button", "btn" + (primary ? " pri" : ""), key);
      node.type = "button";
      node.addEventListener("click", async function () {
        const buttons = controls.querySelectorAll("button");
        buttons.forEach(button => { button.disabled = true; });
        error.hidden = true;
        const dismiss = allowed === undefined;
        try {
          const response = await fetch("/api/account/consent" + (dismiss ? "/dismiss" : ""), {
            method: "POST", credentials: "same-origin", headers: {"Content-Type": "application/json"},
            body: JSON.stringify(dismiss ? {prompt} : {prompt, allowed})
          });
          if (!response.ok) throw new Error();
          dismissedConsentPrompt = prompt;
          if (consentPrompt === prompt) setConsentBannerHidden(true);
        } catch (_) {
          error.hidden = false;
        } finally {
          buttons.forEach(button => { button.disabled = false; });
        }
      });
      return node;
    }
    const close = action("js.account.banner_close");
    close.className = "btn account-banner-close";
    close.title = close.textContent;
    close.setAttribute("aria-label", close.textContent);
    close.textContent = "×";
    controls.append(action("js.account.banner_allow", true, true), action("js.account.banner_deny", false), close);
  }

  // The stream state shows on every indicator in the top bar: the bare dot,
  // and the harness badge's LED, which a head region swap redraws lit, so
  // the swap reapplies the state (swap above).
  // --- tab label: the count of work waiting on the user ---------------------
  // This page owns document.title (the html element's data-wb-titlehost tells
  // the board's open-question pill script to report its count here instead
  // of writing the title). The label is "(N) <base>", no prefix at 0, where N
  // sums three sources, each cached where it changes so a recount is a sum:
  //   - the rendered tracker store's unread notifications (tlTk, from the
  //     renderer's onRender);
  //   - board asks: on a session page the pill's open set (tlPill), on the
  //     index the sessions' policy chips;
  //   - permission prompts: one per agent (or peer) in the tree that shows
  //     one, the conversation's wait folded into the lead; on the index the
  //     sessions' approval phases.
  // N drops only when an item is handled (read, answered, resolved), since
  // every source is recounted, never decremented by focus. A hidden tab holds
  // region updates back (connect), so a held update of a counted region is
  // parsed detached instead, once per new hash (tlHeld), and the counts read
  // it in place of the live region until the tab shows again.
  var TL_REGIONS = mode === "index" ? { sessions: 1 } : { board: 1, convlive: 1, tree: 1 };
  var TL_ASK = '.card.policy[id^="item-"], .arow[id^="item-"], .ckrow[data-id]:not([data-assumed])';
  var tlHeld = {}, tlPill = 0, tlTk = 0, tlAsks = -1, tlPerm = 0, tlN = -1, tlBase = null;
  function tlRetitle() {
    // The shell's title is its shown frame's (the title message).
    if (shell) return;
    var n = tlTk + tlPerm + (tlAsks >= 0 ? tlAsks : tlPill);
    if (n === tlN) return;
    tlN = n;
    if (tlBase === null) {
      tlBase = root.getAttribute("data-wb-title");
      if (tlBase === null) { tlBase = doc.title.replace(/^\(\d+\) /, ""); root.setAttribute("data-wb-title", tlBase); }
    }
    doc.title = (n ? "(" + n + ") " : "") + tlBase;
    shPost("title", { title: doc.title });
  }
  window.wbTitleCount = function (n) { tlPill = n; tlRetitle(); };
  // tlRebase replaces the label's base (a rename's new tab title, which a
  // head swap brings).
  function tlRebase(base) {
    if (shell || !base || base === tlBase) return;
    tlBase = base;
    root.setAttribute("data-wb-title", base);
    tlN = -1;
    tlRetitle();
  }
  function tlRoot(name) { return tlHeld[name] ? tlHeld[name].root : region(name); }
  // tlDrafted: the pill's reply rule (a pick, a ticked ack, or a note).
  function tlDrafted(el) {
    var box = el.querySelector("label.ack > input, label.ck > input");
    return !!(el.querySelector('.opt[data-opt][aria-pressed="true"]') || (box && box.checked) || el.hasAttribute("data-no") || (window.WsBoardNotes && window.WsBoardNotes.has("item:" + el.getAttribute("data-id"))));
  }
  // tlHeldAsks counts a held board the pill's way without its DOM: its asks,
  // less those drafted in the live board and those the newest sent records
  // (in the held conversation when one waits, else the live one) name.
  function tlHeldAsks() {
    var b = tlRoot("board"), live = region("board"), c = tlRoot("convlive"), drafted = {}, sent = {};
    if (!b) return 0;
    if (live) boardQ(TL_ASK).forEach(function (el) { if (tlDrafted(el)) drafted[el.getAttribute("data-id")] = 1; });
    if (c) q(".sentdata i[data-id]", c).forEach(function (i) { sent[i.getAttribute("data-id")] = 1; });
    return q(TL_ASK, b).filter(function (el) {
      var id = el.getAttribute("data-id");
      return !drafted[id] && !sent[id] && !(window.wbPill && window.wbPill.isHeld && window.wbPill.isHeld(el));
    }).length;
  }
  // The tree's hidden compact roster (.ag-source) does not count: it repeats
  // this tree's running rows outside any .agent and adds linked delegate
  // sessions' agents, so it would add a lead wait that is not there.
  function tlPerms() {
    var t = tlRoot("tree"), c = tlRoot("convlive"), units = [];
    function add(u) { if (units.indexOf(u) < 0) units.push(u); }
    if (t) q(".phase.permission, .brow.perm", t).forEach(function (el) { if (!el.closest(".ag-source")) add(el.closest(".agent, .peer") || "lead"); });
    if (t && t.querySelector("[data-lazy-tree][data-perm]")) add("lead");
    if (c && c.querySelector(".permwait")) add((t && t.querySelector(".agent.root")) || "lead");
    return units.length;
  }
  // tlCount recounts the region-borne sources from the live regions, or the
  // held parse of one.
  function tlCount() {
    if (mode === "index") {
      var r = tlRoot("sessions");
      tlAsks = r ? q(".sess .chip.policy", r).reduce(function (a, el) { return a + (parseInt(el.textContent, 10) || 0); }, 0) : 0;
      tlPerm = r ? q(".sess .phase.permission", r).length : 0;
    } else {
      tlAsks = tlHeld.board || tlHeld.convlive ? tlHeldAsks() : -1;
      tlPerm = tlPerms();
    }
    tlRetitle();
  }
  // tlHold parses a held update of a counted region, once per new hash.
  function tlHold(name, hash, html) {
    if (!TL_REGIONS[name]) return;
    var was = tlHeld[name], el = region(name);
    if (was ? was.hash === hash : !el || el.getAttribute("data-h") === hash) return;
    tlHeld[name] = { hash: hash, root: name === "board" || name === "tree" ? streamInputPreview(name, hash, html) : frag(html) };
    tlCount();
  }
  // The tracker term and its new arrivals: each store's first loaded render
  // sets its baseline of unread keys silently; a later key not in it is new.
  // A new one toasts while the tab shows, and waits in tlHidden for one
  // summary toast while it is hidden (tlShown).
  var tlBaseKeys = {}, tlHidden = [], tlLastU = null;
  function tlTracker(u) {
    tlLastU = u;
    // a store no longer listed forgets its baseline and waiting arrivals;
    // listed again, it sets a new baseline silently
    Object.keys(tlBaseKeys).forEach(function (s) { if (tkOrder.indexOf(s) < 0) delete tlBaseKeys[s]; });
    tlHidden = tlHidden.filter(function (x) { return tkOrder.indexOf(x.store) >= 0; });
    tlTk = u && u.ready ? u.entries.length : 0;
    if (u && u.ready) {
      var base = tlBaseKeys[u.store];
      if (!base) {
        base = tlBaseKeys[u.store] = {};
        u.entries.forEach(function (x) { base[x.key] = 1; });
      } else {
        u.entries.forEach(function (x) {
          if (base[x.key]) return;
          base[x.key] = 1;
          if (docHidden()) tlHidden.push(x);
          else if (!shHidden) tlNotice(x);
        });
      }
    }
    tlRetitle();
  }
  function tlNotice(x) {
    if (!window.WsToast) return;
    var text = x.label + " · " + x.title + (x.author ? " · " + x.author : "");
    window.WsToast.show(text, { kind: "notice", onClick: function () { if (tkApi) tkApi.openNotice(x); } });
  }
  function tlShown() {
    if (docHidden()) return;
    var u = tlLastU, still = {};
    if (u && u.ready) u.entries.forEach(function (x) { still[x.store + "\n" + x.key] = 1; });
    var n = tlHidden.filter(function (x) { return still[x.store + "\n" + x.key]; }).length;
    tlHidden = [];
    if (!n || !window.WsToast) return;
    var store = u.store;
    window.WsToast.show(wsTn("js.toast.newnotes", n), { kind: "summary", onClick: function () { if (tkApi) tkApi.openNotify(store); } });
  }

  var dashBannerResize = null, dashBannerHeight = "", dashBannerPending = "", dashBannerDirty = false, dashBannerPhaseOwner = {};
  function setDashBannerSpace(shown) {
    var b = $("dash-banner");
    if (!b || !root || typeof root.setAttribute !== "function") return;
    if (!shown) {
      root.removeAttribute("data-dash-banner");
      if (dashBannerResize) dashBannerResize.disconnect();
      dashBannerDirty = false;
      dashBannerHeight = "";
      dashBannerPending = "";
      if (typeof window !== "undefined" && window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) {
        window.wsLayoutScheduler.cancelOwner(dashBannerPhaseOwner);
      }
      if (root.style && root.style.removeProperty) root.style.removeProperty("--dash-banner-height");
      return;
    }
    root.setAttribute("data-dash-banner", "");
    function applyHeight(h) {
      if (b.hidden || !root.style || !root.style.setProperty || !(h > 0)) return;
      var next = Math.ceil(h) + "px";
      if (next === dashBannerHeight) return;
      dashBannerHeight = next;
      dashBannerPending = "";
      root.style.setProperty("--dash-banner-height", next);
    }
    if (b.offsetHeight) applyHeight(b.offsetHeight);
    if (typeof ResizeObserver === "function") {
      dashBannerResize = dashBannerResize || new ResizeObserver(function (entries) {
        if (b.hidden) return;
        var pageHidden = (typeof shHidden !== "undefined" && shHidden) || (typeof docHidden === "function" ? docHidden() : !!(typeof doc !== "undefined" && doc && doc.hidden));
        if (pageHidden) { dashBannerDirty = true; return; }
        var entry = entries && entries[0];
        if (!entry) return;
        var bbs = entry.borderBoxSize;
        var box = bbs && (Array.isArray(bbs) || bbs.length ? bbs[0] : bbs);
        var rawH = box && typeof box.blockSize === "number" ? box.blockSize : (entry.contentRect && typeof entry.contentRect.height === "number" ? entry.contentRect.height : 0);
        if (rawH > 0) {
          var next = Math.ceil(rawH) + "px";
          if (next === (dashBannerPending || dashBannerHeight)) return;
          dashBannerPending = next;
          wsWritePhase(function () {
            dashBannerPending = "";
            if (b.hidden || next === dashBannerHeight) return;
            dashBannerHeight = next;
            if (root.style && root.style.setProperty) root.style.setProperty("--dash-banner-height", next);
          }, { owner: dashBannerPhaseOwner, key: "height" });
        } else {
          wsReadPhase(function () {
            if (b.hidden) return;
            var h = b.offsetHeight || 0;
            if (!(h > 0)) return;
            var next2 = Math.ceil(h) + "px";
            if (next2 === (dashBannerPending || dashBannerHeight)) return;
            dashBannerPending = next2;
            wsWritePhase(function () {
              dashBannerPending = "";
              if (b.hidden || next2 === dashBannerHeight) return;
              dashBannerHeight = next2;
              if (root.style && root.style.setProperty) root.style.setProperty("--dash-banner-height", next2);
            }, { owner: dashBannerPhaseOwner, key: "height" });
          }, { owner: dashBannerPhaseOwner, key: "resync" });
        }
      });
      dashBannerResize.observe(b, { box: "border-box" });
    }
  }
  if (doc && doc.addEventListener) {
    doc.addEventListener("ws-page-visibility", function () {
      var pageHidden = (typeof shHidden !== "undefined" && shHidden) || (typeof docHidden === "function" ? docHidden() : !!doc.hidden);
      if (pageHidden) return;
      if (consentBannerDirty && consentBanner && !consentBanner.hidden) {
        consentBannerDirty = false;
        wsReadPhase(function () {
          if (consentBanner.hidden) return;
          var h = consentBanner.offsetHeight || (consentBanner.getBoundingClientRect ? consentBanner.getBoundingClientRect().height : 0);
          var next = h > 0 ? Math.ceil(h) + "px" : "";
          if (!next || next === (consentBannerPending || consentBannerHeight)) return;
          consentBannerPending = next;
          wsWritePhase(function () {
            consentBannerPending = "";
            if (consentBanner.hidden || next === consentBannerHeight) return;
            consentBannerHeight = next;
            root.style.setProperty("--account-banner-height", next);
          }, { owner: consentPhaseOwner, key: "height" });
        }, { owner: consentPhaseOwner, key: "resync" });
      }
      if (dashBannerDirty) {
        var b = $("dash-banner");
        dashBannerDirty = false;
        if (b && !b.hidden) {
          wsReadPhase(function () {
            if (b.hidden) return;
            var h = b.offsetHeight || (b.getBoundingClientRect ? b.getBoundingClientRect().height : 0);
            var next = h > 0 ? Math.ceil(h) + "px" : "";
            if (!next || next === (dashBannerPending || dashBannerHeight)) return;
            dashBannerPending = next;
            wsWritePhase(function () {
              dashBannerPending = "";
              if (b.hidden || next === dashBannerHeight) return;
              dashBannerHeight = next;
              if (root.style && root.style.setProperty) root.style.setProperty("--dash-banner-height", next);
            }, { owner: dashBannerPhaseOwner, key: "height" });
          }, { owner: dashBannerPhaseOwner, key: "resync" });
        }
      }
    });
  }
  function clearBanner() {
    var b = $("dash-banner");
    if (!b) return;
    b.hidden = true;
    b.textContent = "";
    setDashBannerSpace(false);
  }
  function banner(text, action) {
    var b = $("dash-banner");
    if (!b) return;
    if (action && action.label && typeof action.run === "function" && typeof doc.createElement === "function") {
      b.textContent = "";
      var msg = doc.createElement("span");
      msg.className = "dash-banner-text";
      msg.textContent = text;
      b.appendChild(msg);
      var btn = doc.createElement("button");
      btn.type = "button";
      btn.className = "dash-banner-btn";
      btn.textContent = action.label;
      btn.addEventListener("click", function () {
        btn.disabled = true;
        Promise.resolve().then(function () { return action.run(); }).catch(function () {}).finally(function () { btn.disabled = false; });
      });
      b.appendChild(btn);
    } else {
      b.textContent = text;
    }
    b.hidden = false;
    setDashBannerSpace(true);
  }

  var sseOn = false;
  var routerStack = null;
  // prefillPrompt puts text before the draft of a live, loaded composer. It
  // never sends, and returns false when the composer cannot take the text.
  function prefillPrompt(text) {
    if (!draftLoaded || draftDetached || cmdSel || !liveMode) return false;
    editText(0, 0, text + (ctext.value ? "\n" : ""));
    return true;
  }
  // handoffPrompt leaves a compact Explore-card capsule under the same
  // guards; without a capsule editor its gist text falls back to prefill.
  function handoffPrompt(ref) {
    if (!draftLoaded || draftDetached || cmdSel || !liveMode || !ref) return false;
    if (inlineEditor()) {
      if (!putHandoffCapsule(ref)) return false;
      queueDraft();
      return true;
    }
    return typeof ref.gist === "string" && ref.gist ? prefillPrompt(ref.gist) : false;
  }
  // A mail draft handed to this session asks for its prompt here
  // (ext-chat/mail-draft-handoff.ts). An uncancelled event means refused.
  if (doc.addEventListener) doc.addEventListener("ws:mail-draft-handoff", function (event) {
    var detail = event.detail;
    if (event.defaultPrevented || !detail || !rid || detail.rid !== rid || typeof detail.text !== "string" || !detail.text) return;
    if (prefillPrompt(detail.text)) event.preventDefault();
  });
  function routerOpenSettings(href) {
    var target = typeof href === "string" && href ? href : "/settings?section=tier_routing";
    if (typeof window.wsOpenSettings === "function") {
      window.wsOpenSettings(target);
      return;
    }
    if (typeof go === "function") {
      go(target);
      return;
    }
    if (typeof framed !== "undefined" && framed && typeof shPost === "function") {
      var origin = (window.location && window.location.origin) || "";
      shPost("nav", { href: origin ? origin + target : target });
      return;
    }
    if (window.location) window.location.href = target;
  }
  function routerWarn(text, opts) {
    if (!opts) { noteWarn(text); return; }
    if (!window.WsToast) return;
    var showOpts = { kind: "warn" };
    if (typeof opts.onClick === "function") showOpts.onClick = opts.onClick;
    if (Array.isArray(opts.actions) && opts.actions.length) showOpts.actions = opts.actions;
    window.WsToast.show(text, showOpts);
  }
  if (window.WsRouterStack && $("erouter-dock")) {
    var mountRouterStack = function () {
      routerStack = window.WsRouterStack.mount({
        rid: rid, hidden: pageHidden, t: wsT, warn: routerWarn,
        openSettings: routerOpenSettings,
        pin: ConvoScroll.queuePin,
        prefill: prefillPrompt,
        handoff: handoffPrompt,
        frames: routerFrames
      });
    };
    onSessionReset(function () { routerStack?.dispose(); routerStack = null; });
    onSessionBoot(mountRouterStack);
    mountRouterStack();
  }
  function connected(on) {
    if (sseOn !== on) {
      sseOn = on;
      // A reconnect with unchanged hashes sends no live fragment.
      if (typeof convMotionStreamSync === "function") convMotionStreamSync(on);
      if (typeof syncTickTimer === "function") syncTickTimer();
    }
    // A drop may be a daemon replaced underneath: the permission support
    // read before it no longer counts (dashboard-leads.js permStreamSync).
    if (typeof permStreamSync === "function") permStreamSync(on);
    q(".dwrap > .top #sse").forEach(function (el) {
      el.classList.toggle("off", !on);
      el.title = wsT(on ? "js.sse.title.on" : "js.sse.title.off");
    });
    // The Workpanel's live indicator (dashboard-workpanel.js) follows it.
    if (typeof wpStreamSync === "function") wpStreamSync(on);
    if (typeof miniFrameStreamSync === "function") miniFrameStreamSync(on);
  }
  // openStream opens a live stream (the daemon's sse.go and stream_ws.go)
  // over WebSocket: a browser counts WebSocket connections apart from the six
  // HTTP/1.1 connections it keeps per host, so open streams (one per tab, one
  // more for an open support chat) never hold up the page GETs, tracker
  // reads, and sends that share those six. Each frame is {event, data}, the
  // SSE stream's event name and data; a ping is answered with a pong, which
  // keeps the daemon from dropping the connection as dead. on.open runs when
  // the connection opens, on.events[name](data) per event, and on.drop once
  // when the connection fails or closes, never after the returned close().
  function openStream(path, on) {
    var visible = !pageHidden();
    var ws = new WebSocket((location.protocol === "https:" ? "wss://" : "ws://") + location.host + path + (path.indexOf("?") < 0 ? "?" : "&") + "display=" + (visible ? "1" : "0")), over = false;
    function visibility() {
      if (over || ws.readyState !== WebSocket.OPEN) return;
      try { ws.send(JSON.stringify({ event: "visibility", visible: !pageHidden() })); } catch (x) {}
    }
    function cleanup() {
      if (!doc.removeEventListener) return;
      doc.removeEventListener("visibilitychange", visibility);
      doc.removeEventListener("ws-page-visibility", visibility);
    }
    if (doc.removeEventListener) {
      doc.addEventListener("visibilitychange", visibility);
      doc.addEventListener("ws-page-visibility", visibility);
    }
    function drop() {
      if (over) return;
      over = true;
      cleanup();
      try { ws.close(); } catch (x) {}
      if (window.wsDashboardLoginProbe) window.wsDashboardLoginProbe();
      if (on.drop) on.drop();
    }
    ws.onopen = function () { if (!over) { visibility(); if (on.open) on.open(); } };
    ws.onerror = drop;
    ws.onclose = drop;
    ws.onmessage = function (e) {
      if (over) return;
      var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("stream", "ws.onmessage") : null;
      var evName = "";
      var rawBytes = typeof e.data === "string" ? e.data.length : 0;
      var skipCrumb = false;
      try {
        var m = null;
        try { m = JSON.parse(e.data); } catch (x) { return; }
        if (!m || typeof m.event !== "string") return;
        evName = m.event;
        if (on.message) on.message(m, e.data);
        if (m.event === "ping") { skipCrumb = true; try { ws.send('{"event":"pong"}'); } catch (x) {} return; }
        var fn = on.events && Object.prototype.hasOwnProperty.call(on.events, m.event) && on.events[m.event];
        if (typeof fn === "function") {
          // These handlers consume region DOM or dispatch account/banner changes.
          // mode is a region payload and flushes in onRegion below.
          if (/^(conv-reveal|account-changed|openai-consent|wb-items)$/.test(m.event)) flushRegionApplies();
          fn(m.data);
        }
      } finally {
        if (jTok && !skipCrumb) WsJank.end(jTok, { event: evName, bytes: rawBytes });
      }
    };
    function send(payload) {
      if (over || ws.readyState !== WebSocket.OPEN) return false;
      var raw = typeof payload === "string" ? payload : JSON.stringify(payload);
      var bytes = typeof TextEncoder === "function" ? new TextEncoder().encode(raw).length : raw.length;
      if (bytes > 1024) return false;
      try { ws.send(raw); return true; } catch (x) { return false; }
    }
    return { close: function () { over = true; cleanup(); try { ws.close(); } catch (x) {} }, send: send };
  }
  // preview.js runs as its own script, outside this bundle's scope; a page
  // without this bundle (a framed preview) leaves it undefined.
  window.WsOpenStream = openStream;
