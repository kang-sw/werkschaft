import assert from "node:assert/strict";
import test from "node:test";
import type { ActivityLeaseHandle } from "../lib/activity-lease.ts";
import { TestDocument, TestElement } from "../ws-view/test-dom.ts";
import { ChartLayers, lines, trace, type Surface } from "./charts.ts";
import type { ProcessTree, Snapshot, Translator } from "./contract.ts";
import { TaskHistory } from "./history.ts";
import { CoreRanking, coreRows, drawCPU, hit, movePin, retained } from "./iso-cpu.ts";
import { metricViews } from "./metrics.ts";
import { createPerformance } from "./performance.ts";

const tr: Translator = (key, ...args) => [key.split(".").at(-1), ...args].join(" ");
const mb = 2 ** 20;

function sample(ts: number): Snapshot {
  return {
    capabilities: { disk: true, gpu: false, vram: false, handles: "fd" },
    host: {
      ts, os: "linux", core_count: 2, daemon_pid: 10, daemon_threads: 8, daemon_handles: 5, uptime_s: 60,
      cpu_pct: 32, mem_pct: 50, mem_used_bytes: 100 * mb, mem_total_bytes: 200 * mb, swap_used_bytes: 0, swap_total_bytes: 100,
      disk_read_bps: 2e6, disk_write_bps: 3e6, core_pct: [30, 34], net_rx_bps: 1e6, net_tx_bps: 1e6,
      status: {
        cpu: "ok", cores: "ok", memory: "ok", swap: "ok", disk: "ok", network: "ok",
        uptime: "ok", threads: "ok", handles: "ok",
      },
    },
  };
}

function fixture(width = 524, height = 176) {
  const moves: number[] = [], strokes: number[] = [], dots: number[] = [], labels: string[] = [];
  const gauges: number[] = [], placements: number[] = [], strokeAlphas: number[] = [], badges: number[] = [];
  const curves: [number, number, number, number, number, number][] = [];
  const blooms: { x: number; y: number; r: number }[] = [];
  let cells = 0, clears = 0;
  const ctx = {
    globalAlpha: 1,
    beginPath() {}, closePath() {}, fill() {}, setTransform() {},
    stroke() { if (ctx.lineWidth === 1.1) strokeAlphas.push(ctx.globalAlpha); },
    clearRect() { clears++; },
    createLinearGradient() { return { addColorStop() {} }; },
    createRadialGradient(x: number, y: number, _r: number, _x: number, _y: number, r: number) {
      blooms.push({ x, y, r });
      return { addColorStop() {} };
    },
    createPattern() { return { setTransform(m: DOMMatrix2DInit) { placements.push(m.e!); } }; },
    drawImage() {},
    getImageData() { return { data: [32, 32, 32, 255] }; },
    bezierCurveTo(...args: [number, number, number, number, number, number]) { curves.push(args); },
    moveTo(x: number) { moves.push(x); },
    lineTo(x: number) { strokes.push(x); },
    fillText(value: string) { labels.push(value); },
    roundRect(_x: number, y: number, w: number) {
      cells++;
      if (w === 61) badges.push(y);
    },
    fillRect(_x: number, _y: number, _w: number, h: number) { gauges.push(h); },
    arc(x: number) { dots.push(x); },
  } as unknown as CanvasRenderingContext2D;
  const colors = { cpu: "blue", ram: "purple", disk: "orange", network: "teal", gpu: "pink",
    ink: "gray", grid: "gray", wash: "gray", hot: "red", plot: "black", fg: "white" };
  const layers = new ChartLayers({
    createElement: () => ({ getContext: () => ctx }),
  } as unknown as Document);
  const surface: Surface = { ctx, w: width, h: height, tr, colors, scale: 2, layers, lit: layers.resolve(colors) };
  gauges.length = clears = 0;
  return { surface, moves, strokes, curves, dots, labels, gauges, placements, strokeAlphas, badges, blooms,
    cells: () => cells, clears: () => clears };
}

