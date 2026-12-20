import test from "node:test";
import assert from "node:assert/strict";
import {
  normalizeAgentStatus, formatElapsed, computeAgentElapsedMs, formatBytes, contextRingMetrics,
  shortRoleLabel, fitEndedRow, parseOverviewAgentsPayload, createController,
} from "./overview-agents.ts";
import type { holdConfirm } from "./lib/hold-confirm.ts";
import type { ControllerOptions, OverviewAgentItem } from "./overview-agents.ts";
import { TestDocument, TestElement } from "./ws-view/test-dom.ts";
import { waitUntil } from "../../internal/wstestutil/js/testwait.mjs";

const FOLLOWUP_QUIESCENCE_MS = 250;
const CANCELLED_RETRY_QUIESCENCE_MS = 100;

const item = (extra: Partial<OverviewAgentItem> = {}): OverviewAgentItem =>
  ({ replyId: "worker", label: "Worker", status: "running", href: "/s/worker", ...extra });

test("status normalization follows live phases and terminal evidence wins", () => {
  for (const phase of ["running", "thinking", "replying"]) {
    const result = normalizeAgentStatus(item({ phase }));
    assert.equal(result.tone, "running"); assert.equal(result.active, true); assert.equal(result.spinning, true);
  }
  for (const phase of ["tool", "permission", "compacting", "holding", "idle"]) {
    const result = normalizeAgentStatus(item({ phase }));
    assert.equal(result.tone, phase); assert.equal(result.active, true);
    assert.equal(result.spinning, ["tool", "compacting"].includes(phase));
  }
  for (const status of ["done", "closed", "handed_off", "failed"]) {
    const result = normalizeAgentStatus(item({ status, phase: "tool" }));
    assert.equal(result.tone, status); assert.equal(result.active, false); assert.equal(result.spinning, false);
  }
  assert.equal(normalizeAgentStatus(item({ phase: "thinking" })).labelKey, "js.hud.state.thinking");
  assert.equal(normalizeAgentStatus(item({ phase: "replying" })).labelKey, "js.overview.agents.state.replying");
  assert.equal(normalizeAgentStatus(item({ status: "unknown" })).tone, "idle");
});
test("compact duration formatting at second, minute, hour and day boundaries", () => {
  for (const n of [undefined, 0, -2, Number.NaN, Infinity]) assert.equal(formatElapsed(n), "");
  assert.equal(formatElapsed(4000), "4s");
  assert.equal(formatElapsed(59_999), "59s");
  assert.equal(formatElapsed(60_000), "1m 00s");
  assert.equal(formatElapsed(134_000), "2m 14s");
  assert.equal(formatElapsed(4_080_000), "1h 08m");
  assert.equal(formatElapsed(90_000_000), "1d 01h");
});
test("active elapsed uses the turn clock; ended duration stays frozen", () => {
  assert.equal(computeAgentElapsedMs(item({ startedAtMs: 100, turnStartedAtMs: 500, activeMs: 7 }), 1500), 1000);
  assert.equal(computeAgentElapsedMs(item({ startedAtMs: 100 }), 1500), 1400);
  assert.equal(computeAgentElapsedMs(item({ activeMs: 42 }), 1500), 42);
  assert.equal(computeAgentElapsedMs(item({ startedAtMs: 2000 }), 1500), 0);
  for (const status of ["done", "closed", "failed", "handed_off"]) {
    assert.equal(computeAgentElapsedMs(item({ status, activeMs: 77, startedAtMs: 100, endedAtMs: 500 }), 9000), 77);
    assert.equal(computeAgentElapsedMs(item({ status, startedAtMs: 100, endedAtMs: 500 }), 9000), 400);
    assert.equal(computeAgentElapsedMs(item({ status }), 9000), 0);
    assert.equal(computeAgentElapsedMs(item({ status, startedAtMs: 500, endedAtMs: 100 }), 9000), 0);
  }
});
test("union elapsed adds settled ActiveMs only for an authoritative open segment", () => {
  const held = item({ status: "holding", phase: "holding", activeMs: 4000, activityStartedAtMs: 10_000, startedAtMs: 1000 });
  assert.equal(computeAgentElapsedMs(held, 16_000), 10_000);
  assert.equal(computeAgentElapsedMs(held, 26_000), 20_000);
  // Own-turn -> wait continuity: the turn clears but the union start and total persist.
  assert.equal(computeAgentElapsedMs(item({ status: "running", phase: "thinking", activeMs: 4000, activityStartedAtMs: 10_000, turnStartedAtMs: 10_000 }), 16_000), 10_000);
  // An open union segment takes precedence over the legacy turn fallback.
  assert.equal(computeAgentElapsedMs(item({ startedAtMs: 100, turnStartedAtMs: 500, activeMs: 7, activityStartedAtMs: 1000 }), 2000), 1007);
  // No segment: holding/idle stay frozen at settled time; legacy fallback unchanged.
  assert.equal(computeAgentElapsedMs(item({ status: "holding", phase: "holding", activeMs: 3000, activityStartedAtMs: 0, startedAtMs: 100, turnStartedAtMs: 500 }), 9000), 3000);
  assert.equal(computeAgentElapsedMs(item({ status: "idle", phase: "idle", activeMs: 7000, startedAtMs: 100, turnStartedAtMs: 500 }), 9000), 7000);
  assert.equal(computeAgentElapsedMs(item({ startedAtMs: 100, turnStartedAtMs: 500, activeMs: 7, activityStartedAtMs: 0 }), 1500), 1000);
  // Terminal rows ignore even a stale projected segment.
  for (const status of ["done", "failed", "closed"]) {
    assert.equal(computeAgentElapsedMs(item({ status, activeMs: 77, activityStartedAtMs: 1000, startedAtMs: 100, endedAtMs: 500 }), 9000), 77);
  }
  // A future segment clamps to settled time.
  assert.equal(computeAgentElapsedMs(item({ status: "holding", activeMs: 4000, activityStartedAtMs: 20_000 }), 16_000), 4000);
  const parsed = parseOverviewAgentsPayload({ topics: { t: { active: [item({ activityStartedAtMs: 10_000 }),
    { replyId: "badseg", label: "Bad", status: "running", href: "/s/badseg", activityStartedAtMs: "bad" }], ended: [] } } })!;
  assert.equal(parsed.topics.t!.active[0]!.activityStartedAtMs, 10_000);
  assert.equal(parsed.topics.t!.active[1]!.activityStartedAtMs, undefined);
});
test("passive memory formatting omits absent values", () => {
  for (const n of [undefined, 0, -1, Number.NaN]) assert.equal(formatBytes(n), "");
  assert.equal(formatBytes(412 * 1024 ** 2), "412 MB");
  assert.equal(formatBytes(1.2 * 1024 ** 3), "1.2 GB");
  assert.equal(formatBytes(768), "768 B");
  assert.equal(formatBytes(2048), "2 KB");
});
test("context ring clamps values and changes at exact warm/hot thresholds", () => {
  assert.deepEqual(contextRingMetrics(-1), { pct: 0, tone: "normal", dashoffset: 37.7, circumference: 37.7 });
  assert.equal(contextRingMetrics(64.9).tone, "normal");
  assert.equal(contextRingMetrics(65).tone, "warm");
  assert.equal(contextRingMetrics(84.9).tone, "warm");
  assert.equal(contextRingMetrics(85).tone, "hot");
  assert.equal(contextRingMetrics(120).dashoffset, 0);
  assert.equal(contextRingMetrics(Number.NaN).pct, 0);
});
test("roles stay concise with readable fallback labels", () => {
  assert.equal(shortRoleLabel(item({ role: "implementation" })), "impl");
  assert.equal(shortRoleLabel(item({ role: "reviewer" })), "review");
  assert.equal(shortRoleLabel(item({ role: "exploration" })), "explore");
  assert.equal(shortRoleLabel(item({ label: "  CSS   audit  worker " })), "CSS audit");
  assert.equal(shortRoleLabel(item({ role: "", label: "" })), "worker");
  assert.ok(shortRoleLabel(item({ label: "a-very-long-worker-session-name" })).length <= 18);
});
test("V4-B fit reserves 132px hover expansion and accounts for overflow pill", () => {
  const params = { containerWidth: 400, summaryWidth: 70, pillWidths: [45, 45, 45, 45],
    moreWidth: 25, gap: 4, trayPad: 8 };
  assert.deepEqual(fitEndedRow(params), { visibleCount: 3, overflowCount: 1 });
  assert.deepEqual(fitEndedRow({ ...params, hoverHeadroom: 0 }), { visibleCount: 4, overflowCount: 0 });
  assert.deepEqual(fitEndedRow({ ...params, containerWidth: 500 }), { visibleCount: 4, overflowCount: 0 });
  assert.deepEqual(fitEndedRow({ ...params, containerWidth: 100 }), { visibleCount: 0, overflowCount: 4 });
  assert.deepEqual(fitEndedRow({ ...params, containerWidth: 0 }), { visibleCount: 0, overflowCount: 4 });
  assert.deepEqual(fitEndedRow({ ...params, pillWidths: [] }), { visibleCount: 0, overflowCount: 0 });
  assert.deepEqual(fitEndedRow({ ...params, containerWidth: 70 + 4 + 8 + 132 + 45, pillWidths: [45] }),
    { visibleCount: 1, overflowCount: 0 });
});
test("all pills fit even when the overflow badge would be wider than the final pill", () => {
  assert.deepEqual(fitEndedRow({ containerWidth: 300, summaryWidth: 70, pillWidths: [50, 20],
    moreWidth: 60, gap: 4, trayPad: 8 }), { visibleCount: 2, overflowCount: 0 });
});
test("fitting every width never overcommits the budget even with +N", () => {
  const pillWidths = [42, 63, 50, 72, 40], summaryWidth = 75, gap = 4, trayPad = 8, moreWidth = 30;
  for (let containerWidth = 0; containerWidth < 900; containerWidth++) {
    const { visibleCount, overflowCount } = fitEndedRow({ containerWidth, summaryWidth, gap, trayPad, moreWidth, pillWidths });
    assert.equal(visibleCount + overflowCount, pillWidths.length);
    if (!visibleCount) continue;
    const used = pillWidths.slice(0, visibleCount).reduce((a, b) => a + b, 0) + gap * (visibleCount - 1)
      + (overflowCount ? gap + moreWidth : 0);
    assert.ok(used <= containerWidth - summaryWidth - gap - trayPad - 132);
  }
});
test("payload parser accepts wire optional fields, terminal reports and children", () => {
  const raw = { owner: "owner", canControl: true, topics: { topic: {
    active: [item({ contextPct: 0, git: { dirty: 0, ahead: 1 }, children: [{ replyId: "child", label: "Explore", status: "running", href: "/s/child" }] })],
    ended: [item({ status: "failed", lastTurn: { error: "test failed", finished_at: "2026-12-05T00:00:00Z" } })],
  } } };
  assert.deepEqual(JSON.parse(JSON.stringify(parseOverviewAgentsPayload(raw))), raw);
});
test("legacy fixtures and malformed fields degrade without throwing or prototype lookup", () => {
  for (const raw of [{ panels: [] }, {}, { topics: null }, { topics: [] }, { topics: "invalid" }])
    assert.deepEqual(parseOverviewAgentsPayload(raw), { owner: "", canControl: false, topics: {} });
  for (const raw of [null, [], "x", 1]) assert.equal(parseOverviewAgentsPayload(raw), null);
  const parsed = parseOverviewAgentsPayload({ topics: JSON.parse('{"__proto__":{"active":null,"ended":[]},"constructor":{"active":[null,4,{"replyId":"x","status":"idle","contextPct":"bad"}],"ended":null}}') })!;
  assert.equal(parsed.topics["__proto__"]!.active.length, 0);
  assert.deepEqual(parsed.topics["constructor"]!.active[0], item({ replyId: "x", label: "x", status: "idle", href: "/s/x" }));
});

