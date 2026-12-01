(function (C) {
  "use strict";

  // ============================================================================
  // VRM Expression Controller, Vocabulary, Gesture Registry & Conjugation Math
  // ============================================================================

  const DEG = Math.PI / 180;
  const BASE_FOV = 26;
  const LOGICAL_W = 240;
  const LOGICAL_H = 280;
  const ROAM_AABB_PADDING = 32;
  const DEFAULT_BLEED_PADDING = Object.freeze({ top: 48, right: 48, bottom: 24, left: 24 });

  const VRM_EXPRESSIONS = Object.freeze({
    idle: {},
    idle_doze: {},
    focused: {},
    half_lid: {},
    oo: {},
    cry: {},
    happy: {},
    wink: {},
    merong: {},
    startled: {},
    annoyed: {}
  });

  // Built-in Co-Lead procedural gestures & props (mirrored in companion_director.go).
  const BUILTIN_VRM_GESTURES = Object.freeze({
    knock_startle: {},
    annoyed_tap: {},
    wakeup_jolt: {},
    phone_buzz: {},
    phone_pickup: {},
    phone_typing: {},
    phone_putdown: {},
    phone_merong_facedown: {}
  });
  const BUILTIN_VRM_PROPS = Object.freeze({
    smartphone: {}
  });

  // Closed-eye and expressive states where automatic blinking is suppressed.
  const BLINK_SUPPRESSED = new Set(["idle_doze", "half_lid", "cry", "happy", "oo", "focused", "wink", "merong", "startled", "annoyed"]);

  // Clean gesture extension registry: starts empty at ground-zero so future
  // cycles can register VRM gestures one by one cleanly alongside .vrma clips.
  const vrmGestures = new Map();

  function registerVrmGesture(name, handler) {
    if (typeof name !== "string" || !name) return false;
    if (typeof handler !== "function" && !(handler && typeof handler.update === "function")) return false;
    vrmGestures.set(name, handler);
    return true;
  }

  function unregisterVrmGesture(name) {
    return vrmGestures.delete(name);
  }

  function vrmVocabulary(pack) {
    const gestures = Object.create(null);
    for (const key of Object.keys(BUILTIN_VRM_GESTURES)) gestures[key] = {};
    for (const key of C.clipV2?.liveMotionKeys?.() || []) gestures[key] = {};
    for (const key of Object.keys(C.clipV2?.catalog(pack?.manifest).actions || {})) gestures[key] = {};
    for (const key of vrmGestures.keys()) gestures[key] = {};
    if (pack?.animations && typeof pack.animations === "object") {
      for (const key of Object.keys(pack.animations)) gestures[key] = {};
    }
    if (pack?.actionMap && typeof pack.actionMap === "object") {
      for (const key of Object.keys(pack.actionMap)) gestures[key] = {};
    }
    return {
      expressions: VRM_EXPRESSIONS,
      gestures,
      props: BUILTIN_VRM_PROPS
    };
  }

  // Conjugate normalized humanoid rotations by R_y(pi) for VRM 0.x models
  // (after VRMUtils.rotateVRM0) so 0.x and 1.0 produce identical world poses.
  function conjugateVrm0Euler(x, y, z, isVrm0) {
    return isVrm0 ? [-x, y, -z] : [x, y, z];
  }

  function conjugateVrm0Quat(q, isVrm0) {
    if (isVrm0) q.set(-q.x, q.y, -q.z, q.w);
    return q;
  }

  let runtimePromise = null;
  function loadVrmRuntime() {
    if (typeof C.vrmRuntimeLoader === "function") return C.vrmRuntimeLoader();
    if (!runtimePromise) {
      const url = typeof window.wsCompanionVrmRuntime === "string" && window.wsCompanionVrmRuntime
        ? window.wsCompanionVrmRuntime : "";
      if (!url) return Promise.reject(new Error("VRM runtime URL is not configured"));
      runtimePromise = import(url).catch(err => {
        runtimePromise = null;
        throw err;
      });
    }
    return runtimePromise;
  }

  // ============================================================================
  // Unified VRM 0.x / 1.0 7-Expression Controller
  // ============================================================================
  class VrmExpressionController {
    constructor(expressionMap) {
      this.vrm = null;
      this.version = "unknown";
      this.expressionMap = expressionMap && typeof expressionMap === "object" ? expressionMap : {};
      this.available = new Set();
      this.weights = new Map();
      this.eyeSmileMorphs = [];
      this.eyeSmileWeight = 0;
      this.currentState = "idle";
      this.coLeadOverlay = null;
      this.clipTargets = null;
      this.clipReflexes = null;
      this.speechSample = null;
      this.speechBlink = C.vrmSpeech?.createSpeechBlinkModulator?.() || null;
      this.lastVisemeAttenuation = 1;
      this.lastSpeechBlink = 0;
      this.surprisedStrategy = "none";
      this.blinkTimer = 2.6;
      this.blinkProgress = -1;
      this.blinkDuration = 0.16;
    }

    setCoLeadOverlay(overlay) {
      this.coLeadOverlay = overlay && typeof overlay === "object" ? overlay : null;
    }

    setClipTargets(map) {
      this.clipTargets = map && typeof map === "object" ? map : null;
    }

    setClipReflexes(reflexes) {
      this.clipReflexes = reflexes;
    }

    setSpeechSample(sample, mouthOnly = false) {
      this.speechMouthOnly = mouthOnly;
      this.speechSample = sample && typeof sample === "object" ? sample : null;
    }

    getResolvedVisemeKeys() {
      return {
        aa: this.resolveAlias("aa", "a"),
        ih: this.resolveAlias("ih", "i"),
        ou: this.resolveAlias("ou", "u"),
        ee: this.resolveAlias("ee", "e"),
        oh: this.resolveAlias("oh", "o")
      };
    }

    getVisemeWeights() {
      const k = this.getResolvedVisemeKeys();
      return {
        aa: k.aa ? (this.weights.get(k.aa) ?? 0) : 0,
        ih: k.ih ? (this.weights.get(k.ih) ?? 0) : 0,
        ou: k.ou ? (this.weights.get(k.ou) ?? 0) : 0,
        ee: k.ee ? (this.weights.get(k.ee) ?? 0) : 0,
        oh: k.oh ? (this.weights.get(k.oh) ?? 0) : 0
      };
    }

    attach(vrm) {
      this.vrm = vrm;
      this.available.clear();
      this.weights.clear();
      this.eyeSmileMorphs.length = 0;
      this.eyeSmileWeight = 0;
      // VRoid's eye-only joy morph keeps the closed arc without the full preset's grin.
      vrm?.scene?.traverse(mesh => {
        const index = mesh.morphTargetDictionary?.Fcl_EYE_Joy;
        if (Number.isInteger(index) && mesh.morphTargetInfluences) {
          this.eyeSmileMorphs.push({ influences: mesh.morphTargetInfluences, index });
        }
      });
      this.speechBlink?.reset?.();
      this.lastVisemeAttenuation = 1;
      this.lastSpeechBlink = 0;
      this.version = String(vrm?.meta?.metaVersion ?? "unknown");
      const mgr = vrm?.expressionManager;
      if (!mgr) return;
      for (const expr of mgr.expressions || []) {
        if (expr?.expressionName) this.available.add(expr.expressionName);
      }
      if (mgr.presetExpressionMap) {
        for (const key of Object.keys(mgr.presetExpressionMap)) this.available.add(key);
      }
      if (mgr.customExpressionMap) {
        for (const key of Object.keys(mgr.customExpressionMap)) this.available.add(key);
      }
      if (this.has("surprised")) this.surprisedStrategy = "preset:surprised";
      else if (this.has("Surprised")) this.surprisedStrategy = "custom:Surprised";
      else if (this.has("Fcl_ALL_Surprised")) this.surprisedStrategy = "custom:Fcl_ALL_Surprised";
      else if (this.has("oh") || this.has("o")) this.surprisedStrategy = "fallback:oh+blink0";
      else this.surprisedStrategy = "badge-only";
      this.setState(this.currentState);
    }

    has(name) {
      return !!name && this.available.has(name);
    }

    resolveAlias(...candidates) {
      for (const name of candidates) {
        if (this.has(name)) return name;
      }
      return null;
    }

    setState(name) {
      this.currentState = Object.hasOwn(VRM_EXPRESSIONS, name) ? name : "idle";
    }

    applyEyeSmile() {
      if (!this.eyeSmileWeight) return;
      for (const { influences, index } of this.eyeSmileMorphs) {
        influences[index] = Math.max(influences[index], this.eyeSmileWeight);
      }
    }

    update(dt) {
      if (!this.vrm?.expressionManager) return;
      // Clear our last frame's overlay before the manager applies current binds.
      if (this.eyeSmileWeight) {
        for (const { influences, index } of this.eyeSmileMorphs) influences[index] = 0;
        this.eyeSmileWeight = 0;
      }
      const overlay = this.coLeadOverlay;
      const sleepyOverride = overlay?.mode === "sleepy";
      const dizzyOverride = overlay?.mode === "dizzy" || overlay?.mode === "dizzy-shake" || overlay?.mode === "dizzy-recover";
      const actionOverride = overlay?.mode === "knock-startle" || overlay?.mode === "wakeup-jolt" ||
        overlay?.mode === "annoyed-tap" || overlay?.mode === "phone-buzz" || overlay?.mode === "phone-facedown-merong";
      // A yawn drives its own eye close, so auto-blink stays out of it.
      const yawnOverride = overlay?.mode === "yawn";
      const explicitBlink = sleepyOverride || actionOverride || yawnOverride || overlay?.mode === "dizzy" || overlay?.mode === "dizzy-shake";
      const blink = this.clipReflexes?.get("blink");
      const allowBlink = blink === "on" || blink !== "off" && !explicitBlink &&
        (!BLINK_SUPPRESSED.has(this.currentState) || !!overlay?.allowBlink);
      let blinkPulse = 0;
      let autoBlink = 0;
      if (allowBlink) {
        if (overlay && Number.isFinite(overlay.autoBlink)) {
          blinkPulse = Math.max(0, Math.min(1, overlay.autoBlink));
          autoBlink = Math.max(0, Math.min(1, Math.max(blinkPulse, overlay.lidDroop || 0)));
          this.blinkProgress = -1;
        } else if (this.blinkProgress >= 0) {
          this.blinkProgress += dt;
          if (this.blinkProgress >= this.blinkDuration) {
            this.blinkProgress = -1;
            this.blinkTimer = 3.4 + Math.random() * 1.8;
          } else {
            // Smooth quick-close, gentle-open blink envelope.
            const u = this.blinkProgress / this.blinkDuration;
            blinkPulse = Math.pow(Math.sin(Math.PI * Math.pow(u, 0.82)), 1.35);
            autoBlink = blinkPulse;
          }
        } else {
          this.blinkTimer -= dt;
          if (this.blinkTimer <= 0) this.blinkProgress = 0;
        }
      } else {
        this.blinkProgress = -1;
      }

      const targets = new Map();
      const setTarget = (name, val) => {
        if (!name) return;
        targets.set(name, Math.max(0, Math.min(1, val)));
      };

      const kNeutral = this.resolveAlias("neutral");
      const kBlink = this.resolveAlias("blink");
      const kBlinkLeft = this.resolveAlias("blinkLeft", "Blink_L", "Fcl_EYE_Close_L", "blink_l");
      const kBlinkRight = this.resolveAlias("blinkRight", "Blink_R", "Fcl_EYE_Close_R", "blink_r");
      const kRelaxed = this.resolveAlias("relaxed", "fun");
      const kAngry = this.resolveAlias("angry");
      const kSad = this.resolveAlias("sad", "sorrow");
      const kHappy = this.resolveAlias("happy", "joy");
      const kSurprised = this.resolveAlias("surprised", "Surprised", "Fcl_ALL_Surprised");
      const kOh = this.resolveAlias("oh", "o");
      const kAa = this.resolveAlias("aa", "a");
      const kIh = this.resolveAlias("ih", "i");
      const kOu = this.resolveAlias("ou", "u");
      const kEe = this.resolveAlias("ee", "e");

      const override = C.own(this.expressionMap, this.currentState);
      const overridePresetAliases = {
        happy: ["happy", "joy"],
        joy: ["joy", "happy"],
        sad: ["sad", "sorrow"],
        sorrow: ["sorrow", "sad"],
        relaxed: ["relaxed", "fun"],
        fun: ["fun", "relaxed"],
        oh: ["oh", "o"],
        o: ["o", "oh"],
        surprised: ["surprised", "Surprised", "Fcl_ALL_Surprised"]
      };
      let overrideTarget = "";
      if (override && typeof override === "object") {
        if (typeof override.custom === "string" && this.has(override.custom)) {
          overrideTarget = override.custom;
        } else if (typeof override.preset === "string") {
          const candidates = C.own(overridePresetAliases, override.preset) || [override.preset];
          overrideTarget = this.resolveAlias(...candidates) || "";
        }
      }
      const overrideWeight = override && typeof override.weight === "number" && Number.isFinite(override.weight)
        ? override.weight : 1.0;

      if (sleepyOverride) {
        setTarget(kBlink, overlay.blink ?? 0.92);
        setTarget(kRelaxed, overlay.relaxed ?? 0.44);
      } else if (actionOverride) {
        if (overlay.mode === "knock-startle") {
          const smile = Number.isFinite(overlay.eyeSmile) ? Math.max(0, Math.min(1, overlay.eyeSmile)) : 0;
          if (this.eyeSmileMorphs.length) {
            this.eyeSmileWeight = smile;
            setTarget(kRelaxed, smile * 0.15);
          } else {
            setTarget(kRelaxed || kHappy, smile * (kRelaxed ? 1 : 0.65));
          }
          setTarget(kNeutral, 1 - smile * 0.35);
        } else if (overlay.mode === "wakeup-jolt") {
          const surp = overlay.surprised ?? 1.0;
          if (kSurprised) setTarget(kSurprised, surp);
          else if (kOh) setTarget(kOh, Math.min(0.75, surp * 0.72));
          setTarget(kBlink, 0);
          setTarget(kNeutral, Math.max(0.15, 1.0 - surp * 0.75));
        } else if (overlay.mode === "annoyed-tap") {
          const ang = overlay.angry ?? 0.65;
          setTarget(kAngry, ang);
          setTarget(kBlink, overlay.blink ?? 0.12);
          setTarget(kNeutral, Math.max(0.32, 1.0 - ang * 0.65));
        } else if (overlay.mode === "phone-buzz") {
          const surp = overlay.surprised ?? 0.36;
          if (kSurprised) setTarget(kSurprised, surp);
          else if (kOh) setTarget(kOh, 0.24);
          if ((overlay.happy ?? 0) > 0.005) setTarget(kHappy, overlay.happy);
          setTarget(kBlink, 0);
          setTarget(kNeutral, 0.56);
        } else if (overlay.mode === "phone-facedown-merong") {
          // Cheeky anime wink + playful smile/merong cue; falls back cleanly
          // to bright cheeky grin on models without single-eye wink morphs.
          const winkKey = kBlinkLeft || kBlinkRight;
          if (winkKey) {
            setTarget(winkKey, overlay.wink ?? 1.0);
            setTarget(kHappy, overlay.happy ?? 0.64);
          } else {
            setTarget(kHappy, Math.max(0.84, overlay.happy ?? 0.84));
            setTarget(kRelaxed, 0.32);
          }
          const mouthKey = kEe || kAa || kOh;
          if (mouthKey) setTarget(mouthKey, 0.32);
          setTarget(kBlink, 0);
        }
      } else if (dizzyOverride) {
        if (overlay.mode === "dizzy") {
          const surp = overlay.surprised ?? 0.36;
          if (kSurprised) {
            setTarget(kSurprised, surp);
          } else if (kOh) {
            setTarget(kOh, Math.min(0.32, surp * 0.72));
          }
          if ((overlay.sad ?? 0) > 0.005) setTarget(kSad, overlay.sad);
          if ((overlay.relaxed ?? 0) > 0.005) setTarget(kRelaxed, overlay.relaxed);
          setTarget(kNeutral, Math.max(0.28, 1.0 - surp * 0.65 - (overlay.sad ?? 0) * 0.4));
          setTarget(kBlink, overlay.blink ?? 0.18);
        } else if (overlay.mode === "dizzy-shake") {
          setTarget(kBlink, overlay.blink ?? 0.78);
          if ((overlay.sad ?? 0) > 0.005) setTarget(kSad, overlay.sad);
          if ((overlay.relaxed ?? 0) > 0.005) setTarget(kRelaxed, overlay.relaxed);
          if ((overlay.happy ?? 0) > 0.005) setTarget(kHappy, overlay.happy);
          setTarget(kNeutral, 0.45);
        } else {
          // dizzy-recover: adorable warm sheepish smile with sparkling open eyes.
          const h = overlay.happy ?? 0.44;
          const r = overlay.relaxed ?? 0.18;
          setTarget(kNeutral, Math.max(0.28, 1.0 - h * 0.55 - r * 0.35));
          if (h > 0.005) setTarget(kHappy, h);
          if (r > 0.005) setTarget(kRelaxed, r);
          setTarget(kBlink, autoBlink);
        }
      } else if (yawnOverride) {
        // Yawn: relaxed eyes easing shut over a wide aa/oh mouth; the overlay
        // carries the eased envelope, so every target scales with it.
        const w = Math.max(0, Math.min(1, overlay.yawn ?? 1));
        setTarget(kBlink, overlay.blink ?? 0.80 * w);
        setTarget(kRelaxed, overlay.relaxed ?? 0.25 * w);
        if ((overlay.happy ?? 0) > 0.005) setTarget(kHappy, overlay.happy);
        if (kAa) setTarget(kAa, overlay.aa ?? 0.65 * w);
        if (kOh) setTarget(kOh, overlay.oh ?? 0.35 * w);
        else if (!kAa && kSurprised) setTarget(kSurprised, 0.4 * w);
        setTarget(kNeutral, Math.max(0.2, 1 - w * 0.6));
      } else if (overrideTarget) {
        setTarget(overrideTarget, overrideWeight);
        if (allowBlink) setTarget(kBlink, autoBlink);
      } else {
        switch (this.currentState) {
          case "idle":
            if (overlay) {
              const h = overlay.happy ?? 0;
              const r = overlay.relaxed ?? 0;
              setTarget(kNeutral, Math.max(0.25, 1.0 - h * 0.55 - r * 0.35));
              if (h > 0.005) setTarget(kHappy, h);
              if (r > 0.005) setTarget(kRelaxed, r);
            } else {
              setTarget(kNeutral, 1.0);
            }
            setTarget(kBlink, autoBlink);
            break;
          case "idle_doze":
            setTarget(kBlink, 1.0);
            setTarget(kRelaxed, 0.4);
            break;
          case "focused":
            if (overlay) {
              setTarget(kNeutral, 0.84);
              if ((overlay.happy ?? 0) > 0.005) setTarget(kHappy, overlay.happy);
              if ((overlay.relaxed ?? 0) > 0.005) setTarget(kRelaxed, overlay.relaxed);
              setTarget(kAngry, 0.04);
              setTarget(kBlink, autoBlink);
            } else {
              setTarget(kNeutral, 0.85);
              setTarget(kBlink, 0.15);
              setTarget(kAngry, 0.10);
            }
            break;
          case "half_lid":
            setTarget(kBlink, 0.50);
            setTarget(kRelaxed, 0.20);
            break;
          case "oo":
            if (kSurprised) {
              setTarget(kSurprised, 1.0);
            } else {
              setTarget(kOh, 0.60);
              setTarget(kBlink, 0.0);
            }
            break;
          case "cry":
            setTarget(kSad, 1.0);
            setTarget(kBlink, 0.22);
            break;
          case "happy":
            setTarget(kHappy, 1.0);
            break;
          case "wink": {
            const winkKey = kBlinkLeft || kBlinkRight;
            if (winkKey) setTarget(winkKey, 1.0);
            setTarget(kHappy, winkKey ? 0.62 : 0.86);
            setTarget(kBlink, 0);
            break;
          }
          case "merong": {
            const winkKey = kBlinkLeft || kBlinkRight;
            if (winkKey) setTarget(winkKey, 1.0);
            setTarget(kHappy, winkKey ? 0.72 : 0.88);
            const mouthKey = kEe || kAa || kOh;
            if (mouthKey) setTarget(mouthKey, 0.32);
            setTarget(kBlink, 0);
            break;
          }
          case "startled":
            if (kSurprised) setTarget(kSurprised, 1.0);
            else setTarget(kOh, 0.65);
            setTarget(kBlink, 0.0);
            break;
          case "annoyed":
            setTarget(kAngry, 0.74);
            setTarget(kBlink, 0.12);
            setTarget(kNeutral, 0.38);
            break;
          default:
            setTarget(kNeutral, 1.0);
        }
      }

      if (this.clipTargets) {
        for (const [k, val] of Object.entries(this.clipTargets)) {
          const candidates = C.own(overridePresetAliases, k) || [k];
          const mapped = C.own(this.expressionMap, k);
          const resolved = this.resolveAlias(mapped, k, ...candidates);
          if (resolved && Number.isFinite(val)) setTarget(resolved, val);
        }
      }

      const visemeKeys = { aa: kAa, ih: kIh, ou: kOu, ee: kEe, oh: kOh };
      if (C.vrmSpeech?.applySpeechToTargets) {
        const speechRes = C.vrmSpeech.applySpeechToTargets({
          dt,
          state: this.currentState,
          overlay,
          allowBlink,
          autoBlink: blinkPulse,
          targets,
          keys: { blink: kBlink, blinkLeft: kBlinkLeft, blinkRight: kBlinkRight, happy: kHappy, surprised: kSurprised, sad: kSad },
          visemeKeys,
          sample: this.clipReflexes?.get("lipsync") === "off" ? null : this.speechSample,
          blinkModulator: this.speechMouthOnly ? null : this.speechBlink
        });
        this.lastVisemeAttenuation = speechRes.attenuation;
        this.lastSpeechBlink = speechRes.speechBlink;
      }

      const mgr = this.vrm.expressionManager;
      const lerpRate = Math.min(1, Math.max(dt, 0.016) * 11);
      const visemeLerpRate = Math.min(1, Math.max(dt, 0.016) * 18);
      for (const name of this.available) {
        const target = targets.get(name) ?? 0;
        const prev = this.weights.get(name) ?? 0;
        const rate = (name === kAa || name === kIh || name === kOu || name === kEe || name === kOh) ? visemeLerpRate : lerpRate;
        const next = Math.abs(target - prev) < 0.002 ? target : prev + (target - prev) * rate;
        this.weights.set(name, next);
        mgr.setValue(name, next);
      }
    }
  }

  // Scenario resolution rule: every built-in scenario resolves to either a full
  // mapping (stand / registered gesture / pack .vrma) or an expression-only
  // degradation — never an unknown ID or throw.
  function resolveScenario(id, beat, pack) {
    const vocab = vrmVocabulary(pack);
    const b = C.record(beat) ? beat : {};
    const expr = Object.hasOwn(vocab.expressions, b.expression) ? b.expression : "idle";
    const rawPose = typeof b.pose === "string" ? b.pose : "stand";
    const hasPoseVrma = !!(rawPose && rawPose !== "stand" && pack?.animations && Object.hasOwn(pack.animations, rawPose));
    const gesture = typeof b.gesture === "string" && Object.hasOwn(vocab.gestures, b.gesture) ? b.gesture : null;
    const rawPropId = typeof b.prop === "string" ? b.prop : b.prop?.id;
    const wantedUnmapped = !!(
      (b.gesture && !gesture) ||
      rawPropId ||
      (rawPose && rawPose !== "stand" && !hasPoseVrma)
    );
    const mode = wantedUnmapped ? "expression" : "full";
    return {
      id: id || "",
      mode,
      pose: hasPoseVrma ? rawPose : "stand",
      gesture,
      expression: expr,
      prop: null,
      stage: "stay"
    };
  }

  Object.assign(C, {
    vrmVocabulary,
    registerVrmGesture,
    unregisterVrmGesture,
    VrmExpressionController,
    resolveVrmScenario: resolveScenario,
    vrmMath: { conjugateVrm0Euler, conjugateVrm0Quat },
    vrmExprInternals: {
      DEG,
      BASE_FOV,
      LOGICAL_W,
      LOGICAL_H,
      ROAM_AABB_PADDING,
      DEFAULT_BLEED_PADDING,
      VRM_EXPRESSIONS,
      BUILTIN_VRM_GESTURES,
      BUILTIN_VRM_PROPS,
      BLINK_SUPPRESSED,
      vrmGestures,
      loadVrmRuntime
    }
  });
})(window.WsCompanion);