test("KPI and RAM composition use measured daemon rows only, with missing values separate from zero", () => {
  const snapshot = sample(1000);
  const history = new TaskHistory();
  history.append(snapshot);
  const tree: ProcessTree = {
    truncated: true, process_status: "ok", process_ts: 900, attribution: "complete", total_processes: 80,
    processes: [{
      pid: 10, ppid: 1, role: "ws-mcp", name: "daemon", state: "", summary: false, child_count: 0,
      handles: 0, io_read_bps: null, io_write_bps: null, rss_bytes: 30 * mb, cpu_pct: 0,
      status: { cpu: "ok", rss: "ok", io: "warming", handles: "ok" },
    }],
  };
  const views = metricViews(tr, snapshot, history, tree);
  assert.equal(views.cpu.stats.at(-1)?.[1], "0.0%");
  assert.equal(views.ram.stats.at(-1)?.[1], "30 MB");
  assert.deepEqual(views.ram.segments?.map(seg => seg[1]), [30 * mb, 70 * mb, 100 * mb]);
  assert.equal(views.network.value, "16.0 Mbps");
  assert.equal(views.disk.value, "5.0 MB/s");
  assert.equal(metricViews(tr, snapshot, history, undefined).cpu.stats.at(-1)?.[1], "—");
  tree.processes[0]!.summary = true;
  snapshot.host.mem_used_bytes = null;
  snapshot.host.uptime_s = null;
  snapshot.host.core_count = 0;
  snapshot.host.status.cpu = "warming";
  snapshot.host.status.network = "failed";
  snapshot.capabilities.disk = false;
  history.append(snapshot);
  const partial = metricViews(tr, snapshot, history, tree);
  assert.deepEqual(partial.cpu.stats.map(s => s[1]), ["—", "—", "—", "—"]);
  assert.deepEqual(partial.ram.stats.map(s => s[1]), ["200 MB", "—", "0 MB", "—", "—"]);
  assert.deepEqual(partial.ram.segments, []);
  assert.equal(partial.network.value, "—");
  assert.ok(partial.disk.notice && partial.gpu.notice);
  assert.equal(partial.gpu.status, "unsupported");
  snapshot.capabilities.gpu = true;
  assert.equal(metricViews(tr, snapshot, history, tree).gpu.value, "—");
});

test("a legacy zero cannot create a disk peak or a plotted point", () => {
  const history = new TaskHistory();
  const snapshot = sample(5000);
  snapshot.host.status.disk = "warming";
  snapshot.history = {
    aggregate_step_ms: 5000, disk_validity_known: false, live: [],
    aggregate: [{ ts: 0, cpu_pct: 1, mem_pct: 1, disk_read_bps: 0, disk_write_bps: 0 }],
  };
  history.append(snapshot);
  const { disk } = metricViews(tr, snapshot, history, undefined);
  assert.ok(disk.caveat);
  assert.deepEqual(disk.stats.map(s => s[1]), ["—", "—", "—"]);
  const { surface, moves } = fixture();
  lines(surface, history, "disk", true);
  assert.deepEqual(moves, []);
});

test("trace positions mixed 5s and 2s points, leaves nulls and missed intervals open, and marks isolated readings", () => {
  const history = new TaskHistory();
  const snapshot = sample(10_000);
  const bucket = (ts: number) => ({ ts, cpu_pct: 35, mem_pct: 41, disk_read_bps: 0, disk_write_bps: 0 });
  snapshot.history = {
    aggregate_step_ms: 5000, disk_validity_known: false, live: [], aggregate: [bucket(0), bucket(5000)],
  };
  history.append(snapshot);
  history.append(sample(12_000));
  const missing = sample(14_000);
  missing.host.cpu_pct = null;
  history.append(missing);
  for (const ts of [16_000, 22_000, 24_000]) history.append(sample(ts));
  const { surface, moves, curves, dots } = fixture();
  trace(surface.ctx, history, { x: 0, y: 100, dx: 60, dy: 0, height: 100 }, history.aggregate,
    p => p.cpu_pct, 100, "blue", undefined, 1);
  assert.deepEqual(moves.map(Math.round), [36, 58]);
  assert.deepEqual(curves.map(c => Math.round(c[4])), [41, 46, 48, 60]);
  assert.deepEqual(dots.map(Math.round), [52]);
});

