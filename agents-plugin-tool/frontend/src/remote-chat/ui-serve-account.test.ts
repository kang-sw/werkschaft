import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { RemoteRequestError } from "./adapters.ts";
import { LocalAccountAPI } from "./adapters-account.ts";
import type { AccountEnrollmentView, AccountStatusResponse, AccountStatusView, SharedDeployView } from "./adapters-account.ts";
import { countdownText, createAccountSection, formatAccountError, formatSAS, shortAccountID } from "./ui-serve-account.ts";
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
const ENR: AccountEnrollmentView = { enrollment_id: "e1", expires_at: new Date(Date.now() + 120_000).toISOString(), account_id: "acct", host_id: "host-new", host_label: "Laptop", x25519_pub: "x", ed25519_pub: "y", sas: "042517" };

function fixture(t: TestContext, initial: AccountStatusResponse, locale?: string) {
  const doc = Object.assign(new EventTarget(), { hidden: false, createElement: (tag: string) => new Fx(tag), defaultView: { open: () => {}, navigator: { clipboard: { writeText: async () => {} } } } });
  let current = initial; let enrollments: AccountEnrollmentView[] = [ENR];
  let enrollError: RemoteRequestError | undefined;
  const calls: { name: string; args: unknown[] }[] = [];
  const tasks: Promise<unknown>[] = [];
  const handlers: Record<string, (...a: any[]) => unknown> = {};
  const api = {
    status: async () => { calls.push({ name: "status", args: [] }); if (handlers.status) handlers.status(); return current; },
    startDeploy: async (...args: unknown[]) => { calls.push({ name: "startDeploy", args }); return { job_id: "j1", state: "running" }; },
    finishSetup: async (...args: unknown[]) => { calls.push({ name: "finishSetup", args }); return { job_id: "j2", state: "running" }; },
    join: async (...args: unknown[]) => { calls.push({ name: "join", args }); if (handlers.join) return handlers.join(...args); return status({ state: "enrolling", account_id: "acct", sas: "123456", expires_at: new Date(Date.now() + 90_000).toISOString() }); },
    enrollments: async () => { if (enrollError) throw enrollError; return { enrollments }; },
    approve: async (...args: unknown[]) => { calls.push({ name: "approve", args }); if (handlers.approve) return handlers.approve(...args); return current; },
    sync: async () => { calls.push({ name: "sync", args: [] }); return current; },
    leave: async (...args: unknown[]) => { calls.push({ name: "leave", args }); return handlers.leave!(...args); },
    deleteSharedWorker: async (...args: unknown[]) => { calls.push({ name: "delete", args }); return { deleted: true }; },
  } as unknown as LocalAccountAPI;
  const section = createAccountSection({ doc: doc as unknown as Document, t: translator({ locale }), api, signal: new AbortController().signal,
    run: (task) => { tasks.push(task()); }, cancelDeploy: async () => { calls.push({ name: "cancel", args: [] }); }, now: () => Date.now() });
  t.after(() => section.destroy());
  const root = section.element as unknown as Fx;
  const buttons = (text: string) => root.all().filter((n) => n.localName === "button" && n.textContent === text);
  const btn = (text: string) => { const b = buttons(text)[0]; assert.ok(b, `button ${text}`); return b; };
  const flush = async () => { while (tasks.length) await tasks.shift(); };
  return { section, root, btn, buttons, calls, flush, handlers,
    set(next: AccountStatusResponse) { current = next; }, setEnrollments(n: AccountEnrollmentView[]) { enrollments = n; }, setEnrollError(e: RemoteRequestError) { enrollError = e; },
    named: (name: string) => calls.filter((c) => c.name === name),
    cls: (c: string) => root.all().filter((n) => n.className.split(" ").includes(c)),
    visible: (c: string) => root.all().filter((n) => n.className.split(" ").includes(c) && !n.hidden) };
}
const member = (over: Partial<AccountStatusView> = {}) => status({ state: "member", account_id: "acct-1234567890abcdef", relay_url: "https://relay.example.workers.dev", subjects: [
  { subject_id: "s1", ed25519_pub: "pub1", label: "Desk", kind: "host", approver: true, status: "active" },
  { subject_id: "s2", ed25519_pub: "pub2", label: "Phone", kind: "device", approver: false, status: "revoked" },
], ...over });

