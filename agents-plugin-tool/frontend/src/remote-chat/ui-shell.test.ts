import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { waitUntil } from "../../../internal/wstestutil/js/testwait.mjs";
import { mountDesktopDrawer, mountMobilePwa } from "../remote-chat.ts";
import { DISCOVERY_BURST_DELAYS_MS, DISCOVERY_REFRESH_MIN_MS } from "./account-runtime.ts";
import { accountFixture, b64 } from "./account-service-fixture.test.ts";
import { LocalDaemonHostAdapter } from "./adapters.ts";
import type { AccountStatusView } from "./adapters-account.ts";
import { RemoteChatBroker } from "./broker.ts";
import { deriveSharedKey, decodeBase64URL, generateX25519KeyPair, openWire, sealWire } from "./crypto.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import { createAccountEnrollment } from "./ui-account-enroll.ts";
import { all, documentFixture, drain, find, visible } from "./ui-fixture.test.ts";
import type { FixtureNode } from "./ui-fixture.test.ts";
import { translator } from "./ui-strings.ts";
import type { HostRecord, MountOptions } from "./types.ts";

const utf8 = new TextEncoder(), decode = new TextDecoder();
const APPROVER = "계정 · 서버와 기기 관리";
const ENROLL = "이 PC를 계정 디바이스로 등록";
const SELF_PAIR = "이 링크는 지금 사용 중인 이 PC 자신을 가리킵니다. 로컬 연결을 그대로 유지했습니다.";

type Fixture = Awaited<ReturnType<typeof accountFixture>>;

/** Relay side of a pairing for the fixture's `host-one`; account calls go to the account fixture. */
function relayFor(af: Fixture) {
  const hostX = generateX25519KeyPair(new Uint8Array(32).fill(3));
  let replyBlob = ""; const labels: string[] = [];
  const fetch: typeof globalThis.fetch = async (input, init = {}) => {
    const url = new URL(String(input));
    if (url.pathname.startsWith("/v1/account/")) return af.fetch(input, init);
    if (url.pathname.endsWith("/redeem")) {
      const wrapper = JSON.parse(decode.decode(decodeBase64URL(JSON.parse(String(init.body)).client_blob as string))) as { eph_pub: string; ct: string };
      const info = "ws-remote-pair-v1/client-blob";
      const key = await deriveSharedKey(hostX.privateKey, decodeBase64URL(wrapper.eph_pub), "host-one:pair-code", info);
      const client = JSON.parse(decode.decode(openWire(key, wrapper.ct, utf8.encode(info + ":host-one:pair-code")))) as { device_pub: string; nonce: string; device_label: string; device_kind: string };
      labels.push(client.device_label + "|" + client.device_kind);
      const salt = "host-one:pair-code:" + client.nonce, replyInfo = "ws-remote-pair-v1/host-reply";
      const replyKey = await deriveSharedKey(hostX.privateKey, decodeBase64URL(client.device_pub), salt, replyInfo);
      replyBlob = sealWire(replyKey, new Uint8Array(24).fill(5), utf8.encode(JSON.stringify({
        v: 1, host_id: "host-one", host_name: "PC", slot_id: "dev-slot", slot_token: b64(new Uint8Array(32).fill(6)), account: af.candidate,
      })), utf8.encode(replyInfo + ":" + salt));
      return Response.json({ status: "pending", redeem_ticket: "ticket" });
    }
    return Response.json({ status: "approved", slot_id: "dev-slot", host_reply_blob: replyBlob });
  };
  const uri = "ws-pair://v1?relay=https%3A%2F%2Faccount.example&host=host-one&pk=" + b64(hostX.publicKey) + "&code=pair-code&name=PC";
  return { fetch, uri, labels };
}

