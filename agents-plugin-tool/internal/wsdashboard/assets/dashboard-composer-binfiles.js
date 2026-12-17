// Composer non-image drop routing and binary attachments.
  var binFiles = [], binSeq = 0, binFileTrash = new Map();
  var BIN_MARKER = "\\[File #([1-9][0-9]{0,3})\\]";

  function fileAdmissionCurrent() {
    var row = rid, current = typeof sessionCurrent === "function" ? sessionCurrent() : null;
    return function () {
      return row === rid && (!current || current()) && !(typeof swapping !== "undefined" && swapping) &&
        !(typeof draftDetached !== "undefined" && draftDetached);
    };
  }

  // The preload is top-only. Calling it directly during drop/change preserves
  // the original File's disk backing. A browser or older shell can still upload.
  function droppedLocalPath(file) {
    if (!rid || shell || mode !== "live" || root.getAttribute("data-sysopen") !== "1" ||
        root.hasAttribute("data-login-gate") || (typeof loginReloading !== "undefined" && loginReloading)) return "";
    try {
      var host = window.top, caps = window.WsDesktopCaps;
      if (!host || host.location.origin !== window.location.origin || !caps) return "";
      var hostRoot = host.document && host.document.documentElement;
      if (hostRoot && hostRoot.hasAttribute("data-login-gate")) return "";
      if (!caps.forWindow(host).has("folder-drop.v1")) return "";
      var bridge = host.werkschaftFolderDrop;
      return bridge && typeof bridge.pathFor === "function" ? bridge.pathFor(file) : "";
    } catch (_) { return ""; }
  }

  async function attachDroppedTextFiles(files, el) {
    var current = fileAdmissionCurrent();
    if (!files || !files.length || !current()) return;
    // Resolve every path synchronously, then classify one file at a time.
    var paths = files.map(droppedLocalPath);
    for (var i = 0; i < files.length && current(); i++) {
      var f = files[i], name = f.name || wsT("js.img.thefile"), result;
      try {
        result = await window.WsTextFile.classifyDroppedFile(f, paths[i], readBlobBytes);
      } catch (_) {
        if (current()) noteWarn(wsT("js.img.readfail", name));
        continue;
      }
      if (!current()) return;
      if (result.kind === "path") {
        attachExplorerPath(result.path);
      } else if (result.kind === "big") {
        noteWarn(wsT("js.img.refused", wsT("js.textfile.big", name)));
      } else if (result.kind === "text" && result.bytes.length <= TEXTREF_FILE_THRESHOLD_BYTES) {
        attachTextRef(result.text, el);
      } else if (sharedAttachmentCount() >= IMG_MAX) {
        noteWarn(wsT("js.img.refused", wsT("js.textfile.max", IMG_MAX)));
      } else if (result.kind === "binary") {
        attachBinFile(f, el);
      } else if (result.kind === "text") {
        attachTextFileBlob(f, f.name, el, { bytes: result.bytes.length, lines: countTextFileLines(result.bytes) });
      }
    }
  }

  function binMarker(n) { return "[File #" + n + "]"; }
  function binMarkerNums(text) { return attachmentMarkerNums(text || "", BIN_MARKER); }
  function allBinNums() { return binMarkerNums(ctext && ctext.value); }
  function insertBinMarker(n, el) { insertAttachmentMarker(binMarker(n), el); }
  function nextBinNum() {
    var used = allBinNums();
    binFiles.forEach(function (f) { used[f.n] = true; });
    binFileTrash.forEach(function (f) { used[f.n] = true; });
    Object.keys(used).forEach(function (k) { binSeq = Math.max(binSeq, +k); });
    // A literal [File #9999] must not force a five-digit wire number.
    if (binSeq >= 9999) {
      binSeq = 0;
      while (used[binSeq + 1]) binSeq++;
      if (binSeq >= 9999) return 0;
    }
    return ++binSeq;
  }
  function attachBinFile(file, el) {
    var n = nextBinNum();
    if (!n) { noteWarn(wsT("js.binfile.numbers")); return; }
    binFiles.push({ binary: true, id: "", n: n, bytes: file.size,
      name: cleanTextFileName(file.name || ""), blob: file, ref: "" });
    renderImgs();
    insertBinMarker(n, el);
    queueDraft();
  }
  function trashBinFile(it) {
    binFiles.splice(binFiles.indexOf(it), 1);
    binFileTrash.set(it.n, it);
    // Keep at most one full message of undo history, in removal order.
    if (binFileTrash.size > IMG_MAX) binFileTrash.delete(binFileTrash.keys().next().value);
  }
  function clearBinFileTrash() { binFileTrash.clear(); }
  function unattachBinFile(n) {
    var it = binFiles.find(function (f) { return f.n === n; });
    if (!it) return false;
    trashBinFile(it);
    // A field edit fires input synchronously. Remove every occurrence before
    // sync can bring the chip back from a second marker.
    var held = holdSync;
    holdSync = true;
    try { deleteAttachmentMarkers(ctext, "\\[File #" + n + "\\] ?"); }
    finally { holdSync = held; }
    renderImgs();
    queueDraft();
    return true;
  }
  function syncBinFileMarkers() {
    if (holdSync || (!binFiles.length && !binFileTrash.size)) return;
    var have = allBinNums(), changed = false;
    binFiles.slice().forEach(function (it) {
      if (!have[it.n]) { trashBinFile(it); changed = true; }
    });
    binFileTrash.forEach(function (it, n) {
      if (!have[n] || sharedAttachmentCount() >= IMG_MAX) return;
      binFileTrash.delete(n);
      binFiles.push(it);
      changed = true;
    });
    if (!changed) return;
    binFiles.sort(function (a, b) { return a.n - b.n; });
    renderImgs();
  }

  // Only a daemon-assigned basename can become a link. Pending uploads
  // render as metadata, without blob URLs, preview templates or fetches.
  function makeBinFileTile(file, kind) {
    var n = file.n, bytes = file.bytes || 0, name = cleanTextFileName(file.name || "");
    var label = name || "File #" + n, size = formatTextRefBytes(bytes);
    var ref = file.attachmentName || file.ref;
    var chip = kind === "chip", tag = kind === "tag";
    var src = !chip && ref && window.WsTextFile.isValidBinaryAttachmentName(ref) ? attachSrc(ref) : "";
    var el = doc.createElement(src ? "a" : "span");
    el.className = chip ? "txtchip is-file" : tag ? "txttag" : "textref-thumb is-file";
    el.setAttribute("data-binfile-n", String(n));
    el.setAttribute("data-binfile-bytes", String(bytes));
    if (src) {
      el.setAttribute("data-binfile-src", src);
      el.setAttribute("href", src);
      el.setAttribute("download", name);
    }
    el.setAttribute("title", label + " · " + size);
    var icon = makeFileTextIcon(src ? "#l-download" : "#l-file");
    if (tag) {
      el.appendChild(icon);
      var text = doc.createElement("span");
      text.textContent = "File #" + n;
      el.appendChild(text);
      return el;
    }
    var ico = doc.createElement("span"), info = doc.createElement("span"), lbl = doc.createElement("span");
    var meta = doc.createElement("span"), num = doc.createElement("span");
    ico.className = chip ? "txtchip-ico" : "textref-ico";
    ico.appendChild(icon);
    el.appendChild(ico);
    info.className = "txtfile-info";
    lbl.className = "txtfile-label";
    lbl.textContent = label;
    meta.className = "txtfile-meta";
    meta.textContent = size;
    info.appendChild(lbl);
    info.appendChild(meta);
    el.appendChild(info);
    num.className = chip ? "inum" : "tnum";
    num.textContent = "#" + n;
    el.appendChild(num);
    if (chip) {
      var x = doc.createElement("button");
      x.type = "button";
      x.className = "untxt";
      x.setAttribute("data-unbin", String(n));
      x.title = wsT("js.binfile.remove", label);
      x.setAttribute("aria-label", x.title);
      x.textContent = "×";
      x.addEventListener("click", function () { unattachBinFile(n); });
      el.appendChild(x);
    }
    return el;
  }
  function makeBinFileChip(it) { return makeBinFileTile(it, "chip"); }
  function makeBinFileThumb(it) { return makeBinFileTile(it, "thumb"); }
  function makeBinFileTag(it) { return makeBinFileTile(it, "tag"); }
