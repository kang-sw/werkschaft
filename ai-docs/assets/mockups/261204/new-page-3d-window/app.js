// UI wiring for Werkschaft Pinned Gallery 3D Terrace Window mockup.
// Connects rail page switching (with 0 FPS sleep on inactive pages),
// quick-launch card interactions, floating cost/quality controls,
// foreground terrace parallax, and live telemetry HUD.

(function () {
  "use strict";

  var doc = document;
  var plusPage = doc.getElementById("page-plus");
  var canvas = doc.getElementById("win-canvas");
  var fallbackEl = doc.getElementById("win-fallback");
  var ctrlBar = doc.getElementById("ctrl-bar");
  var ctrlGearBtn = doc.getElementById("ctrl-gear-btn");
  var ctrlPopover = doc.getElementById("ctrl-popover");
  var ctrlHideBtn = doc.getElementById("ctrl-hide-btn");
  var ctrlReopenBtn = doc.getElementById("ctrl-reopen");
  var moodSlider = doc.getElementById("mood-slider");
  var moodTag = doc.getElementById("mood-tag");
  var toastEl = doc.getElementById("demo-toast");

  var pages = Array.prototype.slice.call(doc.querySelectorAll(".gal-page"));
  var dots = Array.prototype.slice.call(doc.querySelectorAll(".gal-dot[data-page-idx]"));

  var hudStateEl = doc.getElementById("hud-state");
  var hudStateTextEl = doc.getElementById("hud-state-text");
  var hudPassEl = doc.getElementById("hud-pass");
  var hudFpsEl = doc.getElementById("hud-fps");
  var hudMsEl = doc.getElementById("hud-ms");
  var hudResEl = doc.getElementById("hud-res");

  var motionQuery = window.matchMedia ? window.matchMedia("(prefers-reduced-motion: reduce)") : null;

  var state = {
    activePage: 2, // 0: terminal, 1: files, 2: + (3D terrace window)
    scene: "rainy-night",
    tier: "balanced",
    idleThrottle: true,
    cardStyle: "tint",
    frame: true,
    mood: 0.76,
    reducedMotion: !!(motionQuery && motionQuery.matches)
  };

  var renderer = window.WsWindowShader.createWindowRenderer(canvas, {
    scene: state.scene,
    tier: state.tier,
    idleThrottle: state.idleThrottle,
    mood: state.mood,
    frame: state.frame,
    reducedMotion: state.reducedMotion
  });

  var initTel = renderer.getTelemetry();
  if (initTel.state === "fallback") {
    canvas.hidden = true;
    fallbackEl.hidden = false;
  }

  var toastTimer = 0;
  function showToast(msg) {
    toastEl.textContent = msg;
    toastEl.classList.add("show");
    if (toastTimer) window.clearTimeout(toastTimer);
    toastTimer = window.setTimeout(function () {
      toastEl.classList.remove("show");
    }, 2400);
  }

  function updateMoodLabel(val) {
    if (val < 0.28) {
      moodTag.textContent = "새벽";
    } else if (val < 0.68) {
      moodTag.textContent = "낮·노을";
    } else {
      moodTag.textContent = "밤";
    }
  }

  function setPopoverOpen(open) {
    ctrlPopover.hidden = !open;
    ctrlGearBtn.setAttribute("aria-expanded", open ? "true" : "false");
  }

  ctrlGearBtn.addEventListener("click", function (e) {
    e.stopPropagation();
    setPopoverOpen(ctrlPopover.hidden);
  });

  ctrlHideBtn.addEventListener("click", function () {
    setPopoverOpen(false);
    ctrlBar.setAttribute("data-hidden", "true");
    ctrlReopenBtn.hidden = false;
  });

  ctrlReopenBtn.addEventListener("click", function () {
    ctrlBar.setAttribute("data-hidden", "false");
    ctrlReopenBtn.hidden = true;
  });

  doc.addEventListener("click", function (e) {
    if (!ctrlPopover.hidden && !ctrlPopover.contains(e.target) && e.target !== ctrlGearBtn) {
      setPopoverOpen(false);
    }
  });

  doc.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && !ctrlPopover.hidden) {
      setPopoverOpen(false);
      ctrlGearBtn.focus();
    }
  });

  function applyPageSwitch(idx) {
    var clamped = Math.max(0, Math.min(pages.length - 1, idx));
    state.activePage = clamped;

    pages.forEach(function (pg, i) {
      var off = i - clamped;
      pg.style.setProperty("--gal-off", String(off));
      if (off === 0) {
        pg.setAttribute("data-active", "");
        pg.setAttribute("aria-hidden", "false");
      } else {
        pg.removeAttribute("data-active");
        pg.setAttribute("aria-hidden", "true");
      }
    });

    dots.forEach(function (dot, i) {
      var isAct = i === clamped;
      dot.classList.toggle("active", isAct);
      dot.setAttribute("aria-selected", isAct ? "true" : "false");
    });

    if (clamped === 2 && !doc.hidden) {
      renderer.wake();
    } else {
      renderer.sleep("비가시 절전");
    }
    refreshHud();
  }

  dots.forEach(function (dot) {
    dot.addEventListener("click", function () {
      var idx = parseInt(dot.getAttribute("data-page-idx"), 10);
      if (!isNaN(idx)) applyPageSwitch(idx);
    });
    dot.addEventListener("keydown", function (e) {
      if (e.key === "ArrowUp") {
        e.preventDefault();
        applyPageSwitch(state.activePage - 1);
        dots[state.activePage].focus();
      } else if (e.key === "ArrowDown") {
        e.preventDefault();
        applyPageSwitch(state.activePage + 1);
        dots[state.activePage].focus();
      }
    });
  });

  doc.querySelectorAll("[data-rail-step]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var step = parseInt(btn.getAttribute("data-rail-step"), 10);
      applyPageSwitch(state.activePage + step);
    });
  });

  doc.querySelectorAll("[data-jump-plus]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      applyPageSwitch(2);
    });
  });

  function bindSegmented(groupName, onSelect) {
    var btns = Array.prototype.slice.call(doc.querySelectorAll('[data-seg="' + groupName + '"]'));
    btns.forEach(function (btn) {
      btn.addEventListener("click", function () {
        var val = btn.getAttribute("data-val");
        btns.forEach(function (other) {
          other.setAttribute("aria-pressed", other === btn ? "true" : "false");
        });
        onSelect(val);
      });
    });
    return function setPressed(val) {
      btns.forEach(function (b) {
        b.setAttribute("aria-pressed", b.getAttribute("data-val") === val ? "true" : "false");
      });
    };
  }

  bindSegmented("scene", function (val) {
    state.scene = val;
    renderer.setOptions({ scene: val });
    refreshHud();
  });

  bindSegmented("tier", function (val) {
    state.tier = val;
    renderer.setOptions({ tier: val });
    refreshHud();
  });

  var setCardStylePressed = bindSegmented("card-style", function (val) {
    state.cardStyle = val;
    plusPage.setAttribute("data-card-style", val);
    renderer.markActivity();
  });

  doc.getElementById("cards-restore-btn").addEventListener("click", function () {
    state.cardStyle = "tint";
    plusPage.setAttribute("data-card-style", "tint");
    setCardStylePressed("tint");
    renderer.markActivity();
  });

  var idleBtn = doc.getElementById("toggle-idle");
  idleBtn.addEventListener("click", function () {
    state.idleThrottle = !state.idleThrottle;
    idleBtn.setAttribute("aria-pressed", state.idleThrottle ? "true" : "false");
    idleBtn.textContent = state.idleThrottle ? "유휴 절전 ON" : "상시 구동";
    renderer.setOptions({ idleThrottle: state.idleThrottle });
    refreshHud();
  });

  var frameBtn = doc.getElementById("toggle-frame");
  frameBtn.addEventListener("click", function () {
    state.frame = !state.frame;
    frameBtn.setAttribute("aria-pressed", state.frame ? "true" : "false");
    frameBtn.textContent = state.frame ? "테라스 난간 ON" : "프레임리스";
    plusPage.setAttribute("data-frame", state.frame ? "on" : "off");
    renderer.setOptions({ frame: state.frame });
    refreshHud();
  });

  moodSlider.addEventListener("input", function () {
    var val = parseFloat(moodSlider.value);
    state.mood = isNaN(val) ? 0.76 : val;
    updateMoodLabel(state.mood);
    renderer.setOptions({ mood: state.mood });
  });

  // Pointer parallax across foreground terrace balustrade, glass door jambs, and shader world
  plusPage.addEventListener("pointermove", function (e) {
    var rect = plusPage.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    var nx = ((e.clientX - rect.left) / rect.width) * 2 - 1;
    var ny = -(((e.clientY - rect.top) / rect.height) * 2 - 1);
    renderer.setPointer(nx, ny);
    plusPage.style.setProperty("--px-jamb-x", (nx * -4).toFixed(2) + "px");
    plusPage.style.setProperty("--px-jamb-y", (ny * 3).toFixed(2) + "px");
    plusPage.style.setProperty("--px-rail-x", (nx * -14).toFixed(2) + "px");
    plusPage.style.setProperty("--px-rail-y", (ny * 8).toFixed(2) + "px");
  });

  plusPage.addEventListener("pointerleave", function () {
    renderer.setPointer(0, 0);
    plusPage.style.setProperty("--px-jamb-x", "0px");
    plusPage.style.setProperty("--px-jamb-y", "0px");
    plusPage.style.setProperty("--px-rail-x", "0px");
    plusPage.style.setProperty("--px-rail-y", "0px");
  });

  // Quick-launch card interactions (matching gal-launch.js behavior)
  var webBtn = doc.getElementById("launch-web");
  var webForm = doc.getElementById("gal-launch-form");
  var webInput = doc.getElementById("gal-web-input");
  var webGo = doc.getElementById("gal-web-go");

  function setWebFormOpen(open) {
    webForm.hidden = !open;
    webBtn.setAttribute("aria-expanded", open ? "true" : "false");
    if (open) webInput.focus();
  }

  doc.getElementById("launch-term").addEventListener("click", function () {
    setWebFormOpen(false);
    showToast("새 터미널: 실제 대시보드에서는 새 터미널 카드가 이 페이지에 고정됩니다");
  });

  doc.getElementById("launch-files").addEventListener("click", function () {
    setWebFormOpen(false);
    showToast("새 파일 탐색기: 실제 대시보드에서는 파일 탐색기 카드가 이 페이지에 고정됩니다");
  });

  webBtn.addEventListener("click", function () {
    setWebFormOpen(webForm.hidden);
  });

  function submitWebForm() {
    var val = (webInput.value || "").trim();
    if (!val) {
      webInput.focus();
      return;
    }
    showToast("새 웹 카드(" + val + "): 데모 미리보기에서는 고정 동작을 시뮬레이션합니다");
    webInput.value = "";
    setWebFormOpen(false);
  }

  webGo.addEventListener("click", submitWebForm);
  webInput.addEventListener("keydown", function (e) {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") {
      e.preventDefault();
      submitWebForm();
    } else if (e.key === "Escape") {
      e.preventDefault();
      setWebFormOpen(false);
      webBtn.focus();
    }
  });

  doc.addEventListener("visibilitychange", function () {
    if (doc.hidden) {
      renderer.sleep("탭 비활성 절전");
    } else if (state.activePage === 2) {
      renderer.wake();
    }
    refreshHud();
  });

  if (motionQuery && typeof motionQuery.addEventListener === "function") {
    motionQuery.addEventListener("change", function (e) {
      state.reducedMotion = !!e.matches;
      renderer.setOptions({ reducedMotion: state.reducedMotion });
      refreshHud();
    });
  }

  function refreshHud() {
    var tel = renderer.getTelemetry();
    hudStateEl.setAttribute("data-state", tel.state);

    if (tel.state === "sleep") {
      hudStateTextEl.textContent = "SLEEP (0 fps · " + (tel.reason || "비가시 절전") + ")";
    } else if (tel.state === "idle") {
      hudStateTextEl.textContent = "IDLE (" + tel.targetFps + " fps 절전)";
    } else if (tel.state === "fallback") {
      hudStateTextEl.textContent = "FALLBACK (" + (tel.reason || "WebGL2 미지원") + ")";
    } else {
      hudStateTextEl.textContent = tel.reducedMotion
        ? "ACTIVE · 동작 축소"
        : "ACTIVE (" + tel.targetFps + " fps 상한)";
    }

    hudPassEl.textContent = tel.passLabel;
    hudFpsEl.textContent = tel.state === "sleep" || tel.state === "fallback"
      ? "0.0 fps"
      : tel.fps.toFixed(1) + " fps";
    hudMsEl.textContent = tel.state === "sleep" || tel.state === "fallback"
      ? "0.00 ms"
      : tel.submitMs.toFixed(2) + " ms";
    hudResEl.textContent =
      tel.width + "×" + tel.height + " · DPR " + tel.dpr.toFixed(2) + " · " + tel.scale.toFixed(2) + "×";
  }

  updateMoodLabel(state.mood);
  applyPageSwitch(2);
  window.setInterval(refreshHud, 220);
})();
