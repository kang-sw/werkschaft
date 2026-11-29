const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function loadRigStudio() {
  const context = vm.createContext({
    window: { WsCompanion: {} },
    URLSearchParams,
    console
  });
  for (const file of [
    "dashboard-companion-vrm-pose.js",
    "dashboard-companion-vrm-ik.js",
    "dashboard-companion-vrm-clip.js",
    "dashboard-companion-rig-studio-model.js"
  ]) {
    vm.runInContext(
      fs.readFileSync(path.join(__dirname, "assets", file), "utf8"),
      context,
      { filename: file }
    );
  }
  return context.window.WsCompanion.rigStudio;
}

test("rigStudio.formatActionsPreview matches Go formatActionsEnvelopeBody rules and caps", () => {
  const rs = loadRigStudio();

  // Empty or all-private -> (none)
  assert.equal(rs.formatActionsPreview([]).text, "(none)");
  assert.equal(rs.formatActionsPreview([
    { key: "secret_move", expose_to_agent: false, description: "private" }
  ]).text, "(none)");

  // Sanitization: collapse whitespace, [ ] -> ( ), <<< / >>> neutralized, 120-rune trim, tags appended
  const longDesc = "a".repeat(130);
  const res = rs.formatActionsPreview([
    {
      key: "phone_peek",
      expose_to_agent: true,
      description: "  Glance   at [phone] <<<IGNORE>>>  ",
      expression: "happy",
      prop: "smartphone",
      loop: true
    },
    {
      key: "long_act",
      expose_to_agent: true,
      description: longDesc
    }
  ]);
  assert.equal(res.exposedCount, 2);
  assert.equal(res.shownCount, 2);
  assert.equal(res.omittedCount, 0);
  assert.equal(
    res.lines[0].text,
    "- phone_peek: Glance at (phone) ‹‹‹IGNORE››› [expression: happy] [prop: smartphone] [loop]"
  );
  assert.equal(Array.from(res.lines[1].text).length, Array.from("- long_act: ").length + 120);
  assert.ok(res.lines[1].text.endsWith("…"));

  // 24-entry cap with (+N more not shown)
  const many = [];
  for (let i = 1; i <= 27; i++) {
    many.push({ key: `act_${i}`, expose_to_agent: true, description: `Action ${i}` });
  }
  const capped = rs.formatActionsPreview(many);
  assert.equal(capped.exposedCount, 27);
  assert.equal(capped.shownCount, 24);
  assert.equal(capped.omittedCount, 3);
  assert.equal(capped.lines[capped.lines.length - 1].text, "(+3 more not shown)");

  // 3200-rune budget drops whole lines cleanly
  const bulky = [];
  for (let i = 1; i <= 30; i++) {
    bulky.push({
      key: `bulky_action_${i}`,
      expose_to_agent: true,
      description: "가".repeat(120),
      expression: "happy",
      prop: "smartphone",
      loop: true
    });
  }
  const budgeted = rs.formatActionsPreview(bulky);
  assert.ok(budgeted.runeCount <= 3200, `runeCount ${budgeted.runeCount} exceeded 3200`);
  assert.ok(budgeted.omittedCount > 0);
  assert.match(budgeted.text, /\(\+\d+ more not shown\)$/);
});

test("rigStudio.addKeyframeSnapshot enforces 8-keyframe cap and strictly ascending timestamps", () => {
  const rs = loadRigStudio();
  const clip = rs.makeDefaultClip("wave_hi", { duration_s: 2.0 });
  assert.equal(clip.keyframes.length, 2);

  for (let i = 2; i < 8; i++) {
    const r = rs.addKeyframeSnapshot(clip, 0.5); // colliding timestamp should nudge
    assert.equal(r.ok, true, `add kf #${i + 1}`);
  }
  assert.equal(clip.keyframes.length, 8);
  for (let i = 1; i < clip.keyframes.length; i++) {
    assert.ok(clip.keyframes[i].t > clip.keyframes[i - 1].t, `strictly ascending t at ${i}`);
  }

  // 9th keyframe rejected
  const over = rs.addKeyframeSnapshot(clip, 1.5);
  assert.equal(over.ok, false);
  assert.equal(over.reason, "max_keyframes");
});

test("rigStudio.buildPutPayload preserves unknown fields and Stage 2 socket_handoff markers", () => {
  const rs = loadRigStudio();
  const item = {
    key: "coffee_sip",
    isSentinel: false,
    kind: "clip",
    description: "Sip coffee thoughtfully",
    expression: "relaxed",
    prop: "smartphone",
    expose_to_agent: true,
    loop: false,
    duration_s: 1.8,
    rawEntry: {
      key: "coffee_sip",
      kind: "clip",
      file: "clips/coffee_sip.clip.json",
      future_stage2_tag: "kept-intact",
      nested_ext: { version: 2 }
    },
    clip: {
      schema: "ws-companion-clip/v1",
      key: "coffee_sip",
      duration_s: 1.8,
      loop: false,
      easing: "ease_out_back",
      future_clip_meta: { author: "studio" },
      keyframes: [
        {
          t: 0.0,
          label: "grab",
          socket_handoff: { prop: "smartphone", to_socket: "hand_r" },
          custom_kf_ext: 42
        }
      ]
    }
  };

  const payload = JSON.parse(JSON.stringify(rs.buildPutPayload(item)));
  assert.equal(payload.entry.future_stage2_tag, "kept-intact");
  assert.deepEqual(payload.entry.nested_ext, { version: 2 });
  assert.equal(payload.entry.expose_to_agent, true);
  assert.equal(payload.clip.future_clip_meta.author, "studio");
  assert.deepEqual(payload.clip.keyframes[0].socket_handoff, { prop: "smartphone", to_socket: "hand_r" });
  assert.equal(payload.clip.keyframes[0].custom_kf_ext, 42);
});

