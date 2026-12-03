// Composer file-backed large text attachments (> 4 KiB, <textfile>) and lazy preview.
  // --- composer large text files -------------------------------------------
  // Pastes > 4 KiB (UTF-8 bytes) and dropped/picked UTF-8 text files > 4 KiB
  // (up to 10 MiB) stay in browser memory / IndexedDB until send, share the
  // [Text #N] numbering sequence with inline <textref>, and share the 8-file
  // per-message cap with images. Sent tiles carry metadata only and fetch at
  // most the first 64 KiB lazily via a Range request on click.
  var textFiles = [], txtFileTrash = {};
  var TEXTFILE_MAX_BYTES = 10 * 1024 * 1024;
  var TEXTFILE_PREVIEW_SLICE = 64 * 1024;
  var tfPreviewSeq = 0;

  var isValidTextAttachmentName = window.WsTextFile.isValidTextAttachmentName;
  var textAttachmentBaseName = window.WsTextFile.textAttachmentBaseName;
  var cleanTextFileName = window.WsTextFile.cleanTextFileName;
  var countTextFileLines = window.WsTextFile.countTextFileLines;
  var decodeUtf8PrefixTrimmed = window.WsTextFile.decodeUtf8PrefixTrimmed;
  var decodeUtf8Fatal = window.WsTextFile.decodeUtf8Fatal;
  function readBlobBytes(blob) {
    if (!blob) return Promise.resolve(new Uint8Array(0));
    if (typeof blob.arrayBuffer === "function") {
      return blob.arrayBuffer().then(function (buf) { return new Uint8Array(buf); });
    }
    if (typeof FileReader === "function") {
      return new Promise(function (resolve, reject) {
        var rd = new FileReader();
        rd.onload = function () { resolve(new Uint8Array(rd.result)); };
        rd.onerror = reject;
        rd.readAsArrayBuffer(blob);
      });
    }
    return Promise.reject(new Error("unreadable blob"));
  }
  function bytesToBase64(bytes) {
    var bin = "", chunk = 0x8000;
    for (var i = 0; i < bytes.length; i += chunk) {
      bin += String.fromCharCode.apply(null, bytes.subarray(i, Math.min(i + chunk, bytes.length)));
    }
    if (typeof btoa === "function") return btoa(bin);
    if (typeof Buffer === "function") return Buffer.from(bytes).toString("base64");
    return "";
  }
  function textFileBase64(blob) {
    return readBlobBytes(blob).then(bytesToBase64);
  }
  var parseTextBlocks = window.WsTextFile.parseTextBlocks;
  var stripTextBlocks = window.WsTextFile.stripTextBlocks;
  function sharedAttachmentCount() {
    return (typeof imgs !== "undefined" ? imgs.length : 0) + textFiles.length;
  }
  function planSendTextBudget(proseText, mentionList, closeList, inlineList, existingFileCount, imageCount) {
    return window.WsTextFile.planSendTextBudget({
      proseText: proseText, mentions: (mentionList || []).map(function (m) { return m.text; }),
      closeReasons: (closeList || []).map(function (r) { return r.reason; }),
      inlineRefs: inlineList || [], existingFileCount: existingFileCount, imageCount: imageCount
    });
  }
  function dropTextFile(it) {
    var i = textFiles.indexOf(it);
    if (i >= 0) textFiles.splice(i, 1);
  }
  function attachTextFileBlob(blob, rawName, el, opts) {
    if (!blob) return null;
    if (blob.size > TEXTFILE_MAX_BYTES) {
      noteWarn(wsT("js.textfile.big", rawName || wsT("js.img.thefile")));
      return null;
    }
    if (sharedAttachmentCount() >= IMG_MAX) {
      noteWarn(wsT("js.textfile.max", IMG_MAX));
      return null;
    }
    var name = cleanTextFileName(rawName || "");
    var bytes = opts && typeof opts.bytes === "number" ? opts.bytes : blob.size;
    var lines = opts && typeof opts.lines === "number" ? opts.lines : 0;
    var it = { id: "", n: nextTextNum(), name: name, bytes: bytes, lines: lines, ref: "", blob: blob };
    textFiles.push(it);
    renderImgs();
    insertTextMarker(it.n, el || ctext);
    queueDraft();
    return it;
  }
  function attachLargePaste(plain, el) {
    var raw = encodeUTF8(String(plain || ""));
    if (raw.length > TEXTFILE_MAX_BYTES) {
      noteWarn(wsT("js.textfile.big", wsT("js.textfile.paste")));
      return null;
    }
    if (sharedAttachmentCount() >= IMG_MAX) {
      noteWarn(wsT("js.textfile.max", IMG_MAX));
      return null;
    }
    var blob = new Blob([raw], { type: "text/plain;charset=utf-8" });
    return attachTextFileBlob(blob, "", el, { bytes: raw.length, lines: countTextFileLines(raw) });
  }
  function attachDroppedTextFiles(files, el) {
    if (!files || !files.length) return Promise.resolve();
    var target = el || ctext;
    return files.reduce(function (chain, f) {
      return chain.then(function () {
        var fname = (f && f.name) || wsT("js.img.thefile");
        if (f.size > TEXTFILE_MAX_BYTES) {
          noteWarn(wsT("js.img.refused", wsT("js.textfile.big", fname)));
          return;
        }
        return readBlobBytes(f).then(function (buf) {
          var decoded = decodeUtf8Fatal(buf);
          if (decoded === null) {
            noteWarn(wsT("js.img.refused", wsT("js.textfile.notutf8", fname)));
            return;
          }
          if (buf.length <= TEXTREF_FILE_THRESHOLD_BYTES) {
            attachTextRef(decoded, target);
            return;
          }
          if (sharedAttachmentCount() >= IMG_MAX) {
            noteWarn(wsT("js.img.refused", wsT("js.textfile.max", IMG_MAX)));
            return;
          }
          attachTextFileBlob(f, f.name || "", target, { bytes: buf.length, lines: countTextFileLines(buf) });
        }, function () {
          noteWarn(wsT("js.img.readfail", fname));
        });
      });
    }, Promise.resolve());
  }
  function unattachTextFile(n) {
    var it = textFiles.filter(function (f) { return f.n === n; })[0];
    if (!it) return false;
    dropTextFile(it);
    txtFileTrash[it.n] = it;
    renderImgs();
    deleteTextMarkers(it.n);
    queueDraft();
    return true;
  }
  function clearTextFileTrash() { txtFileTrash = {}; }
  function syncTextFileMarkers() {
    if (holdSync || (!textFiles.length && !Object.keys(txtFileTrash).length)) return;
    var have = allTextNums(), changed = false;
    textFiles.slice().forEach(function (it) {
      if (!have[it.n]) { dropTextFile(it); txtFileTrash[it.n] = it; changed = true; }
    });
    Object.keys(txtFileTrash).forEach(function (k) {
      var it = txtFileTrash[k];
      if (have[it.n]) { delete txtFileTrash[k]; textFiles.push(it); changed = true; }
    });
    if (!changed) return;
    textFiles.sort(function (a, b) { return a.n - b.n; });
    renderImgs();
  }
  function textFileLabel(it) {
    return it && it.name ? it.name : "Text #" + it.n;
  }
  function textFileTitle(it) {
    var sz = formatTextRefBytes(it.bytes || 0), lines = it.lines || 0;
    return it.name
      ? wsT("js.textfile.title.named", it.n, it.name, sz, lines)
      : wsT("js.textref.title", it.n, sz, lines);
  }
  function textFilePopTitle(it) {
    return it.name
      ? wsT("js.textfile.pop.title.named", it.n, it.name)
      : wsT("js.textref.pop.title", it.n);
  }
  function makeTextFilePreviewTemplate(it, src) {
    var bytes = typeof it.bytes === "number" ? it.bytes : 0;
    var lines = typeof it.lines === "number" ? it.lines : 0;
    var tpl = doc.createElement("template");
    tpl.className = "icapsule-source";
    var rootNode = tpl.content || tpl;
    var hd = doc.createElement("div"), title = doc.createElement("b"), meta = doc.createElement("span"), pre = doc.createElement("pre"), foot = doc.createElement("div"), note = doc.createElement("span");
    hd.className = "icapsule-pop-hd";
    title.className = "icapsule-pop-title";
    title.textContent = textFilePopTitle(it);
    meta.className = "icapsule-pop-meta-dim";
    meta.textContent = wsT("js.textref.pop.meta", formatTextRefBytes(bytes), lines);
    hd.appendChild(title);
    hd.appendChild(meta);
    pre.className = "icapsule-pop-textref";
    pre.setAttribute("data-textfile-body", "1");
    pre.textContent = wsT("js.textfile.loading");
    foot.className = "icapsule-pop-tf-foot";
    note.className = "icapsule-pop-meta-dim";
    note.setAttribute("data-textfile-note", "1");
    foot.appendChild(note);
    if (src) {
      var a = doc.createElement("a");
      a.className = "icapsule-pop-tf-raw";
      a.href = src;
      a.target = "_blank";
      a.rel = "noopener noreferrer";
      a.textContent = wsT("js.textfile.open_raw");
      foot.appendChild(a);
    }
    rootNode.appendChild(hd);
    rootNode.appendChild(pre);
    rootNode.appendChild(foot);
    return tpl;
  }
  function makeTextFileChip(it) {
    var src = it.ref ? attachSrc(it.ref) : "";
    var el = doc.createElement("span"), ico = doc.createElement("span"), info = doc.createElement("span"), lbl = doc.createElement("span"), meta = doc.createElement("span"), num = doc.createElement("span"), x = doc.createElement("button");
    el.className = "txtchip is-file";
    el.setAttribute("data-txtchip", String(it.n));
    el.setAttribute("data-textfile-n", String(it.n));
    el.setAttribute("data-textfile-bytes", String(it.bytes || 0));
    el.setAttribute("data-textfile-lines", String(it.lines || 0));
    if (it.name) el.setAttribute("data-textfile-name", it.name);
    if (src) el.setAttribute("data-textfile-src", src);
    if (it.blob) el._wsTextFileBlob = it.blob;
    el.setAttribute("data-icapsule", "1");
    el.setAttribute("data-icapsule-click", "1");
    el.setAttribute("role", "button");
    el.setAttribute("tabindex", "0");
    el.setAttribute("aria-haspopup", "dialog");
    el.setAttribute("aria-expanded", "false");
    el.title = textFileTitle(it);
    ico.className = "txtchip-ico";
    ico.appendChild(makeFileTextIcon());
    el.appendChild(ico);
    info.className = "txtfile-info";
    lbl.className = "txtfile-label";
    lbl.textContent = textFileLabel(it);
    meta.className = "txtfile-meta";
    meta.textContent = wsT("js.textref.pop.meta", formatTextRefBytes(it.bytes || 0), it.lines || 0);
    info.appendChild(lbl);
    info.appendChild(meta);
    el.appendChild(info);
    num.className = "inum";
    num.textContent = "#" + it.n;
    el.appendChild(num);
    x.type = "button";
    x.className = "untxt";
    x.setAttribute("data-untxt", String(it.n));
    x.title = wsT("js.textref.remove");
    x.textContent = "×";
    el.appendChild(x);
    el.appendChild(makeTextFilePreviewTemplate(it, src));
    return el;
  }
  function makeTextFileThumb(tf) {
    var src = tf.src || (tf.attachmentName ? attachSrc(tf.attachmentName) : (tf.ref ? attachSrc(tf.ref) : ""));
    var el = doc.createElement("span"), ico = doc.createElement("span"), info = doc.createElement("span"), lbl = doc.createElement("span"), meta = doc.createElement("span"), num = doc.createElement("span");
    el.className = "textref-thumb is-file";
    el.setAttribute("data-textfile", String(tf.n));
    el.setAttribute("data-textfile-n", String(tf.n));
    el.setAttribute("data-textfile-bytes", String(tf.bytes || 0));
    el.setAttribute("data-textfile-lines", String(tf.lines || 0));
    if (tf.name) el.setAttribute("data-textfile-name", tf.name);
    if (src) el.setAttribute("data-textfile-src", src);
    if (tf.blob) el._wsTextFileBlob = tf.blob;
    el.setAttribute("data-icapsule", "1");
    el.setAttribute("data-icapsule-click", "1");
    el.setAttribute("role", "button");
    el.setAttribute("tabindex", "0");
    el.setAttribute("aria-haspopup", "dialog");
    el.setAttribute("aria-expanded", "false");
    el.title = textFileTitle(tf);
    ico.className = "textref-ico";
    ico.appendChild(makeFileTextIcon());
    el.appendChild(ico);
    info.className = "txtfile-info";
    lbl.className = "txtfile-label";
    lbl.textContent = textFileLabel(tf);
    meta.className = "txtfile-meta";
    meta.textContent = wsT("js.textref.pop.meta", formatTextRefBytes(tf.bytes || 0), tf.lines || 0);
    info.appendChild(lbl);
    info.appendChild(meta);
    el.appendChild(info);
    num.className = "tnum";
    num.textContent = "#" + tf.n;
    el.appendChild(num);
    el.appendChild(makeTextFilePreviewTemplate(tf, src));
    return el;
  }
  function makeTextFileTag(tf) {
    var src = tf.src || (tf.attachmentName ? attachSrc(tf.attachmentName) : (tf.ref ? attachSrc(tf.ref) : ""));
    var el = doc.createElement("span"), lbl = doc.createElement("span");
    el.className = "txttag";
    el.setAttribute("data-textfile-n", String(tf.n));
    el.setAttribute("data-textfile-bytes", String(tf.bytes || 0));
    el.setAttribute("data-textfile-lines", String(tf.lines || 0));
    if (tf.name) el.setAttribute("data-textfile-name", tf.name);
    if (src) el.setAttribute("data-textfile-src", src);
    if (tf.blob) el._wsTextFileBlob = tf.blob;
    el.setAttribute("data-icapsule", "1");
    el.setAttribute("data-icapsule-click", "1");
    el.setAttribute("role", "button");
    el.setAttribute("tabindex", "0");
    el.setAttribute("aria-haspopup", "dialog");
    el.setAttribute("aria-expanded", "false");
    el.title = textFileTitle(tf);
    el.appendChild(makeFileTextIcon());
    lbl.textContent = "Text #" + tf.n;
    el.appendChild(lbl);
    el.appendChild(makeTextFilePreviewTemplate(tf, src));
    return el;
  }
  function loadTextFilePopover(trigger, pop) {
    if (!trigger || !pop) return;
    var src = trigger.getAttribute("data-textfile-src") || "";
    var numAttr = trigger.getAttribute("data-textfile-n");
    if (!src && !numAttr) return;
    var pre = pop.querySelector && pop.querySelector("[data-textfile-body]");
    if (!pre) return;
    var note = pop.querySelector && pop.querySelector("[data-textfile-note]");
    var totalBytes = +(trigger.getAttribute("data-textfile-bytes") || 0) || 0;
    var seq = ++tfPreviewSeq;
    function applySlice(bytes, total) {
      if (seq !== tfPreviewSeq || !pop || pop.hidden || icapsuleActive !== trigger) return;
      pre.textContent = decodeUtf8PrefixTrimmed(bytes);
      if (note) {
        var shown = bytes.length;
        note.textContent = wsT("js.textfile.showing", formatTextRefBytes(shown), formatTextRefBytes(total || shown));
      }
      if (typeof icapsulePlace === "function") icapsulePlace();
    }
    var blob = trigger._wsTextFileBlob || null;
    if (!blob && numAttr) {
      var found = textFiles.filter(function (f) { return f.n === +numAttr && f.blob; })[0];
      if (found) blob = found.blob;
    }
    if (blob && !src) {
      var total = blob.size || totalBytes;
      if (total === 0) { applySlice(new Uint8Array(0), 0); return; }
      var slice = typeof blob.slice === "function" ? blob.slice(0, TEXTFILE_PREVIEW_SLICE) : blob;
      readBlobBytes(slice).then(function (bytes) {
        applySlice(bytes.length > TEXTFILE_PREVIEW_SLICE ? bytes.subarray(0, TEXTFILE_PREVIEW_SLICE) : bytes, total);
      }, function () {
        if (seq !== tfPreviewSeq || icapsuleActive !== trigger) return;
        pre.textContent = wsT("js.textfile.loadfail");
      });
      return;
    }
    if (!src) return;
    if (totalBytes === 0 && trigger.getAttribute("data-textfile-bytes") === "0") {
      applySlice(new Uint8Array(0), 0);
      return;
    }
    fetch(src, {
      credentials: "same-origin",
      headers: { Range: "bytes=0-" + (TEXTFILE_PREVIEW_SLICE - 1) }
    }).then(function (res) {
      if (!res.ok) throw new Error("http " + res.status);
      return res.arrayBuffer();
    }).then(function (buf) {
      var bytes = new Uint8Array(buf);
      if (bytes.length > TEXTFILE_PREVIEW_SLICE) bytes = bytes.subarray(0, TEXTFILE_PREVIEW_SLICE);
      applySlice(bytes, totalBytes || bytes.length);
    }).catch(function () {
      if (seq !== tfPreviewSeq || !pop || pop.hidden || icapsuleActive !== trigger) return;
      pre.textContent = wsT("js.textfile.loadfail");
    });
  }
  var cattach = $("cattach"), cfile = $("cfile");
  if (cattach && cfile) {
    cattach.addEventListener("click", function () { cfile.click(); });
    cfile.addEventListener("change", function () {
      var picked = Array.prototype.slice.call(cfile.files || []);
      cfile.value = "";
      if (!picked.length) return;
      if (ctext) ctext.focus();
      addFiles(picked, ctext);
    });
  }
