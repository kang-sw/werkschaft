;(function () {
  // Desktop shell capabilities (window.WsDesktopCaps). A shell that declares
  // its bridges sets window.__wsDesktopCaps = { shell, apiVersion,
  // shellVersion, features } before the page's scripts run; then a feature
  // is on only when features lists it, whatever globals exist. Without a
  // well-formed declaration (an older shell, a plain browser) each feature
  // reads as on exactly when the bridge global the dashboard detected before
  // exists, so such a page behaves as it did. Every call reads the window
  // live: an older shell injects its bridges after load.
  //
  // WsDesktopCaps.present()      a well-formed declaration exists
  // WsDesktopCaps.shell()        its shell name, or "" without one
  // WsDesktopCaps.apiVersion()   its shell API version, or 0 without one
  // WsDesktopCaps.shellVersion() its shell version, or ""
  // WsDesktopCaps.features()     a copy of its feature list, or null
  // WsDesktopCaps.has(feature)   the feature is available (see above)
  // WsDesktopCaps.forWindow(win) the same API over another window object
  // Web cards and the folder picker require both a declared capability and
  // its live preload. Neither feature has a legacy bridge fallback.
  if (typeof window === "undefined" || window.WsDesktopCaps) return;

  function desktop(win) { return win.werkschaftDesktop; }
  // The detection each caller used before shells declared capabilities.
  var LEGACY = {
    "folder-drop.v1": function (win) { return typeof win.werkschaftFolderDrop?.pathFor === "function"; },
    "browser.v1": function (win) { return !!win.wsDaemonNativeBrowser; },
    "capture.v1": function (win) { return !!(win.wsDaemonNativeCapture && typeof win.wsDaemonNativeCapture.capture === "function"); },
    "drag.v1": function (win) { return !!win.wsDaemonNativeDrag; },
    "notify.v1": function (win) { return !!win.werkschaftNotify; },
    "meeting-recording.v1": function (win) { return !!win.werkschaftMeetingRecording; },
    "audio-duck.v1": function (win) { return !!win.werkschaftAudioDuck; },
    "speech.v1": function (win) { return !!win.werkschaftSpeech; },
    "theme.v1": function (win) { return !!win.werkschaftThemeBridge; },
    "update.v1": function (win) { return !!(desktop(win) && desktop(win).update); },
    "runtime-update.v1": function (win) { return !!(desktop(win) && desktop(win).runtimeUpdate); },
    "login.v1": function (win) { return !!(desktop(win) && desktop(win).login); },
    "daemon.v1": function (win) { return !!(desktop(win) && desktop(win).daemon); }
  };

  // declared returns the shell's declaration when it is well formed, else
  // null; a malformed one counts as absent rather than disabling features.
  function declared(win) {
    var c;
    try { c = win.__wsDesktopCaps; } catch (e) { return null; }
    if (!c || typeof c !== "object") return null;
    var shell = c.shell, api = c.apiVersion, list = c.features;
    if (typeof shell !== "string" || !shell) return null;
    if (typeof api !== "number" || !(api >= 1) || Math.floor(api) !== api) return null;
    if (!Array.isArray(list)) return null;
    for (var i = 0; i < list.length; i++) {
      if (typeof list[i] !== "string") return null;
    }
    if (c.shellVersion !== undefined && typeof c.shellVersion !== "string") return null;
    return c;
  }

  function forWindow(win) {
    return {
      present: function () { return !!declared(win); },
      webcard: function () {
        if (this.shell() !== "electron" || !this.has("webcard-subframe.v1")) return null;
        var bridge = win.werkschaftWebcard;
        return bridge && typeof bridge.admit === "function" && typeof bridge.revoke === "function" ? bridge : null;
      },
      folderPicker: function () {
        if (this.shell() !== "electron" || !this.has("folder-picker.v1")) return null;
        var picker = win.werkschaftFolderPicker;
        return picker && typeof picker.pick === "function" ? picker : null;
      },
      shell: function () { var c = declared(win); return c ? c.shell : ""; },
      apiVersion: function () { var c = declared(win); return c ? c.apiVersion : 0; },
      shellVersion: function () { var c = declared(win); return c && typeof c.shellVersion === "string" ? c.shellVersion : ""; },
      features: function () { var c = declared(win); return c ? c.features.slice() : null; },
      has: function (feature) {
        if (typeof feature !== "string") return false;
        var c = declared(win);
        if (c) return c.features.indexOf(feature) !== -1;
        var legacy = Object.prototype.hasOwnProperty.call(LEGACY, feature) ? LEGACY[feature] : null;
        try { return !!(legacy && legacy(win)); } catch (e) { return false; }
      }
    };
  }

  var caps = forWindow(window);
  caps.forWindow = forWindow;
  window.WsDesktopCaps = caps;
})();

