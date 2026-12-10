(function (C) {
  "use strict";

  // 4-pane Rig Studio timeline, clip selection, and stage-mode controller.
  // Clip/v2 authoring is owned by the TypeScript author module; legacy v1 and
  // .vrma clips remain strictly read-only for playback and conversion.

  const rs = C.rigStudio || {};
  const { isPackAuthorable, SENTINEL_KEYS = [] } = rs;

  function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }

  function mountTimeline(S) {
    const { state, ui, tr, el, showBanner, showToast, syncTopBar, history } = S;
    let selectGen = 0;
    let selectAbort = null;
    let lastHintText = null;
    let lastOverrideHidden = null;
    let laneLeft = 0;
    let laneWidth = 0;
    let tlBoldNode = null;
    let tlDurNode = null;

    function measureTimelineMetrics() {
      if (ui.lane && typeof ui.lane.offsetWidth === "number" && ui.lane.offsetWidth > 0) {
        laneLeft = Number(ui.lane.offsetLeft) || 0;
        laneWidth = ui.lane.offsetWidth;
      } else if (ui.lane?.getBoundingClientRect) {
        const lr = ui.lane.getBoundingClientRect();
        const trRect = ui.track?.getBoundingClientRect?.() || { left: 0 };
        laneLeft = lr.left - trRect.left;
        laneWidth = lr.width || 0;
      }
    }

    function getSelectedItem() {
      return state.items.get(state.selectedKey) || null;
    }

    function isReadOnlyClip(item) {
      if (!item) return true;
      if (item.readOnly) return true;
      return item.kind !== "clip-v2";
    }

    function getItemDuration(item) {
      if (!item) return 2.0;
      if (item.kind === "clip-v2") return Math.max(0.1, Number(item.v2Asset?.duration) || Number(item.duration_s) || 2.0);
      if (item.kind === "vrma") return Math.max(0.1, Number(item.vrmaDuration) || Number(item.duration_s) || 1.0);
      if (item.kind === "clip") return Math.max(0.1, Number(item.clip?.duration_s) || Number(item.duration_s) || 2.0);
      return 2.0;
    }

    function updateHint() {
      const item = getSelectedItem();
      let nextHint = "";
      if (state.drawerMode === "calibration") {
        nextHint = state.calibrationTarget === "ci_badge"
          ? tr("js.companion.rig_studio.hint.ci_badge")
          : tr("js.companion.rig_studio.hint.prop");
      } else if (state.drawerMode === "sm") {
        nextHint = tr("js.companion.rig_studio.hint.sm");
      } else if (!item || item.kind === "builtin") {
        nextHint = tr("js.companion.rig_studio.hint.readonly_builtin");
      } else if (item.kind === "vrma") {
        nextHint = tr("js.companion.rig_studio.hint.readonly_vrma");
      } else if (item.kind === "clip") {
        nextHint = tr("js.companion.rig_studio.hint.readonly_v1");
      } else {
        // Literal keys keep this derived family visible to the i18n usage scan.
        const hints = {
          bone: "js.companion.rig_studio.hint.bone",
          ik: "js.companion.rig_studio.hint.ik",
          pole: "js.companion.rig_studio.hint.pole",
          look: "js.companion.rig_studio.hint.look",
          prop: "js.companion.rig_studio.hint.prop_cue",
          hips: "js.companion.rig_studio.hint.hips",
          none: "js.companion.rig_studio.hint.none"
        };
        const sel = S.author?.getSelection?.();
        const trReason = sel?.kind === "cue" ? sel.capability?.translateReason : undefined;
        if (!item.readOnly && state.mode === "ik" && trReason === "js.companion.rig_studio.strip.reason.target_expression") {
          nextHint = tr("js.companion.rig_studio.hint.ik_expression");
        } else if (!item.readOnly && state.mode === "pole" && sel?.kind === "cue" && !sel.capability?.translate && trReason) {
          nextHint = tr(trReason);
        } else {
          nextHint = tr(hints[state.mode] || hints.none);
        }
      }
      if (ui.vpHint && nextHint !== lastHintText) {
        lastHintText = nextHint;
        ui.vpHint.textContent = nextHint;
      }
      updateSentinelBanner(item);
    }

    function syncStageMode() {
      const isCal = state.drawerMode === "calibration";
      if (S.stage) {
        S.stage.setClipEditable?.(false);
        if (isCal) {
          S.stage.setAuthorGizmo?.(null);
          S.stage.setCalibrationProp?.(state.calibrationTarget || "laptop");
        } else {
          S.stage.setCalibrationProp?.("");
        }
      }
      updateHint();
    }

    function updateSentinelBanner(item) {
      const show = !!item && item.kind === "builtin" && !!item.isSentinel && !!isPackAuthorable(state.packInfo).ok;
      const nextHidden = !show;
      if (ui.vpSentinelBanner && ui.vpSentinelBanner.hidden !== nextHidden) {
        ui.vpSentinelBanner.hidden = nextHidden;
      }
      if (ui.btnVpCreateOverride && lastOverrideHidden !== nextHidden) {
        lastOverrideHidden = nextHidden;
        ui.btnVpCreateOverride.hidden = nextHidden;
      }
      if (show && ui.vpSentinelBannerText) {
        ui.vpSentinelBannerText.textContent = tr("js.companion.rig_studio.sentinel_builtin_desc", item.key);
      }
    }

    function syncViewportHint() {
      updateHint();
    }

    function updateTimelineTimeReadout(dur) {
      const d = Math.max(0.1, Number(dur) || getItemDuration(getSelectedItem()));
      const t = clamp(Number(state.playTime) || 0, 0, d);
      if (ui.tlTime) {
        if (!tlBoldNode) {
          tlBoldNode = ui.tlTime.querySelector?.("b") || null;
          tlDurNode = tlBoldNode?.nextSibling || null;
        }
        if (tlBoldNode && tlDurNode) {
          tlBoldNode.textContent = t.toFixed(2);
          tlDurNode.nodeValue = " / " + d.toFixed(2) + "s";
        } else {
          tlBoldNode = el("b", "", t.toFixed(2));
          tlDurNode = document.createTextNode(" / " + d.toFixed(2) + "s");
          ui.tlTime.replaceChildren(tlBoldNode, tlDurNode);
        }
      }
      if (ui.playhead) {
        if (laneWidth <= 0) measureTimelineMetrics();
        if (laneWidth > 0) {
          const x = laneLeft + (t / d) * laneWidth;
          ui.playhead.style.transform = "translateX(" + x.toFixed(1) + "px)";
        }
      }
      S.author?.syncTimelineRange?.(d);
    }

    function renderRail() {
      if (S.author?.renderDeck) {
        S.author.renderDeck();
        return;
      }
      if (!ui.railScroll) return;
      const frag = document.createDocumentFragment();
      for (const item of state.items.values()) {
        const btn = el("button", "rs-deck-item" + (item.key === state.selectedKey ? " rs-sel" : ""), item.key);
        btn.type = "button";
        btn.addEventListener("click", () => { void selectClip(item.key); });
        frag.appendChild(btn);
      }
      ui.railScroll.replaceChildren(frag);
    }

    function renderExpoStrip() {
      S.author?.renderDeck?.();
    }

    function renderTimeline() {
      const item = getSelectedItem();
      const dur = getItemDuration(item);
      if (ui.ruler) {
        const frag = document.createDocumentFragment();
        const step = dur <= 1.5 ? 0.25 : (dur <= 4 ? 0.5 : 1.0);
        for (let t = 0; t <= dur + 1e-6; t += step) {
          const tick = el("span", "rs-tick", t.toFixed(step < 0.5 ? 2 : 1) + "s");
          tick.style.left = Math.min(100, (t / dur) * 100).toFixed(2) + "%";
          frag.appendChild(tick);
        }
        ui.ruler.replaceChildren(frag);
      }

      if (ui.lane) {
        if (!item) {
          ui.lane.replaceChildren();
        } else if (item.kind === "clip-v2") {
          if (S.author && item.clip) {
            S.author.timeline();
          } else {
            const msg = el("span", "rs-kfc", tr("js.companion.rig_studio.clip_v2_readonly_note"));
            msg.style.left = "50%";
            ui.lane.replaceChildren(msg);
          }
        } else if (item.kind === "clip" && Array.isArray(item.clip?.keyframes)) {
          const frag = document.createDocumentFragment();
          for (let i = 0; i < item.clip.keyframes.length; i++) {
            const kf = item.clip.keyframes[i];
            const kbtn = el("button", "rs-kfc" + (i === state.selectedKfIdx ? " rs-sel" : ""), (kf.label || ("kf " + (i + 1))) + " · " + Number(kf.t || 0).toFixed(2) + "s");
            kbtn.type = "button";
            // True position: the lane's CSS inset leaves room for endpoint labels.
            kbtn.style.left = clamp((Number(kf.t) || 0) / dur * 100, 0, 100).toFixed(2) + "%";
            kbtn.addEventListener("click", ev => {
              ev.stopPropagation();
              state.selectedKfIdx = i;
              state.playTime = clamp(Number(kf.t) || 0, 0, dur);
              setPlaying(false);
              evaluateCurrentPose();
              renderTimeline();
            });
            frag.appendChild(kbtn);
          }
          ui.lane.replaceChildren(frag);
        } else if (item.kind === "vrma") {
          const note = el("span", "rs-kfc", ".vrma · " + dur.toFixed(2) + "s");
          note.style.left = "50%";
          ui.lane.replaceChildren(note);
        } else {
          const note = el("span", "rs-kfc", tr("js.companion.rig_studio.tag.builtin"));
          note.style.left = "50%";
          ui.lane.replaceChildren(note);
        }
      }

      const playable = !!item && (
        (item.kind === "clip-v2" && !!item.v2Asset) ||
        (item.kind === "clip" && !!item.clip) ||
        (item.kind === "vrma" && !!item.vrmaLoaded)
      );
      if (ui.btnPlay) {
        ui.btnPlay.disabled = !playable;
        ui.btnPlay.textContent = state.playing ? "⏸" : "▶";
      }
      if (ui.btnLoop) {
        const canToggleLoop = !!item && ((item.kind === "vrma" && !!item.vrmaLoaded) || (item.kind === "clip-v2" && !item.readOnly && !!item.v2Asset));
        const loopOn = item?.kind === "clip-v2" ? (item.v2Asset?.loop !== null && item.v2Asset?.loop !== false) : item?.kind === "vrma" ? !!state.vrmaPreviewLoop : !!item?.loop;
        ui.btnLoop.disabled = !canToggleLoop;
        ui.btnLoop.classList.toggle("rs-on", loopOn);
      }
      updateTimelineTimeReadout(dur);
      updateSentinelBanner(item);
      syncStageMode();
    }

    function evaluateCurrentPose() {
      const item = getSelectedItem();
      if (!item || !S.stage) return;
      if (item.kind === "clip-v2") {
        if (item.v2Asset) {
          const previewAsset = S.author?.getPreviewAsset?.(item) || item.v2Asset;
          const previewTime = S.author?.getPreviewTime?.(item, state.v2Total) ?? state.v2Total;
          S.stage.applyClipV2?.(previewAsset, previewTime, 0);
        }
        return;
      }
      if (item.kind === "vrma") {
        if (item.vrmaLoaded) S.stage.seekVrma?.(state.playTime);
        return;
      }
      if (item.kind === "clip" && item.clip && C.vrmClip?.sampleClip) {
        const sample = C.vrmClip.sampleClip(item.clip, state.playTime);
        const kf = item.clip.keyframes?.[state.selectedKfIdx] || item.clip.keyframes?.[0] || null;
        S.stage.applyClipSample?.(sample, kf, false);
        return;
      }
      if (item.kind === "builtin") {
        S.stage.applyClipSample?.(null, null, false);
      }
    }

    function setPlaying(flag) {
      const item = getSelectedItem();
      const next = !!flag && !!item && (
        (item.kind === "clip-v2" && !!item.v2Asset) ||
        (item.kind === "clip" && !!item.clip) ||
        (item.kind === "vrma" && !!item.vrmaLoaded)
      );
      state.playing = next;
      if (next) S.author?.clearPreviewCue?.();
      S.author?.time?.();
      if (ui.btnPlay) ui.btnPlay.textContent = next ? "⏸" : "▶";
      S.stage?.setPlaying?.(next, item?.kind === "vrma" ? "vrma" : "clip");
    }

    async function selectClip(key, opts) {
      const item = state.items.get(key);
      if (!item) return;
      let loaded = true;
      const gen = ++selectGen;
      try { selectAbort?.abort?.(); } catch (_) {}
      selectAbort = typeof AbortController === "function" ? new AbortController() : null;
      const signal = selectAbort?.signal;

      state.selectedKey = key;
      state.vrmaPreviewLoop = item.kind === "vrma" && !!item.loop;
      state.selectedKfIdx = 0;
      state.playTime = 0;
      state.v2Total = 0;
      setPlaying(false);
      S.stage?.stopVrma?.();

      // Mode D pin (1994): simulator-driven clip playback must not pull drawer out of Mode D.
      if (!opts?.fromSimulator) {
        const targetMode = item.kind === "clip-v2" ? "timeline-v2" : "timeline-v1";
        if (opts?.focusTimeline || state.drawerMode === "timeline-v2" || state.drawerMode === "timeline-v1") {
          state.drawerMode = targetMode;
        }
      }

      if (item.kind === "clip-v2" && !item.v2Asset && state.packInfo) {
        try {
          const asset = await C.clipV2.open({ id: state.packInfo.id, rev: state.rev, manifest: state.manifest }, item.key, signal);
          if (gen !== selectGen) return;
          item.v2Asset = asset;
          item.clip = asset.document;
          item.duration_s = asset.duration;
          history.recordSavedItem(item);
        } catch (err) {
          if (gen !== selectGen || err?.name === "AbortError") return;
          loaded = false;
          showBanner(tr("js.companion.rig_studio.err.load_clip", key), { error: true });
        }
      } else if (item.kind === "clip" && !item.clip && item.saved && state.packInfo && C.fetchPackClip) {
        try {
          const fetched = await C.fetchPackClip({ ...state.packInfo, rev: state.rev }, item.file || ("clips/" + item.key + ".clip.json"), signal);
          if (gen !== selectGen) return;
          if (fetched?.rev && state.rev && fetched.rev !== state.rev) {
            showBanner(tr("js.companion.rig_studio.err.conflict"), { error: true, reload: true });
            renderRail();
            renderTimeline();
            S.author?.selection?.(opts);
            syncTopBar();
            return;
          }
          if (fetched?.json?.schema === C.clipV2?.schema) {
            // An unexpected v2 document in a legacy namespace stays out of v1 playback.
            item.kind = "clip-v2";
            item.clip = undefined;
            item.v2Asset = null;
            item.readOnly = true;
            loaded = false;
            showBanner(tr("js.companion.rig_studio.err.load_clip", key), { error: true });
          } else if (fetched?.json) {
            item.clip = fetched.json;
            history.recordSavedItem(item);
          }
        } catch (err) {
          if (gen !== selectGen) return;
          loaded = false;
          showBanner(tr("js.companion.rig_studio.err.load_clip", key), { error: true });
        }
      } else if (item.kind === "vrma" && state.packInfo && S.stage?.loadVrmaBuffer) {
        try {
          if (!item.vrmaBuffer) {
            const url = "/api/companion/packs/" + encodeURIComponent(state.packInfo.id) + "/" +
              (item.file || ("clips/" + encodeURIComponent(item.key) + ".vrma")) +
              "?rev=" + encodeURIComponent(state.rev || "");
            const resp = await fetch(url, { credentials: "same-origin", signal });
            if (!resp.ok) throw new Error("HTTP " + resp.status);
            item.vrmaBuffer = await resp.arrayBuffer();
          }
          if (gen !== selectGen) return;
          const info = await S.stage.loadVrmaBuffer(item.vrmaBuffer, state.vrmaPreviewLoop);
          if (gen !== selectGen) return;
          if (info) {
            item.vrmaLoaded = true;
            item.vrmaDuration = info.duration_s || 1.0;
          }
        } catch (err) {
          if (gen !== selectGen || err?.name === "AbortError") return;
          loaded = false;
          showBanner(tr("js.companion.rig_studio.err.load_clip", item.key), { error: true });
        }
      }

      if (gen !== selectGen) return;
      renderRail();
      renderTimeline();
      evaluateCurrentPose();
      S.author?.selection?.(opts);
      syncTopBar();
      if (loaded) S.rememberSelection?.(key);
    }

    return {
      getSelectedItem,
      isReadOnlyClip,
      getItemDuration,
      renderRail,
      renderExpoStrip,
      renderTimeline,
      updateTimelineTimeReadout,
      selectClip,
      syncStageMode,
      evaluateCurrentPose,
      setPlaying,
      updateHint,
      syncViewportHint,
      measureTimelineMetrics
    };
  }

  C._rigStudio = C._rigStudio || {};
  C._rigStudio.mountTimeline = mountTimeline;
})(window.WsCompanion);
