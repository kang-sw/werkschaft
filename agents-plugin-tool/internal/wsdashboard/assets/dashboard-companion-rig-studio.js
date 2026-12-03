(function (C) {
  "use strict";

  // Control-Rig & Pack Clip Studio coordinator: persistence (save/delete/VRMA
  // import), pack lifecycle boot, DOM event wiring, and window.WsRigStudio handle.
  const S = C?._rigStudio;
  if (typeof document === "undefined" || !S?.ui) return;

  const {
    SENTINEL_KEYS,
    EASING_OPTIONS,
    validateActionKey,
    validateDescription,
    isPackAuthorable,
    addKeyframeSnapshot,
    rescaleClipDuration,
    mergeManifestIntoItems,
    buildPutPayload,
    isReadOnlyClip,
    CLIP_V2_NOTICE,
    sanitizeKeyFromFilename
  } = C.rigStudio;

  const {
    SPEED_OPTIONS,
    DURATION_PRESETS,
    tr,
    ui,
    state,
    history,
    measureTimelineMetrics,
    showToast,
    showBanner,
    hideBanner,
    showErrorState,
    getSelectedItem,
    dirtyItems,
    customActionsList,
    currentSpeed,
    syncTopBar,
    applyTheme,
    applySlot,
    applyPipCollapsed,
    applyProp,
    applyMode,
    evaluateCurrentPose,
    clipDuration,
    canPlay,
    syncStageMode,
    renderPackMenu,
    renderRail,
    createSentinelOverride,
    selectClip,
    setPlaying,
    renderTimeline,
    updateTimelineTimeReadout,
    ensureKf,
    resetSentinelToBuiltin,
    renderInspector,
    syncInspectorValues,
    renderExpoStrip
  } = S;

  let stage = null;
  let broadcast = null;
  let inspectorSyncRaf = 0;
  try { if (typeof BroadcastChannel === "function") broadcast = new BroadcastChannel("ws-companion-packs"); } catch (_) {}

  function scheduleInspectorSync() {
    if (inspectorSyncRaf || state.inspectorTab !== "rig") return;
    inspectorSyncRaf = requestAnimationFrame(() => {
      inspectorSyncRaf = 0;
      syncInspectorValues?.();
    });
  }

  function isTextEditingTarget(target) {
    if (!target || typeof target !== "object") return false;
    if (target.isContentEditable) return true;
    const tag = String(target.tagName || "").toUpperCase();
    if (tag === "TEXTAREA" || tag === "SELECT") return true;
    if (tag === "INPUT") {
      const type = String(target.type || "text").toLowerCase();
      return type !== "range" && type !== "checkbox" && type !== "radio" && type !== "button" && type !== "submit";
    }
    return false;
  }

  function inferItemPropId(item, kfIdx) {
    if (item?.prop === "laptop" || item?.prop === "smartphone") return item.prop;
    if (item?.clip?.prop?.id === "laptop" || item?.clip?.prop?.id === "smartphone") return item.clip.prop.id;
    const kf = item?.clip?.keyframes?.[kfIdx] || item?.clip?.keyframes?.[0];
    const ta = kf?.target_attach;
    if (ta && typeof ta === "object") {
      for (const spec of Object.values(ta)) {
        const sp = String(spec?.space || "");
        if (sp.startsWith("prop:smartphone")) return "smartphone";
        if (sp.startsWith("prop:laptop")) return "laptop";
      }
    }
    return "";
  }

  function syncStageProp(propId) {
    state.propId = propId === "laptop" || propId === "smartphone" ? propId : "none";
    for (const b of ui.segProp.querySelectorAll("button")) b.classList.toggle("on", b.dataset.prop === state.propId);
    stage?.setProp(state.propId);
  }

  function applyHistoryStep(dir) {
    if (!state.packInfo || !ui.errorSec.hidden) return false;
    const prevKey = state.selectedKey;
    const res = dir === "redo" ? history.redo() : history.undo();
    if (!res) return false;
    if (res.kind === "calibration") {
      stage?.setCalibration(state.calibration);
      if (state.inspectorTab === "rig") renderInspector();
      syncTopBar();
      evaluateCurrentPose();
      return true;
    }
    const wantKey = res.selection?.selectedKey || res.key || state.selectedKey || "idle";
    if (wantKey && state.items.has(wantKey)) state.selectedKey = wantKey;
    else if (!state.items.has(state.selectedKey)) state.selectedKey = "idle";

    const item = getSelectedItem();
    if (prevKey !== state.selectedKey) {
      setPlaying(false);
      if (item?.kind !== "vrma") stage?.stopVrma();
      else if (item.vrmaBuffer && stage) {
        Promise.resolve(stage.loadVrmaBuffer(item.vrmaBuffer, !!item.loop)).catch(err => {
          showBanner(err?.message || tr("js.companion.rig_studio.err.load_clip", item.key), { error: true });
        });
      }
    }
    if (item?.kind === "clip" && item.clip?.keyframes?.length) {
      const wantKf = Number.isInteger(res.selection?.selectedKfIdx) ? res.selection.selectedKfIdx : state.selectedKfIdx;
      state.selectedKfIdx = Math.max(0, Math.min(wantKf, item.clip.keyframes.length - 1));
      const dur = Math.max(0.1, Number(item.clip.duration_s) || 1.4);
      state.playTime = Math.max(0, Math.min(dur, state.playTime));
    } else {
      state.selectedKfIdx = 0;
    }
    const wantProp = inferItemPropId(item, state.selectedKfIdx);
    syncStageProp(wantProp || state.propId);
    if (item?.kind === "vrma") stage?.setVrmaLoop?.(!!item.loop);
    syncStageMode();
    renderRail();
    renderTimeline();
    renderInspector();
    renderExpoStrip();
    syncTopBar();
    S.author?.restore();
    evaluateCurrentPose();
    return true;
  }

  function snapDragPlayheadToKf(item) {
    if (!item || item.kind !== "clip" || !item.clip?.keyframes?.length) return null;
    const wasPlaying = state.playing;
    if (wasPlaying) setPlaying(false);
    const kf = item.clip.keyframes[state.selectedKfIdx] || item.clip.keyframes[0];
    if (!kf) return null;
    const snapped = Number.isFinite(kf.t) && Math.abs(state.playTime - kf.t) > 1e-4;
    if (snapped) {
      const dur = Math.max(0.1, Number(item.clip.duration_s) || 1.4);
      state.playTime = Math.max(0, Math.min(dur, kf.t));
      updateTimelineTimeReadout(dur);
    }
    if (wasPlaying || snapped) evaluateCurrentPose();
    return kf;
  }

  function notifyBroadcast(packId, rev) {
    try { broadcast?.postMessage({ type: "companion-packs-changed", pack: packId, rev }); } catch (_) {}
  }

  function isReadOnlyKey(key) {
    return isReadOnlyClip(state.items.get(key));
  }

  let explicitSave;
  function saveAllDirty() {
    if (!explicitSave) explicitSave = (S.author ? S.author.flush() : saveDirtyBatch())
      .then(() => showToast(tr("js.companion.rig_studio.toast.saved")))
      .finally(() => { explicitSave = null; });
    return explicitSave;
  }

  async function saveDirtyBatch(scope = "all") {
    if (!state.packInfo) return;
    history.flushPendingTx();
    const dirty = dirtyItems().filter(item => !isReadOnlyClip(item) && (scope === "all" || item.kind === "clip-v2"));
    if (!dirty.length && !(scope === "all" && state.calibrationDirty)) return;
    const packId = state.packInfo.id;
    state.saving = true;
    syncTopBar();
    try {
      // Validate the complete batch before any clip or calibration is written.
      for (const item of dirty) {
        if (item.isSentinel) continue;
        if (!validateActionKey(item.key).ok) throw new Error(tr("js.companion.rig_studio.err.bad_key"));
        if (!validateDescription(item.description || "").ok) throw new Error(tr("js.companion.rig_studio.err.bad_desc"));
      }
      for (const item of dirty) {
        S.author?.assertIdle();
        if (isReadOnlyClip(item)) continue;
        const submitted = C.rigStudioHistory.cloneItemSlice(item);
        submitted.diskInvalid = false;
        submitted.saved = true;
        const v2 = item.kind === "clip-v2";
        const body = v2 ? S.author.buildPayload(submitted) : buildPutPayload(submitted);
        const epoch = state.revEpoch || 0;
        let response;
        try { response = await fetch("/api/companion/packs/" + encodeURIComponent(packId) + (v2 ? "/clips-v2/" : "/clips/") + encodeURIComponent(item.key), {
          method: "PUT", credentials: "same-origin",
          headers: { "Content-Type": "application/json", "If-Match": '"' + state.rev + '"' },
          body: JSON.stringify(body)
        }); } catch (error) { if (v2) S.author?.saveSettled(submitted); throw error; }
        const data = await response.json().catch(() => null);
        if (v2) S.author?.saveSettled(submitted, response.ok ? data?.pack?.rev : undefined);
        if (!response.ok) {
          if (response.status === 409 || response.status === 412) throw Object.assign(new Error(data?.error || tr("js.companion.rig_studio.err.conflict")), { reload: true });
          throw new Error(data?.error || ("Save failed (" + response.status + ")"));
        }
        if (state.packInfo?.id !== packId) return;
        // An SSE revision received during this PUT is newer than its submitted base.
        if ((state.revEpoch || 0) === epoch) {
          if (data?.pack?.rev) state.rev = data.pack.rev;
          if (data?.pack) state.packInfo = data.pack;
        }
        const live = state.items.get(item.key);
        if (live && (live.remoteEpoch || 0) === (submitted.remoteEpoch || 0)) {
          live.saved = true;
          live.rawEntry = body.entry;
          if (JSON.stringify(live.clip) === JSON.stringify(submitted.clip)) live.diskInvalid = false;
          history.recordSavedItem(live, submitted);
          if (v2) S.author?.saved(item.key);
        }
      }
      if (scope === "all" && state.calibrationDirty) {
        S.author?.assertIdle();
        const submitted = JSON.parse(JSON.stringify(state.calibration));
        const epoch = state.revEpoch || 0;
        const response = await fetch("/api/companion/packs/" + encodeURIComponent(packId) + "/calibration", {
          method: "PUT", credentials: "same-origin",
          headers: { "Content-Type": "application/json", "If-Match": '"' + state.rev + '"' },
          body: JSON.stringify(submitted)
        });
        const data = await response.json().catch(() => null);
        if (!response.ok) {
          if (response.status === 409 || response.status === 412) throw Object.assign(new Error(data?.error || tr("js.companion.rig_studio.err.conflict")), { reload: true });
          throw new Error(data?.error || ("Calibration save failed (" + response.status + ")"));
        }
        if (state.packInfo?.id !== packId) return;
        if ((state.revEpoch || 0) === epoch) {
          if (data?.pack?.rev) state.rev = data.pack.rev;
          if (data?.pack) state.packInfo = data.pack;
        }
        history.recordSavedCalibration(submitted);
      }
      notifyBroadcast(packId, state.rev);
      renderRail(); renderExpoStrip();
      S.author?.time();
    } catch (error) {
      showBanner(error?.message || "Save failed", { error: true, reload: !!error?.reload });
      throw error;
    } finally { state.saving = false; syncTopBar(); }
  }

  async function deleteClipFromPack(item) {
    if (!state.packInfo || !item?.saved || isReadOnlyClip(item) || isReadOnlyKey(item.key)) return;
    hideBanner();
    try {
      const resp = await fetch("/api/companion/packs/" + encodeURIComponent(state.packInfo.id) + (item.kind === "clip-v2" ? "/clips-v2/" : "/clips/") + encodeURIComponent(item.key), {
        method: "DELETE",
        credentials: "same-origin",
        headers: { "If-Match": '"' + state.rev + '"' }
      });
      const data = await resp.json().catch(() => null);
      if (resp.status === 412 || resp.status === 409) {
        showBanner(data?.error || tr("js.companion.rig_studio.err.conflict"), { error: true, reload: true });
        return;
      }
      if (!resp.ok) {
        showBanner(data?.error || ("Delete failed (" + resp.status + ")"), { error: true });
        return;
      }
      if (data?.pack?.rev) state.rev = data.pack.rev;
      if (data?.pack) state.packInfo = data.pack;
      history.pruneKey(item.key);
      if (item.isSentinel) {
        resetSentinelToBuiltin(item);
        item.dirty = false;
        history.recordSavedItem(item);
      } else {
        state.items.delete(item.key);
        history.removeSavedItem(item.key);
        state.selectedKey = "idle";
      }
      notifyBroadcast(state.packInfo.id, state.rev);
      showToast(tr("js.companion.rig_studio.toast.deleted", item.key));
      await selectClip(state.selectedKey);
    } catch (err) {
      showBanner(err?.message || "Delete failed", { error: true });
    }
  }

  function syncImportModalState() {
    const key = ui.impKeyInp.value.trim();
    const isSent = SENTINEL_KEYS.includes(key);
    const existing = state.items.get(key);
    const existsSaved = !!(existing && existing.saved);
    ui.impSentinelRow.hidden = !isSent;
    ui.impSentinelSwt.classList.toggle("on", ui.impSentinelChk.checked);
    ui.impReplaceRow.hidden = !existsSaved;
    ui.impReplaceSwt.classList.toggle("on", ui.impReplaceChk.checked);
    const keyOk = validateActionKey(key).ok;
    const readOnly = isReadOnlyKey(key) || state.items.get(key)?.kind === "clip-v2";
    if (readOnly) {
      ui.impErr.textContent = CLIP_V2_NOTICE;
      ui.impErr.hidden = false;
    } else if (ui.impErr.textContent === CLIP_V2_NOTICE) {
      ui.impErr.hidden = true;
    }
    const ok = !!state.pendingVrmaFile && keyOk && !readOnly && (!isSent || ui.impSentinelChk.checked) && (!existsSaved || ui.impReplaceChk.checked);
    ui.impSubmit.disabled = !ok;
  }

  async function submitVrmaImport() {
    if (!state.packInfo || !state.pendingVrmaFile) return;
    const key = ui.impKeyInp.value.trim();
    if (isReadOnlyKey(key) || state.items.get(key)?.kind === "clip-v2") {
      syncImportModalState();
      return;
    }
    const qs = new URLSearchParams({ key });
    if (ui.impReplaceChk.checked) qs.set("replace", "1");
    if (SENTINEL_KEYS.includes(key) && ui.impSentinelChk.checked) qs.set("sentinel", "1");
    ui.impErr.hidden = true;
    ui.impSubmit.disabled = true;
    try {
      const resp = await fetch("/api/companion/packs/" + encodeURIComponent(state.packInfo.id) + "/clips/import-vrma?" + qs.toString(), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "model/gltf-binary", "If-Match": '"' + state.rev + '"' },
        body: state.pendingVrmaFile
      });
      const data = await resp.json().catch(() => null);
      if (resp.status === 412 || resp.status === 409) {
        ui.impErr.textContent = data?.error || tr("js.companion.rig_studio.err.conflict");
        ui.impErr.hidden = false;
        if (resp.status === 412) showBanner(data?.error || tr("js.companion.rig_studio.err.conflict"), { error: true, reload: true });
        return;
      }
      if (!resp.ok) {
        ui.impErr.textContent = data?.error || ("Import failed (" + resp.status + ")");
        ui.impErr.hidden = false;
        return;
      }
      if (data?.pack?.rev) state.rev = data.pack.rev;
      if (data?.pack) state.packInfo = data.pack;
      ui.importScrim.hidden = true;
      state.pendingVrmaFile = null;
      notifyBroadcast(state.packInfo.id, state.rev);
      await reloadPackCatalogOnly(key, { preserveDirty: true, replaceKey: key });
      showToast(tr("js.companion.rig_studio.toast.imported", key));
    } catch (err) {
      ui.impErr.textContent = err?.message || "Import failed";
      ui.impErr.hidden = false;
    } finally {
      syncImportModalState();
    }
  }

  function populateItemsFromManifest(manifest, opts) {
    const res = mergeManifestIntoItems(state.items, manifest, {
      preserveDirty: !!opts?.preserveDirty,
      replaceKey: opts?.replaceKey || "",
      calibration: state.calibration,
      calibrationDirty: state.calibrationDirty
    });
    state.calibration = res.calibration;
    state.calibrationDirty = res.calibrationDirty;
    if (!opts?.preserveDirty) {
      history.reset();
      history.syncSavedBaselinesFromCurrent();
    } else {
      if (opts?.replaceKey) history.pruneKey(opts.replaceKey);
      for (const it of state.items.values()) {
        if (isReadOnlyClip(it)) history.pruneKey(it.key);
        if (!it.dirty) history.recordSavedItem(it);
      }
      if (!state.calibrationDirty) history.recordSavedCalibration(state.calibration);
    }
  }

  async function reloadPackCatalogOnly(focusKey, opts) {
    const resp = await fetch("/api/companion/packs/" + encodeURIComponent(state.packInfo.id) + "/pack.json?rev=" + encodeURIComponent(state.rev), { credentials: "same-origin" });
    if (!resp.ok) throw new Error("Failed to load pack.json");
    state.manifest = await resp.json();
    populateItemsFromManifest(state.manifest, opts);
    stage?.setCalibration(state.calibration);
    await selectClip(focusKey || state.selectedKey || "idle");
  }

  async function loadPackAndBoot(requestedId) {
    hideBanner();
    ui.vpLoading.hidden = false;
    const catResp = await fetch("/api/companion/packs", { credentials: "same-origin", cache: "no-store" });
    if (!catResp.ok) {
      showErrorState(tr("js.companion.rig_studio.error_title"), tr("js.companion.rig_studio.err.load_packs"), []);
      return;
    }
    const cat = await catResp.json();
    state.packs = Array.isArray(cat?.packs) ? cat.packs : [];
    const authorable = state.packs.filter(p => p.renderer === "vrm");

    let target = null;
    if (requestedId) {
      target = state.packs.find(p => p.id === requestedId) || null;
      const check = isPackAuthorable(target);
      if (!check.ok && target?.renderer !== "vrm") {
        ui.packName.textContent = requestedId;
        ui.packDot.classList.add("warn");
        const PACK_REASON_KEYS = {
          not_found: "js.companion.rig_studio.err.pack_not_found",
          builtin: "js.companion.rig_studio.err.pack_builtin",
          not_vrm: "js.companion.rig_studio.err.pack_not_vrm",
          remote: "js.companion.rig_studio.err.pack_remote"
        };
        const reasonKey = PACK_REASON_KEYS[check.reason] || "js.companion.rig_studio.err.pack_not_found";
        showErrorState(tr("js.companion.rig_studio.error_title"), tr(reasonKey, requestedId), authorable);
        return;
      }
    } else {
      target = authorable[0] || null;
      if (!target) {
        ui.packName.textContent = "—";
        ui.packDot.classList.add("warn");
        showErrorState(tr("js.companion.rig_studio.error_title"), tr("js.companion.rig_studio.err.no_vrm_pack"), []);
        return;
      }
    }

    ui.errorSec.hidden = true;
    ui.work.hidden = false;
    state.packInfo = target;
    state.rev = target.rev || "";
    ui.packName.textContent = target.name || target.id;
    ui.packDot.classList.remove("warn");
    renderPackMenu(authorable);

    const mResp = await fetch("/api/companion/packs/" + encodeURIComponent(target.id) + "/pack.json?rev=" + encodeURIComponent(state.rev), { credentials: "same-origin" });
    if (!mResp.ok) {
      showErrorState(tr("js.companion.rig_studio.error_title"), tr("js.companion.rig_studio.err.load_packs"), authorable);
      return;
    }
    state.manifest = await mResp.json();
    populateItemsFromManifest(state.manifest);
    for (const item of state.items.values()) item.readOnly = !isPackAuthorable(target).ok;
    void S.author?.pack();

    if (!stage) {
      stage = C.rigStudioStage.createStage({
        canvas: ui.canvas,
        overlaySvg: ui.overlay,
        viewportEl: ui.vp,
        pipViewEl: ui.pipView,
        getSpeed: () => currentSpeed(),
        onGizmoSelect: ({ mode, side }) => {
          if (getSelectedItem()?.kind === "clip-v2") return;
          if (isReadOnlyClip(getSelectedItem())) return;
          state.mode = mode;
          if (side) state.handSide = side;
          applyMode(mode);
          if (state.inspectorTab === "rig") renderInspector();
        },
        onGizmoDragState: dragging => {
          if (getSelectedItem()?.kind === "clip-v2") { S.author?.gizmoState(dragging); return; }
          if (dragging) {
            if (isReadOnlyClip(getSelectedItem())) return;
            if (state.mode === "prop") {
              history.beginTx({ kind: "calibration" });
            } else {
              const item = getSelectedItem();
              if (item && item.kind === "clip" && item.clip) {
                snapDragPlayheadToKf(item);
                history.beginTx({ kind: "item", key: item.key });
              }
            }
          } else {
            history.commitTx();
            syncTopBar();
            if (state.inspectorTab === "rig") syncInspectorValues?.();
          }
        },
        onGizmoDrag: ev => {
          const item = getSelectedItem();
          if (item?.kind === "clip-v2") { S.author?.gizmoMove(); return; }
          if (isReadOnlyClip(item)) return;
          if (ev.kind === "prop") {
            if (!state.calibration.props) state.calibration.props = {};
            if (!state.calibration.props[ev.propId]) state.calibration.props[ev.propId] = { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 };
            state.calibration.props[ev.propId].offset = ev.offset;
            const wasDirty = state.calibrationDirty;
            history.syncCalibrationDirty();
            stage.setCalibration(state.calibration);
            if (state.calibrationDirty !== wasDirty) syncTopBar();
            evaluateCurrentPose();
            scheduleInspectorSync();
            return;
          }
          if (!snapDragPlayheadToKf(item)) return;
          const kf = ensureKf(item);
          if (!kf) return;
          if (ev.kind === "ik") kf.hands[ev.side].ik = ev.value;
          else if (ev.kind === "pole") kf.hands[ev.side].pole = ev.value;
          else if (ev.kind === "look") { kf.head.yaw_deg = ev.value.yaw_deg; kf.head.pitch_deg = ev.value.pitch_deg; }
          const wasDirty = item.dirty;
          history.syncItemDirty(item);
          if (item.dirty !== wasDirty) syncTopBar();
          evaluateCurrentPose();
          scheduleInspectorSync();
        },
        onPlayStep: (dtOrTime, vrmaFinished, kind) => {
          const item = getSelectedItem();
          if (kind === "vrma" || item?.kind === "vrma") {
            if (!item || item.kind !== "vrma") { setPlaying(false); return; }
            const dur = Math.max(0.1, Number(item.duration_s) || 1.4);
            state.playTime = Math.max(0, Math.min(dur, Number(dtOrTime) || 0));
            if (vrmaFinished) setPlaying(false);
            updateTimelineTimeReadout(dur);
            return;
          }
          if (item?.kind === "clip-v2") {
            const asset = item.v2Asset;
            if (!asset) { setPlaying(false); return; }
            const { duration, loop } = asset;
            state.v2Total += dtOrTime * currentSpeed();
            if (loop === null && state.v2Total >= duration) {
              state.v2Total = duration;
              setPlaying(false);
            }
            const totalMs = state.v2Total * 1000;
            state.playTime = loop && totalMs >= loop[1]
              ? (loop[0] + (totalMs - loop[0]) % (loop[1] - loop[0])) / 1000
              : state.v2Total;
            updateTimelineTimeReadout(duration);
            evaluateCurrentPose(dtOrTime);
            return;
          }
          if (!item || item.kind !== "clip" || !item.clip) { setPlaying(false); return; }
          const dur = Math.max(0.1, Number(item.clip.duration_s) || 1.4);
          state.playTime += dtOrTime * currentSpeed();
          if (state.playTime >= dur) {
            if (item.loop) state.playTime = state.playTime % dur;
            else { state.playTime = dur; setPlaying(false); }
          }
          updateTimelineTimeReadout(dur);
          evaluateCurrentPose();
        }
      });
      S.stage = stage;
      stage.setTheme(state.theme);
      stage.setSlot(state.slotPx);
      stage.setPipCollapsed?.(state.pipCollapsed);
    }

    const modelUrl = "/api/companion/packs/" + encodeURIComponent(target.id) + "/assets/" + encodeURIComponent(state.manifest.model) + "?rev=" + encodeURIComponent(state.rev);
    try {
      state.vrmMeta = await stage.loadVrm(modelUrl, state.manifest.expressionMap, state.calibration);
      ui.vpLoading.hidden = true;
      if (state.vrmMeta) {
        const verLabel = state.vrmMeta.isVrm0 ? "VRM 0.x" : "VRM 1.0";
        const armCm = Math.round(((state.vrmMeta.chains?.right?.chainLen || 0.48)) * 100);
        ui.kitChip.textContent = verLabel + " · arm " + armCm + "cm";
        ui.kitChip.hidden = false;
      }
    } catch (err) {
      ui.vpLoading.textContent = tr("js.companion.rig_studio.err.load_vrm");
      showBanner(err?.message || tr("js.companion.rig_studio.err.load_vrm"), { error: true });
    }

    const firstAction = customActionsList()[0];
    await selectClip(firstAction ? firstAction.key : "idle");
  }

  function wireEvents() {
    ui.packPill.addEventListener("click", () => {
      const open = !ui.packMenu.hidden;
      ui.packMenu.hidden = open;
      ui.packPill.setAttribute("aria-expanded", String(!open));
    });
    document.addEventListener("click", ev => {
      if (!ui.packMenu.hidden && !ui.packPill.contains(ev.target) && !ui.packMenu.contains(ev.target)) {
        ui.packMenu.hidden = true;
        ui.packPill.setAttribute("aria-expanded", "false");
      }
    });
    ui.bannerDismiss.addEventListener("click", hideBanner);
    ui.bannerReload.addEventListener("click", () => loadPackAndBoot(state.packInfo?.id || state.boot.packId));

    ui.segModes.addEventListener("click", ev => {
      const btn = ev.target.closest("button[data-mode]");
      if (btn) applyMode(btn.dataset.mode);
    });
    ui.segSlot.addEventListener("click", ev => {
      const btn = ev.target.closest("button[data-slot]");
      if (btn) applySlot(Number(btn.dataset.slot));
    });
    ui.segProp.addEventListener("click", ev => {
      const btn = ev.target.closest("button[data-prop]");
      if (btn) applyProp(btn.dataset.prop);
    });
    ui.segTheme.addEventListener("click", ev => {
      const btn = ev.target.closest("button[data-theme]");
      if (btn) applyTheme(btn.dataset.theme);
    });
    ui.btnCamReset.addEventListener("click", () => stage?.resetCamera());
    ui.btnVpCreateOverride?.addEventListener("pointerdown", ev => ev.stopPropagation());
    ui.btnVpCreateOverride?.addEventListener("click", () => createSentinelOverride?.());
    ui.pipCard?.addEventListener("pointerdown", ev => ev.stopPropagation());
    ui.btnPipToggle?.addEventListener("click", () => applyPipCollapsed?.(!state.pipCollapsed));

    ui.btnPlay.addEventListener("click", () => {
      const item = getSelectedItem();
      if (!canPlay(item)) return;
      const dur = clipDuration(item);
      if (!state.playing && !item.v2Asset?.loop && state.playTime >= dur - 0.01) {
        state.playTime = 0;
        state.v2Total = 0;
        if (item.kind === "vrma") stage?.seekVrma(0);
      }
      setPlaying(!state.playing);
    });
    ui.btnLoop.addEventListener("click", () => {
      const item = getSelectedItem();
      if (!item || isReadOnlyClip(item) || item.kind === "builtin" || item.kind === "clip-v2") return;
      history.runTx({ kind: "item", key: item.key }, () => {
        item.loop = !item.loop;
        if (item.clip) item.clip.loop = item.loop;
        if (item.kind === "vrma") stage?.setVrmaLoop?.(item.loop);
        history.syncItemDirty(item);
      });
      renderTimeline(); syncTopBar();
    });
    ui.pSpeed.addEventListener("click", () => {
      state.speedIdx = (state.speedIdx + 1) % SPEED_OPTIONS.length;
      ui.vSpeed.textContent = currentSpeed().toFixed(1) + "x";
    });
    ui.pDur.addEventListener("click", () => {
      const item = getSelectedItem();
      if (!item || isReadOnlyClip(item) || item.kind !== "clip" || !item.clip) return;
      history.runTx({ kind: "item", key: item.key }, () => {
        const cur = Number(item.clip.duration_s) || 1.4;
        const idx = DURATION_PRESETS.findIndex(d => Math.abs(d - cur) < 0.05);
        const next = DURATION_PRESETS[(idx + 1) % DURATION_PRESETS.length];
        rescaleClipDuration(item.clip, next);
        item.duration_s = next;
        state.playTime = Math.min(state.playTime, next);
        history.syncItemDirty(item);
      });
      renderTimeline(); syncTopBar(); evaluateCurrentPose();
    });
    ui.pEase.addEventListener("click", () => {
      const item = getSelectedItem();
      if (!item || isReadOnlyClip(item) || item.kind !== "clip" || !item.clip) return;
      history.runTx({ kind: "item", key: item.key }, () => {
        const idx = EASING_OPTIONS.indexOf(item.clip.easing || "ease_in_out");
        item.clip.easing = EASING_OPTIONS[(idx + 1) % EASING_OPTIONS.length];
        history.syncItemDirty(item);
      });
      renderTimeline(); syncTopBar(); evaluateCurrentPose();
    });
    ui.btnSnap.addEventListener("click", () => {
      const item = getSelectedItem();
      if (!item || isReadOnlyClip(item) || item.kind !== "clip" || !item.clip) return;
      const sample = C.vrmClip.sampleClip(item.clip, state.playTime, { loop: !!item.loop });
      let res = null;
      history.beginTx({ kind: "item", key: item.key });
      try {
        res = addKeyframeSnapshot(item.clip, state.playTime, sample);
        if (!res.ok) {
          history.cancelTx();
          showToast(tr("js.companion.rig_studio.err.max_kf"));
          return;
        }
        state.selectedKfIdx = res.index;
        history.syncItemDirty(item);
        history.commitTx({ nextKey: item.key, selectedKey: item.key, selectedKfIdx: res.index });
      } catch (err) {
        history.cancelTx();
        throw err;
      }
      renderTimeline(); renderInspector(); syncTopBar(); evaluateCurrentPose();
    });

    // Scrubber pointer drag on track (cache lane rect on pointerdown to avoid per-move reflows)
    let scrubbing = false;
    let scrubLaneLeft = 0;
    let scrubLaneWidth = 0;
    const scrubAt = clientX => {
      const item = getSelectedItem();
      if (!canPlay(item) || !scrubLaneWidth) return;
      const dur = clipDuration(item);
      const u = Math.max(0, Math.min(1, (clientX - scrubLaneLeft) / scrubLaneWidth));
      state.playTime = item.kind === "clip-v2" ? u * dur : Number((u * dur).toFixed(2));
      state.v2Total = state.playTime;
      updateTimelineTimeReadout(dur);
      if (item.kind === "vrma") stage?.seekVrma(state.playTime);
      else evaluateCurrentPose();
    };
    ui.track.addEventListener("pointerdown", ev => {
      if (ev.target.closest(".rs-kfc")) return;
      measureTimelineMetrics?.();
      const rect = ui.lane.getBoundingClientRect();
      scrubLaneLeft = rect.left;
      scrubLaneWidth = rect.width;
      scrubbing = true;
      setPlaying(false);
      scrubAt(ev.clientX);
    });
    window.addEventListener("pointermove", ev => { if (scrubbing) scrubAt(ev.clientX); });
    const stopScrub = () => { scrubbing = false; };
    window.addEventListener("pointerup", stopScrub);
    window.addEventListener("pointercancel", stopScrub);

    ui.btnUndo?.addEventListener("click", () => applyHistoryStep("undo"));
    ui.btnRedo?.addEventListener("click", () => applyHistoryStep("redo"));
    document.addEventListener("keydown", ev => {
      if (state.saving || !state.packInfo || !ui.errorSec.hidden) return;
      if (!ui.exportScrim.hidden || !ui.importScrim.hidden) return;
      if (history.isGestureTxActive?.()) return;
      if (ev.altKey) return;
      const mod = ev.metaKey || ev.ctrlKey;
      if (!mod) return;
      if (isTextEditingTarget(ev.target) || isTextEditingTarget(document.activeElement)) return;
      const k = String(ev.key || "").toLowerCase();
      if (k === "z" && !ev.shiftKey) {
        if (history.canUndo()) {
          ev.preventDefault();
          applyHistoryStep("undo");
        }
      } else if ((k === "z" && ev.shiftKey) || (k === "y" && ev.ctrlKey && !ev.metaKey && !ev.shiftKey)) {
        if (history.canRedo()) {
          ev.preventDefault();
          applyHistoryStep("redo");
        }
      }
    });

    for (const tabBtn of document.querySelectorAll(".rs-tab")) {
      tabBtn.addEventListener("click", () => {
        state.inspectorTab = tabBtn.dataset.tab === "agent" ? "agent" : "rig";
        for (const b of document.querySelectorAll(".rs-tab")) {
          const on = b.dataset.tab === state.inspectorTab;
          b.classList.toggle("on", on);
          b.setAttribute("aria-selected", String(on));
        }
        renderInspector();
      });
    }
    ui.expoStrip.addEventListener("click", () => {
      const agentTab = document.querySelector('.rs-tab[data-tab="agent"]');
      agentTab?.click();
    });

    ui.btnSave.addEventListener("click", () => { void saveAllDirty().catch(() => {}); });

    // Export modal
    ui.btnExport.addEventListener("click", () => {
      const item = getSelectedItem();
      if (!item || isReadOnlyClip(item) || item.kind !== "clip" || !item.clip) return;
      ui.mdTitle.textContent = item.key + ".clip.json";
      ui.mdPre.textContent = JSON.stringify(item.clip, null, 2);
      ui.exportScrim.hidden = false;
    });
    ui.mdClose.addEventListener("click", () => { ui.exportScrim.hidden = true; });
    ui.mdCopy.addEventListener("click", () => {
      navigator.clipboard?.writeText(ui.mdPre.textContent || "").then(() => showToast(tr("js.companion.rig_studio.toast.copied"))).catch(() => {});
    });
    ui.mdDownload.addEventListener("click", () => {
      const item = getSelectedItem();
      if (!item?.clip || isReadOnlyClip(item)) return;
      const blob = new Blob([JSON.stringify(item.clip, null, 2) + "\n"], { type: "application/json" });
      const a = document.createElement("a");
      a.href = URL.createObjectURL(blob);
      a.download = item.key + ".clip.json";
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 1000);
    });

    // Import .vrma modal
    ui.btnImport.addEventListener("click", () => {
      state.pendingVrmaFile = null;
      ui.impFileName.textContent = "";
      ui.impKeyInp.value = "";
      ui.impSentinelChk.checked = false;
      ui.impReplaceChk.checked = false;
      ui.impErr.hidden = true;
      syncImportModalState();
      ui.importScrim.hidden = false;
    });
    ui.impPickBtn.addEventListener("click", () => ui.vrmaFileInput.click());
    ui.vrmaFileInput.addEventListener("change", () => {
      const f = ui.vrmaFileInput.files?.[0];
      ui.vrmaFileInput.value = "";
      if (!f) return;
      state.pendingVrmaFile = f;
      ui.impFileName.textContent = f.name;
      if (!ui.impKeyInp.value.trim()) ui.impKeyInp.value = sanitizeKeyFromFilename(f.name);
      syncImportModalState();
    });
    ui.impKeyInp.addEventListener("input", syncImportModalState);
    ui.impSentinelChk.addEventListener("change", syncImportModalState);
    ui.impReplaceChk.addEventListener("change", syncImportModalState);
    ui.impCancel.addEventListener("click", () => { ui.importScrim.hidden = true; });
    ui.impSubmit.addEventListener("click", submitVrmaImport);
  }

  Object.assign(S, { deleteClipFromPack, saveDirtyBatch, loadPackAndBoot, isPackAuthorable });

  // Automation / QA handle
  window.WsRigStudio = {
    getState() {
      return {
        packId: state.packInfo?.id || "",
        rev: state.rev,
        selectedKey: state.selectedKey,
        dirtyCount: dirtyItems().length + (state.calibrationDirty ? 1 : 0),
        itemKeys: Array.from(state.items.keys()),
        theme: state.theme,
        slotPx: state.slotPx,
        propId: state.propId,
        mode: state.mode,
        pipCollapsed: state.pipCollapsed,
        stage: stage?.getDebugState?.() || null,
        history: history.getDebugState(),
        errorVisible: !ui.errorSec.hidden
      };
    },
    selectClip,
    applyTheme,
    applySlot,
    applyPipCollapsed,
    applyProp,
    applyMode,
    undo: () => applyHistoryStep("undo"),
    redo: () => applyHistoryStep("redo"),
    saveAllDirty
  };

  wireEvents();
  applyTheme(state.theme);
  applySlot(state.slotPx);
  applyMode("ik");
  (async () => {
    if (state.boot.authorURL) {
      try {
        const author = await import(state.boot.authorURL);
        C.createStudioStageAuthoring = author.createStudioStageAuthoring;
        S.author = author.mountStudioWorkspace(S, C.clipV2);
      } catch (error) { showBanner(error?.message || "Studio authoring failed to load", { error: true }); }
    }
    await loadPackAndBoot(state.boot.packId || "");
  })();
})(window.WsCompanion);


