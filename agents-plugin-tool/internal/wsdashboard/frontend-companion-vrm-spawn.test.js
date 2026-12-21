const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const assets = path.join(__dirname, "assets");
const COUNTED = ["Vector3", "Quaternion", "Vector2", "Matrix4", "Sprite", "SpriteMaterial", "BufferGeometry", "BufferAttribute", "Texture", "CanvasTexture"];
const INK = "#15171C";
const settle = async () => { for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r)); };

function spyCanvas(log) {
  const ctx = {};
  for (const m of ["save", "restore", "setTransform", "translate", "rotate", "scale", "clearRect", "beginPath", "arc", "moveTo", "quadraticCurveTo", "closePath", "fill", "stroke"]) {
    ctx[m] = (...a) => log.push([m, ...a]);
  }
  for (const p of ["fillStyle", "strokeStyle", "lineWidth", "lineJoin", "lineCap", "miterLimit"]) {
    let v;
    Object.defineProperty(ctx, p, { get: () => v, set: x => { v = x; log.push(["set:" + p, x]); } });
  }
  return { width: 0, height: 0, getContext: kind => kind === "2d" ? ctx : null };
}
class Path2D {
  constructor(d) { this.d = d || ""; this.ops = []; }
  arc(...a) { this.ops.push(["arc", ...a]); }
  ellipse(...a) { this.ops.push(["ellipse", ...a]); }
}

let realThree;
async function setup(opts = {}) {
  realThree ||= (await import(pathToFileURL(path.join(assets, "companion-vrm-runtime.mjs")).href)).THREE;
  const real = realThree;
  const counts = {}, created = [];
  const THREE = { ...real };
  for (const name of COUNTED) {
    THREE[name] = class extends real[name] {
      constructor(...args) { super(...args); counts[name] = (counts[name] || 0) + 1; created.push(this); }
    };
  }
  const log = [], fetches = [], warnings = [], decoded = [];
  const listeners = new Set();
  const mq = { matches: !!opts.reduced, addEventListener: (k, f) => listeners.add(f), removeEventListener: (k, f) => listeners.delete(f) };
  const C = {
    fetchPackAsset: async (pack, file) => { fetches.push(pack.id + "@" + pack.rev + ":" + file); return { buffer: new ArrayBuffer(8), rev: pack.rev }; }
  };
  const g = {
    WsCompanion: C, Path2D, Blob, AbortController, setTimeout, clearTimeout,
    document: { createElement: () => spyCanvas(log) },
    createImageBitmap: async () => { const bmp = { width: 64, height: 32, closed: false, close() { this.closed = true; } }; decoded.push(bmp); return bmp; },
    matchMedia: () => mq,
    console: { warn: (...a) => warnings.push(a) }
  };
  const context = vm.createContext(g);
  g.window = g;
  for (const name of ["vrm-spawn-atlas", "vrm-spawn"]) {
    vm.runInContext(fs.readFileSync(path.join(assets, `dashboard-companion-${name}.js`), "utf8"), context);
  }
  const anchors = {
    "head#top": [0, 1.6, 0], "head#side": [0.15, 1.5, 0], "laptop#top": [0.3, 1.0, 0.2],
    palm_l: [-0.2, 1, 0.3], palm_r: [0.2, 1.2, 0.3], spine: [0, 1.2, 0], head: [0, 1.5, 0]
  };
  const quats = { spine: [0, Math.SQRT1_2, 0, Math.SQRT1_2] };
  const pack = opts.pack || { id: "p", rev: "r1", manifest: { stickers: {
    heart_big: { file: "heart.png", size_m: 0.1, pivot: [0.5, 0], layer: "overlay" },
    mail_new: { file: "mail.webp", size_m: 0.08, pivot: [0.5, 0.5], layer: "scene" }
  } } };
  const env = { warm: opts.warm !== false, three: true, owner: null, wakes: 0, accessed: new Set() };
  const scene = new real.Scene();
  const base = {
    getThree: () => env.three ? THREE : null,
    getScene: () => scene,
    getCamera: () => null,
    getPack: () => pack,
    anchorInto: (name, p, q) => {
      const a = env.warm && anchors[name];
      if (!a) return false;
      p.set(a[0], a[1], a[2]);
      q.set(...(quats[name] || [0, 0, 0, 1]));
      return true;
    },
    wake: () => { env.wakes++; },
    getOwner: () => env.owner,
    ...(opts.lifecycle ? { onSpawnLifecycle: opts.lifecycle } : {})
  };
  const deps = new Proxy(base, { get(t, k) { env.accessed.add(k); return t[k]; } });
  const S = C.vrmSpawn.create(deps);
  const frames = (n, dt = 0.016) => { for (let i = 0; i < n; i++) S.frame(dt); };
  const inst = key => S.debugState().instances.find(i => i.key === key);
  const sprites = () => scene.children.filter(c => c.name === "ws-companion-spawn");
  return { C, S, THREE, real, counts, created, log, fetches, warnings, decoded, listeners, mq, anchors, pack, env, scene, frames, inst, sprites };
}
const particle = (id, assetId, extra = {}) => ({ id, action: "spawn", kind: "particle", assetId, anchor: "head#side", scale: 1, ttlMs: 2000, ...extra });
const sticker = (id, assetId, extra = {}) => ({ id, action: "spawn", kind: "sticker", assetId, anchor: "palm_r", scale: 1, ttlMs: 2000, ...extra });
const near = (a, b, eps = 1e-6) => assert.ok(Math.abs(a - b) < eps, `${a} != ${b}`);

