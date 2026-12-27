import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { activityLeaseFor } from "./lib/activity-lease.ts";
import { createTasksPanel } from "./tasks-panel.ts";
import type { ProcessTree, Snapshot } from "./tasks/contract.ts";
import { TestDocument, TestElement } from "./ws-view/test-dom.ts";

const registrySource = readFileSync(
  new URL("../../internal/wswhiteboard/assets/activity-lease.js", import.meta.url), "utf8");
const path = "/api/tasks/snapshot";
const first = path + "?history=1";
const hostOnly = path + "?processes=0";

function sample(ts: number, cpu: number, daemon?: number): Snapshot {
  const pass: ProcessTree | undefined = daemon === undefined ? undefined : {
    process_ts: ts, total_processes: 1, truncated: false, attribution: "complete", process_status: "ok",
    processes: [{
      pid: 42, ppid: 1, name: "daemon", state: "running", role: "ws-mcp", summary: false, child_count: 0,
      cpu_pct: daemon, rss_bytes: 1024, io_read_bps: 0, io_write_bps: 0, handles: 8,
      status: { cpu: "ok", rss: "ok", io: "ok", handles: "ok" },
    }],
  };
  return {
    ...pass,
    capabilities: { disk: true, gpu: false, vram: false, handles: "fd" },
    host: {
      ts, os: "linux", core_count: 1, core_pct: [cpu], cpu_pct: cpu, daemon_pid: 42,
      daemon_threads: 2, daemon_handles: 8, uptime_s: 100, mem_pct: 30, mem_used_bytes: 3000,
      mem_total_bytes: 10000, swap_used_bytes: 0, swap_total_bytes: 0,
      disk_read_bps: 1e6, disk_write_bps: 0, net_rx_bps: 0, net_tx_bps: 0,
      status: {
        cpu: "ok", cores: "ok", memory: "ok", swap: "ok", disk: "ok", network: "ok",
        uptime: "ok", threads: "ok", handles: "ok",
      },
    },
  };
}

function fixture() {
  const doc = new TestDocument();
  const create = doc.createElement.bind(doc);
  let transfers = 0, now = 0, sequence = 0;
  let read: (() => void) | undefined, write: (() => void) | undefined;
  const timers = new Map<number, { delay: number; run: () => void }>();
  const requests: { url: string; signal: AbortSignal; resolve: (res: Response) => void }[] = [];
  const errors: unknown[] = [];
  const win = Object.assign(create("window"), {
    document: doc, performance: { now: () => now },
    console: { error: (...args: unknown[]) => errors.push(args) },
    setTimeout(run: () => void, delay: number) {
      timers.set(++sequence, { delay, run });
      return sequence;
    },
    clearTimeout(id: number) { timers.delete(id); },
    fetch: (url: string, init: RequestInit) => new Promise<Response>(resolve => {
      requests.push({ url, signal: init.signal!, resolve });
    }),
    wsLayoutScheduler: {
      readPhase(fn: () => void) { read = fn; },
      writePhase(fn: () => void) { write = fn; },
      cancelOwner() { read = write = undefined; },
    },
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    ResizeObserver: class {
      callback: (entries: unknown[]) => void;
      constructor(fn: (entries: unknown[]) => void) { this.callback = fn; }
      observe(target: Element) { this.callback([{ target, contentRect: { width: 500, height: 640 } }]); }
      disconnect() {}
    },
    MutationObserver: class { observe() {} disconnect() {} },
  });
  Object.assign(doc, {
    defaultView: win, documentElement: doc.body,
    createElementNS: (_ns: string, tag: string) => create(tag),
    createElement(tag: string) {
      const node = Object.assign(create(tag), { dataset: {}, remove() { node.parentNode?.removeChild(node); } });
      if (tag === "canvas") Object.assign(node, { width: 300, height: 150, getContext: () => null });
      return node;
    },
  });
  new Function("window", registrySource)(win);
  const registry = activityLeaseFor(doc.doc.defaultView)!;
  const panel = createTasksPanel(doc.doc, key => key.split(".").at(-1)!, () => { transfers++; });
  doc.body.appendChild(panel.controls as unknown as TestElement);
  doc.body.appendChild(panel.root as unknown as TestElement);
  const find = (selector: string) => doc.body.querySelector(selector)!;
  const status = find(".tasks-status");
  const pause = find(".tasks-pause"), move = find(".tasks-transfer");
  const message = find(".tasks-message"), tree = find(".tasks-processes");
  function flush() {
    assert.deepEqual(errors, []);
    read?.();
    read = undefined;
    write?.();
    write = undefined;
  }
  function pull(url: string, after = 2000) {
    assert.equal(timers.size, 1);
    const [id, timer] = [...timers][0]!;
    assert.equal(timer.delay, after);
    timers.delete(id);
    now += after;
    const index = requests.length;
    timer.run();
    assert.deepEqual(errors, []);
    const request = requests[index]!;
    assert.equal(request.url, url);
    return {
      signal: request.signal,
      async reply(data: Snapshot | number) {
        request.resolve(typeof data === "number" ? new Response(null, { status: data }) : Response.json(data));
        await new Promise<void>(resolve => setImmediate(resolve));
        flush();
      },
    };
  }
  const counts = () => registry.snapshot().totals;
  const idle = (leases = 0) => {
    assert.deepEqual(errors, []);
    assert.deepEqual(counts(), { leases, activeLeases: 0, timers: 0, listeners: 0, observers: 0, raf: 0 });
    assert.equal(timers.size, 0);
    assert.ok(!read && !write);
    assert.ok(panel.controls.hidden);
    for (const canvas of panel.root.querySelectorAll("canvas")) {
      assert.equal(canvas.width, 0);
      assert.equal(canvas.height, 0);
    }
  };
  return { panel, find, status, message, pause, move, tree, counts, registry, idle, pull, flush,
    transfers: () => transfers, timers, requests };
}

