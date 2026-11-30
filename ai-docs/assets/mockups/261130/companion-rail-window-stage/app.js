/* Wiring: rail scroll -> damped camera (uScrollNorm / uScrollPx / uHorizonY /
   uReveal) for the backdrop, and scroll velocity/acceleration -> SpringBone
   perturbation for the bust. Controls, auto-scroll demo, live readouts. */
(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };
  var rail = $("rail"), rlist = $("rlist"), panel = $("rail-session-panel");
  var glCanvas = $("crs-gl"), bustCanvas = $("crs-bust"), slot = $("rail-companion-slot");

  CrsRail.build(rlist);

  var state = { preset: 0, frame: true, bounce: true, strength: 1, layer: "behind", auto: false };
  var backdrop = CrsBackdrop.create(glCanvas);
  var companion = CrsCompanion.create(bustCanvas);

  if (!backdrop.ok) {
    var note = document.createElement("div");
    note.className = "crs-gl-fallback";
    note.textContent = backdrop.message || "WebGL 셰이더를 초기화하지 못해 배경을 생략했습니다";
    slot.appendChild(note);
  }

  // sizing -------------------------------------------------------------------
  var dims = { slotH: 240, overhang: 44, glH: 284, w: 280 };
  function cssPx(name, fallback) {
    var v = parseFloat(getComputedStyle(rail).getPropertyValue(name));
    return isFinite(v) ? v : fallback;
  }
  function resize() {
    var ratio = Math.min(window.devicePixelRatio || 1, 2);
    dims.slotH = cssPx("--companion-slot", 240);
    dims.overhang = cssPx("--gl-overhang", 44);
    dims.w = panel.clientWidth;
    dims.glH = dims.slotH + dims.overhang;
    backdrop.resize(dims.w, dims.glH, Math.min(ratio, 1.5));   // backdrop is soft; cap fill cost
    companion.resize(slot.clientWidth, slot.clientHeight, ratio);
  }
  if (window.ResizeObserver) new ResizeObserver(resize).observe(panel);
  window.addEventListener("resize", resize);
  resize();

  // controls -----------------------------------------------------------------
  Array.prototype.forEach.call(document.querySelectorAll(".crs-preset"), function (b) {
    b.addEventListener("click", function () {
      state.preset = +b.dataset.preset;
      Array.prototype.forEach.call(document.querySelectorAll(".crs-preset"), function (o) { o.setAttribute("aria-pressed", String(o === b)); });
    });
  });
  function toggle(id, key) {
    var el = $(id);
    el.addEventListener("click", function () {
      state[key] = !state[key];
      el.setAttribute("aria-checked", String(state[key]));
    });
  }
  toggle("sw-frame", "frame");
  toggle("sw-bounce", "bounce");
  Array.prototype.forEach.call(document.querySelectorAll("#seg-layer button"), function (b) {
    b.addEventListener("click", function () {
      state.layer = b.dataset.v;
      rail.setAttribute("data-gl-layer", state.layer);
      Array.prototype.forEach.call(document.querySelectorAll("#seg-layer button"), function (o) { o.setAttribute("aria-pressed", String(o === b)); });
    });
  });
  var rg = $("rg-inertia"), outI = $("out-inertia");
  rg.addEventListener("input", function () { state.strength = rg.value / 100; outI.textContent = rg.value + "%"; });

  // time of day: follows the real local clock until the user scrubs or picks a preset
  var tod = { live: true, h: 12 };
  var rgTod = $("rg-tod"), todClock = $("tod-clock"), todPhase = $("tod-phase");
  var todBtns = document.querySelectorAll("#tod-quick [data-tod]");
  function nowHours() { var d = new Date(); return d.getHours() + d.getMinutes() / 60 + d.getSeconds() / 3600; }
  function phaseOf(h) {
    return h >= 5.5 && h < 7.75 ? "새벽" : h >= 7.75 && h < 16.75 ? "낮" : h >= 16.75 && h < 19.5 ? "노을" : h >= 19.5 && h < 20.5 ? "황혼" : "밤";
  }
  function markTod(btn) { Array.prototype.forEach.call(todBtns, function (o) { o.setAttribute("aria-pressed", String(o === btn)); }); }
  // quick buttons glide to the target hour (shorter way round the clock); the slider is immediate
  function setTod(h, live, immediate) {
    tod.live = live; tod.target = ((h % 24) + 24) % 24;
    if (immediate) tod.h = tod.target;
  }
  function stepTod(dt) {
    if (tod.live) tod.target = nowHours();
    var d = tod.target - tod.h;
    if (d > 12) d -= 24; else if (d < -12) d += 24;
    tod.h = (((tod.h + d * (1 - Math.exp(-dt * 3.2))) % 24) + 24) % 24;
    if (Math.abs(d) < 0.002) tod.h = tod.target;
  }
  rgTod.addEventListener("input", function () { setTod(+rgTod.value, false, true); markTod(null); });
  Array.prototype.forEach.call(todBtns, function (b) {
    b.addEventListener("click", function () {
      if (b.dataset.tod === "now") setTod(nowHours(), true); else setTod(+b.dataset.tod, false);
      markTod(b);
    });
  });
  setTod(nowHours(), true, true);

  function maxScroll() { return Math.max(0, rlist.scrollHeight - rlist.clientHeight); }
  var autoBtn = $("btn-auto"), autoT = 0;
  function setAuto(on) {
    state.auto = on;
    autoBtn.setAttribute("aria-pressed", String(on));
    autoBtn.querySelector("span").textContent = on ? "자동 스크롤 중지" : "자동 스크롤 데모 (위↔아래 왕복)";
    if (on) {
      // start the ping-pong phase at the current position so there is no jump
      var m = maxScroll(), r = m > 0 ? rlist.scrollTop / m : 0;
      autoT = Math.acos(1 - 2 * Math.min(1, Math.max(0, r))) / (2 * Math.PI) * AUTO_PERIOD;
    }
  }
  var AUTO_PERIOD = 9;
  autoBtn.addEventListener("click", function () { setAuto(!state.auto); });
  ["wheel", "pointerdown", "touchstart", "keydown"].forEach(function (ev) {
    rlist.addEventListener(ev, function () { if (state.auto) setAuto(false); }, { passive: true });
  });
  Array.prototype.forEach.call(document.querySelectorAll("[data-jump]"), function (b) {
    b.addEventListener("click", function () {
      setAuto(false);
      var m = maxScroll(), k = b.dataset.jump;
      rlist.scrollTo({ top: k === "top" ? 0 : k === "mid" ? m * 0.5 : m, behavior: "smooth" });
    });
  });

  // optional deep-link for whiteboard captures: #preset=b&scroll=bottom&frame=off&layer=front
  (function applyHash() {
    var h = {};
    String(location.hash || "").replace(/^#/, "").split("&").forEach(function (kv) { var p = kv.split("="); if (p[0]) h[p[0]] = p[1] || ""; });
    var pi = { a: 0, b: 1, c: 2 }[String(h.preset || "").toLowerCase()];
    if (pi != null) { var pb = document.querySelector('.crs-preset[data-preset="' + pi + '"]'); if (pb) pb.click(); }
    if (h.frame === "off") $("sw-frame").click();
    if (h.layer === "front") { var lb = document.querySelector('#seg-layer button[data-v="front"]'); if (lb) lb.click(); }
    if (h.scroll) {
      var m = maxScroll();
      rlist.scrollTop = h.scroll === "bottom" ? m : h.scroll === "mid" ? m * 0.5 : 0;
    }
    if (h.auto === "1") setAuto(true);
    if (h.tod && isFinite(+h.tod)) { setTod(+h.tod, false, true); markTod(null); }
  })();

  // loop ---------------------------------------------------------------------
  var last = performance.now(), lastSt = rlist.scrollTop, cam = rlist.scrollTop;
  var vS = 0, vPrev = 0, aS = 0, time = 0;
  var fpsN = 0, fpsT = 0, fps = 0, uiT = 0;
  var rd = { vy: $("rd-vy"), alt: $("rd-alt"), rev: $("rd-rev"), fps: $("rd-fps"), bvy: $("bar-vy"), brev: $("bar-rev"),
    ln: $("lx-near"), lm: $("lx-mid"), lf: $("lx-far"), vn: $("lv-near"), vm: $("lv-mid"), vf: $("lv-far") };

  function computeReveal(scrollPx) {
    var lastEl = rlist.lastElementChild;
    if (!lastEl) return 1;
    var rowsEnd = lastEl.offsetTop + lastEl.offsetHeight - scrollPx;   // in rlist client coords
    var slotTop = rlist.clientHeight - dims.slotH;
    var covered = rowsEnd - slotTop;
    var r = 1 - Math.min(1, Math.max(0, covered / dims.slotH));
    return r * r * (3 - 2 * r);
  }

  function frame(now) {
    var dt = Math.min(0.05, Math.max(0.001, (now - last) / 1000));
    last = now; time += dt;

    var m = maxScroll();
    if (state.auto && m > 0) {
      autoT += dt;
      rlist.scrollTop = m * (0.5 - 0.5 * Math.cos(2 * Math.PI * autoT / AUTO_PERIOD));
    }
    var st = rlist.scrollTop;
    var raw = (st - lastSt) / dt; lastSt = st;
    vS += (raw - vS) * (1 - Math.exp(-dt * 14));
    var aRaw = (vS - vPrev) / dt; vPrev = vS;
    aS += (aRaw - aS) * (1 - Math.exp(-dt * 12));
    cam += (st - cam) * (1 - Math.exp(-dt * 9));        // camera mass: backdrop trails the rows slightly

    var norm = m > 0 ? Math.min(1, Math.max(0, cam / m)) : 0;
    var horizon = 0.40 + 0.08 * norm;
    var reveal = computeReveal(cam);
    var feather = Math.min(0.6, (dims.overhang + 36) / dims.glH);

    stepTod(dt);
    backdrop.render({
      preset: state.preset, time: time, timeOfDay: tod.h, scrollNorm: norm, scrollPx: cam, horizonY: horizon,
      reveal: reveal, frame: state.frame, baseAlpha: state.layer === "front" ? 0.34 : 0.62, feather: feather
    });
    // platform motion in the character frame is a scaled copy of the rail scroll
    companion.step(dt, { v: vS * 0.35, a: aS * 0.35, strength: state.strength, bounce: state.bounce, preset: state.preset, frame: state.frame });
    companion.draw();

    fpsN++; fpsT += dt;
    if (fpsT >= 0.5) { fps = fpsN / fpsT; fpsN = 0; fpsT = 0; }
    uiT += dt;
    if (uiT >= 0.08) {
      uiT = 0;
      rd.vy.textContent = (vS >= 0 ? "+" : "") + Math.round(vS) + " px/s";
      rd.bvy.style.width = Math.min(100, Math.abs(vS) / 30) + "%";
      var floor = Math.round(24 - norm * 22);
      rd.alt.textContent = floor + "F · 시선 " + horizon.toFixed(3);
      rd.rev.textContent = reveal.toFixed(2);
      rd.brev.style.width = (reveal * 100).toFixed(1) + "%";
      rd.fps.textContent = fps ? fps.toFixed(0) : "—";
      var hh = Math.floor(tod.h), mm = Math.floor((tod.h - hh) * 60);
      todClock.textContent = (hh < 10 ? "0" : "") + hh + ":" + (mm < 10 ? "0" : "") + mm;
      todPhase.textContent = (tod.live ? "실시간 · " : "") + phaseOf(tod.h);
      if (document.activeElement !== rgTod) rgTod.value = String(tod.h);
      var near = 0.46 * norm, mid = 0.20 * norm, far = 0.08 * norm;
      rd.ln.style.width = (near / 0.46 * 100) + "%"; rd.vn.textContent = near.toFixed(2);
      rd.lm.style.width = (mid / 0.46 * 100) + "%"; rd.vm.textContent = mid.toFixed(2);
      rd.lf.style.width = (far / 0.46 * 100) + "%"; rd.vf.textContent = far.toFixed(2);
    }
    requestAnimationFrame(frame);
  }
  requestAnimationFrame(frame);
})();