test("anchors resolve per frame, midpoints average positions, and offsets apply in anchor-local space", async () => {
  const t = await setup();
  t.S.spawn([particle("mid", "sparkle", { anchor: ["midpoint", "palm_l", "palm_r"] }),
    particle("off", "hearts", { anchor: "spine", offset: [0.1, 0, 0] })], null);
  t.frames(1);
  const mid = t.inst("mid"), off = t.inst("off");
  assert.deepEqual([...mid.anchor], ["midpoint", "palm_l", "palm_r"]);
  near(mid.position[0], 0); near(mid.position[1], 1.1); near(mid.position[2], 0.3);
  // spine is yawed +90 deg about Y, so local +X becomes world -Z.
  near(off.position[0], 0); near(off.position[1], 1.2); near(off.position[2], -0.1);
  t.anchors.palm_r = [0.4, 1.4, 0.3];
  t.frames(1);
  near(t.inst("mid").position[0], 0.1);
  assert.equal(t.S.debugState().anchors.resolved, 2);
});

test("an unresolved anchor hides its instance with one diagnostic and never throws", async () => {
  const t = await setup();
  t.S.spawn(particle("lost", "sweat", { anchor: "laptop#nowhere" }), null);
  t.frames(5);
  const st = t.S.debugState();
  assert.equal(st.anchors.unresolved, 1);
  assert.equal(st.anchors.lastUnresolved, "laptop#nowhere");
  assert.equal(t.inst("lost").visible, false);
  assert.equal(t.warnings.length, 1);
  assert.equal(st.unresolvedWarnings, 1);
});

test("mixer ownership is captured after the carrying state applies and despawns on supersede", async () => {
  const t = await setup();
  // The caller installs the carrying state before emitting its spawn.
  t.env.owner = "clipB|0|1|2";
  t.S.fromMixer({ ...particle("m1", "sparkle"), seq: 1 });
  t.frames(3);
  assert.equal(t.inst("m1").owner, "held");
  assert.equal(t.inst("m1").fading, false);
  t.env.owner = "clipC|0|1|3";
  t.frames(1);
  assert.equal(t.inst("m1").fading, true);
  assert.equal(t.S.debugState().ownerDespawns, 1);
  t.frames(10);
  assert.equal(t.inst("m1"), undefined);
  // A null base at arrival is TTL-owned even when a later base appears.
  t.env.owner = null;
  t.S.fromMixer({ ...particle("m2", "hearts"), seq: 2 });
  t.frames(1);
  t.env.owner = "clipD|0|1|4";
  t.frames(3);
  assert.equal(t.inst("m2").owner, "ttl");
  assert.equal(t.inst("m2").fading, false);
});

test("step-level spawn ownership follows the injected token and its end", async () => {
  const t = await setup();
  let token = { entry: 1 };
  t.S.spawn([sticker("step", "heart_big")], () => token);
  t.frames(2);
  assert.equal(t.inst("step").owner, "held");
  token = null;
  t.frames(1);
  assert.equal(t.inst("step").fading, true);
  t.frames(10);
  assert.equal(t.inst("step"), undefined);
  t.S.spawn([sticker("ttl", "heart_big")], null);
  t.frames(1);
  assert.equal(t.inst("ttl").owner, "ttl");
});

