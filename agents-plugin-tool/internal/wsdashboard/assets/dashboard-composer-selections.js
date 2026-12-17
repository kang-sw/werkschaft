// Composer board selection mentions.
  // --- board mentions: selected board text added to the message ------------
  // On the live board, selecting text inside one topic card shows a floating
  // mention button by the selection's end; clicking it adds a mention
  // capsule (renderChips), which a send carries and the delivered message
  // lists after its answer block (wsinbox mentions). A topic body is a
  // sandboxed frame whose selection this page cannot read, so the frame
  // reports it ({wbDoc: "sel"}, doc-frame.js) and the button stands over it.
  var mbtn = null, mnote = null, mimgs = null, mpend = null, mraf = 0, mcomposing = false;
  if (typeof onSessionReset === "function") onSessionReset(function () {
    if (mraf) cancelAnimationFrame(mraf);
    mraf = 0;
    frameSelections.clear();
    hostSelectionHeld = false;
    hideMention();
    // End the field's voice take and popup providers with their session.
    // The next selection creates a fresh editor on demand.
    if (boardPopup) boardPopup.reset();
    if (window.WsTopicReply) window.WsTopicReply.reset();
    if (mbtn) mbtn.remove();
    mbtn = mnote = mimgs = mpend = null;
    mcomposing = false;
  });
  // mentionOf is the mention a selection makes: the topic card's key, the
  // item ID when both ends lie in one item (or trusted system-event
  // provenance), the optional immutable entry locator, and selected text.
  function mentionOf(topic, startId, endId, text, entry) {
    text = (text || "").trim();
    if (!topic || !text) return null;
    var m = { topic: topic, text: text };
    if (startId && startId === endId) m.id = startId;
    if (entry && /^e[1-9][0-9]*$/.test(entry)) m.entry = entry;
    return m;
  }
  // Only host-owned topic and pinned-panel wrappers supply provenance.
  function selectionContainer(n) {
    var el = selEl(n);
    return el && el.closest && el.closest('section.topic[data-topic], .bcard[data-kind="panel"][data-topic]');
  }
  function entryAt(n) {
    var el = selEl(n), entry = el && el.closest && el.closest("[data-entry]");
    return entry && /^e[1-9][0-9]*$/.test(entry.getAttribute("data-entry") || "") ? entry : null;
  }
  function selEl(n) { return n && (n.nodeType === 1 ? n : n.parentNode); }
  // itemIdAt is the ID of the item card n lies in, "" outside every card; the
  // card's element id carries it on every kind (a settled row has no data-id).
  // An assumed check's history controls use check-<ID>; item-<ID> stays on
  // their summary.
  function itemIdAt(n) {
    var el = selEl(n), entry = entryAt(n), provenance = entry && entry.getAttribute("data-entry-item");
    if (entry) return /^[0-9]{1,6}$/.test(provenance || "") ? provenance : "";
    var item = el && el.closest && el.closest(".card[id], .arow[id], .ckrow[id], .srow[id]");
    var m = item && /^(?:item|check)-([0-9]{1,6})$/.exec(item.getAttribute("id") || "");
    return m ? m[1] : "";
  }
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
    var entries = boardQ("[data-entry]").filter(function (el) { return range.intersectsNode(el); });
    if (!entries.length) {
      if (boardQ(".wsv-cam-viewport").some(function (el) { return range.intersectsNode(el); })) {
        // Read styles on live nodes: stylesheet visibility is lost in a clone.
        // Copy only intersecting nodes, clipping text at the range endpoints.
        var fragment = doc.createDocumentFragment(), root = range.commonAncestorContainer;
        // A closed disclosure renders only its first direct summary branch.
        function closedDetailBody(node) {
          var parent = node.parentNode;
          return parent && parent.nodeType === 1 && parent.matches("details:not([open])") && node !== parent.querySelector(":scope > summary");
        }
        function copySelected(node, parent) {
          if (!range.intersectsNode(node) || closedDetailBody(node)) return;
          if (node.nodeType === 3) {
            var style = window.getComputedStyle(node.parentNode);
            if (style.visibility === "hidden" || style.visibility === "collapse") return;
            var start = node === range.startContainer ? range.startOffset : 0;
            var end = node === range.endContainer ? range.endOffset : node.nodeValue.length;
            parent.appendChild(doc.createTextNode(node.nodeValue.slice(start, end)));
          } else if (node.nodeType === 1) {
            if (node.matches("script, style, template, noscript, [hidden], .wsv-cam-viewport") || window.getComputedStyle(node).display === "none") return;
            var clone = node.cloneNode(false);
            parent.appendChild(clone);
            Array.prototype.forEach.call(node.childNodes, function (child) { copySelected(child, clone); });
          }
        }
        // The common ancestor itself is not included by cloneContents either.
        var ancestor = root.nodeType === 1 ? root : root.parentNode, excluded = false;
        for (var el = ancestor; el && el.nodeType === 1; el = el.parentNode) {
          if (closedDetailBody(el) || el.matches("script, style, template, noscript, [hidden], .wsv-cam-viewport") || window.getComputedStyle(el).display === "none") { excluded = true; break; }
        }
        if (!excluded) Array.prototype.forEach.call(root.childNodes, function (child) { copySelected(child, fragment); });
        // Detached textContent omits rendered block and explicit line breaks.
        fragment.querySelectorAll("br, p, div, li, summary, article, section, pre, blockquote, h1, h2, h3, h4, h5, h6").forEach(function (el) {
          el.parentNode.insertBefore(doc.createTextNode("\n"), el);
          if (el.tagName.toLowerCase() !== "br") el.parentNode.insertBefore(doc.createTextNode("\n"), el.nextSibling);
          else el.remove();
        });
        text = fragment.textContent.replace(/\n{3,}/g, "\n\n").trim();
      }
      var plain = ta === tf && mentionOf(ta.getAttribute("data-topic"), itemIdAt(range.startContainer), itemIdAt(range.endContainer), text);
      return plain ? [plain] : [];
    }
    var base = range.commonAncestorContainer, parts = [], part = null;
    if (base.nodeType === 3) base = base.parentNode;
    var walk = doc.createTreeWalker(base, 4), node;
    while ((node = walk.nextNode())) {
      var el = selEl(node), topic = selectionContainer(el);
      if (!topic || !inBoard(el) || !range.intersectsNode(node) || el.closest("script, style, template, [hidden], .wsv-cam-viewport")) continue;
      if (el.getClientRects && !el.getClientRects().length) continue;
      var start = node === range.startContainer ? range.startOffset : 0;
      var end = node === range.endContainer ? range.endOffset : node.nodeValue.length;
      if (end <= start) continue;
      var entry = entryAt(node), id = entry ? entry.getAttribute("data-entry") : "", key = topic.getAttribute("data-topic");
      if (!part || part.topic !== key || part.entry !== id) {
        part = { topic: key, entry: id, text: "", block: null, startId: itemIdAt(node), endId: "" };
        parts.push(part);
      }
      // Accumulate only clipped visible nodes. An enclosing Range.toString()
      // would reintroduce skipped collapsed entries, scripts, or templates.
      var chunk = node.nodeValue.slice(start, end), block = el.closest("p, li, div, summary, article, section, pre, blockquote, h1, h2, h3, h4, h5, h6");
      if (part.text && block !== part.block && !/\s$/.test(part.text) && !/^\s/.test(chunk)) part.text += "\n";
      part.text += chunk;
      part.block = block;
      part.endId = itemIdAt(node);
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
          swap("board", next.hash, next.html, true);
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
          swap("board", next.hash, next.html, true);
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
  function placeMention(p) {
    if (mpend && mpend.locked && p !== mpend) return;
    var x = p.x, y = p.y;
    if (p.frame) {
      if (doc.contains(p.frame)) { var fr = p.frame.getBoundingClientRect(); x += fr.left; y += fr.top; }
      else if (p.locked) { x = p.screenX; y = p.screenY; }
      else { hideMention(); return; }
    }
    if (!mbtn) {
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
    if (p !== mpend) {
      if (mpend) hideMention();
      p = Object.assign({}, p, { ms: validMentions(p.ms || [p.m]), rid: rid, images: (p.images || []).slice() });
    }
    p.screenX = x; p.screenY = y; mpend = p;
    mbtn.hidden = !!p.locked;
    var w = mbtn.offsetWidth, h = mbtn.offsetHeight;
    mbtn.style.left = Math.max(4, Math.min(window.innerWidth - w - 4, x + 4)) + "px";
    mbtn.style.top = Math.max(4, Math.min(window.innerHeight - h - 4, y + 6)) + "px";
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
  function syncHostMention() {
    mraf = 0;
    if (mpend && mpend.locked) return;
    var p = hostMention();
    if (p) placeMention(p);
    else if (mpend && !mpend.frame) hideMention();
  }
  function putSelectionCapsule(s, update, keepFocus) {
    if (!inlineEditor() || !s.mentions.length) return;
    if (!s.key) s.key = "selection-" + Date.now() + "-" + Math.random().toString(36).slice(2);
    var first = s.mentions[0], label = (first.entry || first.id || first.topic) + " · " + first.text.replace(/\s+/g, " ").slice(0, 38);
    var nav = typeof mentionNav === "function" ? mentionNav(first) : null;
    var payload = { label: label, anchor: "[mention:" + (first.entry || first.topic) + "]", plain: s.mentions.map(function (m) { return "[" + m.topic + "] " + m.text; }).join(" "), selectionKey: s.key, selection: { mentions: s.mentions, comment: s.comment, images: s.images } };
    if (nav) { payload.wbTopic = nav.topic; payload.wbNav = nav.nav; }
    if (update) inlineEditor().upsert("mention", s.key, payload);
    else inlineEditor().insertCapsule("mention", payload, { key: s.key, preserveCaret: !!keepFocus, at: ctext.value.length });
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
    doc.addEventListener("selectionchange", function () {
      if (!mraf) mraf = requestAnimationFrame(syncHostMention);
    });
    // A press anywhere on this page leaves a frame's selection behind.
    doc.addEventListener("mousedown", hideSelectionActionOnOutside, true);
    doc.addEventListener("keydown", function (e) {
      if (e.defaultPrevented) return;
      if (e.key === "Escape" && !e.isComposing && e.keyCode !== 229 && mpend && !mpend.locked) hideMention();
    });
    // The button follows its selection when the board scrolls or the
    // window resizes.
    var follow = function () {
      if (!mpend) return;
      if (mpend.locked || mpend.frame) { placeMention(mpend); return; }
      var p = hostMention();
      if (p) placeMention(p); else hideMention();
    };
    window.addEventListener("scroll", follow, true);
    window.addEventListener("resize", follow);
  }
  // Sandboxed frames can each have a live selection. A mention button can
  // disappear independently (or be absent entirely on a read-only page).
  var frameSelections = new Set(), hostSelectionHeld = false;
  function liveSelectedFrame(ref) {
    var f = ref.deref();
    if (f && f.isConnected !== false) return f;
    frameSelections.delete(ref);
    return null;
  }
  function selectedFrame(f) {
    for (var ref of frameSelections) {
      var current = liveSelectedFrame(ref);
      if (current && current === f) return ref;
    }
    return null;
  }
  function frameSelectionIn(root) {
    for (var ref of frameSelections) {
      var f = liveSelectedFrame(ref);
      if (f && root.contains(f)) return true;
    }
    return false;
  }
  function hostSelectionIn(root) {
    var sel = window.getSelection && window.getSelection();
    if (!sel || sel.isCollapsed) return false;
    for (var i = 0; i < sel.rangeCount; i++) {
      var range = sel.getRangeAt(i);
      if (!range.collapsed && range.intersectsNode(root)) {
        hostSelectionHeld = true;
        return true;
      }
    }
    return false;
  }
  doc.addEventListener("selectionchange", function () {
    if (!hostSelectionHeld) return;
    var sel = window.getSelection();
    if (sel && !sel.isCollapsed && (inBoard(sel.anchorNode) || inBoard(sel.focusNode))) return;
    hostSelectionHeld = false;
    boardSelectionReleased();
  });
  window.WsBoardSelection = {
    frameActive: function (f) { return !!selectedFrame(f); },
    frameIn: frameSelectionIn,
    collectFrameTopics: function (topics) {
      for (var ref of frameSelections) {
        var topic = selectionContainer(liveSelectedFrame(ref));
        if (topic) topics.add(topic);
      }
    },
    activeIn: function (root) { return frameSelectionIn(root) || hostSelectionIn(root); },
    report: function (f, text) {
      var previous = selectedFrame(f);
      if (!!previous === !!text) return;
      if (previous) frameSelections.delete(previous);
      else frameSelections.add(new WeakRef(f));
      var virtual = window.WsBoardVirtual;
      if (virtual) virtual.markExemptDirty(f);
      frameCapSchedule();
      if (previous) boardSelectionReleased(f);
    },
    dispose: function (f) {
      var ref = selectedFrame(f);
      if (ref) frameSelections.delete(ref);
      if (mpend && mpend.frame === f) hideMention();
    }
  };

  // Capture notes use the shared popup but carry no board-note persistence.
  function openCaptureNote(target) {
    var popup = ensureBoardPopup(), finished = false;
    if (popup.isOpen()) popup.close("switch");
    function finish(apply, value) {
      if (finished) return;
      finished = true;
      if (apply) { if (typeof target.onApply === "function") target.onApply(value); }
      else if (typeof target.onCancel === "function") target.onCancel(value);
    }
    var noteTarget = {
      key: target.key, kind: "capture-note", title: target.title, content: target.content,
      value: typeof target.value === "string" ? target.value : "", anchorRect: target.anchorRect,
      applyLabel: target.applyLabel || wsT("js.composer.capture.apply"),
      placeholder: wsT("js.composer.capture.placeholder"),
      onApply: function (state) { finish(true, state.text); },
      onClose: function (state) { finish(false, state.reason); },
      onDiscard: function () { finish(false, "discard"); }
    };
    popup.open(noteTarget);
    var current = popup.currentTarget();
    return { close: function (reason) {
      if (!finished && popup.currentTarget() === current) popup.close(reason || "close");
    } };
  }
  // Raster inputs without an image: the overlay's no-host causes, a failed
  // capture, and the legacy browser fallback an older overlay still sends.
  var CAPTURE_RASTER_INPUTS = ["older-shell", "secondary-window", "unavailable", "capture-failed", "browser-fallback"];
  // Lineage states per card. Window keeps "none" for camera-era callers.
  var CAPTURE_LINEAGE_INPUTS = {
    image: ["none"], frame: ["ok", "empty", "timeout", "unavailable"],
    window: ["none", "ok", "empty", "timeout", "unavailable"]
  };
  function addPreviewRegionCapture(spec) {
    if (!rid) return { ok: false, reason: "no-session" };
    var edit = inlineEditor();
    if (spec && spec.card === "window" && !windowCaptureProtectionReady()) return { ok: false, reason: "protection-unavailable" };
    var states = spec && Object.prototype.hasOwnProperty.call(CAPTURE_LINEAGE_INPUTS, spec.card) ? CAPTURE_LINEAGE_INPUTS[spec.card] : null;
    if (!edit || !spec || typeof spec !== "object" || typeof spec.note !== "string" ||
        (spec.image != null && (!(spec.image instanceof Blob) || spec.image.type !== "image/png" || !spec.image.size || spec.raster !== "ok")) ||
        (spec.image == null && (spec.card === "window" || CAPTURE_RASTER_INPUTS.indexOf(spec.raster) < 0)) ||
        !states || states.indexOf(spec.lineageState) < 0) return { ok: false, reason: "invalid" };
    var c = boundedCapture(Object.assign({}, spec, { image: null, raster: spec.card === "window" ? "image-removed" : spec.raster }));
    // boundedCapture re-validates a stored projection; "ok" needs one that
    // survived, or a legacy lineage, to back it.
    if (!c || spec.lineageState === "ok" && !c.projection && !c.lineage) return { ok: false, reason: "invalid" };
    var wasHeld = holdSync, row, added = [];
    holdSync = true;
    try {
      if (spec.image) {
        added = addFiles([spec.image], ctext, { capsule: true });
        if (!added.length) return { ok: false, reason: "invalid" };
        c.image = added[0]; c.raster = "ok";
      }
      var payload = { anchor: "[capture:" + (c.card === "window" ? "window" : c.path) + "]", capture: c };
      var options;
      if (c.card === "window") {
        // Capsule counters are local to one editor; two tabs can both be at 1.
        options = { key: "window-capture:" + crypto.randomUUID() };
        var owned = imgs.find(function (p) { return p.n === c.image; });
        payload.captureImageId = owned ? savedImage(owned).id : null;
      }
      row = edit.insertCapsule("capture", payload, options);
    } catch (_) { row = null; } finally {
      if (!row) added.forEach(function (n) {
        var image = imgs.find(function (p) { return p.n === n; });
        if (image) { dropImg(image); release(image); }
        if (imgTrash[n]) { release(imgTrash[n]); delete imgTrash[n]; }
      });
      holdSync = wasHeld;
      if (!row && added.length) renderImgs();
    }
    if (!row) return { ok: false, reason: "invalid" };
    syncMarkers(); renderImgs();
    if (c.card === "window") saveDraft();
    else queueDraft();
    return { ok: true, key: row.key };
  }
  function captureNoteContent(c) {
    var content = doc.createElement("div"), chips = doc.createElement("div");
    content.className = "capture-note-content"; chips.className = "capture-note-chips";
    [c.card === "window" ? wsT("js.camera.note.title") : c.path, c.rect.x + ", " + c.rect.y + " · " + c.rect.width + "×" + c.rect.height + " " + (c.card === "image" ? "px" : "css px")].forEach(function (text) {
      var chip = doc.createElement("span"); chip.textContent = text; chip.title = text; chips.appendChild(chip);
    });
    content.appendChild(chips);
    var preview = doc.createElement("div"); preview.className = "capture-note-preview";
    var image = imgs.find(function (it) { return it.n === c.image; });
    if (image) {
      var thumbnail = doc.createElement("img"); thumbnail.src = image.url;
      thumbnail.alt = wsT("js.composer.capture.thumbnail"); preview.appendChild(thumbnail);
    } else {
      var fallback = doc.createElement("span"); fallback.className = "capture-note-fallback";
      // An "ok" raster whose image is gone reads as removed; the legacy
      // browser fallback reads as unavailable, as it is sent.
      var raster = c.raster === "ok" || c.card === "window" ? "image-removed" : c.raster === "browser-fallback" ? "unavailable" : c.raster;
      fallback.setAttribute("data-raster", raster);
      fallback.textContent = wsT(CAPTURE_RASTER_LABELS[raster] || CAPTURE_RASTER_LABELS["capture-failed"]); preview.appendChild(fallback);
    }
    if (c.card !== "image") preview.appendChild(captureNoteLineage(c));
    content.appendChild(preview);
    return content;
  }
  var CAPTURE_RASTER_LABELS = {
    "older-shell": "js.capture.badge.raster.older-shell", "secondary-window": "js.capture.badge.raster.secondary-window",
    unavailable: "js.capture.badge.raster.unavailable", "capture-failed": "js.capture.badge.raster.capture-failed",
    "image-removed": "js.capture.badge.raster.image-removed"
  };
  var CAPTURE_LINEAGE_LABELS = {
    ok: "js.capture.badge.lineage.ok", empty: "js.capture.badge.lineage.empty",
    timeout: "js.capture.badge.lineage.timeout", unavailable: "js.capture.badge.lineage.unavailable"
  };
  // captureNoteLineage shows what the capsule will send: the stored
  // projection, else the legacy single lineage (frame), with the stored
  // lineage state. Page data is set only through textContent.
  function captureNoteLineage(c) {
    var box = doc.createElement("div"); box.className = "capture-note-lineage";
    function line(cls, text, label) {
      var el = doc.createElement("div"); el.className = cls;
      if (label) { var k = doc.createElement("span"); k.className = "capture-note-key"; k.textContent = label; el.appendChild(k); }
      el.appendChild(doc.createTextNode(text)); el.title = text; box.appendChild(el);
      return el;
    }
    var title = doc.createElement("strong"); title.textContent = wsT("js.composer.capture.lineage"); box.appendChild(title);
    var p = validCaptureProjection(c.projection) || (c.card === "frame" ? legacyLineageProjection(c.lineage) : null);
    // A projection always sends as "ok"; without one a stored "ok" (or a
    // camera-era "none") sends as unavailable.
    var state = p ? "ok" : CAPTURE_LINEAGE_LABELS[c.lineageState] && c.lineageState !== "ok" ? c.lineageState : "unavailable";
    var status = line("capture-note-state", wsT(CAPTURE_LINEAGE_LABELS[state]));
    status.setAttribute("data-lineage", state);
    if (p) {
      if (p.context.length) line("capture-note-context", p.context.join(" > "), wsT("js.capture.badge.context"));
      if (p.center !== null) line("capture-note-center", p.center, wsT("js.capture.badge.center"));
      if (p.items.length) {
        var items = doc.createElement("ol"); items.className = "capture-note-items";
        items.setAttribute("aria-label", wsT("js.capture.badge.items"));
        p.items.forEach(function (it) {
          var li = doc.createElement("li"), sel = doc.createElement("span");
          sel.className = "capture-note-selector"; sel.textContent = it.selector; li.appendChild(sel);
          if (it.text) { var ex = doc.createElement("span"); ex.className = "capture-note-excerpt"; ex.textContent = it.text; li.appendChild(ex); }
          li.title = it.text ? it.selector + "\n" + it.text : it.selector;
          items.appendChild(li);
        });
        box.appendChild(items);
      }
      var flags = [p.ancestorsTruncated && "js.capture.badge.ancestors-truncated", p.itemsTruncated && "js.capture.badge.items-truncated",
        p.budgetTruncated && "js.capture.badge.budget-truncated"].filter(Boolean);
      if (flags.length) line("capture-note-flags", flags.map(function (k) { return wsT(k); }).join(" · "));
    } else if (c.lineage) {
      // A legacy lineage the canonical form cannot carry stays inspectable.
      line("capture-note-chain", c.lineage.chain.concat(c.lineage.target).join(" > "));
      if (c.lineage.text) line("capture-note-excerpt", c.lineage.text);
    }
    return box;
  }
  if (ctext) ctext.addEventListener("wsc:capture-edit", function (e) {
    var row = inlineRows("capture").find(function (r) { return r.key === e.detail.key; });
    var c = row && boundedCapture(row.payload.capture);
    if (!c) return;
    openCaptureNote({
      key: "capture-note:" + row.key, title: c.card === "window" ? wsT("js.camera.note.title") : c.path.split(/[\\/]/).pop(), content: captureNoteContent(c), value: c.note,
      anchorRect: e.detail.rect, applyLabel: wsT("js.composer.capture.apply"),
      onApply: function (note) {
        // The thumbnail or capsule may have been removed while editing.
        var latest = inlineRows("capture").find(function (r) { return r.key === row.key; });
        if (!latest) return;
        inlineEditor().upsert("capture", row.key, Object.assign({}, latest.payload,
          { capture: Object.assign({}, latest.payload.capture, { note: note }) }));
        queueDraft();
      }
    });
  });
  window.WsComposer = Object.assign(window.WsComposer || {}, {
    addPreviewRegionCapture: addPreviewRegionCapture, openCaptureNote: openCaptureNote,
    hasWindowCapture: hasWindowCapture, returnedWindowCaptureSlots: returnedWindowCaptureSlots
  });