test("projected monotone cubics interpolate the samples and stay within each interval", () => {
  const history = new TaskHistory();
  const values = [0, 100, 100, 1, 0, 99, 99.1, 100, 0];
  const times = [0, 2000, 3000, 5000, 5500, 7700, 7900, 9500, 12000];
  values.forEach((v, i) => {
    const snapshot = sample(times[i]!);
    snapshot.host.cpu_pct = v;
    history.append(snapshot);
  });
  const { surface, curves } = fixture();
  const row = { x: 0, y: 100, dx: 60, dy: 22, height: 100 };
  trace(surface.ctx, history, row, history.aggregate, p => p.cpu_pct, 100, "blue", undefined, 1);
  assert.equal(curves.length, values.length - 1);
  const load = (x: number, y: number) => 100 + 22 * x / 60 - y;
  curves.forEach(([x1, y1, x2, y2, x, y], i) => {
    const a = values[i]!, b = values[i + 1]!;
    assert.ok(Math.abs(x - history.x(times[i + 1]!, 60)) < 1e-8);
    assert.ok(Math.abs(load(x, y) - b) < 1e-8);
    const c = load(x1, y1), d = load(x2, y2);
    if (i === 0) assert.ok(Math.abs(c - 100 / 3) < 1e-8 && Math.abs(d - 100) < 1e-8);
    let previous = a;
    for (let k = 1; k <= 50; k++) {
      const u = k / 50, t = 1 - u;
      const v = a * t ** 3 + 3 * c * u * t ** 2 + 3 * d * u ** 2 * t + b * u ** 3;
      assert.ok(v >= Math.min(a, b) - 1e-8 && v <= Math.max(a, b) + 1e-8);
      assert.ok((v - previous) * (b - a) >= -1e-8);
      previous = v;
    }
  });
});

test("top three require a three-point lead or two ticks, even between incumbents", () => {
  const history = new TaskHistory(), ranking = new CoreRanking();
  function tick(ts: number, ...values: (number | null)[]) {
    const snapshot = sample(ts);
    snapshot.host.core_pct = values;
    history.append(snapshot);
    return ranking.update(history);
  }
  assert.deepEqual(tick(0, 0, 0, 0, 0), [0, 1, 2]);
  assert.deepEqual(tick(2000, 90, 91, 75, 76), [0, 1, 2]);
  assert.deepEqual(tick(2000, 90, 91, 75, 76), [0, 1, 2]);
  assert.deepEqual(tick(4000, 90, 91, 75, 76), [1, 0, 3]);
  assert.deepEqual(tick(6000, 94, 91, 79, 76), [0, 1, 2]);
  assert.deepEqual(tick(8000, 94, null, 79, 76), [0, 2, 3]);
  assert.deepEqual(tick(10000, 94, 79, 78), [0, 2, 1]);
  assert.deepEqual(tick(100, 94, 79, 78), [0, 1, 2]);
  assert.deepEqual(tick(100, 50, null, 99, 60), [0, 2, 3]);
  assert.deepEqual(tick(2100, null, null), []);
});

test("crowded iso masks and lights only hot badge cores and the selection, even during focus", () => {
  for (const n of [64, 65, 512]) {
    const history = new TaskHistory();
    for (const ts of [0, 2000]) {
      const snapshot = sample(ts);
      snapshot.host.core_pct = Array.from({ length: n }, (_, i) => [100, 90, 80, 79, 45][i] ?? 0);
      history.append(snapshot);
    }
    const rows = coreRows(524, 176, history, "iso");
    const { surface, placements, blooms, curves, strokeAlphas, badges, labels } = fixture();
    drawCPU(surface, history, rows, "iso", { core: 4, ts: 2000 }, true, [0, 1, 3], 5);
    // Simulate a small challenger lead. Core 2 must not steal core 3's emphasis.
    const strong = [0, 1, 3, 4].map(i => rows[i]!.x + rows[i]!.dx);
    const expected = n > 64 ? 4 : n;
    assert.equal(placements.length, n > 64 ? 5 : n * 2);
    assert.equal(blooms.length, expected);
    assert.deepEqual(blooms.filter(b => b.r === 11).map(b => b.x).sort(), strong.sort());
    assert.equal(badges.length, 3);
    assert.ok(labels.includes("50") && labels.includes("100"));
    assert.ok(curves.length >= n);
    if (n > 64) assert.equal(strokeAlphas.filter(a => a === 64 / n * .28).length, n - 1);
  }
});

test("a shifted badge stack keeps three slots and clears the short plot axis label", () => {
  const history = new TaskHistory();
  const snapshot = sample(0);
  snapshot.host.core_pct = [42, 30, 0];
  history.append(snapshot);
  const { surface, labels, badges } = fixture(310, 136);
  drawCPU(surface, history, coreRows(310, 136, history, "iso"), "iso", undefined, false, [0, 1, 2], 25);
  assert.deepEqual(badges, [25, 41, 57]);
  assert.ok(!labels.includes("100%") && labels.includes("100") && labels.includes("50%"));
});