test("tails: cue at laptop#top points down-right, Group 2 at head#side down-left, every other anchor bottom-centre", async () => {
  const t = await setup();
  t.S.pop({ id: "mail_sent" });
  t.S.pop({ id: "sparkle" });
  t.S.pop({ id: "hearts", at: "head" });
  t.S.pop({ id: "sweat", at: "spine" });
  t.frames(1);
  assert.equal(t.inst("pop:mail_sent").tail, "right");
  assert.equal(t.inst("pop:sparkle").tail, "left");
  assert.equal(t.inst("pop:hearts").tail, "center");
  assert.equal(t.inst("pop:sweat").tail, "center");
  t.S.spawn([particle("mid", "zzz", { anchor: ["midpoint", "palm_l", "palm_r"] }), particle("cueSide", "agent_done", { anchor: "head#side" })], null);
  t.frames(1);
  assert.equal(t.inst("mid").tail, "center");
  assert.equal(t.inst("cueSide").tail, "center");
  delete t.anchors["laptop#top"];
  t.S.pop({ id: "agent_spawn" });
  t.frames(1);
  assert.equal(t.inst("pop:agent_spawn").anchor, "head#top");
  assert.equal(t.inst("pop:agent_spawn").tail, "center");
  // The sprite pivot is the tile's tail tip.
  const { PIVOTS } = t.C.vrmSpawnAtlas;
  assert.ok(PIVOTS.right[0] > 0.75 && PIVOTS.right[1] < 0.27);
  near(PIVOTS.left[0], 1 - PIVOTS.right[0]);
  assert.ok(Math.abs(PIVOTS.center[0] - 0.5) < 0.05 && PIVOTS.center[1] < 0.1);
});

test("pop returns null before the clip engine warms up or THREE loads", async () => {
  const cold = await setup({ warm: false });
  assert.equal(cold.S.pop({ id: "sparkle" }), null);
  assert.equal(cold.S.pop({ id: "mail_new", at: "laptop" }), null);
  assert.equal(cold.S.debugState().live, 0);
  const noThree = await setup();
  noThree.env.three = false;
  assert.equal(noThree.S.pop({ id: "sparkle" }), null);
});

test("caps evict the oldest instance of the same kind only", async () => {
  const t = await setup();
  for (let i = 1; i <= 5; i++) t.S.spawn(particle("p" + i, "sparkle"), null);
  for (let i = 1; i <= 9; i++) t.S.spawn(sticker("s" + i, "heart_big"), null);
  const st = t.S.debugState();
  assert.equal(st.presets, 4);
  assert.equal(st.stickers, 8);
  assert.equal(st.evictions, 2);
  assert.ok(!st.ids.includes("p1") && st.ids.includes("p2") && st.ids.includes("p5"));
  assert.ok(!st.ids.includes("s1") && st.ids.includes("s2") && st.ids.includes("s9"));
  // A live id is replaced in place, not duplicated.
  t.S.spawn(particle("p3", "hearts"), null);
  assert.equal(t.S.debugState().ids.filter(id => id === "p3").length, 1);
});

test("owner and lifecycle cleanup: despawn, SM clear fades, hide and reset drop at once", async () => {
  const t = await setup();
  t.S.spawn([particle("a", "sparkle"), sticker("b", "heart_big")], null);
  t.S.pop({ id: "mail_new" });
  t.frames(1);
  t.S.spawn({ id: "a", action: "despawn" }, null);
  t.frames(1);
  assert.equal(t.inst("a").fading, true);
  t.S.clear("sm");
  assert.equal(t.S.debugState().instances.every(i => i.fading), true);
  assert.equal(t.S.animating(), true);
  t.frames(10);
  assert.equal(t.S.debugState().live, 0);
  t.S.spawn([particle("c", "hearts")], null);
  t.frames(1);
  t.S.clear("hide");
  assert.equal(t.S.debugState().live, 0);
  t.S.pop({ id: "zzz" });
  t.frames(1);
  t.S.reset();
  assert.equal(t.S.debugState().live, 0);
  assert.equal(t.sprites().length, 0);
  // Rebuilds lazily into the current scene after reset.
  t.S.pop({ id: "zzz" });
  t.frames(1);
  assert.equal(t.sprites().filter(s => s.visible).length, 1);
});

test("TTL expiry removes instances and stickers fade over the last 150 ms", async () => {
  const t = await setup();
  t.S.spawn(sticker("s", "heart_big", { ttlMs: 500 }), null);
  await settle();
  t.frames(1, 0.3);
  near(t.inst("s").opacity, 1);
  assert.equal(t.S.animating(), false);
  t.frames(1, 0.125);
  near(t.inst("s").opacity, 0.5, 1e-6);
  assert.equal(t.S.animating(), true);
  t.frames(1, 0.074);
  assert.ok(t.inst("s"));
  t.frames(1, 0.002);
  assert.equal(t.inst("s"), undefined);
  assert.equal(t.S.debugState().expirations, 1);
});

