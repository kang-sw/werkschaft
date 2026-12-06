import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import type { AccountStatusResponse, AccountStatusView, AccountSubject } from "./adapters-account.ts";
import { RemoteRequestError } from "./adapters.ts";
import { createServe } from "./ui-serve.ts";
import { createPairingScope, pairingScopeDefaults } from "./ui-serve-pairing-scope.ts";
import { translator } from "./ui-strings.ts";
import type { MountOptions, ServeStatusView } from "./types.ts";

class Fx extends EventTarget {
  children: Fx[] = []; parent: Fx | null = null; attributes: Record<string, string> = {};
  className = ""; textContent = ""; hidden = false; disabled = false; value = ""; checked = false; type = ""; name = ""; href = "";
  ownerDocument!: Document; localName: string; namespaceURI = "http://www.w3.org/2000/svg";
  constructor(localName = "div") { super(); this.localName = localName; }
  get firstChild(): Fx | null { return this.children[0] ?? null; }
  get nextSibling(): Fx | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] ?? null; }
  setAttribute(n: string, v: string) { this.attributes[n] = v; }
  getAttribute(n: string) { return this.attributes[n] ?? null; }
  append(...nodes: Fx[]) { for (const n of nodes) this.insertBefore(n, null); }
  insertBefore(n: Fx, cursor: Fx | null) { n.remove(); n.parent = this; this.children.splice(cursor ? this.children.indexOf(cursor) : this.children.length, 0, n); return n; }
  removeChild(n: Fx) { this.children.splice(this.children.indexOf(n), 1); n.parent = null; return n; }
  remove() { this.parent?.removeChild(this); }
  all(): Fx[] { return this.children.flatMap((c) => [c, ...c.all()]); }
  text(): string { return this.textContent + this.children.map((c) => c.text()).join(" "); }
  focus() {}
  click() { if (!this.disabled) this.dispatchEvent(new Event("click")); }
  pick(checked = true) { this.checked = checked; this.dispatchEvent(new Event("change")); }
}
const doc = () => Object.assign(new EventTarget(), { hidden: false, createElement: (tag: string) => new Fx(tag), createElementNS: (_ns: string, tag: string) => new Fx(tag) }) as unknown as Document;
const cls = (root: Fx, c: string) => root.all().filter((n) => n.className.split(" ").includes(c));

const DESK: AccountSubject = { subject_id: "desk", ed25519_pub: "pub-desk", label: "Desk", kind: "host", approver: true, status: "active" };
const PHONE: AccountSubject = { subject_id: "phone", ed25519_pub: "pub-phone", label: "Phone", kind: "device", approver: true, status: "active" };
const view = (over: Partial<AccountStatusView> = {}): AccountStatusResponse => ({ state: "member", account_id: "acct", relay_url: "https://relay.example",
  subjects: [DESK], auth_lost: false, last_error: "", shared_deploy: { job_id: "", state: "idle", step: "" }, ...over });

test("contract defaults: account scope only for an active approver host, approver only without an active device", () => {
  assert.deepEqual(pairingScopeDefaults(view(), "desk"), { scope: "account", approver: true });
  assert.deepEqual(pairingScopeDefaults(view({ subjects: [DESK, PHONE] }), "desk"), { scope: "account", approver: false });
  assert.deepEqual(pairingScopeDefaults(view({ subjects: [{ ...DESK, approver: false }] }), "desk"), { scope: "host", approver: true });
  assert.deepEqual(pairingScopeDefaults(view({ subjects: [{ ...DESK, status: "inactive" }] }), "desk"), { scope: "host", approver: true });
  assert.deepEqual(pairingScopeDefaults(view(), ""), { scope: "host", approver: true });
  assert.deepEqual(pairingScopeDefaults(view({ subjects: [DESK, { ...PHONE, status: "revoked" }] }), "desk"), { scope: "account", approver: true });
});

test("scope control: hidden with an empty body off-account, explicit body and user choice on members", () => {
  const scope = createPairingScope(doc(), translator({}));
  const root = scope.element as unknown as Fx;
  scope.update(undefined, "desk");
  assert.equal(root.hidden, true); assert.deepEqual(scope.body(), {});
  scope.update(view({ state: "none", subjects: [] }), "desk");
  assert.equal(root.hidden, true); assert.deepEqual(scope.body(), {});
  scope.update(view(), "desk");
  assert.equal(root.hidden, false);
  assert.deepEqual(scope.body(), { scope: "account", approver: true });
  const approver = cls(root, "rc-pair-approver")[0]!;
  assert.equal(approver.checked, true); assert.equal(approver.parent!.hidden, false);
  approver.pick(false);
  assert.deepEqual(scope.body(), { scope: "account", approver: false });
  // A user choice survives later status refreshes.
  scope.update(view({ subjects: [DESK] }), "desk");
  assert.deepEqual(scope.body(), { scope: "account", approver: false });
  cls(root, "rc-pair-scope-radio").find((n) => n.value === "host")!.pick();
  assert.equal(approver.parent!.hidden, true, "approver applies to account scope only");
  assert.deepEqual(scope.body(), { scope: "host", approver: false });
});