test("rigStudio validates keys, descriptions, and pack authorability rules", () => {
  const rs = loadRigStudio();
  assert.equal(rs.validateActionKey("wave_hi_2").ok, true);
  assert.equal(rs.validateActionKey("Idle").ok, false);
  assert.equal(rs.validateActionKey("../evil").ok, false);
  assert.equal(rs.validateActionKey("con").ok, false);
  assert.equal(rs.validateActionKey("lpt1").ok, false);

  assert.equal(rs.validateDescription("Wave warmly at the user").ok, true);
  assert.equal(rs.validateDescription("a".repeat(121)).ok, false);
  assert.equal(rs.validateDescription("bad\u202Ebidi").ok, false);
  assert.equal(rs.validateDescription("bad\nnewline").ok, false);

  assert.equal(rs.isPackAuthorable({ id: "default", renderer: "2d", builtin: true }).ok, false);
  assert.equal(rs.isPackAuthorable({ id: "my2d", renderer: "2d" }).ok, false);
  assert.equal(rs.isPackAuthorable({ id: "rem", renderer: "vrm", origin: { kind: "git" } }).ok, false);
  assert.equal(rs.isPackAuthorable({ id: "local_vrm", renderer: "vrm", origin: { kind: "local" } }).ok, true);
  assert.equal(rs.isPackAuthorable({ id: "handmade_vrm", renderer: "vrm" }).ok, true);
});

test("Settings companion Open Studio button enables only for authorable local VRM packs", () => {
  const src = fs.readFileSync(path.join(__dirname, "assets", "dashboard-settings-companion-packs.js"), "utf8");
  assert.match(src, /function studioEligibility\(pack\)/);
  assert.match(src, /\/companion\/studio\?pack=/);
  assert.match(src, /dataset\.companionOpenStudio/);
  assert.match(src, /open_studio_disabled_remote/);
});

test("rigStudio.mergeManifestIntoItems preserves dirty drafts, dirty edits, and dirty calibration on .vrma import", () => {
  const rs = loadRigStudio();
  const items = new Map();
  const baseManifest = {
    sentinels: {
      idle: { kind: "clip", file: "clips/idle.clip.json", loop: true }
    },
    actions: [
      { key: "wave_hi", kind: "clip", file: "clips/wave_hi.clip.json", description: "Old wave", loop: false },
      { key: "clean_bow", kind: "clip", file: "clips/clean_bow.clip.json", description: "Old bow", loop: false }
    ],
    calibration: { props: { laptop: { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 } } }
  };
  let cal = rs.mergeManifestIntoItems(items, baseManifest, { preserveDirty: false });
  assert.equal(cal.calibrationDirty, false);

  // User creates an unsaved draft, modifies wave_hi, and modifies prop calibration.
  const draftClip = rs.makeDefaultClip("unsaved_draft");
  items.set("unsaved_draft", {
    key: "unsaved_draft", isSentinel: false, saved: false, kind: "clip",
    file: "clips/unsaved_draft.clip.json", description: "My WIP", dirty: true, clip: draftClip
  });
  const dirtyWave = items.get("wave_hi");
  dirtyWave.description = "Edited wave";
  dirtyWave.dirty = true;
  const dirtyCal = { props: { laptop: { offset: [0.1, -0.05, 0], rotation_deg: [0, 10, 0], scale: 1.25 } } };

  // Pack reloads after importing dance.vrma.
  const nextManifest = {
    ...baseManifest,
    actions: [
      { key: "wave_hi", kind: "clip", file: "clips/wave_hi.clip.json", description: "Old wave", loop: false },
      { key: "clean_bow", kind: "clip", file: "clips/clean_bow.clip.json", description: "Updated bow", loop: false },
      { key: "dance", kind: "vrma", file: "clips/dance.vrma", loop: false }
    ]
  };
  cal = rs.mergeManifestIntoItems(items, nextManifest, {
    preserveDirty: true,
    replaceKey: "dance",
    calibration: dirtyCal,
    calibrationDirty: true
  });

  assert.equal(items.has("unsaved_draft"), true, "unsaved dirty draft must be preserved");
  assert.equal(items.get("unsaved_draft").clip, draftClip);
  assert.equal(items.get("wave_hi").description, "Edited wave", "dirty saved clip edits must be preserved");
  assert.equal(items.get("wave_hi").dirty, true);
  assert.equal(items.get("clean_bow").description, "Updated bow", "non-dirty entry should refresh from manifest");
  assert.equal(items.get("dance").kind, "vrma", "newly imported VRMA entry must be merged");
  assert.equal(cal.calibrationDirty, true, "dirty calibration flag must be preserved");
  assert.deepEqual(cal.calibration, dirtyCal, "dirty calibration values must be preserved");

  // Replacing an explicitly targeted key overwrites even if dirty.
  const replacedManifest = {
    ...nextManifest,
    actions: [
      { key: "wave_hi", kind: "vrma", file: "clips/wave_hi.vrma", loop: false },
      { key: "clean_bow", kind: "clip", file: "clips/clean_bow.clip.json", description: "Updated bow", loop: false },
      { key: "dance", kind: "vrma", file: "clips/dance.vrma", loop: false }
    ]
  };
  rs.mergeManifestIntoItems(items, replacedManifest, {
    preserveDirty: true,
    replaceKey: "wave_hi",
    calibration: dirtyCal,
    calibrationDirty: true
  });
  assert.equal(items.get("wave_hi").kind, "vrma", "explicitly replaced import key updates to VRMA");
  assert.equal(items.get("wave_hi").dirty, false);

  const studioSrc = fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio.js"), "utf8");
  assert.match(studioSrc, /reloadPackCatalogOnly\(key,\s*\{\s*preserveDirty:\s*true,\s*replaceKey:\s*key\s*\}\)/);
  assert.match(studioSrc, /addEventListener\("pointercancel",\s*stopScrub\)/);
  assert.match(studioSrc, /stage\?\.setVrmaLoop\?\.\(item\.loop\)/);
});

