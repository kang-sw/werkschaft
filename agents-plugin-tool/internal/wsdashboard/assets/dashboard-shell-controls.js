
  // --- status-bar window camera --------------------------------
  // #camera (right of #gear) captures an app-owned window through the Desktop
  // bridge window.wsWindowCamera (WindowCamera: list, arm, optional capture,
  // cancel, onEvent, onCollect) when the host declares capture.window.v1; an
  // older Desktop shows it disabled, a plain browser hides it. Clicking a
  // window in the picker captures immediately (falling back to arm on hosts
  // without capture), and the always-on in-app freeze shortcut triggers the
  // same instant capture from idle via a host "shortcut" event. Entry pins
  // the shown session frame and its generation (camGen, bumped on every swap,
  // load, reload or drop); the frozen generation goes only to that frame
  // (camera-frozen), and any change cancels. The controller lives in the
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
    if (!ent || !ent.f || !ent.f.rid || !(ent.loaded || ent.ready) || ent.swapping || shWant || !shCamReceiver(ent)) return null;
    var lead = window.WsShellHost ? window.WsShellHost.activeLead() : null;
    return { rid: ent.f.rid, label: (lead && lead.rid === ent.f.rid && lead.label) || ent.f.rid, ent: ent, gen: ent.camGen || 0 };
  }
  function shCamAlive(pin) {
    return !!pin && pin.ent === shOn && shFrames.indexOf(pin.ent) >= 0 && pin.ent.f.rid === pin.rid && (pin.ent.camGen || 0) === pin.gen && !pin.ent.swapping && shCamReceiver(pin.ent);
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
          deliver: function (pin, fz) {
            if (!shCamAlive(pin)) return false;
            shSend(pin.ent, "camera-frozen", {
              id: fz.id, gen: pin.gen, rid: pin.rid, source: fz.source, label: fz.label, recipient: pin.label,
              viewport: { width: fz.viewport.width, height: fz.viewport.height }, png: fz.png, snapshot: fz.snapshot
            });
            return true;
          },
          cancelFrame: function (pin, id) {
            if (pin.ent && shFrames.indexOf(pin.ent) >= 0) shSend(pin.ent, "camera-cancel", { id: id, gen: pin.gen });
          },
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
  // shCamFrameState takes the pinned frame's overlay report (camera-state).
  function shCamFrameState(ent, m) {
    if (shCamCtl && ent === shOn && (ent.camGen || 0) === m.gen) shCamCtl.frameState(m.id, m.state);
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
