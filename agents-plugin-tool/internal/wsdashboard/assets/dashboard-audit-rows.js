  // --- audit view phase 2 controller; pure helpers live in dashboard-audit-plan.js ---
  // Controller active only in a session dashboard with #convo and WsAudit.
  if (typeof doc !== "undefined" && typeof window !== "undefined" && $("convo") && window.WsAudit) {
    var auRowsRid = root.getAttribute("data-rid") || (typeof rid !== "undefined" ? rid : "") || "";
    var auEventsById = Object.create(null);
    var auCoveredSince = "";
    var auOpenBelowDone = false;
    var auUnboundedDone = false;
    // auLatestPosition is the cursor_position an incomplete page returned with
    // auLatestAfter; every other source of that cursor clears it.
    var auLatestAfter = "", auLatestPosition = "";
    var auReset410Done = false;
    var auFetchQueue = Promise.resolve();
    var auEpoch = 0;
    var auFailedJobs = [];
    var auFocusedAuditEl = null;

    function auConvo() { return $("convo"); }
    function auEntriesContainer() {
      var r = typeof region === "function" ? region("entries") : doc.getElementById("r-entries");
      return r ? r.querySelector(".centries") : null;
    }

    function auFirstDataEntryAt(box) {
      if (!box) return "";
      for (var c = box.firstElementChild; c; c = c.nextElementSibling) {
        if (c.hasAttribute("data-entry")) {
          var at = c.getAttribute("data-at");
          if (at) return at;
        }
      }
      return "";
    }

    function auRenderedEntries(box) {
      var list = [];
      for (var c = box.firstElementChild; c; c = c.nextElementSibling) {
        var key = c.getAttribute("data-entry");
        if (!key && c.classList.contains("apanswered")) key = "approval:" + c.getAttribute("data-approval-id");
        if (!key || c.hasAttribute("hidden")) continue;
        var turnFooter = c.getAttribute("data-conv-turn") === "1" && c.hasAttribute("data-turn-at") ? c : null;
        var footer = c.classList.contains("turnline") ? c : (turnFooter || c.querySelector(".turnline"));
        var at = (turnFooter && turnFooter.getAttribute("data-turn-at")) || c.getAttribute("data-at") || "";
        var ent = { el: c, key: key, at: at, turnStart: footer ? c.getAttribute("data-turn-start") || "" : "", turn: !!footer, footer: footer };
        if (!footer && c.matches(".msg, .user-batch, .reply-batch, .mailline, .mail-block, .mail-notification, .exec-notice, .wbeffects, .boundary-badge, .apanswered, .cardref, .cmdrun, .uiline, .input-record")) ent.source = c;
        if (c.matches(".au-tools, .toolsline")) {
          var rows = Array.from(c.querySelectorAll(".au-row"));
          if (!rows.length) rows = Array.from(c.querySelectorAll(".brows .brow:not(.more)"));
          if (!rows.length) rows = [c.firstElementChild || c];
          ent.tools = rows.map(function (row, i) {
            return { el: row, call: row.getAttribute("data-call"), key: key + ":" + i };
          });
        }
        list.push(ent);
      }
      return list;
    }

    function auRenderedCallMap(box) {
      var map = Object.create(null);
      var rows = box.querySelectorAll(".au-row[data-call]");
      for (var i = 0; i < rows.length; i++) map[rows[i].getAttribute("data-call")] = rows[i];
      return map;
    }

    function auDirectItems(el) {
      for (var c = el.firstElementChild; c; c = c.nextElementSibling) {
        if (c.classList.contains("conv-audit-items")) return c;
      }
      return null;
    }

    function auRenderedOwners(convo) {
      return Array.from(convo.querySelectorAll("[data-audit-owner]")).map(function (el) {
        var at = auParseRFC3339Ns(el.getAttribute("data-at"));
        var kind = el.getAttribute("data-audit-owner"), ms = Number(el.getAttribute("data-at-ms"));
        if (!at && ms && kind === "compaction") at = { ms: ms, ns: 0 };
        return { el: el, kind: kind, at: at, call: el.getAttribute("data-approval-call"), failed: el.classList.contains("fail") };
      });
    }

    function auText(parent, tag, cls, value) {
      var el = doc.createElement(tag);
      el.className = cls;
      el.textContent = value || "";
      parent.appendChild(el);
      return el;
    }

    function auTime(parent, at, cls) {
      var time = auText(parent, "time", cls == null ? "row-time" : cls);
      var parsed = auParseRFC3339Ns(at);
      if (!parsed) return;
      time.setAttribute("datetime", at);
      time.setAttribute("data-ms", parsed.ms);
      if (typeof fmtTimes === "function") fmtTimes(parent);
    }

    function auBuildRowNode(ev) {
      var el = doc.createElement("div");
      el.className = "au-hid conv-row au-kind-" + ev.kind + (ev.kind === "compaction" && ev.estimated ? " au-estimated" : "");
      el.setAttribute("data-event-id", ev.id);
      el.setAttribute("data-kind", ev.kind);
      if (ev.at) el.setAttribute("data-at", ev.at);
      if (ev.call_id) el.setAttribute("data-call-ref", ev.call_id);
      el.tabIndex = 0;
      el.setAttribute("role", "button");
      var icon = auText(el, "span", "row-icon au-event-icon");
      icon.setAttribute("aria-hidden", "true");
      var icons = { system: "gear", thinking: "chat", hook: "wrench", system_reminder: "clock", compaction: "archive", subagent: "agents" };
      icon.innerHTML = '<svg class="i"><use href="#i-' + (icons[ev.kind] || "ticket") + '"></use></svg>';
      var content = auText(el, "span", "row-content trace-content");
      auText(content, "span", "au-hbadge row-name", auHiddenKindLabel(ev.kind));
      if (ev.kind === "compaction" && ev.estimated) {
        var est = auText(content, "span", "au-est-badge", wsT("js.audit.compaction.estimated"));
        est.title = wsT("js.audit.compaction.estimated.note");
      }
      var preview = auFormatHiddenPreview(ev, window.WsAudit.fmtBytes);
      var pv = auText(content, "span", "au-pv", preview);
      if (preview) pv.title = preview;
      // Right column mirrors tool/mail rows (time + empty .au-tok spacer) so the
      // timestamp shares their axis; the column exists even without ev.at.
      var right = doc.createElement("span"), tok = doc.createElement("span");
      right.className = "row-time au-right";
      tok.className = "au-tok";
      auTime(right, ev.at, "");
      right.appendChild(tok);
      el.appendChild(right);
      return el;
    }

    function auBuildSessionStart(ev) {
      var el = doc.createElement("details");
      el.className = "sysline boundary-badge au-sysrow";
      var sum = auText(el, "summary", "");
      var icon = auText(sum, "span", "row-icon");
      icon.innerHTML = '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="currentColor" d="M5 3v10l8-5z"/></svg>';
      var text = wsT("js.audit.sysrow.start"), size = ev.out_bytes || ev.in_bytes;
      auText(sum, "span", "au-sysrow-lbl", size ? text + " · " + window.WsAudit.fmtBytes(size) : text);
      auTime(sum, ev.at);
      auText(el, "div", "conv-audit-items");
      return el;
    }

    var auReconcileQueued = false, auReconcileRaf = 0, auReconcileTimer = 0;

    function auCancelScheduledReconcile() {
      auReconcileQueued = false;
      if (auReconcileRaf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(auReconcileRaf);
      auReconcileRaf = 0;
      if (auReconcileTimer && typeof clearTimeout === "function") clearTimeout(auReconcileTimer);
      auReconcileTimer = 0;
    }

    function auFlushScheduledReconcile() {
      if (!auReconcileQueued) return;
      auCancelScheduledReconcile();
      auReconcileRows();
    }

    function auHidden() {
      return (typeof docHidden === "function" ? docHidden() : !!(doc && doc.hidden)) || (typeof shHidden !== "undefined" && !!shHidden);
    }

    function auScheduleReconcile() {
      if (auBootReady === false) return;
      if (auReconcileQueued) return;
      auReconcileQueued = true;
      if (!auHidden() && typeof requestAnimationFrame === "function") {
        auReconcileRaf = requestAnimationFrame(auFlushScheduledReconcile);
      } else if (typeof setTimeout === "function") {
        auReconcileTimer = setTimeout(auFlushScheduledReconcile, 0);
      } else {
        Promise.resolve().then(auFlushScheduledReconcile);
      }
    }

    // A returning page can owe hundreds of rows at once. A visible pass builds
    // at most AU_ROW_BUDGET new nodes; the events left over are placed by the
    // next frame's pass (rows already built stay where they are).
    var AU_ROW_BUDGET = 120;

    function auYield() {
      return new Promise(function (resolve) {
        var done = false, timer = 0;
        function go() { if (done) return; done = true; if (timer) clearTimeout(timer); resolve(); }
        if (typeof setTimeout !== "function") go();
        else if (!auHidden() && typeof requestAnimationFrame === "function") { requestAnimationFrame(go); timer = setTimeout(go, 64); }
        else setTimeout(go, 0);
      });
    }

    var auNewAgents = new WeakSet();
    function auReconcileRows() {
      auCancelScheduledReconcile();
      var box = auEntriesContainer();
      if (!box) return;
      var convo = auConvo(), tok = typeof ConvoScroll === "object" ? ConvoScroll.captureAnchor() : null, changed = false;
      var budget = auHidden() ? Infinity : AU_ROW_BUDGET, built = 0, deferred = false;
      var entries = auRenderedEntries(box);
      var callMap = auRenderedCallMap(convo);
      var owners = auRenderedOwners(convo);
      var allEvents = Object.keys(auEventsById).map(function (id) { return auEventsById[id]; });
      var plan = auInterleavePlan(entries, allEvents, callMap, owners);
      var existing = new Map(), placements = new Map(), agents = [];
      Array.from(convo.querySelectorAll("[data-au-row-key]")).forEach(function (el) {
        existing.set(el.getAttribute("data-au-row-key"), el);
      });
      function node(key, build) {
        var el = existing.get(key);
        if (el) existing.delete(key);
        else if (built >= budget) { deferred = true; return null; }
        else {
          el = build();
          built++;
          el.setAttribute("data-au-row-key", key);
        }
        return el;
      }
      function place(parent, el, before) {
        if (!parent || !el) return;
        if (!placements.has(parent)) placements.set(parent, []);
        placements.get(parent).push({ el: el, before: before || null });
      }
      function placeEvent(parent, ev, before) {
        if (parent) place(parent, node("event:" + ev.id, function () { var row = auBuildRowNode(ev); if (auNewAgents.delete(ev)) agents.push(row); return row; }), before);
      }
      plan.boundaryItems.forEach(function (events, owner) {
        var body = auDirectItems(owner);
        events.forEach(function (ev) { placeEvent(body, ev); });
      });
      owners.forEach(function (owner) {
        if (owner.kind !== "compaction") return;
        var evs = plan.boundaryItems.get(owner.el);
        var primary = auSelectCompactionPrimaryEvent(evs);
        var primaryId = primary ? primary.id : "";
        if (primaryId) {
          if (owner.el.getAttribute("data-audit-event-id") !== primaryId) {
            owner.el.setAttribute("data-audit-event-id", primaryId);
            changed = true;
          }
        } else if (owner.el.hasAttribute("data-audit-event-id")) {
          owner.el.removeAttribute("data-audit-event-id");
          changed = true;
        }
        var sum = owner.el.querySelector("summary");
        if (!sum) return;
        var est = !!(evs && evs.some(function (ev) { return ev.kind === "compaction" && ev.estimated; }));
        var cur = sum.querySelector(".au-est-badge");
        if (est) {
          if (!cur) {
            var badge = doc.createElement("span");
            badge.className = "au-est-badge";
            badge.textContent = wsT("js.audit.compaction.estimated");
            badge.title = wsT("js.audit.compaction.estimated.note");
            var timeEl = sum.querySelector("time");
            sum.insertBefore(badge, timeEl || null);
            changed = true;
          }
        } else if (cur && cur.parentNode) {
          cur.parentNode.removeChild(cur);
          changed = true;
        }
      });
      Object.keys(plan.attached).forEach(function (call) {
        var row = callMap[call];
        var detail = row.closest(".au-call-details");
        var body = detail ? auDirectItems(detail) : row.parentNode;
        // Anchor past rows an earlier pass attached, or each pass re-inserts them.
        var anchor = detail ? null : row.nextElementSibling;
        while (anchor && /^event:/.test(anchor.getAttribute("data-au-row-key") || "")) anchor = anchor.nextElementSibling;
        plan.attached[call].forEach(function (ev) { placeEvent(body, ev, anchor); });
      });
      // Newest turns first: under a bottom-pinned view they are the visible ones.
      Array.from(plan.turns).reverse().forEach(function (pair) {
        var items = pair[1], footer = pair[0];
        var counts = footer.querySelector(".turn-audit-counts");
        if (counts) {
          var label = auTurnLabel(items);
          if (counts.textContent !== label) { counts.textContent = label; changed = true; }
          var hide = !label;
          if (counts.hidden !== hide) { counts.hidden = hide; changed = true; }
        }
        var body = auDirectItems(footer);
        if (!body) return;
        items.forEach(function (item) {
          if (item.event) placeEvent(body, item.event);
        });
      });
      plan.standalone.forEach(function (item) {
        var ev = item.event, before = entries[item.beforeIndex] && entries[item.beforeIndex].el;
        if (item.sysStart) {
          var start = node("start:" + ev.id, function () { return auBuildSessionStart(ev); });
          if (!start) return;
          placeEvent(auDirectItems(start), ev);
          place(box, start, before);
        } else placeEvent(box, ev, before);
      });
      existing.forEach(function (el) {
        if (el.parentNode) { el.parentNode.removeChild(el); changed = true; }
      });
      placements.forEach(function (list, parent) {
        var next = null, lastBefore = null;
        for (var i = list.length - 1; i >= 0; i--) {
          var item = list[i], el = item.el;
          if (i === list.length - 1 || item.before !== lastBefore) next = item.before;
          if (el.parentNode !== parent || el.nextElementSibling !== next) {
            parent.insertBefore(el, next);
            changed = true;
          }
          next = el;
          lastBefore = item.before;
        }
      });
      Array.from(convo.querySelectorAll(".boundary-badge")).forEach(function (badge) {
        var items = auDirectItems(badge);
        if (items && items.firstElementChild) {
          if (!badge.hasAttribute("data-has-audit")) badge.setAttribute("data-has-audit", "");
        } else if (badge.hasAttribute("data-has-audit")) {
          badge.removeAttribute("data-has-audit");
        }
      });
      plan.turns.forEach(function (items, footer) {
        if (!footer || !footer.hasAttribute) return;
        var body = auDirectItems(footer);
        if (body && body.firstElementChild) {
          if (!footer.hasAttribute("data-has-audit")) footer.setAttribute("data-has-audit", "");
        } else if (footer.hasAttribute("data-has-audit")) {
          footer.removeAttribute("data-has-audit");
        }
      });
      owners.forEach(function (owner) {
        if (!owner || !owner.el || owner.kind !== "subagent" || !owner.el.hasAttribute) return;
        var body = auDirectItems(owner.el);
        if (body && body.firstElementChild) {
          if (!owner.el.hasAttribute("data-has-audit")) owner.el.setAttribute("data-has-audit", "");
        } else if (owner.el.hasAttribute("data-has-audit")) {
          owner.el.removeAttribute("data-has-audit");
        }
      });
      if (typeof syncPairedToolRows === "function") syncPairedToolRows(box);
      if (tok && changed) ConvoScroll.restoreAnchor(tok);
      if (agents.length && typeof convMotionEngine !== "undefined" && convMotionEngine) convMotionEngine.syncEntries(agents, true);
      if (window.WsAudit.syncSelection) window.WsAudit.syncSelection();
      auSyncOpenConvPop();
      if (deferred) auScheduleReconcile();
    }

    function auStoreEvents(list) {
      if (!Array.isArray(list) || !list.length) return false;
      var changed = false;
      for (var i = 0; i < list.length; i++) {
        var ev = list[i];
        if (!ev || !ev.id || (!auIsHiddenAuditKind(ev.kind) && ev.kind !== "tool_call")) continue;
        auEventsById[ev.id] = ev;
        changed = true;
      }
      return changed;
    }

    function auBuildEventsURL(opts) {
      var qs = ["n=" + AU_EVENT_PAGE_LIMIT];
      if (opts.since) qs.push("since=" + encodeURIComponent(opts.since));
      if (opts.until) qs.push("until=" + encodeURIComponent(opts.until));
      if (opts.before) qs.push("before=" + encodeURIComponent(opts.before));
      if (opts.after) qs.push("after=" + encodeURIComponent(opts.after));
      if (opts.position) qs.push("cursor_position=" + encodeURIComponent(opts.position));
      return "/s/" + encodeURIComponent(auRowsRid) + "/audit/events?" + qs.join("&");
    }

    // since <= at < until, newest page first, bounded: a capped result is ok
    // with capped=true and floor = the oldest fetched event's time, so the
    // caller claims coverage only down to there, and none without a floor. An
    // incomplete page (the server's scan budget ran out) continues from its
    // cursor however few events it holds; its cursor may lie below them, so
    // the floor stays at or above what was scanned. unknown=true says the walk
    // stopped short of the events it was asked for, so it is not done.
    function auFetchInterval(since, until, updateLatestAfter) {
      if (!auRowsRid || !window.fetch) return Promise.resolve({ ok: false });
      var before = "", position = "";
      var restarted = false;
      var anyAdded = false;
      var pages = 0, floor = "", got = 0;
      var epoch = auEpoch, candidateAfter = "";
      function step() {
        if (epoch !== auEpoch) return Promise.resolve({ ok: false });
        var url = auBuildEventsURL({ since: since, until: until, before: before, position: position });
        return fetch(url, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
          if (epoch !== auEpoch) return null;
          if (r.status === 410 && before && !restarted) {
            restarted = true;
            before = position = "";
            return { restart: true };
          }
          if (!r.ok) {
            var err = new Error("HTTP " + r.status);
            err.status = r.status;
            throw err;
          }
          return r.json();
        }).then(function (page) {
          if (epoch !== auEpoch) return { ok: false };
          if (page && page.restart) { pages = 0; got = 0; floor = ""; candidateAfter = ""; return step(); }
          pages++;
          if (page && Array.isArray(page.events) && page.events.length) {
            if (auStoreEvents(page.events)) anyAdded = true;
            floor = page.events[0].at || floor;
            got += page.events.length;
          }
          // The first page holding events is the newest one.
          if (updateLatestAfter && !candidateAfter && page && page.after) candidateAfter = page.after;
          var incomplete = !!(page && page.incomplete);
          // Generations can reuse an ID, so only the same position too is a repeat.
          var nextPosition = (incomplete && page.cursor_position) || "";
          var stuck = incomplete && (!page.before || (page.before === before && nextPosition === position));
          var more = !stuck && page && !page.end && page.before;
          // With no lower bound the walk reads one page's worth of events.
          var short = incomplete && got < AU_EVENT_PAGE_LIMIT;
          if (!more || pages >= (since || short ? AU_MAX_INTERVAL_PAGES : 1)) {
            if (candidateAfter) { auLatestAfter = candidateAfter; auLatestPosition = ""; }
            if (anyAdded) auScheduleReconcile();
            var capped = !!more || stuck;
            return { ok: true, page: page, epoch: epoch, capped: capped, unknown: stuck || short, floor: capped ? floor : "" };
          }
          before = page.before;
          position = nextPosition;
          // One page per frame: parsing and storing the next page never piles
          // up behind this one, or behind the conversation's own catch-up.
          return auYield().then(step);
        });
      }
      return step();
    }

    // The lower bound a fetch of `wanted` actually covers; "" claims nothing.
    function auCoveredFrom(res, wanted) {
      if (!res || !res.capped) return wanted;
      if (!res.floor) return "";
      return auCmpStrNs(res.floor, wanted) > 0 ? res.floor : wanted;
    }

    function auRefreshLatestAfter() {
      if (!auRowsRid || !window.fetch || !auLatestAfter) return Promise.resolve({ ok: false, skipped: true });
      var epoch = auEpoch;
      function step() {
        if (epoch !== auEpoch) return Promise.resolve({ ok: false });
        var cursor = auLatestAfter, position = auLatestPosition;
        var url = auBuildEventsURL({ after: cursor, position: position }) + "&include_archived=0";
        return fetch(url, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
          if (epoch !== auEpoch) return { ok: false };
          if (r.status === 410) {
            auLatestAfter = auLatestPosition = "";
            if (auReset410Done) return { ok: false, status: 410 };
            auReset410Done = true;
            return auFetchInterval(auCoveredSince || "", "", true).then(function (res) {
              if (res && res.ok && res.epoch === auEpoch) auReset410Done = false;
              return res;
            });
          }
          if (!r.ok) return { ok: false, status: r.status };
          return r.json().then(function (page) {
            if (epoch !== auEpoch) return { ok: false };
            auReset410Done = false;
            var nextAfter = page && page.after;
            if (nextAfter) {
              auLatestAfter = nextAfter;
              auLatestPosition = (page.incomplete && page.cursor_position) || "";
            }
            if (page && Array.isArray(page.events) && auStoreEvents(page.events)) {
              page.events.forEach(function (ev) { if (ev && ev.kind === "subagent") auNewAgents.add(ev); });
              auScheduleReconcile();
            }
            if (page && (page.incomplete || (page.events && page.events.length)) && nextAfter && (nextAfter !== cursor || auLatestPosition !== position)) return auYield().then(step);
            return { ok: true };
          });
        }).catch(function () { return { ok: false }; });
      }
      return step();
    }

    function auPruneBeforeFloor(floorAt) {
      if (!floorAt) return;
      var floorNs = auParseRFC3339Ns(floorAt);
      if (!floorNs) return;
      var ids = Object.keys(auEventsById);
      for (var i = 0; i < ids.length; i++) {
        var ev = auEventsById[ids[i]];
        var evNs = auParseRFC3339Ns(ev && ev.at);
        if (evNs && auCmpNs(evNs, floorNs) < 0) delete auEventsById[ids[i]];
      }
      auOpenBelowDone = false;
    }

    function auEnqueue(fn) {
      var epoch = auEpoch;
      function run(job) {
        if (epoch !== auEpoch) return Promise.resolve();
        return Promise.resolve().then(function () {
          if (epoch === auEpoch) return job();
        }).catch(function () {
          if (epoch === auEpoch) auFailedJobs.push(job);
        });
      }
      function work() {
        if (epoch !== auEpoch) return;
        var failed = auFailedJobs;
        auFailedJobs = [];
        return failed.reduce(function (p, job) { return p.then(function () { return run(job); }); }, Promise.resolve())
          .then(function () { return run(fn); });
      }
      auFetchQueue = auFetchQueue.then(work, work);
      return auFetchQueue;
    }

