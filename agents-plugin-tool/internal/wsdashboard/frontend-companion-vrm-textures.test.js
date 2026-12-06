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

test("document.createElement('canvas') fallback assigns target width and height when OffscreenCanvas is undefined", () => {
  const draws = [];
  const created = [];
  const document = {
    createElement(tag) {
      assert.equal(tag, "canvas");
      // Browser default unsized canvas is 300x150.
      const el = {
        width: 300, height: 150,
        getContext(k) {
          if (k !== "2d") return null;
          const ctx = { drawImage: (...args) => draws.push({ canvas: el, args }) };
          return new Proxy(ctx, { set(t, p, v) { t[p] = v; return true; } });
        }
      };
      created.push(el);
      return el;
    }
  };
  const T = load({ OffscreenCanvas: undefined, document });
  const img = bitmap(2048, 1024);
  const t = tex(img);
  assert.equal(T.downscaleVrmTextures(scene({ map: t })), 1);
  assert.equal(created.length, 1);
  assert.equal(t.image, created[0]);
  assert.equal(created[0].width, 1024);
  assert.equal(created[0].height, 512);
  assert.equal(draws.length, 1);
  assert.deepEqual(draws[0].args, [img, 0, 0, 1024, 512]);
  assert.equal(img.closed, 1);
});

test("alpha-cutout/blended textures bleed neighbor RGB into alpha-0 texels and return straight ImageData", () => {
  const tw = 1024, th = 1024;
  const buf = new Uint8ClampedArray(tw * th * 4);
  // Seed a hair strand pixel at (2, 1) with warm brown RGB, while alpha-0 pixels start at (0,0,0,0).
  const seed = (1 * tw + 2) * 4;
  buf[seed] = 180; buf[seed + 1] = 110; buf[seed + 2] = 75; buf[seed + 3] = 255;
  class AlphaCanvas {
    constructor(w, h) { this.width = w; this.height = h; }
    getContext(k) {
      if (k !== "2d") return null;
      return {
        drawImage() {},
        getImageData: (x, y, w, h) => ({ width: w, height: h, data: buf })
      };
    }
  }
  const T = load({ OffscreenCanvas: AlphaCanvas });
  const img = bitmap(2048, 2048);
  const t = tex(img);
  assert.equal(T.downscaleVrmTextures(scene({ map: t })), 1);
  assert.equal(t.image.data, buf);
  assert.equal(t.image.width, tw);
  assert.equal(t.image.height, th);
  // Alpha-0 neighbors receive the opaque pixel's RGB while keeping alpha = 0.
  for (const idx of [0, (1 * tw + 1) * 4, (1 * tw + 3) * 4, (2 * tw + 2) * 4]) {
    assert.deepEqual([buf[idx], buf[idx + 1], buf[idx + 2], buf[idx + 3]], [180, 110, 75, 0]);
  }
  // Opaque pixel stays untouched.
  assert.deepEqual([buf[seed], buf[seed + 1], buf[seed + 2], buf[seed + 3]], [180, 110, 75, 255]);
  assert.equal(img.closed, 1);
});

// Runs bleedZeroAlphaRgb through downscaleVrmTextures on a 1024x1024 straight-
// alpha buffer and returns the mutated buffer.
function bleedBuffer(setup) {
  const tw = 1024, th = 1024;
  const buf = new Uint8ClampedArray(tw * th * 4);
  const put = (x, y, r, g, b, a) => { const i = (y * tw + x) * 4; buf.set([r, g, b, a], i); };
  setup(put);
  class AlphaCanvas {
    constructor(w, h) { this.width = w; this.height = h; }
    getContext(k) {
      if (k !== "2d") return null;
      return { drawImage() {}, getImageData: (x, y, w, h) => ({ width: w, height: h, data: buf }) };
    }
  }
  const T = load({ OffscreenCanvas: AlphaCanvas });
  const t = tex(bitmap(2048, 2048));
  assert.equal(T.downscaleVrmTextures(scene({ map: t })), 1);
  assert.equal(t.image.data, buf, "bleed path returns the straight ImageData");
  return (x, y) => { const i = (y * tw + x) * 4; return [buf[i], buf[i + 1], buf[i + 2], buf[i + 3]]; };
}

