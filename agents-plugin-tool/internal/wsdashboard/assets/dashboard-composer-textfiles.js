// Composer file-backed large text attachments (> 64 KiB, <textfile>) and lazy preview.
  // --- composer large text files -------------------------------------------
  // Pastes > 64 KiB (UTF-8 bytes) and dropped/picked UTF-8 text files > 64 KiB
  // (up to 10 MiB) stay in browser memory / IndexedDB until send, share the
  // [Text #N] numbering sequence with inline <textref>, and share the 8-file
  // per-message cap with images. Sent tiles carry metadata only and fetch at
  // most the first 64 KiB lazily via a Range request on click.
  var textFiles = [], txtFileTrash = {};
  var TEXTFILE_MAX_BYTES = 10 * 1024 * 1024;
  var TEXTFILE_BLOCK_RESERVE = 4096;
  var TEXTFILE_PREVIEW_SLICE = 64 * 1024;
  var TEXTFILE_NAME_MAX_BYTES = 120;
  var TEXT_ATTACH_NAME_RE = /^[0-9a-f]{16}-[1-9][0-9]?\.txt$/;
  var TEXTFILE_HDR_RE = /^<textfile id="#([1-9][0-9]{0,5})" bytes="(0|[1-9][0-9]{0,8})" lines="(0|[1-9][0-9]{0,8})" preview="(0|[1-9][0-9]{0,8})"(?: name="([^"<>&/\\\x00-\x1f\x7f]+)")? path="([^"<>\x00\r\n]+)">$/;
  var _utf8FatalDec = typeof TextDecoder === "function" ? new TextDecoder("utf-8", { fatal: true }) : null;
  var tfPreviewSeq = 0;

  function isValidTextAttachmentName(name) {
    return typeof name === "string" && TEXT_ATTACH_NAME_RE.test(name);
  }
  function textAttachmentBaseName(filePath) {
    if (typeof filePath !== "string" || !filePath) return null;
    var slash = Math.max(filePath.lastIndexOf("/"), filePath.lastIndexOf("\\"));
    var base = slash >= 0 ? filePath.slice(slash + 1) : filePath;
    return isValidTextAttachmentName(base) ? base : null;
  }
  function cleanTextFileName(raw) {
    if (typeof raw !== "string" || !raw) return "";
    var slash = Math.max(raw.lastIndexOf("/"), raw.lastIndexOf("\\"));
    var base = slash >= 0 ? raw.slice(slash + 1) : raw;
    var cleaned = "";
    Array.from(base).forEach(function (ch) {
      var cp = ch.codePointAt(0);
      if (cp === undefined || cp < 0x20 || cp === 0x7f) return;
      if (ch === '"' || ch === "<" || ch === ">" || ch === "&" || ch === "/" || ch === "\\") return;
      cleaned += ch;
    });
    cleaned = cleaned.trim();
    if (!cleaned) return "";
    if (utf8ByteLen(cleaned) <= TEXTFILE_NAME_MAX_BYTES) return cleaned;
    var out = "", used = 0;
    var chars = Array.from(cleaned);
    for (var i = 0; i < chars.length; i++) {
      var cb = utf8ByteLen(chars[i]);
      if (used + cb > TEXTFILE_NAME_MAX_BYTES) break;
      out += chars[i];
      used += cb;
    }
    return out.trim();
  }
  function countTextFileLines(input) {
    if (!input || !input.length) return 0;
    var lines = 0, i;
    if (typeof input === "string") {
      for (i = 0; i < input.length; i++) if (input.charCodeAt(i) === 10) lines++;
      if (input.charCodeAt(input.length - 1) !== 10) lines++;
      return lines;
    }
    for (i = 0; i < input.length; i++) if (input[i] === 10) lines++;
    if (input[input.length - 1] !== 10) lines++;
    return lines;
  }
  function decodeUtf8PrefixTrimmed(bytes) {
    if (!bytes || !bytes.length) return "";
    var len = bytes.length, end = len, i = len - 1;
    while (i >= 0 && len - 1 - i < 3 && (bytes[i] & 0xc0) === 0x80) i--;
    if (i >= 0) {
      var lead = bytes[i], expected = 0;
      if ((lead & 0x80) === 0) expected = 1;
      else if (lead >= 0xc2 && lead <= 0xdf) expected = 2;
      else if (lead >= 0xe0 && lead <= 0xef) expected = 3;
      else if (lead >= 0xf0 && lead <= 0xf4) expected = 4;
      if (expected > 1 && len - i < expected) end = i;
    }
    return decodeUTF8(bytes, 0, end);
  }
  function decodeUtf8Fatal(bytes) {
    if (_utf8FatalDec) {
      try { return _utf8FatalDec.decode(bytes); } catch (e) { return null; }
    }
    return decodeUTF8(bytes, 0, bytes.length);
  }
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
  function parseTextBlocks(text) {
    text = String(text || "");
    if (!text) return [];
    if (text.indexOf("<textref ") < 0 && text.indexOf("<textfile ") < 0) return [{ text: text }];
    var raw = encodeUTF8(text);
    var openRef = encodeUTF8("<textref "), closeRef = encodeUTF8("</textref>");
    var openFile = encodeUTF8("<textfile "), closeFile = encodeUTF8("</textfile>");
    var parts = [], plainStart = 0, pos = 0;
    function matchAt(at, sig) {
      if (at + sig.length > raw.length) return false;
      for (var k = 0; k < sig.length; k++) if (raw[at + k] !== sig[k]) return false;
      return true;
    }
    while (pos < raw.length) {
      if (raw[pos] !== 60) { pos++; continue; }
      if (matchAt(pos, openRef)) {
        var gt = -1, lim = Math.min(raw.length, pos + 64);
        for (var j = pos + openRef.length; j < lim; j++) if (raw[j] === 62) { gt = j; break; }
        if (gt >= 0) {
          var hdr = decodeUTF8(raw, pos, gt + 1);
          var rm = /^<textref id="#([1-9][0-9]{0,5})" bytes="(0|[1-9][0-9]{0,8})">$/.exec(hdr);
          if (rm) {
            var rNum = +rm[1], rBytes = +rm[2], rStart = gt + 1, rEnd = rStart + rBytes;
            if (rEnd + closeRef.length <= raw.length && matchAt(rEnd, closeRef)) {
              if (pos > plainStart) parts.push({ text: decodeUTF8(raw, plainStart, pos) });
              var body = decodeUTF8(raw, rStart, rEnd);
              parts.push({ ref: { n: rNum, body: body, bytes: rBytes, lines: countTextRefLines(body) } });
              pos = rEnd + closeRef.length;
              plainStart = pos;
              continue;
            }
          }
        }
      } else if (matchAt(pos, openFile)) {
        var fgt = -1, flim = Math.min(raw.length, pos + 4096);
        for (var fj = pos + openFile.length; fj < flim; fj++) if (raw[fj] === 62) { fgt = fj; break; }
        if (fgt >= 0) {
          var fhdr = decodeUTF8(raw, pos, fgt + 1);
          var fm = TEXTFILE_HDR_RE.exec(fhdr);
          if (fm) {
            var fNum = +fm[1], fBytes = +fm[2], fLines = +fm[3], fPrev = +fm[4];
            var fName = fm[5] || "", fPath = fm[6] || "";
            var fStart = fgt + 1, fEnd = fStart + fPrev;
            if ((!fName || utf8ByteLen(fName) <= TEXTFILE_NAME_MAX_BYTES) && fEnd + closeFile.length <= raw.length && matchAt(fEnd, closeFile)) {
              if (pos > plainStart) parts.push({ text: decodeUTF8(raw, plainStart, pos) });
              var preview = decodeUTF8(raw, fStart, fEnd);
              var rawBlock = decodeUTF8(raw, pos, fEnd + closeFile.length);
              parts.push({
                file: {
                  n: fNum, bytes: fBytes, lines: fLines, previewBytes: fPrev,
                  preview: preview, name: fName, path: fPath,
                  attachmentName: textAttachmentBaseName(fPath) || "",
                  raw: rawBlock
                }
              });
              pos = fEnd + closeFile.length;
              plainStart = pos;
              continue;
            }
          }
        }
      }
      pos++;
    }
    if (plainStart < raw.length) parts.push({ text: decodeUTF8(raw, plainStart, raw.length) });
    return parts;
  }
  function stripTextBlocks(text, acceptFile) {
    text = String(text || "");
    if (!text || (text.indexOf("<textref ") < 0 && text.indexOf("<textfile ") < 0)) {
      return { text: text, refs: [], files: [] };
    }
    var accept = typeof acceptFile === "function" ? acceptFile : function (tf) { return !!tf.attachmentName; };
    var parts = parseTextBlocks(text), refs = [], files = [], kept = "";
    parts.forEach(function (p) {
      if (p.ref) { refs.push(p.ref); return; }
      if (p.file) {
        if (accept(p.file)) { files.push(p.file); return; }
        kept += p.file.raw;
        return;
      }
      var seg = p.text;
      if (kept && kept.charAt(kept.length - 1) === "\n") seg = seg.replace(/^\r?\n+/, "");
      kept += seg;
    });
    if (!refs.length && !files.length) return { text: text, refs: [], files: [] };
    return { text: kept.replace(/^(?:\r?\n)+|(?:\r?\n)+$/g, ""), refs: refs, files: files };
  }
  function sharedAttachmentCount() {
    return (typeof imgs !== "undefined" ? imgs.length : 0) + textFiles.length;
  }
  function planSendTextBudget(proseText, mentionList, closeList, inlineList, existingFileCount, imageCount) {
    var extraBytes = 0;
    (mentionList || []).forEach(function (m) { extraBytes += utf8ByteLen(String(m && m.text || "").trim()); });
    (closeList || []).forEach(function (r) { extraBytes += utf8ByteLen(String(r && r.reason || "").trim()); });
    function measure(kept, filesCount) {
      var serialized = kept.length ? serializeTextRefs(proseText, kept) : (proseText || "");
      return utf8ByteLen(serialized.trim()) + extraBytes + filesCount * TEXTFILE_BLOCK_RESERVE;
    }
    var kept = (inlineList || []).slice(), promoted = [];
    var total = measure(kept, existingFileCount);
    if (imageCount + existingFileCount > IMG_MAX) {
      return { ok: false, reason: "slots", bytes: total };
    }
    while (total > TEXTREF_MAX_BYTES && kept.length) {
      var bestIdx = 0, bestBytes = utf8ByteLen(textRefBlock(kept[0].n, kept[0].body));
      for (var i = 1; i < kept.length; i++) {
        var cb = utf8ByteLen(textRefBlock(kept[i].n, kept[i].body));
        if (cb > bestBytes || (cb === bestBytes && kept[i].n < kept[bestIdx].n)) {
          bestIdx = i; bestBytes = cb;
        }
      }
      var cand = kept[bestIdx];
      var trialKept = kept.filter(function (_, idx) { return idx !== bestIdx; });
      var trialTotal = measure(trialKept, existingFileCount + promoted.length + 1);
      if (trialTotal >= total) break;
      if (imageCount + existingFileCount + promoted.length + 1 > IMG_MAX) {
        return { ok: false, reason: "slots", bytes: total };
      }
      kept.splice(bestIdx, 1);
      promoted.push(cand);
      total = trialTotal;
    }
    if (total > TEXTREF_MAX_BYTES) return { ok: false, reason: "overcap", bytes: total };
    kept.sort(function (a, b) { return a.n - b.n; });
    promoted.sort(function (a, b) { return a.n - b.n; });
    return { ok: true, keptInline: kept, promoted: promoted, bytes: total };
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
          if (buf.length <= TEXTREF_MAX_BYTES) {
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
