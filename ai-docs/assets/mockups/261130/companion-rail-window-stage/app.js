/* Wiring: the window bay is appended to .rlist right after "미등록 워크스페이스 (0)",
   so its frame scrolls 1:1 with the list. Each frame we measure where the glass
   pane sits relative to the rail edge (uWinRect / uWinOff) and shade only its
   visible rows; scroll velocity/acceleration drive the bust's SpringBone. */
(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };
  var rlist = $("rlist"), bustCanvas = $("crs-bust"), slot = $("rail-companion-slot");

  CrsRail.build(rlist);

  // floor-attached window bay: wall strip, lintel, jambs, glass pane, sill
  var bay = document.createElement("div");
  bay.className = "crs-bay";
  bay.id = "crs-bay";
  bay.setAttribute("aria-hidden", "true");
  bay.setAttribute("data-preset", "0");
  bay.setAttribute("data-frame", "on");
  bay.innerHTML =
    '<div class="crs-lintel"><span class="crs-floor" id="crs-floor">24F</span></div>' +
    '<div class="crs-jamb l"></div>' +
    '<div class="crs-aperture" id="crs-aperture"><canvas class="crs-gl" id="crs-gl"></canvas><div class="crs-bezel"></div></div>' +
    '<div class="crs-jamb r"></div>' +
    '<div class="crs-sill"></div>';
  rlist.appendChild(bay);
  var aperture = $("crs-aperture"), glCanvas = $("crs-gl"), floorEl = $("crs-floor");

  var state = { preset: 0, frame: true, bounce: true, strength: 1, auto: false };
  var backdrop = CrsBackdrop.create(glCanvas);
  var companion = CrsCompanion.create(bustCanvas);
  var HORIZON = 0.54;                      // far-layer horizon, in pane heights at rest
  var K = { near: 0.78, mid: 0.42, far: 0.10 };

  if (!backdrop.ok) {
    var note = document.createElement("div");
    note.className = "crs-gl-fallback";
    note.textContent = backdrop.message || "WebGL 셰이더를 초기화하지 못해 배경을 생략했습니다";
    slot.appendChild(note);
  }

  // sizing -------------------------------------------------------------------
  function resize() {
    var ratio = Math.min(window.devicePixelRatio || 1, 2);
    backdrop.resize(aperture.clientWidth, aperture.clientHeight, Math.min(ratio, 1.5));   // soft scenery; cap fill cost
    companion.resize(slot.clientWidth, slot.clientHeight, ratio);
  }
  if (window.ResizeObserver) { var ro = new ResizeObserver(resize); ro.observe(aperture); ro.observe(slot); }
  window.addEventListener("resize", resize);
  resize();

  // controls -----------------------------------------------------------------
  Array.prototype.forEach.call(document.querySelectorAll(".crs-preset"), function (b) {
    b.addEventListener("click", function () {
      state.preset = +b.dataset.preset;
      bay.setAttribute("data-preset", String(state.preset));
      Array.prototype.forEach.call(document.querySelectorAll(".crs-preset"), function (o) { o.setAttribute("aria-pressed", String(o === b)); });
    });
  });
  function toggle(id, key, after) {
    var el = $(id);
    el.addEventListener("click", function () {
      state[key] = !state[key];
      el.setAttribute("aria-checked", String(state[key]));
      if (after) after();
    });
  }
  toggle("sw-frame", "frame", function () { bay.setAttribute("data-frame", state.frame ? "on" : "off"); });
  toggle("sw-bounce", "bounce");
  var rg = $("rg-inertia"), outI = $("out-inertia");
  rg.addEventListener("input", function () { state.strength = rg.value / 100; outI.textContent = rg.value + "%"; });

  // time of day: follows the real local clock until the user scrubs or picks a preset
  var tod = { live: true, h: 12, target: 12 };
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

  // scrolling ----------------------------------------------------------------
  function maxScroll() { return Math.max(0, rlist.scrollHeight - rlist.clientHeight); }
  // "mid" parks the lintel halfway up the floor space, so half the window shows
  function jumpTarget(k) {
    var m = maxScroll();
    return k === "top" ? 0 : k === "mid" ? Math.max(0, m - bay.offsetHeight * 0.5) : m;
  }
  var autoBtn = $("btn-auto"), autoT = 0, AUTO_PERIOD = 9;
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
  autoBtn.addEventListener("click", function () { setAuto(!state.auto); });
  ["wheel", "pointerdown", "touchstart", "keydown"].forEach(function (ev) {
    rlist.addEventListener(ev, function () { if (state.auto) setAuto(false); }, { passive: true });
  });
  Array.prototype.forEach.call(document.querySelectorAll("[data-jump]"), function (b) {
    b.addEventListener("click", function () {
      setAuto(false);
      rlist.scrollTo({ top: jumpTarget(b.dataset.jump), behavior: "smooth" });
    });
  });

  // optional deep-link for whiteboard captures: #preset=b&scroll=mid&frame=off&tod=18.25&auto=1
  (function applyHash() {
    var h = {};
    String(location.hash || "").replace(/^#/, "").split("&").forEach(function (kv) { var p = kv.split("="); if (p[0]) h[p[0]] = p[1] || ""; });
    var pi = { a: 0, b: 1, c: 2 }[String(h.preset || "").toLowerCase()];
    if (pi != null) { var pb = document.querySelector('.crs-preset[data-preset="' + pi + '"]'); if (pb) pb.click(); }
    if (h.frame === "off") $("sw-frame").click();
    if (h.scroll) rlist.scrollTop = /^(top|mid|bottom)$/.test(h.scroll) ? jumpTarget(h.scroll) : +h.scroll || 0;
    if (h.auto === "1") setAuto(true);
    if (h.tod && isFinite(+h.tod)) { setTod(+h.tod, false, true); markTod(null); }
  })();

  // loop ---------------------------------------------------------------------
  var last = performance.now(), lastSt = rlist.scrollTop, cam = rlist.scrollTop;
  var vS = 0, vPrev = 0, aS = 0, time = 0;
  var fpsN = 0, fpsT = 0, fps = 0, uiT = 0, floorTxt = "";
  var rd = { vy: $("rd-vy"), alt: $("rd-alt"), rev: $("rd-rev"), fps: $("rd-fps"), bvy: $("bar-vy"), brev: $("bar-rev"),
    ln: $("lx-near"), lm: $("lx-mid"), lf: $("lx-far"), vn: $("lv-near"), vm: $("lv-mid"), vf: $("lv-far") };
  var pane = { visible: 0, h: 1, off: 1 };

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
    cam += (st - cam) * (1 - Math.exp(-dt * 9));        // eye height eases (sea perspective, floor readout)
    var norm = m > 0 ? Math.min(1, Math.max(0, cam / m)) : 0;

    // where is the glass pane relative to the rail edge? (exact, undamped: the frame is 1:1)
    var lr = rlist.getBoundingClientRect(), ar = aperture.getBoundingClientRect();
    var apH = Math.max(1, ar.height), apW = Math.max(1, ar.width);
    var hiddenBelow = Math.max(0, ar.bottom - lr.bottom);              // pane rows still under the rail edge
    var hiddenAbove = Math.max(0, lr.top - ar.top);
    var visible = Math.max(0, apH - hiddenBelow - hiddenAbove);
    var winOff = Math.max(0, m - st) / apH;                            // 0 = pane at rest (list fully scrolled)
    pane.visible = visible; pane.h = apH; pane.off = winOff;

    stepTod(dt);
    if (visible > 0) {
      backdrop.render({
        preset: state.preset, time: time, timeOfDay: tod.h, frame: state.frame,
        winRect: [ar.left - lr.left, lr.bottom - ar.bottom, apW, apH], winOff: winOff,
        norm: norm, scrollPx: st, horizonY: HORIZON, visFrom: hiddenBelow
      });
    }
    // platform motion in the character frame is a scaled copy of the rail scroll
    companion.step(dt, { v: vS * 0.35, a: aS * 0.35, strength: state.strength, bounce: state.bounce, preset: state.preset, frame: state.frame });
    companion.draw();

    fpsN++; fpsT += dt;
    if (fpsT >= 0.5) { fps = fpsN / fpsT; fpsN = 0; fpsT = 0; }
    uiT += dt;
    if (uiT >= 0.08) {
      uiT = 0;
      var floor = Math.round(24 - norm * 22);
      var ft = floor + "F" + (vS > 25 ? " ▼" : vS < -25 ? " ▲" : "");
      if (ft !== floorTxt) { floorTxt = ft; floorEl.textContent = ft; }
      rd.vy.textContent = (vS >= 0 ? "+" : "") + Math.round(vS) + " px/s";
      rd.bvy.style.width = Math.min(100, Math.abs(vS) / 30) + "%";
      rd.alt.textContent = floor + "F · 시선 " + (HORIZON + (1 - K.far) * winOff).toFixed(3);
      rd.rev.textContent = Math.round(visible) + " / " + Math.round(apH) + " px";
      rd.brev.style.width = (visible / apH * 100).toFixed(1) + "%";
      rd.fps.textContent = fps ? fps.toFixed(0) : "—";
      var hh = Math.floor(tod.h), mm = Math.floor((tod.h - hh) * 60);
      todClock.textContent = (hh < 10 ? "0" : "") + hh + ":" + (mm < 10 ? "0" : "") + mm;
      todPhase.textContent = (tod.live ? "실시간 · " : "") + phaseOf(tod.h);
      if (document.activeElement !== rgTod) rgTod.value = String(tod.h);
      // screen travel of each layer since the pane started to rise (frame = rise px)
      var rise = Math.max(0, Math.min(apH, (1 - winOff) * apH));
      [["n", "near"], ["m", "mid"], ["f", "far"]].forEach(function (L) {
        var px = K[L[1]] * rise;
        rd["l" + L[0]].style.width = (px / apH * 100).toFixed(1) + "%";
        rd["v" + L[0]].textContent = Math.round(px) + "px";
      });
    }
    requestAnimationFrame(frame);
  }
  requestAnimationFrame(frame);

  // capture hook (read-only): lets a headless probe verify that nothing is painted over the rows
  window.CrsProbe = function () {
    var lr = rlist.getBoundingClientRect(), br = bay.getBoundingClientRect(), ar = aperture.getBoundingClientRect();
    var unreg = rlist.querySelector(".rws.unreg");
    var ur = unreg ? unreg.getBoundingClientRect() : null;
    return { st: rlist.scrollTop, max: maxScroll(), listTop: lr.top, listBottom: lr.bottom, unregBottom: ur && ur.bottom,
      bayTop: br.top, paneTop: ar.top, paneBottom: ar.bottom, visible: pane.visible, off: pane.off, fallback: !backdrop.ok };
  };
})();