test("multi-seed nearest source: alpha-0 texel takes RGB from the nearer alpha>=16 seed, not a farther one", () => {
  const at = bleedBuffer(put => {
    put(0, 0, 200, 0, 0, 255);   // red seed, far from the probes at x=7
    put(9, 0, 0, 0, 200, 255);   // blue seed, nearer to x=7
    put(2, 0, 0, 0, 0, 0);       // probe nearer the red seed (distance 2 vs 7)
    put(7, 0, 0, 0, 0, 0);       // probe nearer the blue seed (distance 2 vs 7)
  });
  assert.deepEqual(at(2, 0), [200, 0, 0, 0], "nearer red seed wins for x=2");
  assert.deepEqual(at(7, 0), [0, 0, 200, 0], "nearer blue seed wins for x=7");
  assert.deepEqual(at(0, 0), [200, 0, 0, 255], "seed pixels are untouched");
});

test("multi-seed nearest source: alpha=5 texel is not a seed when an alpha>=16 seed exists", () => {
  const at = bleedBuffer(put => {
    put(30, 0, 255, 0, 255, 5);      // low-alpha texel nearer to the probe (distance 1)
    put(33, 0, 0, 255, 255, 255);    // strong seed (distance 2)
    put(31, 0, 0, 0, 0, 0);          // probe
  });
  assert.deepEqual(at(31, 0), [0, 255, 255, 0], "probe takes the alpha>=16 seed, not the alpha=5 texel");
  assert.equal(at(30, 0)[3], 5, "low-alpha texel keeps its alpha");
});

test("multi-seed fallback: when every visible texel is alpha<16, alpha>0 texels still seed alpha-0 texels", () => {
  const at = bleedBuffer(put => {
    put(0, 0, 90, 40, 20, 5);
    put(1, 0, 0, 0, 0, 0);
  });
  assert.deepEqual(at(1, 0), [90, 40, 20, 0]);
  assert.equal(at(0, 0)[3], 5, "alpha stays unchanged");
});

test("fully opaque textures keep canvas directly without returning ImageData", () => {
  const tw = 1024, th = 1024;
  const buf = new Uint8ClampedArray(tw * th * 4);
  for (let i = 0; i < buf.length; i += 4) { buf[i] = 200; buf[i + 1] = 150; buf[i + 2] = 120; buf[i + 3] = 255; }
  let created = null;
  class OpaqueCanvas {
    constructor(w, h) { this.width = w; this.height = h; created = this; }
    getContext() {
      return {
        drawImage() {},
        getImageData: (x, y, w, h) => ({ width: w, height: h, data: buf })
      };
    }
  }
  const T = load({ OffscreenCanvas: OpaqueCanvas });
  const t = tex(bitmap(2048, 2048));
  assert.equal(T.downscaleVrmTextures(scene({ map: t })), 1);
  assert.equal(t.image, created);
  assert.equal(t.image.width, tw);
  assert.equal(t.image.height, th);
});


test("async reduction yields per source image, reuses aliases, and cancels before the next image", async () => {
  const e = env(), turns = [], T = load({ ...e, setTimeout: fn => turns.push(fn) });
  const img = bitmap(2048, 2048), next = bitmap(2048, 2048);
  const a = tex(img), alias = tex(img), b = tex(next);
  let stale = false;
  const pending = T.reduceVrmTextures(scene({ map: a, normalMap: alias }, { map: b }), { isStale: () => stale });
  assert.equal(e.draws.length, 0);
  turns.shift()();
  await Promise.resolve();
  assert.equal(e.draws.length, 1);
  assert.equal(a.image, alias.image);
  assert.equal(img.closed, 1);
  stale = true;
  turns.shift()();
  assert.equal(await pending, 1);
  assert.equal(b.image, next);
  assert.equal(next.closed, 0);
});
