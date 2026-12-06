import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { RemoteRequestError } from "./adapters.ts";
import type { MeshStatus } from "./serve-mesh-api.ts";
import { createMeshSection } from "./ui-serve-mesh.ts";
import { formatAccountError } from "./ui-serve-account.ts";
import { translator } from "./ui-strings.ts";

class Fx extends EventTarget {
  children: Fx[] = []; parent: Fx | null = null; attributes: Record<string, string> = {};
  className = ""; textContent = ""; hidden = false; disabled = false; checked = false; type = "";
  localName: string;
  constructor(localName = "div") { super(); this.localName = localName; }
  get firstChild(): Fx | null { return this.children[0] ?? null; }
  get nextSibling(): Fx | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] ?? null; }
  setAttribute(n: string, v: string) { this.attributes[n] = v; }
  append(...nodes: Fx[]) { for (const n of nodes) this.insertBefore(n, null); }
  insertBefore(n: Fx, cursor: Fx | null) { n.remove(); n.parent = this; this.children.splice(cursor ? this.children.indexOf(cursor) : this.children.length, 0, n); return n; }
  removeChild(n: Fx) { this.children.splice(this.children.indexOf(n), 1); n.parent = null; return n; }
  remove() { this.parent?.removeChild(this); }
  all(): Fx[] { return this.children.flatMap((c) => [c, ...c.all()]); }
  text(): string { return this.textContent + this.children.map((c) => c.text()).join(" "); }
  click() { if (!this.disabled) this.dispatchEvent(new Event("click")); }
  toggle(on: boolean) { this.checked = on; this.dispatchEvent(new Event("change")); }
}
const status = (over: Partial<MeshStatus> = {}): MeshStatus => ({
  available: true, mesh_enabled: true, paused: false, pause_seq: 3, paused_by: "", connection_state: "connected",
  peers: [{ host_id: "h2", host_label: "Laptop", sessions: 2 }], breakers: [], roster_warnings: [], ...over,
});

function fixture(t: TestContext, initial: MeshStatus, locale?: string) {
  const doc = Object.assign(new EventTarget(), { hidden: false, createElement: (tag: string) => new Fx(tag) });
  let current = initial; let fail: Error | undefined; let failStatus: Error | undefined;
  const calls: { name: string; args: unknown[] }[] = [];
  const tasks: Promise<unknown>[] = [];
  const answer = async (name: string, args: unknown[], change?: () => void) => {
    calls.push({ name, args }); if (fail) { const e = fail; fail = undefined; throw e; } change?.(); return current;
  };
  const api = {
    getMeshStatus: async () => { calls.push({ name: "get", args: [] }); if (failStatus) throw failStatus; return current; },
    setMeshEnabled: (enabled: boolean) => answer("enabled", [enabled], () => { current = { ...current, mesh_enabled: enabled }; }),
    setMeshPaused: (paused: boolean) => answer("paused", [paused], () => { current = { ...current, paused, paused_by: paused ? "Desk" : "" }; }),
    resetMeshBreakers: (pairId?: string) => answer("reset", [pairId], () => { current = { ...current, breakers: pairId === undefined ? [] : current.breakers.filter((b) => b.pair_id !== pairId) }; }),
  };
  const section = createMeshSection({ doc: doc as unknown as Document, t: translator({ locale }), api, signal: new AbortController().signal,
    run: (task) => { tasks.push(task()); }, fallbackError: formatAccountError });
  t.after(() => section.destroy());
  const root = section.element as unknown as Fx;
  const buttons = (text: string) => root.all().filter((n) => n.localName === "button" && n.textContent === text);
  const btn = (text: string) => { const b = buttons(text)[0]; assert.ok(b, `button ${text}`); return b; };
  const cls = (c: string) => root.all().filter((n) => n.className.split(" ").includes(c));
  const flush = async () => { while (tasks.length) await tasks.shift(); };
  return { section, root, btn, buttons, cls, flush, calls, named: (n: string) => calls.filter((c) => c.name === n),
    set: (s: MeshStatus) => { current = s; }, failNext: (e: Error) => { fail = e; }, failStatus: (e: Error | undefined) => { failStatus = e; } };
}
const BREAKER = { pair_id: "p1", local_session_label: "alpha", peer_host_label: "Laptop", peer_session_label: "beta", until: "2026-12-06T12:30:00Z" };

