  // regionScale is layer-local px per viewport px (undoes board zoom or
  // any transform on an ancestor).
  function regionScale(s) {
    var w = s.layer.getBoundingClientRect().width;
    return w > 0 && s.layer.offsetWidth > 0 ? s.layer.offsetWidth / w : 1;
  }
  function regionAnchorBox(s) {
    var r = s.anchor && s.anchor.isConnected ? s.anchor.getBoundingClientRect() : null;
    return r && r.width > 0 && r.height > 0 ? r : null;
  }
  // The selection is stored as fractions of the anchor box so it follows
  // scrolling and zoom; regionRect is its current viewport rect.
  function regionRect(s, anchor) {
    var a = s.sel && (arguments.length > 1 ? anchor : regionAnchorBox(s));
    if (!a) return null;
    return { x: a.left + s.sel.fx * a.width, y: a.top + s.sel.fy * a.height, width: s.sel.fw * a.width, height: s.sel.fh * a.height };
  }
  function regionSetRect(s, r, anchor) {
    var a = arguments.length > 2 ? anchor : regionAnchorBox(s);
    s.sel = a && r ? { fx: (r.x - a.left) / a.width, fy: (r.y - a.top) / a.height, fw: r.width / a.width, fh: r.height / a.height } : null;
  }
  // Clip only the axes each ancestor actually clips. Client dimensions
  // exclude borders and scrollbars; scale them into viewport coordinates.
  function regionClipAncestors(s, r, node, w) {
    for (var el = node.parentElement; r && el; el = el.parentElement) {
      var cs = w.getComputedStyle(el), clipX = cs.overflowX !== "visible", clipY = cs.overflowY !== "visible";
      // A fixed preview escapes the layout ancestors above its surface.
      // Keep its own clip; viewport/frame projection bounds the surface.
      var fixed = cs.position === "fixed";
      if (!clipX && !clipY) { if (fixed) break; continue; }
      var b = el.getBoundingClientRect();
      var sx = el.offsetWidth ? b.width / el.offsetWidth : 1, sy = el.offsetHeight ? b.height / el.offsetHeight : 1;
      r = s.mod.intersectRect(r, {
        x: clipX ? b.left + el.clientLeft * sx : r.x,
        y: clipY ? b.top + el.clientTop * sy : r.y,
        width: clipX ? el.clientWidth * sx : r.width,
        height: clipY ? el.clientHeight * sy : r.height
      });
      if (fixed) break;
    }
    return r;
  }
  // Project through embedding frame content boxes and their parent clipping
  // ancestors. Keep the inverse translation so metadata and pixels use the
  // same visible intersection, even when only the outer shell owns capture.
  function regionProjectRect(s, pageRect, host) {
    var r = pageRect, w = window, dx = 0, dy = 0;
    try {
      while (r && w !== host && w !== w.parent) {
        var frame = w.frameElement;
        if (!frame) break;
        var b = frame.getBoundingClientRect(), x = b.left + frame.clientLeft, y = b.top + frame.clientTop;
        dx += x; dy += y;
        r = { x: r.x + x, y: r.y + y, width: r.width, height: r.height };
        w = w.parent;
        r = s.mod.intersectRect(r, { x: x, y: y, width: frame.clientWidth, height: frame.clientHeight },
          { x: 0, y: 0, width: w.innerWidth, height: w.innerHeight });
        if (r) r = regionClipAncestors(s, r, frame, w);
      }
    } catch (e) { if (host) return null; }
    if (!r || (host && w !== host)) return null;
    return { rect: s.mod.outwardInt(r), pageRect: { x: r.x - dx, y: r.y - dy, width: r.width, height: r.height } };
  }
  // Snapshot once before any overlay writes. Predict the layer's new origin
  // from its pending scroll offsets instead of writing it and forcing layout.
  function regionRead(s) {
    var body = s.card.body, lr = s.layer.getBoundingClientRect(), width = s.layer.offsetWidth;
    var g = { anchor: regionAnchorBox(s), scale: lr.width > 0 && width > 0 ? width / lr.width : 1,
      left: body.scrollLeft, top: body.scrollTop, width: body.clientWidth, height: body.clientHeight };
    g.layer = { x: lr.left + (g.left - s.layer.offsetLeft) / g.scale,
      y: lr.top + (g.top - s.layer.offsetTop) / g.scale, width: g.width / g.scale, height: g.height / g.scale };
    g.content = s.mod ? s.spec.bounds(s, g) : null;
    return g;
  }
  // The drawable area includes clipping above the card body and, for nested
  // session views, above every accessible embedding frame.
  function regionVisibleRect(s, geometry) {
    if (!s.mod || !s.anchor || !s.anchor.isConnected) return null;
    var g = geometry || regionRead(s), content = g.content;
    if (!content) return null;
    var r = s.mod.intersectRect(content, g.layer,
      { x: 0, y: 0, width: window.innerWidth || root.clientWidth, height: window.innerHeight || root.clientHeight });
    if (r) r = regionClipAncestors(s, r, s.anchor, window);
    var projected = r && regionProjectRect(s, r, null);
    return projected ? projected.pageRect : null;
  }
  function regionVisibleLayerRect(s, geometry) {
    if (!s.mod || !s.layer || !s.layer.isConnected) return null;
    var g = geometry || regionRead(s);
    var r = s.mod.intersectRect(g.layer,
      { x: 0, y: 0, width: window.innerWidth || root.clientWidth, height: window.innerHeight || root.clientHeight });
    if (r) r = regionClipAncestors(s, r, s.layer, window);
    var projected = r && regionProjectRect(s, r, null);
    return projected ? projected.pageRect : null;
  }
  function regionPlace(s) {
    var g = regionRead(s);
    if (s.pointer) {
      var pointer = s.pointer;
      s.pointer = null;
      regionMoveSelection(s, pointer, g);
    }
    g.rect = regionRect(s, g.anchor);
    g.measured = s.mod && g.rect ? s.spec.measure(s, g.rect, g) : null;
    g.visibleLayer = s.annotate && s.annotate.isActive() ? regionVisibleLayerRect(s, g) : null;
    s.popupRect = g.rect;
    // The shared popup does its own measuring; run it before writing overlay
    // styles so those writes cannot invalidate its read pass.
    if (s.note && window.BoardPopupComposer && window.BoardPopupComposer.shared) window.BoardPopupComposer.shared().reposition();
    var st = s.layer.style;
    st.left = g.left + "px";
    st.top = g.top + "px";
    st.width = g.width + "px";
    st.height = g.height + "px";
    regionRender(s, g);
  }
  function regionRender(s, geometry) {
    if (!geometry) { regionPlace(s); return; }
    var r = geometry.rect, box = s.box;
    s.layer.classList.toggle("has-selection", !!r);
    if (!r) {
      box.hidden = true;
    } else {
      var lr = geometry.layer, k = geometry.scale, top = (r.y - lr.y) * k, m = geometry.measured;
      box.hidden = false;
      box.style.left = (r.x - lr.x) * k + "px";
      box.style.top = top + "px";
      box.style.width = r.width * k + "px";
      box.style.height = r.height * k + "px";
      box.classList.toggle("is-near-top", top < 24);
      s.dims.textContent = m ? m.width + " × " + m.height + " " + s.spec.unit : "—";
    }
    var warn = s.invalid && !s.drag;
    s.hint.hidden = !!r && !warn;
    s.hint.classList.toggle("is-warn", warn);
    s.hint.lastChild.textContent = warn ? wsT("js.preview.capture.invalid") : wsT("js.preview.capture.hint");
    if (s.annotate) s.annotate.sync(regionLayoutSnapshot(s, geometry));
  }

  function regionClampPoint(b, x, y) {
    return { x: Math.max(b.x, Math.min(b.x + b.width, x)), y: Math.max(b.y, Math.min(b.y + b.height, y)) };
  }
  function regionDown(s, e) {
    if (!s.mod || s.drag) return;
    if (s.annotate && s.annotate.handlePointerDown(e)) return;
    if (!e.isPrimary || (e.pointerType === "mouse" && e.button !== 0)) return;
    e.preventDefault();
    e.stopPropagation();
    var geometry = regionRead(s), bounds = regionVisibleRect(s, geometry);
    if (!bounds) return;
    var hit = e.target && e.target.closest ? e.target.closest("[data-handle]") : null;
    var handle = hit && s.box.contains(hit) ? hit.getAttribute("data-handle") : null, cur = regionRect(s, geometry.anchor);
    if (!handle && cur && e.clientX >= cur.x && e.clientX <= cur.x + cur.width && e.clientY >= cur.y && e.clientY <= cur.y + cur.height) handle = "move";
    var orig = cur && s.mod.intersectRect(cur, bounds);
    if (handle && orig) {
      s.drag = { id: e.pointerId, handle: handle, x0: e.clientX, y0: e.clientY, orig: orig, bounds: bounds, moved: false };
    } else {
      var p = regionClampPoint(bounds, e.clientX, e.clientY);
      s.drag = { id: e.pointerId, handle: null, x0: p.x, y0: p.y, bounds: bounds, moved: false };
    }
    try { s.layer.setPointerCapture(e.pointerId); } catch (err) {}
    s.layer.setAttribute("data-drag", s.drag.handle || "draw");
    s.box.classList.toggle("is-moving", s.drag.handle === "move");
  }
  function regionMove(s, e) {
    if (s.annotate && s.annotate.handlePointerMove(e)) return;
    if (!s.drag || e.pointerId !== s.drag.id) return;
    e.preventDefault();
    s.pointer = { id: e.pointerId, x: e.clientX, y: e.clientY };
    s.schedule();
  }
  function regionMoveSelection(s, pointer, geometry) {
    var d = s.drag;
    if (!d || pointer.id !== d.id) return;
    var r;
    if (d.handle) {
      r = s.mod.adjustRect(d.orig, d.handle, pointer.x - d.x0, pointer.y - d.y0, d.bounds);
    } else {
      var p = regionClampPoint(d.bounds, pointer.x, pointer.y);
      r = s.mod.rectFromPoints(d.x0, d.y0, p.x, p.y);
      // A press without a real drag leaves the current selection alone.
      if (!d.moved && (r.width < s.mod.MIN_SELECTION || r.height < s.mod.MIN_SELECTION)) return;
      if (!d.moved) regionNoteClose(s);
    }
    if (!d.moved) regionInvalidate(s);
    d.moved = true;
    regionSetRect(s, r, geometry.anchor);
  }
  function regionUp(s, e) {
    if (s.annotate && s.annotate.handlePointerUp(e)) return;
    var d = s.drag;
    if (!d || e.pointerId !== d.id) return;
    // Pointerup may carry a newer coordinate than the last move. Cancel and
    // flush the queued frame before settling; cancel/lostcapture keep the
    // last real pointer position rather than their synthetic zero coords.
    if (e.type === "pointerup" && (s.pointer || d.moved)) {
      s.pointer = { id: e.pointerId, x: e.clientX, y: e.clientY };
    }
    var scheduled = !!s.frame;
    if (s.frame) { cancelAnimationFrame(s.frame); s.frame = 0; }
    if (s.pointer || scheduled) regionPlace(s);
    s.drag = null;
    s.layer.removeAttribute("data-drag");
    s.box.classList.remove("is-moving");
    try { if (s.layer.hasPointerCapture(d.id)) s.layer.releasePointerCapture(d.id); } catch (err) {}
    if (!d.moved) { regionRender(s); return; }
    var r = s.popupRect;
    if (!d.handle && (!r || r.width < s.mod.MIN_SELECTION || r.height < s.mod.MIN_SELECTION)) {
      regionSetRect(s, null);
      if (s.annotate) s.annotate.exit(true);
      s.fromStep2 = false;
      regionRender(s);
      return;
    }
    if (regionCanAnnotate(s)) {
      if (s.annotate.isActive()) {
        s.invalid = false;
        regionRender(s);
        return;
      }
      s.fromStep2 = true;
      s.invalid = false;
      s.annotate.enter("draw");
      regionRender(s);
      return;
    }
    s.fromStep2 = false;
    // A cancelled pointer still leaves the selection it drew; settle it.
    regionProduce(s);
  }

  function regionNext(s) {
    if (s.closed || !s.sel) return;
    if (s.annotate) s.annotate.setProducing(true);
    regionProduce(s);
  }

  // regionProduce runs the kind's produce hook for the settled selection;
  // only the latest request may publish (resultSeq).
  function regionProduce(s) {
    regionInvalidate(s, true);
    var seq = s.resultSeq;
    var p = Promise.resolve().then(function () {
      return s.closed || seq !== s.resultSeq ? null : s.spec.produce(s);
    }).then(function (res) {
      if (s.closed || seq !== s.resultSeq) return;
      s.pending = null;
      regionSetResult(s, res || null);
    }, function () {
      if (s.closed || seq !== s.resultSeq) return;
      s.pending = null;
      regionSetResult(s, null);
    });
    s.pending = p;
    return p;
  }
  function regionSetResult(s, res) {
    if (s.annotate) s.annotate.setProducing(false);
    var image = res && res.image;
    if (image !== s.thumbBlob) {
      if (s.thumbURL) URL.revokeObjectURL(s.thumbURL);
      s.thumbURL = image ? URL.createObjectURL(image) : "";
      s.thumbBlob = image;
    }
    s.result = res;
    s.invalid = !res;
    regionRender(s);
    if (!res) { regionNoteClose(s); return; }
    if (s.fromStep2 && s.annotate) s.annotate.enterNote();
    regionContent(s);
    regionNoteOpen(s);
  }

  // regionContent (re)builds the note's content node in place: path chip,
  // rect chip, reselect, thumbnail or omitted notice, and the lineage box
  // on frame cards.
  function regionContent(s) {
    var res = s.result, path = regionPath(s.card), c = s.content;
    if (!c) {
      c = s.content = mk("div", "pv-rc-note");
      c.setAttribute("data-pv-capture-note", "");
    }
    c.textContent = "";
    var chips = mk("div", "pv-rc-chips");
    var pathChip = mk("span", "pv-rc-path", "@" + baseName(path));
    pathChip.title = path;
    chips.appendChild(pathChip);
    var r = res.rect, rectChip = mk("span", "pv-rc-rect", r.x + ", " + r.y + " · " + r.width + "×" + r.height + " " + s.spec.unit);
    rectChip.title = rectChip.textContent;
    chips.appendChild(rectChip);
    var again = mk("button", "pv-rc-reselect", wsT(s.fromStep2 ? "js.capture.annotate.back" : "js.preview.capture.reselect"));
    again.type = "button";
    again.title = wsT(s.fromStep2 ? "js.capture.annotate.back.title" : "js.preview.capture.reselect.title");
    again.addEventListener("click", function (e) {
      e.preventDefault();
      regionReselect(s);
    });
    chips.appendChild(again);
    c.appendChild(chips);
    var row = mk("div", "pv-rc-row");
    if (res.image && s.thumbURL) {
      var wrap = mk("div", "pv-rc-thumb"), img = mk("img", "pv-rc-thumb-img");
      if (res.density) img.onload = function () {
        img.style.width = img.naturalWidth / res.density.sx + "px";
        img.style.height = img.naturalHeight / res.density.sy + "px";
      };
      img.src = s.thumbURL;
      img.alt = wsT("js.preview.capture.thumb");
      wrap.appendChild(img);
      wrap.appendChild(mk("span", "pv-rc-thumb-badge", "PNG"));
      row.appendChild(wrap);
    } else {
      var omitted = mk("div", "pv-rc-omitted");
      omitted.setAttribute("data-raster", res.rasterPending ? "pending" : res.raster);
      omitted.innerHTML = '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="10"/><path d="M12 8v4"/><path d="M12 16h.01"/></svg>';
      omitted.appendChild(mk("span", "", res.rasterPending ? wsT("js.loading") : wsT(REGION_RASTER_NOTICE[res.raster] || "js.preview.capture.rasterfailed")));
      row.appendChild(omitted);
    }
    if (s.kind === "frame") row.appendChild(regionLineageBox(res));
    c.appendChild(row);
    return c;
  }
  // regionLineageBox renders the lineage state and, once answered, the
  // projected context chain, centre, and items; while pending or without a
  // projection it shows the legacy single lineage. Page data is set only
  // through textContent (mk).
  function regionLineageBox(res) {
    var box = mk("div", "pv-rc-lineage"), head = mk("div", "pv-rc-lineage-head"), l = res.lineage;
    var p = !res.lineagePending && res.projection;
    box.setAttribute("data-lineage", res.lineagePending ? "pending" : res.lineageState);
    head.appendChild(mk("span", "pv-rc-lineage-lbl", wsT("js.preview.capture.lineage")));
    if (p) head.appendChild(mk("span", "pv-rc-lineage-count", wsT("js.preview.capture.lineage.items", String(p.items.length))));
    else if (l) head.appendChild(mk("span", "pv-rc-lineage-count", wsT("js.preview.capture.lineage.count", String(l.chain.length + 1))));
    box.appendChild(head);
    var chain;
    if (p) {
      if (p.context.length) {
        chain = mk("div", "pv-rc-lineage-chain", (p.ancestorsTruncated ? "… > " : "") + p.context.join(" > "));
        chain.title = chain.textContent;
        box.appendChild(chain);
      }
      if (p.center !== null) {
        var center = mk("div", "pv-rc-lineage-center");
        center.appendChild(mk("span", "pv-rc-lineage-key", wsT("js.capture.badge.center")));
        center.appendChild(mk("span", "pv-rc-lineage-sel", p.center));
        center.title = p.center;
        box.appendChild(center);
      }
      if (p.items.length) {
        var items = mk("ol", "pv-rc-lineage-items");
        items.setAttribute("aria-label", wsT("js.capture.badge.items"));
        p.items.forEach(function (it) {
          var li = mk("li", "pv-rc-lineage-item");
          li.appendChild(mk("span", "pv-rc-lineage-sel", it.selector));
          if (it.text) li.appendChild(mk("span", "pv-rc-lineage-excerpt", it.text));
          li.title = it.text ? it.selector + "\n" + it.text : it.selector;
          items.appendChild(li);
        });
        box.appendChild(items);
      }
      var flags = [p.ancestorsTruncated && "js.capture.badge.ancestors-truncated", p.itemsTruncated && "js.capture.badge.items-truncated",
        p.budgetTruncated && "js.capture.badge.budget-truncated"].filter(Boolean);
      if (flags.length) box.appendChild(mk("div", "pv-rc-lineage-flags", flags.map(function (k) { return wsT(k); }).join(" · ")));
      return box;
    }
    chain = mk("div", "pv-rc-lineage-chain", l ? l.chain.concat(l.target).join(" > ") : res.lineagePending ? wsT("js.loading") :
      wsT(REGION_LINEAGE_NOTICE[res.lineageState] || "js.preview.capture.lineage.unavailable"));
    chain.title = chain.textContent;
    box.appendChild(chain);
    if (l && l.text) box.appendChild(mk("div", "pv-rc-lineage-excerpt", l.text));
    return box;
  }

  function regionNoteValue() {
    var ta = doc.querySelector('.bpc-pop[data-kind="capture-note"] .bpc-input');
    return ta ? ta.value : null;
  }
  function regionNoteOpen(s) {
    if (s.closed || !s.result) return;
    if (s.note) {
      if (window.BoardPopupComposer && window.BoardPopupComposer.shared) window.BoardPopupComposer.shared().reposition();
      return;
    }
    var gen = ++s.noteGen;
    s.note = window.WsComposer.openCaptureNote({
      key: "preview-capture:" + s.seq, title: baseName(regionPath(s.card)), content: s.content, value: s.noteText,
      anchorRect: s.anchorRect, applyLabel: wsT("js.preview.capture.attach"),
      onApply: function (text) {
        if (gen !== s.noteGen) return;
        s.note = null;
        s.noteText = typeof text === "string" ? text : "";
        regionApply(s, s.noteText);
      },
      onCancel: function (reason) {
        if (gen !== s.noteGen) return;
        s.note = null;
        regionTeardown(s.card, reason || "cancel");
      }
    });
  }
  // regionNoteClose closes the note on the overlay's own behalf (a new draw,
  // reselect, an empty crop), keeping its typed text for the next open.
  function regionNoteClose(s) {
    if (!s.note) return;
    var value = regionNoteValue();
    if (value !== null) s.noteText = value;
    s.noteGen++;
    var n = s.note;
    s.note = null;
    n.close("reselect");
  }
  function regionReselect(s) {
    regionNoteClose(s);
    regionInvalidate(s);
    s.invalid = false;
    if (s.fromStep2 && s.annotate) {
      s.annotate.enter("draw");
      regionRender(s);
      return;
    }
    regionSetRect(s, null);
    regionRender(s);
  }
  function regionApply(s, text) {
    function go() {
      if (s.closed) return;
      var res = s.result;
      if (!res) { s.invalid = true; regionRender(s); return; }
      var spec = {
        path: regionPath(s.card), card: s.kind, rect: res.rect, image: res.image, raster: res.raster,
        lineage: res.lineage, lineageState: res.lineageState, note: text
      };
      if (s.kind === "frame") {
        // Project at Apply, beside the unchanged legacy fields; the stored
        // projection and state are read, never recomputed, at send.
        var view = regionLineageView(s, res);
        spec.context = res.context;
        spec.lineageState = view.lineageState;
        if (view.projection) spec.projection = view.projection;
      }
      var out = window.WsComposer.addPreviewRegionCapture(spec);
      if (out && out.ok) { regionTeardown(s.card, "applied"); return; }
      if (out && out.reason === "no-session") {
        regionToast(wsT("js.preview.capture.nocomposer"));
        regionTeardown(s.card, "no-session");
        return;
      }
      regionToast(wsT("js.preview.capture.rejected"));
      regionNoteOpen(s);
    }
    // Run after the popup finishes its own apply bookkeeping, and after any
    // produce still in flight for the latest selection. Re-check after a
    // replacement while waiting, rather than attaching a previous generation.
    function latest() {
      var pending = s.pending;
      return Promise.resolve(pending).then(function () {
        if (!s.closed && s.pending && s.pending !== pending) return latest();
        go();
      });
    }
    latest();
  }

  // Chrome hide/show for a live pixel capture (leaf 6): hides the overlay
  // layer and the capture note while the page is captured. Calls nest;
  // regionChromeHide resolves after the hidden state has been painted.
  function regionChromeHide(s) {
    if (!s || s.closed) return Promise.resolve(false);
    if (s.chromeHidden++ === 0) {
      s.layer.setAttribute("data-chrome", "hidden");
      root.setAttribute("data-pv-capture-chrome", "hidden");
    }
    return new Promise(function (resolve) {
      requestAnimationFrame(function () { requestAnimationFrame(function () { resolve(!s.closed); }); });
    });
  }
  function regionChromeShow(s) {
    if (!s || s.chromeHidden <= 0) return;
    if (--s.chromeHidden === 0) {
      s.layer.removeAttribute("data-chrome");
      if (!regionLive.some(function (o) { return o.chromeHidden > 0; })) root.removeAttribute("data-pv-capture-chrome");
    }
  }

  // regionTeardown ends a card's camera mode: closes its note, runs every
  // cleanup, removes the layer, revokes the thumbnail, and resyncs the
  // header button. Safe to call on cards without a session.
  function regionTeardown(card, reason) {
    var s = card && card._pvRegion;
    if (!s) return;
    card._pvRegion = null;
    s.closed = true;
    regionInvalidate(s);
    var i = regionLive.indexOf(s);
    if (i >= 0) regionLive.splice(i, 1);
    if (s.note) {
      s.noteGen++;
      var n = s.note;
      s.note = null;
      n.close("close");
    }
    if (s.drag) {
      try { if (s.layer.hasPointerCapture(s.drag.id)) s.layer.releasePointerCapture(s.drag.id); } catch (err) {}
      s.drag = null;
    }
    s.cleanups.splice(0).forEach(function (fn) { try { fn(); } catch (err) {} });
    if (s.chromeHidden) { s.chromeHidden = 1; regionChromeShow(s); }
    if (s.annotate) { s.annotate.dispose(); s.annotate = null; }
    if (s.layer.parentNode) s.layer.parentNode.removeChild(s.layer);
    if (card.body && card.body.removeAttribute) card.body.removeAttribute("data-pv-capture");
    if (s.thumbURL) { URL.revokeObjectURL(s.thumbURL); s.thumbURL = ""; }
    if (reason === "session") regionToast(wsT("js.preview.capture.cancelled.session"));
    regionSyncButton(card);
  }
  // regionSessionLost cancels every open capture with a notice when the
  // session goes away (3344); global cards keep a disabled camera.
  function regionSessionLost() {
    regionLive.slice().forEach(function (s) { regionTeardown(s.card, "session"); });
    globalPreviews.forEach(regionSyncButton);
  }
  function regionSessionBack() { globalPreviews.forEach(regionSyncButton); }
