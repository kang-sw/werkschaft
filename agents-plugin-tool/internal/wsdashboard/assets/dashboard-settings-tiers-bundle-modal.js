// Tier routing centered native <dialog> bundle editor modal.
// Keeps edits modal-local until Apply (one undoable host.edit), stages single
// saved-bundle renames for save-time inversion, and uses canonical badges and
// WsTierBundleOps for all pure transformations.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const Ops = window.WsTierBundleOps;
  const TB = window.WsTierBadges;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn, dispHarness = G.dispHarness;
  const RETIRED = "pi";

  function option(value, text) {
    const node = el("option", "", text);
    node.value = value;
    return node;
  }

  function retiredLabel() {
    return RETIRED + " (" + tr("js.settings.tier_routing.retired_pi") + ")";
  }

  function harnessTarget(name) {
    if (M.harnessTarget) return M.harnessTarget(name);
    const s = String(name || "").trim().toLowerCase();
    return s === RETIRED ? "werk" : s;
  }
  function disabledText(name) {
    return tr("js.settings.tier_routing.disabled.reference", dispHarness(harnessTarget(name) || name));
  }
  function disabledOptionLabel(name) {
    const base = name === RETIRED ? retiredLabel() : dispHarness(name);
    return base + " (" + tr("js.settings.tier_routing.disabled.tag") + ")";
  }
  function normalizeDisabled(names) {
    const out = [];
    (Array.isArray(names) ? names : []).forEach(function (item) {
      const name = String(item == null ? "" : item).trim().toLowerCase();
      if (name && out.indexOf(name) < 0) out.push(name);
    });
    return out;
  }
  function viewDisabled(view, name) {
    if (M.harnessDisabled) return Boolean(M.harnessDisabled(view, name));
    const list = view && Array.isArray(view.disabled_harnesses) ? normalizeDisabled(view.disabled_harnesses) : [];
    const target = harnessTarget(name);
    return !!target && list.some(function (item) { return harnessTarget(item) === target; });
  }

  function harnessBadge(harness) {
    const h = String(harness || ""), label = dispHarness(h);
    const hb = el("span", "hb sm");
    hb.dataset.h = h;
    hb.title = label;
    hb.setAttribute("aria-label", label);
    return hb;
  }

  const ICONS = {
    grip: "M6 4h.01M10 4h.01M6 8h.01M10 8h.01M6 12h.01M10 12h.01",
    copy: "M6 6h7v7H6zM3.5 10V3.5H10",
    paste: "M5.5 3.5h-2v10h9v-10h-2M6 2.5h4V5H6zM8 7.5v4M6 9.5l2 2 2-2",
    remove: "M4.5 4.5l7 7M11.5 4.5l-7 7",
    reset: "M2.4 8a5.6 5.6 0 1 0 5.6-5.6 6.07 6.07 0 0 0-4.2 1.7L2.4 5.3M2.4 2.4v3h3"
  };
  function iconBtn(cls, icon, title, handler) {
    const node = btn(cls, "", handler, title), svg = G.svgEl("svg"), path = G.svgEl("path");
    svg.setAttribute("viewBox", "0 0 16 16");
    svg.setAttribute("class", "bm-ico bm-ico-" + icon);
    svg.setAttribute("aria-hidden", "true");
    path.setAttribute("d", ICONS[icon]);
    svg.append(path);
    node.append(svg);
    return node;
  }

  function copyTierLeaf(raw) {
    if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
    const out = {};
    ["backend", "model", "effort", "provider"].forEach(function (key) {
      if (Object.prototype.hasOwnProperty.call(raw, key) && typeof raw[key] === "string") out[key] = raw[key];
    });
    return out;
  }
  // buildSlotControls edits `slot` in place and reports each change through
  // opts.onChange({ needsRebuild, slot, commit }). commit is false only while
  // the user is still typing a model; a pick or a finished edit reports true.
  function buildSlotControls(slot, opts) {
    opts = opts || {};
    const cb = window.WsSettingsCombobox;
    const size = opts.size || "";
    const readOnly = Boolean(opts.readOnly);
    const busy = Boolean(opts.busy);
    const inactive = readOnly || busy;
    const view = opts.view || (opts.host && opts.host.S && opts.host.S.view) || null;
    const disabled = typeof opts.isHarnessDisabled === "function"
      ? opts.isHarnessDisabled
      : function (h) { return viewDisabled(view, h); };
    const hasWerkCol = opts.hasWerkCol !== undefined ? Boolean(opts.hasWerkCol) : slot.harness === "werk";
    const sizeSuffix = size ? " " + M.sh(size) : "";
    let providerExplicit = Boolean(opts.providerExplicit);

    const harnessSel = el("select", "sel mono tr-bundle-harness");
    const providerSel = el("select", "sel mono tr-bundle-provider");
    const effortSel = el("select", "sel mono tr-bundle-effort");
    const modelInput = el("input", "inp mono tr-bundle-model");

    harnessSel.setAttribute("aria-label", tr("js.settings.tier_routing.harness") + sizeSuffix);
    providerSel.setAttribute("aria-label", tr("js.settings.tier_routing.provider") + sizeSuffix);
    modelInput.setAttribute("aria-label", tr("js.settings.tier_routing.model") + sizeSuffix);
    effortSel.setAttribute("aria-label", tr("js.settings.tier_routing.effort") + sizeSuffix);

    [harnessSel, providerSel, effortSel, modelInput].forEach(function (control) {
      control.disabled = inactive;
    });
    // Harness Mode locks each slot's harness selector to the built-in
    // harness identity; model/effort (and werk provider) stay editable.
    if (opts.lockHarness) {
      harnessSel.disabled = true;
      harnessSel.classList.add("locked");
      harnessSel.dataset.harnessLocked = slot.harness || "";
      harnessSel.title = G.text("js.settings.tier_routing.harness.locked", "Built-in harness — identity locked");
    }

    const harnesses = M.PALETTE.filter(function (h) { return !disabled(h); });
    if (!slot.harness) harnessSel.append(option("", "—"));
    if (slot.harness && harnesses.indexOf(slot.harness) < 0) harnesses.push(slot.harness);
    harnesses.forEach(function (h) {
      const off = disabled(h);
      const opt = option(h, off ? disabledOptionLabel(h) : (h === RETIRED ? retiredLabel() : dispHarness(h)));
      if (off) {
        opt.disabled = true;
        opt.dataset.tierDisabled = harnessTarget(h) || h;
        opt.title = disabledText(h);
      }
      harnessSel.append(opt);
    });
    harnessSel.value = slot.harness || "";
    slot.harness = harnessSel.value;

    modelInput.value = harnessSel.value === "werk" && cb
      ? cb.modelKey(slot.model || "", slot.provider || "")
      : (slot.model || "");
    modelInput.placeholder = tr("js.settings.tier_routing.modal.model_placeholder");

    function fillChoices(select, values, selected, defaultLabel) {
      select.replaceChildren(option("", defaultLabel));
      Array.from(new Set(values.filter(Boolean).concat(selected ? [selected] : []))).forEach(function (val) {
        select.append(option(val, val));
      });
      select.value = selected || "";
    }

    function syncChoices(providerValue, effortValue) {
      providerSel.hidden = harnessSel.value !== "werk";
      fillChoices(providerSel, cb ? cb.providerOptions("werk") : [], providerValue, tr("js.settings.tier_routing.provider.default"));
      const effortValues = cb
        ? cb.effortOptions(harnessSel.value, modelInput.value.trim(), providerSel.value).map(function (v) { return v.id; })
        : [];
      fillChoices(effortSel, effortValues, effortValue, "—");
    }

    syncChoices(slot.provider || "", slot.effort || "");

    let unsubscribeChoices = null;
    if (!inactive) {
      let seenConnected = false;
      const anchorConnected = function () {
        // harnessSel is intentionally not mounted in Harness Mode, so follow
        // any mounted control instead to keep choices synced on the row.
        return harnessSel.isConnected || modelInput.isConnected || providerSel.isConnected || effortSel.isConnected;
      };
      unsubscribeChoices = cb.subscribe(function () {
        if (anchorConnected()) syncChoices(providerSel.value, effortSel.value);
      }, function () {
        if (anchorConnected()) seenConnected = true;
        return seenConnected && !anchorConnected();
      });
      cb.loadChoices();
    }

    // The modal and inspector both replace their controls during editing.
    function dispose() {
      if (unsubscribeChoices) unsubscribeChoices();
      unsubscribeChoices = null;
      if (modelCtl) modelCtl.dispose();
    }

    function emitChange(needsRebuild, commit, detail) {
      if (typeof opts.onChange === "function") {
        opts.onChange(Object.assign({ needsRebuild: Boolean(needsRebuild), slot: slot, commit: commit !== false }, detail || {}));
      }
    }

    function syncFromModelInput(commit) {
      if (inactive) return;
      const typed = modelInput.value.trim();
      let detail = null;
      if (harnessSel.value === "werk" && cb) {
        const picked = cb.modelSelection(typed, providerSel.value);
        slot.model = picked.model;
        if (providerExplicit) {
          slot.provider = providerSel.value;
          syncChoices(slot.provider, effortSel.value);
        } else {
          slot.provider = picked.provider;
          syncChoices(picked.provider, effortSel.value);
        }
      } else {
        slot.model = typed;
        slot.provider = "";
        syncChoices("", effortSel.value);
      }
      slot.effort = effortSel.value;
      emitChange(false, commit, detail);
    }

    modelInput.addEventListener("input", function () { syncFromModelInput(false); });
    modelInput.addEventListener("change", function () { syncFromModelInput(true); });

    // Parse a typed provider before the picker filters this input event.
    const modelCtl = !inactive ? cb.attach(modelInput, {
      popupMinWidth: opts.popupMinWidth,
      modelHarness: function () { return harnessSel.value; },
      modelProvider: function () { return providerSel.value; }
    }) : null;

    effortSel.addEventListener("change", function () {
      if (inactive) return;
      slot.effort = effortSel.value;
      emitChange(false);
    });

    providerSel.addEventListener("change", function () {
      if (inactive) return;
      providerExplicit = true;
      const nextProv = providerSel.value;
      if (cb && modelInput.value.trim()) {
        const parsed = cb.modelSelection(modelInput.value.trim(), "");
        modelInput.value = cb.modelKey(parsed.model, nextProv);
        slot.model = parsed.model;
      }
      slot.provider = nextProv;
      syncChoices(nextProv, effortSel.value);
      slot.effort = effortSel.value;
      if (modelCtl) modelCtl.refresh();
      emitChange(false, true, { providerIntent: true });
    });

    let prevHarness = harnessSel.value;
    harnessSel.addEventListener("change", function () {
      if (inactive) return;
      if (harnessSel.value !== prevHarness && disabled(harnessSel.value)) {
        harnessSel.value = prevHarness;
        return;
      }
      const prevWasWerk = prevHarness === "werk";
      const nowIsWerk = harnessSel.value === "werk";
      prevHarness = harnessSel.value;
      slot.harness = harnessSel.value;
      slot.provider = "";
      slot.model = "";
      slot.effort = "";
      providerExplicit = false;
      modelInput.value = "";
      syncChoices("", "");
      if (modelCtl) modelCtl.refresh();
      emitChange(prevWasWerk !== nowIsWerk, true, { resetProviderIntent: true });
    });

    let providerWrap = null;
    if (hasWerkCol) {
      if (harnessSel.value === "werk") {
        providerWrap = providerSel;
      } else {
        providerWrap = el("span", "bm-provider-na", "—");
        providerWrap.title = tr("js.settings.tier_routing.modal.provider_werk_only");
      }
    }

    const modelWrap = el("div", "bm-model-wrap");
    const rowErr = el("div", "bm-row-err");
    rowErr.hidden = true;
    modelWrap.append(modelCtl ? modelCtl.node : modelInput, rowErr);

    return {
      harnessSel: harnessSel,
      providerSel: providerSel,
      providerWrap: providerWrap,
      modelInput: modelInput,
      modelCtl: modelCtl,
      modelWrap: modelWrap,
      effortSel: effortSel,
      dispose: dispose
    };
  }

  function create(host) {
    let dialog = null;
    let titleWrap = null, modeSeg = null, closeBtn = null, confirmBanner = null, bodyEl = null, footEl = null, liveEl = null;
    let state = null;
    let policyNames = null;
    let holdCtrl = null;
    // Row clipboard { slot, badge }: lives while the dialog is open.
    let clip = null;
    // Active row drag, and whether its trailing click on the backdrop is ignored.
    let drag = null, swallowClick = false;
    const dragOwner = {};
    // dispose callbacks of the row controls on screen; run whenever the rows are
    // rebuilt and when the modal closes, so no global hook outlives its row.
    let rowDisposers = [];
    // Monotonic request fence: a completion from an older modal/draft must not
    // repaint a later selection or a disposed host.
    let requestSeq = 0;

    function disposeRows() {
      const list = rowDisposers;
      rowDisposers = [];
      list.forEach(function (fn) { fn(); });
    }

    function policyList() {
      if (policyNames !== null) return policyNames;
      const view = host.S && host.S.view;
      return view && Array.isArray(view.disabled_harnesses) ? normalizeDisabled(view.disabled_harnesses) : null;
    }
    function modalHarnessDisabled(name) {
      const target = harnessTarget(name);
      if (!target) return false;
      const list = policyList();
      if (list !== null) return list.some(function (item) { return harnessTarget(item) === target; });
      return viewDisabled(host.S && host.S.view, name);
    }
    function syncChoicePolicy() {
      const cb = window.WsSettingsCombobox;
      if (!cb || typeof cb.setDisabledHarnesses !== "function") return;
      const list = policyList();
      if (list !== null) cb.setDisabledHarnesses(list);
    }

    function seedHarness() {
      const view = host.S.view;
      const palette = M.PALETTE.filter(function (h) { return !modalHarnessDisabled(h); });
      const offered = view && Array.isArray(view.harnesses) ? view.harnesses : [];
      const pick = offered.find(function (h) { return palette.indexOf(h) >= 0; });
      return pick || palette[0] || "";
    }

    const accountDocs = [];
    try {
      if (window.parent && window.parent !== window && window.parent.document) accountDocs.push(window.parent.document);
    } catch (error) { /* cross-origin parent: fall back to this document */ }
    if (typeof document !== "undefined" && document && accountDocs.indexOf(document) < 0) accountDocs.push(document);
    function onAccountChanged(event) {
      const detail = event && event.detail;
      if (!detail || !Array.isArray(detail.disabled_harnesses)) return;
      policyNames = normalizeDisabled(detail.disabled_harnesses);
      if (!state || !dialog || !dialog.open) return;
      syncChoicePolicy();
      renderBody();
      updateLiveFeedback();
    }
    accountDocs.forEach(function (doc) {
      if (doc && typeof doc.addEventListener === "function") doc.addEventListener("ws-account-changed", onAccountChanged);
    });

    function nodeNames() {
      const view = host.S.view;
      return view && Array.isArray(view.nodes) ? view.nodes.map(function (n) { return n.name; }) : [];
    }

    function currentBundleNames() {
      const s = host.S.scopes && host.S.scopes.global;
      if (s && s.cur && typeof s.cur === "object") return Object.keys(s.cur.bundles || {});
      if (s && s.cur === null && s.saved) return [];
      const list = (host.S.view && (host.S.view.global_bundles || host.S.view.bundles)) || [];
      return list.map(function (b) { return b.name; });
    }

    function savedBundleNames() {
      const s = host.S.scopes && host.S.scopes.global;
      if (s && s.saved && s.saved.bundles) return Object.keys(s.saved.bundles);
      return [];
    }

    function isNameTaken(candidate) {
      const c = String(candidate || "").trim();
      if (!c) return true;
      if ((M.RESERVED_TIERS || []).some(function (t) { return String(t).toLowerCase() === c.toLowerCase(); })) return true;
      if (nodeNames().indexOf(c) >= 0) return true;
      if (currentBundleNames().indexOf(c) >= 0) return true;
      const pr = host.S.scopes && host.S.scopes.global ? host.S.scopes.global.pendingRename : null;
      if (pr && pr.from === c) return true;
      return false;
    }

    function validationCtx() {
      return {
        reservedTiers: M.RESERVED_TIERS,
        nodeNames: nodeNames(),
        bundleNames: currentBundleNames(),
        savedBundleNames: savedBundleNames(),
        pendingRename: host.S.scopes && host.S.scopes.global ? host.S.scopes.global.pendingRename : null
      };
    }

    function nameErrorMessage(code, draftName) {
      const nm = String(draftName || "").trim();
      if (code === "empty") return tr("js.settings.tier_routing.modal.name_required");
      if (code === "slug") return tr("js.settings.tier_routing.name.hint");
      if (code === "reserved") return tr("js.settings.tier_routing.name_reserved", nm);
      if (code === "reserved_prefix") {
        return G.text("js.settings.tier_routing.modal.name_reserved_prefix", "Names starting with {0} are reserved. Pick another name.",
          (window.WsTierPins && window.WsTierPins.PIN_PREFIX) || "ws-pin-");
      }
      if (code === "taken_node" || code === "taken_bundle") return tr("js.settings.tier_routing.name_taken", nm);
      if (code === "pending_rename_from_taken") return tr("js.settings.tier_routing.modal.pending_rename_from_taken", nm);
      if (code === "pending_rename_conflict") return tr("js.settings.tier_routing.modal.pending_rename_conflict");
      return "";
    }

    function slotErrorMessage(code) {
      if (code === "missing_harness") return tr("js.settings.tier_routing.modal.harness_required");
      if (code === "missing_model") return tr("js.settings.tier_routing.bundle.model_required");
      return "";
    }

    function generalErrorMessage(code) {
      if (code === "no_slots") return tr("js.settings.tier_routing.modal.no_slots");
      return "";
    }

    function validateState() {
      if (!state) return { ok: false, nameErrorCode: "", generalErrorCode: "", slotErrors: {} };
      if (state.harnessMode) {
        // Harness slots may legitimately stay unset (builtin default carries
        // them); the daemon validates the saved agents.tier values.
        const tbOk = !(TB && TB.editorOk && !TB.editorOk(state));
        return { ok: tbOk, nameErrorCode: "", generalErrorCode: "", slotErrors: {} };
      }
      const v = Ops.validate(state, validationCtx());
      if (TB && !TB.editorOk(state)) v.ok = false;
      return v;
    }

    function destroyHold() {
      if (holdCtrl) {
        holdCtrl.destroy();
        holdCtrl = null;
      }
    }

    function closeBadgePopover(restoreFocus) {
      return Boolean(TB && TB.closePopover && TB.closePopover(state, restoreFocus));
    }

    // ---- tier row operations: slot and badge always travel together
    function announce(message) {
      if (liveEl) liveEl.textContent = message;
    }

    function redrawRows(flash, focusSize, focusSelector) {
      state.flashSizes = {};
      flash.forEach(function (size) { state.flashSizes[size] = true; });
      renderBody();
      updateLiveFeedback();
      const target = bodyEl.querySelector('[data-editor-row="' + focusSize + '"] ' + focusSelector);
      if (target) target.focus();
    }

    function copyRow(size) {
      const badge = state.tierBadges && state.tierBadges[size];
      clip = { slot: Ops.cleanSlot(state.slots[size]), badge: badge ? Object.assign({}, badge) : null };
      bodyEl.querySelectorAll(".bm-row-paste").forEach(function (node) { node.disabled = false; });
      announce(G.text("js.settings.tier_routing.modal.row_copied", "Copied {0}.", M.sh(size)));
    }

    function pasteRow(size) {
      if (!clip) return;
      state.slots[size] = Ops.cleanSlot(clip.slot);
      if (TB && TB.clearTierSlot) TB.clearTierSlot(state, size);
      if (clip.badge && state.tierBadges) state.tierBadges[size] = Object.assign({}, clip.badge);
      redrawRows([size], size, ".bm-row-paste");
      announce(G.text("js.settings.tier_routing.modal.row_pasted", "Pasted into {0}.", M.sh(size)));
    }

    function removeRow(size) {
      state.slots = Ops.clear(state.slots, size);
      if (TB && TB.clearTierSlot) TB.clearTierSlot(state, size);
      redrawRows([], size, ".bm-assign-btn");
    }

    function moveRow(from, to) {
      const a = M.SIZES.indexOf(from), b = M.SIZES.indexOf(to);
      if (a < 0 || b < 0 || a === b) return;
      state.slots = Ops.insert(state.slots, from, to);
      if (state.tierBadges) state.tierBadges = Ops.permute(state.tierBadges, from, to);
      redrawRows(M.SIZES.slice(Math.min(a, b), Math.max(a, b) + 1), to, ".bm-drag-handle");
      announce(G.text("js.settings.tier_routing.modal.row_moved", "Moved {0} to {1}.", M.sh(from), M.sh(to)));
    }

    // ---- row drag: the pointer picks a gap between rows, never a row to swap
    // with. Row positions are read once per drag (the body cannot scroll while
    // dragging), so a move only compares numbers and places the marker.
    function measureDrag() {
      if (!drag) return;
      const gridTop = drag.grid.getBoundingClientRect().top;
      drag.rows = drag.els.map(function (node) {
        const r = node.getBoundingClientRect();
        return { from: r.top - gridTop, to: r.bottom - gridTop };
      });
      drag.gridTop = gridTop;
    }

    function dragGap() {
      const y = drag.y - drag.gridTop;
      return drag.rows.filter(function (r) { return y > (r.from + r.to) / 2; }).length;
    }

    function paintMarker() {
      if (!drag || !drag.on || !drag.rows) return;
      const gap = dragGap(), last = drag.rows.length;
      if (gap === drag.gap) return;
      drag.gap = gap;
      drag.marker.hidden = gap === drag.index || gap === drag.index + 1;
      drag.marker.style.top = Math.round(gap < last ? drag.rows[gap].from - 4 : drag.rows[last - 1].to + 1) + "px";
    }

    function onDragMove(e) {
      if (!drag || e.pointerId !== drag.pointerId) return;
      drag.y = e.clientY;
      if (!drag.on && Math.abs(drag.y - drag.startY) < 4) return;
      const phased = typeof window.wsReadPhase === "function" && typeof window.wsWritePhase === "function";
      if (!drag.rows) {
        if (phased) window.wsReadPhase(measureDrag, { owner: dragOwner, key: "rows" });
        else measureDrag();
      }
      if (!drag.on) {
        drag.on = true;
        drag.marker = el("div", "bm-drop-marker");
        drag.marker.hidden = true;
        drag.grid.append(drag.marker);
        drag.els[drag.index].classList.add("is-dragging");
        dialog.classList.add("is-row-dragging");
      }
      if (phased) window.wsWritePhase(paintMarker, { owner: dragOwner, key: "marker" });
      else paintMarker();
    }

    // The release only records where the pointer ended, and the drop is finished
    // in the write phase. When a quick flick ended before the first measure ran,
    // the read queues that write itself: a flush that runs out of read budget
    // still runs its queued writes, so a write queued here could come first. A
    // modal close or an Escape in between ends the drag, so neither does anything.
    function finishDrop(d) {
      if (drag !== d) return;
      const gap = dragGap(), index = d.index;
      endDrag();
      moveRow(M.SIZES[index], M.SIZES[gap > index ? gap - 1 : gap]);
    }

    function onDragUp(e) {
      if (!drag || e.pointerId !== drag.pointerId) return;
      if (!drag.on) {
        endDrag();
        return;
      }
      const d = drag;
      d.y = e.clientY;
      // The click that follows this release must not close the dialog.
      swallowClick = true;
      window.removeEventListener("pointermove", onDragMove);
      window.removeEventListener("pointerup", onDragUp);
      window.removeEventListener("pointercancel", onDragCancel);
      if (typeof window.wsReadPhase === "function" && typeof window.wsWritePhase === "function") {
        const drop = function () { window.wsWritePhase(function () { finishDrop(d); }, { owner: dragOwner, key: "drop" }); };
        if (d.rows) drop();
        else window.wsReadPhase(function () {
          if (drag !== d) return;
          measureDrag();
          drop();
        }, { owner: dragOwner, key: "rows" });
      } else {
        if (!d.rows) measureDrag();
        finishDrop(d);
      }
    }

    function onDragCancel(e) {
      if (drag && e.pointerId === drag.pointerId) cancelDrag();
    }

    function endDrag() {
      const d = drag;
      if (!d) return;
      drag = null;
      window.removeEventListener("pointermove", onDragMove);
      window.removeEventListener("pointerup", onDragUp);
      window.removeEventListener("pointercancel", onDragCancel);
      if (!d.on) return;
      swallowClick = true;
      d.marker.remove();
      d.els[d.index].classList.remove("is-dragging");
      dialog.classList.remove("is-row-dragging");
    }

    function cancelDrag() {
      if (!drag) return false;
      const moved = drag.on;
      endDrag();
      if (moved) announce(G.text("js.settings.tier_routing.modal.move_cancelled", "Move cancelled."));
      return true;
    }

    function dragHandle(size) {
      const index = M.SIZES.indexOf(size);
      const handle = iconBtn("bm-drag-handle", "grip",
        G.text("js.settings.tier_routing.modal.move_handle", "Move {0}: drag, or press the arrow keys", M.sh(size)));
      handle.setAttribute("aria-keyshortcuts", "ArrowUp ArrowDown Home End");
      handle.addEventListener("pointerdown", function (e) {
        if (e.button !== 0 || drag) return;
        drag = {
          pointerId: e.pointerId, index: index, startY: e.clientY, y: e.clientY, on: false, gap: -1,
          grid: bodyEl.querySelector(".bm-grid"), els: Array.from(bodyEl.querySelectorAll(".bm-grid-row")),
          rows: null, gridTop: 0, marker: null
        };
        window.addEventListener("pointermove", onDragMove);
        window.addEventListener("pointerup", onDragUp);
        window.addEventListener("pointercancel", onDragCancel);
        if (typeof handle.setPointerCapture === "function") {
          try { handle.setPointerCapture(e.pointerId); } catch (_) { /* window listeners still follow the pointer */ }
        }
      });
      handle.addEventListener("keydown", function (e) {
        if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
        const last = M.SIZES.length - 1;
        const to = { ArrowUp: Math.max(0, index - 1), ArrowDown: Math.min(last, index + 1), Home: 0, End: last }[e.key];
        if (to === undefined) return;
        e.preventDefault();
        if (!drag) moveRow(size, M.SIZES[to]);
      });
      return handle;
    }

    function rowActions(size, configured) {
      const acts = el("div", "bm-row-actions"), sh = M.sh(size);
      if (state.readOnly) return acts;
      const copy = iconBtn("bm-ibtn bm-row-copy", "copy", G.text("js.settings.tier_routing.modal.copy_row", "Copy the {0} row", sh), function () { copyRow(size); });
      const paste = iconBtn("bm-ibtn bm-row-paste", "paste", G.text("js.settings.tier_routing.modal.paste_row", "Paste into {0}", sh), function () { pasteRow(size); });
      const remove = iconBtn("bm-ibtn bm-row-remove danger-ico", "remove", tr("js.settings.tier_routing.matrix.reset", sh), function () { removeRow(size); });
      copy.disabled = remove.disabled = !configured;
      paste.disabled = !clip;
      acts.append(copy, paste, remove);
      return acts;
    }

    // Escape closes one layer at a time, innermost first.
    function handleEscapeStep(e) {
      if (state && state.harnessMode && state.harnessPending) {
        if (e) { e.preventDefault(); e.stopPropagation(); }
        return;
      }
      const cb = window.WsSettingsCombobox;
      if (cancelDrag() || (cb && cb.closeActive && cb.closeActive()) || closeBadgePopover(true)) {
        if (e) { e.preventDefault(); e.stopPropagation(); }
        return;
      }
      if (state && !state.isNew && state.renamingInline) {
        if (e) { e.preventDefault(); e.stopPropagation(); }
        state.draftName = state.originalName;
        state.renamingInline = false;
        renderHeader();
        updateLiveFeedback();
        return;
      }
      if (e) { e.preventDefault(); e.stopPropagation(); }
      close();
    }

    function ensureDialog() {
      if (dialog && dialog.parentNode === host.root) return dialog;
      dialog = el("dialog", "bm-dialog");
      dialog.setAttribute("aria-modal", "true");

      const hd = el("header", "bm-modal-hd");
      titleWrap = el("div", "bm-modal-title-wrap");
      const hdRight = el("div", "bm-modal-hd-right");
      modeSeg = el("div", "seg bm-mode-seg");
      modeSeg.setAttribute("role", "group");
      modeSeg.setAttribute("aria-label", tr("js.settings.tier_routing.modal.mode"));
      closeBtn = btn("x bm-modal-close", "×", function () { close(); }, tr("js.settings.tier_routing.insp.close"));
      hdRight.append(modeSeg, closeBtn);
      hd.append(titleWrap, hdRight);

      confirmBanner = el("div", "bm-inline-confirm");
      confirmBanner.hidden = true;
      bodyEl = el("div", "bm-modal-body");
      footEl = el("footer", "bm-modal-foot");
      // Outside bodyEl, so an announcement survives the row redraw it reports.
      liveEl = el("div", "bm-live");
      liveEl.setAttribute("role", "status");
      liveEl.setAttribute("aria-live", "polite");

      dialog.append(hd, confirmBanner, bodyEl, footEl, liveEl);

      dialog.addEventListener("keydown", function (e) {
        if (!state || e.key !== "Escape" || e.isComposing) return;
        handleEscapeStep(e);
      }, true);
      dialog.addEventListener("cancel", function (e) {
        e.preventDefault();
        handleEscapeStep(null);
      });
      // A row dropped over the backdrop ends in a click on the dialog itself.
      dialog.addEventListener("pointerdown", function () { swallowClick = false; }, true);
      dialog.addEventListener("click", function (e) {
        if (e.target === dialog && !swallowClick) {
          if (state && state.harnessMode && state.harnessPending) return;
          close();
        }
      });

      host.root.append(dialog);
      return dialog;
    }

    function renderSinglePreviewBar() {
      const bar = bodyEl && bodyEl.querySelector(".bm-single-preview");
      if (!state || !bar || state.mode !== "single") return;
      bar.replaceChildren();

      const slot = state.single || Ops.cleanSlot({});
      const v = validateState();
      const errMsg = slotErrorMessage(v.slotErrors["*"]);

      const left = el("div", "bm-single-preview-left");
      left.append(
        el("span", "bm-single-tiers-lbl", tr("js.settings.tier_routing.modal.single_preview_tiers")),
        el("span", "bm-single-arrow", "→"),
        TB ? TB.decorateModal(harnessBadge(slot.harness), host, state, slot.harness) : harnessBadge(slot.harness)
      );
      if (errMsg) {
        left.append(el("span", "bm-single-model dim", tr("js.settings.tier_routing.matrix.unset_model")));
      } else {
        left.append(el("span", "bm-single-model", slot.model));
        if (slot.provider) left.append(el("span", "bm-single-meta", slot.provider));
        if (slot.effort) left.append(el("span", "tag", slot.effort));
      }
      bar.append(left);
      bar.append(el("span", "tag " + (errMsg ? "bm-preview-err" : "bm-preview-ok"), errMsg || tr("js.settings.tier_routing.modal.row_ready")));
    }

    function updateLiveFeedback() {
      if (!state || !dialog) return;
      const v = validateState();
      const nameErr = nameErrorMessage(v.nameErrorCode, state.draftName);
      const saveErr = state.harnessMode ? String(state.saveError || "") : "";
      const generalErr = saveErr || generalErrorMessage(v.generalErrorCode);

      const applyBtn = footEl && footEl.querySelector(".bm-apply-btn");
      if (applyBtn) {
        const harnessBusy = Boolean(state.harnessMode && state.harnessPending);
        const harnessUnsupported = Boolean(state.harnessMode && state.harnessUnsupported);
        applyBtn.disabled = !v.ok || harnessBusy || harnessUnsupported;
        const firstSlotErr = Object.keys(v.slotErrors).length ? slotErrorMessage(v.slotErrors[Object.keys(v.slotErrors)[0]]) : "";
        const badgeErr = TB && TB.firstError ? TB.firstError(state) : "";
        applyBtn.title = harnessUnsupported ? tr("js.settings.error.upgrade_required") : v.ok ? "" : (nameErr || generalErr || firstSlotErr || badgeErr);
      }
      const cancelBtn = footEl && footEl.querySelector(".bm-cancel-btn");
      if (cancelBtn) cancelBtn.disabled = Boolean(state.harnessMode && state.harnessPending);
      if (closeBtn) closeBtn.disabled = Boolean(state.harnessMode && state.harnessPending);
      if (dialog) {
        const busy = Boolean(state.harnessMode && state.harnessPending);
        dialog.setAttribute("aria-busy", busy ? "true" : "false");
        dialog.classList.toggle("is-busy", busy);
      }

      const nameErrEl = titleWrap && titleWrap.querySelector(".bm-name-err");
      if (nameErrEl) {
        nameErrEl.textContent = nameErr;
        nameErrEl.hidden = !nameErr;
      }
      const nameInp = titleWrap && titleWrap.querySelector(".bm-name-input");
      if (nameInp) nameInp.classList.toggle("is-invalid", Boolean(nameErr));

      const globalErrEl = bodyEl && bodyEl.querySelector(".bm-global-err");
      if (globalErrEl) {
        globalErrEl.textContent = generalErr;
        globalErrEl.hidden = !generalErr;
      }

      if (state.harnessMode) {
        M.SIZES.forEach(function (size) {
          const resetBtn = bodyEl && bodyEl.querySelector('[data-harness-reset="' + size + '"]');
          if (!resetBtn) return;
          const hasStored = Boolean(state.harnessStored && state.harnessStored[size]);
          const resetInactive = Boolean(state.harnessReset[size]) || (!hasStored && !state.harnessEdited[size]);
          resetBtn.disabled = Boolean(state.readOnly || state.harnessPending) || resetInactive;
          resetBtn.classList.toggle("is-default", resetInactive);
        });
      }

      if (state.mode === "multi") {
        M.SIZES.forEach(function (size) {
          const row = bodyEl && bodyEl.querySelector('[data-editor-row="' + size + '"]');
          if (!row) return;
          const msg = slotErrorMessage(v.slotErrors[size]);
          row.classList.toggle("is-invalid-row", Boolean(msg));
          const inp = row.querySelector(".tr-bundle-model");
          if (inp) inp.classList.toggle("is-invalid", Boolean(msg));
          const errNode = row.querySelector(".bm-row-err");
          if (errNode) {
            errNode.textContent = msg;
            errNode.hidden = !msg;
          }
        });
      } else {
        const singleRow = bodyEl && bodyEl.querySelector('[data-editor-row="*"]');
        const msg = slotErrorMessage(v.slotErrors["*"]);
        if (singleRow) {
          singleRow.classList.toggle("is-invalid-row", Boolean(msg));
          const inp = singleRow.querySelector(".tr-bundle-model");
          if (inp) inp.classList.toggle("is-invalid", Boolean(msg));
          const errNode = singleRow.querySelector(".bm-row-err");
          if (errNode) {
            errNode.textContent = msg;
            errNode.hidden = !msg;
          }
        }
        renderSinglePreviewBar();
      }
      if (TB) TB.sync(bodyEl, host, state);
    }

    function renderHeader() {
      titleWrap.replaceChildren();
      modeSeg.replaceChildren();
      if (state.harnessMode) {
        // Locked identity: no rename, no Single/Multi toggle. Clone/Delete
        // are likewise absent from the footer in this mode.
        dialog.setAttribute("aria-label", dispHarness(state.harness));
        dialog.dataset.harnessMode = state.harness;
        titleWrap.classList.add("is-harness-head");
        const headRow = el("div", "bm-harness-head");
        const mark = G.harnessIcon ? G.harnessIcon(state.harness, { size: "lg", title: dispHarness(state.harness) }) : harnessBadge(state.harness);
        if (mark) headRow.append(mark);
        headRow.append(
          el("h2", "bm-modal-title mono", dispHarness(state.harness)),
          el("span", "tag harness-mode-tag", G.text("js.settings.tier_routing.harness.builtin_badge", "Built-in Harness"))
        );
        if (state.readOnly) headRow.append(el("span", "tag", tr("js.settings.tier_routing.matrix.read_only")));
        titleWrap.append(headRow);
        const scopeName = host.S.scope === "project" ? tr("js.settings.tier_routing.prec.project") : tr("js.settings.tier_routing.scope.global");
        const scopeRow = el("div", "bm-harness-meta");
        scopeRow.append(
          el("span", "bm-harness-chip", M.SIZES.map(M.sh).join(" / ")),
          el("span", "bm-harness-chip bm-harness-chip-scope", scopeName)
        );
        scopeRow.title = G.text("js.settings.tier_routing.harness.scope_hint", "4 fixed slots (S/M/L/XL) · harness locked · scope: {0}", scopeName);
        titleWrap.append(scopeRow);
        return;
      }
      titleWrap.classList.remove("is-harness-head");
      delete dialog.dataset.harnessMode;
      const isMulti = state.mode === "multi";
      const readOnly = state.readOnly;

      dialog.setAttribute("aria-label", state.isNew
        ? tr("js.settings.tier_routing.modal.new_bundle")
        : tr("js.settings.tier_routing.modal.bundle", state.draftName || state.originalName));

      if (state.renamingInline && !readOnly) {
        const inlineWrap = el("div", "bm-name-edit-inline");
        if (state.isNew) {
          inlineWrap.append(el("span", "bm-modal-title", tr("js.settings.tier_routing.modal.new_bundle")));
        }
        const inp = el("input", "inp mono bm-name-input");
        inp.value = state.draftName;
        inp.placeholder = tr("js.settings.tier_routing.modal.name_placeholder");
        inp.setAttribute("aria-label", tr("js.settings.tier_routing.name"));
        inp.addEventListener("input", function () {
          state.draftName = inp.value;
          updateLiveFeedback();
        });
        let cancelBtn = null;
        function commitInlineRename() {
          if (state.isNew) return;
          const v = validateState();
          if (!v.nameErrorCode) {
            state.draftName = inp.value.trim();
            state.renamingInline = false;
            renderHeader();
            updateLiveFeedback();
          }
        }
        inp.addEventListener("keydown", function (e) {
          if (e.key === "Enter" && !state.isNew) {
            e.preventDefault();
            commitInlineRename();
          }
        });
        inp.addEventListener("blur", function (e) {
          if (state.isNew || !state.renamingInline) return;
          if (e.relatedTarget && cancelBtn && (e.relatedTarget === cancelBtn || cancelBtn.contains(e.relatedTarget))) return;
          // Footer actions already consume draftName. Redrawing the header on
          // their pointerdown moves the centered dialog before click can fire.
          if (e.relatedTarget && footEl && footEl.contains(e.relatedTarget)) return;
          commitInlineRename();
        });
        inlineWrap.append(inp);

        if (!state.isNew) {
          const okBtn = btn("btn sm pri", tr("js.settings.tier_routing.modal.confirm"), function () {
            const v = validateState();
            if (v.nameErrorCode) {
              updateLiveFeedback();
              inp.focus();
              return;
            }
            state.draftName = inp.value.trim();
            state.renamingInline = false;
            renderHeader();
            updateLiveFeedback();
          });
          cancelBtn = btn("btn sm ghost", tr("js.settings.tier_routing.cancel"), function () {
            state.draftName = state.originalName;
            state.renamingInline = false;
            renderHeader();
            updateLiveFeedback();
          });
          inlineWrap.append(okBtn, cancelBtn);
        }

        inlineWrap.append(el("span", "tag " + (isMulti ? "bundle" : "mine"), tr(isMulti ? "js.settings.tier_routing.matrix.multi" : "js.settings.tier_routing.matrix.single")));
        titleWrap.append(inlineWrap);
        const nameErr = el("div", "bm-row-err bm-name-err");
        nameErr.hidden = true;
        titleWrap.append(nameErr);

        setTimeout(function () {
          if (inp.isConnected && document.activeElement !== inp) {
            try { inp.focus({ preventScroll: true }); } catch (_) { inp.focus(); }
            if (state.selectNameOnFocus && typeof inp.select === "function") inp.select();
            state.selectNameOnFocus = false;
          }
        }, 0);
      } else {
        const titleEl = el("h2", "bm-modal-title mono", state.draftName || state.originalName);
        if (!readOnly && !state.isNew) {
          titleEl.style.cursor = "pointer";
          titleEl.title = tr("js.settings.tier_routing.matrix.rename");
          titleEl.addEventListener("click", function () {
            state.renamingInline = true;
            state.selectNameOnFocus = true;
            renderHeader();
            updateLiveFeedback();
          });
        }
        titleWrap.append(
          titleEl,
          el("span", "tag " + (isMulti ? "bundle" : "mine"), tr(isMulti ? "js.settings.tier_routing.matrix.multi" : "js.settings.tier_routing.matrix.single"))
        );
        const globalPending = !state.legacy && host.S.scopes && host.S.scopes.global ? host.S.scopes.global.pendingRename : null;
        if (!state.isNew && state.draftName !== state.originalName) {
          const fromLabel = globalPending && globalPending.to === state.originalName ? globalPending.from : state.originalName;
          const renTag = el("span", "tag bm-draft-rename", fromLabel + " → " + state.draftName);
          renTag.title = tr("js.settings.tier_routing.modal.staged_rename_hint");
          titleWrap.append(renTag);
        } else if (!state.isNew && globalPending && globalPending.to === state.originalName) {
          const renTag = el("span", "tag bm-draft-rename", globalPending.from + " → " + globalPending.to);
          renTag.title = tr("js.settings.tier_routing.modal.staged_rename_hint");
          titleWrap.append(renTag);
        }
        if (readOnly) {
          titleWrap.append(el("span", "tag", tr("js.settings.tier_routing.matrix.read_only")));
        } else if (!state.isNew) {
          titleWrap.append(btn("bm-rename-trigger", "✎ " + tr("js.settings.tier_routing.matrix.rename"), function () {
            state.renamingInline = true;
            state.selectNameOnFocus = true;
            renderHeader();
            updateLiveFeedback();
          }, tr("js.settings.tier_routing.modal.staged_rename_hint")));
        }
      }

      [
        { multi: false, label: tr("js.settings.tier_routing.matrix.single") },
        { multi: true, label: tr("js.settings.tier_routing.matrix.multi") }
      ].forEach(function (opt) {
        const b = btn("", opt.label, function () {
          if (readOnly || opt.multi === isMulti) return;
          handleModeSwitch(opt.multi);
        });
        b.setAttribute("aria-pressed", String(opt.multi === isMulti));
        b.disabled = readOnly;
        modeSeg.append(b);
      });
    }

    function handleModeSwitch(toMulti) {
      closeBadgePopover(false);
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive) cb.closeActive();

      if (toMulti) {
        const next = Ops.toMulti(state, seedHarness());
        state.mode = next.mode;
        state.single = next.single;
        state.slots = next.slots;
        state.pendingModeSwitch = null;
        renderModal();
        return;
      }

      const configured = Ops.configuredSizes(state.slots);
      if (configured.length <= 1) {
        const next = Ops.toSingle(state, configured[0] || "");
        state.mode = next.mode;
        state.single = next.single;
        state.slots = next.slots;
        state.pendingModeSwitch = null;
        if (TB && TB.clearAllTierSlots) TB.clearAllTierSlots(state);
        renderModal();
        return;
      }

      state.pendingModeSwitch = {
        choices: configured,
        selectedSize: Ops.defaultKeepTier(state.slots)
      };
      renderModeConfirmBanner();
    }

    function renderModeConfirmBanner() {
      if (!state || !state.pendingModeSwitch) {
        confirmBanner.hidden = true;
        confirmBanner.replaceChildren();
        return;
      }
      confirmBanner.hidden = false;
      confirmBanner.replaceChildren();

      const top = el("div", "bm-confirm-top");
      top.append(el("span", "bm-confirm-title", tr("js.settings.tier_routing.modal.switch_single_confirm", state.pendingModeSwitch.choices.length)));
      confirmBanner.append(top);

      const row = el("div", "bm-confirm-choices");
      state.pendingModeSwitch.choices.forEach(function (size) {
        const s = state.slots[size];
        const picked = state.pendingModeSwitch.selectedSize === size;
        const pill = el("label", "bm-choice-pill" + (picked ? " is-picked" : ""));
        const radio = el("input");
        radio.type = "radio";
        radio.name = "bm-keep-tier";
        radio.value = size;
        radio.checked = picked;
        radio.addEventListener("change", function () {
          state.pendingModeSwitch.selectedSize = size;
          renderModeConfirmBanner();
        });
        pill.append(radio, el("span", "", M.sh(size) + ": " + ((s && (s.model || dispHarness(s.harness))) || "")));
        row.append(pill);
      });

      const acts = el("div", "bm-confirm-acts");
      acts.append(
        btn("btn sm ghost", tr("js.settings.tier_routing.cancel"), function () {
          state.pendingModeSwitch = null;
          renderModeConfirmBanner();
        }),
        btn("btn sm pri", tr("js.settings.tier_routing.modal.switch_single_apply"), function () {
          const next = Ops.toSingle(state, state.pendingModeSwitch.selectedSize);
          state.mode = next.mode;
          state.single = next.single;
          state.slots = next.slots;
          state.pendingModeSwitch = null;
          if (TB && TB.clearAllTierSlots) TB.clearAllTierSlots(state);
          renderModal();
        })
      );
      row.append(acts);
      confirmBanner.append(row);
    }

    function renderBody() {
      endDrag();
      closeBadgePopover(false);
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive) cb.closeActive();
      syncChoicePolicy();
      disposeRows();
      bodyEl.replaceChildren();

      const isMulti = state.mode === "multi";
      const readOnly = state.readOnly;
      const busy = Boolean(state.harnessMode && state.harnessPending);
      const hasWerk = isMulti
        ? M.SIZES.some(function (s) { return state.slots[s] && state.slots[s].harness === "werk"; })
        : Boolean(state.single && state.single.harness === "werk");

      const scroll = el("div", "bm-edit-scroll");
      const grid = el("div", "bm-grid " + (isMulti ? "is-multi" : "is-single") + (hasWerk ? " has-werk has-provider" : "") + (state.harnessMode ? " is-harness" : ""));

      const headRow = el("div", "bm-grid-head");
      const cols = state.harnessMode
        ? [tr("js.settings.tier_routing.matrix.tier")].concat(hasWerk ? [tr("js.settings.tier_routing.provider")] : [], [tr("js.settings.tier_routing.model"), tr("js.settings.tier_routing.effort"), tr("js.settings.tier_routing.matrix.action")])
        : isMulti
        ? (hasWerk
          ? [tr("js.settings.tier_routing.matrix.tier"), tr("js.settings.tier_routing.harness"), tr("js.settings.tier_routing.provider"), tr("js.settings.tier_routing.model"), tr("js.settings.tier_routing.effort"), tr("js.settings.tier_routing.matrix.action")]
          : [tr("js.settings.tier_routing.matrix.tier"), tr("js.settings.tier_routing.harness"), tr("js.settings.tier_routing.model"), tr("js.settings.tier_routing.effort"), tr("js.settings.tier_routing.matrix.action")])
        : (hasWerk
          ? [tr("js.settings.tier_routing.harness"), tr("js.settings.tier_routing.provider"), tr("js.settings.tier_routing.model"), tr("js.settings.tier_routing.effort")]
          : [tr("js.settings.tier_routing.harness"), tr("js.settings.tier_routing.model"), tr("js.settings.tier_routing.effort")]);

      cols.forEach(function (label, idx) {
        const isLastAction = isMulti && idx === cols.length - 1;
        headRow.append(el("div", "bm-col-th" + (isLastAction ? " right" : ""), label));
      });
      grid.append(headRow);

      if (!isMulti) {
        if (!state.single) state.single = { harness: seedHarness(), provider: "", model: "", effort: "" };
        const singleRow = el("div", "bm-grid-row");
        singleRow.dataset.editorRow = "*";
        if (modalHarnessDisabled(state.single.harness)) {
          singleRow.classList.add("tr-disabled");
          singleRow.dataset.tierDisabled = harnessTarget(state.single.harness) || state.single.harness;
        }
        const ctrls = buildSlotControls(state.single, {
          popupMinWidth: 380,
          size: "",
          hasWerkCol: hasWerk,
          readOnly: readOnly,
          view: host.S.view,
          isHarnessDisabled: modalHarnessDisabled,
          onChange: function (info) {
            if (info && info.needsRebuild) renderBody();
            updateLiveFeedback();
          }
        });
        rowDisposers.push(ctrls.dispose);
        singleRow.append(ctrls.harnessSel);
        if (hasWerk) singleRow.append(ctrls.providerWrap);
        singleRow.append(ctrls.modelWrap, ctrls.effortSel);
        grid.append(singleRow);
      } else {
        M.SIZES.forEach(function (size) {
          const slot = state.slots[size];
          const row = el("div", "bm-grid-row" + (slot ? "" : " is-unset") + (state.flashSizes[size] ? " row-flash" : ""));
          row.dataset.editorRow = size;
          const lead = el("div", "bm-row-lead");
          if (!readOnly && !state.harnessMode) lead.append(dragHandle(size));
          lead.append(el("span", "bm-tier-badge", M.sh(size)));
          if (state.harnessMode && state.harnessSources && state.harnessSources[size]) {
            const prov = el("span", "bm-prov-dot src-" + state.harnessSources[size], "●");
            prov.title = state.harnessSources[size];
            prov.dataset.harnessSource = size;
            lead.append(prov);
          }
          row.append(lead);

          if (!slot) {
            const unsetSpan = el("div", "bm-unset-span");
            const hint = el("span", "bm-unset-hint", tr("js.settings.tier_routing.modal.unset_hint", M.sh(size)));
            hint.title = hint.textContent;
            unsetSpan.append(el("span", "tag caller-pill", "→ caller." + M.sh(size)), hint);
            if (!readOnly) {
              unsetSpan.append(btn("btn sm bm-assign-btn", tr("js.settings.tier_routing.matrix.assign"), function () {
                const nearest = Ops.nearestConfigured(state.slots, size);
                state.slots[size] = { harness: nearest ? state.slots[nearest].harness : seedHarness(), provider: "", model: "", effort: "" };
                redrawRows([size], size, ".tr-bundle-model");
              }));
            }
            row.append(unsetSpan);
          } else {
            if (modalHarnessDisabled(slot.harness)) {
              row.classList.add("tr-disabled");
              row.dataset.tierDisabled = harnessTarget(slot.harness) || slot.harness;
            }
            const ctrls = buildSlotControls(slot, {
              popupMinWidth: 380,
              size: size,
              hasWerkCol: hasWerk,
              readOnly: readOnly,
              busy: busy,
              lockHarness: Boolean(state.harnessMode),
              view: host.S.view,
              isHarnessDisabled: modalHarnessDisabled,
              providerExplicit: Boolean(state.harnessProviderTouched && state.harnessProviderTouched[size]),
              onChange: function (info) {
                if (state.harnessMode) {
                  if (info && info.resetProviderIntent) state.harnessProviderTouched[size] = false;
                  else if (info && info.providerIntent) state.harnessProviderTouched[size] = true;
                  state.harnessReset[size] = false;
                  state.harnessEdited[size] = true;
                  if (!state.harnessUnsupported) state.saveError = "";
                }
                if (info && info.needsRebuild) renderBody();
                updateLiveFeedback();
              }
            });
            rowDisposers.push(ctrls.dispose);
            if (!state.harnessMode) row.append(ctrls.harnessSel);
            if (hasWerk) row.append(ctrls.providerWrap);
            row.append(ctrls.modelWrap, ctrls.effortSel);
            if (TB && TB.mountSlot && !state.harnessMode) TB.mountSlot(lead, host, state, size, updateLiveFeedback);
          }

          if (state.harnessMode) {
            const resetLabel = G.text("js.settings.tier_routing.harness.reset_slot", "Reset to default");
            const resetHint = G.text("js.settings.tier_routing.harness.reset_slot_hint", "Reset this slot to its built-in default");
            const hasStored = Boolean(state.harnessStored && state.harnessStored[size]);
            const resetInactive = Boolean(state.harnessReset[size]) || (!hasStored && !state.harnessEdited[size]);
            const reset = iconBtn("bm-ibtn bm-harness-reset", "reset", resetLabel, function () {
              if (!state || state.harnessPending || state.readOnly) return;
              const d = state.harnessDefaults && state.harnessDefaults[size];
              state.slots[size] = d ? Ops.cleanSlot(d) : { harness: state.harness, provider: "", model: "", effort: "" };
              state.harnessReset[size] = true;
              state.harnessEdited[size] = false;
              state.harnessProviderTouched[size] = false;
              if (!state.harnessUnsupported) state.saveError = "";
              renderBody();
              updateLiveFeedback();
            });
            reset.dataset.harnessReset = size;
            reset.title = resetHint;
            reset.setAttribute("aria-label", resetLabel);
            reset.disabled = readOnly || busy || resetInactive;
            reset.classList.toggle("is-default", resetInactive);
            const cell = el("div", "bm-row-actions bm-harness-actions");
            cell.append(reset);
            row.append(cell);
          } else {
            row.append(rowActions(size, Boolean(slot)));
          }
          grid.append(row);
        });
        state.flashSizes = {};
      }

      scroll.append(grid);
      bodyEl.append(scroll);
      if (state.harnessMode && state.harness === "werk") {
        bodyEl.append(el("p", "hint bm-harness-werk-hint", G.text("js.settings.tier_routing.harness.werk_hint", "Werk: provider selector applies per slot; an openrouter/local route may need the account remedy from the tiers section.")));
      }

      const globalErr = el("p", "ierr bm-global-err");
      globalErr.setAttribute("role", "alert");
      globalErr.hidden = true;
      bodyEl.append(globalErr);
      if (TB && !state.harnessMode) TB.mount(bodyEl, host, state, updateLiveFeedback);

      if (!isMulti) {
        bodyEl.append(el("div", "bm-single-preview"));
      }
    }

    function performDelete() {
      if (!state || state.isNew) return;
      const targetName = state.originalName;
      const isLegacy = state.legacy;
      close();
      host.edit(tr("js.settings.tier_routing.edit.delete_bundle", targetName), function (r, s) {
        if (r.bundles) delete r.bundles[targetName];
        if (!isLegacy && host.S.scope === "global") {
          s.pendingRename = Ops.dropRenameOnDelete(s.pendingRename, targetName);
        }
      });
    }

    function applyHarnessAuthoritative(opState, authoritative) {
      if (!opState || !authoritative || typeof authoritative !== "object") return;
      M.SIZES.forEach(function (size) {
        const item = authoritative[size];
        if (!item || typeof item !== "object") return;
        opState.harnessStored[size] = item.stored && typeof item.stored === "object" ? copyTierLeaf(item.stored) : null;
        if (item.source) opState.harnessSources[size] = item.source;
        if (!opState.harnessReset[size] && !opState.harnessEdited[size]) {
          const resolved = item.resolved && typeof item.resolved === "object" ? item.resolved : {};
          opState.slots[size] = Ops.cleanSlot({
            harness: opState.harness,
            provider: resolved.provider || "",
            model: resolved.model || "",
            effort: resolved.effort || ""
          });
          opState.harnessProviderTouched[size] = false;
        }
      });
    }

    function applyHarnessSave() {
      if (!state || !state.harnessMode || state.harnessPending || state.harnessUnsupported || state.readOnly || !host.editable) return;
      if (typeof host.saveHarnessTiers !== "function") return;
      const opState = state;
      const op = ++requestSeq;
      const harness = state.harness;
      const slots = {}, resets = {}, edited = {}, providerTouched = {}, stored = {};
      M.SIZES.forEach(function (size) {
        const draft = Ops.cleanSlot(state.slots[size]) || { harness: harness, provider: "", model: "", effort: "" };
        slots[size] = draft;
        resets[size] = Boolean(state.harnessReset[size]);
        edited[size] = Boolean(state.harnessEdited[size]);
        providerTouched[size] = Boolean(state.harnessProviderTouched[size]);
        stored[size] = state.harnessStored && state.harnessStored[size] ? copyTierLeaf(state.harnessStored[size]) : null;
      });
      state.harnessPending = true;
      state.saveError = "";
      renderModal();
      let pending;
      try {
        pending = host.saveHarnessTiers(harness, {
          slots: slots, resets: resets, edited: edited,
          providerTouched: providerTouched, stored: stored
        });
      } catch (error) {
        pending = Promise.resolve({ ok: false, error: String(error && error.message || error || "") });
      }
      Promise.resolve(pending).then(function (result) {
        if (op !== requestSeq || state !== opState || !dialog) return;
        state.harnessPending = false;
        if (result && result.authoritative) applyHarnessAuthoritative(state, result.authoritative);
        if (result && result.ok) {
          state.saveError = "";
          close(true);
          return;
        }
        if (result && result.unsupported) {
          state.harnessUnsupported = true;
          state.saveError = result.error || tr("js.settings.error.upgrade_required");
        } else {
          state.saveError = result && result.error ? result.error : tr("js.settings.error.config_error");
        }
        if (op !== requestSeq || state !== opState || !dialog) return;
        renderModal();
      }, function (error) {
        if (op !== requestSeq || state !== opState || !dialog) return;
        state.harnessPending = false;
        state.saveError = String(error && error.message || error || tr("js.settings.error.config_error"));
        if (op !== requestSeq || state !== opState || !dialog) return;
        renderModal();
      });
    }

    function renderFooter() {
      destroyHold();
      footEl.replaceChildren();
      if (state && state.harnessMode) {
        const busy = Boolean(state.harnessPending);
        const refsWrap = el("div", "bm-foot-refs");
        refsWrap.append(el("span", "", G.text("js.settings.tier_routing.harness.foot", "agents.tier · {0} · {1} slots", dispHarness(state.harness), host.S.scope === "project" ? tr("js.settings.tier_routing.prec.project") : tr("js.settings.tier_routing.scope.global"))));
        const acts = el("div", "bm-foot-acts");
        const cancelBtn = btn("btn ghost bm-cancel-btn", tr("js.settings.tier_routing.cancel"), function () { if (busy) return; close(); });
        cancelBtn.disabled = busy;
        acts.append(cancelBtn);
        if (!state.readOnly) {
          const applyBtn = btn("btn pri bm-apply-btn bm-harness-apply", tr("js.settings.tier_routing.modal.apply"), function () {
            applyHarnessSave();
          });
          applyBtn.disabled = busy || Boolean(state.harnessUnsupported) || !validateState().ok;
          if (state.harnessUnsupported) applyBtn.title = tr("js.settings.error.upgrade_required");
          acts.append(applyBtn);
        }
        footEl.append(refsWrap, acts);
        return;
      }

      const view = host.S.view;
      const bundleMeta = state.isNew
        ? null
        : state.legacy
          ? M.findBundle(view, state.originalName)
          : M.findGlobalBundle(view, state.originalName);
      const inbound = (bundleMeta && bundleMeta.inbound) || [];
      const refCount = bundleMeta && bundleMeta.refs !== undefined && bundleMeta.refs !== null ? bundleMeta.refs : inbound.length;

      const refsWrap = el("div", "bm-foot-refs");
      if (state.isNew) {
        refsWrap.append(el("span", "", tr(state.fromClone ? "js.settings.tier_routing.modal.foot_clone" : "js.settings.tier_routing.modal.foot_new")));
      } else if (refCount > 0 || inbound.length > 0) {
        refsWrap.append(el("span", "", tr("js.settings.tier_routing.modal.foot_refs")));
        inbound.forEach(function (r) {
          refsWrap.append(el("span", "bm-ref-chip", M.refsText([r])));
        });
      } else {
        refsWrap.append(el("span", "", tr("js.settings.tier_routing.matrix.refs_none")));
      }
      footEl.append(refsWrap);

      const acts = el("div", "bm-foot-acts");

      if (host.S.scope === "project" && !state.legacy && host.canEditGlobal && !state.isNew) {
        const jump = btn("btn ghost bm-jump", tr("js.settings.tier_routing.matrix.edit_global"), function () {
          const target = state.originalName;
          close();
          host.editGlobal(target);
        });
        acts.append(jump);
      }

      if (!state.readOnly && !state.isNew) {
        acts.append(btn("btn ghost bm-clone-btn", tr("js.settings.tier_routing.matrix.clone"), function () {
          const baseName = state.draftName.trim() || state.originalName;
          const clonedPersisted = Ops.toPersisted(state);
          openCloneDraft(baseName, clonedPersisted);
        }));
      }

      const canDelete = !state.isNew && ((!state.readOnly) || (host.editable && state.legacy && host.S.scope === "project"));
      if (canDelete) {
        const delWrap = el("div", "bm-delete-wrap");
        const delBtn = el("button", "btn danger tr-delete", tr("js.settings.tier_routing.modal.hold_delete"));
        delBtn.type = "button";
        if (refCount > 0 || inbound.length > 0) {
          const reason = tr("js.settings.tier_routing.refused_delete", M.refsText(inbound));
          delBtn.disabled = true;
          delBtn.title = reason;
          delWrap.append(delBtn, el("span", "bm-delete-reason", reason));
        } else {
          delBtn.title = tr("js.settings.tier_routing.modal.hold_delete_hint");
          if (window.WsHoldConfirm && typeof window.WsHoldConfirm.attach === "function") {
            holdCtrl = window.WsHoldConfirm.attach(delBtn, {
              duration: 1500,
              mode: "bar",
              onConfirm: performDelete,
              onCancel: function (_el, reason) {
                if (reason === "early-release") {
                  host.toast(tr("js.settings.tier_routing.modal.hold_delete_hint"), "warn");
                }
              }
            });
          } else {
            delBtn.addEventListener("click", performDelete);
          }
          delWrap.append(delBtn);
        }
        acts.append(delWrap);
      }

      acts.append(btn("btn ghost bm-cancel-btn", tr("js.settings.tier_routing.cancel"), function () { close(); }));

      if (!state.readOnly) {
        const applyBtn = btn("btn pri bm-apply-btn", tr(state.isNew ? "js.settings.tier_routing.bundle.add" : "js.settings.tier_routing.modal.apply"), function () {
          const v = validateState();
          if (!v.ok) {
            updateLiveFeedback();
            return;
          }
          const finalName = state.draftName.trim();
          const persisted = Ops.toPersisted(state);
          const badge = TB ? TB.take(state) : undefined;
          const tiers = TB && TB.takeTiers ? TB.takeTiers(state) : undefined;
          if (state.isNew) {
            close();
            host.edit(tr("js.settings.tier_routing.edit.add_bundle", finalName), function (r, s) {
              r.bundles = r.bundles || {};
              r.bundles[finalName] = persisted;
              if (TB) TB.stage(s, "", finalName, badge, tiers);
            });
            return;
          }
          const orig = state.originalName;
          const nextPending = Ops.applyRenameState(
            host.S.scopes && host.S.scopes.global ? host.S.scopes.global.pendingRename : null,
            { originalName: orig, finalName: finalName, savedBundleNames: savedBundleNames() }
          );
          close();
          host.edit(tr("js.settings.tier_routing.edit.edit_bundle", finalName), function (r, s) {
            r.bundles = r.bundles || {};
            if (finalName !== orig) {
              const renamed = Ops.applyRenameToRouting(r, orig, finalName);
              if (renamed.nodes) r.nodes = renamed.nodes; else delete r.nodes;
              r.bundles = renamed.bundles || {};
              if (renamed.bare) r.bare = renamed.bare; else delete r.bare;
              r.bundles[finalName] = persisted;
              s.pendingRename = nextPending;
            } else {
              r.bundles[finalName] = persisted;
            }
            if (TB) TB.stage(s, orig, finalName, badge, tiers);
          });
        });
        acts.append(applyBtn);
      }

      footEl.append(acts);
    }

    function renderModal() {
      ensureDialog();
      renderHeader();
      renderModeConfirmBanner();
      renderBody();
      renderFooter();
      updateLiveFeedback();
      if (!dialog.open) {
        if (typeof dialog.showModal === "function") dialog.showModal();
        else dialog.open = true;
      }
    }

    function openEdit(name, opts) {
      opts = opts || {};
      const view = host.S.view;
      if (!view || host.S.saving) return;
      const legacy = Boolean(opts.legacy);
      const bundleMeta = legacy ? M.findBundle(view, name) : M.findGlobalBundle(view, name);
      const globalCurBundles = !legacy && host.S.scope === "global" && host.S.scopes && host.S.scopes.global && host.S.scopes.global.cur
        ? host.S.scopes.global.cur.bundles : null;
      const raw = (globalCurBundles && globalCurBundles[name]) || bundleMeta;
      if (!raw) return;

      const parsed = Ops.fromPersisted(raw);
      requestSeq++;
      const readOnly = Boolean(opts.readOnly) || !host.editable || host.S.scope === "project" || legacy || Boolean(bundleMeta && bundleMeta.read_only);
      state = {
        isNew: false,
        fromClone: false,
        legacy: legacy,
        readOnly: readOnly,
        originalName: name,
        draftName: name,
        renamingInline: false,
        selectNameOnFocus: false,
        mode: parsed.mode,
        single: parsed.single,
        slots: parsed.slots,
        pendingModeSwitch: null,
        flashSizes: {}
      };
      renderModal();
      if (host.onModalStateChange) host.onModalStateChange();
    }

    // Harness Mode: the unified modal with locked built-in identity and
    // four fixed agents.tier slots hydrated from the live snapshot.
    function openHarness(harness, opts) {
      opts = opts || {};
      const view = host.S.view;
      if (!view || host.S.saving) return;
      const h = String(harness || "").trim().toLowerCase();
      if (!h || (M.BUILTIN_HARNESSES && M.BUILTIN_HARNESSES.indexOf(h) < 0)) return;
      const snap = typeof host.harnessTierSnapshot === "function" ? (host.harnessTierSnapshot()[h] || {}) : {};
      const slots = {}, defaults = {}, sources = {}, resets = {}, stored = {}, edited = {}, providerTouched = {};
      M.SIZES.forEach(function (size) {
        const cur = snap[size] || {};
        const dflt = cur.default || {};
        const curResolved = cur.resolved && typeof cur.resolved === "object" ? cur.resolved : cur;
        stored[size] = cur.stored && typeof cur.stored === "object" ? copyTierLeaf(cur.stored) : null;
        slots[size] = Ops.cleanSlot({ harness: h, provider: curResolved.provider || "", model: curResolved.model || "", effort: curResolved.effort || "" });
        defaults[size] = Ops.cleanSlot({ harness: h, provider: dflt.provider || "", model: dflt.model || "", effort: dflt.effort || "" });
        sources[size] = cur.source || "builtin";
        resets[size] = false;
        edited[size] = false;
        providerTouched[size] = false;
      });
      const metadataAvailable = typeof host.harnessMetadataAvailable === "function" ? host.harnessMetadataAvailable() : true;
      const unsupported = typeof host.harnessAtomicUnsupported === "function" ? host.harnessAtomicUnsupported() : false;
      const readOnly = Boolean(opts.readOnly) || !host.editable || host.S.scope === "builtin" || !metadataAvailable;
      requestSeq++;
      state = {
        isNew: false,
        fromClone: false,
        legacy: false,
        readOnly: readOnly,
        harnessMode: true,
        harness: h,
        harnessDefaults: defaults,
        harnessSources: sources,
        harnessReset: resets,
        harnessStored: stored,
        harnessEdited: edited,
        harnessProviderTouched: providerTouched,
        harnessPending: false,
        harnessUnsupported: unsupported,
        harnessMetadataMissing: !metadataAvailable,
        saveError: unsupported ? tr("js.settings.error.upgrade_required") : "",
        originalName: h,
        draftName: h,
        renamingInline: false,
        selectNameOnFocus: false,
        mode: "multi",
        single: null,
        slots: slots,
        pendingModeSwitch: null,
        flashSizes: {}
      };
      renderModal();
    }

    function openNew(opts) {
      opts = opts || {};
      if (!host.editable || host.S.scope !== "global" || host.S.saving || !host.S.view) return;
      const mode = opts.mode === "multi" ? "multi" : "single";
      const h = seedHarness();
      requestSeq++;
      state = {
        isNew: true,
        fromClone: false,
        legacy: false,
        readOnly: false,
        originalName: "",
        draftName: "",
        renamingInline: true,
        selectNameOnFocus: false,
        mode: mode,
        single: mode === "single" ? { harness: h, provider: "", model: "", effort: "" } : null,
        slots: mode === "multi" ? Ops.emptySlots() : Ops.emptySlots(),
        pendingModeSwitch: null,
        flashSizes: {}
      };
      renderModal();
      if (host.onModalStateChange) host.onModalStateChange();
    }

    function openCloneDraft(baseName, persistedSource) {
      if (!host.editable || host.S.scope !== "global" || host.S.saving || !host.S.view) return;
      const parsed = Ops.fromPersisted(persistedSource);
      const candidate = Ops.cloneName(baseName, isNameTaken);
      requestSeq++;
      state = {
        isNew: true,
        fromClone: true,
        legacy: false,
        readOnly: false,
        originalName: "",
        draftName: candidate,
        renamingInline: true,
        selectNameOnFocus: true,
        mode: parsed.mode,
        single: parsed.single,
        slots: parsed.slots,
        pendingModeSwitch: null,
        flashSizes: {}
      };
      renderModal();
      if (host.onModalStateChange) host.onModalStateChange();
    }

    function openClone(sourceName) {
      if (!host.editable || host.S.scope !== "global" || host.S.saving || !host.S.view) return;
      const globalCurBundles = host.S.scopes && host.S.scopes.global && host.S.scopes.global.cur
        ? host.S.scopes.global.cur.bundles : null;
      const raw = (globalCurBundles && globalCurBundles[sourceName]) || M.findGlobalBundle(host.S.view, sourceName);
      if (!raw) return;
      openCloneDraft(sourceName, raw);
    }

    function close(force) {
      if (state && state.harnessMode && state.harnessPending && !force) return false;
      requestSeq++;
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive) cb.closeActive();
      endDrag();
      closeBadgePopover(false);
      disposeRows();
      clip = null;
      announce("");
      destroyHold();
      const wasOpen = Boolean(state);
      state = null;
      if (dialog && dialog.open) {
        if (typeof dialog.close === "function") dialog.close();
        else dialog.open = false;
      }
      if (wasOpen && host.onModalStateChange) host.onModalStateChange();
      return true;
    }

    function isOpen() {
      return Boolean(state && dialog && dialog.open);
    }

    function activeBundle() {
      return state && !state.isNew && !state.harnessMode ? { name: state.originalName, legacy: state.legacy } : null;
    }

    function dispose() {
      accountDocs.forEach(function (doc) {
        if (doc && typeof doc.removeEventListener === "function") doc.removeEventListener("ws-account-changed", onAccountChanged);
      });
      close(true);
      if (dialog && dialog.parentNode) dialog.parentNode.removeChild(dialog);
      dialog = null;
    }

    return {
      openEdit: openEdit,
      openNew: openNew,
      openClone: openClone,
      openHarness: openHarness,
      close: close,
      isOpen: isOpen,
      activeBundle: activeBundle,
      dispose: dispose
    };
  }

  window.WsTierBundleModal = { create: create, buildSlotControls: buildSlotControls };
})();
