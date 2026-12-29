  // endRect is where a range ends on screen: its last line box.
  function endRect(r) {
    var rs = r.getClientRects();
    return rs.length ? rs[rs.length - 1] : r.getBoundingClientRect();
  }
  // Split a cross-entry selection in document order, clipping each part to
  // its selected text nodes. Locator and item provenance come only from
  // host-owned entry wrappers, never authored references or frame messages.
  // A selection outside entries retains the old topic/item-only behavior.
  function selectionMentions(range, ta, tf, text) {
    var start = range.startContainer, base = range.commonAncestorContainer, nodes = [];
    if (base.nodeType === 3) base = base.parentNode;
    // Visit only the range's own nodes: the start's ancestors and the
    // document-order run from the start to the end. Every other board node
    // lies wholly before or after the range, so board size adds no cost.
    var first = start.nodeType === 1 ? start.childNodes[range.startOffset] : start;
    if (!first) {
      for (first = start; first && first !== base && !first.nextSibling; first = first.parentNode);
      first = first && first !== base ? first.nextSibling : null;
    }
    if (first) {
      var walk = doc.createTreeWalker(base, 5);
      walk.currentNode = first;
      for (var node = first; node; node = walk.nextNode()) {
        if (node.nodeType !== 1 && node.nodeType !== 3) continue;
        // Intersecting nodes are contiguous in document order after the start.
        if (!range.intersectsNode(node)) { if (node === first) continue; break; }
        nodes.push(node);
      }
    }
    var startEl = start.nodeType === 1 ? start : start.parentNode;
    // within reports a board element matching sel that intersects the range:
    // an ancestor of the start or an element of the run.
    function within(sel) {
      var up = startEl && startEl.closest && startEl.closest(sel);
      if (up && inBoard(up)) return true;
      return nodes.some(function (n) { return n.nodeType === 1 && n.matches(sel) && inBoard(n); });
    }
    if (!within("[data-entry]")) {
      if (within(".wsv-cam-viewport")) {
        // Read styles on live nodes and copy only intersecting nodes as text,
        // clipping text at the range endpoints.
        var root = range.commonAncestorContainer, hidden = "script, style, template, noscript, [hidden], .wsv-cam-viewport";
        // A closed disclosure renders only its first direct summary branch.
        function closedDetailBody(node) {
          var parent = node.parentNode;
          return parent && parent.nodeType === 1 && parent.matches("details:not([open])") && node !== parent.querySelector(":scope > summary");
        }
        // Rendered blocks and explicit breaks become line breaks.
        function copySelected(node) {
          if (!range.intersectsNode(node) || closedDetailBody(node)) return "";
          if (node.nodeType === 3) {
            var style = window.getComputedStyle(node.parentNode);
            if (style.visibility === "hidden" || style.visibility === "collapse") return "";
            var from = node === range.startContainer ? range.startOffset : 0;
            var to = node === range.endContainer ? range.endOffset : node.nodeValue.length;
            return node.nodeValue.slice(from, to);
          }
          if (node.nodeType !== 1 || node.matches(hidden) || window.getComputedStyle(node).display === "none") return "";
          if (node.matches("br")) return "\n";
          var inner = Array.prototype.map.call(node.childNodes, function (child) { return copySelected(child); }).join("");
          return node.matches("p, div, li, summary, article, section, pre, blockquote, h1, h2, h3, h4, h5, h6") ? "\n" + inner + "\n" : inner;
        }
        // The common ancestor itself is not copied, as with cloneContents.
        var ancestor = root.nodeType === 1 ? root : root.parentNode, excluded = false;
        for (var el = ancestor; el && el.nodeType === 1; el = el.parentNode) {
          if (closedDetailBody(el) || el.matches(hidden) || window.getComputedStyle(el).display === "none") { excluded = true; break; }
        }
        var copied = excluded ? "" : Array.prototype.map.call(root.childNodes, function (child) { return copySelected(child); }).join("");
        text = copied.split(/\n{3,}/).join("\n\n").trim();
      }
      var plain = ta === tf && mentionOf(ta.getAttribute("data-topic"), itemIdAt(range.startContainer), itemIdAt(range.endContainer), text);
      return plain ? [plain] : [];
    }
    var parts = [], part = null, verdicts = new Map(), boardBase = inBoard(base);
    // A text node's verdict depends only on its parent element.
    function textVerdict(el) {
      var topic = selectionContainer(el);
      if (!topic || !(boardBase || inBoard(el)) || el.closest("script, style, template, [hidden], .wsv-cam-viewport")) return null;
      if (el.getClientRects && !el.getClientRects().length) return null;
      var entry = entryAt(el);
      return {
        key: topic.getAttribute("data-topic"), entry: entry ? entry.getAttribute("data-entry") : "", item: itemIdAt(el),
        block: el.closest("p, li, div, summary, article, section, pre, blockquote, h1, h2, h3, h4, h5, h6")
      };
    }
    for (var i = 0; i < nodes.length; i++) {
      var text1 = nodes[i];
      if (text1.nodeType !== 3) continue;
      var parent = text1.parentNode, v = verdicts.get(parent);
      if (v === undefined) { v = textVerdict(parent); verdicts.set(parent, v); }
      if (!v) continue;
      var from = text1 === range.startContainer ? range.startOffset : 0;
      var to = text1 === range.endContainer ? range.endOffset : text1.nodeValue.length;
      if (to <= from) continue;
      if (!part || part.topic !== v.key || part.entry !== v.entry) {
        part = { topic: v.key, entry: v.entry, text: "", block: null, startId: v.item, endId: "" };
        parts.push(part);
      }
      // Accumulate only clipped visible nodes. An enclosing Range.toString()
      // would reintroduce skipped collapsed entries, scripts, or templates.
      var chunk = text1.nodeValue.slice(from, to);
      if (part.text && v.block !== part.block && !/\s$/.test(part.text) && !/^\s/.test(chunk)) part.text += "\n";
      part.text += chunk;
      part.block = v.block;
      part.endId = v.item;
    }
    return parts.map(function (p) {
      return mentionOf(p.topic, p.startId, p.endId, p.text, p.entry);
    }).filter(Boolean);
  }
  // hostMention is the pending mention(s) of this page's own selection,
  // outside a form field. Entry-spanning selections become ordered parts.
  function hostMention() {
    var sel = window.getSelection ? window.getSelection() : null;
    if (!region("board") || !sel || sel.isCollapsed || !sel.rangeCount) return null;
    var a = selEl(sel.anchorNode), f = selEl(sel.focusNode), act = doc.activeElement;
    if (!a || !f || !inBoard(a) || !inBoard(f)) return null;
    var diagram = a.closest(".wsv-cam-viewport");
    if (diagram && diagram === f.closest(".wsv-cam-viewport")) return null;
    if (act && (/^(TEXTAREA|INPUT)$/.test(act.tagName) || act.isContentEditable) && inBoard(act)) return null;
    var ta = selectionContainer(a), tf = selectionContainer(f);
    if (!ta || !tf) return null;
    var range = sel.getRangeAt(0), mentions = selectionMentions(range, ta, tf, sel.toString());
    if (!mentions.length) return null;
    var r = endRect(range);
    return mentions.length === 1 ? { m: mentions[0], x: r.right, y: r.bottom } : { ms: mentions, x: r.right, y: r.bottom };
  }
  var boardPopup = null;
  function ensureBoardPopup() {
    if (boardPopup) return boardPopup;
    boardPopup = window.BoardPopupComposer.shared({
      document: doc, window: window, t: wsT,
      attachEditor: function (ta, target, api) {
        if (target.kind === "capture-note") {
          if (ta.wsc) ta.wsc.detach();
          // Native textarea: no rich input adapters, file listeners, or marker insertion.
          function changeNote(e) { api.onChange(e); }
          ta.addEventListener("input", changeNote);
          return {
            el: ta,
            getValue: function () { return ta.value; },
            setValue: function (v) { ta.value = v; },
            focus: function () { ta.focus(); },
            destroy: function () { ta.removeEventListener("input", changeNote); }
          };
        }
        var input = window.WsInput && window.WsInput.attach(ta, {
          keymap: "newline-only", voice: false,
          features: { markdown: true, capsules: true, mentions: true, topics: true, slash: true,
            imagePaste: true, longPaste: false, listContinuation: true, bangMode: false, autoGrow: true },
          providers: { files: rid ? fileCandidates : null, topics: capsuleTopics,
            commands: rid ? function (q, done) { done(commandRows(hostCommandList(), q)); } : null },
          preformattedCommands: true, renderCommand: commandRow, slashMax: 500,
          mentionLabel: wsT("js.mention.label"), slashLabel: wsT("js.cmd.label")
        });
        if (!input && window.WsCapsules) window.WsCapsules.topicPicker(ta, capsuleTopics);
        mnote = target.kind === "selection" ? ta : null;
        if (target.kind === "selection") {
          if (input && target.commentMentions) input.setMentions(target.commentMentions);
        }
        function paste(e) { pasteImages(e, ta); }
        function change(e) { api.onChange(e); }
        ta.addEventListener("paste", paste);
        ta.addEventListener("input", change);
        return {
          el: ta,
          getMentions: function () { return input ? input.getMentions() : []; },
          setMentions: function (v) { if (input) input.setMentions(v); },
          getValue: function () { return ta.value; },
          setValue: function (v) { if (input) input.setValue(v); else ta.value = v; },
          focus: function () { if (input && input.focus) input.focus(); else ta.focus(); },
          snapshotCapsules: function () { return ta.wsc ? ta.wsc.snapshot() : []; },
          restoreCapsules: function (v) { if (ta.wsc) ta.wsc.restore(v); },
          destroy: function () {
            if (target.kind === "selection" && mpend) mpend.commentMentions = input ? input.getMentions() : [];
            ta.removeEventListener("paste", paste); ta.removeEventListener("input", change);
            if (input) input.destroy();
          }
        };
      },
      attachVoice: function (ta, button, cb) {
        if (!window.WsVoiceInput || !window.WsVoiceInput.attachField) return null;
        var voice = window.WsVoiceInput.attachField(ta, {
          button: button, onStateChange: cb.onStateChange, onEligibilityChange: cb.onEligibilityChange,
          onVoiceCommitted: function (text) {
            cb.onTranscript({ text: text });
            if (mpend && ta === mnote) mpend.voiceInput = true;
            var target = boardPopup && boardPopup.currentTarget();
            if (target && /^(item|topic|panel):/.test(target.key) && window.WsBoardNotes) {
              window.WsBoardNotes.setVoiceInput(target.key, true);
            }
            noteVoiceInputCommitted();
          }
        });
        return voice;
      },
      renderImages: function (container, target) {
        if (target.kind === "capture-note") { mimgs = null; return; }
        mimgs = container;
        imgRenderSignature = "";
        renderImgs();
        if (target.renderImages) target.renderImages(container);
      },
      onSendAndSteer: function () { sendAndSteerAll(); },
      onVoiceInputChange: function (on, target) {
        if (!on && target && target.kind === "selection" && mpend) mpend.voiceInput = false;
        recomputeVoiceInput();
      },
      onOpen: function () {
        imgRenderSignature = "";
        renderImgs();
        if (window.WsBoardNotes) window.WsBoardNotes.syncPills(doc);
      },
      onClose: function () {
        mimgs = null;
        recomputeVoiceInput();
        renderImgs();
        if (deferred && !editing()) {
          var next = deferred;
          deferred = null;
          boardSwapIsolated(next.hash, next.html, true, false);
        }
      }
    });
    boardPopup.getElement().addEventListener("dragover", function (e) {
      if (imageFiles(e.dataTransfer).length) e.preventDefault();
    });
    boardPopup.getElement().addEventListener("drop", function (e) {
      var files = imageFiles(e.dataTransfer);
      if (!files.length) return;
      if (boardPopup.currentTarget().kind === "capture-note") { e.preventDefault(); return; }
      e.preventDefault(); e.stopPropagation();
      addFiles(files, boardPopup.getTextarea());
      boardPopup.refreshAttachments();
    });
    return boardPopup;
  }
  // Board triggers share the same rich editor hooks as selection comments.
  if (window.BoardPopupComposer) ensureBoardPopup();
  function ensureTopicReply() {
    if (!window.WsTopicReply || typeof window.WsTopicReply.setHooks !== "function") return;
    window.WsTopicReply.setHooks({
      t: wsT,
      attachEditor: function (ta, target, api) {
        var input = window.WsInput && window.WsInput.attach(ta, {
          keymap: "newline-only", voice: false,
          features: { markdown: true, capsules: true, mentions: true, topics: true, slash: true,
            imagePaste: true, longPaste: false, listContinuation: true, bangMode: false, autoGrow: true },
          providers: { files: rid ? fileCandidates : null, topics: capsuleTopics,
            commands: rid ? function (q, done) { done(commandRows(hostCommandList(), q)); } : null },
          preformattedCommands: true, renderCommand: commandRow, slashMax: 500,
          mentionLabel: wsT("js.mention.label"), slashLabel: wsT("js.cmd.label")
        });
        if (!input && window.WsCapsules) window.WsCapsules.topicPicker(ta, capsuleTopics);
        function paste(e) { pasteImages(e, ta); }
        function change(e) { api.onChange(e); }
        ta.addEventListener("paste", paste);
        ta.addEventListener("input", change);
        return {
          el: ta,
          getMentions: function () { return input ? input.getMentions() : []; },
          setMentions: function (v) { if (input) input.setMentions(v); },
          getValue: function () { return ta.value; },
          setValue: function (v) { if (input) input.setValue(v); else ta.value = v; },
          focus: function () { if (input && input.focus) input.focus(); else ta.focus(); },
          snapshotCapsules: function () { return ta.wsc ? ta.wsc.snapshot() : []; },
          restoreCapsules: function (v) { if (ta.wsc) ta.wsc.restore(v); },
          destroy: function () {
            ta.removeEventListener("paste", paste);
            ta.removeEventListener("input", change);
            if (input) input.destroy();
          }
        };
      },
      attachVoice: function (ta, button, cb) {
        if (!window.WsVoiceInput || !window.WsVoiceInput.attachField) return null;
        return window.WsVoiceInput.attachField(ta, {
          button: button, onStateChange: cb.onStateChange, onEligibilityChange: cb.onEligibilityChange,
          onVoiceCommitted: function (text) {
            cb.onTranscript({ text: text });
            if (cb.target && cb.target.key && window.WsBoardNotes) {
              window.WsBoardNotes.setVoiceInput(cb.target.key, true);
            }
            noteVoiceInputCommitted();
          }
        });
      },
      renderImages: function (container) {
        mimgs = container;
        imgRenderSignature = "";
        renderImgs();
      },
      onDropFiles: function (e, ta, checkOnly) {
        var files = imageFiles(e.dataTransfer);
        if (!files.length) return false;
        if (!checkOnly) addFiles(files, ta);
        return true;
      },
      onSendAndSteer: function () { sendAndSteerAll(); },
      onVoiceInputChange: function () { recomputeVoiceInput(); },
      onOpen: function () {
        imgRenderSignature = "";
        renderImgs();
        if (window.WsBoardNotes) window.WsBoardNotes.syncPills(doc);
      },
      onClose: function () {
        if (!boardPopup || !boardPopup.isOpen()) mimgs = null;
        recomputeVoiceInput();
        renderImgs();
        if (deferred && !editing()) {
          var next = deferred;
          deferred = null;
          boardSwapIsolated(next.hash, next.html, true, false);
        }
      }
    });
  }
  if (window.WsTopicReply) ensureTopicReply();
  doc.addEventListener("wb:note-change", function (e) {
    syncChips(e.target);
    syncMarkers();
    followImgs();
    recomputeVoiceInput();
    queueDraft();
    var virtual = window.WsBoardVirtual;
    if (virtual && virtual.markExemptDirty) virtual.markExemptDirty(e.target);
  });
  function hideMention(keep) {
    var p = mpend;
    mpend = null;
    if (boardPopup && boardPopup.isOpen() && boardPopup.currentTarget().kind === "selection") boardPopup.reset();
    var virtual = window.WsBoardVirtual;
    if (p && p.frame && virtual && virtual.markExemptDirty) virtual.markExemptDirty(p.frame);
    if (p && !keep) (p.images || []).forEach(function (n) {
      if (p.edit && p.edit.images.indexOf(n) >= 0) return;
      var it = imgs.filter(function (it) { return it.n === n; })[0];
      if (it) { dropImg(it); release(it); }
    });
    mnote = mimgs = null;
    mcomposing = false;
    if (mbtn) mbtn.hidden = true;
    if (cimgs) renderImgs();
  }
  function lockMention() { if (mpend) mpend.locked = true; }
  // placeMention makes p the pending mention at once; the chip's geometry
  // follows in the next keyed read/write phase pair (readHostMention).
  function placeMention(p) {
    if (mpend && mpend.locked && p !== mpend) return;
    if (p.frame && !doc.contains(p.frame) && !p.locked) { hideMention(); return; }
    var stays = !!mbtn && !mbtn.hidden && p === mpend;
    p = adoptMention(p);
    // A chip that was hidden, or now shows another mention, stays invisible
    // until it stands at its place.
    if (!stays && !p.locked) mbtn.style.visibility = "hidden";
    requestHostMention(MPLACE);
  }
  function ensureMentionChip() {
    if (mbtn) return;
    mbtn = doc.createElement("div"); mbtn.className = "wbsel-chip";
    mbtn.setAttribute("role", "group"); mbtn.setAttribute("aria-label", wsT("js.wbsel.aria"));
    [{ action: "quote", label: wsT("js.wbsel.quote"), title: wsT("js.wbsel.quote.title") },
     { action: "memo", label: wsT("js.wbsel.memo"), title: wsT("js.wbsel.memo.title") }].forEach(function (item) {
      var action = item.action;
      var button = doc.createElement("button"); button.type = "button";
      button.setAttribute("data-wbsel-" + action, "");
      button.textContent = item.label;
      button.title = item.title;
      button.addEventListener("mousedown", function (e) { e.preventDefault(); });
      button.addEventListener("click", function () {
        if (!mpend) return;
        if (action === "memo") openSelectionMemo();
        else addMention();
      });
      mbtn.appendChild(button);
    });
    doc.body.appendChild(mbtn);
  }
  // adoptMention makes p pending: a new mention replaces the old one with a
  // copy owning its mentions and images, provisionally at its own point.
  function adoptMention(p) {
    ensureMentionChip();
    if (p !== mpend) {
      if (mpend) hideMention();
      p = Object.assign({}, p, { ms: validMentions(p.ms || [p.m]), rid: rid, images: (p.images || []).slice() });
      p.screenX = p.x; p.screenY = p.y;
    }
    mpend = p;
    mbtn.hidden = !!p.locked;
    return p;
  }
  function openSelectionMemo() {
    var p = mpend;
    if (!p) return;
    var popup = ensureBoardPopup();
    // A board target closes through its own adapter before this selection takes ownership.
    if (popup.isOpen()) popup.close("switch");
    p.voiceInput = !!(p.voiceInput || p.edit && p.edit.voiceInput);
    lockMention(); mbtn.hidden = true;
    popup.open({
      key: "mention:" + (p.edit ? p.edit.key : Date.now()), kind: "selection",
      title: wsT("js.wbmention.note"), value: p.comment || "",
      commentMentions: p.commentMentions || [], voiceInput: !!(p.voiceInput || p.edit && p.edit.voiceInput),
      quoteSource: p.ms.map(function (m) { return m.entry || m.id || m.topic; }).join(", "),
      quote: p.ms.map(function (m) { return m.text; }).join("\n"),
      anchorRect: { left: p.screenX, right: p.screenX, top: p.screenY, bottom: p.screenY, width: 0, height: 0 },
      hasAttachments: function () { return p.images.length > 0; },
      onInput: function (state) {
        if (mpend === p) {
          p.comment = state.text; p.commentMentions = state.commentMentions || [];
          p.voiceInput = state.voiceInput;
          queueDraft();
        }
        recomputeVoiceInput();
      },
      onApply: function (state) { finishSelection(state, true); },
      onClose: function (state) { finishSelection(state, false); },
      onDiscard: function () {
        p.comment = ""; p.commentMentions = []; p.voiceInput = false;
        p.images.slice().forEach(function (n) { var it = imgs.find(function (it) { return it.n === n; }); if (it) unattach(it); });
        p.images = [];
        if (p.edit) { saveMention(p, true); renderChips(); queueDraft(); }
        hideMention(true); recomputeVoiceInput();
      }
    });
    mnote = popup.getTextarea(); mimgs = popup.getImagesContainer();
    renderImgs();
    releaseSelection(p);
    // The memo now owns a value snapshot and no longer needs its source.
    p.frame = null;
  }
  function finishSelection(state, apply) {
    var p = mpend;
    if (!p || p.rid !== rid) return;
    if (state.reason === "removed") { hideMention(); return; }
    p.comment = state.text; p.commentMentions = state.commentMentions || []; p.voiceInput = state.voiceInput;
    if (apply || p.edit || p.comment.trim() || p.images.length) {
      saveMention(p, true); renderChips(); queueDraft();
    }
    hideMention(true); recomputeVoiceInput();
  }
  // Snapshot the protected editor before departure without attaching a quote
  // that has never received a memo. Reuse its bundle on repeated autosaves.
  function snapshotSelectionMemo() {
    var p = mpend;
    if (!p || !p.locked || p.rid !== rid || !mnote) return;
    p.comment = mnote.value;
    if (!p.edit && !p.comment.trim() && !p.images.length) return;
    p.edit = saveMention(p, true).s;
    recomputeVoiceInput();
  }
  // Host mention sync intents: a selection change, a scroll or resize
  // follow, and a direct placement. Listeners only record intents; one keyed
  // read phase per frame reads the selection and geometry, and its write
  // phase applies them, so layout is never forced between a write and a read.
  function requestHostMention(bits) {
    mbits |= bits;
    wsReadPhase(readHostMention, mjob);
  }
  function syncHostMention() { requestHostMention(MSYNC); }
  // mentionPoint is where pending mention t stands on screen now: a frame's
  // report moves with its frame, a locked one keeps its last point once its
  // frame is gone, and an unlocked one without a frame has none (null).
  function mentionPoint(t) {
    if (!t.frame) return { x: t.x, y: t.y };
    if (doc.contains(t.frame)) { var fr = t.frame.getBoundingClientRect(); return { x: t.x + fr.left, y: t.y + fr.top }; }
    return t.locked ? { x: t.screenX, y: t.screenY } : null;
  }
  function readHostMention() {
    var bits = mbits, p = mpend, locked = !!(p && p.locked), host = null, hide = false, pt = null;
    mbits = 0;
    if (!locked && ((bits & MSYNC) || ((bits & MFOLLOW) && p && !p.frame))) {
      host = hostMention();
      if (host) pt = { x: host.x, y: host.y };
      else if (p && !p.frame) hide = true;
    }
    if (!host && !hide && p && (bits & (MFOLLOW | MPLACE))) {
      pt = mentionPoint(p);
      hide = !pt;
    }
    if (!host && !hide && !pt) return;
    var size = pt && !locked && mbtn && !mbtn.hidden ? { w: mbtn.offsetWidth, h: mbtn.offsetHeight } : null;
    var s = { bits: bits, p: p, locked: locked, host: host, hide: hide, pt: pt, size: size, vw: window.innerWidth, vh: window.innerHeight };
    wsWritePhase(function () { writeHostMention(s); }, mjob);
  }
  function writeHostMention(s) {
    // The pending mention or its lock changed since the read: read again.
    if (mpend !== s.p || !!(mpend && mpend.locked) !== s.locked) { requestHostMention(s.bits); return; }
    if (s.hide) { hideMention(); return; }
    placeAt(s.host ? adoptMention(s.host) : mpend, s);
  }
  function placeAt(p, s) {
    p.screenX = s.pt.x; p.screenY = s.pt.y;
    mbtn.hidden = !!p.locked;
    if (s.size) msize = s.size;
    var size = p.locked ? { w: 0, h: 0 } : s.size || msize;
    // A chip never measured yet waits invisible for the next read.
    if (!size) { mbtn.style.visibility = "hidden"; requestHostMention(MPLACE); return; }
    mbtn.style.left = Math.max(4, Math.min(s.vw - size.w - 4, s.pt.x + 4)) + "px";
    mbtn.style.top = Math.max(4, Math.min(s.vh - size.h - 4, s.pt.y + 6)) + "px";
    mbtn.style.visibility = "";
  }
  // A user save follows the composer's saved caret; restore rehydration passes
  // an explicit offset (at) so returned bundles keep their end-append order.
  function putSelectionCapsule(s, update, keepFocus, at) {
    if (!inlineEditor() || !s.mentions.length) return;
    if (!s.key) s.key = "selection-" + Date.now() + "-" + Math.random().toString(36).slice(2);
    var first = s.mentions[0], label = (first.entry || first.id || first.topic) + " · " + first.text.replace(/\s+/g, " ").slice(0, 38);
    var nav = typeof mentionNav === "function" ? mentionNav(first) : null;
    var payload = { label: label, anchor: "[mention:" + (first.entry || first.topic) + "]", plain: s.mentions.map(function (m) { return "[" + m.topic + "] " + m.text; }).join(" "), selectionKey: s.key, selection: { mentions: s.mentions, comment: s.comment, images: s.images } };
    if (nav) { payload.wbTopic = nav.topic; payload.wbNav = nav.nav; }
    if (update) inlineEditor().upsert("mention", s.key, payload);
    else { var opts = { key: s.key, preserveCaret: !!keepFocus }; if (typeof at === "number") opts.at = at; inlineEditor().insertCapsule("mention", payload, opts); }
  }
  // saveMention writes the popover's source, memo and images as one bundle:
  // a new one, or in place of the bundle it edits. It leaves the popover open.
  function saveMention(p, keepFocus) {
    var s = { mentions: validMentions(p.ms), comment: mnote ? mnote.value : (p.comment || ""), commentMentions: mnote && mnote.wsInput ? mnote.wsInput.getMentions() : (p.commentMentions || []), images: p.images.slice(), voiceInput: !!p.voiceInput }, index = bselections.indexOf(p.edit);
    s.key = index >= 0 ? p.edit.key : "selection-" + Date.now() + "-" + Math.random().toString(36).slice(2);
    if (index >= 0) { s.row = p.edit.row; bselections[index] = s; }
    else bselections.push(s);
    putSelectionCapsule(s, index >= 0, keepFocus);
    return { s: s, index: index };
  }
  // refreshSelectionChip re-reads a bundle's memo into its standing chip
  // without replacing the chip DOM; false when it has no such chip.
  function refreshSelectionChip(s) {
    if (!s.row || !s.row.parentNode) return false;
    var edit = s.row.parentNode.querySelector("[data-selection-edit]");
    edit.title = s.mentions.map(function (m) { return m.text; }).join("\n") + (s.comment ? "\n" + s.comment : "");
    edit.setAttribute("aria-label", wsT("js.wbmention.note") + ": " + edit.title);
    selectionNote(s, edit.querySelector(".selection-note"));
    return true;
  }
  // releaseSelection drops the page or frame selection a popover was
  // opened over, so its end no longer reopens the popover.
  function releaseSelection(p) {
    if (p.frame) { if (doc.contains(p.frame)) postDoc(p.frame, { wbDoc: "unsel" }); }
    else if (window.getSelection) window.getSelection().removeAllRanges();
  }
  function addMention(keepFocus) {
    var p = mpend;
    if (!p || p.rid !== rid || mcomposing) return;
    if (!p.ms.length) return;
    var saved = saveMention(p), s = saved.s, index = saved.index;
    hideMention(true, keepFocus && index >= 0);
    releaseSelection(p);
    if (!(keepFocus && index >= 0 && refreshSelectionChip(s))) renderChips();
    queueDraft();
    if (!keepFocus) ctext.focus();
  }
  function commitOpenMention() {
    if (boardPopup && boardPopup.isOpen()) {
      boardPopup.cancelVoice({ discardLast: true });
      boardPopup.apply();
    }
    if (window.WsTopicReply && window.WsTopicReply.isOpen()) {
      window.WsTopicReply.cancelVoice({ discardLast: true });
      window.WsTopicReply.apply();
    }
  }
  function hideSelectionActionOnOutside(e) {
    if (!mpend || mpend.locked || e.target.closest && e.target.closest(".wbsel-chip")) return;
    hideMention();
  }
  var capDownPoint = null;
  doc.addEventListener("mousedown", function (e) {
    capDownPoint = e.button === 0 && typeof e.clientX === "number" && typeof e.clientY === "number" ? { x: e.clientX, y: e.clientY } : null;
  }, true);
  doc.addEventListener("click", function (e) {
    var down = capDownPoint; capDownPoint = null;
    var edit = inlineEditor();
    if (!edit || !edit.editor || !e.target || !e.target.closest) return;
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    var cap = e.target.closest(".wsc-capsule");
    if (!cap || !edit.editor.contains(cap)) return;
    var selection = window.getSelection && window.getSelection();
    if (selection && !selection.isCollapsed) return;
    if (down && (Math.abs(e.clientX - down.x) > 5 || Math.abs(e.clientY - down.y) > 5)) return;
    if (cap.getAttribute("data-wsc-kind") === "topic-note") {
      if (!cap.hasAttribute("data-wb-nav")) {
        var noteKey = "";
        try {
          var capPayload = JSON.parse(cap.getAttribute("data-wsc-payload") || "{}");
          noteKey = (capPayload && capPayload.noteKey) || "";
        } catch (err) {}
        focusTopicNote(noteKey || cap.getAttribute("data-wsc-key"));
      }
      return;
    }
    if (cap.getAttribute("data-wsc-kind") !== "mention") return;
    var key = cap.getAttribute("data-wsc-key"), at = bselections.findIndex(function (s) { return s.key === key; });
    if (at >= 0) editSelection(at);
  });
  // frameMention takes a body frame's selection report: its text and where
  // its end stands inside the frame.
  function frameMention(f, text, x, y) {
    if (mpend && mpend.locked) return;
    var t = selectionContainer(f), entry = f.getAttribute("data-entry") || "";
    var item = f.getAttribute("data-entry-item") || "", parentEntry = entryAt(f.parentNode);
    if (!item && parentEntry) item = parentEntry.getAttribute("data-entry-item") || "";
    if (!/^[0-9]{1,6}$/.test(item)) item = "";
    // Entry identity is the host's iframe attribute, not a claimed eN in
    // the message or inside its sandboxed document.
    var topic = f.getAttribute("data-topic") || (t && t.getAttribute("data-topic"));
    if (!entry && parentEntry) entry = parentEntry.getAttribute("data-entry") || "";
    var m = t && topic === t.getAttribute("data-topic") && mentionOf(topic, item, item, text, entry);
    if (m) placeMention({ m: m, frame: f, x: x, y: y });
    else if (mpend && mpend.frame === f) hideMention();
  }
  if (cchips) {
    doc.addEventListener("selectionchange", syncHostMention);
    // A press anywhere on this page leaves a frame's selection behind.
    doc.addEventListener("mousedown", hideSelectionActionOnOutside, true);
    doc.addEventListener("keydown", function (e) {
      if (e.defaultPrevented) return;
      if (e.key === "Escape" && !e.isComposing && e.keyCode !== 229 && mpend && !mpend.locked) hideMention();
    });
    // The button follows its selection when the board scrolls or the
    // window resizes: the listener records the intent, the read phase reads.
    var follow = function () {
      if (mpend) requestHostMention(MFOLLOW);
    };
    window.addEventListener("scroll", follow, true);
    window.addEventListener("resize", follow);
  }
