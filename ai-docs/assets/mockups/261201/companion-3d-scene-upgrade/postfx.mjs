// High-Spec Makoto Shinkai Post-Processing Pipeline (Pure Three.js WebGL2, Zero Allocations)
// HDR Linear RT + Multi-Pass Dual-Filter Soft Bloom + Screen-Space Sun Corona/Anamorphic Flare
// + Dynamic Shinkai vs Photoreal Filmic Color Grading.

import { THREE } from "./companion-vrm-runtime.mjs";

const FULLSCREEN_VERT = /* glsl */ `
  varying vec2 vUv;
  void main() {
    vUv = uv;
    gl_Position = vec4(position.xy, 0.0, 1.0);
  }
`;

// 1. Bright-Pass Extraction with Soft Quadratic Knee + Warm/Sky Halation Bias
const BRIGHT_FRAG = /* glsl */ `
  precision highp float;
  uniform sampler2D tDiffuse;
  uniform float uThreshold;
  uniform float uKnee;
  uniform float uStyleBalance;
  varying vec2 vUv;

  void main() {
    vec3 col = texture2D(tDiffuse, vUv).rgb;
    // Clamp extreme specular fireflies cleanly so bloom never flashes
    col = min(col, vec3(12.0));
    float luma = dot(col, vec3(0.2126, 0.7152, 0.0722));
    float soft = clamp(luma - uThreshold + uKnee, 0.0, 2.0 * uKnee);
    soft = (soft * soft) / (4.0 * uKnee + 1e-4);
    float contrib = max(soft, luma - uThreshold) / max(luma, 1e-4);
    vec3 bright = col * max(contrib, 0.0);
    // Shinkai anime films have luminous dreamy sky/highlight bleed
    float chromaBoost = mix(1.0, 1.18, uStyleBalance);
    gl_FragColor = vec4(bright * chromaBoost, 1.0);
  }
`;

// 2. Kawase / Tent 5-Tap Downsample Blur (Firefly-Resistant)
const DOWNSAMPLE_FRAG = /* glsl */ `
  precision highp float;
  uniform sampler2D tDiffuse;
  uniform vec2 uTexel;
  varying vec2 vUv;

  void main() {
    vec2 h = uTexel * 0.5;
    vec2 o = uTexel * 1.5;
    vec3 c0 = texture2D(tDiffuse, vUv).rgb * 0.25;
    vec3 c1 = texture2D(tDiffuse, vUv + vec2(-h.x, -h.y)).rgb * 0.125;
    vec3 c2 = texture2D(tDiffuse, vUv + vec2( h.x, -h.y)).rgb * 0.125;
    vec3 c3 = texture2D(tDiffuse, vUv + vec2(-h.x,  h.y)).rgb * 0.125;
    vec3 c4 = texture2D(tDiffuse, vUv + vec2( h.x,  h.y)).rgb * 0.125;
    vec3 c5 = texture2D(tDiffuse, vUv + vec2(-o.x,  0.0)).rgb * 0.0625;
    vec3 c6 = texture2D(tDiffuse, vUv + vec2( o.x,  0.0)).rgb * 0.0625;
    vec3 c7 = texture2D(tDiffuse, vUv + vec2( 0.0, -o.y)).rgb * 0.0625;
    vec3 c8 = texture2D(tDiffuse, vUv + vec2( 0.0,  o.y)).rgb * 0.0625;
    gl_FragColor = vec4(c0 + c1 + c2 + c3 + c4 + c5 + c6 + c7 + c8, 1.0);
  }
`;

