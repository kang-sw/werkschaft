// Tier routing editor interaction actions: selection/hover/drop, editor host
// wiring, bundle modal lifecycle, atomic harness-tier saves, floating inspector
// handle, and graph background mouse panning. Split from dashboard-settings-tiers.js.
(function () {
  "use strict";

  const M = window.WsTierModel, G = window.WsTierGraph;
  const ST = window.WsSettingsTierRoutingState;
  const tr = (...args) => window.wsT(...args);
  const {
    EDIT_BUNDLE_KEY, transportMessage, call, tierLeaf, tierFields, cloneTier,
    hasSelectedLeaf, selectedLeafForScope, layerForScope,
    projectWinsContextualTier, globalReadsOwnTierLayer, sameTierFields,
    globalTierSlot, inheritedOrigin, slotSource, selectionContextKey,
    codeKey, failText
  } = ST;

  function create(rt) {
    const ctx = rt.ctx, S = rt.S, card = rt.card, body = rt.body;
    const editable = rt.editable, inspectorState = rt.inspectorState;
    const groupControls = rt.groupControls, st = rt.state;
    const harnessUnsupportedContexts = rt.harnessUnsupportedContexts;
    const harnessAmbiguousRequests = new Set();
    let harnessFallbackSaved = null;

    // ---- selection, hover, drop
    function select(sel) {
      rt.hideTip();
      if (S.saving) return;
      S.selected = sel;
      if (sel) {
        rt.renderBody();
        rt.renderDock();
      } else {
        floating.close();
        body.querySelectorAll(".node.sel").forEach(function (n) { n.classList.remove("sel"); });
        // Preserve outside pointerdown targets, including the Save dock.
        rt.applyFocus();
      }
    }
    function toggleNode(name) { select(S.selected && S.selected.type === "node" && S.selected.name === name ? null : { type: "node", name: name }); }
    function setHover(focus) {
      if (S.drag || !focus) rt.hideTip();
      if (JSON.stringify(focus) === JSON.stringify(S.hover)) return;
      S.hover = focus;
      rt.applyFocus();
    }
    function applyDrop(src, res) {
      if (S.saving) return;
      const name = src.type === "node" ? src.name : tr("js.settings.tier_routing.bare.title") + " " + src.size;
      const pointer = res.ptr || tr("js.settings.tier_routing.chip.caller");
      if (src.type === "node") st.edit(tr("js.settings.tier_routing.edit.pointer", src.name, pointer), function (r) { M.setPtr(r, src.name, src.selector || "*", res.ptr); }, src.name);
      else st.setBare(src.size, res.ptr);
      rt.toast(tr("js.settings.tier_routing.drop.done", name, pointer), "ok", true);
    }
    const host = {
      groupControls: groupControls,
      S: S, root: card, editable: editable, inspectorState: inspectorState,
      displayView: function () { return st.displayView(S.view); },
      refreshInspector: function () { if (!rt.disposed && S.selected && S.view) floating.open(); },
      edit: st.edit, toast: rt.toast, select: select, setBare: st.setBare, setHover: setHover,
      editGlobal: function (name) {
        if (!ctx.openScope || !ctx.canOpenScope || !ctx.canOpenScope("global")) return;
        if (name) { try { sessionStorage.setItem(EDIT_BUNDLE_KEY, name); } catch (error) { /* best effort */ } }
        let ok = false;
        try { ok = ctx.openScope("global") !== false; } catch (error) { ok = false; }
        if (!ok && name) { try { sessionStorage.removeItem(EDIT_BUNDLE_KEY); } catch (error) { /* best effort */ } }
      },
      canEditGlobal: Boolean(ctx.openScope && ctx.canOpenScope && ctx.canOpenScope("global")),
      toggleNode: toggleNode, applyDrop: applyDrop,
      afterDrag: function () { if (S.late) { S.late = false; rt.renderAll(); } }
    };

    const bundleModal = window.WsTierBundleModal.create(host);
    host.openBundleModal = function (name, opts) { select(null); bundleModal.openEdit(name, opts); };
    host.openBundleNew = function (opts) { select(null); bundleModal.openNew(opts); };
    host.openBundleClone = function (name) { select(null); bundleModal.openClone(name); };
    host.openHarnessModal = function (harness) { select(null); bundleModal.openHarness(harness); };
    // harnessTierSnapshot hydrates Harness Mode and the Built-in Harnesses
    // matrix from the live agents.tier snapshot entries. Each slot keeps the
    // selected-layer stored leaf (nullable) separate from the effective
    // resolved leaf so untouched inherited values are never copied into saves.
    host.harnessTierSnapshot = function () {
      const snap = ctx.snapshot ? ctx.snapshot() : null;
      const allEntries = (snap && snap.entries) || [];
      const out = {};
      allEntries.forEach(function (entry) {
        if (!entry || entry.key !== "agents.tier" || !entry.selectors) return;
        const h = entry.selectors.harness, size = entry.selectors.tier;
        if (!h || !size || M.SIZES.indexOf(size) < 0) return;
        const ownLayer = globalReadsOwnTierLayer(entry, S.scope);
        const global = ownLayer ? globalTierSlot(entry, h) : null;
        const stored = ownLayer ? global.stored : selectedLeafForScope(entry, S.scope);
        const resolved = ownLayer ? global.resolved : tierFields(entry.value);
        const dflt = tierFields(entry.default);
        out[h] = out[h] || {};
        out[h][size] = {
          model: resolved.model, effort: resolved.effort, provider: resolved.provider,
          backend: resolved.backend || h, source: ownLayer ? global.source : slotSource(S.scope, stored, entry), default: dflt,
          stored: stored, resolved: resolved
        };
      });
      if (typeof ctx.onSaved !== "function" && harnessFallbackSaved) {
        const key = selectionContextKey(st.selectionFor(S.scope));
        if (harnessFallbackSaved.key === key) {
          const h = harnessFallbackSaved.harness;
          out[h] = out[h] || {};
          M.SIZES.forEach(function (size) {
            const slot = harnessFallbackSaved.slots[size] || {};
            const resolved = tierFields(slot.resolved);
            const stored = slot.stored === null || slot.stored === undefined ? null : tierLeaf(slot.stored);
            const prev = out[h][size] || {};
            const prevEntry = allEntries.find(function (entry) {
              return entry && entry.key === "agents.tier" && entry.selectors &&
                entry.selectors.harness === h && entry.selectors.tier === size;
            }) || null;
            const ownLayer = globalReadsOwnTierLayer(prevEntry, S.scope);
            const fallbackSource = ownLayer
              ? (stored !== null ? "global" : (h !== "werk" && h !== "pi-rpc" && !sameTierFields(tierFields(resolved), tierFields(prevEntry && prevEntry.default)) ? "global" : "builtin"))
              : slotSource(S.scope, stored, prevEntry);
            out[h][size] = Object.assign({}, prev, {
              model: resolved.model, effort: resolved.effort, provider: resolved.provider,
              backend: resolved.backend || h, source: fallbackSource,
              default: prev.default || {}, stored: stored, resolved: resolved
            });
          });
        }
      }
      return out;
    };
    host.harnessMetadataAvailable = function () {
      const view = S.view;
      return Boolean(view && Array.isArray(view.nodes) && view.nodes.some(function (node) {
        return node && typeof node === "object" && Object.prototype.hasOwnProperty.call(node, "single_slot");
      }));
    };
    host.harnessAtomicUnsupported = function () {
      return harnessUnsupportedContexts.has(selectionContextKey(st.selectionFor(S.scope)));
    };
    function normalizeHarnessSlots(raw) {
      if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
      const out = {};
      for (const size of M.SIZES) {
        const slot = raw[size];
        if (!slot || typeof slot !== "object" || Array.isArray(slot)) return null;
        const stored = slot.stored === null || slot.stored === undefined ? null : cloneTier(slot.stored);
        if (slot.stored !== null && slot.stored !== undefined && stored === null) return null;
        const resolved = cloneTier(slot.resolved);
        if (resolved === null) return null;
        out[size] = { stored: stored, resolved: resolved };
      }
      return out;
    }
    function adaptHarnessEntries(harness, scope, slots) {
      const snap = ctx.snapshot ? ctx.snapshot() : null;
      const all = (snap && Array.isArray(snap.entries)) ? snap.entries : [];
      const bySize = {};
      all.forEach(function (entry) {
        if (!entry || entry.key !== "agents.tier" || !entry.selectors) return;
        if (entry.selectors.harness !== harness) return;
        const size = entry.selectors.tier;
        if (M.SIZES.indexOf(size) >= 0) bySize[size] = entry;
      });
      return M.SIZES.map(function (size) {
        const slot = slots[size];
        const stored = slot.stored === null ? null : tierLeaf(slot.stored);
        const resolved = tierLeaf(slot.resolved) || {};
        const sourceEntry = bySize[size];
        let entry;
        if (sourceEntry) {
          entry = Object.assign({}, sourceEntry, {
            selectors: Object.assign({}, sourceEntry.selectors || {}),
            layers: (Array.isArray(sourceEntry.layers) ? sourceEntry.layers : []).map(function (l) {
              return l && typeof l === "object" ? Object.assign({}, l) : l;
            })
          });
        } else {
          entry = {
            key: "agents.tier", selectors: { harness: harness, tier: size }, default: {}, value: {},
            source_scope: "builtin", source_bucket: "", conditional: false, layers: [],
            editable: true, disabled_reason: "", type: "object"
          };
        }
        entry.key = "agents.tier";
        entry.selectors = Object.assign({}, entry.selectors || {}, { harness: harness, tier: size });
        if (!entry.default || typeof entry.default !== "object") entry.default = {};
        if (!Array.isArray(entry.layers)) entry.layers = [];
        const previousLayer = entry.layers.find(function (l) { return l && l.scope === scope; }) || null;
        const wasLegacy = Boolean(previousLayer && previousLayer.legacy === true);
        const wasSelected = hasSelectedLeaf(previousLayer);
        const wasExplicitFallback = Boolean(previousLayer) && !wasLegacy && !wasSelected &&
          previousLayer.present === true && previousLayer.bucket !== harness;
        let layer = previousLayer;
        if (!layer) {
          layer = { scope: scope, bucket: harness, evaluated: true, status: stored !== null ? "override" : "default" };
          entry.layers.push(layer);
        }
        const resolvedLeaf = tierLeaf(resolved);
        if (stored !== null) {
          layer.selected = tierLeaf(stored);
          layer.value = resolvedLeaf || tierLeaf(stored);
          layer.present = true;
          layer.bucket = harness;
          delete layer.legacy;
        } else if (wasLegacy) {
          delete layer.selected;
          layer.value = (resolvedLeaf && Object.keys(resolvedLeaf).length ? resolvedLeaf : null) || tierLeaf(layer.value) || {};
          layer.present = true;
          layer.bucket = layer.bucket || "tiers";
          layer.legacy = true;
        } else if (wasExplicitFallback) {
          delete layer.selected;
          layer.value = (resolvedLeaf && Object.keys(resolvedLeaf).length ? resolvedLeaf : null) || tierLeaf(layer.value) || {};
          layer.present = true;
          delete layer.legacy;
        } else {
          delete layer.selected;
          delete layer.value;
          layer.present = false;
          if (layer.bucket === undefined) layer.bucket = harness;
          delete layer.legacy;
        }
        if (projectWinsContextualTier(entry, scope)) {
          const projectLayer = layerForScope(entry, "project");
          entry.value = tierLeaf(projectLayer && projectLayer.value) ||
            tierLeaf(projectLayer && projectLayer.selected) ||
            tierLeaf(sourceEntry && sourceEntry.value) || {};
          entry.source_scope = "project";
          entry.source_bucket = projectLayer && projectLayer.legacy === true
            ? harness : ((projectLayer && projectLayer.bucket) || harness);
          entry.source_inherited = false;
        } else {
          entry.value = resolved;
          if (stored !== null) {
            entry.source_scope = scope;
            entry.source_bucket = harness;
            entry.source_inherited = false;
          } else {
            const origin = inheritedOrigin(sourceEntry, scope);
            entry.source_scope = origin;
            const originScope = origin === "inherited" ? scope : origin;
            const originLayer = entry.layers.find(function (l) {
              return l && l.scope === originScope && (hasSelectedLeaf(l) || l.legacy || l.present === true);
            });
            entry.source_bucket = origin === "builtin" ? "" : (originLayer && originLayer.bucket) ||
              (sourceEntry && sourceEntry.source_bucket) || (origin === "inherited" ? "" : harness);
            entry.source_inherited = origin !== scope && origin !== "builtin";
          }
        }
        return entry;
      });
    }
    async function refreshAuthoritativeAfterAmbiguous(scope, selection, harness) {
      const selectionKey = selectionContextKey(selection);
      const stale = function () {
        return rt.disposed || S.scope !== scope || selectionContextKey(st.selectionFor(S.scope)) !== selectionKey;
      };
      const snapResult = await call(st.snapshotQuery(selection));
      if (stale()) return { ok: false, stale: true };
      if (!snapResult.ok || !snapResult.json || !Array.isArray(snapResult.json.entries)) {
        return { ok: false, code: snapResult.code || "config_error", error: snapResult.error || "" };
      }
      const bySize = {};
      snapResult.json.entries.forEach(function (entry) {
        if (!entry || entry.key !== "agents.tier" || !entry.selectors) return;
        if (entry.selectors.harness !== harness || M.SIZES.indexOf(entry.selectors.tier) < 0) return;
        bySize[entry.selectors.tier] = entry;
      });
      if (!M.SIZES.every(function (size) { return bySize[size]; })) {
        return { ok: false, code: "config_error", error: "" };
      }
      const entries = M.SIZES.map(function (size) { return bySize[size]; });
      const authoritative = {};
      M.SIZES.forEach(function (size) {
        const entry = bySize[size];
        if (globalReadsOwnTierLayer(entry, scope)) {
          const global = globalTierSlot(entry, harness);
          authoritative[size] = { stored: global.stored, resolved: global.resolved, source: global.source };
          return;
        }
        const stored = selectedLeafForScope(entry, scope);
        authoritative[size] = {
          stored: stored,
          resolved: tierFields(entry.value),
          source: slotSource(scope, stored, entry)
        };
      });
      if (typeof ctx.onSaved === "function") {
        try {
          ctx.onSaved({ entry: entries[0], affected_entries: entries }, scope);
        } catch (error) {
          return { ok: false, code: "config_error", error: "" };
        }
      } else {
        const fallbackSlots = {};
        M.SIZES.forEach(function (size) {
          const item = authoritative[size];
          fallbackSlots[size] = {
            stored: item.stored === null ? null : tierLeaf(item.stored),
            resolved: tierFields(item.resolved)
          };
        });
        harnessFallbackSaved = { key: selectionKey, harness: harness, slots: fallbackSlots };
      }
      try {
        await st.loadScope(scope, false, stale);
        if (stale()) return { ok: true, authoritative: authoritative };
        await st.refresh();
      } catch (error) {
        return { ok: false, code: "config_error", error: transportMessage(error) };
      }
      return { ok: true, authoritative: authoritative };
    }
    // saveHarnessTiers sends ONE atomic POST /api/config/harness-tiers for the
    // active scope from the modal's captured draft/reset/provider intent,
    // adapts all four stored/resolved pairs to the settings snapshot contract,
    // then reloads this graph's authoritative base so a clean scope updates.
    host.saveHarnessTiers = async function (harness, intent) {
      if (!editable) return { ok: false, error: tr("js.settings.error.forbidden") };
      if (S.saving) return { ok: false, error: "" };
      if (!intent || typeof intent !== "object") return { ok: false, error: tr("js.settings.error.invalid_request") };
      const scope = S.scope;
      const selection = st.selectionFor(scope);
      const selectionKey = selectionContextKey(selection);
      if (harnessUnsupportedContexts.has(selectionKey)) {
        return { ok: false, unsupported: true, error: tr("js.settings.error.upgrade_required") };
      }
      const slotsMap = intent.slots || {}, resetsMap = intent.resets || {};
      const editedMap = intent.edited || {}, providerMap = intent.providerTouched || {};
      const storedMap = intent.stored || {};
      const requestKey = selectionKey + "\u0002" + harness;
      S.saving = true;
      rt.renderDock();
      let authoritative = null;
      const failResult = function (result) {
        if (authoritative) result.authoritative = authoritative;
        return result;
      };
      try {
        if (harnessAmbiguousRequests.has(requestKey)) {
          const refreshed = await refreshAuthoritativeAfterAmbiguous(scope, selection, harness);
          if (refreshed.stale) return { ok: false, stale: true };
          if (!refreshed.ok) {
            const why = refreshed.error || tr(codeKey(refreshed.code || "config_error"));
            rt.toast(why, "bad");
            return { ok: false, error: why, code: refreshed.code };
          }
          if (rt.disposed || S.scope !== scope || selectionContextKey(st.selectionFor(S.scope)) !== selectionKey) {
            return { ok: false, stale: true };
          }
          authoritative = refreshed.authoritative || null;
        }
        if (rt.disposed) return { ok: false, stale: true };
        const slotsPayload = {};
        for (const size of M.SIZES) {
          const draft = slotsMap[size] || {};
          let stored = null;
          if (authoritative && authoritative[size]) {
            stored = authoritative[size].stored === null ? null : tierLeaf(authoritative[size].stored);
          } else if (Object.prototype.hasOwnProperty.call(storedMap, size)) {
            const storedRaw = storedMap[size];
            stored = storedRaw && typeof storedRaw === "object" ? tierLeaf(storedRaw) : null;
          }
          const reset = Boolean(resetsMap[size]);
          const edited = Boolean(editedMap[size]);
          if (reset || (stored === null && !edited)) {
            slotsPayload[size] = { action: "reset" };
          } else if (!edited) {
            const action = { action: "set" };
            ["backend", "model", "effort", "provider"].forEach(function (key) {
              if (Object.prototype.hasOwnProperty.call(stored, key)) action[key] = stored[key];
            });
            slotsPayload[size] = action;
          } else {
            const action = {
              action: "set", backend: harness,
              model: String(draft.model == null ? "" : draft.model).trim(),
              effort: String(draft.effort == null ? "" : draft.effort).trim()
            };
            if (harness === "werk" && providerMap[size]) action.provider = String(draft.provider == null ? "" : draft.provider).trim();
            slotsPayload[size] = action;
          }
        }
        const request = Object.assign({}, selection, { harness: harness, slots: slotsPayload });
        const result = await call("/api/config/harness-tiers", request);
        if (rt.disposed || S.scope !== scope || selectionContextKey(st.selectionFor(S.scope)) !== selectionKey) {
          return { ok: false, stale: true };
        }
        if (!result.ok) {
          if (result.transport) {
            harnessAmbiguousRequests.add(requestKey);
            const why = failText(result);
            rt.toast(why, "bad");
            return failResult({ ok: false, transport: true, error: why, status: result.status });
          }
          if (result.status === 404 || result.status === 405) {
            harnessUnsupportedContexts.add(selectionKey);
            harnessAmbiguousRequests.delete(requestKey);
            const why = result.error || tr("js.settings.error.upgrade_required");
            rt.toast(why, "bad");
            return failResult({ ok: false, unsupported: true, status: result.status, error: why });
          }
          harnessAmbiguousRequests.delete(requestKey);
          const why = failText(result);
          rt.toast(why, "bad");
          return failResult({ ok: false, error: why, code: result.code, status: result.status });
        }
        const normalized = normalizeHarnessSlots(result.json && result.json.slots);
        if (!normalized) {
          harnessAmbiguousRequests.add(requestKey);
          const why = tr("js.settings.error.config_error");
          rt.toast(why, "bad");
          return failResult({ ok: false, error: why });
        }
        harnessAmbiguousRequests.delete(requestKey);
        let refreshFailed = false;
        if (typeof ctx.onSaved === "function") {
          try {
            const adapted = adaptHarnessEntries(harness, scope, normalized);
            ctx.onSaved({ entry: adapted[0], affected_entries: adapted }, scope);
          } catch (error) { refreshFailed = true; }
        } else {
          harnessFallbackSaved = { key: selectionKey, harness: harness, slots: normalized };
        }
        const staleAfterSave = function () {
          return rt.disposed || S.scope !== scope || selectionContextKey(st.selectionFor(S.scope)) !== selectionKey;
        };
        try {
          await st.loadScope(scope, false, staleAfterSave);
          if (staleAfterSave()) return { ok: true, savedButRefreshFailed: refreshFailed };
          const refreshedView = await st.refresh();
          if (!refreshedView) refreshFailed = true;
        } catch (error) { refreshFailed = true; }
        if (rt.disposed) return { ok: true, savedButRefreshFailed: refreshFailed };
        if (staleAfterSave()) return { ok: true, savedButRefreshFailed: refreshFailed };
        if (refreshFailed) {
          rt.renderAll();
          const why = tr("js.settings.transfer.refresh_error");
          rt.toast(why, "warn");
          return { ok: true, savedButRefreshFailed: true, message: why };
        }
        rt.toast(G.text("js.settings.tier_routing.harness.saved", "Built-in harness tiers saved ({0})", harness), "ok");
        return { ok: true, savedButRefreshFailed: false };
      } finally {
        if (S.saving) {
          S.saving = false;
          if (!rt.disposed) rt.renderDock();
        }
      }
    };
    host.isBundleEditing = function (name, legacy) {
      const active = bundleModal.activeBundle();
      return Boolean(active && active.name === name && Boolean(active.legacy) === Boolean(legacy));
    };
    host.onModalStateChange = function () {
      const active = bundleModal.activeBundle();
      body.querySelectorAll(".bm-row").forEach(function (r) {
        r.classList.toggle("bm-selected", Boolean(active && r.dataset.bundleRow === active.name && (r.dataset.legacyProject === "1") === Boolean(active.legacy)));
      });
      body.querySelectorAll(".term.bundle").forEach(function (t) {
        t.classList.toggle("sel", Boolean(active && t.dataset.bundle === active.name && (t.dataset.legacyProject === "1") === Boolean(active.legacy)));
      });
    };

    const floating = window.WsTierInspector.floating(host);

    // Keep the graph's native horizontal scroll contract while allowing a
    // mouse to pan its background. Foreground controls retain their own
    // pointer behavior, and touch remains the browser's native swipe path.
    const panBlocked = ".node, .brow, .term, .tcube, .port, .pin, .whit, .dlg, button, select, option, input, textarea, a, .insp, .colhd, .sublbl, [role=\"listbox\"], [role=\"option\"]";
    let pan = null, suppressPanClickUntil = 0, suppressPanClickTarget = null;
    function clearPan(e) {
      if (!pan || (e && e.pointerId !== pan.pointerId)) return;
      const current = pan;
      pan = null;
      current.gscroll.classList.remove("tr-gscroll-panning");
      if (current.moved && e && e.type === "pointerup") {
        suppressPanClickUntil = Date.now() + 500;
        suppressPanClickTarget = current.gscroll;
      } else if (e && (e.type === "pointercancel" || e.type === "lostpointercapture")) {
        suppressPanClickUntil = 0;
        suppressPanClickTarget = null;
      }
      if (e && typeof current.gscroll.hasPointerCapture === "function" && current.gscroll.hasPointerCapture(current.pointerId)) {
        try { current.gscroll.releasePointerCapture(current.pointerId); } catch (error) { /* pointer already gone */ }
      }
    }
    function cancelPan(e) {
      if (!pan) {
        suppressPanClickUntil = 0;
        suppressPanClickTarget = null;
        return;
      }
      clearPan(e);
    }
    function panMove(e) {
      if (!pan || e.pointerId !== pan.pointerId) return;
      const dx = e.clientX - pan.startX, dy = e.clientY - pan.startY;
      if (!pan.active && (Math.abs(dx) >= 4 || Math.hypot(dx, dy) >= 4)) {
        pan.active = true;
        pan.moved = true;
        pan.gscroll.classList.add("tr-gscroll-panning");
        try { pan.gscroll.setPointerCapture(pan.pointerId); } catch (error) { /* synthetic pointer or pointer already gone */ }
      }
      if (pan.active) {
        e.preventDefault();
        pan.gscroll.scrollLeft = pan.startScrollLeft - dx;
        pan.gscroll.scrollTop = pan.startScrollTop - dy;
      }
    }
    function panDown(e) {
      const downGscroll = e.target.closest && e.target.closest(".gscroll");
      if (suppressPanClickUntil && (downGscroll !== suppressPanClickTarget || (e.target.closest && e.target.closest(panBlocked)))) {
        suppressPanClickUntil = 0;
        suppressPanClickTarget = null;
      }
      if (e.button !== 0 || (e.pointerType !== "mouse" && e.pointerType !== "pen")) return;
      const gscroll = e.target.closest && e.target.closest(".gscroll");
      if (!gscroll || !body.contains(gscroll) || (gscroll.scrollWidth <= gscroll.clientWidth && gscroll.scrollHeight <= gscroll.clientHeight) || e.target.closest(panBlocked)) return;
      if (e.target === gscroll) {
        const rect = gscroll.getBoundingClientRect();
        if (e.clientX < rect.left || e.clientX >= rect.left + gscroll.clientWidth || e.clientY < rect.top || e.clientY >= rect.top + gscroll.clientHeight) return;
      }
      pan = { gscroll: gscroll, pointerId: e.pointerId, startX: e.clientX, startY: e.clientY, startScrollLeft: gscroll.scrollLeft, startScrollTop: gscroll.scrollTop, active: false, moved: false };
    }
    function panClick(e) {
      if (!suppressPanClickUntil) return;
      if (Date.now() > suppressPanClickUntil || !suppressPanClickTarget || !e.target.closest || e.target.closest(".gscroll") !== suppressPanClickTarget) {
        suppressPanClickUntil = 0;
        suppressPanClickTarget = null;
        return;
      }
      suppressPanClickUntil = 0;
      suppressPanClickTarget = null;
      e.preventDefault();
      e.stopPropagation();
    }
    function lostPanCapture(e) { clearPan(e); }
    body.addEventListener("pointerdown", panDown);
    window.addEventListener("pointermove", panMove);
    window.addEventListener("pointerup", clearPan);
    window.addEventListener("pointercancel", cancelPan);
    body.addEventListener("click", panClick, true);
    body.addEventListener("lostpointercapture", lostPanCapture);

    function disposePan() {
      body.removeEventListener("pointerdown", panDown);
      window.removeEventListener("pointermove", panMove);
      window.removeEventListener("pointerup", clearPan);
      window.removeEventListener("pointercancel", cancelPan);
      body.removeEventListener("click", panClick, true);
      body.removeEventListener("lostpointercapture", lostPanCapture);
    }

    return {
      select: select,
      toggleNode: toggleNode,
      setHover: setHover,
      applyDrop: applyDrop,
      host: host,
      bundleModal: bundleModal,
      floating: floating,
      disposePan: disposePan
    };
  }

  window.WsSettingsTierRoutingActions = { create: create };
})();
