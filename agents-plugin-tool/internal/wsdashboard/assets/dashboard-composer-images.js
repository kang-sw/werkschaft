// Composer image attachments and markers.
  // --- composer images -------------------------------------------------------
  // A pasted or dropped image is a thumbnail chip held in the page and
  // uploaded only with the send, so an abandoned paste never touches disk. A
  // chip a cancel returned has a ref instead of data: the file the daemon
  // already wrote, which a re-send names rather than uploads again.
  //
  // Each image has a number n, and the text names it with an "[Image #n]"
  // marker inserted at the cursor. Marker and chip stay in sync: deleting the
  // marker drops the chip, removing the chip deletes the marker. A dropped
  // image waits in imgTrash, so an undo that brings its marker back brings
  // the chip back too. Numbers are never reused or rewritten within a draft
  // (rewriting text the user is editing shakes it). Each send is its own
  // held message, numbered as the draft numbered it; a fresh draft numbers
  // from 1 again.
  //
  // The board's note pens (item notes and topic notes) take pasted images
  // too: one image list and one number sequence span the composer text and
  // every note, since one send carries them all. An image's chip sits with
  // the open popup whose note names it; closed notes and notes whose items
  // left the board keep their image chips in the composer's row.
  var cimgs = $("cimgs"), imgs = [], imgSeq = 0, imgTrash = {}, holdSync = false, imgLayout = "";
  var IMG_TYPES = { "image/png": 1, "image/jpeg": 1, "image/gif": 1, "image/webp": 1 };
  var IMG_MAX = 8, IMG_BYTES = 10 * 1024 * 1024;
  var MARKER = "\\[Image #([1-9][0-9]{0,5})\\]";
  function attachSrc(name) { return "/s/" + rid + "/attachment/" + encodeURIComponent(name); }
  function marker(n) { return "[Image #" + n + "]"; }
  // markerNums is the set of image numbers text's markers name.
  function markerNums(text) {
    return attachmentMarkerNums(text, MARKER);
  }
  function attachmentMarkerNums(text, pattern) {
    text = String(text || "");
    var out = {}, re = new RegExp(pattern, "g"), m;
    if (text.indexOf("<") >= 0) {
      window.WsCapsules.replaceAttachmentMarkers(text, re, function (mark, n) {
        out[+n] = true;
        return mark;
      });
    } else {
      while ((m = re.exec(text))) out[+m[1]] = true;
    }
    return out;
  }
  // Closed notes live off-DOM. The active popup replaces its stored value
  // so marker ownership follows edits before the input callback persists them.
  function boardNotes() {
    var notes = window.WsBoardNotes ? window.WsBoardNotes.entries().map(function (entry) {
      return { key: entry.key, value: entry.text };
    }) : [];
    var popup = typeof boardPopup !== "undefined" && boardPopup;
    var target = popup && popup.isOpen() && popup.currentTarget();
    if (target && /^(item|topic|panel):/.test(target.key)) {
      notes = notes.filter(function (entry) { return entry.key !== target.key; });
      notes.push({ key: target.key, value: popup.getValue(), el: popup.getTextarea() });
    }
    var tr = window.WsTopicReply;
    if (tr && typeof tr.isOpen === "function" && tr.isOpen()) {
      var trKey = tr.activeKey();
      if (trKey) {
        notes = notes.filter(function (entry) { return entry.key !== trKey; });
        notes.push({ key: trKey, value: tr.getValue(), el: tr.getTextarea() });
      }
    }
    return notes;
  }
  // strayChips are the answer chips whose item left the board: their notes
  // still go with the send, so their markers still name images.
  function strayChips() { return chipList().filter(function (c) { return c.note && !boardItem(c.id); }); }
  // allNums is the set of image numbers the markers of the whole draft name:
  // the composer text, every note on the board, and the stray chips' notes.
  function allNums() {
    var text = [ctext.value].concat(boardNotes().map(function (n) { return n.value; }), strayChips().map(function (c) { return c.note; }));
    var nums = markerNums(text.join("\n"));
    bselections.forEach(function (s) { s.images.forEach(function (n) { nums[n] = true; }); });
    if (mpend) (mpend.images || []).forEach(function (n) { nums[n] = true; });
    inlineRows("capture").forEach(function (r) {
      var c = r.payload && r.payload.capture;
      if (c && Number.isSafeInteger(c.image) && c.image > 0) nums[c.image] = true;
    });
    return nums;
  }
  // nextNum is a number no image, dropped image, or marker of this draft
  // has used.
  function nextNum() {
    Object.keys(allNums()).forEach(function (k) { imgSeq = Math.max(imgSeq, +k); });
    return ++imgSeq;
  }
  var revealFrame = 0, revealEl = null, revealMirror = null;
  function textareaCaretScroll(el, pos, maxScroll) {
    if (!el.parentNode || !doc.createElement) return;
    if (!revealMirror || revealMirror.parentNode !== el.parentNode) {
      if (revealMirror && revealMirror.parentNode) revealMirror.parentNode.removeChild(revealMirror);
      revealMirror = doc.createElement("div");
      revealMirror.className = "chl chm";
      revealMirror.setAttribute("aria-hidden", "true");
      el.parentNode.appendChild(revealMirror);
    }
    var cs = window.getComputedStyle ? window.getComputedStyle(el) : null;
    if (el === ctext) {
      var pr = typeof chl !== "undefined" && chl ? chl.style.paddingRight : "";
      if (revealMirror.style.paddingRight !== pr) revealMirror.style.paddingRight = pr;
    } else if (cs) {
      revealMirror.style.width = el.clientWidth + "px";
      revealMirror.style.font = cs.font;
      revealMirror.style.lineHeight = cs.lineHeight;
      revealMirror.style.padding = cs.padding;
      revealMirror.style.boxSizing = cs.boxSizing;
    }
    var pre = (el.value || "").slice(0, pos);
    if (!pre || pre.slice(-1) === "\n") pre += "\u200b";
    if (revealMirror.textContent !== pre) revealMirror.textContent = pre;
    var padTop = cs ? parseFloat(cs.paddingTop) || 0 : 0;
    var padBottom = cs ? parseFloat(cs.paddingBottom) || 0 : 0;
    var lineH = (cs && parseFloat(cs.lineHeight)) || ((cs && parseFloat(cs.fontSize) || 13.5) * 1.45);
    var caretBottom = revealMirror.offsetHeight - padBottom;
    var caretTop = Math.max(padTop, caretBottom - lineH);
    var viewTop = el.scrollTop + padTop;
    var viewBottom = el.scrollTop + el.clientHeight - padBottom;
    if (caretBottom > viewBottom) {
      el.scrollTop = Math.min(maxScroll, caretBottom - (el.clientHeight - padBottom));
    } else if (caretTop < viewTop) {
      el.scrollTop = Math.max(0, caretTop - padTop);
    }
  }
  // revealCaret scrolls a maxed-out composer or textarea so a programmatically
  // inserted newline brings the caret into view (block: "nearest"), coalesced
  // into a single rAF so layout reads stay off the synchronous input path.
  function revealCaret(el) {
    if (!el) return;
    if (el.wsc && typeof el.wsc.revealCaret === "function") { el.wsc.revealCaret(); return; }
    if (typeof requestAnimationFrame !== "function") return;
    revealEl = el;
    if (revealFrame) return;
    revealFrame = requestAnimationFrame(function () {
      revealFrame = 0;
      var target = revealEl;
      revealEl = null;
      if (!target) return;
      var scroller = target.wsc ? target.wsc.editor : target;
      if (!scroller || (doc.activeElement !== target && doc.activeElement !== scroller)) return;
      var maxScroll = scroller.scrollHeight - scroller.clientHeight;
      if (!(maxScroll > 0)) return;
      var v = target.value || "";
      var pos = typeof target.selectionEnd === "number" ? target.selectionEnd : v.length;
      if (pos >= v.length) {
        if (scroller.scrollTop < maxScroll) scroller.scrollTop = maxScroll;
        return;
      }
      if (!target.wsc) textareaCaretScroll(target, pos, maxScroll);
    });
  }
  // editField replaces [start, end) of a text field's value with s through
  // the browser's editing command, so the undo stack keeps the edit, else
  // through setRangeText; either way an input event follows. A field that
  // cannot take the focus (a closed note) takes setRangeText, so the
  // command never edits whatever else holds the focus.
  function editField(el, start, end, s) {
    if (!(doc.activeElement === el || el.wsc && doc.activeElement === el.wsc.editor)) el.focus();
    el.setSelectionRange(start, end);
    var done = false;
    if (doc.activeElement === el || el.wsc && doc.activeElement === el.wsc.editor) {
      try { done = s ? doc.execCommand("insertText", false, s) : start === end || doc.execCommand("delete"); } catch (e) { done = false; }
    }
    if (!done) {
      el.setRangeText(s, start, end, "end");
      el.dispatchEvent(new Event("input", { bubbles: true }));
    }
    if (s && s.indexOf("\n") >= 0) revealCaret(el);
  }
  // editText is editField on the composer's text.
  function editText(start, end, s) { editField(ctext, start, end, s); }
  // The explorer has already resolved the path against its active tab root.
  // Use the composer's mention syntax and edit path; this never submits.
  function attachExplorerPath(path) {
    if (!ctext || !window.wsMention) return;
    window.WsCards.dismissFiles();
    var v = ctext.value, a = ctext.selectionStart, b = ctext.selectionEnd;
    var s = window.wsMention.mentionParts(path).text;
    if (a > 0 && !/\s/.test(v.charAt(a - 1))) s = " " + s;
    if (b >= v.length || !/\s/.test(v.charAt(b))) s += " ";
    editText(a, b, s);
  }
  // insertMarkers puts the markers for nums at el's cursor (the composer's
  // by default), spaced from the text around them.
  function insertMarkers(nums, el) {
    el = el || ctext;
    if (!nums.length) return;
    var v = el.value, a = el.selectionStart, b = el.selectionEnd, s = nums.map(marker).join(" ");
    if (a > 0 && !/\s/.test(v.charAt(a - 1))) s = " " + s;
    if (b >= v.length || !/\s/.test(v.charAt(b))) s += " ";
    editField(el, a, b, s);
  }
  // deleteMarkers deletes each marker naming n, with the space after it,
  // wherever the draft holds one: the composer, a note, or a stray chip's
  // note. The stray chips go first: each field edit re-syncs the images,
  // which a marker left in a stray chip would bring back.
  function deleteMarkers(n) {
    inlineRows("capture").forEach(function (r) {
      var c = r.payload && r.payload.capture;
      if (c && c.image === n) inlineEditor().upsert("capture", r.key,
        Object.assign({}, r.payload, { capture: Object.assign({}, c, { image: null, raster: "image-removed" }) }));
    });
    bselections.forEach(function (s) { s.images = s.images.filter(function (k) { return k !== n; }); });
    if (mpend) mpend.images = (mpend.images || []).filter(function (k) { return k !== n; });
    var src = "\\[Image #" + n + "\\] ?";
    function withoutMarker(text) {
      return window.WsCapsules.replaceAttachmentMarkers(text, new RegExp(src, "g"), function () { return ""; });
    }
    var stray = strayChips().filter(function (c) { return markerNums(c.note)[n]; });
    stray.forEach(function (c) {
      c.note = withoutMarker(c.note).trim();
      if (!c.answer && !c.note) dropChip(c.id);
    });
    if (stray.length) renderChips();
    var notes = boardNotes();
    notes.filter(function (entry) { return !entry.el; }).forEach(function (entry) {
      var value = withoutMarker(entry.value);
      if (value !== entry.value) {
        var saved = window.WsBoardNotes.get(entry.key);
        window.WsBoardNotes.set(entry.key, {
          note: value,
          capsules: window.WsCapsules.stripMarkers(entry.value, saved.capsules, [n]).ranges,
          mentions: WsRail.stripMarkers(entry.value, saved.mentions, [n]).mentions
        });
      }
    });
    [ctext].concat(notes.filter(function (entry) { return entry.el; }).map(function (entry) { return entry.el; })).forEach(function (el) {
      deleteAttachmentMarkers(el, src);
    });
    if (window.WsBoardNotes) window.WsBoardNotes.syncPills(doc);
    syncChips();
    if (window.wbBuildReply) window.wbBuildReply();
    queueDraft();
  }
  function deleteAttachmentMarkers(el, src) {
    var spans = [];
    window.WsCapsules.replaceAttachmentMarkers(el.value, new RegExp(src, "g"), function (mark, offset) {
      spans.push([offset, offset + mark.length]);
      return mark;
    });
    spans.reverse().forEach(function (sp) { editField(el, sp[0], sp[1], ""); });
  }
  // Images stay synchronous. Only the main composer takes other files.
  function addFiles(files, el, target) {
    var capsuleOwned = !!(target && target.capsule);
    var owner = el === mnote ? mpend : null;
    if (el === mnote && (!owner || owner.rid !== rid)) return;
    if (owner) lockMention();
    var allowText = !capsuleOwned && (!el || el === ctext) && typeof attachDroppedTextFiles === "function";
    var refused = "", added = [], textCandidates = [];
    files.forEach(function (f) {
      if (!Object.prototype.hasOwnProperty.call(IMG_TYPES, f.type)) {
        if (allowText) { textCandidates.push(f); return; }
        refused = wsT("js.img.type", f.name || wsT("js.img.thefile"));
        return;
      }
      if (f.size > IMG_BYTES) { refused = wsT("js.img.big", f.name || wsT("js.img.theimage")); return; }
      var count = typeof sharedAttachmentCount === "function" ? sharedAttachmentCount() : imgs.length;
      if (count >= IMG_MAX) {
        refused = count > imgs.length ? wsT("js.textfile.max", IMG_MAX) : wsT("js.img.max", IMG_MAX);
        return;
      }
      var it = { name: f.name || "pasted image", url: URL.createObjectURL(f), data: null, ref: "", blob: f, n: nextNum() };
      imgs.push(it);
      added.push(it.n);
      if (owner) owner.images.push(it.n);
      var rd = new FileReader();
      rd.onload = function () { var v = String(rd.result); it.data = v.slice(v.indexOf(",") + 1); };
      rd.onerror = function () { dropImg(it); release(it); deleteMarkers(it.n); renderImgs(); noteWarn(wsT("js.img.readfail", it.name)); };
      rd.readAsDataURL(f);
    });
    renderImgs();
    if (!owner && !capsuleOwned) insertMarkers(added, el);
    queueDraft();
    if (refused) noteWarn(wsT("js.img.refused", refused));
    if (textCandidates.length) return attachDroppedTextFiles(textCandidates, el || ctext);
    if (capsuleOwned) return added;
  }
  function dropImg(it) {
    var i = imgs.indexOf(it);
    if (i >= 0) imgs.splice(i, 1);
  }
  function release(it) { if (!it.ref) URL.revokeObjectURL(it.url); }
  // unattach removes a chip the user took off: its markers go, and it waits
  // in imgTrash for an undo.
  function unattach(it) {
    if (!it) return;
    dropImg(it);
    imgTrash[it.n] = it;
    renderImgs();
    deleteMarkers(it.n);
  }
  // clearTrash forgets the dropped images once no undo can bring them back.
  function clearTrash() {
    Object.keys(imgTrash).forEach(function (k) { release(imgTrash[k]); });
    imgTrash = {};
    if (typeof clearTextTrash === "function") clearTextTrash();
    if (typeof binFiles !== "undefined") clearBinFileTrash();
  }
  // syncMarkers follows the draft's text (allNums): an image whose marker is
  // gone is dropped (into imgTrash), and a dropped one whose marker is back
  // returns. A restore that moves markers between fields (restoreHeld)
  // holds it off until every marker has landed.
  function syncMarkers() {
    if (holdSync) return;
    if (typeof syncTextMarkers === "function") syncTextMarkers();
    if (typeof binFiles !== "undefined") syncBinFileMarkers();
    if (!imgs.length && !Object.keys(imgTrash).length) return;
    var have = allNums(), changed = false;
    imgs.slice().forEach(function (it) {
      if (!have[it.n]) { dropImg(it); imgTrash[it.n] = it; changed = true; }
    });
    Object.keys(imgTrash).forEach(function (k) {
      var it = imgTrash[k];
      if (have[it.n]) { delete imgTrash[k]; imgs.push(it); changed = true; }
    });
    if (!changed) return;
    imgs.sort(function (a, b) { return a.n - b.n; });
    renderImgs();
  }
  // imgHomes is each image's field: -1 for the composer, else its index in
  // notes. The composer's text wins a marker both name, and an image no
  // field names (a stray chip's) shows in the composer's row.
  function imgHomes(notes) {
    var own = markerNums(ctext.value), names = notes.map(function (n) { return markerNums(n.value); });
    return imgs.map(function (it) {
      if (mpend && (mpend.images || []).indexOf(it.n) >= 0) return -2;
      for (var s = 0; s < bselections.length; s++) if (bselections[s].images.indexOf(it.n) >= 0) return -3 - s;
      if (own[it.n]) return -1;
      for (var i = 0; i < names.length; i++) if (names[i][it.n] && notes[i].el) return i;
      return -1;
    });
  }
  var imgRenderSignature = "", imgRenderTargets = [];
  function renderImgs() {
    if (!cimgs) return;
    var notes = boardNotes(), homes = imgHomes(notes);
    var targets = [cimgs, mimgs].concat(bselections.map(function (s) { return s.row; }));
    var signature = JSON.stringify([imgs.map(function (it) { return [it.n, it.url, it.name]; }), homes,
      typeof textRefs === "undefined" ? [] : textRefs,
      typeof textFiles === "undefined" ? [] : textFiles,
      typeof binFiles === "undefined" ? [] : binFiles.map(function (it) { return [it.n, it.name, it.bytes, it.ref]; })]);
    if (signature === imgRenderSignature && targets.length === imgRenderTargets.length &&
        targets.every(function (el, i) { return el === imgRenderTargets[i]; })) return;
    imgRenderSignature = signature;
    imgLayout = JSON.stringify(homes);
    cimgs.textContent = "";
    if (mimgs) mimgs.textContent = "";
    bselections.forEach(function (s) { if (s.row) s.row.textContent = ""; });
    imgs.forEach(function (it, i) {
      var el = doc.createElement("span"), im = doc.createElement("img"), x = doc.createElement("button"), num = doc.createElement("span");
      el.className = "ichip";
      el.setAttribute("data-icapsule", "1");
      el.setAttribute("data-icapsule-click", "1");
      el.setAttribute("role", "button");
      el.setAttribute("tabindex", "0");
      el.setAttribute("aria-haspopup", "dialog");
      el.setAttribute("aria-expanded", "false");
      im.src = it.url;
      im.alt = it.name;
      el.title = wsT("js.img.title", it.n, it.name);
      el.appendChild(im);
      if (it.views) {
        // Tiles crop the composite in its compositor order; captions sit below each image.
        el.className = "ichip iquad";
        it.views.forEach(function (label, v) {
          var tile = doc.createElement("span"), pic = doc.createElement("span"), cap = doc.createElement("span");
          tile.className = "iq"; pic.className = "iq-im iq-" + v; cap.className = "iq-cap";
          pic.style.setProperty("background-image", "url(\"" + it.url + "\")");
          cap.textContent = label; tile.title = label;
          tile.appendChild(pic); tile.appendChild(cap); el.appendChild(tile);
        });
      }
      num.className = "inum";
      num.textContent = "#" + it.n;
      el.appendChild(num);
      x.type = "button";
      x.className = "unimg";
      x.setAttribute("data-unimg", String(i));
      x.title = wsT("js.img.remove");
      x.textContent = "×";
      el.appendChild(x);
      if (typeof makeImgPreviewTemplate === "function") el.appendChild(makeImgPreviewTemplate(it));
      var h = homes[i];
      if (h === -2) { if (mimgs) mimgs.appendChild(el); return; }
      if (h <= -3) { var group = bselections[-3 - h]; if (group && group.row) group.row.appendChild(el); else cimgs.appendChild(el); return; }
      if (h < 0) { cimgs.appendChild(el); return; }
      if (mimgs) mimgs.appendChild(el);
      else cimgs.appendChild(el);
    });
    if (boardPopup && boardPopup.isOpen()) boardPopup.syncContent();
    if (window.WsTopicReply && window.WsTopicReply.isOpen()) window.WsTopicReply.syncContent();
    imgRenderTargets = targets;
    var allTextChips = [];
    if (typeof textRefs !== "undefined" && typeof makeTextChip === "function") {
      textRefs.forEach(function (it) { allTextChips.push({ n: it.n, el: makeTextChip(it) }); });
    }
    if (typeof textFiles !== "undefined" && typeof makeTextFileChip === "function") {
      textFiles.forEach(function (it) { allTextChips.push({ n: it.n, el: makeTextFileChip(it) }); });
    }
    allTextChips.sort(function (a, b) { return a.n - b.n; });
    allTextChips.forEach(function (c) { cimgs.appendChild(c.el); });
    if (typeof binFiles !== "undefined") {
      binFiles.forEach(function (it) { cimgs.appendChild(makeBinFileChip(it)); });
    }
    cimgs.hidden = !cimgs.firstChild;
    if (typeof icapsuleActive !== "undefined" && icapsuleActive && !icapsuleActive.isConnected && typeof icapsuleClose === "function") {
      icapsuleClose(false);
    }
  }
  // Rendering is signature-gated, including the current popup container.
  function followImgs() { renderImgs(); }
  // imageFiles is the image files a clipboard or drop carries.
  function imageFiles(dt, checkEntries) {
    var out = [];
    if (!dt) return out;
    if (dt.items && dt.items.length) {
      Array.prototype.forEach.call(dt.items, function (item) {
        if (item.kind !== "file") return;
        var entry, f;
        try {
          if (checkEntries && typeof item.webkitGetAsEntry === "function") entry = item.webkitGetAsEntry();
          if (!entry || !entry.isDirectory) f = item.getAsFile();
        } catch (_) { /* Inaccessible entries are not eligible for path attachment. */ }
        if (f) out.push(f);
        else if (checkEntries) noteWarn(wsT("js.img.readfail", entry && entry.name || wsT("js.img.thefile")));
      });
    } else if (dt.files) {
      out = Array.prototype.slice.call(dt.files);
    }
    return out;
  }
  // pasteImages attaches the images a paste into el carries.
  function pasteImages(e, el) {
    var files = imageFiles(e.clipboardData).filter(function (f) { return f.type.indexOf("image/") === 0; });
    if (!files.length) return;
    // A paste that carries text as well (a copied web page) still pastes
    // its text; a screenshot carries only the image. The markers go in
    // once the paste is done, after any pasted text.
    var types = Array.prototype.slice.call(e.clipboardData.types || []);
    if (types.indexOf("text/plain") < 0) e.preventDefault();
    var owner = el === mnote ? mpend : null;
    var target = boardPopup && boardPopup.isOpen() && boardPopup.getTextarea() === el ? boardPopup.currentTarget() : null;
    var trKey = window.WsTopicReply && window.WsTopicReply.isOpen() && window.WsTopicReply.getTextarea() === el ? window.WsTopicReply.activeKey() : "";
    setTimeout(function () {
      if (target && (!boardPopup.isOpen() || boardPopup.currentTarget() !== target)) return;
      if (trKey && (!window.WsTopicReply || !window.WsTopicReply.isOpen() || window.WsTopicReply.activeKey() !== trKey || window.WsTopicReply.getTextarea() !== el)) return;
      if (el !== mnote || owner && owner === mpend && owner.rid === rid) addFiles(files, el);
    }, 0);
  }
  var composer = $("composer");
  if (ctext && cimgs && composer) {
    ctext.addEventListener("paste", function (e) { pasteImages(e, ctext); });
    // A drag out of an explorer row in the desktop shell is an OS drag, and
    // dropped back on the page it carries real files: while the shell's drag
    // is under way those are the explorer's paths, not images to attach.
    var nativeExplorer = function () { var D = window.WsFilesDnd; return D && D.nativePaths ? D.nativePaths() : null; };
    var nativeConsume = function () { var D = window.WsFilesDnd; if (D && D.nativeConsume) D.nativeConsume(); };
    var hasFiles = function (e) { return !nativeExplorer() && e.dataTransfer && Array.prototype.indexOf.call(e.dataTransfer.types || [], "Files") >= 0; };
    composer.addEventListener("dragover", function (e) {
      if (!hasFiles(e)) return;
      e.preventDefault();
      composer.classList.add("drop");
    });
    composer.addEventListener("dragleave", function (e) {
      if (!composer.contains(e.relatedTarget)) composer.classList.remove("drop");
    });
    composer.addEventListener("drop", function (e) {
      composer.classList.remove("drop");
      if (!hasFiles(e)) return;
      e.preventDefault();
      ctext.focus();
      addFiles(imageFiles(e.dataTransfer, true));
    });
    // EXPLORER-DROP-BEGIN
    // A drag out of an explorer row carries its paths (files-dnd.js): each
    // drops as an @ reference at the cursor. Nothing is sent; the user does.
    var EXPLORER_MIME = "application/x-ws-explorer-paths", EXPLORER_DROP_MAX = 200;
    var hasTypes = function (e, type) { return e.dataTransfer && Array.prototype.indexOf.call(e.dataTransfer.types || [], type) >= 0; };
    var hasExplorer = function (e) { return hasTypes(e, EXPLORER_MIME) || (!!nativeExplorer() && hasTypes(e, "Files")); };
    var explorerDropPaths = function (dt) {
      var list = nativeExplorer();
      if (!list) try { list = JSON.parse(dt.getData(EXPLORER_MIME)); } catch (err) { return []; }
      if (!Array.isArray(list)) return [];
      return list.filter(function (p) { return typeof p === "string" && p !== "" && p.length <= 4096 && p.indexOf("\u0000") < 0; }).slice(0, EXPLORER_DROP_MAX);
    };
    composer.addEventListener("dragover", function (e) {
      if (!hasExplorer(e)) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "copy";
      composer.classList.add("drop");
    });
    composer.addEventListener("drop", function (e) {
      if (!hasExplorer(e)) return;
      composer.classList.remove("drop");
      e.preventDefault();
      var paths = explorerDropPaths(e.dataTransfer);
      // A native drag's paths are for this one drop: take them out so a later
      // drop of real files is not read as the explorer's.
      nativeConsume();
      if (!paths.length) return;
      ctext.focus();
      paths.forEach(attachExplorerPath);
    });
    // EXPLORER-DROP-END
  }

  // A compact host may stage an image already uploaded to this session.
  if (typeof compact !== "undefined" && compact && window.parent && window.parent !== window) {
    window.addEventListener("message", function (event) {
      if (event.origin !== location.origin || event.source !== window.parent) return;
      var data = event.data;
      if (!data || !ctext) return;
      if (data.wsCompanionCompact === "studio-insert-text") {
        if (typeof data.text !== "string" || !data.text) return;
        var current = ctext.value || "";
        ctext.value = current + (current && !/\s$/.test(current) ? " " : "") + data.text + " ";
        ctext.dispatchEvent(new Event("input", { bubbles: true }));
        return;
      }
      if (data.wsCompanionCompact !== "attach-ref" || !cimgs) return;
      var filename = data.filename;
      // Keep the daemon's standard preuploaded image filename grammar.
      if (typeof filename !== "string" || !/^[0-9a-f]{16}-[1-9][0-9]?\.(png|jpg|gif|webp)$/.test(filename)) return;
      var url = attachSrc(filename);
      if (data.url !== undefined) {
        if (typeof data.url !== "string" || !data.url) return;
        try {
          var parsed = new URL(data.url, location.origin);
          if (parsed.origin !== location.origin || parsed.pathname !== url || parsed.search || parsed.hash || parsed.username || parsed.password) return;
        } catch (_) { return; }
      }
      var count = typeof sharedAttachmentCount === "function" ? sharedAttachmentCount() : imgs.length;
      if (count >= IMG_MAX) { if (event.ports && event.ports[0]) event.ports[0].postMessage(false); noteWarn(wsT("js.img.max", IMG_MAX)); return; }
      var it = { name: filename, url: url, data: null, ref: filename, n: nextNum() };
      // A Studio 4-View composite names its four tiles; anything else stays a plain thumbnail.
      var views = data.views;
      if (Array.isArray(views) && views.length === 4 && views.every(function (v) { return typeof v === "string" && v && v.length <= 64; })) it.views = views.slice();
      imgs.push(it);
      insertMarkers([it.n]);
      renderImgs();
      queueDraft();
      if (event.ports && event.ports[0]) event.ports[0].postMessage(true);
    });
  }