test("delayed SSE, changed telemetry focus and ended controls", { skip: !process.env.WS_PLAYWRIGHT_MODULE }, async () => {
  const { createRequire } = await import("node:module");
  const require = createRequire(import.meta.url);
  const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE!);
  const { buildSync } = require("esbuild");
  const bundle = buildSync({
    stdin: { contents: 'import { createController } from "./overview-agents.ts"; window.WsOverviewAgents = { createController };',
      resolveDir: import.meta.dirname, loader: "ts" },
    bundle: true, format: "iife", write: false,
  }).outputFiles[0].text;
  const { refreshRegressions } = require("../../internal/wsdashboard/testdata/overview-related-agents.browser.cjs");
  const browser = await chromium.launch({ headless: true });
  try { await refreshRegressions(browser, bundle); } finally { await browser.close(); }
});

test("overview payload keeps a valid usage summary and drops a malformed one", () => {
  const usage = { input: 1200, output: 300, cacheRead: 0, cacheWrite: 0, cacheHitPct: 0, usd: 0.02, priced: true };
  const raw = { owner: "o", canControl: false, topics: { a: { active: [
    { replyId: "w1", label: "W1", status: "running", usage }, { replyId: "w2", label: "W2", status: "running", usage: "bad" }, { replyId: "w3", label: "W3", status: "running" }], ended: [] } } };
  const parsed = parseOverviewAgentsPayload(raw)!.topics.a!.active;
  assert.deepEqual(parsed[0]!.usage, usage);
  assert.equal(parsed[1]!.usage, undefined);
  assert.equal(parsed[2]!.usage, undefined);
});

