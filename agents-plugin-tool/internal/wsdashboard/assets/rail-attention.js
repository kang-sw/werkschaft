  // find is the first node under root that test passes, depth first; with
  // top, only root's own children are tried.
  function find(root, test, top) {
    var kids = (root && root.children) || [];
    for (var i = 0; i < kids.length; i++) {
      if (test(kids[i])) return kids[i];
      var deep = top ? null : find(kids[i], test);
      if (deep) return deep;
    }
    return null;
  }
  function liveRows(box) { return rowsIn(box).filter(function (r) { return !hasClass(r, "ended"); }); }
  function rowOf(root, rid) { return root && rid ? refind(root, { cls: "rs", attr: "data-rid", val: rid }) : null; }

  // keyMove is the keyboard path's op for the session row item (Alt and an
  // arrow): "up" and "down" reorder it past the next live row of its level
  // (its group's top-level rows, or its parent's children), "in" attaches
  // it to the previous top-level row as its last child, and "out" detaches
  // a child, which the route lands right after its old parent when that is
  // in the child's own group, else at the head of its own group (the page
  // promoteSquadLeader builds the existing move op that places an eligible
  // non-leader row before the first live top-level row of its group (slot 0),
  // matching a drag to slot 0. Returns null for ineligible rows, the current
  // leader, or a no-op (already first).
  function promoteSquadLeader(row) {
    if (!row || !hasClass(row, "rs") || hasClass(row, "ended") || hasClass(row, "archived")) return null;
    if (!squadEligible(row) || squadLeader(row)) return null;
    var parent = row.parentNode;
    if (!parent || hasClass(parent, "rkids")) return null;
    var first = (window.WsLabelFolders?.serverRows(parent) || activeTopRows(parent))[0] || null;
    if (!first || first === row) return null;
    var rid = attr(row, "data-rid") || "", firstId = attr(first, "data-rid") || "";
    if (!rid || !firstId || rid === firstId) return null;
    var z = { zone: "before", ref: firstId, op: { op: "move", rid: rid, before: firstId } };
    return z;
  }
  // shows it before that group's first live row). It answers
  // dropZone's { zone, ref, op }, read by dropZone's rules where a place is
  // involved (zone and ref empty when the page has no row to show the
  // detach against: the route still places it), or { refusal } with the
  // route's reason for an op it would refuse (an ended row moves no way,
  // a child or a parent never goes one level deeper, a top-level row has
  // no parent to leave); null when there is no row to move past.
  function keyMove(item, dir) {
    var d = rowFacts(item);
    if (!d.rid) return null;
    if (!d.live) return { refusal: "ended" };
    var rows = liveRows(item.parentNode), i = rows.indexOf(item), t;
    if (dir === "up" || dir === "down") {
      var planner = !d.parent && window.WsLabelFolders?.drag(item, item.parentNode);
      if (planner) return planner.key(dir === "up" ? -1 : 1);
      t = rows[dir === "up" ? i - 1 : i + 1];
      if (!t) return null;
      var tf = rowFacts(t);
      tf.first = "";
      return dropZone(d, tf, dir === "up" ? 0 : 1);
    }
    if (dir === "in") {
      if (d.parent || d.kids) return { refusal: "depth" };
      t = rows[i - 1];
      return t ? dropZone(d, rowFacts(t), 0.5) : null;
    }
    if (dir !== "out") return null;
    if (!d.parent) return { refusal: "toplevel" };
    var op = { op: "detach", rid: d.rid }, p = rowOf(up(item, "rws"), d.parent);
    if (p && rowGroup(p) === d.group) return { zone: "after", ref: d.parent, op: op };
    var home = liveRows(homeRows(item)), first = home[0];
    if (first) return { zone: "before", ref: attr(first, "data-rid") || "", op: op };
    return { zone: "", ref: "", op: op };
  }
  // underRows is where the context menu's "move under" can put the session
  // row item: { rows, refusal }, rows every row of its workspace whose
  // middle would take it as a child (dropZone; its own parent aside) in
  // the rail's order, refusal the route's reason when none can (an ended
  // row, or a parent, which never becomes a child), else "".
  function underRows(item) {
    var d = rowFacts(item), out = [];
    if (!d.live) return { rows: out, refusal: "ended" };
    if (d.kids) return { rows: out, refusal: "depth" };
    (function walk(n) {
      var kids = (n && n.children) || [];
      for (var i = 0; i < kids.length; i++) {
        var k = kids[i];
        if (hasClass(k, "rs")) {
          var z = k !== item ? dropZone(d, rowFacts(k), 0.5) : null;
          if (z && z.zone === "child" && z.ref !== d.parent) out.push(k);
        } else walk(k);
      }
    })(up(item, "rws"));
    return { rows: out, refusal: "" };
  }

  // itemKey names a dragged item, a session row by reply-id or a workspace
  // section by path, so refind can find the node a swap put in its place.
  function itemKey(el) {
    var ws = hasClass(el, "rws"), wt = hasClass(el, "rwt"), attr = ws ? "data-ws" : wt ? "data-g" : "data-rid";
    var key = { cls: ws ? "rws" : wt ? "rwt" : "rs", attr: attr, val: el.getAttribute(attr) || "" };
    if (wt) key.ws = (up(el, "rws") || el).getAttribute("data-ws") || "";
    return key;
  }
  // refind is the element under box that key names, or null.
  function refind(box, key) {
    var kids = box.children || [];
    for (var i = 0; i < kids.length; i++) {
      var k = kids[i];
      if (hasClass(k, key.cls) && k.getAttribute(key.attr) === key.val &&
          (key.ws === undefined || attr(up(k, "rws"), "data-ws") === key.ws)) return k;
      var deep = refind(k, key);
      if (deep) return deep;
    }
    return null;
  }

  // swapGate holds the rail's swaps while busy() reports a press, a drag,
  // or an open rename on it, since a swap replaces every row node: offer(s)
  // reports whether it held s (the latest offer replaces an earlier one),
  // release() hands the held swap back once busy() clears (null while busy
  // or with none held), and forget() drops it (its hash turned current).
  function swapGate(busy) {
    var held = null;
    return {
      offer: function (s) {
        if (!busy()) return false;
        held = s;
        return true;
      },
      release: function () {
        if (busy() || !held) return null;
        var s = held;
        held = null;
        return s;
      },
      retain: function (matches) { if (held && !matches(held.html)) held = null; },
      forget: function () { held = null; }
    };
  }

  // markCurrent marks the row of the viewed session rid among rows: the
  // .cur class and aria-current on its link; any other row loses both.
  function markCurrent(rows, rid) {
    rows.forEach(function (r) {
      var cur = r.getAttribute("data-rid") === rid, a = r.querySelector(".rl");
      if (cur) r.classList.add("cur"); else r.classList.remove("cur");
      if (a) { if (cur) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current"); }
    });
  }

  // rowAsks is a row's unheld open board question IDs (data-unheld-asks; an
  // empty value means none), raw data-asks only when an older server omits
  // that attribute, or null when it renders neither.
  function rowAsks(row) {
    var raw = row.getAttribute("data-unheld-asks");
    if (raw === null) raw = row.getAttribute("data-asks");
    return raw === null ? null : new Set(raw.trim().split(/\s+/).filter(Boolean));
  }

  // attention is tab-memory only, independent of the persistent question
  // dot. First observations (and long-disconnect full rails) baseline
  // silently. Replaced or reordered rows preserve their pause-aware animation
  // phase via negative CSS animation-delay (--attn-t during the 1.14s flash
  // intro, --attn-breathe-delay after) and never replay a finished flash.
  // Absent rows stay in seen for ATTN_ABSENT_GRACE_MS (30s) so a transient
  // drop across a daemon restart neither false-triggers nor drops new asks.
  // flashDone drops .attn-flash once its three flashes end. Left on, the
  // delayed breathe overlaps the flash on the same opacity, the browser
  // refuses to composite it, and the long-lived pulse repaints the gradient on
  // the main thread each frame. Without the class the breathe starts alone
  // from the opacity the flash ended on, so the hand-over stays seamless.
  var ATTN_FLASH_MS = 1140;
  var ATTN_BREATHE_MS = 1000;
  var ATTN_ABSENT_GRACE_MS = 30000;
  function attnSec(ms) {
    var s = Math.round(ms) / 1000;
    return (s === 0 ? 0 : s) + "s";
  }
  function setAttnProp(row, name, value) {
    if (!row || !row.style) return;
    if (value === null || value === "") {
      if (row.style.removeProperty) row.style.removeProperty(name);
      else delete row.style[name];
    } else if (row.style.setProperty) {
      row.style.setProperty(name, value);
    } else {
      row.style[name] = value;
    }
  }
  function clearFlashListener(row) {
    if (!row || !row.wsAttnFlashEnd) return;
    if (row.removeEventListener) row.removeEventListener("animationend", row.wsAttnFlashEnd);
    row.wsAttnFlashEnd = null;
  }
  function flashDone(row, entry) {
    clearFlashListener(row);
    if (!row.addEventListener) return;
    function done(e) {
      if (e.animationName !== "attn-flash" && e.animationName !== "attn-flash-ring") return;
      clearFlashListener(row);
      row.classList.remove("attn-flash");
      setAttnProp(row, "--attn-t", null);
      if (entry) entry.flashDone = true;
    }
    row.wsAttnFlashEnd = done;
    row.addEventListener("animationend", done);
  }
  function attention(opts) {
    var nowFn = typeof opts === "function" ? opts : (opts && typeof opts.now === "function" ? opts.now : Date.now);
    var paused = !!(opts && typeof opts === "object" && opts.paused);
    var pausedAt = paused ? nowFn() : null;
    var pausedTotal = 0;
    var seen = Object.create(null);
    var asks = rowAsks;
    function activeNow() {
      var t = nowFn();
      return t - pausedTotal - (paused ? Math.max(0, t - pausedAt) : 0);
    }
    function setPaused(next) {
      next = !!next;
      if (next === paused) return;
      var t = nowFn();
      if (next) {
        paused = true;
        pausedAt = t;
      } else {
        pausedTotal += Math.max(0, t - pausedAt);
        paused = false;
        pausedAt = null;
      }
    }
    function observe(rows, rid, baseline) {
      var now = nowFn();
      var present = Object.create(null);
      rows.forEach(function (row) {
        var id = row.getAttribute("data-rid"), ids = asks(row), prev = seen[id];
        if (prev && prev.missingSince !== null && prev.missingSince !== undefined && now - prev.missingSince > ATTN_ABSENT_GRACE_MS) {
          delete seen[id];
          prev = null;
        }
        if (!ids) { delete seen[id]; return; } // Old server: neither baseline nor flag.
        present[id] = true;
        var fresh = !baseline && !!prev && !prev.flagged && id !== rid && Array.from(ids).some(function (n) { return !prev.asks.has(n); });
        var flagged = id !== rid && (fresh || !!(prev && prev.flagged));
        var flash = flagged && (fresh || !!(prev && prev.flash));
        var startedAt = flagged ? (fresh ? null : (prev && prev.startedAt !== undefined ? prev.startedAt : null)) : null;
        var flashFinished = flagged && !fresh && !!(prev && prev.flashDone);
        seen[id] = {
          asks: ids,
          flagged: flagged,
          flash: flash,
          startedAt: startedAt,
          flashDone: flashFinished,
          missingSince: null
        };
      });
      Object.keys(seen).forEach(function (id) {
        if (present[id]) return;
        var entry = seen[id];
        if (entry.missingSince === null || entry.missingSince === undefined) entry.missingSince = now;
        else if (now - entry.missingSince > ATTN_ABSENT_GRACE_MS) delete seen[id];
      });
    }
    function mark(rows, rid, hint) {
      var now = nowFn(), actNow = activeNow();
      rows.forEach(function (row) {
        var id = row.getAttribute("data-rid"), ids = asks(row), prev = seen[id];
        if (prev && prev.missingSince !== null && prev.missingSince !== undefined && now - prev.missingSince > ATTN_ABSENT_GRACE_MS) {
          delete seen[id];
          prev = null;
        }
        if (!ids) { delete seen[id]; prev = null; }
        else if (!prev) prev = seen[id] = { asks: ids, flagged: false, flash: false, startedAt: null, flashDone: false, missingSince: null };
        else prev.missingSince = null;
        if (prev && id === rid) { prev.flagged = false; prev.flash = false; prev.startedAt = null; prev.flashDone = false; }
        var on = !!prev && prev.flagged, link = row.querySelector(".rl");
        var hadAttn = row.classList.contains("attn");
        var resync = !!row.wsAttnResync;
        if (resync) row.wsAttnResync = false;
        if (!on) {
          clearFlashListener(row);
          row.classList.remove("attn-flash");
          row.classList.remove("attn");
          setAttnProp(row, "--attn-t", null);
          setAttnProp(row, "--attn-breathe-delay", null);
        } else if (prev.flash) {
          prev.flash = false;
          prev.flashDone = false;
          prev.startedAt = actNow;
          setAttnProp(row, "--attn-t", null);
          setAttnProp(row, "--attn-breathe-delay", null);
          row.classList.add("attn");
          row.classList.add("attn-flash");
          flashDone(row, prev);
        } else if (!hadAttn || resync) {
          if (prev.startedAt === null || prev.startedAt === undefined) prev.startedAt = actNow;
          var elapsed = Math.max(0, actNow - prev.startedAt);
          row.classList.add("attn");
          if (!prev.flashDone && elapsed < ATTN_FLASH_MS) {
            setAttnProp(row, "--attn-breathe-delay", null);
            setAttnProp(row, "--attn-t", attnSec(elapsed));
            row.classList.add("attn-flash");
            flashDone(row, prev);
          } else {
            prev.flashDone = true;
            clearFlashListener(row);
            row.classList.remove("attn-flash");
            setAttnProp(row, "--attn-t", null);
            var phase = Math.max(0, elapsed - ATTN_FLASH_MS) % ATTN_BREATHE_MS;
            setAttnProp(row, "--attn-breathe-delay", attnSec(-phase));
          }
        }
        if (link) { if (on) link.setAttribute("title", hint); else link.removeAttribute("title"); }
      });
    }
    return {
      observe: observe,
      mark: mark,
      setPaused: setPaused,
      sync: function (rows, rid, hint) { observe(rows, rid); mark(rows, rid, hint); }
    };
  }

  // state is the rail's stored sets over store, as marks reads them: the
  // collapsed workspaces, worktrees and parents, and ended folds left open.
  // The rows' order and stars come rendered from the daemon's layout.
  function state(store) {
    return { collapsed: collapsed(store), kids: kidsCollapsed(store), ended: endedOpen(store), wtcol: wtCollapsed(store) };
  }
  // marks applies the stored marks (s, state) to the rendered rail region
  // r: marks the viewed session's row (rid), collapses the collapsed
  // workspaces, worktrees and parents. The page runs it after every rail
  // swap; the iframe shell runs it as soon as the rail is parsed, before the
  // first paint. (The archived and ended lists open as a popup, not here.)
  function marks(r, s, rid) {
    function all(sel) { return Array.prototype.slice.call(r.querySelectorAll(sel)); }
    markCurrent(all(".rs"), rid);
    all(".rws").forEach(function (ws) {
      var col = s.collapsed.has(ws.getAttribute("data-ws") || ""), tog = ws.querySelector(".wstog");
      if (col) ws.classList.add("col"); else ws.classList.remove("col");
      if (tog) tog.setAttribute("aria-expanded", String(!col));
    });
    all(".kidtog").forEach(function (tog) {
      var row = tog.closest(".rs"), col = !!row && s.kids.has(row.getAttribute("data-rid") || "");
      if (row) { if (col) row.classList.add("kcol"); else row.classList.remove("kcol"); }
      tog.setAttribute("aria-expanded", String(!col));
    });
    all(".wthd-tog").forEach(function (tog) {
      var rwt = tog.closest(".rwt"), col = !!rwt && !!s.wtcol && s.wtcol.has(rwt.getAttribute("data-g") || "");
      if (rwt) { rwt.classList.toggle("wtcol", col); if (!col) rwt.classList.remove("wtcur"); }
      tog.setAttribute("aria-expanded", String(!col));
      var label = tog.getAttribute(col ? "data-label-col" : "data-label-exp");
      if (label) { tog.setAttribute("title", label); tog.setAttribute("aria-label", label); }
    });
    all(".rwt.wtcol").forEach(function (wt) {
      if (!wt.querySelector(":scope > .wthd > .wthd-tog")) { wt.classList.remove("wtcol"); wt.classList.remove("wtcur"); }
    });
    wtRollup(r);
  }

  // Folder folds supply their exact ownership rows. Worktree folds still
  // summarize the entire live section, independent of folder visibility.
  function wtRollup(r, folder, members) {
    if (folder) return summarize(folder, members, ":scope > .wt-rollup");
    Array.prototype.forEach.call(r.querySelectorAll(".rwt.wtcur"), function (wt) {
      if (!hasClass(wt, "wtcol")) wt.classList.remove("wtcur");
    });
    Array.prototype.forEach.call(r.querySelectorAll(".rwt.wtcol"), function (wt) {
      var box = wt.querySelector(":scope > .rsessions"), rows = rowsIn(box);
      Array.prototype.forEach.call(box ? box.children : [], function (child) {
        if (hasClass(child, "rkids")) rows = rows.concat(rowsIn(child));
      });
      summarize(wt, rows, ":scope > .wthd > .wt-rollup");
    });
    function summarize(wt, rows, selector) {
      var attn = false, working = false, sub = 0, exec = 0, userExec = 0, cron = 0, cur = false, svg = null, execSVG = null, userExecSVG = null, cronSVG = null, asks = 0, askSVG = null;
      // Listed runner descendants are already included in their ancestor badge.
      var covered = new Set();
      rows.forEach(function (row) {
        var badge = row.querySelector(".ebn");
        if (badge) (badge.getAttribute("data-exec-descendants") || "").split(/\s+/).forEach(function (id) { if (id) covered.add(id); });
      });
      rows.forEach(function (row) {
        attn = attn || !!row.querySelector(".qbn") || hasClass(row, "attn") || row.hasAttribute("data-ap");
        working = working || !!row.querySelector(".hbr");
        cur = cur || hasClass(row, "cur");
        var q = row.querySelector(".qbn .d-qbn-sub");
        asks += q ? parseInt(q.textContent.replace(/[^0-9]/g, ""), 10) || 0 : 0;
        if (!askSVG) askSVG = row.querySelector(".qbn svg");
        var n = row.querySelector(".sbn .d-sbn-sub");
        sub += n ? parseInt(n.textContent.replace(/[^0-9]/g, ""), 10) || 0 : 0;
        if (!svg) svg = row.querySelector(".sbn svg");
        var e = row.querySelector(".ebn");
        exec += e && !covered.has(row.getAttribute("data-rid")) ? parseInt(e.getAttribute("data-bgexec"), 10) || 0 : 0;
        if (!execSVG) execSVG = row.querySelector(".ebn svg");
        var u = row.querySelector(".ubn");
        userExec += u ? parseInt(u.getAttribute("data-userexec"), 10) || 0 : 0;
        if (!userExecSVG) userExecSVG = row.querySelector(".ubn svg");
        var c = row.querySelector(".cbn");
        cron += c ? parseInt(c.getAttribute("data-cron"), 10) || 0 : 0;
        if (c && !cronSVG) cronSVG = c.querySelector("svg");
      });
      wt.classList.toggle("wtcur", cur);
      var slot = wt.querySelector(selector);
      if (!slot) return;
      // The shell's pre-paint marks runs before i18n loads; translator
      // readiness is part of the cache key so labels fill in once it does.
      var i18n = (typeof window.wsT === "function" ? "t" : "") + (typeof window.wsTn === "function" ? "n" : "");
      var sig = [rows.length, attn, working, sub, exec, userExec, cron, asks, i18n].join("|");
      if (slot.getAttribute("data-sig") === sig) return;
      var doc = slot.ownerDocument;
      slot.textContent = "";
      function add(tag, cls, text) {
        var el = doc.createElement(tag); el.className = cls;
        if (text !== undefined) el.textContent = text;
        slot.appendChild(el); return el;
      }
      add("span", "wt-rollup-cnt", String(rows.length));
      if (working && !attn && sub === 0) {
        var run = add("i", "wt-rollup-run");
        if (typeof window.wsT === "function") run.title = window.wsT("js.rail.wt.working");
      }
      if (attn) {
        var dot = add("i", "wt-rollup-dot");
        if (typeof window.wsT === "function") dot.title = window.wsT("js.rail.wt.attention");
      }
      if (sub > 0) {
        var badge = add("span", "wt-rollup-sbn");
        if (svg) badge.appendChild(svg.cloneNode(true));
        badge.appendChild(doc.createTextNode(String(sub)));
        if (typeof window.wsTn === "function") badge.title = window.wsTn("js.rail.wt.subagents", sub);
      }
      if (exec > 0) {
        var execBadge = add("span", "wt-rollup-ebn");
        if (execSVG) execBadge.appendChild(execSVG.cloneNode(true));
        execBadge.appendChild(doc.createTextNode("×" + exec));
        if (typeof window.wsT === "function") execBadge.title = window.wsT("js.rail.exec.count", exec);
      }
      if (userExec > 0) {
        var userExecBadge = add("span", "wt-rollup-ubn");
        if (userExecSVG) userExecBadge.appendChild(userExecSVG.cloneNode(true));
        userExecBadge.appendChild(doc.createTextNode("×" + userExec));
        if (typeof window.wsT === "function") {
          var userExecLabel = window.wsT("js.rail.userexec.count", userExec);
          userExecBadge.title = userExecLabel;
          if (typeof userExecBadge.setAttribute === "function") userExecBadge.setAttribute("aria-label", userExecLabel);
        }
      }
      if (cron > 0) {
        var cronBadge = add("span", "wt-rollup-cbn");
        if (cronSVG) cronBadge.appendChild(cronSVG.cloneNode(true));
        cronBadge.appendChild(doc.createTextNode("×" + cron));
        if (typeof window.wsT === "function") {
          var cronLabel = window.wsT("js.rail.cron.count", cron);
          cronBadge.title = cronLabel;
          if (typeof cronBadge.setAttribute === "function") cronBadge.setAttribute("aria-label", cronLabel);
        }
      }
      if (asks > 0) {
        var askBadge = add("span", "wt-rollup-qbn");
        if (askSVG) askBadge.appendChild(askSVG.cloneNode(true));
        askBadge.appendChild(doc.createTextNode("×" + asks));
        if (typeof window.wsTn === "function") askBadge.title = window.wsTn("js.rail.questions", asks);
      }
      if (typeof window.wsTn === "function") {
        var label = window.wsTn("js.rail.wt.hidden", rows.length);
        slot.setAttribute("title", label); slot.setAttribute("aria-label", label); slot.setAttribute("role", "img");
      }
      slot.setAttribute("data-sig", sig);
    }
  }
  // A group's header has two lifecycle buttons, archived
  // ("arch") and ended ("del"). Each opens a floating popup (dashboard-rail-
  // popovers.js, rpFoldMake) that lists the half's rows, copied from the
  // server-rendered .rended source beside the row; the source itself never
  // shows. foldMatch is the popup's filter: every blank-separated word of
  // query, lowercased, must occur in hay (a row's reply-id, harness, and
  // text); an empty query matches all.
  function foldMatch(hay, query) {
    var h = String(hay || "").toLowerCase(), words = String(query || "").toLowerCase().split(/\s+/);
    for (var i = 0; i < words.length; i++) if (words[i] && h.indexOf(words[i]) < 0) return false;
    return true;
  }
  // foldSource is the hidden .rended list of kind k ("arch" or "del") that
  // header f's group rendered in its active rows box, or null when it has none.
  function foldSource(f, k) {
    var box = activeRowsBox(f);
    if (box) {
      window.WsRail.restoreSources(box, "rended", k);
      if (typeof window.wsFmtTimes === "function") window.wsFmtTimes(box);
    }
    var sibs = box ? Array.prototype.slice.call(box.children) : [];
    for (var i = 0; i < sibs.length; i++) if (sibs[i].classList.contains("rended") && sibs[i].getAttribute("data-k") === k) return sibs[i];
    return null;
  }