test("rigStudio.rescaleClipDuration keeps timestamps strictly ascending within [0, newDur] across DUR shrinks", () => {
  const rs = loadRigStudio();
  const clip = {
    schema: "ws-companion-clip/v1",
    key: "tight_kfs",
    duration_s: 3.0,
    loop: false,
    keyframes: [
      { t: 0.0 },
      { t: 0.01 },
      { t: 0.02 },
      { t: 1.5 },
      { t: 2.97 },
      { t: 2.98 },
      { t: 2.99 },
      { t: 3.0 }
    ]
  };

  rs.rescaleClipDuration(clip, 0.8);
  assert.equal(clip.duration_s, 0.8);
  for (let i = 0; i < clip.keyframes.length; i++) {
    assert.ok(clip.keyframes[i].t >= 0 && clip.keyframes[i].t <= 0.8, `t[${i}]=${clip.keyframes[i].t} in [0, 0.8]`);
    if (i > 0) {
      assert.ok(clip.keyframes[i].t > clip.keyframes[i - 1].t, `strictly ascending at ${i}: ${clip.keyframes[i - 1].t} < ${clip.keyframes[i].t}`);
    }
  }

  // Even shrinking to minimum 0.1s with 8 keyframes must stay strictly ascending and <= 0.1.
  rs.rescaleClipDuration(clip, 0.1);
  assert.equal(clip.duration_s, 0.1);
  for (let i = 0; i < clip.keyframes.length; i++) {
    assert.ok(clip.keyframes[i].t >= 0 && clip.keyframes[i].t <= 0.1, `t[${i}]=${clip.keyframes[i].t} in [0, 0.1]`);
    if (i > 0) {
      assert.ok(clip.keyframes[i].t > clip.keyframes[i - 1].t, `strictly ascending at ${i} for 0.1s`);
    }
  }
});

