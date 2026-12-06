import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { AccountServiceError } from "./account-service.ts";
import type { AccountStatus, PendingEnrollment } from "./account-service.ts";
import type { Subject } from "./account-roster.ts";
import { RemoteRequestError } from "./adapters.ts";
import { createAccountApprover, ownIsApprover, subjectView } from "./ui-account-approver.ts";
import type { ApproverAccounts } from "./ui-account-approver.ts";
import { formatApproverError } from "./ui-account-subjects.ts";
import { translator } from "./ui-strings.ts";

class Fx extends EventTarget {
  children: Fx[] = []; parent: Fx | null = null; attributes: Record<string, string> = {};
  className = ""; textContent = ""; hidden = false; disabled = false; value = ""; checked = false; type = ""; name = "";
  inputMode = ""; maxLength = 0; autocomplete = ""; min = "";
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

const subject = (over: Partial<Subject>): Subject => ({ kind: "host", subject_id: "s", label: "", x25519_pub: "x", ed25519_pub: "k", token_hash: "",
  approver: false, active: true, revoked: false, certs: [], latest_seq: 1, ...over });
const ME = subject({ kind: "device", subject_id: "d-me", label: "My phone", ed25519_pub: "me", approver: true });
const DESK = subject({ subject_id: "desk", label: "Desk", ed25519_pub: "desk", approver: true, latest_seq: 4 });
const LAPTOP = subject({ subject_id: "laptop", label: "Laptop", ed25519_pub: "laptop", latest_seq: 6 });
const TABLET = subject({ kind: "device", subject_id: "tab", label: "Tablet", ed25519_pub: "tab", latest_seq: 8 });
const ENR = { enrollment_id: "e1", expires_at: new Date(Date.now() + 120_000).toISOString(), sas: "042517",
  enrollment: { host_id: "host-new", host_label: "New box" } } as unknown as PendingEnrollment;

function fixture(t: TestContext, own: Subject) {
  const doc = Object.assign(new EventTarget(), { createElement: (tag: string) => new Fx(tag) });
  const calls: { name: string; args: unknown[] }[] = [];
  const tasks: Promise<unknown>[] = [];
  const handlers: Record<string, (...a: any[]) => unknown> = {};
  const mesh = { canPause: false, canResume: false, paused: false };
  const log =(name: string, args: unknown[]) => { calls.push({ name, args }); return handlers[name]?.(...args); };
  const accounts: ApproverAccounts = {
    accountIds: async () => ["acct-1"],
    status: async (id) => ({ account_id: id, relay_url: "https://relay.example", own, subjects: [own, DESK, LAPTOP, TABLET], head: {} }) as unknown as AccountStatus,
    pendingEnrollments: async (...a) => { log("pending", a); return [ENR]; },
    approve: async (...a) => { log("approve", a); },
    previewAffected: async (...a) => { log("preview", a); return (handlers.previewResult?.(...a) as Subject[] | undefined) ?? [LAPTOP, TABLET]; },
    revoke: async (...a) => { await log("revoke", a); },
    recertify: async (...a) => { await log("recertify", a); },
    sync: async (...a) => { log("sync", a); },
    lastAppendedSeq: async (...a) => { log("lastSeq", a); return 7; },
    canPauseMesh: async () => mesh.canPause,
    canResumeMesh: async () => mesh.canResume,
    meshPauseState: async () => ({ record: { paused: mesh.paused }, sig: "s" }) as never,
    pauseMesh: async (...a) => { await log("pauseMesh", a); mesh.paused = true; return undefined as never; },
    resumeMesh: async (...a) => { await log("resumeMesh", a); mesh.paused = false; return undefined as never; },
  } as ApproverAccounts;
  const panel = createAccountApprover({ doc: doc as unknown as Document, t: translator({}), accounts, run: (task) => { tasks.push(task()); } });
  t.after(() => panel.destroy());
  const root = panel.element as unknown as Fx;
  const buttons = (text: string) => root.all().filter((n) => n.localName === "button" && n.textContent === text);
  const btn = (text: string) => { const b = buttons(text)[0]; assert.ok(b, `button ${text}`); return b; };
  const cls = (c: string) => root.all().filter((n) => n.className.split(" ").includes(c));
  const flush = async () => { while (tasks.length) await tasks.shift(); };
  const rowOf = (label: string) => cls("rc-acct-subject").find((n) => n.parent?.className === "rc-acct-roster" && n.children[0]?.textContent === label)!;
  return { panel, root, btn, buttons, cls, flush, calls, handlers, rowOf, mesh, named: (name: string) => calls.filter((c) => c.name === name) };
}

test("subjectView and ownIsApprover follow the verified roster", () => {
  assert.equal(subjectView(LAPTOP).status, "active");
  assert.equal(subjectView({ ...LAPTOP, active: false }).status, "inactive");
  assert.equal(subjectView({ ...LAPTOP, revoked: true, active: false }).status, "revoked");
  assert.equal(ownIsApprover({ own: ME }), true);
  assert.equal(ownIsApprover({ own: { ...ME, approver: false } }), false);
  assert.equal(ownIsApprover({ own: { ...ME, active: false } }), false);
  assert.equal(ownIsApprover({ own: undefined }), false);
});

test("non-approver PWA sees the subject list but no approval, revoke or recertify controls", async (t) => {
  const f = fixture(t, { ...ME, approver: false });
  await f.panel.refresh(); await f.flush();
  assert.equal(f.panel.count(), 1);
  assert.equal(f.named("pending").length, 0);
  assert.equal(f.cls("rc-acct-enrollment").length, 0);
  assert.equal(f.cls("rc-acct-approvals")[0]!.hidden, true);
  assert.equal(f.cls("rc-acct-subject").length, 4);
  const allButtons = f.root.all().filter((n) => n.localName === "button");
  assert.deepEqual(allButtons.filter((n) => ["승인", "해제", "재인증"].includes(n.textContent)), [], "no action buttons exist, hidden or not");
  const shown = (n: Fx) => { for (let c: Fx | null = n; c; c = c.parent) if (c.hidden) return false; return true; };
  assert.deepEqual(allButtons.filter(shown).map((n) => n.textContent), ["동기화"]);
  assert.match(f.root.text(), /읽기 전용/);
  assert.match(f.root.text(), /승인 권한이 없어 목록만/);
});

test("SAS mismatch blocks approve; a matching code approves with the default-on grant", async (t) => {
  const f = fixture(t, ME);
  await f.panel.refresh(); await f.flush();
  assert.equal(f.cls("rc-acct-enrollment").length, 1);
  assert.ok(!f.root.text().includes("042517"), "the PWA never displays the SAS");
  const input = f.cls("rc-acct-sas-input")[0]!;
  const approve = f.btn("승인");
  assert.equal(approve.disabled, true);
  input.type_("12345"); assert.equal(approve.disabled, true);
  input.type_("111 111"); assert.equal(approve.disabled, false);
  approve.click(); await f.flush();
  assert.equal(f.named("approve").length, 0);
  assert.match(f.cls("rc-acct-enrollment")[0]!.text(), /일치하지 않아 승인하지 않았습니다/);
  assert.equal(f.cls("rc-acct-grant")[0]!.checked, true);
  input.type_("042517"); f.btn("승인").click(); await f.flush();
  assert.deepEqual(f.named("approve")[0]!.args, ["acct-1", "e1", "042517", true]);
});

test("revoke dialog previews retire, defaults since to the last appended seq, and gates confirm on the preview", async (t) => {
  const f = fixture(t, ME);
  await f.panel.refresh(); await f.flush();
  assert.equal(f.buttons("해제").length, 3, "own row gets no revoke button");
  f.rowOf("Desk").children.find((n) => n.textContent === "해제")!.click(); await f.flush();
  assert.deepEqual(f.named("lastSeq")[0]!.args, ["acct-1", "desk"]);
  assert.deepEqual(f.named("preview")[0]!.args, ["acct-1", "desk", "retire", 0]);
  const since = f.cls("rc-acct-since-input")[0]!;
  assert.equal(since.value, "7");
  f.cls("rc-acct-mode").find((n) => n.value === "compromised")!.pick();
  assert.equal(f.btn("해제 확인").disabled, true, "confirm waits for the matching preview");
  await f.flush();
  assert.deepEqual(f.named("preview").at(-1)!.args, ["acct-1", "desk", "compromised", 7]);
  assert.match(f.cls("rc-acct-affected-list")[0]!.text(), /Laptop.*Tablet/);
  since.type_("3");
  assert.equal(f.btn("해제 확인").disabled, true, "editing since invalidates the preview");
  f.btn("영향 미리보기").click(); await f.flush();
  assert.deepEqual(f.named("preview").at(-1)!.args, ["acct-1", "desk", "compromised", 3]);
  assert.equal(f.btn("해제 확인").disabled, false);
});

test("a typed since is never overwritten by the late default", async (t) => {
  const f = fixture(t, ME);
  await f.panel.refresh(); await f.flush();
  f.rowOf("Desk").children.find((n) => n.textContent === "해제")!.click();
  f.cls("rc-acct-since-input")[0]!.type_("2");
  await f.flush();
  assert.equal(f.cls("rc-acct-since-input")[0]!.value, "2");
});

test("after a compromised revoke each affected subject gets its own recertify button", async (t) => {
  const f = fixture(t, ME);
  f.handlers.previewResult = () => [DESK, LAPTOP, TABLET];
  await f.panel.refresh(); await f.flush();
  f.rowOf("Desk").children.find((n) => n.textContent === "해제")!.click(); await f.flush();
  f.cls("rc-acct-mode").find((n) => n.value === "compromised")!.pick(); await f.flush();
  f.btn("해제 확인").click(); await f.flush();
  assert.deepEqual(f.named("revoke")[0]!.args, ["acct-1", "desk", "compromised", 7]);
  const follow = f.cls("rc-acct-recertify")[0]!;
  assert.equal(follow.hidden, false);
  const reBtns = f.cls("rc-acct-recertify-btn").filter((n) => n.parent?.className.includes("rc-acct-recertify-row"));
  assert.deepEqual(reBtns.map((n) => n.parent!.children[0]!.textContent), ["Laptop", "Tablet"], "the revoked key itself is excluded");
  reBtns[1]!.click(); await f.flush();
  assert.deepEqual(f.named("recertify")[0]!.args, ["acct-1", "tab"]);
  assert.equal(reBtns[1]!.hidden, true);
  assert.match(reBtns[1]!.parent!.text(), /재인증됨/);
});

test("recertify errors map to localized text", async (t) => {
  const f = fixture(t, ME);
  f.handlers.recertify = () => { throw new AccountServiceError("subject_active", 409); };
  await f.panel.refresh(); await f.flush();
  f.rowOf("Desk").children.find((n) => n.textContent === "해제")!.click(); await f.flush();
  f.btn("해제 확인").click(); await f.flush();
  f.cls("rc-acct-recertify-btn").find((n) => n.parent?.className.includes("rc-acct-recertify-row"))!.click(); await f.flush();
  assert.match(f.cls("rc-acct-recertify")[0]!.text(), /이미 활성 상태/);
});

test("formatApproverError localizes known codes and labels unknown service codes", () => {
  const ko = translator({}); const en = translator({ locale: "en" });
  assert.match(formatApproverError(new AccountServiceError("not_approver", 403), ko), /승인 권한이 없습니다/);
  assert.match(formatApproverError(new AccountServiceError("not_approver", 403), en), /approver/i);
  assert.equal(formatApproverError(new AccountServiceError("weird_code", 400), ko), "요청에 실패했습니다 (weird_code)");
  assert.match(formatApproverError(new RemoteRequestError(409, "account_pairing_unavailable"), en), /guest/i);
});

const shownNode = (n: Fx) => { for (let c: Fx | null = n; c; c = c.parent) if (c.hidden) return false; return true; };

test("mesh pause: any active member can pause behind a confirmation; resume stays hidden for non-approvers", async (t) => {
  const f = fixture(t, { ...ME, approver: false });
  f.mesh.canPause = true;
  await f.panel.refresh(); await f.flush();
  const pause = f.btn("메시 일시정지");
  assert.equal(shownNode(pause), true);
  assert.equal(shownNode(f.btn("메시 재개")), false);
  pause.click();
  assert.equal(f.named("pauseMesh").length, 0, "the click only asks for confirmation");
  assert.equal(f.cls("rc-acct-confirm")[0]!.hidden, false);
  f.btn("취소").click(); assert.equal(f.cls("rc-acct-confirm")[0]!.hidden, true);
  pause.click(); f.btn("확인").click(); await f.flush();
  assert.deepEqual(f.named("pauseMesh").map((c) => c.args), [["acct-1"]]);
  assert.match(f.cls("rc-mesh-pause")[0]!.text(), /일시정지됨/);
  assert.equal(shownNode(f.btn("메시 일시정지")), false);
  assert.equal(shownNode(f.btn("메시 재개")), false, "a non-approver cannot resume");
  assert.match(f.cls("rc-mesh-pause")[0]!.text(), /승인 권한이 있는 서버나 기기에서만 재개/);
});

test("mesh pause: an approver resumes a paused account after confirming", async (t) => {
  const f = fixture(t, ME);
  f.mesh.canPause = true; f.mesh.canResume = true; f.mesh.paused = true;
  await f.panel.refresh(); await f.flush();
  assert.equal(shownNode(f.btn("메시 일시정지")), false);
  f.btn("메시 재개").click();
  assert.equal(f.named("resumeMesh").length, 0);
  f.btn("확인").click(); await f.flush();
  assert.deepEqual(f.named("resumeMesh").map((c) => c.args), [["acct-1"]]);
  assert.match(f.cls("rc-mesh-pause")[0]!.text(), /작동 중/);
  assert.equal(shownNode(f.btn("메시 일시정지")), true);
});

test("mesh pause: the control is absent for a device that can neither pause nor resume, and errors are mapped", async (t) => {
  const none = fixture(t, ME);
  await none.panel.refresh(); await none.flush();
  assert.equal(none.cls("rc-mesh-pause")[0]!.hidden, true);

  const f = fixture(t, ME);
  f.mesh.canPause = true; f.mesh.paused = false;
  f.handlers.pauseMesh = () => { throw new AccountServiceError("not_member", 403); };
  await f.panel.refresh(); await f.flush();
  f.btn("메시 일시정지").click(); f.btn("확인").click(); await f.flush();
  assert.match(f.cls("rc-mesh-pause")[0]!.text(), /계정 구성원이 아니어서/);
  assert.equal(shownNode(f.btn("메시 일시정지")), true, "state is unchanged after a failed pause");
});