test("preset motion: elastic pop-in 0 -> 1.16 -> 1.0 within 200 ms, +Y float, and a smooth fade", async () => {
  const t = await setup();
  const { popScale } = t.C.vrmSpawn;
  assert.equal(popScale(0), 0);
  let peak = 0, peakAt = 0;
  for (let ms = 0; ms <= 200; ms++) if (popScale(ms) > peak) { peak = popScale(ms); peakAt = ms; }
  near(peak, 1.16, 1e-3);
  assert.ok(peakAt > 60 && peakAt < 200);
  near(popScale(200), 1);
  near(popScale(900), 1);
  t.S.pop({ id: "exclaim" });
  t.frames(1, 0.13);
  near(t.inst("pop:exclaim").scale, 1.16, 1e-3);
  assert.equal(t.inst("pop:exclaim").lift, 0);
  const startY = t.inst("pop:exclaim").position[1];
  t.frames(1, 0.07);
  near(t.inst("pop:exclaim").scale, 1);
  t.frames(1, 0.4);
  const mid = t.inst("pop:exclaim");
  near(mid.opacity, 1);
  assert.ok(mid.position[1] > startY && mid.lift > 0);
  t.frames(2, 0.695);
  const late = t.inst("pop:exclaim");
  assert.ok(late.opacity < 0.01 && late.lift > mid.lift);
  assert.equal(t.S.animating(), true);
  t.frames(1, 0.02);
  assert.equal(t.inst("pop:exclaim"), undefined);
  assert.equal(t.S.animating(), false);
});

test("notification cues default to 75% size and lift while emotion presets stay full-size", async () => {
  const cue = await setup();
  cue.S.pop({ id: "agent_spawn" });
  cue.frames(1, 0.4);
  near(cue.sprites()[0].scale.y, 0.16 * 0.75);
  const cueLift = cue.inst("pop:agent_spawn").lift;

  const emotion = await setup();
  emotion.S.pop({ id: "sparkle", ttlMs: 1200 });
  emotion.frames(1, 0.4);
  near(emotion.sprites()[0].scale.y, 0.16);
  near(cueLift, emotion.inst("pop:sparkle").lift * 0.75);

  const explicit = await setup();
  explicit.S.pop({ id: "agent_done", scale: 1.25 });
  explicit.frames(1, 0.4);
  near(explicit.sprites()[0].scale.y, 0.16 * 1.25);
});

test("reduced motion shows every spawn static for its TTL and drops without a fade", async () => {
  const t = await setup({ reduced: true });
  t.S.pop({ id: "agent_done" });
  t.S.spawn(sticker("s", "heart_big", { ttlMs: 1000 }), null);
  await settle();
  t.frames(1, 0.05);
  const cue = t.inst("pop:agent_done");
  assert.equal(cue.scale, 1);
  assert.equal(cue.opacity, 1);
  assert.equal(cue.lift, 0);
  assert.equal(t.S.animating(), false);
  t.frames(1, 1.14);
  near(t.inst("pop:agent_done").opacity, 1);
  assert.equal(t.inst("s"), undefined);
  t.S.clear("sm");
  assert.equal(t.S.debugState().live, 0);
  // The media query is read once and on change, never per frame.
  t.mq.matches = false;
  for (const f of t.listeners) f();
  t.S.pop({ id: "agent_done" });
  t.frames(1, 0.05);
  assert.ok(t.inst("pop:agent_done").scale > 0 && t.inst("pop:agent_done").scale !== 1);
  assert.equal(t.S.debugState().reducedMotion, false);
});

test("stickers load once per pack revision, render with their manifest layer, pivot, and aspect", async () => {
  const t = await setup();
  t.S.spawn([sticker("s1", "heart_big"), sticker("s2", "mail_new", { anchor: "head" })], null);
  t.frames(1);
  assert.equal(t.inst("s1").visible, false);
  assert.equal(t.inst("s1").texture, "loading");
  await settle();
  t.frames(1);
  const sprite = t.sprites().find(s => s.visible && s.material.depthTest === false);
  assert.ok(sprite, "overlay sticker visible");
  assert.equal(sprite.renderOrder, 1000);
  near(sprite.center.x, 0.5); near(sprite.center.y, 0);
  near(sprite.scale.y, 0.1); near(sprite.scale.x, 0.2);
  assert.equal(sprite.material.sizeAttenuation, true);
  const scene = t.sprites().find(s => s.visible && s.material.depthTest === true);
  assert.ok(scene, "scene-layer sticker is depth-tested");
  assert.equal(scene.renderOrder, 0);
  for (let i = 0; i < 6; i++) t.S.spawn(sticker("again" + i, "heart_big"), null);
  t.frames(20);
  assert.deepEqual(t.fetches.slice().sort(), ["p@r1:heart.png", "p@r1:mail.webp"]);
  assert.equal(t.decoded.length, 2);
  // A revision refresh flushes and disposes the cached textures.
  const textures = t.created.filter(o => o instanceof t.THREE.Texture);
  let disposed = 0;
  for (const tex of textures) tex.addEventListener("dispose", () => disposed++);
  const oldBitmaps = t.decoded.slice();
  t.pack.rev = "r2";
  t.S.spawn(sticker("fresh", "heart_big"), null);
  await settle();
  assert.equal(disposed, textures.length);
  assert.ok(oldBitmaps.every(b => b.closed));
  assert.equal(t.fetches.at(-1), "p@r2:heart.png");
  assert.equal(t.S.debugState().textures.gen, "p@r2");
});

