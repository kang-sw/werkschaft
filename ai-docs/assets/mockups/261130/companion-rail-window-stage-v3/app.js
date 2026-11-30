/* v3 wiring: the borderless window bay is appended to .rlist right after
   "미등록 워크스페이스 (0)", so it scrolls 1:1 with the list. Both the window
   opening (D px) and the camera elevation (elev = D/apH) track scrollTop 1:1
   with zero lag (synced on scroll + rAF), while only the companion SpringBone
   physics remain damped. The shader renders only when the pane intersects the
   list viewport (IntersectionObserver, root rlist), at the chosen FPS cap. */
(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };
  var rail = $("rail"), rlist = $("rlist"), bustCanvas = $("crs-bust"), slot = $("rail-companion-slot");

  CrsRail.build(rlist);

  var bay = document.createElement("div");
  bay.className = "crs-bay";
  bay.id = "crs-bay";
  bay.setAttribute("aria-hidden", "true");
  bay.setAttribute("data-hair", "on");
  bay.innerHTML = '<div class="crs-aperture" id="crs-aperture"><canvas class="crs-gl" id="crs-gl"></canvas></div>';
  rlist.appendChild(bay);
  var aperture = $("crs-aperture"), glCanvas = $("crs-gl");

  var DPR_CAP = 1.25;
  var PRESET_KEYS = ["ocean", "meadow", "city", "cloud", "forest", "earth"];
  // the bust's rim light / breeze reuse the v2 companion presets
  var COMPANION = [
    { preset: 1, frame: true },
    { preset: 2, frame: true },
    { preset: 0, frame: false },
    { preset: 0, frame: false },
    { preset: 2, frame: true },
    { preset: 1, frame: false }
  ];
  var TECH = [
    ["바다 · 해석적 수면", "레이마치 없이 수면 y = 0과 시선 광선의 교차 <code>t = ro.y / −rd.y</code>를 바로 구합니다. 6옥타브 <code>exp(sin−1)</code> 날카로운 물결의 기울기로 법선을 만들고, 픽셀 풋프린트에 따라 고주파 옥타브를 페이드해 지평선 모아레를 막습니다. Schlick 프레넬 반사와 해·달 반짝임 길, 지평선 안개가 이어집니다."],
    ["초원 · 3D 인스턴싱 풀잎", "지형 높이장 <code>meadowH(xz)</code>를 레이마치하며 정확한 <code>gl_FragDepth</code>를 기록한 뒤, 동일한 비대칭 창 투영으로 <b>7,600개 3D 뾰족 삼각형 풀잎</b>(5삼각형/개)과 <b>240개 3D 들꽃</b>, <b>90개 꽃가루·반딧불</b>을 <code>drawElementsInstanced</code>로 올립니다. 바람 파동에 따라 <code>t²</code> 곡선으로 휘고, 뿌리 AO·반투명 끝단 산란·구름 그림자가 지형과 픽셀 단위로 맞물립니다."],
    ["도시 야경 · 3D 폴리곤 빌딩숲", "반사하는 중앙 강·대로 평면 위에 <b>3D 인스턴싱 고층 빌딩·셋백·옥상 첨탑</b>과 <b>항공 장애등·이동 차량 헤드/테일라이트</b>를 깊이 테스트로 배치합니다. 절차적 파사드 셰이더가 유리 커튼월·석재 격자·방별 텅스텐/시안 창문 조명을 24시간 시각에 맞춰 자동 점등하며, 위로 스크롤하면 중층 테라스에서 빌딩 옥상 너머로 엘리베이터처럼 상승합니다."],
    ["운해 · 깊이 슬라이스", "운해 윗면 아래 7개 수평 평면을 원근 교차해 도메인 왜곡 FBM 밀도를 앞→뒤로 합성합니다(불투명해지면 조기 종료). Henyey–Greenstein 전방 산란으로 구름 가장자리에 은빛 테두리가 생기고, 거리 24의 산맥은 운해를 뚫고 솟아 보입니다. 해 주변 빛내림, 밤에는 별과 오로라가 나타납니다."],
    ["숲속 · 3D 침엽수·양치 군락", "이끼 낀 계곡 지형 <code>forestH(xz)</code>와 햇살 빛내림 위에 <b>176그루 3D 테이퍼 줄기</b>, <b>~1,000층 뾰족 삼각형 소나무 가지 단</b>(9갈래 입체 잎단/층), <b>3,200개 숲 바닥 양치·풀잎</b>, <b>80개 햇살 먼지·반딧불</b>을 인스턴싱으로 그립니다. 스크롤을 올리면 이끼 바닥에서 바람에 흔들리는 수관층 높이로 올라가며 숲 아래를 내려다봅니다."],
    ["우주 지구 · 저궤도 3D 행성", "저궤도(LEO) 관측창 시점에서 3D 구체 지구를 해석적으로 교차합니다. 3D 노이즈 대륙·산맥 기복 법선·해양 수심/태양 반사·극지방 빙하·표면 그림자를 드리우는 회전 구름층, 6스텝 레일리/미(Rayleigh/Mie) 푸른 대기 테두리와 붉은 일출·일몰 경계선, 밤 반구의 황금빛 도시 불빛 군집, 심우주 은하수·3D 별빛이 24시간 태양각에 따라 회전합니다."]
  ];

  var state = { preset: 0, bust: true, hair: true, bounce: true, strength: 1, auto: false, cap: 30 };
  var scenes = CrsScenes.create(glCanvas);
  var companion = CrsCompanion.create(bustCanvas);

  if (!scenes.ok) {
    var note = document.createElement("div");
    note.className = "crs-gl-fallback";
    note.textContent = scenes.message || "WebGL 셰이더를 초기화하지 못해 배경을 생략했습니다";
    slot.appendChild(note);
  }

  // sizing -------------------------------------------------------------------
  var dprUsed = 1, dprDevice = 1;
  function resize() {
    dprDevice = window.devicePixelRatio || 1;
    dprUsed = Math.min(dprDevice, DPR_CAP);
    scenes.resize(aperture.clientWidth, aperture.clientHeight, dprUsed);
    companion.resize(slot.clientWidth, slot.clientHeight, Math.min(dprDevice, 2));
    dirty = true;
  }
  var dirty = true;
  if (window.ResizeObserver) { var ro = new ResizeObserver(resize); ro.observe(aperture); ro.observe(slot); }
  window.addEventListener("resize", resize);
  resize();

  // offscreen pause: the pane only renders while it intersects the list viewport
  var inView = true;
  if (window.IntersectionObserver) {
    var io = new IntersectionObserver(function (entries) {
      entries.forEach(function (en) { inView = en.isIntersecting && en.intersectionRatio > 0; });
    }, { root: rlist, threshold: [0, 0.01, 0.5, 1] });
    io.observe(aperture);
  }

  // controls -----------------------------------------------------------------
  var techTitle = $("tech-title"), techBody = $("tech-body");
  function setPreset(i) {
    state.preset = i;
    Array.prototype.forEach.call(document.querySelectorAll(".crs-preset"), function (o) { o.setAttribute("aria-pressed", String(+o.dataset.preset === i)); });
    techTitle.textContent = "기법 · " + TECH[i][0];
    techBody.innerHTML = TECH[i][1];
    dirty = true;
  }
  Array.prototype.forEach.call(document.querySelectorAll(".crs-preset"), function (b) {
    b.addEventListener("click", function () { setPreset(+b.dataset.preset); });
  });
  window.addEventListener("keydown", function (e) {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    var tag = (e.target && e.target.tagName) || "";
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;
    if (/^[1-6]$/.test(e.key)) setPreset(+e.key - 1);
  });
  setPreset(0);
  function toggle(id, key, after) {
    var el = $(id);
    el.addEventListener("click", function () {
      state[key] = !state[key];
      el.setAttribute("aria-checked", String(state[key]));
      if (after) after();
    });
  }
  toggle("sw-bust", "bust", function () { rail.setAttribute("data-bust", state.bust ? "on" : "off"); if (state.bust) resize(); });
  toggle("sw-hair", "hair", function () { bay.setAttribute("data-hair", state.hair ? "on" : "off"); });
  toggle("sw-bounce", "bounce");
  var rg = $("rg-inertia"), outI = $("out-inertia");
  rg.addEventListener("input", function () { state.strength = rg.value / 100; outI.textContent = rg.value + "%"; });
  var capBtns = document.querySelectorAll("#seg-cap [data-cap]");
  function setCap(c) {
    state.cap = c;
    Array.prototype.forEach.call(capBtns, function (o) { o.setAttribute("aria-pressed", String(+o.dataset.cap === c)); });
  }
  Array.prototype.forEach.call(capBtns, function (b) { b.addEventListener("click", function () { setCap(+b.dataset.cap); }); });

  // time of day: follows the real local clock until the user scrubs or picks a preset
  var tod = { live: true, h: 12, target: 12 };
  var rgTod = $("rg-tod"), todClock = $("tod-clock"), todPhase = $("tod-phase");
  var todBtns = document.querySelectorAll("#tod-quick [data-tod]");
  function nowHours() { var d = new Date(); return d.getHours() + d.getMinutes() / 60 + d.getSeconds() / 3600; }
  function phaseOf(h) {
    return h >= 5.5 && h < 7.75 ? "새벽" : h >= 7.75 && h < 16.75 ? "낮" : h >= 16.75 && h < 19.5 ? "노을" : h >= 19.5 && h < 20.5 ? "황혼" : "밤";
  }
  function markTod(btn) { Array.prototype.forEach.call(todBtns, function (o) { o.setAttribute("aria-pressed", String(o === btn)); }); }
  function setTod(h, live, immediate) {
    tod.live = live; tod.target = ((h % 24) + 24) % 24;
    if (immediate) tod.h = tod.target;
  }
  // quick buttons glide to the target hour (shorter way round the clock); the slider is immediate
  function stepTod(dt) {
    if (tod.live) tod.target = nowHours();
    var d = tod.target - tod.h;
    if (d > 12) d -= 24; else if (d < -12) d += 24;
    tod.h = (((tod.h + d * (1 - Math.exp(-dt * 3.2))) % 24) + 24) % 24;
    if (Math.abs(d) < 0.002) tod.h = tod.target;
    return Math.abs(d) > 0.0005;
  }
  rgTod.addEventListener("input", function () { setTod(+rgTod.value, false, true); markTod(null); dirty = true; });
  Array.prototype.forEach.call(todBtns, function (b) {
    b.addEventListener("click", function () {
      if (b.dataset.tod === "now") setTod(nowHours(), true); else setTod(+b.dataset.tod, false);
      markTod(b);
    });
  });
  setTod(nowHours(), true, true);

  // scrolling ----------------------------------------------------------------
  function maxScroll() { return Math.max(0, rlist.scrollHeight - rlist.clientHeight); }
  // "중간" parks the pane halfway down the floor space, so half the window shows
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

  // deep-link for whiteboard captures: #preset=city&scroll=mid&tod=18.4&bust=off&hair=off&cap=60&auto=1
  (function applyHash() {
    var h = {};
    String(location.hash || "").replace(/^#/, "").split("&").forEach(function (kv) { var p = kv.split("="); if (p[0]) h[p[0]] = decodeURIComponent(p[1] || ""); });
    var rawP = String(h.preset || "").toLowerCase();
    if (rawP === "rain") rawP = "city";
    var pi = PRESET_KEYS.indexOf(rawP);
    if (pi < 0 && /^[1-6]$/.test(rawP)) pi = +rawP - 1;
    if (pi >= 0) setPreset(pi);
    if (h.bust === "off") $("sw-bust").click();
    if (h.hair === "off") $("sw-hair").click();
    if (h.cap === "60") setCap(60);
    if (h.scroll) rlist.scrollTop = /^(top|mid|bottom)$/.test(h.scroll) ? jumpTarget(h.scroll) : +h.scroll || 0;
    if (h.auto === "1") setAuto(true);
    if (h.tod && isFinite(+h.tod)) { setTod(+h.tod, false, true); markTod(null); }
  })();

  // HUD ----------------------------------------------------------------------
  var hud = { state: $("hud-state"), fps: $("hud-fps"), ms: $("hud-ms"), gpu: $("hud-gpu"), dpr: $("hud-dpr"), res: $("hud-res"), api: $("hud-api"),
    rev: $("rd-rev"), brev: $("bar-rev"), alt: $("rd-alt"), vy: $("rd-vy"), bvy: $("bar-vy"), spark: $("hud-spark") };
  var sparkCtx = hud.spark.getContext("2d"), SPARK_N = 90, sparkMs = [], sparkW = 0, sparkH = 0;
  function drawSpark() {
    var r = Math.min(window.devicePixelRatio || 1, 2), w = hud.spark.clientWidth, h = hud.spark.clientHeight;
    if (!w || !h) return;
    if (w !== sparkW || h !== sparkH) { sparkW = w; sparkH = h; hud.spark.width = Math.round(w * r); hud.spark.height = Math.round(h * r); }
    var c = sparkCtx; c.setTransform(r, 0, 0, r, 0, 0); c.clearRect(0, 0, w, h);
    var budget = 1000 / state.cap, top = Math.max(4, budget * 0.25);       // scale: a quarter of the frame budget
    c.strokeStyle = "rgba(231,231,228,.12)"; c.setLineDash([3, 3]); c.beginPath();
    var gy = h - 2 - (2 / top) * (h - 6); c.moveTo(0, gy); c.lineTo(w, gy); c.stroke(); c.setLineDash([]);   // 2 ms guide
    var bw = w / SPARK_N;
    for (var i = 0; i < sparkMs.length; i++) {
      var v = sparkMs[i]; if (v == null) continue;
      var bh = Math.max(1, Math.min(1, v / top) * (h - 6));
      c.fillStyle = v > 2 ? "rgba(224,163,108,.85)" : "rgba(122,162,255,.75)";
      c.fillRect(w - (sparkMs.length - i) * bw, h - 2 - bh, Math.max(1, bw - 1), bh);
    }
  }

  // loop ---------------------------------------------------------------------
  var last = performance.now(), lastSt = rlist.scrollTop;
  var vS = 0, vPrev = 0, aS = 0, time = 0, elev = 0;
  var lastRender = -1e9, lastD = -1, lastElev = -1, renders = 0, fpsT = 0, fps = 0, msEma = null, uiT = 0, rowsDrawn = 0;
  var pane = { visible: 0, h: 1, D: 0 };

  function syncPaneGeometry() {
    var m = maxScroll(), st = rlist.scrollTop;
    var lr = rlist.getBoundingClientRect(), ar = aperture.getBoundingClientRect();
    var apH = Math.max(1, ar.height), apW = Math.max(1, ar.width);
    var hiddenBelow = Math.max(0, ar.bottom - lr.bottom);
    var hiddenAbove = Math.max(0, lr.top - ar.top);
    var visible = Math.max(0, apH - hiddenBelow - hiddenAbove);
    var D = Math.max(0, m - st);                                       // px the pane sits below its resting place
    elev = Math.max(0, Math.min(1, D / apH));                          // exact 1:1 lock to scrollTop (zero lag)
    pane.visible = visible; pane.h = apH; pane.D = D;
    if (visible > 0) inView = true;
    return { apW: apW, apH: apH, hiddenBelow: hiddenBelow, visible: visible, D: D, elev: elev };
  }

  function renderScene(now, g) {
    var t0 = performance.now();
    rowsDrawn = scenes.render({
      preset: state.preset, time: time, timeOfDay: tod.h,
      win: [g.apW, g.apH, g.D, g.elev], visFrom: g.hiddenBelow
    });
    var cost = performance.now() - t0;
    msEma = msEma == null ? cost : msEma + (cost - msEma) * 0.1;
    sparkMs.push(cost); if (sparkMs.length > SPARK_N) sparkMs.shift();
    if (rowsDrawn > 0) renders++;
    lastRender = now; lastD = g.D; lastElev = g.elev; dirty = false;
  }

  document.addEventListener("visibilitychange", function () {
    if (document.hidden) { lastD = -1; lastElev = -1; }
    else { last = performance.now(); dirty = true; }
  });

  rlist.addEventListener("scroll", function () {
    if (document.hidden) return;
    var g = syncPaneGeometry();
    var moved = Math.abs(g.D - lastD) > 0.05 || Math.abs(g.elev - lastElev) > 0.0001;
    if (g.visible > 0 && inView && moved) {
      renderScene(performance.now(), g);
    } else if (g.visible <= 0) {
      lastD = -1; lastElev = -1;
    }
  }, { passive: true });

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

    var g = syncPaneGeometry();

    stepTod(dt);
    var budget = 1000 / state.cap;
    var moving = Math.abs(g.D - lastD) > 0.05 || Math.abs(g.elev - lastElev) > 0.0001;
    var due = now - lastRender >= budget - 2;
    var active = !document.hidden && g.visible > 0 && inView;
    if (active && (due || moving || dirty)) {
      renderScene(now, g);
    } else if (!active) {
      lastD = -1; lastElev = -1;
    }
    if (state.bust && !document.hidden) {
      var c = COMPANION[state.preset] || COMPANION[0];
      companion.step(dt, { v: vS * 0.35, a: aS * 0.35, strength: state.strength, bounce: state.bounce, preset: c.preset, frame: c.frame });
      companion.draw();
    }

    fpsT += dt;
    if (fpsT >= 0.5) { fps = renders / fpsT; renders = 0; fpsT = 0; }
    uiT += dt;
    if (uiT >= 0.1) {
      uiT = 0;
      var paused = !active;
      hud.state.setAttribute("data-state", !scenes.ok ? "fallback" : paused ? "pause" : "run");
      hud.state.textContent = !scenes.ok ? "Canvas2D 대체 렌더" : paused ? (document.hidden ? "일시정지 · 0fps (탭 숨김)" : "일시정지 · 0fps (화면 밖)") : "렌더 중 · 상한 " + state.cap + "fps";
      hud.fps.innerHTML = (paused ? 0 : Math.round(fps)) + "<small>fps</small>";
      hud.ms.innerHTML = (msEma == null ? "—" : msEma.toFixed(2)) + "<small>ms</small>";
      var gGpu = scenes.gpuMs();
      hud.gpu.textContent = gGpu != null ? gGpu.toFixed(2) + " ms" : scenes.hasTimer ? "측정 중…" : "미지원 (드라이버)";
      hud.dpr.textContent = DPR_CAP.toFixed(2) + "x 상한 · 기기 " + dprDevice.toFixed(2) + "x → " + dprUsed.toFixed(2) + "x";
      var sz = scenes.size();
      var pStats = scenes.stats ? scenes.stats(state.preset) : { draws: 1, instances: 0, triangles: 1 };
      hud.res.textContent = sz[0] + "×" + (paused ? 0 : rowsDrawn) + " / " + sz[1] + " px";
      hud.api.textContent = scenes.api + " · +" + pStats.draws + " draw" + (pStats.draws > 1 ? "s" : "") + (pStats.instances ? " · " + pStats.instances.toLocaleString() + " inst" : "");
      hud.rev.textContent = Math.round(g.visible) + " / " + Math.round(g.apH) + " px";
      hud.brev.style.width = (g.visible / g.apH * 100).toFixed(1) + "%";
      hud.alt.textContent = "elev " + elev.toFixed(2) + " · D " + Math.round(g.D) + "px";
      hud.vy.textContent = (vS >= 0 ? "+" : "") + Math.round(vS) + " px/s";
      hud.bvy.style.width = Math.min(100, Math.abs(vS) / 30) + "%";
      var hh = Math.floor(tod.h), mm = Math.floor((tod.h - hh) * 60);
      todClock.textContent = (hh < 10 ? "0" : "") + hh + ":" + (mm < 10 ? "0" : "") + mm;
      todPhase.textContent = (tod.live ? "실시간 · " : "") + phaseOf(tod.h);
      if (document.activeElement !== rgTod) rgTod.value = String(tod.h);
      if (paused) { sparkMs.push(null); if (sparkMs.length > SPARK_N) sparkMs.shift(); }
      drawSpark();
    }
    requestAnimationFrame(frame);
  }
  requestAnimationFrame(frame);

  // capture hook (read-only): lets a headless probe verify nothing is painted over the rows
  window.CrsProbe = function () {
    var lr = rlist.getBoundingClientRect(), br = bay.getBoundingClientRect(), ar = aperture.getBoundingClientRect();
    var unreg = rlist.querySelector(".rws.unreg");
    var ur = unreg ? unreg.getBoundingClientRect() : null;
    var pStats = scenes.stats ? scenes.stats(state.preset) : { draws: 1, instances: 0, triangles: 1 };
    var gpu = scenes.gpuMs();
    return { st: rlist.scrollTop, max: maxScroll(), listTop: lr.top, listBottom: lr.bottom, unregBottom: ur && ur.bottom,
      bayTop: br.top, paneTop: ar.top, paneBottom: ar.bottom, visible: pane.visible, D: pane.D, elev: elev, lift: elev, inView: inView, hidden: document.hidden,
      preset: state.preset, presetKey: PRESET_KEYS[state.preset], drawCalls: pStats.draws, instances: pStats.instances, triangles: pStats.triangles,
      fps: fps, js: msEma, msEma: msEma, gpu: gpu, gpuMs: gpu, api: scenes.api, canvas: scenes.size(), rows: rowsDrawn, fallback: !scenes.ok };
  };
})();
