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

  function outboxAttachmentSummary(m) {
    return m.pics.map(function (p) { return marker(p.n); }).concat((m.tfiles || []).map(function (f) {
      return f.binary ? binMarker(f.n) : textMarker(f.n);
    })).join(" ");
  }

  function heldFileParts(res) {
    var blocks = stripTextBlocks(res.text || "", res.fromOutbox ? undefined : rid);
    return { blocks: blocks, files: blocks.files.concat(res.textFiles || []),
      binary: (blocks.bins || []).concat(res.binFiles || []), textNums: {}, binNums: {} };
  }

  // Only the cancel journal can defer part of a return. Count the same
  // distinct references the merge reuses, without assigning any numbers.
  // Keep a protected response together whenever it fits an empty composer.
  function heldFilePrefix(list) {
    var occupied = new Set(), count = sharedAttachmentCount();
    imgs.forEach(function (p) { occupied.add(p.ref || p.id); });
    textFiles.concat(binFiles).forEach(function (f) { if (f.ref) occupied.add(f.ref); });
    for (var i = 0; i < list.length;) {
      var start = i, group = list[i].windowCaptureCancelGroup, slots = new Set(), blocked = -1;
      do {
        var row = heldFileParts(list[i]);
        var refs = (list[i].images || []).concat(row.files.concat(row.binary).map(function (f) {
          return f.attachmentName || f.ref || f;
        }));
        for (var ref of refs) {
          slots.add(ref);
          if (occupied.has(ref) || occupied.has("ref:" + ref)) continue;
          occupied.add(ref);
          if (++count > IMG_MAX && blocked < 0) blocked = i;
        }
        // An oversized group must advance by whole messages instead.
        if (blocked >= 0 && slots.size > IMG_MAX) return blocked;
        i++;
      } while (group && i < list.length && list[i].windowCaptureCancelGroup &&
        list[i].windowCaptureCancelGroup[0] === group[0]);
      if (blocked >= 0) return start;
    }
    return list.length;
  }

  // Plan the whole return before changing the draft. A failed merge leaves
  // the original blobs in the outbox or the cancel journal for recovery.
  function planHeldFiles(list) {
    var images = new Set(imgs.map(function (p) { return p.ref || p.id; }));
    var count = sharedAttachmentCount(), refs = [], texts = [], bins = [];
    var textUsed = attachmentMarkerNums(ctext.value, TEXT_MARKER), binUsed = allBinNums();
    var rows = list.map(function (res) {
      (res.images || []).forEach(function (name) {
        if (images.has(name) || images.has("ref:" + name)) return;
        images.add(name);
        count++;
      });
      var row = heldFileParts(res);
      var prose = res.inline ? res.inline.text : row.blocks.text;
      // A literal marker in any returned message must not acquire a file
      // from a different message when their numbers are reassigned.
      function reserve(nums, items, used) {
        items.forEach(function (f) { delete nums[f.n]; });
        Object.assign(used, nums);
      }
      reserve(attachmentMarkerNums(prose, TEXT_MARKER), row.blocks.refs.concat(row.files), textUsed);
      reserve(binMarkerNums(prose), row.binary, binUsed);
      return row;
    });
    Object.keys(txtTrash).concat(Object.keys(txtFileTrash)).forEach(function (n) { textUsed[n] = true; });
    binFileTrash.forEach(function (f) { binUsed[f.n] = true; });
    function numbers(used, active, seq) {
      active.forEach(function (f) { used[f.n] = true; });
      Object.keys(used).forEach(function (n) { seq = Math.max(seq, +n); });
      return function () {
        for (var i = 0; i < 9999; i++) {
          seq = seq >= 9999 ? 1 : seq + 1;
          if (!used[seq]) { used[seq] = true; return seq; }
        }
        return 0;
      };
    }
    var nextText = numbers(textUsed, textRefs.concat(textFiles), txtSeq);
    var nextBin = numbers(binUsed, binFiles, binSeq);
    function addFile(f, binary, map) {
      var ref = f.attachmentName || f.ref || "", pending = binary ? bins : texts;
      var have = ref && (binary ? binFiles : textFiles).concat(pending).find(function (p) { return p.ref === ref; });
      if (have) { map[f.n] = have.n; return; }
      if (++count > IMG_MAX) return;
      var n = binary ? nextBin() : nextText();
      var item = { id: f.id || "", n: n, bytes: f.bytes || 0, name: f.name || "", ref: ref, blob: ref ? null : f.blob };
      if (binary) item.binary = true;
      else item.lines = f.lines || 0;
      pending.push(item);
      map[f.n] = n;
    }
    rows.forEach(function (row) {
      row.blocks.refs.forEach(function (r) {
        row.textNums[r.n] = nextText();
        refs.push(Object.assign({}, r, { n: row.textNums[r.n] }));
      });
      row.files.forEach(function (f) { addFile(f, false, row.textNums); });
      row.binary.forEach(function (f) { addFile(f, true, row.binNums); });
    });
    if (count > IMG_MAX) { noteWarn(wsT("js.textfile.max", IMG_MAX)); return null; }
    if (refs.concat(texts, bins).some(function (f) { return !f.n; })) {
      noteWarn(wsT("js.binfile.numbers")); return null;
    }
    refs.forEach(function (f) { textRefs.push(f); txtSeq = Math.max(txtSeq, f.n); });
    texts.forEach(function (f) { textFiles.push(f); txtSeq = Math.max(txtSeq, f.n); });
    bins.forEach(function (f) { binFiles.push(f); binSeq = Math.max(binSeq, f.n); });
    return rows;
  }

  // Local storage only carries the two marker namespaces and display data.
  // The active record and outbox share one list of typed IndexedDB parts.
  function projectDraftFiles(d, files) {
    d.textFiles = []; d.lostTextFiles = [];
    d.binFiles = []; d.lostBinFiles = [];
    files.forEach(function (p) {
      var meta = { n: p.n, name: p.name || "", bytes: p.bytes || 0 };
      if (!p.binary) meta.lines = p.lines || 0;
      if (p.ref) meta.ref = p.ref;
      else (p.binary ? d.lostBinFiles : d.lostTextFiles).push(p.n);
      (p.binary ? d.binFiles : d.textFiles).push(meta);
    });
  }
  function draftFileRefs(d) {
    function refs(list) { return (Array.isArray(list) ? list : []).filter(function (p) { return p && p.ref; }); }
    return refs(d.textFiles).concat(refs(d.binFiles).map(function (p) {
      return Object.assign({}, p, { binary: true });
    }));
  }
  function savedDraftFiles() {
    return textFiles.concat(binFiles).filter(function (f) { return !f.ref && f.blob; }).map(savedTextFile);
  }
  // A missing Blob removes only its own kind of marker. Cuts are expressed
  // in the original UTF-16 coordinates, including an optional trailing space.
  function stripLostTextMarkers(text, mentions, lost, sel) {
    var cuts = [];
    if (lost.text.length || lost.binary.length) {
      text = window.WsCapsules.replaceAttachmentMarkers(text, new RegExp("(?:" + TEXT_MARKER + "|" + BIN_MARKER + ") ?", "g"),
        function (mark, tn, bn, at) {
          if (tn ? !lost.text.includes(+tn) : !lost.binary.includes(+bn)) return mark;
          cuts.push([at, at + mark.length]);
          return "";
        });
    }
    return { text: text, mentions: selectionRanges(mentions, cuts), cuts: cuts,
      sel: Array.isArray(sel) && sel.map(function (pos) {
        var shift = 0;
        cuts.forEach(function (c) { if (c[0] < pos) shift += Math.min(pos, c[1]) - c[0]; });
        return pos - shift;
      }) };
  }
  function stripLostTextCapsules(text, ranges, lost) {
    if (!lost.text.length && !lost.binary.length) return ranges || [];
    return selectionRanges(ranges, stripLostTextMarkers(text, [], lost).cuts);
  }

  function restoreDraftFiles(d, parts, mine, text) {
    var binary = allBinNums();
    Object.keys(text).forEach(function (n) { txtSeq = Math.max(txtSeq, +n); });
    Object.keys(binary).forEach(function (n) { binSeq = Math.max(binSeq, +n); });
    if (Number.isInteger(d.binSeq) && d.binSeq > binSeq && d.binSeq <= 9999) binSeq = d.binSeq;
    function occupied(f) {
      return (f.binary ? binFiles : textFiles.concat(textRefs)).some(function (p) { return p.n === f.n; });
    }
    draftFileRefs(d).forEach(function (p) {
      if (!(p.binary ? binary : text)[p.n] || occupied(p)) return;
      if (p.binary && !window.WsTextFile.isValidBinaryAttachmentName(p.ref)) return;
      (p.binary ? binFiles : textFiles).push(loadDraftTextFile(p));
    });
    var loose = [], held = holdSync;
    function owned(f) { return !mine || mine.has(f.id); }
    parts.filter(function (p) { return p && p.blob; }).sort(function (a, b) {
      return Number(owned(b)) - Number(owned(a));
    }).forEach(function (p) {
      var f = loadDraftTextFile(p);
      var fresh = !owned(f) || !(f.n >= 1) || f.binary && f.n > 9999 || occupied(f);
      if (fresh) f.n = f.binary ? nextBinNum() : nextTextNum();
      if (!f.n) throw new Error("No available draft file number");
      if (fresh || !(f.binary ? binary : text)[f.n]) loose.push(f);
      if (f.binary) { binFiles.push(f); binSeq = Math.max(binSeq, f.n); }
      else { textFiles.push(f); txtSeq = Math.max(txtSeq, f.n); }
    });
    if (loose.length) {
      var start = ctext.selectionStart, end = ctext.selectionEnd;
      // editField dispatches input synchronously. Keep the other recovered
      // chips alive until all their missing markers have been inserted.
      holdSync = true;
      try {
        ctext.setSelectionRange(ctext.value.length, ctext.value.length);
        loose.forEach(function (f) { if (f.binary) insertBinMarker(f.n); else insertTextMarker(f.n); });
        ctext.setSelectionRange(start, end);
      } finally { holdSync = held; }
    }
    textFiles.sort(function (a, b) { return a.n - b.n; });
    binFiles.sort(function (a, b) { return a.n - b.n; });
  }

  // Compute every changed span in the original text. In particular, a
  // prefix ending inside a tag is not sufficient to decide its opacity.
  function renumberDraftMarkers(d, pattern, replace) {
    var old = d.text || "", changes = [], ranges = d.capsules || [], i = 0;
    var text = window.WsCapsules.replaceAttachmentMarkers(old, new RegExp(pattern, "g"), function (mark, n, at) {
      while (i < ranges.length && ranges[i].end <= at) i++;
      if (i < ranges.length && ranges[i].start <= at && ranges[i].kind === "capture") return mark;
      var value = replace(mark, +n);
      if (value !== mark) changes.push({ start: at, end: at + mark.length, width: value.length });
      return value;
    });
    if (!changes.length) return d;
    function offset(pos) {
      var shift = 0;
      for (var j = 0; j < changes.length; j++) {
        var c = changes[j];
        if (pos <= c.start) break;
        if (pos < c.end) return c.start + shift + Math.min(pos - c.start, c.width);
        shift += c.width - (c.end - c.start);
      }
      return pos + shift;
    }
    function move(r) { return Object.assign({}, r, { start: offset(r.start), end: offset(r.end) }); }
    return Object.assign({}, d, { text: text,
      sel: Array.isArray(d.sel) ? d.sel.map(offset) : [text.length, text.length],
      mentions: (d.mentions || []).map(move).map(function (r) {
        r.text = text.slice(r.start, r.end);
        return r;
      }),
      capsules: ranges.map(move).map(function (r) {
        if (r.kind !== "capture" && r.payload) r.payload = Object.assign({}, r.payload, { anchor: text.slice(r.start, r.end) });
        return r;
      })
    });
  }

  // Current attachments keep their numbers. Each kind has an independent
  // pool, including its returned refs and its removed-ref tombstones.
  function captureFilePool(meta, current, incoming, base, files, dead, binary) {
    var field = binary ? "binFiles" : "textFiles", lost = binary ? "lostBinFiles" : "lostTextFiles";
    var tombstones = binary ? "removedBinRefs" : "removedTextRefs";
    var removed = new Set(meta[tombstones] || []), pool = new Map(), used = new Set(), top = 0;
    var limit = binary ? 9999 : 999999;
    function refs(d) { return (d && d[field] || []).filter(function (p) { return p.ref; }); }
    var now = new Set(refs(incoming).map(function (p) { return p.ref; }));
    var previous = new Set(refs(base).map(function (p) { return p.ref; }));
    previous.forEach(function (ref) { if (!now.has(ref)) removed.add(ref); });
    now.forEach(function (ref) { if (!previous.has(ref)) removed.delete(ref); });
    meta[tombstones] = Array.from(removed).slice(-DRAFT_TOMBSTONES);
    function reserve(n) { used.add(n); top = Math.max(top, n); }
    function id(p) { return p.ref ? "ref:" + p.ref : p.id; }
    function owns(p) { return !!p.binary === binary; }
    function parts(d, blobs) { return (blobs || []).filter(owns).concat(refs(d)); }
    var local = parts(incoming, files), remote = parts(current && current.draft, current && current.textFiles);
    function reserveLiterals(d, list) {
      if (!d) return;
      var nums = attachmentMarkerNums(d.text, binary ? BIN_MARKER : TEXT_MARKER);
      list.forEach(function (p) { delete nums[p.n]; });
      Object.keys(nums).forEach(function (n) { reserve(+n); });
      if (!binary) (d.textRefs || []).forEach(function (p) { reserve(p.n); });
    }
    reserveLiterals(current && current.draft, remote);
    reserveLiterals(incoming, local);
    remote.concat(local).forEach(function (p) {
      var key = id(p), n = p.n;
      if (!key || dead.has(key) || p.ref && removed.has(p.ref) || pool.has(key)) return;
      if (!(n >= 1) || n > limit || used.has(n)) {
        n = top >= limit ? 1 : top + 1;
        while (used.has(n)) n++;
        if (n > limit) throw new Error("No available capture file number");
      }
      reserve(n);
      var item = Object.assign({}, p, { n: n });
      if (binary) item.binary = true;
      pool.set(key, item);
    });
    function number(d, blobs) {
      if (!d) return d;
      var map = {};
      parts(d, blobs).forEach(function (p) {
        var item = pool.get(id(p));
        if (item && item.n !== p.n) map[p.n] = item.n;
      });
      if (!Object.keys(map).length) return d;
      var result = renumberDraftMarkers(d, binary ? BIN_MARKER : TEXT_MARKER, function (mark, n) {
        return map[n] ? (binary ? binMarker : textMarker)(map[n]) : mark;
      });
      result = Object.assign({}, result);
      result[field] = (d[field] || []).map(function (p) { return Object.assign({}, p, { n: map[p.n] || p.n }); });
      result[lost] = (d[lost] || []).map(function (n) { return map[n] || n; });
      return result;
    }
    function selected(list) {
      return list.map(function (p) { return pool.get(id(p)); }).filter(Boolean);
    }
    return { number: number, local: selected(local), remote: selected(remote), all: Array.from(pool.values()) };
  }
