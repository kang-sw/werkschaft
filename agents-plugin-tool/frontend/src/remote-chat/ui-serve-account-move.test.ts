import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { RemoteRequestError } from "./adapters.ts";
import { LocalAccountAPI } from "./adapters-account.ts";
import type { AccountStatusResponse, AccountStatusView, LocalAccountAPI as Api } from "./adapters-account.ts";
import { createAccountSection } from "./ui-serve-account.ts";
import { translator } from "./ui-strings.ts";

class Fx extends EventTarget {
  children: Fx[] = []; parent: Fx | null = null; attributes: Record<string, string> = {};
  className = ""; textContent = ""; hidden = false; disabled = false; value = ""; checked = false; type = "";
  ownerDocument!: Document; localName: string;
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
  type_(v: string) { this.value = v; this.dispatchEvent(new Event("input")); }
}
const status = (over: Partial<AccountStatusView> = {}): AccountStatusResponse => ({
  state: "none", account_id: "", relay_url: "", subjects: [], auth_lost: false, last_error: "",
  shared_deploy: { job_id: "", state: "idle", step: "" }, ...over,
});
const MIG = { legacy_relay_url: "https://old.example.workers.dev", window_open: true, unmoved: [
  { device_id: "d1", label: "Pixel", slot_id: "s1" }, { device_id: "d2", label: "", slot_id: "s2" }] };
const DESK = { subject_id: "s1", ed25519_pub: "pub1", label: "Desk", kind: "host" as const, approver: true, status: "active" as const };
const PHONE = { subject_id: "s4", ed25519_pub: "pub4", label: "Phone", kind: "device" as const, approver: false, status: "active" as const };

function fixture(t: TestContext, initial: AccountStatusResponse, locale?: string) {
  const doc = Object.assign(new EventTarget(), { hidden: false, createElement: (tag: string) => new Fx(tag), defaultView: {} });
  let current = initial; const calls: { name: string; args: unknown[] }[] = []; const tasks: Promise<unknown>[] = [];
  const handlers: Record<string, (...a: any[]) => unknown> = {}; let changed = 0;
  const api = {
    status: async () => current,
    enrollments: async () => ({ enrollments: [] }),
    move: async (...args: unknown[]) => { calls.push({ name: "move", args }); return handlers.move ? handlers.move(...args) : status({ state: "enrolling", sas: "123456", expires_at: new Date(Date.now() + 90_000).toISOString() }); },
    deleteLegacyRelay: async (...args: unknown[]) => { calls.push({ name: "deleteLegacy", args }); return handlers.del ? handlers.del() : { deleted: true, removed_devices: MIG.unmoved }; },
    affected: async (...args: unknown[]) => { calls.push({ name: "affected", args }); return { subjects: [] }; },
  } as unknown as Api;
  const section = createAccountSection({ doc: doc as unknown as Document, t: translator({ locale }), api, signal: new AbortController().signal,
    run: (task) => { tasks.push(task()); }, cancelDeploy: async () => {}, onChange: () => { changed++; }, now: () => Date.now() });
  t.after(() => section.destroy());
  const root = section.element as unknown as Fx;
  const cls = (c: string) => root.all().filter((n) => n.className.split(" ").includes(c));
  const btn = (text: string) => { const b = root.all().find((n) => n.localName === "button" && n.textContent === text); assert.ok(b, `button ${text}`); return b; };
  const flush = async () => { while (tasks.length) await tasks.shift(); };
  return { section, root, cls, btn, calls, flush, handlers, changed: () => changed, set(next: AccountStatusResponse) { current = next; },
    offer: () => cls("rc-acct-move")[0]!, card: () => cls("rc-acct-migration")[0]!,
    named: (name: string) => calls.filter((c) => c.name === name) };
}