// 3. Progressive 9-Tap Tent Upsample + Additive Combine
const UPSAMPLE_FRAG = /* glsl */ `
  precision highp float;
  uniform sampler2D tLow;
  uniform sampler2D tHigh;
  uniform vec2 uTexel;
  uniform float uBlend;
  varying vec2 vUv;

  void main() {
    vec2 d = uTexel * 1.15;
    vec3 up =
      texture2D(tLow, vUv + vec2(-d.x, -d.y)).rgb * 1.0 +
      texture2D(tLow, vUv + vec2( 0.0, -d.y)).rgb * 2.0 +
      texture2D(tLow, vUv + vec2( d.x, -d.y)).rgb * 1.0 +
      texture2D(tLow, vUv + vec2(-d.x,  0.0)).rgb * 2.0 +
      texture2D(tLow, vUv).rgb                    * 4.0 +
      texture2D(tLow, vUv + vec2( d.x,  0.0)).rgb * 2.0 +
      texture2D(tLow, vUv + vec2(-d.x,  d.y)).rgb * 1.0 +
      texture2D(tLow, vUv + vec2( 0.0,  d.y)).rgb * 2.0 +
      texture2D(tLow, vUv + vec2( d.x,  d.y)).rgb * 1.0;
    up *= (1.0 / 16.0);
    vec3 hi = texture2D(tHigh, vUv).rgb;
    gl_FragColor = vec4(hi + up * uBlend, 1.0);
  }
`;

