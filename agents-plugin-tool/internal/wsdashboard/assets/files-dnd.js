/* The explorer's native drag-and-drop and clipboard helpers: pure functions,
   no DOM lookups, so a Node test can drive them. files.js uses them through
   window.WsFilesDnd.

   Drag out of a row:
     application/x-ws-explorer-paths  JSON array of the dragged paths, for the
                                      composer's drop (an @ reference each);
     text/plain                       the same paths, one per line;
     DownloadURL                      a single file only: "mime:name:url", which
                                      Chromium turns into a file in the OS file
                                      manager the row is dropped on. */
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

  // isCopyKey is Ctrl/Cmd+C. The physical key (e.code "KeyC") counts as well
  // as the character, which a Korean or other non-Latin layout reports as
  // another letter ("ㅊ"); a keydown inside an IME composition never counts.
  function isCopyKey(e) {
    if (!e || e.isComposing || !(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey) return false;
    return e.code === "KeyC" || String(e.key || "").toLowerCase() === "c";
  }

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
    start: start, isCopyKey: isCopyKey, canCopy: canCopy, downloadURL: downloadURL
  };
})();
