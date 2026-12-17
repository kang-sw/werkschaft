  // Whiteboard-first changes the model prompt only. All sessions share one stream.
  var WBONLY_KEY = "ws.dashboard.whiteboardFirst." + rid;
  function wbButton() { return $("wbonly"); }
  function wbStored() { try { var v = localStorage.getItem(WBONLY_KEY); return v === "on" || v === "1"; } catch (e) { return false; } }
  function wbStore(on) { try { if (on) localStorage.setItem(WBONLY_KEY, "on"); else localStorage.removeItem(WBONLY_KEY); } catch (e) {} }
  // wbOnlyOn is the mode as the page shows it: the toggle's pressed state.
  function wbOnlyOn() { var b = wbButton(); return !!b && b.getAttribute("aria-pressed") === "true"; }
  var wbSeq = 0, wbInFlight = 0, wbLastServer = null, wbLastRev = 0, wbConfirmed = null, wbConfirmedSeq = 0;
  var wbHoldCtrl = null, wbHoldStart = null, wbEpoch = 0;
  function wbCancelHold() {
    wbHoldStart = null;
    if (wbHoldCtrl) wbHoldCtrl.cancel();
  }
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
    var title = on ? wsT("js.wbonly.off.title") : wsT("js.wbonly.on.title");
    b.setAttribute("title", title);
    b.setAttribute("aria-label", title);
    wbCancelHold();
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
    // A newer revision may cover a flip and a flip back. Retire the
    // gesture even when an optimistic request defers updating the button.
    if (info.rev > 0 || changed) wbCancelHold();
    if (wbInFlight > 0 || !changed) return;
    wbStore(info.on);
    if (info.on !== wbOnlyOn()) wbApply(info.on);
  }
  // Optimistic toggle + POST with monotonic-rev reconciliation; prev is the
  // mode as shown before the toggle and anchors the failure revert.
  function wbRequest(on, prev) {
      var seq = ++wbSeq, epoch = wbEpoch;
      wbStore(on);
      wbApply(on);
      if (typeof post !== "function") return;
      wbInFlight++;
      post("whiteboard-only", { whiteboard_only: on }, function (ok, answer) {
        if (epoch !== wbEpoch) return;
        wbInFlight = Math.max(0, wbInFlight - 1);
        var hasAgreed = ok && answer && typeof answer.whiteboard_only === "boolean";
        var rev = hasAgreed ? wbParseRev(answer.whiteboard_only_rev) : 0;
        if (hasAgreed) {
          if (rev > 0) {
            if (rev > wbLastRev) {
              wbCancelHold();
              wbLastRev = rev;
              wbLastServer = answer.whiteboard_only;
              wbConfirmed = answer.whiteboard_only;
              wbConfirmedSeq = seq;
            }
          } else if (seq >= wbConfirmedSeq) {
            if (wbConfirmed !== answer.whiteboard_only) wbCancelHold();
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
  function wbConfirmToggle(el, held) {
    var prev = wbHoldStart;
    wbHoldStart = null;
    if (!held || prev === null || el !== wbButton() || prev !== wbOnlyOn()) return;
    wbRequest(!prev, prev);
  }
  function wbReset() {
    wbEpoch++;
    wbInFlight = 0;
    wbConfirmedSeq = wbSeq;
    wbHoldStart = null;
    if (wbHoldCtrl) wbHoldCtrl.destroy();
    wbHoldCtrl = null;
  }
  function wbInit() {
    wbReset();
    var b = wbButton();
    if (!b) return;
    // Both directions require a confirmed release. Without the helper the
    // type=button control has no activation path.
    if (typeof window !== "undefined" && window.WsHoldConfirm && typeof window.WsHoldConfirm.attach === "function") {
      wbHoldCtrl = window.WsHoldConfirm.attach(b, {
        mode: "bar",
        duration: function () {
          wbHoldStart = wbOnlyOn();
          return wbHoldStart ? 1500 : 500;
        },
        rejectText: function () { return wbHoldStart === false && !wbOnlyOn() ? wsT("js.wbonly.on.reject") : ""; },
        onCancel: function () { wbHoldStart = null; },
        onConfirm: wbConfirmToggle,
      });
    }
    var info = wbServerInfo();
    wbConfirmed = wbLastServer = info ? info.on : null;
    wbLastRev = info ? info.rev : 0;
    var initial = wbLastServer === null ? wbStored() : wbLastServer;
    if (wbLastServer !== null) wbStore(initial);
    wbApply(initial);
  }
  wbInit();
  if (typeof onSessionReset === "function") onSessionReset(wbReset);
  if (typeof onSessionBoot === "function") onSessionBoot(wbInit);
  document.addEventListener("ws-page-visibility", function () {
    if (shHidden) wbCancelHold();
  });
