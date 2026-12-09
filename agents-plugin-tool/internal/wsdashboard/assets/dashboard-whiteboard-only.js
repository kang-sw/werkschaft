// Whiteboard-only mode: a per-session composer toggle. While ON, a send
// carries whiteboard_first (the daemon adds a model-only directive) and the
// lead's replies fold into their turn's drawer except the first completed reply
// after each user turn, the tail, and the last completed reply before each user turn.
// Hidden reply nodes stay in place for the entries merge's one-node-per-entry
// contract; clones fill the drawers. The toggle exists only on a session with an
// <ws-ambient> (the page renders #wbonly then); without the button the mode
// is OFF whatever is stored.
  var WBONLY_KEY = "ws.dashboard.whiteboardFirst." + rid;
  function wbButton() { return $("wbonly"); }
  function wbStored() { try { var v = localStorage.getItem(WBONLY_KEY); return v === "on" || v === "1"; } catch (e) { return false; } }
  function wbStore(on) { try { if (on) localStorage.setItem(WBONLY_KEY, "on"); else localStorage.removeItem(WBONLY_KEY); } catch (e) {} }
  // wbOnlyOn is the mode as the page shows it: the toggle's pressed state.
  function wbOnlyOn() { var b = wbButton(); return !!b && b.getAttribute("aria-pressed") === "true"; }
  var wbObserver = null, wbFoldRaf = 0, wbFoldTimer = 0;
  var wbTurnState = typeof WeakMap === "function" ? new WeakMap() : null;
  var WB_CLUSTER = "wb-turn-cluster";
  // wbClusterOpen holds the keys of the members of every cluster the reader
  // opened; a cluster is open while any of its members is listed, so one that
  // grows (older history, a live turn completing) keeps its state.
  var wbClusterOpen = Object.create(null);
  function wbCancelScheduledFold() {
    if (wbFoldRaf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(wbFoldRaf);
    if (wbFoldTimer) clearTimeout(wbFoldTimer);
    wbFoldRaf = 0;
    wbFoldTimer = 0;
  }
  function wbSameSources(prev, next) {
    if (!prev || prev.length !== next.length) return false;
    for (var i = 0; i < next.length; i++) {
      if (prev[i] !== next[i]) return false;
    }
    return true;
  }
  function wbNodeTouchesFold(node) {
    if (!node || (node.nodeType !== undefined && node.nodeType !== 1)) return false;
    if (node.hasAttribute && node.hasAttribute("data-wb-clone")) return false;
    if (node.matches) {
      // The cluster header is this script's own node: never a reason to sync.
      if (node.matches("." + WB_CLUSTER + ", [data-wb-merged-card]")) return false;
      // Any entry row can start or end a cluster run (a system mail joins one,
      // a user message splits one), so every keyed row counts.
      if (node.matches("[data-entry], [data-conv-turn], .turnline, .msg.fromlead.streaming, .permwait")) return true;
      return !!(node.querySelector && node.querySelector("[data-entry], [data-conv-turn], .msg.fromlead.streaming, .permwait"));
    }
    return true;
  }
  function wbNeedsFoldForMutations(records) {
    if (!records || typeof records.length !== "number" || records.length === 0) return true;
    for (var i = 0; i < records.length; i++) {
      var rec = records[i];
      if (!rec) continue;
      var lists = [rec.addedNodes, rec.removedNodes];
      for (var l = 0; l < lists.length; l++) {
        var nodes = lists[l];
        if (!nodes) continue;
        for (var j = 0; j < nodes.length; j++) {
          if (wbNodeTouchesFold(nodes[j])) return true;
        }
      }
    }
    return false;
  }
  function wbScheduleFoldSync() {
    if (!wbOnlyOn() || wbFoldRaf || wbFoldTimer) return;
    var flush = function () {
      wbFoldRaf = 0;
      wbFoldTimer = 0;
      if (wbOnlyOn()) {
        var tok = ConvoScroll.captureAnchor();
        wbFoldSync();
        ConvoScroll.restoreAnchor(tok, true);
      }
    };
    if (typeof requestAnimationFrame === "function") wbFoldRaf = requestAnimationFrame(flush);
    else if (typeof setTimeout === "function") wbFoldTimer = setTimeout(flush, 0);
    else flush();
  }
  // The live summary is replaced by each SSE frame. Carry reply clones with
  // their local state so selections and nested disclosures survive that swap.
  function wbFoldCarryLive(oldTurn, turn) {
    var prev = wbTurnState && oldTurn ? wbTurnState.get(oldTurn) : null;
    var drawer = turn && turn.querySelector("[data-conv-turn-drawer]");
    if (!prev || !drawer || !turn.hasAttribute("data-replies")) return;
    prev.clones.forEach(function (copy) { drawer.appendChild(copy); });
    wbTurnState.set(turn, prev);
    // The keyed live patch can retain oldTurn instead of mounting turn.
    // Keep both weak keys valid; the discarded host is collected naturally.
  }
  // Server bookkeeping is invisible. Our folded/clustered rows still count:
  // generated visibility must not feed back into the exemption decision.
  // Tail probes happen before the fold writes.
  function wbTailHidden(row) {
    if (row.hasAttribute("data-wb-merged-card")) return true;
    if (row.hidden || row.hasAttribute("data-absorbed") || row.hasAttribute("data-turn-absorbed") ||
        row.hasAttribute("data-turn-live-absorbed") || row.getAttribute("data-mail-wake") === "suppressed") return true;
    if (row.hasAttribute("data-wb-folded") || row.hasAttribute("data-wb-clustered") || row.hasAttribute("data-wb-merged")) return false;
    return row.style.display === "none";
  }
  function wbFoldSnapshot(box, live) {
      var tailRows = [];
      // Only the final two visible rows can be the reply and its own closing
      // host. Older rows cannot affect eligibility, so avoid probing them.
      for (var t = box.children.length - 1; t >= 0 && tailRows.length < 2; t--) {
        var row = box.children[t];
        if (!row.matches("." + WB_CLUSTER) && !wbTailHidden(row)) tailRows.push(row);
      }

      var liveResult = live && Array.prototype.some.call(live.querySelectorAll(".msg.fromlead.streaming, .permwait"), function (row) { return !wbTailHidden(row); });
    return { tail: tailRows[0], beforeTail: tailRows[1], liveResult: liveResult };
  }
  function wbFoldSync(snapshot) {
    wbCancelScheduledFold();
    var box = entriesBox();
    if (!box) return;
    try {
      var on = wbOnlyOn(), live = typeof region === "function" ? region("convlive") : null;
      var roots = live ? [box, live] : [box];
      if (!on) {
        roots.forEach(function (host) { host.querySelectorAll("[data-wb-clone]").forEach(function (n) { n.remove(); }); });
        box.querySelectorAll("[data-wb-folded]").forEach(function (n) { n.removeAttribute("data-wb-folded"); });
        box.querySelectorAll("[data-conv-turn-plain]").forEach(function (n) { n.hidden = true; });
        roots.forEach(function (host) { host.querySelectorAll("[data-conv-turn-folded]").forEach(function (n) { if (!n.hidden) n.hidden = true; }); });
        if (wbTurnState) wbTurnState = new WeakMap();
        wbMergeOff(box);
        wbClusterOff(box);
        return;
      }
      var replies = Object.create(null), closings = Object.create(null);
      Array.prototype.forEach.call(box.children, function (r) {
        if (r.matches(".msg.fromlead[data-entry], .reply-batch[data-entry]")) replies[r.getAttribute("data-entry")] = r;
        if (r.matches(".turn-with-summary[data-entry], .turnline[data-entry]")) closings[r.getAttribute("data-entry")] = r;
      });
      var visibility = snapshot || wbFoldSnapshot(box, live);
      var tail = visibility.tail, beforeTail = visibility.beforeTail, liveResult = visibility.liveResult;
      var turns = [];
      roots.forEach(function (host) { host.querySelectorAll("[data-conv-turn][data-replies]").forEach(function (turn) { turns.push(turn); }); });
      // During the entries/convlive SSE handoff, completed ownership wins
      // over the still-installed live summary from the previous frame.
      var completedReplies = Object.create(null);
      turns.forEach(function (turn) {
        if (!turn.matches(".d-turn-live")) turn.getAttribute("data-replies").split(" ").forEach(function (key) { completedReplies[key] = true; });
      });
      // Ownership, rather than rendered visibility, keeps exemptions stable
      // across folding ticks without adding computed-style probes.
      var beforeUsers = new Set(), afterUsers = new Set(), preceding = null, awaitingFirst = false;
      Array.prototype.forEach.call(box.children, function (row) {
        if (row.matches(".msg.user")) {
          if (preceding) beforeUsers.add(preceding);
          awaitingFirst = true;
        } else if (replies[row.getAttribute("data-entry")] === row &&
            completedReplies[row.getAttribute("data-entry")]) {
          if (!row.matches(".exec-notice, .streaming")) {
            if (awaitingFirst) afterUsers.add(row);
            awaitingFirst = false;
            preceding = row;
          }
        }
      });
      var desiredFolded = typeof Set === "function" ? new Set() : null;
      var desiredShown = typeof Set === "function" ? new Set() : null;
      turns.forEach(function (turn) {
        var drawer = turn.querySelector("[data-conv-turn-drawer]"), plain = turn.hasAttribute("data-conv-turn-plain");
        var chip = plain ? null : turn.querySelector("[data-conv-turn-folded]");
        var prev = wbTurnState ? wbTurnState.get(turn) : null;
        if (!drawer) {
          if (prev && prev.clones) prev.clones.forEach(function (n) { n.remove(); });
          if (wbTurnState) wbTurnState.delete(turn);
          if (plain) turn.hidden = true;
          else if (chip) chip.hidden = true;
          return;
        }
        var sources = [];
        turn.getAttribute("data-replies").split(" ").forEach(function (key) {
          var reply = replies[key];
          if (reply && (!turn.matches(".d-turn-live") || !completedReplies[key])) sources.push(reply);
        });
        var last = sources[sources.length - 1];
        // Plain/reasoning hosts can close after their own final reply. Match
        // the closing RingTurn key so another turn's host still breaks it.
        var ownHost = plain ? turn.parentNode : turn;
        var ownClose = closings[turn.getAttribute("data-turn-key")];
        if (!turn.matches(".d-turn-live") && !liveResult && last &&
            (tail === last || ((tail === ownHost || tail === ownClose) && beforeTail === last))) sources.pop();
        sources = sources.filter(function (reply) { return !beforeUsers.has(reply) && !afterUsers.has(reply); });
        if (!sources.length) {
          if (prev && prev.clones) prev.clones.forEach(function (n) { n.remove(); });
          else if (drawer.querySelectorAll) drawer.querySelectorAll("[data-wb-clone]").forEach(function (n) { n.remove(); });
          if (wbTurnState) wbTurnState.delete(turn);
          if (plain && !turn.hidden) turn.hidden = true;
          else if (chip && !chip.hidden) chip.hidden = true;
          return;
        }
        if (chip) {
          var count = chip.querySelector("[data-conv-turn-folded-count]");
          if (count) wbSetText(count, " (" + sources.length + ")");
        }
        var line = plain && turn.parentNode ? turn.parentNode.querySelector(".turnline") : null;
        if (prev && wbSameSources(prev.sources, sources) && prev.plain === plain && prev.line === line) {
          for (var i = 0; i < sources.length; i++) {
            if (sources[i].getAttribute("data-wb-folded") !== "1") sources[i].setAttribute("data-wb-folded", "1");
            if (desiredFolded) desiredFolded.add(sources[i]);
          }
          if (plain) {
            if (turn.hidden) turn.hidden = false;
            if (desiredShown) desiredShown.add(turn);
            if (line) {
              if (line.getAttribute("data-wb-folded") !== "1") line.setAttribute("data-wb-folded", "1");
              if (desiredFolded) desiredFolded.add(line);
            }
          } else if (chip) {
            if (chip.hidden) chip.hidden = false;
            if (desiredShown) desiredShown.add(chip);
          }
          return;
        }
        if (prev && prev.clones) prev.clones.forEach(function (n, i) { if (sources.indexOf(prev.sources[i]) < 0) n.remove(); });
        else if (drawer.querySelectorAll) drawer.querySelectorAll("[data-wb-clone]").forEach(function (n) { n.remove(); });
        var clones = [];
        for (var j = 0; j < sources.length; j++) {
          var reply = sources[j], oldIndex = prev ? prev.sources.indexOf(reply) : -1;
          var copy = oldIndex >= 0 ? prev.clones[oldIndex] : null;
          if (!copy) {
            copy = reply.cloneNode(true);
            if (typeof convoFrameClone === "function") convoFrameClone(copy);
            copy.removeAttribute("data-entry");
            copy.removeAttribute("data-wb-folded");
            copy.setAttribute("data-wb-clone", "1");
            copy.setAttribute("data-wb-clone-entry", reply.getAttribute("data-entry") || "");
          }
          clones.push(copy);
          if (reply.getAttribute("data-wb-folded") !== "1") reply.setAttribute("data-wb-folded", "1");
          if (desiredFolded) desiredFolded.add(reply);
        }
        var cursor = null;
        for (var c = clones.length - 1; c >= 0; c--) {
          var copy = clones[c], at = Array.prototype.indexOf.call(drawer.children, copy);
          var next = at >= 0 ? drawer.children[at + 1] || null : null;
          if (copy.parentNode !== drawer || next !== cursor) drawer.insertBefore(copy, cursor);
          cursor = copy;
        }
        if (plain) {
          if (turn.hidden) turn.hidden = false;
          if (desiredShown) desiredShown.add(turn);
          // The summary stands in for the turn's own .turnline beside it.
          if (line) {
            line.setAttribute("data-wb-folded", "1");
            if (desiredFolded) desiredFolded.add(line);
          }
        } else if (chip) {
          if (chip.hidden) chip.hidden = false;
          if (desiredShown) desiredShown.add(chip);
        }
        if (wbTurnState) wbTurnState.set(turn, { sources: sources, clones: clones, plain: plain, line: line });
      });
      if (desiredFolded) {
        box.querySelectorAll("[data-wb-folded]").forEach(function (n) {
          if (!desiredFolded.has(n)) n.removeAttribute("data-wb-folded");
        });
      }
      if (desiredShown) {
        box.querySelectorAll("[data-conv-turn-plain]").forEach(function (n) {
          if (!desiredShown.has(n) && !n.hidden) n.hidden = true;
        });
        roots.forEach(function (host) { host.querySelectorAll("[data-conv-turn-folded]").forEach(function (n) {
          if (!desiredShown.has(n) && !n.hidden) n.hidden = true;
        }); });
      }
      wbMergeSync(box);
      wbClusterSync(box);
    } finally {
      // Drain mutations we just performed (and any preceding merge already folded) so Observer won't rerun synchronously later.
      if (wbObserver && typeof wbObserver.takeRecords === "function") wbObserver.takeRecords();
    }
  }
  // --- Folded-turn clusters -------------------------------------------------
  // While the mode is ON, a maximal run of two or more consecutive completed
  // folded turns (and the standalone system mail / board-nudge rows between
  // them) collapses into one "start..end" header row. Every member stays a
  // direct child of the entries box, in place: the header is the only node
  // added, and members are only marked (data-wb-clustered hides them,
  // data-wb-cluster-open shows them indented), so mergeEntries, dedupTurn and
  // the ENTRY_CAP eviction keep their one-node-per-entry contract. Hidden
  // siblings (absorbed markers, folded replies, hidden plain summaries) are
  // transparent to a run; anything else visible (a user message, whiteboard
  // update, approval, boundary, failed or live turn, peer mail) ends it.
  function wbNum(el, attr) { var n = parseInt(el.getAttribute(attr), 10); return n > 0 ? n : 0; }
  function wbSetAttr(el, name, on) {
    if (on) { if (el.getAttribute(name) !== "1") el.setAttribute(name, "1"); }
    else if (el.hasAttribute(name)) el.removeAttribute(name);
  }
  function wbSetText(el, text) { if (el.textContent !== text) el.textContent = text; }
  function wbSetChip(el, text) {
    wbSetText(el, text);
    if (!text !== el.hasAttribute("hidden")) { if (text) el.removeAttribute("hidden"); else el.setAttribute("hidden", ""); }
  }
  function wbClock(ms) {
    var d = new Date(ms), h = d.getHours(), m = d.getMinutes();
    return (h < 10 ? "0" : "") + h + ":" + (m < 10 ? "0" : "") + m;
  }
  // wbCompactTok mirrors the server's compactTokens so a summed delta reads
  // like the per-turn ones.
  function wbCompactTok(n) {
    if (n < 1000) return String(n);
    if (n < 99950) return (n / 1000).toFixed(1) + "k";
    if (n < 999500) return Math.round(n / 1000) + "k";
    return (n / 1e6).toFixed(1) + "M";
  }
  function wbMemberTs(el, turn) {
    var ts = wbNum(turn, "data-turn-ts") || wbNum(el, "data-mail-ts");
    if (ts) return ts;
    var at = turn.getAttribute("data-turn-at") || el.getAttribute("data-at"), p = at ? Date.parse(at) : NaN;
    return p > 0 ? p : 0;
  }
  // wbClusterRole sorts one box child: "header" (ours), "skip" (invisible, so
  // transparent to a run), "break", or a member descriptor.
  function wbClusterRole(c) {
    if (!c || c.nodeType !== 1) return "skip";
    if (c.hasAttribute("data-wb-merged-card")) return "break";
    if (c.hasAttribute("data-wb-merged")) return "skip";
    if (c.matches("." + WB_CLUSTER)) return "header";
    if (c.hasAttribute("hidden") || c.hasAttribute("data-wb-folded") || c.hasAttribute("data-turn-absorbed") ||
        c.hasAttribute("data-turn-live-absorbed") || c.hasAttribute("data-absorbed") || c.getAttribute("data-mail-wake") === "suppressed") return "skip";
    var turn = null, mail = false;
    if (c.hasAttribute("data-conv-turn")) turn = c;
    else if (c.matches(".turn-plain-host")) {
      turn = c.querySelector("[data-conv-turn-plain]");
      if (!turn || turn.hasAttribute("hidden")) return "break";
    } else if (c.hasAttribute("data-mail-system") || (c.hasAttribute("data-board-nudge") && c.matches(".mail-notification"))) {
      turn = c;
      mail = true;
    }
    if (!turn) return "break";
    if (!mail && (turn.matches(".d-turn-live") || turn.matches(".live") || wbNum(turn, "data-turn-failed") > 0)) return "break";
    var key = (mail ? "" : turn.getAttribute("data-turn-key")) || c.getAttribute("data-entry") || "";
    if (!key) return "break";
    return {
      el: c, key: key, mail: mail, ts: wbMemberTs(c, turn),
      calls: mail ? 0 : wbNum(turn, "data-turn-calls"),
      mails: mail ? 1 : wbNum(turn, "data-turn-mails"),
      tok: mail ? 0 : wbNum(turn, "data-turn-tok"),
      est: !mail && turn.hasAttribute("data-turn-tok-est")
    };
  }
  function wbEl(tag, cls) {
    var e = doc.createElement(tag);
    if (cls) e.setAttribute("class", cls);
    return e;
  }
  function wbIcon(parent, name, glyph) {
    if (typeof gIcon === "function") parent.appendChild(gIcon(name));
    else parent.textContent = glyph;
  }
  function wbClusterBuild(key) {
    var h = wbEl("div", WB_CLUSTER), toggle = wbEl("button", "wbc-toggle"), ico = wbEl("span", "wbc-ico"), main = wbEl("span", "wbc-main"), chev = wbEl("span", "wbc-chev");
    var label = typeof wsT === "function" ? wsT("js.conv.cluster.toggle") : "";
    toggle.setAttribute("type", "button");
    toggle.setAttribute("aria-expanded", "false");
    h.wbToggle = toggle;
    h.setAttribute("data-wb-cluster-key", key);
    h.setAttribute("aria-expanded", "false");
    if (label) { toggle.setAttribute("title", label); toggle.setAttribute("aria-label", label); }
    ico.setAttribute("aria-hidden", "true");
    chev.setAttribute("aria-hidden", "true");
    wbIcon(ico, "check", "✓");
    wbIcon(chev, "chev", "›");
    h.wbCount = main.appendChild(wbEl("span", "wbc-count"));
    h.wbCalls = main.appendChild(wbEl("span", "wbc-chip wbc-calls"));
    h.wbMails = main.appendChild(wbEl("span", "wbc-chip wbc-mails"));
    h.wbTok = main.appendChild(wbEl("span", "wbc-chip wbc-tok"));
    h.wbTime = wbEl("span", "wbc-time");
    toggle.appendChild(ico);
    toggle.appendChild(main);
    toggle.appendChild(h.wbTime);
    toggle.appendChild(chev);
    h.appendChild(toggle);
    h.addEventListener("click", function () { wbClusterToggle(h); });
    return h;
  }
  function wbClusterPaint(h, st, open) {
    // wsTn is called with literal keys so the i18n key sweep sees the plural bases.
    wbSetText(h.wbCount, st.turns > 0 ? wsTn("js.conv.cluster.turns", st.turns) : wsTn("js.conv.cluster.mails", st.mails));
    wbSetChip(h.wbCalls, st.calls > 0 ? wsTn("js.conv.cluster.tools", st.calls) : "");
    wbSetChip(h.wbMails, st.turns > 0 && st.mails > 0 ? wsTn("js.conv.cluster.mails", st.mails) : "");
    wbSetChip(h.wbTok, st.tok > 0 ? (st.est ? "~+" : "+") + wbCompactTok(st.tok) + " tok" : "");
    var a = st.t0 ? wbClock(st.t0) : "", b = st.t1 ? wbClock(st.t1) : "";
    wbSetText(h.wbTime, a && b && a !== b ? a + ".." + b : (a || b));
    var ex = open ? "true" : "false";
    if (h.getAttribute("aria-expanded") !== ex) h.setAttribute("aria-expanded", ex);
    if (h.wbToggle.getAttribute("aria-expanded") !== ex) h.wbToggle.setAttribute("aria-expanded", ex);
  }
  // Originals remain keyed siblings. Only this disposable presentation is moved.
  function wbMergeOff(box) {
    box.querySelectorAll("[data-wb-merged-card]").forEach(function (n) { n.remove(); });
    box.querySelectorAll("[data-wb-merged]").forEach(function (n) { n.removeAttribute("data-wb-merged"); });
  }
  function wbMergeSync(box) {
    var kids = Array.prototype.slice.call(box.children), groups = [], run = [], signature = "";
    var old = box.querySelectorAll("[data-wb-merged-card]"), used = new Set(), merged = new Set();
    function close() { if (run.length > 1) groups.push(run); run = []; signature = ""; }
    kids.forEach(function (c) {
      if (c.hasAttribute("data-wb-merged-card") || c.matches("." + WB_CLUSTER)) return;
      if (c.matches(".wbupdate")) {
        var topics = Array.prototype.slice.call(c.querySelectorAll(".wbupdate-topic"));
        var sig = JSON.stringify(topics.map(function (t) { return t.getAttribute("data-wb-topic"); }));
        if (!topics.length || topics.some(function (t) { return !t.getAttribute("data-wb-topic"); }) ||
            c.querySelector(".wbeffect-note, .wbeffect-fallback")) { close(); return; }
        if (signature !== sig) close();
        signature = sig;
        run.push(c);
      } else {
        var role = wbClusterRole(c);
        if (role === "break") close();
      }
    });
    close();
    groups.forEach(function (cards) {
      var first = cards[0], anchor = first, idx = kids.indexOf(first);
      // Stop at the previous visible boundary, especially a previous topic's
      // card. This includes mail-woken summaries that precede their first card.
      for (var i = idx - 1; i >= 0; i--) {
        var c = kids[i];
        if (c.matches("." + WB_CLUSTER) || c.hasAttribute("data-wb-merged-card")) continue;
        if (c.matches(".wbupdate")) break;
        var role = wbClusterRole(c);
        if (role === "break") break;
        if (typeof role === "object") anchor = c;
      }
      var h = null;
      old.forEach(function (n) { if (n.wbMergeFirst === first) h = n; });
      if (!h || !wbSameSources(h.wbMergeSources, cards)) {
        if (h) h.remove();
        h = first.cloneNode(true);
        h.removeAttribute("data-entry");
        h.removeAttribute("data-wb-merged");
        h.setAttribute("data-wb-merged-card", "1");
        var targets = h.querySelectorAll(".wbupdate-rows");
        cards.slice(1).forEach(function (card) {
          card.querySelectorAll(".wbupdate-rows").forEach(function (rows, ti) {
            var target = targets[ti];
            Array.prototype.forEach.call(rows.children, function (row) {
              var last = target.children[target.children.length - 1];
              if (last && ((last.matches(".wbupdate-log-well") && row.matches(".wbupdate-log-well")) ||
                  (last.matches(".wbupdate-items") && row.matches(".wbupdate-items")))) {
                Array.prototype.forEach.call(row.children, function (child) { last.appendChild(child.cloneNode(true)); });
              } else target.appendChild(row.cloneNode(true));
            });
          });
        });
        var clock = h.querySelector(".t"), a = first.querySelector(".t"), b = cards[cards.length - 1].querySelector(".t");
        if (clock && a && b) {
          var t0 = wbNum(a, "data-ms"), t1 = wbNum(b, "data-ms");
          clock.removeAttribute("data-ms");
          clock.removeAttribute("data-f");
          var start = t0 ? wbClock(t0) : a.textContent, end = t1 ? wbClock(t1) : b.textContent;
          wbSetText(clock, start === end ? start : start + ".." + end);
        }
        h.wbMergeFirst = first;
        h.wbMergeSources = cards;
        if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(h);
      }
      used.add(h);
      // Ignore existing cluster headers when checking placement.
      var bIdx = Array.prototype.indexOf.call(box.children, anchor) - 1;
      var before = bIdx >= 0 ? box.children[bIdx] : null;
      while (before && before.matches("." + WB_CLUSTER)) {
        bIdx--;
        before = bIdx >= 0 ? box.children[bIdx] : null;
      }
      if (before !== h) box.insertBefore(h, anchor);
      cards.forEach(function (c) { merged.add(c); wbSetAttr(c, "data-wb-merged", true); });
    });
    old.forEach(function (n) { if (!used.has(n)) n.remove(); });
    box.querySelectorAll("[data-wb-merged]").forEach(function (n) { if (!merged.has(n)) n.removeAttribute("data-wb-merged"); });
  }
  function wbClusterSync(box) {
    if (typeof doc === "undefined" || !doc || typeof doc.createElement !== "function") return;
    var kids = Array.prototype.slice.call(box.children), scan = [], headers = [], runs = [], run = [], seen = Object.create(null);
    var close = function () { if (run.length >= 2) runs.push(run); run = []; };
    kids.forEach(function (c, i) {
      var r = wbClusterRole(c);
      if (r === "header") { headers.push(c); return; }
      if (r === "skip") { scan.push({ el: c, m: null }); return; }
      if (r === "break") { close(); scan.push({ el: c, m: null }); return; }
      r.idx = i;
      seen[r.key] = true;
      run.push(r);
      scan.push({ el: c, m: r });
    });
    close();
    runs.forEach(function (r) { r.forEach(function (m) { m.inRun = true; }); });
    // Rows that are not (or no longer) in a cluster show as themselves.
    scan.forEach(function (s) {
      if (s.m && s.m.inRun) return;
      if (s.el.hasAttribute("data-wb-clustered")) s.el.removeAttribute("data-wb-clustered");
      if (s.el.hasAttribute("data-wb-cluster-open")) s.el.removeAttribute("data-wb-cluster-open");
    });
    Object.keys(wbClusterOpen).forEach(function (k) { if (!seen[k]) delete wbClusterOpen[k]; });
    var byKey = Object.create(null), have = Object.create(null);
    runs.forEach(function (r) { byKey[r[0].key] = r; });
    headers.forEach(function (h) {
      var k = h.getAttribute("data-wb-cluster-key");
      if (byKey[k] && !have[k]) have[k] = h;
      else h.remove();
    });
    runs.forEach(function (r) {
      var first = r[0], key = first.key, h = have[key];
      var open = r.some(function (m) { return wbClusterOpen[m.key]; });
      if (!h) {
        h = wbClusterBuild(key);
        box.insertBefore(h, first.el);
      } else {
        var prevIdx = first.idx - 1;
        if (kids[prevIdx] !== h) box.insertBefore(h, first.el);
      }
      var st = { turns: 0, calls: 0, mails: 0, tok: 0, est: false, t0: 0, t1: 0 }, keys = [];
      r.forEach(function (m) {
        keys.push(m.key);
        if (!m.mail) st.turns++;
        st.calls += m.calls;
        st.mails += m.mails;
        st.tok += m.tok;
        if (m.est) st.est = true;
        if (m.ts) { if (!st.t0) st.t0 = m.ts; st.t1 = m.ts; }
      });
      var lang = typeof wsI18n === "object" && wsI18n ? wsI18n.lang : "";
      var sig = [keys.join(" "), st.turns, st.calls, st.mails, st.tok, st.est ? 1 : 0, st.t0, st.t1, open ? 1 : 0, lang].join("|");
      if (h.wbSig !== sig) {
        wbClusterPaint(h, st, open);
        h.wbSig = sig;
      }
      h.wbKeys = keys;
      r.forEach(function (m) {
        wbSetAttr(m.el, "data-wb-clustered", !open);
        wbSetAttr(m.el, "data-wb-cluster-open", open);
      });
    });
  }
  function wbClusterToggle(h) {
    var box = entriesBox(), keys = h.wbKeys || [];
    if (!box || !keys.length) return;
    var open = keys.some(function (k) { return wbClusterOpen[k]; });
    keys.forEach(function (k) { if (open) delete wbClusterOpen[k]; else wbClusterOpen[k] = true; });
    var tok = ConvoScroll.captureAnchor();
    wbClusterSync(box);
    ConvoScroll.restoreAnchor(tok, true);
  }
  // wbRevealClustered opens the cluster that hides node (an entry jump target).
  function wbRevealClustered(box, node) {
    var c = node;
    while (c && c.parentNode !== box) c = c.parentNode;
    if (!box || !c || !c.hasAttribute || !c.hasAttribute("data-wb-clustered")) return;
    var m = wbClusterRole(c);
    if (typeof m !== "object") return;
    wbClusterOpen[m.key] = true;
    wbClusterSync(box);
  }
  function wbClusterOff(box) {
    box.querySelectorAll("." + WB_CLUSTER).forEach(function (n) { n.remove(); });
    box.querySelectorAll("[data-wb-clustered]").forEach(function (n) { n.removeAttribute("data-wb-clustered"); });
    box.querySelectorAll("[data-wb-cluster-open]").forEach(function (n) { n.removeAttribute("data-wb-cluster-open"); });
  }
  var wbSeq = 0, wbInFlight = 0, wbLastServer = null, wbLastRev = 0, wbConfirmed = null, wbConfirmedSeq = 0;
  // WsHoldConfirm controller for the toggle (attached in wbInit) and the
  // server-rendered OFF-state tooltip saved before the first wbApply rewrites it.
  var wbHoldCtrl = null, wbOffTitle = null;
  function wbParseRev(v) {
    if (typeof v === "number") return isFinite(v) && v > 0 ? v : 0;
    if (typeof v === "string" && /^\d+$/.test(v)) {
      var n = Number(v);
      return isFinite(n) && n > 0 ? n : 0;
    }
    return 0;
  }
  function wbServerInfo() {
    var host = typeof region === "function" ? region("convlive") : (typeof doc !== "undefined" && doc && doc.querySelector ? doc : null);
    var clive = host && host.querySelector ? host.querySelector(".clive[data-wbonly]") : null;
    if (!clive) return null;
    return {
      on: clive.getAttribute("data-wbonly") === "1",
      rev: wbParseRev(clive.getAttribute("data-wbonly-rev"))
    };
  }
  function wbApply(on, live) {
    var b = wbButton();
    if (!b) return;
    var tok = live ? ConvoScroll.captureAnchor() : null;
    b.setAttribute("aria-pressed", on ? "true" : "false");
    // Dynamic tooltip: while ON the button explains the 1.5s hold that turns
    // it off; while OFF it restores the server-rendered title saved at boot.
    if (on) {
      b.setAttribute("title", typeof wsT === "function" ? wsT("js.wbonly.off.title") : "Hold 1.5s to turn off Whiteboard only");
    } else if (wbOffTitle !== null) {
      b.setAttribute("title", wbOffTitle);
    }
    if (wbHoldCtrl) wbHoldCtrl.sync();
    root.toggleAttribute("data-wb-only", on);
    if (!live && typeof swapBoot !== "undefined" && swapBoot) {
      var current = sessionCurrent(), box = entriesBox();
      wsReadPhase(function () {
        if (!current() || box !== entriesBox()) return;
        var snapshot = wbFoldSnapshot(box, region("convlive"));
        wsWritePhase(function () { if (current() && box === entriesBox()) wbFoldSync(snapshot); });
      });
    } else wbFoldSync();
    if (tok) ConvoScroll.restoreAnchor(tok, true);
  }
  function wbSyncFromServer() {
    var info = wbServerInfo();
    if (info === null) return;
    var changed;
    if (info.rev > 0) {
      if (info.rev <= wbLastRev) return;
      wbLastRev = info.rev;
      changed = info.on !== wbLastServer || info.on !== wbOnlyOn();
      wbLastServer = info.on;
      wbConfirmed = info.on;
    } else {
      changed = info.on !== wbLastServer;
      wbLastServer = info.on;
      if (changed) wbConfirmed = info.on;
    }
    if (wbInFlight > 0 || !changed) return;
    wbStore(info.on);
    if (info.on !== wbOnlyOn()) { wbApply(info.on, true); return true; }
  }
  // Optimistic toggle + POST with monotonic-rev reconciliation; prev is the
  // mode as shown before the toggle and anchors the failure revert.
  function wbRequest(on, prev) {
      var seq = ++wbSeq;
      wbStore(on);
      wbApply(on, true);
      if (typeof post !== "function") return;
      wbInFlight++;
      post("whiteboard-only", { whiteboard_only: on }, function (ok, answer) {
        wbInFlight = Math.max(0, wbInFlight - 1);
        var hasAgreed = ok && answer && typeof answer.whiteboard_only === "boolean";
        var rev = hasAgreed ? wbParseRev(answer.whiteboard_only_rev) : 0;
        if (hasAgreed) {
          if (rev > 0) {
            if (rev > wbLastRev) {
              wbLastRev = rev;
              wbLastServer = answer.whiteboard_only;
              wbConfirmed = answer.whiteboard_only;
              wbConfirmedSeq = seq;
            }
          } else if (seq >= wbConfirmedSeq) {
            wbConfirmed = answer.whiteboard_only;
            wbConfirmedSeq = seq;
          }
        }
        if (seq !== wbSeq) {
          if (wbInFlight === 0 && wbLastRev > 0 && wbLastServer !== null && wbLastServer !== wbOnlyOn()) {
            wbStore(wbLastServer);
            wbApply(wbLastServer, true);
          }
          return;
        }
        if (!ok) {
          var revert = wbConfirmed !== null ? wbConfirmed : prev;
          wbStore(revert);
          wbApply(revert, true);
          if (typeof noteWarn === "function") noteWarn(answer || wsT("js.post.unreachable"));
          return;
        }
        if (hasAgreed) {
          var agreed = rev > 0 && wbLastRev > rev && wbLastServer !== null ? wbLastServer : answer.whiteboard_only;
          wbStore(agreed);
          if (agreed !== wbOnlyOn()) wbApply(agreed, true);
        }
      });
  }
  // WsHoldConfirm entry point: held=true completed the 1.5s hold meant to turn
  // the mode OFF, held=false was the plain click meant to turn it ON. The state
  // guard is the mid-hold SSE / multi-tab flip protection: if a sync already
  // flipped the pressed state under the pointer, the completed gesture must
  // never flip it back.
  function wbConfirmToggle(el, held) {
    var on = !held;
    if (wbOnlyOn() === on) return;
    wbRequest(on, !on);
  }
  (function wbInit() {
    var b = wbButton();
    if (!b) return;
    wbOffTitle = b.getAttribute("title");
    // Turning OFF is a 1.5s hold on the shared WsHoldConfirm controller (frame
    // asset order injects hold-confirm.js before this bundle); turning ON stays
    // a single plain click. The controller swallows plain clicks while the
    // button is in hold state and reports both gestures through onConfirm, so
    // no raw click listener may remain beside it (double-toggle risk).
    if (typeof window !== "undefined" && window.WsHoldConfirm && typeof window.WsHoldConfirm.attach === "function") {
      wbHoldCtrl = window.WsHoldConfirm.attach(b, {
        mode: "bar",
        duration: 1500,
        shouldHold: function (el) { return el.getAttribute("aria-pressed") === "true"; },
        onConfirm: wbConfirmToggle,
      });
    } else {
      // Fail closed when the controller is absent: a plain click may still turn
      // the mode ON, but never silently turns it OFF without the hold.
      b.addEventListener("click", function () {
        if (wbOnlyOn()) return;
        wbConfirmToggle(b, false);
      });
    }
    var initialInfo = wbServerInfo();
    wbLastServer = initialInfo ? initialInfo.on : null;
    wbLastRev = initialInfo ? initialInfo.rev : 0;
    wbConfirmed = wbLastServer;
    var initial = wbLastServer;
    if (initial === null) initial = wbStored();
    else wbStore(initial);
    wbApply(initial, false);
    var box = entriesBox();
    if (box && typeof MutationObserver === "function") {
      wbObserver = new MutationObserver(function (records) {
        if (wbOnlyOn() && wbNeedsFoldForMutations(records)) wbScheduleFoldSync();
      });
      wbObserver.observe(box, { childList: true });
      var live = typeof region === "function" ? region("convlive") : null;
      if (live) wbObserver.observe(live, { childList: true, subtree: true });
    }
  })();
  // A swap (dashboard-session-swap.js) brings in a session with its own
  // whiteboard-first state: the toggle (synced in place, so its click
  // listener stays) takes it as a page load would, and the fold watch
  // moves to the new conversation box.
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    if (!wbButton()) return;
    wbSeq++; wbInFlight = 0; wbConfirmedSeq = wbSeq;
    wbCancelScheduledFold();
    wbClusterOpen = Object.create(null);
    if (wbTurnState) wbTurnState = new WeakMap();
    var info = wbServerInfo();
    wbConfirmed = wbLastServer = info ? info.on : null;
    wbLastRev = info ? info.rev : 0;
    var initial = wbLastServer === null ? wbStored() : wbLastServer;
    if (wbLastServer !== null) wbStore(initial);
    wbApply(initial, false);
    var box = entriesBox();
    if (wbObserver) {
      wbObserver.disconnect();
      if (box) wbObserver.observe(box, { childList: true });
      var live = typeof region === "function" ? region("convlive") : null;
      if (live) wbObserver.observe(live, { childList: true, subtree: true });
    }
  });
