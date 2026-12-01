// Werkschaft Companion 3D Scene Look-Dev Controller
// Orchestrates WebGL2 renderer, Makoto Shinkai postfx pipeline, Moraine Lake &
// Colosseum Glass Elevator scenes, interactive camera, VRM drag-and-drop, and UI chrome.

import { THREE } from "./companion-vrm-runtime.mjs";
import { createShinkaiPostFX } from "./postfx.mjs";
import { createMoraineScene } from "./scene-moraine.mjs";
import { createColosseumScene } from "./scene-colosseum.mjs";
import { createAvatarStage } from "./avatar-stage.mjs";

function clamp(v, lo, hi) {
  return v < lo ? lo : v > hi ? hi : v;
}

function init() {
  const appShell = document.getElementById("app-shell");
  const viewportFrame = document.getElementById("viewport-frame");
  const slotDockAnchor = document.getElementById("slot-dock-anchor");
  const wideStageHost = document.getElementById("wide-stage-host");
  const canvas = document.getElementById("scene-canvas");

  // UI elements
  const sceneButtons = document.querySelectorAll("[data-scene]");
  const layoutButtons = document.querySelectorAll("[data-layout-mode]");
  const todButtons = document.querySelectorAll("[data-tod]");
  const avatarToggleBtn = document.getElementById("btn-avatar-toggle");
  const vrmUploadBtn = document.getElementById("btn-vrm-upload");
  const vrmFileInput = document.getElementById("vrm-file-input");
  const vrmClearBtn = document.getElementById("btn-vrm-clear");
  const vrmStatusName = document.getElementById("vrm-status-name");
  const drawerToggleBtn = document.getElementById("btn-drawer-toggle");
  const lookdevDrawer = document.getElementById("lookdev-drawer");
  const styleSlider = document.getElementById("slider-style");
  const styleValueLabel = document.getElementById("val-style");
  const bloomSlider = document.getElementById("slider-bloom");
  const bloomValueLabel = document.getElementById("val-bloom");
  const parallaxBtn = document.getElementById("btn-parallax-toggle");
  const resetViewBtn = document.getElementById("btn-reset-view");
  const fpsChip = document.getElementById("telemetry-fps");

  // Elevator transport HUD (Scene 2)
  const elevatorHud = document.getElementById("elevator-hud");
  const elevDirArrow = document.getElementById("elev-dir-arrow");
  const elevFloorLabel = document.getElementById("elev-floor-label");
  const elevAltLabel = document.getElementById("elev-alt-label");
  const elevUpBtn = document.getElementById("btn-elev-up");
  const elevDownBtn = document.getElementById("btn-elev-down");
  const elevAutoBtn = document.getElementById("btn-elev-auto");
  const elevScrubber = document.getElementById("slider-elev-alt");

  const captionTitle = document.getElementById("caption-title");
  const captionSub = document.getElementById("caption-sub");
  const dropOverlay = document.getElementById("drop-overlay");
  const toastEl = document.getElementById("toast");

  // WebGL2 Renderer setup (high-spec antialias + HDR linear pipeline)
  const renderer = new THREE.WebGLRenderer({
    canvas,
    antialias: true,
    powerPreference: "high-performance",
    alpha: false,
  });
  renderer.outputColorSpace = THREE.SRGBColorSpace;
  renderer.toneMapping = THREE.NoToneMapping; // Handled in our Shinkai HDR composite shader!
  renderer.setClearColor(0x0c0e13, 1);

  const camera = new THREE.PerspectiveCamera(56, 16 / 9, 0.1, 500);
  const postfx = createShinkaiPostFX(renderer);

  // Build both 3D scenes & foreground companion stage up front (instant 0ms switching!)
  const scenes = {
    moraine: createMoraineScene(),
    colosseum: createColosseumScene(renderer),
  };
  const avatarStage = createAvatarStage();

  // Application state
  const state = {
    activeSceneId: "colosseum", // Default to live ascending Colosseum Glass Elevator!
    layout: "wide", // "wide" | "slot"
    tod: "noon", // "noon" | "golden" | "twilight"
    styleBalance: 0.78,
    bloomStrength: 1.0,
    parallaxEnabled: true,
    avatarVisible: false, // Auto-toggled ON in slot mode; user-toggleable anytime!
    userTouchedAvatar: false,
  };

  // Interactive camera parallax + drag orbit with smooth spring damping
  const camInput = {
    pointerX: 0,
    pointerY: 0,
    dragYaw: 0,
    dragPitch: 0,
    yaw: 0,
    pitch: 0,
    dragging: false,
    lastX: 0,
    lastY: 0,
    isSlotMode: false,
  };

  // Toast helper
  let toastTimer = 0;
  function showToast(msg) {
    toastEl.textContent = msg;
    toastEl.classList.add("visible");
    clearTimeout(toastTimer);
    toastTimer = window.setTimeout(() => toastEl.classList.remove("visible"), 2600);
  }

  // Sync Scene Captions & HUD visibility
  function syncSceneUI() {
    for (const btn of sceneButtons) {
      btn.classList.toggle("active", btn.dataset.scene === state.activeSceneId);
    }
    const isColosseum = state.activeSceneId === "colosseum";
    elevatorHud.classList.toggle("hidden", !isColosseum);
    if (isColosseum) {
      captionTitle.textContent = "콜로세움 파노라마 유리 엘리베이터";
      captionSub.textContent = "0m 석재 샤프트 → 24m L4 ATTICO 실시간 상승 시네마틱";
    } else {
      captionTitle.textContent = "모레인 호수 알파인 전망대";
      captionSub.textContent = "Valley of the Ten Peaks · 빙하 터쿼이즈 반사광";
    }
  }

  function setActiveScene(sceneId) {
    if (!scenes[sceneId]) return;
    state.activeSceneId = sceneId;
    camInput.dragYaw = 0;
    camInput.dragPitch = 0;
    syncSceneUI();
  }

  function setTimeOfDay(tod) {
    state.tod = tod;
    scenes.moraine.setTimeOfDay(tod);
    scenes.colosseum.setTimeOfDay(tod);
    for (const btn of todButtons) {
      btn.classList.toggle("active", btn.dataset.tod === tod);
    }
  }

  function setStyleBalance(val) {
    state.styleBalance = val;
    scenes.moraine.setStyleBalance(val);
    scenes.colosseum.setStyleBalance(val);
    avatarStage.setStyleBalance(val);
    styleValueLabel.textContent = `${Math.round(val * 100)}%`;
  }

  function setAvatarVisible(v, fromUser = false) {
    if (fromUser) state.userTouchedAvatar = true;
    state.avatarVisible = !!v;
    avatarStage.setVisible(state.avatarVisible);
    avatarToggleBtn.classList.toggle("active", state.avatarVisible);
  }

  function setLayoutMode(layout) {
    state.layout = layout;
    appShell.dataset.layout = layout;
    camInput.isSlotMode = layout === "slot";
    for (const btn of layoutButtons) {
      btn.classList.toggle("active", btn.dataset.layoutMode === layout);
    }
    // Reparent the live WebGL viewport-frame seamlessly into the 240x280 slot or wide host!
    if (layout === "slot") {
      slotDockAnchor.appendChild(viewportFrame);
      if (!state.userTouchedAvatar) setAvatarVisible(true, false);
    } else {
      wideStageHost.appendChild(viewportFrame);
      if (!state.userTouchedAvatar && !avatarStage.activeVrmName) setAvatarVisible(false, false);
    }
    resizeViewport();
  }

  // Resize handling (crisp HiDPI up to 2x)
  function resizeViewport() {
    const rect = viewportFrame.getBoundingClientRect();
    const w = Math.max(160, Math.floor(rect.width));
    const h = Math.max(160, Math.floor(rect.height));
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    renderer.setPixelRatio(dpr);
    renderer.setSize(w, h, false);
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
    postfx.setSize(w, h, dpr);
  }

  const resizeObserver = new ResizeObserver(() => resizeViewport());
  resizeObserver.observe(viewportFrame);

  // ==========================================================================
  // Event Bindings
  // ==========================================================================
  for (const btn of sceneButtons) {
    btn.addEventListener("click", () => setActiveScene(btn.dataset.scene));
  }

  for (const btn of layoutButtons) {
    btn.addEventListener("click", () => setLayoutMode(btn.dataset.layoutMode));
  }

  for (const btn of todButtons) {
    btn.addEventListener("click", () => setTimeOfDay(btn.dataset.tod));
  }

  avatarToggleBtn.addEventListener("click", () => {
    setAvatarVisible(!state.avatarVisible, true);
  });

  drawerToggleBtn.addEventListener("click", () => {
    const collapsed = lookdevDrawer.classList.toggle("collapsed");
    drawerToggleBtn.classList.toggle("active", !collapsed);
  });

  styleSlider.addEventListener("input", () => {
    setStyleBalance(parseFloat(styleSlider.value));
  });

  bloomSlider.addEventListener("input", () => {
    state.bloomStrength = parseFloat(bloomSlider.value);
    bloomValueLabel.textContent = `${Math.round(state.bloomStrength * 100)}%`;
  });

  parallaxBtn.addEventListener("click", () => {
    state.parallaxEnabled = !state.parallaxEnabled;
    parallaxBtn.classList.toggle("active", state.parallaxEnabled);
    if (!state.parallaxEnabled) {
      camInput.pointerX = 0;
      camInput.pointerY = 0;
    }
  });

  resetViewBtn.addEventListener("click", () => {
    camInput.dragYaw = 0;
    camInput.dragPitch = 0;
    showToast("카메라 시점을 초기화했습니다");
  });

  // Elevator transport buttons & scrubber
  let isScrubbingElevator = false;
  elevUpBtn.addEventListener("click", () => scenes.colosseum.setElevatorMode("up"));
  elevDownBtn.addEventListener("click", () => scenes.colosseum.setElevatorMode("down"));
  elevAutoBtn.addEventListener("click", () => {
    const cur = scenes.colosseum.getElevatorState().mode;
    scenes.colosseum.setElevatorMode(cur === "auto" ? "paused" : "auto");
  });
  elevScrubber.addEventListener("pointerdown", () => {
    isScrubbingElevator = true;
  });
  elevScrubber.addEventListener("input", () => {
    scenes.colosseum.setElevatorAltitude(parseFloat(elevScrubber.value));
  });
  window.addEventListener("pointerup", () => {
    isScrubbingElevator = false;
  });

  // Pointer parallax + drag look-around + double-click reset
  viewportFrame.addEventListener("pointermove", (e) => {
    const rect = viewportFrame.getBoundingClientRect();
    if (rect.width > 0 && rect.height > 0 && state.parallaxEnabled) {
      camInput.pointerX = ((e.clientX - rect.left) / rect.width - 0.5) * 2;
      camInput.pointerY = -((e.clientY - rect.top) / rect.height - 0.5) * 2;
    }
    if (camInput.dragging) {
      const dx = e.clientX - camInput.lastX;
      const dy = e.clientY - camInput.lastY;
      camInput.lastX = e.clientX;
      camInput.lastY = e.clientY;
      camInput.dragYaw = clamp(camInput.dragYaw - dx * 0.0032, -0.78, 0.78);
      camInput.dragPitch = clamp(camInput.dragPitch + dy * 0.0028, -0.48, 0.52);
    }
  });

  viewportFrame.addEventListener("pointerdown", (e) => {
    if (e.button !== 0) return;
    camInput.dragging = true;
    camInput.lastX = e.clientX;
    camInput.lastY = e.clientY;
    viewportFrame.classList.add("is-dragging");
    viewportFrame.setPointerCapture?.(e.pointerId);
  });

  function endDrag() {
    camInput.dragging = false;
    viewportFrame.classList.remove("is-dragging");
  }
  viewportFrame.addEventListener("pointerup", endDrag);
  viewportFrame.addEventListener("pointercancel", endDrag);

  viewportFrame.addEventListener("pointerleave", () => {
    if (!camInput.dragging) {
      camInput.pointerX = 0;
      camInput.pointerY = 0;
    }
  });

  viewportFrame.addEventListener("dblclick", () => {
    camInput.dragYaw = 0;
    camInput.dragPitch = 0;
    showToast("시점 초기화");
  });

  // Real local .vrm file loading (Button + Drag-and-Drop!)
  async function handleVrmFile(file) {
    if (!file) return;
    if (!file.name.toLowerCase().endsWith(".vrm")) {
      showToast(".vrm 파일만 불러올 수 있습니다");
      return;
    }
    showToast(`VRM 불러오는 중: ${file.name}...`);
    try {
      const name = await avatarStage.loadVrmFile(file);
      vrmStatusName.textContent = name;
      vrmClearBtn.classList.add("visible");
      setAvatarVisible(true, true);
      showToast(`VRM 적용 완료: ${name}`);
    } catch (err) {
      showToast(`VRM 로드 실패: ${err?.message || "파일 오류"}`);
    }
  }

  vrmUploadBtn.addEventListener("click", () => vrmFileInput.click());
  vrmFileInput.addEventListener("change", () => {
    const file = vrmFileInput.files?.[0];
    if (file) handleVrmFile(file);
    vrmFileInput.value = "";
  });

  vrmClearBtn.addEventListener("click", () => {
    avatarStage.clearVrm();
    vrmStatusName.textContent = "기본 스타일라이즈드 스탠드인";
    vrmClearBtn.classList.remove("visible");
    showToast("기본 스탠드인 아바타로 복귀했습니다");
  });

  let dragCounter = 0;
  appShell.addEventListener("dragenter", (e) => {
    e.preventDefault();
    dragCounter++;
    dropOverlay.classList.add("visible");
  });
  appShell.addEventListener("dragover", (e) => {
    e.preventDefault();
  });
  appShell.addEventListener("dragleave", () => {
    dragCounter = Math.max(0, dragCounter - 1);
    if (dragCounter === 0) dropOverlay.classList.remove("visible");
  });
  appShell.addEventListener("drop", (e) => {
    e.preventDefault();
    dragCounter = 0;
    dropOverlay.classList.remove("visible");
    const file = e.dataTransfer?.files?.[0];
    if (file) handleVrmFile(file);
  });

  // Handle WebGL context loss gracefully
  canvas.addEventListener("webglcontextlost", (e) => {
    e.preventDefault();
    showToast("WebGL 컨텍스트가 일시 중단되었습니다");
  });

  // Initial UI & viewport state
  setStyleBalance(state.styleBalance);
  setTimeOfDay(state.tod);
  syncSceneUI();
  resizeViewport();

  // ==========================================================================
  // Zero-Allocation Animation Loop
  // ==========================================================================
  let lastTime = performance.now();
  let elapsed = 0;
  let fpsAccum = 0;
  let fpsFrames = 0;
  let lastElevHudText = "";

  const compositeParams = {
    sunDirection: null,
    sunFlareColor: null,
    shadowTint: null,
    highlightTint: null,
    sunFlareStrength: 0.8,
    exposure: 1.05,
    bloomThreshold: 0.76,
    bloomStrength: 1.0,
    styleBalance: 0.78,
    vignette: 0.22,
    elapsed: 0,
  };

  function tick(now) {
    requestAnimationFrame(tick);
    const dt = Math.min(0.05, Math.max(0.001, (now - lastTime) * 0.001));
    lastTime = now;
    elapsed += dt;

    // Smoothly spring-damp interactive camera yaw & pitch
    const targetYaw = camInput.dragYaw + (state.parallaxEnabled ? camInput.pointerX * 0.24 : 0);
    const targetPitch = camInput.dragPitch + (state.parallaxEnabled ? camInput.pointerY * 0.16 : 0);
    const damp = 1.0 - Math.exp(-dt * 7.5);
    camInput.yaw += (targetYaw - camInput.yaw) * damp;
    camInput.pitch += (targetPitch - camInput.pitch) * damp;

    // Update active 3D scene
    const activeScene = scenes[state.activeSceneId];
    activeScene.update(dt, elapsed, camera, camInput);
    camera.updateProjectionMatrix();

    // Update foreground companion avatar synced with live scene lighting!
    const lighting = activeScene.getAvatarLighting();
    avatarStage.update(dt, elapsed, lighting, camera.aspect, camInput.isSlotMode, camInput);

    // Populate reused postfx params struct & render HDR + Bloom + Shinkai Composite
    const sp = activeScene.getPostParams();
    compositeParams.sunDirection = sp.sunDirection;
    compositeParams.sunFlareColor = sp.sunFlareColor;
    compositeParams.shadowTint = sp.shadowTint;
    compositeParams.highlightTint = sp.highlightTint;
    compositeParams.sunFlareStrength = sp.sunFlareStrength;
    compositeParams.exposure = sp.exposure;
    compositeParams.bloomThreshold = sp.bloomThreshold;
    compositeParams.bloomStrength = state.bloomStrength;
    compositeParams.styleBalance = state.styleBalance;
    compositeParams.vignette = sp.vignette;
    compositeParams.elapsed = elapsed;

    postfx.render(activeScene.scene, camera, compositeParams, avatarStage.overlay);

    // Sync Elevator HUD controls cleanly (avoiding unnecessary DOM writes)
    if (state.activeSceneId === "colosseum") {
      const es = scenes.colosseum.getElevatorState();
      const arrow = es.direction > 0.004 ? "▲" : es.direction < -0.004 ? "▼" : "●";
      const hudKey = `${arrow}|${es.floorCode}|${es.altitudeMeters.toFixed(1)}|${es.mode}`;
      if (hudKey !== lastElevHudText) {
        lastElevHudText = hudKey;
        elevDirArrow.textContent = arrow;
        elevFloorLabel.textContent = `${es.floorCode} ${es.floorName}`;
        elevAltLabel.textContent = `${es.altitudeMeters.toFixed(1)}m`;
        elevUpBtn.classList.toggle("active", es.mode === "up");
        elevDownBtn.classList.toggle("active", es.mode === "down");
        elevAutoBtn.classList.toggle("active", es.mode === "auto");
        elevAutoBtn.textContent = es.mode === "auto" ? "일시정지" : "자동왕복";
        if (!isScrubbingElevator) {
          elevScrubber.value = es.altitudeNorm.toFixed(3);
        }
      }
    }

    // Lightweight FPS telemetry (~2Hz)
    fpsAccum += dt;
    fpsFrames++;
    if (fpsAccum >= 0.5) {
      const fps = Math.round(fpsFrames / fpsAccum);
      fpsChip.textContent = `${fps} FPS · ${postfx.isHDR ? "HDR" : "LDR"}`;
      fpsAccum = 0;
      fpsFrames = 0;
    }
  }

  requestAnimationFrame(tick);
}

init();
