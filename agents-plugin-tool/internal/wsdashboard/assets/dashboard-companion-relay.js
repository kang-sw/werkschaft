    function done(info, rowMs, priorTurn) {
      event("subagent.done", info.canonical + ":" + ++info.doneSeq);
      info.lastDoneMs = rowMs || Date.now();
      info.awaitingPriorTurn = false;
      if (!priorTurn) info.reportedCurrentTurn = true;
      if (!priorTurn || info.active || info.reportedCurrentTurn) info.awaitingReport = false;
    }

    function reportDone(info, rowMs) {
      if (rowMs && rowMs < info.lastDoneMs) return;
      if (rowMs && rowMs < info.turnStartedMs) {
        if (info.awaitingPriorTurn && rowMs > info.lastDoneMs) done(info, rowMs, true);
        return;
      }
      // Without a time, a report during a resumed turn could belong to either turn.
      if (!rowMs && info.awaitingPriorTurn) return;
      if (info.active ? !info.reportedCurrentTurn : info.awaitingReport) done(info, rowMs);
    }

    function reportIdentity(row) {
      var source = row.dataset.childId || row.querySelector(".mpeer")?.textContent.trim();
      if (!source) return "";
      var same = agents.get(source);
      if (same) return same.canonical;
      var matches = new Set();
      agents.forEach(info => { if (info.label === source) matches.add(info.canonical); });
      // Old wake entries carry a label. A shared label cannot select a child.
      return matches.size > 1 ? "" : matches.values().next().value || source;
    }

    function celebrate(row) {
      if (row.hasAttribute("data-turn-failed") || row.querySelector(".brow.fail, .au-row.au-fail")) return false;
      if (q("span.tool[title], .au-tool[title]", row).some(tool => directCommit.test(tool.title))) return true;
      // Ignore separators inside a quoted argument, such as a test command
      // mentioned by an echo. Keep the unquoted command preview grammar.
      function passed(text) {
        return concreteCommand.test(text.replace(/"(?:\\.|[^"\\])*"|'[^']*'/g, " argument "));
      }
      if (q(".ba[title]", row).some(args => {
        var tool = args.closest(".bp")?.querySelector("span.tool");
        return shellTool.test(tool?.title || tool?.firstChild?.textContent.trim() || "") && passed(args.title);
      })) return true;
      if (q(".au-args[title]", row).some(args => {
        var tool = args.closest(".au-row")?.querySelector(".au-tool");
        return shellTool.test(tool?.title || tool?.textContent.trim() || "") && passed(args.title);
      })) return true;
      return q(".bp[title]", row).some(batch => batch.title.split("\n").some(line => {
        var match = /^(\S+)\s*(.*)$/.exec(line.trim());
        return match && (directCommit.test(match[1]) || shellTool.test(match[1]) && passed(match[2]));
      }));
    }

    function archived() {
      var rows = entriesBox()?.children || q("#convo [data-entry]");
      var top = newest;
      for (var row of rows) {
        var key = row.dataset.entry;
        if (!key) continue;
        // History prepends must never replay signals.
        if (key <= newest) continue;
        if (key > top) top = key;
        if (row.matches(".mailline.recv.agent-note:not(.fail), .mailline.recv.child-report:not(.fail)")) {
          if (!baseline && row.dataset.wakeCause !== "background_exit") {
            var id = reportIdentity(row), rowMs = Number(row.querySelector("time[data-ms]")?.dataset.ms) || 0;
            var info = agents.get(id);
            if (id && !info) {
              info = { canonical: id, alive: false, active: false, spawned: true, reportedCurrentTurn: false, awaitingReport: false, lastDoneMs: 0, turnStartedMs: 0, doneSeq: 0 };
              agents.set(id, info);
              done(info, rowMs);
            } else if (info) reportDone(info, rowMs);
          }
        } else if (row.matches(".mailline.recv:not(.agent-note):not(.child-report):not(.agent-card), .mail-notification:not([data-board-nudge]):not([data-mail-wake])") || row.matches("article.mail-block") && row.querySelector(":scope > details.mailline.recv")) {
          event("mail.recv", key);
        }
        if (row.matches(".mailline.sent") || row.matches("article.mail-block") && row.querySelector(":scope > details.mailline.sent")) event("mail.send", key);
        if (row.matches(".sysline.compaction:not(.fail)")) event("session.compacted", key);
        if (row.matches(".sysline.notice.fail, .sysline.compaction.fail, .mailline.recv.agent-note.fail")) event("session.error", key);
        if (!turnError && (row.matches(".au-tools") && row.querySelector(".au-row.au-fail") || row.hasAttribute("data-turn-failed"))) {
          event("session.error", key); turnError = true;
        }
        // Per-call rows may leave ENTRY_CAP before their footer arrives.
        // Retain only this turn's evidence, rather than rescanning mounted rows.
        if (row.matches(".au-tools") && celebrate(row)) turnCommitted = true;
        if (row.hasAttribute("data-conv-turn")) {
          var success = !turnError && !row.hasAttribute("data-turn-failed");
          if (success && turnCommitted) event("session.celebrate", key);
          turnError = turnCommitted = false;
        }
      }
      newest = top;
    }

    function activity(wait, legacyRunning) {
      var phase = doc.querySelector("#r-convlive .clive[data-phase]")?.dataset.phase;
      var failed = doc.querySelector("#r-head .tph-chips .chip.fail, #r-tree .agent.root.failed") ||
        phase === "failed" || phase === "error";
      if (failed && !lastRoot) event("session.error", "lead:" + ++failures);
      lastRoot = failed ? "failed" : "";
      var streamingNow = !wait && phase !== "permission" && !failed && (phase === "replying" || phase === "tool" || legacyRunning > 0);
      if (!baseline && !lastStreaming && streamingNow) pending.push({ kind: "session.streaming", token: "session.streaming:" + rid + ":" + Math.round(performance.now()) });
      lastStreaming = streamingNow;
      if (wait || phase === "permission") return "permission";
      if (failed) return "error";
      if ((!phase || phase === "idle" || phase === "thinking") && inputTracker.isMainComposerTyping()) return "typing_user";
      if (phase === "thinking") return "thinking";
      if (phase === "tool") return "tool";
      if (phase === "replying") return "replying";
      return "idle";
    }

    // sessionInactive reads whether the viewed session is no longer live: a
    // history page, a stopped process, or an ended/store-only head chip.
    // Retire-first compaction renders data-process-running="0" while active, so
    // an active compacting marker keeps the session live until rotation ends.
    // The companion then browses her phone instead of typing on the laptop.
    function sessionInactive() {
      if (doc.documentElement?.dataset?.mode === "history") return true;
      var el = doc.querySelector("#r-head .ended-chip, #r-head .nolive, #r-head .tph-id[data-process-running=\"0\"]");
      if (!el || el.getAttribute?.("data-compacting") === "1") return false;
      return !doc.querySelector("#r-head .tph-id[data-compacting=\"1\"], #r-head .phase.compacting");
    }

    function rect(el) {
      var r = el?.getBoundingClientRect();
      if (!r?.width || !r.height || el.closest("[hidden], [inert]") ||
          r.bottom <= 0 || r.right <= 0 || r.top >= innerHeight || r.left >= innerWidth) return null;
      return { x: Math.round(r.left), y: Math.round(r.top), width: Math.round(r.width), height: Math.round(r.height) };
    }

    function visibleRect(el) {
      var r = rect(el);
      if (!r) return null;
      if (window.getComputedStyle(el).visibility === "hidden") return null;
      return r;
    }

    function collect() {
      var route = rid ? "session" : doc.body.classList.contains("tk-paged") ? "tracker" : "home";
      var payload = window.WsShell.companionContext(route);
      if (rid) {
        // Cached and reconnecting pages can still have pending region swaps.
        // Read their current context silently until the first render is applied.
        var open = asks(), permissions = permissionKeys(), children = agentNodes();
        askLandmarkElements = open.mounted;
        open.ids.forEach(id => {
          var token = "ask:" + rid + ":" + id;
          if (!tokens.has(token)) { tokens.add(token); if (!baseline) pending.push({ kind: "ask.open", token, rid }); }
        });
        permissions.forEach((key, owner) => {
          if (!baseline && !previousPermissions.has(owner)) pending.push({ kind: "ask.open", token: "perm:" + owner, rid: owner });
        });
        previousPermissions = new Set(permissions.keys());
        archived();
        var count = Number(doc.querySelector("#r-convlive .clive")?.dataset.subdeep) || 0;
        var act = activity(permissions.size > 0, Math.max(children.legacyCount, count));
        var kind = activityEvents[act];
        if (!baseline && kind && act !== lastActivity) pending.push({ kind, token: kind + ":" + rid + ":" + Math.round(performance.now()) });
        lastActivity = act;
        payload.sessionId = rid;
        payload.harness = lead.st?.backend || doc.querySelector("#r-head .tph-id[data-h]")?.dataset.h || "";
        payload.model = lead.st?.model || doc.querySelector("#r-head [data-companion-model]")?.dataset.companionModel || "";
        payload.activity = act;
        payload.openAskCount = open.ids.size + permissions.size;
        payload.runningSubagents = children.running;
        payload.sessionInactive = sessionInactive();
      }
      payload.input = inputTracker.read(!baseline, pending, rid || route);
      return payload;
    }

    // Called only from the shared read phase. Scroll never scans semantic
    // state or serializes context: the bounded scalar key covers every field
    // this snapshot owns, including landmark removal and hover/focus changes.
    function refreshGeometry() {
      geometryJob = null;
      geometryLease.setResources({ raf: 0 });
      if (!geometryLease.isActive() || disposed) return;
      if (pendingPointerExit) {
        if (!parentPointerInCompanion(pendingPointerExit)) rightColHover = false;
        pendingPointerExit = null;
      }
      var payload = { landmarks: {} };
      if (rid) {
        var composer = rect($("composer"));
        var ask = askLandmarkElements.map(rect).find(Boolean);
        var hud = rect($("agisland"));
        if (composer) payload.landmarks["composer-top"] = composer;
        if (ask) payload.landmarks["whiteboard-ask"] = ask;
        if (hud) payload.landmarks["hud-roster"] = hud;
      }
      var drawerEl = $("drawer");
      var drawerRect = drawerEl?.classList?.contains?.("open") ? visibleRect(drawerEl) : null;
      var rightCol = visibleRect($("bgal")) || visibleRect($("bcol")) || drawerRect;
      if (rightCol) payload.landmarks["right-col"] = rightCol;
      payload.drawerOpen = !!drawerRect;
      payload.rightColActive = !!(rightColHover || rightColFocus);
      var parts = [payload.drawerOpen, payload.rightColActive];
      Object.keys(payload.landmarks).forEach(function (name) {
        var r = payload.landmarks[name];
        parts.push(name, r.x, r.y, r.width, r.height);
      });
      var next = parts.join("|");
      if (next === geometryKey) return;
      geometryKey = next;
      geometry = payload;
      if (semantic) shPost("companion-context", { ...semantic, ...geometry, events: [] });
    }

    function queueGeometry() {
      if (disposed || !geometryLease.isActive() || geometryJob) return;
      geometryJob = wsReadPhase(refreshGeometry, { owner: "companion-relay", key: "context" });
      geometryLease.setResources({ raf: 1 });
    }

    function notifyParentSessionSwitch(payload) {
      if (disposed || !rid || rid === lastNotifiedSessionId) return;
      lastNotifiedSessionId = rid;
      try {
        var parentWin = window.parent;
        if (parentWin && parentWin !== window && typeof parentWin.WsCompanion?.onSessionSwitch === "function") {
          parentWin.WsCompanion.onSessionSwitch(rid, {
            harness: payload?.harness || "",
            model: payload?.model || "",
            source: "relay"
          });
        }
      } catch (_) { /* Cross-origin or detached parent. */ }
    }

    function publish() {
      if (timer) { clearTimeout(timer); timer = 0; }
      if (disposed) return;
      last = performance.now();
      hiddenDirty = false;
      var payload = collect(), next = JSON.stringify(payload);
      lastRouteKey = routeKey();
      notifyParentSessionSwitch(payload);
      payload.events = pending.splice(0);
      semantic = { ...payload, events: [] };
      if (next !== serialized || payload.events.length) shPost("companion-context", { ...payload, ...geometry });
      serialized = next;
    }

    // O(1) route identity; every other semantic field (asks, permissions,
    // phase, failures) is derived by collect() in the coalesced flush.
    function routeKey() {
      if (baseline) return "baseline";
      return (rid ? "session" : doc.body.classList.contains("tk-paged") ? "tracker" : "home") + "\n" + (rid || "");
    }

    // Called per mutation batch, keystroke and change event: only O(1) edge
    // signals publish synchronously, so bursts never scan the DOM at
    // mutation rate (frontend-authoring.md §4) and hidden documents do no
    // recurring work (§5).
    function queue(immediate) {
      if (disposed) return;
      if (immediate === true || pending.length || inputTracker.hasEdge() || !lastRouteKey || routeKey() !== lastRouteKey) {
        publish();
        queueGeometry();
        return;
      }
      if (pageHidden()) {
        hiddenDirty = true;
        return;
      }
      if (!timer) {
        timer = setTimeout(function () {
          timer = 0;
          publish();
        }, Math.max(0, 250 - (performance.now() - last)));
      }
      queueGeometry();
    }

    function scheduleReveal() {
      var generation = ++revealGeneration;
      queueMicrotask(function () {
        if (disposed || generation !== revealGeneration) return;
        reconcile(true);
      });
    }

    function reconcile(ready) {
      if (disposed) return;
      revealGeneration++;
      if (!ready) {
        baseline = true;
        pending.length = 0;
        queue(true);
        return;
      }
      if (!baseline) { queue(false); return; }
      // Complete the baseline from the reconciled render before observing
      // subsequent DOM mutations. Drop pre-reconciliation transient UI.
      tokens.clear();
      agents.clear();
      completed = 0;
      newest = "";
      turnError = turnCommitted = false;
      lastRoot = lastActivity = "";
      inputTracker.resetEdges();
      lastStreaming = false;
      previousPermissions.clear();
      collect();
      baseline = false;
      queue(true);
    }

    function visible() {
      if (disposed) return;
      geometryLease.sync("page-visibility");
      if (pageHidden()) {
        // Hand an armed trailing flush to wake instead of scanning while hidden.
        if (timer) { clearTimeout(timer); timer = 0; hiddenDirty = true; }
        return;
      }
      showRegions();
      if (semantic || hiddenDirty) publish();
    }

    function inRightCol(target) {
      return !!(target && typeof target.closest === "function" && target.closest(rightColSelector));
    }

    function inCompanionOverlay(target) {
      return !!(target && typeof target.closest === "function" && target.closest(companionOverlaySelector));
    }

    function parentPointerInCompanion(e) {
      try {
        var parentWin = window.parent;
        if (!parentWin || parentWin === window) return false;
        var parentDoc = parentWin.document;
        if (!parentDoc) return false;
        if (parentDoc.querySelector?.('.ws-companion[data-hover="1"]')) return true;
        var frameEl = window.frameElement;
        if (frameEl && typeof parentDoc.elementFromPoint === "function" &&
            Number.isFinite(e?.clientX) && Number.isFinite(e?.clientY)) {
          var r = frameEl.getBoundingClientRect();
          var hit = parentDoc.elementFromPoint(r.left + e.clientX, r.top + e.clientY);
          return inCompanionOverlay(hit);
        }
      } catch (_) { /* Cross-origin or detached parent. */ }
      return false;
    }

    function setRightColHover(next) {
      if (rightColHover === next) return;
      rightColHover = next;
      queueGeometry();
    }

    function setRightColFocus(next) {
      if (rightColFocus === next) return;
      rightColFocus = next;
      queueGeometry();
    }

    function handleRightColPointer(e) {
      pendingPointerExit = null;
      if (inCompanionOverlay(e?.target)) return;
      setRightColHover(inRightCol(e?.target));
    }

    var listen = { signal: listened.signal };
    inputTracker.attachListeners(listen);
    doc.addEventListener("visibilitychange", visible, listen);
    doc.addEventListener("ws-page-visibility", visible, listen);
    doc.addEventListener("change", function () { queue(false); }, listen);
    geometryLease.addListener(doc, "scroll", queueGeometry, { passive: true, capture: true });
    geometryLease.addListener(doc, "pointerover", handleRightColPointer, { passive: true });
    geometryLease.addListener(doc, "pointermove", handleRightColPointer, { passive: true });
    geometryLease.addListener(doc.documentElement, "pointerleave", function (e) {
      pendingPointerExit = { clientX: e.clientX, clientY: e.clientY };
      queueGeometry();
    }, { passive: true });
    geometryLease.addListener(doc, "focusin", function (e) { setRightColFocus(inRightCol(e.target)); });
    geometryLease.addListener(doc, "focusout", function (e) { setRightColFocus(inRightCol(e.relatedTarget)); });
    doc.addEventListener("focusout", inputTracker.handleComposingBlur, listen);
    geometryLease.addListener(window, "resize", queueGeometry);
    // Semantic mutations are event-driven notifications, independent of the
    // visibility lease. Only geometry producers are suspended while hidden.
    observer.observe(doc.body, { attributes: true, attributeFilter: ["class"] });
    for (var id of watched) {
      var el = $(id);
      if (!el) continue;
      observer.observe(el, { subtree: true, childList: true, attributes: true, characterData: true,
        attributeFilter: ["class", "hidden", "data-phase", "data-assumed", "open", "data-companion-model"] });
      geometryLease.observe(resize, el);
    }
    visible();
    showRegions();
    if (!rid || companionStreamReady) scheduleReveal();
    else queue(true);
    return {
      reconcile,
      board(input, resolve) {
        // The rendered board can intentionally hold a new topic in place.
        // Count asks from the reconciled stream and use DOM only for geometry.
        boardInput = input;
        resolveBoardInput = resolve || null;
        var generation = revealGeneration;
        queueMicrotask(function () {
          if (!disposed && generation === revealGeneration) queue(false);
        });
      },
      dispose() {
        disposed = true;
        if (timer) { clearTimeout(timer); timer = 0; }
        listened.abort();
        observer.disconnect();
        geometryLease.dispose();
        revealGeneration++;
        inputTracker.detachListeners();
      }
    };
  }
  syncCompactInputRelay();
