  function advanceDaemonConfirm() {
    var next = dcQueue.length ? dcQueue.shift() : null;
    renderDaemonConfirm(next);
  }

  function showDaemonConfirm(event) {
    if (!dcBanner || !event || typeof event.request_id !== "string" || !event.request_id || typeof event.nonce !== "string" || !event.nonce) return;
    if (dcActive && dcActive.request_id === event.request_id) return;
    if (dcQueue.some(function (q) { return q.request_id === event.request_id; })) return;
    var scopes = [];
    if (Array.isArray(event.scopes)) {
      for (var i = 0; i < event.scopes.length; i++) {
        var sc = event.scopes[i];
        if (!sc || typeof sc.scope !== "string" || !sc.scope) continue;
        scopes.push({
          scope: sc.scope,
          kind: typeof sc.kind === "string" && sc.kind ? sc.kind : dcInferKind(sc),
          label: typeof sc.label === "string" ? sc.label : ""
        });
      }
    }
    var req = {
      request_id: event.request_id,
      nonce: event.nonce,
      tab_id: typeof event.tab_id === "string" ? event.tab_id : "",
      mode: event.mode === "bundle" ? "bundle" : "single",
      caller_session_id: typeof event.caller_session_id === "string" ? event.caller_session_id : "",
      caller_label: typeof event.caller_label === "string" ? event.caller_label : "",
      tool: typeof event.tool === "string" ? event.tool : "",
      kind: typeof event.kind === "string" ? event.kind : "",
      method: typeof event.method === "string" ? event.method : "",
      path: typeof event.path === "string" ? event.path : "",
      action: typeof event.action === "string" ? event.action : "",
      target_label: typeof event.target_label === "string" ? event.target_label : "",
      fill_value: typeof event.fill_value === "string" ? event.fill_value : "",
      scope: typeof event.scope === "string" ? event.scope : "",
      scope_label: typeof event.scope_label === "string" ? event.scope_label : "",
      requested_ttl_sec: Number(event.requested_ttl_sec) || 0,
      shorter_ttl_sec: Number(event.shorter_ttl_sec) || 0,
      reason: typeof event.reason === "string" ? event.reason : "",
      scopes: scopes,
      summary: typeof event.summary === "string" ? event.summary : "",
      expires_in_ms: Number(event.expires_in_ms) || 120000,
      deadline: Date.now() + (Number(event.expires_in_ms) > 0 ? Number(event.expires_in_ms) : 120000)
    };
    if (!dcActive) renderDaemonConfirm(req);
    else {
      dcQueue.push(req);
      dcSyncQueueBadge();
    }
  }

  function clearDaemonConfirm(requestId) {
    if (!dcBanner) return;
    if (!requestId) {
      dcQueue = [];
      renderDaemonConfirm(null);
      return;
    }
    if (dcActive && dcActive.request_id === requestId) {
      advanceDaemonConfirm();
      return;
    }
    var before = dcQueue.length;
    dcQueue = dcQueue.filter(function (q) { return q.request_id !== requestId; });
    if (dcQueue.length !== before) dcSyncQueueBadge();
  }

  // --- active timed auto-approval grants (pill, slim strip, fallback, popover) ---
  function dcStopGrantTimer() {
    if (dcGrantTimerId) {
      clearInterval(dcGrantTimerId);
      dcGrantTimerId = 0;
    }
  }

  function dcUnmountGrantSurface(surface) {
    var node = dcGrantContainers[surface];
    if (node && node.parentNode) node.parentNode.removeChild(node);
    dcGrantContainers[surface] = null;
    if (surface === "pane") {
      dcGrantPaneParent = null;
      dcSyncGrantPopShellLift();
    }
  }

  function dcUnmountAllGrantSurfaces() {
    dcUnmountGrantSurface("pane");
    dcUnmountGrantSurface("messenger");
    dcUnmountGrantSurface("shell");
  }

  function dcOnGrantDocClick(e) {
    if (!dcGrantPopOpen.pane && !dcGrantPopOpen.messenger && !dcGrantPopOpen.shell) return;
    var target = e && e.target;
    var changed = false;
    var surfaces = ["pane", "messenger", "shell"];
    for (var i = 0; i < surfaces.length; i++) {
      var s = surfaces[i];
      if (!dcGrantPopOpen[s]) continue;
      var c = dcGrantContainers[s];
      if (!c || !target || !c.contains(target)) {
        dcGrantPopOpen[s] = false;
        changed = true;
      }
    }
    if (changed) {
      dcRenderAllGrantSurfaces();
      dcSyncGrantPopListeners();
    }
  }

  function dcOnGrantDocKeydown(e) {
    if (!e || e.key !== "Escape") return;
    if (!dcGrantPopOpen.pane && !dcGrantPopOpen.messenger && !dcGrantPopOpen.shell) return;
    dcGrantPopOpen.pane = false;
    dcGrantPopOpen.messenger = false;
    dcGrantPopOpen.shell = false;
    dcRenderAllGrantSurfaces();
    dcSyncGrantPopListeners();
  }

  function dcSyncGrantPopShellLift() {
    var paneNode = dcGrantContainers.pane;
    var inFrameOpen = Boolean(dcGrantPopOpen.pane && paneNode && paneNode.ownerDocument && paneNode.ownerDocument !== doc);
    var had = root.hasAttribute("data-dc-grant-pop");
    if (inFrameOpen) root.setAttribute("data-dc-grant-pop", "");
    else root.removeAttribute("data-dc-grant-pop");
    if (inFrameOpen !== had) dcPlace();
  }

  function dcSyncGrantPopListeners() {
    dcSyncGrantPopShellLift();
    for (var i = 0; i < dcGrantPopDocs.length; i++) {
      try {
        dcGrantPopDocs[i].removeEventListener("click", dcOnGrantDocClick);
        dcGrantPopDocs[i].removeEventListener("keydown", dcOnGrantDocKeydown);
      } catch (e) {}
    }
    dcGrantPopDocs = [];
    if (!dcGrantPopOpen.pane && !dcGrantPopOpen.messenger && !dcGrantPopOpen.shell) return;
    var needed = [doc];
    var paneNode = dcGrantContainers.pane;
    if (paneNode && paneNode.ownerDocument && paneNode.ownerDocument !== doc) needed.push(paneNode.ownerDocument);
    for (var j = 0; j < needed.length; j++) {
      try {
        needed[j].addEventListener("click", dcOnGrantDocClick);
        needed[j].addEventListener("keydown", dcOnGrantDocKeydown);
        dcGrantPopDocs.push(needed[j]);
      } catch (e) {}
    }
  }

  function dcRevokeGrants(payload) {
    if (!payload || typeof fetch !== "function") return;
    fetch("/api/daemon/grants/revoke", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload)
    }).then(function (res) {
      if (!res || !res.ok) return;
      if (payload.all) {
        setDaemonGrants([]);
      } else if (payload.grant_id) {
        setDaemonGrants(dcGrants.filter(function (g) { return g.grant_id !== payload.grant_id; }));
      }
    }).catch(function () {});
  }

  function dcBuildGrantPopover(targetDoc) {
    var d = targetDoc || doc;
    var pop = d.createElement("div");
    pop.className = "dc-grant-pop";
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-label", wsT("js.dc.grants.pop_aria"));
    pop.setAttribute("data-ws-dom-exclude", "1");

    var hd = d.createElement("div");
    hd.className = "dc-pop-hd";
    var titleEl = d.createElement("span");
    titleEl.className = "dc-pop-title";
    titleEl.textContent = wsT("js.dc.grants.pop_title");
    var countEl = d.createElement("span");
    countEl.className = "dc-pop-count";
    countEl.textContent = wsT("js.dc.grants.count", dcGrants.length);
    var allBtn = d.createElement("button");
    allBtn.type = "button";
    allBtn.className = "dc-pop-all-revoke";
    allBtn.textContent = wsT("js.dc.grants.revoke_all");
    allBtn.title = wsT("js.dc.grants.revoke_all_title");
    allBtn.addEventListener("click", function (e) {
      if (!e || e.isTrusted !== true) return;
      if (typeof e.stopPropagation === "function") e.stopPropagation();
      dcRevokeGrants({ all: true });
    });
    hd.append(titleEl, countEl, allBtn);
    pop.appendChild(hd);

    var list = d.createElement("div");
    list.className = "dc-pop-list";
    var now = Date.now();
    for (var i = 0; i < dcGrants.length; i++) {
      (function (g) {
        var remMs = g.expires_at - now;
        var row = d.createElement("div");
        row.className = "dc-pop-item";

        var meta = d.createElement("div");
        meta.className = "dc-pop-item-meta";
        var scopeEl = d.createElement("div");
        scopeEl.className = "dc-pop-item-scope";
        scopeEl.title = g.scope;
        var dot = d.createElement("span");
        dot.className = "dc-kind-dot";
        dot.setAttribute("data-kind", g.kind || dcInferKind(g));
        scopeEl.appendChild(dot);
        scopeEl.appendChild(dcTextNode(d, g.scope));
        meta.appendChild(scopeEl);

        var subParts = [];
        if (g.caller_label) subParts.push(g.caller_label);
        var srcLbl = dcHumanizeSource(g.source);
        if (srcLbl) subParts.push(srcLbl);
        if (g.label) subParts.push(g.label);
        if (subParts.length) {
          var subEl = d.createElement("div");
          subEl.className = "dc-pop-item-sub";
          subEl.textContent = subParts.join(" · ");
          subEl.title = subEl.textContent;
          meta.appendChild(subEl);
        }

        var ttlEl = d.createElement("span");
        ttlEl.className = "dc-pop-item-ttl";
        ttlEl.textContent = dcFmtMmSs(remMs);
        ttlEl.setAttribute("data-grant-exp", String(g.expires_at));
        if (remMs <= 60000) ttlEl.setAttribute("data-expiring", "1");

        var delBtn = d.createElement("button");
        delBtn.type = "button";
        delBtn.className = "dc-pop-item-revoke";
        delBtn.textContent = "×";
        delBtn.title = wsT("js.dc.grants.revoke_one_title");
        delBtn.setAttribute("aria-label", wsT("js.dc.grants.revoke_one_aria", g.scope));
        delBtn.addEventListener("click", function (e) {
          if (!e || e.isTrusted !== true) return;
          if (typeof e.stopPropagation === "function") e.stopPropagation();
          dcRevokeGrants({ grant_id: g.grant_id });
        });

        row.append(meta, ttlEl, delBtn);
        list.appendChild(row);
      })(dcGrants[i]);
    }
    pop.appendChild(list);

    var foot = d.createElement("div");
    foot.className = "dc-pop-foot";
    foot.textContent = wsT("js.dc.grants.foot");
    pop.appendChild(foot);
    return pop;
  }

  function dcRenderGrantContainer(surface, container, targetDoc) {
    if (!container) return;
    var d = targetDoc || container.ownerDocument || doc;
    container.replaceChildren();
    if (!dcGrants.length) return;

    var remMs = dcMaxGrantRemainingMs(dcGrants, Date.now());
    var expiring = remMs <= 60000;
    var isOpen = Boolean(dcGrantPopOpen[surface]);
    var isStrip = surface === "messenger";

    var shellEl = d.createElement("div");
    shellEl.className = isStrip ? "dc-grant-strip" : "dc-grant-pill";
    shellEl.setAttribute("data-ws-dom-exclude", "1");
    shellEl.setAttribute("data-grant-summary", surface);
    if (expiring) shellEl.setAttribute("data-expiring", "1");

    var trigger = d.createElement("button");
    trigger.type = "button";
    trigger.className = "dc-grant-trigger";
    trigger.setAttribute("aria-expanded", isOpen ? "true" : "false");
    trigger.setAttribute("aria-haspopup", "dialog");
    trigger.title = wsT("js.dc.grants.trigger_title");

    var dot = d.createElement("span");
    dot.className = "dc-grant-dot";
    var actSpan = d.createElement("span");
    actSpan.textContent = wsT("js.dc.grants.active");
    var sep1 = d.createElement("span");
    sep1.className = "dc-grant-sep";
    sep1.textContent = "·";
    var cntSpan = d.createElement("span");
    cntSpan.textContent = wsT("js.dc.grants.count", dcGrants.length);
    var sep2 = d.createElement("span");
    sep2.className = "dc-grant-sep";
    sep2.textContent = "·";
    var timeEl = d.createElement("span");
    timeEl.className = "dc-grant-time";
    timeEl.setAttribute("data-grant-max", "1");
    timeEl.textContent = dcFmtMmSs(remMs);
    var caret = d.createElement("span");
    caret.className = "dc-grant-caret";
    caret.textContent = "▴";

    trigger.append(dot, actSpan, sep1, cntSpan, sep2, timeEl, caret);
    trigger.addEventListener("click", function (e) {
      if (!e || e.isTrusted !== true) return;
      if (typeof e.stopPropagation === "function") e.stopPropagation();
      dcGrantPopOpen[surface] = !dcGrantPopOpen[surface];
      dcRenderAllGrantSurfaces();
      dcSyncGrantPopListeners();
    });

    var revokeBtn = d.createElement("button");
    revokeBtn.type = "button";
    revokeBtn.className = "dc-grant-revoke";
    revokeBtn.textContent = wsT("js.dc.grants.revoke");
    revokeBtn.title = wsT("js.dc.grants.revoke_all_title");
    revokeBtn.addEventListener("click", function (e) {
      if (!e || e.isTrusted !== true) return;
      if (typeof e.stopPropagation === "function") e.stopPropagation();
      dcRevokeGrants({ all: true });
    });

    shellEl.appendChild(trigger);
    if (!isStrip) {
      var div = d.createElement("span");
      div.className = "dc-grant-divider";
      shellEl.appendChild(div);
    }
    shellEl.appendChild(revokeBtn);
    container.appendChild(shellEl);

    if (isOpen) container.appendChild(dcBuildGrantPopover(d));
  }

  function dcRenderAllGrantSurfaces() {
    var surfaces = ["pane", "messenger", "shell"];
    for (var i = 0; i < surfaces.length; i++) {
      var s = surfaces[i];
      if (dcGrantContainers[s]) dcRenderGrantContainer(s, dcGrantContainers[s], dcGrantContainers[s].ownerDocument || doc);
    }
  }

  // dcPlaceGrants mounts/unmounts grant surfaces idempotently. When forceRender
  // is false (layout/pointerup ticks), already-mounted containers are NOT
  // rebuilt so active button clicks never lose their target mid-event.
  function dcPlaceGrants(forceRender) {
    dcSyncPaneHostGrants();
    if (!dcGrants.length) {
      dcUnmountAllGrantSurfaces();
      return;
    }

    var m = dcMessengerOpen();
    var paneTarget = dcFindPaneCbadges();

    // 1. Companion Messenger slim strip after the Brain wrap and banner
    if (m) {
      var mWrap = dcGrantContainers.messenger;
      var brain = m.querySelector(".ws-cm-brain-wrap");
      var anchor = dcBanner.parentNode === m ? dcBanner : brain;
      var mRef = anchor && anchor.parentNode === m ? anchor.nextSibling : null;
      var mCreated = false;
      if (!mWrap) {
        mWrap = doc.createElement("div");
        mWrap.className = "dc-grant-strip-wrap";
        mWrap.setAttribute("data-ws-dom-exclude", "1");
        dcGrantContainers.messenger = mWrap;
        mCreated = true;
      }
      if (mWrap.parentNode !== m || (mRef !== mWrap && mWrap.nextSibling !== mRef)) {
        m.insertBefore(mWrap, mRef);
      }
      if (mCreated || forceRender) dcRenderGrantContainer("messenger", mWrap, doc);
    } else if (dcGrantContainers.messenger) {
      dcGrantPopOpen.messenger = false;
      dcUnmountGrantSurface("messenger");
    }

    // 2. Regular Session Pane pill inside .convo-shell > .cbadges (or its .sbwrap)
    if (paneTarget) {
      var pHost = paneTarget.host;
      var pDoc = paneTarget.targetDoc || doc;
      var pSlot = dcGrantContainers.pane;
      var pCreated = false;
      if (dcGrantPaneParent !== pHost) {
        dcUnmountGrantSurface("pane");
        pSlot = pDoc.createElement("div");
        pSlot.className = "dc-grant-slot";
        pSlot.setAttribute("data-ws-dom-exclude", "1");
        dcGrantContainers.pane = pSlot;
        dcGrantPaneParent = pHost;
        pHost.insertBefore(pSlot, pHost.firstChild || null);
        pCreated = true;
      } else if (pSlot && pSlot.parentNode !== pHost) {
        pHost.insertBefore(pSlot, pHost.firstChild || null);
      }
      if (pCreated || forceRender) dcRenderGrantContainer("pane", pSlot, pDoc);
    } else if (dcGrantContainers.pane) {
      dcGrantPopOpen.pane = false;
      dcUnmountGrantSurface("pane");
    }

    // 3. Shell fallback dock ONLY when neither messenger nor pane .cbadges is present
    if (!m && !paneTarget) {
      var sDock = dcGrantContainers.shell;
      var sCreated = false;
      if (!sDock) {
        sDock = doc.createElement("div");
        sDock.className = "dc-grant-fallback-dock";
        sDock.setAttribute("data-ws-dom-exclude", "1");
        dcGrantContainers.shell = sDock;
        sCreated = true;
      }
      if (doc.body && sDock.parentNode !== doc.body) doc.body.appendChild(sDock);
      if (sCreated || forceRender) dcRenderGrantContainer("shell", sDock, doc);
    } else if (dcGrantContainers.shell) {
      dcGrantPopOpen.shell = false;
      dcUnmountGrantSurface("shell");
    }
  }

  // In-place 1s grant countdown ticker: drops expired grants locally (no server
  // expiry broadcast) and updates remaining MM:SS text without rebuilding DOM.
  function dcTickGrants() {
    if (!dcGrants.length) {
      dcStopGrantTimer();
      return;
    }
    var now = Date.now();
    var alive = [];
    for (var i = 0; i < dcGrants.length; i++) {
      if (dcGrants[i].expires_at > now) alive.push(dcGrants[i]);
    }
    if (alive.length !== dcGrants.length) {
      setDaemonGrants(alive);
      return;
    }
    var maxMs = dcMaxGrantRemainingMs(dcGrants, now);
    var expiring = maxMs <= 60000;
    var formattedMax = dcFmtMmSs(maxMs);
    var surfaces = ["pane", "messenger", "shell"];
    for (var si = 0; si < surfaces.length; si++) {
      var c = dcGrantContainers[surfaces[si]];
      if (!c || typeof c.querySelectorAll !== "function") continue;
      var maxNodes = c.querySelectorAll("[data-grant-max]");
      for (var j = 0; j < maxNodes.length; j++) maxNodes[j].textContent = formattedMax;
      var sumNodes = c.querySelectorAll("[data-grant-summary]");
      for (var k = 0; k < sumNodes.length; k++) {
        if (expiring) sumNodes[k].setAttribute("data-expiring", "1");
        else sumNodes[k].removeAttribute("data-expiring");
      }
      var expNodes = c.querySelectorAll("[data-grant-exp]");
      for (var p = 0; p < expNodes.length; p++) {
        var exp = Number(expNodes[p].getAttribute("data-grant-exp")) || 0;
        var rem = exp - now;
        expNodes[p].textContent = dcFmtMmSs(rem);
        if (rem <= 60000) expNodes[p].setAttribute("data-expiring", "1");
        else expNodes[p].removeAttribute("data-expiring");
      }
    }
  }

  function setDaemonGrants(grants) {
    var now = Date.now();
    var list = [];
    if (Array.isArray(grants)) {
      for (var i = 0; i < grants.length; i++) {
        var g = grants[i];
        if (!g || typeof g.scope !== "string" || !g.scope) continue;
        var exp = Number(g.expires_at) || 0;
        if (exp <= now) continue;
        list.push({
          grant_id: typeof g.grant_id === "string" ? g.grant_id : "",
          caller_session_id: typeof g.caller_session_id === "string" ? g.caller_session_id : "",
          caller_label: typeof g.caller_label === "string" ? g.caller_label : "",
          scope: g.scope,
          kind: typeof g.kind === "string" && g.kind ? g.kind : dcInferKind(g),
          label: typeof g.label === "string" ? g.label : "",
          source: typeof g.source === "string" ? g.source : "",
          ttl_sec: Number(g.ttl_sec) || 0,
          created_at: Number(g.created_at) || 0,
          expires_at: exp
        });
      }
    }
    list.sort(function (a, b) {
      if (a.expires_at !== b.expires_at) return b.expires_at - a.expires_at;
      if (a.scope !== b.scope) return a.scope < b.scope ? -1 : 1;
      return a.caller_session_id < b.caller_session_id ? -1 : (a.caller_session_id > b.caller_session_id ? 1 : 0);
    });
    dcGrants = list;
    if (!dcGrants.length) {
      dcGrantPopOpen.pane = false;
      dcGrantPopOpen.messenger = false;
      dcGrantPopOpen.shell = false;
      dcStopGrantTimer();
      dcUnmountAllGrantSurfaces();
      dcSyncGrantPopListeners();
      dcSyncPaneHostGrants();
      dcSyncWatch();
      return;
    }
    dcPlaceGrants(true);
    dcPlace();
    dcSyncGrantPopListeners();
    if (!dcGrantTimerId) dcGrantTimerId = setInterval(dcTickGrants, 1000);
    dcSyncWatch();
  }

  function refreshDaemonGrants() {
    if (typeof fetch !== "function") return;
    fetch("/api/daemon/grants", {
      credentials: "same-origin",
      cache: "no-store"
    }).then(function (res) {
      if (!res || !res.ok || typeof res.json !== "function") return null;
      return res.json();
    }).then(function (data) {
      if (data && Array.isArray(data.grants)) setDaemonGrants(data.grants);
    }).catch(function () {});
  }

  function clearDaemonGrants() {
    setDaemonGrants([]);
  }
