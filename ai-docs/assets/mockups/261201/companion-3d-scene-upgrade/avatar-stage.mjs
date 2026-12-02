// Companion Foreground Stage — Stylized Anime Bust + Aluminum Laptop Stand-In
// + Real Local .vrm Loader (GLTFLoader + VRMLoaderPlugin) with Scene-Synced Lighting.

import { THREE, GLTFLoader, VRMLoaderPlugin, VRMUtils } from "./companion-vrm-runtime.mjs";

const DEG = Math.PI / 180;

// MToon-inspired stylized cel + scene-rim shader for the procedural anime stand-in
function createCelMaterial(baseColorHex, shadowColorHex, rimWeight = 0.55) {
  return new THREE.ShaderMaterial({
    uniforms: {
      uBaseColor: { value: new THREE.Color(baseColorHex) },
      uShadowColor: { value: new THREE.Color(shadowColorHex) },
      uKeyDir: { value: new THREE.Vector3(0.3, 0.5, 0.8).normalize() },
      uKeyColor: { value: new THREE.Color("#fff5e0") },
      uBounceColor: { value: new THREE.Color("#22cad0") },
      uBounceIntensity: { value: 0.9 },
      uRimColor: { value: new THREE.Color("#a8e2ff") },
      uRimIntensity: { value: 1.2 },
      uRimWeight: { value: rimWeight },
      uScreenGlow: { value: new THREE.Color("#7aa2ff") },
      uStyleBalance: { value: 0.78 },
    },
    vertexShader: /* glsl */ `
      varying vec3 vNormal;
      varying vec3 vWorldPos;
      void main() {
        vec4 wp = modelMatrix * vec4(position, 1.0);
        vWorldPos = wp.xyz;
        vNormal = normalize(mat3(modelMatrix) * normal);
        gl_Position = projectionMatrix * viewMatrix * wp;
      }
    `,
    fragmentShader: /* glsl */ `
      precision highp float;
      uniform vec3 uBaseColor;
      uniform vec3 uShadowColor;
      uniform vec3 uKeyDir;
      uniform vec3 uKeyColor;
      uniform vec3 uBounceColor;
      uniform float uBounceIntensity;
      uniform vec3 uRimColor;
      uniform float uRimIntensity;
      uniform float uRimWeight;
      uniform vec3 uScreenGlow;
      uniform float uStyleBalance;
      varying vec3 vNormal;
      varying vec3 vWorldPos;

      void main() {
        vec3 N = normalize(vNormal);
        vec3 L = normalize(uKeyDir);
        vec3 V = normalize(cameraPosition - vWorldPos);

        float ndotl = dot(N, L);
        float toonStep = smoothstep(-0.08, 0.16, ndotl);
        float softLit = clamp(ndotl * 0.65 + 0.35, 0.0, 1.0);
        float lit = mix(softLit, toonStep, 0.35 + 0.55 * uStyleBalance);

        vec3 col = mix(uShadowColor, uBaseColor * mix(vec3(1.0), uKeyColor, 0.42), lit);

        // Environmental under-bounce (Moraine turquoise lake or Colosseum warm travertine!)
        float bounceMask = smoothstep(0.25, -0.75, N.y);
        col += uBounceColor * bounceMask * uBounceIntensity * 0.22;

        // Subtle cool-blue laptop display light illuminating chin/chest/hands
        float laptopMask = smoothstep(0.15, -0.6, N.y) * smoothstep(0.0, 0.85, N.z);
        col += uScreenGlow * laptopMask * 0.14;

        // Makoto Shinkai luminous back/side rim highlight wrapping hair & shoulders
        float fresnel = pow(1.0 - max(dot(N, V), 0.0), 3.0);
        float rimMask = smoothstep(0.18, 0.72, fresnel) * uRimWeight;
        col += uRimColor * rimMask * uRimIntensity * (0.45 + 0.55 * uStyleBalance);

        gl_FragColor = vec4(col, 1.0);
      }
    `,
  });
}