function statusView(af: Fixture, { state = "member", hostApprover = true, device = true } = {}): AccountStatusView {
  return { state: state as AccountStatusView["state"], account_id: af.account_id, relay_url: "https://account.example", auth_lost: false, last_error: "",
    subjects: [{ subject_id: "host-one", ed25519_pub: af.hostEd, label: "PC", kind: "host", approver: hostApprover, status: "active" },
      ...(device ? [{ subject_id: "phone", ed25519_pub: "phone-key", label: "Phone", kind: "device" as const, approver: true, status: "active" as const }] : [])] };
}

/** The local daemon's loopback API: account status plus `pair/create`. */
function localDaemon(view: () => AccountStatusView, uri: string, pair?: () => Response) {
  const bodies: unknown[] = []; const status = { calls: 0 };
  const fetch: typeof globalThis.fetch = async (input, init = {}) => {
    const url = new URL(String(input));
    if (url.pathname === "/api/remote/serve/account/status") { status.calls++; return Response.json(view()); }
    if (url.pathname === "/api/remote/pair/create") {
      bodies.push(JSON.parse(String(init.body)));
      return pair?.() ?? Response.json({ pair_uri: uri, pairing_code: "pair-code", qr_svg: "", expires_at: "", account_pairing: { scope: "account", approver: false } });
    }
    assert.fail(url.href);
  };
  return { adapter: new LocalDaemonHostAdapter("host-one", { baseURL: "http://127.0.0.1:7777", fetch }), bodies, status };
}

const localRow: HostRecord = { host_id: "host-one", host_name: "Office PC", relay_url: "", is_local: true, status: "local", last_seq: 0, updated_at: "old" };

async function setup(t: TestContext, { pinned = false, view = {} as Parameters<typeof statusView>[1], pair = undefined as (() => Response) | undefined } = {}) {
  const af = await accountFixture(); const ws = sockets(); const relay = relayFor(af);
  const savedWebSocket = globalThis.WebSocket, savedFetch = globalThis.fetch;
  globalThis.WebSocket = class { constructor(url: string, protocols?: string[]) { return ws.factory(url, protocols); } } as unknown as typeof WebSocket;
  globalThis.fetch = relay.fetch;
  // Seed the local row before the broker loads the store so listHosts() carries its name.
  await af.hosts.putHost(localRow);
  const broker = new RemoteChatBroker({ store: af.hosts, accountStore: af.accounts, accountFetch: af.fetch });
  t.after(() => { broker.close(); globalThis.WebSocket = savedWebSocket; globalThis.fetch = savedFetch; });
  await broker.ready;
  if (pinned) await broker.accounts.acceptPairing(af.candidate);
  const local = localDaemon(() => statusView(af, view), relay.uri, pair);
  return { af, broker, relay, local };
}

function mount(t: TestContext, s: Awaited<ReturnType<typeof setup>>, mode: "desktop" | "mobile", extra: Partial<MountOptions> = {}) {
  const dom = documentFixture(true); const element = dom.raw.createElement("main"); dom.raw.body.append(element);
  const view = (mode === "desktop" ? mountDesktopDrawer : mountMobilePwa)(element as unknown as HTMLElement, { broker: s.broker, locale: "ko", localAdapter: s.local.adapter, ...extra });
  t.after(() => view.destroy());
  return { element, view };
}

const railButton = (root: FixtureNode, title: string) => all(root).filter((n) => n.className === "rc-rail-btn" && n.title === title);
const modalCard = (root: FixtureNode, title: string) => all(root).find((n) => n.className === "rc-modal-card" && n.getAttribute("aria-label") === title);

