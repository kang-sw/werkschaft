import assert from "node:assert/strict";
import test from "node:test";
import { RemoteRequestError } from "./adapters.ts";
import { clockText, createMeshNotices, formatMeshError } from "./ui-mesh-controls.ts";
import { formatRemoteError, translator } from "./ui-strings.ts";

class Fx extends EventTarget {
  children: Fx[] = []; parent: Fx | null = null; attributes: Record<string, string> = {};
  className = ""; textContent = ""; hidden = false; disabled = false; title = ""; type = "";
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
}
const doc = { createElement: (tag: string) => new Fx(tag) } as unknown as Document;

test("formatMeshError maps the five mesh codes and defers everything else", () => {
  const t = translator({});
  const fallback = (c: unknown) => `fallback:${(c as { code?: string }).code}`;
  const code = (c: string) => new RemoteRequestError(409, c);
  assert.match(formatMeshError(code("not_member"), t, fallback), /계정 구성원이 아니어서/);
  assert.match(formatMeshError(code("not_approver"), t, fallback), /승인 권한이 있는 서버나 기기에서만 재개/);
  assert.match(formatMeshError(code("stale_pause"), t, fallback), /새로고침한 뒤 다시 시도/);
  assert.match(formatMeshError(code("relay_unavailable"), t, fallback), /릴레이에 연결하지 못했습니다/);
  assert.match(formatMeshError(code("bridge_unavailable"), t, fallback), /에이전트 메시 연결을 사용할 수 없습니다/);
  assert.equal(formatMeshError(code("other"), t, fallback), "fallback:other");
  assert.equal(formatMeshError(new Error("boom"), t, formatRemoteError), "boom");
  assert.match(formatMeshError(code("not_approver"), translator({ locale: "en" }), fallback), /approver authority/);
});

test("loop-breaker notices are dismissible, deduplicated per pair, bounded and never persisted", () => {
  const notices = createMeshNotices({ doc, t: translator({}), max: 2 });
  const root = notices.element as unknown as Fx;
  assert.equal(root.hidden, true);
  const until = "2026-12-06T12:30:00Z";
  notices.show({ kind: "loop_breaker", local_session: "alpha", peer: "Desk / beta", until });
  assert.equal(root.hidden, false);
  assert.match(root.text(), /alpha ↔ Desk \/ beta/);
  assert.match(root.text(), /루프 차단기가 에이전트 메시를 일시정지했습니다/);
  assert.ok(root.text().includes(clockText(until)));
  notices.show({ kind: "loop_breaker", local_session: "alpha", peer: "Desk / beta", until });
  assert.equal(notices.count(), 1, "the same pair replaces its banner");
  notices.show({ kind: "loop_breaker", local_session: "gamma", peer: "Desk / delta", until });
  notices.show({ kind: "loop_breaker", local_session: "eps", peer: "Desk / zeta", until });
  assert.equal(notices.count(), 2);
  assert.ok(!root.text().includes("alpha"), "the oldest banner is dropped past the cap");
  const close = root.all().find((n) => n.localName === "button")!;
  assert.equal(close.attributes["aria-label"], "닫기");
  close.click();
  assert.equal(notices.count(), 1);
  root.all().filter((n) => n.localName === "button").forEach((b) => b.click());
  assert.equal(root.hidden, true);
  assert.equal(clockText("not-a-time"), "not-a-time");
});