// Werkschaft dark-mode IDE laptop display CanvasTexture
function createLaptopScreenTexture() {
  const canvas = document.createElement("canvas");
  canvas.width = 256;
  canvas.height = 160;
  const ctx = canvas.getContext("2d");

  ctx.fillStyle = "#111216";
  ctx.fillRect(0, 0, 256, 160);

  // Left sidebar rail
  ctx.fillStyle = "#181a20";
  ctx.fillRect(6, 14, 54, 140);
  // Active session pill
  ctx.fillStyle = "#243457";
  ctx.fillRect(10, 24, 46, 12);
  ctx.fillStyle = "#7aa2ff";
  ctx.fillRect(10, 24, 3, 12);

  // Main editor pane
  ctx.fillStyle = "#16181d";
  ctx.fillRect(66, 14, 184, 140);

  // Colored syntax-highlighted code bars
  const lines = [
    [76, 28, 62, "#7aa2ff"],
    [86, 40, 96, "#6cc39a"],
    [86, 52, 74, "#e0a36c"],
    [96, 64, 112, "#a2a6ad"],
    [96, 76, 84, "#7aa2ff"],
    [86, 88, 52, "#e48aae"],
    [76, 106, 88, "#6cc39a"],
    [86, 118, 122, "#e7e7e4"],
    [86, 130, 68, "#7aa2ff"],
  ];
  for (const [x, y, w, c] of lines) {
    ctx.fillStyle = c;
    ctx.fillRect(x, y, w, 5);
  }

  // Subtle top bar dots
  ctx.fillStyle = "#2b2d32";
  ctx.fillRect(0, 0, 256, 10);

  const tex = new THREE.CanvasTexture(canvas);
  tex.colorSpace = THREE.SRGBColorSpace;
  return tex;
}