test("mini sparks inset the latest point and never light a stale or missing sample", () => {
  const history = new TaskHistory();
  history.append(sample(0));
  const missing = sample(2000);
  missing.host.mem_pct = null;
  history.append(missing);
  const { surface, blooms } = fixture(90, 17);
  lines(surface, history, "ram", true);
  assert.deepEqual(blooms, []);
  history.append(sample(4000));
  for (const metric of ["cpu", "ram", "disk", "network", "gpu"] as const) lines(surface, history, metric, true);
  assert.equal(blooms.length, 4);
  assert.ok(blooms.every(({ x, y, r }) => x === 86 && y >= 4 && y <= 13 && r === 4));
});

test("the pointer and keyboard select actual times across gaps, and pins remain until eviction", () => {
  const history = new TaskHistory();
  for (const ts of [1000, 8500, 10500]) history.append(sample(ts));
  const rows = coreRows(524, 176, history, "grid");
  const first = rows[0]!;
  const pin = hit(history, rows, first.x + first.dx * (1 - 9.5 / 60), first.y);
  assert.deepEqual(pin, { core: 0, ts: 1000 });
  assert.deepEqual(movePin(history, "ArrowRight", pin), { core: 0, ts: 8500 });
  assert.deepEqual(movePin(history, "ArrowUp", pin), { core: 1, ts: 1000 });
  assert.equal(movePin(history, "Escape", pin), undefined);
  history.append(sample(12500));
  const { surface } = fixture();
  const tip = drawCPU(surface, history, rows, "grid", retained(history, pin), true, [], 5);
  assert.match(tip!.text, /ago 11\.5.*pinned/);
  assert.equal(tip!.x, first.x + history.x(1000, first.dx));
  history.append(sample(61000));
  assert.equal(retained(history, pin), undefined);
});

test("isometric and grid views fit a single core, 32 cores and the wire maximum with a separate total gauge", () => {
  for (const n of [1, 32, 512]) {
    const history = new TaskHistory();
    for (const ts of [0, 2000]) {
      const snapshot = sample(ts);
      snapshot.host.core_pct = Array.from({ length: n }, (_, i) => i % 101);
      history.append(snapshot);
    }
    for (const mode of ["iso", "grid"] as const) {
      const { surface, gauges, labels, cells } = fixture(310, 136);
      const rows = coreRows(surface.w, surface.h, history, mode);
      assert.equal(rows.length, n);
      for (const r of rows) {
        assert.ok(r.dx > 0 && r.height > 0 && r.y - r.height >= 0);
        assert.ok(r.x + r.dx <= surface.w && r.y + r.dy <= surface.h);
      }
      drawCPU(surface, history, rows, mode, undefined, false, new CoreRanking().update(history), 5);
      if (mode === "grid") {
        assert.equal(cells(), n);
        assert.deepEqual(gauges, [71, -71 * .32]);
      } else {
        assert.ok(labels.includes("100%"));
        assert.ok(rows[0]!.dy > 0);
      }
    }
  }
});

