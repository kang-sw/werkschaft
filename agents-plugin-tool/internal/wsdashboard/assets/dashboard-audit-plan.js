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

  // Raw protocol / transport KindSystem frames recorded by adapters (JSON-RPC
  // acks, usage/config/mode/session state sync, lifecycle frames). Filtered out
  // of inline .centries rows and turn-footer counts while remaining intact in
  // the audit store and floating audit inspector.
  var AU_PROTOCOL_NOISE_SUBKINDS = {
    response: 1,
    "response:error": 1,
    usage: 1,
    usage_update: 1,
    token_count: 1,
    config_option_update: 1,
    available_commands_update: 1,
    current_mode_update: 1,
    session_info_update: 1,
    session_info_changed: 1,
    thinking_level_changed: 1,
    plan: 1,
    keep_alive: 1,
    status: 1,
    steer_ack: 1,
    user_taken: 1,
    turn_start: 1,
    turn_end: 1,
    agent_start: 1,
    agent_end: 1,
    agent_settled: 1,
    compaction_start: 1,
    provider_response: 1,
    result: 1,
    control_response: 1,
    control_cancel_request: 1,
    command_lifecycle: 1,
    local_command: 1,
    compact_summary: 1,
    synthetic_user: 1,
    thinking_tokens: 1
  };

  // Keep the small set of meaningful system notices visible inline. Other
  // non-empty KindSystem subtypes are adapter/raw protocol frames and should
  // stay available in the audit store without flooding the conversation rail.
  // Retry rows (api_retry, pi auto_retry_*) stay visible through
  // auEventOwnerKind; pi notify / summarization retries and the daemon's
  // post-rotation context-floor advisories are kept here.
  var AU_SYSTEM_INLINE_KEEP_SUBKINDS = {
    audit_loss: 1,
    compact_boundary: 1,
    compact_failed: 1,
    compaction_failed: 1,
    compaction_floor_high: 1,
    compaction_floor_warning: 1,
    error: 1,
    notice: 1,
    notify: 1,
    summarization_retry_attempt_start: 1,
    summarization_retry_scheduled: 1,
    tool_progress: 1
  };

  function auIsThinkingIncomplete(ev) {
    if (!ev) return false;
    if (ev.incomplete) return true;
    var st = ev.stored_trunc;
    return !!(st && (st.in || st.out || st.raw));
  }

  function auIsSuppressedAuditEvent(ev) {
    if (!ev) return false;
    if (ev.kind === "thinking") {
      if (auIsThinkingIncomplete(ev)) return false;
      if (ev.signature_only === true) return true;
      if (ev.thinking_empty === true) return true;
      if (ev.thinking_empty === false) return false;
      // Preserve legacy summaries with missing byte counts or real content;
      // hide only when explicit zero counts or redacted subkind prove empty.
      var hasText = !!(String(ev.title || "").trim() || String(ev.in || "").trim() ||
        String(ev.out || "").trim() || ev.has_out);
      if (hasText) return false;
      if (typeof ev.in_bytes === "number" && typeof ev.out_bytes === "number" &&
          ev.in_bytes <= 0 && ev.out_bytes <= 0) {
        return true;
      }
      return String(ev.subkind || "").trim().toLowerCase() === "redacted" &&
        !(ev.in_bytes > 0) && !(ev.out_bytes > 0);
    }
    if (ev.kind === "hook") {
      var h = ev.hook;
      if (!h || typeof h !== "object") return false;
      if (h.silent_success === true) return true;
      var phase = String(h.phase || "").trim().toLowerCase();
      return phase === "started" || phase === "hook_started";
    }
    return false;
  }

  function auIsProtocolNoiseEvent(ev) {
    if (!ev || ev.kind !== "system") return false;
    if (auIsSessionStartEvent(ev) || auEventOwnerKind(ev)) return false;
    var sub = String(ev.subkind || "").trim().toLowerCase();
    if (!sub) return false;
    if (AU_PROTOCOL_NOISE_SUBKINDS[sub]) return true;
    if (sub.indexOf("request:") === 0 || sub.indexOf("control_request:") === 0 ||
        sub.indexOf("result:") === 0 || sub.indexOf("item:") === 0) return true;
    if (sub.indexOf("/") >= 0) return true;
    return !AU_SYSTEM_INLINE_KEEP_SUBKINDS[sub];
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

  function auT(key) {
    return typeof wsT === "function" ? wsT.apply(null, arguments) : key;
  }

  function auHiddenKindLabel(kind) {
    var meta = AU_HIDDEN_SET[kind];
    if (meta && typeof wsT === "function") return wsT(meta.i18n);
    return kind || "event";
  }

  function auExtractReadableText(raw, depth) {
    if (raw == null) return "";
    var s = String(raw).trim();
    if (!s) return "";
    var d = depth || 0;
    if (s.charAt(0) === "{") {
      if (d >= 2) return "";
      try {
        var obj = JSON.parse(s);
        if (obj && typeof obj === "object" && !Array.isArray(obj)) {
          var keys = ["message", "text", "reason", "systemMessage", "content", "output", "stderr", "stdout", "additionalContext"];
          for (var i = 0; i < keys.length; i++) {
            if (typeof obj[keys[i]] === "string") {
              var extracted = auExtractReadableText(obj[keys[i]], d + 1);
              if (extracted) return extracted;
            }
          }
          if (obj.run && typeof obj.run === "object") {
            if (typeof obj.run.statusMessage === "string") {
              var sm = auExtractReadableText(obj.run.statusMessage, d + 1);
              if (sm) return sm;
            }
            if (Array.isArray(obj.run.entries)) {
              for (var e = 0; e < obj.run.entries.length; e++) {
                var ent = obj.run.entries[e];
                var em = typeof ent === "string" ? auExtractReadableText(ent, d + 1)
                  : (ent && typeof ent === "object" ? auExtractReadableText(JSON.stringify(ent), d + 1) : "");
                if (em) return em;
              }
            }
            if (typeof obj.run.status === "string" && obj.run.status && obj.run.status !== "completed") {
              return auExtractReadableText(obj.run.status, d + 1);
            }
            if (typeof obj.run.outcome === "string" && obj.run.outcome && obj.run.outcome !== "success") {
              return auExtractReadableText(obj.run.outcome, d + 1);
            }
            if (typeof obj.run.exitCode === "number" && isFinite(obj.run.exitCode) && obj.run.exitCode !== 0) {
              return auT("js.audit.hook.exit", obj.run.exitCode);
            }
          }
        }
      } catch (err) {
        if (/^\{\s*(?:"|\}|$)/.test(s)) return "";
        return s.split(/\r?\n/)[0].trim();
      }
      return "";
    }
    if (s.charAt(0) === "[") {
      try {
        if (Array.isArray(JSON.parse(s))) return "";
      } catch (err2) {
        if (/^\[\s*(?:\{|"(?:[^"\\]|\\.)*"\s*(?:,|\]|$)|\]|\d+\s*,|true\s*,|false\s*,|null\s*,)/.test(s)) return "";
      }
    }
    var lines = s.split(/\r?\n/);
    for (var l = 0; l < lines.length; l++) {
      var line = lines[l].trim();
      if (line) return line;
    }
    return "";
  }

  function auFormatHiddenPreview(ev, fmtBytesFn) {
    if (!ev) return "";
    var parts = [];
    var sub = ev.subkind ? auExtractReadableText(ev.subkind) : "";
    if (sub) parts.push(sub);
    if (ev.kind === "thinking") {
      if (auIsThinkingIncomplete(ev)) parts.push(auT("js.audit.thinking.incomplete"));
      var tTitle = ev.title ? auExtractReadableText(ev.title) : "";
      if (tTitle && parts.indexOf(tTitle) < 0) parts.push(tTitle);
    } else if (ev.kind === "hook") {
      var h = ev.hook;
      if (h && typeof h === "object") {
        var detailCount = 0;
        var status = auExtractReadableText(h.status);
        var outcome = auExtractReadableText(h.outcome);
        var phase = auExtractReadableText(h.phase);
        var msg = auExtractReadableText(h.message);
        var hasExit = typeof h.exit_code === "number" && isFinite(h.exit_code);
        if (status && status !== "completed") { parts.push(status); detailCount++; }
        if (outcome && outcome !== "success" && outcome !== status) { parts.push(outcome); detailCount++; }
        if (hasExit && h.exit_code !== 0) { parts.push(auT("js.audit.hook.exit", h.exit_code)); detailCount++; }
        if (msg) { parts.push(msg); detailCount++; }
        if (!detailCount) {
          if (status) parts.push(status);
          else if (outcome) parts.push(outcome);
          else if (hasExit) parts.push(auT("js.audit.hook.exit", h.exit_code));
          else if (phase) parts.push(phase);
        }
      }
      if (parts.length === (sub ? 1 : 0) && ev.title) {
        var hTitle = auExtractReadableText(ev.title);
        if (hTitle && parts.indexOf(hTitle) < 0) parts.push(hTitle);
      }
    } else {
      var title = ev.title ? auExtractReadableText(ev.title) : "";
      if (title) parts.push(title);
    }
    if (!parts.length && fmtBytesFn) {
      var bytes = ev.out_bytes || ev.in_bytes || 0;
      if (bytes > 0) parts.push(fmtBytesFn(bytes));
    }
    if (!parts.length) parts.push(auHiddenKindLabel(ev.kind));
    return parts.join(" · ");
  }

  function auEventOwnerKind(ev) {
    var sub = String(ev.subkind || "");
    if (ev.kind === "compaction" || sub === "compact_failed" || sub === "compaction_failed") return "compaction";
    // pi auto_retry_* drive the same live retry state as Claude api_retry.
    if (sub === "api_retry" || sub === "auto_retry_start" || sub === "auto_retry_end") return "retry";
    if (sub === "request:session/request_permission" ||
        /^control_request:can_use_tool$|^request:.*requestApproval/i.test(sub)) return "approval";
    if (ev.kind === "subagent") return "subagent";
    return "";
  }

  var AU_COMPACT_PRE_MS = 300000;
  var AU_COMPACT_POST_SKEW_MS = 10000;
  var AU_COMPACT_START_SKEW_MS = 2000;

  function auDeltaMs(a, b) {
    return (a.ms - b.ms) + (a.ns - b.ns) / 1000000;
  }

  function auIsCompactionFail(ev) {
    return ev.subkind === "compact_failed" || ev.subkind === "compaction_failed";
  }

  function auIsCompactionStart(ev) {
    return /^(pre[_-]?compact|compact(?:ion)?[_-]?start)/i.test(String(ev.subkind || ""));
  }

  function auIsCompactionEnd(ev) {
    if (auIsCompactionFail(ev)) return true;
    return /^(post[_-]?compact|compact_boundary|compact(?:ion)?[_-]?(?:end|done|complete)|auto|manual)$/i.test(String(ev.subkind || ""));
  }

  function auIsCompactionUnlabeledEnd(ev) {
    if (!ev || ev.kind !== "compaction") return false;
    if (auIsCompactionStart(ev) || auIsCompactionFail(ev)) return false;
    return !String(ev.subkind || "").trim();
  }

  function auAssignCompactionOwners(sorted, owners, owned) {
    var allDividers = [];
    for (var ad = 0; ad < owners.length; ad++) {
      var ao = owners[ad];
      if (ao && ao.kind === "compaction" && ao.at) allDividers.push(ao);
    }
    if (!allDividers.length) return;
    allDividers.sort(function (a, b) { return auCmpNs(a.at, b.at); });

    for (var f = 0; f < 2; f++) {
      var failed = f === 1;
      var dividers = [];
      for (var d = 0; d < allDividers.length; d++) {
        if (!!allDividers[d].failed === failed) dividers.push(allDividers[d]);
      }
      if (!dividers.length) continue;

      var compEvents = [];
      for (var e = 0; e < sorted.length; e++) {
        var ev = sorted[e];
        if (auEventOwnerKind(ev) !== "compaction" || auIsCompactionFail(ev) !== failed) continue;
        var parsed = auParseRFC3339Ns(ev.at);
        if (!parsed) continue;
        compEvents.push({
          ev: ev,
          at: parsed,
          isStart: auIsCompactionStart(ev),
          isEnd: auIsCompactionEnd(ev),
          isUnlabeledEnd: auIsCompactionUnlabeledEnd(ev)
        });
      }
      if (!compEvents.length) continue;

      // Step 1: Partition compaction audit events into causal cycles before
      // matching dividers so cycle N+1 events never split across dividers.
      var cycles = [], cur = null;
      for (var i = 0; i < compEvents.length; i++) {
        var item = compEvents[i];
        var startNew = !cur || item.isStart;
        if (!startNew) {
          var startSkew = cur.hasStart ? AU_COMPACT_START_SKEW_MS : AU_COMPACT_POST_SKEW_MS;
          var cycleDone = cur.closed || cur.hasUnlabeledEnd;
          if (auDeltaMs(item.at, cur.startAt) > AU_COMPACT_PRE_MS) {
            startNew = true;
          } else if (cur.closed && auDeltaMs(item.at, cur.lastAt) > AU_COMPACT_POST_SKEW_MS) {
            startNew = true;
          } else {
            // Split if a divider already completed the current cycle and this
            // event arrived after that divider's post-skew window, or if a
            // distinct later divider clearly belongs to this event.
            var prevDiv = null, prevDist = Infinity;
            for (var k = 0; k < dividers.length; k++) {
              var div = dividers[k];
              var afterStart = auDeltaMs(div.at, cur.startAt) >= -startSkew && auDeltaMs(div.at, cur.startAt) <= AU_COMPACT_PRE_MS;
              var afterLast = auDeltaMs(div.at, cur.lastAt) >= -AU_COMPACT_POST_SKEW_MS;
              if (afterStart && afterLast && auDeltaMs(item.at, div.at) > AU_COMPACT_POST_SKEW_MS) {
                startNew = true;
                break;
              }
              if (cycleDone) {
                var dLast = Math.abs(auDeltaMs(div.at, cur.lastAt));
                if (dLast <= AU_COMPACT_POST_SKEW_MS && dLast < prevDist) {
                  prevDiv = div;
                  prevDist = dLast;
                }
              }
            }
            if (!startNew && cycleDone && prevDiv) {
              var prevToItem = Math.abs(auDeltaMs(prevDiv.at, item.at));
              for (var k2 = 0; k2 < dividers.length; k2++) {
                var div2 = dividers[k2];
                if (div2 === prevDiv) continue;
                var dItem = Math.abs(auDeltaMs(div2.at, item.at));
                if (dItem <= AU_COMPACT_POST_SKEW_MS && dItem < prevToItem) {
                  startNew = true;
                  break;
                }
              }
            }
          }
        }
        if (startNew) {
          cur = { events: [], startAt: item.at, lastAt: item.at, endAt: null, hasStart: false, closed: false, hasUnlabeledEnd: false };
          cycles.push(cur);
        }
        cur.events.push(item.ev);
        cur.lastAt = item.at;
        if (item.isStart) cur.hasStart = true;
        if (item.isEnd) { cur.closed = true; cur.endAt = item.at; }
        if (item.isUnlabeledEnd) { cur.hasUnlabeledEnd = true; if (!cur.closed) cur.endAt = item.at; }
      }

      // Step 2: Assign each whole cycle to at most one eligible unused divider.
      var usedDividers = new Set();
      var divCursor = 0;
      for (var c = 0; c < cycles.length; c++) {
        var cyc = cycles[c];
        var anchor = cyc.endAt || cyc.lastAt;
        var minDivSkew = cyc.hasStart ? AU_COMPACT_START_SKEW_MS : AU_COMPACT_POST_SKEW_MS;
        var nextCycleStart = c + 1 < cycles.length ? cycles[c + 1].startAt : null;
        var firstDivAfterEnd = null;
        if (cyc.closed) {
          while (divCursor < allDividers.length && auCmpNs(allDividers[divCursor].at, cyc.endAt) <= 0) {
            divCursor++;
          }
          if (divCursor < allDividers.length) firstDivAfterEnd = allDividers[divCursor];
        }
        var best = null, bestDist = Infinity;
        for (var m = 0; m < dividers.length; m++) {
          var cand = dividers[m];
          if (usedDividers.has(cand.el)) continue;
          // Divider cannot precede the cycle start or its latest event beyond skew.
          if (auDeltaMs(cand.at, cyc.startAt) < -minDivSkew) continue;
          if (auDeltaMs(cand.at, cyc.lastAt) < -AU_COMPACT_POST_SKEW_MS) continue;
          if (auDeltaMs(cand.at, cyc.startAt) > AU_COMPACT_PRE_MS) continue;
          if (cyc.closed && auDeltaMs(cand.at, cyc.endAt) > AU_COMPACT_POST_SKEW_MS) {
            // Historical slow rotations persisted before the backend re-stamp fix
            // (16823feb99) can trail cyc.endAt past AU_COMPACT_POST_SKEW_MS; accept
            // a trailing divider (within AU_COMPACT_PRE_MS) only with no later
            // cycle or intervening compaction divider between cyc.endAt and cand.at.
            if (nextCycleStart && auCmpNs(nextCycleStart, cand.at) <= 0) continue;
            if (firstDivAfterEnd && auCmpNs(firstDivAfterEnd.at, cand.at) < 0) continue;
          }
          var dist = Math.abs(auDeltaMs(cand.at, anchor));
          if (dist < bestDist) {
            bestDist = dist;
            best = cand;
          }
        }
        if (!best) continue;
        usedDividers.add(best.el);
        for (var q = 0; q < cyc.events.length; q++) {
          owned.set(cyc.events[q].id, best);
        }
      }
    }
  }

  function auNearestOwner(owners, ev, boundary, used, maxDeltaMs) {
    var at = auParseRFC3339Ns(ev.at);
    var limit = typeof maxDeltaMs === "number" ? maxDeltaMs : (boundary === "compaction" ? 300000 : 2000);
    var nearest = null, distance = Infinity;
    var isCompactionFail = auIsCompactionFail(ev);
    for (var i = 0; i < owners.length; i++) {
      var owner = owners[i];
      if (owner.kind !== boundary || (used && used.has(owner.el))) continue;
      if (boundary === "approval" && owner.call && ev.call_id) {
        if (owner.call === ev.call_id) return owner;
        continue;
      }
      if (boundary === "compaction" && owner.failed !== isCompactionFail) continue;
      if (!owner.at || !at) continue;
      var delta = Math.abs(auDeltaMs(owner.at, at));
      // The wire event and the corresponding ring entry are stamped separately.
      if (delta <= limit && delta < distance) {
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
    var attachmentCalls = Object.create(null);
    var completedTasks = Object.create(null), seenBoundaries = new Set();
    var turnEntries = entries.filter(function (ent) { return ent.turn; });
    var lastTurnAt = turnEntries.length ? turnEntries[turnEntries.length - 1].at : "";
    var retry = owners.find(function (owner) { return owner.kind === "retry"; });

    // Establish compaction-cycle ownership before assigning events so events
    // from cycle N+1 never attach backward to divider N or split across dividers.
    auAssignCompactionOwners(sorted, owners, owned);

    // Associate the active retry with its newest event in this turn. The
    // phase start is shared with other live states, so it is no retry timestamp.
    for (var i = sorted.length - 1; i >= 0; i--) {
      var ev = sorted[i], kind = auEventOwnerKind(ev);
      if (ev.kind === "tool_call" && ev.call_id) {
        (ev.attached || []).forEach(function (id) { attachmentCalls[id] = ev.call_id; });
      }
      var owner = null;
      if (kind === "compaction") {
        continue;
      } else if (kind === "approval") {
        owner = auNearestOwner(owners, ev, "approval", seenBoundaries, 2000);
      } else if (ev.subkind === "task_notification" || ev.subkind === "launch_completed" || ev.subkind === "launch_failed") {
        owner = auNearestOwner(owners, ev, "subagent", seenBoundaries, 2000) ||
          auNearestOwner(owners, ev, "subagent", null, 30000);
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
    // Completed-turn range (prevTurn.at, turn.at] used as a fallback for
    // thinking and subagent audit events when turnStart is absent or thinking
    // began earlier than the 2s slack, preventing standalone leaks.
    function coveringTurn(atRaw) {
      var at = auParseRFC3339Ns(atRaw);
      if (!at) return null;
      for (var i = 0; i < windows.length; i++) {
        var w = windows[i];
        if (w.end && auCmpNs(at, w.end) <= 0 && (!w.previous || auCmpNs(at, w.previous) > 0)) return w.turn;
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
      if (auIsProtocolNoiseEvent(row) || auIsSuppressedAuditEvent(row)) continue;
      var turn = owningTurn(row.at);
      if (!turn && row.kind === "thinking") turn = coveringTurn(row.at);
      var timeline = turn ? turnItems(turn) : null;
      if (timeline && row.subkind !== "tool_progress") {
        timeline.auditCounts[row.kind] = (timeline.auditCounts[row.kind] || 0) + 1;
      }
      var ownerKind = auEventOwnerKind(row);
      var target = owned.get(row.id);
      if (!target && ownerKind === "subagent") {
        var task = completedTasks[row.agent_id];
        if (task && auCmpStrNs(row.at, task.at) <= 0) target = task.owner;
      }
      if (target) {
        if (!boundaryItems.has(target.el)) boundaryItems.set(target.el, []);
        boundaryItems.get(target.el).push(row);
        continue;
      }
      var call = row.call_id || attachmentCalls[row.id] || row.parent_id;
      if ((!ownerKind || ownerKind === "approval" || ownerKind === "subagent") && call && renderedCallIds[call]) {
        attach(call, row);
        continue;
      }
      if (row.subkind === "tool_progress") continue;
      if (!start && auIsSessionStartEvent(row)) {
        start = row;
        standalone.unshift({ event: row, sysStart: true, beforeIndex: 0 });
        continue;
      }
      if (!timeline && ownerKind === "subagent") {
        var nearSub = auNearestOwner(owners, row, "subagent", null, 30000);
        if (nearSub) {
          if (!boundaryItems.has(nearSub.el)) boundaryItems.set(nearSub.el, []);
          boundaryItems.get(nearSub.el).push(row);
          continue;
        }
        var subTurn = coveringTurn(row.at);
        if (subTurn) {
          timeline = turnItems(subTurn);
          timeline.auditCounts[row.kind] = (timeline.auditCounts[row.kind] || 0) + 1;
        }
      }
      if (timeline) {
        timeline.push({ event: row, at: row.at, seq: row.seq });
        continue;
      }
      // Events outside every measured turn window remain standalone, including
      // inter-turn compaction without a divider and live in-flight subagents.
      while (entryIndex < entries.length && (!entries[entryIndex].at || auCmpStrNs(entries[entryIndex].at, row.at) <= 0)) entryIndex++;
      standalone.push({ event: row, sysStart: false, beforeIndex: entryIndex });
    }

    // Keep .turnline > .conv-audit-items strictly for hidden audit events;
    // do not clone inline tools, whiteboard cards, mail cards, or messages.
    for (var n = 0; n < entries.length; n++) {
      var ent = entries[n];
      if (ent.turn) turnItems(ent);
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

  function auEventHasOut(ev) {
    if (!ev) return false;
    return !!((typeof ev.out_bytes === "number" && ev.out_bytes > 0) || ev.has_out || ev.out ||
      (ev.stored_trunc && ev.stored_trunc.out) || (ev.redacted && ev.redacted.out));
  }

  function auEventIsEstimated(ev) {
    return !!(ev && (ev.estimated || (ev.meta && ev.meta.estimated)));
  }

  function auSelectCompactionPrimaryEvent(events) {
    if (!Array.isArray(events) || !events.length) return null;
    var valid = [];
    for (var i = 0; i < events.length; i++) {
      if (events[i] && events[i].id) valid.push(events[i]);
    }
    if (!valid.length) return null;
    var k;
    for (k = valid.length - 1; k >= 0; k--) {
      if (valid[k].kind === "compaction" && !auEventIsEstimated(valid[k]) && auEventHasOut(valid[k])) return valid[k];
    }
    for (k = valid.length - 1; k >= 0; k--) {
      if (auEventHasOut(valid[k])) return valid[k];
    }
    for (k = valid.length - 1; k >= 0; k--) {
      if (valid[k].kind === "compaction" && !auEventIsEstimated(valid[k])) return valid[k];
    }
    return valid[valid.length - 1];
  }