test("pure helpers format SAS, account id and countdown", () => {
  assert.equal(formatSAS("042517"), "042 517");
  assert.equal(formatSAS("12"), "12");
  assert.equal(shortAccountID("abcdef1234567890abcdef"), "abcdef12…cdef");
  assert.equal(shortAccountID("short"), "short");
  assert.equal(countdownText(new Date(1_000_000 + 65_000).toISOString(), 1_000_000), "01:05");
  assert.equal(countdownText(new Date(0).toISOString(), 1_000_000), "00:00");
  assert.equal(countdownText("nope", 0), "");
});

test("state none offers shared deploy and the v2 join; the join token is never echoed back", async (t) => {
  const f = fixture(t, status());
  await f.section.refresh();
  assert.equal(f.visible("rc-acct-box").length, 1);
  assert.equal(f.btn("계정 릴레이 만들기 (Cloudflare)").disabled, false);
  f.btn("계정 릴레이 만들기 (Cloudflare)").click(); await f.flush();
  assert.deepEqual(f.named("startDeploy")[0]!.args[0], {});
  const inputs = f.root.all().filter((n) => n.localName === "input");
  const url = inputs.find((n) => n.attributes["aria-label"] === "릴레이 URL")!;
  const token = inputs.find((n) => n.attributes["aria-label"]?.startsWith("부트스트랩 토큰"))!;
  assert.equal(token.type, "password");
  assert.equal(f.btn("계정에 참여 (v2)").disabled, true);
  url.type_("https://relay.example"); token.value = "super-secret-token";
  assert.equal(f.btn("계정에 참여 (v2)").disabled, false);
  f.btn("계정에 참여 (v2)").click(); await f.flush();
  assert.deepEqual(f.named("join")[0]!.args.slice(0, 2), ["https://relay.example", "super-secret-token"]);
  assert.equal(token.value, "");
  assert.ok(!f.root.text().includes("super-secret-token"));
});

test("join failure still clears the token field", async (t) => {
  const f = fixture(t, status());
  f.handlers.join = () => { throw new RemoteRequestError(409, "finish_setup_needed", { serverMessage: "account request failed" }); };
  const inputs = f.root.all().filter((n) => n.localName === "input");
  inputs[0]!.type_("https://relay.example"); inputs[1]!.value = "tok";
  f.btn("계정에 참여 (v2)").click(); await f.flush();
  assert.equal(inputs[1]!.value, "");
  assert.match(f.cls("rc-acct-error")[0]!.textContent, /설정이 끝나지 않았습니다/);
});

test("unclaimed explains why finish setup is possible and posts finish-setup", async (t) => {
  const f = fixture(t, status({ state: "unclaimed", account_id: "acct" }));
  await f.section.refresh();
  assert.match(f.visible("rc-acct-hint").map((n) => n.textContent).join("|"), /아직 소유자가 없는 상태/);
  f.btn("설정 완료").click(); await f.flush();
  assert.equal(f.named("finishSetup").length, 1);
});

test("enrolling shows the SAS grouped 3+3 with an expiry countdown and polls via sync", async (t) => {
  const f = fixture(t, status({ state: "enrolling", account_id: "acct", sas: "042517", expires_at: new Date(Date.now() + 90_000).toISOString() }));
  await f.section.refresh();
  assert.equal(f.cls("rc-acct-sas")[0]!.textContent, "042 517");
  assert.match(f.cls("rc-acct-expiry")[0]!.textContent, /^만료까지 0[01]:\d\d$/);
  assert.equal(f.visible("rc-acct-wait").length, 1);
  f.btn("상태 새로고침").click(); await f.flush();
  assert.equal(f.named("sync").length, 1);
  f.set(member()); f.btn("상태 새로고침").click(); await f.flush();
  assert.equal(f.cls("rc-acct-roster")[0]!.children.length, 2);
});

test("member shows short id, relay URL, read-only roster chips, auth_lost banner and last_error", async (t) => {
  const f = fixture(t, member({ auth_lost: true, last_error: "relay offline" }));
  await f.section.refresh();
  const text = f.root.text();
  assert.match(text, /acct-123…cdef/); assert.match(text, /https:\/\/relay\.example\.workers\.dev/);
  const rows = f.cls("rc-acct-roster")[0]!.children;
  assert.match(rows[0]!.text(), /Desk.*서버.*승인자.*활성/); assert.match(rows[1]!.text(), /Phone.*기기.*해제됨/);
  assert.equal(f.cls("rc-acct-banner").filter((n) => !n.hidden).length, 1);
  assert.doesNotMatch(f.cls("rc-acct-banner")[0]!.textContent, /revoked|해제되었/);
  assert.match(f.cls("rc-acct-last-error")[0]!.textContent, /relay offline/);
  assert.equal(f.root.all().filter((n) => n.localName === "button" && /revoke|해제$/.test(n.textContent)).length, 0, "no revoke controls in phase 1");
});