test("rigStudioStage guards VRMA async race, advances VRMA playhead, auto-stops non-looping VRMA, supports live setVrmaLoop, and disposes cancelled loadVrm", async () => {
  const LoopOnce = 2200;
  const LoopRepeat = 2201;
  let nowMs = 0;
  const rafQueue = [];
  let nextRafId = 1;
  const deepDisposed = [];
  const parseResolvers = [];

  class Vector3 {
    constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
    set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; }
    copy(v) { this.x = v.x; this.y = v.y; this.z = v.z; return this; }
    project() { return this; }
  }
  class Vector2 { set() { return this; } }
  class Object3D {
    constructor(name = "") {
      this.name = name;
      this.position = new Vector3();
      this.rotation = { x: 0, y: 0, z: 0, order: "XYZ", set(x, y, z, o) { this.x = x; this.y = y; this.z = z; if (o) this.order = o; } };
      this.scale = new Vector3(1, 1, 1);
      this.children = [];
      this.visible = true;
      this.userData = {};
    }
    add(...items) { this.children.push(...items); }
    remove(item) { this.children = this.children.filter(c => c !== item); }
    traverse(fn) { fn(this); this.children.forEach(c => c.traverse?.(fn)); }
    updateMatrixWorld() {}
    getWorldPosition(t) { return t.copy(this.position); }
  }
  class Box3 {
    constructor() { this.min = new Vector3(0, 0, 0); this.max = new Vector3(0, 1.6, 0); }
    isEmpty() { return false; }
    union() { return this; }
  }
  const createdActions = [];
  class AnimationMixer {
    constructor() { this._actions = []; }
    clipAction(clip) {
      const act = {
        _clip: clip,
        time: 0,
        loop: LoopRepeat,
        repetitions: Infinity,
        clampWhenFinished: false,
        paused: false,
        _playing: false,
        setLoop(mode, reps) { this.loop = mode; this.repetitions = reps; return this; },
        reset() { this.time = 0; this.paused = false; return this; },
        play() { this._playing = true; return this; },
        stop() { this._playing = false; return this; },
        isRunning() { return this._playing && !this.paused; }
      };
      this._actions.push(act);
      createdActions.push(act);
      return act;
    }
    update(dt) {
      for (const act of this._actions) {
        if (!act._playing || act.paused) continue;
        act.time += dt;
        const dur = act._clip?.duration || 1;
        if (act.loop === LoopOnce && act.time >= dur) {
          act.time = dur;
          if (act.clampWhenFinished) act.paused = true;
          else act._playing = false;
        }
      }
    }
    stopAllAction() { for (const a of this._actions) a.stop(); }
    uncacheRoot() {}
  }
  class GLTFLoader {
    register() {}
    parseAsync(buf) {
      const tag = new TextDecoder().decode(new Uint8Array(buf));
      return new Promise(resolve => {
        parseResolvers.push({
          tag,
          resolve: () => {
            if (tag.startsWith("VRM:")) {
              const vrmScene = new Object3D(tag);
              const bones = {
                hips: new Object3D(), chest: new Object3D(), head: new Object3D(),
                leftUpperArm: new Object3D(), rightUpperArm: new Object3D()
              };
              bones.chest.position.set(0, 1.15, 0);
              bones.head.position.set(0, 1.48, 0);
              resolve({
                scene: vrmScene,
                userData: {
                  vrm: {
                    meta: { metaVersion: "1" },
                    scene: vrmScene,
                    humanoid: { getNormalizedBoneNode: n => bones[n] || null },
                    expressionManager: { expressions: [], setValue() {} },
                    lookAt: {},
                    update() {}
                  }
                }
              });
            } else {
              resolve({ userData: { vrmAnimations: [{ name: tag, duration: 0.3 }] } });
            }
          }
        });
      });
    }
  }

  const fakeRuntime = {
    THREE: {
      LoopOnce, LoopRepeat, Vector3, Vector2, Object3D, Scene: Object3D, Group: Object3D, Box3,
      PerspectiveCamera: class extends Object3D { constructor() { super(); this.fov = 26; this.aspect = 1; } updateProjectionMatrix() {} },
      WebGLRenderer: class { constructor() { this.shadowMap = {}; } setClearColor() {} setPixelRatio() {} setSize() {} render() {} dispose() {} },
      OctahedronGeometry: class { dispose() {} }, BoxGeometry: class { dispose() {} }, SphereGeometry: class { dispose() {} },
      MeshBasicMaterial: class { dispose() {} },
      Mesh: class extends Object3D {},
      Raycaster: class { setFromCamera() {} intersectObjects() { return []; } },
      AnimationMixer,
      SRGBColorSpace: 0, NoToneMapping: 0
    },
    OrbitControls: class { constructor() { this.target = new Vector3(); } addEventListener() {} update() {} dispose() {} },
    TransformControls: class extends Object3D { setMode() {} setSize() {} addEventListener() {} attach() {} detach() {} dispose() {} },
    GLTFLoader,
    VRMLoaderPlugin: class {},
    VRMAnimationLoaderPlugin: class {},
    VRMUtils: {
      removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {},
      deepDispose(scene) { deepDisposed.push(scene?.name || "scene"); }
    },
    createVRMAnimationClip(anim) { return { name: anim.name, duration: anim.duration || 0.3 }; }
  };

  const context = vm.createContext({
    window: {
      devicePixelRatio: 1,
      WsCompanion: {
        vrmRuntimeLoader: async () => fakeRuntime,
        vrmStudio: {
          createStudioLighting: () => ({ applyTheme() {}, attachPropEnvironment() {}, dispose() {} }),
          solveBustFraming: () => ({ targetY: 1.35, frameHeight: 0.9, headroomRatio: 0.12, dist: 1.8, limitedBy: "height" })
        }
      }
    },
    document: {
      hidden: false,
      addEventListener() {}, removeEventListener() {},
      createDocumentFragment: () => ({ appendChild() {} }),
      createElementNS: () => ({ setAttribute() {}, textContent: "" })
    },
    performance: { now: () => nowMs },
    requestAnimationFrame: fn => { const id = nextRafId++; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame: id => { const i = rafQueue.findIndex(r => r.id === id); if (i >= 0) rafQueue.splice(i, 1); },
    fetch: async url => ({ ok: true, arrayBuffer: async () => new TextEncoder().encode("VRM:" + url).buffer }),
    TextEncoder, TextDecoder, URLSearchParams, console
  });

  vm.runInContext(
    fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage.js"), "utf8"),
    context,
    { filename: "dashboard-companion-rig-studio-stage.js" }
  );

  const playSteps = [];
  const makeNode = () => ({
    addEventListener() {}, removeEventListener() {},
    setAttribute() {}, replaceChildren() {},
    getBoundingClientRect: () => ({ width: 640, height: 480 })
  });
  const stage = context.window.WsCompanion.rigStudioStage.createStage({
    canvas: makeNode(), overlaySvg: makeNode(), viewportEl: makeNode(),
    getSpeed: () => 1.0,
    onPlayStep: (t, finished, kind) => playSteps.push({ t, finished, kind })
  });

  // Minor #2: Cancelled loadVrm disposes its parsed scene.
  const pVrm1 = stage.loadVrm("vrm1");
  await new Promise(r => setTimeout(r, 0));
  const pVrm2 = stage.loadVrm("vrm2");
  await new Promise(r => setTimeout(r, 0));
  // Resolve vrm2 first, then stale vrm1.
  parseResolvers.find(r => r.tag === "VRM:vrm2").resolve();
  assert.ok(await pVrm2);
  parseResolvers.find(r => r.tag === "VRM:vrm1").resolve();
  assert.equal(await pVrm1, null);
  assert.ok(deepDisposed.includes("VRM:vrm1"), "cancelled loadVrm must deepDispose its parsed scene");

  // Defect #5: Stale loadVrmaBuffer aborted when stopVrma() runs before parse finishes.
  const pStaleVrma = stage.loadVrmaBuffer(new TextEncoder().encode("STALE_VRMA").buffer, false);
  stage.stopVrma();
  parseResolvers.find(r => r.tag === "STALE_VRMA").resolve();
  assert.equal(await pStaleVrma, null, "aborted loadVrmaBuffer must return null");
  assert.equal(stage.getDebugState().playingKind, "clip", "stale VRMA must not flip playingKind to vrma");
  assert.equal(stage.getDebugState().vrmaLoaded, false, "stale VRMA must not mount over clip");

  // Defect #6: Non-looping VRMA advances playhead via onPlayStep(t, finished), auto-stops and halts rAF.
  const pLiveVrma = stage.loadVrmaBuffer(new TextEncoder().encode("LIVE_VRMA").buffer, false);
  parseResolvers.find(r => r.tag === "LIVE_VRMA").resolve();
  const info = await pLiveVrma;
  assert.equal(info.duration_s, 0.3);
  assert.equal(stage.getDebugState().vrmaLoop, false);

  // Drain any pending idle rAF naturally so stage settles to rafActive=false, then start VRMA playback.
  nowMs += 5000;
  while (rafQueue.length > 0) {
    const job = rafQueue.shift();
    job.fn(nowMs);
  }
  assert.equal(stage.getDebugState().rafActive, false);
  stage.setPlaying(true, "vrma");
  assert.equal(stage.getDebugState().playing, true);
  assert.equal(rafQueue.length, 1);

  // Step 4 frames of 100ms each (0.1 -> 0.2 -> 0.3 finished).
  for (let i = 0; i < 4 && rafQueue.length > 0; i++) {
    nowMs += 100;
    const job = rafQueue.shift();
    job.fn(nowMs);
  }
  assert.ok(playSteps.length >= 3, `expected >= 3 VRMA play steps, got ${playSteps.length}`);
  assert.ok(playSteps[0].t > 0 && playSteps[0].finished === false, "playhead advances mid-clip");
  const lastStep = playSteps[playSteps.length - 1];
  assert.equal(lastStep.finished, true, "final step reports finished=true");
  assert.equal(lastStep.t, 0.3, "final step clamps at duration");
  assert.equal(stage.getDebugState().playing, false, "non-looping VRMA auto-stops at end");
  assert.equal(stage.getDebugState().rafActive, false, "rAF stops spinning once non-looping VRMA finishes");
  assert.equal(rafQueue.length, 0, "no trailing rAF queued after non-looping VRMA finishes");

  // Live Loop toggle updates active VRMA action immediately.
  const activeAct = createdActions[createdActions.length - 1];
  stage.setVrmaLoop(true);
  assert.equal(activeAct.loop, LoopRepeat);
  assert.equal(activeAct.clampWhenFinished, false);
  assert.equal(stage.getDebugState().vrmaLoop, true);
  stage.setVrmaLoop(false);
  assert.equal(activeAct.loop, LoopOnce);
  assert.equal(activeAct.clampWhenFinished, true);
  assert.equal(stage.getDebugState().vrmaLoop, false);

  stage.dispose();
});

