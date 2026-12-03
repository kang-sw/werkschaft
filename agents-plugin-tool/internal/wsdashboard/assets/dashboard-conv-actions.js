  // Generic conversation actions: a local listener may claim an action before
  // the embedded parent gets an invocation and a bounded acknowledgement window.
  var wsActNextRequestId = 0, wsActPendingAcks = new Map();
  function wsActNoHost() { toast(wsT("js.conv.act.no_host")); }
  function wsActPlainParams(p) {
    return !!p && typeof p === "object" && !Array.isArray(p) &&
      (Object.getPrototypeOf(p) === Object.prototype || Object.getPrototypeOf(p) === null);
  }
  function wsActReadParams(raw) {
    try { var p = JSON.parse(raw); return wsActPlainParams(p) ? p : {}; }
    catch (e) { return {}; }
  }
  function wsActLabel(btn) {
    var label = btn.querySelector(".wsact-lbl");
    return (label ? label.textContent : btn.textContent).replace(/^\u2060+/, "").trim();
  }
  // Frame data is untrusted even when its source and document key are known.
  function validWsActMessage(m) {
    if (typeof m.action !== "string" || !/^[a-z0-9][a-z0-9._:-]{0,63}$/.test(m.action) ||
        !wsActPlainParams(m.params) || typeof m.label !== "string") return false;
    var keys = Object.keys(m.params);
    if (keys.length > 8 || !keys.every(function (key) {
      return typeof m.params[key] === "string" && Array.from(m.params[key]).length <= 256;
    })) return false;
    try {
      if (new TextEncoder().encode(JSON.stringify(m.params)).length > 1024) return false;
    } catch (e) { return false; }
    return Array.from(m.label.trim()).length <= 120;
  }
  function dispatchWsAct(detail) {
    if (typeof detail.action !== "string" || !/^[a-z0-9][a-z0-9._:-]{0,63}$/.test(detail.action)) return false;
    var ev = new CustomEvent("ws:act", { detail: detail, cancelable: true });
    if (!window.dispatchEvent(ev)) return true;
    if (!window.parent || window.parent === window) { wsActNoHost(); return true; }
    var requestId = "wsact-" + (++wsActNextRequestId);
    var timer = setTimeout(function () {
      wsActPendingAcks.delete(requestId);
      wsActNoHost();
    }, 150);
    wsActPendingAcks.set(requestId, timer);
    window.parent.postMessage({
      wsHostAction: "invoke", requestId: requestId,
      action: detail.action, params: detail.params, label: detail.label, rid: detail.rid
    }, location.origin);
    return true;
  }
  window.addEventListener("message", function (e) {
    var m = e.data;
    if (e.source !== window.parent || e.origin !== location.origin || !m ||
        m.wsHostAction !== "ack" || typeof m.requestId !== "string" ||
        (m.handled !== true && m.handled !== false) || !wsActPendingAcks.has(m.requestId)) return;
    clearTimeout(wsActPendingAcks.get(m.requestId));
    wsActPendingAcks.delete(m.requestId);
    if (m.handled === false) wsActNoHost();
  });
  onSessionReset(function () {
    wsActPendingAcks.forEach(function (timer) { clearTimeout(timer); });
    wsActPendingAcks.clear();
  });
  function wsActActivate(ev) {
    var keyboard = ev.type === "keydown";
    if (keyboard && ev.key !== "Enter" && ev.key !== " " && ev.key !== "Spacebar") return;
    if (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
    var btn = ev.target && ev.target.closest && ev.target.closest('span.wsact[role="button"][data-ws-act]');
    if (!btn) return;
    var box = entriesBox(), liveBox = region("convlive");
    if (!(box && box.contains(btn)) && !(liveBox && liveBox.contains(btn))) return;
    // A span has no native keyboard click; handle it once and keep Space from scrolling.
    if (keyboard) ev.preventDefault();
    if (ev.isTrusted !== true || (keyboard ? ev.repeat : ev.button !== 0)) return;
    var sel = window.getSelection();
    if ((sel && !sel.isCollapsed) || (navigator.userActivation && navigator.userActivation.isActive !== true)) return;
    if (!keyboard) ev.preventDefault();
    dispatchWsAct({
      action: btn.getAttribute("data-ws-act"),
      params: wsActReadParams(btn.getAttribute("data-ws-act-params")),
      label: wsActLabel(btn), rid: rid
    });
  }
  doc.addEventListener("click", wsActActivate);
  doc.addEventListener("keydown", wsActActivate);