test("Desktop mounts the account approver behind the rail; backup nav and the SW notice stay PWA-only", async (t) => {
  const s = await setup(t, { pinned: true });
  const desktop = mount(t, s, "desktop", { swRegistrationError: "blocked" });
  assert.equal(railButton(desktop.element, "백업/가져오기").length, 0);
  assert.equal(desktop.element.querySelectorAll(".rc-tablet-sw-notice").length, 0);
  assert.equal(railButton(desktop.element, "Service Worker 알림").length, 0);
  const [rail] = railButton(desktop.element, APPROVER); assert.ok(rail);
  await waitUntil("approver rail shows for a pinned account", () => !rail.hidden);
  rail.click();
  const card = modalCard(desktop.element, APPROVER); assert.ok(card, "approver opens through modals.panel");
  await waitUntil("approver panel renders the pinned account", () => card.textContent.includes("동기화"));
  const pwa = mount(t, s, "mobile", { swRegistrationError: "blocked" });
  assert.equal(railButton(pwa.element, "백업/가져오기").length, 1);
  assert.equal(pwa.element.querySelectorAll(".rc-tablet-sw-notice").length, 1);
  assert.equal(railButton(pwa.element, APPROVER).length, 1);
});

test("one-click banner sits directly before the Address Book and shows only on that tab", async (t) => {
  const s = await setup(t);
  const desktop = mount(t, s, "desktop");
  const banner = find(desktop.element, ".rc-enroll-banner");
  const scroller = find(desktop.element, ".rc-mid-scroll");
  // Identity checks via assert.ok: formatting a cyclic fixture node in a failure message never finishes.
  assert.ok(banner.parent === scroller, "banner is a direct scroller child");
  const next = banner.nextSibling;
  assert.equal(next?.className, "rc-stack", "the Address Book directory follows the banner");
  assert.equal(visible(banner), false);
  desktop.view.openTab("addressbook");
  await waitUntil("banner offers enrollment", () => visible(banner));
  assert.equal(find(banner, ".rc-primary").textContent, ENROLL);
  desktop.view.openTab("chats"); assert.equal(visible(banner), false);
  desktop.view.openTab("addressbook"); assert.equal(visible(banner), true);
});

test("one-click enrollment pairs with approver false, joins the account, keeps the local row, and syncs grants", async (t) => {
  const s = await setup(t);
  const desktop = mount(t, s, "desktop");
  desktop.view.openTab("addressbook");
  const banner = find(desktop.element, ".rc-enroll-banner");
  await waitUntil("banner offers enrollment", () => visible(banner));
  const grantsBefore = s.af.calls.filter((c) => c.url.pathname.endsWith("/grants")).length;
  find(banner, ".rc-primary").click();
  await waitUntil("enrollment succeeds", () => banner.dataset.state === "done");
  assert.deepEqual(s.local.bodies, [{ scope: "account", approver: false }]);
  assert.deepEqual(s.relay.labels, ["데스크톱 · Office PC|desktop"]);
  assert.deepEqual(await s.broker.accounts.accountIds(), [s.af.account_id]);
  assert.deepEqual(await s.af.hosts.getHost("host-one"), localRow);
  await waitUntil("post-enrollment sync reads grants", () => s.af.calls.filter((c) => c.url.pathname.endsWith("/grants")).length > grantsBefore);
  assert.equal(find(banner, ".rc-primary").hidden, true);
  desktop.view.openTab("chats"); desktop.view.openTab("addressbook");
  await waitUntil("an enrolled Desktop no longer sees the offer", () => !visible(banner));
});

test("pairing fallbacks show the self-pair notice and skip onPairSuccess when the local row is kept", async (t) => {
  const s = await setup(t);
  const paired: HostRecord[] = [];
  const desktop = mount(t, s, "desktop", { onPairSuccess: (host) => paired.push(host) });
  railButton(desktop.element, "PC 추가")[0]!.click();
  const card = modalCard(desktop.element, "PC 추가")!;
  const input = all(card).find((n) => String((n as unknown as { placeholder?: string }).placeholder ?? "").includes("ws-pair"))!;
  input.value = s.relay.uri;
  all(card).find((n) => n.localName === "button" && n.textContent === "페어링 연결")!.click();
  await waitUntil("pair() shows the self-pair notice", () => modalCard(desktop.element, "PC 추가")?.textContent.includes(SELF_PAIR) ?? false);
  const confirm = mount(t, s, "desktop", { initialPairPayload: s.relay.uri, onPairSuccess: (host) => paired.push(host) });
  all(modalCard(confirm.element, "PC 페어링 확인")!).find((n) => n.localName === "button" && n.textContent === "승인")!.click();
  await waitUntil("confirmPair() shows the self-pair notice", () => modalCard(confirm.element, "PC 페어링 확인")?.textContent.includes(SELF_PAIR) ?? false);
  assert.deepEqual(paired, []);
  assert.deepEqual(await s.af.hosts.getHost("host-one"), localRow);
});

