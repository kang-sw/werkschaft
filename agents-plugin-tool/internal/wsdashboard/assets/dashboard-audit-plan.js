  // --- audit view phase 2: hidden-event rows, (607)/(681) UTC paging, keys ---
  var AU_EVENT_PAGE_LIMIT = 200;
  // One interval fetch reads at most this many pages, newest first; a fetch
  // with no lower bound reads one. The rows follow the loaded history, not the
  // whole audit store, so a capped fetch reports the floor it reached.
  var AU_MAX_INTERVAL_PAGES = 10;
  var AU_HIDDEN_KINDS = [
    { kind: "thinking", i18n: "js.audit.kind.thinking" },
    { kind: "hook", i18n: "js.audit.kind.hook" },
    { kind: "system_reminder", i18n: "js.audit.kind.reminder" },
    { kind: "subagent", i18n: "js.audit.kind.subagent" },
    { kind: "compaction", i18n: "js.audit.kind.compaction" },
    { kind: "system", i18n: "js.audit.kind.system" },
    { kind: "other", i18n: "js.audit.kind.unmapped" }
  ];
  var AU_HIDDEN_SET = Object.create(null);
  for (var ahi = 0; ahi < AU_HIDDEN_KINDS.length; ahi++) {
    AU_HIDDEN_SET[AU_HIDDEN_KINDS[ahi].kind] = AU_HIDDEN_KINDS[ahi];
  }

  function auIsHiddenAuditKind(kind) {
    return !!AU_HIDDEN_SET[kind];
  }

  function auIsSessionStartEvent(ev) {
    if (!ev || ev.kind !== "system") return false;
    var sub = String(ev.subkind || "").toLowerCase();
    return sub === "system_prompt" || sub === "session_start" || sub === "init" || sub === "system:init" || sub.indexOf("system_prompt") >= 0;
  }

  // A sort or plan pass parses the same stamps again and again: parsed values
  // are kept by raw string (bounded, oldest dropped first) and handed out as copies.
  var AU_PARSE_CACHE_MAX = 8192, AU_PARSE_CACHE_TRIM = 2048;
  var auParseCache = new Map();
  function auParseRFC3339Ns(raw) {
    if (typeof raw !== "string" || !raw) return null;
    var hit = auParseCache.get(raw);
    if (hit === undefined) {
      hit = auParseRFC3339NsRaw(raw);
      if (auParseCache.size >= AU_PARSE_CACHE_MAX) {
        var drop = AU_PARSE_CACHE_TRIM;
        for (var k of auParseCache.keys()) { if (drop-- <= 0) break; auParseCache.delete(k); }
      }
      auParseCache.set(raw, hit);
    }
    return hit ? { ms: hit.ms, ns: hit.ns } : null;
  }

  function auParseRFC3339NsRaw(raw) {
    var m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(Z|([+-])(\d{2}):(\d{2}))$/.exec(raw.trim());
    if (!m) return null;
    var frac = (m[7] || "") + "000000000";
    var msPart = Number(frac.slice(0, 3));
    var subNs = Number(frac.slice(3, 9));
    var ms = Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]), Number(m[4]), Number(m[5]), Number(m[6])) + msPart;
    if (m[8] !== "Z") {
      var off = (Number(m[10]) * 60 + Number(m[11])) * 60000;
      ms += m[9] === "+" ? -off : off;
    }
    if (!isFinite(ms) || !isFinite(subNs)) return null;
    return { ms: ms, ns: subNs };
  }

  function auCmpNs(a, b) {
    if (!a && !b) return 0;
    if (!a) return -1;
    if (!b) return 1;
    if (a.ms !== b.ms) return a.ms < b.ms ? -1 : 1;
    if (a.ns !== b.ns) return a.ns < b.ns ? -1 : 1;
    return 0;
  }

  function auCmpStrNs(aRaw, bRaw) {
    return auCmpNs(auParseRFC3339Ns(aRaw), auParseRFC3339Ns(bRaw));
  }

  function auCmpAuditEvent(a, b) {
    var ct = auCmpStrNs(a && a.at, b && b.at);
    if (ct !== 0) return ct;
    var sa = Number(a && a.seq || 0), sb = Number(b && b.seq || 0);
    if (sa !== sb) return sa < sb ? -1 : 1;
    var ia = String(a && a.id || ""), ib = String(b && b.id || "");
    if (ia === ib) return 0;
    return ia < ib ? -1 : 1;
  }

  function auHiddenKindLabel(kind) {
    var meta = AU_HIDDEN_SET[kind];
    if (meta && typeof wsT === "function") return wsT(meta.i18n);
    return kind || "event";
  }

  function auFormatHiddenPreview(ev, fmtBytesFn) {
    if (!ev) return "";
    var parts = [];
    if (ev.subkind) parts.push(String(ev.subkind));
    if (ev.title) parts.push(String(ev.title));
    if (!parts.length && fmtBytesFn) {
      var bytes = ev.out_bytes || ev.in_bytes || 0;
      if (bytes > 0) parts.push(fmtBytesFn(bytes));
    }
    if (!parts.length && ev.id) parts.push(String(ev.id));
    return parts.join(" · ");
  }

  function auEventOwnerKind(ev) {
    var sub = String(ev.subkind || "");
    if (ev.kind === "compaction" || sub === "compact_failed") return "compaction";
    if (sub === "api_retry") return "retry";
    if (sub === "request:session/request_permission" ||
        /^control_request:can_use_tool$|^request:.*requestApproval/i.test(sub)) return "approval";
    if (ev.kind === "subagent" && (sub.indexOf("task_") === 0 || sub.indexOf("launch_") === 0)) return "subagent";
    return "";
  }

  function auNearestOwner(owners, ev, boundary, used) {
    var at = auParseRFC3339Ns(ev.at);
    var nearest = null, distance = Infinity;
    for (var i = 0; i < owners.length; i++) {
      var owner = owners[i];
      if (owner.kind !== boundary || (used && used.has(owner.el))) continue;
      if (boundary === "approval" && owner.call && ev.call_id) {
        if (owner.call === ev.call_id) return owner;
        continue;
      }
      if (boundary === "compaction" && owner.failed !== (ev.subkind === "compact_failed")) continue;
      if (!owner.at || !at) continue;
      var delta = Math.abs(owner.at.ms - at.ms + (owner.at.ns - at.ns) / 1000000);
      // The wire event and the corresponding ring entry are stamped separately.
      if (delta <= 2000 && delta < distance) {
        distance = delta;
        nearest = owner;
      }
    }
    return nearest;
  }

  function auInterleavePlan(entries, events, renderedCallIds, owners) {
    owners = owners || [];
    var sorted = events.filter(function (ev) { return ev && ev.id; }).slice().sort(auCmpAuditEvent);
    var attached = Object.create(null), standalone = [], boundaryItems = new Map(), owned = new Map();
    var callSummaries = Object.create(null), attachmentCalls = Object.create(null);
    var completedTasks = Object.create(null), seenBoundaries = new Set();
    var turnEntries = entries.filter(function (ent) { return ent.turn; });
    var lastTurnAt = turnEntries.length ? turnEntries[turnEntries.length - 1].at : "";
    var retry = owners.find(function (owner) { return owner.kind === "retry"; });

    // Associate the active retry with its newest event in this turn. The
    // phase start is shared with other live states, so it is no retry timestamp.
    for (var i = sorted.length - 1; i >= 0; i--) {
      var ev = sorted[i], kind = auEventOwnerKind(ev);
      if (ev.kind === "tool_call" && ev.call_id) {
        callSummaries[ev.call_id] = ev;
        (ev.attached || []).forEach(function (id) { attachmentCalls[id] = ev.call_id; });
      }
      var owner = null;
      if (kind === "approval" || kind === "compaction" || ev.subkind === "task_notification" || ev.subkind === "launch_completed" || ev.subkind === "launch_failed") {
        owner = auNearestOwner(owners, ev, kind, seenBoundaries);
      } else if (kind === "retry" && retry && !seenBoundaries.has(retry.el) && (!lastTurnAt || auCmpStrNs(ev.at, lastTurnAt) > 0)) {
        owner = retry;
      }
      if (!owner) continue;
      owned.set(ev.id, owner);
      seenBoundaries.add(owner.el);
      if (kind === "subagent" && ev.agent_id) completedTasks[ev.agent_id] = { owner: owner, at: ev.at };
    }

    var start = null, turns = new Map(), entryIndex = 0;
    var windows = turnEntries.map(function (turn, i) {
      var lower = auParseRFC3339Ns(turn.turnStart);
      if (lower) lower.ms -= 2000;
      return { turn: turn, lower: lower, end: auParseRFC3339Ns(turn.at),
        previous: i ? auParseRFC3339Ns(turnEntries[i - 1].at) : null };
    });
    function owningTurn(atRaw) {
      var at = auParseRFC3339Ns(atRaw);
      if (!at) return null;
      for (var i = 0; i < windows.length; i++) {
        var w = windows[i];
        // Keep the strict previous-end test separate to preserve nanoseconds
        // and let the earlier footer own an equal boundary exactly once.
        if (w.lower && w.end && auCmpNs(at, w.lower) >= 0 && auCmpNs(at, w.end) <= 0 &&
            (!w.previous || auCmpNs(at, w.previous) > 0)) return w.turn;
      }
      return null;
    }
    var turnItems = function (turn) {
      var footer = turn.footer || turn.el;
      if (!turns.has(footer)) {
        var list = [];
        list.auditCounts = Object.create(null);
        turns.set(footer, list);
      }
      return turns.get(footer);
    };
    var attach = function (call, event) {
      if (!attached[call]) attached[call] = [];
      attached[call].push(event);
    };

    for (var j = 0; j < sorted.length; j++) {
      var row = sorted[j];
      if (!auIsHiddenAuditKind(row.kind)) continue;
      var turn = owningTurn(row.at), timeline = turn ? turnItems(turn) : null;
      if (timeline && row.subkind !== "tool_progress") {
        timeline.auditCounts[row.kind] = (timeline.auditCounts[row.kind] || 0) + 1;
      }
      var ownerKind = auEventOwnerKind(row);
      var target = owned.get(row.id);
      var task = ownerKind === "subagent" && completedTasks[row.agent_id];
      if (!target && task && auCmpStrNs(row.at, task.at) <= 0) target = task.owner;
      if (target) {
        if (!boundaryItems.has(target.el)) boundaryItems.set(target.el, []);
        boundaryItems.get(target.el).push(row);
        continue;
      }
      var call = row.call_id || attachmentCalls[row.id] || row.parent_id;
      if ((!ownerKind || ownerKind === "approval") && call && renderedCallIds[call]) {
        attach(call, row);
        continue;
      }
      if (row.subkind === "tool_progress") continue;
      if (!start && auIsSessionStartEvent(row)) {
        start = row;
        standalone.unshift({ event: row, sysStart: true, beforeIndex: 0 });
        continue;
      }
      if (timeline) {
        timeline.push({ event: row, at: row.at, seq: row.seq });
        continue;
      }
      // Events outside every measured turn window remain standalone, including
      // inter-turn compaction and turns whose duration was not observed.
      while (entryIndex < entries.length && (!entries[entryIndex].at || auCmpStrNs(entries[entryIndex].at, row.at) <= 0)) entryIndex++;
      standalone.push({ event: row, sysStart: false, beforeIndex: entryIndex });
    }

    function placeSource(source) {
      var turn = owningTurn(source.at);
      if (turn) turnItems(turn).push(source);
      // An unassigned source stays at its original chronological DOM position.
    }
    for (var n = 0; n < entries.length; n++) {
      var ent = entries[n];
      if (ent.tools) {
        ent.tools.forEach(function (tool) {
          var summary = callSummaries[tool.call];
          placeSource({ source: tool.el, tool: true, key: tool.key, at: summary ? summary.at : ent.at, seq: summary && summary.seq });
        });
      } else if (ent.turn) {
        turnItems(ent);
      } else if (ent.source) {
        placeSource({ source: ent.source, key: ent.key, at: ent.at });
      }
    }
    turns.forEach(function (list) { list.sort(auCmpAuditEvent); });
    return { attached: attached, standalone: standalone, boundaryItems: boundaryItems, turns: turns };
  }

  var AU_COUNTED_KINDS = [
    { kind: "system", i18n: "js.audit.kind.system" },
    { kind: "hook", i18n: "js.audit.kind.hook" },
    { kind: "system_reminder", i18n: "js.audit.kind.reminder" },
    { kind: "thinking", i18n: "js.audit.kind.thinking" },
    { kind: "subagent", i18n: "js.audit.kind.subagent" },
    { kind: "compaction", i18n: "js.audit.kind.compaction" },
    { kind: "other", i18n: "js.audit.kind.unmapped" }
  ];

  function auTurnLabel(items) {
    var counts = items.auditCounts, parts = [];
    AU_COUNTED_KINDS.forEach(function (kind) {
      if (counts[kind.kind]) parts.push(wsT(kind.i18n) + " " + counts[kind.kind]);
    });
    return parts.join(" · ");
  }