class OverviewElement extends TestElement {
  private readonly rawData: Record<string, string> = {};
  readonly dataset: Record<string, string> = new Proxy(this.rawData, {
    set: (target, prop: string, value: string) => {
      target[prop] = String(value);
      super.setAttribute("data-" + prop.replace(/[A-Z]/g, m => "-" + m.toLowerCase()), String(value));
      return true;
    },
    deleteProperty: (target, prop: string) => {
      delete target[prop];
      super.removeAttribute("data-" + prop.replace(/[A-Z]/g, m => "-" + m.toLowerCase()));
      return true;
    },
  });
  scrollWidth = 60;
  title = "";
  href = "";
  type = "";
  disabled = false;
  override get classList() {
    const base = super.classList;
    return {
      ...base,
      add: (name: string) => { if (!base.contains(name)) this.className = (this.className ? this.className + " " : "") + name; },
    };
  }
  append(...nodes: (TestElement | string)[]) {
    for (const n of nodes) {
      if (typeof n === "string") {
        const text = new OverviewElement("#TEXT", this.ownerDocument);
        text.textContent = n;
        this.appendChild(text);
      } else {
        this.appendChild(n);
      }
    }
  }
  remove() { this.parentNode?.removeChild(this); }
  replaceChildren(...nodes: (TestElement | string)[]) {
    for (const c of [...this.children]) this.removeChild(c);
    this.append(...nodes);
  }
  override getBoundingClientRect() { return { ...this.rect, x: this.rect.left, y: this.rect.top, toJSON: () => ({}) }; }
  focus() { (this.ownerDocument as unknown as { activeElement: TestElement }).activeElement = this; }
  override setAttribute(name: string, value: string) {
    super.setAttribute(name, value);
    if (name.startsWith("data-")) {
      const camel = name.slice(5).replace(/-([a-z])/g, (_, c: string) => c.toUpperCase());
      this.dataset[camel] = String(value);
    }
  }
  click() {
    for (const fn of this.listeners.get("click") || []) {
      fn({ target: this, relatedTarget: null, key: "", defaultPrevented: false, stopped: false,
        preventDefault() {}, stopPropagation() { this.stopped = true; } });
    }
  }
}