async function enrollment(t: TestContext, options: Parameters<typeof setup>[1] = {}, redeem?: Parameters<typeof createAccountEnrollment>[0]["redeem"]) {
  const s = await setup(t, options); const dom = documentFixture(true); const timers = new FakeTimers(); const errors: unknown[] = [];
  const e = createAccountEnrollment({ doc: dom.doc, t: translator({ locale: "ko" }), broker: s.broker, report: (error) => errors.push(error),
    visible: true, local: s.local.adapter, ...(redeem ? { redeem } : {}), discovery: { timers, now: () => timers.now } });
  t.after(() => e.destroy());
  const node = e.element as unknown as FixtureNode;
  e.setActive(true); await e.check();
  return { ...s, e, node, timers, errors };
}

test("the offer needs an active approver host, an active device, account membership, and an unenrolled Desktop", async (t) => {
  assert.equal((await enrollment(t)).node.dataset.state, "offer");
  for (const [name, view] of [["non-approver host", { hostApprover: false }], ["no active device", { device: false }], ["not a member", { state: "enrolling" }]] as const) {
    const f = await enrollment(t, { view });
    assert.equal(f.node.hidden, true, name); assert.equal(f.local.bodies.length, 0, name);
  }
  assert.equal((await enrollment(t, { pinned: true })).node.hidden, true, "already enrolled");
  const s = await setup(t);
  const pwaLocal = localDaemon(() => statusView(s.af), s.relay.uri);
  const pwa = mount(t, s, "mobile", { localAdapter: pwaLocal.adapter }); pwa.view.openTab("addressbook");
  const desktop = mount(t, s, "desktop"); desktop.view.openTab("addressbook");
  // Causal barrier: the Desktop offer resolved after the PWA mount opened its Address Book.
  await waitUntil("Desktop resolves its offer", () => visible(find(desktop.element, ".rc-enroll-banner")));
  assert.ok(s.local.status.calls > 0);
  assert.equal(pwaLocal.status.calls, 0, "the PWA mount never asks its local daemon for account status");
  assert.equal(visible(find(pwa.element, ".rc-enroll-banner")), false, "PWA never offers Desktop enrollment");
});

test("reopening a kept-mounted Desktop drawer re-syncs accounts; hiding it does not", async (t) => {
  const realNow = Date.now; let offset = 0;
  Date.now = () => realNow() + offset; t.after(() => { Date.now = realNow; });
  const s = await setup(t, { pinned: true });
  const sync = t.mock.method(s.broker.accounts, "sync");
  const desktop = mount(t, s, "desktop");
  const grants = () => s.af.calls.filter((c) => c.url.pathname.endsWith("/grants")).length;
  assert.equal(sync.mock.callCount(), 1, "mounting syncs once");
  // Causal barrier: a refresh during an unfinished sync joins it, so let the mount sync settle (a sent grants request is not
  // enough), then drain the microtasks that clear discovery's in-flight marker.
  await sync.mock.calls[0]!.result;
  await drain(s.broker);
  const before = grants();
  assert.equal(before, 1, "mount sync reads grants");
  offset += DISCOVERY_REFRESH_MIN_MS;
  desktop.view.setVisible(false); assert.equal(sync.mock.callCount(), 1, "hiding the drawer does not sync");
  desktop.view.setVisible(true); assert.equal(sync.mock.callCount(), 2, "reopening the drawer syncs once");
  await waitUntil("drawer-open sync reads grants", () => grants() > before);
  assert.equal(grants(), before + 1, "one reopen reads grants once");
});

