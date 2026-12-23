  // --- stream ----------------------------------------------------------------
  const consentBanner = doc.querySelector("[data-openai-consent]");
  let consentPrompt = 0, consentLocal = false, dismissedConsentPrompt = 0;
  let consentResize;

  function setConsentBannerHidden(hidden) {
    consentBanner.hidden = hidden;
    if (hidden) {
      root.removeAttribute("data-account-banner");
      consentResize?.disconnect();
      root.style.removeProperty("--account-banner-height");
    } else {
      root.setAttribute("data-account-banner", "");
      if (typeof ResizeObserver === "function") {
        consentResize ||= new ResizeObserver(([entry]) => {
          if (!consentBanner.hidden) root.style.setProperty("--account-banner-height", entry.borderBoxSize[0].blockSize + "px");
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

  var dashBannerResize = null;
  function setDashBannerSpace(shown) {
    var b = $("dash-banner");
    if (!b || !root || typeof root.setAttribute !== "function") return;
    if (!shown) {
      root.removeAttribute("data-dash-banner");
      if (dashBannerResize) dashBannerResize.disconnect();
      if (root.style && root.style.removeProperty) root.style.removeProperty("--dash-banner-height");
      return;
    }
    root.setAttribute("data-dash-banner", "");
    function syncHeight(h) {
      if (b.hidden || !root.style || !root.style.setProperty) return;
      if (h > 0) root.style.setProperty("--dash-banner-height", Math.ceil(h) + "px");
    }
    if (b.offsetHeight) syncHeight(b.offsetHeight);
    if (typeof ResizeObserver === "function") {
      dashBannerResize = dashBannerResize || new ResizeObserver(function (entries) {
        var entry = entries && entries[0];
        if (!entry || b.hidden) return;
        var h = entry.borderBoxSize && entry.borderBoxSize[0] ? entry.borderBoxSize[0].blockSize : b.offsetHeight;
        syncHeight(h);
      });
      dashBannerResize.observe(b, { box: "border-box" });
    }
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

  var sseOn = true;
  var routerStack = null;
  // prefillPrompt puts text before the draft of a live, loaded composer. It
  // never sends, and returns false when the composer cannot take the text.
  function prefillPrompt(text) {
    if (!draftLoaded || draftDetached || cmdSel || !liveMode) return false;
    editText(0, 0, text + (ctext.value ? "\n" : ""));
    return true;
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
        prefill: prefillPrompt
      });
    };
    onSessionReset(function () { routerStack?.dispose(); routerStack = null; });
    onSessionBoot(mountRouterStack);
    mountRouterStack();
  }
  function connected(on) {
    sseOn = on;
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
  // Immutable tree inputs keep each nested row independent of its children.
  // Slots are private transport comments; materialization removes every slot
  // before inserting server markup. Live, formatted DOM is never a baseline.
  var TREE_SLOT = /<!--ws-tree-row-(\d+)-->/g;
  function treeRowKey(n) {
    if (n.matches("div.agent")) {
      var d = n.querySelector(":scope > details[data-key]");
      var k = d && d.getAttribute("data-key");
      return k && k.indexOf("agent-") === 0 && k.length > 6 ? k : null;
    }
    return n.matches("details.peer[data-peer]") && n.getAttribute("data-peer") ? "peer-" + n.getAttribute("data-peer") : null;
  }
  function treeSlot(i) { return "<!--ws-tree-row-" + i + "-->"; }
  function treeSlots(html) { return Array.from(html.matchAll(TREE_SLOT), function (m) { return +m[1]; }); }
  function treeInputFull(html) {
    if (typeof html !== "string" || html.indexOf("<!--ws-tree-row-") >= 0) return null;
    var box = doc.createElement("div"), rows = Object.create(null), order = [], parents = [];
    box.innerHTML = html;
    var nodes = q("div.agent, details.peer[data-peer]", box);
    if (nodes.some(function (n, i) {
      var key = treeRowKey(n), p = n.parentElement && n.parentElement.closest("div.agent, details.peer[data-peer]");
      if (!key || rows[key]) return true;
      order.push(key); parents.push(p ? nodes.indexOf(p) : -1); rows[key] = {};
      return false;
    })) return null;
    nodes.slice().reverse().forEach(function (n) {
      var i = nodes.indexOf(n);
      rows[order[i]] = { html: n.outerHTML, node: n };
      n.replaceWith(doc.createComment("ws-tree-row-" + i));
    });
    return { shell: box.innerHTML, order: order, parents: parents, rows: rows, shellNode: { node: box } };
  }
  function treeRowNode(html, key) {
    if (typeof html !== "string") return null;
    var box = doc.createElement("div"); box.innerHTML = html;
    var n = box.firstElementChild;
    return box.childNodes.length === 1 && n && treeRowKey(n) === key && !n.querySelector("div.agent, details.peer[data-peer]") ? n : null;
  }
  function keyedSame(a, b) { return a.length === b.length && a.every(function (v, i) { return v === b[i]; }); }
  function keyedInputPatch(base, ev, rowNode, validate) {
    if (!base || !ev || typeof ev.hash !== "string" || !Array.isArray(ev.order) || !keyedSame(base.order, ev.order) || !Array.isArray(ev.rows)) return null;
    var rows = Object.create(null), changed = Object.create(null);
    Object.keys(base.rows).forEach(function (key) { rows[key] = base.rows[key]; });
    if (ev.rows.some(function (r) {
      if (!r || typeof r.key !== "string" || !rows[r.key] || changed[r.key] || typeof r.hash !== "string") return true;
      var n = rowNode(r.html, r.key);
      if (!n || (validate && !validate(n, r.key))) return true;
      changed[r.key] = true; rows[r.key] = { html: n.outerHTML, node: n };
      return false;
    })) return null;
    var next = { shell: base.shell, order: base.order, rows: rows, shellNode: base.shellNode };
    if (base.parents) next.parents = base.parents;
    return next;
  }
  function keyedInputHTML(input, slot, recursive) {
    if (typeof input === "string") return input;
    function fill(html) {
      return html.replace(slot, function (_, i) {
        var row = input.rows[input.order[+i]].html;
        return recursive ? fill(row) : row;
      });
    }
    return fill(input.shell);
  }
  function treeInputPatch(base, ev) { return treeInputDelta(base, ev); }
  function treeInputHTML(input) { return keyedInputHTML(input, TREE_SLOT, true); }
  // Validate every replacement before touching the live tree. Moving retained
  // children into a changed parent's slots preserves their node identities,
  // disclosure state, spinner and focus, even across simultaneous row changes.
  function mergeTreeRows(root, previous, next) {
    if (!previous || !next || previous.shell !== next.shell || !keyedSame(previous.order, next.order) || !keyedSame(previous.parents, next.parents)) return null;
    var nodes = q("div.agent, details.peer[data-peer]", root), live = Object.create(null), updates = Object.create(null), inserted = [];
    if (nodes.length !== previous.order.length || nodes.some(function (n, i) {
      var key = treeRowKey(n), p = n.parentElement && n.parentElement.closest("div.agent, details.peer[data-peer]");
      if (key !== previous.order[i] || (p ? nodes.indexOf(p) : -1) !== previous.parents[i]) return true;
      live[key] = n; return false;
    })) return null;
    if (next.order.some(function (key) {
      if (previous.rows[key].html === next.rows[key].html) return false;
      var n = keyedRowTake(next.rows[key], key, treeRowNode);
      if (!n || !keyedSame(treeSlots(n.outerHTML), treeSlots(previous.rows[key].html))) return true;
      updates[key] = n; return false;
    })) return null;
    next.order.slice().reverse().forEach(function (key) {
      var n = updates[key];
      if (!n) return;
      var walk = doc.createTreeWalker(n, 128), slots = [], slot;
      while ((slot = walk.nextNode())) if (/^ws-tree-row-\d+$/.test(slot.data)) slots.push(slot);
      slots.forEach(function (s) { s.replaceWith(live[next.order[+s.data.slice(12)]]); });
      live[key].replaceWith(n); live[key] = n; inserted.push(n);
    });
    return inserted;
  }

  // Panel transport rows are the existing top-level cards, not the nested
  // agenda disclosures. Canonical inputs never include reader folds, formatted
  // times, drawer styles or scroll offsets from the live DOM.
  var PANEL_SLOT = /<!--ws-panel-row-(\d+)-->/g;
  function panelRowKey(n) { return n.matches("details.panel") && /^p-.+/.test(n.id) ? n.id : null; }
  function panelInputFull(html) {
    if (typeof html !== "string" || html.indexOf("<!--ws-panel-row-") >= 0) return null;
    var box = doc.createElement("div"), rows = Object.create(null), order = [];
    box.innerHTML = html;
    if (Array.from(box.childNodes).some(function (n) { return n.nodeType !== 1 && n.nodeType !== 8 && (n.nodeType !== 3 || n.textContent.trim()); })) return null;
    if (Array.from(box.children).some(function (n) {
      var key = panelRowKey(n);
      if (!key || rows[key] || n.querySelector(".panel")) return true;
      rows[key] = { html: n.outerHTML, node: n }; order.push(key);
      n.replaceWith(doc.createComment("ws-panel-row-" + (order.length - 1)));
      return false;
    })) return null;
    return { shell: box.innerHTML, order: order, rows: rows, shellNode: { node: box } };
  }
  function panelRowNode(html, key) {
    if (typeof html !== "string" || html.indexOf("<!--ws-panel-row-") >= 0) return null;
    var box = doc.createElement("div"); box.innerHTML = html;
    var n = box.firstElementChild;
    return box.childNodes.length === 1 && n && panelRowKey(n) === key && !n.querySelector(".panel") ? n : null;
  }
  function panelInputPatch(base, ev) { return keyedInputPatch(base, ev, panelRowNode); }
  function panelInputHTML(input) { return keyedInputHTML(input, PANEL_SLOT); }
  function mergePanelRows(root, previous, next) {
    if (!previous || !next || previous.shell !== next.shell || !keyedSame(previous.order, next.order)) return null;
    var live = Object.create(null), updates = [], nodes = Array.from(root.children);
    if (nodes.length !== previous.order.length || nodes.some(function (n, i) {
      var key = panelRowKey(n);
      if (key !== previous.order[i]) return true;
      live[key] = n; return false;
    })) return null;
    if (next.order.some(function (key) {
      if (previous.rows[key].html === next.rows[key].html) return false;
      var n = keyedRowTake(next.rows[key], key, panelRowNode);
      if (!n) return true;
      updates.push(n); return false;
    })) return null;
    updates.forEach(function (n) { live[n.id].replaceWith(n); });
    return updates;
  }
  // Cards are themselves scrollers on wide screens. Preserve their offsets
  // after a panels swap lays out replacements, and remap a changed card's focused
  // keyed disclosure without touching an unchanged card's content/frame nodes.
  function panelReaderState(root) {
    var active = doc.activeElement, focus = null;
    if (active && root.contains(active)) {
      var card = active.closest("details.panel"), anchor = active.closest("[data-key]") || card, path = [], n = active;
      if (card && anchor) {
        while (n !== anchor) { path.unshift(Array.prototype.indexOf.call(n.parentElement.children, n)); n = n.parentElement; }
        focus = { old: active, card: card.id, key: anchor.getAttribute("data-key"), path: path, tag: active.tagName, href: active.getAttribute("href") };
      }
    }
    return { cards: Array.from(root.children).map(function (n) { return { key: n.id, top: n.scrollTop, left: n.scrollLeft }; }), focus: focus };
  }
  function restorePanelReader(root, state) {
    var cards = Array.from(root.children);
    state.cards.forEach(function (s) { var n = cards.find(function (c) { return c.id === s.key; }); if (n) { n.scrollTop = s.top; n.scrollLeft = s.left; } });
    var f = state.focus;
    if (!f || f.old.isConnected) return;
    var card = cards.find(function (c) { return c.id === f.card; }), n = card;
    if (card && f.key) n = q("[data-key]", card).find(function (d) { return d.getAttribute("data-key") === f.key; });
    f.path.forEach(function (i) { n = n && n.children[i]; });
    if (n && n.tagName === f.tag && n.getAttribute("href") === f.href) n.focus({ preventScroll: true });
  }

  // Baselines advance per message; only installation in the live regions waits.
  var pendingRegions = new Map(), pendingRegionFrame = 0, pendingRegionScheduled = false;
  function holdPendingRegions() {
    var pending = pendingRegions;
    pendingRegions = new Map();
    pendingRegionFrame++;
    pendingRegionScheduled = false;
    var held = hiddenRegions;
    hiddenRegions = {};
    pending.forEach(function (ev, name) {
      if (!Object.prototype.hasOwnProperty.call(held, name)) {
        hiddenRegions[name] = { hash: ev.hash, html: ev.html };
        tlHold(name, ev.hash, ev.html);
      }
    });
    Object.keys(held).forEach(function (name) { hiddenRegions[name] = held[name]; });
  }
  // --- disabled harness warnings on session badges ---------------------------
  // wsApplyDisabledHarnessBadges is the hook dashboard-lead-permissions.js
  // calls after a policy change. It decorates existing .hb[data-h] badges
  // (the current composer emblem and historic rail, hover, tree and HUD
  // rows) in place and restores their original attributes on re-enable.
  // Passing a root scopes the scan to one badge or one changed region;
  // stream applies only rescan the badge-bearing regions they replaced.
  function wsDisabledHarnessBadgeName(name) {
    var key = String(name == null ? "" : name).trim().toLowerCase();
    if (key === "pi") key = "werk";
    return key;
  }
  function wsRestoreDisabledHarnessBadge(el) {
    if (!el) return false;
    var was = el.getAttribute("data-harness-disabled") === "1";
    if (!was && el.getAttribute("data-ws-badge-orig") !== "1") return false;
    el.removeAttribute("data-harness-disabled");
    el.classList.remove("hb-disabled");
    el.classList.remove("is-disabled");
    if (el.hasAttribute("data-ws-orig-title")) el.setAttribute("title", el.getAttribute("data-ws-orig-title"));
    else el.removeAttribute("title");
    if (el.hasAttribute("data-ws-orig-aria")) el.setAttribute("aria-label", el.getAttribute("data-ws-orig-aria"));
    else el.removeAttribute("aria-label");
    el.removeAttribute("data-ws-orig-title");
    el.removeAttribute("data-ws-orig-aria");
    el.removeAttribute("data-ws-badge-orig");
    return true;
  }
  function wsApplyDisabledHarnessBadges(root) {
    if (typeof wsDisabledHarness !== "function") return 0;
    var scope = root && typeof root.querySelectorAll === "function" ? root : null;
    var host = scope || (typeof doc !== "undefined" && doc && doc.querySelectorAll ? doc :
      (typeof document !== "undefined" && document && document.querySelectorAll ? document : null));
    if (!host) return 0;
    var badges = [];
    if (scope && typeof scope.hasAttribute === "function" && scope.hasAttribute("data-h") &&
        (!scope.classList || !scope.classList.contains("region"))) badges.push(scope);
    var found = host.querySelectorAll(".hb[data-h]");
    for (var j = 0; j < found.length; j++) if (found[j] !== scope) badges.push(found[j]);
    var marked = 0;
    for (var i = 0; i < badges.length; i++) {
      var el = badges[i];
      var disabled = !!wsDisabledHarness(el.getAttribute("data-h"));
      var was = el.getAttribute("data-harness-disabled") === "1";
      if (disabled) {
        marked++;
        if (!was && el.getAttribute("data-ws-badge-orig") !== "1") {
          el.setAttribute("data-ws-badge-orig", "1");
          if (el.hasAttribute("title")) el.setAttribute("data-ws-orig-title", el.getAttribute("title"));
          if (el.hasAttribute("aria-label")) el.setAttribute("data-ws-orig-aria", el.getAttribute("aria-label"));
        }
        if (el.getAttribute("data-harness-disabled") !== "1") el.setAttribute("data-harness-disabled", "1");
        if (!el.classList.contains("hb-disabled")) el.classList.add("hb-disabled");
        if (!el.classList.contains("is-disabled")) el.classList.add("is-disabled");
        var label = wsDisabledHarnessBadgeName(el.getAttribute("data-h"));
        var warning = typeof wsT === "function" ? wsT("js.hb.disabled.title", label) : label + " disabled";
        if (el.getAttribute("title") !== warning) el.setAttribute("title", warning);
        if (el.getAttribute("aria-hidden") !== "true" && el.getAttribute("aria-label") !== warning) {
          el.setAttribute("aria-label", warning);
        }
      } else if (was || el.getAttribute("data-ws-badge-orig") === "1") {
        wsRestoreDisabledHarnessBadge(el);
      }
    }
    return marked;
  }
  var WS_BADGE_REGIONS = { tree: 1, rail: 1 };
  function wsApplyDisabledHarnessBadgesInUpdates(updates) {
    if (typeof wsDisabledHarness !== "function") return;
    if (typeof wsDisabledHarnessNames === "function" && !wsDisabledHarnessNames().length) return;
    var get = typeof region === "function" ? region :
      (typeof doc !== "undefined" && doc && typeof doc.getElementById === "function" ? function (name) { return doc.getElementById("r-" + name); } : null);
    if (!get) return;
    (updates || []).forEach(function (ev) {
      if (!ev || !WS_BADGE_REGIONS[ev.name]) return;
      var el = get(ev.name);
      if (el) wsApplyDisabledHarnessBadges(el);
    });
  }
  function wsSnapshotDisabledHarnessNames(v) {
    var entries = v && Array.isArray(v.entries) ? v.entries : null;
    var entry = null;
    if (entries) {
      for (var i = 0; i < entries.length; i++) {
        if (entries[i] && entries[i].key === "agent.disabled_harnesses") { entry = entries[i]; break; }
      }
    }
    var raw;
    if (entry) raw = entry.value;
    else if (v && Array.isArray(v.disabled_harnesses)) raw = v.disabled_harnesses;
    else return null;
    if (raw && typeof raw === "object" && !Array.isArray(raw)) raw = raw.value;
    var parts = Array.isArray(raw) ? raw : String(raw == null ? "" : raw).split(",");
    var out = [];
    for (var j = 0; j < parts.length; j++) {
      var name = String(parts[j] == null ? "" : parts[j]).trim().toLowerCase();
      if (name && out.indexOf(name) < 0) out.push(name);
    }
    return out;
  }
  // A cold page has server-rendered badges but no account event yet. Read
  // the global config snapshot once (the low-cost config route, no model or
  // provider listing and no refresh/poll loop) so existing sessions warn
  // immediately; later account changes arrive through ws-account-changed.
  // The bootstrap never advances the lead-choices generation: an in-flight
  // leadChoices request stays live, while a newer one makes this reply stale.
  var wsBadgeBootstrapStarted = false;
  function wsBootstrapDisabledHarnessBadges() {
    if (typeof wsDisabledHarnessNames !== "function" || wsDisabledHarnessNames().length) wsApplyDisabledHarnessBadges();
    if (wsBadgeBootstrapStarted) return;
    wsBadgeBootstrapStarted = true;
    if (typeof tkFetch !== "function") return;
    var accountGen = typeof supChoicesGen === "number" ? supChoicesGen : 0;
    var policyGen = typeof wsHarnessPolicyGen === "function" ? wsHarnessPolicyGen() : undefined;
    var hasChoicesGen = typeof supLeadChoicesGen === "number";
    var requestGen = hasChoicesGen ? supLeadChoicesGen : 0;
    tkFetch("/api/config/snapshot?scope=global", undefined, function (status, v) {
      if (!wsChoiceFresh(accountGen, policyGen) || (hasChoicesGen && requestGen !== supLeadChoicesGen)) return;
      if (status === 200 && v) {
        var names = wsSnapshotDisabledHarnessNames(v);
        if (names && typeof wsAdoptChoicesDisabled === "function") wsAdoptChoicesDisabled({ disabled_harnesses: names }, policyGen);
      }
      wsApplyDisabledHarnessBadges();
    });
  }
  function flushRegionApplies(paced) {
    // Invalidates an already queued callback, including across hide/show.
    pendingRegionFrame++;
    pendingRegionScheduled = false;
    if (typeof assetsSkewed !== "undefined" && assetsSkewed) {
      pendingRegions.clear();
      return;
    }
    if (pageHidden()) { holdPendingRegions(); return; }
    // Explicit flushes are synchronous barriers (mode, reconnect and DOM
    // consumers). Reveal and stream bursts take just the oldest region per
    // frame. Leave the rest unprepared for coalescing, hide and reset.
    if (!pendingRegions.size) return;
    var updates = paced ? [pendingRegions.values().next().value] : Array.from(pendingRegions.values());
    updates.forEach(function (ev) { pendingRegions.delete(ev.name); });
    applyRegions(updates);
    wsApplyDisabledHarnessBadgesInUpdates(updates);
    if (pendingRegions.size) scheduleRegionApply();
  }
  function queueRegionApply(ev, immediate) {
    if (typeof assetsSkewed !== "undefined" && assetsSkewed) return;
    pendingRegions.delete(ev.name);
    pendingRegions.set(ev.name, ev);
    if (immediate && pendingRegions.size === 1) flushRegionApplies();
    else scheduleRegionApply();
  }
  function scheduleRegionApply() {
    if (pendingRegionScheduled) return;
    pendingRegionScheduled = true;
    var token = ++pendingRegionFrame;
    sessionRaf(function () {
      if (pendingRegionFrame !== token) return;
      flushRegionApplies(true);
    });
  }
  function pendingVisibility() { if (pageHidden()) holdPendingRegions(); }
  doc.addEventListener("visibilitychange", pendingVisibility);
  doc.addEventListener("ws-page-visibility", pendingVisibility);
  onSessionReset(function () { streamConnected = false; streamBaselines = Object.create(null); pendingRegions.clear(); pendingRegionFrame++; pendingRegionScheduled = false; if (typeof stopPendingAssetsReload === "function") stopPendingAssetsReload(); });

  var lastBootId = null, RELOADED_TOAST = "ws.dashboard.reloadedToast";
  function daemonReloadToast(version, reload) {
    if (!window.WsToast) return;
    window.WsToast.show(version ? wsT("js.toast.daemon_reloaded_version", version) : wsT("js.toast.daemon_reloaded"), {
      kind: "notice",
      actions: reload ? [{ label: wsT("js.web.reload"), run: reload }] : []
    });
  }
  var ASSETS_TRIED = "ws.dashboard.assetsreload", assetsSkewed = false;
  var pendingAssetsReload = null, pendingReloadTimer = null, pendingReloadCheckQueued = false;
  var pendingReloadCleanups = [], PENDING_RELOAD_FALLBACK_MS = 500;
  function assetsAttemptKey(ev, mine) {
    var id = (ev && ev.id) || mine || "";
    var boot = ev && typeof ev.bootId === "string" && ev.bootId ? ev.bootId : "";
    return boot ? id + ":" + boot : id;
  }
  function markAssetsSkewed() {
    assetsSkewed = true;
    if (window.WsRouterStack) routerStack?.reset();
    if (typeof pendingRegions !== "undefined" && pendingRegions) pendingRegions.clear();
    if (typeof pendingRegionFrame !== "undefined") pendingRegionFrame++;
    if (typeof pendingRegionScheduled !== "undefined") pendingRegionScheduled = false;
    if (typeof hiddenRegions !== "undefined") hiddenRegions = {};
    if (typeof shell !== "undefined" && shell) {
      var frames = typeof shFrames !== "undefined" && Array.isArray(shFrames) ? shFrames : (typeof shOn !== "undefined" && shOn ? [shOn] : []);
      frames.forEach(function (ent) {
        try {
          if (ent && ent.el && ent.el.contentWindow && typeof ent.el.contentWindow.wsMarkAssetsSkewed === "function") {
            ent.el.contentWindow.wsMarkAssetsSkewed();
          }
        } catch (x) {}
      });
    }
  }
  function stopPendingAssetsReload() {
    pendingAssetsReload = null;
    pendingReloadCheckQueued = false;
    if (pendingReloadTimer !== null) {
      clearTimeout(pendingReloadTimer);
      pendingReloadTimer = null;
    }
    while (pendingReloadCleanups.length) {
      try { pendingReloadCleanups.pop()(); } catch (x) {}
    }
  }
  function executeAssetsReload(info) {
    stopPendingAssetsReload();
    if (info && info.key) {
      try { window.sessionStorage.setItem(ASSETS_TRIED, info.key); } catch (x) {}
    }
    boardSaveReload();
    // Only the active frame returns with the shell reload; inactive
    // frames would leave unreachable entries in the tab's storage.
    if (shell && shOn) {
      try { if (shOn.el && shOn.el.contentWindow && shOn.el.contentWindow.wsSaveBoardReload) shOn.el.contentWindow.wsSaveBoardReload(); } catch (e) {}
    }
    if (info && info.restarted) {
      try { window.sessionStorage.setItem(RELOADED_TOAST, JSON.stringify({ timestamp: Date.now(), version: info.version || "" })); } catch (x) {}
    }
    window.WsFrontendLog?.beforeReload?.();
    location.reload();
  }
  async function manualAssetsReload(info) {
    await draftReady;
    if (!await saveDraft()) return;
    boardSaveReload();
    if (shell && shOn) {
      try {
        var frame = shOn.el.contentWindow;
        if (typeof frame.wsPrepareSessionLeave !== "function" || await frame.wsPrepareSessionLeave()) return;
        if (frame.wsFinishSessionLeave) frame.wsFinishSessionLeave();
      } catch (x) { return; }
    }
    stopPendingAssetsReload();
    if (info && info.key) {
      try { window.sessionStorage.setItem(ASSETS_TRIED, info.key); } catch (x) {}
    }
    if (info && info.restarted) {
      try { window.sessionStorage.setItem(RELOADED_TOAST, JSON.stringify({ timestamp: Date.now(), version: info.version || "" })); } catch (x) {}
    }
    draftDetached = true;
    window.WsFrontendLog?.beforeReload?.();
    location.reload();
  }
  function hasRepoSettingsDrafts() {
    var drafts = typeof window !== "undefined" && window && window.wsSettingsRepoDrafts;
    if (!drafts || typeof drafts.values !== "function") return false;
    return Array.from(drafts.values()).some(function (d) { return !!(d && d.size > 0); });
  }
  function checkPendingAssetsReload() {
    var info = pendingAssetsReload;
    if (!info) return;
    if (holdsDraft() || shDrafts() || hasRepoSettingsDrafts()) return;
    var tried = null;
    try { tried = window.sessionStorage.getItem(ASSETS_TRIED); } catch (x) {}
    if (tried && info.key && tried === info.key) {
      stopPendingAssetsReload();
      return;
    }
    executeAssetsReload(info);
  }
  function queuePendingReloadCheck() {
    if (!pendingAssetsReload || pendingReloadCheckQueued) return;
    pendingReloadCheckQueued = true;
    setTimeout(function () {
      pendingReloadCheckQueued = false;
      checkPendingAssetsReload();
    }, 0);
  }
  function watchPendingAssetsReload() {
    if (pendingReloadCleanups.length || pendingReloadTimer !== null) return;
    var evNames = ["input", "change", "submit", "click", "ws-draft-changed"];
    function bindTarget(target) {
      if (!target || typeof target.addEventListener !== "function") return;
      evNames.forEach(function (evName) {
        target.addEventListener(evName, queuePendingReloadCheck, true);
        pendingReloadCleanups.push(function () {
          try { target.removeEventListener(evName, queuePendingReloadCheck, true); } catch (x) {}
        });
      });
    }
    var ownDoc = typeof doc !== "undefined" ? doc : (typeof document !== "undefined" ? document : null);
    bindTarget(ownDoc);
    if (typeof shell !== "undefined" && shell) {
      var frames = typeof shFrames !== "undefined" && Array.isArray(shFrames) ? shFrames.slice() : (typeof shOn !== "undefined" && shOn ? [shOn] : []);
      if (typeof shSettingsEntry !== "undefined" && shSettingsEntry) frames.push(shSettingsEntry);
      frames.forEach(function (ent) {
        try {
          if (ent && ent.el && ent.el.contentDocument && ent.el.contentDocument !== ownDoc) bindTarget(ent.el.contentDocument);
        } catch (x) {}
      });
    }
    if (window && typeof window.addEventListener === "function") {
      window.addEventListener("pagehide", stopPendingAssetsReload);
      pendingReloadCleanups.push(function () {
        try { window.removeEventListener("pagehide", stopPendingAssetsReload); } catch (x) {}
      });
    }
    function fallbackTick() {
      pendingReloadTimer = null;
      if (!pendingAssetsReload) return;
      checkPendingAssetsReload();
      if (pendingAssetsReload) pendingReloadTimer = setTimeout(fallbackTick, PENDING_RELOAD_FALLBACK_MS);
    }
    pendingReloadTimer = setTimeout(fallbackTick, PENDING_RELOAD_FALLBACK_MS);
  }
  function handleAssetsSwap(ev, fromFrame) {
    var mine = root.getAttribute("data-assets"), tried = null;
    if (!ev) return;
    var restarted = !!(fromFrame && ev.restarted);
    if (typeof ev.bootId === "string" && ev.bootId) {
      if (lastBootId !== null && lastBootId !== ev.bootId) restarted = true;
      if (lastBootId === null && !fromFrame) {
        try {
          var marker = JSON.parse(window.sessionStorage.getItem(RELOADED_TOAST));
          window.sessionStorage.removeItem(RELOADED_TOAST);
          var age = marker && Date.now() - marker.timestamp;
          if (marker && Number.isFinite(age) && age >= 0 && age <= 30000) daemonReloadToast(ev.version || marker.version);
        } catch (x) {}
      }
      lastBootId = ev.bootId;
    }
    var idChanged = !!(ev.id && mine && ev.id !== mine);
    if (!idChanged && !restarted) return;
    if (!fromFrame && typeof framed !== "undefined" && framed) {
      var parentCoord = null;
      try {
        if (window.parent && window.parent !== window && typeof window.parent.wsShellAssetsSwap === "function") {
          parentCoord = window.parent.wsShellAssetsSwap;
        }
      } catch (x) {}
      if (parentCoord) {
        markAssetsSkewed();
        parentCoord({ id: ev.id, bootId: ev.bootId, version: ev.version, restarted: restarted });
        return;
      }
    }
    markAssetsSkewed();
    var attemptKey = assetsAttemptKey(ev, mine);
    var info = {
      key: attemptKey,
      restarted: restarted || !!(pendingAssetsReload && pendingAssetsReload.restarted),
      version: ev.version || (pendingAssetsReload && pendingAssetsReload.version) || ""
    };
    try { tried = window.sessionStorage.getItem(ASSETS_TRIED); } catch (x) {}
    var dirty = holdsDraft() || shDrafts() || hasRepoSettingsDrafts();
    var loopBlocked = !!(tried && attemptKey && tried === attemptKey);
    if (dirty || loopBlocked) {
      var reloadNow = function () { return manualAssetsReload(info); };
      banner(wsT("js.banner.updated"), { label: wsT("js.web.reload"), run: reloadNow });
      if (restarted) daemonReloadToast(ev.version, reloadNow);
      if (dirty && !loopBlocked) {
        pendingAssetsReload = info;
        watchPendingAssetsReload();
      } else {
        stopPendingAssetsReload();
      }
      return;
    }
    executeAssetsReload(info);
  }
  if (typeof shell !== "undefined" && shell && window) {
    window.wsShellAssetsSwap = function (ev) { handleAssetsSwap(ev, true); };
  }
  if (typeof framed !== "undefined" && framed && window) {
    window.wsMarkAssetsSkewed = markAssetsSkewed;
  }
  var mainStream = null, lastCompanionSignature, mainRetry = null, mainProbe = null, mainEpoch = 0, mainPaused = false;
  var migrationPlaceholder = !!(doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-migration-placeholder"));
  // The rail stream hands migration updates to the TS controller; before its
  // module mounts they queue on window for mount() to drain in order. Rail
  // renders are large: filter them here so a row without migration markup is
  // never parsed by the controller, and rows whose markup disappeared travel
  // as removals so a previous migration snapshot cannot go stale.
  function migrationUpdatePayload(update) {
    if (!update || typeof update !== "object") return null;
    if (update.kind === "full") {
      if (typeof update.html !== "string") return null;
      return { kind: "full", html: update.html.indexOf("data-migration-") >= 0 ? update.html : "" };
    }
    if (update.kind === "rows") {
      var order = Array.isArray(update.order) ? update.order : [];
      var rows = [];
      var list = Array.isArray(update.rows) ? update.rows : [];
      for (var i = 0; i < list.length; i++) {
        var row = list[i];
        if (!row || typeof row.html !== "string") continue;
        if (row.html.indexOf("data-migration-") >= 0) rows.push({ key: row.key, html: row.html });
        else if (typeof row.key === "string" && row.key) rows.push({ key: row.key, html: "" });
      }
      return { kind: "rows", order: order, rows: rows };
    }
    return null;
  }
  function migrationContext() {
    if (migrationPlaceholder) return true;
    var root = doc.documentElement;
    if (root && root.hasAttribute && root.hasAttribute("data-sysopen")) return true;
    return typeof doc.querySelector === "function" && !!doc.querySelector("#migration-state");
  }
  function migrationRailUpdate(update) {
    var payload = migrationUpdatePayload(update);
    if (!payload) return;
    var api = window.WsRailMigrate;
    if (api && typeof api.railUpdate === "function") { api.railUpdate(payload); return; }
    if (!migrationContext()) return;
    var queued = window.__wsMigUpdates;
    if (!Array.isArray(queued)) queued = window.__wsMigUpdates = [];
    queued.push(payload);
    if (queued.length > 16) queued.shift();
  }
  var STREAM_RETRY_BASE_MS = 1000, STREAM_RETRY_FACTOR = 2, STREAM_RETRY_CAP_MS = 30000, STREAM_RETRY_JITTER = 0.25;
  var mainRetryAttempt = 0;
  function streamReconnectDelay(attempt, rand) {
    var n = Math.max(0, Math.floor(attempt || 0));
    var base = Math.min(STREAM_RETRY_CAP_MS, STREAM_RETRY_BASE_MS * Math.pow(STREAM_RETRY_FACTOR, n));
    var r = typeof rand === "function" ? rand() : Math.random();
    if (!(r >= 0 && r <= 1)) r = 0.5;
    return Math.round(base * (1 + (r * 2 - 1) * STREAM_RETRY_JITTER));
  }
  // Cold loads and long disconnects (> 60s, e.g. sleep/wake) silently
  // re-baseline rail attention so stale arrivals never storm; short reconnects
  // (<= 60s, e.g. daemon swap or delta recovery) preserve seen asks so genuine
  // new questions arriving during the blip still flag and flash.
  var RAIL_RECONNECT_GRACE_MS = 60000, railBaselined = false, railDisconnectedAt = null;
  function railNoteDisconnect() {
    if (railBaselined && railDisconnectedAt === null) railDisconnectedAt = Date.now();
  }
  var companionRelay = null, companionStreamReady = !window.WebSocket;
  function companionStream(ready) {
    companionStreamReady = ready;
    if (companionRelay) companionRelay.reconcile(ready);
  }
  function stopMainStream() {
    mainEpoch++;
    if (mainRetry !== null) { clearTimeout(mainRetry); mainRetry = null; }
    if (mainProbe) { mainProbe.abort(); mainProbe = null; }
    if (mainStream) { railNoteDisconnect(); mainStream.close(); mainStream = null; }
  }
  function syncMainStream() {
    // Browser-hidden tabs retain their stream; only cached frames stop it.
    if (shHidden === mainPaused) return;
    mainPaused = shHidden;
    if (mainPaused) { railNoteDisconnect(); boardReturnEnd(); stopMainStream(); connected(false); trackerLost(); }
    else { mainRetryAttempt = 0; boardReturnShown(); connect(); }
  }
  doc.addEventListener("ws-page-visibility", syncMainStream);
  // Local shell bridge heartbeat: opts this local top-level shell tab into the
  // daemon's multi-tab registry over the existing /rail/events WebSocket without
  // opening a second stream. Every frame stays well within wsMaxFrame (1 KiB).
  var daemonBridgeEnabled = !!(shell && root.hasAttribute("data-sysopen"));
  var daemonTabId = "";
  if (daemonBridgeEnabled) {
    daemonTabId = (function () {
      try {
        if (window.crypto && typeof window.crypto.getRandomValues === "function") {
          var b = new Uint8Array(8);
          window.crypto.getRandomValues(b);
          return "tab-" + Array.prototype.map.call(b, function (n) { return (n < 16 ? "0" : "") + n.toString(16); }).join("");
        }
      } catch (_) {}
      return "tab-" + Math.random().toString(36).slice(2, 10) + Date.now().toString(36);
    })();
    window.wsDaemonTabId = daemonTabId;
  }
  var daemonLastFocusedAt = 0;
  function sendDaemonHeartbeat(focusedOverride) {
    if (!daemonBridgeEnabled || !mainStream || typeof mainStream.send !== "function") return;
    var visible = !pageHidden();
    var focused = visible && (typeof focusedOverride === "boolean" ? focusedOverride : (typeof doc.hasFocus === "function" ? !!doc.hasFocus() : true));
    if (focused || (visible && !daemonLastFocusedAt)) daemonLastFocusedAt = Date.now();
    var activeRoute = String(location.pathname || "/").slice(0, 256);
    var activeReplyId = String(rid || "").slice(0, 64);
    var nativeCapture = !!(window.wsDaemonNativeCapture && typeof window.wsDaemonNativeCapture.capture === "function");
    mainStream.send({
      event: "tab-heartbeat",
      tab_id: daemonTabId,
      visible: visible,
      focused: focused,
      last_focused_at: daemonLastFocusedAt,
      active_route: activeRoute,
      active_reply_id: activeReplyId,
      capabilities: { confirm_banner: true, native_capture: nativeCapture }
    });
  }
  if (daemonBridgeEnabled) {
    window.addEventListener("focus", function () { sendDaemonHeartbeat(true); });
    window.addEventListener("blur", function () {
      // Moving focus into a same-origin session iframe blurs window while
      // document.hasFocus() stays true; defer one tick to distinguish real blur.
      setTimeout(function () {
        sendDaemonHeartbeat(typeof doc.hasFocus === "function" ? !!doc.hasFocus() : false);
      }, 0);
    });
    doc.addEventListener("visibilitychange", function () { sendDaemonHeartbeat(); });
    doc.addEventListener("ws-page-visibility", function () { sendDaemonHeartbeat(); });
    doc.addEventListener("ws-shell-route", function () { sendDaemonHeartbeat(); });
    doc.addEventListener("ws-shell-focus", function () { sendDaemonHeartbeat(true); });
    doc.addEventListener("ws-daemon-native-capture-ready", function () { sendDaemonHeartbeat(); });
  }
  function connect(withoutBoard) {
    if (typeof wsBootstrapDisabledHarnessBadges === "function") wsBootstrapDisabledHarnessBadges();
    if (typeof boardJsonStart === "function" && !boardJsonReady) { boardJsonStart().then(function () { connect(withoutBoard); }); return; }
    flushRegionApplies();
    wsApplyDisabledHarnessBadgesInUpdates([{ name: "tree" }, { name: "rail" }]);
    if (!window.WebSocket || shHidden) return;
    if (framed && rid) companionStream(false);
    stopMainStream();
    var epoch = mainEpoch;
    function current() { return epoch === mainEpoch && !shHidden; }
    function retry(fn, delay) {
      if (!current()) return;
      if (delay === 0) mainRetryAttempt = 0;
      if (mainRetry !== null) clearTimeout(mainRetry);
      mainRetry = setTimeout(function () { mainRetry = null; if (current()) fn(); }, delay);
    }
    // held() advertises a hidden update first, otherwise the applied region.
    // Use its immutable canonical input, never the mounted/staged/pinned DOM.
    var boardHeld = hiddenRegions.board || boardLatest;
    var heldHashes = held(withoutBoard || (typeof boardJsonActive !== "undefined" && boardJsonActive)), rowNames = [];
    if (shell || (!framed && mode !== "index")) rowNames.push("rail");
    if (!shell && !worktree && mode !== "index") rowNames.push("tree", "entries", "panels");
    var resume = streamInputReconnect(heldHashes, rowNames);
    // Opt-in structural attribution: no DOM reads, contents or network.
    // The first opening burst ends at the existing resumed acknowledgement.
    var attributeOpening = !!window.wsStreamAttribution, firstWire = true, firstRegions = Object.create(null);
    var advertised = Object.create(null);
    if (attributeOpening) heldHashes.split(",").forEach(function (v) {
      var dot = v.indexOf("."); if (dot > 0) advertised[v.slice(0, dot)] = v.slice(dot + 1);
    });
    if (!withoutBoard && boardHeld) streamInputRecord("board", boardHeld.hash, boardHeld.html, typeof boardHeld.html !== "string");
    var railFirst = true;
    // The shell streams the rail alone; a framed session page streams its
    // session without the rail.
    var path = shell || migrationPlaceholder ? "/rail/events" : mode === "index" || worktree ? "/events" : "/s/" + rid + "/events";
    // A framed migration-state placeholder has no session row yet: it watches
    // the existing rail stream for its status and indexed handoff, never the
    // unknown session's events (no polling, no gone/finding loop).
    var streamQuery = migrationPlaceholder
      ? "?railrows=1&rowdelta=2&frame=1"
      : "?h=" + encodeURIComponent(heldHashes) + (framed && mode !== "index" ? "&frame=1" : "") + (!shell && mode !== "index" ? "&topics=1&itemstates=1" : "") + (shell || (!framed && mode !== "index") ? "&railrows=1" : "") + (!shell && !worktree && mode !== "index" ? "&treerows=1&entryrows=1&panelrows=1" : "") + (typeof boardJsonQuery === "function" ? boardJsonQuery(withoutBoard) : "") + "&rowdelta=2" + (resume.length ? "&rowresume=" + resume.join(",") : "") + (daemonBridgeEnabled ? "&bridge=1&tab_id=" + encodeURIComponent(daemonTabId) : "");
    var st = openStream(path + streamQuery, {
      message: function (m, raw) {
        if (!attributeOpening || !current() || typeof WsJank === "undefined" || !WsJank) return;
        var ev = m.data || {}, name = m.event === "region" ? ev.name :
          /^(tree|entry|panel|rail)-rows$/.test(m.event) ? ({ "entry-rows": "entries", "panel-rows": "panels" }[m.event] || m.event.split("-")[0]) :
          /^board-/.test(m.event) ? "board" : "";
        if (firstWire || (name && !firstRegions[name]) || m.event === "resumed") {
          var bytes = typeof TextEncoder === "function" ? new TextEncoder().encode(raw).length : raw.length;
          WsJank.crumb("stream", { op: firstWire ? "opening-first-wire" : "opening-region", event: m.event,
            region: name, bytes: bytes, reason: /^board-json-/.test(m.event) ? "board-json" : name ? (advertised[name] === ev.hash ? "held-hash-match" : "held-hash-mismatch") : "control",
            site: name && resume.indexOf(name) >= 0 ? "rowresume" : "no-rowresume",
            count: Array.isArray(ev.rows) ? ev.rows.length : 0 });
          if (name) firstRegions[name] = true;
        }
        firstWire = false;
        if (m.event === "resumed") {
          (ev.regions || []).forEach(function (regionName) {
            WsJank.crumb("stream", { op: "opening-resumed", region: regionName, event: "resumed", bytes: 0, reason: "held-hash-match", site: "rowresume" });
          });
          attributeOpening = false;
        }
      },
      open: function () {
        connected(true);
        routerStack?.reconnect?.();
        if (daemonBridgeEnabled) {
          sendDaemonHeartbeat();
          if (typeof refreshDaemonGrants === "function") refreshDaemonGrants();
        }
      },
      // Reopen with the hashes held now, so a reconnect sends only what
      // changed since.
      drop: function () {
        if (typeof boardMotionReset === "function") boardMotionReset();
        railNoteDisconnect();
        if (framed && rid) companionStream(false);
        if (daemonBridgeEnabled && typeof clearDaemonConfirm === "function") clearDaemonConfirm();
        if (daemonBridgeEnabled && typeof clearDaemonGrants === "function") clearDaemonGrants();
        // A dropped stream hides the guide stop chip until the next push.
        if (daemonBridgeEnabled) doc.dispatchEvent(new CustomEvent("ws-daemon-guide-monitor", { detail: { active: false, monitors: [] } }));
        connected(false);
        trackerLost();
        if (current()) {
          var delay = streamReconnectDelay(mainRetryAttempt);
          mainRetryAttempt++;
          retry(connect, delay);
        }
      },
      events: { assets: onAssets, "openai-consent": onOpenAIConsent, "account-changed": onAccountChanged, "ephemeral-calls": onEphemeralCalls, locks: onLocks, "user-alert": onUserAlertEvent, "user-alert-dismiss": onUserAlertDismissEvent, "user-alert-update": onUserAlertCommandUpdate, "user-alarms": onUserAlarms, "alert-history": onAlertHistory, "daemon-confirm-request": onDaemonConfirmRequest, "daemon-confirm-clear": onDaemonConfirmClear, "daemon-grant-state": onDaemonGrantState, "daemon-bridge-request": onDaemonBridgeRequest, "daemon-guide-monitor": onDaemonGuideMonitor, companion: onCompanion, "companion-focus": onCompanionFocus, "companion-command": onCompanionCommand, "companion-phone": onCompanionPhone, "companion-brain-state": onCompanionBrainState, "companion-brain-unread": onCompanionBrainUnread, memos: onMemos, "global-panels": onGlobalPanels, "conv-reveal": onConvReveal, "wb-items": onWbItems, "board-audit": onBoardAudit, region: onRegion, resumed: onResumed, "board-topics": onBoardTopics, "board-json-snapshot": function (ev) { onBoardJSON(ev, true); }, "board-json-delta": function (ev) { onBoardJSON(ev, false); }, "rail-rows": onRailRows, "tree-rows": onTreeRows, "entry-rows": onEntryRows, "panel-rows": onPanelRows, tracker: onTracker, usercmd: onUsercmd, execjobs: onExecJobs, cron: onCron, router: onRouter, gone: onGone }
    });
    mainStream = st;
    function onOpenAIConsent(event) {
      if (!framed && current()) showOpenAIConsent(event);
    }
    function onDaemonConfirmRequest(event) {
      if (!daemonBridgeEnabled || !current() || !event) return;
      if (typeof showDaemonConfirm === "function") showDaemonConfirm(event);
      doc.dispatchEvent(new CustomEvent("ws-daemon-confirm-request", { detail: event }));
    }
    function onDaemonConfirmClear(event) {
      if (!daemonBridgeEnabled || !current()) return;
      if (typeof clearDaemonConfirm === "function") clearDaemonConfirm(event && event.request_id);
      doc.dispatchEvent(new CustomEvent("ws-daemon-confirm-clear", { detail: event || {} }));
    }
    function onDaemonGrantState(event) {
      if (!daemonBridgeEnabled || !current() || !event) return;
      if (typeof setDaemonGrants === "function") setDaemonGrants(event.grants);
      doc.dispatchEvent(new CustomEvent("ws-daemon-grant-state", { detail: event }));
    }
    function onDaemonBridgeRequest(event) {
      if (!daemonBridgeEnabled || !current() || !event) return;
      doc.dispatchEvent(new CustomEvent("ws-daemon-bridge-request", { detail: event }));
    }
    function onDaemonGuideMonitor(event) {
      if (!daemonBridgeEnabled || !current() || !event) return;
      doc.dispatchEvent(new CustomEvent("ws-daemon-guide-monitor", { detail: event }));
    }
    function onAccountChanged(event) {
      if (!framed && current()) doc.dispatchEvent(new CustomEvent("ws-account-changed", { detail: event }));
    }
    function onBoardAudit(event) {
      if (!current() || !event || event.rid !== rid) return;
      doc.dispatchEvent(new CustomEvent("ws-board-audit", { detail: event }));
    }
    function onEphemeralCalls(event) {
      if (!shell || !current() || !event) return;
      if (typeof epOnRailEvent === "function") epOnRailEvent(event);
      doc.dispatchEvent(new CustomEvent("ws-ephemeral-calls", { detail: event }));
    }
    function onLocks(event) {
      if (!shell || !current() || !event) return;
      if (typeof lkOnRailEvent === "function") lkOnRailEvent(event);
    }
    function onUserAlertEvent(event) {
      if (framed || window.werkschaftSecondary === true || !current() || !event) return;
      if (typeof userAlertReceive === "function") userAlertReceive(event);
    }
    function onUserAlertCommandUpdate(event) {
      if (framed || window.werkschaftSecondary === true || !current() || !event) return;
      if (typeof userAlertCommandUpdate === "function") userAlertCommandUpdate(event);
    }
    function onUserAlertDismissEvent(event) {
      if (framed || window.werkschaftSecondary === true || !current() || !event || typeof event.alert_id !== "string") return;
      if (typeof userAlertRemoteDismiss === "function") userAlertRemoteDismiss(event.alert_id);
    }
    function onUserAlarms(event) {
      if (!current() || !event || typeof event.rev !== "number" || !rid) return;
      if (typeof userAlarmsWake === "function") userAlarmsWake(event.rev);
    }
    function onAlertHistory(event) {
      if (!shell || !current() || !event || typeof event.rev !== "number") return;
      if (typeof alertHistoryWake === "function") alertHistoryWake(event.rev);
    }
    function companionSignature(value) {
      if (Array.isArray(value)) return "[" + value.map(companionSignature).join(",") + "]";
      if (value && typeof value === "object") return "{" + Object.keys(value).sort().map(function (key) { return JSON.stringify(key) + ":" + companionSignature(value[key]); }).join(",") + "}";
      return JSON.stringify(value);
    }
    function onCompanion(config) {
      if (!shell || !current() || !config) return;
      var signature = companionSignature(config);
      if (signature === lastCompanionSignature) return;
      lastCompanionSignature = signature;
      window.wsCompanionConfig = config;
      doc.dispatchEvent(new CustomEvent("ws-companion-config", { detail: config }));
    }
    // The daemon hands each shell stream a token its focus report echoes; a
    // reconnect gets a new one.
    function onCompanionFocus(focus) {
      if (!shell || !current() || !focus || typeof focus.token !== "string") return;
      window.wsCompanionFocusToken = focus.token;
      doc.dispatchEvent(new CustomEvent("ws-companion-focus", { detail: focus.token }));
    }
    // An agent-director command is broadcast to every shell; the companion
    // keeps only those for the session it shows.
    function onCompanionCommand(command) {
      if (!shell || !current() || !command) return;
      doc.dispatchEvent(new CustomEvent("ws-companion-command", { detail: command }));
    }
    function onCompanionPhone(snapshot) {
      if (!shell || !current() || !snapshot) return;
      window.wsCompanionPhoneState = snapshot;
      doc.dispatchEvent(new CustomEvent("ws-companion-phone", { detail: snapshot }));
    }
    function onCompanionBrainState(state) {
      if (!shell || !current() || !state) return;
      doc.dispatchEvent(new CustomEvent("ws-companion-brain-state", { detail: state }));
    }
    function onCompanionBrainUnread(state) {
      if (!shell || !current() || !state) return;
      // Kept for a stage that mounts after the rail stream's opening event.
      window.wsCompanionBrainUnread = state;
      doc.dispatchEvent(new CustomEvent("ws-companion-brain-unread", { detail: state }));
    }
    function onMemos(ev) {
      if (!current() || !ev) return;
      doc.dispatchEvent(new CustomEvent("ws-memos", { detail: ev }));
    }
    function onGlobalPanels(ev) {
      if (!current() || !ev) return;
      window.dispatchEvent(new CustomEvent("ws-global-panels", { detail: ev }));
    }
    function onConvReveal(ev) {
      if (!current() || !ev || typeof ev.replyId !== "string" || !ev.replyId) return;
      if (typeof railReveal === "function") railReveal(ev);
    }
    function onWbItems(ev) {
      if (current() && ev && typeof wbUpdateApplyItemStates === "function") wbUpdateApplyItemStates(ev);
    }
    function onRegion(ev) {
      if (!current() || !ev || assetsSkewed) return;
      if (migrationPlaceholder) {
        if (ev.name === "rail") migrationRailUpdate({ kind: "full", html: ev.html });
        return;
      }
      if (worktree && ev.name !== "rail") return;
      if (ev.name === "mode") {
        flushRegionApplies();
        if (ev.html !== mode) modeChanged(ev.html);
        modeHash = ev.hash;
        liveMode = ev.html === "live";
        if (!liveMode && window.WsRouterStack) routerStack?.reset();
        syncBadge();
        mainRetryAttempt = 0;
        return;
      }
      if (ev.name === "board") {
        if (typeof boardMotionReset === "function") boardMotionReset();
        if (typeof boardJsonDowngrade === "function") boardJsonDowngrade();
      }
      if (/^(board|tree|entries|panels)$/.test(ev.name)) streamInputRecord(ev.name, ev.hash, ev.html, false);
      if (ev.name === "rail") migrationRailUpdate({ kind: "full", html: ev.html });
      if (ev.name === "rail" && WsRail) {
        var railInput = WsRail.rowInputFull(ev.html, doc);
        streamInputRecord("rail", ev.hash, railInput, true);
        if (railInput) ev = { name: "rail", hash: ev.hash, html: railInput };
      }
      receiveRegion(ev);
    }
    function onResumed(ev) {
      if (!current() || assetsSkewed || !ev || !Array.isArray(ev.regions)) return;
      mainRetryAttempt = 0;
      ev.regions.forEach(function (name) {
        if (resume.indexOf(name) >= 0 && streamBaselines[name]) companionSettled({ name: name });
      });
    }
    function onPanelRows(ev) {
      if (!current() || assetsSkewed) return;
      var next = panelInputPatch(streamInputGet("panels"), ev);
      if (!next) {
        delete streamBaselines["panels"];
        railNoteDisconnect();
        st.close(); connected(false);
        retry(connect, 0);
        return;
      }
      streamInputRecord("panels", ev.hash, next, true);
      receiveRegion({ name: "panels", hash: ev.hash, html: next });
    }
    function onEntryRows(ev) {
      if (!current() || assetsSkewed) return;
      var next = entryInputPatch(streamInputGet("entries"), ev);
      if (!next) {
        delete streamBaselines["entries"];
        railNoteDisconnect();
        st.close(); connected(false);
        retry(connect, 0);
        return;
      }
      streamInputRecord("entries", ev.hash, next, true);
      receiveRegion({ name: "entries", hash: ev.hash, html: next });
    }
    function onTreeRows(ev) {
      if (!current() || assetsSkewed) return;
      var next = treeInputPatch(streamInputGet("tree"), ev);
      if (!next) {
        delete streamBaselines["tree"];
        railNoteDisconnect();
        st.close(); connected(false);
        retry(connect, 0);
        return;
      }
      streamInputRecord("tree", ev.hash, next, true);
      receiveRegion({ name: "tree", hash: ev.hash, html: next });
    }
    function onRailRows(ev) {
      if (!current() || assetsSkewed) return;
      if (migrationPlaceholder) {
        migrationRailUpdate({ kind: "rows", order: ev && ev.order, rows: ev && ev.rows });
        return;
      }
      var next = WsRail && WsRail.rowInputPatch(streamInputGet("rail"), ev, doc);
      if (!next) {
        delete streamBaselines["rail"];
        // Close before reopening without the failed rail baseline.
        railNoteDisconnect();
        st.close(); connected(false);
        retry(connect, 0);
        return;
      }
      streamInputRecord("rail", ev.hash, next, true);
      migrationRailUpdate({ kind: "rows", order: ev.order, rows: ev.rows });
      receiveRegion({ name: "rail", hash: ev.hash, html: next });
    }
    function onBoardJSON(ev, snapshot) {
      if (!current() || assetsSkewed) return;
      var input = boardJsonReceive(ev, snapshot);
      if (!input) {
        boardJsonReject(); railNoteDisconnect(); st.close(); connected(false);
        retry(function () { connect(true); }, 0);
        return;
      }
      streamInputRecord("board", input.rev, input, true);
      receiveRegion({ name: "board", hash: input.rev, html: input });
    }
    function onBoardTopics(ev) {
      if (!current() || assetsSkewed) return;
      if (typeof boardJsonDowngrade === "function") boardJsonDowngrade();
      var previous = streamInputGet("board");
      var next = boardInputPatch(previous, ev);
      if (!next) {
        // This connection's baseline cannot be trusted. Close it before
        // reopening without the board hash; other regions keep their hashes.
        railNoteDisconnect();
        st.close();
        connected(false);
        retry(function () { connect(true); }, 0);
        return;
      }
      // Only live topic deltas can carry motion. Full regions are also
      // used to seed a new connection or to recover a missing baseline.
      if (typeof boardMotionDelta === "function") boardMotionDelta(previous, next);
      streamInputRecord("board", ev.hash, next, true);
      receiveRegion({ name: "board", hash: ev.hash, html: next });
    }
    function receiveRegion(ev, railFlushed) {
      if (ev.name === "rail" && !railFlushed && typeof shRailDefer === "function" && shRailDefer(ev, receiveRegion)) return;
      if (railFlushed && !current()) return;
      if (assetsSkewed) return;
      mainRetryAttempt = 0;
      var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("stream", "receiveRegion") : null;
      try {
      if (ev.name === "board" && companionRelay) {
        var relayBaseline = streamBaselines.board;
        companionRelay.board(ev.html, function () { return streamInputGet("board", relayBaseline) || ev.html; });
      }
      // Observe even held updates: an ask may open and close while hidden
      // or during a drag. Cold loads and long disconnects (> 60s) baseline
      // silently; short reconnects compare against pre-disconnect seen asks.
      var railBaseline = ev.name === "rail" && railFirst && (!railBaselined || (railDisconnectedAt !== null && Date.now() - railDisconnectedAt > RAIL_RECONNECT_GRACE_MS));
      var fastRailRows = ev.name === "rail" && WsRail && WsRail.rowInputAttentionRows
        ? WsRail.rowInputAttentionRows(ev.html)
        : null;
      // Only notification scans need the full DOM. Reuse the full region's
      // parse; a resumed delta baseline or hidden delta needs at most one.
      var railFrag = ev.name === "rail" && (!fastRailRows || railBaseline || pageHidden()) ? (ev.html.parsed || frag(WsRail.rowInputHTML(ev.html))) : null;
      if (railAttention && fastRailRows) railAttention.observe(fastRailRows, rid, railBaseline);
      else if (railAttention && railFrag) railAttention.observe(q(".rs", railFrag), rid, railBaseline);
      if (ev.name === "rail" && shell) window.WsCompanion?.observeRail?.(fastRailRows ? WsRail.rowInputSignals(ev.html) : railFrag, rid, railBaseline);
      if (railFrag && railBaseline) apScan(railFrag, "rail", true);
      if (ev.name === "rail") { railFirst = false; railBaselined = true; railDisconnectedAt = null; }
      // A hidden tab keeps only each region's newest update and applies none;
      // showing the tab applies them (showRegions). The stream stays open, so
      // the light events (tracker) still arrive and act.
      if (pageHidden()) {
        delete hiddenRegions[ev.name];
        hiddenRegions[ev.name] = { hash: ev.hash, html: ev.html };
        tlHold(ev.name, ev.hash, ev.html);
        if (ev.name === "rail" || ev.name === "sessions") apScan(railFrag || frag(ev.html), ev.name);
        companionSettled(ev);
        return;
      }
      if (ev.name === "board" && boardReturnTimer) boardReturnFresh = true;
      queueRegionApply(ev);
      companionSettled(ev);
      } finally {
        if (jTok) WsJank.end(jTok, { region: ev && typeof ev.name === "string" ? ev.name : "", bytes: ev && typeof ev.html === "string" ? ev.html.length : 0 });
      }
    }
    function companionSettled(ev) {
      // Keyed panels arrive even at an unchanged hash and follow board,
      // tree and entries in the stream's initial region order.
      if (framed && rid && !companionStreamReady && ev.name === "panels") companionStream(true);
    }
    // The lead's user commands changed (an opaque revision): the composer's
    // command strip refetches its list when the revision is not the one it holds.
    function onUsercmd(ev) {
      if (!ev || typeof ev.rev !== "string" || !rid) return;
      if (typeof ucmdWake === "function") ucmdWake(ev.rev);
    }
    // The exec job HUD's opaque revision: the job set changed (or the stream
    // just connected), so the page reads its own job list. No content rides it.
    function onExecJobs(ev) {
      if (!ev || typeof ev.rev !== "number" || !rid) return;
      if (typeof execWake === "function") execWake(ev.rev);
      if (typeof bgExecWake === "function") bgExecWake(ev.rev);
    }
    // The scheduled-job list changed: the cron capsule re-reads its jobs
    // (dashboard-cron.js). Only an opaque revision rides it.
    function onCron(ev) {
      if (!rid) return;
      if (typeof cronWake === "function") cronWake(ev && typeof ev.rev === "string" ? ev.rev : "");
    }
    function onRouter(ev) {
      if (current() && !assetsSkewed && liveMode) routerStack?.wake(ev && ev.rev);
    }
    // A frame the shell hides reads the tracker once it shows (shShown).
    function onTracker(ev) {
      if (!ev || typeof ev.rev !== "number") return;
      if (shHidden) shTrackerRev = ev.rev;
      else trackerNudge(ev.rev);
    }
    // Every (re)connect first names the page assets and daemon bootId:
    // either an asset mismatch or a fresh daemon bootId reloads the page, or
    // freezes skewed DOM updates, shows the reload banner, and auto-reloads
    // once held drafts clear. A reload already tried for the same (id, bootId)
    // banners instead, preventing infinite reload loops.
    function onAssets(ev) {
      handleAssetsSwap(ev, false);
    }
    // A WebSocket handshake hides HTTP status. Recheck the stream once after
    // the usual retry delay before calling the session gone; never replace
    // the held DOM (or its drafts) with the probe's response. Transient probe
    // failures keep retrying at that cadence until absence is confirmed or
    // the stream can reopen with the hashes held then.
    function onGone() {
      if (current()) routerStack?.reset();
      railNoteDisconnect();
      st.close();
      if (framed && rid) companionStream(false);
      connected(false);
      trackerLost();
      retry(recheckGone, 3000);
    }
    function recheckGone() {
      if (!current()) return;
      var ctl = typeof AbortController === "function" ? new AbortController() : null;
      mainProbe = ctl;
      var options = { cache: "no-store" };
      if (ctl) options.signal = ctl.signal;
      fetch(path + (framed && mode !== "index" ? "?frame=1" : ""), options).then(function (res) {
        // Cancel the response even if it arrived after the frame was hidden.
        if (res.body) res.body.cancel().catch(function () {});
        if (!current()) return;
        mainProbe = null;
        if (res.status === 404) { probeMigrationGone(); return; }
        if (res.ok) { mainRetryAttempt = 0; connect(); return; }
        retry(recheckGone, 3000);
      }).catch(function () { if (current()) { mainProbe = null; retry(recheckGone, 3000); } });
    }
    // A viewed Move source disappears when it retires; the same URL then
    // serves the in-place completion page with a destination link. Probe the
    // page once (not polling) and reload it in place, else show the gone banner.
    function probeMigrationGone() {
      if (!current()) return;
      var ctl = typeof AbortController === "function" ? new AbortController() : null;
      mainProbe = ctl;
      var options = { cache: "no-store" };
      if (ctl) options.signal = ctl.signal;
      var pagePath = framed && rid ? location.pathname + location.search : path.replace(/\/events$/, "");
      fetch(pagePath, options).then(function (res) {
        if (!current()) return;
        mainProbe = null;
        if (!res.ok || typeof res.text !== "function") { banner(wsT("js.banner.gone")); return; }
        return res.text().then(function (text) {
          if (!current()) return;
          if (text.indexOf("data-migration-placeholder") >= 0 && text.indexOf("data-migration-for-source=\"1\"") >= 0) { location.reload(); return; }
          banner(wsT("js.banner.gone"));
        });
      }).catch(function () { if (current()) { mainProbe = null; banner(wsT("js.banner.gone")); } });
    }
  }