function createOverviewControllerEnv(t: test.TestContext, actions: Partial<ControllerOptions> = {}) {
  const doc = new TestDocument();
  doc.createElement = (tag: string) => new OverviewElement(tag, doc);
  const fullDoc = Object.assign(doc, {
    body: new OverviewElement("body", doc),
    activeElement: null as TestElement | null,
    hidden: false,
    createTextNode(text: string) {
      const node = new OverviewElement("#TEXT", doc);
      node.textContent = text;
      return node;
    },
    createElementNS(_ns: string, tag: string) { return new OverviewElement(tag, doc); },
  });
  const winListeners = new Map<string, Set<() => void>>();
  const win = {
    innerWidth: 1440, innerHeight: 900,
    addEventListener(type: string, fn: () => void) {
      if (!winListeners.has(type)) winListeners.set(type, new Set());
      winListeners.get(type)!.add(fn);
    },
    removeEventListener(type: string, fn: () => void) { winListeners.get(type)?.delete(fn); },
  };
  const requests: string[] = [];
  let handler: (url: string, init?: RequestInit) => Response | Promise<Response> = () => new Response("{}", { status: 200 });
  const prev = {
    document: globalThis.document,
    window: globalThis.window,
    Node: globalThis.Node,
    fetch: globalThis.fetch,
    requestAnimationFrame: globalThis.requestAnimationFrame,
    cancelAnimationFrame: globalThis.cancelAnimationFrame,
  };
  Object.assign(globalThis, {
    document: fullDoc,
    window: win,
    Node: OverviewElement,
    fetch: (url: string | URL | Request, init?: RequestInit) => {
      const s = String(url);
      requests.push(s);
      return Promise.resolve(handler(s, init));
    },
    requestAnimationFrame: () => 1,
    cancelAnimationFrame: () => {},
  });
  const list = new OverviewElement("div", doc);
  const gutter = new OverviewElement("div", doc);
  const card = new OverviewElement("div", doc);
  list.appendChild(gutter);
  list.appendChild(card);
  const overlay = {
    panel: new OverviewElement("div", doc).dom,
    scroll: new OverviewElement("div", doc).dom,
    list: list.dom,
    rows: new Map([["t1", { row: new OverviewElement("div", doc).dom, gutter: gutter.dom, card: card.dom, topic: "t1" }]]),
  };
  const ctrl = createController({
    rid: "owner",
    getOverlay: () => overlay,
    isActive: () => true,
    openSession: () => {},
    jumpToTopic: () => {},
    canControl: () => false,
    ...actions,
  });
  t.after(() => {
    try { ctrl.exit(); } finally { Object.assign(globalThis, prev); }
  });
  return {
    doc: fullDoc, list, requests, ctrl,
    setFetch(fn: typeof handler) { handler = fn; },
    async waitFor<T>(fn: () => T | null | undefined, label: string): Promise<T> {
      let matched: T | undefined;
      await waitUntil(label, () => {
        const value = fn();
        if (value) {
          matched = value;
          return true;
        }
        return false;
      });
      return matched!;
    },
  };
}

