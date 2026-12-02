(function (C) {
  "use strict";

  // Control-Rig & Pack Clip Studio pure data model, validators, and manifest/clip
  // helpers (C.rigStudio), plus shared UI constants on C._rigStudio.

  const SENTINEL_KEYS = Object.freeze([
    "idle", "laptop_work", "phone_hold", "phone_typing",
    "phone_putdown", "knock_startle", "wakeup_jolt"
  ]);
  const SENTINEL_DEFAULTS = Object.freeze({
    idle:          { loop: true,  prop: "none",       beat: "idle / ambient" },
    laptop_work:   { loop: true,  prop: "laptop",     beat: "laptop working" },
    phone_hold:    { loop: false, prop: "smartphone", beat: "phone held" },
    phone_typing:  { loop: true,  prop: "smartphone", beat: "phone typing" },
    phone_putdown: { loop: false, prop: "smartphone", beat: "phone putdown" },
    knock_startle: { loop: false, prop: "none",       beat: "glass knock" },
    wakeup_jolt:   { loop: false, prop: "none",       beat: "wake from doze" }
  });
  // Sentinels with a real built-in std clip; the daemon seeds an override from
  // the mapped ref. Other sentinels are procedural and seed a v1 skeleton.
  const SENTINEL_STD_SEED = Object.freeze({
    idle: "std:pose/idle-relaxed",
    laptop_work: "std:motion/laptop_work"
  });
  const BUILTIN_PROPS = Object.freeze({
    smartphone: Object.freeze(["grip", "screen"]),
    laptop: Object.freeze(["keyboard", "screen"])
  });
  const COMMON_BONES = Object.freeze(["head", "chest", "leftHand", "rightHand", "hips"]);
  const EASING_OPTIONS = Object.freeze(["ease_in_out", "linear", "ease_in", "ease_out", "ease_out_back", "spring"]);
  const SPEED_OPTIONS = Object.freeze([0.5, 1.0, 1.5]);
  const DURATION_PRESETS = Object.freeze([0.8, 1.2, 1.4, 2.0, 3.0]);
  const EXPRESSION_CHIPS = Object.freeze(["happy", "relaxed", "surprised", "angry", "sad", "half_lid", "wink", "blink"]);
  const FINGER_PRESET_NAMES = Object.freeze(["relaxed", "typing", "phone-grip", "point"]);
  const FINGER_DIGIT_LABELS = Object.freeze(["Thumb", "Index", "Middle", "Ring", "Little"]);

  const MAX_STUDIO_KEYFRAMES = 8;
  const MAX_DESC_RUNES = 120;
  const MAX_EXPOSED_ACTIONS = 24;
  const ACTIONS_BUDGET_RUNES = 3200;
  const CLIP_KEY_RE = /^[a-z][a-z0-9_]{0,31}$/;
  const RESERVED_WIN_RE = /^(con|prn|aux|nul|com[1-9]|lpt[1-9])$/;
  const BAD_DESC_CHAR_RE = /[\u0000-\u001F\u007F-\u009F\u200B-\u200F\u2028\u2029\u202A-\u202E\u2060-\u206F\uFEFF]/;

  function tr(key, ...args) {
    if (typeof window !== "undefined" && typeof window.wsT === "function") return window.wsT(key, ...args);
    let s = key;
    for (let i = 0; i < args.length; i++) s += " " + args[i];
    return s;
  }

  function countRunes(str) {
    return typeof str === "string" ? Array.from(str).length : 0;
  }

  function trimRunes(str, maxRunes) {
    const runes = Array.from(String(str || ""));
    if (maxRunes <= 0 || runes.length <= maxRunes) return runes.join("");
    if (maxRunes === 1) return "…";
    return runes.slice(0, maxRunes - 1).join("") + "…";
  }

  function quoteDelimiters(str) {
    return String(str || "").replace(/<<</g, "‹‹‹").replace(/>>>/g, "›››");
  }

  function validateActionKey(key) {
    if (typeof key !== "string" || !CLIP_KEY_RE.test(key)) return { ok: false, reason: "invalid_pattern" };
    if (RESERVED_WIN_RE.test(key)) return { ok: false, reason: "reserved_name" };
    return { ok: true };
  }

  function validateDescription(str) {
    const s = typeof str === "string" ? str : "";
    const runes = countRunes(s);
    if (runes > MAX_DESC_RUNES) return { ok: false, reason: "too_long", runes };
    if (BAD_DESC_CHAR_RE.test(s)) return { ok: false, reason: "bad_chars", runes };
    return { ok: true, runes };
  }

  function sanitizeActionDescription(str) {
    const collapsed = String(str || "").trim().split(/\s+/).filter(Boolean).join(" ");
    const safeBrackets = collapsed.replace(/\[/g, "(").replace(/\]/g, ")");
    return quoteDelimiters(trimRunes(safeBrackets, MAX_DESC_RUNES));
  }

  // Matches Go formatActionsEnvelopeBody in companion_soul_prompt.go byte-for-byte.
  function formatActionsPreview(actions) {
    const exposed = (Array.isArray(actions) ? actions : []).filter(a => a && a.expose_to_agent === true && CLIP_KEY_RE.test(a.key || ""));
    const lines = [];
    for (const a of exposed) {
      if (lines.length === MAX_EXPOSED_ACTIONS) break;
      let line = "- " + a.key;
      const desc = sanitizeActionDescription(a.description || "");
      if (desc) line += ": " + desc;
      if (CLIP_KEY_RE.test(a.expression || "")) line += " [expression: " + a.expression + "]";
      if (a.prop && a.prop !== "none" && CLIP_KEY_RE.test(a.prop)) line += " [prop: " + a.prop + "]";
      if (a.loop) line += " [loop]";
      lines.push({ key: a.key, text: line });
    }
    const valid = exposed.length;
    const fits = (arr, more) => {
      let n = 0;
      for (let i = 0; i < arr.length; i++) {
        if (i > 0) n++;
        n += countRunes(arr[i].text);
      }
      if (more > 0) {
        if (arr.length > 0) n++;
        n += countRunes("(+" + more + " more not shown)");
      }
      return n <= ACTIONS_BUDGET_RUNES;
    };
    while (lines.length > 0 && !fits(lines, valid - lines.length)) lines.pop();
    const omittedCount = valid - lines.length;
    const outLines = lines.slice();
    if (omittedCount > 0) outLines.push({ key: "", text: "(+" + omittedCount + " more not shown)", meta: true });
    const text = outLines.length ? outLines.map(l => l.text).join("\n") : "(none)";
    return {
      text,
      lines: outLines,
      exposedCount: valid,
      shownCount: lines.length,
      omittedCount,
      runeCount: countRunes(text)
    };
  }

  function clonePreservingUnknown(obj) {
    return obj === undefined ? undefined : JSON.parse(JSON.stringify(obj));
  }

  function isPackAuthorable(pack) {
    if (!pack || typeof pack !== "object") return { ok: false, reason: "not_found" };
    if (pack.id === "default" || pack.builtin === true || pack.source === "builtin" || pack.source === "embedded") {
      return { ok: false, reason: "builtin" };
    }
    if (pack.renderer !== "vrm") return { ok: false, reason: "not_vrm" };
    if (pack.origin && pack.origin.kind && pack.origin.kind !== "local") {
      return { ok: false, reason: "remote" };
    }
    return { ok: true };
  }

  function makeDefaultKeyframe(t, label) {
    return {
      t: Number(t.toFixed(2)),
      label: label || "pose",
      easing: "ease_in_out",
      expression: {},
      head: { yaw_deg: 0, pitch_deg: 0, roll_deg: 0, lean_deg: 0, turn_deg: 0 },
      hands: {
        left:  { ik: [0.38, -0.42, 0.28], pole: [0.3, -0.4, -0.85], fingers: { preset: "relaxed" } },
        right: { ik: [-0.38, -0.42, 0.28], pole: [-0.3, -0.4, -0.85], fingers: { preset: "relaxed" } }
      }
    };
  }

  function makeDefaultClip(key, opts) {
    const isSentinel = SENTINEL_KEYS.includes(key);
    const sDef = isSentinel ? SENTINEL_DEFAULTS[key] : null;
    const dur = Number.isFinite(opts?.duration_s) ? opts.duration_s : 1.4;
    const loop = opts?.loop !== undefined ? !!opts.loop : (sDef ? sDef.loop : false);
    const kf0 = makeDefaultKeyframe(0, "start");
    const kf1 = makeDefaultKeyframe(dur * 0.5, "peak");
    kf1.head.yaw_deg = 6;
    kf1.head.pitch_deg = -4;
    kf1.hands.right.ik = [-0.28, -0.05, 0.44];
    const clip = {
      schema: "ws-companion-clip/v1",
      key,
      duration_s: dur,
      loop,
      easing: "ease_in_out",
      keyframes: [kf0, kf1]
    };
    if (sDef && sDef.prop && sDef.prop !== "none") {
      clip.prop = { id: sDef.prop, offset: [0, 0, 0], tilt_deg: 0 };
    }
    return clip;
  }

  // makeSentinelSeedClip builds a v1 skeleton; a stage pose snapshot
  // ({expression, head, hands}) replaces the skeleton's authored poses.
  function makeSentinelSeedClip(key, snapshot) {
    const clip = makeDefaultClip(key);
    if (!snapshot || typeof snapshot !== "object") return clip;
    for (const kf of clip.keyframes) {
      if (snapshot.expression) kf.expression = clonePreservingUnknown(snapshot.expression);
      if (snapshot.head) kf.head = clonePreservingUnknown(snapshot.head);
      for (const side of ["left", "right"]) {
        if (snapshot.hands?.[side]) kf.hands[side] = { ...kf.hands[side], ...clonePreservingUnknown(snapshot.hands[side]) };
      }
    }
    return clip;
  }

  function isClipV2(clip) {
    return clip?.schema === "ws-companion-clip/v2";
  }

  function isReadOnlyClip(item) {
    return !!item?.readOnly;
  }

  const CLIP_V2_NOTICE = "This clip is read-only. Unpack or fork to edit.";

  function addKeyframeSnapshot(clip, timeSec, sample) {
    if (!clip || isClipV2(clip) || !Array.isArray(clip.keyframes)) return { ok: false, reason: "invalid_clip" };
    if (clip.keyframes.length >= MAX_STUDIO_KEYFRAMES) return { ok: false, reason: "max_keyframes" };
    const dur = Math.max(0.1, Number(clip.duration_s) || 1.4);
    let t = Math.max(0, Math.min(dur, Number(Number(timeSec || 0).toFixed(2))));
    // Keep t strictly ascending; nudge by 0.02s if colliding with an existing keyframe.
    const taken = new Set(clip.keyframes.map(k => Number(k.t).toFixed(2)));
    let guard = 0;
    while (taken.has(t.toFixed(2)) && guard++ < 100) {
      t = Number(Math.min(dur, t + 0.02).toFixed(2));
      if (taken.has(t.toFixed(2)) && t >= dur) {
        t = Number(Math.max(0, (Number(timeSec) || 0) - 0.02 * guard).toFixed(2));
      }
    }
    if (taken.has(t.toFixed(2))) return { ok: false, reason: "time_collision" };

    const kf = {
      t,
      label: "kf_" + (clip.keyframes.length + 1),
      easing: "ease_in_out",
      expression: sample?.expression ? clonePreservingUnknown(sample.expression) : {},
      head: sample?.head ? clonePreservingUnknown(sample.head) : { yaw_deg: 0, pitch_deg: 0, roll_deg: 0, lean_deg: 0, turn_deg: 0 },
      hands: {
        left: {
          ik: sample?.hands?.left?.ik ? sample.hands.left.ik.map(v => Number(v.toFixed(3))) : [0.38, -0.42, 0.28],
          pole: sample?.hands?.left?.pole ? sample.hands.left.pole.map(v => Number(v.toFixed(3))) : [0.3, -0.4, -0.85],
          fingers: sample?.hands?.left?.fingers ? clonePreservingUnknown(sample.hands.left.fingers) : { preset: "relaxed" }
        },
        right: {
          ik: sample?.hands?.right?.ik ? sample.hands.right.ik.map(v => Number(v.toFixed(3))) : [-0.38, -0.42, 0.28],
          pole: sample?.hands?.right?.pole ? sample.hands.right.pole.map(v => Number(v.toFixed(3))) : [-0.3, -0.4, -0.85],
          fingers: sample?.hands?.right?.fingers ? clonePreservingUnknown(sample.hands.right.fingers) : { preset: "relaxed" }
        }
      }
    };
    if (sample?.target_attach) kf.target_attach = clonePreservingUnknown(sample.target_attach);
    clip.keyframes.push(kf);
    clip.keyframes.sort((a, b) => a.t - b.t);
    const index = clip.keyframes.indexOf(kf);
    return { ok: true, index, keyframe: kf };
  }

  function formatAttachSpaceOptions(currentSpace) {
    const opts = [
      { value: "free", label: "free" },
      { value: "camera", label: "camera" }
    ];
    for (const [propId, anchors] of Object.entries(BUILTIN_PROPS)) {
      for (const anchor of anchors) {
        const val = "prop:" + propId + "#" + anchor;
        opts.push({ value: val, label: val });
      }
    }
    for (const bone of COMMON_BONES) {
      const val = "bone:" + bone;
      opts.push({ value: val, label: val });
    }
    if (currentSpace && !opts.some(o => o.value === currentSpace)) {
      opts.push({ value: currentSpace, label: currentSpace + " (custom)" });
    }
    return opts;
  }

  // Build PUT /api/companion/packs/{id}/clips/{key} body while preserving all
  // unknown fields from original entry & clip JSON.
  function buildPutPayload(item) {
    if (isReadOnlyClip(item) || item?.kind === "clip-v2" || isClipV2(item?.clip)) throw new Error(CLIP_V2_NOTICE);
    const isSentinel = !!item.isSentinel;
    const baseEntry = item.rawEntry && typeof item.rawEntry === "object" ? clonePreservingUnknown(item.rawEntry) : {};
    const kind = item.kind === "vrma" ? "vrma" : "clip";
    const file = "clips/" + item.key + (kind === "vrma" ? ".vrma" : ".clip.json");
    baseEntry.kind = kind;
    baseEntry.file = file;
    if (typeof item.loop === "boolean") baseEntry.loop = item.loop;
    if (Number.isFinite(item.duration_s)) baseEntry.duration_s = Number(item.duration_s);
    if (!isSentinel) {
      baseEntry.key = item.key;
      baseEntry.description = String(item.description || "");
      baseEntry.expose_to_agent = item.expose_to_agent === true;
      if (item.expression) baseEntry.expression = item.expression;
      else delete baseEntry.expression;
      if (item.prop && item.prop !== "none") baseEntry.prop = item.prop;
      else delete baseEntry.prop;
    } else {
      delete baseEntry.key;
    }
    const payload = { entry: baseEntry };
    if (kind === "clip" && item.clip) {
      const clipOut = clonePreservingUnknown(item.clip);
      clipOut.schema = clipOut.schema || "ws-companion-clip/v1";
      clipOut.key = item.key;
      clipOut.duration_s = Number(clipOut.duration_s || item.duration_s || 1.4);
      clipOut.loop = !!clipOut.loop;
      payload.clip = clipOut;
    }
    return payload;
  }

  function rescaleClipDuration(clip, nextDur) {
    if (!clip || isClipV2(clip) || typeof clip !== "object") return clip;
    const cur = Math.max(0.1, Number(clip.duration_s) || 1.4);
    const targetDur = Math.max(0.1, Number(nextDur) || cur);
    const scale = targetDur / cur;
    clip.duration_s = targetDur;
    const kfs = Array.isArray(clip.keyframes) ? clip.keyframes : [];
    if (!kfs.length) return clip;
    const maxTicks = Math.floor(targetDur * 100 + 1e-9);
    if (kfs.length - 1 <= maxTicks) {
      const ticks = kfs.map(kf => Math.max(0, Math.min(maxTicks, Math.round((Number(kf.t) || 0) * scale * 100))));
      for (let i = 1; i < ticks.length; i++) {
        if (ticks[i] <= ticks[i - 1]) ticks[i] = ticks[i - 1] + 1;
      }
      if (ticks[ticks.length - 1] > maxTicks) ticks[ticks.length - 1] = maxTicks;
      for (let i = ticks.length - 2; i >= 0; i--) {
        if (ticks[i] >= ticks[i + 1]) ticks[i] = ticks[i + 1] - 1;
      }
      for (let i = 0; i < kfs.length; i++) kfs[i].t = Number((ticks[i] / 100).toFixed(2));
    } else {
      const step = targetDur / Math.max(1, kfs.length - 1);
      for (let i = 0; i < kfs.length; i++) kfs[i].t = Number(Math.min(targetDur, i * step).toFixed(4));
    }
    return clip;
  }

  function buildManifestItems(manifest) {
    const fresh = new Map();
    const v2 = C.clipV2?.catalog(manifest);
    const addV2 = (raw, isSentinel) => {
      fresh.set(raw.key, {
        key: raw.key,
        isSentinel,
        saved: true,
        kind: "clip-v2",
        file: raw.file,
        rawEntry: clonePreservingUnknown(raw),
        loop: raw.loop,
        description: typeof raw.description === "string" ? raw.description : "",
        expression: typeof raw.expression === "string" ? raw.expression : "",
        prop: typeof raw.prop === "string" ? raw.prop : "",
        expose_to_agent: raw.expose === true,
        duration_s: Number.isFinite(raw.duration_s) ? raw.duration_s : undefined,
        clip: null,
        v2Asset: null,
        dirty: false
      });
    };
    const rawSentinels = manifest?.sentinels && typeof manifest.sentinels === "object" ? manifest.sentinels : {};
    for (const key of SENTINEL_KEYS) {
      const v2Entry = v2?.sentinels[key];
      if (v2Entry) { addV2(v2Entry, true); continue; }
      if (v2?.has(key)) continue;
      const raw = rawSentinels[key];
      if (raw && typeof raw === "object") {
        fresh.set(key, {
          key,
          isSentinel: true,
          saved: true,
          kind: raw.kind === "vrma" ? "vrma" : "clip",
          file: raw.file || ("clips/" + key + (raw.kind === "vrma" ? ".vrma" : ".clip.json")),
          loop: typeof raw.loop === "boolean" ? raw.loop : SENTINEL_DEFAULTS[key].loop,
          duration_s: Number.isFinite(raw.duration_s) ? raw.duration_s : undefined,
          rawEntry: clonePreservingUnknown(raw),
          clip: null,
          vrmaBuffer: null,
          dirty: false
        });
      }
    }
    const rawActions = Array.isArray(manifest?.actions) ? manifest.actions : [];
    for (const raw of rawActions) {
      if (!raw || typeof raw !== "object" || !CLIP_KEY_RE.test(raw.key || "")) continue;
      if (fresh.has(raw.key) || SENTINEL_KEYS.includes(raw.key)) continue;
      if (v2?.actions[raw.key]) { addV2(v2.actions[raw.key], false); continue; }
      if (v2?.has(raw.key)) continue;
      fresh.set(raw.key, {
        key: raw.key,
        isSentinel: false,
        saved: true,
        kind: raw.kind === "vrma" ? "vrma" : "clip",
        file: raw.file || ("clips/" + raw.key + (raw.kind === "vrma" ? ".vrma" : ".clip.json")),
        description: typeof raw.description === "string" ? raw.description : "",
        expression: typeof raw.expression === "string" ? raw.expression : "",
        prop: typeof raw.prop === "string" ? raw.prop : "",
        expose_to_agent: raw.expose_to_agent === true,
        loop: typeof raw.loop === "boolean" ? raw.loop : false,
        duration_s: Number.isFinite(raw.duration_s) ? raw.duration_s : undefined,
        rawEntry: clonePreservingUnknown(raw),
        clip: null,
        vrmaBuffer: null,
        dirty: false
      });
    }
    for (const raw of Object.values(v2?.actions || {})) {
      if (!fresh.has(raw.key) && !SENTINEL_KEYS.includes(raw.key)) addV2(raw, false);
    }
    return fresh;
  }

  function mergeManifestIntoItems(items, manifest, opts) {
    const fresh = buildManifestItems(manifest);
    const preserveDirty = !!opts?.preserveDirty;
    const replaceKey = typeof opts?.replaceKey === "string" ? opts.replaceKey : "";
    if (!preserveDirty) {
      items.clear();
      for (const [k, v] of fresh.entries()) items.set(k, v);
      return {
        calibration: manifest?.calibration && typeof manifest.calibration === "object"
          ? clonePreservingUnknown(manifest.calibration)
          : { props: {} },
        calibrationDirty: false
      };
    }
    const prev = new Map(items);
    items.clear();
    for (const [k, v] of fresh.entries()) {
      const existing = prev.get(k);
      if (existing && existing.dirty && k !== replaceKey && !isReadOnlyClip(v) && !isReadOnlyClip(existing)) {
        items.set(k, existing);
      } else {
        items.set(k, v);
      }
    }
    for (const [k, existing] of prev.entries()) {
      if (!items.has(k) && existing.dirty && k !== replaceKey && !isReadOnlyClip(existing)) {
        items.set(k, existing);
      }
    }
    if (opts?.calibrationDirty) {
      return {
        calibration: opts.calibration && typeof opts.calibration === "object" ? opts.calibration : { props: {} },
        calibrationDirty: true
      };
    }
    return {
      calibration: manifest?.calibration && typeof manifest.calibration === "object"
        ? clonePreservingUnknown(manifest.calibration)
        : { props: {} },
      calibrationDirty: false
    };
  }

  function sanitizeKeyFromFilename(name) {
    let base = String(name || "").replace(/^.*[/\\]/, "").replace(/\.vrma$/i, "").toLowerCase();
    base = base.replace(/[^a-z0-9_]+/g, "_").replace(/^_+|_+$/g, "");
    if (!base || !/^[a-z]/.test(base)) base = "clip_" + base;
    base = base.slice(0, 32);
    if (RESERVED_WIN_RE.test(base)) base = base + "_clip";
    return base;
  }

  Object.assign(C, {
    rigStudio: {
      SENTINEL_KEYS,
      SENTINEL_DEFAULTS,
      SENTINEL_STD_SEED,
      makeSentinelSeedClip,
      BUILTIN_PROPS,
      COMMON_BONES,
      EASING_OPTIONS,
      MAX_STUDIO_KEYFRAMES,
      MAX_DESC_RUNES,
      MAX_EXPOSED_ACTIONS,
      ACTIONS_BUDGET_RUNES,
      countRunes,
      validateActionKey,
      validateDescription,
      sanitizeActionDescription,
      formatActionsPreview,
      clonePreservingUnknown,
      isPackAuthorable,
      makeDefaultKeyframe,
      makeDefaultClip,
      addKeyframeSnapshot,
      isClipV2,
      isReadOnlyClip,
      CLIP_V2_NOTICE,
      rescaleClipDuration,
      mergeManifestIntoItems,
      formatAttachSpaceOptions,
      buildPutPayload,
      sanitizeKeyFromFilename
    },
    _rigStudio: {
      SPEED_OPTIONS,
      DURATION_PRESETS,
      EXPRESSION_CHIPS,
      FINGER_PRESET_NAMES,
      FINGER_DIGIT_LABELS,
      tr
    }
  });
})(window.WsCompanion);
