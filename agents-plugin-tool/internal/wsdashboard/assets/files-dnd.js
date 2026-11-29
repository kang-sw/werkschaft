/* The explorer's native drag-and-drop and clipboard helpers: pure functions,
   no DOM lookups, so a Node test can drive them. files.js uses them through
   window.WsFilesDnd.

   Drag out of a row:
     application/x-ws-explorer-paths  JSON array of the dragged paths, for the
                                      composer's drop (an @ reference each);
     text/plain                       the same paths, one per line;
     DownloadURL                      a single file only: "mime:name:url", which
                                      Chromium turns into a file in the OS file
                                      manager the row is dropped on.
   In the desktop shell a drag out of a row is a native OS drag instead
   (nativeStart, below), and the three formats above do not travel with it. */
(function () {
  "use strict";
  var PATHS_MIME = "application/x-ws-explorer-paths";
  var MIMES = {
    txt: "text/plain", md: "text/markdown", json: "application/json", html: "text/html",
    css: "text/css", js: "text/javascript", csv: "text/csv", xml: "application/xml",
    png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif",
    webp: "image/webp", svg: "image/svg+xml", pdf: "application/pdf", zip: "application/zip"
  };

  function mimeOf(name) {
    var m = /\.([A-Za-z0-9]+)$/.exec(String(name || ""));
    return (m && MIMES[m[1].toLowerCase()]) || "application/octet-stream";
  }

  // safeName is name as one file name for a DownloadURL header: no ":" (the
  // header's separator), no path separator, no control character.
  function safeName(name) {
    var s = String(name || "").replace(/[\u0000-\u001f\u007f:\/\\]/g, "_").trim();
    return s || "download";
  }

  function downloadHeader(name, url) {
    var n = safeName(name);
    return mimeOf(n) + ":" + n + ":" + url;
  }

  // start fills ev.dataTransfer for a drag of items, each {path, name, dir}
  // where path is the text a composer reference carries. download, when a
  // string, is the absolute URL of the one file; it is used only when exactly
  // one non-directory item is dragged.
  function start(ev, items, download) {
    var dt = ev && ev.dataTransfer;
    if (!dt || !items || !items.length) return false;
    var paths = items.map(function (it) { return it.path; });
    dt.effectAllowed = "copy";
    dt.setData(PATHS_MIME, JSON.stringify(paths));
    dt.setData("text/plain", paths.join("\n"));
    if (items.length === 1 && !items[0].dir && typeof download === "string" && download) {
      dt.setData("DownloadURL", downloadHeader(items[0].name, download));
    }
    return true;
  }

  // isCopyKey is Ctrl/Cmd+C. A Latin character decides: "c" is copy, and a
  // Dvorak layout's "j" on the physical C key is not (that is Ctrl/Cmd+J). A
  // key that is no Latin letter (a Korean layout's "ㅊ", "Process", "Dead")
  // falls back to the physical key, e.code "KeyC". A keydown inside an IME
  // composition never counts.
  function isCopyKey(e) {
    if (!e || e.isComposing || !(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey) return false;
    var k = String(e.key || "");
    return /^[a-z]$/i.test(k) ? k.toLowerCase() === "c" : e.code === "KeyC";
  }

  // Native drag-out (the desktop shell only). Inside Werkschaft the shell
  // offers window.wsDaemonNativeDrag.start(ticket), which begins an OS drag
  // session over real files: a drop on Finder, Explorer, Slack and the like
  // delivers them as a copy. The DOM drag is then cancelled, so the page's
  // own drop targets no longer see this drag's dataTransfer; the composer asks
  // nativePaths() instead, which holds the dragged paths until the shell
  // reports the session over. The shell is handed a ticket the daemon issued
  // for paths it validated (fs/drag-prepare), never a path.
  var NATIVE_LIVE_MS = 10 * 60 * 1000;
  var nativeDrag = null;

  function nativeBridge() {
    var n = window.wsDaemonNativeDrag;
    return n && typeof n.start === "function" ? n : null;
  }

  // nativeStart takes over the drag of ev for items, each {path}, when the
  // shell offers the bridge, and reports whether it did (false leaves ev alone
  // for the DOM drag). prepare(cb) asks the daemon for the ticket and calls
  // cb with it, or "" when the daemon refused.
  function nativeStart(ev, items, prepare) {
    var bridge = nativeBridge();
    if (!bridge || !ev || !items || !items.length || typeof prepare !== "function") return false;
    ev.preventDefault();
    var drag = { paths: items.map(function (it) { return it.path; }) }, timer = null;
    var done = function () {
      if (timer) clearTimeout(timer);
      timer = null;
      if (nativeDrag === drag) nativeDrag = null;
    };
    nativeDrag = drag;
    timer = setTimeout(done, NATIVE_LIVE_MS);
    prepare(function (ticket) {
      if (typeof ticket !== "string" || !ticket) { done(); return; }
      var started;
      try { started = bridge.start(ticket); } catch (err) { done(); return; }
      if (started && typeof started.then === "function") started.then(done, done); else done();
    });
    return true;
  }

  // nativePaths is the dragged paths of a native drag that is under way, or
  // null: what a drop target reads in place of the dataTransfer.
  function nativePaths() { return nativeDrag ? nativeDrag.paths.slice() : null; }

  // canCopy decides whether a keydown e is the explorer's copy-files command.
  // state: {focused, editable, textSelected, local, count, busy}. Every guard
  // leaves the browser's own copy alone when it is not clearly ours.
  function canCopy(e, state) {
    return isCopyKey(e) && !!state && !!state.focused && !state.editable && !state.textSelected &&
      !!state.local && state.count > 0 && !state.busy;
  }

  // downloadURL is the absolute fs/download URL of path under routeBase, in
  // the browsing root rootAbs when it is set.
  function downloadURL(base, routeBase, path, rootAbs) {
    var q = "path=" + encodeURIComponent(path) + (rootAbs ? "&root=" + encodeURIComponent(rootAbs) : "");
    try { return new URL(routeBase + "fs/download?" + q, base).href; } catch (e) { return ""; }
  }

  window.WsFilesDnd = {
    PATHS_MIME: PATHS_MIME, mimeOf: mimeOf, safeName: safeName, downloadHeader: downloadHeader,
    start: start, isCopyKey: isCopyKey, canCopy: canCopy, downloadURL: downloadURL,
    nativeStart: nativeStart, nativePaths: nativePaths
  };
})();