test("auth_lost banner stays hidden while the credential is healthy", async (t) => {
  const f = fixture(t, member());
  await f.section.refresh();
  assert.equal(f.cls("rc-acct-banner")[0]!.hidden, true);
});

test("pending approval requires typed digits, sends sas and approver default true", async (t) => {
  const f = fixture(t, member());
  await f.section.refresh();
  const row = f.cls("rc-acct-enrollment")[0]!;
  assert.match(row.text(), /Laptop/); assert.match(row.text(), /host-new/); assert.equal(f.cls("rc-acct-sas-sm")[0]!.textContent, "042 517");
  assert.match(row.text(), /만료까지/);
  const approve = f.btn("승인"); assert.equal(approve.disabled, true);
  const typed = row.all().find((n) => n.className.includes("rc-acct-sas-input"))!;
  typed.type_("042 51"); assert.equal(approve.disabled, true);
  typed.type_("042 517"); assert.equal(approve.disabled, false);
  assert.equal(row.all().find((n) => n.className.split(" ").includes("rc-acct-grant"))!.checked, true);
  f.setEnrollments([]); approve.click(); await f.flush();
  assert.deepEqual(f.named("approve")[0]!.args.slice(0, 3), ["e1", "042517", true]);
  assert.equal(f.cls("rc-acct-enrollment").length, 0);
  assert.equal(f.cls("rc-acct-empty")[0]!.hidden, false);
});

test("unticking grant sends approver false; sas_mismatch and enrollment_expired render distinctly", async (t) => {
  const f = fixture(t, member());
  await f.section.refresh();
  const row = f.cls("rc-acct-enrollment")[0]!;
  row.all().find((n) => n.className.includes("rc-acct-sas-input"))!.type_("999999");
  row.all().find((n) => n.className.split(" ").includes("rc-acct-grant"))!.checked = false;
  f.handlers.approve = () => { throw new RemoteRequestError(400, "sas_mismatch"); };
  f.btn("승인").click(); await f.flush();
  assert.equal(f.named("approve")[0]!.args[2], false);
  const msg = () => row.all().find((n) => n.className.includes("rc-modal-error"))!.textContent;
  assert.match(msg(), /일치하지 않아 승인하지 않았습니다/);
  f.handlers.approve = () => { throw new RemoteRequestError(409, "enrollment_expired"); };
  f.btn("승인").click(); await f.flush();
  assert.match(msg(), /만료되었습니다/);
  assert.doesNotMatch(msg(), /일치하지/);
});

test("a non-approver member sees a muted notice instead of requests", async (t) => {
  const f = fixture(t, member());
  f.setEnrollError(new RemoteRequestError(403, "issuer_invalid"));
  await f.section.refresh();
  assert.equal(f.cls("rc-acct-enrollment").length, 0);
  assert.equal(f.visible("rc-acct-hint").filter((n) => n.textContent === "이 서버는 승인 요청을 볼 수 없습니다").length, 1);
});

test("leave explains the shared relay survives, then offers forced local leave on needs_approver_revoke", async (t) => {
  const f = fixture(t, member());
  await f.section.refresh();
  const panel = f.cls("rc-acct-confirm")[0]!; assert.equal(panel.hidden, true);
  f.btn("이 PC를 계정에서 나가기").click(); assert.equal(panel.hidden, false);
  assert.match(panel.text(), /공유 릴레이\(Cloudflare Worker\)는 삭제되지 않으며/);
  assert.equal(f.btn("다른 서버에서 해제하지 못해도 이 PC에서만 나가기").hidden, true);
  const still = { subject_id: "s1", ed25519_pub: "pub-still-active-1234", label: "Desk", kind: "host", approver: true, status: "active" };
  f.handlers.leave = (force: boolean) => {
    if (!force) throw new RemoteRequestError(409, "needs_approver_revoke");
    return { remote_revoked: false, still_active: still };
  };
  f.btn("나가기 확인").click(); await f.flush();
  assert.deepEqual(f.named("leave")[0]!.args[0], false);
  assert.equal(f.btn("다른 서버에서 해제하지 못해도 이 PC에서만 나가기").hidden, false);
  assert.match(panel.text(), /해제해야/);
  f.set(status());
  f.btn("다른 서버에서 해제하지 못해도 이 PC에서만 나가기").click(); await f.flush();
  assert.deepEqual(f.named("leave")[1]!.args[0], true);
  const outcome = f.cls("rc-acct-outcome")[0]!;
  assert.equal(outcome.hidden, false); assert.match(outcome.text(), /아직 유효한 항목: Desk · 서버/);
  assert.equal(panel.hidden, true);
});

