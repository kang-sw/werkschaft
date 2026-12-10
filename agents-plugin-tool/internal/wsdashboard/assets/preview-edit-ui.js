  function captureScrollRatio(el) {
    if (!el) return { top: 0, ratio: 0 };
    var top = el.scrollTop || 0, max = Math.max(0, (el.scrollHeight || 0) - (el.clientHeight || 0));
    return { top: top, ratio: max > 0 ? top / max : 0 };
  }
  function applyScrollRatio(el, snap) {
    if (!el || !snap) return;
    var max = Math.max(0, (el.scrollHeight || 0) - (el.clientHeight || 0));
    if (max <= 0) { el.scrollTop = 0; return; }
    el.scrollTop = snap.ratio > 0 ? Math.round(snap.ratio * max) : Math.min(snap.top || 0, max);
  }
  function clearEditTimers(st) {
    if (!st) return;
    if (st.savedTimer) { clearTimeout(st.savedTimer); st.savedTimer = 0; }
    if (st.footerTimer) { clearTimeout(st.footerTimer); st.footerTimer = 0; }
    if (st.eyeFlashTimer) { clearTimeout(st.eyeFlashTimer); st.eyeFlashTimer = 0; }
    if (st.eyePopTimer) { clearTimeout(st.eyePopTimer); st.eyePopTimer = 0; }
  }
  function unbindPopDoc(st) {
    if (st && st.unbindPopDoc) { st.unbindPopDoc(); st.unbindPopDoc = null; }
  }
  function hideEyePopover(st) {
    if (!st) return;
    if (st.eyePopTimer) { clearTimeout(st.eyePopTimer); st.eyePopTimer = 0; }
    unbindPopDoc(st);
    st.eyePopOpen = false;
    if (st.eyePop) st.eyePop.classList.remove("is-open");
  }
  function scheduleEyePopoverFade(st) {
    if (!st) return;
    if (st.eyePopTimer) clearTimeout(st.eyePopTimer);
    st.eyePopTimer = setTimeout(function () {
      st.eyePopTimer = 0;
      if (!st.eyePopHover && !st.eyePopFocus) hideEyePopover(st);
    }, 2500);
  }
  function positionEyePopover(st) {
    if (!st || !st.eyePop || !st.eyeBtn || !st.inner) return;
    var innerRect = st.inner.getBoundingClientRect ? st.inner.getBoundingClientRect() : null;
    var eyeRect = st.eyeBtn.getBoundingClientRect ? st.eyeBtn.getBoundingClientRect() : null;
    if (!innerRect || !eyeRect || !innerRect.width) return;
    var pop = st.eyePop;
    var popW = pop.offsetWidth || Math.min(280, Math.max(180, innerRect.width - 16));
    var eyeCenterX = (eyeRect.left + eyeRect.width / 2) - innerRect.left;
    var topPx = Math.round(eyeRect.bottom - innerRect.top + 6);
    var maxLeft = Math.max(8, innerRect.width - popW - 8);
    var leftPx = Math.round(Math.max(8, Math.min(eyeCenterX - popW / 2, maxLeft)));
    var caretPx = Math.round(Math.max(12, Math.min(eyeCenterX - leftPx - 4, popW - 20)));
    pop.style.top = topPx + "px";
    pop.style.left = leftPx + "px";
    pop.style.right = "auto";
    pop.style.setProperty("--pv-eye-caret", caretPx + "px");
  }
  function openEyePopover(st, customText, allowUnlock) {
    if (!st || !st.eyePop || !st.eyePopAct) return;
    var canUnlock = allowUnlock !== undefined ? !!allowUnlock : !!st.editable;
    st.eyePop.classList.toggle("is-readonly", !canUnlock);
    if (canUnlock) {
      st.eyePopAct.disabled = false;
      st.eyePopAct.textContent = customText || wsT("js.preview.edit.locked_pop");
    } else {
      st.eyePopAct.disabled = true;
      st.eyePopAct.textContent = customText || readonlyReasonText(st.readonlyReason);
    }
    st.eyePopOpen = true;
    st.eyePop.classList.add("is-open");
    positionEyePopover(st);
    unbindPopDoc(st);
    function onDocPointer(e) {
      if (!st.eyePopOpen) return;
      if (st.eyePop.contains(e.target) || (st.eyeBtn && st.eyeBtn.contains(e.target))) return;
      hideEyePopover(st);
    }
    function onDocKey(e) {
      if (e.key === "Escape" && st.eyePopOpen) hideEyePopover(st);
    }
    doc.addEventListener("pointerdown", onDocPointer, true);
    doc.addEventListener("keydown", onDocKey, true);
    st.unbindPopDoc = function () {
      doc.removeEventListener("pointerdown", onDocPointer, true);
      doc.removeEventListener("keydown", onDocKey, true);
    };
    scheduleEyePopoverFade(st);
  }
  function triggerLockedKeyFeedback(st) {
    if (!st || !st.eyeBtn || !st.showEye) return;
    if (st.eyeFlashTimer) { clearTimeout(st.eyeFlashTimer); st.eyeFlashTimer = 0; }
    var btn = st.eyeBtn;
    btn.classList.remove("is-denied-flash");
    void btn.offsetWidth;
    btn.classList.add("is-denied-flash");
    st.eyeFlashTimer = setTimeout(function () {
      st.eyeFlashTimer = 0;
      if (st.eyeBtn) st.eyeBtn.classList.remove("is-denied-flash");
    }, 920);
    openEyePopover(st);
  }
  function resolvePendingGuard(st, verdict) {
    if (!st) return;
    if (st.guard) {
      var g = st.guard;
      st.guard = null;
      if (typeof g.resolve === "function") g.resolve(!!verdict);
    }
    if (st.savePendingResolve) st.savePendingResolve(!!verdict);
    if (st.conflict && typeof st.conflict.pendingResolve === "function") {
      var fn = st.conflict.pendingResolve;
      st.conflict.pendingResolve = null;
      fn(!!verdict);
    }
  }
  function syncCardClasses(st) {
    if (!st || !st.card || !st.card.el || !st.card.el.classList) return;
    var cl = st.card.el.classList;
    cl.toggle("pv-is-view-only", !!(st.showEye && st.viewOnly));
    cl.toggle("pv-is-editing", !!(st.showEye && !st.viewOnly));
    cl.toggle("pv-is-dirty", isCardDirty(st));
    trackSync(st.card);
  }
  function syncBodyTabIndex(st) {
    if (!st || !st.card || !st.card.body) return;
    var body = st.card.body;
    if (st.showEye && st.viewOnly) {
      body.tabIndex = 0;
      body.setAttribute("data-pv-view-only", "1");
      body.setAttribute("aria-label", wsT("js.preview.edit.view_label", baseName(st.card.data && st.card.data.path || "")));
    } else if (!st.viewOnly && st.kind === "markdown" && st.mdMode === "preview") {
      body.tabIndex = 0;
      body.removeAttribute("data-pv-view-only");
      body.removeAttribute("aria-label");
    } else {
      body.removeAttribute("tabindex");
      body.removeAttribute("data-pv-view-only");
      body.removeAttribute("aria-label");
    }
  }
  function syncEditBarControls(st) {
    if (!st || !st.edBar) return;
    var editing = !st.viewOnly && st.sourceLoaded;
    st.edBar.hidden = !editing;
    if (!editing) return;
    var isMd = st.kind === "markdown";
    if (st.mdSeg) st.mdSeg.hidden = !isMd;
    if (st.edTag) st.edTag.hidden = isMd;
    if (isMd && st.mdEditBtn && st.mdPreviewBtn) {
      st.mdEditBtn.setAttribute("aria-pressed", String(st.mdMode === "edit"));
      st.mdPreviewBtn.setAttribute("aria-pressed", String(st.mdMode === "preview"));
    }
  }
  function syncHeaderState(st) {
    if (!st) return;
    var dirty = isCardDirty(st);
    syncCardClasses(st);
    if (st.eyeBtn) {
      if (!st.editable) {
        st.eyeBtn.disabled = true;
        st.eyeBtn.setAttribute("aria-pressed", "true");
        var roTip = readonlyReasonText(st.readonlyReason);
        st.eyeBtn.title = roTip;
        st.eyeBtn.setAttribute("aria-label", roTip);
      } else {
        st.eyeBtn.disabled = !!st.loadingSource;
        st.eyeBtn.setAttribute("aria-pressed", String(!!st.viewOnly));
        var tip = st.viewOnly ? wsT("js.preview.edit.eye.locked") : wsT("js.preview.edit.eye.unlocked");
        st.eyeBtn.title = tip;
        st.eyeBtn.setAttribute("aria-label", tip);
      }
    }
    if (st.statePill) {
      if (st.saving) {
        st.statePill.hidden = false;
        st.statePill.setAttribute("data-state", "saving");
        st.statePill.textContent = wsT("js.preview.edit.pill.saving");
      } else if (dirty) {
        st.statePill.hidden = false;
        st.statePill.setAttribute("data-state", "dirty");
        st.statePill.textContent = wsT("js.preview.edit.pill.dirty");
      } else if (st.justSaved) {
        st.statePill.hidden = false;
        st.statePill.setAttribute("data-state", "saved");
        st.statePill.textContent = wsT("js.preview.edit.pill.saved");
      } else {
        st.statePill.hidden = true;
        st.statePill.removeAttribute("data-state");
        st.statePill.textContent = "";
      }
    }
    syncEditBarControls(st);
    if (st.revertBtn) st.revertBtn.hidden = !dirty;
    if (st.saveBtn) st.saveBtn.disabled = !dirty || st.saving;
  }
  function syncFooter(st) {
    if (!st) return;
    if (st.footerTimer) { clearTimeout(st.footerTimer); st.footerTimer = 0; }
    if (!st.foot) return;
    var showFoot = !st.viewOnly && st.sourceLoaded;
    st.foot.hidden = !showFoot;
    if (!showFoot) return;
    var eolText = String(st.eol || "lf").toUpperCase();
    if (st.footEol && st.footEol.textContent !== eolText) st.footEol.textContent = eolText;
    var encText = st.hasBom ? "UTF-8 BOM" : "UTF-8";
    if (st.footEnc && st.footEnc.textContent !== encText) st.footEnc.textContent = encText;
    var metrics = textMetrics(st.draftText);
    var statsText = wsT("js.preview.edit.foot.stats", formatCount(metrics.lines), formatCount(metrics.bytes));
    if (st.footStats && st.footStats.textContent !== statsText) st.footStats.textContent = statsText;
    var hintText = wsT("js.preview.edit.foot.hint");
    if (st.footR && st.footR.textContent !== hintText) st.footR.textContent = hintText;
  }
  function scheduleFooterSync(st) {
    if (st.draftText.length <= 16384) { syncFooter(st); return; }
    if (st.footerTimer) clearTimeout(st.footerTimer);
    st.footerTimer = setTimeout(function () { syncFooter(st); }, 150);
  }
  function setSavedPillBriefly(st) {
    if (!st) return;
    if (st.savedTimer) clearTimeout(st.savedTimer);
    st.justSaved = true;
    syncHeaderState(st);
    st.savedTimer = setTimeout(function () {
      st.savedTimer = 0;
      st.justSaved = false;
      syncHeaderState(st);
    }, 2400);
  }
  function guardMessage(reason) {
    if (reason === "relock") return wsT("js.preview.edit.guard.relock");
    if (reason === "reload") return wsT("js.preview.edit.guard.reload");
    if (reason === "replace") return wsT("js.preview.edit.guard.replace");
    if (reason === "track") return wsT("js.preview.edit.guard.track");
    return wsT("js.preview.edit.guard.close");
  }
  function renderBanners(st) {
    if (!st || !st.bannerSlot) return;
    var slot = st.bannerSlot;
    slot.textContent = "";
    var hasAny = trackBanner(st, slot);

    if (st.guard) {
      hasAny = true;
      var g = st.guard;
      var box = mk("div", "pv-banner guard");
      box.setAttribute("role", "alert");
      box.setAttribute("data-pv-banner", "guard");

      var top = mk("div", "pv-banner-top");
      var ic = mk("span", "pv-banner-ic");
      ic.innerHTML = pvSvg("alert-triangle");
      var copy = mk("div", "pv-banner-copy");
      copy.appendChild(mk("div", "pv-banner-title", guardMessage(g.reason)));
      top.appendChild(ic);
      top.appendChild(copy);

      var acts = mk("div", "pv-banner-acts");
      var forTrack = g.reason === "track";
      var bSave = mk("button", forTrack ? "pv-bact ok" : "pv-bact primary", wsT(forTrack ? "js.preview.track.guard.save" : "js.preview.edit.guard.save"));
      bSave.type = "button";
      bSave.setAttribute("data-pv-guard", "save");
      bSave.disabled = !!st.saving;
      bSave.addEventListener("click", function () {
        if (!st.guard || st.saving) return;
        var resolveFn = st.guard.resolve;
        st.guard = null;
        renderBanners(st);
        saveDraft(st.card, { _pendingResolve: resolveFn });
      });

      var bDiscard = mk("button", "pv-bact danger", wsT(forTrack ? "js.preview.track.guard.discard" : "js.preview.edit.guard.discard"));
      bDiscard.type = "button";
      bDiscard.setAttribute("data-pv-guard", "discard");
      bDiscard.addEventListener("click", function () {
        st.draftText = st.baseText;
        st.error = null;
        if (st.conflict) {
          var pending = st.conflict.pendingResolve;
          st.conflict.pendingResolve = null;
          st.conflict = null;
          if (typeof pending === "function") pending(false);
        }
        if (st.editor) st.editor.value = st.draftText;
        syncHeaderState(st);
        syncFooter(st);
        var resolveFn = st.guard && st.guard.resolve;
        st.guard = null;
        renderBanners(st);
        if (typeof resolveFn === "function") resolveFn(true);
      });

      var bCancel = mk("button", "pv-bact pv-ghost", wsT("js.preview.edit.guard.cancel"));
      bCancel.type = "button";
      bCancel.setAttribute("data-pv-guard", "cancel");
      bCancel.addEventListener("click", function () {
        resolvePendingGuard(st, false);
        renderBanners(st);
      });

      acts.appendChild(bSave);
      acts.appendChild(bDiscard);
      acts.appendChild(bCancel);
      box.appendChild(top);
      box.appendChild(acts);
      slot.appendChild(box);
    }

    if (st.conflict) {
      hasAny = true;
      var c = st.conflict;
      var cbox = mk("div", "pv-banner conflict");
      cbox.setAttribute("role", "alert");
      cbox.setAttribute("data-pv-banner", "conflict");
      if (c.missing) cbox.setAttribute("data-pv-missing", "1");

      var ctop = mk("div", "pv-banner-top");
      var cic = mk("span", "pv-banner-ic");
      cic.innerHTML = pvSvg("alert-triangle");
      var ccopy = mk("div", "pv-banner-copy");
      if (c.missing) {
        ccopy.appendChild(mk("div", "pv-banner-title", wsT("js.preview.edit.conflict.missing_title")));
        ccopy.appendChild(mk("div", "pv-banner-meta", wsT("js.preview.edit.conflict.missing_meta")));
      } else {
        ccopy.appendChild(mk("div", "pv-banner-title", wsT("js.preview.edit.conflict.title")));
        ccopy.appendChild(mk("div", "pv-banner-meta", wsT("js.preview.edit.conflict.meta", shortSha(st.sha256), shortSha(c.sha256))));
      }
      ctop.appendChild(cic);
      ctop.appendChild(ccopy);

      var cacts = mk("div", "pv-banner-acts");
      var cReload = mk("button", "pv-bact primary", wsT("js.preview.edit.conflict.reload"));
      cReload.type = "button";
      cReload.setAttribute("data-pv-conflict", "reload");
      cReload.disabled = !!st.saving;
      cReload.addEventListener("click", function () {
        resolvePendingGuard(st, false);
        st.conflict = null;
        renderBanners(st);
        reloadSourceInPlace(st.card);
      });

      var cForce = mk("button", "pv-bact warn", wsT("js.preview.edit.conflict.force"));
      cForce.type = "button";
      cForce.setAttribute("data-pv-conflict", "force");
      cForce.disabled = !!st.saving;
      cForce.addEventListener("click", function () {
        if (st.saving) return;
        saveDraft(st.card, { force: true });
      });

      var cKeep = mk("button", "pv-bact pv-ghost", wsT("js.preview.edit.conflict.keep"));
      cKeep.type = "button";
      cKeep.setAttribute("data-pv-conflict", "keep");
      cKeep.addEventListener("click", function () {
        resolvePendingGuard(st, false);
        st.conflict = null;
        renderBanners(st);
        if (st.editor) st.editor.focus();
      });

      cacts.appendChild(cReload);
      cacts.appendChild(cForce);
      cacts.appendChild(cKeep);
      cbox.appendChild(ctop);
      cbox.appendChild(cacts);
      slot.appendChild(cbox);
    }

    if (st.error) {
      hasAny = true;
      var ebox = mk("div", "pv-banner error");
      ebox.setAttribute("role", "alert");
      ebox.setAttribute("data-pv-banner", "error");

      var etop = mk("div", "pv-banner-top");
      var eic = mk("span", "pv-banner-ic");
      eic.innerHTML = pvSvg("alert-triangle");
      var ecopy = mk("div", "pv-banner-copy");
      ecopy.appendChild(mk("div", "pv-banner-title", st.error.title || wsT("js.preview.edit.error.title")));
      if (st.error.detail) ecopy.appendChild(mk("div", "pv-banner-meta", st.error.detail));
      etop.appendChild(eic);
      etop.appendChild(ecopy);

      var eacts = mk("div", "pv-banner-acts");
      var eDismiss = mk("button", "pv-bact pv-ghost", wsT("js.preview.edit.guard.cancel"));
      eDismiss.type = "button";
      eDismiss.setAttribute("data-pv-error", "dismiss");
      eDismiss.addEventListener("click", function () {
        st.error = null;
        renderBanners(st);
      });
      eacts.appendChild(eDismiss);
      ebox.appendChild(etop);
      ebox.appendChild(eacts);
      slot.appendChild(ebox);
    }

    slot.hidden = !hasAny;
  }
  function ensureEditUI(card) {
    if (!card || card._isPane || !card.el || !card.body) return null;
    if (card._pvEdit) return card._pvEdit;
    var inner = directChild(card.el, "bc-in");
    var hd = inner && directChild(inner, "bc-hd");
    if (!inner || !hd) return null;

    var st = {
      card: card, inner: inner, hd: hd,
      showEye: false, editable: false, readonlyReason: "", kind: "",
      lastAnswer: null, needsPreviewRefresh: false,
      viewOnly: true, loadingSource: false, sourceLoaded: false,
      sourceSeq: 0, mdPreviewSeq: 0, editRev: 0, footerTimer: 0,
      baseText: "", draftText: "", sha256: "", mtimeNs: 0, size: 0,
      eol: "lf", hasBom: false, sourceRoot: "",
      mdMode: "edit", mdDraftHtml: "", mdDraftFor: null,
      saving: false, justSaved: false, savedTimer: 0,
      guard: null, conflict: null, error: null, savePendingResolve: null,
      eyePopOpen: false, eyePopHover: false, eyePopFocus: false,
      eyeFlashTimer: 0, eyePopTimer: 0,
      eyeBtn: null, statePill: null, edBar: null, mdSeg: null,
      mdEditBtn: null, mdPreviewBtn: null, edTag: null,
      revertBtn: null, saveBtn: null,
      eyePop: null, eyePopDot: null, eyePopAct: null, eyePopX: null,
      bannerSlot: null, foot: null, footL: null, footR: null,
      footEol: null, footEnc: null, footStats: null,
      editor: null, unbindCard: null, unbindPopDoc: null
    };

    var eyeBtn = mk("button", "ibtn pv-eye-btn");
    eyeBtn.type = "button";
    eyeBtn.setAttribute("data-pv-eye", "");
    eyeBtn.innerHTML = pvSvg("eye");
    eyeBtn.addEventListener("click", function (e) {
      e.stopPropagation();
      if (!st.editable || st.loadingSource) return;
      if (st.viewOnly) unlockEditing(card);
      else relockEditing(card);
    });
    st.eyeBtn = eyeBtn;

    var statePill = mk("span", "pv-state-pill");
    statePill.hidden = true;
    if (card.acts && card.acts.parentNode === hd) hd.insertBefore(statePill, card.acts);
    else hd.appendChild(statePill);
    st.statePill = statePill;

    var edBar = mk("div", "bc-edbar");
    edBar.hidden = true;
    var edL = mk("div", "bc-edbar-l");
    var mdSeg = mk("div", "pv-mode-seg");
    mdSeg.setAttribute("role", "group");
    mdSeg.setAttribute("aria-label", wsT("js.preview.edit.tab.group"));
    var mdEditBtn = mk("button", "", wsT("js.preview.edit.tab.edit"));
    mdEditBtn.type = "button";
    mdEditBtn.setAttribute("data-pv-md-mode", "edit");
    mdEditBtn.setAttribute("aria-pressed", "true");
    mdEditBtn.addEventListener("click", function () { setMarkdownMode(card, "edit"); });
    var mdPreviewBtn = mk("button", "", wsT("js.preview.edit.tab.preview"));
    mdPreviewBtn.type = "button";
    mdPreviewBtn.setAttribute("data-pv-md-mode", "preview");
    mdPreviewBtn.setAttribute("aria-pressed", "false");
    mdPreviewBtn.addEventListener("click", function () { setMarkdownMode(card, "preview"); });
    mdSeg.appendChild(mdEditBtn);
    mdSeg.appendChild(mdPreviewBtn);
    mdSeg.hidden = true;

    var edTag = mk("span", "pv-ed-tag");
    var edDot = mk("span", "pv-ed-dot");
    edDot.setAttribute("aria-hidden", "true");
    edTag.appendChild(edDot);
    edTag.appendChild(mk("span", "", wsT("js.preview.edit.badge")));
    edL.appendChild(mdSeg);
    edL.appendChild(edTag);

    var edR = mk("div", "bc-edbar-r");
    var revertBtn = mk("button", "pv-act-btn pv-ghost pv-revert-btn");
    revertBtn.type = "button";
    revertBtn.setAttribute("data-pv-act", "revert");
    revertBtn.innerHTML = pvSvg("rotate-ccw");
    revertBtn.appendChild(mk("span", "", wsT("js.preview.edit.revert")));
    revertBtn.title = wsT("js.preview.edit.revert.tip");
    revertBtn.hidden = true;
    revertBtn.addEventListener("click", function () { revertDraft(card); });

    var saveBtn = mk("button", "pv-act-btn primary pv-save-btn");
    saveBtn.type = "button";
    saveBtn.setAttribute("data-pv-act", "save");
    saveBtn.innerHTML = pvSvg("save");
    saveBtn.appendChild(mk("span", "", wsT("js.preview.edit.save")));
    saveBtn.appendChild(mk("kbd", "pv-kbd", "Ctrl+S"));
    saveBtn.title = wsT("js.preview.edit.save.tip");
    saveBtn.disabled = true;
    saveBtn.addEventListener("click", function () { saveDraft(card); });

    edR.appendChild(revertBtn);
    edR.appendChild(saveBtn);
    edBar.appendChild(edL);
    edBar.appendChild(edR);
    st.edBar = edBar;
    st.mdSeg = mdSeg;
    st.mdEditBtn = mdEditBtn;
    st.mdPreviewBtn = mdPreviewBtn;
    st.edTag = edTag;
    st.revertBtn = revertBtn;
    st.saveBtn = saveBtn;

    var eyePop = mk("div", "pv-eye-pop");
    eyePop.setAttribute("role", "status");
    eyePop.setAttribute("aria-live", "polite");
    var eyePopDot = mk("span", "pv-eye-pop-dot");
    eyePopDot.setAttribute("aria-hidden", "true");
    var eyePopAct = mk("button", "pv-eye-pop-act");
    eyePopAct.type = "button";
    eyePopAct.addEventListener("click", function () {
      if (st.editable && st.viewOnly) unlockEditing(card);
    });
    var eyePopX = mk("button", "pv-eye-pop-x");
    eyePopX.type = "button";
    eyePopX.title = wsT("js.card.close");
    eyePopX.setAttribute("aria-label", wsT("js.preview.edit.pop_dismiss"));
    eyePopX.innerHTML = pvSvg("x");
    eyePopX.addEventListener("click", function () { hideEyePopover(st); });
    eyePop.addEventListener("mouseenter", function () {
      st.eyePopHover = true;
      if (st.eyePopTimer) { clearTimeout(st.eyePopTimer); st.eyePopTimer = 0; }
    });
    eyePop.addEventListener("mouseleave", function () {
      st.eyePopHover = false;
      if (st.eyePopOpen && !st.eyePopFocus) scheduleEyePopoverFade(st);
    });
    eyePop.addEventListener("focusin", function () {
      st.eyePopFocus = true;
      if (st.eyePopTimer) { clearTimeout(st.eyePopTimer); st.eyePopTimer = 0; }
    });
    eyePop.addEventListener("focusout", function () {
      st.eyePopFocus = false;
      if (st.eyePopOpen && !st.eyePopHover) scheduleEyePopoverFade(st);
    });
    eyePop.appendChild(eyePopDot);
    eyePop.appendChild(eyePopAct);
    eyePop.appendChild(eyePopX);
    st.eyePop = eyePop;
    st.eyePopDot = eyePopDot;
    st.eyePopAct = eyePopAct;
    st.eyePopX = eyePopX;

    var bannerSlot = mk("div", "pv-banner-slot");
    bannerSlot.hidden = true;
    st.bannerSlot = bannerSlot;

    var foot = mk("div", "pv-foot");
    foot.hidden = true;
    var footL = mk("span", "pv-foot-l");
    var footEol = mk("span", "pv-eol-pill", "LF");
    var footEnc = mk("span", "pv-enc", "UTF-8");
    var footStats = mk("span", "pv-stats");
    footL.appendChild(footEol);
    footL.appendChild(footEnc);
    footL.appendChild(footStats);
    var footR = mk("span", "pv-foot-r");
    foot.appendChild(footL);
    foot.appendChild(footR);
    st.foot = foot;
    st.footL = footL;
    st.footR = footR;
    st.footEol = footEol;
    st.footEnc = footEnc;
    st.footStats = footStats;

    // Preserve .bc-hd and .bc-body as direct children of .bc-in.
    var afterHd = hd.nextSibling;
    inner.insertBefore(edBar, afterHd);
    inner.insertBefore(eyePop, afterHd);
    inner.insertBefore(bannerSlot, afterHd);
    inner.insertBefore(foot, card.body.nextSibling);

    function onBodyKeyDown(e) {
      if (!st.showEye || !st.viewOnly) return;
      if (e.target && e.target.closest && e.target.closest("button, a, input, textarea, select, [contenteditable]")) return;
      if (e.key === "Escape" && st.eyePopOpen) {
        e.preventDefault();
        hideEyePopover(st);
        return;
      }
      if (isEditAttemptKey(e)) {
        e.preventDefault();
        triggerLockedKeyFeedback(st);
      }
    }
    function onInnerKeyDown(e) {
      if (isSaveShortcut(e) && !st.viewOnly && st.sourceLoaded) {
        e.preventDefault();
        saveDraft(card);
      }
    }
    card.body.addEventListener("keydown", onBodyKeyDown);
    inner.addEventListener("keydown", onInnerKeyDown);
    st.unbindCard = function () {
      card.body.removeEventListener("keydown", onBodyKeyDown);
      inner.removeEventListener("keydown", onInnerKeyDown);
    };

    card._pvEdit = st;
    return st;
  }
  function destroyEditUI(card) {
    var st = card && card._pvEdit;
    if (!st) return;
    st.sourceSeq++;
    st.mdPreviewSeq++;
    clearEditTimers(st);
    hideEyePopover(st);
    resolvePendingGuard(st, false);
    if (st.unbindCard) { st.unbindCard(); st.unbindCard = null; }
    [st.statePill, st.edBar, st.eyePop, st.bannerSlot, st.foot].forEach(function (n) {
      if (n && n.parentNode) n.parentNode.removeChild(n);
    });
    if (card.el && card.el.classList) {
      card.el.classList.remove("pv-is-view-only", "pv-is-editing", "pv-is-dirty");
    }
    if (card.body && card.body.removeAttribute) {
      card.body.removeAttribute("tabindex");
      card.body.removeAttribute("data-pv-view-only");
      card.body.removeAttribute("aria-label");
    }
    st.editor = null;
    card._pvEdit = null;
  }
