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
    if (typeof document !== "undefined" && document.createElement) return document.createElement("canvas");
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

  function resizeImage(src) {
    const w = src.width, h = src.height;
    const scale = MAX_TEXTURE_DIM / Math.max(w, h);
    const tw = Math.max(1, Math.round(w * scale));
    const th = Math.max(1, Math.round(h * scale));
    const canvas = makeCanvas(tw, th);
    const ctx = canvas && typeof canvas.getContext === "function" ? canvas.getContext("2d") : null;
    if (!ctx) return null;
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(src, 0, 0, tw, th);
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

  C.vrmTextures = { MAX_TEXTURE_DIM, downscaleVrmTextures };
})(window.WsCompanion);
