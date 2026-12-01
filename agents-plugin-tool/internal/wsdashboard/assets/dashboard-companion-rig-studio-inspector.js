(function (C) {
  "use strict";

  // Control-Rig & Pack Clip Studio inspector tabs (Rig controls, Prop
  // calibration, Warnings, Agent exposure & live <<<ACTIONS>>> catalog preview).
  const S = C?._rigStudio;
  if (typeof document === "undefined" || !S?.ui) return;

  const {
    SENTINEL_KEYS,
    EASING_OPTIONS,
    MAX_DESC_RUNES,
    validateActionKey,
    isReadOnlyClip,
    validateDescription,
    formatActionsPreview,
    makeDefaultClip,
    formatAttachSpaceOptions
  } = C.rigStudio;

  const {
    EXPRESSION_CHIPS,
    FINGER_PRESET_NAMES,
    FINGER_DIGIT_LABELS,
    tr,
    $,
    el,
    ui,
    state,
    history,
    getSelectedItem,
    customActionsList,
    syncTopBar,
    applyProp,
    evaluateCurrentPose,
    renderRail,
    renderTimeline,
    makeSlider,
    formatVal,
    ensureKf,
    renderInspectorHeader
  } = S;

  const liveSliders = new Map();
  const registerLive = (key, binding) => liveSliders.set(key, binding);

  function setLiveSlider(key, val) {
    const b = liveSliders.get(key);
    if (!b) return;
    const n = Number(val) || 0;
    const formatted = formatVal(n, b.step, b.unit);
    if (b.lastFormatted === formatted) return;
    b.lastFormatted = formatted;
    b.inp.value = String(n);
    b.out.textContent = formatted;
  }

  function syncInspectorValues() {
    if (state.inspectorTab !== "rig") return;
    const item = getSelectedItem();
    if (item && item.kind === "clip" && item.clip) {
      const kf = ensureKf(item);
      if (kf) {
        if (kf.head) {
          setLiveSlider("head.yaw_deg", kf.head.yaw_deg || 0);
          setLiveSlider("head.pitch_deg", kf.head.pitch_deg || 0);
          setLiveSlider("head.roll_deg", kf.head.roll_deg || 0);
          setLiveSlider("head.lean_deg", kf.head.lean_deg || 0);
          setLiveSlider("head.turn_deg", kf.head.turn_deg || 0);
        }
        const hand = kf.hands?.[state.handSide];
        if (hand) {
          if (Array.isArray(hand.ik)) {
            for (let i = 0; i < 3; i++) setLiveSlider("ik." + i, hand.ik[i] || 0);
          }
          if (Array.isArray(hand.pole)) {
            for (let i = 0; i < 3; i++) setLiveSlider("pole." + i, hand.pole[i] || 0);
          }
        }
      }
    }
    if (state.propId !== "none") {
      const cal = state.calibration?.props?.[state.propId];
      if (cal) {
        if (Array.isArray(cal.offset)) {
          for (let i = 0; i < 3; i++) setLiveSlider("prop.offset." + i, cal.offset[i] || 0);
        }
        if (Array.isArray(cal.rotation_deg)) {
          for (let i = 0; i < 3; i++) setLiveSlider("prop.rot." + i, cal.rotation_deg[i] || 0);
        }
        if (Number.isFinite(cal.scale)) setLiveSlider("prop.scale", cal.scale);
      }
    }
  }

  function renderInspector() {
    liveSliders.clear();
    const item = getSelectedItem();
    ui.inspBody.closest?.(".rs-insp")?.classList.toggle("rsa-v2", item?.kind === "clip-v2");
    renderInspectorHeader(item);
    ui.inspBody.replaceChildren();
    if (item?.kind === "clip-v2") { S.author?.inspector(); return; }
    if (!item || isReadOnlyClip(item)) return;

    if (state.inspectorTab === "agent") {
      renderAgentTab(item);
      return;
    }

    // Rig tab
    if (item.isSentinel && item.kind === "builtin") {
      const sec = el("div", "rs-insp-sec");
      sec.append(
        el("p", "rs-note rs-mb-8", tr("js.companion.rig_studio.sentinel_builtin_desc", item.key)),
        (() => {
          const btn = el("button", "rs-tbtn primary", tr("js.companion.rig_studio.create_override"));
          btn.type = "button";
          btn.id = "btnCreateOverride";
          btn.addEventListener("click", () => S.createSentinelOverride?.(item));
          return btn;
        })()
      );
      ui.inspBody.appendChild(sec);
      appendPropCalibrationSection();
      appendWarningsSection();
      return;
    }

    if (item.kind === "vrma") {
      const sec = el("div", "rs-insp-sec");
      sec.appendChild(el("p", "rs-note", tr("js.companion.rig_studio.vrma_readonly_note")));
      ui.inspBody.appendChild(sec);
      appendPropCalibrationSection();
      appendWarningsSection();
      return;
    }

    const kf = ensureKf(item);
    if (!kf) return;
    const itemTx = () => ({ kind: "item", key: item.key });
    const markItemEdited = () => {
      const was = item.dirty;
      history.syncItemDirty(item);
      if (item.dirty !== was) syncTopBar();
      evaluateCurrentPose();
    };

    // 1. Keyframe label & easing
    {
      const sec = el("div", "rs-insp-sec");
      const sh = el("div", "rs-sh");
      sh.append(el("span", "", tr("js.companion.rig_studio.sec.keyframe")), el("span", "rs-mono", kf.t.toFixed(2) + "s"));
      const lblInp = el("input", "rs-inp rs-mb-7");
      lblInp.type = "text";
      lblInp.maxLength = 32;
      lblInp.value = kf.label || "";
      lblInp.placeholder = "label";
      lblInp.addEventListener("input", () => {
        history.touchDebouncedTx({ kind: "item", key: item.key, fieldTag: "kf_label:" + state.selectedKfIdx });
        kf.label = lblInp.value;
        history.syncItemDirty(item);
        renderTimeline(); syncTopBar();
      });
      lblInp.addEventListener("blur", () => history.flushPendingTx());
      const chips = el("div", "rs-chips");
      for (const ez of EASING_OPTIONS) {
        const c = el("button", "rs-chip" + ((kf.easing || "ease_in_out") === ez ? " on" : ""), ez);
        c.type = "button";
        c.addEventListener("click", () => {
          history.runTx({ kind: "item", key: item.key }, () => {
            kf.easing = ez;
            history.syncItemDirty(item);
          });
          renderInspector(); syncTopBar(); evaluateCurrentPose();
        });
        chips.appendChild(c);
      }
      sec.append(sh, lblInp, chips);
      ui.inspBody.appendChild(sec);
    }

    // 2. Head & Torso
    {
      const sec = el("div", "rs-insp-sec");
      sec.appendChild(el("div", "rs-sh", tr("js.companion.rig_studio.sec.head")));
      for (const [k, lbl, lo, hi] of [
        ["yaw_deg", "Yaw", -45, 45], ["pitch_deg", "Pitch", -30, 30], ["roll_deg", "Roll", -25, 25],
        ["lean_deg", "Lean", -20, 20], ["turn_deg", "Turn", -30, 30]
      ]) {
        sec.appendChild(makeSlider(lbl, kf.head[k] || 0, lo, hi, 1, "°", v => {
          kf.head[k] = v; markItemEdited();
        }, { liveKey: "head." + k, registerLive, txSlice: itemTx }));
      }
      ui.inspBody.appendChild(sec);
    }

    // 3. Hand IK & Elbow Pole
    {
      const sec = el("div", "rs-insp-sec");
      const sh = el("div", "rs-sh");
      sh.appendChild(el("span", "", tr("js.companion.rig_studio.sec.hand_ik")));
      const lr = el("span", "rs-lr");
      for (const side of ["left", "right"]) {
        const b = el("button", state.handSide === side ? "on" : "", side === "left" ? "L" : "R");
        b.type = "button";
        b.addEventListener("click", () => {
          state.handSide = side;
          S.stage?.setSide(side);
          renderInspector();
        });
        lr.appendChild(b);
      }
      sh.appendChild(lr);
      sec.appendChild(sh);
      const hand = kf.hands[state.handSide];
      if (!Array.isArray(hand.ik)) hand.ik = [state.handSide === "left" ? 0.38 : -0.38, -0.42, 0.28];
      if (!Array.isArray(hand.pole)) hand.pole = [state.handSide === "left" ? 0.3 : -0.3, -0.4, -0.85];
      ["X", "Y", "Z"].forEach((ax, i) => {
        sec.appendChild(makeSlider("IK " + ax, hand.ik[i], -1.2, 1.2, 0.01, "", v => {
          hand.ik[i] = v; markItemEdited();
        }, { liveKey: "ik." + i, registerLive, txSlice: itemTx }));
      });
      ["X", "Y", "Z"].forEach((ax, i) => {
        sec.appendChild(makeSlider("Pole " + ax, hand.pole[i], -1, 1, 0.05, "", v => {
          hand.pole[i] = v; markItemEdited();
        }, { liveKey: "pole." + i, registerLive, txSlice: itemTx }));
      });
      ui.inspBody.appendChild(sec);
    }

    // 4. Target Attach (D7)
    {
      const sec = el("div", "rs-insp-sec");
      sec.appendChild(el("div", "rs-sh", tr("js.companion.rig_studio.sec.target_attach")));
      for (const slot of ["gaze", "head", "hand_l", "hand_r"]) {
        const spec = kf.target_attach?.[slot] || { space: "free", weight: 1, offset: [0, 0, 0] };
        const card = el("div", "rs-ta-card");
        card.dataset.attachSlot = slot;
        const head = el("div", "rs-ta-head");
        head.appendChild(el("span", "rs-ta-slot rs-mono", slot));
        const sel = el("select", "rs-sel");
        sel.dataset.attachSelect = slot;
        for (const opt of formatAttachSpaceOptions(spec.space)) {
          const o = document.createElement("option");
          o.value = opt.value;
          o.textContent = opt.label;
          if (opt.value === (spec.space || "free")) o.selected = true;
          sel.appendChild(o);
        }
        sel.addEventListener("change", () => {
          history.runTx({ kind: "item", key: item.key }, () => {
            if (!kf.target_attach) kf.target_attach = {};
            if (sel.value === "free") {
              delete kf.target_attach[slot];
              if (!Object.keys(kf.target_attach).length) delete kf.target_attach;
            } else {
              kf.target_attach[slot] = {
                space: sel.value,
                weight: Number.isFinite(spec.weight) ? spec.weight : 1,
                offset: Array.isArray(spec.offset) ? spec.offset.slice(0, 3) : [0, 0, 0]
              };
            }
            history.syncItemDirty(item);
          });
          if (sel.value.startsWith("prop:smartphone")) applyProp("smartphone");
          else if (sel.value.startsWith("prop:laptop")) applyProp("laptop");
          renderInspector(); syncTopBar(); evaluateCurrentPose();
        });
        head.appendChild(sel);
        card.appendChild(head);

        if (spec.space && spec.space !== "free") {
          const body = el("div", "rs-ta-body");
          const wVal = Number.isFinite(spec.weight) ? spec.weight : 1;
          const off = Array.isArray(spec.offset) ? spec.offset : [0, 0, 0];
          body.appendChild(makeSlider("Weight", wVal, 0, 1, 0.05, "", v => {
            kf.target_attach[slot].weight = v; markItemEdited();
          }, { txSlice: itemTx }));
          ["Off X", "Off Y", "Off Z"].forEach((lbl, i) => {
            body.appendChild(makeSlider(lbl, off[i] || 0, -0.5, 0.5, 0.01, "m", v => {
              if (!Array.isArray(kf.target_attach[slot].offset)) kf.target_attach[slot].offset = [0, 0, 0];
              kf.target_attach[slot].offset[i] = v;
              markItemEdited();
            }, { txSlice: itemTx }));
          });
          card.appendChild(body);
        }
        sec.appendChild(card);
      }
      ui.inspBody.appendChild(sec);
    }

    // 5. 30-bone Fingers (reusing FINGER_PRESETS)
    {
      const sec = el("div", "rs-insp-sec");
      const hand = kf.hands[state.handSide];
      if (!hand.fingers) hand.fingers = { preset: "relaxed" };
      const resolved = C.vrmIk.resolveFingerSpec(hand.fingers);
      sec.appendChild(el("div", "rs-sh", tr("js.companion.rig_studio.sec.fingers") + " (" + state.handSide.toUpperCase() + ")"));
      const chips = el("div", "rs-chips rs-mb-7");
      for (const pn of FINGER_PRESET_NAMES) {
        const c = el("button", "rs-chip" + (hand.fingers.preset === pn && !hand.fingers.curl ? " on" : ""), pn);
        c.type = "button";
        c.addEventListener("click", () => {
          history.runTx({ kind: "item", key: item.key }, () => {
            hand.fingers = { preset: pn };
            history.syncItemDirty(item);
          });
          renderInspector(); syncTopBar(); evaluateCurrentPose();
        });
        chips.appendChild(c);
      }
      sec.appendChild(chips);
      sec.appendChild(makeSlider("ThumbOpp", resolved.thumb_opp, -0.5, 1.5, 0.05, "", v => {
        hand.fingers.thumb_opp = v; markItemEdited();
      }, { txSlice: itemTx }));
      sec.appendChild(makeSlider("Spread", resolved.spread, -0.3, 0.5, 0.02, "", v => {
        hand.fingers.spread = v; markItemEdited();
      }, { txSlice: itemTx }));
      FINGER_DIGIT_LABELS.forEach((digit, dIdx) => {
        const avg = (resolved.curl[dIdx * 3] + resolved.curl[dIdx * 3 + 1] + resolved.curl[dIdx * 3 + 2]) / 3;
        sec.appendChild(makeSlider(digit, avg, -0.3, 1.6, 0.05, "", v => {
          const nextCurl = (Array.isArray(hand.fingers.curl) && hand.fingers.curl.length === 15)
            ? hand.fingers.curl.slice()
            : resolved.curl.slice();
          nextCurl[dIdx * 3] = Number(v.toFixed(2));
          nextCurl[dIdx * 3 + 1] = Number(Math.min(1.8, v * 1.05).toFixed(2));
          nextCurl[dIdx * 3 + 2] = Number(Math.min(1.8, v * 0.65).toFixed(2));
          hand.fingers.curl = nextCurl;
          markItemEdited();
        }, { txSlice: itemTx }));
      });
      ui.inspBody.appendChild(sec);
    }

    // 6. Expressions
    {
      const sec = el("div", "rs-insp-sec");
      sec.appendChild(el("div", "rs-sh", tr("js.companion.rig_studio.sec.expressions")));
      const chips = el("div", "rs-chips rs-mb-7");
      for (const ex of EXPRESSION_CHIPS) {
        const active = (kf.expression[ex] || 0) > 0.001;
        const c = el("button", "rs-chip" + (active ? " on" : ""), ex);
        c.type = "button";
        c.addEventListener("click", () => {
          history.runTx({ kind: "item", key: item.key }, () => {
            if (active) delete kf.expression[ex];
            else if (Object.keys(kf.expression).length < 8) kf.expression[ex] = 1.0;
            history.syncItemDirty(item);
          });
          renderInspector(); syncTopBar(); evaluateCurrentPose();
        });
        chips.appendChild(c);
      }
      sec.appendChild(chips);
      for (const [k, v] of Object.entries(kf.expression)) {
        sec.appendChild(makeSlider(k, v, 0, 1, 0.05, "", nv => {
          if (nv <= 0.001) delete kf.expression[k];
          else kf.expression[k] = nv;
          markItemEdited();
        }, { txSlice: itemTx }));
      }
      ui.inspBody.appendChild(sec);
    }

    appendPropCalibrationSection();
    appendWarningsSection();
  }

  function appendPropCalibrationSection() {
    if (state.propId === "none") return appendBadgeSection();
    const sec = el("div", "rs-insp-sec");
    sec.appendChild(el("div", "rs-sh", tr("js.companion.rig_studio.sec.prop_cal") + " (" + state.propId + ")"));
    if (!state.calibration.props) state.calibration.props = {};
    if (!state.calibration.props[state.propId]) {
      state.calibration.props[state.propId] = { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 };
    }
    const cal = state.calibration.props[state.propId];
    if (!Array.isArray(cal.offset)) cal.offset = [0, 0, 0];
    if (!Array.isArray(cal.rotation_deg)) cal.rotation_deg = [0, 0, 0];
    const calTx = () => ({ kind: "calibration" });
    const onCal = () => {
      const wasDirty = state.calibrationDirty;
      history.syncCalibrationDirty();
      S.stage?.setCalibration(state.calibration);
      if (state.calibrationDirty !== wasDirty) syncTopBar();
      evaluateCurrentPose();
    };
    ["Off X", "Off Y", "Off Z"].forEach((lbl, i) => {
      sec.appendChild(makeSlider(lbl, cal.offset[i] || 0, -0.5, 0.5, 0.01, "m", v => { cal.offset[i] = v; onCal(); }, { liveKey: "prop.offset." + i, registerLive, txSlice: calTx }));
    });
    ["Rot X", "Rot Y", "Rot Z"].forEach((lbl, i) => {
      sec.appendChild(makeSlider(lbl, cal.rotation_deg[i] || 0, -180, 180, 1, "°", v => { cal.rotation_deg[i] = v; onCal(); }, { liveKey: "prop.rot." + i, registerLive, txSlice: calTx }));
    });
    sec.appendChild(makeSlider("Scale", Number.isFinite(cal.scale) ? cal.scale : 1, 0.25, 4, 0.05, "x", v => { cal.scale = v; onCal(); }, { liveKey: "prop.scale", registerLive, txSlice: calTx }));
    ui.inspBody.appendChild(sec);
    appendBadgeSection();
  }

  // Werkschaft CI lapel pin: show toggle + manual offset/scale over the one-time
  // auto-raycast fit. Pruned into calibration.badge (T0 additive pack key), so
  // the live stage and, after save, the dashboard overlay rig pick it up.
  function appendBadgeSection() {
    const B = C.vrmBadge;
    if (!B) return;
    const sec = el("div", "rs-insp-sec");
    sec.id = "rsBadgeSec";
    sec.appendChild(el("div", "rs-sh", tr("js.companion.rig_studio.sec.ci_badge")));
    const cur = B.normalizeBadgeCalibration(state.calibration);
    const calTx = () => ({ kind: "calibration" });
    const status = el("p", "rs-note rs-mb-8", "");
    const syncStatus = () => {
      const d = S.stage?.getDebugState?.()?.badge;
      status.textContent = !d?.attached ? "" : d.method === "raycast"
        ? tr("js.companion.rig_studio.ci_badge.raycast", d.bone, d.hits)
        : tr("js.companion.rig_studio.ci_badge.fallback");
    };
    const write = patch => {
      const wasDirty = state.calibrationDirty;
      B.writeBadgeCalibration(state.calibration, patch);
      history.syncCalibrationDirty();
      S.stage?.setCalibration(state.calibration);
      if (state.calibrationDirty !== wasDirty) syncTopBar();
      syncStatus();
    };
    const swt = el("label", "rs-swt rs-mb-8" + (cur.enabled ? " on" : ""));
    const chk = document.createElement("input");
    chk.type = "checkbox";
    chk.className = "rs-sr-only";
    chk.id = "badgeEnabledChk";
    chk.checked = cur.enabled;
    chk.addEventListener("change", () => {
      history.runTx(calTx(), () => write({ enabled: chk.checked }));
      renderInspector();
      syncTopBar();
    });
    swt.append(chk, el("span", "rs-trk"), el("span", "", tr("js.companion.rig_studio.ci_badge.enabled")));
    sec.append(swt, status);
    syncStatus();
    // Offsets edit in whole millimetres (stored in metres): fits the 40px value
    // column and matches pin-scale adjustments.
    const L = B.LIMITS;
    const rows = [
      ["x", tr("js.companion.rig_studio.ci_badge.offset_x")],
      ["y", tr("js.companion.rig_studio.ci_badge.offset_y")],
      ["z", tr("js.companion.rig_studio.ci_badge.depth")]
    ];
    rows.forEach(([k, lbl], i) => {
      sec.appendChild(makeSlider(lbl, Math.round(cur.offset[i] * 1000), L[k][0] * 1000, L[k][1] * 1000, 1, "mm",
        v => write({ [k]: v / 1000 }), { liveKey: "badge." + k, registerLive, txSlice: calTx }));
    });
    sec.appendChild(makeSlider(tr("js.companion.rig_studio.ci_badge.scale"), cur.scale, L.scale[0], L.scale[1], 0.01, "x",
      v => write({ scale: v }), { liveKey: "badge.scale", registerLive, txSlice: calTx }));
    const reset = el("button", "rs-tbtn", tr("js.companion.rig_studio.ci_badge.reset"));
    reset.type = "button";
    reset.id = "btnBadgeReset";
    reset.addEventListener("click", () => {
      history.runTx(calTx(), () => write({ x: 0, y: 0, z: 0, scale: 1 }));
      renderInspector();
      syncTopBar();
    });
    sec.appendChild(reset);
    ui.inspBody.appendChild(sec);
  }

  function appendWarningsSection() {
    const warns = state.packInfo?.clipWarnings;
    if (!Array.isArray(warns) || !warns.length) return;
    const sec = el("div", "rs-insp-sec");
    sec.appendChild(el("div", "rs-sh", tr("js.companion.rig_studio.sec.warnings")));
    const ul = el("ul", "rs-warn-list");
    for (const w of warns) ul.appendChild(el("li", "", String(w)));
    sec.appendChild(ul);
    ui.inspBody.appendChild(sec);
  }

  function renderAgentTab(item) {
    if (item.isSentinel) {
      const sec = el("div", "rs-insp-sec");
      sec.appendChild(el("p", "rs-note", tr("js.companion.rig_studio.sentinel_agent_note")));
      ui.inspBody.appendChild(sec);
    } else {
      const sec = el("div", "rs-insp-sec");
      // Expose toggle
      const swt = el("label", "rs-swt" + (item.expose_to_agent ? " on" : ""));
      const chk = document.createElement("input");
      chk.type = "checkbox";
      chk.className = "rs-sr-only";
      chk.id = "agentExposeChk";
      chk.checked = !!item.expose_to_agent;
      chk.addEventListener("change", () => {
        history.runTx({ kind: "item", key: item.key }, () => {
          item.expose_to_agent = chk.checked;
          history.syncItemDirty(item);
        });
        renderRail(); renderInspector(); renderExpoStrip(); syncTopBar();
      });
      swt.append(chk, el("span", "rs-trk"), el("span", "", tr("js.companion.rig_studio.expose_to_agent")));
      sec.appendChild(swt);

      // Editable action key for unsaved drafts
      if (!item.saved) {
        const kf = el("div", "rs-field rs-mt-6");
        kf.appendChild(el("div", "rs-fl", tr("js.companion.rig_studio.action_key")));
        const kinp = el("input", "rs-inp");
        kinp.id = "agentKeyInp";
        kinp.value = item.key;
        kinp.maxLength = 32;
        const kerr = el("div", "rs-field-err");
        kerr.hidden = true;
        kinp.addEventListener("change", () => {
          const next = kinp.value.trim();
          const check = validateActionKey(next);
          if (!check.ok || SENTINEL_KEYS.includes(next) || (next !== item.key && state.items.has(next))) {
            kerr.textContent = tr("js.companion.rig_studio.err.bad_key");
            kerr.hidden = false;
            return;
          }
          kerr.hidden = true;
          const prevKey = item.key;
          history.beginTx({ kind: "item", key: prevKey });
          try {
            state.items.delete(prevKey);
            item.key = next;
            item.file = "clips/" + next + ".clip.json";
            if (item.clip) item.clip.key = next;
            state.items.set(next, item);
            state.selectedKey = next;
            history.syncItemDirty(item);
            history.commitTx({ nextKey: next, selectedKey: next });
          } catch (err) {
            history.cancelTx();
            throw err;
          }
          renderRail(); renderInspector(); renderExpoStrip(); syncTopBar();
        });
        kf.append(kinp, kerr);
        sec.appendChild(kf);
      }

      // Description with live 120-rune counter
      const df = el("div", "rs-field rs-mt-6");
      const fl = el("div", "rs-fl");
      const vDesc = validateDescription(item.description || "");
      const cntEl = el("em", vDesc.ok ? "" : "over", vDesc.runes + " / " + MAX_DESC_RUNES);
      fl.append(el("span", "", tr("js.companion.rig_studio.description")), cntEl);
      const ta = el("textarea", "rs-ta");
      ta.id = "agentDescTa";
      ta.value = item.description || "";
      ta.placeholder = tr("js.companion.rig_studio.description_placeholder");
      const derr = el("div", "rs-field-err");
      derr.hidden = vDesc.ok;
      if (!vDesc.ok) derr.textContent = tr("js.companion.rig_studio.err.bad_desc");
      ta.addEventListener("input", () => {
        history.touchDebouncedTx({ kind: "item", key: item.key, fieldTag: "description" });
        item.description = ta.value;
        history.syncItemDirty(item);
        const check = validateDescription(item.description);
        cntEl.textContent = check.runes + " / " + MAX_DESC_RUNES;
        cntEl.classList.toggle("over", !check.ok);
        derr.hidden = check.ok;
        if (!check.ok) derr.textContent = tr("js.companion.rig_studio.err.bad_desc");
        renderRail(); renderExpoStrip(); syncTopBar();
        updateCatalogPreviewBox(item.key);
      });
      ta.addEventListener("blur", () => history.flushPendingTx());
      df.append(fl, ta, derr);
      sec.appendChild(df);

      // Optional prop tag
      const pf = el("div", "rs-field");
      pf.appendChild(el("div", "rs-fl", tr("js.companion.rig_studio.prop_tag")));
      const pchips = el("div", "rs-chips");
      for (const pid of ["none", "smartphone", "laptop"]) {
        const cur = item.prop || "none";
        const c = el("button", "rs-chip" + (cur === pid ? " on" : ""), pid);
        c.type = "button";
        c.addEventListener("click", () => {
          history.runTx({ kind: "item", key: item.key }, () => {
            item.prop = pid === "none" ? "" : pid;
            history.syncItemDirty(item);
          });
          renderInspector(); syncTopBar();
        });
        pchips.appendChild(c);
      }
      pf.appendChild(pchips);
      sec.appendChild(pf);
      ui.inspBody.appendChild(sec);
    }

    // Live D5 <<<ACTIONS>>> prompt catalog preview
    const pSec = el("div", "rs-insp-sec");
    pSec.appendChild(el("div", "rs-sh", tr("js.companion.rig_studio.agent_preview_title")));
    const code = el("div", "rs-code");
    code.id = "agentPreviewCode";
    pSec.appendChild(code);
    ui.inspBody.appendChild(pSec);
    updateCatalogPreviewBox(item.key);
  }

  function updateCatalogPreviewBox(highlightKey) {
    const box = $("agentPreviewCode");
    if (!box) return;
    const prev = formatActionsPreview(customActionsList());
    const frag = document.createDocumentFragment();
    const mkLine = (cls, text) => el("span", "ln " + cls, text);
    frag.appendChild(mkLine("c", "<<<ACTIONS>>>"));
    if (!prev.lines.length) {
      frag.appendChild(mkLine("dim", "(none)"));
    } else {
      for (const ln of prev.lines) {
        const hl = ln.key && ln.key === highlightKey ? "hl" : (ln.meta ? "c" : "");
        frag.appendChild(mkLine(hl, ln.text));
      }
    }
    frag.appendChild(mkLine("c", "<<</ACTIONS>>>"));
    box.replaceChildren(frag);
  }

  function renderExpoStrip() {
    const item = getSelectedItem();
    ui.expoStrip.replaceChildren();
    if (!item) return;
    ui.expoStrip.classList.toggle("off", !item.isSentinel && !item.expose_to_agent);
    ui.expoStrip.classList.toggle("sent", !!item.isSentinel);
    const ico = el("span", "rs-es-ico", item.isSentinel ? "⚙" : (item.expose_to_agent ? "✓" : "○"));
    const t = el("span", "rs-es-t");
    if (item.isSentinel) {
      t.append(el("b", "", tr("js.companion.rig_studio.strip.sentinel_title")), el("span", "", tr("js.companion.rig_studio.strip.sentinel_sub")));
    } else if (item.expose_to_agent) {
      t.append(el("b", "", tr("js.companion.rig_studio.strip.exposed_title")), el("span", "", item.description || item.key));
    } else {
      t.append(el("b", "", tr("js.companion.rig_studio.strip.private_title")), el("span", "", tr("js.companion.rig_studio.strip.private_sub")));
    }
    ui.expoStrip.append(ico, t, el("span", "rs-es-go", "→"));
  }

  Object.assign(S, {
    renderInspector,
    syncInspectorValues,
    appendPropCalibrationSection,
    appendWarningsSection,
    renderAgentTab,
    updateCatalogPreviewBox,
    renderExpoStrip
  });
})(window.WsCompanion);