(function () {
  var root = document.documentElement, menu = document.getElementById("desktop-menu"), caps = document.getElementById("desktop-caps");
  var maxBtn = caps ? caps.querySelector(".desktop-cap.max") : null, lastMaximized = null;
  var commands = { minimize: "minimize", "toggle-maximize": "toggleMaximize", close: "close" };
  if (menu) menu.addEventListener("click", function () {
    if (!root.hasAttribute("data-desktop-titlebar") || !window.__wsDesktopTitlebar) return;
    var r = menu.getBoundingClientRect();
    window.__wsDesktopTitlebar.popup({ x: r.left, y: r.bottom });
  });
  if (caps) caps.addEventListener("click", function (e) {
    if (root.getAttribute("data-desktop-titlebar") !== "linux" || !window.__wsDesktopTitlebar) return;
    var btn = e.target && e.target.closest ? e.target.closest(".desktop-cap[data-cap]") : null;
    var fn = btn ? commands[btn.getAttribute("data-cap")] : null;
    if (fn && typeof window.__wsDesktopTitlebar[fn] === "function") window.__wsDesktopTitlebar[fn]();
  });
  window.addEventListener("ws-titlebar-change", function (e) {
    if (!root.hasAttribute("data-desktop-titlebar")) return;
    var detail = e.detail || {};
    var inset = Number(detail.inset), value = inset + "px";
    if (Number.isFinite(inset) && inset >= 0 && root.style.getPropertyValue("--desktop-caption-inset") !== value) root.style.setProperty("--desktop-caption-inset", value);
    if (typeof detail.maximized === "boolean" && detail.maximized !== lastMaximized) {
      lastMaximized = detail.maximized;
      if (detail.maximized) root.setAttribute("data-desktop-maximized", "1");
      else root.removeAttribute("data-desktop-maximized");
      if (maxBtn) maxBtn.setAttribute("aria-label", detail.maximized ? "Restore" : "Maximize");
    }
  });
})();