test("dispose frees every texture, material, geometry, and atlas canvas", async () => {
  const t = await setup();
  t.S.pop({ id: "sparkle" });
  t.S.pop({ id: "mail_sent" });
  t.S.spawn(sticker("s", "heart_big"), null);
  await settle();
  t.frames(2);
  const owned = t.created.filter(o => o instanceof t.real.Texture || o instanceof t.real.BufferGeometry || o instanceof t.real.SpriteMaterial);
  assert.ok(owned.length >= 7);
  const freed = new Set();
  for (const o of owned) o.addEventListener("dispose", () => freed.add(o));
  const atlasTex = t.sprites().find(s => s.visible && s.material.map instanceof t.real.CanvasTexture).material.map;
  const canvas = atlasTex.image;
  t.S.dispose();
  assert.equal(freed.size, owned.length);
  assert.equal(t.sprites().length, 0);
  assert.equal(canvas.width, 0);
  assert.ok(t.decoded.every(b => b.closed));
  assert.equal(t.listeners.size, 0);
  assert.equal(t.S.pop({ id: "sparkle" }), null);
  t.S.frame(0.016);
  assert.equal(t.S.debugState().disposed, true);
});

test("atlas bakes each of the 14 presets once per tail with the S2 circle, tail, ink, and miter join", async () => {
  const t = await setup();
  const A = t.C.vrmSpawnAtlas;
  const ts = fs.readFileSync(path.join(__dirname, "../../frontend/src/lib/companion-state-machine/spawn.ts"), "utf8");
  const tsIds = [...ts.match(/SPAWN_PRESET_IDS = \[([\s\S]*?)\]/)[1].matchAll(/"([a-z_]+)"/g)].map(m => m[1]);
  assert.deepEqual([...A.PRESET_IDS], tsIds);
  assert.equal(A.GROUP1.length, 4);
  const log = [];
  const atlas = A.create(() => spyCanvas(log));
  for (let pass = 0; pass < 2; pass++) for (const id of A.PRESET_IDS) for (const tail of A.TAILS) assert.ok(atlas.ensure(id, tail) >= 0);
  assert.equal(JSON.stringify(atlas.stats()), JSON.stringify({ tiles: 42, bakes: 42, size: [1024, 768] }));
  assert.equal(atlas.ensure("unknown", "right"), -1);
  const is = (e, ...v) => v.every((x, i) => e[i] === x);
  // Anticlockwise like the tail subpath, so the nonzero fill leaves no seam.
  const arcs = log.filter(e => is(e, "arc", 58, 56, 35, 0, Math.PI * 2, true)).length;
  assert.equal(arcs, 84);
  assert.equal(log.filter(e => is(e, "moveTo", 72, 85)).length, 84);
  assert.equal(log.filter(e => is(e, "quadraticCurveTo", 84, 90, 96, 93)).length, 84);
  assert.equal(log.filter(e => is(e, "quadraticCurveTo", 89, 83, 86, 71)).length, 84);
  // First tile: pass 1 ink, pass 2 white, then the icon.
  const first = log.findIndex(e => e[0] === "arc");
  const seq = log.slice(first, log.findIndex((e, i) => i > first && e[0] === "set:fillStyle" && e[1] === "#FFFFFF") + 2).map(e => e.join(" "));
  const ink = seq.indexOf("set:fillStyle " + INK);
  assert.ok(ink > 0);
  for (const need of ["set:strokeStyle " + INK, "set:lineWidth 10", "set:lineJoin miter", "set:miterLimit 10"]) {
    const at = seq.indexOf(need);
    assert.ok(at > ink && at < seq.indexOf("stroke"), need);
  }
  assert.ok(seq.indexOf("fill") > ink && seq.indexOf("stroke") > seq.indexOf("fill"));
  assert.equal(seq.at(-1), "fill");
  assert.equal(log.filter(e => is(e, "set:fillStyle", "#FFFFFF")).length >= 42, true);
  // Mirrored and bottom-centre tails transform the silhouette, never the icon.
  assert.ok(log.some(e => is(e, "scale", -1, 1)));
  const rot = Math.PI / 2 - Math.atan2(37, 38);
  assert.ok(log.some(e => e[0] === "rotate" && Math.abs(e[1] - rot) < 1e-12));
  // Icon motifs from the approved mockup reach the tile.
  const painted = log.filter(e => (e[0] === "fill" || e[0] === "stroke") && e[1]).map(e => e[1].d);
  for (const d of ["M4,30 L60,6 L46,58 L32,40Z", "M8,30 H34 L8,58 H36", "M27,27 C27,15 21,8 6,6 C11,14 11,21 6,27Z", "M24,48 V12 L54,6 V40"]) {
    assert.ok(painted.includes(d), d);
  }
  const uv = new Float32Array(8);
  atlas.uvInto(9, uv);
  assert.deepEqual([...uv].map(v => Math.round(v * 1000) / 1000), [0.125, 0.667, 0.25, 0.667, 0.25, 0.833, 0.125, 0.833]);
  const tex = atlas.texture(t.THREE);
  assert.equal(tex.generateMipmaps, false);
  atlas.dispose();
  assert.equal(atlas.stats().tiles, 0);
  // The renderer bakes a (preset, tail) tile once however often it pops.
  for (let i = 0; i < 3; i++) t.S.pop({ id: "sparkle" });
  t.S.pop({ id: "sparkle", at: "head" });
  assert.deepEqual(t.S.debugState().atlas.bakes, 2);
});