test("full and host-only pulls share chart history and daemon KPIs, only process passes update the tree", async () => {
  const t = fixture();
  t.idle();
  assert.equal(t.requests.length, 0);
  const release = t.panel.resume();
  assert.ok(t.tree.hidden && !t.message.hidden);
  const snapshot = sample(1000, 20, 3);
  snapshot.history = {
    aggregate: [{ ts: 0, cpu_pct: 5, mem_pct: 0, disk_read_bps: 20e6, disk_write_bps: 0 }],
    live: [], aggregate_step_ms: 5000, disk_validity_known: true,
  };
  await t.pull(first, 0).reply(snapshot);
  assert.equal(t.status.textContent, "live");
  assert.ok(!t.tree.hidden && t.message.hidden);
  const row = t.find(".tasks-process-row");
  const stats = t.find(".tasks-stats");
  assert.match(stats.textContent, /20\.0%.*3\.0%/);
  const host = sample(3000, 45);
  host.capabilities.handles = "handle";
  await t.pull(hostOnly).reply(host);
  assert.match(stats.textContent, /45\.0%.*3\.0%/);
  assert.equal(t.find('[data-key="fd"]').textContent, "fd");
  assert.equal(t.find(".tasks-process-row"), row);
  await t.pull(path).reply(sample(5000, 50, 7));
  assert.match(row.textContent, /7\.0%/);
  assert.match(stats.textContent, /50\.0%.*7\.0%/);
  t.find(".tasks-metrics").children[2]!.emit("click");
  t.flush();
  assert.match(stats.textContent, /peak_read20\.0 MB\/s/);
  release();
  t.idle();
});

test("pausing before the first sample or between ticks gates only polling and unpause rehydrates", async () => {
  const t = fixture();
  t.panel.resume();
  t.pause.emit("click");
  assert.equal(t.message.textContent, "paused");
  assert.equal(t.timers.size, 0);
  assert.equal(t.requests.length, 0);
  t.pause.emit("click");
  await t.pull(first, 0).reply(sample(1000, 20, 3));
  t.pause.emit("click");
  assert.equal(t.timers.size, 0);
  assert.equal(t.status.textContent, "paused");
  assert.ok(t.message.hidden && !t.tree.hidden);
  t.pause.emit("click");
  assert.equal(t.status.textContent, "loading");
  await t.pull(first).reply(sample(3000, 33, 0));
  assert.equal(t.status.textContent, "live");
  assert.match(t.find(".tasks-stats").textContent, /33\.0%.*0\.0%/);
  t.panel.dispose();
  t.idle();
});