// ============================================================================
// Procedural Stylized Anime Companion Bust + Aluminum Laptop
// ============================================================================
function buildProceduralCompanion() {
  const root = new THREE.Group();
  const celMats = [];

  const skinMat = createCelMaterial("#fde3d6", "#d8a8a8", 0.45);
  const hairMat = createCelMaterial("#2a3454", "#151a30", 0.95);
  const hairAccentMat = createCelMaterial("#3c4d7a", "#1c2342", 1.15);
  const jacketMat = createCelMaterial("#262b38", "#121520", 0.65);
  const shirtMat = createCelMaterial("#eef1f7", "#b0bed4", 0.42);
  const tieMat = createCelMaterial("#6a95f8", "#354d94", 0.55);
  const eyeMat = new THREE.MeshBasicMaterial({ color: "#1c2848" });
  const eyeSparkMat = new THREE.MeshBasicMaterial({ color: "#ffffff" });
  celMats.push(skinMat, hairMat, hairAccentMat, jacketMat, shirtMat, tieMat);

  const upperBody = new THREE.Group();
  root.add(upperBody);

  // Torso / Blazer & Shirt
  const torso = new THREE.Mesh(new THREE.CylinderGeometry(0.115, 0.145, 0.36, 16), jacketMat);
  torso.position.set(0, 1.07, 0);
  torso.scale.set(1.22, 1.0, 0.72);
  upperBody.add(torso);

  // Crisp inner white collar V
  const collar = new THREE.Mesh(new THREE.ConeGeometry(0.082, 0.17, 12), shirtMat);
  collar.rotation.x = Math.PI;
  collar.position.set(0, 1.18, 0.045);
  upperBody.add(collar);

  // Accent ribbon/tie
  const tie = new THREE.Mesh(new THREE.BoxGeometry(0.032, 0.11, 0.02), tieMat);
  tie.position.set(0, 1.13, 0.095);
  upperBody.add(tie);

  // Shoulders & bent arms reaching down toward the laptop keyboard
  const leftArm = new THREE.Group();
  leftArm.position.set(-0.165, 1.21, 0.0);
  const lUpper = new THREE.Mesh(new THREE.CapsuleGeometry(0.042, 0.19, 6, 10), jacketMat);
  lUpper.position.set(-0.015, -0.10, 0.04);
  lUpper.rotation.set(-0.42, 0, 0.16);
  leftArm.add(lUpper);
  const lFore = new THREE.Mesh(new THREE.CapsuleGeometry(0.034, 0.18, 6, 10), jacketMat);
  lFore.position.set(0.03, -0.21, 0.17);
  lFore.rotation.set(1.22, 0, -0.25);
  leftArm.add(lFore);
  const lHand = new THREE.Mesh(new THREE.SphereGeometry(0.029, 10, 8), skinMat);
  lHand.position.set(0.07, -0.235, 0.27);
  leftArm.add(lHand);
  upperBody.add(leftArm);

  const rightArm = new THREE.Group();
  rightArm.position.set(0.165, 1.21, 0.0);
  const rUpper = new THREE.Mesh(new THREE.CapsuleGeometry(0.042, 0.19, 6, 10), jacketMat);
  rUpper.position.set(0.015, -0.10, 0.04);
  rUpper.rotation.set(-0.42, 0, -0.16);
  rightArm.add(rUpper);
  const rFore = new THREE.Mesh(new THREE.CapsuleGeometry(0.034, 0.18, 6, 10), jacketMat);
  rFore.position.set(-0.03, -0.21, 0.17);
  rFore.rotation.set(1.22, 0, 0.25);
  rightArm.add(rFore);
  const rHand = new THREE.Mesh(new THREE.SphereGeometry(0.029, 10, 8), skinMat);
  rHand.position.set(-0.07, -0.235, 0.27);
  rightArm.add(rHand);
  upperBody.add(rightArm);

  // Neck
  const neck = new THREE.Mesh(new THREE.CylinderGeometry(0.036, 0.042, 0.09, 12), skinMat);
  neck.position.set(0, 1.29, 0.0);
  upperBody.add(neck);

  // Head Group
  const headGroup = new THREE.Group();
  headGroup.position.set(0, 1.42, 0.01);
  upperBody.add(headGroup);

  // Anime sculpted face (slightly tapered chin)
  const headGeo = new THREE.SphereGeometry(0.118, 22, 18);
  const hPos = headGeo.attributes.position;
  for (let i = 0; i < hPos.count; i++) {
    let x = hPos.getX(i);
    let y = hPos.getY(i);
    let z = hPos.getZ(i);
    if (y < 0) {
      const t = Math.min(1, -y / 0.118);
      x *= 1.0 - t * 0.24;
      z *= 1.0 - t * 0.12;
      y *= 1.06;
    }
    hPos.setXYZ(i, x, y, z);
  }
  headGeo.computeVertexNormals();
  const faceMesh = new THREE.Mesh(headGeo, skinMat);
  headGroup.add(faceMesh);

  // Expressive anime eyes (scale Y to blink!)
  const eyesGroup = new THREE.Group();
  headGroup.add(eyesGroup);
  for (const sx of [-1, 1]) {
    const eye = new THREE.Mesh(new THREE.SphereGeometry(0.017, 10, 10), eyeMat);
    eye.scale.set(0.95, 1.25, 0.45);
    eye.position.set(sx * 0.043, -0.008, 0.106);
    eyesGroup.add(eye);
    const spark = new THREE.Mesh(new THREE.SphereGeometry(0.005, 8, 8), eyeSparkMat);
    spark.position.set(sx * 0.043 + 0.005, 0.002, 0.114);
    eyesGroup.add(spark);
  }

  // Stylized layered anime hair (crown cap + sweeping side locks + soft bangs + back hair)
  const hairCrown = new THREE.Mesh(new THREE.SphereGeometry(0.130, 20, 16), hairMat);
  hairCrown.position.set(0, 0.022, -0.012);
  hairCrown.scale.set(1.04, 1.02, 1.06);
  headGroup.add(hairCrown);

  // Back flowing bob/shoulder hair
  const backHair = new THREE.Mesh(new THREE.CylinderGeometry(0.125, 0.155, 0.26, 16), hairMat);
  backHair.position.set(0, -0.075, -0.042);
  backHair.scale.set(1.02, 1.0, 0.72);
  headGroup.add(backHair);

  // Sweeping side locks framing cheeks
  for (const sx of [-1, 1]) {
    const lock = new THREE.Mesh(new THREE.ConeGeometry(0.036, 0.22, 8), hairAccentMat);
    lock.rotation.x = Math.PI;
    lock.rotation.z = sx * 0.14;
    lock.position.set(sx * 0.105, -0.045, 0.048);
    headGroup.add(lock);
  }

  // Layered bangs across forehead
  const bangSpecs = [
    [-0.06, 0.055, 0.108, 0.22, 0.095],
    [-0.02, 0.062, 0.116, 0.08, 0.105],
    [0.025, 0.060, 0.115, -0.08, 0.10],
    [0.064, 0.052, 0.106, -0.24, 0.09],
  ];
  for (const [bx, by, bz, rz, len] of bangSpecs) {
    const bang = new THREE.Mesh(new THREE.ConeGeometry(0.028, len, 7), hairAccentMat);
    bang.rotation.x = Math.PI - 0.12;
    bang.rotation.z = rz;
    bang.position.set(bx, by, bz);
    headGroup.add(bang);
  }

  // Cute ahoge hair strand reacting gently to motion
  const ahoge = new THREE.Mesh(new THREE.ConeGeometry(0.012, 0.075, 6), hairAccentMat);
  ahoge.position.set(0.015, 0.165, 0.0);
  ahoge.rotation.z = -0.35;
  headGroup.add(ahoge);

  return { root, upperBody, headGroup, eyesGroup, leftArm, rightArm, celMats };
}