test("scope control shows the effective values the daemon applied", () => {
  const scope = createPairingScope(doc(), translator({ locale: "en" }));
  const root = scope.element as unknown as Fx;
  scope.update(view(), "desk");
  const effective = cls(root, "rc-pair-effective")[0]!;
  const base = { pair_uri: "u", pairing_code: "c", qr_svg: "", expires_at: "" };
  scope.applyResult({ ...base, account_pairing: { scope: "account", approver: false } });
  assert.equal(effective.hidden, false);
  assert.match(effective.textContent, /account device/i); assert.match(effective.textContent, /no approver/i);
  scope.applyResult({ ...base, account_pairing: { scope: "host", approver: false } });
  assert.match(effective.textContent, /this PC only/i);
  scope.applyResult(base);
  assert.equal(effective.hidden, true);
});

function serveFixture(t: TestContext, account: AccountStatusResponse | undefined) {
  // Node has no XML DOM; hand the production QR sanitizer an already-parsed empty SVG.
  const previous = Object.getOwnPropertyDescriptor(globalThis, "DOMParser");
  Object.defineProperty(globalThis, "DOMParser", { configurable: true, value: class {
    parseFromString() { const svg = new Fx("svg"); svg.attributes = { viewBox: "0 0 1 1" }; return { documentElement: svg, querySelector: () => null }; }
  } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, "DOMParser", previous); else Reflect.deleteProperty(globalThis, "DOMParser"); });
  const d = doc(); const root = new Fx("div"); root.ownerDocument = d;
  const tasks: Promise<unknown>[] = [];
  const pairings: unknown[][] = [];
  let pairing: (...args: unknown[]) => unknown = () => ({ pair_uri: "ws-pair://v1?code=x", qr_svg: "", expires_at: new Date(Date.now() + 300_000).toISOString(),
    ...(account?.state === "member" ? { account_pairing: { scope: "account", approver: true } } : {}) });
  const status: ServeStatusView = { transport_kind: "cf_oauth", host_id: "desk", host_name: "Desk", relay_url: "https://relay.example", has_host_token: true,
    connection_state: "connected", last_error: "", paired_count: 0, worker_name: "w", has_staged_cf_worker: true, can_verify_only: false };
  const api = {
    account: account ? { status: async () => account, enrollments: async () => ({ enrollments: [] }), sync: async () => account } : undefined,
    cfDeployStatus: async () => ({ job_id: "", state: "idle", step: "" }),
    serveStatus: async () => status,
    listDevices: async () => ({ devices: [] }),
    listSessions: async () => ({ entries: [] }),
    createPairing: async (...args: unknown[]) => { pairings.push(args); return pairing(...args); },
  };
  const options = { localAdapter: { hostId: "desk", api, setSessionBinding: async () => undefined },
    broker: { store: { listConversations: async () => [] }, subscribe: () => () => {}, receive: async () => {}, listContacts: () => [] } } as unknown as MountOptions;
  const serve = createServe(root as unknown as HTMLElement, options, (text) => text, (task) => { tasks.push(task()); }, () => {});
  t.after(() => serve.destroy());
  const element = serve.element as unknown as Fx;
  const issue = () => { const b = element.all().find((n) => n.localName === "button" && n.textContent === "QR 발급 / 재발급"); assert.ok(b); return b; };
  return { serve, element, issue, pairings, async flush() { while (tasks.length) await tasks.shift(); }, onPairing(fn: typeof pairing) { pairing = fn; } };
}

test("serve pairing card sends {scope, approver} on member hosts and shows the effective scope", async (t) => {
  const f = serveFixture(t, view());
  await f.serve.refresh(); await f.flush();
  assert.equal(cls(f.element, "rc-pair-scope")[0]!.hidden, false);
  f.issue().click(); await f.flush();
  assert.deepEqual(f.pairings[0]![1], { scope: "account", approver: true });
  assert.match(cls(f.element, "rc-pair-effective")[0]!.textContent, /적용된 범위: 계정 기기 · 승인 권한 있음/);
});

for (const [label, account] of [["no account API", undefined], ["non-member", view({ state: "none", account_id: "", subjects: [] })]] as const) {
  test(`serve pairing card keeps today's UI and an empty body for ${label}`, async (t) => {
    const f = serveFixture(t, account);
    await f.serve.refresh(); await f.flush();
    assert.equal(cls(f.element, "rc-pair-scope")[0]!.hidden, true);
    f.issue().click(); await f.flush();
    assert.deepEqual(f.pairings[0]![1], {});
  });
}

test("409 account_pairing_unavailable renders the localized pairing message", async (t) => {
  const f = serveFixture(t, view());
  f.onPairing(() => { throw new RemoteRequestError(409, "account_pairing_unavailable", { serverMessage: "account scope unavailable" }); });
  await f.serve.refresh(); await f.flush();
  f.issue().click(); await f.flush();
  const error = cls(f.element, "rc-pair-error")[0]!;
  assert.match(error.textContent, /계정 기기로 페어링할 수 없습니다/);
  assert.ok(!error.textContent.includes("account scope unavailable"), "raw server text is not shown");
  assert.equal(cls(f.element, "rc-pair-effective")[0]!.hidden, true);
});