;(function () {
  var CAP_COMMANDS = { minimize: "minimize", "toggle-maximize": "toggleMaximize", close: "close" };
  function isLinuxTitlebar(root) {
    return !!(root && root.getAttribute && root.getAttribute("data-desktop-titlebar") === "linux");
  }
  function bindModalCaps(root, doc, desktopCaps) {
    var modalDialogs = [], deferred = new Set();
    function resumeDialogs() {
      var queued = Array.from(deferred);
      deferred.clear();
      queued.forEach(function (dialog) {
        if (dialog.isConnected && !dialog.open) dialog.showModal();
      });
    }
    function sync() {
      if (!desktopCaps) return;
      modalDialogs = modalDialogs.filter(function (d) { return d && d.isConnected && d.open; });
      var body = doc && doc.body ? doc.body : null;
      if (!isLinuxTitlebar(root)) {
        if (desktopCaps.hidePopover) try { desktopCaps.hidePopover(); } catch (x) {}
        if (desktopCaps.hasAttribute && desktopCaps.hasAttribute("popover")) desktopCaps.removeAttribute("popover");
        if (body && desktopCaps.parentNode !== body) body.appendChild(desktopCaps);
        return;
      }
      var topDialog = modalDialogs.length ? modalDialogs[modalDialogs.length - 1] : null;
      if (topDialog) {
        if (desktopCaps.parentNode !== topDialog) topDialog.appendChild(desktopCaps);
        if (desktopCaps.showPopover) {
          if (desktopCaps.getAttribute("popover") !== "manual") desktopCaps.setAttribute("popover", "manual");
          if (desktopCaps.hidePopover) try { desktopCaps.hidePopover(); } catch (x) {}
          try { desktopCaps.showPopover(); } catch (x) {}
        }
      } else {
        if (desktopCaps.hidePopover) try { desktopCaps.hidePopover(); } catch (x) {}
        if (desktopCaps.hasAttribute && desktopCaps.hasAttribute("popover")) desktopCaps.removeAttribute("popover");
        if (body && desktopCaps.parentNode !== body) body.appendChild(desktopCaps);
      }
    }
    if (desktopCaps && desktopCaps.addEventListener) {
      desktopCaps.addEventListener("click", function (e) {
        if (e && e.stopPropagation) e.stopPropagation();
        if (!isLinuxTitlebar(root) || !window.__wsDesktopTitlebar) return;
        var btn = e && e.target && e.target.closest ? e.target.closest(".desktop-cap[data-cap]") : null;
        var fn = btn ? CAP_COMMANDS[btn.getAttribute("data-cap")] : null;
        if (fn && window.__wsDesktopTitlebar[fn]) window.__wsDesktopTitlebar[fn]();
      });
      var Dialog = globalThis.HTMLDialogElement;
      if (Dialog && Dialog.prototype) {
        var origShowModal = Dialog.prototype.showModal;
        var origClose = Dialog.prototype.close;
        if (origShowModal && !origShowModal.__wsDesktopCapsWrapped) {
          var wrappedShowModal = function () {
            // Promise-backed dialogs need a real open/close cycle. Defer
            // only new opens while the capture dialog is actually modal.
            var top = modalDialogs[modalDialogs.length - 1];
            if (top && top.isConnected && top.open && top.hasAttribute("data-wcam-layer") &&
                this !== top && this.isConnected && !this.open && this.ownerDocument === doc) {
              deferred.add(this);
              return;
            }
            var res = origShowModal.apply(this, arguments);
            if (this && this.open) {
              var idx = modalDialogs.indexOf(this);
              if (idx >= 0) modalDialogs.splice(idx, 1);
              modalDialogs.push(this);
              if (this.hasAttribute("data-wcam-layer")) this.addEventListener("close", resumeDialogs, { once: true });
              sync();
            }
            return res;
          };
          wrappedShowModal.__wsDesktopCapsWrapped = true;
          Dialog.prototype.showModal = wrappedShowModal;
        }
        if (origClose && !origClose.__wsDesktopCapsWrapped) {
          var wrappedClose = function () {
            deferred.delete(this);
            var idx = modalDialogs.indexOf(this);
            if (idx >= 0) modalDialogs.splice(idx, 1);
            if (desktopCaps.parentNode === this) sync();
            var res = origClose.apply(this, arguments);
            sync();
            return res;
          };
          wrappedClose.__wsDesktopCapsWrapped = true;
          Dialog.prototype.close = wrappedClose;
        }
        if (doc && doc.addEventListener) {
          doc.addEventListener("close", function (e) {
            var target = e && e.target;
            var idx = modalDialogs.indexOf(target);
            if (idx >= 0) modalDialogs.splice(idx, 1);
            sync();
          }, true);
        }
      }
    }
    return {
      isLinux: function () { return isLinuxTitlebar(root); },
      syncIfNeeded: function () {
        if (desktopCaps && modalDialogs.length && isLinuxTitlebar(root) && desktopCaps.parentNode !== modalDialogs[modalDialogs.length - 1]) sync();
      }
    };
  }
  window.WsDesktopTitlebarInset = {
    set: function (root, inset) {
      inset = Number(inset);
      if (!Number.isFinite(inset) || inset < 0) return false;
      var value = inset + "px";
      if (root.style.getPropertyValue("--desktop-caption-inset") === value) return false;
      root.style.setProperty("--desktop-caption-inset", value);
      return true;
    },
    bindModalCaps: bindModalCaps
  };
})();
