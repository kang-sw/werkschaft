// VRM texture VRAM pass: >1024px downscale before GPU upload.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function load(globals = {}) {
  const ctx = vm.createContext({ window: { WsCompanion: {} }, ...globals });
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-vrm-textures.js"), "utf8"), ctx);
  return ctx.window.WsCompanion.vrmTextures;
}

function env({ withCtx = true } = {}) {
  const draws = [];
  class FakeCanvas {
    constructor(w, h) { this.width = w; this.height = h; }
    getContext(k) {
      if (!withCtx || k !== "2d") return null;
      const c = { drawImage: (...a) => draws.push({ canvas: this, args: a }) };
      return new Proxy(c, { set(t, p, v) { t[p] = v; return true; } });
    }
  }
  return { draws, OffscreenCanvas: FakeCanvas };
}

function bitmap(width, height) {
  const b = { width, height, closed: 0, close() { this.closed++; } };
  return b;
}
function tex(image, extra = {}) { return { isTexture: true, image, needsUpdate: false, ...extra }; }
function scene(...mats) {
  const objs = mats.map(m => ({ material: m }));
  return { traverse(fn) { objs.forEach(fn); } };
}

test("proportional downscale preserves aspect ratio", () => {
  const e = env(), T = load(e);
  const a = tex(bitmap(4096, 2048)), b = tex(bitmap(2048, 2048));
  assert.equal(T.downscaleVrmTextures(scene({ map: a }, { map: b })), 2);
  assert.deepEqual([a.image.width, a.image.height], [1024, 512]);
  assert.deepEqual([b.image.width, b.image.height], [1024, 1024]);
  assert.equal(a.needsUpdate && b.needsUpdate, true);
});

test("<=1024px untouched and not closed", () => {
  const e = env(), T = load(e);
  const i1 = bitmap(1024, 1024), i2 = bitmap(512, 1024);
  const t1 = tex(i1), t2 = tex(i2);
  assert.equal(T.downscaleVrmTextures(scene({ map: t1, normalMap: t2 })), 0);
  assert.equal(t1.image, i1); assert.equal(t2.image, i2);
  assert.equal(i1.closed + i2.closed, 0);
  assert.equal(t1.needsUpdate, false);
  assert.equal(e.draws.length, 0);
});

test("shared bitmap drawn once, both textures reuse canvas, source closed once", () => {
  const e = env(), T = load(e);
  const img = bitmap(2048, 1024);
  const t1 = tex(img), t2 = tex(img);
  // material array + uniforms path
  const mat = { uniforms: { u: { value: t2 } } };
  T.downscaleVrmTextures(scene([{ map: t1 }, mat]));
  assert.equal(e.draws.length, 1);
  assert.deepEqual(e.draws[0].args.slice(1), [0, 0, 1024, 512]);
  assert.equal(t1.image, t2.image);
  assert.notEqual(t1.image, img);
  assert.equal(t1.needsUpdate && t2.needsUpdate, true);
  assert.equal(img.closed, 1);
});

test("compressed, data, video, cube, render-target textures are skipped", () => {
  const e = env(), T = load(e);
  const flags = ["isCompressedTexture", "isDataTexture", "isVideoTexture", "isCubeTexture", "isData3DTexture", "isRenderTargetTexture"];
  const imgs = flags.map(() => bitmap(4096, 4096));
  const texs = flags.map((f, i) => tex(imgs[i], { [f]: true }));
  const mat = {}; texs.forEach((t, i) => { mat["k" + i] = t; });
  assert.equal(T.downscaleVrmTextures(scene(mat)), 0);
  texs.forEach((t, i) => { assert.equal(t.image, imgs[i]); assert.equal(imgs[i].closed, 0); });
});

test("no canvas or 2D context is a safe no-op", () => {
  for (const T of [load({}), load(env({ withCtx: false }))]) {
    const img = bitmap(4096, 4096), t = tex(img);
    assert.equal(T.downscaleVrmTextures(scene({ map: t })), 0);
    assert.equal(t.image, img); assert.equal(img.closed, 0); assert.equal(t.needsUpdate, false);
  }
});

test("images without numeric size and null scenes are ignored", () => {
  const T = load(env());
  const t = tex({ width: "big", height: 4096 });
  assert.doesNotThrow(() => T.downscaleVrmTextures(scene({ map: t }, null)));
  assert.doesNotThrow(() => T.downscaleVrmTextures(null));
  assert.equal(T.MAX_TEXTURE_DIM, 1024);
});

test("VRM 1.0 meta.thumbnailImage shared with a mesh texture is downscaled but not closed", () => {
  const e = env(), T = load(e);
  const thumb = bitmap(4096, 4096), other = bitmap(2048, 2048);
  const meshThumb = tex(thumb), meshOther = tex(other);
  const vrm = { meta: { metaVersion: "1", thumbnailImage: thumb } };
  assert.equal(T.downscaleVrmTextures(scene({ map: meshThumb }, { map: meshOther }), { vrm }), 2);
  assert.notEqual(meshThumb.image, thumb);
  assert.deepEqual([meshThumb.image.width, meshThumb.image.height], [1024, 1024]);
  assert.equal(meshThumb.needsUpdate, true);
  assert.equal(thumb.closed, 0);
  assert.equal(vrm.meta.thumbnailImage, thumb);
  assert.notEqual(meshOther.image, other);
  assert.equal(other.closed, 1);
});

test("VRM 0.x meta.texture.image shared with a mesh texture is downscaled but not closed", () => {
  const e = env(), T = load(e);
  const metaImg = bitmap(4096, 2048), other = bitmap(2048, 2048);
  const meshMeta = tex(metaImg), meshOther = tex(other);
  const vrm = { meta: { metaVersion: "0", texture: { image: metaImg } } };
  assert.equal(T.downscaleVrmTextures(scene({ map: meshMeta }, { map: meshOther }), { vrm }), 2);
  assert.deepEqual([meshMeta.image.width, meshMeta.image.height], [1024, 512]);
  assert.equal(meshMeta.needsUpdate, true);
  assert.equal(metaImg.closed, 0);
  assert.equal(other.closed, 1);
});

test("preserveImages keeps caller-owned bitmaps open and ignores null entries", () => {
  const e = env(), T = load(e);
  const kept = bitmap(4096, 4096), dropped = bitmap(4096, 4096);
  const keptTex = tex(kept), droppedTex = tex(dropped);
  assert.equal(T.downscaleVrmTextures(scene({ map: keptTex }, { map: droppedTex }), { preserveImages: new Set([kept, null]) }), 2);
  assert.equal(keptTex.needsUpdate && droppedTex.needsUpdate, true);
  assert.equal(kept.closed, 0);
  assert.equal(dropped.closed, 1);
});