test("pause cancels the request but keeps controls, chart and process selection active across transfers", async () => {
  const t = fixture();
  const release = t.panel.resume();
  const counts = t.counts();
  assert.ok(counts.listeners > 0 && counts.observers > 0);
  assert.equal(t.move.getAttribute("title"), "float");
  assert.equal(t.pause.getAttribute("aria-label"), "pause");
  await t.pull(first, 0).reply(sample(1000, 20, 3));
  const pending = t.pull(hostOnly);
  t.pause.emit("click");
  assert.ok(pending.signal.aborted);
  assert.equal(t.timers.size, 0);
  assert.equal(t.status.textContent, "paused");
  assert.equal(t.pause.getAttribute("title"), "resume");
  await pending.reply(403);
  t.tree.emit("click", { target: t.find(".tasks-process-row") });
  t.find(".tasks-metric").emit("click");
  t.flush();
  assert.ok(t.find(".tasks-graph").hidden && !t.find("aside").hidden);
  t.move.emit("click");
  assert.equal(t.transfers(), 1);
  release();
  t.idle();
  t.move.emit("click");
  assert.equal(t.transfers(), 1);
  t.panel.setMode("drawer");
  t.panel.resume();
  t.flush();
  assert.equal(t.move.getAttribute("aria-label"), "dock");
  assert.equal(t.status.textContent, "paused");
  assert.ok(t.find(".tasks-graph").hidden && !t.find("aside").hidden);
  assert.equal(t.timers.size, 0);
  t.pause.emit("click");
  assert.deepEqual(t.counts(), counts);
  await t.pull(first).reply(sample(5000, 45, 7));
  assert.equal(t.status.textContent, "live");
  t.panel.dispose();
  t.idle();
});

test("transient faults distinguish empty and stale views and recover even when the first success is host-only", async () => {
  const t = fixture();
  t.panel.resume();
  await t.pull(first, 0).reply(503);
  assert.equal(t.status.textContent, "failed");
  assert.equal(t.message.textContent, "failed_hint");
  await t.pull(hostOnly).reply(sample(3000, 30));
  assert.equal(t.status.textContent, "live");
  assert.ok(t.tree.hidden && !t.find(".tasks-performance").hidden);
  assert.equal(t.message.textContent, "loading");
  await t.pull(path).reply(sample(5000, 25, 5));
  await t.pull(hostOnly).reply(500);
  assert.equal(t.status.textContent, "stale");
  assert.match(t.find(".tasks-stats").textContent, /25\.0%/);
  t.panel.resume();
  assert.equal(t.status.textContent, "stale");
  await t.pull(first).reply(sample(9000, 12, 4));
  assert.equal(t.status.textContent, "live");
  assert.match(t.find(".tasks-stats").textContent, /12\.0%/);
  t.panel.dispose();
  t.idle();
});

for (const code of [401, 403, 404]) {
  test(`HTTP ${code} persists through pause attempts, visibility and host changes`, async () => {
    const t = fixture();
    const release = t.panel.resume();
    const request = t.pull(first, 0);
    if (code === 403) {
      await request.reply(sample(1000, 20, 3));
      await t.pull(hostOnly).reply(code);
    } else await request.reply(code);
    const state = code === 404 ? "unsupported" : "denied";
    assert.equal(t.status.textContent, state);
    assert.equal(t.message.textContent, state + "_hint");
    assert.ok(t.tree.hidden && t.find(".tasks-performance").hidden && !t.message.hidden);
    assert.ok((t.pause.dom as HTMLButtonElement).disabled);
    assert.equal(t.timers.size, 0);
    release();
    t.idle();
    t.panel.setMode("drawer");
    t.panel.resume();
    t.pause.emit("click");
    t.move.emit("click");
    assert.equal(t.transfers(), 1);
    assert.equal(t.status.textContent, state);
    assert.equal(t.timers.size, 0);
    t.panel.dispose();
    t.idle();
  });
}

test("registry suspension, adapter cleanup and disposal release pending work and reject late responses", async () => {
  const t = fixture();
  t.registry.setDocumentActive(false);
  const release = t.panel.resume();
  t.idle(1);
  t.registry.setDocumentActive(true);
  const counts = t.counts();
  await t.pull(first, 0).reply(sample(1000, 35, 5));
  assert.ok(t.panel.root.querySelector("canvas")!.width > 0);
  const old = t.pull(hostOnly);
  t.find(".tasks-metric").emit("click");
  t.registry.setDocumentActive(false);
  assert.ok(old.signal.aborted);
  t.idle(1);
  t.registry.setDocumentActive(true);
  assert.deepEqual(t.counts(), counts);
  const restored = t.pull(first);
  await old.reply(403);
  assert.equal(t.status.textContent, "loading");
  await restored.reply(sample(5000, 42, 7));
  assert.equal(t.status.textContent, "live");
  release();
  t.idle();
  t.panel.resume();
  release();
  const pending = t.pull(first);
  t.panel.dispose();
  assert.ok(pending.signal.aborted);
  t.panel.resume();
  await pending.reply(sample(7000, 50, 2));
  t.idle();
  assert.equal(t.panel.root.parentNode, null);
  assert.equal(t.panel.controls.parentNode, null);
});
