const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const stageSource = fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage.js"), "utf8");

// Minimal stage harness modeled on frontend-companion-rig-studio.test.js:
// the real stage file and loop run in a vm realm, with only the THREE
// runtime, gizmo controller, quad cameras, and spawn renderer stubbed.
function makeStage() {
  let nowMs = 1000;
  let nextId = 1;
  const rafQueue = [];
  const calls = { frame: [], suspended: [], renders: 0, readyOpts: [] };
  let spawnsDeps = null;
  const spawns = {
    active: () => false,
    frame: (dt, force) => { calls.frame.push([dt, force === true]); },
    setSuspended: on => { calls.suspended.push(on); },
    clear: () => {},
    spawn: () => {},
    fromMixer: () => {},
    pop: () => null,
    ready: opts => { calls.readyOpts.push(opts); return Promise.resolve({ ready: ["dot"], pending: [], failed: [] }); },
  };
  const gizmo = {
    authorMethods: () => ({}), init: () => {}, isDragging: () => false,
    getGroup: () => ({}), getTcRoot: () => null,
    syncGizmoPositions: () => {}, syncGizmoAttachment: () => {},
  };
  const cameras = {
    resize: () => {}, setEnabled: () => {}, tick: () => {},
    render: () => { calls.renders++; },
    busy: () => false, enabled: () => false, drawOverlay: () => {},
    orbit: () => null, pivot: () => {},
  };
  class V3 {
    constructor() { this.x = 0; this.y = 0; this.z = 0; }
    set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; }
  }
  class Obj { add() {} }
  const THREE = {
    Scene: class { add() {} },
    Group: class { constructor() { this.visible = true; } },
    GridHelper: class { constructor() { this.geometry = {}; this.material = {}; this.visible = true; } },
    PerspectiveCamera: class { constructor() { this.position = new V3(); } },
    Object3D: Obj,
    Vector3: V3,
    WebGLRenderer: class {
      constructor() { this.shadowMap = {}; }
      setClearColor() {}
      setPixelRatio() {}
      setSize() {}
    },
    SRGBColorSpace: "srgb",
    NoToneMapping: 0,
  };
  const C = {
    rigStudioStageGizmos: { createController: () => gizmo },
    rigStudioQuad: { createController: () => cameras },
    vrmRuntimeLoader: async () => ({
      THREE,
      OrbitControls: class { constructor() { this.target = new V3(); } },
      TransformControls: class {},
    }),
    vrmSpawn: { create: deps => { spawnsDeps = deps; return spawns; } },
  };
  const context = vm.createContext({
    window: { WsCompanion: C, devicePixelRatio: 1 },
    document: { hidden: false, addEventListener: () => {} },
    performance: { now: () => nowMs },
    requestAnimationFrame: fn => { const id = nextId++; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame: id => {
      const i = rafQueue.findIndex(r => r.id === id);
      if (i >= 0) rafQueue.splice(i, 1);
    },
    console,
  });
  vm.runInContext(stageSource, context);
  const stage = C.rigStudioStage.createStage({
    canvas: {},
    viewportEl: { getBoundingClientRect: () => ({ width: 640, height: 480 }) },
    overlaySvg: {},
  });
  return {
    stage, calls, spawns,
    getDeps: () => spawnsDeps,
    setNow: v => { nowMs = v; },
    runFrame(now) { for (const r of rafQueue.splice(0)) r.fn(now); },
    get queued() { return rafQueue.length; },
  };
}

test("live render guard stops the stage loop without render or spawn ageing; suspension skips spawns.frame but still renders", async () => {
  const h = makeStage();
  await h.stage.init();
  assert.equal(h.queued, 1, "init requests the first frame");

  h.stage.setLiveRenderGuarded(true);
  h.runFrame(1016);
  assert.equal(h.calls.renders, 0, "guarded loop returns before render");
  assert.equal(h.calls.frame.length, 0, "guarded loop never ages spawns");
  assert.equal(h.queued, 0, "guarded loop does not reschedule");

  h.setNow(2000);
  h.stage.setLiveRenderGuarded(false);
  assert.equal(h.queued, 1, "unguarding requests a render");
  h.runFrame(2016);
  assert.equal(h.calls.renders, 1, "unguarded loop renders");
  assert.equal(h.calls.frame.length, 1, "unguarded loop ages spawns");
  assert.equal(h.calls.frame[0][1], false, "live loop frame is not forced");
  assert.ok(Math.abs(h.calls.frame[0][0] - 0.016) < 0.002, "live loop passes the frame dt");

  h.stage.setSpawnsSuspended(true);
  assert.deepEqual(h.calls.suspended, [true], "suspension forwards to the spawn renderer");
  h.setNow(3000);
  h.stage.setLiveRenderGuarded(false);
  h.runFrame(3016);
  assert.equal(h.calls.renders, 2, "suspended loop still renders the stage");
  assert.equal(h.calls.frame.length, 1, "suspended loop skips spawns.frame (no rAF ageing)");

  h.stage.frameSpawns(0.05);
  assert.deepEqual(h.calls.frame.at(-1), [0.05, true], "frameSpawns forces a frame bypassing suspension");
  h.stage.setSpawnsSuspended(false);
  assert.deepEqual(h.calls.suspended, [true, false]);
});

test("stage multiplexes the replay owner over the live spawn context and forwards lifecycle/readiness", async () => {
  const h = makeStage();
  const deps = h.getDeps();
  const plain = r => ({ ready: [...r.ready], pending: [...r.pending], failed: [...r.failed] });

  h.stage.setSpawnContext({ getPack: () => ({ id: "p" }), getOwner: () => "live" });
  assert.equal(deps.getOwner(), "live");
  h.stage.setReplaySpawnContext({ getOwner: () => "replay" });
  assert.equal(deps.getOwner(), "replay", "replay context wins while installed");
  h.stage.setReplaySpawnContext(null);
  assert.equal(deps.getOwner(), "live", "live spawn context survives replay installation untouched");

  const seen = [];
  h.stage.setSpawnLifecycle(e => seen.push(e));
  deps.onSpawnLifecycle({ type: "placed", key: "x" });
  assert.equal(seen.length, 1, "lifecycle events forward to the registered callback");
  h.stage.setSpawnLifecycle(() => { throw new Error("observer failed"); });
  assert.doesNotThrow(() => deps.onSpawnLifecycle({ type: "placed", key: "y" }),
    "a faulty observer cannot break the stage seam");
  h.stage.setSpawnLifecycle(null);
  deps.onSpawnLifecycle({ type: "placed", key: "z" });
  assert.equal(seen.length, 1, "clearing the lifecycle callback stops forwarding");

  const opts = { timeoutMs: 5, signal: new AbortController().signal };
  assert.deepEqual(plain(await h.stage.spawnsReady(opts)), { ready: ["dot"], pending: [], failed: [] });
  assert.equal(h.calls.readyOpts[0], opts, "readiness options forward unchanged");
  delete h.spawns.ready;
  assert.deepEqual(plain(await h.stage.spawnsReady(opts)), { ready: [], pending: [], failed: [] },
    "a spawner without readiness falls back to the empty classification");
});