// 4. Final Shinkai Theatrical Filmic Composite Pass
const COMPOSITE_FRAG = /* glsl */ `
  precision highp float;
  uniform sampler2D tScene;
  uniform sampler2D tBloom;
  uniform vec2 uResolution;
  uniform vec2 uSunScreen;
  uniform float uSunVisibility;
  uniform vec3 uSunFlareColor;
  uniform vec3 uShadowTint;
  uniform vec3 uHighlightTint;
  uniform float uBloomStrength;
  uniform float uStyleBalance;   // 0 = Photoreal, 1 = Pure Makoto Shinkai Anime
  uniform float uExposure;
  uniform float uVignette;
  uniform float uTime;
  varying vec2 vUv;

  // AgX-inspired smooth highlight rolloff (preserves luminous anime skies & snow!)
  vec3 filmicToneMap(vec3 x) {
    vec3 a = x * (x + 0.0245786) - 0.000090537;
    vec3 b = x * (0.983729 * x + 0.4329510) + 0.238081;
    vec3 mapped = max(a / b, 0.0);
    // Preserve gentle highlight shoulder without muddy greys
    return pow(mapped, vec3(1.0 / 2.2));
  }

  vec3 acesToneMap(vec3 x) {
    const float a = 2.51;
    const float b = 0.03;
    const float c = 2.43;
    const float d = 0.59;
    const float e = 0.14;
    return clamp((x * (a * x + b)) / (x * (c * x + d) + e), 0.0, 1.0);
  }

  // Screen-space Shinkai Solar Halo + Anamorphic Horizontal Lens Streak + Subtle Ghost Rings
  vec3 computeSunFlare(vec2 uv, vec2 sunUv, float vis, float aspect) {
    if (vis <= 0.001) return vec3(0.0);
    vec2 delta = uv - sunUv;
    vec2 aspDelta = vec2(delta.x * aspect, delta.y);
    float dist = length(aspDelta);

    // Soft radiant solar corona
    float corona = exp(-dist * 3.2) * 0.48 + exp(-dist * 11.5) * 0.36;

    // Signature Makoto Shinkai subtle anamorphic horizontal lens streak
    float streakX = exp(-abs(delta.x) * 2.4);
    float streakY = exp(-abs(delta.y) * 34.0);
    float streakWide = exp(-abs(delta.y) * 9.0) * exp(-abs(delta.x) * 1.4) * 0.22;
    float anamorphic = streakX * streakY * 0.55 + streakWide;

    // Gentle chromatic lens ghost discs opposite the sun through screen center
    vec2 axis = vec2(0.5) - sunUv;
    vec2 g1 = uv - (vec2(0.5) + axis * 0.52);
    vec2 g2 = uv - (vec2(0.5) + axis * 1.08);
    float d1 = length(vec2(g1.x * aspect, g1.y));
    float d2 = length(vec2(g2.x * aspect, g2.y));
    float ring1 = smoothstep(0.075, 0.048, abs(d1 - 0.055)) * 0.055;
    float disc2 = smoothstep(0.09, 0.0, d2) * 0.065;

    vec3 streakCol = mix(uSunFlareColor, vec3(0.62, 0.85, 1.0), 0.35);
    vec3 ghostCol = vec3(1.0, 0.66, 0.82) * ring1 + vec3(0.55, 0.90, 1.0) * disc2;
    return (uSunFlareColor * corona + streakCol * anamorphic + ghostCol) * vis;
  }

  float hash12(vec2 p) {
    vec3 p3 = fract(vec3(p.xyx) * 0.1031);
    p3 += dot(p3, p3.yzx + 33.33);
    return fract((p3.x + p3.y) * p3.z);
  }

  void main() {
    vec2 texel = 1.0 / max(uResolution, vec2(1.0));
    vec3 sceneCol = texture2D(tScene, vUv).rgb;
    vec3 bloomCol = texture2D(tBloom, vUv).rgb;

    // Subtle midtone crisp micro-contrast (Shinkai architectural & mountain line clarity)
    vec3 blurN = (
      texture2D(tScene, vUv + vec2( texel.x, 0.0)).rgb +
      texture2D(tScene, vUv - vec2( texel.x, 0.0)).rgb +
      texture2D(tScene, vUv + vec2(0.0,  texel.y)).rgb +
      texture2D(tScene, vUv - vec2(0.0,  texel.y)).rgb
    ) * 0.25;
    float sharpAmt = mix(0.08, 0.22, uStyleBalance);
    sceneCol = max(sceneCol + (sceneCol - blurN) * sharpAmt, vec3(0.0));

    // Combine HDR scene + dreamy bloom
    float bloomAmt = uBloomStrength * mix(0.32, 0.72, uStyleBalance);
    vec3 hdr = sceneCol + bloomCol * bloomAmt;

    // Add screen-space sun corona + anamorphic flare
    float aspect = uResolution.x / max(uResolution.y, 1.0);
    float flareScale = mix(0.38, 1.0, uStyleBalance) * (0.45 + 0.55 * uBloomStrength);
    hdr += computeSunFlare(vUv, uSunScreen, uSunVisibility, aspect) * flareScale;

    // Exposure + smooth hybrid tone mapping
    hdr *= uExposure;
    vec3 ldrPhoto = pow(acesToneMap(hdr), vec3(1.0 / 2.2));
    vec3 ldrAnime = filmicToneMap(hdr * 1.06);
    vec3 col = mix(ldrPhoto, ldrAnime, uStyleBalance);

    // Shinkai Makoto Color Grading: split-tone shadows (cobalt/violet) + warm sunlit highlights
    float luma = dot(col, vec3(0.2126, 0.7152, 0.0722));
    float shadowMask = smoothstep(0.55, 0.04, luma);
    float hiMask = smoothstep(0.42, 0.96, luma);
    col = mix(col, col * uShadowTint + uShadowTint * 0.035, shadowMask * 0.42 * uStyleBalance);
    col = mix(col, col * uHighlightTint, hiMask * 0.34 * uStyleBalance);

    // Selective Vibrance (boosts blues, cyans, golds cleanly without harsh clipping)
    float maxC = max(col.r, max(col.g, col.b));
    float minC = min(col.r, min(col.g, col.b));
    float sat = maxC - minC;
    float vib = mix(0.04, 0.28, uStyleBalance) * (1.0 - sat * 0.65);
    col = mix(vec3(luma), col, 1.0 + vib);

    // Gentle S-curve cinematic contrast
    vec3 sCurve = col * col * (3.0 - 2.0 * col);
    col = mix(col, sCurve, mix(0.06, 0.22, uStyleBalance));

    // Soft atmospheric vignette
    vec2 centered = vUv * 2.0 - 1.0;
    float vig = 1.0 - dot(centered * vec2(0.82, 0.92), centered * vec2(0.82, 0.92)) * uVignette;
    col *= clamp(vig, 0.68, 1.0);

    // Subtle 1-LSB blue-noise-like dither to completely prevent sky banding
    float dither = (hash12(gl_FragCoord.xy + fract(uTime) * 37.0) - 0.5) * (1.5 / 255.0);
    col = clamp(col + dither, 0.0, 1.0);

    gl_FragColor = vec4(col, 1.0);
  }
`;

