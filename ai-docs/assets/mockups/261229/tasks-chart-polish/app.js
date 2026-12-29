(() => {
  "use strict";
  const C = globalThis.TaskCharts, S = globalThis.TaskScenarios;
  const $ = id => document.getElementById(id);

  const FLAT = { curve: "mono", tip: "guide", readout: "top3", label: "new", casing: false, fill: 12, fade: true, recency: false, depth: false };
  const PRESETS = {
    before: { ...C.BEFORE },
    flat: FLAT,
    n1: { ...FLAT, tip: "tail" },
    n2: { ...FLAT, tip: "beam" },
    n3: { ...FLAT, tip: "ribbon", fill: 8 },
  };
  const NAMES = { before: "현재와 동일", flat: "기존 After", n1: "N1 네온 꼬리", n2: "N2 네온 빛기둥", n3: "N3 네온 스카이라인" };
  // Glow strength and guides are kept while flipping between presets.
  const cfg = { ...PRESETS.n1, glow: "balanced", guides: false };
  const preset = () => Object.keys(PRESETS).find(k => Object.keys(PRESETS[k]).every(f => cfg[f] === PRESETS[k][f]));
  const view = { theme: "dark", scenario: "mixed", cores: 16, view: "pair", side: "after", width: 524, height: 176, mode: "iso", strip: "after" };

  let tick = 0, since = 0, timer = 0;
  let history, over, colors, pin, hover, pointer, frame = 0;
  const sizes = new Map(); // canvas -> [w, h], fed by ResizeObserver

  // ---- controls -----------------------------------------------------------

  const syncers = [];
  const el = (parent, tag, className, text) => {
    const node = parent.appendChild(document.createElement(tag));
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  };

  /** Segmented radio group bound to read()/write(). */
  function segment(id, name, options, read, write) {
    const group = el($(id), "div", "seg");
    group.setAttribute("role", "radiogroup");
    group.setAttribute("aria-label", name);
    const items = options.map(([value, text, title]) => {
      const label = el(group, "label");
      if (title) label.title = title;
      const input = el(label, "input");
      input.type = "radio";
      input.name = id;
      input.value = value;
      const caption = el(label, "span", "", text);
      input.addEventListener("change", () => { write(value); sync(); });
      return { input, value, caption };
    });
    syncers.push(() => { for (const { input, value } of items) input.checked = read() === value; });
    return items;
  }
  const option = (id, name, options) => segment(id, name, options, () => cfg[id], v => { cfg[id] = v; });

  segment("presets", "빠른 설정", [
    ["before", "현재 (Before)"],
    ["flat", "기존 After (비교용 — 평면 스텀)"],
    ["n1", "N1 네온 꼬리 (추천)", "차분한 과거 60초, 최근 12초부터 밝아지는 꼬리와 핫코어 끝점"],
    ["n2", "N2 네온 빛기둥", "N1에 끝점에서 바닥으로 사라지는 빛기둥을 더함"],
    ["n3", "N3 네온 스카이라인", "현재 시점의 모든 코어 값을 하나의 빛나는 선으로 연결"],
  ], preset, v => Object.assign(cfg, PRESETS[v]));

  segment("theme", "테마", [["dark", "다크"], ["light", "라이트"]], () => view.theme, v => {
    view.theme = v;
    document.documentElement.dataset.theme = v;
    colors = undefined;
  });

  const scenarios = segment("scenario", "부하", [
    ["mixed", "실제 혼합 부하", "왼쪽 끝(60초 전)에 고부하가 걸린 코어 포함"], ["idle", "전체 유휴"],
    ["front", "앞쪽 1코어(C01) 100%"], ["back", "뒤쪽 1코어(C16) 100%"], ["full", "전 코어 포화"],
    ["cross", "교차 다발 곡선"], ["gap", "데이터 끊김·최신 null"], ["warm", "초기 2샘플 워밍업"],
  ], () => view.scenario, v => { view.scenario = v; since = tick; pin = hover = undefined; load(); });

  segment("cores", "코어 수", [8, 16, 32, 64].map(n => [n, String(n)]), () => view.cores, v => {
    view.cores = v;
    pin = hover = undefined;
    load();
  });

  option("curve", "곡선 보간", [
    ["linear", "직선 (현재)"],
    ["mono", "모노톤 스플라인 (추천)", "Fritsch-Carlson 삼차 에르미트. 모든 샘플을 지나고 0~100%를 벗어나지 않습니다"],
    ["catmull", "Catmull-Rom (비교용)", "오버슈트가 생기는 일반 스플라인"],
  ]);
  option("tip", "현재 시점 강조", [
    ["off", "끄기 (현재)"], ["dot", "끝점+링"], ["stem", "스텀+끝점+링"],
    ["guide", "스텀+끝점+기준선", "50%·100% 대각 기준선을 함께 표시"],
    ["tail", "네온 꼬리 (추천)"], ["beam", "네온 빛기둥"], ["ribbon", "네온 스카이라인"],
  ]);
  const glows = option("glow", "글로우 강도", [["subtle", "은은함"], ["balanced", "표준"], ["vivid", "선명함"]]);
  option("readout", "수치 표시", [["hover", "호버 시만 (현재)"], ["top3", "상위 3개 코어"], ["top1", "최고 1코어"]]);
  option("label", "코어 이름 위치", [
    ["old", "기존 (오른쪽 +9px)", "뒤쪽 코어의 끝점과 겹칩니다"], ["new", "개선 (대각선 아래)", "바닥선 아래로 옮겨 겹치지 않습니다"],
  ]);
  option("fill", "면 채움", [[20, "20% (현재)"], [12, "12% (추천)"], [8, "8%"], [0, "0%"]]);

  for (const [key, text, title] of [
    ["casing", "교차선 분리 테두리", "각 선 아래에 배경색 테두리를 깔아 교차 지점을 구분"],
    ["fade", "왼쪽 끝 페이드", "가장 오래된 약 6초를 서서히 투명하게"],
    ["recency", "최근 15초 강조", "이전 45초를 절반 정도로 흐리게"],
    ["depth", "뒤쪽 코어 흐리게", "뒤에서 앞으로 갈수록 진하게"],
    ["guides", "네온에 50%·100% 기준선", "네온 모드의 현재 시점 평면에 옅은 높이 기준선을 표시"],
  ]) {
    const label = el($("switches"), "label", "switch");
    label.title = title;
    const input = el(label, "input");
    input.type = "checkbox";
    input.setAttribute("role", "switch");
    input.name = key;
    el(label, "i");
    label.append(text);
    input.addEventListener("change", () => { cfg[key] = input.checked; sync(); });
    syncers.push(() => {
      input.checked = cfg[key];
      if (key === "guides") input.disabled = !C.isNeon(cfg);
    });
  }

  let pairSize;
  segment("view", "보기", [["pair", "나란히 비교"], ["single", "단일 크게 보기"]], () => view.view, v => {
    if (v === "single") {
      pairSize = [view.width, view.height];
      view.width = "fill";
      view.height = 320;
    } else if (pairSize) [view.width, view.height] = pairSize;
    view.view = v;
  });
  segment("side", "단일 보기 대상", [["before", "현재"], ["after", "개선"]], () => view.side, v => { view.side = v; });
  segment("width", "그래프 너비", [[310, "310px"], [524, "524px"], [800, "800px"], ["fill", "가득"]], () => view.width, v => { view.width = v; });
  segment("strip", "나머지 그래프 상태", [["before", "현재"], ["after", "개선"]], () => view.strip, v => { view.strip = v; });

  $("height").addEventListener("input", event => { view.height = Number(event.target.value); sync(); });

  function setPlaying(on) {
    clearInterval(timer);
    timer = on ? setInterval(() => { tick++; load(); queue(); }, C.STEP_MS) : 0;
    $("play").setAttribute("aria-pressed", String(on));
    $("play").textContent = on ? "일시정지" : "실시간 2초 틱 재생";
  }
  $("play").addEventListener("click", () => setPlaying(!timer));
  document.addEventListener("visibilitychange", () => { if (document.hidden && timer) setPlaying(false); });

  // ---- hero panes, same markup as performance.ts --------------------------

  const ICONS = {
    iso: "M2 8l10-5 10 5-10 5zM2 12l10 5 10-5M2 16l10 5 10-5",
    grid: "M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z",
  };
  function projection(plot, id) {
    const group = el(plot, "div", "tasks-projection");
    group.setAttribute("role", "radiogroup");
    group.setAttribute("aria-label", "CPU 보기");
    for (const [mode, title] of [["iso", "3D 아이소메트릭"], ["grid", "2D 그리드"]]) {
      const label = el(group, "label");
      label.title = title;
      const input = el(label, "input");
      input.type = "radio";
      input.name = "projection-" + id;
      input.setAttribute("aria-label", title);
      input.addEventListener("change", () => { view.mode = mode; hover = undefined; sync(); });
      syncers.push(() => { input.checked = view.mode === mode; });
      el(label, "i").innerHTML = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${ICONS[mode]}"/></svg>`;
    }
  }

  const panes = [["before", "Before (현재)"], ["after", "After (개선)"]].map(([id, title]) => {
    const root = el($("stage"), "article", "pane tasks-panel");
    root.dataset.pane = id;
    const head = el(root, "div", "pane-head");
    const heading = el(head, "b", "", title);
    const size = el(head, "span");
    const body = el(root, "div", "tasks-performance");
    const plot = el(body, "div", "tasks-plot");
    projection(plot, id);
    const chart = el(plot, "canvas", "tasks-chart");
    chart.tabIndex = 0;
    chart.setAttribute("aria-label", "코어별 CPU · 화살표 키로 코어와 시간 선택 · Esc로 선택 해제");
    const tip = el(plot, "div", "tasks-tip");
    tip.setAttribute("role", "status");
    tip.hidden = true;
    const stats = el(body, "div", "tasks-stats");
    const values = ["전체", "코어", "작동 시간", "ws-mcp"].map(name => {
      const cell = el(stats, "div");
      el(cell, "small", "", name);
      return el(cell, "b");
    });
    const foot = el(root, "div", "pane-foot");

    const point = event => {
      const click = event.type === "click";
      if (!click && (pin || pointer?.click)) return;
      pointer = { chart, x: event.clientX, y: event.clientY, click };
      queue();
    };
    chart.addEventListener("pointermove", point);
    chart.addEventListener("click", point);
    chart.addEventListener("pointerleave", () => {
      if (pointer?.click || (!hover && !pointer)) return;
      hover = pointer = undefined;
      queue();
    });
    chart.addEventListener("keydown", event => {
      if (!["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Escape"].includes(event.key)) return;
      if (event.key === "Escape" && !pin && !hover) return;
      event.preventDefault();
      pin = C.movePin(history, event.key, pin ?? hover);
      hover = pointer = undefined;
      queue();
    });
    return { id, root, title: heading, size, plot, chart, tip, values, foot };
  });

  // ---- sidebar cards --------------------------------------------------------

  const cards = [["cpu", "CPU"], ["ram", "RAM"], ["disk", "Disk"], ["network", "네트워크"], ["gpu", "GPU"]].map(([metric, name]) => {
    const card = el($("cards"), "div", "tasks-metric");
    card.dataset.metric = metric;
    if (metric === "cpu") card.dataset.active = "";
    const head = el(card, "span");
    el(head, "span", "", name);
    const value = el(card, "strong");
    const number = el(value, "span"), unit = el(value, "small");
    if (metric === "gpu") {
      el(head, "small", "", "V2");
      number.textContent = "예정";
      return { metric };
    }
    return { metric, number, unit, spark: el(card, "canvas", "tasks-spark") };
  });
  const charts = [...document.querySelectorAll("canvas[data-chart]")];

  // ---- data and one-shot frame (no loop: a frame exists only after a change) --

  function load() {
    history = new C.History(S.sample(view.scenario, view.cores, tick, since));
    pin = C.retained(history, pin);
    hover = C.retained(history, hover);
    over = undefined;
  }

  function sync() {
    for (const run of syncers) run();
    for (const { input } of glows) input.disabled = !C.isNeon(cfg);
    panes[1].title.textContent = `After · ${NAMES[preset()] ?? "직접 조정"}`;
    scenarios.find(o => o.value === "back").caption.textContent = `뒤쪽 1코어(C${C.pad(view.cores)}) 100%`;
    $("height").value = view.height;
    $("height-out").textContent = view.height + "px";
    $("side").hidden = view.view !== "single";
    over = undefined;
    queue();
  }

  function queue() {
    frame ||= requestAnimationFrame(() => {
      frame = 0;
      // Read
      if (!colors) {
        const style = getComputedStyle(panes[0].root.querySelector(".tasks-performance"));
        colors = {};
        for (const key of ["cpu", "ram", "disk", "network", "ink", "grid", "wash", "hot", "plot", "fg"]) {
          colors[key] = style.getPropertyValue("--tasks-" + key).trim();
        }
      }
      const scale = Math.min(2, devicePixelRatio || 1);
      const full = $("stage").clientWidth;
      const rect = pointer?.chart.getBoundingClientRect();
      const at = pointer && { ...pointer, x: pointer.x - rect.left, y: pointer.y - rect.top };
      pointer = undefined;
      // Write
      paint(scale, full, at);
    });
  }

  const LEVELS = { full: "전체 표시", reduced: "작은 점·옅은 스텀", minimal: "최소 점, 고부하 상위 3개만 강조" };

  function paint(scale, full, at) {
    const pad = w => w + 10 <= 465 ? 10 : 16;
    const width = view.width === "fill" ? Math.max(300, full - 16) : view.width, height = view.height;
    const rows = C.coreRows(width, height, history, view.mode);
    if (at) {
      const target = C.hit(history, rows, at.x, at.y);
      if (at.click) {
        pin = pin && pin.core === target?.core && pin.ts === target.ts ? undefined : target;
        hover = undefined;
      } else hover = target;
    }
    const latest = history.live.at(-1);
    over ??= C.overshoot(history, cfg.curve);

    for (const pane of panes) {
      const show = view.view === "pair" || view.side === pane.id;
      pane.root.hidden = !show;
      if (!show) continue;
      const c = pane.id === "before" ? C.BEFORE : cfg;
      pane.root.style.width = width + pad(width) + "px";
      pane.plot.style.height = height + "px";
      pane.size.textContent = `${width} × ${height}`;
      const s = C.surface(pane.chart, width, height, scale, colors);
      const tooltip = C.drawCPU(s, history, rows, view.mode, pin ?? hover, !!pin, c);
      pane.tip.hidden = !tooltip;
      if (tooltip) {
        pane.tip.textContent = tooltip.text;
        const fraction = Math.min(1, Math.max(0, tooltip.x / width));
        const above = tooltip.y >= 80;
        pane.tip.style.left = 4 + (width - 8) * fraction + "px";
        pane.tip.style.top = (above ? tooltip.y - 7 : Math.max(34, tooltip.y + 8)) + "px";
        pane.tip.style.transform = `translate(${-100 * fraction}%,${above ? "-100%" : "0"})`;
      }
      [C.percent(latest.cpu_pct), String(view.cores), "3일 04:12", "2.4%"].forEach((v, i) => { pane.values[i].textContent = v; });
      foot(pane.foot, c, rows);
    }

    const c = view.strip === "before" ? C.BEFORE : cfg;
    for (const canvas of charts) {
      const size = sizes.get(canvas);
      const s = size && C.surface(canvas, size[0], size[1], scale, colors);
      if (!s) continue;
      const key = canvas.dataset.chart;
      if (key === "grid") C.drawCPU(s, history, C.coreRows(s.w, s.h, history, "grid"), "grid", undefined, false, c);
      else C.lines(s, history, key, false, c);
    }
    const disk = C.mb(C.sum(latest.read, latest.write)), net = C.megabits(C.sum(latest.rx, latest.tx));
    const text = {
      cpu: [C.percent(latest.cpu_pct)], ram: [C.percent(latest.mem_pct)],
      disk: disk === null ? ["—"] : [disk.toFixed(1), " MB/s"], network: net === null ? ["—"] : [net.toFixed(1), " Mbps"],
    };
    for (const { metric, number, unit, spark } of cards) {
      if (!spark) continue;
      number.textContent = text[metric][0];
      unit.textContent = text[metric][1] ?? "";
      const size = sizes.get(spark);
      const s = size && C.surface(spark, size[0], size[1], scale, colors);
      if (s) C.lines(s, history, metric, true, c);
    }
  }

  function foot(node, c, rows) {
    node.replaceChildren();
    if (c === C.BEFORE) {
      el(node, "div", "", "직선 연결 · 현재 시점 표시 없음");
      return;
    }
    const curve = { linear: "직선", mono: "모노톤 스플라인", catmull: "Catmull-Rom" }[c.curve];
    el(node, "div", over.segments ? "bad" : "", over.segments
      ? `${curve}: 0~100% 범위를 최대 ${over.worst.toFixed(1)}%p 벗어남 (${over.segments}개 구간)`
      : `${curve}: 0~100% 이탈 없음`);
    if (view.mode === "iso" && c.tip !== "off") {
      const { gap, level } = C.density(rows);
      const room = Math.round(C.room(rows) * 100);
      el(node, "div", "", `끝점 간격 ${gap.toFixed(1)}px · ${C.isNeon(c)
        ? room === 100 ? "글로우 감쇠 없음" : `코어가 촘촘해 글로우 크기를 ${room}%로 줄임`
        : LEVELS[level]}`);
    }
  }

  const observer = new ResizeObserver(entries => {
    for (const { target, contentRect } of entries) {
      if (target instanceof HTMLCanvasElement) sizes.set(target, [contentRect.width, contentRect.height]);
    }
    queue();
  });
  observer.observe($("stage"));
  for (const node of [...charts, ...cards.map(card => card.spark).filter(Boolean)]) observer.observe(node);
  addEventListener("resize", queue);

  load();
  sync();
})();
