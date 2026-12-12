  // Whiteboard-first changes the model prompt only. All sessions share one stream.
  var WBONLY_KEY = "ws.dashboard.whiteboardFirst." + rid;
  function wbButton() { return $("wbonly"); }
  function wbStored() { try { var v = localStorage.getItem(WBONLY_KEY); return v === "on" || v === "1"; } catch (e) { return false; } }
  function wbStore(on) { try { if (on) localStorage.setItem(WBONLY_KEY, "on"); else localStorage.removeItem(WBONLY_KEY); } catch (e) {} }
  // wbOnlyOn is the mode as the page shows it: the toggle's pressed state.
  function wbOnlyOn() { var b = wbButton(); return !!b && b.getAttribute("aria-pressed") === "true"; }
  var wbSeq = 0, wbInFlight = 0, wbLastServer = null, wbLastRev = 0, wbConfirmed = null, wbConfirmedSeq = 0;
  // WsHoldConfirm controller for the toggle (attached in wbInit) and the
  // server-rendered OFF-state tooltip saved before the first wbApply rewrites it.
  var wbHoldCtrl = null, wbOffTitle = null;
  function wbParseRev(v) {
    if (typeof v === "number") return isFinite(v) && v > 0 ? v : 0;
    if (typeof v === "string" && /^\d+$/.test(v)) {
      var n = Number(v);
      return isFinite(n) && n > 0 ? n : 0;
    }
    return 0;
  }
  function wbServerInfo() {
    var host = typeof region === "function" ? region("convlive") : (typeof doc !== "undefined" && doc && doc.querySelector ? doc : null);
    var clive = host && host.querySelector ? host.querySelector(".clive[data-wbonly]") : null;
    if (!clive) return null;
    return {
      on: clive.getAttribute("data-wbonly") === "1",
      rev: wbParseRev(clive.getAttribute("data-wbonly-rev"))
    };
  }
  function wbApply(on) {
    var b = wbButton();
    if (!b) return;
    b.setAttribute("aria-pressed", on ? "true" : "false");
    // Dynamic tooltip: while ON the button explains the 1.5s hold that turns
    // it off; while OFF it restores the server-rendered title saved at boot.
    if (on) {
      b.setAttribute("title", typeof wsT === "function" ? wsT("js.wbonly.off.title") : "Hold 1.5s to turn off Whiteboard only");
    } else if (wbOffTitle !== null) {
      b.setAttribute("title", wbOffTitle);
    }
    if (wbHoldCtrl) wbHoldCtrl.sync();
    root.toggleAttribute("data-wb-only", on);
  }
  function wbSyncFromServer() {
    var info = wbServerInfo();
    if (info === null) return;
    var changed;
    if (info.rev > 0) {
      if (info.rev <= wbLastRev) return;
      wbLastRev = info.rev;
      changed = info.on !== wbLastServer || info.on !== wbOnlyOn();
      wbLastServer = info.on;
      wbConfirmed = info.on;
    } else {
      changed = info.on !== wbLastServer;
      wbLastServer = info.on;
      if (changed) wbConfirmed = info.on;
    }
    if (wbInFlight > 0 || !changed) return;
    wbStore(info.on);
    if (info.on !== wbOnlyOn()) wbApply(info.on);
  }
  // Optimistic toggle + POST with monotonic-rev reconciliation; prev is the
  // mode as shown before the toggle and anchors the failure revert.
  function wbRequest(on, prev) {
      var seq = ++wbSeq;
      wbStore(on);
      wbApply(on);
      if (typeof post !== "function") return;
      wbInFlight++;
      post("whiteboard-only", { whiteboard_only: on }, function (ok, answer) {
        wbInFlight = Math.max(0, wbInFlight - 1);
        var hasAgreed = ok && answer && typeof answer.whiteboard_only === "boolean";
        var rev = hasAgreed ? wbParseRev(answer.whiteboard_only_rev) : 0;
        if (hasAgreed) {
          if (rev > 0) {
            if (rev > wbLastRev) {
              wbLastRev = rev;
              wbLastServer = answer.whiteboard_only;
              wbConfirmed = answer.whiteboard_only;
              wbConfirmedSeq = seq;
            }
          } else if (seq >= wbConfirmedSeq) {
            wbConfirmed = answer.whiteboard_only;
            wbConfirmedSeq = seq;
          }
        }
        if (seq !== wbSeq) {
          if (wbInFlight === 0 && wbLastRev > 0 && wbLastServer !== null && wbLastServer !== wbOnlyOn()) {
            wbStore(wbLastServer);
            wbApply(wbLastServer);
          }
          return;
        }
        if (!ok) {
          var revert = wbConfirmed !== null ? wbConfirmed : prev;
          wbStore(revert);
          wbApply(revert);
          if (typeof noteWarn === "function") noteWarn(answer || wsT("js.post.unreachable"));
          return;
        }
        if (hasAgreed) {
          var agreed = rev > 0 && wbLastRev > rev && wbLastServer !== null ? wbLastServer : answer.whiteboard_only;
          wbStore(agreed);
          if (agreed !== wbOnlyOn()) wbApply(agreed);
        }
      });
  }
  // WsHoldConfirm entry point: held=true completed the 1.5s hold meant to turn
  // the mode OFF, held=false was the plain click meant to turn it ON. The state
  // guard is the mid-hold SSE / multi-tab flip protection: if a sync already
  // flipped the pressed state under the pointer, the completed gesture must
  // never flip it back.
  function wbConfirmToggle(el, held) {
    var on = !held;
    if (wbOnlyOn() === on) return;
    wbRequest(on, !on);
  }
  (function wbInit() {
    var b = wbButton();
    if (!b) return;
    wbOffTitle = b.getAttribute("title");
    // Turning OFF is a 1.5s hold on the shared WsHoldConfirm controller (frame
    // asset order injects hold-confirm.js before this bundle); turning ON stays
    // a single plain click. The controller swallows plain clicks while the
    // button is in hold state and reports both gestures through onConfirm, so
    // no raw click listener may remain beside it (double-toggle risk).
    if (typeof window !== "undefined" && window.WsHoldConfirm && typeof window.WsHoldConfirm.attach === "function") {
      wbHoldCtrl = window.WsHoldConfirm.attach(b, {
        mode: "bar",
        duration: 1500,
        shouldHold: function (el) { return el.getAttribute("aria-pressed") === "true"; },
        onConfirm: wbConfirmToggle,
      });
    } else {
      // Fail closed when the controller is absent: a plain click may still turn
      // the mode ON, but never silently turns it OFF without the hold.
      b.addEventListener("click", function () {
        if (wbOnlyOn()) return;
        wbConfirmToggle(b, false);
      });
    }
    var initialInfo = wbServerInfo();
    wbLastServer = initialInfo ? initialInfo.on : null;
    wbLastRev = initialInfo ? initialInfo.rev : 0;
    wbConfirmed = wbLastServer;
    var initial = wbLastServer;
    if (initial === null) initial = wbStored();
    else wbStore(initial);
    wbApply(initial);
  })();
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    if (!wbButton()) return;
    wbSeq++; wbInFlight = 0; wbConfirmedSeq = wbSeq;
    var info = wbServerInfo();
    wbConfirmed = wbLastServer = info ? info.on : null;
    wbLastRev = info ? info.rev : 0;
    var initial = wbLastServer === null ? wbStored() : wbLastServer;
    if (wbLastServer !== null) wbStore(initial);
    wbApply(initial);
  });