test("the mesh card is hidden until the daemon reports it available, and hides again on an older daemon", async (t) => {
  const f = fixture(t, status({ available: false }));
  assert.equal(f.root.hidden, true);
  await f.section.refresh();
  assert.equal(f.root.hidden, true, "unavailable stays hidden");
  f.set(status()); await f.section.refresh();
  assert.equal(f.root.hidden, false);
  f.failStatus(new RemoteRequestError(404, "not_found"));
  await f.section.refresh();
  assert.equal(f.root.hidden, true, "no mesh route on an older daemon");
});

test("status renders the enable toggle, state, connection, peers and warnings", async (t) => {
  const f = fixture(t, status({ paused: true, paused_by: "Desk", connection_state: "connecting",
    roster_warnings: [{ host_id: "h3", host_label: "Old box", seq: 7, reason: "hash_mismatch" }, { host_id: "h4", host_label: "Far box", seq: 2, reason: "unavailable" }] }));
  await f.section.refresh();
  const text = f.root.text();
  assert.equal(f.cls("rc-mesh-enabled")[0]!.checked, true);
  assert.match(text, /종단간 암호화/);
  assert.match(text, /일시정지됨/); assert.match(text, /일시정지한 곳: Desk/);
  assert.ok(!/pause_seq/.test(f.cls("rc-mesh-state")[0]!.text()), "wording does not expose pause_seq");
  assert.match(text, /연결 상태: 연결 중/);
  assert.match(text, /Laptop · 2개 세션/);
  const warnings = f.cls("rc-acct-banner").map((n) => n.textContent);
  assert.deepEqual(warnings, ["Old box · 명부 해시가 일치하지 않습니다 (seq 7)", "Far box · 명부를 확인할 수 없습니다 (seq 2)"]);
});

test("toggle, pause and resume call the API and re-render from the returned status", async (t) => {
  const f = fixture(t, status());
  await f.section.refresh();
  f.cls("rc-mesh-enabled")[0]!.toggle(false); await f.flush();
  assert.deepEqual(f.named("enabled").map((c) => c.args), [[false]]);
  assert.equal(f.cls("rc-mesh-enabled")[0]!.checked, false);
  f.btn("계정 전체 일시정지").click(); await f.flush();
  assert.deepEqual(f.named("paused").map((c) => c.args), [[true]]);
  assert.match(f.root.text(), /일시정지한 곳: Desk/);
  f.btn("계정 전체 재개").click(); await f.flush();
  assert.deepEqual(f.named("paused").map((c) => c.args), [[true], [false]]);
  assert.equal(f.buttons("계정 전체 일시정지").length, 1);
});

test("not_approver on resume shows the approver-only text and keeps the paused state", async (t) => {
  const f = fixture(t, status({ paused: true, paused_by: "Desk" }));
  await f.section.refresh();
  f.failNext(new RemoteRequestError(403, "not_approver"));
  f.btn("계정 전체 재개").click(); await f.flush();
  assert.match(f.cls("rc-acct-error")[0]!.textContent, /승인 권한이 있는 서버나 기기에서만 재개/);
  assert.match(f.root.text(), /일시정지됨/);
  assert.equal(f.btn("계정 전체 재개").disabled, false, "controls are usable again after the failure");
});

