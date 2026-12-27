import assert from "node:assert/strict";
import test from "node:test";
import type { ActivityLeaseHandle } from "../lib/activity-lease.ts";
import { TestDocument, TestElement } from "../ws-view/test-dom.ts";
import type { Capabilities, ProcessRow, ProcessTree } from "./contract.ts";
import { bytes, percent, rate } from "./format.ts";
import { ProcessModel } from "./process-model.ts";
import { createProcessTree } from "./process-tree.ts";

function row(pid: number, ppid = 0, patch: Partial<ProcessRow> = {}): ProcessRow {
  return {
    pid, ppid, name: "p" + pid, state: "running", summary: false, role: "", child_count: 0,
    cpu_pct: 0, rss_bytes: 0, io_read_bps: 0, io_write_bps: 0, handles: 0,
    status: { cpu: "ok", rss: "ok", io: "ok", handles: "ok" }, ...patch,
  };
}

test("initial expansion follows daemon paths and PID 1, search shows ancestors and keeps disclosures", () => {
  const model = new ProcessModel();
  const rows = [
    row(11, 10, { role: "agent" }), row(10, 9, { role: "ws-mcp" }),
    row(9, 8), row(8, 1), row(1), row(12, 11), row(73, 12, { name: "Writer" }), row(15, 11),
  ];
  const ids = (query = "") => model.visible(query).map(item => item.row.pid);
  model.update(rows);
  assert.deepEqual(ids(), [1, 8, 9, 10, 11]);
  assert.deepEqual(ids(" wRiT "), [1, 8, 9, 10, 11, 12, 73]);
  assert.equal(model.visible("73").at(-1)?.depth, 6);
  assert.deepEqual(ids(), [1, 8, 9, 10, 11]);
  model.toggle(9);
  model.update(rows);
  assert.deepEqual(ids(), [1, 8, 9]);
  model.toggle();
  assert.deepEqual(ids(), [1, 8, 9, 10, 11, 12, 73, 15]);
  model.toggle();
  assert.deepEqual(ids(), [1]);
  model.update([row(33)]);
  model.update(rows);
  assert.deepEqual(ids(), [1, 8, 9, 10, 11]);
});

test("missing parents, explicit roots and zero PPIDs stay roots, null sorts after measured zero either way", () => {
  const model = new ProcessModel();
  model.update([
    row(0), row(1, 37, { cpu_pct: 2 }), row(2, 1, { cpu_pct: null }),
    row(3, 1), row(4, 1, { root: true, cpu_pct: 4 }), row(5, 1, { cpu_pct: 10 }),
    row(6, 1, { cpu_pct: 0.04 }), row(7, 1, { cpu_pct: 0.03 }),
  ]);
  const ids = () => model.visible("").map(item => item.row.pid);
  assert.deepEqual(ids(), [4, 1, 5, 6, 7, 3, 2, 0]);
  model.setSort("cpu");
  assert.deepEqual(ids(), [0, 1, 3, 7, 6, 5, 2, 4]);
  model.setSort("pid");
  assert.deepEqual(ids(), [0, 1, 2, 3, 5, 6, 7, 4]);
});

test("units preserve zero, null, decimal throughput and unclamped summary CPU", () => {
  assert.deepEqual([percent(null), bytes(null), rate(null)], ["—", "—", "—"]);
  assert.deepEqual([percent(0), bytes(0), rate(0)], ["0.0%", "0 MB", "0.0 MB/s"]);
  assert.equal(percent(105.28), "105.3%");
  assert.equal(bytes(512 * 2 ** 20), "512 MB");
  assert.equal(bytes(3 * 2 ** 29), "1.5 GB");
  assert.equal(rate(12_345_678), "12.3 MB/s");
});

function fixture() {
  const doc = new TestDocument();
  Object.assign(doc, { createElementNS: (_ns: string, tag: string) => doc.createElement(tag) });
  const lease: Pick<ActivityLeaseHandle, "addListener"> = {
    addListener(target, type, listener) {
      target.addEventListener(type, listener);
      return () => target.removeEventListener(type, listener);
    },
  };
  const tree = createProcessTree(doc.doc, (key, ...args) => [key.split(".").at(-1), ...args].join(" "));
  const root = doc.body.appendChild(tree.root as unknown as TestElement);
  const resume = () => tree.resume(lease as ActivityLeaseHandle);
  const find = (selector: string) => {
    const node = root.querySelector(selector);
    assert.ok(node, selector);
    return node;
  };
  const click = (target: TestElement) => root.emit("click", { target });
  const update = (processes: ProcessRow[], patch: Partial<ProcessTree> = {}, handles: Capabilities["handles"] = "fd") =>
    tree.update({
      processes, total_processes: processes.length, truncated: false,
      process_ts: 1, process_status: "ok", attribution: "complete", ...patch,
    }, { handles, gpu: false, vram: false, disk: false });
  return { root, resume, release: resume(), find, click, update };
}