test("sample and theme writes coalesce, the lease drains, and the view survives transfer", () => {
  const doc = new TestDocument();
  const canvases: HTMLCanvasElement[] = [];
  const detail = fixture();
  const create = doc.createElement.bind(doc);
  const observed = new Set<Node>();
  let read: (() => void) | undefined, write: (() => void) | undefined, listeners = 0;
  let resized: (entries: unknown[]) => void;
  let themeChanged: () => void;
  const win = Object.assign(create("window"), {
    wsLayoutScheduler: {
      readPhase(fn: () => void) { read = fn; },
      writePhase(fn: () => void) { write = fn; },
      cancelOwner() { read = write = undefined; },
    },
    getComputedStyle: () => ({ getPropertyValue: () => "blue" }),
    ResizeObserver: class {
      callback: (entries: unknown[]) => void;
      constructor(fn: (entries: unknown[]) => void) { resized = this.callback = fn; }
      observe(target: Element) {
        if (target.className !== "tasks-caveat") this.callback([{ target, contentRect: { width: 540, height: 740 } }]);
      }
    },
    MutationObserver: class {
      constructor(fn: () => void) { themeChanged = fn; }
      observe() {}
    },
  });
  Object.assign(doc, {
    defaultView: win, documentElement: doc.body,
    createElementNS: (_ns: string, tag: string) => create(tag),
    createElement(tag: string) {
      const el = Object.assign(create(tag), { dataset: {} });
      if (tag === "canvas") {
        const mini = fixture();
        const canvas = Object.assign(el, {
          width: 300, height: 150,
          getContext: () => el.className === "tasks-chart" ? detail.surface.ctx : mini.surface.ctx,
        });
        canvases.push(canvas as unknown as HTMLCanvasElement);
      }
      return el;
    },
  });
  const lease: Pick<ActivityLeaseHandle, "isActive" | "addListener" | "observe"> = {
    isActive: () => true,
    addListener(target, type, fn) {
      listeners++;
      target.addEventListener(type, fn);
      return () => { listeners--; target.removeEventListener(type, fn); };
    },
    observe(observer, target) {
      observed.add(target);
      observer.observe(target);
      return () => { observed.delete(target); };
    },
  };
  const panel = createPerformance(doc.doc, tr);
  const root = doc.body.appendChild(panel.root as unknown as TestElement);
  const caveat = root.querySelector(".tasks-caveat")!;
  assert.ok(caveat.hidden);
  caveat.rect.height = 18;
  const hintSize = [{ target: caveat, contentRect: caveat.rect }];
  const chart = root.querySelector(".tasks-chart")!;
  const split = root.querySelector(".tasks-split")!;
  const tip = root.querySelector(".tasks-tip")!;
  const cpu = root.querySelector(".tasks-metric")!;
  const history = new TaskHistory();
  function update(ts: number, hint = false) {
    const snapshot = sample(ts);
    if (hint) snapshot.host.status.cpu = "warming";
    history.append(snapshot);
    panel.update(snapshot, history, undefined);
  }
  function flush() {
    const measure = read;
    read = undefined;
    measure?.();
    const paint = write;
    write = undefined;
    paint?.();
    assert.equal(read, undefined);
    assert.equal(write, undefined);
  }
  const resume = () => panel.resume(lease as ActivityLeaseHandle);
  const release = resume();
  update(1000);
  flush();
  assert.equal(detail.clears(), 1);
  update(3000);
  themeChanged!();
  flush();
  assert.equal(detail.clears(), 2);
  chart.emit("keydown", { key: "ArrowLeft" });
  split.emit("keydown", { key: "ArrowDown" });
  flush();
  assert.equal(split.getAttribute("aria-valuenow"), "190");
  assert.match(tip.textContent, /ago 2.*pinned/);
  update(5000);
  release();
  flush();
  assert.equal(detail.clears(), 3);
  assert.equal(observed.size, 0);
  assert.equal(listeners, 0);
  assert.equal(canvases.filter(c => !c.className).length, 3);
  assert.ok(canvases.every(c => !c.width && !c.height));
  const finish = resume();
  flush();
  assert.equal(detail.clears(), 4);
  assert.ok(!tip.hidden);
  assert.match(tip.textContent, /ago 4.*pinned/);
  chart.emit("keydown", { key: "Escape" });
  flush();
  assert.ok(tip.hidden);
  chart.emit("keydown", { key: "ArrowLeft" });
  flush();
  assert.equal(split.getAttribute("aria-valuenow"), "190");
  assert.match(tip.textContent, /ago 2.*pinned/);
  split.emit("dblclick");
  flush();
  assert.equal(split.getAttribute("aria-valuenow"), "176");
  cpu.emit("click");
  flush();
  assert.ok(split.hidden && root.querySelector(".tasks-graph")!.hidden);
  cpu.emit("click");
  flush();
  assert.ok(!split.hidden && !root.querySelector(".tasks-graph")!.hidden);
  assert.ok(observed.has(caveat as unknown as Node));
  const before = detail.clears();
  update(7000, true);
  flush();
  assert.equal(detail.clears(), before + 1);
  assert.ok(!caveat.hidden);
  resized!(hintSize);
  flush();
  assert.equal(detail.clears(), before + 2);
  assert.deepEqual(detail.badges.slice(-2), [25, 41]);
  update(9000, true);
  flush();
  assert.equal(detail.clears(), before + 3);
  cpu.emit("click");
  flush();
  resized!(hintSize);
  assert.equal(read, undefined);
  cpu.emit("click");
  flush();
  const projection = root.querySelector(".tasks-projection")!;
  projection.emit("change", { target: Object.assign(create("input"), { value: "grid" }) });
  flush();
  resized!(hintSize);
  assert.equal(read, undefined);
  root.querySelectorAll(".tasks-metric")[1]!.emit("click");
  flush();
  resized!(hintSize);
  assert.equal(read, undefined);
  resized!([...hintSize, { target: doc.body, contentRect: { width: 540, height: 740 } }]);
  assert.ok(read);
  flush();
  finish();
  assert.ok(canvases.every(c => !c.width && !c.height));
});
