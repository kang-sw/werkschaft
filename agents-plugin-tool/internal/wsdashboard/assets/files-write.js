  // --- writes: drop-in, drag-move, cut and paste --------------------------
  // A browser on the daemon's machine (local) may write into the browsing
  // root through the daemon's guarded routes (fs_write.go): fs/copy and
  // fs/move for the explorer's own entries, fs/upload for files from outside
  // it. Nothing is ever overwritten (a taken name gets " (n)"), nothing
  // under .git is written, and an outside source is only read.
  //
  //   - Files dropped from the OS file manager on a folder row, a column, or
  //     the explorer's background are uploaded into that folder (the folder
  //     shown for the background, the row's folder for a file row).
  //   - An explorer row dragged onto another folder of the same root moves
  //     there; a folder never goes into itself. In the desktop shell the
  //     drag is a native one (files-dnd.js) and comes back as files: its
  //     paths, not its files, are what moves.
  //   - Ctrl/Cmd+X marks the selection cut (dimmed); Ctrl/Cmd+C (files-
  //     search.js) marks it copied. Ctrl/Cmd+V pastes into the folder shown,
  //     or into the one folder selected: the OS clipboard's files when they
  //     are not the explorer's own, else the explorer's clipboard, a cut as
  //     a move. A cut, like a copy, also puts its entries on the OS
  //     clipboard (osClip), so a cut after a copy pastes the cut. The
  //     browser's paste event carries the OS clipboard; a page that gets
  //     none (no files, or a webview that fires none) pastes the explorer's
  //     clipboard after PASTE_WAIT_MS, and a paste event that comes later
  //     still (within PASTE_LATE_MS) is that key's own and is dropped, so
  //     one Ctrl/Cmd+V never pastes twice.
  var PASTE_WAIT_MS = 60, PASTE_LATE_MS = 1000, pasteWait = null, pasteLate = null, dropEl = null;

  function writable() { return !destroyed && local() && !directoriesOnly && !!h.post && !!info; }
  function writeKey() { return rid + "\n" + rootAbs; }
  function isCut(p) {
    var D = window.WsFilesDnd, c = D && D.getClip ? D.getClip() : null;
    return !!c && c.op === "cut" && c.key === writeKey() && c.paths.indexOf(p) >= 0;
  }
  function paintCut() {
    Array.prototype.forEach.call(ui.directory.querySelectorAll(".fentry"), function (n) { n.classList.toggle("fcut", isCut(n.getAttribute("data-entry"))); });
    Object.keys(rowEls).forEach(function (p) { rowEls[p].classList.toggle("fcut", isCut(p)); });
  }
  // clearCut forgets a cut (Escape); a copy stays for another paste.
  function clearCut() {
    var D = window.WsFilesDnd, c = D && D.getClip ? D.getClip() : null;
    if (c && c.op === "cut") { D.clearClip(); paintCut(); }
  }
  // osClip puts the root-relative paths on the host's clipboard as files
  // (fs/clipboard-copy; the daemon refuses a browser off the host's
  // machine) and, once it did, tells the clipboard helpers (noteOsClip).
  // done(ok, v), when given, hears the answer.
  function osClip(paths, done) {
    h.post("fs/clipboard-copy", { paths: paths, root: rootAbs }, function (ok, v) {
      if (destroyed) return;
      var D = window.WsFilesDnd;
      if (ok && D && D.noteOsClip) D.noteOsClip(paths);
      if (done) done(ok, v);
    });
  }
  function entryAt(p) {
    var l = lists[parentRel(p)], name = p.slice(p.lastIndexOf("/") + 1);
    return l ? (l.entries || []).filter(function (e) { return e.name === name; })[0] || null : null;
  }

  // writeToast says what a write v did, led by count(n), its message for
  // the entries written: how many took a " (n)" name, the links a copy
  // skipped.
  function writeToast(count, v) {
    v = v || {};
    if (!v.done && v.unchanged) { toast(wsT("js.files.write.same")); return; }
    var msg = count(v.done || 0);
    if (v.renamed) msg += " · " + wsTn("js.files.write.renamed", v.renamed);
    if (v.skipped) msg += " · " + wsTn("js.files.write.skipped", v.skipped);
    toast(msg);
  }
  // writeEntries copies (op "copy") or moves ("move") the root-relative
  // paths into the folder dest, then lists the explorer again.
  function writeEntries(op, paths, dest, done) {
    if (!writable() || !paths.length) return;
    h.post("fs/" + op, { paths: paths, dest: dest, root: rootAbs }, function (ok, v) {
      if (destroyed) return;
      if (ok) writeToast(op === "move" ? function (n) { return wsTn("js.files.write.moved", n); } : function (n) { return wsTn("js.files.write.copied", n); }, v);
      else toast(wsT("js.files.write.failed", v));
      if (ok && op === "move") clearSelection();
      if (done) done(ok);
      refresh();
    });
  }
  // upload sends what collectFiles gathered into the folder dest.
  function upload(res, dest) {
    if (!writable()) return;
    if (res.error === "toomany") { toast(wsT("js.files.write.toomany", window.WsFilesDnd.UPLOAD_MAX_FILES)); return; }
    if (res.error) { toast(wsT("js.files.write.failed", res.error)); return; }
    if (!res.files.length && !res.dirs.length) return;
    if (typeof FormData === "undefined" || typeof fetch !== "function") { toast(wsT("js.post.nobrowser")); return; }
    var fd = new FormData();
    fd.append("manifest", JSON.stringify({ files: res.files.map(function (f) { return { path: f.path, size: +f.file.size || 0 }; }), dirs: res.dirs }));
    res.files.forEach(function (f) { fd.append("file", f.file, f.file.name || "file"); });
    var url = routeBase + "fs/upload?dest=" + encodeURIComponent(dest) + (rootAbs ? "&root=" + encodeURIComponent(rootAbs) : "");
    var failed = function (s) { if (!destroyed) toast(wsT("js.files.write.failed", s)); refresh(); };
    fetch(url, { method: "POST", credentials: "same-origin", cache: "no-store", body: fd }).then(function (r) {
      return r.text().then(function (s) {
        if (!r.ok) { failed(String(s || "").trim() || "HTTP " + r.status); return; }
        if (destroyed) return;
        var v = {};
        try { v = JSON.parse(s); } catch (e) { v = {}; }
        writeToast(function (n) { return wsTn("js.files.write.uploaded", n); }, v);
        refresh();
      });
    }).catch(function () { failed(wsT("js.post.unreachable")); });
  }

  // pasteDest is where a paste goes: the one folder selected (unless it is
  // what the clipboard holds), else the folder shown.
  function pasteDest() {
    var D = window.WsFilesDnd, c = D.getClip(), only = viewMode !== "column" && sels.length === 1 ? sels[0] : null, e = only && entryAt(only);
    return e && opens(e) && !(c && c.key === writeKey() && c.paths.indexOf(only) >= 0) ? only : dir;
  }
  // pasteClip pastes the explorer's clipboard and reports whether it held
  // anything to paste here.
  function pasteClip() {
    var D = window.WsFilesDnd, c = D && D.getClip();
    if (!c || c.key !== writeKey() || !writable()) return false;
    var dest = pasteDest();
    if (c.op === "cut") {
      var paths = D.moveTargets(c.paths, dest);
      if (paths === null) toast(wsT("js.files.write.self"));
      else if (!paths.length) toast(wsT("js.files.write.same"));
      else writeEntries("move", paths, dest, function (ok) { if (ok) { D.clearClip(); paintCut(); } });
      return true;
    }
    writeEntries("copy", c.paths, dest);
    return true;
  }
  function keyState(ev, count) {
    var g = window.getSelection ? window.getSelection() : null;
    return {
      focused: shows(el) && el.contains(doc.activeElement) && el.contains(ev.target),
      editable: editable(ev.target) || editable(doc.activeElement),
      textSelected: !!g && !g.isCollapsed && String(g).length > 0,
      local: writable(), count: count, busy: !!menu || !!pop || !ui.path.hidden
    };
  }
  // cutShortcut and pasteShortcut handle Ctrl/Cmd+X and Ctrl/Cmd+V under
  // copyShortcut's guards and report whether the key was the explorer's.
  function cutShortcut(ev) {
    var D = window.WsFilesDnd;
    if (!D || !D.isCutKey || !D.isCutKey(ev) || ev.defaultPrevented || !writable()) return false;
    var values = (viewMode === "column" ? sel !== null : sels.length > 0) ? selections() : [];
    if (!D.canCut(ev, keyState(ev, values.length))) return false;
    ev.preventDefault();
    var paths = values.map(function (s) { return s.path; });
    D.setClip("cut", writeKey(), paths);
    // The OS clipboard follows the cut, so it no longer holds an earlier
    // copy's files; a failed sync leaves those, which pasteSource still
    // knows as the explorer's own (osNames), so the cut pastes either way.
    osClip(paths);
    paintCut();
    toast(wsTn("js.files.write.cut", values.length));
    return true;
  }
  function pasteShortcut(ev) {
    var D = window.WsFilesDnd;
    if (!D || !D.isPasteKey || !D.isPasteKey(ev) || ev.defaultPrevented || !writable()) return false;
    if (!D.canPaste(ev, keyState(ev, 0))) return false;
    // The browser's paste event follows this keydown; leave it the default.
    clearTimeout(pasteWait);
    clearTimeout(pasteLate);
    pasteLate = null;
    pasteWait = setTimeout(function () {
      pasteWait = null;
      if (!destroyed && pasteClip()) pasteLate = setTimeout(function () { pasteLate = null; }, PASTE_LATE_MS);
    }, PASTE_WAIT_MS);
    return true;
  }
  function onPaste(ev) {
    var D = window.WsFilesDnd;
    if (!D || !D.pasteSource || ev.defaultPrevented || !writable() || !shows(el) || !el.contains(ev.target) ||
        editable(ev.target) || editable(doc.activeElement) || !!menu || !!pop || !ui.path.hidden) return;
    if (pasteWait) { clearTimeout(pasteWait); pasteWait = null; }
    // The key's timer already pasted: this late event is the same Ctrl/Cmd+V.
    if (pasteLate) { clearTimeout(pasteLate); pasteLate = null; ev.preventDefault(); return; }
    var dt = ev.clipboardData, src = D.pasteSource(D.getClip(), D.fileNames(dt), writeKey());
    if (!src) return;
    ev.preventDefault();
    if (src === "internal") { pasteClip(); return; }
    var dest = pasteDest();
    D.collectFiles(dt, function (res) { upload(res, dest); });
  }

  // dropFolder is the folder a drop on t goes into, and the element that
  // shows it: a folder row, else a column, else the tree's root, else the
  // folder shown.
  function dropFolder(t) {
    var row = t && t.closest ? t.closest(".fentry[data-entry]") : null, e;
    if (row && (e = entryAt(row.getAttribute("data-entry"))) && opens(e)) return { path: row.getAttribute("data-entry"), el: row };
    var tr = t && t.closest ? t.closest(".fr[data-path]") : null;
    if (tr) {
      var r = rowOf(tr.getAttribute("data-path"));
      if (r && r.e && opens(r.e)) return { path: r.path, el: tr };
      return { path: r ? r.dir : "", el: ui.tree };
    }
    var col = t && t.closest ? t.closest(".fcolumn[data-column]") : null;
    if (col) return { path: col.getAttribute("data-column"), el: col };
    if (ui.tree.contains(t)) return { path: "", el: ui.tree };
    return { path: dir, el: ui.directory };
  }
  function lightDrop(n) {
    if (dropEl === n) return;
    if (dropEl) dropEl.classList.remove("fdrop");
    dropEl = n;
    if (n) n.classList.add("fdrop");
  }
  // dropPlan is what a drag over ev would do here: {kind, target, paths},
  // or null when this explorer takes no part in it.
  function dropPlan(ev) {
    var D = window.WsFilesDnd, dt = ev.dataTransfer;
    if (!D || !D.dropKind || !dt || !writable()) return null;
    var internal = D.internalDrag(), native = D.nativePaths();
    var kind = D.dropKind(dt.types, internal, native, writeKey());
    if (!kind) return null;
    var target = dropFolder(ev.target);
    return { kind: kind, target: target, native: !!native, paths: kind === "move" ? D.moveTargets(internal.paths, target.path) : null };
  }
  function dragOver(ev) {
    var plan = dropPlan(ev);
    if (!plan || (plan.kind === "move" && !(plan.paths && plan.paths.length))) { lightDrop(null); return; }
    ev.preventDefault();
    // A native drag offers only a copy to the page (desktop/src/drag.rs).
    ev.dataTransfer.dropEffect = plan.kind === "move" && !plan.native ? "move" : "copy";
    lightDrop(plan.target.el);
  }
  function dropped(ev) {
    var plan = dropPlan(ev), D = window.WsFilesDnd;
    lightDrop(null);
    if (!plan) return;
    ev.preventDefault();
    if (plan.kind === "move") {
      // A DOM drag moves only when the drop is that very drag (dropMatches);
      // a stale one is forgotten (nativeConsume) and this drop does nothing.
      var mine = D.dropMatches(ev.dataTransfer);
      D.nativeConsume();
      if (!mine) return;
      if (plan.paths === null) toast(wsT("js.files.write.self"));
      else if (plan.paths.length) writeEntries("move", plan.paths, plan.target.path);
      return;
    }
    var dest = plan.target.path;
    D.collectFiles(ev.dataTransfer, function (res) { upload(res, dest); });
  }
  function wireWrites() {
    [ui.directory, ui.tree].forEach(function (n) {
      n.addEventListener("dragover", dragOver);
      n.addEventListener("drop", dropped);
      n.addEventListener("dragleave", function (ev) { if (!n.contains(ev.relatedTarget)) lightDrop(null); });
    });
    listen(doc, "paste", onPaste);
  }