test("keyed nodes survive reorder and repaint, true PPID and handle kind refresh, removed keys leave the DOM", () => {
  const { update, click, find, release } = fixture();
  update([row(42, 99, { name: "<input>", cpu_pct: 1 }), row(7)]);
  const body = find("tbody");
  const first = find('[data-pid="42"]');
  assert.equal(body.firstChild, first);
  assert.equal(first.querySelector("input"), null);
  click(first);
  const detail = find("aside");
  assert.match(detail.textContent, /<input>.*ppid 99/);
  const name = find(".tasks-process-name");
  update([row(42, 100, { name: "renamed", handles: null }), row(7, 0, { cpu_pct: 2 })], {}, "handle");
  assert.equal(body.children[1], first);
  assert.equal(first.querySelector("button.tasks-process-name"), name);
  assert.match(detail.textContent, /renamed.*ppid 100.*handles —/);
  update([row(7)]);
  assert.equal(first.parentNode, null);
  assert.equal(detail.hidden, true);
  release();
});

test("summary keeps counts and available rollups, discloses missing children, lists read and write separately", () => {
  const { update, click, find, release } = fixture();
  update([row(1), row(-7, 1, {
    name: "exec", role: "exec", summary: true, child_count: 43,
    cpu_pct: 120.25, rss_bytes: null, io_read_bps: 1e6, io_write_bps: 2e6, handles: 0,
    status: { cpu: "failed", rss: "failed", io: "warming", handles: "failed" },
  })], { total_processes: 331, truncated: true, attribution: "degraded" });
  assert.equal(find(".tasks-process-count").textContent, "331");
  assert.match(find(".tasks-process-notice").textContent, /truncated.*degraded/);
  const summary = find('[data-pid="-7"]');
  assert.deepEqual(summary.children.map(c => c.textContent), ["summary 43", "—", "120.3%*", "—", "3.0 MB/s*", "0*"]);
  click(summary);
  const detail = find("aside");
  assert.match(detail.textContent, /partial.*unavailable.*read 1.0 MB\/s.*warming.*write 2.0 MB\/s/);
  assert.doesNotMatch(detail.textContent, /-7/);
  click(find(".tasks-process-close"));
  assert.equal(detail.hidden, true);
  release();
});

test("lease teardown and resume preserve sort, expansion and search without duplicate listeners", () => {
  const { update, click, find, root, release, resume } = fixture();
  update([row(10), row(11, 10), row(12, 10)]);
  const body = find("tbody");
  const input = find("input");
  const expand = find(".tasks-process-expand");
  click(expand);
  click(find('[data-key="pid"]'));
  click(find('[data-key="pid"]'));
  assert.equal(body.children[1]?.getAttribute("data-pid"), "12");
  Object.assign(input, { value: "11" });
  input.emit("input");
  assert.equal(body.children.length, 2);
  release();
  for (const node of [root, input]) for (const listeners of node.listeners.values()) assert.equal(listeners.size, 0);
  const stop = resume();
  assert.equal(body.children.length, 2);
  Object.assign(input, { value: "" });
  input.emit("input");
  assert.equal(body.children[1]?.getAttribute("data-pid"), "12");
  click(find(".tasks-process-twist"));
  assert.equal(body.children.length, 1);
  stop();
});

test("200-row cap includes summaries and failure clears prior rows until recovery", () => {
  const { update, find, release } = fixture();
  update([row(-3, 0, { summary: true, child_count: 20 }), ...Array.from({ length: 299 }, (_, i) => row(i + 1))]);
  assert.equal(find("tbody").children.length, 200);
  assert.equal(find('[data-pid="-3"]').parentNode, find("tbody"));
  for (const process_status of ["failed", "unsupported"] as const) {
    update([], { process_status });
    assert.equal(find("tbody").children.length, 0);
    assert.equal(find(".tasks-process-empty").textContent, process_status);
  }
  update([row(9)]);
  assert.equal(find("tbody").children.length, 1);
  assert.equal(find(".tasks-process-empty").hidden, true);
  release();
});
