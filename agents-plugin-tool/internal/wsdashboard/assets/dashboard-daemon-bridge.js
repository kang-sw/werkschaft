  function handleDaemonFrameBridgeReq(msg) {
    if (!framed || !msg || typeof shPost !== "function") return;
    var id = msg.id, op = msg.op, params = msg.params || {};
    function reply(ok, payload, err) {
      shPost("daemon-bridge-res", { id: id, ok: !!ok, payload: payload || null, error: err || null });
    }
    if (op === "dom.snapshot") {
      dcFrameGen = Number(params.generation) || 1;
      dcFrameRefs.clear();
      var res = dcSnapshotDocument(doc, "frame", params, dcFrameRefs);
      reply(true, {
        nodes: res.nodes,
        truncated: res.truncated,
        ref_end: res.ref_end,
        path: String(location.pathname || "/"),
        hash: String(location.hash || ""),
        reply_id: String(rid || ""),
        title: String(doc.title || "")
      }, null);
      return;
    }
    if (op === "ui.click_ref") {
      var gen = Number(params.generation) || 0;
      if (!dcFrameGen || (gen && gen !== dcFrameGen)) { reply(false, null, "stale_ref"); return; }
      var el = dcFrameRefs.get(String(params.ref || ""));
      if (!el) { reply(false, null, "ref_not_found"); return; }
      var clicked = dcClickElement(el);
      if (!clicked.ok) { reply(false, null, clicked.error); return; }
      reply(true, { route: String(location.pathname || "/"), hash: String(location.hash || ""), reply_id: String(rid || "") }, null);
      return;
    }
    if (op === "ui.fill_ref") {
      var fgen = Number(params.generation) || 0;
      if (!dcFrameGen || (fgen && fgen !== dcFrameGen)) { reply(false, null, "stale_ref"); return; }
      var fel = dcFrameRefs.get(String(params.ref || ""));
      if (!fel) { reply(false, null, "ref_not_found"); return; }
      var filled = dcFillElement(fel, params.value);
      if (!filled.ok) { reply(false, null, filled.error); return; }
      reply(true, { route: String(location.pathname || "/"), hash: String(location.hash || ""), reply_id: String(rid || ""), masked: !!filled.masked }, null);
      return;
    }
    if (op === "ui.select_panel") {
      var ok = dcSelectPanelInFrame(String(params.panel || ""));
      reply(ok, ok ? { panel: String(params.panel || ""), route: String(location.pathname || "/"), reply_id: String(rid || "") } : null, ok ? null : "invalid_request");
      return;
    }
    if (op === "ui.reveal_entry") {
      var entryId = String(params.entry_id || "");
      if (entryId) {
        var wantHash = "#entry=" + encodeURIComponent(entryId);
        if (location.hash !== wantHash) {
          try { location.hash = wantHash; } catch (_) {}
        }
        var entries = doc.querySelectorAll("[data-entry]");
        for (var i = 0; i < entries.length; i++) {
          if (entries[i].getAttribute("data-entry") === entryId) {
            if (typeof entries[i].scrollIntoView === "function") entries[i].scrollIntoView({ block: "center", inline: "nearest" });
            break;
          }
        }
      }
      reply(true, { route: String(location.pathname || "/"), hash: String(location.hash || ""), reply_id: String(rid || "") }, null);
      return;
    }
    reply(false, null, "invalid_request");
  }

  // Shell-side bridge coordinator (top-level local shell only).
  var dcShellGen = 0;
  var dcShellRefs = new Map();
  var dcRemoteRefTargets = new Map();
  var dcFramePending = new Map();
  var dcFrameCallSeq = 0;

  function dcInvalidateShellRefs() {
    dcShellGen = 0;
    dcShellRefs.clear();
    dcRemoteRefTargets.clear();
  }

  // Camera review blocks outer-shell modal opens: the host guards settings on
  // wsCameraKey and the command modal guards search on its open capture layer.
  function dcCameraReviewOpen() {
    return !!(window.wsCameraKey ||
      (typeof doc.querySelector === "function" && doc.querySelector("dialog[data-wcam-layer][open]")));
  }

  function dcCallFrame(entry, op, params) {
    return new Promise(function (resolve) {
      if (!entry || !entry.el || !entry.el.contentWindow) {
        resolve({ ok: false, payload: null, error: "tab_gone" });
        return;
      }
      var id = "dbr-" + (++dcFrameCallSeq);
      var timer = setTimeout(function () {
        if (!dcFramePending.has(id)) return;
        dcFramePending.delete(id);
        resolve({ ok: false, payload: null, error: "timeout" });
      }, 5000);
      dcFramePending.set(id, {
        win: entry.el.contentWindow,
        resolve: function (res) {
          clearTimeout(timer);
          resolve(res);
        }
      });
      try {
        entry.el.contentWindow.postMessage({
          wsShell: "daemon-bridge-req",
          id: id,
          op: op,
          params: params || {}
        }, location.origin);
      } catch (_) {
        clearTimeout(timer);
        dcFramePending.delete(id);
        resolve({ ok: false, payload: null, error: "tab_gone" });
      }
    });
  }

  function handleDaemonBridgeRes(sourceWin, msg) {
    if (!shell || !msg || typeof msg.id !== "string") return;
    var pending = dcFramePending.get(msg.id);
    if (!pending || pending.win !== sourceWin) return;
    dcFramePending.delete(msg.id);
    pending.resolve({
      ok: !!msg.ok,
      payload: msg.payload || null,
      error: msg.error || null
    });
  }

  var DC_SCREENSHOT_MAX_BYTES = 8 * 1024 * 1024;

  function dcBase64ToBytes(b64) {
    if (typeof b64 !== "string" || !b64) return null;
    try {
      var bin = atob(b64);
      var out = new Uint8Array(bin.length);
      for (var i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
      return out;
    } catch (_) {
      return null;
    }
  }

  function postDaemonBridgeReply(req, payload, errCode) {
    var body = {
      request_id: req.request_id,
      nonce: req.nonce,
      tab_id: req.tab_id || daemonTabId
    };
    if (errCode) body.error = String(errCode);
    else body.payload = payload || {};
    return fetch("/api/daemon/bridge-reply", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body)
    }).catch(function () {});
  }

  function postDaemonBridgeBinaryReply(req, bytes, contentType) {
    return fetch("/api/daemon/bridge-reply", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: {
        "Content-Type": contentType || "image/png",
        "X-WS-Request-ID": String(req.request_id || ""),
        "X-WS-Nonce": String(req.nonce || ""),
        "X-WS-Tab-ID": String(req.tab_id || daemonTabId || "")
      },
      body: bytes
    }).catch(function () {});
  }

  async function handleDaemonBridgeRequest(req) {
    if (!daemonBridgeEnabled || !req || typeof req.request_id !== "string" || typeof req.nonce !== "string") return;
    var op = String(req.op || "");
    var params = req.params && typeof req.params === "object" ? req.params : {};

    if (op === "dom.snapshot") {
      var generation = Number(params.generation) || 1;
      var scope = String(params.scope || "all");
      var maxNodes = Math.min(1500, Math.max(1, Number(params.max_nodes) || 1500));
      var maxBytes = Math.min(65536, Math.max(1024, Number(params.max_bytes) || 65536));
      var interactiveOnly = !!params.interactive_only;

      dcShellGen = generation;
      dcShellRefs.clear();
      dcRemoteRefTargets.clear();

      var allNodes = [];
      var truncated = false;
      var refSeq = 0;

      if (scope === "all" || scope === "shell") {
        var shellRes = dcSnapshotDocument(doc, "shell", {
          generation: generation,
          interactive_only: interactiveOnly,
          max_nodes: maxNodes,
          max_bytes: maxBytes,
          ref_start: refSeq,
          skip_ids: { frames: 1, "workflow-settings": 1 }
        }, dcShellRefs);
        allNodes = allNodes.concat(shellRes.nodes);
        truncated = truncated || shellRes.truncated;
        refSeq = shellRes.ref_end;
      }

      var frameInfo = null;
      if (shOn) {
        frameInfo = {
          path: shOn.f ? String(shOn.f.path || "") : "",
          hash: shOn.f ? String(shOn.f.hash || "") : "",
          reply_id: shOn.f ? String(shOn.f.rid || "") : "",
          title: String(shOn.title || ""),
          ready: !!(shOn.ready || shOn.loaded)
        };
      }
      if ((scope === "all" || scope === "frame") && shOn && allNodes.length < maxNodes) {
        var frameRes = await dcCallFrame(shOn, "dom.snapshot", {
          generation: generation,
          interactive_only: interactiveOnly,
          max_nodes: maxNodes - allNodes.length,
          max_bytes: maxBytes,
          ref_start: refSeq
        });
        if (frameRes.ok && frameRes.payload && Array.isArray(frameRes.payload.nodes)) {
          for (var i = 0; i < frameRes.payload.nodes.length; i++) {
            var fn = frameRes.payload.nodes[i];
            if (fn && fn.ref) dcRemoteRefTargets.set(fn.ref, "frame");
          }
          allNodes = allNodes.concat(frameRes.payload.nodes);
          truncated = truncated || !!frameRes.payload.truncated;
          refSeq = Number(frameRes.payload.ref_end) || refSeq;
          frameInfo = {
            path: String(frameRes.payload.path || (frameInfo ? frameInfo.path : "")),
            hash: String(frameRes.payload.hash || (frameInfo ? frameInfo.hash : "")),
            reply_id: String(frameRes.payload.reply_id || (frameInfo ? frameInfo.reply_id : "")),
            title: String(frameRes.payload.title || (frameInfo ? frameInfo.title : "")),
            ready: true
          };
        }
      }

      if ((scope === "all" || scope === "settings") && shSettingsEntry && allNodes.length < maxNodes) {
        var setRes = await dcCallFrame(shSettingsEntry, "dom.snapshot", {
          generation: generation,
          interactive_only: interactiveOnly,
          max_nodes: maxNodes - allNodes.length,
          max_bytes: maxBytes,
          ref_start: refSeq
        });
        if (setRes.ok && setRes.payload && Array.isArray(setRes.payload.nodes)) {
          for (var j = 0; j < setRes.payload.nodes.length; j++) {
            var sn = setRes.payload.nodes[j];
            if (sn && sn.ref) dcRemoteRefTargets.set(sn.ref, "settings");
          }
          allNodes = allNodes.concat(setRes.payload.nodes);
          truncated = truncated || !!setRes.payload.truncated;
          refSeq = Number(setRes.payload.ref_end) || refSeq;
        }
      }

      var openDialogs = [];
      doc.querySelectorAll("dialog[open]").forEach(function (dlg) {
        if (dcIsExcluded(dlg)) return;
        var label = dlg.getAttribute("aria-label") || dlg.id || "dialog";
        openDialogs.push(dcCompactText(label, 120));
      });

      await postDaemonBridgeReply(req, {
        tab_id: daemonTabId,
        generation: generation,
        route: String(location.pathname || "/"),
        hash: String(location.hash || ""),
        reply_id: String(rid || ""),
        title: String(doc.title || ""),
        frame: frameInfo,
        modals: {
          settings_open: !!shSettingsEntry,
          settings_href: shSettingsEntry ? String(shSettingsEntry.href || "") : "",
          rail_open: typeof railShown === "function" ? !!railShown() : root.classList.contains("rail-open"),
          dialogs: openDialogs
        },
        nodes: allNodes,
        node_count: allNodes.length,
        truncated: truncated
      }, null);
      return;
    }

    if (op === "ui.navigate") {
      var navPath = String(params.path || "");
      if (!navPath || navPath.charAt(0) !== "/") {
        await postDaemonBridgeReply(req, null, "invalid_request");
        return;
      }
      var openSettings = navPath.indexOf("/settings") === 0 && typeof shOpenSettings === "function";
      if (openSettings && dcCameraReviewOpen()) {
        await postDaemonBridgeReply(req, null, "denied");
        return;
      }
      dcInvalidateShellRefs();
      if (openSettings) {
        shOpenSettings(new URL(navPath, location.origin));
      } else {
        if (typeof shCloseSettings === "function" && shSettingsEntry) shCloseSettings();
        if (typeof shOpen === "function") shOpen(navPath, true);
      }
      if (typeof sendDaemonHeartbeat === "function") sendDaemonHeartbeat();
      await postDaemonBridgeReply(req, {
        ok: true,
        action: "navigate",
        route: String(location.pathname || "/"),
        hash: String(location.hash || ""),
        reply_id: String(rid || "")
      }, null);
      return;
    }

    if (op === "ui.focus_session") {
      var replyId = String(params.reply_id || "");
      var entryId = String(params.entry_id || "");
      if (!replyId) {
        await postDaemonBridgeReply(req, null, "invalid_request");
        return;
      }
      dcInvalidateShellRefs();
      if (typeof shCloseSettings === "function" && shSettingsEntry) shCloseSettings();
      var targetHref = "/s/" + encodeURIComponent(replyId) + (entryId ? "#entry=" + encodeURIComponent(entryId) : "");
      var alreadyActive = !!(shOn && shOn.f && shOn.f.rid === replyId);
      if (typeof shOpen === "function") shOpen(targetHref, true);
      if (alreadyActive && entryId && shOn) {
        await dcCallFrame(shOn, "ui.reveal_entry", { entry_id: entryId });
      }
      if (typeof sendDaemonHeartbeat === "function") sendDaemonHeartbeat();
      await postDaemonBridgeReply(req, {
        ok: true,
        action: "focus_session",
        reply_id: replyId,
        route: String(location.pathname || "/"),
        hash: String(location.hash || "")
      }, null);
      return;
    }

    if (op === "ui.open_settings") {
      if (typeof shOpenSettings !== "function" || dcCameraReviewOpen()) {
        await postDaemonBridgeReply(req, null, "denied");
        return;
      }
      var sq = new URLSearchParams();
      if (params.scope) sq.set("scope", String(params.scope));
      if (params.target) sq.set("target", String(params.target));
      if (params.worktree) sq.set("worktree", String(params.worktree));
      if (params.session) sq.set("session", String(params.session));
      if (params.section) sq.set("section", String(params.section));
      var shref = "/settings" + (sq.toString() ? "?" + sq.toString() : "");
      shOpenSettings(new URL(shref, location.origin));
      await postDaemonBridgeReply(req, {
        ok: true,
        action: "open_settings",
        route: shref
      }, null);
      return;
    }

    if (op === "ui.select_panel") {
      var panel = String(params.panel || "");
      if (panel === "rail") {
        if (typeof railOpen === "function") railOpen(true);
        await postDaemonBridgeReply(req, { ok: true, action: "select_panel", panel: "rail", route: String(location.pathname || "/"), reply_id: String(rid || "") }, null);
        return;
      }
      if (panel === "search") {
        if (dcCameraReviewOpen()) {
          await postDaemonBridgeReply(req, null, "denied");
          return;
        }
        if (typeof shSearch === "function") shSearch();
        await postDaemonBridgeReply(req, { ok: true, action: "select_panel", panel: "search", route: String(location.pathname || "/"), reply_id: String(rid || "") }, null);
        return;
      }
      if (!shOn) {
        await postDaemonBridgeReply(req, null, "no_active_tab");
        return;
      }
      var panelRes = await dcCallFrame(shOn, "ui.select_panel", { panel: panel });
      if (!panelRes.ok) {
        await postDaemonBridgeReply(req, null, panelRes.error || "invalid_request");
        return;
      }
      await postDaemonBridgeReply(req, Object.assign({ ok: true, action: "select_panel", panel: panel }, panelRes.payload || {}), null);
      return;
    }

    if (op === "ui.click_ref" || op === "ui.fill_ref") {
      var ref = String(params.ref || "");
      var reqGen = Number(params.generation) || 0;
      if (!dcShellGen || (reqGen && reqGen !== dcShellGen)) {
        await postDaemonBridgeReply(req, null, "stale_ref");
        return;
      }
      if (dcShellRefs.has(ref)) {
        var localEl = dcShellRefs.get(ref);
        var localOut = op === "ui.click_ref" ? dcClickElement(localEl) : dcFillElement(localEl, params.value);
        if (!localOut.ok) {
          await postDaemonBridgeReply(req, null, localOut.error);
          return;
        }
        await postDaemonBridgeReply(req, {
          ok: true,
          action: op === "ui.click_ref" ? "click_ref" : "fill_ref",
          ref: ref,
          route: String(location.pathname || "/"),
          hash: String(location.hash || ""),
          reply_id: String(rid || ""),
          masked: !!localOut.masked
        }, null);
        return;
      }
      var targetKind = dcRemoteRefTargets.get(ref);
      var targetEntry = targetKind === "frame" ? shOn : targetKind === "settings" ? shSettingsEntry : null;
      if (!targetKind) {
        await postDaemonBridgeReply(req, null, "ref_not_found");
        return;
      }
      if (!targetEntry) {
        await postDaemonBridgeReply(req, null, "stale_ref");
        return;
      }
      var remoteOut = await dcCallFrame(targetEntry, op, params);
      if (!remoteOut.ok) {
        await postDaemonBridgeReply(req, null, remoteOut.error || "stale_ref");
        return;
      }
      await postDaemonBridgeReply(req, Object.assign({
        ok: true,
        action: op === "ui.click_ref" ? "click_ref" : "fill_ref",
        ref: ref
      }, remoteOut.payload || {}), null);
      return;
    }

    if (op === "screenshot.capture") {
      if (!window.wsDaemonNativeCapture || typeof window.wsDaemonNativeCapture.capture !== "function") {
        await postDaemonBridgeReply(req, null, "screenshot_unavailable");
        return;
      }
      var capRes = null;
      try {
        capRes = await window.wsDaemonNativeCapture.capture();
      } catch (_) {
        capRes = null;
      }
      if (!capRes || !capRes.ok || typeof capRes.png_base64 !== "string") {
        await postDaemonBridgeReply(req, null, (capRes && capRes.error) ? String(capRes.error) : "screenshot_unavailable");
        return;
      }
      var pngBytes = dcBase64ToBytes(capRes.png_base64);
      if (!pngBytes || pngBytes.byteLength === 0) {
        await postDaemonBridgeReply(req, null, "screenshot_unavailable");
        return;
      }
      if (pngBytes.byteLength > DC_SCREENSHOT_MAX_BYTES) {
        await postDaemonBridgeReply(req, null, "payload_too_large");
        return;
      }
      await postDaemonBridgeBinaryReply(req, pngBytes, "image/png");
      return;
    }

    // Interactive guide overlay lives in dashboard-daemon-guide.js.
    if (op === "guide.highlight" && window.WsDaemonGuide && typeof window.WsDaemonGuide.highlight === "function") {
      var gres;
      try { gres = window.WsDaemonGuide.highlight(params) || {}; } catch (_) { gres = { error: "highlight_failed" }; }
      await postDaemonBridgeReply(req, gres.error ? null : gres.payload, gres.error || null);
      return;
    }

    await postDaemonBridgeReply(req, null, "invalid_request");
  }

  if (daemonBridgeEnabled) {
    doc.addEventListener("ws-daemon-bridge-request", function (e) {
      if (e && e.detail) handleDaemonBridgeRequest(e.detail);
    });
    doc.addEventListener("ws-shell-route", dcInvalidateShellRefs);
    window.addEventListener("popstate", dcInvalidateShellRefs);
  }