test("pop resolves pack stickers first, aliases, per-group defaults, fallback, unknown ids, and replacement", async () => {
  const t = await setup();
  assert.equal(t.S.pop({ id: "mail_new" }), "pop:mail_new");
  const cue = t.inst("pop:mail_new");
  assert.equal(cue.kind, "sticker");
  assert.equal(cue.layer, "scene");
  assert.equal(cue.anchor, "laptop#top");
  assert.equal(cue.ttlMs, 1200);
  assert.equal(t.S.pop({ id: "heart_big" }), "pop:heart_big");
  assert.equal(t.inst("pop:heart_big").anchor, "head#side");
  assert.equal(t.S.pop({ id: "mail_sent" }), "pop:mail_sent");
  assert.equal(t.inst("pop:mail_sent").kind, "preset");
  assert.equal(t.inst("pop:mail_sent").anchor, "laptop#top");
  assert.equal(t.S.pop({ id: "sparkle", scale: 10, ttlMs: 50000 }), "pop:sparkle");
  assert.equal(t.inst("pop:sparkle").anchor, "head#side");
  assert.equal(t.inst("pop:sparkle").ttlMs, 10000);
  for (const [at, want] of [["head", "head#top"], ["side", "head#side"], ["laptop", "laptop#top"], ["palm_r", "palm_r"],
    ["nonsense", "head#top"], ["camera", "head#top"], ["bad name!", "head#top"], [42, "head#top"]]) {
    t.S.pop({ id: "question", at });
    assert.equal(t.inst("pop:question").anchor, want, String(at));
  }
  t.S.pop({ id: "question", at: ["midpoint", "palm_l", "palm_r"] });
  assert.deepEqual([...t.inst("pop:question").anchor], ["midpoint", "palm_l", "palm_r"]);
  delete t.anchors["laptop#top"];
  t.S.pop({ id: "agent_done", at: "laptop" });
  assert.equal(t.inst("pop:agent_done").anchor, "head#top");
  assert.equal(t.S.pop({ id: "nope" }), null);
  assert.equal(t.S.pop({}), null);
  assert.equal(t.S.pop(null), null);
  t.frames(1, 0.5);
  t.S.pop({ id: "sparkle" });
  const st = t.S.debugState();
  assert.equal(st.ids.filter(id => id === "pop:sparkle").length, 1);
  assert.ok(t.inst("pop:sparkle").ageMs < 1);
  assert.equal(t.inst("pop:sparkle").owner, "ttl");
  assert.ok(t.env.wakes >= 5);
});

test("pop touches only the renderer seam: no beat, pose, expression, or gaze access", async () => {
  const t = await setup();
  t.env.accessed.clear();
  t.S.pop({ id: "mail_new", at: "laptop" });
  t.S.pop({ id: "hearts" });
  t.frames(3);
  const allowed = new Set(["getThree", "getScene", "getPack", "anchorInto", "wake"]);
  for (const key of t.env.accessed) assert.ok(allowed.has(key), String(key));
});

test("perf: steady-state frames allocate nothing and spawns fetch nothing after the first load", async () => {
  const t = await setup();
  t.S.pop({ id: "sparkle" });
  t.S.pop({ id: "mail_sent" });
  t.S.spawn([sticker("s", "heart_big", { ttlMs: 10000 }), particle("mid", "hearts", { anchor: ["midpoint", "palm_l", "palm_r"], offset: [0, 0.1, 0], ttlMs: 10000 })], null);
  await settle();
  t.frames(3);
  for (const k of Object.keys(t.counts)) t.counts[k] = 0;
  t.frames(120, 0.008);
  assert.deepEqual(t.counts, Object.fromEntries(Object.keys(t.counts).map(k => [k, 0])));
  assert.equal(t.S.debugState().live, 4);
  const before = t.fetches.length;
  for (let i = 0; i < 10; i++) t.S.spawn(sticker("r" + (i % 3), "heart_big"), null);
  t.frames(30);
  assert.equal(t.fetches.length, before);
  assert.equal(before, 1);
  assert.equal(t.decoded.length, 1);
});

