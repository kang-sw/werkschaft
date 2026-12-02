(function (C) {
  "use strict";

  // Control-Rig & Pack Clip Studio UI store, internal bridge (C._rigStudio),
  // viewport state appliers, clip rail, timeline rendering, and shared inspector
  // header/slider helpers.
  if (typeof document === "undefined" || !document.getElementById("studioApp")) return;

  const {
    SENTINEL_KEYS,
    SENTINEL_DEFAULTS,
    MAX_STUDIO_KEYFRAMES,
    MAX_EXPOSED_ACTIONS,
    formatActionsPreview,
    makeDefaultClip,
    isClipV2,
    isReadOnlyClip,
    CLIP_V2_NOTICE
  } = C.rigStudio;
  const S = C._rigStudio;
  const { SPEED_OPTIONS, tr } = S;

  const $ = id => document.getElementById(id);
  const el = (tag, cls, text) => {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  };

  const ui = {
    packPill: $("packPill"), packDot: $("packDot"), packName: $("packName"), packMenu: $("packMenu"),
    kitChip: $("kitChip"), sumBadge: $("sumBadge"),
    btnUndo: $("btnUndo"), btnRedo: $("btnRedo"),
    vrmaFileInput: $("vrmaFileInput"), btnImport: $("btnImport"), btnExport: $("btnExport"),
    btnSave: $("btnSave"), saveLbl: $("saveLbl"), saveCnt: $("saveCnt"),
    banner: $("studioBanner"), bannerMsg: $("studioBannerMsg"),
    bannerReload: $("studioBannerReload"), bannerDismiss: $("studioBannerDismiss"),
    errorSec: $("studioError"), errorTitle: $("studioErrorTitle"), errorBody: $("studioErrorBody"), errorPacks: $("studioErrorPacks"),
    work: $("studioWork"), railScroll: $("railScroll"), railFootL: $("railFootL"), railFootR: $("railFootR"),
    vp: $("vp"), canvas: $("studioCanvas"), overlay: $("studioOverlay"),
    vpHint: $("vpHint"), btnVpCreateOverride: $("btnVpCreateOverride"), vpLoading: $("vpLoading"), toast: $("toast"),
    pipCard: $("pipCard"), pipSlotBadge: $("pipSlotBadge"), btnPipToggle: $("btnPipToggle"), pipView: $("pipView"),
    segModes: $("segModes"), segSlot: $("segSlot"), segProp: $("segProp"), segTheme: $("segTheme"), btnCamReset: $("btnCamReset"),
    btnPlay: $("btnPlay"), btnLoop: $("btnLoop"), tlTime: $("tlTime"),
    pSpeed: $("pSpeed"), vSpeed: $("vSpeed"), pDur: $("pDur"), vDur: $("vDur"), pEase: $("pEase"), vEase: $("vEase"),
    btnSnap: $("btnSnap"), track: $("track"), ruler: $("ruler"), lane: $("lane"), playhead: $("playhead"),
    inspHead: $("inspHead"), inspBody: $("inspBody"), expoStrip: $("expoStrip"), tabBadge: $("tabBadge"),
    exportScrim: $("exportScrim"), mdTitle: $("mdTitle"), mdPre: $("mdPre"),
    mdDownload: $("mdDownload"), mdCopy: $("mdCopy"), mdClose: $("mdClose"),
    importScrim: $("importScrim"), impFileName: $("impFileName"), impPickBtn: $("impPickBtn"),
    impKeyInp: $("impKeyInp"), impSentinelRow: $("impSentinelRow"), impSentinelSwt: $("impSentinelSwt"), impSentinelChk: $("impSentinelChk"),
    impReplaceRow: $("impReplaceRow"), impReplaceSwt: $("impReplaceSwt"), impReplaceChk: $("impReplaceChk"),
    impErr: $("impErr"), impCancel: $("impCancel"), impSubmit: $("impSubmit")
  };

  const state = {
    boot: window.WsRigStudioBoot || {},
    packs: [],
    packInfo: null,
    manifest: null,
    rev: "",
    items: new Map(), // key -> { key, isSentinel, saved, kind, file, description, expression, prop, expose_to_agent, loop, duration_s, rawEntry, clip, vrmaBuffer, dirty, loading }
    calibration: { props: {} },
    calibrationDirty: false,
    selectedKey: "idle",
    selectedKfIdx: 0,
    inspectorTab: "rig",
    mode: "ik",
    handSide: "right",
    slotPx: 280,
    theme: (document.documentElement.dataset.theme === "light" ? "light" : "dark"),
    propId: "none",
    pipCollapsed: false,
    playing: false,
    playTime: 0,
    v2Total: 0,
    speedIdx: 1,
    saving: false,
    pendingVrmaFile: null,
    holdHandle: null,
    toastTimer: 0,
    vrmMeta: null
  };

  let selectGen = 0;
  let v2Load;

  const history = C.rigStudioHistory.createHistoryManager({
    getItems: () => state.items,
    getCalibration: () => state.calibration,
    setCalibration: cal => { state.calibration = cal || { props: {} }; },
    setCalibrationDirty: d => { state.calibrationDirty = !!d; },
    getSelection: () => ({ selectedKey: state.selectedKey, selectedKfIdx: state.selectedKfIdx }),
    onChange: () => syncUndoButtons()
  });

  const tlMetrics = { laneOffset: 52, laneWidth: 0, ready: false };
  let tlResizeObserver = null;
  let tlTimeCurEl = null;
  let tlTimeDurNode = null;
  let lastTimeCurStr = "";
  let lastTimeDurStr = "";
  let lastPlayheadTransform = "";
  let lastHintText = null;
  let lastOverrideHidden = null;
  let lastOverrideDisabled = null;

  function measureTimelineMetrics() {
    if (!ui.lane || !ui.track) return;
    const laneW = ui.lane.offsetWidth || 0;
    if (laneW > 0) {
      tlMetrics.laneOffset = ui.lane.offsetLeft || 0;
      tlMetrics.laneWidth = laneW;
      tlMetrics.ready = true;
      return;
    }
    const laneRect = ui.lane.getBoundingClientRect();
    const trackRect = ui.track.getBoundingClientRect();
    if (laneRect.width > 0 && trackRect.width > 0) {
      tlMetrics.laneOffset = laneRect.left - trackRect.left;
      tlMetrics.laneWidth = laneRect.width;
      tlMetrics.ready = true;
    }
  }

  if (typeof ResizeObserver === "function" && ui.track && ui.lane) {
    tlResizeObserver = new ResizeObserver(() => {
      measureTimelineMetrics();
      const item = getSelectedItem();
      if (item) {
        updateTimelineTimeReadout(clipDuration(item));
      }
    });
    tlResizeObserver.observe(ui.track);
    tlResizeObserver.observe(ui.lane);
  }

  function syncUndoButtons() {
    const busy = !state.packInfo || !ui.errorSec.hidden;
    if (ui.btnUndo) ui.btnUndo.disabled = busy || !history.canUndo();
    if (ui.btnRedo) ui.btnRedo.disabled = busy || !history.canRedo();
  }

  function showToast(msg) {
    ui.toast.textContent = String(msg || "");
    ui.toast.classList.add("show");
    clearTimeout(state.toastTimer);
    state.toastTimer = setTimeout(() => ui.toast.classList.remove("show"), 2600);
  }

  function showBanner(msg, opts) {
    ui.bannerMsg.textContent = String(msg || "");
    ui.banner.classList.toggle("err", !!opts?.error);
    ui.bannerReload.hidden = !opts?.reload;
    ui.banner.hidden = false;
  }

  function hideBanner() { ui.banner.hidden = true; }

  function showErrorState(title, body, authorablePacks) {
    ui.work.hidden = true;
    ui.errorSec.hidden = false;
    ui.errorTitle.textContent = title;
    ui.errorBody.textContent = body;
    ui.errorPacks.replaceChildren();
    for (const p of authorablePacks || []) {
      const a = el("a", "rs-tbtn", p.name || p.id);
      a.href = "/companion/studio?pack=" + encodeURIComponent(p.id);
      ui.errorPacks.appendChild(a);
    }
    ui.btnImport.disabled = true;
    ui.btnExport.disabled = true;
    ui.btnSave.disabled = true;
    syncUndoButtons();
  }

  function getSelectedItem() { return state.items.get(state.selectedKey) || null; }

  function dirtyItems() {
    const out = [];
    for (const it of state.items.values()) if (it.dirty && !isReadOnlyClip(it)) out.push(it);
    return out;
  }

  function customActionsList() {
    const out = [];
    for (const it of state.items.values()) if (!it.isSentinel && !it.stdRef) out.push(it);
    return out;
  }

  function currentSpeed() { return SPEED_OPTIONS[state.speedIdx] || 1.0; }

  function syncTopBar() {
    const dirtyCount = dirtyItems().length + (state.calibrationDirty ? 1 : 0);
    ui.btnSave.disabled = state.saving || !state.packInfo || dirtyCount === 0;
    ui.saveCnt.textContent = String(dirtyCount);
    ui.saveCnt.hidden = dirtyCount === 0;
    const item = getSelectedItem();
    ui.btnExport.disabled = isReadOnlyClip(item) || !item || item.kind !== "clip" || !item.clip;
    ui.btnImport.disabled = !C.rigStudio.isPackAuthorable(state.packInfo).ok;

    const preview = formatActionsPreview(customActionsList());
    ui.tabBadge.textContent = String(preview.exposedCount);
    ui.tabBadge.classList.toggle("off", preview.exposedCount === 0);
    ui.sumBadge.textContent = tr("js.companion.rig_studio.exposed_summary", preview.exposedCount, MAX_EXPOSED_ACTIONS);
    ui.sumBadge.hidden = !state.packInfo;
    syncUndoButtons();
    syncViewportHint();
  }

  function applyTheme(next) {
    state.theme = next === "light" ? "light" : "dark";
    document.documentElement.dataset.theme = state.theme;
    ui.vp.dataset.theme = state.theme;
    for (const b of ui.segTheme.querySelectorAll("button")) b.classList.toggle("on", b.dataset.theme === state.theme);
    S.stage?.setTheme(state.theme);
  }

  function applySlot(px) {
    state.slotPx = Number(px) || 280;
    ui.vp.dataset.slot = String(state.slotPx);
    if (ui.pipSlotBadge) ui.pipSlotBadge.textContent = state.slotPx + "px";
    for (const b of ui.segSlot.querySelectorAll("button")) b.classList.toggle("on", Number(b.dataset.slot) === state.slotPx);
    S.stage?.setSlot(state.slotPx);
  }

  function applyPipCollapsed(flag) {
    state.pipCollapsed = !!flag;
    if (ui.pipCard) ui.pipCard.dataset.collapsed = String(state.pipCollapsed);
    if (ui.pipView) ui.pipView.hidden = state.pipCollapsed;
    if (ui.btnPipToggle) {
      const lbl = tr(state.pipCollapsed ? "js.companion.rig_studio.pip_expand" : "js.companion.rig_studio.pip_collapse");
      ui.btnPipToggle.textContent = state.pipCollapsed ? "+" : "−";
      ui.btnPipToggle.setAttribute("aria-expanded", String(!state.pipCollapsed));
      ui.btnPipToggle.setAttribute("aria-label", lbl);
      ui.btnPipToggle.title = lbl;
    }
    S.stage?.setPipCollapsed?.(state.pipCollapsed);
  }

  function applyProp(propId) {
    state.propId = propId === "laptop" || propId === "smartphone" ? propId : "none";
    for (const b of ui.segProp.querySelectorAll("button")) b.classList.toggle("on", b.dataset.prop === state.propId);
    S.stage?.setProp(state.propId);
    if (state.inspectorTab === "rig") S.renderInspector?.();
  }

  const MODE_HINT_KEYS = {
    ik: "js.companion.rig_studio.hint.ik",
    pole: "js.companion.rig_studio.hint.pole",
    look: "js.companion.rig_studio.hint.look",
    prop: "js.companion.rig_studio.hint.prop"
  };

  function isSentinel(item) {
    return !!(item && item.isSentinel);
  }

  function syncViewportHint() {
    const item = getSelectedItem();
    const isReadonlyMode = state.mode !== "prop";
    const showOverride = !!(isReadonlyMode && item && item.kind === "builtin" && isSentinel(item));
    let hintText = "";
    if (isReadOnlyClip(item)) {
      hintText = "";
    } else if (isReadonlyMode && item?.kind === "builtin") {
      hintText = tr("js.companion.rig_studio.hint.readonly_builtin");
    } else if (isReadonlyMode && item?.kind === "vrma") {
      hintText = tr("js.companion.rig_studio.hint.readonly_vrma");
    } else {
      const key = MODE_HINT_KEYS[state.mode];
      hintText = key ? tr(key) : "";
    }
    if (ui.vpHint && hintText !== lastHintText) {
      lastHintText = hintText;
      ui.vpHint.textContent = hintText;
    }
    if (ui.btnVpCreateOverride) {
      const overrideHidden = !showOverride;
      const overrideDisabled = overrideHidden || !!state.saving;
      if (overrideHidden !== lastOverrideHidden) {
        lastOverrideHidden = overrideHidden;
        ui.btnVpCreateOverride.hidden = overrideHidden;
      }
      if (overrideDisabled !== lastOverrideDisabled) {
        lastOverrideDisabled = overrideDisabled;
        ui.btnVpCreateOverride.disabled = overrideDisabled;
      }
    }
  }

  function applyMode(mode) {
    state.mode = mode;
    for (const b of ui.segModes.querySelectorAll("button")) b.classList.toggle("on", b.dataset.mode === mode);
    syncStageMode();
    syncViewportHint();
  }

  function syncStageMode() {
    const locked = isReadOnlyClip(getSelectedItem());
    for (const b of ui.segModes.querySelectorAll("button")) b.disabled = locked;
    S.stage?.setMode(locked ? "" : state.mode);
  }

  function clipDuration(item) {
    return item?.v2Asset?.duration ?? (Number(item?.clip?.duration_s || item?.duration_s) || 1.4);
  }

  function evaluateCurrentPose(dt = 0) {
    syncViewportHint();
    const item = getSelectedItem();
    const stage = S.stage;
    if (!item || !stage) return;
    if ((item.kind === "clip-v2" || isClipV2(item.clip)) && item.v2Asset) {
      stage.applyClipV2(item.v2Asset, state.v2Total, dt);
      S.author?.pose();
      return;
    }
    stage.setAuthorGizmo?.(null);
    if (item.kind === "vrma") {
      stage.setClipEditable?.(false);
      return;
    }
    if (!item.clip || isReadOnlyClip(item)) {
      stage.applyClipSample(C.vrmClip.sampleClip(makeDefaultClip(item.key), 0), null, false);
      return;
    }
    const sample = C.vrmClip.sampleClip(item.clip, state.playTime, { loop: !!item.loop });
    const kf = item.clip.keyframes[state.selectedKfIdx] || item.clip.keyframes[0] || null;
    stage.applyClipSample(sample, state.playing ? null : kf, true);
  }

  function renderPackMenu(authorable) {
    ui.packMenu.replaceChildren();
    for (const p of authorable) {
      const btn = el("button", "rs-pack-opt" + (state.packInfo && p.id === state.packInfo.id ? " on" : ""));
      btn.type = "button";
      btn.dataset.packId = p.id;
      btn.setAttribute("role", "menuitem");
      btn.append(el("span", "", p.name || p.id), el("span", "rs-mono", p.id));
      btn.addEventListener("click", () => {
        ui.packMenu.hidden = true;
        ui.packPill.setAttribute("aria-expanded", "false");
        if (state.packInfo && p.id === state.packInfo.id) return;
        window.location.href = "/companion/studio?pack=" + encodeURIComponent(p.id);
      });
      ui.packMenu.appendChild(btn);
    }
  }

  function clipRailMeta(item) {
    if (item.kind === "vrma") return ".vrma";
    if (isReadOnlyClip(item) && !item.v2Asset && !item.duration_s) return "Clip v2";
    return clipDuration(item) + "s";
  }

  function renderRail() {
    const frag = document.createDocumentFragment();
    const sentOverrides = SENTINEL_KEYS.filter(k => {
      const it = state.items.get(k);
      return it && (it.saved || it.dirty);
    }).length;
    const sLbl = el("div", "rs-sec-lbl");
    sLbl.append(el("span", "", tr("js.companion.rig_studio.sentinels")), el("small", "", sentOverrides + "/" + SENTINEL_KEYS.length));
    frag.appendChild(sLbl);
    frag.appendChild(el("div", "rs-sec-hint", tr("js.companion.rig_studio.sentinels_hint")));

    for (const key of SENTINEL_KEYS) {
      const it = state.items.get(key);
      const isOver = !!(it && (it.saved || it.dirty));
      const btn = el("button", "rs-clip-row" + (state.selectedKey === key ? " cur" : ""));
      btn.type = "button";
      btn.dataset.clipKey = key;
      const dotCls = isOver ? (it.kind === "vrma" ? "vrma" : "override") : "";
      const main = el("span", "rs-cr-main");
      main.append(
        el("span", "rs-cr-key", key),
        el("span", "rs-cr-meta", isOver ? clipRailMeta(it) : SENTINEL_DEFAULTS[key].beat)
      );
      const end = el("span", "rs-cr-end");
      if (it?.dirty) end.appendChild(el("span", "rs-cr-dirty"));
      end.appendChild(el("span", "rs-cr-tag", isOver ? tr("js.companion.rig_studio.tag.override") : tr("js.companion.rig_studio.tag.builtin")));
      btn.append(el("span", "rs-cr-dot " + dotCls), main, end);
      btn.addEventListener("click", () => selectClip(key));
      frag.appendChild(btn);
    }

    const actions = customActionsList().sort((a, b) => Number(b.kind === "clip-v2") - Number(a.kind === "clip-v2"));
    const actionFrag = document.createDocumentFragment();
    const cLbl = el("div", "rs-sec-lbl spaced");
    cLbl.append(el("span", "", tr("js.companion.rig_studio.custom_actions")), el("small", "", String(actions.length)));
    actionFrag.appendChild(cLbl);

    for (const it of actions) {
      const btn = el("button", "rs-clip-row" + (state.selectedKey === it.key ? " cur" : ""));
      btn.type = "button";
      btn.dataset.clipKey = it.key;
      const dotCls = !it.saved ? "draft" : (it.kind === "vrma" ? "vrma" : "clip");
      const main = el("span", "rs-cr-main");
      main.append(
        el("span", "rs-cr-key", it.key),
        el("span", "rs-cr-meta", it.description || clipRailMeta(it))
      );
      const end = el("span", "rs-cr-end");
      if (it.dirty) end.appendChild(el("span", "rs-cr-dirty"));
      end.appendChild(el("span", "rs-cr-tag ex" + (it.expose_to_agent ? "" : " off"),
        it.expose_to_agent ? tr("js.companion.rig_studio.tag.exposed") : tr("js.companion.rig_studio.tag.private")));
      btn.append(el("span", "rs-cr-dot " + dotCls), main, end);
      btn.addEventListener("click", () => selectClip(it.key));
      actionFrag.appendChild(btn);
    }

    const addBtn = el("button", "rs-add-row", "+ " + tr("js.companion.rig_studio.new_clip"));
    addBtn.type = "button";
    addBtn.id = "btnNewClip";
    addBtn.disabled = !C.rigStudio.isPackAuthorable(state.packInfo).ok;
    addBtn.addEventListener("click", createNewActionClip);
    frag.appendChild(addBtn);

    if (actions.some(item => item.kind === "clip-v2")) ui.railScroll.replaceChildren(actionFrag, frag);
    else ui.railScroll.replaceChildren(frag, actionFrag);
    const exposedN = actions.filter(a => a.expose_to_agent).length;
    ui.railFootL.textContent = tr("js.companion.rig_studio.rail_foot_clips", actions.length + sentOverrides);
    ui.railFootR.textContent = tr("js.companion.rig_studio.rail_foot_exposed", exposedN);
  }

  function resetSentinelToBuiltin(item) {
    if (!item) return;
    item.saved = false;
    item.kind = "builtin";
    item.file = "";
    item.description = "";
    item.expression = "";
    item.prop = "";
    item.expose_to_agent = false;
    item.loop = !!SENTINEL_DEFAULTS[item.key]?.loop;
    item.duration_s = 1.4;
    item.rawEntry = null;
    item.clip = null;
    item.vrmaBuffer = null;
  }

  function createSentinelOverride(targetItem) {
    const item = targetItem || getSelectedItem();
    if (!item || !item.isSentinel || item.kind !== "builtin") return false;
    // A mapped std sentinel is seeded by the daemon (clips-v2); a read-only
    // pack keeps its fork-first guard.
    if (C.rigStudio.SENTINEL_STD_SEED[item.key] && S.seedSentinelFromStd) {
      if (isReadOnlyClip(item) || !C.rigStudio.isPackAuthorable(state.packInfo).ok) return false;
      void S.seedSentinelFromStd(item);
      return true;
    }
    history.runTx({ kind: "item", key: item.key }, () => {
      const clip = C.rigStudio.makeSentinelSeedClip(item.key, S.stage?.getPoseSnapshot?.());
      item.kind = "clip";
      item.file = "clips/" + item.key + ".clip.json";
      item.clip = clip;
      item.loop = clip.loop;
      item.duration_s = clip.duration_s;
      history.syncItemDirty(item);
    });
    renderRail();
    renderTimeline();
    S.renderInspector?.();
    S.renderExpoStrip?.();
    syncTopBar();
    evaluateCurrentPose();
    return true;
  }

  function createNewActionClip() {
    let idx = customActionsList().length + 1;
    let key = "custom_action_" + idx;
    while (state.items.has(key) || SENTINEL_KEYS.includes(key)) key = "custom_action_" + (++idx);
    const clip = makeDefaultClip(key);
    const item = {
      key,
      isSentinel: false,
      saved: false,
      kind: "clip",
      file: "clips/" + key + ".clip.json",
      description: "",
      expression: "",
      prop: "",
      expose_to_agent: false,
      loop: false,
      duration_s: clip.duration_s,
      rawEntry: null,
      clip,
      dirty: true
    };
    history.beginTx({ kind: "item", key });
    try {
      state.items.set(key, item);
      history.syncItemDirty(item);
      history.commitTx({ nextKey: key, selectedKey: key, selectedKfIdx: 0 });
    } catch (err) {
      history.cancelTx();
      throw err;
    }
    selectClip(key);
    showToast(tr("js.companion.rig_studio.toast.new_clip", key));
  }

  async function readLegacyClip(item, gen) {
    const res = await C.fetchPackClip({ id: state.packInfo.id, rev: state.rev }, item.file);
    // The shared loader may retry at a newer revision. A Studio write needs
    // the manifest from that revision to detect any newly shadowed keys.
    if (res?.rev && res.rev !== state.rev) {
      if (gen === selectGen) showBanner(tr("js.companion.rig_studio.err.conflict"), { error: true, reload: true });
      return null;
    }
    return res;
  }

  async function selectClip(key) {
    history.flushPendingTx();
    const gen = ++selectGen;
    v2Load?.abort();
    v2Load = null;
    state.selectedKey = key;
    state.selectedKfIdx = 0;
    state.playTime = 0;
    state.v2Total = 0;
    setPlaying(false);
    S.stage?.stopVrma();

    let item = state.items.get(key);
    if (!item && SENTINEL_KEYS.includes(key)) {
      item = {
        key,
        isSentinel: true,
        saved: false,
        kind: "builtin",
        file: "",
        loop: SENTINEL_DEFAULTS[key].loop,
        duration_s: 1.4,
        rawEntry: null,
        clip: null,
        dirty: false
      };
      state.items.set(key, item);
      history.recordSavedItem(item);
    }

    syncStageMode();
    if (item?.kind === "clip-v2" && !item.v2Asset && C.clipV2?.catalog(state.manifest).has(key)) {
      renderRail();
      renderTimeline();
      S.renderInspector?.();
      S.renderExpoStrip?.();
      syncTopBar();
      evaluateCurrentPose();
      const controller = new AbortController();
      v2Load = controller;
      try {
        const asset = await C.clipV2.open({
          id: state.packInfo.id, rev: state.rev, manifest: state.manifest
        }, key, controller.signal);
        if (gen !== selectGen) return;
        if (!isClipV2(asset.document)) throw new Error(CLIP_V2_NOTICE);
        item.v2Asset = asset;
        item.clip = asset.document;
        history.recordSavedItem(item);
      } catch (err) {
        if (gen === selectGen) showBanner(tr("js.companion.rig_studio.err.load_clip", key), { error: true });
      } finally {
        if (v2Load === controller) v2Load = null;
      }
      if (gen !== selectGen) return;
    } else if (item && item.saved && item.kind === "clip" && !item.clip && !item.loading) {
      item.loading = true;
      try {
        const res = await readLegacyClip(item, gen);
        if (res?.json) {
          if (isClipV2(res.json)) {
            item.kind = "clip-v2";
            item.dirty = false;
            history.pruneKey(key);
            if (gen === selectGen) {
              syncStageMode();
              showBanner(tr("js.companion.rig_studio.err.load_clip", key), { error: true });
            }
          } else {
            item.clip = res.json;
          }
          if (!item.dirty) history.recordSavedItem(item);
        }
      } catch (err) {
        if (gen === selectGen) showBanner(tr("js.companion.rig_studio.err.load_clip", item.key), { error: true });
      } finally {
        item.loading = false;
      }
      if (gen !== selectGen) return;
    } else if (item && item.saved && item.kind === "vrma") {
      try {
        if (!item.vrmaBuffer) {
          const res = await readLegacyClip(item, gen);
          item.vrmaBuffer = res?.buffer || null;
          if (gen !== selectGen) return;
        }
        if (item.vrmaBuffer && S.stage) {
          const info = await S.stage.loadVrmaBuffer(item.vrmaBuffer, !!item.loop);
          if (gen !== selectGen) return;
          if (info?.duration_s && !item.duration_s) {
            item.duration_s = info.duration_s;
            if (!item.dirty) history.recordSavedItem(item);
          }
        }
      } catch (err) {
        if (gen === selectGen) showBanner(tr("js.companion.rig_studio.err.load_clip", item.key), { error: true });
      }
      if (gen !== selectGen) return;
    }

    if (gen !== selectGen) return;
    if (item?.prop && item.prop !== "none") applyProp(item.prop);
    else if (item?.clip?.prop?.id) applyProp(item.clip.prop.id);

    renderRail();
    renderTimeline();
    S.renderInspector?.();
    S.renderExpoStrip?.();
    syncTopBar();
    evaluateCurrentPose();
    S.author?.selection();
  }

  function setPlaying(flag) {
    const item = getSelectedItem();
    if (!canPlay(item)) flag = false;
    state.playing = !!flag;
    ui.btnPlay.textContent = state.playing ? "❚❚" : "▶";
    S.stage?.setPlaying(state.playing, item?.kind === "vrma" ? "vrma" : "clip");
  }

  function canPlay(item) {
    if (item?.kind === "clip-v2" || isClipV2(item?.clip)) return !!item.v2Asset;
    return item?.kind === "vrma" || (item?.kind === "clip" && !!item.clip);
  }

  function renderTimeline() {
    const item = getSelectedItem();
    const readOnly = item?.kind === "clip-v2" || isClipV2(item?.clip);
    ui.pEase.hidden = ui.btnSnap.hidden = readOnly;
    const isEditableClip = !readOnly && item?.kind === "clip" && !!item.clip;
    const dur = clipDuration(item);
    ui.btnPlay.disabled = readOnly ? !canPlay(item) : !item || (item.kind !== "clip" && item.kind !== "vrma");
    ui.btnLoop.classList.toggle("on", readOnly ? Array.isArray(item.v2Asset?.loop) : !!item?.loop);
    ui.btnLoop.disabled = readOnly || !item || item.kind === "builtin";
    ui.pDur.disabled = !isEditableClip;
    ui.pEase.disabled = !isEditableClip;
    ui.btnSnap.disabled = !isEditableClip || (item.clip.keyframes.length >= MAX_STUDIO_KEYFRAMES);
    ui.vSpeed.textContent = currentSpeed().toFixed(1) + "x";
    ui.vDur.textContent = dur.toFixed(1) + "s";
    ui.vEase.textContent = isEditableClip ? (item.clip.easing || "ease_in_out") : (item?.kind === "vrma" ? ".vrma" : "—");
    if (!tlMetrics.ready) measureTimelineMetrics();
    updateTimelineTimeReadout(dur);

    // Ruler ticks
    ui.ruler.replaceChildren();
    const steps = 8;
    for (let i = 0; i <= steps; i++) {
      const pct = (i / steps) * 100;
      const major = i % 2 === 0;
      const tick = el("span", "rs-tick" + (major ? " maj" : ""));
      tick.style.left = pct + "%";
      ui.ruler.appendChild(tick);
      if (major) {
        const lbl = el("span", "rs-tick-l", ((dur * i) / steps).toFixed(1) + "s");
        lbl.style.left = pct + "%";
        ui.ruler.appendChild(lbl);
      }
    }

    // Keyframe cards
    ui.lane.replaceChildren();
    if (readOnly && S.author) {
      S.author.timeline();
    } else if (readOnly) {
      const notice = el("span", "rs-note", CLIP_V2_NOTICE);
      notice.setAttribute("role", "status");
      ui.lane.appendChild(notice);
    } else if (isEditableClip) {
      item.clip.keyframes.forEach((kf, idx) => {
        const pct = Math.max(0, Math.min(100, (kf.t / Math.max(0.1, dur)) * 100));
        const card = el("button", "rs-kfc" + (idx === state.selectedKfIdx ? " sel" : ""));
        card.type = "button";
        card.style.left = pct + "%";
        card.dataset.kfIdx = String(idx);
        const kt = el("span", "rs-kt");
        kt.append(el("b", "", kf.label || ("kf_" + (idx + 1))), el("span", "", kf.t.toFixed(2) + "s"));
        card.append(el("span", "rs-kfc-dot"), kt);
        if (item.clip.keyframes.length > 1) {
          const del = el("span", "rs-kx", "×");
          del.title = tr("js.companion.rig_studio.remove_kf");
          del.addEventListener("click", ev => {
            ev.stopPropagation();
            history.runTx({ kind: "item", key: item.key }, () => {
              item.clip.keyframes.splice(idx, 1);
              state.selectedKfIdx = Math.max(0, Math.min(state.selectedKfIdx, item.clip.keyframes.length - 1));
              history.syncItemDirty(item);
            });
            renderTimeline();
            S.renderInspector?.();
            syncTopBar();
            evaluateCurrentPose();
          });
          card.appendChild(del);
        }
        card.addEventListener("click", ev => {
          ev.stopPropagation();
          state.selectedKfIdx = idx;
          state.playTime = kf.t;
          setPlaying(false);
          renderTimeline();
          S.renderInspector?.();
          evaluateCurrentPose();
        });
        ui.lane.appendChild(card);
      });
    }
  }

  function ensureTimelineTimeNodes() {
    if (tlTimeCurEl && tlTimeDurNode && tlTimeCurEl.parentNode === ui.tlTime) return;
    const existingB = ui.tlTime.querySelector("b");
    if (existingB && existingB.nextSibling && existingB.nextSibling.nodeType === 3) {
      tlTimeCurEl = existingB;
      tlTimeDurNode = existingB.nextSibling;
    } else {
      tlTimeCurEl = el("b", "", "0.00");
      tlTimeDurNode = document.createTextNode(" / 1.40s");
      ui.tlTime.replaceChildren(tlTimeCurEl, tlTimeDurNode);
    }
    lastTimeCurStr = tlTimeCurEl.textContent || "";
    lastTimeDurStr = tlTimeDurNode.nodeValue || "";
  }

  function updateTimelineTimeReadout(dur) {
    S.author?.time();
    const d = getSelectedItem()?.kind === "clip-v2" ? dur : Math.max(0.1, Number(dur) || 1.4);
    ensureTimelineTimeNodes();
    const curStr = state.playTime.toFixed(2);
    if (curStr !== lastTimeCurStr) {
      lastTimeCurStr = curStr;
      tlTimeCurEl.textContent = curStr;
    }
    const durStr = " / " + d.toFixed(2) + "s";
    if (durStr !== lastTimeDurStr) {
      lastTimeDurStr = durStr;
      tlTimeDurNode.nodeValue = durStr;
    }
    const leftPx = tlMetrics.laneWidth > 0
      ? tlMetrics.laneOffset + Math.max(0, Math.min(1, d > 0 ? state.playTime / d : 0)) * tlMetrics.laneWidth
      : 52;
    const xf = "translateX(" + leftPx.toFixed(1) + "px)";
    if (xf !== lastPlayheadTransform) {
      lastPlayheadTransform = xf;
      ui.playhead.style.transform = xf;
    }
  }

  function makeSlider(label, value, min, max, step, unit, onInput, sliderOpts) {
    const row = el("div", "rs-sl-row");
    const lbl = el("label", "", label);
    const inp = document.createElement("input");
    inp.type = "range";
    inp.min = String(min);
    inp.max = String(max);
    inp.step = String(step);
    inp.value = String(value);
    const formattedInit = formatVal(value, step, unit);
    const out = el("output", "", formattedInit);
    const txSlice = sliderOpts?.txSlice || null;
    let pointerTx = false;
    const resolveSlice = () => (typeof txSlice === "function" ? txSlice() : txSlice);
    const beginSliderTx = () => {
      if (pointerTx || !txSlice) return;
      const slice = resolveSlice();
      if (slice && history.beginTx(slice)) pointerTx = true;
    };
    const commitSliderTx = () => {
      if (!pointerTx) return;
      pointerTx = false;
      history.commitTx();
      syncTopBar();
    };
    if (txSlice) {
      inp.addEventListener("pointerdown", beginSliderTx);
      inp.addEventListener("change", commitSliderTx);
      inp.addEventListener("pointerup", commitSliderTx);
      inp.addEventListener("pointercancel", commitSliderTx);
      inp.addEventListener("blur", commitSliderTx);
    }
    inp.addEventListener("input", () => {
      if (!pointerTx && txSlice) {
        const slice = resolveSlice();
        if (slice) history.touchDebouncedTx({ ...slice, fieldTag: "slider:" + (sliderOpts?.liveKey || label) });
      }
      const v = Number(inp.value);
      const formatted = formatVal(v, step, unit);
      out.textContent = formatted;
      if (binding) binding.lastFormatted = formatted;
      onInput(v);
    });
    let binding = null;
    if (sliderOpts?.liveKey && typeof sliderOpts.registerLive === "function") {
      binding = { inp, out, step, unit, lastFormatted: formattedInit };
      sliderOpts.registerLive(sliderOpts.liveKey, binding);
    }
    row.append(lbl, inp, out);
    return row;
  }

  function formatVal(v, step, unit) {
    const n = Number(v) || 0;
    const dec = step < 0.05 ? 2 : (step < 1 ? 1 : 0);
    return n.toFixed(dec) + (unit || "");
  }

  function ensureKf(item) {
    if (isReadOnlyClip(item) || !item?.clip?.keyframes?.length) return null;
    const kf = item.clip.keyframes[state.selectedKfIdx] || item.clip.keyframes[0];
    if (!kf.head) kf.head = { yaw_deg: 0, pitch_deg: 0, roll_deg: 0, lean_deg: 0, turn_deg: 0 };
    if (!kf.hands) kf.hands = {};
    if (!kf.hands.left) kf.hands.left = { ik: [0.38, -0.42, 0.28], pole: [0.3, -0.4, -0.85], fingers: { preset: "relaxed" } };
    if (!kf.hands.right) kf.hands.right = { ik: [-0.38, -0.42, 0.28], pole: [-0.3, -0.4, -0.85], fingers: { preset: "relaxed" } };
    if (!kf.expression) kf.expression = {};
    return kf;
  }

  function renderInspectorHeader(item) {
    if (state.holdHandle) { state.holdHandle.destroy(); state.holdHandle = null; }
    ui.inspHead.replaceChildren();
    if (!item) return;
    ui.inspHead.appendChild(el("span", "rs-ck", item.key));
    const kindLbl = item.kind === "clip-v2" || isClipV2(item.clip) ? ".clip2.json" : item.isSentinel
      ? (item.kind === "builtin" ? tr("js.companion.rig_studio.badge.builtin") : tr("js.companion.rig_studio.badge.sentinel_override"))
      : (item.kind === "vrma" ? ".vrma" : ".clip.json");
    ui.inspHead.appendChild(el("span", "rs-badge " + (item.kind === "vrma" ? "info" : "ok"), kindLbl));
    ui.inspHead.appendChild(el("span", "rs-grow"));

    if (isReadOnlyClip(item)) return;
    if (item.saved) {
      const delBtn = el("button", "rs-hold-btn");
      delBtn.type = "button";
      delBtn.id = "btnHoldDelete";
      delBtn.appendChild(el("span", "", tr("js.companion.rig_studio.hold_delete")));
      ui.inspHead.appendChild(delBtn);
      if (window.WsHoldConfirm) {
        state.holdHandle = window.WsHoldConfirm.attach(delBtn, {
          duration: 1100,
          onConfirm: () => S.deleteClipFromPack?.(item)
        });
      }
    } else if (!item.isSentinel || item.dirty) {
      const disc = el("button", "rs-linkbtn", tr("js.companion.rig_studio.discard"));
      disc.type = "button";
      disc.addEventListener("click", () => {
        const key = item.key;
        history.beginTx({ kind: "item", key });
        try {
          if (item.isSentinel) {
            resetSentinelToBuiltin(item);
            history.syncItemDirty(item);
          } else {
            state.items.delete(key);
            state.selectedKey = "idle";
          }
          history.commitTx({ nextKey: key, selectedKey: state.selectedKey, selectedKfIdx: 0 });
        } catch (err) {
          history.cancelTx();
          throw err;
        }
        renderRail(); renderTimeline(); S.renderInspector?.(); S.renderExpoStrip?.(); syncTopBar(); evaluateCurrentPose();
      });
      ui.inspHead.appendChild(disc);
    }
  }

  Object.assign(S, {
    $,
    el,
    ui,
    state,
    history,
    stage: null,
    measureTimelineMetrics,
    syncUndoButtons,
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
    syncViewportHint,
    evaluateCurrentPose,
    clipDuration,
    canPlay,
    syncStageMode,
    renderPackMenu,
    renderRail,
    resetSentinelToBuiltin,
    createSentinelOverride,
    createNewActionClip,
    selectClip,
    setPlaying,
    renderTimeline,
    updateTimelineTimeReadout,
    makeSlider,
    formatVal,
    ensureKf,
    renderInspectorHeader
  });
})(window.WsCompanion);