test("a clean leave reports that the shared relay was not deleted", async (t) => {
  const f = fixture(t, member());
  await f.section.refresh();
  f.btn("이 PC를 계정에서 나가기").click();
  f.handlers.leave = () => ({ remote_revoked: true });
  f.set(status()); f.btn("나가기 확인").click(); await f.flush();
  assert.match(f.cls("rc-acct-note")[0]!.textContent, /공유 릴레이는 삭제되지 않았습니다/);
  assert.equal(f.cls("rc-acct-outcome")[0]!.hidden, true);
});

test("deleting the shared Worker is gated on the exact typed confirmation", async (t) => {
  const f = fixture(t, member());
  await f.section.refresh();
  const danger = f.cls("rc-acct-danger")[0]!; assert.equal(danger.hidden, false);
  assert.match(danger.text(), /모든 서버와 기기의 연결이 끊깁니다/);
  const del = f.btn("공유 Worker 삭제 확인"); assert.equal(del.disabled, true);
  const input = danger.all().find((n) => n.localName === "input")!;
  input.type_("ws-remote"); assert.equal(del.disabled, true);
  input.type_("ws-remote-relay"); assert.equal(del.disabled, false);
  del.click(); await f.flush();
  assert.deepEqual(f.named("delete")[0]!.args[0], "ws-remote-relay");
  assert.equal(input.value, "");
  assert.equal(del.disabled, true);
});

test("danger zone is hidden while enrolling", async (t) => {
  const f = fixture(t, status({ state: "enrolling", sas: "111222", expires_at: new Date(Date.now() + 60_000).toISOString() }));
  await f.section.refresh();
  assert.equal(f.cls("rc-acct-danger")[0]!.hidden, true);
  assert.equal(f.cls("rc-acct-approvals")[0]!.hidden, true);
});

test("shared deploy progress is claimed, rendered with shared steps and an account picker retries with account_id", async (t) => {
  const f = fixture(t, status());
  await f.section.refresh();
  const running: SharedDeployView = { job_id: "j1", state: "running", step: "upload" };
  assert.equal(f.section.claims({ job_id: "other", step: "upload" }), true);
  assert.equal(f.section.claims({ job_id: "other", step: "verify" }), false);
  f.section.progress(running);
  assert.match(f.cls("rc-serve-progress")[0]!.textContent, /probe → \[upload\] → secret → bootstrap → enroll · running/);
  assert.equal(f.section.deployRunning(), true);
  assert.equal(f.btn("계정 릴레이 만들기 (Cloudflare)").disabled, true);
  f.section.progress({ job_id: "j1", state: "failed", step: "probe", error: { step: "probe", code: "multiple_accounts_select", message: "pick", accounts: [{ id: "a1", name: "Acme" }] } });
  f.set(status());
  f.btn("Acme").click(); await f.flush();
  assert.deepEqual(f.named("startDeploy").at(-1)!.args[0], { account_id: "a1" });
});

test("a finish_setup_needed deploy failure hides retry and the unclaimed card finishes setup", async (t) => {
  const f = fixture(t, status({ state: "unclaimed", account_id: "a" }));
  await f.section.refresh();
  f.section.progress({ job_id: "j9", state: "failed", step: "probe", error: { step: "probe", code: "finish_setup_needed", message: "" } });
  assert.match(f.cls("rc-modal-error").map((n) => n.textContent).join("|"), /설정 완료/);
  assert.equal(f.btn("다시 시도").hidden, true);
});

test("an older daemon without account routes hides the whole section", async (t) => {
  const f = fixture(t, status());
  await f.section.refresh();
  assert.equal(f.root.hidden, false);
  f.handlers.status = () => { throw new RemoteRequestError(404, "not_found"); };
  await f.section.refresh();
  assert.equal(f.root.hidden, true);
});

