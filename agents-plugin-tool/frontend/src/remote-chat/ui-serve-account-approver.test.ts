import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { RemoteRequestError } from "./adapters.ts";
import { LocalAccountAPI } from "./adapters-account.ts";
import type { AccountStatusResponse, AccountStatusView, AccountSubject } from "./adapters-account.ts";
import { createAccountSection } from "./ui-serve-account.ts";
import { translator } from "./ui-strings.ts";

class Fx extends EventTarget {
  children: Fx[] = []; parent: Fx | null = null; attributes: Record<string, string> = {};
  className = ""; textContent = ""; hidden = false; disabled = false; value = ""; checked = false; type = ""; name = "";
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
  pick() { this.checked = true; this.dispatchEvent(new Event("change")); }
}
const DESK: AccountSubject = { subject_id: "s1", ed25519_pub: "pub1", label: "Desk", kind: "host", approver: true, status: "active" };
const LAPTOP: AccountSubject = { subject_id: "s3", ed25519_pub: "pub3", label: "Laptop", kind: "host", approver: false, status: "inactive" };
const PHONE: AccountSubject = { subject_id: "d4", ed25519_pub: "pub4", label: "Phone", kind: "device", approver: true, status: "active" };
const OLD: AccountSubject = { subject_id: "d2", ed25519_pub: "pub2", label: "Old", kind: "device", approver: false, status: "revoked" };
const member = (over: Partial<AccountStatusView> = {}): AccountStatusResponse => ({
  state: "member", account_id: "acct-1234567890abcdef", relay_url: "https://relay.example", subjects: [DESK, LAPTOP, PHONE, OLD],
  auth_lost: false, last_error: "", shared_deploy: { job_id: "", state: "idle", step: "" }, ...over,
});

function fixture(t: TestContext, initial: AccountStatusResponse) {
  const doc = Object.assign(new EventTarget(), { hidden: false, createElement: (tag: string) => new Fx(tag), defaultView: { open: () => {} } });
  let current = initial;
  const calls: { name: string; args: unknown[] }[] = [];
  const tasks: Promise<unknown>[] = [];
  const handlers: Record<string, (...a: any[]) => unknown> = {};
  const log = (name: string, args: unknown[]) => { calls.push({ name, args }); return handlers[name]?.(...args); };
  const api = {
    status: async () => current,
    enrollments: async () => ({ enrollments: [] }),
    sync: async () => current,
    affected: async (...a: unknown[]) => { log("affected", a); return { subjects: [DESK, PHONE] }; },
    revoke: async (...a: unknown[]) => { await log("revoke", a); return current; },
    recertify: async (...a: unknown[]) => { await log("recertify", a); return current; },
  } as unknown as LocalAccountAPI;
  const section = createAccountSection({ doc: doc as unknown as Document, t: translator({}), api, signal: new AbortController().signal,
    run: (task) => { tasks.push(task()); }, cancelDeploy: async () => {}, now: () => Date.now() });
  t.after(() => section.destroy());
  const root = section.element as unknown as Fx;
  const cls = (c: string) => root.all().filter((n) => n.className.split(" ").includes(c));
  const btn = (text: string) => { const b = root.all().find((n) => n.localName === "button" && n.textContent === text); assert.ok(b, `button ${text}`); return b; };
  const rowButton = (label: string, text: string) => cls("rc-acct-subject").find((n) => n.parent?.className === "rc-acct-roster" && n.children[0]?.textContent === label)
    ?.children.find((n) => n.localName === "button" && n.textContent === text);
  const flush = async () => { while (tasks.length) await tasks.shift(); };
  return { section, root, cls, btn, rowButton, flush, calls, handlers, set: (next: AccountStatusResponse) => { current = next; },
    named: (name: string) => calls.filter((c) => c.name === name) };
}
const actionButtons = (root: Fx) => root.all().filter((n) => n.localName === "button" && /^(해제|재인증)$/.test(n.textContent));