test("Overview guards only Interrupt and preserves busy state across popover replacement", async t => {
  const calls: string[] = [], closed: string[] = [];
  let finish!: () => void;
  const pending = new Promise<void>(resolve => { finish = resolve; });
  const env = createOverviewControllerEnv(t, {
    canControl: () => true,
    interruptAgent(id) { calls.push(id); return pending; },
    closeAgent(id) { closed.push(id); },
  });
  const bindings: HTMLElement[] = [];
  let confirm!: (held: boolean) => void, eligible!: () => boolean, destroyed = 0;
  const helper: ReturnType<typeof holdConfirm> = {
    attach(el, opts) {
      bindings.push(el);
      assert.equal(opts.duration, 500);
      assert.equal(opts.rejectText, "Localized interrupt warning");
      confirm = held => opts.onConfirm(el, held);
      eligible = () => !!opts.canStart?.(el);
      return { sync() {}, cancel() {}, destroy() { destroyed++; } };
    },
  };
  Object.assign(window, {
    WsHoldConfirm: helper,
    wsT: (key: string) => key === "js.interrupt.hold.reject" ? "Localized interrupt warning" : key,
  });
  env.setFetch(() => Response.json({ owner: "owner", canControl: true, topics: { t1: { active: [item()], ended: [] } } }));
  env.ctrl.onLayoutMode("side", 400);
  env.ctrl.enter();
  const chip = await env.waitFor(() => env.list.querySelector('[data-ov-agent-id="worker"]') as OverviewElement | null, "worker chip");
  const action = (name: string) => env.doc.body.querySelector('[data-ov-action="' + name + '"]') as OverviewElement;
  chip.click();
  const interrupt = action("interrupt");
  assert.deepEqual(bindings, [interrupt]);
  interrupt.click();
  confirm(false);
  assert.deepEqual(calls, []);
  action("delete").click();
  assert.deepEqual(closed, ["worker"]);
  assert.equal(eligible(), true);
  confirm(true);
  assert.equal(interrupt.disabled, true);
  assert.equal(eligible(), false);
  env.ctrl.closePopover();
  assert.equal(destroyed, 1);
  chip.click();
  const replacement = action("interrupt");
  assert.notEqual(replacement, interrupt);
  assert.equal(replacement.disabled, true);
  assert.equal(eligible(), false);
  confirm(true);
  assert.deepEqual(calls, ["worker"]);
  finish();
  await pending;
  assert.equal(replacement.disabled, false);
  env.ctrl.exit();
  assert.equal(destroyed, 2);
});

