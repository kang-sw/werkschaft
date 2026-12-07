import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { host, request, status } from "./attachments-fixture.test.ts";
import { MemoryStore } from "./storage.ts";
import { TransferApprovals } from "./transfer-approvals.ts";
import type { DeviceEnvelope, MountOptions } from "./types.ts";
import { createApprovals } from "./ui-approvals.ts";
import { FixtureNode, documentFixture, find } from "./ui-fixture.test.ts";
import { createModals } from "./ui-modals.ts";
import { translator } from "./ui-strings.ts";

const now = () => Date.parse("2026-01-01T00:30:00.000Z");
async function until(check: () => boolean, label: string) {
  for (let i = 0; i < 2000 && !check(); i++) await new Promise<void>((resolve) => setImmediate(resolve));
  assert.ok(check(), label);
}

async function setup(t: TestContext, store = new MemoryStore()) {
  const f = documentFixture(); const tr = translator({ locale: "ko" });
  const sent: DeviceEnvelope[] = []; const control = { fail: false, relay: false };
  const approvals = new TransferApprovals({ store, now,
    send: async (_host, envelope, onEnvelope) => { if (control.relay) onEnvelope("wire-decision"); if (control.fail) throw new Error("offline"); sent.push(envelope); } });
  const root = f.raw.createElement("div"); f.raw.body.append(root);
  const modals = createModals(root as unknown as HTMLElement, {} as MountOptions, "desktop", tr, () => {});
  const surface = createApprovals(f.doc, tr, { approvals, hosts: () => [host()], colors: () => ({ host_two: "#5c9988" }), panel: modals.panel, now });
  const banner = surface.banner() as unknown as FixtureNode; root.append(banner);
  t.after(() => { modals.close(); surface.destroy(); approvals.destroy(); });
  await approvals.ready;
  const cards = () => root.querySelectorAll(".rc-apv-card");
  const card = (transfer: string) => { const node = cards().find((c) => c.dataset.transfer === transfer); assert.ok(node, transfer); return node; };
  return { f, root, approvals, surface, banner, sent, control, cards, card };
}

test("pending approvals show a banner and a card with route, sessions, files and expiry", async (t) => {
  const s = await setup(t);
  assert.equal(s.banner.hidden, true);
  await s.approvals.receive("host_one", request({ room_title: "Release", text_preview: "please review" }));
  assert.equal(s.banner.hidden, false); assert.equal(find(s.banner, ".rc-apv-banner-text").textContent, "파일 전송 승인 대기 1건");
  find(s.banner, ".rc-apv-review").click();
  assert.equal(find(s.root, ".rc-modal-card").getAttribute("aria-label"), "파일 전송 승인 요청");
  const card = s.card("a".repeat(32));
  assert.equal(card.dataset.status, "pending_approval"); assert.equal(find(card, ".rc-apv-status").textContent, "승인 대기 중");
  const badges = card.querySelectorAll(".rc-apv-pc");
  assert.deepEqual(badges.map((b) => b.textContent), ["First PC", "Second PC"]);
  assert.ok(badges.every((b) => b.dataset.hostColored === "true"));
  assert.equal((badges[1]!.style as unknown as Record<string, string>)["--rc-host-color"], "#5c9988");
  assert.equal(find(card, ".rc-apv-sessions").textContent, "Alpha → Beta");
  assert.equal(find(card, ".rc-apv-room").textContent, "채팅방: Release");
  assert.equal(find(card, ".rc-apv-preview").textContent, "please review");
  assert.match(find(card, ".rc-apv-file").textContent, /sample\.bin.*4 B · application\/octet-stream/);
  const sha = find(card, ".rc-apv-sha");
  assert.equal(sha.textContent, "c".repeat(12)); assert.equal(sha.title, "SHA-256 지문: " + "c".repeat(64));
  sha.click(); assert.equal(sha.textContent, "c".repeat(64)); assert.equal(sha.getAttribute("aria-expanded"), "true");
  sha.click(); assert.equal(sha.textContent, "c".repeat(12));
  assert.match(find(card, ".rc-apv-expiry").textContent, /^만료 시각: /);
  assert.equal(find(card, ".rc-apv-approve").textContent, "승인"); assert.equal(find(card, ".rc-apv-deny").textContent, "거부");
});