test("drawer creates no revoke or recertify controls until this host is a known active approver", async (t) => {
  const f = fixture(t, member());
  await f.section.refresh(); await f.flush();
  assert.equal(f.cls("rc-acct-subject").length, 4, "the subject list still renders read-only");
  assert.deepEqual(actionButtons(f.root), [], "no host id yet");
  f.section.setHostId("s3");
  assert.deepEqual(actionButtons(f.root), [], "an inactive non-approver host gets nothing");
  f.set(member({ subjects: [{ ...DESK, approver: false }, LAPTOP, PHONE, OLD] }));
  f.section.setHostId("s1"); await f.section.refresh(); await f.flush();
  assert.deepEqual(actionButtons(f.root), [], "an active host without approver authority gets nothing");
  assert.equal(f.cls("rc-acct-revoke")[0]!.hidden, true);
});

test("approver host revokes through the dashboard routes with a manual since and a preview", async (t) => {
  const f = fixture(t, member());
  f.section.setHostId("s1");
  await f.section.refresh(); await f.flush();
  assert.equal(f.rowButton("Desk", "해제"), undefined, "own host row has no revoke button");
  assert.equal(f.rowButton("Old", "해제"), undefined, "revoked rows have no revoke button");
  assert.ok(f.rowButton("Laptop", "재인증"), "inactive rows get recertify");
  f.rowButton("Phone", "해제")!.click(); await f.flush();
  assert.deepEqual(f.named("affected")[0]!.args.slice(0, 3), ["pub4", "retire", 0]);
  f.cls("rc-acct-mode").find((n) => n.value === "compromised")!.pick(); await f.flush();
  const since = f.cls("rc-acct-since-input")[0]!;
  assert.equal(since.value, "", "the dashboard status has no roster seq to default from");
  assert.match(f.cls("rc-acct-revoke")[0]!.text(), /기본 시점을 계산할 수 없습니다/);
  assert.equal(f.btn("영향 미리보기").disabled, true);
  assert.equal(f.btn("해제 확인").disabled, true);
  since.type_("12"); f.btn("영향 미리보기").click(); await f.flush();
  assert.deepEqual(f.named("affected").at(-1)!.args.slice(0, 3), ["pub4", "compromised", 12]);
  f.btn("해제 확인").click(); await f.flush();
  assert.deepEqual(f.named("revoke")[0]!.args.slice(0, 3), ["pub4", "compromised", 12]);
  const reBtns = f.cls("rc-acct-recertify-btn").filter((n) => n.parent?.className.includes("rc-acct-recertify-row"));
  assert.deepEqual(reBtns.map((n) => n.parent!.children[0]!.textContent), ["Desk"], "one recertify per affected subject, revoked key excluded");
  reBtns[0]!.click(); await f.flush();
  assert.deepEqual(f.named("recertify")[0]!.args.slice(0, 1), ["pub1"]);
});

test("LocalAccountAPI posts affected, revoke and recertify in the dashboard route shape", async () => {
  const seen: { path: string; method: string; body?: unknown }[] = [];
  const api = new LocalAccountAPI((async (path: string, method: string, body?: unknown) => { seen.push({ path, method, body }); return {}; }) as never);
  await api.affected("k", "compromised", 9); await api.revoke("k", "retire", 0); await api.recertify("k2");
  assert.deepEqual(seen, [
    { path: "serve/account/affected", method: "POST", body: { ed25519_pub: "k", mode: "compromised", since_log_seq: 9 } },
    { path: "serve/account/revoke", method: "POST", body: { ed25519_pub: "k", mode: "retire", since_log_seq: 0 } },
    { path: "serve/account/recertify", method: "POST", body: { ed25519_pub: "k2" } },
  ]);
});

test("drawer recertify maps route errors to localized text", async (t) => {
  const f = fixture(t, member());
  f.handlers.recertify = () => { throw new RemoteRequestError(403, "not_approver"); };
  f.section.setHostId("s1");
  await f.section.refresh(); await f.flush();
  f.rowButton("Laptop", "재인증")!.click(); await f.flush();
  assert.match(f.cls("rc-acct-subjects")[0]!.text(), /승인 권한이 없습니다/);
});