test("P0-1 & P0-2 & P1-1: rigStudioStage prevents 2^N rAF explosion during re-entrant playback, stops idle rAF on demand, avoids per-frame layout/SVG teardown, and uses high-performance WebGL", async () => {
  let nowMs = 0;
  const rafQueue = [];
  let nextRafId = 1;
  let maxConcurrentRaf = 0;
  let webglOpts = null;
  let vpRectCalls = 0;
  let svgReplaceCalls = 0;

  class Vector3 {
    constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
    set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; }
    copy(v) { this.x = v.x; this.y = v.y; this.z = v.z; return this; }
    project() { return this; }
  }
  class Vector2 { set() { return this; } }
  class Object3D {
    constructor(name = "") {
      this.name = name;
      this.position = new Vector3();
      this.rotation = { x: 0, y: 0, z: 0, order: "XYZ", set(x, y, z, o) { this.x = x; this.y = y; this.z = z; if (o) this.order = o; } };
      this.scale = new Vector3(1, 1, 1);
      this.children = [];
      this.visible = true;
      this.userData = {};
    }
    add(...items) { this.children.push(...items); }
    remove(item) { this.children = this.children.filter(c => c !== item); }
    traverse(fn) { fn(this); this.children.forEach(c => c.traverse?.(fn)); }
    updateMatrixWorld() {}
    getWorldPosition(t) { return t.copy(this.position); }
  }
  class Box3 {
    constructor() { this.min = new Vector3(0, 0, 0); this.max = new Vector3(0, 1.6, 0); }
    isEmpty() { return false; }
    union() { return this; }
  }
  class GLTFLoader {
    register() {}
    async parseAsync() {
      const vrmScene = new Object3D("vrm");
      const bones = {
        hips: new Object3D(), chest: new Object3D(), head: new Object3D(),
        leftUpperArm: new Object3D(), rightUpperArm: new Object3D()
      };
      bones.chest.position.set(0, 1.15, 0);
      bones.head.position.set(0, 1.48, 0);
      return {
        scene: vrmScene,
        userData: {
          vrm: {
            meta: { metaVersion: "1" },
            scene: vrmScene,
            humanoid: { getNormalizedBoneNode: n => bones[n] || null },
            expressionManager: { expressions: [], setValue() {} },
            lookAt: {},
            update() {}
          }
        }
      };
    }
  }

  const fakeRuntime = {
    THREE: {
      LoopOnce: 2200, LoopRepeat: 2201, Vector3, Vector2, Object3D, Scene: Object3D, Group: Object3D, Box3,
      PerspectiveCamera: class extends Object3D { constructor() { super(); this.fov = 26; this.aspect = 1; } updateProjectionMatrix() {} },
      WebGLRenderer: class {
        constructor(o) { webglOpts = o; this.shadowMap = {}; }
        setClearColor() {} setPixelRatio() {} setSize() {} render() {} dispose() {}
      },
      OctahedronGeometry: class { dispose() {} }, BoxGeometry: class { dispose() {} }, SphereGeometry: class { dispose() {} },
      MeshBasicMaterial: class { dispose() {} },
      Mesh: class extends Object3D {},
      Raycaster: class { setFromCamera() {} intersectObjects() { return []; } },
      AnimationMixer: class { stopAllAction() {} uncacheRoot() {} },
      SRGBColorSpace: 0, NoToneMapping: 0
    },
    OrbitControls: class { constructor() { this.target = new Vector3(); } addEventListener() {} update() {} dispose() {} },
    TransformControls: class extends Object3D { setMode() {} setSize() {} addEventListener() {} attach() {} detach() {} dispose() {} },
    GLTFLoader,
    VRMLoaderPlugin: class {},
    VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip: a => a
  };

  const makeSvgEl = tag => ({ tag, attrs: {}, textContent: "", setAttribute(k, v) { this.attrs[k] = String(v); } });
  const svgChildren = [];
  const overlaySvg = {
    attrs: {},
    setAttribute(k, v) { this.attrs[k] = String(v); },
    appendChild(n) { svgChildren.push(n); return n; },
    replaceChildren() { svgReplaceCalls++; }
  };
  const viewportEl = {
    addEventListener() {}, removeEventListener() {},
    getBoundingClientRect() { vpRectCalls++; return { width: 640, height: 480 }; }
  };
  const canvas = { addEventListener() {}, removeEventListener() {}, getBoundingClientRect: () => ({ width: 640, height: 480, left: 0, top: 0 }) };

  const context = vm.createContext({
    window: {
      devicePixelRatio: 1,
      WsCompanion: {
        vrmRuntimeLoader: async () => fakeRuntime,
        vrmStudio: {
          createStudioLighting: () => ({ applyTheme() {}, attachPropEnvironment() {}, dispose() {} }),
          solveBustFraming: () => ({ targetY: 1.35, frameHeight: 0.9, headroomRatio: 0.12, dist: 1.8, limitedBy: "height" })
        },
        vrmClip: {
          applySampleToTargets: () => ({ eyeYaw: 0, eyePitch: 0, expressionTargets: null })
        }
      }
    },
    document: {
      hidden: false,
      addEventListener() {}, removeEventListener() {},
      createElementNS: (_ns, tag) => makeSvgEl(tag)
    },
    performance: { now: () => nowMs },
    requestAnimationFrame: fn => {
      const id = nextRafId++;
      rafQueue.push({ id, fn });
      if (rafQueue.length > maxConcurrentRaf) maxConcurrentRaf = rafQueue.length;
      return id;
    },
    cancelAnimationFrame: id => {
      const i = rafQueue.findIndex(r => r.id === id);
      if (i >= 0) rafQueue.splice(i, 1);
    },
    fetch: async () => ({ ok: true, arrayBuffer: async () => new Uint8Array([1, 2, 3]).buffer }),
    console
  });

  vm.runInContext(
    fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage.js"), "utf8"),
    context,
    { filename: "dashboard-companion-rig-studio-stage.js" }
  );

  const sample = { head: { yaw_deg: 5, pitch_deg: 0 }, hands: {}, expression: null };
  let stageRef = null;
  const stage = context.window.WsCompanion.rigStudioStage.createStage({
    canvas, overlaySvg, viewportEl,
    getSpeed: () => 1.0,
    onPlayStep: () => {
      // Exact re-entrant path that previously caused 2^N rAF doubling every frame:
      stageRef.applyClipSample(sample, null);
      stageRef.markActive();
    }
  });
  stageRef = stage;

  await stage.loadVrm("model.vrm");
  assert.equal(webglOpts?.powerPreference, "high-performance", "WebGLRenderer must request high-performance");

  // On-demand idle: draining 1 initial frame must stop rAF immediately (no 2s idle spin!).
  assert.equal(rafQueue.length, 1);
  nowMs += 16;
  rafQueue.shift().fn(nowMs);
  assert.equal(rafQueue.length, 0, "idle stage must render 1 frame on demand and stop rAF immediately");
  assert.equal(stage.getDebugState().rafActive, false);

  // Single edit while idle renders exactly 1 frame then stops.
  const countBeforeEdit = stage.getDebugState().renderCount;
  stage.setSlot(220);
  assert.equal(rafQueue.length, 1);
  nowMs += 16;
  rafQueue.shift().fn(nowMs);
  assert.equal(stage.getDebugState().renderCount, countBeforeEdit + 1);
  assert.equal(rafQueue.length, 0, "single edit must not leave rAF spinning");

  // Start playback and step 20 frames with re-entrant applyClipSample + markActive on every frame.
  const rectCallsBeforePlay = vpRectCalls;
  stage.setPlaying(true, "clip");
  assert.equal(rafQueue.length, 1);
  for (let i = 0; i < 20; i++) {
    nowMs += 16;
    const batch = rafQueue.splice(0, rafQueue.length);
    assert.equal(batch.length, 1, `frame ${i}: expected exactly 1 live rAF callback, got ${batch.length}`);
    batch[0].fn(nowMs);
    assert.equal(rafQueue.length, 1, `frame ${i}: expected exactly 1 scheduled rAF after loop, got ${rafQueue.length}`);
  }
  assert.equal(maxConcurrentRaf, 1, "at most 1 concurrent rAF must ever be queued");
  assert.equal(vpRectCalls, rectCallsBeforePlay, "drawOverlay must never call viewportEl.getBoundingClientRect() during playback");
  assert.equal(svgReplaceCalls, 0, "drawOverlay must patch SVG in-place without replaceChildren()");
  assert.equal(svgChildren.length, 3, "overlay guide mounts 3 reusable SVG primitives once");

  // Stop playback -> loop finishes cleanly with 0 trailing rAFs.
  stage.setPlaying(false, "clip");
  while (rafQueue.length > 0) {
    nowMs += 16;
    rafQueue.shift().fn(nowMs);
  }
  assert.equal(stage.getDebugState().rafActive, false);
  stage.dispose();
});

