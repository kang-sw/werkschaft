(function () {
  // The web card's wrapper frame (webcard_routes.go serves it, inline and
  // nonced): it frames the proxied page and relays postMessage between that
  // inner frame and the card on the session page, checking each hop's
  // source and origin, and beats the target's heartbeat while it is open.
  // The protocol is in webcard_routes.go's file comment.
  var doc = document, root = doc.documentElement;
  var proxy = root.getAttribute("data-proxy"), beat = root.getAttribute("data-beat");
  var instance = root.getAttribute("data-instance");
  var inner = doc.getElementById("f"), host = location.origin;
  if (!proxy || !inner || window.parent === window) return;
  function msg(m) {
    return !!m && typeof m === "object" && Object.hasOwn(m, "wsWeb") && typeof m.wsWeb === "string";
  }
  // The page's own types: frame, gone and beat are this wrapper's word alone,
  // and the card cannot tell a relayed message from one of the wrapper's,
  // so a page posting them (a forged proxy origin behind "open in tab")
  // is never relayed.
  var up = { ready: 1, pick: 1, picking: 1, errors: 1, console: 1 };
  window.addEventListener("message", function (e) {
    if (!inner.contentWindow || !msg(e.data)) return;
    if (e.source === inner.contentWindow && e.origin === proxy) {
      if (!Object.hasOwn(up, e.data.wsWeb)) return;
      window.parent.postMessage(e.data, host);
    } else if (e.source === window.parent && e.origin === host &&
               (e.data.wsWeb === "pick" || e.data.wsWeb === "attach")) {
      inner.contentWindow.postMessage(e.data, proxy);
    }
  });
  window.parent.postMessage({ wsWeb: "frame", proxy: proxy }, host);
  // The iframe precedes this script. Catch an already committed document
  // and initialize each new one, always targeting the registered origin.
  function init(late) {
    if (inner.contentWindow) inner.contentWindow.postMessage({ wsWeb: "init", origin: host, late: late }, proxy);
  }
  inner.addEventListener("load", function () { init(false); });
  if (inner.contentDocument === null) init(true);

  if (!beat || !window.fetch) return;
  var options = { method: "POST", credentials: "same-origin", cache: "no-store" };
  if (instance) {
    options.headers = { "Content-Type": "application/json" };
    options.body = JSON.stringify({ card_instance_id: instance });
  }
  setInterval(function () {
    return fetch(beat, options).then(function (r) {
      if (r.status === 204) window.parent.postMessage({ wsWeb: "beat", proxy: proxy }, host);
      else if (r.status === 404) window.parent.postMessage({ wsWeb: "gone" }, host);
    }, function () {});
  }, 60000);
})();