test("English translator leaves no Korean in the rendered account UI", async (t) => {
  const f = fixture(t, member({ auth_lost: true, last_error: "x" }), "en");
  await f.section.refresh();
  f.btn("Leave account from this PC").click();
  const korean = f.root.all().map((n) => n.textContent).filter((s) => /[가-힣]/.test(s));
  assert.deepEqual(korean, []);
  const g = fixture(t, status({ state: "unclaimed" }), "en"); await g.section.refresh();
  const g2 = fixture(t, status({ state: "enrolling", sas: "123456", expires_at: new Date(Date.now() + 60_000).toISOString() }), "en"); await g2.section.refresh();
  const g3 = fixture(t, status(), "en"); await g3.section.refresh();
  for (const x of [g, g2, g3]) assert.deepEqual(x.root.all().flatMap((n) => [n.textContent, ...Object.values(n.attributes)]).filter((s) => /[가-힣]/.test(s)), []);
});

test("LocalAccountAPI posts the documented bodies to the account routes", async () => {
  const seen: { path: string; method: string; body?: unknown }[] = [];
  const api = new LocalAccountAPI((async (path: string, method: string, body?: unknown) => { seen.push({ path, method, body }); return {}; }) as never);
  await api.status(); await api.startDeploy({ account_id: "a" }); await api.finishSetup(); await api.join("https://r.example", "tok");
  await api.join("https://r.example"); await api.enrollments(); await api.approve("e", "123456", true); await api.sync(); await api.leave(true);
  await api.deleteSharedWorker("ws-remote-relay");
  assert.deepEqual(seen, [
    { path: "serve/account/status", method: "GET", body: undefined },
    { path: "serve/account/deploy", method: "POST", body: { account_id: "a" } },
    { path: "serve/account/finish-setup", method: "POST", body: {} },
    { path: "serve/account/join", method: "POST", body: { relay_url: "https://r.example", bootstrap_token: "tok" } },
    { path: "serve/account/join", method: "POST", body: { relay_url: "https://r.example" } },
    { path: "serve/account/enrollments", method: "GET", body: undefined },
    { path: "serve/account/approve", method: "POST", body: { enrollment_id: "e", sas: "123456", approver: true } },
    { path: "serve/account/sync", method: "POST", body: {} },
    { path: "serve/account/leave", method: "POST", body: { force: true } },
    { path: "serve/account/delete-shared-worker", method: "POST", body: { confirm: "ws-remote-relay" } },
  ]);
});

for (const cause of [new RemoteRequestError(403, "issuer_invalid"), new RemoteRequestError(401, "unauthorized"), new RemoteRequestError(503, "unavailable"), new TypeError("network failed")]) {
  test(`failed normal Leave offers local escape: ${cause.message}`, async (t) => {
    const f = fixture(t, member()); await f.section.refresh();
    f.handlers.leave = () => { throw cause; };
    f.btn("이 PC를 계정에서 나가기").click();
    f.btn("나가기 확인").click(); await f.flush();
    assert.equal(f.btn("다른 서버에서 해제하지 못해도 이 PC에서만 나가기").hidden, false);
    f.handlers.leave = () => { f.set(status()); return { still_active: { subject_id: "s1", label: "Desk", kind: "host", ed25519_pub: "pub1" } }; };
    f.btn("다른 서버에서 해제하지 못해도 이 PC에서만 나가기").click(); await f.flush();
    assert.equal(f.named("leave").at(-1)!.args[0], true);
    assert.match(f.cls("rc-acct-outcome")[0]!.text(), /아직.*유효/);
  });
}
test("auth_lost offers local Leave up front", async (t) => {
  const f = fixture(t, member({ auth_lost: true })); await f.section.refresh();
  const force = f.btn("다른 서버에서 해제하지 못해도 이 PC에서만 나가기");
  assert.equal(force.hidden, false); assert.equal(force.parent!.hidden, false);
});
test("legacy mutation refusal has localized account Leave guidance", () => {
  const err = new RemoteRequestError(409, "account_member");
  assert.match(formatAccountError(err, translator({})), /나가기/);
  assert.match(formatAccountError(err, translator({ locale: "en" })), /Leave.*account/);
});
test("enrolling and member lock legacy credential controls", async (t) => {
  const f = fixture(t, status({ state: "enrolling" })); await f.section.refresh();
  assert.equal(f.section.locksLegacy(), true);
  f.set(member()); await f.section.refresh(); assert.equal(f.section.locksLegacy(), true);
  f.set(status()); await f.section.refresh(); assert.equal(f.section.locksLegacy(), false);
});