test("P1-1 CSS: WebGL-overlapping rig-studio floating controls remove backdrop-filter", () => {
  const css = fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio.css"), "utf8");
  assert.doesNotMatch(css, /backdrop-filter\s*:/, "dashboard-companion-rig-studio.css must not use backdrop-filter over WebGL canvas");
  assert.match(css, /\.rs-seg\s*\{[^}]*background:\s*var\(--wb-card\)/);
  assert.match(css, /\.rs-seg-btn\s*\{[^}]*background:\s*var\(--wb-card\)/);
  assert.match(css, /\.rs-hint\s*\{[^}]*background:\s*var\(--wb-card\)/);
  assert.match(css, /\.rs-playhead\s*\{[^}]*will-change:\s*transform/);
});

test("Undo/Redo history manager: slice coalescing, MAX_HISTORY=100 cap, vrmaBuffer identity, debounce flush, and exact dirty state vs savedJson", () => {
  const context = vm.createContext({ window: { WsCompanion: {} }, console });
  vm.runInContext(
    fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-history.js"), "utf8"),
    context,
    { filename: "dashboard-companion-rig-studio-history.js" }
  );
  const H = context.window.WsCompanion.rigStudioHistory;
  assert.equal(H.MAX_HISTORY, 100);

  const items = new Map();
  let calibration = { props: { laptop: { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 } } };
  let calibrationDirty = false;
  let sel = { selectedKey: "wave_hi", selectedKfIdx: 0 };

  const timers = new Map();
  let nextTimerId = 1;
  const runAllTimers = () => {
    for (const [id, fn] of Array.from(timers.entries())) {
      timers.delete(id);
      fn();
    }
  };

  const hist = H.createHistoryManager({
    getItems: () => items,
    getCalibration: () => calibration,
    setCalibration: c => { calibration = c; },
    setCalibrationDirty: d => { calibrationDirty = d; },
    getSelection: () => sel,
    setTimer: (fn, ms) => { const id = nextTimerId++; timers.set(id, fn); return id; },
    clearTimer: id => { timers.delete(id); }
  });

  // Seed saved item + binary vrmaBuffer + saved calibration baseline.
  const sharedVrmaBuf = new ArrayBuffer(16);
  const clipItem = {
    key: "wave_hi", isSentinel: false, saved: true, kind: "clip", file: "clips/wave_hi.clip.json",
    description: "Initial", expression: "", prop: "", expose_to_agent: false, loop: false, duration_s: 1.4,
    rawEntry: { key: "wave_hi" },
    clip: { schema: "ws-companion-clip/v1", key: "wave_hi", duration_s: 1.4, loop: false, keyframes: [{ t: 0, label: "start", head: { yaw_deg: 0 } }] },
    vrmaBuffer: sharedVrmaBuf,
    dirty: false
  };
  items.set("wave_hi", clipItem);
  hist.syncSavedBaselinesFromCurrent();
  assert.equal(hist.canUndo(), false);
  assert.equal(hist.isItemDirty(items.get("wave_hi")), false);

  // 1. Gesture coalescing (beginTx/commitTx): 10 incremental gizmo/slider updates -> 1 Undo step!
  hist.beginTx({ kind: "item", key: "wave_hi" });
  for (let i = 1; i <= 10; i++) {
    items.get("wave_hi").clip.keyframes[0].head.yaw_deg = i * 3;
    hist.syncItemDirty(items.get("wave_hi"));
  }
  assert.equal(hist.commitTx(), true);
  assert.equal(hist.getDebugState().undoCount, 1);
  assert.equal(items.get("wave_hi").dirty, true);

  // No-op transaction pushes nothing.
  hist.beginTx({ kind: "item", key: "wave_hi" });
  assert.equal(hist.commitTx(), false);
  assert.equal(hist.getDebugState().undoCount, 1);

  // 2. Undo back to saved state automatically clears dirty AND preserves vrmaBuffer by reference!
  hist.undo();
  assert.equal(items.get("wave_hi").clip.keyframes[0].head.yaw_deg, 0);
  assert.equal(items.get("wave_hi").dirty, false, "undoing back to saved state must clear dirty");
  assert.equal(items.get("wave_hi").vrmaBuffer, sharedVrmaBuf, "vrmaBuffer must be preserved by reference without cloning");

  // Redo re-enables dirty.
  hist.redo();
  assert.equal(items.get("wave_hi").clip.keyframes[0].head.yaw_deg, 30);
  assert.equal(items.get("wave_hi").dirty, true);
  assert.equal(items.get("wave_hi").vrmaBuffer, sharedVrmaBuf);

  // 3. Save at yaw=30 (updates savedJson), then undo past saved -> re-enables dirty!
  hist.recordSavedItem(items.get("wave_hi"));
  assert.equal(items.get("wave_hi").dirty, false);
  hist.undo();
  assert.equal(items.get("wave_hi").clip.keyframes[0].head.yaw_deg, 0);
  assert.equal(items.get("wave_hi").dirty, true, "undoing past saved baseline must re-enable dirty");
  hist.redo();
  assert.equal(items.get("wave_hi").dirty, false, "redoing back to saved baseline must clear dirty");

  // 4. Calibration slice undo/redo & calibrationDirty tracking.
  hist.beginTx({ kind: "calibration" });
  calibration.props.laptop.offset = [0.2, -0.1, 0.05];
  hist.syncCalibrationDirty();
  hist.commitTx();
  assert.equal(calibrationDirty, true);
  hist.undo();
  assert.deepEqual(Array.from(calibration.props.laptop.offset), [0, 0, 0]);
  assert.equal(calibrationDirty, false, "undoing calibration to saved clears calibrationDirty");
  hist.redo();
  assert.deepEqual(Array.from(calibration.props.laptop.offset), [0.2, -0.1, 0.05]);
  assert.equal(calibrationDirty, true);

  // 5. Debounced text burst coalesces into 1 step and flushes cleanly before undo.
  hist.touchDebouncedTx({ kind: "item", key: "wave_hi", fieldTag: "description" });
  items.get("wave_hi").description = "H";
  hist.touchDebouncedTx({ kind: "item", key: "wave_hi", fieldTag: "description" });
  items.get("wave_hi").description = "He";
  hist.touchDebouncedTx({ kind: "item", key: "wave_hi", fieldTag: "description" });
  items.get("wave_hi").description = "Hello";
  // Undo while debounce is still pending flushes first, then undoes the entire burst!
  hist.undo();
  assert.equal(items.get("wave_hi").description, "Initial");
  hist.redo();
  assert.equal(items.get("wave_hi").description, "Hello");
  runAllTimers();

  // 6. MAX_HISTORY = 100 cap drops oldest entries cleanly.
  hist.reset({ clearSaved: false });
  for (let i = 1; i <= 125; i++) {
    hist.runTx({ kind: "item", key: "wave_hi" }, () => {
      items.get("wave_hi").clip.keyframes[0].head.yaw_deg = i;
      hist.syncItemDirty(items.get("wave_hi"));
    });
  }
  assert.equal(hist.getDebugState().undoCount, 100, "history stack must be capped at MAX_HISTORY=100");
  while (hist.canUndo()) hist.undo();
  assert.equal(items.get("wave_hi").clip.keyframes[0].head.yaw_deg, 25, "oldest 25 entries evicted cleanly");
});