test("approve shows the deciding state until a status from another device resolves the card", async (t) => {
  const s = await setup(t);
  await s.approvals.receive("host_one", request());
  s.surface.open();
  const card = s.card("a".repeat(32));
  find(card, ".rc-apv-approve").click();
  assert.equal(find(card, ".rc-apv-approve").disabled, true); assert.equal(find(card, ".rc-apv-status").textContent, "처리 중…");
  await until(() => s.sent.length === 1, "decision sent");
  assert.equal(s.sent[0]!.type, "transfer_approval_decision");
  assert.equal((s.sent[0] as { decision: string }).decision, "approve");
  await until(() => card.getAttribute("aria-busy") === "true" && find(card, ".rc-apv-deny").disabled, "deciding persists until status");
  assert.equal(find(card, ".rc-apv-status").textContent, "처리 중…");
  await s.approvals.receive("host_one", status({ status: "delivered", decided_by: "other-device" }));
  assert.equal(card.dataset.status, "delivered"); assert.ok(card.className.includes("is-resolved"));
  assert.equal(card.querySelector(".rc-apv-actions"), null); assert.equal(find(card, ".rc-apv-status").textContent, "전달됨");
  assert.match(find(card, ".rc-apv-outcome").textContent, /결정한 기기: other-device/);
  assert.equal(s.banner.hidden, true);
  find(card, ".rc-apv-dismiss").click();
  assert.equal(s.cards().length, 0); assert.equal(find(s.root, ".rc-modal-notice").hidden, false);
});

test("deny calls decide, this device's resolution is labeled, and failures re-enable the buttons", async (t) => {
  const s = await setup(t);
  const second = "d".repeat(32);
  await s.approvals.receive("host_one", request());
  await s.approvals.receive("host_one", request({ transfer_id: second, event_id: "approval-two" }));
  assert.equal(find(s.banner, ".rc-apv-banner-text").textContent, "파일 전송 승인 대기 2건");
  s.surface.open();
  find(s.card("a".repeat(32)), ".rc-apv-deny").click();
  await until(() => s.sent.length === 1, "deny sent");
  assert.equal((s.sent[0] as { decision: string }).decision, "deny");
  await s.approvals.receive("host_one", status({ status: "denied", decided_by: "device-one", reason: "owner" }));
  const denied = s.card("a".repeat(32));
  assert.equal(find(denied, ".rc-apv-status").textContent, "거부됨");
  assert.match(find(denied, ".rc-apv-outcome").textContent, /결정한 기기: 이 기기.*사유: owner/);
  assert.equal(s.cards()[0]!.dataset.transfer, second, "pending cards sort first");
  s.control.fail = true;
  find(s.card(second), ".rc-apv-approve").click();
  await until(() => !!s.card(second).querySelector(".rc-apv-error"), "failure shown");
  assert.equal(find(s.card(second), ".rc-apv-error").textContent, "결정을 보내지 못했습니다. 연결을 확인한 뒤 다시 시도하세요");
  assert.equal(find(s.card(second), ".rc-apv-approve").disabled, false);
  assert.equal(s.sent.length, 1);
});

test("expired requests resolve without decision buttons", async (t) => {
  const s = await setup(t);
  await s.approvals.receive("host_one", request({ expires_at: "2026-01-01T00:10:00.000Z" }));
  assert.equal(s.banner.hidden, true);
  s.surface.open();
  const card = s.card("a".repeat(32));
  assert.equal(card.dataset.status, "expired"); assert.equal(find(card, ".rc-apv-status").textContent, "만료됨");
  assert.equal(card.querySelector(".rc-apv-actions"), null); assert.ok(card.querySelector(".rc-apv-dismiss"));
});

