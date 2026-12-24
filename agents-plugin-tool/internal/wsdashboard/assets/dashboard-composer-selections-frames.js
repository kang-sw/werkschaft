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