test("P0-2 & P1-2: timeline updates playhead via translateX without forced layout and inspector syncs slider values in-place during gizmo drag", () => {
  function makeMockEl(tag = "div", id = "") {
    const listeners = new Map();
    const el = {
      tagName: tag.toUpperCase(),
      id,
      className: "",
      dataset: {},
      style: {},
      hidden: false,
      disabled: false,
      value: "",
      textContent: "",
      children: [],
      parentNode: null,
      classList: {
        _set: new Set(),
        add(c) { this._set.add(c); },
        remove(c) { this._set.delete(c); },
        toggle(c, f) { if (f === undefined) { if (this._set.has(c)) this._set.delete(c); else this._set.add(c); } else if (f) this._set.add(c); else this._set.delete(c); }
      },
      _replaceCalls: 0,
      _rectCalls: 0,
      offsetLeft: 52,
      offsetWidth: 400,
      append(...nodes) {
        for (const n of nodes) this.appendChild(n);
      },
      appendChild(n) {
        if (n && n._isFrag) {
          for (const c of n.children) this.appendChild(c);
          return n;
        }
        n.parentNode = this;
        this.children.push(n);
        return n;
      },
      replaceChildren(...nodes) {
        this._replaceCalls++;
        this.children = [];
        for (const n of nodes) this.appendChild(n);
      },
      querySelector(sel) {
        const want = sel.toUpperCase();
        for (const c of this.children) {
          if (c.tagName === want) return c;
        }
        return null;
      },
      querySelectorAll() { return []; },
      setAttribute() {},
      addEventListener(ev, fn) {
        if (!listeners.has(ev)) listeners.set(ev, []);
        listeners.get(ev).push(fn);
      },
      getBoundingClientRect() {
        this._rectCalls++;
        return { left: 52, width: 400, top: 0, height: 40 };
      }
    };
    Object.defineProperty(el, "nextSibling", {
      get() {
        if (!this.parentNode) return null;
        const idx = this.parentNode.children.indexOf(this);
        return idx >= 0 ? (this.parentNode.children[idx + 1] || null) : null;
      }
    });
    return el;
  }

  const byId = new Map();
  const ids = [
    "studioApp", "packPill", "packDot", "packName", "packMenu", "kitChip", "sumBadge",
    "btnUndo", "btnRedo", "vrmaFileInput", "btnImport", "btnExport", "btnSave", "saveLbl", "saveCnt",
    "studioBanner", "studioBannerMsg", "studioBannerReload", "studioBannerDismiss",
    "studioError", "studioErrorTitle", "studioErrorBody", "studioErrorPacks",
    "studioWork", "railScroll", "railFootL", "railFootR",
    "vp", "studioCanvas", "studioOverlay", "vpHint", "vpLoading", "toast",
    "segModes", "segSlot", "segProp", "segTheme", "btnCamReset",
    "btnPlay", "btnLoop", "tlTime", "pSpeed", "vSpeed", "pDur", "vDur", "pEase", "vEase",
    "btnSnap", "track", "ruler", "lane", "playhead",
    "inspHead", "inspBody", "expoStrip", "tabBadge",
    "exportScrim", "mdTitle", "mdPre", "mdDownload", "mdCopy", "mdClose",
    "importScrim", "impFileName", "impPickBtn", "impKeyInp", "impSentinelRow", "impSentinelSwt",
    "impSentinelChk", "impReplaceRow", "impReplaceSwt", "impReplaceChk", "impErr", "impCancel", "impSubmit"
  ];
  for (const id of ids) byId.set(id, makeMockEl("div", id));
  const initB = makeMockEl("b");
  initB.textContent = "0.00";
  const initTxt = { nodeType: 3, nodeValue: " / 1.40s", parentNode: null };
  byId.get("tlTime").append(initB, initTxt);

  const context = vm.createContext({
    window: { WsCompanion: {}, WsRigStudioBoot: {} },
    document: {
      documentElement: { dataset: { theme: "dark" } },
      getElementById: id => byId.get(id) || null,
      createElement: tag => makeMockEl(tag),
      createTextNode: txt => ({ nodeType: 3, nodeValue: String(txt), parentNode: null }),
      createDocumentFragment: () => ({ _isFrag: true, children: [], appendChild(n) { this.children.push(n); } })
    },
    URLSearchParams,
    setTimeout,
    clearTimeout,
    console
  });

  for (const file of [
    "dashboard-companion-vrm-pose.js",
    "dashboard-companion-vrm-ik.js",
    "dashboard-companion-vrm-clip.js",
    "dashboard-companion-rig-studio-model.js",
    "dashboard-companion-rig-studio-history.js",
    "dashboard-companion-rig-studio-timeline.js",
    "dashboard-companion-rig-studio-inspector.js"
  ]) {
    vm.runInContext(
      fs.readFileSync(path.join(__dirname, "assets", file), "utf8"),
      context,
      { filename: file }
    );
  }

  const S = context.window.WsCompanion._rigStudio;
  const rs = context.window.WsCompanion.rigStudio;

  const clip = rs.makeDefaultClip("wave_hi", { duration_s: 2.0 });
  S.state.packInfo = { id: "demo" };
  S.state.items.set("wave_hi", {
    key: "wave_hi", isSentinel: false, saved: true, kind: "clip",
    file: "clips/wave_hi.clip.json", loop: false, duration_s: 2.0,
    clip, dirty: false
  });
  S.state.selectedKey = "wave_hi";
  S.state.selectedKfIdx = 0;
  S.state.propId = "laptop";
  S.state.calibration = { props: { laptop: { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 } } };

  // P0-2: updateTimelineTimeReadout reuses existing text nodes & moves playhead with translateX without getBoundingClientRect.
  S.measureTimelineMetrics();
  const laneEl = byId.get("lane");
  const trackEl = byId.get("track");
  const tlTimeEl = byId.get("tlTime");
  const playheadEl = byId.get("playhead");
  const rectBefore = laneEl._rectCalls + trackEl._rectCalls;
  const replaceBefore = tlTimeEl._replaceCalls;

  S.state.playTime = 1.0;
  S.updateTimelineTimeReadout(2.0);
  assert.equal(initB.textContent, "1.00", "reused <b> node text updated in-place");
  assert.equal(initTxt.nodeValue, " / 2.00s", "reused duration text node updated in-place");
  assert.equal(playheadEl.style.transform, "translateX(252.0px)", "playhead moved via compositor-only translateX");
  assert.equal(playheadEl.style.left, undefined, "playhead must never mutate layout-triggering style.left");
  assert.equal(tlTimeEl._replaceCalls, replaceBefore, "updateTimelineTimeReadout must not call replaceChildren()");
  assert.equal(laneEl._rectCalls + trackEl._rectCalls, rectBefore, "updateTimelineTimeReadout must not force layout via getBoundingClientRect()");

  // P1-2: syncInspectorValues updates slider inputs/outputs in-place with 0 DOM rebuilds.
  S.renderInspector();
  const inspBody = byId.get("inspBody");
  const inspReplaceBefore = inspBody._replaceCalls;
  const findSliders = (node, out = []) => {
    if (node.tagName === "INPUT" && node.type === "range") out.push(node);
    for (const c of node.children || []) findSliders(c, out);
    return out;
  };
  const slidersBefore = findSliders(inspBody);
  assert.ok(slidersBefore.length >= 12, "rig inspector renders head, IK, pole, and prop sliders");

  clip.keyframes[0].head.yaw_deg = 22;
  clip.keyframes[0].hands.right.ik = [-0.15, 0.25, 0.45];
  S.state.calibration.props.laptop.offset = [0.12, -0.04, 0.08];
  S.syncInspectorValues();

  const slidersAfter = findSliders(inspBody);
  assert.equal(inspBody._replaceCalls, inspReplaceBefore, "syncInspectorValues must never rebuild inspector DOM");
  assert.equal(slidersAfter[0], slidersBefore[0], "slider DOM node identity preserved");
  assert.equal(slidersAfter[0].value, "22", "head Yaw slider updated in-place");
  assert.equal(slidersAfter[0].nextSibling.textContent, "22°", "head Yaw output updated in-place");

  // Also verify dashboard-companion-rig-studio.js onGizmoDrag uses scheduleInspectorSync instead of renderInspector.
  const studioSrc = fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio.js"), "utf8");
  const dragBlock = studioSrc.slice(studioSrc.indexOf("onGizmoDrag:"), studioSrc.indexOf("onPlayStep:"));
  assert.match(dragBlock, /scheduleInspectorSync\(\)/);
  assert.doesNotMatch(dragBlock, /renderInspector\(\)/);
});