test("move is offered only on a per-host relay host that is not an account member", async (t) => {
  const f = fixture(t, status());
  await f.section.refresh(); await f.flush();
  assert.equal(f.offer().hidden, true, "local-only host");
  f.section.setPerHost(true);
  assert.equal(f.offer().hidden, false);
  f.set(status({ state: "unclaimed" })); await f.section.refresh();
  assert.equal(f.offer().hidden, false, "unclaimed still offers it");
  f.set(status({ state: "member", account_id: "a", relay_url: "https://r" })); await f.section.refresh(); await f.flush();
  assert.equal(f.offer().hidden, true, "members never see it");
  f.set(status({ state: "enrolling", sas: "123456" })); await f.section.refresh();
  assert.equal(f.offer().hidden, true);
  f.section.setPerHost(false); f.set(status()); await f.section.refresh();
  assert.equal(f.offer().hidden, true);
});

test("move posts the relay URL and optional label, then the enrollment card takes over", async (t) => {
  const f = fixture(t, status()); f.section.setPerHost(true);
  await f.section.refresh(); await f.flush();
  const [url, label] = f.cls("rc-input").filter((n) => f.offer().all().includes(n));
  assert.equal(f.btn("계정 릴레이로 이동").disabled, true, "needs a URL");
  f.handlers.move = () => { const next = status({ state: "enrolling", sas: "123456", expires_at: new Date(Date.now() + 90_000).toISOString() }); f.set(next); return next; };
  url!.type_(" https://acct.example.workers.dev "); label!.type_(" Laptop ");
  f.btn("계정 릴레이로 이동").click(); await f.flush();
  assert.deepEqual(f.named("move")[0]!.args.slice(0, 2), ["https://acct.example.workers.dev", "Laptop"]);
  assert.equal(f.section.locksLegacy(), true, "enrolling status applied");
  assert.equal(f.offer().hidden, true);
  assert.equal(f.cls("rc-acct-sas")[0]!.textContent, "123 456");
});

test("move errors are localized and keep the offer usable", async (t) => {
  for (const [locale, text] of [[undefined, /이전할 개별 릴레이가 없거나/], ["en", /no per-host relay to move/]] as const) {
    const f = fixture(t, status(), locale); f.section.setPerHost(true);
    await f.section.refresh(); await f.flush();
    const input = f.cls("rc-input").find((n) => f.offer().all().includes(n))!;
    input.type_("https://x");
    f.handlers.move = () => { throw new RemoteRequestError(409, "move_not_available"); };
    f.btn(locale ? "Move to account relay" : "계정 릴레이로 이동").click(); await f.flush();
    assert.match(f.offer().text(), text);
    f.handlers.move = () => { throw new RemoteRequestError(400, "invalid_record"); };
    f.btn(locale ? "Move to account relay" : "계정 릴레이로 이동").click(); await f.flush();
    assert.match(f.offer().text(), locale ? /relay URL is not valid/ : /릴레이 URL이 올바르지 않습니다/);
    assert.equal(f.btn(locale ? "Move to account relay" : "계정 릴레이로 이동").disabled, false);
  }
});

test("LocalAccountAPI posts move and the confirmed legacy delete in the route shape", async () => {
  const seen: { path: string; method: string; body?: unknown }[] = [];
  const api = new LocalAccountAPI((async (path: string, method: string, body?: unknown) => { seen.push({ path, method, body }); return {}; }) as never);
  await api.move("https://r"); await api.move("https://r", "Lap"); await api.deleteLegacyRelay();
  assert.deepEqual(seen, [
    { path: "serve/account/move", method: "POST", body: { relay_url: "https://r" } },
    { path: "serve/account/move", method: "POST", body: { relay_url: "https://r", host_label: "Lap" } },
    { path: "serve/account/legacy-relay/delete", method: "POST", body: { confirm: true } },
  ]);
});

