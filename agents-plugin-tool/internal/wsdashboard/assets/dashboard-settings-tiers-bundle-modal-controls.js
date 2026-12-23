// Tier routing bundle editor modal helpers: badges, icons, leaf copy, policy,
// validation, row clipboard, row drag-and-drop, and row action controls.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const Ops = window.WsTierBundleOps;
  const TB = window.WsTierBadges;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn, dispHarness = G.dispHarness;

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

  function create(ctx) {
    const host = ctx.host;
    const harnessTarget = ctx.harnessTarget;
    const normalizeDisabled = ctx.normalizeDisabled;
    const viewDisabled = ctx.viewDisabled;
    const dragOwner = {};

    function disposeRows() {
      const list = ctx.rowDisposers;
      ctx.rowDisposers = [];
      list.forEach(function (fn) { fn(); });
    }

    function policyList() {
      if (ctx.policyNames !== null) return ctx.policyNames;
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
      ctx.policyNames = normalizeDisabled(detail.disabled_harnesses);
      if (!ctx.state || !ctx.dialog || !ctx.dialog.open) return;
      syncChoicePolicy();
      ctx.renderBody();
      ctx.updateLiveFeedback();
    }
    accountDocs.forEach(function (doc) {
      if (doc && typeof doc.addEventListener === "function") doc.addEventListener("ws-account-changed", onAccountChanged);
    });

    function disposeListeners() {
      accountDocs.forEach(function (doc) {
        if (doc && typeof doc.removeEventListener === "function") doc.removeEventListener("ws-account-changed", onAccountChanged);
      });
    }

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
      const state = ctx.state;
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
      if (ctx.holdCtrl) {
        ctx.holdCtrl.destroy();
        ctx.holdCtrl = null;
      }
    }

    function closeBadgePopover(restoreFocus) {
      return Boolean(TB && TB.closePopover && TB.closePopover(ctx.state, restoreFocus));
    }

    // ---- tier row operations: slot and badge always travel together
    function announce(message) {
      if (ctx.liveEl) ctx.liveEl.textContent = message;
    }

    function redrawRows(flash, focusSize, focusSelector) {
      ctx.state.flashSizes = {};
      flash.forEach(function (size) { ctx.state.flashSizes[size] = true; });
      ctx.renderBody();
      ctx.updateLiveFeedback();
      const target = ctx.bodyEl.querySelector('[data-editor-row="' + focusSize + '"] ' + focusSelector);
      if (target) target.focus();
    }

    function copyRow(size) {
      const state = ctx.state;
      const badge = state.tierBadges && state.tierBadges[size];
      ctx.clip = { slot: Ops.cleanSlot(state.slots[size]), badge: badge ? Object.assign({}, badge) : null };
      ctx.bodyEl.querySelectorAll(".bm-row-paste").forEach(function (node) { node.disabled = false; });
      announce(G.text("js.settings.tier_routing.modal.row_copied", "Copied {0}.", M.sh(size)));
    }

    function pasteRow(size) {
      if (!ctx.clip) return;
      const state = ctx.state;
      state.slots[size] = Ops.cleanSlot(ctx.clip.slot);
      if (TB && TB.clearTierSlot) TB.clearTierSlot(state, size);
      if (ctx.clip.badge && state.tierBadges) state.tierBadges[size] = Object.assign({}, ctx.clip.badge);
      redrawRows([size], size, ".bm-row-paste");
      announce(G.text("js.settings.tier_routing.modal.row_pasted", "Pasted into {0}.", M.sh(size)));
    }

    function removeRow(size) {
      const state = ctx.state;
      state.slots = Ops.clear(state.slots, size);
      if (TB && TB.clearTierSlot) TB.clearTierSlot(state, size);
      redrawRows([], size, ".bm-assign-btn");
    }

    function moveRow(from, to) {
      const a = M.SIZES.indexOf(from), b = M.SIZES.indexOf(to);
      if (a < 0 || b < 0 || a === b) return;
      const state = ctx.state;
      state.slots = Ops.insert(state.slots, from, to);
      if (state.tierBadges) state.tierBadges = Ops.permute(state.tierBadges, from, to);
      redrawRows(M.SIZES.slice(Math.min(a, b), Math.max(a, b) + 1), to, ".bm-drag-handle");
      announce(G.text("js.settings.tier_routing.modal.row_moved", "Moved {0} to {1}.", M.sh(from), M.sh(to)));
    }

    // ---- row drag: the pointer picks a gap between rows, never a row to swap
    // with. Row positions are read once per drag (the body cannot scroll while
    // dragging), so a move only compares numbers and places the marker.
    function measureDrag() {
      const drag = ctx.drag;
      if (!drag) return;
      const gridTop = drag.grid.getBoundingClientRect().top;
      drag.rows = drag.els.map(function (node) {
        const r = node.getBoundingClientRect();
        return { from: r.top - gridTop, to: r.bottom - gridTop };
      });
      drag.gridTop = gridTop;
    }

    function dragGap() {
      const drag = ctx.drag;
      const y = drag.y - drag.gridTop;
      return drag.rows.filter(function (r) { return y > (r.from + r.to) / 2; }).length;
    }

    function paintMarker() {
      const drag = ctx.drag;
      if (!drag || !drag.on || !drag.rows) return;
      const gap = dragGap(), last = drag.rows.length;
      if (gap === drag.gap) return;
      drag.gap = gap;
      drag.marker.hidden = gap === drag.index || gap === drag.index + 1;
      drag.marker.style.top = Math.round(gap < last ? drag.rows[gap].from - 4 : drag.rows[last - 1].to + 1) + "px";
    }

    function onDragMove(e) {
      const drag = ctx.drag;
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
        ctx.dialog.classList.add("is-row-dragging");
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
      if (ctx.drag !== d) return;
      const gap = dragGap(), index = d.index;
      endDrag();
      moveRow(M.SIZES[index], M.SIZES[gap > index ? gap - 1 : gap]);
    }

    function onDragUp(e) {
      const drag = ctx.drag;
      if (!drag || e.pointerId !== drag.pointerId) return;
      if (!drag.on) {
        endDrag();
        return;
      }
      const d = drag;
      d.y = e.clientY;
      // The click that follows this release must not close the dialog.
      ctx.swallowClick = true;
      window.removeEventListener("pointermove", onDragMove);
      window.removeEventListener("pointerup", onDragUp);
      window.removeEventListener("pointercancel", onDragCancel);
      if (typeof window.wsReadPhase === "function" && typeof window.wsWritePhase === "function") {
        const drop = function () { window.wsWritePhase(function () { finishDrop(d); }, { owner: dragOwner, key: "drop" }); };
        if (d.rows) drop();
        else window.wsReadPhase(function () {
          if (ctx.drag !== d) return;
          measureDrag();
          drop();
        }, { owner: dragOwner, key: "rows" });
      } else {
        if (!d.rows) measureDrag();
        finishDrop(d);
      }
    }

    function onDragCancel(e) {
      if (ctx.drag && e.pointerId === ctx.drag.pointerId) cancelDrag();
    }

    function endDrag() {
      const d = ctx.drag;
      if (!d) return;
      ctx.drag = null;
      window.removeEventListener("pointermove", onDragMove);
      window.removeEventListener("pointerup", onDragUp);
      window.removeEventListener("pointercancel", onDragCancel);
      if (!d.on) return;
      ctx.swallowClick = true;
      d.marker.remove();
      d.els[d.index].classList.remove("is-dragging");
      ctx.dialog.classList.remove("is-row-dragging");
    }

    function cancelDrag() {
      if (!ctx.drag) return false;
      const moved = ctx.drag.on;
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
        if (e.button !== 0 || ctx.drag) return;
        ctx.drag = {
          pointerId: e.pointerId, index: index, startY: e.clientY, y: e.clientY, on: false, gap: -1,
          grid: ctx.bodyEl.querySelector(".bm-grid"), els: Array.from(ctx.bodyEl.querySelectorAll(".bm-grid-row")),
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
        if (!ctx.drag) moveRow(size, M.SIZES[to]);
      });
      return handle;
    }

    function rowActions(size, configured) {
      const acts = el("div", "bm-row-actions"), sh = M.sh(size);
      if (ctx.state.readOnly) return acts;
      const copy = iconBtn("bm-ibtn bm-row-copy", "copy", G.text("js.settings.tier_routing.modal.copy_row", "Copy the {0} row", sh), function () { copyRow(size); });
      const paste = iconBtn("bm-ibtn bm-row-paste", "paste", G.text("js.settings.tier_routing.modal.paste_row", "Paste into {0}", sh), function () { pasteRow(size); });
      const remove = iconBtn("bm-ibtn bm-row-remove danger-ico", "remove", tr("js.settings.tier_routing.matrix.reset", sh), function () { removeRow(size); });
      copy.disabled = remove.disabled = !configured;
      paste.disabled = !ctx.clip;
      acts.append(copy, paste, remove);
      return acts;
    }

    return {
      disposeRows: disposeRows,
      policyList: policyList,
      modalHarnessDisabled: modalHarnessDisabled,
      syncChoicePolicy: syncChoicePolicy,
      seedHarness: seedHarness,
      disposeListeners: disposeListeners,
      nodeNames: nodeNames,
      currentBundleNames: currentBundleNames,
      savedBundleNames: savedBundleNames,
      isNameTaken: isNameTaken,
      validationCtx: validationCtx,
      nameErrorMessage: nameErrorMessage,
      slotErrorMessage: slotErrorMessage,
      generalErrorMessage: generalErrorMessage,
      validateState: validateState,
      destroyHold: destroyHold,
      closeBadgePopover: closeBadgePopover,
      announce: announce,
      redrawRows: redrawRows,
      copyRow: copyRow,
      pasteRow: pasteRow,
      removeRow: removeRow,
      moveRow: moveRow,
      endDrag: endDrag,
      cancelDrag: cancelDrag,
      dragHandle: dragHandle,
      rowActions: rowActions
    };
  }

  window.WsTierBundleModalControls = {
    harnessBadge: harnessBadge,
    iconBtn: iconBtn,
    copyTierLeaf: copyTierLeaf,
    applyHarnessAuthoritative: applyHarnessAuthoritative,
    create: create
  };
})();
