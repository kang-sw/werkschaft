  function resetEditState(card) {
    var st = card && card._pvEdit;
    if (!st) return;
    st.sourceSeq++;
    st.mdPreviewSeq++;
    clearEditTimers(st);
    hideEyePopover(st);
    resolvePendingGuard(st, false);
    st.showEye = false;
    st.editable = false;
    st.readonlyReason = "";
    st.kind = "";
    st.lastAnswer = null;
    st.viewOnly = true;
    st.loadingSource = false;
    st.sourceLoaded = false;
    st.needsPreviewRefresh = false;
    st.baseText = "";
    st.draftText = "";
    st.sha256 = "";
    st.mtimeNs = 0;
    st.size = 0;
    st.eol = "lf";
    st.hasBom = false;
    st.sourceRoot = "";
    st.mdMode = "edit";
    st.mdDraftHtml = "";
    st.mdDraftFor = null;
    st.saving = false;
    st.justSaved = false;
    st.conflict = null;
    st.error = null;
    st.editor = null;
    renderBanners(st);
    syncHeaderState(st);
    syncFooter(st);
    syncBodyTabIndex(st);
  }
  function applyPreviewEditMeta(card, v) {
    if (card._isPane) return;
    var st = ensureEditUI(card);
    if (!st) return;
    var d = card.data || {};
    var isAttachment = attachmentURL.test(d.path || "");
    var isOutside = !!d.out;
    var editable = v.editable === true && !isOutside && !isAttachment && !v.source;
    var reason = v.readonly_reason || "";
    if (!editable && !reason) {
      if (isOutside) reason = "outside_file";
      else if (isAttachment) reason = "attachment";
      else if (v.source) reason = "unsupported_kind";
    }
    var showEye = false;
    if (!MEDIA_OR_FRAME_KINDS[v.kind]) {
      if (v.kind === "text" || v.kind === "markdown") showEye = true;
      else if (v.editable === false && reason && EYE_READONLY_REASONS[reason]) showEye = true;
    }
    st.lastAnswer = v;
    st.kind = v.kind || "";
    st.editable = editable;
    st.readonlyReason = reason;
    st.showEye = showEye;
    st.viewOnly = true;
    st.needsPreviewRefresh = false;
  }
  function explicitRootForRequest(card, st) {
    var d = card && card.data || {};
    if (d.root) return d.root;
    if (card && card._global && st && st.sourceRoot) return st.sourceRoot;
    return "";
  }
  function fetchPreviewSource(card) {
    var d = card.data || {};
    var url = "/s/" + ridFor(card) + "/fs/source?path=" + encodeURIComponent(d.path || "") +
      (d.root ? "&root=" + encodeURIComponent(d.root) : "");
    return fetch(url, { credentials: "same-origin", cache: "no-store" });
  }
  function renderEditorBody(card, scrollSnap, shouldFocus) {
    var st = card && card._pvEdit;
    if (!st || st.viewOnly) return;
    var body = card.body;
    regionTeardown(card, "edit");
    body.textContent = "";
    st.editor = null;
    syncBodyTabIndex(st);

    if (st.kind === "markdown" && st.mdMode === "preview") {
      var noteBar = mk("div", "pv-draft-note");
      var noteTxt = mk("span", "pv-draft-note-txt", wsT(isCardDirty(st) ? "js.preview.edit.draft_preview.dirty" : "js.preview.edit.draft_preview.clean"));
      var backBtn = mk("button", "", wsT("js.preview.edit.draft_preview.back"));
      backBtn.type = "button";
      backBtn.setAttribute("data-pv-md-back", "");
      backBtn.addEventListener("click", function () { setMarkdownMode(card, "edit"); });
      noteBar.appendChild(noteTxt);
      noteBar.appendChild(backBtn);
      body.appendChild(noteBar);

      var art = mk("article", "md pv-md");
      body.appendChild(art);

      if (!isCardDirty(st) && st.lastAnswer && typeof st.lastAnswer.html === "string" && !st.needsPreviewRefresh) {
        art.innerHTML = st.lastAnswer.html;
        applyScrollRatio(body, scrollSnap);
        return;
      }
      if (st.mdDraftFor === st.draftText && typeof st.mdDraftHtml === "string") {
        art.innerHTML = st.mdDraftHtml;
        applyScrollRatio(body, scrollSnap);
        return;
      }
      art.textContent = wsT("js.preview.edit.draft_preview.loading");
      var seq = ++st.mdPreviewSeq, epoch = epochOf(card), turn = card.turn, sentDraft = st.draftText;
      var payload = { path: card.data.path, content: sentDraft };
      var reqRoot = explicitRootForRequest(card, st);
      if (reqRoot) payload.root = reqRoot;
      fetch("/s/" + ridFor(card) + "/fs/preview-markdown", {
        method: "POST", credentials: "same-origin", cache: "no-store",
        headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload)
      }).then(function (r) {
        return r.json().catch(function () { return null; }).then(function (j) { return { status: r.status, ok: r.ok, json: j }; });
      }, function () { return { status: 0, ok: false, json: null }; }).then(function (res) {
        if (!epochOk(card, epoch) || card.turn !== turn || st.mdPreviewSeq !== seq || st.viewOnly || st.mdMode !== "preview") return;
        if (res.ok && res.json && typeof res.json.html === "string") {
          st.mdDraftHtml = res.json.html;
          st.mdDraftFor = sentDraft;
          art.innerHTML = res.json.html;
          applyScrollRatio(body, scrollSnap);
        } else {
          var detail = res.status === 413 ? wsT("js.preview.edit.error.too_large")
            : (res.json && res.json.readonly_reason ? readonlyReasonText(res.json.readonly_reason)
              : res.status === 0 ? wsT("js.preview.edit.error.network") : "");
          art.textContent = "";
          st.error = { title: wsT("js.preview.edit.draft_preview.failed"), detail: detail };
          renderBanners(st);
        }
      });
      return;
    }

    var edWrap = mk("div", "pv-ed-wrap");
    var ta = mk("textarea", "pv-editor");
    ta.spellcheck = false;
    ta.setAttribute("aria-label", wsT("js.preview.edit.editor_label", baseName(card.data && card.data.path || "")));
    ta.value = st.draftText;
    ta.addEventListener("input", function () {
      st.editRev++;
      if (st.sourceLoaded && st.loadingSource) {
        st.sourceSeq++;
        st.loadingSource = false;
      }
      st.draftText = ta.value;
      if (st.justSaved) {
        if (st.savedTimer) { clearTimeout(st.savedTimer); st.savedTimer = 0; }
        st.justSaved = false;
      }
      syncHeaderState(st);
      scheduleFooterSync(st);
    });
    edWrap.appendChild(ta);
    body.appendChild(edWrap);
    st.editor = ta;
    applyScrollRatio(ta, scrollSnap);
    if (shouldFocus) {
      try { ta.focus({ preventScroll: true }); } catch (e) { ta.focus(); }
    }
  }
  function setMarkdownMode(card, mode) {
    var st = card && card._pvEdit;
    if (!st || st.viewOnly || st.kind !== "markdown" || st.mdMode === mode) return;
    var snap = captureScrollRatio(st.editor || card.body);
    st.mdMode = mode;
    st.error = null;
    renderBanners(st);
    syncHeaderState(st);
    renderEditorBody(card, snap, mode === "edit");
  }
  function unlockEditing(card) {
    var st = card && card._pvEdit;
    if (!st || !st.editable || !st.viewOnly || st.loadingSource) return;
    stopTracking(card, "edit");
    hideEyePopover(st);
    var scrollSnap = captureScrollRatio(card.body);
    card.turn = (card.turn || 0) + 1;
    var seq = ++st.sourceSeq, epoch = epochOf(card), turn = card.turn;
    st.loadingSource = true;
    st.error = null;
    syncHeaderState(st);
    fetchPreviewSource(card).then(function (r) {
      return r.json().catch(function () { return null; }).then(function (j) { return { status: r.status, ok: r.ok, json: j }; });
    }, function () { return { status: 0, ok: false, json: null }; }).then(function (res) {
      if (!epochOk(card, epoch) || card.turn !== turn || st.sourceSeq !== seq) return;
      st.loadingSource = false;
      if (res.status === 404) {
        st.editable = false;
        st.viewOnly = true;
        st.readonlyReason = "";
        syncHeaderState(st);
        syncFooter(st);
        syncBodyTabIndex(st);
        return;
      }
      var j = res.json;
      if (!res.ok || !j || j.editable === false || typeof j.raw_text !== "string") {
        if (j && j.editable === false) {
          st.editable = false;
          st.viewOnly = true;
          st.readonlyReason = j.readonly_reason || (res.status === 413 ? "too_large" : "");
          syncHeaderState(st);
          syncFooter(st);
          syncBodyTabIndex(st);
          openEyePopover(st, readonlyReasonText(st.readonlyReason), false);
          return;
        }
        st.error = {
          title: wsT("js.preview.edit.error.load_title"),
          detail: res.status === 0 ? wsT("js.preview.edit.error.network") : (j && j.error) || ("HTTP " + res.status)
        };
        renderBanners(st);
        syncHeaderState(st);
        return;
      }
      if (!st.lastAnswer || st.lastAnswer.sha256 !== j.sha256) {
        st.needsPreviewRefresh = true;
        st.mdDraftFor = null;
        st.mdDraftHtml = null;
      }
      st.baseText = j.raw_text;
      st.draftText = j.raw_text;
      st.sha256 = j.sha256 || "";
      st.mtimeNs = j.mtime_ns || 0;
      st.size = typeof j.size === "number" ? j.size : 0;
      st.eol = j.eol || "lf";
      st.hasBom = !!j.has_bom;
      st.sourceRoot = j.root || (card.data && card.data.root) || "";
      if (j.kind === "text" || j.kind === "markdown") st.kind = j.kind;
      st.sourceLoaded = true;
      st.viewOnly = false;
      st.mdMode = "edit";
      st.conflict = null;
      st.error = null;
      st.guard = null;
      renderBanners(st);
      syncHeaderState(st);
      syncFooter(st);
      renderEditorBody(card, scrollSnap, true);
    });
  }
  function relockEditing(card) {
    var st = card && card._pvEdit;
    if (!st || st.viewOnly) return Promise.resolve(true);
    return confirmDiscard(card, "relock").then(function (ok) {
      if (!ok || !isActive(card) || !card._pvEdit || card._pvEdit !== st) return false;
      var scrollSnap = captureScrollRatio(st.editor || card.body);
      st.conflict = null;
      st.error = null;
      st.viewOnly = true;
      st.mdMode = "edit";
      st.draftText = st.baseText;
      st.editor = null;
      renderBanners(st);
      syncHeaderState(st);
      syncFooter(st);
      if (st.needsPreviewRefresh || !st.lastAnswer) {
        st.needsPreviewRefresh = false;
        load(card, true);
        return true;
      }
      draw(card, st.lastAnswer);
      applyScrollRatio(card.body, scrollSnap);
      return true;
    });
  }
  function revertDraft(card) {
    var st = card && card._pvEdit;
    if (!st || st.viewOnly) return;
    resolvePendingGuard(st, false);
    st.draftText = st.baseText;
    st.conflict = null;
    st.error = null;
    if (st.editor) st.editor.value = st.draftText;
    renderBanners(st);
    syncHeaderState(st);
    syncFooter(st);
    if (st.kind === "markdown" && st.mdMode === "preview") {
      renderEditorBody(card, captureScrollRatio(card.body), false);
    }
  }
  function reloadSourceInPlace(card) {
    var st = card && card._pvEdit;
    if (!st || st.viewOnly) { load(card, true); return; }
    var memo = shellMemo("ws.preview.answers", 16, 2 * 1024 * 1024), key = answerKey(card.data, card);
    if (memo && key) memo.delete(key);
    st.needsPreviewRefresh = true;
    var scrollSnap = captureScrollRatio(st.editor || card.body);
    var seq = ++st.sourceSeq, epoch = epochOf(card), turn = card.turn;
    st.loadingSource = true;
    st.error = null;
    resolvePendingGuard(st, false);
    st.conflict = null;
    renderBanners(st);
    syncHeaderState(st);
    var startRev = st.editRev;
    fetchPreviewSource(card).then(function (r) {
      return r.json().catch(function () { return null; }).then(function (j) { return { status: r.status, ok: r.ok, json: j }; });
    }, function () { return { status: 0, ok: false, json: null }; }).then(function (res) {
      if (!epochOk(card, epoch) || card.turn !== turn || card._pvEdit !== st || st.sourceSeq !== seq) return;
      st.loadingSource = false;
      if (st.editRev !== startRev) {
        syncHeaderState(st);
        return;
      }
      var j = res.json;
      if (!res.ok || !j || j.editable === false || typeof j.raw_text !== "string") {
        resetEditState(card);
        load(card, true);
        return;
      }
      st.baseText = j.raw_text;
      st.draftText = j.raw_text;
      st.sha256 = j.sha256 || "";
      st.mtimeNs = j.mtime_ns || 0;
      st.size = typeof j.size === "number" ? j.size : 0;
      st.eol = j.eol || "lf";
      st.hasBom = !!j.has_bom;
      st.sourceRoot = j.root || (card.data && card.data.root) || "";
      st.mdDraftHtml = "";
      st.mdDraftFor = null;
      st.justSaved = false;
      if (st.savedTimer) { clearTimeout(st.savedTimer); st.savedTimer = 0; }
      syncHeaderState(st);
      syncFooter(st);
      if (st.editor) {
        st.editor.value = st.draftText;
        applyScrollRatio(st.editor, scrollSnap);
      } else {
        renderEditorBody(card, scrollSnap, false);
      }
    });
  }
  function requestReload(card) {
    var st = card && card._pvEdit;
    if (!st || !isCardDirty(st)) {
      if (st && !st.viewOnly) reloadSourceInPlace(card);
      else load(card, true);
      return;
    }
    confirmDiscard(card, "reload").then(function (ok) {
      if (!ok || !isActive(card)) return;
      if (card._pvEdit && !card._pvEdit.viewOnly) reloadSourceInPlace(card);
      else load(card, true);
    });
  }
  function saveDraft(card, opts) {
    opts = opts || {};
    var st = card && card._pvEdit;
    // A second shortcut must not take the resolver owned by the active save.
    if (st && st.saving) {
      if (typeof opts._pendingResolve === "function") opts._pendingResolve(false);
      return Promise.resolve(false);
    }
    var heldResolve = st && st.conflict && st.conflict.pendingResolve;
    var rawResolve = typeof opts._pendingResolve === "function" ? opts._pendingResolve
      : (typeof heldResolve === "function" ? heldResolve : null);
    if (st && st.conflict && typeof heldResolve === "function") {
      st.conflict.pendingResolve = null;
      if (heldResolve !== rawResolve) heldResolve(false);
    }
    var settled = false;
    function settlePending(val) {
      if (settled) return;
      settled = true;
      if (st && st.savePendingResolve === settlePending) st.savePendingResolve = null;
      if (typeof rawResolve === "function") rawResolve(!!val);
    }
    if (!st || st.viewOnly || !st.sourceLoaded) { settlePending(false); return Promise.resolve(false); }
    if (!opts.force && !isCardDirty(st)) { settlePending(true); return Promise.resolve(true); }
    // Reset/unmount can cancel this owner before the request settles.
    st.savePendingResolve = settlePending;
    var d = card.data || {};
    var sentContent = st.draftText;
    var epoch = epochOf(card), turn = card.turn;
    var payload = {
      path: d.path,
      content: sentContent,
      expected_sha256: st.sha256 || "",
      force: !!opts.force
    };
    var reqRoot = explicitRootForRequest(card, st);
    if (reqRoot) payload.root = reqRoot;

    st.saving = true;
    st.justSaved = false;
    if (st.savedTimer) { clearTimeout(st.savedTimer); st.savedTimer = 0; }
    st.error = null;
    syncHeaderState(st);
    if (st.conflict) renderBanners(st);

    return fetch("/s/" + ridFor(card) + "/fs/save", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload)
    }).then(function (r) {
      return r.json().catch(function () { return null; }).then(function (j) { return { status: r.status, ok: r.ok, json: j }; });
    }, function () { return { status: 0, ok: false, json: null }; }).then(function (res) {
      if (!epochOk(card, epoch) || card.turn !== turn || card._pvEdit !== st) {
        settlePending(false);
        return false;
      }
      st.saving = false;
      var j = res.json;
      if (res.ok && j) {
        st.baseText = sentContent;
        if (j.sha256) st.sha256 = j.sha256;
        if (typeof j.mtime_ns === "number") st.mtimeNs = j.mtime_ns;
        if (typeof j.size === "number") st.size = j.size;
        if (j.eol) st.eol = j.eol;
        if (typeof j.has_bom === "boolean") st.hasBom = j.has_bom;
        st.conflict = null;
        st.error = null;
        var memo = shellMemo("ws.preview.answers", 16, 2 * 1024 * 1024), key = answerKey(d, card);
        if (st.lastAnswer) {
          var updated = Object.assign({}, st.lastAnswer);
          if (st.kind === "markdown") {
            if (typeof j.rendered_html === "string") {
              updated.html = j.rendered_html;
              st.mdDraftHtml = j.rendered_html;
              st.mdDraftFor = sentContent;
              st.needsPreviewRefresh = false;
            } else {
              st.needsPreviewRefresh = true;
            }
          } else {
            updated.text = sentContent;
            if (Array.isArray(j.highlighted_lines)) updated.highlighted_lines = j.highlighted_lines;
            else delete updated.highlighted_lines;
            st.needsPreviewRefresh = false;
          }
          st.lastAnswer = updated;
          if (memo && key) {
            if (st.needsPreviewRefresh) memo.delete(key);
            else memo.set(key, Date.now() + "\n" + JSON.stringify(updated));
          }
        } else if (memo && key) {
          memo.delete(key);
        }
        if (st.kind === "markdown" && st.mdMode === "preview") {
          var prevTop = card.body.scrollTop;
          var noteTxt = card.body.querySelector(".pv-draft-note-txt");
          if (noteTxt) noteTxt.textContent = wsT(isCardDirty(st) ? "js.preview.edit.draft_preview.dirty" : "js.preview.edit.draft_preview.clean");
          if (!isCardDirty(st) && typeof j.rendered_html === "string") {
            var art = card.body.querySelector("article.pv-md");
            if (art) art.innerHTML = j.rendered_html;
          }
          card.body.scrollTop = prevTop;
        }
        renderBanners(st);
        if (!isCardDirty(st)) setSavedPillBriefly(st);
        else syncHeaderState(st);
        syncFooter(st);
        settlePending(!isCardDirty(st));
        return true;
      }
      if (res.status === 409) {
        // Transfer ownership to the banner for ordinary Save, force, or dismissal.
        st.savePendingResolve = null;
        st.conflict = {
          missing: !!(j && j.missing),
          sha256: (j && j.sha256) || "",
          mtime_ns: (j && j.mtime_ns) || 0,
          size: (j && j.size) || 0,
          pendingResolve: settlePending
        };
        renderBanners(st);
        syncHeaderState(st);
        return false;
      }
      var detail = "";
      if (res.status === 0) detail = wsT("js.preview.edit.error.network");
      else if (res.status === 413) detail = wsT("js.preview.edit.error.too_large");
      else if (res.status === 404) detail = wsT("js.preview.edit.error.missing_parent");
      else if (j && j.readonly_reason) detail = readonlyReasonText(j.readonly_reason);
      else if (j && j.error) detail = j.error;
      else detail = "HTTP " + res.status;
      st.error = { title: wsT("js.preview.edit.error.title"), detail: detail };
      renderBanners(st);
      syncHeaderState(st);
      settlePending(false);
      return false;
    });
  }
  function confirmDiscard(card, reason) {
    var st = card && card._pvEdit;
    if (!st || !isCardDirty(st)) return Promise.resolve(true);
    resolvePendingGuard(st, false);
    if (card.fold) card.fold(false);
    if (card.show) card.show();
    return new Promise(function (resolve) {
      st.guard = { reason: reason || "close", resolve: resolve };
      renderBanners(st);
      var saveBtn = st.bannerSlot && st.bannerSlot.querySelector('[data-pv-guard="save"]');
      if (saveBtn && saveBtn.focus) {
        try { saveBtn.focus({ preventScroll: true }); } catch (e) {}
      }
    });
  }

  function slots() { return cards.list(KIND).filter(function (c) { return c.preview && !isDocked(c); }); }
  function state(card) { return isDocked(card) ? "pinned" : card.preview ? "preview" : "open"; }
  function changed(card) {
    card.el.setAttribute("data-file-state", state(card));
    var label = card.fileState;
    if (label) {
      label.textContent = wsT("js.preview.state.preview");
      label.hidden = state(card) !== "preview";
    }
    doc.dispatchEvent(new Event("ws-file-cards"));
  }
  function promote(card) {
    if (!card.preview) return;
    card.preview = false;
    changed(card);
    cards.relayout();
  }
  function sessionPreviewData(path, o) {
    o = o || {};
    var data = { path: path };
    if (o.out) data.out = true;
    else if (o.root) data.root = o.root;
    if (o.line > 0) data.line = o.line;
    return data;
  }
  function findSessionPreview(data) {
    return cards.list(KIND).filter(function (c) { return matches(c, data); })[0];
  }
  function matches(card, data) {
    return card.data.path === data.path && !card.data.out === !data.out && (card.data.root || "") === (data.root || "");
  }

  function clearBody(card) {
    regionTeardown(card, "clear");
    if (card.body.querySelectorAll) Array.prototype.forEach.call(card.body.querySelectorAll("video, audio"), function (media) {
      media.pause();
      media.removeAttribute("src");
      media.load();
    });
    card.body.textContent = "";
  }
  function stop(card) {
    stopTracking(card, "close");
    clearTimeout(card._previewZoomTimer); card._previewZoomTimer = null;
    card._previewClosed = true;
    card.turn = (card.turn || 0) + 1;
    card.mediaError = null;
    destroyEditUI(card);
    clearPreviewFrame(card);
    if (typeof cards !== "undefined" && cards && cards.scrollForget) cards.scrollForget(card);
    clearBody(card);
  }
  cards.register(KIND, {
    viewState: viewState, restoreView: restoreView, sized: resumeView,
    closing: function (card, opener) { return confirmDiscard(card, "close", opener); },
    open: function (card) {
      card._previewClosed = false;
      if (typeof cards !== "undefined" && cards && cards.scrollTrack) cards.scrollTrack(card);
      if (!card.fileState) {
        card.preview = false;
        card.fileState = mk("span", "pv-state");
        card.name.parentNode.insertBefore(card.fileState, card.name.nextSibling);
        card.el.addEventListener("dblclick", function (e) {
          if (e.target.closest(".bc-hd") && !e.target.closest("button")) promote(card);
        });
      }
      bindPreviewHostWheel(card.el, card);
      changed(card);
      load(card);
    },
    // Only an explicit close or removal ends a remembered watch; close below
    // also runs for unmount teardown.
    removed: trackForget,
    close: function (card) { stop(card); if (sessionActive) doc.dispatchEvent(new Event("ws-file-cards")); },
    pinned: function (card) { card.preview = false; changed(card); }
  });

  function findGlobalPreview(cardOrId) {
    if (!cardOrId) return -1;
    for (var i = 0; i < globalPreviews.length; i++) {
      if (globalPreviews[i] === cardOrId || (typeof cardOrId === "string" && globalPreviews[i].id === cardOrId)) return i;
    }
    return -1;
  }
  function normGlobalData(d) {
    var out = { root: String(d && d.root || ""), path: String(d && d.path || "") };
    if (d && d.out) { out.out = true; out.ref = d.ref; }
    if (d && +d.line > 0) out.line = Math.floor(+d.line);
    if (d && d.zoom > 0 && d.zoom !== 1) out.zoom = normPreviewZoom(d.zoom);
    return out;
  }
  function unmountGlobal(cardOrId) {
    var i = findGlobalPreview(cardOrId);
    if (i < 0) return false;
    var card = globalPreviews.splice(i, 1)[0];
    card._globalEpoch = (card._globalEpoch || 0) + 1;
    stop(card);
    if (card._unbindGlobalWheel) { card._unbindGlobalWheel(); card._unbindGlobalWheel = null; }
    return true;
  }
  function updateGlobal(cardOrId, data) {
    var i = findGlobalPreview(cardOrId);
    if (i < 0) return false;
    var card = globalPreviews[i], next = normGlobalData(data);
    if (isCardEditing(card)) return false;
    if (!next.path || (next.ref === card.data.ref && next.root === (card.data.root || "") && next.path === card.data.path && (next.line || 0) === (card.data.line || 0))) return false;
    var seed = resetPreviewScroll(card, next);
    card.data = next;
    if (seed) restoreView(card, seed);
    card._globalEpoch = (card._globalEpoch || 0) + 1;
    load(card);
    return true;
  }
  function mountGlobal(card) {
    if (!card || !card.body) return null;
    if (card.id) unmountGlobal(card.id);
    card._global = true;
    card._previewClosed = false;
    card._globalEpoch = (card._globalEpoch || 0) + 1;
    card.el = card.el || card.body;
    if (typeof cards !== "undefined" && cards && cards.scrollTrack) cards.scrollTrack(card);
    card.data = normGlobalData(card.data);
    if (!card._previewScroll && card.data.zoom > 0) {
      card._previewZoomKey = previewKey(card.data);
      card._previewZoom = normPreviewZoom(card.data.zoom);
      card._previewZoomRaw = card._previewZoom;
    }
    card._unbindGlobalWheel = bindPreviewHostWheel(card.el, card);
    globalPreviews.push(card);
    load(card);
    return {
      card: card, shown: function () { resumeView(card); },
      reload: function () {
        if (!isActive(card) || card.disposed || !card.data || !card.data.path) return false;
        requestReload(card);
        return true;
      },
      update: function (data) { return updateGlobal(card, data); },
      unmount: function () { return unmountGlobal(card); }
    };
  }

  var paneByEl = new WeakMap();

  window.WsPreview = {
    setup: function (h) {
      hooks = h || {};
      if (hooks.renderDiff) lastRenderDiff = hooks.renderDiff;
      if (typeof hooks.isHidden === "function") trackIsHidden = hooks.isHidden;
      unloadAllowed = false;
      sessionActive = true;
      regionSessionBack();
    },
    unmount: function () {
      sessionActive = false;
      sessionEpoch++;
      regionSessionLost();
      cards.list(KIND).forEach(stop);
      panes.forEach(function (pane) { pane.close(true); });
      panes = [];
      previewFrames = previewFrames.filter(function (item) { return !!(item && item.owner && item.owner._global); });
      answers = new WeakMap();
      hooks = {};
    },
    viewState: viewState, restoreView: restoreView, resumeView: resumeView, targetKey: previewKeyNoLine,
    reload: function (card) {
      if (!isActive(card) || card.disposed || !card.data || !card.data.path) return false;
      requestReload(card);
      return true;
    },
    paneFor: function (el) {
      if (!el) return null;
      var paneEl = el.classList && el.classList.contains("file-preview-pane")
        ? el
        : (el.closest ? el.closest(".file-preview-pane") : null);
      return paneEl ? (paneByEl.get(paneEl) || null) : null;
    },
    mountGlobal: mountGlobal,
    unmountGlobal: unmountGlobal,
    updateGlobal: updateGlobal,
    pruneTracking: pruneTracking,
    isDirty: function (card) { return isCardDirty(card && card._pvEdit); },
    isEditing: isCardEditing,
    hasDirty: hasDirtyPreview,
    allowUnload: function (flag) { unloadAllowed = !!flag; },
    confirmDiscard: function (card, reason, opener) { return confirmDiscard(card, reason, opener); },
    takes: takes,
    createPane: function (el, closed, opts) {
      opts = opts || {};
      var header = mk("header", "file-preview-head"), name = mk("strong"), path = mk("span", "file-preview-path");
      var keep = mk("button", "btn", wsT("js.preview.keep")), exit = mk("button", "ibtn");
      keep.type = exit.type = "button";
      exit.innerHTML = cards.icon("x");
      exit.title = wsT("js.card.close");
      exit.setAttribute("aria-label", exit.title);
      header.appendChild(name); header.appendChild(path);
      (opts.leadingControls || []).forEach(function (control) { header.appendChild(control); });
      // Without renderActions the pane still carries the region-capture camera.
      var actionBar = mk("span", "d-exp-acts");
      actionBar.hidden = true;
      header.appendChild(actionBar);
      header.appendChild(keep); header.appendChild(exit);
      var body = mk("div", "file-preview-body"), current = null, destroyed = false;
      el.appendChild(header); el.appendChild(body);
      el.hidden = true;
      var view = {
        kind: KIND, _isPane: true, el: el, body: body, paint: function () {}, actions: function (items) {
          actionBar.textContent = "";
          items.forEach(function (action) {
            if (!opts.renderActions && !(action && action._pvRegionAction)) return;
            if (action && action.nodeType === 1) { actionBar.appendChild(action); return; }
            var button = mk("button", "ibtn"); button.type = "button";
            button.innerHTML = cards.icon(action.icon); button.title = action.title;
            button.setAttribute("aria-label", action.title);
            button.onclick = function () { action.run(view); };
            actionBar.appendChild(button);
          });
          actionBar.hidden = !actionBar.firstChild;
        },
        title: function (v) { name.textContent = v.name; path.textContent = v.sub; path.title = v.sub; },
        close: function () { pane.close(); }
      };
      if (typeof cards !== "undefined" && cards && cards.scrollTrack) cards.scrollTrack(view);
      var unbindWheel = bindPreviewHostWheel(el, view);
      var pane = {
        open: function (p, o) {
          if (!sessionActive || destroyed) return;
          if (panes.indexOf(pane) < 0) panes.push(pane);
          view._previewClosed = false;
          var carried = current && current.path === p && !o?.line && previewKeyNoLine(view.data) === previewKeyNoLine({path:p, root:o && o.root}) ? viewState(view) : null;
          current = { path: p, options: o || {} };
          var seed = resetPreviewScroll(view, { path: p, root: o && o.root, line: o && o.line });
          view.data = { path: p };
          if (o && o.root) view.data.root = o.root;
          if (o && o.line) view.data.line = o.line;
          restoreView(view, o && o.scrollTop != null ? o : carried || seed);
          if (o && o.zoom > 0) {
            view._previewZoomKey = previewKey(view.data);
            view._previewZoom = normPreviewZoom(o.zoom);
            view._previewZoomRaw = view._previewZoom;
          }
          view.mediaError = o && o.mediaError;
          if (o && o.answer) answers.set(view.data, o.answer);
          clearPreviewFrame(view);
          clearBody(view);
          el.hidden = false;
          load(view);
          if (opts.onOpen) opts.onOpen(current);
        },
        close: function (silent) {
          if (!current) return null;
          var previous = current, hadFocus = el.contains(doc.activeElement);
          previous = { path: previous.path, options: Object.assign({}, previous.options) };
          if (view._previewZoom > 0) previous.zoom = view._previewZoom;
          delete previous.options.answer;
          current = null;
          view._previewClosed = true;
          view.turn = (view.turn || 0) + 1;
          view.mediaError = null;
          view._previewZoom = null;
          view._previewZoomRaw = null;
          view._previewZoomKey = null;
          clearPreviewFrame(view);
          clearBody(view);
          el.hidden = true;
          if (closed && !silent) closed(hadFocus);
          if (opts.onClose) opts.onClose(previous, hadFocus, silent);
          return previous;
        },
        viewState: function () {
          if (!current) return undefined;
          var state = viewState(view);
          return state && Object.assign({ path: current.path, root: view.data.root || "", line: view.data.line }, state);
        },
        resumeView: function () { resumeView(view); },
        reload: function () {
          if (!sessionActive || destroyed || !current || view._previewClosed || !view.data || !view.data.path) return false;
          requestReload(view);
          return true;
        },
        current: function () { return current; },
        destroy: function () {
          if (destroyed) return;
          destroyed = true;
          pane.close(true);
          if (el && paneByEl.get(el) === pane) paneByEl.delete(el);
          var index = panes.indexOf(pane);
          if (index >= 0) panes.splice(index, 1);
          if (typeof cards !== "undefined" && cards && cards.scrollForget) cards.scrollForget(view);
          if (unbindWheel) unbindWheel();
          keep.removeEventListener("click", onKeep);
          exit.removeEventListener("click", onExit);
          el.removeEventListener("keydown", onKey);
          actionBar.textContent = "";
        }
      };
      if (el) paneByEl.set(el, pane);
      function onKeep() {
        var previous = pane.close();
        if (previous) window.WsPreview.open(previous.path, Object.assign({}, previous.options, previous.zoom ? { keep: true, zoom: previous.zoom } : { keep: true }));
      }
      function onExit() { pane.close(); }
      function onKey(e) {
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); pane.close(); }
      }
      keep.addEventListener("click", onKeep);
      exit.addEventListener("click", onExit);
      el.addEventListener("keydown", onKey);
      return pane;
    },
    state: function (path, o) {
      var data = { path: path, root: o && o.root, out: o && o.out };
      var card = findSessionPreview(data);
      return card ? state(card) : "";
    },
    prepareOpen: function (path, o) {
      if (!sessionActive) return Promise.resolve(false);
      var card = findSessionPreview(sessionPreviewData(path, o));
      if (!card || !isCardDirty(card._pvEdit)) return Promise.resolve(true);
      card.fold(false);
      card.show();
      return confirmDiscard(card, "reload");
    },
    open: function (path, o) {
      if (!sessionActive) return null;
      o = o || {};
      var data = sessionPreviewData(path, o);
      if (o.answer) answers.set(data, o.answer);
      var card = findSessionPreview(data);
      // quiet (an agent's open) leaves an edited preview's content alone and
      // never asks; show: false leaves the board as it stands.
      if (o.quiet && card && (isCardEditing(card) || (card._pvEdit && card._pvEdit.loadingSource))) {
        if (o.show !== false) { card.fold(false); card.show(); }
        return card;
      }
      function finishOpen(target) {
        if (!target) return null;
        if (o.zoom > 0) {
          target._previewZoomKey = previewKey(data);
          target._previewZoom = normPreviewZoom(o.zoom);
          target._previewZoomRaw = target._previewZoom;
        }
        changed(target);
        cards.relayout();
        target.mediaError = o.mediaError || null;
        if (o.show === false) return target;
        target.fold(false);
        target.show();
        return target;
      }
      if (card) {
        if (isCardDirty(card._pvEdit)) {
          var sameEpoch = sessionEpoch;
          confirmDiscard(card, "reload").then(function (ok) {
            if (!ok || !sessionActive || sameEpoch !== sessionEpoch || card._previewClosed) {
              answers.delete(data);
              return;
            }
            if (o.keep) promote(card);
            var seed = resetPreviewScroll(card, data);
            card.data = data;
            if (seed) restoreView(card, seed);
            card.save();
            if (card.preview && !isDocked(card)) card.bump(o.origin);
            load(card);
            finishOpen(card);
          });
          return card;
        }
        if (o.keep) promote(card);
        var seed = resetPreviewScroll(card, data);
        card.data = data;
        if (seed) restoreView(card, seed);
        card.save();
        if (card.preview && !isDocked(card)) card.bump(o.origin);
        load(card);
      } else if (!o.keep && (card = slots()[0])) {
        if (isCardDirty(card._pvEdit)) {
          var slotEpoch = sessionEpoch;
          confirmDiscard(card, "replace").then(function (ok) {
            if (!ok || !sessionActive || slotEpoch !== sessionEpoch || card._previewClosed) {
              answers.delete(data);
              return;
            }
            var seed = resetPreviewScroll(card, data);
            card.data = data;
            if (seed) restoreView(card, seed);
            card.bump(o.origin);
            load(card);
            finishOpen(card);
          });
          return card;
        }
        var seed = resetPreviewScroll(card, data);
        card.data = data;
        if (seed) restoreView(card, seed);
        card.bump(o.origin);
        load(card);
      } else {
        card = cards.open(KIND, data, undefined, o.origin);
        if (card) card.preview = !o.keep;
      }
      return finishOpen(card);
    }
  };
})();