test("enrollment errors: 409 unavailable, a host-scope downgrade, and a record without the account", async (t) => {
  const busy = await enrollment(t, { pair: () => Response.json({ error: { code: "account_pairing_unavailable", message: "no" } }, { status: 409 }) });
  find(busy.node, ".rc-primary").click();
  await waitUntil("409 is shown", () => busy.node.dataset.state === "error");
  assert.match(find(busy.node, ".rc-enroll-status").textContent, /PC 추가로 페어링하세요/);
  assert.equal(find(busy.node, ".rc-primary").disabled, false);
  let redeemed = 0;
  const downgraded = await enrollment(t, { pair: () => Response.json({ pair_uri: "ws-pair://v1", pairing_code: "c", qr_svg: "", expires_at: "", account_pairing: { scope: "host", approver: false } }) },
    async () => { redeemed++; throw new Error("unreachable"); });
  find(downgraded.node, ".rc-primary").click();
  await waitUntil("downgrade is refused", () => downgraded.node.dataset.state === "error");
  assert.equal(redeemed, 0);
  const hostOnly = await enrollment(t, {}, async () => ({ ...localRow, is_local: false, status: "paired" }));
  find(hostOnly.node, ".rc-primary").click();
  await waitUntil("missing account_id is an error", () => hostOnly.node.dataset.state === "error");
  assert.match(find(hostOnly.node, ".rc-enroll-status").textContent, /확인하지 못했습니다/);
});

test("successful enrollment runs the bounded burst and destroy cancels its retries", async (t) => {
  const f = await enrollment(t, {}, async (_uri, options) => {
    assert.ok(options.accountService === f.broker.accounts, "redeem joins through the broker account service"); assert.equal(options.deviceKind, "desktop");
    assert.equal(options.deviceLabel, "데스크톱 · Office PC");
    return { ...localRow, is_local: false, status: "paired", account_id: await options.accountService!.acceptPairing(f.af.candidate) };
  });
  const grants = () => f.af.calls.filter((c) => c.url.pathname.endsWith("/grants")).length;
  find(f.node, ".rc-primary").click();
  await waitUntil("enrolled", () => f.node.dataset.state === "done");
  await f.timers.scheduled(DISCOVERY_BURST_DELAYS_MS[0]!);
  const before = grants();
  f.timers.advance(DISCOVERY_BURST_DELAYS_MS[0]!);
  await waitUntil("first retry reads grants", () => grants() > before);
  await f.timers.scheduled(DISCOVERY_BURST_DELAYS_MS[1]!);
  f.e.destroy();
  assert.equal(f.timers.pending.size, 0);
  assert.deepEqual(f.errors, []);
});

test("enrollment setVisible: hiding cancels burst retries, reopening past the throttle syncs again", async (t) => {
  const f = await enrollment(t, {}, async (_uri, options) => ({ ...localRow, is_local: false, status: "paired", account_id: await options.accountService!.acceptPairing(f.af.candidate) }));
  const grants = () => f.af.calls.filter((c) => c.url.pathname.endsWith("/grants")).length;
  find(f.node, ".rc-primary").click();
  await waitUntil("enrolled", () => f.node.dataset.state === "done");
  await f.timers.scheduled(DISCOVERY_BURST_DELAYS_MS[0]!);
  f.e.setVisible(false);
  assert.equal(f.timers.pending.size, 0, "hidden drawer keeps no burst retry");
  const before = grants();
  f.e.setVisible(true); assert.equal(grants(), before, "reopen inside the throttle window reuses the burst sync");
  f.e.setVisible(false); f.timers.advance(DISCOVERY_REFRESH_MIN_MS); f.e.setVisible(true);
  await waitUntil("reopen syncs the pinned account", () => grants() > before);
  assert.deepEqual(f.errors, []);
});
