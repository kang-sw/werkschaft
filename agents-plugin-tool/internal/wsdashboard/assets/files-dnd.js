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

  // The drag an explorer row started, for an explorer's own drop (a move):
  // {key, paths}, key naming the explorer's session and root, paths relative
  // to that root. A DOM drag holds it until its dragend, with mime, the
  // PATHS_MIME text it carries, which its drop must carry too (dropMatches);
  // a native drag (below) as long as its paths.
  var domDrag = null;

  // start fills ev.dataTransfer for a drag of items, each {path, name, dir}
  // where path is the text a composer reference carries. download, when a
  // string, is the absolute URL of the one file; it is used only when exactly
  // one non-directory item is dragged. internal, when given, is the drag's
  // {key, paths} for an explorer drop, which may then move the items.
  function start(ev, items, download, internal) {
    var dt = ev && ev.dataTransfer;
    if (!dt || !items || !items.length) return false;
    var paths = items.map(function (it) { return it.path; }), mime = JSON.stringify(paths);
    domDrag = internal ? { key: internal.key, paths: internal.paths, mime: mime } : null;
    dt.effectAllowed = internal ? "copyMove" : "copy";
    dt.setData(PATHS_MIME, mime);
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
  function isCopyKey(e) { return isCtrlKey(e, "c"); }
  // isCutKey (Ctrl/Cmd+X) and isPasteKey (Ctrl/Cmd+V) decide as isCopyKey:
  // Dvorak's "q" on the physical X key is no cut, its "x" (physical B) is.
  function isCutKey(e) { return isCtrlKey(e, "x"); }
  function isPasteKey(e) { return isCtrlKey(e, "v"); }
  function isCtrlKey(e, letter) {
    if (!e || e.isComposing || !(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey) return false;
    var k = String(e.key || "");
    return /^[a-z]$/i.test(k) ? k.toLowerCase() === letter : e.code === "Key" + letter.toUpperCase();
  }

  // Native drag-out (the desktop shell only). Inside Werkschaft the shell
  // offers window.wsDaemonNativeDrag.start(ticket), which begins an OS drag
  // session over real files: a drop on Finder, Explorer, Slack and the like
  // delivers them as a copy. The DOM drag is then cancelled, so the page's
  // own drop targets no longer see this drag's dataTransfer; the composer asks
  // nativePaths() instead, which holds the dragged paths until the shell
  // reports the session over, and a moment longer (below). The shell is handed
  // a ticket the daemon issued for paths it validated (fs/drag-prepare), never
  // a path.
  //
  // How long the paths stay. The shell can answer before the page's own drop
  // event arrives (Windows: DoDragDrop returns, the answer is sent, and
  // WebView2 dispatches the DOM drop to the renderer afterwards), so a settled
  // session keeps the paths for NATIVE_GRACE_MS, ending sooner only when a drop
  // target consumes them (nativeConsume). A session that never reports is cut
  // off at NATIVE_LIVE_MS, and a request that started no session (busy, no
  // button down, refused) ends at once. Stale paths must never reach a later,
  // unrelated drop of real files.
  var NATIVE_LIVE_MS = 60 * 1000;
  var NATIVE_GRACE_MS = 400;
  // The shell's refusals that are not worth a message: the user already let go
  // of the mouse, or the answer simply never came.
  var NATIVE_QUIET = { no_drag: 1, timeout: 1 };
  var nativeDrag = null;

  function nativeBridge() {
    var n = window.wsDaemonNativeDrag;
    return n && typeof n.start === "function" ? n : null;
  }

  var nativeListeners = new Set();
  function onNativeChange(fn) {
    if (typeof fn === "function") nativeListeners.add(fn);
    return function () { nativeListeners.delete(fn); };
  }
  function nativeChanged(active) {
    nativeListeners.forEach(function (fn) { try { fn(active); } catch (_) {} });
  }

  // nativeEnd drops drag's paths now.
  function nativeEnd(drag) {
    if (drag.live) clearTimeout(drag.live);
    if (drag.grace) clearTimeout(drag.grace);
    drag.live = drag.grace = null;
    if (nativeDrag === drag) { nativeDrag = null; nativeChanged(false); }
  }

  // nativeRelease keeps drag's paths for the grace window, then drops them.
  function nativeRelease(drag) {
    if (nativeDrag !== drag || drag.grace) return;
    if (drag.live) clearTimeout(drag.live);
    drag.live = null;
    drag.grace = setTimeout(function () { nativeEnd(drag); }, NATIVE_GRACE_MS);
  }

  // nativeConsume is a drop target saying it has taken the paths.
  function nativeConsume() { domDrag = null; if (nativeDrag) nativeEnd(nativeDrag); }

  // nativeStart takes over the drag of ev for items, each {path}, when the
  // shell offers the bridge, and reports whether it did (false leaves ev alone
  // for the DOM drag). prepare(cb) asks the daemon for the ticket and calls
  // cb with it, or "" when the daemon refused. onError(code), when given, is
  // told why the shell started no drag ("busy" while another runs, ...).
  function nativeStart(ev, items, prepare, onError, internal) {
    var bridge = nativeBridge();
    if (!bridge || !ev || !items || !items.length || typeof prepare !== "function") return false;
    ev.preventDefault();
    if (nativeDrag) nativeEnd(nativeDrag);
    domDrag = null;
    var drag = { paths: items.map(function (it) { return it.path; }), internal: internal || null, live: null, grace: null };
    nativeDrag = drag;
    nativeChanged(true);
    drag.live = setTimeout(function () { nativeEnd(drag); }, NATIVE_LIVE_MS);
    prepare(function (ticket) {
      if (nativeDrag !== drag) return;
      if (typeof ticket !== "string" || !ticket) { nativeEnd(drag); return; }
      var started;
      try { started = bridge.start(ticket); } catch (err) { nativeEnd(drag); return; }
      if (!started || typeof started.then !== "function") { nativeEnd(drag); return; }
      started.then(function (res) {
        var code = res && res.ok === false ? String(res.error || "") : "";
        if (code && code !== "not_dropped") {
          // No OS drag ran: nothing can drop these paths.
          nativeEnd(drag);
          if (!NATIVE_QUIET[code] && typeof onError === "function") onError(code);
        } else {
          nativeRelease(drag);
        }
      }, function () { nativeEnd(drag); });
    });
    return true;
  }

  // nativePaths is the dragged paths of a native drag that is under way, or
  // null: what a drop target reads in place of the dataTransfer.
  function nativePaths() { return nativeDrag ? nativeDrag.paths.slice() : null; }

  // While a native drag's paths are held, the page must not let WebKit
  // navigate to a dropped file: the DOM drag was cancelled, so a drop on
  // anything but the composer is a real file drop on the page. Drop targets
  // handle their own events first (the composer prevents the default and
  // consumes the paths); this is the document's fallback for the rest. A
  // dropped file is refused (dropEffect none) and the paths are released.
  if (typeof document !== "undefined" && document && typeof document.addEventListener === "function") {
    document.addEventListener("dragover", function (e) {
      if (!nativeDrag || e.defaultPrevented) return;
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = "none";
    });
    var nativeDropped = function (e) {
      if (e && e.type === "dragend") domDrag = null;
      if (!nativeDrag) return;
      if (!e.defaultPrevented) e.preventDefault();
      nativeRelease(nativeDrag);
    };
    document.addEventListener("drop", nativeDropped);
    document.addEventListener("dragend", nativeDropped);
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

  // --- writes (fs/copy, fs/move, fs/upload) -------------------------------
  // canCut and canPaste guard Ctrl/Cmd+X and Ctrl/Cmd+V as canCopy guards
  // Ctrl/Cmd+C; a paste needs no selection (it goes into the folder shown).
  function canCut(e, state) {
    return isCutKey(e) && !!state && !!state.focused && !state.editable && !state.textSelected &&
      !!state.local && state.count > 0 && !state.busy;
  }
  function canPaste(e, state) {
    return isPasteKey(e) && !!state && !!state.focused && !state.editable && !!state.local && !state.busy;
  }

  // The explorers' own clipboard, shared by every explorer of the page:
  // {op: "copy" | "cut", key, paths, names}, key naming the session and
  // root the paths are relative to, names their last elements. A cut is
  // cleared by its paste, by Escape, and by any new copy or cut. Both a
  // copy and a cut also put their entries on the OS clipboard
  // (fs/clipboard-copy); osNames is the names the last of those that
  // succeeded put there (noteOsClip).
  var clip = null, osNames = null;
  function baseName(p) { var s = String(p || ""); return s.slice(s.lastIndexOf("/") + 1); }
  function noteOsClip(paths) { osNames = (paths || []).map(baseName); }
  function setClip(op, key, paths) {
    clip = paths && paths.length ? { op: op, key: key, paths: paths.slice(), names: paths.map(baseName) } : null;
    return clip;
  }
  function getClip() { return clip; }
  function clearClip() { clip = null; }

  // pasteSource decides what a paste carrying the OS clipboard's file names
  // pastes: "external" (upload them) when they are not the explorer's own
  // (its clipboard's names, which a copy and a cut also put on the OS
  // clipboard, or what an earlier one put there while the latest one could
  // not: osNames), else "internal" (the explorer's clipboard) when it holds
  // entries of this key, else "". So a cut after a copy moves the cut, and
  // files copied elsewhere since are uploaded.
  function sameNames(a, b) { return !!b && a.length === b.length && a.every(function (n) { return b.indexOf(n) >= 0; }); }
  function pasteSource(c, names, key) {
    var ours = !!c && c.key === key;
    if (names && names.length && !(c && sameNames(names, c.names)) && !sameNames(names, osNames)) return "external";
    return ours ? "internal" : "";
  }

  // parentOf is a root-relative path's folder ("" for the root).
  function parentOf(p) { var i = p.lastIndexOf("/"); return i < 0 ? "" : p.slice(0, i); }

  // moveTargets is the paths of a move into dest that change anything: null
  // when a folder would go into itself or below itself, else paths without
  // the ones already in dest (empty: nothing to do).
  function moveTargets(paths, dest) {
    if (!paths || !paths.length) return [];
    for (var i = 0; i < paths.length; i++) {
      var p = paths[i];
      if (p === "." || p === "" || dest === p || dest.indexOf(p + "/") === 0) return null;
    }
    return paths.filter(function (p) { return parentOf(p) !== dest; });
  }

  // internalDrag is the explorer drag under way, {key, paths}, or null.
  function internalDrag() { return nativeDrag ? nativeDrag.internal : domDrag; }

  // dropMatches reports whether the drop dt is the explorer drag under way:
  // a native drag is its paths; a DOM drag must carry the very PATHS_MIME
  // text it set, so a drag whose dragend was lost never moves the paths of a
  // later drag from elsewhere (another tab) that carries the type too. Only
  // a drop can read the data, so dragover cannot tell.
  function dropMatches(dt) {
    if (nativeDrag) return !!nativeDrag.internal;
    if (!domDrag || !dt || typeof dt.getData !== "function") return false;
    try { return dt.getData(PATHS_MIME) === domDrag.mime; } catch (e) { return false; }
  }

  // dropKind decides an explorer drop of a drag whose dataTransfer types are
  // types, internal being internalDrag() and native nativePaths(): "move" for
  // an explorer drag of the same key, "upload" for files from outside the
  // page (the OS file manager), "" for anything else: an explorer drag of
  // another root or session or of a remote viewer. A DOM drag counts as the
  // explorer's only while it carries PATHS_MIME, so a drag whose dragend was
  // lost never turns a later OS drop into a move. The composer keeps its own
  // drop: its element is no explorer's.
  function dropKind(types, internal, native, key) {
    var has = function (t) { return Array.prototype.indexOf.call(types || [], t) >= 0; };
    if (native || has(PATHS_MIME)) return internal && internal.key === key ? "move" : "";
    return has("Files") ? "upload" : "";
  }

  // The bounds fs/upload keeps (fs_upload_route.go), checked before sending.
  var UPLOAD_MAX_FILES = 1000, UPLOAD_MAX_BYTES = 1 << 30;

  // collectFiles gathers the files a drop or a paste dt carries, folders
  // walked through their entries (webkitGetAsEntry), and calls done once with
  // {files: [{path, file}], dirs: [path...], error}: path relative to the
  // drop target with "/" between names, dirs the empty folders, error
  // "toomany" past the bounds or "read" when an entry could not be read.
  function collectFiles(dt, done) {
    var out = { files: [], dirs: [], error: "" }, pending = 1, finished = false, bytes = 0;
    function over() { return out.files.length + out.dirs.length > UPLOAD_MAX_FILES || bytes > UPLOAD_MAX_BYTES; }
    function settle() {
      if (finished || --pending > 0) return;
      finished = true;
      if (over()) out.error = "toomany";
      done(out);
    }
    function add(path, f) { out.files.push({ path: path, file: f }); bytes += +f.size || 0; }
    function walk(entry, prefix) {
      var path = prefix ? prefix + "/" + entry.name : entry.name;
      if (over()) return;
      if (entry.isFile) {
        pending++;
        entry.file(function (f) { add(path, f); settle(); }, function () { out.error = out.error || "read"; settle(); });
      } else if (entry.isDirectory) {
        var reader = entry.createReader(), any = false;
        pending++;
        (function more() {
          reader.readEntries(function (list) {
            if (!list.length || over()) { if (!any) out.dirs.push(path); settle(); return; }
            any = true;
            list.forEach(function (c) { walk(c, path); });
            more();
          }, function () { out.error = out.error || "read"; settle(); });
        })();
      }
    }
    var entries = [];
    if (dt && dt.items && dt.items.length) {
      Array.prototype.forEach.call(dt.items, function (it) {
        if (it.kind !== "file") return;
        var en = typeof it.webkitGetAsEntry === "function" ? it.webkitGetAsEntry() : null;
        if (en) { entries.push(en); return; }
        var f = it.getAsFile();
        if (f) add(f.name || "pasted", f);
      });
    } else if (dt && dt.files) {
      Array.prototype.forEach.call(dt.files, function (f) { add(f.name || "pasted", f); });
    }
    entries.forEach(function (en) { walk(en, ""); });
    settle();
  }

  // fileNames is the names of the files dt carries, without reading them.
  function fileNames(dt) {
    var out = [];
    if (dt && dt.items && dt.items.length) {
      Array.prototype.forEach.call(dt.items, function (it) {
        if (it.kind !== "file") return;
        var f = it.getAsFile && it.getAsFile();
        out.push(f ? f.name || "" : "");
      });
    } else if (dt && dt.files) {
      Array.prototype.forEach.call(dt.files, function (f) { out.push(f.name || ""); });
    }
    return out;
  }

  window.WsFilesDnd = {
    PATHS_MIME: PATHS_MIME, mimeOf: mimeOf, safeName: safeName, downloadHeader: downloadHeader,
    start: start, isCopyKey: isCopyKey, canCopy: canCopy, downloadURL: downloadURL,
    nativeStart: nativeStart, nativePaths: nativePaths, onNativeChange: onNativeChange, nativeConsume: nativeConsume,
    isCutKey: isCutKey, isPasteKey: isPasteKey, canCut: canCut, canPaste: canPaste,
    setClip: setClip, getClip: getClip, clearClip: clearClip, pasteSource: pasteSource, noteOsClip: noteOsClip,
    moveTargets: moveTargets, internalDrag: internalDrag, dropKind: dropKind, dropMatches: dropMatches,
    collectFiles: collectFiles, fileNames: fileNames,
    UPLOAD_MAX_FILES: UPLOAD_MAX_FILES, UPLOAD_MAX_BYTES: UPLOAD_MAX_BYTES
  };
})();