for (const failure of ["rate_limited", "store_error", "disconnected"]) {
  test("approval can retry after " + failure, async t => {
    const s = await setup(t); s.control.relay = true;
    await s.approvals.receive("host_one", request()); s.surface.open();
    const id = request().transfer_id;
    find(s.card(id), ".rc-apv-approve").click();
    await until(() => s.sent.length === 1, "decision sent");
    assert.equal(find(s.card(id), ".rc-apv-deny").disabled, true);
    s.approvals.relay("host_one", failure === "disconnected" ? undefined : "wire-decision", failure);
    await until(() => !find(s.card(id), ".rc-apv-approve").disabled, "approve enabled");
    assert.equal(find(s.card(id), ".rc-apv-deny").disabled, false);
    assert.ok(s.card(id).textContent.includes("결정을 보내지 못했습니다"));
    find(s.card(id), ".rc-apv-deny").click();
    await until(() => s.sent.length === 2, "retry sent");
    s.approvals.relay("host_one", "wire-decision");
    await s.approvals.receive("host_one", status({ status: "denied" }));
    assert.equal(s.card(id).dataset.status, "denied");
  });
}
test("relay acceptance survives disconnect and late status wins", async t => {
  const s = await setup(t); s.control.relay = true;
  await s.approvals.receive("host_one", request()); s.surface.open();
  const id = request().transfer_id;
  find(s.card(id), ".rc-apv-approve").click();
  await until(() => s.sent.length === 1, "sent");
  s.approvals.relay("host_one", "unrelated", "store_error");
  assert.equal(s.approvals.list()[0]!.deciding, true);
  s.approvals.relay("host_one", "wire-decision");
  s.approvals.relay("host_one", undefined, "disconnected");
  await s.approvals.receive("host_one", status());
  assert.equal(s.approvals.list()[0]!.status, "delivered");
  assert.equal(s.approvals.list()[0]!.deciding, undefined);
});
test("status before acceptance completes without waiting for relay", async t => {
  const s = await setup(t); s.control.relay = true;
  await s.approvals.receive("host_one", request()); s.surface.open();
  find(s.card(request().transfer_id), ".rc-apv-approve").click();
  await until(() => s.sent.length === 1, "sent");
  await s.approvals.receive("host_one", status());
  assert.equal(s.approvals.list()[0]!.status, "delivered");
});

test("late status clears retry notice after a rejected decision", async t => {
  const s = await setup(t); s.control.relay = true;
  await s.approvals.receive("host_one", request()); s.surface.open();
  const id = request().transfer_id;
  find(s.card(id), ".rc-apv-approve").click();
  await until(() => s.sent.length === 1, "sent");
  s.approvals.relay("host_one", "wire-decision", "store_error");
  await until(() => !find(s.card(id), ".rc-apv-approve").disabled, "retry enabled");
  await s.approvals.receive("host_one", status());
  assert.equal(s.card(id).dataset.status, "delivered");
  assert.equal(s.card(id).querySelector(".rc-apv-error"), null);
});

for (const error of ["store_error", "disconnected"]) {
  test("replayed request cannot keep rejected decision busy: " + error, async t => {
    const s = await setup(t); s.control.relay = true;
    await s.approvals.receive("host_one", request()); s.surface.open();
    const id = request().transfer_id;
    find(s.card(id), ".rc-apv-approve").click();
    await until(() => s.sent.length === 1, "sent");
    await s.approvals.receive("host_one", request());
    s.approvals.relay("host_one", error === "disconnected" ? undefined : "wire-decision", error);
    await until(() => !find(s.card(id), ".rc-apv-approve").disabled, "approve enabled");
    assert.equal(find(s.card(id), ".rc-apv-deny").disabled, false);
    assert.ok(s.card(id).querySelector(".rc-apv-error"));
    assert.equal(s.approvals.list()[0]!.deciding, undefined);
  });
}

for (const error of ["store_error", "disconnected"]) {
  test("held replay persistence cannot restore deciding after " + error, async t => {
    const store = new MemoryStore();
    const s = await setup(t, store); s.control.relay = true;
    await s.approvals.receive("host_one", request()); s.surface.open();
    const id = request().transfer_id;
    find(s.card(id), ".rc-apv-approve").click();
    await until(() => s.sent.length === 1, "first decision sent");
    let release!: () => void, entered!: () => void;
    const held = new Promise<void>(resolve => { release = resolve; });
    const writing = new Promise<void>(resolve => { entered = resolve; });
    const put = store.putTransferApproval.bind(store);
    store.putTransferApproval = async row => {
      assert.equal(row.deciding, undefined, "transient state never reaches storage");
      entered(); await held; await put(row);
    };
    const replay = s.approvals.receive("host_one", request());
    await writing;
    s.approvals.relay("host_one", error === "disconnected" ? undefined : "wire-decision", error);
    await until(() => !find(s.card(id), ".rc-apv-approve").disabled, "retry enabled while replay held");
    release(); await replay;
    assert.equal(s.approvals.list()[0]!.deciding, undefined);
    assert.equal(find(s.card(id), ".rc-apv-approve").disabled, false);
    assert.equal(find(s.card(id), ".rc-apv-deny").disabled, false);
    assert.ok(s.card(id).querySelector(".rc-apv-error"));
    find(s.card(id), ".rc-apv-deny").click();
    await until(() => s.sent.length === 2, "second decision sent");
    s.approvals.relay("host_one", "wire-decision");
    await s.approvals.receive("host_one", status({ status: "denied" }));
    assert.equal(s.approvals.list()[0]!.deciding, undefined);
    assert.equal(s.approvals.list()[0]!.status, "denied");
  });
}
