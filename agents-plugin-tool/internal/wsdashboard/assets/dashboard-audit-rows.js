  // --- audit view phase 2 controller; pure helpers live in dashboard-audit-plan.js ---
  // Controller active only in a session dashboard with #convo and WsAudit.
  if (typeof doc !== "undefined" && typeof window !== "undefined" && $("convo") && window.WsAudit) {
    var auRowsRid = root.getAttribute("data-rid") || (typeof rid !== "undefined" ? rid : "") || "";
    var auEventsById = Object.create(null);
    var auCoveredSince = "";
    var auOpenBelowDone = false;
    var auUnboundedDone = false;
    var auLatestAfter = "";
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

    function auTime(parent, at) {
      var time = auText(parent, "time", "row-time");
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
      auTime(el, ev.at);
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
      return "/s/" + encodeURIComponent(auRowsRid) + "/audit/events?" + qs.join("&");
    }

    // since <= at < until, newest page first, bounded: a capped result is ok
    // with capped=true and floor = the oldest fetched event's time, so the
    // caller claims coverage only down to there.
    function auFetchInterval(since, until, updateLatestAfter) {
      if (!auRowsRid || !window.fetch) return Promise.resolve({ ok: false });
      var before = "";
      var restarted = false;
      var anyAdded = false;
      var maxPages = since ? AU_MAX_INTERVAL_PAGES : 1;
      var pages = 0, floor = "";
      var epoch = auEpoch, candidateAfter = "";
      function step() {
        if (epoch !== auEpoch) return Promise.resolve({ ok: false });
        var url = auBuildEventsURL({ since: since, until: until, before: before });
        return fetch(url, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
          if (epoch !== auEpoch) return null;
          if (r.status === 410 && before && !restarted) {
            restarted = true;
            before = "";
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
          if (page && page.restart) { pages = 0; return step(); }
          pages++;
          if (page && Array.isArray(page.events) && page.events.length) {
            if (auStoreEvents(page.events)) anyAdded = true;
            floor = page.events[0].at || floor;
          }
          if (updateLatestAfter && !before && page && page.after) candidateAfter = page.after;
          var more = page && !page.end && page.before;
          if (!more || pages >= maxPages) {
            if (candidateAfter) auLatestAfter = candidateAfter;
            if (anyAdded) auScheduleReconcile();
            return { ok: true, page: page, epoch: epoch, capped: !!more, floor: more ? floor : "" };
          }
          before = page.before;
          // One page per frame: parsing and storing the next page never piles
          // up behind this one, or behind the conversation's own catch-up.
          return auYield().then(step);
        });
      }
      return step();
    }

    // The lower bound a fetch of `wanted` actually covers.
    function auCoveredFrom(res, wanted) {
      return res && res.capped && res.floor && auCmpStrNs(res.floor, wanted) > 0 ? res.floor : wanted;
    }

    function auRefreshLatestAfter() {
      if (!auRowsRid || !window.fetch || !auLatestAfter) return Promise.resolve({ ok: false, skipped: true });
      var epoch = auEpoch;
      function step() {
        if (epoch !== auEpoch) return Promise.resolve({ ok: false });
        var cursor = auLatestAfter;
        var url = auBuildEventsURL({ after: cursor }) + "&include_archived=0";
        return fetch(url, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
          if (epoch !== auEpoch) return { ok: false };
          if (r.status === 410) {
            auLatestAfter = "";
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
            if (nextAfter) auLatestAfter = nextAfter;
            if (page && Array.isArray(page.events) && auStoreEvents(page.events)) {
              page.events.forEach(function (ev) { if (ev && ev.kind === "subagent") auNewAgents.add(ev); });
              auScheduleReconcile();
            }
            if (page && page.events && page.events.length && nextAfter && nextAfter !== cursor) return auYield().then(step);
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

    function auInitialSync() {
      var box = auEntriesContainer();
      if (!box) return;
      var oldest = auFirstDataEntryAt(box);
      if (oldest) {
        auEnqueue(function () {
          return auFetchInterval(oldest, "", true).then(function (res) {
            if (res && res.ok && res.epoch === auEpoch) {
              var cov = auCoveredFrom(res, oldest);
              if (!auCoveredSince || auCmpStrNs(cov, auCoveredSince) < 0) auCoveredSince = cov;
            }
          });
        });
      } else {
        auEnqueue(function () {
          if (auUnboundedDone) return Promise.resolve();
          return auFetchInterval("", "", true).then(function (res) {
            if (res && res.ok && res.epoch === auEpoch) auUnboundedDone = true;
          });
        });
      }
    }

    doc.addEventListener("ws-history-page", function (e) {
      var pageEpoch = auEpoch;
      var d = (e && e.detail) || {};
      var box = auEntriesContainer();
      var oldest = d.oldestAt || auFirstDataEntryAt(box);
      auScheduleReconcile();
      auEnqueue(function () {
        var p = Promise.resolve({ ok: true, epoch: pageEpoch });
        if (d.empty && d.end && !oldest) {
          if (!auUnboundedDone) {
            p = auFetchInterval("", "", true).then(function (res) {
              if (res && res.ok && res.epoch === auEpoch) auUnboundedDone = true;
            });
          }
          return p;
        }
        if (oldest && auCoveredSince && auCmpStrNs(oldest, auCoveredSince) < 0) {
          var prevUpper = auCoveredSince;
          p = auFetchInterval(oldest, prevUpper, false).then(function (res) {
            if (res && res.ok && res.epoch === auEpoch) auCoveredSince = auCoveredFrom(res, oldest);
            return res;
          });
        } else if (oldest && !auCoveredSince) {
          p = auFetchInterval(oldest, "", true).then(function (res) {
            if (res && res.ok && res.epoch === auEpoch) auCoveredSince = auCoveredFrom(res, oldest);
            return res;
          });
        }
        if (d.end && oldest && !auOpenBelowDone) {
          p = p.then(function (res) {
            // A capped span leaves a gap above `oldest`; rows below it wait.
            if (pageEpoch !== auEpoch || !res || !res.ok || res.capped) return;
            return auFetchInterval("", oldest, false).then(function (res) {
              if (res && res.ok && res.epoch === auEpoch) auOpenBelowDone = true;
            });
          });
        }
        return p;
      });
    });

    doc.addEventListener("ws-entries-merged", function (e) {
      var d = (e && e.detail) || {};
      var box = auEntriesContainer();
      var oldest = d.oldestAt || auFirstDataEntryAt(box);
      if (oldest && auCoveredSince && auCmpStrNs(oldest, auCoveredSince) > 0) {
        auPruneBeforeFloor(oldest);
        auCoveredSince = oldest;
      }
      auScheduleReconcile();
      auEnqueue(function () {
        if (auLatestAfter) return auRefreshLatestAfter();
        if (!d.empty && oldest) {
          return auFetchInterval(auCoveredSince || oldest, "", true).then(function (res) {
            if (res && res.ok && res.epoch === auEpoch) {
              var cov = auCoveredFrom(res, oldest);
              if (!auCoveredSince || auCmpStrNs(cov, auCoveredSince) < 0) auCoveredSince = cov;
            }
          });
        }
        if (d.empty && !oldest) {
          return auFetchInterval("", "", true).then(function (res) {
            if (res && res.ok && res.epoch === auEpoch) auUnboundedDone = true;
          });
        }
        return Promise.resolve();
      });
    });

    doc.addEventListener("ws-history-reset", function () {
      var box = auEntriesContainer();
      var oldest = auFirstDataEntryAt(box);
      auResetRows();
      auRowsRid = root.getAttribute("data-rid") || rid || "";
      auScheduleReconcile();
      if (oldest) auInitialSync();
    });

    function auResetRows() {
      auEpoch++;
      auLatestAfter = "";
      auCoveredSince = "";
      auOpenBelowDone = false;
      auUnboundedDone = false;
      auReset410Done = false;
      auFailedJobs = [];
      auFetchQueue = Promise.resolve();
      auEventsById = Object.create(null);
      auPreviewCache.clear();
      auRowsRid = "";
      auCancelScheduledReconcile();
      auSetCurrentRow(null);
      auInlinePending = new WeakSet();
      Array.from(auConvo().querySelectorAll(".au-call-details")).forEach(function (detail) {
        ["data-au-out-inflight", "data-au-refresh-queued", "data-au-out-pending", "data-au-tok-snap", "data-au-preview"].forEach(function (attr) { detail.removeAttribute(attr); });
      });
      hadOwners = false; lastAttempt = null;
    }
    var auBootReady = false;
    function auBootRows() {
      auBootReady = false;
      sessionAfterPaint(function () {
        auBootReady = true;
        auRowsRid = root.getAttribute("data-rid") || rid || "";
        auReconcileRows();
        auInitialSync();
      });
    }
    if (typeof onSessionReset === "function") onSessionReset(function () { auBootReady = false; auResetRows(); });
    if (typeof onSessionBoot === "function") onSessionBoot(auBootRows);

    function auInlineJSON(url) {
      return fetch(url, { credentials: "same-origin", cache: "no-store" }).then(function (response) {
        if (!response.ok) throw new Error("Audit preview HTTP " + response.status);
        return response.json();
      });
    }

    function auInlineCallBody(base, event, part) {
      if (!event || !event.id || !event[part + "_bytes"]) return Promise.resolve(null);
      return auInlineJSON(base + "/event/" + encodeURIComponent(event.id) + "?part=" + part + "&len=4096").then(function (range) {
        return range && range.data ? range.data + (range.end ? "" : "\n…") : null;
      });
    }

    // Completed calls are immutable, so their fetched input/output preview is
    // kept by call id (bounded, least recently used first out). A details that
    // is rendered anew, or opened again, applies it synchronously: no fetch and
    // no frame in which the preview is missing.
    var AU_PREVIEW_CAP = 48, auPreviewCache = new Map();
    function auPreviewGet(call) {
      var v = auPreviewCache.get(call);
      if (v) { auPreviewCache.delete(call); auPreviewCache.set(call, v); }
      return v || null;
    }
    function auPreviewPut(call, v) {
      auPreviewCache.delete(call);
      auPreviewCache.set(call, v);
      while (auPreviewCache.size > AU_PREVIEW_CAP) auPreviewCache.delete(auPreviewCache.keys().next().value);
    }

    // auApplyPreview writes parts ([input, output]) into detail, touching only
    // what differs so an update of an open preview never changes its height
    // twice. It reports whether the DOM changed.
    function auApplyPreview(detail, summary, parts) {
      var input = detail.querySelector(".au-call-input"), changed = false;
      if (parts[0]) {
        if (!input) {
          input = doc.createElement("pre");
          input.className = "au-call-input";
          detail.insertBefore(input, summary.nextSibling);
          changed = true;
        }
        if (input.textContent !== parts[0]) { input.textContent = parts[0]; changed = true; }
      }
      if (parts[1]) {
        var text = wsT("js.audit.tab.out") + "\n" + parts[1];
        var output = detail.querySelector(".au-call-output");
        if (!output) {
          output = doc.createElement("pre");
          output.className = "au-call-output";
          detail.insertBefore(output, auDirectItems(detail));
          changed = true;
        }
        if (output.textContent !== text) { output.textContent = text; changed = true; }
      }
      detail.setAttribute("data-au-preview", "");
      if (changed && detail.open && typeof queuePinConvo === "function") queuePinConvo();
      return changed;
    }

    var auInlinePending = new WeakSet();
    function auLoadPreview(detail) {
      if (!detail.matches || !detail.matches(".au-call-details[open]") ||
          detail.hasAttribute("data-au-preview") || auInlinePending.has(detail)) return;
      var summary = detail.querySelector(".au-row[data-call]");
      if (!summary) return;
      var call = summary.getAttribute("data-call"), cached = auPreviewGet(call);
      if (cached) {
        detail.removeAttribute("data-au-out-pending");
        detail.removeAttribute("data-au-refresh-queued");
        auApplyPreview(detail, summary, cached);
        return;
      }
      if (!auRowsRid) return;
      auInlinePending.add(detail);
      var epoch = typeof auEpoch === "number" ? auEpoch : 0;
      var tokEl = detail.querySelector(".au-tok");
      detail.setAttribute("data-au-tok-snap", tokEl ? tokEl.textContent.trim() : "");
      detail.setAttribute("data-au-out-inflight", "");
      var base = "/s/" + encodeURIComponent(auRowsRid) + "/audit", settled = false, failed = false, applied = false;
      auInlineJSON(base + "/events?call=" + encodeURIComponent(call)).then(function (bundle) {
        if (!bundle || epoch !== (typeof auEpoch === "number" ? auEpoch : 0) || !detail.isConnected) return;
        var result = (bundle.events || []).find(function (ev) { return auIsResultSummary(ev, call); });
        settled = !!result;
        return Promise.all([auInlineCallBody(base, bundle.call, "in"), auInlineCallBody(base, result, "out")]);
      }).then(function (parts) {
        if (!parts || epoch !== (typeof auEpoch === "number" ? auEpoch : 0) || !detail.isConnected) return;
        auApplyPreview(detail, summary, parts);
        applied = true;
        // A call without a result is still running: remember to read its
        // output once the live turn row reports it complete.
        if (settled) {
          detail.removeAttribute("data-au-out-pending");
          detail.removeAttribute("data-au-refresh-queued");
          detail.removeAttribute("data-au-tok-snap");
          auPreviewPut(call, parts);
        } else {
          var curTok = detail.querySelector(".au-tok");
          detail.setAttribute("data-au-tok-snap", curTok ? curTok.textContent.trim() : "");
          detail.setAttribute("data-au-out-pending", "");
        }
      }).catch(function () {
        failed = true;
        // A later open or update retries a failed bundle or body. Keep
        // data-au-out-pending intact so transient errors are retried.
      }).finally(function () {
        if (epoch !== auEpoch) return;
        auInlinePending.delete(detail);
        detail.removeAttribute("data-au-out-inflight");
        var curEpoch = typeof auEpoch === "number" ? auEpoch : 0;
        var canRetry = !failed && epoch === curEpoch && detail.isConnected && !settled && detail.hasAttribute("data-au-refresh-queued");
        if (failed || !detail.isConnected || epoch !== curEpoch) {
          detail.removeAttribute("data-au-refresh-queued");
        }
        if ((!settled || !applied) && !detail.hasAttribute("data-au-preview") && epoch === curEpoch) {
          detail.setAttribute("data-au-out-pending", "");
        }
        if (canRetry) {
          detail.removeAttribute("data-au-refresh-queued");
          detail.removeAttribute("data-au-preview");
          auLoadPreview(detail);
        }
      });
    }
    doc.addEventListener("toggle", function (e) { auLoadPreview(e.target); }, true);
    function auHasCompletionSignal(detail, evDetail) {
      var row = detail.querySelector(".au-row");
      // Running rows also carry elapsed duration and may gain token counts.
      // Only the completed summary can authorize a completion refetch.
      if (row && row.classList.contains("au-run")) return false;
      if (evDetail && evDetail.completed) return true;
      var dur = detail.querySelector(".au-dur");
      if (dur && dur.textContent.trim()) return true;
      if (row && row.classList && row.classList.contains("au-fail")) return true;
      var tok = detail.querySelector(".au-tok");
      var tokTxt = tok ? tok.textContent.trim() : "";
      if (tokTxt) {
        var snap = detail.getAttribute("data-au-tok-snap");
        if (snap === null || tokTxt !== snap) return true;
      }
      var turn = detail.closest ? detail.closest(".d-turn") : null;
      return !!(turn && turn.classList && !turn.classList.contains("d-turn-live"));
    }
    // The conversation merge keeps an open call's details alive and syncs its
    // summary in place. A call that was running when its preview loaded has no
    // output yet; once its summary or turn signals completion, the output is
    // read in place beside the input already shown.
    doc.addEventListener("ws-call-details-updated", function (e) {
      var evDetail = (e && e.detail) || {};
      var detail = evDetail.el;
      if (!detail || !detail.hasAttribute) return;
      var inflight = detail.hasAttribute("data-au-out-inflight") || auInlinePending.has(detail);
      var pending = detail.hasAttribute("data-au-out-pending");
      if (!inflight && !pending) return;
      if (!auHasCompletionSignal(detail, evDetail)) return;
      if (inflight) {
        detail.setAttribute("data-au-refresh-queued", "");
        return;
      }
      detail.removeAttribute("data-au-preview");
      auLoadPreview(detail);
    });

    doc.addEventListener("ws-approval-rows-changed", auScheduleReconcile);
    var liveRegion = doc.getElementById("r-convlive");
    if (liveRegion && typeof MutationObserver !== "undefined") {
      // Only the region's root replacement matters. Audit writes inside it
      // should not themselves schedule a reconcile.
      var liveSelector = "[data-audit-owner], .au-row[data-call]";
      var hadOwners = !!liveRegion.querySelector(liveSelector);
      function retryAttempt() {
        var retry = liveRegion.querySelector("[data-retry-attempt]");
        return retry && retry.getAttribute("data-retry-attempt");
      }
      var lastAttempt = retryAttempt();
      new MutationObserver(function () {
        var hasOwners = !!liveRegion.querySelector(liveSelector), attempt = retryAttempt();
        if (hadOwners || hasOwners) auScheduleReconcile();
        if (attempt && attempt !== lastAttempt) {
          auEnqueue(function () { if (auLatestAfter) return auRefreshLatestAfter(); });
        }
        hadOwners = hasOwners;
        lastAttempt = attempt;
      }).observe(liveRegion, { childList: true });
    }

    // Click and keyboard handling inside conversation pane.
    function auSetCurrentRow(row) {
      if (auFocusedAuditEl && auFocusedAuditEl !== row) auFocusedAuditEl.classList.remove("au-cur");
      auFocusedAuditEl = row || null;
      if (row) row.classList.add("au-cur");
    }

    function auOpenAuditRow(row) {
      if (!row || !window.WsAudit) return;
      var evId = row.getAttribute("data-event-id");
      var callRef = row.getAttribute("data-call-ref") || "";
      var kind = row.getAttribute("data-kind") || "";
      var callId = row.getAttribute("data-call") || "";
      var targetRow = row;
      if (row.closest && row.closest("#d-conv-pop") && evId) {
        var convo = auConvo();
        if (convo) {
          var liveRow = convo.querySelector('.au-hid[data-event-id="' + evId.replace(/["\\]/g, "\\$&") + '"]');
          if (liveRow) targetRow = liveRow;
        }
      }
      if (window.WsConvPop && typeof window.WsConvPop.close === "function") {
        window.WsConvPop.close(false);
      }
      auSetCurrentRow(targetRow);
      if (evId) {
        var ev = auEventsById[evId] || null;
        window.WsAudit.openEvent(evId, {
          rowEl: targetRow,
          summary: ev,
          callId: callRef || (ev && ev.call_id) || "",
          tab: kind === "other" ? "raw" : undefined
        });
        return;
      }
      if (callId) window.WsAudit.openCall(callId, targetRow);
    }

    var auOpenPopOwner = null;

    function auCloneForPop(node) {
      if (!node || typeof node.cloneNode !== "function") return null;
      var clone = node.cloneNode(true);
      if (clone.removeAttribute) {
        clone.removeAttribute("data-au-row-key");
        clone.removeAttribute("id");
      }
      if (clone.querySelectorAll) {
        Array.from(clone.querySelectorAll("[data-au-row-key], [id]")).forEach(function (el) {
          el.removeAttribute("data-au-row-key");
          el.removeAttribute("id");
        });
      }
      return clone;
    }

    function auPopText(el) {
      if (!el) return "";
      var parts = [];
      (function walk(node) {
        if (!node) return;
        if (node.nodeType === 3) {
          var s = String(node.nodeValue || "").replace(/\s+/g, " ").trim();
          if (s) parts.push(s);
          return;
        }
        if (node.childNodes && node.childNodes.length) {
          for (var i = 0; i < node.childNodes.length; i++) walk(node.childNodes[i]);
          return;
        }
        if (node.textContent) {
          var t = String(node.textContent).replace(/\s+/g, " ").trim();
          if (t) parts.push(t);
        }
      })(el);
      return parts.join(" ").replace(/\s+/g, " ").trim();
    }

    function auPopRowSignature(el) {
      if (!el) return "";
      var id = el.getAttribute ? (el.getAttribute("data-event-id") || "") : "";
      var kind = el.getAttribute ? (el.getAttribute("data-kind") || "") : "";
      var callRef = el.getAttribute ? (el.getAttribute("data-call-ref") || "") : "";
      return id + "\u001f" + kind + "\u001f" + callRef + "\u001f" + (el.className || "") + "\u001f" + (el.textContent || "");
    }

    function auAuditListSignature(itemsBox) {
      if (!itemsBox || !itemsBox.children || !itemsBox.children.length) return "";
      var parts = [];
      for (var i = 0; i < itemsBox.children.length; i++) {
        parts.push(auPopRowSignature(itemsBox.children[i]));
      }
      return parts.join("\u001e");
    }

    function auReconcileAuditList(bodyEl, itemsBox) {
      var list = bodyEl && bodyEl.querySelector ? bodyEl.querySelector(".d-conv-pop-list") : null;
      if (!itemsBox || !itemsBox.children || !itemsBox.children.length) {
        if (list && list.parentNode) {
          list.parentNode.removeChild(list);
          return true;
        }
        return false;
      }
      var changed = false;
      if (!list) {
        list = doc.createElement("div");
        list.className = "d-conv-pop-list";
        bodyEl.appendChild(list);
        changed = true;
      }
      var existingById = Object.create(null);
      var unkeyed = [];
      for (var i = 0; i < list.children.length; i++) {
        var child = list.children[i];
        var cid = child.getAttribute ? child.getAttribute("data-event-id") : "";
        if (cid && !existingById[cid]) existingById[cid] = child;
        else unkeyed.push(child);
      }
      var desired = [];
      for (var j = 0; j < itemsBox.children.length; j++) {
        var src = itemsBox.children[j];
        var sid = src.getAttribute ? src.getAttribute("data-event-id") : "";
        var srcSig = auPopRowSignature(src);
        var reused = sid ? existingById[sid] : null;
        if (reused && reused.getAttribute("data-pop-row-sig") === srcSig) {
          delete existingById[sid];
          desired.push(reused);
          continue;
        }
        var clone = auCloneForPop(src);
        if (clone) {
          clone.setAttribute("data-pop-row-sig", srcSig);
          desired.push(clone);
          changed = true;
        }
      }
      for (var k = 0; k < unkeyed.length; k++) {
        if (unkeyed[k].parentNode === list) { list.removeChild(unkeyed[k]); changed = true; }
      }
      for (var staleId in existingById) {
        var stale = existingById[staleId];
        if (stale && stale.parentNode === list) { list.removeChild(stale); changed = true; }
      }
      var next = null;
      for (var m = desired.length - 1; m >= 0; m--) {
        var node = desired[m];
        if (node.parentNode !== list || node.nextElementSibling !== next) {
          list.insertBefore(node, next);
          changed = true;
        }
        next = node;
      }
      return changed;
    }

    function auAppendAuditList(bodyEl, itemsBox) {
      return auReconcileAuditList(bodyEl, itemsBox);
    }

    function auPopKindForDetails(det) {
      if (!det || det.tagName !== "DETAILS" || !det.classList) return "";
      if (det.classList.contains("wbupdate-pair")) return "";
      if (det.classList.contains("turnline")) return "turn";
      if (det.classList.contains("child-report") || det.classList.contains("agent-note") || det.classList.contains("agent-card")) return "subagent";
      if (det.classList.contains("d-summary")) return det.classList.contains("saved") ? "reasoning" : "";
      if (det.classList.contains("exec-notice")) return "exec";
      if (det.classList.contains("boundary-badge") && det.getAttribute("data-audit-owner") !== "compaction") return "boundary";
      if (det.classList.contains("ws-restore-fold")) return "restore";
      if (det.classList.contains("au-call-details")) {
        var sum = det.querySelector("summary");
        return (sum && !sum.getAttribute("data-call")) ? "tool" : "";
      }
      return "";
    }

    function auBuildPopOpts(det, sum) {
      var kind = auPopKindForDetails(det);
      if (!kind) return null;
      var summary = sum || det.querySelector("summary");
      var timeEl = summary ? summary.querySelector("time") : null;
      var timeText = auPopText(timeEl);

      if (kind === "turn") {
        var turnItems = auDirectItems(det);
        if (!turnItems || !turnItems.firstElementChild) return null;
        var turnContent = summary ? summary.querySelector(".row-content") : null;
        var turnSig = "turn\u0000" + auAuditListSignature(turnItems);
        return {
          kind: "turn",
          ownerEl: det,
          ariaLabel: [auPopText(turnContent || summary), timeText].filter(Boolean).join(" "),
          failed: det.hasAttribute("data-turn-failed") || !!(det.parentElement && det.parentElement.hasAttribute && det.parentElement.hasAttribute("data-turn-failed")),
          signature: turnSig,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) { auAppendAuditList(bodyEl, turnItems); },
          syncBody: function (bodyEl) { return auReconcileAuditList(bodyEl, turnItems); }
        };
      }

      if (kind === "subagent") {
        var rowDet = det.querySelector(".row-details");
        var hasText = !!(rowDet && rowDet.textContent && rowDet.textContent.trim());
        var subItems = auDirectItems(det);
        var hasItems = !!(subItems && subItems.firstElementChild);
        if (!hasText && !hasItems) return null;
        var peer = summary ? summary.querySelector(".mpeer") : null;
        var badge = summary ? summary.querySelector(".src") : null;
        var first = summary ? summary.querySelector(".mfirst") : null;
        var titleParts = [auPopText(peer), auPopText(badge), auPopText(first)].filter(Boolean);
        var mbody = hasText ? rowDet.querySelector(".mbody") : null;
        var srcNode = hasText ? (mbody || rowDet) : null;
        var secSig = hasText && srcNode ? (srcNode.children.length + "\u001f" + srcNode.textContent) : "";
        var subListSig = hasItems ? auAuditListSignature(subItems) : "";
        var buildSubSection = function () {
          var sec = doc.createElement("div");
          sec.className = "d-conv-pop-section";
          sec.setAttribute("data-pop-sec-sig", secSig);
          for (var i = 0; i < srcNode.children.length; i++) {
            var c = auCloneForPop(srcNode.children[i]);
            if (c) sec.appendChild(c);
          }
          if (!sec.children.length && srcNode.textContent) {
            var pre = doc.createElement("pre");
            pre.className = "wake-body";
            pre.textContent = srcNode.textContent;
            sec.appendChild(pre);
          }
          return sec;
        };
        return {
          kind: "subagent",
          ownerEl: det,
          ariaLabel: titleParts.join(" \u00b7 ") || auPopText(summary),
          failed: det.classList.contains("fail"),
          signature: "subagent\u0000" + secSig + "\u0000" + subListSig,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) {
            if (hasText) bodyEl.appendChild(buildSubSection());
            if (hasItems) auAppendAuditList(bodyEl, subItems);
          },
          syncBody: function (bodyEl) {
            var changed = false;
            var curSec = bodyEl.querySelector ? bodyEl.querySelector(".d-conv-pop-section") : null;
            if (hasText) {
              if (!curSec || curSec.getAttribute("data-pop-sec-sig") !== secSig) {
                var nextSec = buildSubSection();
                var curList = bodyEl.querySelector ? bodyEl.querySelector(".d-conv-pop-list") : null;
                if (curSec && curSec.parentNode === bodyEl) bodyEl.removeChild(curSec);
                bodyEl.insertBefore(nextSec, curList || null);
                changed = true;
              }
            } else if (curSec && curSec.parentNode === bodyEl) {
              bodyEl.removeChild(curSec);
              changed = true;
            }
            if (auReconcileAuditList(bodyEl, hasItems ? subItems : null)) changed = true;
            return changed;
          }
        };
      }

      if (kind === "reasoning") {
        var rBody = det.querySelector(".d-body");
        if (!rBody || !rBody.textContent || !rBody.textContent.trim()) return null;
        var rLabel = summary ? summary.querySelector(".d-label") : null;
        return {
          kind: "reasoning",
          ownerEl: det,
          ariaLabel: auPopText(rLabel) || auPopText(summary),
          signature: "reasoning\u0000" + rBody.children.length + "\u001f" + rBody.textContent,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) {
            var wrap = doc.createElement("div");
            wrap.className = "d-conv-pop-reasoning";
            for (var i = 0; i < rBody.children.length; i++) {
              var c = auCloneForPop(rBody.children[i]);
              if (c) wrap.appendChild(c);
            }
            bodyEl.appendChild(wrap);
          }
        };
      }

      if (kind === "exec") {
        var eDet = det.querySelector(".row-details");
        if (!eDet) return null;
        var cmdEl = summary ? summary.querySelector(".exec-cmd") : null;
        var jumpBtn = eDet.querySelector ? eDet.querySelector("[data-bg-exec-jump]") : null;
        var jumpSig = jumpBtn ? (jumpBtn.getAttribute("data-bg-exec-jump") || "") + ":" + (jumpBtn.hidden ? "1" : "0") : "";
        return {
          kind: "exec",
          ownerEl: det,
          ariaLabel: auPopText(cmdEl) || det.getAttribute("data-exec-id") || auPopText(summary),
          failed: det.classList.contains("fail"),
          signature: "exec\u0000" + eDet.children.length + "\u001f" + eDet.textContent + "\u001f" + jumpSig,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) {
            var wrap = doc.createElement("div");
            wrap.className = "d-conv-pop-exec";
            for (var i = 0; i < eDet.children.length; i++) {
              var c = auCloneForPop(eDet.children[i]);
              if (c) wrap.appendChild(c);
            }
            bodyEl.appendChild(wrap);
          }
        };
      }

      if (kind === "boundary") {
        var bItems = auDirectItems(det);
        if (!bItems || !bItems.firstElementChild) return null;
        var ntEl = summary ? summary.querySelector(".nt, .au-sysrow-lbl") : null;
        return {
          kind: "boundary",
          ownerEl: det,
          ariaLabel: [auPopText(ntEl || summary), timeText].filter(Boolean).join(" "),
          failed: det.classList.contains("fail"),
          signature: "boundary\u0000" + auAuditListSignature(bItems),
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) { auAppendAuditList(bodyEl, bItems); },
          syncBody: function (bodyEl) { return auReconcileAuditList(bodyEl, bItems); }
        };
      }

      if (kind === "restore") {
        var restBody = det.querySelector(".ws-restore-body");
        if (!restBody || !restBody.textContent || !restBody.textContent.trim()) return null;
        var lblEl = summary ? summary.querySelector(".ws-restore-lbl") : null;
        return {
          kind: "restore",
          ownerEl: det,
          ariaLabel: auPopText(lblEl || summary),
          signature: "restore\u0000" + restBody.children.length + "\u001f" + restBody.textContent,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) {
            var clone = auCloneForPop(restBody);
            if (clone) bodyEl.appendChild(clone);
          }
        };
      }

      if (kind === "tool") {
        var inputEl = det.querySelector(".au-call-input");
        var hasInput = !!(inputEl && inputEl.textContent && inputEl.textContent.trim());
        var callItems = auDirectItems(det);
        var hasCallItems = !!(callItems && callItems.firstElementChild);
        if (!hasInput && !hasCallItems) return null;
        var toolEl = summary ? summary.querySelector(".au-tool") : null;
        var argsEl = summary ? summary.querySelector(".au-args") : null;
        var inSig = hasInput ? inputEl.textContent : "";
        var callListSig = hasCallItems ? auAuditListSignature(callItems) : "";
        return {
          kind: "tool",
          ownerEl: det,
          ariaLabel: [auPopText(toolEl), auPopText(argsEl)].filter(Boolean).join(" \u00b7 ") || auPopText(summary),
          failed: !!(summary && summary.classList && summary.classList.contains("au-fail")),
          signature: "tool\u0000" + inSig + "\u0000" + callListSig,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) {
            if (hasInput) {
              var inClone = auCloneForPop(inputEl);
              if (inClone) {
                inClone.setAttribute("data-pop-in-sig", inSig);
                bodyEl.appendChild(inClone);
              }
            }
            if (hasCallItems) auAppendAuditList(bodyEl, callItems);
          },
          syncBody: function (bodyEl) {
            var changed = false;
            var curIn = bodyEl.querySelector ? bodyEl.querySelector(".au-call-input") : null;
            if (hasInput) {
              if (!curIn || curIn.getAttribute("data-pop-in-sig") !== inSig) {
                var nextIn = auCloneForPop(inputEl);
                var curList = bodyEl.querySelector ? bodyEl.querySelector(".d-conv-pop-list") : null;
                if (curIn && curIn.parentNode === bodyEl) bodyEl.removeChild(curIn);
                if (nextIn) {
                  nextIn.setAttribute("data-pop-in-sig", inSig);
                  bodyEl.insertBefore(nextIn, curList || null);
                  changed = true;
                }
              }
            } else if (curIn && curIn.parentNode === bodyEl) {
              bodyEl.removeChild(curIn);
              changed = true;
            }
            if (auReconcileAuditList(bodyEl, hasCallItems ? callItems : null)) changed = true;
            return changed;
          }
        };
      }

      return null;
    }

    function auSyncOpenConvPop() {
      if (!auOpenPopOwner || !window.WsConvPop || typeof window.WsConvPop.syncIfOpen !== "function") return;
      if (!auOpenPopOwner.isConnected) {
        if (typeof window.WsConvPop.close === "function") window.WsConvPop.close(false);
        auOpenPopOwner = null;
        return;
      }
      window.WsConvPop.syncIfOpen(auOpenPopOwner, function (owner) {
        return auBuildPopOpts(owner, owner.querySelector("summary"));
      });
    }

    function auActivatePopDetails(det, sum) {
      var kind = auPopKindForDetails(det);
      if (!kind) return false;
      if (kind === "boundary") {
        var bItems = auDirectItems(det);
        var bRows = bItems ? Array.from(bItems.querySelectorAll(".au-hid[data-event-id]")) : [];
        if (bRows.length === 0) return false;
        if (bRows.length === 1) {
          auOpenAuditRow(bRows[0]);
          return true;
        }
      }
      if (!window.WsConvPop || typeof window.WsConvPop.toggle !== "function") return false;
      var opts = auBuildPopOpts(det, sum);
      if (!opts) return false;
      var opened = window.WsConvPop.toggle(sum, opts);
      auOpenPopOwner = opened ? det : null;
      return true;
    }

    function auPopSummaryTarget(target) {
      var convo = auConvo();
      if (!target || !target.closest || !convo) return null;
      var sum = target.closest("summary");
      if (!sum || !convo.contains(sum)) return null;
      var det = sum.parentElement || sum.parentNode;
      if (!auPopKindForDetails(det)) return null;
      return { details: det, summary: sum, kind: auPopKindForDetails(det) };
    }

    function auCompactionSummaryOwner(target) {
      if (!target || !target.closest) return null;
      var sum = target.closest("summary");
      if (!sum || !sum.parentNode || !sum.parentNode.matches) return null;
      var owner = sum.parentNode;
      return owner.matches('details[data-audit-owner="compaction"]') ? owner : null;
    }

    function auCompactionOpenPayload(owner) {
      if (!owner || !owner.matches || !owner.matches('details[data-audit-owner="compaction"]')) return null;
      var body = auDirectItems(owner);
      var rows = body ? Array.from(body.querySelectorAll(".au-hid[data-event-id]")) : [];
      var events = [];
      var rowById = Object.create(null);
      for (var i = 0; i < rows.length; i++) {
        var id = rows[i].getAttribute("data-event-id");
        if (!id) continue;
        rowById[id] = rows[i];
        events.push(auEventsById[id] || {
          id: id,
          kind: rows[i].getAttribute("data-kind") || "compaction",
          estimated: rows[i].classList.contains("au-estimated")
        });
      }
      var primary = auSelectCompactionPrimaryEvent(events);
      if (!primary) return null;
      var ev = auEventsById[primary.id] || primary;
      var rowEl = rowById[primary.id] || null;
      var sumEl = owner.querySelector("summary");
      var opts = {
        rowEl: rowEl || sumEl || owner,
        summary: ev,
        callId: (rowEl && rowEl.getAttribute("data-call-ref")) || (ev && ev.call_id) || "",
        tab: auEventHasOut(ev) ? "out" : undefined,
        label: sumEl ? sumEl.textContent.trim() : undefined
      };
      if (events.length > 1) {
        opts.primaryEventId = primary.id;
        opts.linkedEvents = events;
      }
      return { eventId: primary.id, opts: opts, sumEl: sumEl || owner };
    }

    function auOpenCompactionOwner(owner) {
      var payload = auCompactionOpenPayload(owner);
      if (!payload || !window.WsAudit) return false;
      auSetCurrentRow(payload.sumEl);
      window.WsAudit.openEvent(payload.eventId, payload.opts);
      return true;
    }

    doc.addEventListener("click", function (e) {
      var target = e.target;
      if (!target || !target.closest) return;
      var compOwner = auCompactionSummaryOwner(target);
      if (compOwner) {
        e.preventDefault();
        var compSel = window.getSelection && window.getSelection();
        if (compSel && !compSel.isCollapsed) return;
        var compSum = target.closest("summary");
        if (e.detail > 0 && compSum && typeof compSum.blur === "function") compSum.blur();
        auOpenCompactionOwner(compOwner);
        return;
      }
      var popTarget = auPopSummaryTarget(target);
      if (popTarget) {
        if (popTarget.kind === "subagent" && target.closest("a[href]")) return;
        e.preventDefault();
        var popSel = window.getSelection && window.getSelection();
        if (popSel && !popSel.isCollapsed) return;
        if (e.detail > 0 && popTarget.summary && typeof popTarget.summary.blur === "function") popTarget.summary.blur();
        auActivatePopDetails(popTarget.details, popTarget.summary);
        return;
      }
      var row = target.closest(".au-hid[data-event-id]");
      if (!row) return;
      var sel = window.getSelection && window.getSelection();
      if (sel && !sel.isCollapsed) return;
      auOpenAuditRow(row);
    });

    doc.addEventListener("keydown", function (e) {
      if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey) return;
      var t = e.target;
      if (!t || !t.closest) return;
      var tag = t.tagName || "";
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || t.isContentEditable) return;
      if ((e.key === "Enter" || e.key === " ") && t.closest("#d-conv-pop")) {
        var popHid = t.closest(".au-hid[data-event-id]");
        if (popHid) {
          e.preventDefault();
          if (!e.repeat) auOpenAuditRow(popHid);
        }
        return;
      }
      // Scope Decision (605): ONLY inside conversation pane (#convo),
      // never inside .au-win, #composer, #bcol, #files, #rail, drawers, or dialogs.
      if (t.closest(".au-win, #composer, .composer, #bcol, .bcol, #files, .fpane, #rail, .rail, .rpop, .drawer, .modal, [role='dialog']")) return;
      if (!t.closest("#convo")) return;

      if (e.key === "j" || e.key === "J" || e.key === "k" || e.key === "K") {
        var rows = window.WsAudit.visibleRows ? window.WsAudit.visibleRows() : [];
        if (!rows.length) return;
        e.preventDefault();
        var dir = (e.key === "j" || e.key === "J") ? 1 : -1;
        var cur = auCompactionSummaryOwner(t) ? t.closest("summary") : (t.closest(".au-row[data-call], .au-hid[data-event-id], .au-sysrow[data-event-id]") || auFocusedAuditEl);
        var idx = cur ? rows.indexOf(cur) : -1;
        var nextIdx = idx < 0 ? (dir > 0 ? 0 : rows.length - 1) : Math.max(0, Math.min(rows.length - 1, idx + dir));
        var next = rows[nextIdx];
        auSetCurrentRow(next);
        if (typeof next.focus === "function") next.focus();
        if (typeof next.scrollIntoView === "function") {
          try { next.scrollIntoView({ block: "nearest" }); } catch (err) {}
        }
        return;
      }

      if (e.key === "Enter" || e.key === " ") {
        var compOwner = auCompactionSummaryOwner(t);
        if (compOwner) {
          e.preventDefault();
          if (!e.repeat) auOpenCompactionOwner(compOwner);
          return;
        }
        var popKeyTarget = auPopSummaryTarget(t);
        if (popKeyTarget) {
          if (popKeyTarget.kind === "subagent" && t.closest("a[href]")) return;
          e.preventDefault();
          if (!e.repeat) auActivatePopDetails(popKeyTarget.details, popKeyTarget.summary);
          return;
        }
        var hidRow = t.matches && t.matches(".au-hid[data-event-id], .au-sysrow[data-event-id]") ? t : null;
        if (hidRow) {
          e.preventDefault();
          auOpenAuditRow(hidRow);
          return;
        }
        if (e.key === "Enter" && !t.closest("a, button, summary, details > summary, .d-act")) {
          var targetRow = auFocusedAuditEl && auFocusedAuditEl.isConnected
            ? auFocusedAuditEl
            : null;
          if (targetRow) {
            e.preventDefault();
            var focusedComp = auCompactionSummaryOwner(targetRow);
            if (focusedComp) auOpenCompactionOwner(focusedComp);
            else auOpenAuditRow(targetRow);
          }
        }
      }
    });

    auBootRows();
    window.WsAuditRows = {
      parseRFC3339Ns: auParseRFC3339Ns,
      cmpNs: auCmpNs,
      cmpAuditEvent: auCmpAuditEvent,
      isHiddenKind: auIsHiddenAuditKind,
      isSessionStartEvent: auIsSessionStartEvent,
      isProtocolNoiseEvent: auIsProtocolNoiseEvent,
      interleavePlan: auInterleavePlan,
      selectCompactionPrimaryEvent: auSelectCompactionPrimaryEvent,
      compactionEvent: auCompactionOpenPayload,
      openCallFallback: auActivatePopDetails,
      reconcile: auReconcileRows
    };
  }