test("inspector selection requests single cold agent warm and updates to eventual totals", async t => {
  const env = createOverviewControllerEnv(t);
  const coldPayload = {
    owner: "owner", canControl: false,
    topics: {
      t1: {
        active: [{ replyId: "warm-active", label: "Warm Active", status: "running",
          usage: { input: 100, output: 20, cacheRead: 0, cacheWrite: 0, cacheHitPct: 0, usd: 0.01, priced: true } }],
        ended: [
          { replyId: "cold-1", label: "Cold Ended", status: "done" },
          { replyId: "cold-2", label: "Cold Sibling", status: "done" },
        ],
      },
    },
  };
  const warmedPayload = {
    owner: "owner", canControl: false,
    topics: {
      t1: {
        active: coldPayload.topics.t1.active,
        ended: [
          { replyId: "cold-1", label: "Cold Ended", status: "done",
            usage: { input: 12300, output: 4100, cacheRead: 35000, cacheWrite: 5000, cacheHitPct: 71.2, usd: 0.42, priced: true } },
          { replyId: "cold-2", label: "Cold Sibling", status: "done" },
        ],
      },
    },
  };
  let cold1WarmRequested = false;
  let followups = 0;
  env.setFetch(url => {
    if (url.endsWith("/board/overview-agents?selected=cold-1")) {
      cold1WarmRequested = true;
      return new Response(null, { status: 304 });
    }
    if (cold1WarmRequested && url.endsWith("/board/overview-agents")) {
      followups++;
      if (followups === 1) return new Response(null, { status: 304 });
      return new Response(JSON.stringify(warmedPayload), { status: 200, headers: { ETag: '"w2"' } });
    }
    return new Response(JSON.stringify(coldPayload), { status: 200, headers: { ETag: '"w1"' } });
  });
  env.ctrl.onLayoutMode("side", 400);
  env.ctrl.enter();
  const warmChip = await env.waitFor(
    () => env.list.querySelector('[data-ov-agent-id="warm-active"]') as unknown as OverviewElement | null,
    "initial overview chips",
  );
  assert.deepEqual(env.requests, ["/s/owner/board/overview-agents"]);

  // Opening an already-warm agent sends no extra selected warm request.
  warmChip.click();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(env.requests.length, 1);
  env.ctrl.closePopover();

  // Opening a cold ended agent sends one ?selected= warm request, then passive polls until totals arrive.
  const coldChip = env.list.querySelector('[data-ov-agent-id="cold-1"]') as unknown as OverviewElement;
  coldChip.click();
  const usageNode = () => env.doc.body.querySelector(".d-ov-usage")?.textContent;
  assert.equal(usageNode(), "↑ — / ↓ — · Cache — · —");
  await env.waitFor(() => (usageNode() === "↑ 12.3K / ↓ 4.1K · Cache 71% · ~$0.42" ? true : null), "warmed usage");
  assert.deepEqual(env.requests, [
    "/s/owner/board/overview-agents",
    "/s/owner/board/overview-agents?selected=cold-1",
    "/s/owner/board/overview-agents",
    "/s/owner/board/overview-agents",
  ]);

  // No further follow-up requests run after totals arrive.
  // testwait:allow-negative verify no retry timer fires after usage totals arrive (WARM_FAST_DELAYS_MS starts at 60ms/150ms)
  await new Promise(resolve => setTimeout(resolve, FOLLOWUP_QUIESCENCE_MS));
  assert.equal(env.requests.length, 4);

  // Ended-list drilldown also requests ?selected= for a cold item, and closing cancels retries.
  env.ctrl.closePopover();
  env.setFetch(() => new Response(null, { status: 304 }));
  const summaryBtn = env.list.querySelector(".d-ov-ended-summary") as unknown as OverviewElement;
  summaryBtn.click();
  const coldRow = env.doc.body.querySelectorAll(".d-ov-pop-ended-row")[1] as unknown as OverviewElement;
  coldRow.click();
  await env.waitFor(() => (env.requests.at(-1) === "/s/owner/board/overview-agents?selected=cold-2" ? true : null), "ended-list selected warm");
  env.ctrl.closePopover();
  const afterClose = env.requests.length;
  // testwait:allow-negative verify closePopover cancels pending WARM_FAST_DELAYS_MS retry timer (60ms)
  await new Promise(resolve => setTimeout(resolve, CANCELLED_RETRY_QUIESCENCE_MS));
  assert.equal(env.requests.length, afterClose);
});

test("compacting phase overrides holding and idle status", () => {
  for (const status of ["idle", "holding"]) {
    assert.deepEqual(normalizeAgentStatus(item({ status, phase: "compacting" })), {
      tone: "compacting", labelKey: "js.overview.agents.state.compacting", active: true, spinning: true,
    });
  }
});
