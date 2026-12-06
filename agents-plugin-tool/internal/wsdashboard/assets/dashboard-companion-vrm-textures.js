(function (C) {
  "use strict";

  // ============================================================================
  // VRM texture VRAM pass: downscale decoded images above MAX_TEXTURE_DIM
  // ============================================================================
  // Runs once per parsed VRM, before GPU upload. Textures keep their identity
  // (UV transform, colorSpace, wrap, filters, anisotropy); only `.image` swaps
  // to a smaller canvas. Source ImageBitmaps are closed once after every
  // referencing texture moved off them, except images listed in `preserve`.
  // Any missing canvas/2D support no-ops.
  const MAX_TEXTURE_DIM = 1024;

  function makeCanvas(w, h) {
    if (typeof OffscreenCanvas === "function") return new OffscreenCanvas(w, h);
    if (typeof document !== "undefined" && document.createElement) {
      const c = document.createElement("canvas");
      c.width = w;
      c.height = h;
      return c;
    }
    return null;
  }

  function isScalable(tex) {
    if (!tex || !tex.isTexture || !tex.image) return false;
    if (tex.isCompressedTexture || tex.isDataTexture || tex.isVideoTexture) return false;
    if (tex.isCubeTexture || tex.isData3DTexture || tex.isRenderTargetTexture) return false;
    const { width: w, height: h } = tex.image;
    if (!(typeof w === "number" && w > 0 && typeof h === "number" && h > 0)) return false;
    return Math.max(w, h) > MAX_TEXTURE_DIM;
  }

  function collectTextures(scene) {
    const out = new Set();
    const addFrom = bag => {
      if (!bag || typeof bag !== "object") return;
      for (const key of Object.keys(bag)) {
        const v = bag[key];
        if (v && v.isTexture) out.add(v);
      }
    };
    scene?.traverse?.(obj => {
      const mats = Array.isArray(obj.material) ? obj.material : [obj.material];
      for (const mat of mats) {
        if (!mat || typeof mat !== "object") continue;
        addFrom(mat);
        if (mat.uniforms && typeof mat.uniforms === "object") {
          for (const key of Object.keys(mat.uniforms)) {
            const v = mat.uniforms[key]?.value;
            if (v && v.isTexture) out.add(v);
          }
        }
      }
    });
    return out;
  }

  // 2D canvas drawImage premultiplies RGB by alpha and zeroes RGB on alpha-0
  // texels. When WebGL uploads with premultiplyAlpha=false and generates mipmaps
  // or bilinear-samples across alpha-cutout/blended edges, (0,0,0,0) bleeds
  // dark fringes. When an image has both alpha=0 and visible alpha pixels, read
  // the straight-alpha ImageData and bleed the nearest seed RGB into the other
  // texels (leaving alpha unchanged). Seeds are alpha >= STRONG_ALPHA texels
  // whenever one exists: alpha 1..15 is heavily quantized, so its unpremultiplied
  // RGB is noise and must not fill alpha-0 texels. Those low-alpha texels are
  // refilled from the nearest strong seed too. With no strong texel, any alpha>0
  // texel seeds. Returning ImageData keeps straight RGB intact because writing
  // back to a 2D canvas would re-zero alpha-0 texels.
  const STRONG_ALPHA = 16;
  function bleedZeroAlphaRgb(imgData, w, h) {
    const data = imgData?.data;
    if (!data || data.length !== w * h * 4) return false;
    const n = w * h;
    let hasZero = false, hasVisible = false, hasStrong = false;
    for (let i = 3; i < data.length; i += 4) {
      const a = data[i];
      if (a === 0) hasZero = true;
      else {
        hasVisible = true;
        if (a >= STRONG_ALPHA) hasStrong = true;
      }
    }
    if (!hasZero || !hasVisible) return false;

    const seedMin = hasStrong ? STRONG_ALPHA : 1;
    const dist = new Uint16Array(n);
    const INF = 0xffff;
    for (let i = 0; i < n; i++) dist[i] = data[i * 4 + 3] >= seedMin ? 0 : INF;

    const copyRgb = (dstIdx, srcIdx) => {
      const d = dstIdx * 4, s = srcIdx * 4;
      data[d] = data[s];
      data[d + 1] = data[s + 1];
      data[d + 2] = data[s + 2];
    };

    for (let y = 0; y < h; y++) {
      const row = y * w;
      for (let x = 0; x < w; x++) {
        const i = row + x;
        if (dist[i] === 0) continue;
        if (x > 0 && dist[i - 1] + 1 < dist[i]) { dist[i] = dist[i - 1] + 1; copyRgb(i, i - 1); }
        if (y > 0 && dist[i - w] + 1 < dist[i]) { dist[i] = dist[i - w] + 1; copyRgb(i, i - w); }
      }
    }
    for (let y = h - 1; y >= 0; y--) {
      const row = y * w;
      for (let x = w - 1; x >= 0; x--) {
        const i = row + x;
        if (dist[i] === 0) continue;
        if (x + 1 < w && dist[i + 1] + 1 < dist[i]) { dist[i] = dist[i + 1] + 1; copyRgb(i, i + 1); }
        if (y + 1 < h && dist[i + w] + 1 < dist[i]) { dist[i] = dist[i + w] + 1; copyRgb(i, i + w); }
      }
    }
    return true;
  }

  function resizeImage(src) {
    const w = src.width, h = src.height;
    const scale = MAX_TEXTURE_DIM / Math.max(w, h);
    const tw = Math.max(1, Math.round(w * scale));
    const th = Math.max(1, Math.round(h * scale));
    const canvas = makeCanvas(tw, th);
    const ctx = canvas && typeof canvas.getContext === "function"
      ? canvas.getContext("2d", { willReadFrequently: true })
      : null;
    if (!ctx) return null;
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(src, 0, 0, tw, th);
    if (typeof ctx.getImageData === "function") {
      try {
        const imgData = ctx.getImageData(0, 0, tw, th);
        if (bleedZeroAlphaRgb(imgData, tw, th)) {
          canvas.width = 0;
          canvas.height = 0;
          return imgData;
        }
      } catch (_) { /* tainted or stub canvas: fall back to canvas */ }
    }
    return canvas;
  }

  // Images referenced outside `scene` must never be closed: closing one would
  // detach that external texture. VRM 1.0 keeps `meta.thumbnailImage`; VRM 0.x
  // keeps `meta.texture.image`. Callers may also pass extra images explicitly.
  function collectPreserved(opts) {
    const out = new Set();
    const add = img => { if (img) out.add(img); };
    const extra = opts?.preserveImages;
    if (extra && typeof extra[Symbol.iterator] === "function") {
      for (const img of extra) add(img);
    }
    const meta = opts?.vrm?.meta;
    if (meta) {
      add(meta.thumbnailImage);
      add(meta.texture?.image);
    }
    return out;
  }

  // Returns the number of unique source images downscaled.
  // opts (optional): { vrm, preserveImages } - see collectPreserved.
  function downscaleVrmTextures(scene, opts) {
    const resized = new Map(); // old image -> canvas
    const failed = new Set();
    const preserve = collectPreserved(opts);
    try {
      for (const tex of collectTextures(scene)) {
        if (!isScalable(tex)) continue;
        const old = tex.image;
        if (failed.has(old)) continue;
        let canvas = resized.get(old);
        if (!canvas) {
          try { canvas = resizeImage(old); } catch (_) { canvas = null; }
          if (!canvas) { failed.add(old); continue; }
          resized.set(old, canvas);
        }
        tex.image = canvas;
        tex.needsUpdate = true;
      }
    } catch (_) { /* best effort: never block the avatar load */ }
    for (const old of resized.keys()) {
      // Mesh textures already point at the canvas, so VRAM still shrinks;
      // a preserved bitmap is external (e.g. VRM meta thumbnail) and stays open.
      if (preserve.has(old)) continue;
      try { if (typeof old.close === "function") old.close(); } catch (_) { /* ignore */ }
    }
    return resized.size;
  }

  // Group aliases before yielding: no live texture may reference a closed bitmap.
  async function reduceVrmTextures(scene, opts = {}) {
    const groups = new Map();
    for (const tex of collectTextures(scene)) {
      if (!isScalable(tex)) continue;
      if (!groups.has(tex.image)) groups.set(tex.image, []);
      groups.get(tex.image).push(tex);
    }
    let count = 0;
    for (const textures of groups.values()) {
      await new Promise(resolve => setTimeout(resolve, 0));
      if (opts.isStale?.()) return count;
      count += downscaleVrmTextures({ traverse(fn) { fn({ material: textures.map(map => ({ map })) }); } }, opts);
    }
    return count;
  }

  C.vrmTextures = { MAX_TEXTURE_DIM, downscaleVrmTextures, reduceVrmTextures };
})(window.WsCompanion);