// --- DEV-ONLY ws/do preview switcher (prototype; strip this block, the
// .d-wsdp-dev* CSS, and :root[data-wsdp-preset] once a preset is chosen) ---
// PHASE 2: remove WsDoPreviewDev (this whole block; never merge it ungated).
var WsDoPreviewDev = (function () {
  // PHASE 2: remove WsDoPreviewDev - sessionStorage preset/open state.
  var KEY = "ws.wsdoPreview.preset", OPEN_KEY = "ws.wsdoPreview.open", MOTION_KEY = "ws.wsdoPreview.motion";
  var PRESETS = [["a", "A", "Quiet Ink"], ["b", "B", "Signal Flow"], ["c", "C", "Split Inspector"]];
  // PHASE 2: remove WsDoPreviewDev - butterfly trajectory candidates
  // (:root[data-wsdp-motion], read by WsConvMotion.spawnMotionOf).
  var MOTIONS = [["m1", "M1", "Flutter Rise"], ["m2", "M2", "Silk Glide"], ["m3", "M3", "Spiral Lift"], ["m4", "M4", "Breeze Hop"]];
  function store(k, v) {
    try {
      if (v === undefined) return window.sessionStorage.getItem(k);
      window.sessionStorage.setItem(k, v);
    } catch (e) { /* storage unavailable */ }
    return null;
  }
  function current() {
    // Owner picked A (Quiet Ink) on 2026-12-14; it is the default.
    var p = String(store(KEY) || "a").toLowerCase();
    return p === "b" || p === "c" ? p : "a";
  }
  function currentMotion() {
    var m = String(store(MOTION_KEY) || "m1").toLowerCase();
    return MOTIONS.some(function (x) { return x[0] === m; }) ? m : "m1";
  }
  function applyMotion(m) {
    document.documentElement.setAttribute("data-wsdp-motion", m);
    store(MOTION_KEY, m);
    var root = document.querySelector(".d-wsdp-dev");
    if (root) root.querySelectorAll("[data-wsdp-motion-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-wsdp-motion-btn") === m ? "true" : "false");
    });
  }
  function apply(p) {
    document.documentElement.setAttribute("data-wsdp-preset", p);
    store(KEY, p);
    var root = document.querySelector(".d-wsdp-dev");
    if (root) root.querySelectorAll("[data-wsdp-preset-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-wsdp-preset-btn") === p ? "true" : "false");
    });
    // Re-render open audit windows so preset-dependent inspector state resets.
    if (window.WsAudit && typeof window.WsAudit.windows === "function") {
      window.WsAudit.windows().forEach(function (w) { try { window.WsAudit.renderWindow(w); } catch (e) { /* stale window */ } });
    }
  }
  function note(text) {
    var n = document.querySelector(".d-wsdp-dev-note");
    if (n) n.textContent = text || "";
  }
  var SAMPLE_CODE = [
    "// Fan out two reviewers, then summarize their verdicts.",
    "const brief = ws.blob(\"BRIEF\");",
    "const diff = ws.blob('DIFF');",
    "const kids = [];",
    "for (const tier of [\"code-review-correctness:large\", \"code-review-fit:large\"]) {",
    "  kids.push(ws.agent.spawn_playbook({",
    "    playbook: tier.split(\":\")[0],",
    "    prompt: `${brief}\\n\\n${diff}`,",
    "    label: \"review-\" + kids.length,",
    "    authority: \"read-only\",",
    "  }));",
    "}",
    "/* Notes for the lead */",
    "ws.agenda.set({ key: \"review\", value: { agents: kids.length, at: Date.now() } });",
    "return { spawned: kids.map(k => k.address), notes: ws.blob(\"NOTES\").length };"
  ].join("\n");
  var SAMPLE_BLOBS = {
    BRIEF: "Review the ws/do preview prototype.\nFocus: spawn FX gating, inspector fallbacks.\nReturn: findings with file:line.",
    DIFF: "--- a/dashboard-conv-motion.js\n+++ b/dashboard-conv-motion.js\n@@ -1743 +2205,8 @@\n-      getInstance: getInstance\n+      getInstance: getInstance,\n+      previewSpawnFX: previewSpawnFX",
    NOTES: "{\n  \"owner\": \"lead\",\n  \"due\": \"today\"\n}"
  };
  var SAMPLE_OUT = JSON.stringify({ spawned: ["id:sample-review-0", "id:sample-review-1"], notes: 39 }) +
    "\n\n--- trace (3 calls, 184ms) ---" +
    "\nL6 agent.spawn_playbook ok (88ms) code-review-correctness · review-0" +
    "\nL6 agent.spawn_playbook ok (81ms) code-review-fit · review-1" +
    "\nL14 agenda.set ok (15ms) review";
  function openSample() {
    var A = window.WsAudit;
    if (!A) { note("audit unavailable"); return; }
    var convo = document.getElementById("convo");
    // Latest ws/do in document order: a grouped head, or a flat call row
    // whose tool is a ws/do name (e.g. Gemini mcp_ws_do).
    var M = window.WsConvMotion;
    var isDo = M && typeof M.isDoToolName === "function" ? M.isDoToolName : function () { return false; };
    var cands = convo ? convo.querySelectorAll(".au-do-head[data-do-parent], .au-calls > li:not([data-do-id]) > .au-call-details > summary.au-row[data-call]") : [];
    for (var i = cands.length - 1; i >= 0; i--) {
      var c = cands[i], id = c.getAttribute("data-do-parent");
      if (!id) {
        var tool = c.querySelector(".au-tool");
        if (!tool || !isDo(tool.getAttribute("title") || tool.textContent)) continue;
        id = c.getAttribute("data-call");
      }
      A.openCall(id, c);
      note("latest ws/do");
      return;
    }
    A.openInline({
      kind: "tool_call", subkind: "do", title: "ws/do", tab: "in",
      in: JSON.stringify({ code: SAMPLE_CODE, blobs: SAMPLE_BLOBS, trace: true }, null, 2),
      out: SAMPLE_OUT
    });
    note("synthetic sample");
  }
  // count: undefined replays the latest spawning row's own agent count;
  // a number (×3) also previews that many robot badges on the row.
  // previewSpawnFX measures its target through the layout scheduler
  // (wsReadPhase) and reports through the callback once the swoop starts;
  // replay never reads geometry itself.
  var replayGen = 0;
  function replay(count) {
    var M = window.WsConvMotion;
    var name = PRESETS.filter(function (x) { return x[0] === current(); })[0];
    var mo = MOTIONS.filter(function (x) { return x[0] === currentMotion(); })[0];
    var prefix = (name ? name[2] + " · " : "") + (mo ? mo[1] + " " + mo[2] + " · " : "");
    var gen = ++replayGen;
    var report = function (r) {
      if (gen !== replayGen) return;
      note(prefix + (r.ok ? "FX×" + (r.count || 1) + "→" + r.target : "FX off: " + (r.reason || "unknown")));
    };
    if (!M || typeof M.previewSpawnFX !== "function") { report({ ok: false, reason: "no-engine" }); return; }
    var r = M.previewSpawnFX(current(), count ? { count: count } : null, report);
    if (r && r.pending && gen === replayGen) note(prefix + "FX…");
  }
  function el(tag, cls, text, attrs) {
    var n = document.createElement(tag);
    n.className = cls;
    if (text != null) n.textContent = text;
    if (attrs) Object.keys(attrs).forEach(function (k) { n.setAttribute(k, attrs[k]); });
    return n;
  }
  // Mounts only in the session document (#convo), never in the shell that
  // hosts the ?frame=1 iframe, so exactly one pill exists per page.
  // Docks in the empty #conv-gal header strip (right of the gallery dots),
  // clear of #shell-bottom, the Live source link and the board header.
  // PHASE 2: remove WsDoPreviewDev - switcher mount.
  function mount() {
    if (!document.body || !document.getElementById("convo") || document.querySelector(".d-wsdp-dev")) return;
    var open = store(OPEN_KEY) !== "0";
    var gal = document.getElementById("conv-gal");
    var root = el("div", "d-wsdp-dev", null, { role: "toolbar", "aria-label": "ws/do preview presets", "data-wsdp-open": open ? "1" : "0", "data-wsdp-dock": gal ? "gal" : "page" });
    var tag = el("button", "d-wsdp-dev-btn d-wsdp-dev-tag", "ws/do 시안", { type: "button", "aria-expanded": open ? "true" : "false", title: "Dev-only ws/do preview (sessionStorage)" });
    var body = el("div", "d-wsdp-dev-body");
    PRESETS.forEach(function (p) {
      body.appendChild(el("button", "d-wsdp-dev-btn", p[1], { type: "button", "data-wsdp-preset-btn": p[0], "aria-pressed": "false", title: "Preset " + p[1] + ": " + p[2], "aria-label": "Preset " + p[1] + " " + p[2] }));
    });
    body.appendChild(el("span", "d-wsdp-dev-sep", null, { "aria-hidden": "true" }));
    MOTIONS.forEach(function (m) {
      body.appendChild(el("button", "d-wsdp-dev-btn", m[1], { type: "button", "data-wsdp-motion-btn": m[0], "aria-pressed": "false", title: "Butterfly motion " + m[1] + ": " + m[2] + " (select + replay one butterfly)", "aria-label": "Motion " + m[1] + " " + m[2] }));
    });
    body.appendChild(el("span", "d-wsdp-dev-sep", null, { "aria-hidden": "true" }));
    body.appendChild(el("button", "d-wsdp-dev-btn", "▶ FX", { type: "button", "data-wsdp-act": "fx", title: "Replay the spawn swoop on the latest spawning ws/do row (its own agent count)" }));
    body.appendChild(el("button", "d-wsdp-dev-btn", "×3", { type: "button", "data-wsdp-act": "fx3", title: "Replay a 3-agent spawn swoop and preview 3 robot badges on the row" }));
    body.appendChild(el("button", "d-wsdp-dev-btn", "Sample", { type: "button", "data-wsdp-act": "sample", title: "Sample ws/do Audit: open the latest ws/do call, or a synthetic sample" }));
    body.appendChild(el("span", "d-wsdp-dev-note", null, { "aria-live": "polite" }));
    root.appendChild(tag);
    root.appendChild(body);
    root.addEventListener("click", function (e) {
      // Never reach the audit outside-click closer: Sample would otherwise
      // close the window it just opened, and presets must not close it.
      e.stopPropagation();
      var t = e.target && e.target.closest ? e.target.closest("button") : null;
      if (!t) return;
      if (t === tag) {
        var next = root.getAttribute("data-wsdp-open") === "1" ? "0" : "1";
        root.setAttribute("data-wsdp-open", next);
        tag.setAttribute("aria-expanded", next === "1" ? "true" : "false");
        store(OPEN_KEY, next);
        return;
      }
      var p = t.getAttribute("data-wsdp-preset-btn");
      if (p) { apply(p); replay(); return; }
      var mv = t.getAttribute("data-wsdp-motion-btn");
      if (mv) { applyMotion(mv); replay(1); return; }
      var act = t.getAttribute("data-wsdp-act");
      if (act === "fx") replay();
      else if (act === "fx3") replay(3);
      else if (act === "sample") openSample();
    });
    (gal || document.body).appendChild(root);
    apply(current());
    applyMotion(currentMotion());
  }
  // PHASE 2: remove WsDoPreviewDev - :root[data-wsdp-preset] styles hook
  // (and its .d-wsdp-dev* / preset rules in dashboard-conv-motion.css).
  if (typeof document !== "undefined" && document && document.documentElement && typeof document.documentElement.setAttribute === "function") {
    document.documentElement.setAttribute("data-wsdp-preset", current());
    document.documentElement.setAttribute("data-wsdp-motion", currentMotion());
    if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", mount, { once: true });
    else mount();
  }
  return { apply: apply, current: current, applyMotion: applyMotion, currentMotion: currentMotion, openSample: openSample, replay: replay };
})();