for (const next of [null, "B"]) {
  test("mixer arrival captures A before another state sets " + next, async () => {
    const t = await setup();
    t.env.owner = "A";
    t.S.fromMixer({ ...particle("early", "sparkle"), seq: 1 });
    assert.equal(t.inst("early").owner, "held");
    t.env.owner = next;
    t.frames(1);
    assert.equal(t.inst("early").fading, true);
    assert.equal(t.S.debugState().ownerDespawns, 1);
    t.frames(10);
    assert.equal(t.inst("early"), undefined);
  });
}
test("legacy arrival captures its intent before the next intent and first frame", async () => {
  const t = await setup();
  let intent = {};
  t.S.spawn(particle("early", "sparkle"), () => intent);
  intent = {};
  t.frames(1);
  assert.equal(t.inst("early").owner, "held");
  assert.equal(t.inst("early").fading, true);
  t.frames(10);
  assert.equal(t.inst("early"), undefined);
});


test("validated Group 1 mixer spawn without scale matches pop at 0.75; explicit scale stays authoritative", async () => {
  const { validateMixerState } = await import(pathToFileURL(path.join(__dirname, "../../frontend/src/companion-state-machine.ts")).href);
  const catalog = { clips: [], expressions: [], gestures: [], stickers: [] };
  const pack = { id: "synthetic", rev: "r1", manifest: { stickers: {} } };
  const omitted = validateMixerState({ spawns: [{ id: "cue", kind: "particle", assetId: "agent_spawn", anchor: "laptop#top", ttlMs: 1200, seq: 1 }] }, catalog);
  assert.ok(omitted.ok && omitted.state, JSON.stringify(omitted));
  assert.equal(omitted.state.spawns[0].scale, 0.75);
  const t = await setup({ pack });
  t.S.pop({ id: "agent_spawn" });
  t.S.fromMixer(omitted.state.spawns[0]);
  t.frames(1, 0.4);
  const sprites = t.sprites();
  assert.equal(sprites.length, 2);
  near(sprites[0].scale.y, sprites[1].scale.y);
  near(sprites[0].scale.y, 0.16 * 0.75);
  assert.deepEqual(sprites[0].position.toArray(), sprites[1].position.toArray());
  const explicit = validateMixerState({ spawns: [{ id: "loud", kind: "particle", assetId: "agent_spawn", anchor: "laptop#top", ttlMs: 1200, scale: 2, seq: 2 }] }, catalog);
  assert.ok(explicit.ok && explicit.state, JSON.stringify(explicit));
  assert.equal(explicit.state.spawns[0].scale, 2);
  t.S.fromMixer(explicit.state.spawns[0]);
  t.frames(1, 0.4);
  const after = t.sprites();
  assert.equal(after.length, 3);
  assert.ok(after.some(sprite => Math.abs(sprite.scale.y - 0.16 * 2) < 1e-6), after.map(sprite => sprite.scale.y).join(","));
  assert.ok(after.some(sprite => Math.abs(sprite.scale.y - 0.16 * 0.75) < 1e-6));
});
test("mixer cue without scale matches pop defaults", async () => {
  const t = await setup();
  t.S.pop({ id: "agent_spawn" });
  t.S.fromMixer({ id: "cue", kind: "particle", assetId: "agent_spawn", anchor: "laptop#top", ttlMs: 1200, seq: 1 });
  t.frames(1, 0.4);
  const sprites = t.sprites();
  near(sprites[0].scale.y, sprites[1].scale.y);
  assert.deepEqual(sprites[0].position.toArray(), sprites[1].position.toArray());
  t.frames(1, 1);
  assert.equal(t.inst("cue"), undefined);
  assert.equal(t.inst("pop:agent_spawn"), undefined);
});

test("lifecycle emits actual placed/released with mixer and replay seqs for replace, despawn and clear", async () => {
  const events = [];
  const t = await setup({ lifecycle: e => { events.push(e); if (e.key === "boom") throw new Error("observer failed"); } });
  const sig = e => [e.type, e.reason, e.key, e.seq, e.mixerSeq, e.instanceSeq];
  t.S.spawn([particle("a", "sparkle")], null);
  t.S.fromMixer({ ...particle("m", "hearts"), seq: 7 });
  t.S.spawn([particle("boom", "sweat")], null);
  assert.ok(t.inst("boom"), "a faulty lifecycle observer must not break placement");
  t.S.spawn([particle("a", "zzz")], null);
  assert.deepEqual(events.map(sig), [
    ["placed", "", "a", 1, null, 1],
    ["placed", "", "m", 7, 7, 2],
    ["placed", "", "boom", 3, null, 3],
    ["released", "replaced", "a", 1, null, 1],
    ["placed", "", "a", 4, null, 4],
  ]);
  t.S.spawn({ id: "m", action: "despawn" }, null);
  assert.equal(t.inst("m").fading, true, "explicit despawn fades before release");
  t.frames(10);
  assert.equal(t.inst("m"), undefined);
  assert.deepEqual(sig(events.at(-1)), ["released", "despawn", "m", 7, 7, 2]);
  t.S.clear("sm");
  t.frames(10);
  assert.deepEqual(events.filter(e => e.type === "released" && e.reason === "clear").map(e => e.key).sort(), ["a", "boom"]);
  t.S.spawn([particle("z", "sparkle")], null);
  t.S.clear("reset");
  assert.equal(t.S.debugState().live, 0, "reset clear drops instances at once");
  assert.deepEqual(sig(events.at(-1)), ["released", "reset", "z", 5, null, 5]);
});