test("friendly text for the other mesh codes; a failed toggle restores the checkbox from status", async (t) => {
  const f = fixture(t, status());
  await f.section.refresh();
  const cases: [string, number, RegExp][] = [["not_member", 409, /계정 구성원이 아니어서/], ["relay_unavailable", 502, /릴레이에 연결하지 못했습니다/], ["bridge_unavailable", 503, /에이전트 메시 연결을 사용할 수 없습니다/]];
  for (const [code, httpStatus, pattern] of cases) {
    f.failNext(new RemoteRequestError(httpStatus, code));
    f.cls("rc-mesh-enabled")[0]!.toggle(false); await f.flush();
    assert.match(f.cls("rc-acct-error")[0]!.textContent, pattern);
    assert.equal(f.cls("rc-mesh-enabled")[0]!.checked, true, "the checkbox returns to the daemon's value");
  }
  f.failNext(new RemoteRequestError(409, "stale_pause"));
  f.set(status({ paused: true, paused_by: "Phone" }));
  f.btn("계정 전체 일시정지").click(); await f.flush();
  assert.match(f.cls("rc-acct-error")[0]!.textContent, /새로고침한 뒤 다시 시도/);
  assert.match(f.root.text(), /일시정지한 곳: Phone/, "a stale pause refetches the status");
});

test("breakers list per-pair Reset and Reset all, and refresh after each", async (t) => {
  const f = fixture(t, status({ breakers: [BREAKER, { ...BREAKER, pair_id: "p2", local_session_label: "gamma", peer_session_label: "delta" }] }));
  await f.section.refresh();
  assert.match(f.root.text(), /alpha ↔ Laptop \/ beta/); assert.match(f.root.text(), /gamma ↔ Laptop \/ delta/);
  assert.match(f.root.text(), /해제 예정/);
  f.buttons("차단 해제")[0]!.click(); await f.flush();
  assert.deepEqual(f.named("reset").map((c) => c.args), [["p1"]]);
  assert.ok(!f.root.text().includes("alpha"));
  assert.match(f.root.text(), /gamma/);
  f.btn("모두 해제").click(); await f.flush();
  assert.deepEqual(f.named("reset").map((c) => c.args), [["p1"], [undefined]]);
  assert.equal(f.btn("모두 해제").hidden, true);
  assert.match(f.root.text(), /차단 중인 세션 쌍이 없습니다/);
});

test("polls only while visible, at the account cadence", async (t) => {
  const timers: { fn: () => void; ms: number }[] = [];
  t.mock.method(globalThis, "setTimeout", ((fn: () => void, ms: number) => { timers.push({ fn, ms }); return timers.length as unknown as ReturnType<typeof setTimeout>; }) as unknown as typeof setTimeout);
  t.mock.method(globalThis, "clearTimeout", (() => {}) as unknown as typeof clearTimeout);
  const f = fixture(t, status());
  await f.section.refresh();
  assert.equal(timers.length, 0, "no timer while the Serve tab is hidden");
  f.section.setVisible(true);
  assert.deepEqual(timers.map((x) => x.ms), [10000]);
  timers[0]!.fn(); await f.flush();
  assert.equal(f.named("get").length, 2);
  assert.equal(timers.length, 2, "the next tick is scheduled after a poll");
});

test("breaker limits stay beside the controls even with no blocked pairs, with an English fallback", async (t) => {
  const key = "루프 차단기는 빠르게 반복되는 루프만 감지합니다. 느리고 다양한 대화는 계정 전체 일시정지로 멈추세요.";
  for (const locale of ["ko", "en"]) {
    const f = fixture(t, status(), locale);
    await f.section.refresh();
    const heading = f.cls("rc-acct-label").find((n) => n.textContent === translator({ locale })("루프 차단기로 멈춘 세션 쌍"));
    assert.ok(heading);
    const hint = heading.nextSibling;
    assert.ok(hint);
    assert.ok(hint.className.split(" ").includes("rc-acct-hint"), "muted helper text beside breaker controls");
    assert.equal(hint.textContent, translator({ locale })(key));
    if (locale === "en") assert.equal(hint.textContent, "The loop breaker only catches fast, repetitive loops. Stop slow, varied exchanges with the account Pause switch.");
    assert.equal(hint.hidden, false, "limits remain visible without any open breaker");
    assert.equal(hint.nextSibling?.className, "rc-mesh-list");
  }
});