// Sleek Open Brushed-Aluminum Laptop (positioned right in front of the bust!)
function buildLaptopProp() {
  const group = new THREE.Group();
  const screenTex = createLaptopScreenTexture();

  const aluMat = new THREE.MeshStandardMaterial({
    color: "#cfd6e2",
    metalness: 0.85,
    roughness: 0.26,
  });
  const darkKeyMat = new THREE.MeshStandardMaterial({
    color: "#1a1d24",
    metalness: 0.2,
    roughness: 0.65,
  });
  const screenMat = new THREE.MeshBasicMaterial({ map: screenTex });
  const logoGlowMat = new THREE.MeshBasicMaterial({ color: "#8eb4ff" });

  // Laptop base deck
  const base = new THREE.Mesh(new THREE.BoxGeometry(0.32, 0.012, 0.21), aluMat);
  group.add(base);

  // Recessed dark keyboard well
  const keys = new THREE.Mesh(new THREE.BoxGeometry(0.27, 0.004, 0.11), darkKeyMat);
  keys.position.set(0, 0.007, -0.02);
  group.add(keys);

  // Open display lid angled back slightly toward the companion
  const lidPivot = new THREE.Group();
  lidPivot.position.set(0, 0.006, 0.102);
  lidPivot.rotation.x = -1.86; // slightly open back facing the camera!
  group.add(lidPivot);

  const lidShell = new THREE.Mesh(new THREE.BoxGeometry(0.32, 0.008, 0.21), aluMat);
  lidShell.position.set(0, 0, 0.105);
  lidPivot.add(lidShell);

  // Glowing inner screen (visible in slight edge / bounces light on face)
  const innerScreen = new THREE.Mesh(new THREE.PlaneGeometry(0.295, 0.185), screenMat);
  innerScreen.rotation.x = Math.PI / 2;
  innerScreen.position.set(0, -0.005, 0.105);
  lidPivot.add(innerScreen);

  // Minimal luminous Werkschaft emblem on back of aluminum lid facing the user
  const emblem = new THREE.Mesh(new THREE.CircleGeometry(0.016, 20), logoGlowMat);
  emblem.rotation.x = -Math.PI / 2;
  emblem.position.set(0, 0.005, 0.105);
  lidPivot.add(emblem);

  // Position laptop at exact typing-companion bust depth
  group.position.set(0, 0.945, 0.34);
  return { group, screenTex, aluMat, darkKeyMat, screenMat, logoGlowMat };
}