test("lifecycle reports TTL expiry, owner-change release and cap eviction", async () => {
  const events = [];
  const t = await setup({ lifecycle: e => events.push(e) });
  const released = key => events.filter(e => e.type === "released" && e.key === key).map(e => e.reason);
  t.S.spawn([particle("ttl", "sparkle", { ttlMs: 100 })], null);
  t.frames(7);
  assert.deepEqual(released("ttl"), ["expired"], "TTL expiry is an actual renderer release");
  t.env.owner = "A";
  t.S.fromMixer({ ...particle("owned", "hearts"), seq: 3 });
  t.frames(1);
  assert.equal(t.inst("owned").owner, "held");
  assert.equal(events.find(e => e.key === "owned" && e.type === "placed").mixerSeq, 3);
  t.env.owner = "B";
  t.frames(1);
  assert.equal(t.inst("owned").fading, true, "owner change starts the release fade");
  t.frames(10);
  assert.deepEqual(released("owned"), ["owner"], "owner change releases with reason owner");
  for (let i = 1; i <= 5; i++) t.S.spawn(particle("p" + i, "sparkle"), null);
  assert.deepEqual(released("p1"), ["evicted"], "cap overflow evicts the oldest preset");
  assert.equal(t.inst("p1"), undefined);
  assert.ok(t.inst("p5"));
  assert.equal(t.S.debugState().evictions, 1);
});

test("suspension prevents rAF ageing while forced frames age spawns explicitly", async () => {
  const t = await setup();
  t.S.spawn([particle("s", "sparkle", { ttlMs: 10000 })], null);
  t.frames(2);
  const before = t.inst("s").ageMs;
  assert.ok(before > 0);
  t.S.setSuspended(true);
  t.frames(10, 0.1);
  assert.equal(t.inst("s").ageMs, before, "suspended frame() never ages instances");
  t.S.frame(0.5, true);
  assert.ok(Math.abs(t.inst("s").ageMs - (before + 500)) < 1.5, "forced frame ages by the explicit dt");
  t.S.setSuspended(false);
  t.frames(1, 0.1);
  assert.ok(t.inst("s").ageMs > before + 500, "unsuspended frame() ages again");
});

test("spawn readiness with a signal awaits in-flight sticker loads and aborts to the current classification", async () => {
  const t = await setup();
  const cls = r => ({ ready: [...r.ready], pending: [...r.pending], failed: [...r.failed] });
  t.S.spawn([sticker("s", "heart_big")], null);
  const aborted = new AbortController();
  aborted.abort();
  assert.deepEqual(cls(await t.S.ready({ signal: aborted.signal })),
    { ready: [], pending: ["heart_big"], failed: [] }, "pre-aborted signal returns the still-loading classification");
  assert.deepEqual(cls(await t.S.ready({ signal: new AbortController().signal })),
    { ready: ["heart_big"], pending: [], failed: [] }, "signal-guarded readiness resolves once the texture lands");
  assert.equal(t.fetches.length, 1, "readiness never starts a second load");
  assert.deepEqual(cls(await t.S.ready({ signal: new AbortController().signal })),
    { ready: ["heart_big"], pending: [], failed: [] }, "ready stickers classify immediately on later calls");
});

test("spawn readiness without a signal awaits in-flight sticker loads instead of returning prematurely", async () => {
  const t = await setup();
  const cls = r => ({ ready: [...r.ready], pending: [...r.pending], failed: [...r.failed] });
  t.S.spawn([sticker("s", "heart_big")], null);
  assert.deepEqual(cls(await t.S.ready()),
    { ready: ["heart_big"], pending: [], failed: [] }, "no-signal readiness waits for the load (no resolved-noop racer) and the sticker lands");
  assert.deepEqual(cls(await t.S.ready({ timeoutMs: 10000 })),
    { ready: ["heart_big"], pending: [], failed: [] }, "no-signal readiness with an explicit timeout also classifies the landed sticker");
});