function detectHdrType(renderer) {
  const gl = renderer.getContext();
  const isWebGL2 = renderer.capabilities.isWebGL2;
  if (isWebGL2) {
    const ext = gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float");
    if (ext) return THREE.HalfFloatType;
  } else {
    const ext = gl.getExtension("OES_texture_half_float") && gl.getExtension("EXT_color_buffer_half_float");
    if (ext) return THREE.HalfFloatType;
  }
  return THREE.UnsignedByteType;
}

export function createShinkaiPostFX(renderer) {
  const hdrType = detectHdrType(renderer);
  const canMSAA = renderer.capabilities.isWebGL2;
  const rtOpts = {
    type: hdrType,
    minFilter: THREE.LinearFilter,
    magFilter: THREE.LinearFilter,
    format: THREE.RGBAFormat,
    depthBuffer: false,
    stencilBuffer: false,
  };

  let sceneRT = null;
  const downRTs = [];
  const upRTs = [];
  let brightRT = null;
  let curW = 1;
  let curH = 1;

  // Fullscreen triangle (faster than quad, zero seam)
  const fsGeo = new THREE.BufferGeometry();
  fsGeo.setAttribute(
    "position",
    new THREE.BufferAttribute(new Float32Array([-1, -1, 0, 3, -1, 0, -1, 3, 0]), 3)
  );
  fsGeo.setAttribute(
    "uv",
    new THREE.BufferAttribute(new Float32Array([0, 0, 2, 0, 0, 2]), 2)
  );

  const fsCamera = new THREE.OrthographicCamera(-1, 1, 1, -1, 0, 1);

  const brightMat = new THREE.ShaderMaterial({
    vertexShader: FULLSCREEN_VERT,
    fragmentShader: BRIGHT_FRAG,
    depthWrite: false,
    depthTest: false,
    uniforms: {
      tDiffuse: { value: null },
      uThreshold: { value: 0.78 },
      uKnee: { value: 0.45 },
      uStyleBalance: { value: 0.78 },
    },
  });

  const downMat = new THREE.ShaderMaterial({
    vertexShader: FULLSCREEN_VERT,
    fragmentShader: DOWNSAMPLE_FRAG,
    depthWrite: false,
    depthTest: false,
    uniforms: {
      tDiffuse: { value: null },
      uTexel: { value: new THREE.Vector2(1 / 512, 1 / 512) },
    },
  });

  const upMat = new THREE.ShaderMaterial({
    vertexShader: FULLSCREEN_VERT,
    fragmentShader: UPSAMPLE_FRAG,
    depthWrite: false,
    depthTest: false,
    uniforms: {
      tLow: { value: null },
      tHigh: { value: null },
      uTexel: { value: new THREE.Vector2(1 / 256, 1 / 256) },
      uBlend: { value: 0.85 },
    },
  });

  const compositeMat = new THREE.ShaderMaterial({
    vertexShader: FULLSCREEN_VERT,
    fragmentShader: COMPOSITE_FRAG,
    depthWrite: false,
    depthTest: false,
    uniforms: {
      tScene: { value: null },
      tBloom: { value: null },
      uResolution: { value: new THREE.Vector2(1280, 720) },
      uSunScreen: { value: new THREE.Vector2(0.5, 0.75) },
      uSunVisibility: { value: 0.8 },
      uSunFlareColor: { value: new THREE.Color(1.0, 0.88, 0.72) },
      uShadowTint: { value: new THREE.Color(0.86, 0.92, 1.12) },
      uHighlightTint: { value: new THREE.Color(1.06, 1.02, 0.94) },
      uBloomStrength: { value: 1.0 },
      uStyleBalance: { value: 0.78 },
      uExposure: { value: 1.08 },
      uVignette: { value: 0.24 },
      uTime: { value: 0 },
    },
  });

  const fsQuad = new THREE.Mesh(fsGeo, brightMat);
  fsQuad.frustumCulled = false;
  const fsScene = new THREE.Scene();
  fsScene.add(fsQuad);

  // Pre-allocated scratch vectors for sun projection (zero per-frame alloc)
  const _sunWorld = new THREE.Vector3();
  const _camDir = new THREE.Vector3();
  const _sunDir = new THREE.Vector3();

  function allocateTargets(w, h) {
    disposeTargets();
    curW = Math.max(2, Math.floor(w));
    curH = Math.max(2, Math.floor(h));

    const sceneOpts = {
      type: hdrType,
      minFilter: THREE.LinearFilter,
      magFilter: THREE.LinearFilter,
      format: THREE.RGBAFormat,
      depthBuffer: true,
      stencilBuffer: false,
      samples: canMSAA ? 4 : 0,
    };
    try {
      sceneRT = new THREE.WebGLRenderTarget(curW, curH, sceneOpts);
    } catch {
      sceneOpts.samples = 0;
      sceneRT = new THREE.WebGLRenderTarget(curW, curH, sceneOpts);
    }

    let bw = Math.max(2, curW >> 1);
    let bh = Math.max(2, curH >> 1);
    brightRT = new THREE.WebGLRenderTarget(bw, bh, rtOpts);

    // 4 progressive mip levels for silky-wide Shinkai halation
    for (let i = 0; i < 4; i++) {
      bw = Math.max(2, bw >> 1);
      bh = Math.max(2, bh >> 1);
      downRTs.push(new THREE.WebGLRenderTarget(bw, bh, rtOpts));
    }
    // 3 upsample targets matching down2, down1, down0
    for (let i = 0; i < 3; i++) {
      const ref = downRTs[2 - i];
      upRTs.push(new THREE.WebGLRenderTarget(ref.width, ref.height, rtOpts));
    }
    compositeMat.uniforms.uResolution.value.set(curW, curH);
  }

  function disposeTargets() {
    sceneRT?.dispose();
    brightRT?.dispose();
    for (const rt of downRTs) rt.dispose();
    for (const rt of upRTs) rt.dispose();
    downRTs.length = 0;
    upRTs.length = 0;
    sceneRT = null;
    brightRT = null;
  }

  function setSize(width, height, dpr) {
    const pw = Math.max(2, Math.floor(width * dpr));
    const ph = Math.max(2, Math.floor(height * dpr));
    if (sceneRT && pw === curW && ph === curH) return;
    allocateTargets(pw, ph);
  }

  function render(scene, camera, params, overlay) {
    if (!sceneRT) allocateTargets(renderer.domElement.width || 640, renderer.domElement.height || 480);

    // 1. Render main 3D scene into HDR linear target
    renderer.setRenderTarget(sceneRT);
    renderer.clear(true, true, false);
    renderer.render(scene, camera);

    // 1b. Optional camera-locked companion bust + laptop foreground pass (shares HDR bloom & grading)
    if (overlay && overlay.visible && overlay.scene && overlay.camera) {
      const prevAutoClear = renderer.autoClear;
      renderer.autoClear = false;
      renderer.clearDepth();
      renderer.render(overlay.scene, overlay.camera);
      renderer.autoClear = prevAutoClear;
    }

    // Project sun direction into screen UV cleanly (zero allocations)
    let sunVis = 0;
    if (params.sunDirection && params.sunFlareStrength > 0.001) {
      _sunDir.copy(params.sunDirection).normalize();
      camera.getWorldDirection(_camDir);
      const facing = _camDir.dot(_sunDir);
      if (facing > 0.05) {
        _sunWorld.copy(camera.position).addScaledVector(_sunDir, 200.0);
        _sunWorld.project(camera);
        const sx = _sunWorld.x * 0.5 + 0.5;
        const sy = _sunWorld.y * 0.5 + 0.5;
        compositeMat.uniforms.uSunScreen.value.set(sx, sy);
        // Smooth edge falloff as sun leaves viewport
        const edgeX = Math.max(0, Math.abs(sx - 0.5) - 0.42);
        const edgeY = Math.max(0, Math.abs(sy - 0.5) - 0.42);
        const edgeFade = Math.max(0, 1.0 - Math.hypot(edgeX, edgeY) * 2.4);
        const frontFade = Math.min(1.0, (facing - 0.05) * 3.0);
        sunVis = edgeFade * frontFade * params.sunFlareStrength;
      }
    }

    // 2. Bright-pass extraction
    brightMat.uniforms.tDiffuse.value = sceneRT.texture;
    brightMat.uniforms.uThreshold.value = params.bloomThreshold ?? 0.76;
    brightMat.uniforms.uStyleBalance.value = params.styleBalance;
    fsQuad.material = brightMat;
    renderer.setRenderTarget(brightRT);
    renderer.render(fsScene, fsCamera);

    // 3. Multi-pass Kawase/tent downsample
    let prevRT = brightRT;
    fsQuad.material = downMat;
    for (let i = 0; i < downRTs.length; i++) {
      const dst = downRTs[i];
      downMat.uniforms.tDiffuse.value = prevRT.texture;
      downMat.uniforms.uTexel.value.set(1 / prevRT.width, 1 / prevRT.height);
      renderer.setRenderTarget(dst);
      renderer.render(fsScene, fsCamera);
      prevRT = dst;
    }

    // 4. Progressive upsample + combine
    fsQuad.material = upMat;
    let lowRT = downRTs[3];
    for (let i = 0; i < upRTs.length; i++) {
      const highRT = downRTs[2 - i];
      const dst = upRTs[i];
      upMat.uniforms.tLow.value = lowRT.texture;
      upMat.uniforms.tHigh.value = highRT.texture;
      upMat.uniforms.uTexel.value.set(1 / lowRT.width, 1 / lowRT.height);
      upMat.uniforms.uBlend.value = i === 0 ? 0.92 : 0.78;
      renderer.setRenderTarget(dst);
      renderer.render(fsScene, fsCamera);
      lowRT = dst;
    }

    // 5. Final Shinkai filmic composite to screen
    const cu = compositeMat.uniforms;
    cu.tScene.value = sceneRT.texture;
    cu.tBloom.value = lowRT.texture;
    cu.uSunVisibility.value = sunVis;
    if (params.sunFlareColor) cu.uSunFlareColor.value.copy(params.sunFlareColor);
    if (params.shadowTint) cu.uShadowTint.value.copy(params.shadowTint);
    if (params.highlightTint) cu.uHighlightTint.value.copy(params.highlightTint);
    cu.uBloomStrength.value = params.bloomStrength;
    cu.uStyleBalance.value = params.styleBalance;
    cu.uExposure.value = params.exposure ?? 1.06;
    cu.uVignette.value = params.vignette ?? 0.22;
    cu.uTime.value = params.elapsed;

    fsQuad.material = compositeMat;
    renderer.setRenderTarget(null);
    renderer.render(fsScene, fsCamera);
  }

  function dispose() {
    disposeTargets();
    fsGeo.dispose();
    brightMat.dispose();
    downMat.dispose();
    upMat.dispose();
    compositeMat.dispose();
  }

  return {
    setSize,
    render,
    dispose,
    isHDR: hdrType === THREE.HalfFloatType,
  };
}
