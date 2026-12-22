
  // --- status-bar window camera --------------------------------
  // #camera (right of #gear) captures an app-owned window through the Desktop
  // bridge window.wsWindowCamera (WindowCamera: list, arm, optional capture,
  // cancel, onEvent, onCollect) when the host declares capture.window.v1; an
  // older Desktop shows it disabled, a plain browser hides it. Clicking a
  // window in the picker captures immediately (falling back to arm on hosts
  // without capture), and the always-on in-app freeze shortcut triggers the
  // same instant capture from idle via a host "shortcut" event. Entry pins
  // the shown session frame and its generation (camGen, bumped on every swap,
  // load, reload or drop). Review stays in the shell and only Apply goes to
  // that frame. Any generation change cancels. The controller lives in the
  // lazily imported preview-region-capture module (mountShellCamera).
  var shCamBtn = shell ? $("camera") : null, shCamCtl = null, shCamLoading = null;
  function shCamAvail() {
    var caps = window.WsDesktopCaps, cam = window.wsWindowCamera, present = !!(caps && caps.present());
    // A secondary window gets only the responder half (onCollect, no list).
    if (cam && typeof cam.onCollect === "function" && typeof cam.list !== "function") return "absent";
    if (present && caps.has("capture.window.v1") && cam && ["list", "arm", "cancel", "onEvent", "onCollect"].every(function (k) { return typeof cam[k] === "function"; })) return "ready";
    return present || window.werkschaftDesktop ? "unavailable" : "absent";
  }
  // shCamReceiver is true only while the frame shows the live session it
  // pinned with a real composer: the same-origin document's root carries the
  // frame's rid, is in live mode (a board-only or history route is not), and
  // its message field is mounted in the composer. A rid and a loaded frame alone do not make
  // a receiver. A cross-origin or unloading document is no receiver.
  function shCamReceiver(ent) {
    try {
      var d = ent.el && ent.el.contentDocument, r = d && d.documentElement;
      if (!r || r.getAttribute("data-rid") !== ent.f.rid || r.getAttribute("data-mode") !== "live") return false;
      var t = d.getElementById("ctext");
      return !!t && t.isConnected && !t.disabled && !t.closest("[hidden]") && !!t.closest("#composer");
    } catch (e) { return false; }
  }
  function shCamPin() {
    var ent = shOn;
    if (!ent || !ent.f || !ent.f.rid || !(ent.loaded || ent.ready) || ent.swapping || ent.el.inert || ent.el.hidden || shWant || !shCamReceiver(ent)) return null;
    var lead = window.WsShellHost ? window.WsShellHost.activeLead() : null;
    return { rid: ent.f.rid, label: (lead && lead.rid === ent.f.rid && lead.label) || ent.f.rid, ent: ent, gen: ent.camGen || 0, receiver: ent.el.contentDocument };
  }
  function shCamAlive(pin) {
    return !!pin && pin.ent === shOn && !shWant && shFrames.indexOf(pin.ent) >= 0 &&
      pin.ent.f.rid === pin.rid && (pin.ent.camGen || 0) === pin.gen && !pin.ent.swapping &&
      !pin.ent.el.inert && !pin.ent.el.hidden && pin.ent.el.contentDocument === pin.receiver && shCamReceiver(pin.ent);
  }
  function shCamBump(ent) {
    if (ent) ent.camGen = (ent.camGen || 0) + 1;
    shCamSync();
  }
  // shCamSync re-derives the button's availability and lets an armed or
  // reviewing capture notice that its pinned frame changed.
  function shCamSync() {
    if (!shCamBtn) return;
    if (shCamCtl) shCamCtl.check();
    var avail = shCamAvail(), state = avail !== "ready" ? avail : shCamPin() ? "ready" : "nosession";
    shCamBtn.hidden = avail === "absent";
    shCamBtn.setAttribute("data-camera", state);
    if (shCamCtl && shCamCtl.state() !== "idle") { shCamBtn.setAttribute("aria-disabled", "false"); return; }
    shCamBtn.setAttribute("aria-disabled", state === "ready" ? "false" : "true");
    var label = wsT(state === "unavailable" ? "js.camera.unavailable" : state === "nosession" ? "js.camera.nosession" : "js.camera.title");
    shCamBtn.title = label;
    shCamBtn.setAttribute("aria-label", label);
  }
  function shCamToast(text) {
    if (window.WsToast && typeof window.WsToast.show === "function") window.WsToast.show(text, { kind: "warn" });
  }
  // The shell permits one Apply at a time. A queued postMessage cannot
  // outlive this synchronous check on the same-origin frame element, even
  // across a reload reusing its WindowProxy or a same-document session swap.
  function shCamMatches(pin, receipt, m) {
    return m.rid === pin.rid && m.gen === pin.gen &&
      m.captureId === receipt.captureId && m.requestId === receipt.requestId;
  }
  var shCamPending = null;
  function shCamAck(ent, m) {
    var pending = shCamPending;
    if (!pending || pending.pin.ent !== ent || !shCamMatches(pending.pin, pending.receipt, m)) return;
    if (!shCamAlive(pending.pin)) { shCamSync(); return; }
    pending.finish({ ok: m.ok, reason: m.reason });
  }
  function shCamAttach(pin, receipt, spec, signal) {
    return new Promise(function (resolve) {
      if (signal.aborted || !shCamAlive(pin)) { resolve({ ok: false, reason: "no-session" }); return; }
      var el = pin.ent.el;
      function finish(reply) {
        signal.removeEventListener("abort", abort);
        if (el.wsCameraApply === expected) delete el.wsCameraApply;
        if (shCamPending === pending) shCamPending = null;
        resolve(reply);
      }
      function abort() { finish({ ok: false, reason: "timeout" }); }
      function expected(receiver, m) {
        if (shCamPending !== pending || receiver !== pin.receiver || !shCamMatches(pin, receipt, m) || !shCamAlive(pin)) return null;
        return receipt;
      }
      var pending = shCamPending = { pin: pin, receipt: receipt, finish: finish };
      el.wsCameraApply = expected;
      signal.addEventListener("abort", abort, { once: true });
      shSend(pin.ent, "camera-attach", {
        captureId: receipt.captureId, requestId: receipt.requestId, rid: pin.rid, gen: pin.gen, spec: spec
      });
    });
  }
  function shCamReview(mod, pin, frozen, onClose) {
    var popup = null, receipt = null, receiver = pin.receiver.defaultView;
    function unload() { shCamBump(pin.ent); }
    function finish(reason) {
      try {
        receiver.removeEventListener("pagehide", unload);
        if (popup) popup.destroy();
      } finally {
        receipt = null;
        popup = null;
        onClose(reason);
      }
    }
    receiver.addEventListener("pagehide", unload, { once: true });
    try {
      return mod.openFrozenOverlay({
        doc: doc, frozen: frozen, recipient: pin.label, t: wsT, toast: shCamToast, onClose: finish,
        host: {
          openCaptureNote: function (layer, target) {
            if (!popup) {
              popup = new window.BoardPopupComposer({
                document: doc, window: window, t: wsT,
                attachVoice: function (ta, button, cb) {
                  if (!window.WsVoiceInput?.attachField) return null;
                  return window.WsVoiceInput.attachField(ta, {
                    // Keep voice actions inside the modal and outside the crop gesture surface.
                    capsuleParent: popup.getElement(),
                    button: button, onStateChange: cb.onStateChange, onEligibilityChange: cb.onEligibilityChange,
                    onVoiceCommitted: function (text) { cb.onTranscript({ text: text }); }
                  });
                },
                onSendAndSteer: function (applied) { applied.sendAndSteer = true; }
              });
              layer.appendChild(popup.getElement());
            }
            popup.open({
              kind: "capture-note", key: target.key, title: target.title, content: target.content,
              value: target.value, anchorRect: target.anchorRect, applyLabel: target.applyLabel,
              placeholder: wsT("js.composer.capture.placeholder"),
              // The popup invokes onSendAndSteer on this same target just
              // after onApply returns. Read the intent once both hooks ran.
              sendAndSteer: false,
              onApply: function (state) {
                Promise.resolve().then(function () { target.onApply(state.text, state.target.sendAndSteer); });
              },
              onClose: function (state) { target.onCancel(state.reason); },
              onDiscard: function () { target.onCancel("discard"); }
            });
            return popup;
          },
          attach: function (request, signal, sendAndSteer) {
            if (request.captureId !== frozen.id) return Promise.resolve({ ok: false, reason: "invalid" });
            // Only the current immutable Apply can be retried. Carry its
            // scalar verdict across a lost ack, never the Blob or note.
            if (!receipt || receipt.requestId !== request.requestId) {
              receipt = { captureId: frozen.id, requestId: request.requestId };
            }
            // Intent belongs to this attempt only, outside the message and
            // the payload identity shared by retries.
            receipt.sendAndSteer = sendAndSteer === true;
            return shCamAttach(pin, receipt, request.spec, signal);
          }
        }
      });
    } catch (err) {
      receiver.removeEventListener("pagehide", unload);
      throw err;
    }
  }
  function shCamMount() {
    if (shCamCtl) return Promise.resolve(shCamCtl);
    if (shCamLoading) return shCamLoading;
    var url = root.getAttribute("data-preview-region-module");
    if (!url) { shCamToast(wsT("js.camera.failed")); return Promise.resolve(null); }
    shCamLoading = import(url).then(function (mod) {
      shCamCtl = mod.mountShellCamera({
        collect: function (target, guards) { return dcCollectCamera(mod, target, guards); },
        doc: doc, button: shCamBtn, camera: window.wsWindowCamera, t: wsT,
        mac: typeof isMacPlatform !== "undefined" && !!isMacPlatform,
        onState: function (state) { if (state === "idle") shCamSync(); },
        host: {
          pin: shCamPin,
          alive: shCamAlive,
          openReview: function (pin, frozen, onClose) { return shCamReview(mod, pin, frozen, onClose); },
          toast: shCamToast
        }
      });
      return shCamCtl;
    }).catch(function () {
      shCamLoading = null;
      shCamToast(wsT("js.camera.failed"));
      return null;
    });
    return shCamLoading;
  }
  function shCamToggle() {
    var st = shCamBtn.getAttribute("data-camera");
    if ((!shCamCtl || shCamCtl.state() === "idle") && st !== "ready") {
      if (st === "unavailable") shCamToast(wsT("js.camera.unavailable"));
      else if (st === "nosession") shCamToast(wsT("js.camera.nosession"));
      return;
    }
    // The receiver is pinned at the click, before any lazy import, so a
    // session change while the module loads cancels rather than retargets.
    var entry = shCamCtl && shCamCtl.state() !== "idle" ? null : shCamPin();
    if (shCamCtl) { shCamCtl.toggle(entry); return; }
    if (!entry) { shCamToast(wsT("js.camera.nosession")); return; }
    if (shCamLoading) return; // the first click's load opens the picker
    shCamMount().then(function (ctl) { if (ctl) ctl.toggle(entry); });
  }
  function shCamShortcut(target) {
    if (!Number.isSafeInteger(target)) return;
    if (shCamCtl) {
      var st = shCamCtl.state();
      if (st !== "idle" && st !== "picking") return;
    } else if (shCamLoading) {
      return; // first press is still loading the controller
    }
    var avail = shCamAvail();
    if (avail === "unavailable") { shCamToast(wsT("js.camera.unavailable")); return; }
    if (avail !== "ready") return;
    // Pin the receiver before any lazy import so a session change while the
    // module loads cancels rather than capturing into a different session.
    var entry = shCamPin();
    if (!entry) { shCamToast(wsT("js.camera.nosession")); return; }
    if (shCamCtl) { shCamCtl.capture(target, entry); return; }
    shCamMount().then(function (ctl) { if (ctl) ctl.capture(target, entry); });
  }
  if (shCamBtn) {
    shCamBtn.addEventListener("click", function (e) { e.preventDefault(); shCamToggle(); });
    doc.addEventListener("ws-shell-route", shCamSync);
    if (window.wsWindowCamera && typeof window.wsWindowCamera.onEvent === "function") {
      // Page-lifetime subscription: the shell document and its preload
      // listener share a lifetime.
      window.wsWindowCamera.onEvent(function (ev) {
        if (ev && ev.type === "shortcut") shCamShortcut(ev.target);
      });
    }
    shCamSync();
  }

  var shScenery = shell && window.WsSceneryManager ? window.WsSceneryManager.bindShell({
    window:window, document:doc, current:function () {return shOn;}, send:shSend, t:wsT
  }) : null;
  function shSceneryMessage(ent, m) { shScenery?.message(ent, m); }

  // --- workflow.mode non-Git fallback badge integration --------
  // Lives in the same dashboard IIFE concatenation scope right after
  // dashboard-shell-host.js; defers init via microtask because
  // workflow-mode-ui-classic.mjs is concatenated later in dashboardScriptFiles.
  var shWorkflowModeEnabled = !!(shell && root && typeof root.hasAttribute === "function" && root.hasAttribute("data-sysopen"));
  var shWorkflowModeCtrl = null;
  function ensureWorkflowModeCtrl() {
    if (shWorkflowModeCtrl || !shWorkflowModeEnabled) return shWorkflowModeCtrl;
    var W = window.WsWorkflowModeUI;
    if (!W || typeof W.createWorkspaceFallbackBadgeController !== "function") return null;
    shWorkflowModeCtrl = W.createWorkspaceFallbackBadgeController({
      doc: doc,
      getRailRoot: function () { return region("rail") || (typeof railEl !== "undefined" ? railEl : null); },
      getRoute: function () { return { pathname: location.pathname, rid: rid || "" }; },
      getBaseWorkspace: function (d) { return window.WsShell && typeof window.WsShell.railActiveWorkspace === "function" ? window.WsShell.railActiveWorkspace(d) : null; },
      fetchSnapshot: function (url) {
        return fetch(url, { credentials: "same-origin", cache: "no-store" })
          .then(function (res) { return res.ok ? res.json() : null; })
          .catch(function () { return null; });
      },
      t: function () { return typeof wsT === "function" ? wsT.apply(null, arguments) : arguments[0]; },
      isHomeManaged: function (pathname, activeRid) {
        return pathname === "/" && !activeRid;
      }
    });
    return shWorkflowModeCtrl;
  }
  function shWorkflowModeSync(kind, msg, fromSettings) {
    if (!shWorkflowModeEnabled) return;
    var ctrl = ensureWorkflowModeCtrl();
    if (!ctrl) return;
    if (kind === "message") ctrl.onMessage(msg, fromSettings);
    else if (kind === "route") ctrl.onRouteChange();
    else if (kind === "settings-closed") ctrl.onSettingsClosed();
    else if (kind === "rail") ctrl.onRailMutated();
    else ctrl.sync();
  }
  if (shWorkflowModeEnabled) {
    window.addEventListener("message", function (e) {
      if (e.origin !== location.origin) return;
      var m = window.WsShell && typeof window.WsShell.message === "function" ? window.WsShell.message(e.data) : null;
      if (!m || m.wsShell !== "workflow-mode-state") return;
      var fromSettings = !!(shSettingsEntry && e.source === shSettingsEntry.el.contentWindow);
      var fromActive = !!(shOn && e.source === shOn.el.contentWindow);
      if (!fromSettings && !fromActive) return;
      shWorkflowModeSync("message", m, fromSettings);
    });
    Promise.resolve().then(function () {
      if (location.pathname.indexOf("/w/") === 0 && typeof railMarks === "function") railMarks();
      shWorkflowModeSync("init");
    });
  }