// ============================================================================
// Avatar Stage Controller
// ============================================================================
export function createAvatarStage() {
  const scene = new THREE.Scene();
  const camera = new THREE.PerspectiveCamera(20, 240 / 280, 0.15, 16);

  // Stage lights synced every frame to the active 3D environment!
  const hemiLight = new THREE.HemisphereLight("#9cc8ff", "#15c8d0", 0.95);
  scene.add(hemiLight);

  const keyLight = new THREE.DirectionalLight("#fff5e0", 2.2);
  keyLight.position.set(1.5, 2.4, 2.2);
  scene.add(keyLight);

  const bounceLight = new THREE.DirectionalLight("#15d2d8", 1.1);
  bounceLight.position.set(0, -2.5, 1.2);
  scene.add(bounceLight);

  const rimLight = new THREE.DirectionalLight("#a8e2ff", 1.5);
  rimLight.position.set(-1.6, 1.8, -2.2);
  scene.add(rimLight);

  const stageRoot = new THREE.Group();
  scene.add(stageRoot);

  // Procedural stand-in + laptop prop
  const standIn = buildProceduralCompanion();
  const laptop = buildLaptopProp();
  stageRoot.add(standIn.root);
  stageRoot.add(laptop.group);

  // Real VRM state (when user loads a local .vrm file)
  let activeVrm = null;
  let activeVrmName = "";
  let visible = false;
  let styleBalance = 0.78;
  let blinkTimer = 2.6;
  let blinkAmount = 0;

  // Reusable GLTFLoader with VRMLoaderPlugin
  const gltfLoader = new GLTFLoader();
  gltfLoader.register((parser) => new VRMLoaderPlugin(parser));

  function clearVrm() {
    if (!activeVrm) return;
    stageRoot.remove(activeVrm.scene);
    try {
      VRMUtils.deepDispose(activeVrm.scene);
    } catch {
      // Fallback safe cleanup
    }
    activeVrm = null;
    activeVrmName = "";
    standIn.root.visible = true;
  }

  function normalizeAndPoseVrm(vrm) {
    vrm.scene.scale.setScalar(1);
    vrm.scene.position.set(0, 0, 0);
    vrm.scene.rotation.set(0, 0, 0);
    vrm.scene.updateMatrixWorld(true);

    // VRM0 faces -Z, VRM1 faces +Z; normalize to face camera (+Z)
    try {
      VRMUtils.rotateVRM0(vrm);
    } catch {
      // ignore if VRM1 or unsupported
    }
    vrm.scene.updateMatrixWorld(true);

    const headBone = vrm.humanoid?.getNormalizedBoneNode("head");
    const chestBone =
      vrm.humanoid?.getNormalizedBoneNode("upperChest") ||
      vrm.humanoid?.getNormalizedBoneNode("chest") ||
      vrm.humanoid?.getNormalizedBoneNode("spine");

    const headPos = new THREE.Vector3(0, 1.42, 0);
    const chestPos = new THREE.Vector3(0, 1.15, 0);
    if (headBone) headBone.getWorldPosition(headPos);
    if (chestBone) chestBone.getWorldPosition(chestPos);

    // Measure height via Box3 fallback if bones missing
    const box = new THREE.Box3().setFromObject(vrm.scene);
    const rawHeight = !box.isEmpty() ? box.max.y - box.min.y : 1.56;
    const scale = Math.max(0.55, Math.min(1.9, 1.56 / Math.max(rawHeight, 0.5)));
    vrm.scene.scale.setScalar(scale);
    vrm.scene.updateMatrixWorld(true);

    // Align head crown cleanly to our bust camera reference (head Y ~ 1.42)
    if (headBone) headBone.getWorldPosition(headPos);
    else headPos.set(0, (box.max.y - 0.14) * scale, 0);

    vrm.scene.position.set(-headPos.x, 1.42 - headPos.y, -headPos.z);
    vrm.scene.updateMatrixWorld(true);

    // Relax arms down into a comfortable companion typing posture
    const lUA = vrm.humanoid?.getNormalizedBoneNode("leftUpperArm");
    const rUA = vrm.humanoid?.getNormalizedBoneNode("rightUpperArm");
    const lLA = vrm.humanoid?.getNormalizedBoneNode("leftLowerArm");
    const rLA = vrm.humanoid?.getNormalizedBoneNode("rightLowerArm");
    if (lUA) lUA.rotation.set(0.32, 0.12, 1.12);
    if (rUA) rUA.rotation.set(0.32, -0.12, -1.12);
    if (lLA) lLA.rotation.set(0.25, 0.55, 0.15);
    if (rLA) rLA.rotation.set(0.25, -0.55, -0.15);

    vrm.springBoneManager?.reset?.();
  }

  async function loadVrmFile(file) {
    const url = URL.createObjectURL(file);
    try {
      const gltf = await gltfLoader.loadAsync(url);
      const vrm = gltf.userData?.vrm;
      if (!vrm) {
        throw new Error("유효한 VRM 아바타 데이터가 없습니다.");
      }
      clearVrm();
      normalizeAndPoseVrm(vrm);
      activeVrm = vrm;
      activeVrmName = file.name;
      standIn.root.visible = false;
      stageRoot.add(vrm.scene);
      visible = true;
      return activeVrmName;
    } finally {
      URL.revokeObjectURL(url);
    }
  }

  function setVisible(v) {
    visible = !!v;
  }

  function setStyleBalance(val) {
    styleBalance = val;
    for (const m of standIn.celMats) {
      m.uniforms.uStyleBalance.value = val;
    }
  }

  function update(dt, elapsed, lighting, aspect, isSlotMode, inputState) {
    if (!visible) return;

    // Sync directional key, under-bounce, hemisphere, and rim lights to live 3D scene!
    hemiLight.color.copy(lighting.skyColor);
    hemiLight.groundColor.copy(lighting.bounceColor);
    hemiLight.intensity = 0.72 + lighting.bounceIntensity * 0.25;

    keyLight.color.copy(lighting.keyColor);
    keyLight.intensity = lighting.keyIntensity;
    // Transform sun key direction gently so the avatar's face is always attractively sculpted
    keyLight.position.set(
      lighting.keyDir.x * 2.6 + 0.5,
      Math.max(0.8, lighting.keyDir.y * 2.8 + 0.7),
      1.8
    );

    bounceLight.color.copy(lighting.bounceColor);
    bounceLight.intensity = lighting.bounceIntensity * 1.15;

    rimLight.color.copy(lighting.rimColor);
    rimLight.intensity = lighting.rimIntensity * 1.25;

    // Update procedural cel stand-in uniforms
    for (const m of standIn.celMats) {
      m.uniforms.uKeyDir.value.copy(keyLight.position).normalize();
      m.uniforms.uKeyColor.value.copy(lighting.keyColor);
      m.uniforms.uBounceColor.value.copy(lighting.bounceColor);
      m.uniforms.uBounceIntensity.value = lighting.bounceIntensity;
      m.uniforms.uRimColor.value.copy(lighting.rimColor);
      m.uniforms.uRimIntensity.value = lighting.rimIntensity;
    }

    // Natural blink cycle
    blinkTimer -= dt;
    if (blinkTimer <= 0) {
      blinkTimer = 2.8 + (Math.sin(elapsed * 1.7) * 0.5 + 0.5) * 2.6;
    }
    blinkAmount = blinkTimer < 0.14 ? Math.sin((blinkTimer / 0.14) * Math.PI) : 0;

    // Animate either loaded VRM or procedural anime stand-in
    const breathe = Math.sin(elapsed * 1.85) * 0.008;
    const swayYaw = Math.sin(elapsed * 0.75) * 0.065 + inputState.yaw * 0.22;
    const swayPitch = Math.sin(elapsed * 0.55) * 0.03 + 0.08 + inputState.pitch * 0.14;

    if (activeVrm) {
      const head = activeVrm.humanoid?.getNormalizedBoneNode("head");
      const chest = activeVrm.humanoid?.getNormalizedBoneNode("chest");
      if (head) {
        head.rotation.y = swayYaw;
        head.rotation.x = swayPitch * 0.7;
      }
      if (chest) {
        chest.rotation.x = breathe * 1.8;
      }
      activeVrm.expressionManager?.setValue?.("blink", blinkAmount);
      activeVrm.update(dt);
    } else {
      standIn.upperBody.position.y = breathe;
      standIn.headGroup.rotation.set(swayPitch, swayYaw, Math.sin(elapsed * 0.6) * 0.035);
      standIn.eyesGroup.scale.y = Math.max(0.08, 1.0 - blinkAmount * 0.92);
      // Gentle rhythmic typing hand bob
      standIn.leftArm.rotation.x = Math.sin(elapsed * 9.5) * 0.035;
      standIn.rightArm.rotation.x = Math.cos(elapsed * 10.2) * 0.035;
    }

    // Framing matches dashboard-companion-vrm-studio.js bust proportions:
    // Tight 240x280 centered bust in slot mode; tasteful lower-left companion framing in wide mode!
    camera.aspect = aspect;
    camera.fov = isSlotMode ? 22 : 25;
    camera.updateProjectionMatrix();

    if (isSlotMode) {
      camera.position.set(0.0 + inputState.yaw * 0.08, 1.24 + inputState.pitch * 0.04, 1.88);
      camera.lookAt(0.0, 1.23, 0.05);
    } else {
      // In wide cinematic mode, place companion harmoniously on the lower-left third
      // so the vast Moraine peaks or Colosseum elevator view remains wide open!
      const wideOffsetX = Math.min(0.46, Math.max(0.18, (aspect - 0.9) * 0.34));
      camera.position.set(wideOffsetX + inputState.yaw * 0.12, 1.28 + inputState.pitch * 0.06, 2.38);
      camera.lookAt(wideOffsetX, 1.25, 0.05);
    }
  }

  function dispose() {
    clearVrm();
    laptop.screenTex.dispose();
    laptop.aluMat.dispose();
    laptop.darkKeyMat.dispose();
    laptop.screenMat.dispose();
    laptop.logoGlowMat.dispose();
    for (const m of standIn.celMats) m.dispose();
  }

  return {
    get overlay() {
      return { scene, camera, visible };
    },
    get visible() {
      return visible;
    },
    get activeVrmName() {
      return activeVrmName;
    },
    setVisible,
    setStyleBalance,
    loadVrmFile,
    clearVrm,
    update,
    dispose,
  };
}
