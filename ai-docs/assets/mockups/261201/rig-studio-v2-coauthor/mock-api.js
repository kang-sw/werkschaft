// Mock API & clip/v2 runtime evaluator for Rig Studio v2 Co-Authoring mockup.
// Mirrors planned Go endpoints:
//   POST /api/companion/packs/{id}/fork-local
//   POST /api/companion/packs/{id}/clips-v2/unpack
//   PUT  /api/companion/packs/{id}/clips-v2/{key}  (If-Match)
//   POST /api/companion/studio/context
//   GET  /api/companion/studio/events              (SSE)

(function (global) {
  "use strict";

  const STD_CLIPS = global.MockClipStdFixtures || {};

  const VALID_OPS = new Set([
    "at", "mark", "pose", "bone", "ik", "ik_off", "look", "prop", "blend", "blend_off", "expr"
  ]);
  const VALID_SEXPR_OPS = new Set([
    "osc", "pulse", "add", "sub", "mul", "lerp", "clamp", "pos_of", "rot_of", "rel", "uv_of", "attach", "local", "clock"
  ]);

  function clone(v) {
    return JSON.parse(JSON.stringify(v));
  }

  function hashEtag(obj) {
    const str = JSON.stringify(obj);
    let h = 2166136261;
    for (let i = 0; i < str.length; i++) {
      h ^= str.charCodeAt(i);
      h = Math.imul(h, 16777619);
    }
    return "v2-" + (h >>> 0).toString(16).padStart(8, "0");
  }

  function validateSexpr(node, path, errors, depth) {
    if (depth > 8) {
      errors.push({ path, message: "S-expr 중첩 깊이(8) 초과" });
      return;
    }
    if (!Array.isArray(node) || node.length === 0) return;
    if (typeof node[0] === "string") {
      if (!VALID_SEXPR_OPS.has(node[0])) {
        errors.push({ path, message: `알 수 없는 S-expr 연산자: "${node[0]}"` });
        return;
      }
      for (let i = 1; i < node.length; i++) {
        validateSexpr(node[i], `${path}[${i}]`, errors, depth + 1);
      }
      return;
    }
    for (let i = 0; i < node.length; i++) {
      validateSexpr(node[i], `${path}[${i}]`, errors, depth + 1);
    }
  }

  function validateClipV2(clip) {
    const errors = [];
    if (!clip || typeof clip !== "object") {
      return { ok: false, errors: [{ path: "$", message: "clip 객체가 비어 있습니다." }] };
    }
    if (clip.schema !== "ws-companion-clip/v2") {
      errors.push({ path: "$.schema", message: `지원하지 않는 schema: ${clip.schema}` });
    }
    if (!clip.key || typeof clip.key !== "string") {
      errors.push({ path: "$.key", message: "유효한 key 문자열이 필요합니다." });
    }
    if (typeof clip.dur !== "number" || !(clip.dur > 0)) {
      errors.push({ path: "$.dur", message: "dur는 0보다 큰 숫자여야 합니다." });
    }
    if (!Array.isArray(clip.steps)) {
      errors.push({ path: "$.steps", message: "steps 배열이 필요합니다." });
      return { ok: false, errors };
    }
    let currentAt = 0;
    clip.steps.forEach((step, idx) => {
      const sp = `$.steps[${idx}]`;
      if (!Array.isArray(step) || step.length === 0) {
        errors.push({ stepIndex: idx, at: currentAt, path: sp, message: "step은 비어 있지 않은 배열이어야 합니다." });
        return;
      }
      const op = step[0];
      if (typeof op !== "string" || !VALID_OPS.has(op)) {
        errors.push({
          stepIndex: idx,
          at: currentAt,
          op: String(op),
          path: `${sp}[0]`,
          message: `허용되지 않은 clip/v2 opcode "${op}" (허용: at, mark, pose, bone, ik, ik_off, look, prop, blend, blend_off, expr)`
        });
        return;
      }
      if (op === "at") {
        if (typeof step[1] !== "number" || step[1] < 0) {
          errors.push({ stepIndex: idx, at: currentAt, op, path: `${sp}[1]`, message: "at 타임스탬프는 0 이상 숫자여야 합니다." });
        } else {
          currentAt = step[1];
        }
        return;
      }
      for (let i = 1; i < step.length; i++) {
        const arg = step[i];
        if (Array.isArray(arg)) {
          validateSexpr(arg, `${sp}[${i}]`, errors, 0);
        } else if (arg && typeof arg === "object") {
          for (const [k, v] of Object.entries(arg)) {
            if (Array.isArray(v)) validateSexpr(v, `${sp}[${i}].${k}`, errors, 0);
          }
        }
      }
    });
    return { ok: errors.length === 0, errors };
  }

  function groupStepsByAt(clip) {
    const groups = [];
    let current = null;
    const steps = Array.isArray(clip && clip.steps) ? clip.steps : [];
    steps.forEach((step, idx) => {
      if (!Array.isArray(step)) return;
      if (step[0] === "at") {
        current = { at: Number(step[1]) || 0, atStepIndex: idx, marks: [], cues: [] };
        groups.push(current);
        return;
      }
      if (!current) {
        current = { at: 0, atStepIndex: -1, marks: [], cues: [] };
        groups.push(current);
      }
      if (step[0] === "mark") {
        current.marks.push({ name: String(step[1] || ""), stepIndex: idx });
        return;
      }
      const last = step[step.length - 1];
      const hasOpts = last && typeof last === "object" && !Array.isArray(last);
      const opts = hasOpts ? last : null;
      const args = hasOpts ? step.slice(1, -1) : step.slice(1);
      current.cues.push({
        stepIndex: idx,
        at: current.at,
        op: step[0],
        args,
        opts,
        raw: step
      });
    });
    return groups;
  }

  // Pretty compact JSON serializer matching official clip-std style (one line per step)
  function serializeClipV2(clip) {
    const lines = ["{"];
    const topKeys = Object.keys(clip).filter((k) => k !== "steps");
    topKeys.forEach((k) => {
      lines.push(`  ${JSON.stringify(k)}: ${JSON.stringify(clip[k])},`);
    });
    lines.push('  "steps": [');
    const steps = clip.steps || [];
    steps.forEach((st, i) => {
      const comma = i < steps.length - 1 ? "," : "";
      if (st[0] === "pose" && st[1] && typeof st[1] === "object" && !Array.isArray(st[1])) {
        const bones = Object.entries(st[1]).map(([bk, bv]) => `      ${JSON.stringify(bk)}: ${JSON.stringify(bv)}`).join(",\n");
        const optStr = st[2] ? `, ${JSON.stringify(st[2])}` : "";
        lines.push(`    ["pose", {\n${bones}\n    }${optStr}]${comma}`);
      } else {
        lines.push(`    ${JSON.stringify(st)}${comma}`);
      }
    });
    lines.push("  ]");
    lines.push("}");
    return lines.join("\n");
  }

  // Lightweight deterministic evaluator for the 3D stand-in stage
  function easeFn(name, x) {
    const t = Math.max(0, Math.min(1, x));
    if (name === "ease_in") return t * t;
    if (name === "ease_out") return 1 - (1 - t) * (1 - t);
    if (name === "ease_out_back") {
      const c1 = 1.70158;
      const c3 = c1 + 1;
      return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2);
    }
    if (name === "spring") {
      return 1 - Math.exp(-6.2 * t) * Math.cos(8.5 * t);
    }
    return t < 0.5 ? 2 * t * t : 1 - Math.pow(-2 * t + 2, 2) / 2;
  }

  function evalScalar(node, t) {
    if (typeof node === "number") return node;
    if (!Array.isArray(node)) return 0;
    const op = node[0];
    if (op === "osc") {
      const amp = evalScalar(node[1], t);
      const freq = evalScalar(node[2] ?? 1, t);
      const phase = evalScalar(node[3] ?? 0, t);
      return amp * Math.sin((t - phase) * freq * Math.PI * 2);
    }
    if (op === "pulse") {
      const amp = evalScalar(node[1], t);
      const freq = evalScalar(node[2] ?? 1, t);
      const phase = evalScalar(node[3] ?? 0, t);
      const w = 0.5 + 0.5 * Math.sin((t - phase) * freq * Math.PI * 2);
      return amp * Math.pow(w, 3);
    }
    if (op === "add") return evalScalar(node[1], t) + evalScalar(node[2], t);
    if (op === "sub") return evalScalar(node[1], t) - evalScalar(node[2], t);
    if (op === "mul") return evalScalar(node[1], t) * evalScalar(node[2], t);
    if (op === "lerp") {
      const a = evalScalar(node[1], t);
      const b = evalScalar(node[2], t);
      const k = Math.max(0, Math.min(1, evalScalar(node[3], t)));
      return a + (b - a) * k;
    }
    if (op === "clamp") {
      return Math.max(evalScalar(node[2], t), Math.min(evalScalar(node[3], t), evalScalar(node[1], t)));
    }
    return 0;
  }

  function anchorWorld(anchor, state) {
    const deskY = 0.78;
    const phonePos = state.props.phone ? state.props.phone.pos : [-0.08, deskY + 0.02, 0.29];
    const coffeePos = state.props.coffee ? state.props.coffee.pos : [-0.22, deskY + 0.04, 0.28];
    if (anchor === "desk#spot") return [0, deskY + 0.02, 0.29];
    if (anchor === "chest") return [0, 1.18, 0.03];
    if (anchor === "shoulder_r") return [-0.16, 1.33, 0.02];
    if (anchor === "shoulder_l") return [0.16, 1.33, 0.02];
    if (anchor === "head" || anchor === "head#chin" || anchor === "head#cheek") {
      const hy = anchor === "head#chin" ? 1.43 : anchor === "head#cheek" ? 1.50 : 1.52;
      const hx = anchor === "head#cheek" ? -0.05 : 0;
      return [hx, hy, 0.06];
    }
    if (anchor === "palm_l") return [...state.ik.hand_l.pos];
    if (anchor === "palm_r") return [...state.ik.hand_r.pos];
    if (anchor === "phone#grip") return [phonePos[0] + 0.01, phonePos[1], phonePos[2]];
    if (anchor === "phone#screen") return [phonePos[0], phonePos[1] + 0.02, phonePos[2] + 0.02];
    if (anchor === "coffee#grip") return [coffeePos[0] - 0.04, coffeePos[1] + 0.02, coffeePos[2]];
    return [0, 1.1, 0.25];
  }

  function evalVec3(node, t, state) {
    if (!Array.isArray(node)) return [0, 0, 0];
    if (typeof node[0] === "number" || Array.isArray(node[0])) {
      return [evalScalar(node[0], t), evalScalar(node[1] ?? 0, t), evalScalar(node[2] ?? 0, t)];
    }
    const op = node[0];
    if (op === "pos_of") return anchorWorld(node[1], state);
    if (op === "rel") {
      const base = anchorWorld(node[1], state);
      return [base[0] + evalScalar(node[2], t), base[1] + evalScalar(node[3], t), base[2] + evalScalar(node[4], t)];
    }
    if (op === "uv_of") {
      const base = anchorWorld(node[1], state);
      const u = evalScalar(node[2], t) - 0.5;
      const v = evalScalar(node[3], t) - 0.5;
      const d = evalScalar(node[4] ?? 0, t);
      return [base[0] + u * 0.08, base[1] + v * 0.12, base[2] + d];
    }
    if (op === "add") {
      const a = evalVec3(node[1], t, state);
      const b = evalVec3(node[2], t, state);
      return [a[0] + b[0], a[1] + b[1], a[2] + b[2]];
    }
    return [0, 0, 0];
  }

  function lerpVec3(a, b, k) {
    return [a[0] + (b[0] - a[0]) * k, a[1] + (b[1] - a[1]) * k, a[2] + (b[2] - a[2]) * k];
  }

  function evaluateClipAtTime(clip, tRaw, forcedProp) {
    const dur = Math.max(0.1, Number(clip && clip.dur) || 1);
    const t = Math.max(0, Math.min(dur, Number(tRaw) || 0));
    const state = {
      t,
      dur,
      bones: {
        spine: [1.6, 0, 0],
        chest: [1.4, 0, 0],
        head: [0, 0, 0],
        leftUpperArm: [0, -9, -72],
        leftLowerArm: [0, -15, -5],
        leftHand: [0, 0, 0],
        rightUpperArm: [0, 9, 72],
        rightLowerArm: [0, 15, 5],
        rightHand: [0, 0, 0]
      },
      ik: {
        hand_l: { active: false, pos: [0.22, 0.88, 0.14], pole: [0.28, 1.02, -0.08] },
        hand_r: { active: false, pos: [-0.22, 0.88, 0.14], pole: [-0.28, 1.02, -0.08] },
        head: { active: false, target: [0, 1.48, 0.6] }
      },
      look: { active: false, pos: [0, 1.46, 0.85], w: 1 },
      expr: { curious: 0, happy: 0, half_lid: 0 },
      props: {
        phone: { show: forcedProp === "smartphone", attach: "desk#spot", pos: [0.07, 0.80, 0.30] },
        coffee: { show: false, attach: "desk#spot", pos: [-0.17, 0.82, 0.28] },
        laptop: { show: forcedProp === "laptop", attach: "desk#spot", pos: [0, 0.79, 0.35] }
      },
      blends: []
    };

    const groups = groupStepsByAt(clip);
    const restHandL = [0.22, 0.88, 0.14];
    const restHandR = [-0.22, 0.88, 0.14];

    for (const g of groups) {
      if (g.at > t + 1e-6) break;
      const dt = t - g.at;
      for (const cue of g.cues) {
        const opts = cue.opts || {};
        const cueDur = Math.max(0.001, Number(opts.dur) || 0.001);
        const alpha = opts.dur ? easeFn(opts.ease, Math.min(1, dt / cueDur)) : 1;

        if (cue.op === "blend") {
          state.blends.push(cue.args[0]);
          if (cue.args[0] === "std:fx/breath-calm") {
            state.bones.chest[0] += 0.72 * Math.sin(t * 0.25 * Math.PI * 2);
          }
          if (cue.args[0] === "std:fx/nod") {
            const nt = Math.max(0, dt);
            if (nt < 0.62) {
              state.bones.head[0] += nt < 0.26 ? 13 * easeFn("ease_in", nt / 0.26) : -3 * easeFn("ease_out", (nt - 0.26) / 0.36);
            }
          }
        } else if (cue.op === "pose") {
          const poseObj = cue.args[0] || {};
          for (const [bName, rot] of Object.entries(poseObj)) {
            if (!state.bones[bName]) state.bones[bName] = [0, 0, 0];
            const target = [evalScalar(rot[0], t), evalScalar(rot[1], t), evalScalar(rot[2], t)];
            state.bones[bName] = lerpVec3(state.bones[bName], target, alpha);
          }
        } else if (cue.op === "bone") {
          const bName = cue.args[0];
          if (!state.bones[bName]) state.bones[bName] = [0, 0, 0];
          const target = [evalScalar(cue.args[1], t), evalScalar(cue.args[2], t), evalScalar(cue.args[3], t)];
          state.bones[bName] = lerpVec3(state.bones[bName], target, alpha);
        } else if (cue.op === "expr") {
          const exName = cue.args[0];
          const targetW = evalScalar(cue.args[1], t);
          const prevW = state.expr[exName] || 0;
          state.expr[exName] = prevW + (targetW - prevW) * alpha;
        } else if (cue.op === "prop") {
          const pName = cue.args[0];
          const attachNode = cue.args[1];
          const pState = state.props[pName] || { show: true, attach: "desk#spot", pos: [0, 0.80, 0.29] };
          if (opts.show !== undefined) pState.show = !!opts.show;
          else pState.show = true;
          if (Array.isArray(attachNode) && attachNode[0] === "attach") {
            pState.attach = attachNode[1];
          }
          if (pState.attach === "desk#spot") {
            const off = Array.isArray(opts.pos) ? [evalScalar(opts.pos[0], t), evalScalar(opts.pos[1], t), evalScalar(opts.pos[2], t)] : [0, 0, 0];
            const baseDesk = pName === "coffee" ? [0, 0.82, 0.28] : [0.06, 0.80, 0.29];
            pState.pos = lerpVec3(pState.pos, [baseDesk[0] + off[0], baseDesk[1] + off[1], baseDesk[2] + off[2]], alpha);
          } else if (pState.attach === "palm_l") {
            pState.pos = [...state.ik.hand_l.pos];
          } else if (pState.attach === "palm_r") {
            pState.pos = [...state.ik.hand_r.pos];
          }
          state.props[pName] = pState;
        } else if (cue.op === "ik") {
          const eff = cue.args[0];
          const target = evalVec3(cue.args[1], t, state);
          if (Array.isArray(opts.offset)) {
            target[0] += evalScalar(opts.offset[0], t);
            target[1] += evalScalar(opts.offset[1], t);
            target[2] += evalScalar(opts.offset[2], t);
          }
          if (eff === "hand_l" || eff === "hand_r") {
            const prev = state.ik[eff].pos;
            const arc = Array.isArray(opts.arc) ? [evalScalar(opts.arc[0], t), evalScalar(opts.arc[1], t), evalScalar(opts.arc[2], t)] : [0, 0, 0];
            const arcLift = Math.sin(Math.min(1, alpha) * Math.PI);
            const p = lerpVec3(prev, target, alpha);
            p[0] += arc[0] * arcLift;
            p[1] += arc[1] * arcLift;
            p[2] += arc[2] * arcLift;
            state.ik[eff].active = true;
            state.ik[eff].pos = p;
          } else if (eff === "head") {
            state.ik.head.active = true;
            state.ik.head.target = lerpVec3(state.ik.head.target, target, alpha);
          }
        } else if (cue.op === "ik_off") {
          const eff = cue.args[0];
          if (eff === "hand_l") {
            state.ik.hand_l.pos = lerpVec3(state.ik.hand_l.pos, restHandL, alpha);
            if (alpha >= 0.99) state.ik.hand_l.active = false;
          } else if (eff === "hand_r") {
            state.ik.hand_r.pos = lerpVec3(state.ik.hand_r.pos, restHandR, alpha);
            if (alpha >= 0.99) state.ik.hand_r.active = false;
          } else if (eff === "head") {
            state.ik.head.target = lerpVec3(state.ik.head.target, [0, 1.48, 0.6], alpha);
            if (alpha >= 0.99) state.ik.head.active = false;
          }
        } else if (cue.op === "look") {
          const target = evalVec3(cue.args[0], t, state);
          if (Array.isArray(opts.offset)) {
            target[0] += evalScalar(opts.offset[0], t);
            target[1] += evalScalar(opts.offset[1], t);
            target[2] += evalScalar(opts.offset[2], t);
          }
          state.look.active = true;
          state.look.pos = lerpVec3(state.look.pos, target, alpha);
          if (opts.w !== undefined) state.look.w = evalScalar(opts.w, t);
        }
      }
      // Keep attached props locked to hand after IK moves
      for (const pName of Object.keys(state.props)) {
        const pState = state.props[pName];
        if (pState.attach === "palm_l") pState.pos = [...state.ik.hand_l.pos];
        if (pState.attach === "palm_r") pState.pos = [...state.ik.hand_r.pos];
      }
    }

    // Subtle breathing fallback when idle
    if (!state.blends.includes("std:fx/breath-calm")) {
      state.bones.chest[0] += 0.35 * Math.sin(t * 0.25 * Math.PI * 2);
    }

    return state;
  }

  function createMockApi() {
    const packs = {
      "my-vrm-local": {
        id: "my-vrm-local",
        name: "My VRM (Local)",
        origin: "local",
        editable: true,
        avatar: "Hana Custom",
        clips: {
          phone_check: clone(STD_CLIPS["std:motion/phone_check"]),
          wave: clone(STD_CLIPS["std:motion/wave"]),
          coffee: clone(STD_CLIPS["std:motion/coffee"])
        }
      },
      "official-boy": {
        id: "official-boy",
        name: "Suho Official",
        origin: "zip",
        editable: false,
        version: "1.0.0",
        avatar: "Suho (VRM 1.0)",
        clips: {
          phone_check: clone(STD_CLIPS["std:motion/phone_check"]),
          wave: clone(STD_CLIPS["std:motion/wave"]),
          coffee: clone(STD_CLIPS["std:motion/coffee"])
        }
      }
    };

    const etags = {};
    for (const pid of Object.keys(packs)) {
      etags[pid] = {};
      for (const key of Object.keys(packs[pid].clips)) {
        etags[pid][key] = hashEtag(packs[pid].clips[key]);
      }
    }

    const sseListeners = new Set();
    let ambientContext = {
      pack_id: "my-vrm-local",
      clip_path: "clips-v2/phone_check.clip2.json",
      playhead_s: 0.42,
      selected_cue: null,
      recent_user_tweaks: [],
      validation_error: null
    };

    function emitEvent(type, payload) {
      const evt = { type, payload, ts: new Date().toISOString() };
      sseListeners.forEach((fn) => fn(evt));
    }

    function listStdAssets() {
      return Object.keys(STD_CLIPS).map((ref) => {
        const clip = STD_CLIPS[ref];
        const parts = ref.replace("std:", "").split("/");
        return {
          ref,
          category: parts[0],
          shortKey: parts[1].replace(/-/g, "_"),
          dur: clip.dur,
          loop: !!clip.loop,
          blend: clip.blend || null,
          clip: clone(clip)
        };
      });
    }

    function getPackSummary(pid) {
      const p = packs[pid];
      if (!p) return null;
      return {
        id: p.id,
        name: p.name,
        origin: p.origin,
        editable: p.editable,
        version: p.version || null,
        avatar: p.avatar,
        clips: Object.keys(p.clips).map((k) => ({
          key: k,
          dur: p.clips[k].dur,
          loop: p.clips[k].loop || false,
          stepCount: (p.clips[k].steps || []).length,
          etag: etags[pid][k]
        }))
      };
    }

    function getBootstrap() {
      return {
        packs: Object.keys(packs).map(getPackSummary),
        stdAssets: listStdAssets(),
        sessionId: "studio-7f2a",
        embedUrl: "/s/studio-7f2a?frame=1&compact=1"
      };
    }

    function getClip(packId, keyOrStdRef) {
      if (keyOrStdRef.startsWith("std:")) {
        const std = STD_CLIPS[keyOrStdRef];
        return std ? { clip: clone(std), etag: "readonly-std", readonly: true, sourceRef: keyOrStdRef } : null;
      }
      const p = packs[packId];
      if (!p || !p.clips[keyOrStdRef]) return null;
      return {
        clip: clone(p.clips[keyOrStdRef]),
        etag: etags[packId][keyOrStdRef],
        readonly: !p.editable,
        sourceRef: `clips-v2/${keyOrStdRef}.clip2.json`
      };
    }

    // POST /api/companion/packs/{id}/fork-local
    async function forkPackToLocal(packId) {
      const src = packs[packId];
      if (!src) throw new Error(`Unknown pack: ${packId}`);
      const newId = `${packId}-local`;
      if (!packs[newId]) {
        packs[newId] = {
          id: newId,
          name: `${src.name} (Local Fork)`,
          origin: "local",
          editable: true,
          forkedFrom: packId,
          avatar: src.avatar,
          clips: clone(src.clips)
        };
        etags[newId] = {};
        for (const k of Object.keys(packs[newId].clips)) {
          etags[newId][k] = hashEtag(packs[newId].clips[k]);
        }
      }
      emitEvent("pack_forked", { from: packId, pack: getPackSummary(newId) });
      return { ok: true, pack: getPackSummary(newId) };
    }

    // POST /api/companion/packs/{id}/clips-v2/unpack
    async function unpackStdAsset(packId, stdRef) {
      const p = packs[packId];
      if (!p) throw new Error(`Unknown pack: ${packId}`);
      if (!p.editable) return { ok: false, status: 403, error: "Read-only official pack. Fork to local first." };
      const std = STD_CLIPS[stdRef];
      if (!std) return { ok: false, status: 404, error: `Unknown std asset: ${stdRef}` };
      const shortKey = stdRef.replace(/^std:[^/]+\//, "").replace(/-/g, "_");
      p.clips[shortKey] = clone(std);
      p.clips[shortKey].key = shortKey;
      etags[packId][shortKey] = hashEtag(p.clips[shortKey]);
      emitEvent("clip_unpacked", { packId, key: shortKey, from: stdRef, etag: etags[packId][shortKey] });
      return { ok: true, key: shortKey, clip: clone(p.clips[shortKey]), etag: etags[packId][shortKey] };
    }

    async function unpackAllStdAssets(packId) {
      const p = packs[packId];
      if (!p || !p.editable) return { ok: false, status: 403, error: "Fork to local first." };
      const unpacked = [];
      for (const stdRef of Object.keys(STD_CLIPS)) {
        const shortKey = stdRef.replace(/^std:[^/]+\//, "").replace(/-/g, "_");
        if (!p.clips[shortKey]) {
          p.clips[shortKey] = clone(STD_CLIPS[stdRef]);
          p.clips[shortKey].key = shortKey;
          etags[packId][shortKey] = hashEtag(p.clips[shortKey]);
          unpacked.push(shortKey);
        }
      }
      emitEvent("clip_unpacked_all", { packId, keys: unpacked });
      return { ok: true, keys: unpacked, pack: getPackSummary(packId) };
    }

    // PUT /api/companion/packs/{id}/clips-v2/{key}
    async function putClipV2(packId, key, clipDoc, ifMatch) {
      const p = packs[packId];
      if (!p) return { ok: false, status: 404, error: "Pack not found" };
      if (!p.editable) return { ok: false, status: 403, error: "Official zip pack is read-only" };
      const curEtag = etags[packId][key];
      if (ifMatch && curEtag && ifMatch !== curEtag) {
        return { ok: false, status: 412, error: "ETag mismatch (If-Match)", currentEtag: curEtag };
      }
      const val = validateClipV2(clipDoc);
      if (!val.ok) {
        return { ok: false, status: 422, errors: val.errors };
      }
      p.clips[key] = clone(clipDoc);
      const nextEtag = hashEtag(p.clips[key]);
      etags[packId][key] = nextEtag;
      ambientContext.validation_error = null;
      return { ok: true, etag: nextEtag, savedAt: new Date().toISOString() };
    }

    // POST /api/companion/studio/context
    function postStudioContext(ctx) {
      ambientContext = {
        ...ambientContext,
        ...ctx
      };
      return { ok: true, context: clone(ambientContext) };
    }

    function getAmbientContext() {
      return clone(ambientContext);
    }

    // Simulated agent file write -> validates & fires SSE hot-reload
    function simulateAgentWrite(packId, key, nextClip, meta = {}) {
      const p = packs[packId];
      if (!p || !p.editable) {
        return { ok: false, reason: "read_only" };
      }
      const val = validateClipV2(nextClip);
      if (!val.ok) {
        const errObj = {
          pack_id: packId,
          clip_path: `clips-v2/${key}.clip2.json`,
          errors: val.errors,
          candidate_preview: serializeClipV2(nextClip).split("\n").slice(0, 12).join("\n")
        };
        ambientContext.validation_error = errObj;
        emitEvent("clip_validation_error", {
          packId,
          key,
          errors: val.errors,
          summary: val.errors[0].message,
          keptValidEtag: etags[packId][key]
        });
        return { ok: false, validationError: errObj };
      }

      const prevClip = clone(p.clips[key]);
      p.clips[key] = clone(nextClip);
      const nextEtag = hashEtag(p.clips[key]);
      etags[packId][key] = nextEtag;
      ambientContext.validation_error = null;
      ambientContext.recent_user_tweaks = [];
      emitEvent("clip_hot_reload", {
        packId,
        key,
        clip: clone(nextClip),
        prevClip,
        etag: nextEtag,
        summary: meta.summary || `clips-v2/${key}.clip2.json 업데이트`,
        preservePlayhead: true
      });
      return { ok: true, etag: nextEtag };
    }

    // Scripted + freeform Studio Agent behaviors
    async function runAgentTurn(input, opts = {}) {
      const packId = packs[ambientContext.pack_id]?.editable ? ambientContext.pack_id : "my-vrm-local";
      const scenario = opts.scenario || null;

      if (scenario === "phone_closer" || /3cm|가까이|끄덕/i.test(input)) {
        const targetKey = "phone_check";
        const baseClip = clone(packs[packId].clips[targetKey]);
        // Pull phone 3cm closer (Z: 0.29 -> 0.26) & add head nod cue at 0.85s
        let updated = false;
        let hasNod = false;
        baseClip.steps = baseClip.steps.map((st) => {
          if (st[0] === "ik" && st[1] === "hand_l" && Array.isArray(st[2]) && st[2][0] === "rel") {
            const zVal = typeof st[2][4] === "number" ? st[2][4] : 0.29;
            st[2][4] = Number((zVal - 0.03).toFixed(3));
            updated = true;
          }
          if (st[0] === "blend" && st[1] === "std:fx/nod") hasNod = true;
          return st;
        });
        if (!hasNod) {
          const idx = baseClip.steps.findIndex((st) => st[0] === "mark" && st[1] === "tap_loop");
          const nodCue = ["blend", "std:fx/nod", { mode: "add", dur: 0.62 }];
          if (idx >= 0) baseClip.steps.splice(idx + 1, 0, nodCue);
          else baseClip.steps.push(nodCue);
        }
        const res = simulateAgentWrite(packId, targetKey, baseClip, {
          summary: `hand_l Z -0.03m (${updated ? "0.29 → 0.26" : "적용"}) + std:fx/nod 추가`
        });
        return {
          packId,
          key: targetKey,
          toolCall: `write_file clips-v2/${targetKey}.clip2.json`,
          reply: "폰 IK 목표의 `rel chest` Z 오프셋을 `-0.03`m(`0.29 → 0.26`) 당겨 얼굴에 더 가깝게 조정하고, `0.85s (tap_loop)` 구간에 `std:fx/nod` 애디티브 블렌드를 추가했습니다. 현재 `playhead_s`를 유지한 채 핫 리로드했습니다.",
          result: res
        };
      }

      if (scenario === "wave_faster" || /1\.5배|osc|속도|빠르/i.test(input)) {
        const targetKey = "wave";
        const baseClip = clone(packs[packId].clips[targetKey]);
        let oldFreq = 2.7;
        let newFreq = 4.05;
        baseClip.steps = baseClip.steps.map((st) => {
          if (st[0] === "bone" && st[1] === "rightHand" && Array.isArray(st[4]) && st[4][0] === "osc") {
            oldFreq = Number(st[4][2]) || 2.7;
            newFreq = Number((oldFreq * 1.5).toFixed(2));
            st[4][2] = newFreq;
          }
          return st;
        });
        const res = simulateAgentWrite(packId, targetKey, baseClip, {
          summary: `wave rightHand osc 주파수 ${oldFreq} → ${newFreq} Hz (1.5x)`
        });
        return {
          packId,
          key: targetKey,
          toolCall: `write_file clips-v2/${targetKey}.clip2.json`,
          reply: `\`wave.clip2.json\`의 \`rightHand\` Z축 \`["osc", 23, ${oldFreq}, 0.27]\` 주파수를 1.5배(\`${newFreq} Hz\`)로 수정했습니다. 주변 S-expr 구조는 그대로 유지됩니다.`,
          result: res
        };
      }

      if (scenario === "validation_error" || /오류|검증|잘못된 op/i.test(input)) {
        const curKey = (ambientContext.clip_path || "").match(/\/([^/]+)\.clip2\.json/)?.[1] || "phone_check";
        const targetKey = packs[packId].clips[curKey] ? curKey : "phone_check";
        const badClip = clone(packs[packId].clips[targetKey]);
        badClip.steps.splice(2, 0, ["spline_eval", "hand_l", [0, 0.2, 0.3], { dur: 0.4 }]);
        const res = simulateAgentWrite(packId, targetKey, badClip);
        return {
          packId,
          key: targetKey,
          toolCall: `write_file clips-v2/${targetKey}.clip2.json (검증 실패)`,
          reply: `\`clips-v2/${targetKey}.clip2.json\`에 잘못된 op \`"spline_eval"\`이 기록되어 스키마 검증에 실패했습니다. 기존 유효 프리뷰는 그대로 유지되며, 오류 내역이 \`<ws-ambient>\` 큐에 적재되었습니다.`,
          result: res
        };
      }

      if (scenario === "autofix_error" || /자동 수정|수정해/i.test(input)) {
        const err = ambientContext.validation_error;
        const curKey = err?.clip_path?.match(/\/([^/]+)\.clip2\.json/)?.[1] || "phone_check";
        const validClip = clone(packs[packId].clips[curKey]);
        const res = simulateAgentWrite(packId, curKey, validClip, {
          summary: `잘못된 "spline_eval" op 제거 · 유효한 AST 복구`
        });
        return {
          packId,
          key: curKey,
          toolCall: `write_file clips-v2/${curKey}.clip2.json (검증 통과)`,
          reply: `\`<ws-ambient>\`의 \`validation_error\`를 확인하고 비허용 op \`"spline_eval"\`을 제거해 유효한 \`clip/v2\` 상태로 복구했습니다. 검증 배너가 해제되고 핫 리로드되었습니다.`,
          result: res
        };
      }

      // Generic freeform prompt fallback: nudges dur or adds a subtle nod / acknowledges recent_user_tweaks
      const curKey = (ambientContext.clip_path || "").match(/\/([^/]+)\.clip2\.json/)?.[1] || "phone_check";
      const targetKey = packs[packId].clips[curKey] ? curKey : "phone_check";
      const baseClip = clone(packs[packId].clips[targetKey]);
      const tweaksNote = ambientContext.recent_user_tweaks.length
        ? `최근 사용자 미세조정 ${ambientContext.recent_user_tweaks.length}건과 `
        : "";
      if (/길|느리|dur/i.test(input)) {
        baseClip.dur = Number((baseClip.dur + 0.25).toFixed(2));
        const res = simulateAgentWrite(packId, targetKey, baseClip, { summary: `dur → ${baseClip.dur}s` });
        return {
          packId,
          key: targetKey,
          toolCall: `write_file clips-v2/${targetKey}.clip2.json`,
          reply: `${tweaksNote}\`playhead_s=${ambientContext.playhead_s.toFixed(2)}s\` 문맥을 반영해 클립 \`dur\`을 \`${baseClip.dur}s\`로 늘렸습니다.`,
          result: res
        };
      }
      const res = simulateAgentWrite(packId, targetKey, baseClip, { summary: `문맥 동기화 완료 (${targetKey})` });
      return {
        packId,
        key: targetKey,
        toolCall: `read_context -> write_file clips-v2/${targetKey}.clip2.json`,
        reply: `${tweaksNote}현재 \`playhead_s=${ambientContext.playhead_s.toFixed(2)}s\` 기준으로 \`${targetKey}.clip2.json\` 상태를 확인하고 재검증했습니다. ("폰 3cm 가까이", "흔들기 1.5배", "검증 오류" 버튼으로 구체적 편집을 체험해 보세요.)`,
        result: res
      };
    }

    function subscribeEvents(fn) {
      sseListeners.add(fn);
      return () => sseListeners.delete(fn);
    }

    return {
      getBootstrap,
      getPackSummary,
      getClip,
      forkPackToLocal,
      unpackStdAsset,
      unpackAllStdAssets,
      putClipV2,
      postStudioContext,
      getAmbientContext,
      runAgentTurn,
      subscribeEvents,
      validateClipV2,
      groupStepsByAt,
      serializeClipV2,
      evaluateClipAtTime,
      clone
    };
  }

  global.MockRigStudioAPI = {
    create: createMockApi,
    validateClipV2,
    groupStepsByAt,
    serializeClipV2,
    evaluateClipAtTime
  };
})(window);