test("migration card lists unmoved devices and is absent without a migration", async (t) => {
  const f = fixture(t, status({ state: "member", account_id: "a", relay_url: "https://r" }));
  await f.section.refresh(); await f.flush();
  assert.equal(f.card().hidden, true, "no window");
  f.set(status({ state: "member", account_id: "a", relay_url: "https://r", migration: MIG })); await f.section.refresh(); await f.flush();
  assert.equal(f.card().hidden, false);
  const text = f.card().text();
  assert.match(text, /https:\/\/old\.example\.workers\.dev/);
  assert.deepEqual(f.cls("rc-acct-unmoved")[0]!.children.map((n) => n.textContent), ["Pixel", "d2"]);
  assert.match(text, /기존 릴레이로 계속/);
  f.set(status({ state: "member", account_id: "a", relay_url: "https://r" })); await f.section.refresh(); await f.flush();
  assert.equal(f.card().hidden, true, "window closed");
});

test("deleting the old relay needs an explicit confirmation listing the devices", async (t) => {
  const f = fixture(t, status({ state: "member", account_id: "a", relay_url: "https://r", migration: MIG }));
  await f.section.refresh(); await f.flush();
  const panel = f.cls("rc-acct-confirm").find((n) => n.parent === f.card())!;
  assert.equal(panel.hidden, true);
  f.btn("기존 릴레이 삭제").click(); await f.flush();
  assert.equal(f.named("deleteLegacy").length, 0, "the first click only opens the confirmation");
  assert.equal(panel.hidden, false);
  assert.deepEqual(f.cls("rc-acct-unmoved-confirm")[0]!.children.map((n) => n.textContent), ["Pixel", "d2"]);
  assert.match(panel.text(), /다시 페어링/);
  f.set(status({ state: "member", account_id: "a", relay_url: "https://r" }));
  f.btn("기존 릴레이 삭제 확인").click(); await f.flush();
  assert.equal(f.named("deleteLegacy").length, 1);
  assert.equal(panel.hidden, true);
  assert.equal(f.changed() > 0, true, "parent Serve refresh requested");
  const removed = f.cls("rc-acct-outcome").find((n) => f.card().all().includes(n))!;
  assert.equal(removed.hidden, false);
  assert.deepEqual(removed.children[1]!.children.map((n) => n.textContent), ["Pixel", "d2"]);
  assert.equal(f.cls("rc-acct-unmoved")[0]!.hidden, true);
});

test("a failed legacy delete shows the localized error and keeps the confirmation open", async (t) => {
  const f = fixture(t, status({ state: "member", account_id: "a", relay_url: "https://r", migration: MIG }));
  await f.section.refresh(); await f.flush();
  f.handlers.del = () => { throw new RemoteRequestError(409, "not_member"); };
  f.btn("기존 릴레이 삭제").click(); f.btn("기존 릴레이 삭제 확인").click(); await f.flush();
  assert.match(f.card().text(), /아직 계정 구성원이 아닙니다/);
  assert.equal(f.btn("기존 릴레이 삭제 확인").disabled, false);
});

test("drawer compromised-since defaults to the subject's last_appended_seq and falls back when absent", async (t) => {
  const f = fixture(t, status({ state: "member", account_id: "a", relay_url: "https://r", head_seq: 9,
    subjects: [DESK, { ...PHONE, last_appended_seq: 7 }, { ...PHONE, subject_id: "s5", ed25519_pub: "pub5", label: "Old" }] }));
  f.section.setHostId("s1");
  await f.section.refresh(); await f.flush();
  const open = (label: string) => f.cls("rc-acct-subject").find((n) => n.text().includes(label))!.all().find((n) => n.localName === "button" && n.textContent === "해제")!;
  open("Phone").click(); await f.flush();
  const since = f.cls("rc-acct-since-input")[0]!;
  assert.equal(since.value, "7");
  assert.doesNotMatch(f.cls("rc-acct-revoke")[0]!.text(), /기본 시점을 계산할 수 없습니다/);
  open("Old").click(); await f.flush();
  assert.equal(since.value, "", "older daemon: no value");
  assert.match(f.cls("rc-acct-revoke")[0]!.text(), /기본 시점을 계산할 수 없습니다/);
});
