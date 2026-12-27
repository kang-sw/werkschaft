  // REVIVE_MOVES are the ways an ended row brings its session back (its
  // revive entry's data-revive); each is the session's route of that name.
  var REVIVE_MOVES = { takeover: true, reopen: true };
  // reviveRoute is the route the revive entry for move posts to for the
  // session rid; empty for a move the rail does not know or no session.
  function reviveRoute(move, rid) {
    if (!REVIVE_MOVES.hasOwnProperty(move) || !rid) return "";
    return "/agents/" + encodeURIComponent(rid) + "/" + move;
  }
  // markRevive marks the revive entry of the row of session rid among rows
  // as posting (the .busy class and aria-busy); every other entry loses
  // both. An empty rid marks none.
  function markRevive(rows, rid) {
    rows.forEach(function (r) {
      var b = r.querySelector(".rrev");
      if (!b) return;
      var on = !!rid && r.getAttribute("data-rid") === rid;
      if (on) { b.classList.add("busy"); b.setAttribute("aria-busy", "true"); }
      else { b.classList.remove("busy"); b.removeAttribute("aria-busy"); }
    });
  }
  // handedNotice is the hand-off notice a session state st calls for: null
  // unless the session was handed to a terminal, else { command }, the shell
  // command that resumes it there (empty when the state carries none, as
  // for a viewer who does not hold the controls).
  function handedNotice(st) {
    if (!st || typeof st !== "object" || st.status !== "handed_off") return null;
    return { command: typeof st.resume_command === "string" ? st.resume_command.trim() : "" };
  }

  // leaveGuard is a beforeunload listener that asks the browser to confirm
  // leaving while holds() reports input the draft store cannot keep (pasted
  // images or a failed draft write), and does nothing otherwise.
  function leaveGuard(holds) {
    return function (e) {
      if (!holds()) return undefined;
      e.preventDefault();
      e.returnValue = "";
      return "";
    };
  }

  // popPlace is where a rail popover of size w x h goes in a viewport of vw x
  // vh, against the anchor rect a ({top, bottom, left, right}, viewport
  // coordinates): below the anchor, its right edge on the anchor's, else
  // above it when only that fits, kept 8px inside the viewport.
  function popPlace(a, w, h, vw, vh) {
    var m = 8, gap = 4;
    var left = Math.max(m, Math.min(a.right - w, vw - w - m));
    var top = a.bottom + gap;
    if (top + h > vh - m) top = a.top - gap - h >= m ? a.top - gap - h : Math.max(m, vh - h - m);
    return { top: Math.round(top), left: Math.round(left) };
  }

  // matchBranches is the branches of list whose name holds query, ignoring
  // case and surrounding space; an empty query matches every branch.
  function matchBranches(list, query) {
    var qv = String(query || "").trim().toLowerCase();
    return strings(list).filter(function (b) { return !qv || b.toLowerCase().indexOf(qv) >= 0; });
  }

  // worktreeBody is the add-worktree request for the repository workspace
  // ws from the form f: mode "new" (name, from base; an empty base is the
  // root's current HEAD), "old" (pick, an existing branch), or "detached"
  // (from base without a branch), and the folder:
  // the custom one when custom is set, else the default the form shows
  // (shown). The default names the current minute, so the daemon's own
  // default at add time can differ from the one the form showed.
  function worktreeBody(ws, f) {
    var isNew = f.mode === "new", detached = f.mode === "detached";
    var body = {
      workspace: ws,
      branch: detached ? "" : isNew ? String(f.name || "").trim() : String(f.pick || ""),
      "new": isNew,
      base: isNew || detached ? String(f.base || "") : "",
      folder: String((f.custom ? f.folder : f.shown) || "").trim()
    };
    if (detached) body.detached = true;
    return body;
  }

  // leadBody is the spawn request for a hosted lead session in root from
  // the form f: the harness, the plugin isolation (always sent), and a model, effort, and permission mode only
  // when one was picked (none leaves the harness's own). The form supplies
  // admitted permission choices.
  // A common permission level (f.level, for POST /agents/leads/permission)
  // replaces the native mode, never joins it, and carries
  // permission_full_ack only for "full" with the warning's grant (f.ack).
  function leadBody(root, f) {
    var body = { root: root, harness: String(f.harness || ""), plugin_isolation: f.isolation === "isolated" ? "isolated" : "default" };
    if (f.provider) body.provider = String(f.provider);
    if (f.model) body.model = String(f.model);
    if (f.effort) body.effort = String(f.effort);
    if (f.level) {
      body.permission_level = String(f.level);
      if (body.permission_level === "full" && f.ack === true) body.permission_full_ack = true;
    } else if (f.mode) body.permission_mode = String(f.mode);
    if (f.dashboardControl === true) body.dashboard_control_access = true;
    if (f.computerUseAccess === true) body.computer_use_access = true;
    // The remote grant is all-or-nothing: the bit travels only with its SSH
    // profile, and neither key is sent otherwise (older daemons reject them).
    if (f.computerUseRemoteAccess === true && typeof f.computerUseRemoteProfile === "string" && f.computerUseRemoteProfile) {
      body.computer_use_remote_access = true;
      body.computer_use_remote_profile = f.computerUseRemoteProfile;
    }
    if (f.curlAccess === true) body.curl_access = true;
    // Explicit HTTP auth slot grants only ride along with curl access.
    if (f.curlAccess === true && Array.isArray(f.curlSlotGrants) && f.curlSlotGrants.length) {
      body.curl_slot_grants = f.curlSlotGrants.map(String);
    }
    if (f.whiteboardSidecar === true && f.whiteboardFirst === true) body.whiteboard_sidecar = true;
    if (typeof f.userMessagePreRouter === "boolean") body.user_message_pre_router = f.userMessagePreRouter;
    if (f && typeof f.workflowMode === "string" && f.workflowMode) body.workflow_mode = f.workflowMode;
    // An explicit delegation posture becomes the session override; absent
    // means the session inherits the workspace cascade.
    if (f.workflowPreferSubagent === "on" || f.workflowPreferSubagent === "off") body.workflow_prefer_subagent = f.workflowPreferSubagent;
    if (Array.isArray(f.extChatAccess) && f.extChatAccess.length) body.ext_chat_access = f.extChatAccess.slice();
    if (typeof f.convHistoryAccess === "boolean") body.conv_history_access = f.convHistoryAccess;
    if (typeof f.whiteboardFirst === "boolean") body.whiteboard_first = f.whiteboardFirst;
    return body;
  }

  // deleteReady reports whether the worktree delete modal's Delete is on:
  // shown is the check the modal displays ({key, check}: key the request it
  // answered), key the modal's current request, typed its input. Only the
  // current request's check counts (an answer to an earlier open is stale),
  // the typed text must be the check's folder name exactly, and the check
  // must hold no refusal, except the submit's own two (force: the delete
  // needs force the submit did not carry; changed: what force covers moved
  // since the check): their check is fresh, with a fresh token, and asks
  // only for the name to be typed again. A forced delete needs the token.
  function deleteReady(shown, typed, key) {
    var c = shown && shown.check;
    if (!c || typeof c !== "object" || shown.key !== key) return false;
    var r = c.refusal ? String(c.refusal) : "";
    if (r && r !== "force" && r !== "changed") return false;
    var folder = typeof c.folder === "string" ? c.folder : "";
    if (!folder || typed !== folder) return false;
    return !c.force || !!c.token;
  }
  // deleteBody is the delete submit for the worktree at path of the
  // repository workspace ws, confirmed against check: force and the check's
  // token only when the check needs force.
  function deleteBody(ws, path, check) {
    var force = !!(check && check.force);
    return { workspace: ws, path: path, force: force, token: force ? String(check.token || "") : "" };
  }

  // APPROVAL_CAP bounds an approval card's input preview.
  var APPROVAL_CAP = 4000;
  // approvalText is a tool call's input as an approval card shows it: a
  // shell call's command; a file call's path, then what it writes (an
  // edit's old lines under "-" and new ones under "+", a write's content);
  // a fetch's address; any other input as indented JSON. Capped at
  // APPROVAL_CAP characters.
  function approvalText(input) {
    var text = "";
    function lines(mark, s) { return String(s).split("\n").map(function (l) { return mark + l; }).join("\n"); }
    if (input === null || input === undefined) text = "";
    else if (typeof input !== "object" || Array.isArray(input)) text = typeof input === "string" ? input : JSON.stringify(input, null, 2);
    else if (typeof input.command === "string") text = input.command;
    else if (typeof input.file_path === "string") {
      text = input.file_path;
      if (typeof input.new_string === "string") text += "\n" + (input.old_string ? lines("- ", input.old_string) + "\n" : "") + lines("+ ", input.new_string);
      else if (typeof input.content === "string") text += "\n" + input.content;
    } else if (typeof input.url === "string") text = input.url;
    else if (Object.keys(input).length) text = JSON.stringify(input, null, 2);
    return text.length > APPROVAL_CAP ? text.slice(0, APPROVAL_CAP) + "\u2026" : text;
  }

  // Keep a read-only hover outside replaced rail/tree regions. The source
  // belongs directly to its row/agent: a parent's model is never a fallback.
  function hoverPlace(anchor, edge, width, height, viewport) {
    var left = edge + 8;
    if (left + width > viewport.width - 8) left = anchor.left - width - 8;
    return { left: Math.max(8, Math.min(left, viewport.width - width - 8)),
      top: Math.max(8, Math.min(anchor.top, viewport.height - height - 8)) };
  }
  function hover(doc, win) {
    var pop = null, active = null, x = 0, y = 0, keyboard = false, html = null, popCls = "", popW = 0, popH = 0;
    var lastInputWasKeyboard = false, suppressFocusUntilInput = false;
    var NAV_KEYS = { Tab: 1, ArrowUp: 1, ArrowDown: 1, ArrowLeft: 1, ArrowRight: 1, Home: 1, End: 1 };
    function hasFocus() {
      return typeof doc.hasFocus !== "function" || doc.hasFocus();
    }
    function matchesSel(el, sel) {
      if (!el || typeof el.matches !== "function") return null;
      try { return el.matches(sel); } catch (_) { return null; }
    }
    function canFocusShow(el) {
      if (doc.hidden || suppressFocusUntilInput || !lastInputWasKeyboard || !hasFocus()) return false;
      return matchesSel(el, ":focus-visible") !== false;
    }
    function canHoverShow(n) {
      if (doc.hidden || !hasFocus()) return false;
      return matchesSel(n, ":hover") !== false;
    }
    function target(n) {
      return n && n.closest ? n.closest(".rs, .amodel, .agent .aname") : null;
    }
    function source(n) {
      var owner = hasClass(n, "rs") ? n : n.closest(".agent");
      if (!owner) return null;
      window.WsRail.restoreSources(owner, "shp-source");
      for (var i = 0; i < owner.children.length; i++) {
        var c = owner.children[i];
        if (c.tagName === "TEMPLATE" && hasClass(c, "shp-source")) return c;
      }
      return null;
    }
    function hide() {
      active = null; html = null; popCls = ""; popW = 0; popH = 0;
      if (pop) pop.hidden = true;
    }
    function show(n) {
      var src = n && source(n);
      // A rail drag (rdragging) shows no hover: the rows it passes are targets.
      if (doc.hidden || !hasFocus() || !src || !n.isConnected || hasClass(doc.documentElement, "rdragging")) { hide(); return; }
      if (!n.getClientRects().length) { hide(); return; }
      // Read anchor and rail geometry before mutating pop so DOM writes do not force a second layout.
      var a = n.getBoundingClientRect(), rail = hasClass(n, "rs") && n.closest(".rail");
      var edge = rail ? rail.getBoundingClientRect().right : a.right;
      var vw = win.innerWidth, vh = win.innerHeight;
      // data-rhc marks the session hover card (rhc-*); agent hovers keep shp.
      var nextCls = "rpop shp" + (src.getAttribute("data-rhc") ? " rhc" : "") + (src.getAttribute("data-stale") ? " stale" : "");
      var nextHtml = src.innerHTML;
      var created = false;
      if (!pop) {
        pop = doc.createElement("div"); pop.className = nextCls;
        pop.setAttribute("role", "tooltip");
        doc.body.appendChild(pop);
        created = true;
      }
      active = n;
      var wasHidden = created || pop.hidden;
      var contentChanged = wasHidden || popCls !== nextCls || html !== nextHtml;
      if (popCls !== nextCls) { popCls = nextCls; pop.className = nextCls; }
      if (html !== nextHtml) { html = nextHtml; pop.innerHTML = html; }
      if (contentChanged && typeof win.wsFmtTimes === "function") win.wsFmtTimes(pop);
      if (pop.hidden) pop.hidden = false;
      if (contentChanged || !popW || !popH) {
        popW = pop.offsetWidth;
        popH = pop.offsetHeight;
      }
      var p = hoverPlace(a, edge, popW, popH, { width: vw, height: vh });
      var leftPx = p.left + "px", topPx = p.top + "px";
      if (pop.style.left !== leftPx) pop.style.left = leftPx;
      if (pop.style.top !== topPx) pop.style.top = topPx;
    }
    function recheck() {
      if (!active) return;
      if (keyboard) {
        var el = doc.activeElement, n = target(el);
        if (!n || !canFocusShow(el)) { hide(); return; }
        show(n);
        return;
      }
      var n = target(doc.elementFromPoint(x, y));
      if (!n || !canHoverShow(n)) { hide(); return; }
      show(n);
    }
    function clearPointerIntent() {
      lastInputWasKeyboard = false;
      suppressFocusUntilInput = false;
      keyboard = false;
      hide();
    }
    function clearWindowFocus() {
      lastInputWasKeyboard = false;
      suppressFocusUntilInput = true;
      keyboard = false;
      hide();
    }
    doc.addEventListener("mouseover", function (e) {
      if (doc.hidden || !hasFocus()) { if (active) hide(); return; }
      keyboard = false; lastInputWasKeyboard = false; suppressFocusUntilInput = false;
      x = e.clientX; y = e.clientY;
      var n = target(e.target);
      if (n && canHoverShow(n)) show(n); else hide();
    });
    doc.addEventListener("mousemove", function (e) { x = e.clientX; y = e.clientY; });
    doc.addEventListener("mouseout", function (e) {
      if (active && target(e.relatedTarget) !== active) hide();
    });
    doc.addEventListener("focusin", function (e) {
      var n = target(e.target);
      if (!n || !canFocusShow(e.target)) {
        keyboard = false;
        lastInputWasKeyboard = false;
        hide();
        return;
      }
      keyboard = true;
      show(n);
    });
    doc.addEventListener("focusout", hide);
    doc.addEventListener("pointerdown", clearPointerIntent);
    doc.addEventListener("mousedown", clearPointerIntent);
    doc.addEventListener("keydown", function (e) {
      if (e.key === "Escape") {
        lastInputWasKeyboard = false;
        keyboard = false;
        hide();
        return;
      }
      if (NAV_KEYS[e.key] && !e.isComposing && !e.ctrlKey && !e.metaKey) {
        lastInputWasKeyboard = true;
        suppressFocusUntilInput = false;
      }
    });
    doc.addEventListener("scroll", hide, true);
    doc.addEventListener("visibilitychange", function () { if (doc.hidden) clearWindowFocus(); });
    win.addEventListener("resize", hide);
    win.addEventListener("blur", clearWindowFocus);
    // SSE can replace the hovered node without a pointer event. Re-hit-test
    // at the last pointer (or focus) rather than retaining detached evidence.
    var observer = new win.MutationObserver(function (changes) {
      if (!active || !changes.some(function (c) { return c.target !== pop && !pop.contains(c.target); })) return;
      recheck();
    });
    observer.observe(doc.body, { childList: true, subtree: true });
    return { hide: hide, refresh: recheck };
  }

  // rail.js is shared by the shell (which owns the rail) and framed pages
  // (which own the agent tree). Each document installs exactly one hover.
  if (typeof document !== "undefined") {
    if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", function () { hover(document, window); });
    else hover(document, window);
  }

  // topOver tells whether the header strip's items run past its content
  // box (its right padding is the clearance of the drawer's and tracker's
  // handles). The head region's wrapper lays out as its items (display:
  // contents), so they are measured in its place.
  function topOver(top, win) {
    var left = top.querySelector(".top-left");
    if (left) {
      if (left.scrollWidth > left.clientWidth + 0.5) return true;
      var lbox = left.getBoundingClientRect(), lend = lbox.right, lover = false;
      Array.prototype.forEach.call(left.querySelectorAll(":scope > :not(.r-head), :scope > .r-head > *"), function (el) {
        var r = el.getBoundingClientRect();
        if (r.width > 0 && r.right > lend + 0.5) lover = true;
      });
      return lover;
    }
    var box = top.getBoundingClientRect(), end = box.right - (parseFloat(win.getComputedStyle(top).paddingRight) || 0), over = false;
    Array.prototype.forEach.call(top.querySelectorAll(":scope > :not(.r-head), :scope > .r-head > *"), function (el) {
      var r = el.getBoundingClientRect();
      if (r.width > 0 && r.right > end + 0.5) over = true;
    });
    return over;
  }
  // topFit steps the header strip (dashboard.css "top bar") down as it runs
  // short, the center first. Measured with the identity at its full width
  // (tmeas), an overflowing strip compacts plan usage to its one trigger
  // (tu); one that still overflows hides the low-priority chips (tch), and
  // the identity then ellipsizes to fit. The strip is one row of fixed
  // height, so no step moves anything under it. Returns the level, 0-2.
  function topFit(top, win) {
    win = win || window;
    if (!top || !top.classList) return 0;
    var cl = top.classList, level = 0;
    cl.add("tmeas"); cl.remove("tu", "tch");
    if (topOver(top, win)) {
      level = 1; cl.add("tu");
      if (topOver(top, win)) { level = 2; cl.add("tch"); }
    }
    cl.remove("tmeas");
    return level;
  }
  // Each shell window owns one binding per strip. Watch only the direct
  // hosts for replacement. A frame-side session swap leaves both intact.
  var barOwners = new WeakMap();
  function barOwner(win, selector, watch) {
    var owners = barOwners.get(win);
    if (!owners) { owners = new Map(); barOwners.set(win, owners); }
    if (owners.has(selector)) return owners.get(selector);
    var owner = { node: null, stop: null }, suspended = false;
    function release() {
      if (owner.stop) owner.stop();
      owner.node = owner.stop = null;
    }
    function sync() {
      if (suspended || (owner.node && owner.node.isConnected)) return;
      release();
      var node = win.document.querySelector(selector);
      if (node) watch(node, win);
      else if (hosts) {
        hosts.disconnect();
        hosts.observe(win.document.body, { childList: true });
        var wrap = win.document.querySelector(".dwrap");
        if (wrap) hosts.observe(wrap, { childList: true });
      }
    }
    var hosts = win.MutationObserver && new win.MutationObserver(sync);
    owner.bind = function (node, stop) {
      release();
      owner.node = node;
      owner.stop = stop;
      if (hosts) {
        hosts.disconnect();
        hosts.observe(win.document.body, { childList: true });
        if (node.parentNode && node.parentNode !== win.document.body) hosts.observe(node.parentNode, { childList: true });
      }
    };
    win.addEventListener("pagehide", function () {
      suspended = true;
      if (hosts) hosts.disconnect();
      release();
    });
    win.addEventListener("pageshow", function () { suspended = false; sync(); });
    owners.set(selector, owner);
    return owner;
  }

  // topWatch keeps topFit current: on a resize of the strip (the window,
  // the drawer's and tracker's room it pads clear of) and on a change of its
  // items (a head swap, a usage redraw, a rename). Its own class changes
  // neither resize the strip nor touch its items. The search slot (qsslot)
  // holds the tracker's own fixed-position UI, whose renders are no change
  // of the strip's items.
  function topWatch(top, win) {
    win = win || window;
    if (!top) return;
    var owner = barOwner(win, ".dwrap > .top", topWatch);
    var frame = 0, ro, changes, slot, left;
    owner.bind(top, function () {
      if (frame) win.cancelAnimationFrame(frame);
      if (ro) ro.disconnect();
      if (changes) changes.disconnect();
      // A pending fonts.ready continuation can outlive this binding.
      top = slot = left = null;
    });
    var fit = function () { if (top) topFit(top, win); };
    var deferFit = function () {
      if (!top) return;
      if (typeof win.requestAnimationFrame !== "function") { fit(); return; }
      if (frame) return;
      frame = win.requestAnimationFrame(function () { frame = 0; fit(); });
    };
    var inSlot = function (rec) { var n = rec.target; n = n && n.nodeType !== 1 ? n.parentNode : n; return !!(n && n.closest && n.closest(".qsslot")); };
    function observeParts() {
      var nextSlot = top.querySelector(".qsslot"), nextLeft = top.querySelector(".top-left");
      if (slot === nextSlot && left === nextLeft) return;
      slot = nextSlot; left = nextLeft;
      ro.disconnect();
      ro.observe(top);
      if (left) ro.observe(left);
      if (slot) ro.observe(slot); // its search handle is a strip item
    }
    if (win.ResizeObserver) {
      ro = new win.ResizeObserver(deferFit);
      observeParts();
    }
    if (win.MutationObserver) {
      changes = new win.MutationObserver(function (recs) {
        if (!top || recs.every(inSlot)) return;
        if (ro && recs.some(function (rec) { return rec.type === "childList"; })) observeParts();
        fit();
      });
      changes.observe(top, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ["hidden"] });
    }
    if (win.document.fonts && win.document.fonts.ready) win.document.fonts.ready.then(fit);
    fit();
  }
  // BOT_STAGES lists how the bottom bar steps down when the relocated usage
  // handle overflows #slot-bot-right: normally the first stage whose bar fits wins and
  // keeps the classes of every stage before it (botPick has the exceptions). Each
  // entry names its class on .shell-bottom and what the class gives back:
  //   meter   the usage.css width tokens every .qm goes from and to;
  //   text    handle text the class takes out of the flow, with the 4px gap
  //           before it;
  //   labels  left-cell buttons whose labels the class folds, all together
  //           (botLabelRoom);
  //   swap    the usage.css width token every .qm has by then, and the text beside
  //           each meter that takes its place. Wide text gives back nothing or less than nothing.
  //   mini    the usage.css width of the whole handle, whatever it held before;
  //   keys    left-cell text the class takes out of the flow, with the 5px gap
  //           before it.
  // Every stage is tried against its own width, so one that does not narrow the
  // bar is never the first to fit and is passed over the same way each time; the
  // last stage is the fallback. A new stage is one entry plus its CSS, which must
  // keep hidden parts at their own width (out of the flow and visibility: hidden,
  // never display: none) so they stay measurable.
  var BOT_STAGES = [
    { cls: "bu-compact", meter: ["--qm-w", "--qm-w-compact"], text: ".usage-column, .usage-harness[data-or-key] > .usage-group-label" },
    { cls: "bu-icons", labels: ".bot-btn" },
    { cls: "bu-percent", swap: ["--qm-w-compact", ".usage-pct"] },
    { cls: "bu", mini: 24 },
    { cls: "bu-nokbd", keys: ".camera-toggle .wcam-kbd" }
  ];
  var BOT_MINI = BOT_STAGES.findIndex(function (s) { return s.mini; });
  // The one stage that folds labels, and the room to spare before they return.
  var BOT_LABELS = BOT_STAGES.findIndex(function (s) { return s.labels; }), BOT_LABEL_MARGIN = 16;
  // botLabelRoom is the width a left-cell .bot-btn gives back when its label
  // folds, from the observed widths of its parts: 6px padding per side and a 4px
  // gap between parts. The parts keep these widths while folded, so the answer is
  // the same in either state. A folded button is the 22px icon, except that Memo
  // keeps its count (5px padding, memo.css) and the trace button its dot. It is 0
  // for a button without a visible label: hidden, the camera, or folded by the
  // <= 600px CSS (botLabelsOff).
  function botLabelRoom(btn, widths) {
    var width = 12, parts = 0, label = 0;
    Array.prototype.forEach.call(btn.children, function (el) {
      if (!widths.has(el)) return;
      width += widths.get(el) + (parts++ ? 4 : 0);
      if (el.classList.contains("bot-lbl")) label = widths.get(el) + 4;
    });
    if (!label) return 0;
    if (btn.classList.contains("memo-count")) return label + 2;
    if (btn.classList.contains("trace-rec")) return label;
    return Math.max(0, width - 22);
  }
  // botLabelsOff reports a rendered button whose label CSS removed (<= 600px).
  function botLabelsOff(btn, widths) {
    var label = btn.querySelector(".bot-lbl");
    return !!label && !widths.has(label) && Array.prototype.some.call(btn.children, function (el) { return widths.has(el); });
  }
  // botRoom returns the right cell's room as a function of the px the left cell
  // gives back. inner is the bar's three tracks, left the left cell at its
  // natural width, folded what it gives back right now, and track the measured
  // .bot-usage-room. In the base grid the right cell may take all the left one
  // leaves. The symmetric grid instead centres the alert between two equal side
  // tracks until the left cell needs more than its half, so there a narrower
  // left cell helps only while it is the wider side.
  // While the left cell squeezes the alert, the alert's own width is unknown and
  // the room after a fold is an upper bound. The fold shows the alert in full, and
  // the next pass picks the exact stage. It never unfolds the labels again, since
  // they leave the right cell no room at all.
  function botRoom(inner, left, folded, track, symmetric) {
    if (!symmetric) return function (freed) { return inner - left + freed; };
    var now = left - folded;
    var sides = track >= now ? 2 * track : now + track; // all but the alert
    return function (freed) { return Math.max(0, Math.min(sides / 2, sides - left + freed)); };
  }
  // botPick returns which BOT_STAGES are on, given the handle's width with its
  // neighbours (needs) and the px freed in the left cell after 0..n stages:
  // normally the first stages that make the bar fit. Three rules concern labels.
  //   - Folded labels return only with BOT_LABEL_MARGIN to spare, so a live
  //     right-side width does not toggle them. Nothing else depends on the state.
  //   - Where CSS folds the labels (<= 600px) their stage is always on, so the
  //     handle stays compact beside icons. A visible alert sets the minimum
  //     stage to mini there. Its truncated width depends on the stage itself.
  //   - Beside a centred alert the right cell is capped at half of what the alert leaves.
  //     When that cap is too narrow for the compact handle, folding the left cell
  //     cannot help it: the left cell stays as it is and the handle steps down,
  //     unless the labels are what the narrower handle lacks room for, or leave
  //     the right cell no room at all.
  function botPick(needs, freed, available, folded, off, alertShown) {
    var stage = off && alertShown ? BOT_MINI + 1 : 0;
    var n = BOT_STAGES.length, spare = folded ? BOT_LABEL_MARGIN : 0;
    var room = available(0) + 0.5, cap = available(Infinity) + 0.5;
    while (stage < n && needs[stage] > available(freed[stage]) + 0.5) stage++;
    if (stage <= BOT_LABELS && (off || needs[BOT_LABELS] + spare > room)) stage = BOT_LABELS + 1;
    var keep = !off && needs[BOT_LABELS] > cap + spare && available(0) > 0 &&
      (needs[stage] + spare <= room || available(freed[stage]) + 0.5 <= room);
    return BOT_STAGES.map(function (s, i) { return i < stage && !(keep && (s.labels || s.keys)); });
  }
  function botOver(bar) {
    var right = bar && bar.querySelector("#slot-bot-right, .bot-right");
    if (!right) return false;
    var rbox = right.getBoundingClientRect();
    if (rbox.width <= 0) return false;
    // 1px slack: scrollWidth/clientWidth are independently rounded, so a
    // fractional-width cell that exactly fits can differ by 1 (false collapse).
    if (right.scrollWidth > right.clientWidth + 1) return true;
    var btn = right.querySelector(".usage-toggle");
    if (!btn) return false;
    var bbox = btn.getBoundingClientRect();
    return bbox.width > 0 && (bbox.left < rbox.left - 0.5 || bbox.right > rbox.right + 0.5);
  }
  // botFit is the synchronous fallback without ResizeObserver: it tries the
  // stages in order with a trial layout each. It returns 1 when the bar collapsed
  // to the mini trigger (.bu) and 0 otherwise; the classes on the bar report the
  // stages in between.
  function botFit(bar, win) {
    win = win || window;
    if (!bar || !bar.classList) return 0;
    var cl = bar.classList, stage = 0;
    BOT_STAGES.forEach(function (s) { cl.remove(s.cls); });
    while (stage < BOT_STAGES.length && botOver(bar)) cl.add(BOT_STAGES[stage++].cls);
    return cl.contains("bu") ? 1 : 0;
  }
  // botWatch picks the stage from observed sizes alone, without a synchronous
  // layout read or a trial expansion. Everything a stage hides stays measurable,
  // so the natural handle and the natural left cell are rebuilt as measured plus
  // what the classes now on the bar give back. The choice therefore depends on the
  // stage it is made in only through the label return margin (botPick), and the
  // stages cannot flap. Font loads, counter changes and a hidden or relabelled
  // button all arrive as sizes.
  function botWatch(bar, win) {
    win = win || window;
    if (!bar) return;
    var owner = barOwner(win, "#shell-bottom", botWatch);
    var right = bar.querySelector("#slot-bot-right, .bot-right");
    if (!right || bar.querySelector(".bot-usage-room")) return;
    if (!win.ResizeObserver) { botFit(bar, win); return; }

    var room = bar.ownerDocument.createElement("span");
    room.className = "bot-usage-room";
    bar.appendChild(room);
    var sched = win.wsLayoutScheduler, job = { owner: bar, key: "fit" };
    // Per stage: the handle text, the left-cell buttons and text, and the swapped-in text it acts on.
    var widths = new Map(), meters = 0, texts = [], buttons = [], keys = [], swaps = [], left, button, alertSlot, pending, stopped = false;
    // What each stage gives back, in the handle (pill) and in the left cell.
    function stageGives() {
      var style = button && meters ? win.getComputedStyle(button) : null;
      function token(name) { return parseFloat(style.getPropertyValue(name)); }
      return BOT_STAGES.map(function (s, i) {
        var give = { pill: 0, left: 0 };
        if (style && s.meter) {
          var d = token(s.meter[0]) - token(s.meter[1]);
          if (d > 0) give.pill += meters * d;
        }
        texts[i].forEach(function (el) { if (widths.has(el)) give.pill += widths.get(el) + 4; });
        buttons[i].forEach(function (el) { give.left += botLabelRoom(el, widths); });
        keys[i].forEach(function (el) { if (widths.has(el)) give.left += widths.get(el) + 5; });
        // The token stays known while the class hides the meter. May be negative.
        if (style && s.swap) swaps[i].forEach(function (el) { if (widths.has(el)) give.pill += (token(s.swap[0]) || 0) - widths.get(el); });
        return give;
      });
    }
    function phasedFit(entries) {
      if (stopped) return;
      entries.forEach(function (entry) {
        // The bar counts without its own padding, every other box in full.
        var box = (entry.target === bar ? entry.contentBoxSize : entry.borderBoxSize)[0];
        if (box.inlineSize || box.blockSize) widths.set(entry.target, box.inlineSize);
        else widths.delete(entry.target);
      });
      if (pending) pending.cancel();
      pending = null;
      if (!widths.has(room)) return; // the bar is not rendered
      // usage.css gives the full pill 7px padding per side and a 4px gap
      // between its label parts; the right row keeps a 6px gap between the
      // pill and its neighbours.
      var pill = 14, others = 0, labels = 0;
      Array.prototype.forEach.call(right ? right.children : [], function (el) {
        if (el !== button && widths.has(el)) others += widths.get(el) + 6;
      });
      Array.prototype.forEach.call(button ? button.children : [], function (el) {
        if (widths.has(el)) pill += widths.get(el) + (labels++ ? 4 : 0);
      });
      // Undo the stages now on the bar.
      var cl = bar.classList, gives = stageGives(), folded = 0;
      BOT_STAGES.forEach(function (s, i) {
        if (!cl.contains(s.cls)) return;
        pill += gives[i].pill;
        folded += gives[i].left;
      });
      // An alert at the bar's symmetric widths moves the room to the third column.
      var symmetric = win.getComputedStyle(room).gridColumnStart === "3";
      // The bar has an 8px gap on each side of its middle track.
      var available = botRoom((widths.get(bar) || 0) - 16, (widths.get(left) || 0) + folded, folded, widths.get(room), symmetric);
      var needs = [pill + others], freed = [0];
      BOT_STAGES.forEach(function (s, i) {
        pill = s.mini ? Math.min(pill, s.mini) : pill - gives[i].pill;
        needs.push(pill + others);
        freed.push(freed[i] + gives[i].left);
      });
      var off = buttons[BOT_LABELS].some(function (el) { return botLabelsOff(el, widths); });
      var on = botPick(needs, freed, available, cl.contains(BOT_STAGES[BOT_LABELS].cls), off, widths.has(alertSlot));
      if (BOT_STAGES.every(function (s, i) { return cl.contains(s.cls) === on[i]; })) return;
      function apply() {
        if (stopped) return;
        pending = null;
        BOT_STAGES.forEach(function (s, i) { cl.toggle(s.cls, on[i]); });
      }
      if (sched) pending = sched.writePhase(apply, job);
      else apply();
    }
    var ro = new win.ResizeObserver(phasedFit);
    function observe(el) { ro.observe(el, { box: "border-box" }); }
    function pick(root, sel) { return root && sel ? Array.prototype.slice.call(root.querySelectorAll(sel)) : []; }
    // drawFooter replaces the button's children. Only rebind on structural
    // changes to the rows or alert slot, never on nested text edits.
    function bind() {
      if (stopped) return;
      if (pending) pending.cancel();
      pending = null;
      widths.clear();
      meters = 0;
      ro.disconnect();
      changes.disconnect();
      changes.observe(bar, { childList: true });
      right = bar.querySelector("#slot-bot-right, .bot-right");
      left = bar.querySelector("#slot-bot-left, .bot-left");
      var center = bar.querySelector("#slot-bot-center, .bot-center");
      alertSlot = bar.querySelector("#talert");
      button = right && right.querySelector(".usage-toggle");
      // drawFooter rebuilds every meter with the button's children.
      if (button) meters = button.querySelectorAll(".qm").length;
      texts = BOT_STAGES.map(function (s) { return pick(button, s.text); });
      buttons = BOT_STAGES.map(function (s) { return pick(left, s.labels); });
      keys = BOT_STAGES.map(function (s) { return pick(left, s.keys); });
      swaps = BOT_STAGES.map(function (s) { return pick(button, s.swap && s.swap[1]); });
      if (!right) return;
      observe(bar);
      observe(room);
      // Showing or hiding the alert can leave every other observed box unchanged.
      if (alertSlot) observe(alertSlot);
      Array.prototype.forEach.call(right.children, function (el) { if (el !== button) observe(el); });
      if (button) Array.prototype.forEach.call(button.children, function (el) {
        if (!el.classList.contains("usage-mini")) observe(el);
      });
      texts.concat(swaps, keys).forEach(function (els) { els.forEach(observe); });
      if (left) observe(left);
      buttons.forEach(function (els) {
        els.forEach(function (el) {
          Array.prototype.forEach.call(el.children, observe);
          changes.observe(el, { childList: true });
        });
      });
      changes.observe(right, { childList: true });
      if (left) changes.observe(left, { childList: true });
      if (center) changes.observe(center, { childList: true });
      if (button) changes.observe(button, { childList: true });
    }
    var changes = new win.MutationObserver(bind);
    owner.bind(bar, function () {
      stopped = true;
      if (pending) pending.cancel();
      pending = null;
      widths.clear();
      meters = 0;
      texts = [];
      buttons = [];
      keys = [];
      swaps = [];
      alertSlot = null;
      ro.disconnect();
      changes.disconnect();
      room.remove();
    });
    bind();
  }
  window.WsRail = {
    homeGroup: homeGroup,
    groupKey: groupKey,
    activeRowsBox: activeRowsBox,
    activeTopRows: activeTopRows,
    rowSection: rowSection,
    rowMeta: rowMeta,
    lifecycleEligibility: lifecycleEligibility,
    restoreOp: restoreOp,
    lifecycleDrop: lifecycleDrop,
    admissionDrafts: admissionDrafts,
    hover: hover,
    hoverPlace: hoverPlace,
    DRAFT_CAP: DRAFT_CAP,
    drafts: drafts,
    emptyDraft: emptyDraft,
    stripMarkers: stripMarkers,
    collapsed: collapsed,
    legacyImport: legacyImport,
    legacyDone: legacyDone,
    layoutRefusal: layoutRefusal,
    staleRail: staleRail,
    squadEligible: squadEligible,
    squadLeader: squadLeader,
    promoteSquadLeader: promoteSquadLeader,
    endedOpen: endedOpen,
    state: state,
    marks: marks,
    wtRollup: wtRollup,
    foldMatch: foldMatch,
    foldSource: foldSource,
    drop: drop,
    dropRefusal: dropRefusal,
    kidsCollapsed: kidsCollapsed,
    wtCollapsed: wtCollapsed,
    fullName: fullName,
    rowFacts: rowFacts,
    dropZone: dropZone,
    dropNoop: dropNoop,
    moveRow: moveRow,
    homeRows: homeRows,
    keyMove: keyMove,
    underRows: underRows,
    itemKey: itemKey,
    refind: refind,
    swapGate: swapGate,
    markCurrent: markCurrent,
    attention: attention,
    rowAsks: rowAsks,
    reviveRoute: reviveRoute,
    markRevive: markRevive,
    handedNotice: handedNotice,
    leaveGuard: leaveGuard,
    popPlace: popPlace,
    topFit: topFit,
    topWatch: topWatch,
    botFit: botFit,
    botWatch: botWatch,
    matchBranches: matchBranches,
    worktreeBody: worktreeBody,
    deleteReady: deleteReady,
    deleteBody: deleteBody,
    leadBody: leadBody,
    approvalText: approvalText
  };
})();
