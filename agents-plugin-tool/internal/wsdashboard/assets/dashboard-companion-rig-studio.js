(function (C) {
  "use strict";

  // Control-Rig Studio 4-pane workbench bootstrap, persistence, and bridge.
  // Coordinates 3D stage, history, timeline, BroadcastChannel sync, and mounts
  // the TypeScript author workspace (deck, Mode A/B/C/D drawer, modals, chat).

  const rs = C.rigStudio || {};
  const {
    SENTINEL_KEYS = [],
    SENTINEL_DEFAULTS = {},
    validateActionKey,
    validateDescription,
    isPackAuthorable,
    buildPutPayload,
    mergeManifestIntoItems
  } = rs;

  const BROADCAST_CHANNEL = "ws-companion-packs";
  const boot = window.WsRigStudioBoot || {};

  const selectionStorageKey = "ws.rig-studio.last-selection.v1";
  function readSelection() {
    try {
      const saved = JSON.parse(window.localStorage.getItem(selectionStorageKey));
      return saved && typeof saved === "object" ? saved : {};
    } catch (_) { return {}; }
  }
  function rememberSelection(clipKey = "") {
    try {
      window.localStorage.setItem(selectionStorageKey, JSON.stringify({ packId: state.packInfo.id, clipKey }));
    } catch (_) {}
  }

  function tr(key, ...args) {
    if (typeof window.wsT === "function") return window.wsT(key, ...args);
    let out = key;
    for (let i = 0; i < args.length; i++) out = out.replace("{" + i + "}", String(args[i]));
    return out;
  }

  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  }

  function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }

  const byId = id => document.getElementById(id);

  const ui = {
    app: byId("studioApp"),
    packPill: byId("packPill"),
    packDot: byId("packDot"),
    packName: byId("packName"),
    packBadge: byId("packBadge"),
    topLiveBadge: byId("topLiveBadge"),
    topLiveLabel: byId("topLiveLabel"),
    btnUndo: byId("btnUndo"),
    btnRedo: byId("btnRedo"),
    btnThemeToggle: byId("btnThemeToggle"),
    btnSave: byId("btnSave"),
    savePulse: byId("savePulse"),
    saveCnt: byId("saveCnt"),
    banner: byId("studioBanner"),
    bannerText: byId("studioBannerText") || byId("studioBannerMsg"),
    bannerReload: byId("studioBannerReload"),
    bannerDismiss: byId("studioBannerDismiss"),
    errBox: byId("studioError"),
    errTitle: byId("errTitle"),
    errDesc: byId("errDesc"),
    errPackList: byId("errPackList"),
    work: byId("studioWork"),
    railScroll: byId("railScroll"),
    vp: byId("vp"),
    canvas: byId("studioCanvas"),
    overlay: byId("studioOverlay"),
    vpFocusName: byId("vpFocusName"),
    vpFocusBadge: byId("vpFocusBadge"),
    segModes: byId("segModes"),
    segProp: byId("segProp"),
    segSlot: byId("segSlot"),
    btnCamReset: byId("btnCamReset"),
    pipCard: byId("pipCard"),
    pipToggle: byId("btnPipToggle"),
    pipView: byId("pipView"),
    pipCaption: byId("pipCaption"),
    vpSentinelBanner: byId("vpSentinelBanner"),
    vpSentinelBannerText: byId("vpSentinelBannerText"),
    btnVpCreateOverride: byId("btnVpCreateOverride"),
    vpHint: byId("vpHint"),
    vpLoading: byId("vpLoading"),
    vpLoadingText: byId("vpLoadingText"),
    toast: byId("toast"),
    drawer: byId("studioDrawer"),
    btnPlay: byId("btnPlay"),
    btnLoop: byId("btnLoop"),
    tlTime: byId("tlTime"),
    track: byId("track"),
    ruler: byId("ruler"),
    lane: byId("lane"),
    playhead: byId("playhead"),
    inspBody: byId("inspBody"),
    inspHead: byId("drawerTabs")
  };

  const state = {
    boot,
    packs: [],
    packInfo: null,
    activePackId: String(boot.activePackId || ""),
    manifest: {},
    rev: "",
    revEpoch: 0,
    items: new Map(),
    selectedKey: "",
    selectedKfIdx: 0,
    drawerMode: "timeline-v2",
    calibrationTarget: "laptop",
    calibration: { props: {} },
    calibrationDirty: false,
    mode: "ik",
    side: "right",
    propId: "laptop",
    slotPx: 240,
    theme: boot.theme === "light" ? "light" : "dark",
    playTime: 0,
    v2Total: 0,
    playing: false,
    vrmaPreviewLoop: false,
    speed: 1.0,
    saving: false,
    pipCollapsed: false,
    vrmMeta: null
  };

  let stage = null;
  let toastTimer = 0;
  let pulseTimer = 0;
  let bootGen = 0;
  let scrubbing = false;
  let scrubPointerId = null;

  const history = C.rigStudioHistory.createHistoryManager({
    getItems: () => state.items,
    getCalibration: () => state.calibration,
    setCalibration: cal => { state.calibration = cal || { props: {} }; },
    setCalibrationDirty: flag => { state.calibrationDirty = !!flag; },
    getSelection: () => ({
      selectedKey: state.selectedKey,
      selectedKfIdx: state.selectedKfIdx,
      drawerMode: state.drawerMode
    }),
    onChange: () => syncTopBar()
  });

  function dirtyItems() {
    const out = [];
    for (const it of state.items.values()) {
      if (it.dirty && !it.readOnly && !it.stdRef && (it.kind === "clip-v2" || it.kind === "clip")) out.push(it);
    }
    return out;
  }

  function showToast(msg) {
    if (!ui.toast) return;
    ui.toast.textContent = msg;
    ui.toast.classList.add("rs-show");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => ui.toast?.classList.remove("rs-show"), 2200);
  }

  // The shell owns the banner so boot failures remain visible while work is hidden.
  function positionBanner() {
    if (!ui.banner || ui.banner.hidden) return;
    const vp = byId("vp").getBoundingClientRect();
    const hint = byId("vpHint").getBoundingClientRect();
    const visible = vp.width > 0 && vp.height > 0;
    ui.banner.style.left = (visible ? vp.left + 12 : 12) + "px";
    ui.banner.style.bottom = (visible ? (window.innerHeight || 0) - (hint.height ? hint.top - 6 : vp.bottom - 10) : 12) + "px";
    ui.banner.style.maxWidth = Math.max(0, Math.min(560, visible ? vp.width - 208 : (window.innerWidth || 0) - 24)) + "px";
  }
  if (typeof ResizeObserver === "function") {
    const bannerObserver = new ResizeObserver(positionBanner);
    bannerObserver.observe(byId("vp"));
    bannerObserver.observe(byId("vpHint"));
  }
  window.addEventListener("resize", positionBanner);

  function showBanner(msg, opts) {
    if (!ui.banner) return;
    ui.banner.hidden = false;
    ui.banner.classList.toggle("rs-err", !!opts?.error);
    if (ui.bannerText) ui.bannerText.textContent = msg;
    if (ui.bannerReload) ui.bannerReload.hidden = !opts?.reload;
    positionBanner();
  }

  function hideBanner() {
    if (ui.banner) ui.banner.hidden = true;
  }

  function showErrorScreen(title, desc, packs) {
    if (ui.work) ui.work.hidden = true;
    if (!ui.errBox) return;
    ui.errBox.hidden = false;
    if (ui.errTitle) ui.errTitle.textContent = title;
    if (ui.errDesc) ui.errDesc.textContent = desc;
    if (ui.errPackList) {
      const frag = document.createDocumentFragment();
      for (const p of packs || []) {
        if (p.renderer !== "vrm" || p.builtin) continue;
        const b = el("button", "rs-tbtn", (p.name || p.id) + " (" + p.id + ")");
        b.type = "button";
        b.addEventListener("click", () => { void loadPackAndBoot(p.id); });
        frag.appendChild(b);
      }
      ui.errPackList.replaceChildren(frag);
    }
  }

  function hideErrorScreen() {
    if (ui.errBox) ui.errBox.hidden = true;
    if (ui.work) ui.work.hidden = false;
  }

  function notifyBroadcast() {
    if (ui.savePulse) {
      ui.savePulse.hidden = false;
      clearTimeout(pulseTimer);
      pulseTimer = setTimeout(() => { if (ui.savePulse) ui.savePulse.hidden = true; }, 1400);
    }
    try {
      const bc = new BroadcastChannel(BROADCAST_CHANNEL);
      bc.postMessage({ type: "companion-packs-changed", pack: state.packInfo?.id || "", rev: state.rev || "" });
      bc.close();
    } catch (_) {}
  }

  function syncTopBar() {
    const authorable = !!isPackAuthorable(state.packInfo).ok;
    const dirtyCount = dirtyItems().length + (state.calibrationDirty ? 1 : 0);
    if (ui.packName) ui.packName.textContent = state.packInfo ? (state.packInfo.name || state.packInfo.id) : "—";
    if (ui.packBadge) {
      ui.packBadge.textContent = state.packInfo ? (authorable ? "local" : (state.packInfo.origin?.kind || "readonly")) : "vrm";
    }
    const isLive = !!state.packInfo && state.activePackId === state.packInfo.id;
    if (ui.packDot) ui.packDot.classList.toggle("rs-live-on", isLive);
    if (ui.topLiveBadge) {
      ui.topLiveBadge.hidden = !state.packInfo;
      ui.topLiveBadge.classList.toggle("rs-live-on", isLive);
    }
    if (ui.topLiveLabel) {
      ui.topLiveLabel.textContent = tr(isLive ? "js.companion.rig_studio.live_active" : "js.companion.rig_studio.live_activate");
    }
    if (ui.btnSave) ui.btnSave.disabled = !authorable || state.saving || dirtyCount === 0;
    if (ui.saveCnt) {
      ui.saveCnt.hidden = dirtyCount === 0;
      ui.saveCnt.textContent = String(dirtyCount);
    }
    const dh = S.draftHistory;
    if (ui.btnUndo) ui.btnUndo.disabled = !(dh?.canUndo?.() || history.canUndo());
    if (ui.btnRedo) ui.btnRedo.disabled = !(dh?.canRedo?.() || history.canRedo());
    S.author?.syncChrome?.();
  }

  const S = C._rigStudio = C._rigStudio || {};
  Object.assign(S, {
    state,
    rememberSelection,
    ui,
    tr,
    el,
    history,
    isPackAuthorable,
    showBanner,
    hideBanner,
    showToast,
    syncTopBar,
    notifyBroadcast,
    dirtyItems,
    renderInspector() { S.author?.inspector?.(); },
    loadPackAndBoot: (...args) => loadPackAndBoot(...args),
    reloadPackCatalogOnly: (...args) => reloadPackCatalogOnly(...args),
    saveDirtyBatch: (...args) => saveDirtyBatch(...args),
    saveAllDirty: () => saveAllDirty(),
    deleteClipFromPack: (...args) => deleteClipFromPack(...args),
    setPropMode,
    setGizmoMode,
    setActivePackId(id) { state.activePackId = String(id || ""); syncTopBar(); },
    getPackList: () => state.packs
  });

  const tl = C._rigStudio.mountTimeline(S);
  const { getSelectedItem, isReadOnlyClip, getItemDuration, renderRail, renderExpoStrip, renderTimeline,
    updateTimelineTimeReadout, selectClip, syncStageMode, evaluateCurrentPose, setPlaying, updateHint } = tl;

  Object.assign(S, tl);

  function setGizmoMode(mode) {
    state.mode = mode;
    syncStageMode();
  }

  function setPropMode(propId) {
    state.propId = propId === "laptop" || propId === "smartphone" || propId === "both" ? propId : "none";
    if (ui.segProp) {
      for (const b of ui.segProp.querySelectorAll("button[data-prop]")) {
        b.classList.toggle("rs-on", b.dataset.prop === state.propId);
      }
    }
    stage?.setProp?.(state.propId);
    updateHint();
  }

  function setTheme(theme) {
    state.theme = theme === "light" ? "light" : "dark";
    document.documentElement.dataset.theme = state.theme;
    if (ui.app) ui.app.dataset.theme = state.theme;
    ui.btnThemeToggle?.setAttribute("aria-pressed", String(state.theme === "light"));
    stage?.setTheme?.(state.theme);
  }

  function setSlot(px) {
    state.slotPx = Number(px) || 240;
    if (ui.segSlot) {
      for (const b of ui.segSlot.querySelectorAll("button[data-slot]")) {
        b.classList.toggle("rs-on", Number(b.dataset.slot) === state.slotPx);
      }
    }
    if (ui.pipCaption) ui.pipCaption.textContent = state.slotPx + "×280";
    if (ui.pipView) ui.pipView.style.aspectRatio = state.slotPx + " / 280";
    stage?.setSlot?.(state.slotPx);
  }

  function applyHistoryResult(res) {
    if (!res) return;
    if (res.kind === "calibration") {
      stage?.setCalibration?.(state.calibration);
      S.author?.syncCalibration?.();
      syncTopBar();
      return;
    }
    if (res.key && state.items.has(res.key)) {
      state.selectedKey = res.key;
      const it = state.items.get(res.key);
      state.vrmaPreviewLoop = it?.kind === "vrma" && !!it.loop;
      if (it?.prop) setPropMode(it.prop);
      if (it?.kind === "vrma" && it.vrmaBuffer && stage?.loadVrmaBuffer) {
        Promise.resolve(stage.loadVrmaBuffer(it.vrmaBuffer, state.vrmaPreviewLoop)).catch(err => {
          showBanner(err?.message || tr("js.companion.rig_studio.err.load_clip", it.key), { error: true });
        });
      }
    }
    if (res.selection?.selectedKfIdx !== undefined) state.selectedKfIdx = res.selection.selectedKfIdx;
    S.author?.restore?.();
    renderRail();
    renderTimeline();
    evaluateCurrentPose();
    syncTopBar();
  }

  function doUndo() {
    if (S.draftHistory?.canUndo?.()) {
      if (S.draftHistory.undo()) syncTopBar();
      return;
    }
    applyHistoryResult(history.undo());
  }

  function doRedo() {
    if (S.draftHistory?.canRedo?.()) {
      if (S.draftHistory.redo()) syncTopBar();
      return;
    }
    applyHistoryResult(history.redo());
  }

  let explicitSave;
  function saveAllDirty() {
    if (explicitSave) return explicitSave;
    const run = (S.author ? S.author.flush("all") : saveDirtyBatch("all")).then(() => {
      showToast(tr("js.companion.rig_studio.toast.saved"));
    });
    explicitSave = run.finally(() => { explicitSave = undefined; });
    return explicitSave;
  }

  async function saveDirtyBatch(scope = "all") {
    if (!state.packInfo) return;
    const packId = state.packInfo.id;
    const list = dirtyItems().filter(item => scope === "all" || item.kind === "clip-v2");
    const saveCal = scope === "all" && state.calibrationDirty;
    if (list.length === 0 && !saveCal) return;

    for (const item of list) {
      if (!item.isSentinel && !validateActionKey(item.key).ok) {
        const err = new Error(tr("js.companion.rig_studio.err.bad_key"));
        showBanner(err.message, { error: true });
        throw err;
      }
      if (item.description && !validateDescription(item.description).ok) {
        const err = new Error(tr("js.companion.rig_studio.err.bad_desc"));
        showBanner(err.message, { error: true });
        throw err;
      }
    }

    state.saving = true;
    syncTopBar();
    try {
      for (const item of list) {
        S.author?.assertIdle?.();
        if (state.packInfo?.id !== packId) return;
        const submitted = C.rigStudioHistory.cloneItemSlice(item);
        const epoch = state.revEpoch || 0;
        const isV2 = item.kind === "clip-v2";
        const body = isV2 ? S.author.buildPayload(submitted) : buildPutPayload(submitted);
        const url = "/api/companion/packs/" + encodeURIComponent(packId) +
          (isV2 ? "/clips-v2/" : "/clips/") + encodeURIComponent(item.key);
        const resp = await fetch(url, {
          method: "PUT",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json", "If-Match": '"' + (state.rev || "") + '"' },
          body: JSON.stringify(body)
        });
        if (state.packInfo?.id !== packId) return;
        if (resp.status === 409 || resp.status === 412) {
          const err = Object.assign(new Error(tr("js.companion.rig_studio.err.conflict")), { reload: true });
          showBanner(err.message, { error: true, reload: true });
          throw err;
        }
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) {
          const err = new Error(data.error || tr("js.companion.rig_studio.err.save_failed", resp.status));
          showBanner(err.message, { error: true });
          throw err;
        }
        const ackRev = data.pack?.rev;
        if (ackRev && (state.revEpoch || 0) === epoch) {
          state.rev = ackRev;
          state.revEpoch = epoch + 1;
        }
        item.saved = true;
        history.recordSavedItem(item, submitted);
        if (isV2) {
          S.author?.saveSettled?.(submitted, ackRev || state.rev);
          S.author?.saved?.(item.key);
        }
      }

      if (saveCal) {
        S.author?.assertIdle?.();
        if (state.packInfo?.id !== packId) return;
        const submittedCal = JSON.parse(JSON.stringify(state.calibration || { props: {} }));
        const epoch = state.revEpoch || 0;
        const resp = await fetch("/api/companion/packs/" + encodeURIComponent(packId) + "/calibration", {
          method: "PUT",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json", "If-Match": '"' + (state.rev || "") + '"' },
          body: JSON.stringify(submittedCal)
        });
        if (state.packInfo?.id !== packId) return;
        if (resp.status === 409 || resp.status === 412) {
          const err = Object.assign(new Error(tr("js.companion.rig_studio.err.conflict")), { reload: true });
          showBanner(err.message, { error: true, reload: true });
          throw err;
        }
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) {
          const err = new Error(data.error || tr("js.companion.rig_studio.err.save_failed", resp.status));
          showBanner(err.message, { error: true });
          throw err;
        }
        if (data.pack?.rev && (state.revEpoch || 0) === epoch) {
          state.rev = data.pack.rev;
          state.revEpoch = epoch + 1;
        }
        history.recordSavedCalibration(submittedCal);
        state.calibrationDirty = history.isCalibrationDirty(state.calibration);
      }

      notifyBroadcast();
      renderRail();
      renderExpoStrip();
      S.author?.time?.();
    } finally {
      state.saving = false;
      syncTopBar();
    }
  }

  async function deleteClipFromPack(item) {
    if (!item || !state.packInfo) return;
    if (item.readOnly) return;
    if (item.kind !== "clip-v2" && state.items.get(item.key)?.kind === "clip-v2") return;
    if (!item.saved) {
      state.items.delete(item.key);
      history.pruneKey(item.key);
      const next = [...state.items.keys()][0] || "";
      if (next) await selectClip(next);
      else { state.selectedKey = ""; renderRail(); renderTimeline(); syncTopBar(); }
      return;
    }
    const isV2 = item.kind === "clip-v2";
    const url = "/api/companion/packs/" + encodeURIComponent(state.packInfo.id) +
      (isV2 ? "/clips-v2/" : "/clips/") + encodeURIComponent(item.key);
    const resp = await fetch(url, {
      method: "DELETE",
      credentials: "same-origin",
      headers: { "If-Match": '"' + (state.rev || "") + '"' }
    });
    if (resp.status === 409 || resp.status === 412) {
      showBanner(tr("js.companion.rig_studio.err.conflict"), { error: true, reload: true });
      return;
    }
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      showBanner(data.error || tr("js.companion.rig_studio.err.delete_failed", resp.status), { error: true });
      return;
    }
    if (data.pack?.rev) { state.rev = data.pack.rev; state.revEpoch = (state.revEpoch || 0) + 1; }
    history.pruneKey(item.key);
    await reloadPackCatalogOnly("", { preserveDirty: true, replaceKey: item.key });
    notifyBroadcast();
    showToast(tr("js.companion.rig_studio.toast.deleted", item.key));
  }

  function ensureBuiltinSentinels() {
    for (const key of SENTINEL_KEYS) {
      if (state.items.has(key)) continue;
      const def = SENTINEL_DEFAULTS[key] || {};
      state.items.set(key, {
        key,
        isSentinel: true,
        saved: false,
        kind: "builtin",
        file: "",
        loop: !!def.loop,
        prop: def.prop || "",
        clip: null,
        v2Asset: null,
        dirty: false
      });
    }
  }

  async function reloadPackCatalogOnly(preferKey, opts) {
    if (!state.packInfo) return;
    state.vrmaPreviewLoop = false;
    const catResp = await fetch("/api/companion/packs", { credentials: "same-origin", cache: "no-store" });
    if (catResp.ok) {
      const cat = await catResp.json();
      state.packs = Array.isArray(cat.packs) ? cat.packs : [];
      const found = state.packs.find(p => p.id === state.packInfo.id);
      if (found) {
        state.packInfo = found;
        if (found.rev) { state.rev = found.rev; state.revEpoch = (state.revEpoch || 0) + 1; }
      }
    }
    const mfResp = await fetch("/api/companion/packs/" + encodeURIComponent(state.packInfo.id) + "/pack.json?rev=" + encodeURIComponent(state.rev || ""), {
      credentials: "same-origin", cache: "no-store"
    });
    if (!mfResp.ok) throw new Error("Failed to load pack manifest (" + mfResp.status + ")");
    state.manifest = await mfResp.json();
    const calRes = mergeManifestIntoItems(state.items, state.manifest, {
      preserveDirty: !!opts?.preserveDirty,
      replaceKey: opts?.replaceKey || "",
      calibration: state.calibration,
      calibrationDirty: state.calibrationDirty
    });
    state.calibration = calRes.calibration || { props: {} };
    state.calibrationDirty = !!calRes.calibrationDirty;
    ensureBuiltinSentinels();
    const authorable = !!isPackAuthorable(state.packInfo).ok;
    for (const it of state.items.values()) {
      it.readOnly = !!it.stdRef || !authorable;
      if (!it.dirty) history.recordSavedItem(it);
    }
    if (!state.calibrationDirty) history.recordSavedCalibration(state.calibration);
    stage?.setCalibration?.(state.calibration);
    const nextKey = (preferKey && state.items.has(preferKey)) ? preferKey
      : (state.selectedKey && state.items.has(state.selectedKey)) ? state.selectedKey
      : ([...state.items.values()].find(it => it.kind === "clip-v2")?.key || [...state.items.keys()][0] || "");
    if (nextKey) await selectClip(nextKey);
    else { state.selectedKey = ""; renderRail(); renderTimeline(); syncTopBar(); }
  }

  function ensureStage() {
    if (stage || !C.rigStudioStage?.createStage) return stage;
    stage = C.rigStudioStage.createStage({
      canvas: ui.canvas,
      overlaySvg: ui.overlay,
      viewportEl: ui.vp,
      pipViewEl: ui.pipView,
      getSpeed: () => state.speed,
      onPlayStep(dtOrTime, finished, kind) {
        const item = getSelectedItem();
        if (!item) return;
        const dur = getItemDuration(item);
        if (kind === "vrma") {
          state.playTime = clamp(Number(dtOrTime) || 0, 0, dur);
          updateTimelineTimeReadout(dur);
          if (finished) setPlaying(false);
          return;
        }
        const dt = Number(dtOrTime) || 0;
        if (item.kind === "clip-v2") {
          state.v2Total = (state.v2Total || 0) + dt;
          const loop = item.v2Asset?.loop;
          if (Array.isArray(loop) && loop.length === 2 && loop[1] > loop[0]) {
            const a = loop[0] / 1000, b = loop[1] / 1000;
            state.playTime = state.v2Total < a ? state.v2Total : a + ((state.v2Total - a) % (b - a));
          } else if (loop === true) {
            state.playTime = state.v2Total % dur;
          } else if (state.v2Total >= dur) {
            state.v2Total = dur;
            state.playTime = dur;
            setPlaying(false);
          } else {
            state.playTime = state.v2Total;
          }
          stage?.applyClipV2?.(item.v2Asset, state.v2Total, dt);
          updateTimelineTimeReadout(dur);
          S.author?.time?.();
          return;
        }
        state.playTime = (state.playTime || 0) + dt;
        if (state.playTime >= dur) {
          if (item.loop) state.playTime = state.playTime % dur;
          else { state.playTime = dur; setPlaying(false); }
        }
        evaluateCurrentPose();
        updateTimelineTimeReadout(dur);
      },
      onGizmoSelect(info) {
        if (info?.mode) state.mode = info.mode;
        if (info?.side) state.side = info.side;
        syncStageMode();
        S.author?.time?.();
      },
      onGizmoDragState(dragging) {
        // (1994) Mode C calibration bypasses author gizmo routing so prop calibration works regardless of selected clip.
        if (state.drawerMode === "calibration") {
          if (!isPackAuthorable(state.packInfo).ok) return;
          if (dragging) history.beginTx({ kind: "calibration" });
          else {
            history.commitTx();
            syncTopBar();
            S.author?.syncCalibration?.();
          }
          return;
        }
        if (getSelectedItem()?.kind === "clip-v2") { S.author?.gizmoState?.(dragging); return; }
        if (dragging) {
          if (state.mode === "prop" && isPackAuthorable(state.packInfo).ok) {
            history.beginTx({ kind: "calibration" });
          }
        } else {
          history.commitTx();
          syncTopBar();
        }
      },
      onGizmoDrag(ev) {
        if (state.drawerMode === "calibration") {
          if (!isPackAuthorable(state.packInfo).ok) return;
          if (ev.kind === "prop" && ev.propId) {
            state.calibration.props = state.calibration.props || {};
            state.calibration.props[ev.propId] = state.calibration.props[ev.propId] || { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 };
            state.calibration.props[ev.propId].offset = ev.offset;
            history.syncCalibrationDirty();
            stage?.setCalibration?.(state.calibration);
            syncTopBar();
            S.author?.syncCalibration?.();
          }
          return;
        }
        if (getSelectedItem()?.kind === "clip-v2") { S.author?.gizmoMove?.(); return; }
        if (ev.kind === "prop" && ev.propId) {
          if (!isPackAuthorable(state.packInfo).ok) return;
          const item = getSelectedItem();
          if (item?.readOnly) return;
          state.calibration.props = state.calibration.props || {};
          state.calibration.props[ev.propId] = state.calibration.props[ev.propId] || { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 };
          state.calibration.props[ev.propId].offset = ev.offset;
          history.syncCalibrationDirty();
          stage?.setCalibration?.(state.calibration);
          syncTopBar();
          S.author?.syncCalibration?.();
        }
      }
    });
    return stage;
  }

  async function mountAuthorIfAvailable() {
    if (S.author || !boot.authorURL) return;
    try {
      const mod = await import(boot.authorURL);
      if (mod?.createStudioStageAuthoring) {
        C.createStudioStageAuthoring = mod.createStudioStageAuthoring;
      }
      if (mod?.mountStudioWorkspace) {
        S.author = mod.mountStudioWorkspace(S, C.clipV2);
      }
    } catch (err) {
      showBanner("Author workspace failed to load: " + (err?.message || err), { error: true });
    }
  }

  async function loadPackAndBoot(requestedId) {
    const gen = ++bootGen;
    state.lastAttemptedPackId = requestedId || "";
    state.vrmaPreviewLoop = false;
    hideBanner();
    if (ui.vpLoading) ui.vpLoading.hidden = false;
    if (ui.vpLoadingText) ui.vpLoadingText.textContent = tr("js.companion.rig_studio.loading_vrm");
    try {
      const catResp = await fetch("/api/companion/packs", { credentials: "same-origin", cache: "no-store" });
      if (!catResp.ok) throw new Error("Pack catalog HTTP " + catResp.status);
      const cat = await catResp.json();
      if (gen !== bootGen) return;
      state.packs = Array.isArray(cat.packs) ? cat.packs : [];
      const vrmPacks = state.packs.filter(p => p.renderer === "vrm" && !p.builtin);
      const searchStr = typeof location !== "undefined" && typeof location.search === "string" ? location.search : "";
      const urlPack = requestedId || boot.packId || new URLSearchParams(searchStr).get("pack") || "";
      const remembered = readSelection();
      let chosen = urlPack ? state.packs.find(p => p.id === urlPack) : null;
      if (!chosen && !urlPack) chosen = vrmPacks.find(p => p.id === remembered.packId) || vrmPacks.find(p => p.id === state.activePackId) || vrmPacks[0] || null;
      if (!chosen) {
        if (ui.vpLoading) ui.vpLoading.hidden = true;
        showErrorScreen(tr("js.companion.rig_studio.error_title"),
          urlPack ? tr("js.companion.rig_studio.err.pack_not_found", urlPack) : tr("js.companion.rig_studio.err.no_vrm_pack"),
          state.packs);
        return;
      }
      if (chosen.builtin || chosen.renderer !== "vrm") {
        if (ui.vpLoading) ui.vpLoading.hidden = true;
        showErrorScreen(tr("js.companion.rig_studio.error_title"),
          chosen.builtin ? tr("js.companion.rig_studio.err.pack_builtin", chosen.id) : tr("js.companion.rig_studio.err.pack_not_vrm", chosen.id),
          state.packs);
        return;
      }

      hideErrorScreen();
      state.packInfo = chosen;
      rememberSelection();
      state.rev = chosen.rev || "";
      state.revEpoch = (state.revEpoch || 0) + 1;
      state.items.clear();
      history.reset();
      if (typeof location !== "undefined" && typeof window !== "undefined" && window.history?.replaceState) {
        const u = new URL(location.href);
        u.searchParams.set("pack", chosen.id);
        window.history.replaceState(null, "", u.pathname + u.search + u.hash);
      }

      const mfResp = await fetch("/api/companion/packs/" + encodeURIComponent(chosen.id) + "/pack.json?rev=" + encodeURIComponent(state.rev), {
        credentials: "same-origin", cache: "no-store"
      });
      if (!mfResp.ok) throw new Error("pack.json HTTP " + mfResp.status);
      state.manifest = await mfResp.json();
      if (gen !== bootGen) return;

      const calRes = mergeManifestIntoItems(state.items, state.manifest, { preserveDirty: false });
      state.calibration = calRes.calibration || { props: {} };
      state.calibrationDirty = false;
      ensureBuiltinSentinels();
      const authorable = !!isPackAuthorable(chosen).ok;
      for (const it of state.items.values()) {
        it.readOnly = !!it.stdRef || !authorable;
        history.recordSavedItem(it);
      }
      history.recordSavedCalibration(state.calibration);

      ensureStage();
      if (boot.authorURL && !S.author) {
        await mountAuthorIfAvailable();
        if (gen !== bootGen) return;
      }

      setTheme(state.theme);
      setSlot(state.slotPx);
      setPropMode(state.propId);

      if (stage?.loadVrm && state.manifest?.model) {
        const modelUrl = "/api/companion/packs/" + encodeURIComponent(chosen.id) + "/assets/" +
          encodeURIComponent(state.manifest.model) + "?rev=" + encodeURIComponent(state.rev);
        const vrm = await stage.loadVrm(modelUrl, state.manifest.expressionMap || {}, state.calibration);
        if (gen !== bootGen) return;
        if (vrm) {
          state.vrmMeta = {
            name: vrm.name || chosen.name || chosen.id,
            metaVersion: vrm.metaVersion,
            bones: vrm.bones,
            expressions: vrm.expressions
          };
        }
      }
      if (ui.vpLoading) ui.vpLoading.hidden = true;

      const firstKey = [...state.items.values()].find(it => it.kind === "clip-v2" && !it.isSentinel)?.key ||
        [...state.items.values()].find(it => it.kind === "clip-v2")?.key ||
        [...state.items.values()].find(it => it.kind === "clip" || it.kind === "vrma")?.key ||
        [...state.items.keys()][0] || "";
      if (S.author?.pack) {
        await S.author.pack();
        if (gen !== bootGen) return;
      }
      S.stage = stage;
      const explicitClip = new URLSearchParams(searchStr).get("clip") || "";
      const savedClip = remembered.packId === chosen.id && typeof remembered.clipKey === "string" ? remembered.clipKey : "";
      let key = explicitClip || savedClip;
      if (!state.items.has(key) && boot.stdRefs?.includes(key) && C.clipV2?.open) {
        try {
          const asset = await C.clipV2.open({ id: chosen.id, rev: state.rev, manifest: state.manifest }, key);
          if (gen !== bootGen) return;
          state.items.set(key, { key, kind: "clip-v2", clip: asset.document, v2Asset: asset, stdRef: key, readOnly: true });
        } catch (err) {
          if (explicitClip) throw err;
        }
      }
      if (gen !== bootGen) return;
      if (!state.items.has(key)) key = firstKey;
      if (key) await selectClip(key);
      else { renderRail(); renderTimeline(); syncTopBar(); }
    } catch (err) {
      if (gen !== bootGen) return;
      if (ui.vpLoading) ui.vpLoading.hidden = true;
      showBanner(err?.message || tr("js.companion.rig_studio.err.load_vrm"), { error: true, reload: true });
    }
  }

  // ── UI Event Bindings ──
  ui.btnUndo?.addEventListener("click", doUndo);
  ui.btnRedo?.addEventListener("click", doRedo);
  ui.btnSave?.addEventListener("click", () => { void saveAllDirty().catch(() => {}); });
  ui.bannerReload?.addEventListener("click", () => { void loadPackAndBoot(state.lastAttemptedPackId || state.packInfo?.id || ""); });
  ui.bannerDismiss?.addEventListener("click", hideBanner);
  ui.btnCamReset?.addEventListener("click", () => stage?.resetCamera?.());
  ui.btnVpCreateOverride?.addEventListener("click", () => {
    const item = getSelectedItem();
    if (item && S.seedSentinelFromStd) void S.seedSentinelFromStd(item);
  });

  ui.btnThemeToggle?.addEventListener("click", () => setTheme(state.theme === "light" ? "dark" : "light"));
  ui.segModes?.addEventListener("click", ev => {
    const btn = ev.target.closest?.("button[data-mode]");
    if (btn && !btn.disabled) setGizmoMode(btn.dataset.mode);
  });
  ui.segProp?.addEventListener("click", ev => {
    const btn = ev.target.closest?.("button[data-prop]");
    if (btn) setPropMode(btn.dataset.prop);
  });
  ui.segSlot?.addEventListener("click", ev => {
    const btn = ev.target.closest?.("button[data-slot]");
    if (btn) setSlot(Number(btn.dataset.slot));
  });

  ui.pipToggle?.addEventListener("click", () => {
    state.pipCollapsed = !state.pipCollapsed;
    ui.pipCard?.classList.toggle("rs-collapsed", state.pipCollapsed);
    if (ui.pipView) ui.pipView.hidden = state.pipCollapsed;
    ui.pipToggle?.setAttribute("aria-expanded", String(!state.pipCollapsed));
    if (ui.pipToggle) ui.pipToggle.textContent = state.pipCollapsed ? "▸" : "▾";
    stage?.setPipCollapsed?.(state.pipCollapsed);
  });

  ui.btnPlay?.addEventListener("click", () => {
    const item = getSelectedItem();
    const dur = getItemDuration(item);
    if (!state.playing && state.playTime >= dur - 1e-4) {
      state.playTime = 0;
      state.v2Total = 0;
    }
    setPlaying(!state.playing);
  });

  ui.btnLoop?.addEventListener("click", () => {
    const item = getSelectedItem();
    if (!item) return;
    if (item.kind === "vrma") {
      if (!item.vrmaLoaded) return;
      state.vrmaPreviewLoop = !state.vrmaPreviewLoop;
      stage?.setVrmaLoop?.(state.vrmaPreviewLoop);
      renderTimeline();
      return;
    }
    if (item.kind === "clip-v2" && !item.readOnly && item.clip) {
      S.author?.toggleLoop?.();
    }
  });

  // The lane is inset inside the track so endpoint markers never clip; seek maps
  // against the lane, the same box ticks, markers, and the playhead use.
  function scrubToClientX(clientX) {
    const box = ui.lane || ui.track;
    if (!box) return;
    const rect = box.getBoundingClientRect();
    const ratio = clamp((clientX - rect.left) / Math.max(1, rect.width), 0, 1);
    const dur = getItemDuration(getSelectedItem());
    state.playTime = ratio * dur;
    state.v2Total = state.playTime;
    setPlaying(false);
    evaluateCurrentPose();
    updateTimelineTimeReadout(dur);
    S.author?.time?.();
  }

  function stopScrub(ev) {
    if (!scrubbing) return;
    if (scrubPointerId !== null && ev?.pointerId !== undefined && ev.pointerId !== scrubPointerId) return;
    scrubbing = false;
    scrubPointerId = null;
  }

  ui.track?.addEventListener("pointerdown", ev => {
    if (ev.target.closest?.("button")) return;
    if (ev.button && ev.button !== 0) return;
    scrubbing = true;
    scrubPointerId = ev.pointerId ?? null;
    ui.track.setPointerCapture?.(ev.pointerId);
    scrubToClientX(ev.clientX);
  });
  ui.track?.addEventListener("pointermove", ev => { if (scrubbing) scrubToClientX(ev.clientX); });
  ui.track?.addEventListener("pointerup", stopScrub);
  ui.track?.addEventListener("pointercancel", stopScrub);

  document.addEventListener?.("keydown", ev => {
    const active = document.activeElement || ev.target;
    const tag = (active?.tagName || ev.target?.tagName || "").toLowerCase();
    const editing = tag === "input" || tag === "textarea" || tag === "select" || active?.isContentEditable || ev.target?.isContentEditable;
    const k = (ev.key || "").toLowerCase();
    const mod = ev.metaKey || ev.ctrlKey;
    if (mod && k === "s") {
      ev.preventDefault();
      if (ui.btnSave && !ui.btnSave.disabled) void saveAllDirty().catch(() => {});
    } else if (!editing && mod && (k === "z" || (k === "y" && !ev.shiftKey))) {
      if (history.isGestureTxActive?.() || S.draftHistory?.isActive?.()) return;
      ev.preventDefault();
      if (k === "y" || ev.shiftKey) doRedo();
      else doUndo();
    } else if (ev.key === " " && !editing && (state.drawerMode === "timeline-v2" || state.drawerMode === "timeline-v1")) {
      const interactive = "button, a, summary, input, textarea, select, [role='button'], [role='tab'], [role='link'], [role='checkbox'], [role='switch'], [role='slider'], [contenteditable]";
      if (active?.closest?.(interactive) || ev.target?.closest?.(interactive) ||
          document.querySelector(".rs-modal-scrim:not([hidden])")) return;
      ev.preventDefault();
      ui.btnPlay?.click();
    }
  });

  window.WsRigStudio = {
    getState: () => ({
      packId: state.packInfo?.id || "",
      activePackId: state.activePackId,
      rev: state.rev,
      selectedKey: state.selectedKey,
      drawerMode: state.drawerMode,
      calibrationTarget: state.calibrationTarget,
      mode: state.mode,
      propId: state.propId,
      playTime: state.playTime,
      playing: state.playing,
      dirtyCount: dirtyItems().length + (state.calibrationDirty ? 1 : 0)
    }),
    getStageDebug: () => stage?.getDebugState?.() || null,
    selectClip: (key, opts) => selectClip(key, opts),
    saveAllDirty: () => saveAllDirty(),
    undo: doUndo,
    redo: doRedo,
    loadPack: id => loadPackAndBoot(id),
    setDrawerMode: mode => S.author?.setDrawerMode?.(mode),
    focusClip: (key, atS) => S.author?.focusClip?.(key, atS),
    selectGizmoTarget: (mode, side) => S.author?.selectGizmoTarget?.(mode, side),
    focusSmEvent: (eventId, stateLabel) => S.author?.focusSmEvent?.(eventId, stateLabel),
    openExportModal: () => S.author?.openExportModal?.(),
    flashDeckItem: key => S.author?.flashDeckItem?.(key)
  };

  void loadPackAndBoot(boot.packId || "");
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
    window.WsDesktopTitlebarInset.set(root, detail.inset);
    if (typeof detail.maximized === "boolean" && detail.maximized !== lastMaximized) {
      lastMaximized = detail.maximized;
      if (detail.maximized) root.setAttribute("data-desktop-maximized", "1");
      else root.removeAttribute("data-desktop-maximized");
      if (maxBtn) maxBtn.setAttribute("aria-label", detail.maximized ? "Restore" : "Maximize");
    }
  });
})();
