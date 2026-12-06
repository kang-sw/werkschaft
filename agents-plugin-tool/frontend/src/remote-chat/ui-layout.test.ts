import { markdown } from "./ui-dom.ts";
import { createChat, createTimeline } from "./ui-chat.ts";
import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { bootstrapMobileRemoteChat, mountDesktopDrawer, mountMobilePwa } from "../remote-chat.ts";
import { RemoteChatBroker } from "./broker.ts";
import { encodeBase64URL, formatPWAPairURL, generateX25519KeyPair } from "./crypto.ts";
import { MemoryStore } from "./storage.ts";
import { createServe } from "./ui-serve.ts";
import { translator } from "./ui-strings.ts";
import type { ChatMessage, ContactSession, ConversationRecord, MountOptions, ServeStatusView } from "./types.ts";

class FixtureNode extends EventTarget {
  children: FixtureNode[] = []; parent: FixtureNode | null = null;
  attributes: Record<string, string> = {}; dataset: Record<string, string> = {};
  className = ""; hidden = false; disabled = false; checked = false; value = ""; title = ""; href = "";
  id = ""; localName: string; namespaceURI = "http://www.w3.org/1999/xhtml";
  ownerDocument!: Document; style = { height: "", border: "" }; scrollHeight = 32;
  private text = "";
  constructor(tag: string) { super(); this.localName = tag; }
  get textContent(): string { return this.text + this.children.map((child) => child.textContent).join(""); }
  set textContent(value: string) { this.text = value; for (const child of this.children) child.parent = null; this.children = []; }
  get firstChild(): FixtureNode | null { return this.children[0] ?? null; }
  get nextSibling(): FixtureNode | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] ?? null; }
  get parentNode() { return this.parent; }
  get childNodes() { return this.children; }
  get isConnected(): boolean { return this.parent?.isConnected ?? this.localName === "html"; }
  classList = {
    add: (name: string) => { if (!this.className.split(" ").includes(name)) this.className += " " + name; },
    remove: (name: string) => { this.className = this.className.split(" ").filter((value) => value !== name).join(" "); },
    toggle: (name: string, force?: boolean) => { const next = force ?? !this.className.split(" ").includes(name); if (next) this.classList.add(name); else this.classList.remove(name); return next; },
  };
  setAttribute(name: string, value: string) { this.attributes[name] = value; if (name === "class") this.className = value; }
  getAttribute(name: string) { return this.attributes[name] ?? null; }
  removeAttribute(name: string) { delete this.attributes[name]; }
  append(...nodes: FixtureNode[]) { for (const node of nodes) this.insertBefore(node, null); }
  insertBefore(node: FixtureNode, cursor: FixtureNode | null) {
    node.remove(); node.parent = this;
    this.children.splice(cursor ? this.children.indexOf(cursor) : this.children.length, 0, node); return node;
  }
  removeChild(node: FixtureNode) { this.children.splice(this.children.indexOf(node), 1); node.parent = null; return node; }
  remove() { this.parent?.removeChild(this); }
  contains(node: FixtureNode): boolean { return this === node || this.children.some((child) => child.contains(node)); }
  matches(selector: string): boolean {
    if (selector.includes(",")) return selector.split(",").some((part) => this.matches(part.trim()));
    if (selector.includes(":not(:disabled)")) return !this.disabled && this.matches(selector.replace(":not(:disabled)", ""));
    if (selector.startsWith(".")) return this.className.split(" ").includes(selector.slice(1));
    const match = /^([a-z]*)?\[([a-z-]+)(?:=["']?([^"'\]]*)["']?)?\]$/.exec(selector);
    if (match) {
      const [, tag, attr, value] = match;
      const actual = attr === "hidden" ? (this.hidden ? "" : null) : attr!.startsWith("data-") ? this.dataset[attr!.slice(5).replace(/-([a-z])/g, (_, ch: string) => ch.toUpperCase())] : this.getAttribute(attr!);
      return (!tag || this.localName === tag) && actual != null && (value == null || actual === value);
    }
    return this.localName === selector;
  }
  closest(selector: string): FixtureNode | null { return this.matches(selector) ? this : this.parent?.closest(selector) ?? null; }
  querySelectorAll(selector: string): FixtureNode[] { return this.children.flatMap((node) => [...(node.matches(selector) ? [node] : []), ...node.querySelectorAll(selector)]); }
  querySelector(selector: string) { return this.querySelectorAll(selector)[0] ?? null; }
  focus() { (this.ownerDocument as unknown as { activeElement: FixtureNode }).activeElement = this; }
  click() { if (!this.disabled) this.dispatchEvent(new Event("click")); }
}
class MediaFixture extends EventTarget {
  matches: boolean;
  constructor(matches: boolean) { super(); this.matches = matches; }
  change(matches: boolean) { this.matches = matches; this.dispatchEvent(Object.assign(new Event("change"), { matches })); }
}
function documentFixture(wide = false, standalone = false) {
  const media = new MediaFixture(wide); const installed = new MediaFixture(standalone);
  const values = new Map<string, string>(); const copied: string[] = []; const history: string[] = [];
  const root = new FixtureNode("html"); const head = new FixtureNode("head"); const body = new FixtureNode("body"); root.append(head, body);
  const doc = Object.assign(new EventTarget(), {
    documentElement: root, head, body, hidden: false, visibilityState: "visible", activeElement: null as FixtureNode | null,
    createElement(tag: string) { const value = new FixtureNode(tag); value.ownerDocument = doc as unknown as Document; return value; },
    createTextNode(text: string) { const node = new FixtureNode("#text"); node.textContent = text; return node; },
    createElementNS(ns: string, tag: string) { const value = this.createElement(tag); value.namespaceURI = ns; return value; },
    querySelectorAll: (selector: string) => root.querySelectorAll(selector),
    getElementById: (id: string) => all(root).find((node) => node.id === id) ?? null,
    location: { origin: "https://pwa.example", pathname: "/remote/", search: "", hash: "", href: "https://pwa.example/remote/" },
    defaultView: {
      matchMedia: (query: string) => query === "(min-width: 768px)" ? media : installed,
      localStorage: { getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => { values.set(key, value); } },
      navigator: { standalone: false, clipboard: { writeText: async (value: string) => { copied.push(value); } } },
      history: { replaceState: (_state: unknown, _unused: string, url: string) => { history.push(url); doc.location.hash = ""; } },
    },
  });
  root.ownerDocument = head.ownerDocument = body.ownerDocument = doc as unknown as Document;
  return { doc: doc as unknown as Document, raw: doc, media, installed, values, copied, history };
}
function all(root: FixtureNode): FixtureNode[] { return [root, ...root.children.flatMap(all)]; }
function find(root: FixtureNode, selector: string) { const node = root.querySelector(selector); assert.ok(node, selector); return node; }
function labeled(root: FixtureNode, label: string) { const node = all(root).find((n) => n.getAttribute("aria-label") === label || n.textContent === label && n.localName === "button"); assert.ok(node, label); return node; }
function visible(node: FixtureNode): boolean { return !node.hidden && (!node.parent || visible(node.parent)); }
async function drain(broker: RemoteChatBroker) { await broker.ready; await broker.idle(); await new Promise<void>((resolve) => setImmediate(resolve)); }
const contact: ContactSession = { host_id: "pc", session_reply_id: "agent", session_label: "Research", dir_name: "project", branch_name: "develop", harness: "codex", hosted: true, binding_mode: "remote_bound", delivery_mode: "auto-wake", turn_state: "idle", status: "active", updated_at: "" };
const room: ConversationRecord = { conv_id: "room", conv_kind: "dm", room_title: "", members: [{ host_id: "pc", session_reply_id: "agent" }], hop_count: 0, hop_budget: 4, hop_paused: false, muted: false, auto_flush: false, pending_flush_event_ids: [], created_at: "", updated_at: "" };
async function fixture(t: TestContext, mode: "desktop" | "mobile", wide = false, extra: Partial<MountOptions> = {}, rooms = true, standalone = false) {
  const dom = documentFixture(wide, standalone); const store = new MemoryStore();
  await store.putHost({ host_id: "pc", host_name: "Office PC", relay_url: "https://relay.example", is_local: false, status: "paired", last_seq: 0, updated_at: "" });
  await store.putContact(contact); if (rooms) await store.putConversation(room);
  const broker = new RemoteChatBroker({ store }); await broker.ready;
  const element = dom.raw.createElement("main"); dom.raw.body.append(element);
  const view = (mode === "desktop" ? mountDesktopDrawer : mountMobilePwa)(element as unknown as HTMLElement, { broker, locale: "ko", ...extra });
  t.after(() => { view.destroy(); broker.close(); }); await drain(broker);
  return { ...dom, element, view, broker, store };
}
function pairLink() {
  const pk = encodeBase64URL(generateX25519KeyPair().publicKey);
  return formatPWAPairURL("https://pwa.example/remote/", "ws-pair://v1?" + new URLSearchParams({ relay: "https://relay.example", host: "pc", pk, code: "one-time", name: "Office PC" }));
}

test("capabilities remain orthogonal across Desktop Drawer, Tablet PWA and Mobile PWA", async (t) => {
  for (const [mode, wide, layout] of [["desktop", false, "tablet"], ["mobile", true, "tablet"], ["mobile", false, "mobile"]] as const) {
    const f = await fixture(t, mode, wide);
    assert.equal(f.view.mode, mode); assert.equal(f.view.layout, layout);
    assert.equal(f.element.dataset.remoteChatMode, mode); assert.equal(f.element.dataset.remoteChatLayout, layout);
    assert.equal(f.element.dataset.hasClose, String(mode === "desktop"));
    assert.equal(f.element.querySelectorAll(".rc-drawer-close").length, mode === "desktop" ? 1 : 0);
    assert.equal(f.element.querySelectorAll('[data-rc-tab="serve"]').length, mode === "desktop" ? 1 : 0);
    assert.equal(all(f.element).filter((n) => n.className === "rc-rail-btn" && n.title === "테마").length, mode === "mobile" ? 1 : 0);
    assert.equal(all(f.element).filter((n) => n.className === "rc-rail-btn" && n.title === "알림").length, mode === "mobile" ? 1 : 0);
    f.view.setRailDragState({ kind: "session", sessionIds: ["agent"] });
    assert.equal(find(f.element, ".rc-new-room-dropzone").hidden, mode !== "desktop");
    assert.equal(f.element.querySelectorAll(".rc-conv-drop-cue").length, mode === "desktop" ? 1 : 0);
    f.view.openTab("addressbook");
    assert.equal(find(f.element, ".rc-ab-toggle").getAttribute("aria-expanded"), String(layout === "tablet"));
    if (mode === "desktop") { f.view.openTab("serve"); assert.equal(visible(find(f.element, ".rc-drawer-close")), true); assert.equal(find(f.element, ".rc-serve-main").parent, find(f.element, ".rc-shell")); }
  }
  const custom = await fixture(t, "mobile", false, { layout: "tablet", capabilities: { serve: true, railDragDrop: true, closeDrawer: true, themeToggle: false, pushNotifications: false } });
  assert.equal(custom.view.layout, "tablet"); assert.equal(custom.element.dataset.hasClose, "true");
  assert.equal(custom.element.querySelectorAll('[data-rc-tab="serve"]').length, 1);
  custom.media.change(false); assert.equal(custom.view.layout, "tablet");
});

test("live resize preserves active conversation, maps Settings to Chats, and removes the listener", async (t) => {
  const f = await fixture(t, "mobile");
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
  f.view.openTab("settings"); assert.equal(find(f.element, ".rc-mid-title").textContent, "설정");
  f.media.change(true);
  assert.equal(f.view.layout, "tablet"); assert.equal(find(f.element, ".rc-mid-title").textContent, "채팅");
  assert.equal(find(f.element, ".rc-chat-title").textContent, "Research");
  f.media.change(false); assert.equal(find(f.element, ".rc-shell").dataset.pane, "chat");
  labeled(f.element, "← 목록").click(); assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
  f.view.openTab("addressbook");
  f.media.change(true);
  find(f.element, ".rc-ab-session-row").click(); await drain(f.broker);
  assert.equal(find(f.element, ".rc-mid-title").textContent, "주소록");
  assert.equal(find(f.element, ".rc-chat-title").textContent, "Research");
  f.view.destroy(); f.media.change(false); assert.equal(f.view.layout, "tablet");
  assert.equal(f.element.children.length, 0);
});

test("mobile Address Book pushes a chat and empty resize stays on a list", async (t) => {
  const f = await fixture(t, "mobile");
  f.view.openTab("addressbook"); find(f.element, ".rc-ab-toggle").click();
  find(f.element, ".rc-ab-session-row").click(); await drain(f.broker);
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "chat");
  const empty = await fixture(t, "mobile", false, {}, false);
  empty.media.change(true); empty.media.change(false);
  assert.equal(find(empty.element, ".rc-shell").dataset.pane, "list");
  assert.ok(find(empty.element, ".rc-empty-card").textContent.includes("PC 추가"));
  const desktop = await fixture(t, "desktop", true, {}, false);
  assert.ok(find(desktop.element, ".rc-empty-card").textContent.includes("모바일 연결 (Serve)"));
});

test("retention gap follows affected hosts, dismisses current sequence, and returns for a new gap", async (t) => {
  const f = await fixture(t, "mobile", true);
  const gap = find(f.element, ".rc-gap-banner"); assert.equal(gap.hidden, true);
  await f.broker.receive("other", { type: "gap_detected", earliestSeq: 5 }); await drain(f.broker);
  assert.equal(gap.hidden, true);
  await f.broker.receive("pc", { type: "gap_detected", earliestSeq: 10 }); await drain(f.broker);
  assert.equal(gap.hidden, true);
  const host = (await f.store.getHost("pc"))!;
  await f.store.putHost({ ...host, last_seq: 4 }); await f.broker.reloadFromStore();
  await f.broker.receive("pc", { type: "gap_detected", earliestSeq: 5 }); await drain(f.broker);
  assert.equal(gap.hidden, true);
  await f.broker.receive("pc", { type: "gap_detected", earliestSeq: 10 }); await drain(f.broker);
  assert.equal(gap.hidden, false); assert.match(gap.textContent, /보관 기간.*만료/);
  labeled(gap, "이력 누락 배너 닫기").click(); assert.equal(gap.hidden, true);
  await f.broker.receive("pc", { type: "gap_detected", earliestSeq: 20 }); await drain(f.broker);
  assert.equal(gap.hidden, false);
  await f.broker.receive("pc", { v: 1, type: "reply", event_id: "retained", conv_id: room.conv_id,
    session_reply_id: "agent", handle: "", text: "retained suffix", ts: "2026-12-05T00:00:00Z", fromFlush: true, relaySeq: 20 });
  await drain(f.broker);
  assert.equal(gap.hidden, false);
  await f.broker.receive("pc", { type: "flush_complete", headSeq: 20 }); await drain(f.broker);
  assert.equal(gap.hidden, false);
  labeled(gap, "이력 누락 배너 닫기").click(); assert.equal(gap.hidden, true);
});

test("PWA theme restores and persists theme, overrides media meta colors and deduplicates chrome tags", async (t) => {
  const f = await fixture(t, "mobile", true);
  const duplicate = f.raw.createElement("meta"); duplicate.setAttribute("name", "theme-color"); duplicate.setAttribute("media", "(prefers-color-scheme: dark)"); f.raw.head.append(duplicate);
  const utility = all(f.element).find((n) => n.className === "rc-rail-btn" && n.title === "테마")!;
  utility.click(); assert.equal(f.values.get("theme"), "light"); assert.equal(f.raw.documentElement.dataset.theme, "light");
  let metas = f.raw.querySelectorAll('meta[name="theme-color"]');
  assert.equal(metas.length, 1); assert.equal(metas[0]!.getAttribute("content"), "#e7e7e2"); assert.equal(metas[0]!.getAttribute("media"), null);
  utility.click(); assert.equal(f.values.get("theme"), "dark");
  f.media.change(false); f.view.openTab("settings");
  labeled(f.element, "라이트").click(); assert.equal(f.values.get("theme"), "light");
  metas = f.raw.querySelectorAll('meta[name="theme-color"]'); assert.equal(metas[0]!.getAttribute("content"), "#e7e7e2");
});

test("Scan-to-Open confirmation copies captured memory and hides install guidance in standalone", async (t) => {
  const payload = pairLink();
  const f = await fixture(t, "mobile", false, { initialPairPayload: payload });
  const modal = find(f.element, ".rc-modal-card");
  assert.equal(modal.getAttribute("aria-label"), "PC 페어링 확인");
  assert.ok(modal.textContent.includes("Office PC")); assert.ok(modal.textContent.includes("https://relay.example"));
  assert.ok(modal.textContent.includes("iOS"));
  labeled(modal, "설치된 앱용 페어링 링크 복사").click(); await drain(f.broker);
  assert.deepEqual(f.copied, [payload]); assert.equal(f.values.size, 0);
  labeled(modal, "취소").click(); assert.equal(f.element.querySelectorAll(".rc-modal-card").length, 0);
  const installed = await fixture(t, "mobile", false, { initialPairPayload: payload }, true, true);
  assert.equal(installed.element.querySelectorAll(".rc-guidance").length, 0);
  const ios = await fixture(t, "mobile", false);
  ios.raw.defaultView.navigator.standalone = true;
  // Mount again with iOS's navigator.standalone rather than display-mode.
  const iosRoot = ios.raw.createElement("div"); ios.raw.body.append(iosRoot);
  const view = mountMobilePwa(iosRoot as unknown as HTMLElement, { broker: ios.broker, initialPairPayload: payload });
  t.after(() => view.destroy()); assert.equal(iosRoot.querySelectorAll(".rc-guidance").length, 0);
  const malformed = await fixture(t, "mobile", false, { initialPairPayload: "https://bad/#pair=invalid" });
  assert.match(find(malformed.element, ".rc-modal-error").textContent, /페어링 링크가 올바르지/);
  assert.equal(all(malformed.element).some((n) => n.localName === "button" && n.textContent === "승인"), false);
});

test("bootstrap captures and scrubs pair before store access; SW errors never access serviceWorker.ready", async (t) => {
  const dom = documentFixture(); const store = new MemoryStore(); const payload = pairLink();
  dom.raw.location.hash = new URL(payload).hash; dom.raw.location.search = "?focus=latest";
  dom.raw.location.href = payload;
  const listHosts = store.listHosts.bind(store); let storeReads = 0;
  store.listHosts = async () => { storeReads++; assert.equal(dom.raw.location.hash, ""); return listHosts(); };
  const serviceWorker = { addEventListener() {}, removeEventListener() {}, get ready(): Promise<ServiceWorkerRegistration> { throw new Error("ready must not be read"); } };
  const previousNavigator = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: { serviceWorker } });
  t.after(() => { if (previousNavigator) Object.defineProperty(globalThis, "navigator", previousNavigator); else Reflect.deleteProperty(globalThis, "navigator"); });
  Object.assign(dom.raw.defaultView.navigator, { serviceWorker });
  const element = dom.raw.createElement("main"); dom.raw.body.append(element);
  const view = await bootstrapMobileRemoteChat(element as unknown as HTMLElement, { store, locale: "ko", swRegistrationError: "SecurityError" });
  t.after(() => view.destroy()); await drain(view.broker);
  assert.ok(storeReads); assert.deepEqual(dom.history, ["/remote/?focus=latest"]);
  labeled(element, "설치된 앱용 페어링 링크 복사").click(); await drain(view.broker);
  assert.deepEqual(dom.copied, [payload]); assert.equal(dom.values.size, 0);
  labeled(element, "취소").click(); view.openTab("settings");
  assert.match(find(element, ".rc-sw-notice").textContent, /오프라인 캐시와 Web Push/);
  assert.equal(labeled(find(element, ".rc-settings"), "알림").disabled, true);
  assert.equal(find(element, ".rc-mid-title").textContent, "설정");
});

test("Tablet PWA SW notice is non-blocking", async (t) => {
  const f = await fixture(t, "mobile", true, { initialPairPayload: pairLink(), swRegistrationError: "Registration denied" });
  assert.ok(find(f.element, ".rc-tablet-sw-notice"));
  labeled(f.element, "취소").click();
  f.view.openTab("addressbook"); assert.equal(find(f.element, ".rc-mid-title").textContent, "주소록");
  const warning = all(f.element).find((n) => n.className === "rc-rail-btn" && n.title === "Service Worker 알림")!;
  warning.click(); assert.match(find(f.element, ".rc-modal-card").textContent, /오프라인 캐시/);
});

test("all new UI strings have non-Hangul English fallback", async () => {
  const { readFile } = await import("node:fs/promises");
  const files = ["ui-chat.ts", "ui-directory.ts", "ui-modals.ts", "ui-shell.ts", "ui-serve.ts"];
  const translate = translator({ locale: "fr" });
  for (const file of files) {
    const source = await readFile(new URL(file, import.meta.url), "utf8");
    for (const match of source.matchAll(/"([^"\n]*[가-힣][^"\n]*)"/g)) {
      assert.doesNotMatch(translate(match[1]!), /[가-힣]/, file + ": " + match[1]);
    }
  }
});


test("Serve PWA host override validates inline and Apply / Reset preserve relay configuration", async (t) => {
  const f = await fixture(t, "mobile", true, {}, false);
  let status: ServeStatusView = { transport_kind: "cf_oauth", host_id: "pc", host_name: "Office PC", relay_url: "https://relay.example", has_host_token: true, connection_state: "connected", last_error: "", paired_count: 0, pwa_origin: "https://custom.example/app/", pwa_origin_override: "https://custom.example/app/" };
  const updates: string[] = []; let connects = 0;
  f.broker.connect = async () => { connects++; };
  const api = {
    serveStatus: async () => status,
    cfDeployStatus: async () => ({ job_id: "", state: "idle", step: "" }),
    listDevices: async () => ({ devices: [] }), listSessions: async () => ({ entries: [] }),
    updatePWAOrigin: async (value: string) => {
      updates.push(value);
      if (value.includes("denied")) throw new Error("Origin update denied");
      status = { ...status, pwa_origin: value || "https://kang-sw.github.io/werkschaft/remote/", pwa_origin_override: value };
      return status;
    },
  };
  const tasks: Promise<unknown>[] = [];
  const options = { broker: f.broker, capabilities: { pwaOriginOverride: true }, localAdapter: { hostId: "pc", api } } as unknown as MountOptions;
  const serve = createServe(f.element as unknown as HTMLElement, options, translator({ locale: "ko" }), (task) => { tasks.push(task()); }, () => {});
  t.after(() => serve.destroy());
  f.element.append(serve.element as unknown as FixtureNode, serve.sidebarElement as unknown as FixtureNode);
  const main = serve.element as unknown as FixtureNode;
  await serve.refresh();
  const input = find(main, ".rc-pwa-origin-input");
  assert.equal(input.value, "https://custom.example/app/");
  assert.equal(input.getAttribute("aria-label"), "PWA Host URL");
  input.value = "https://next.example/remote";
  labeled(main, "적용").click(); await Promise.all(tasks.splice(0));
  assert.deepEqual(updates, ["https://next.example/remote/"]);
  assert.equal(input.value, "https://next.example/remote/");
  assert.match(find(main, ".rc-pwa-effective").textContent, /next.example/);
  for (const invalid of ["http://localhost/remote", "https://example.com/?query=1", "https://example.com/#pair=x", "https://user:pass@example.com/"]) {
    input.value = invalid; labeled(main, "적용").click(); await Promise.all(tasks.splice(0));
    assert.match(find(main, ".rc-pwa-error").textContent, /HTTPS URL/);
  }
  assert.equal(updates.length, 1);
  input.value = "https://denied.example/";
  labeled(main, "적용").click(); await Promise.all(tasks.splice(0));
  assert.equal(find(main, ".rc-pwa-error").textContent, "Origin update denied");
  labeled(main, "기본값 복원").click(); await Promise.all(tasks.splice(0));
  assert.equal(updates.at(-1), ""); assert.equal(input.value, "");
  assert.equal(find(main, ".rc-pwa-error").textContent, "");
  assert.match(find(main, ".rc-pwa-effective").textContent, /kang-sw.github.io/);
  assert.equal(status.connection_state, "connected"); assert.equal(status.relay_url, "https://relay.example"); assert.equal(connects, 0);
  assert.equal(main.querySelectorAll("a")[0]!.textContent, "로그인 페이지 열기");
});

test("theme restores from storage on mount without changing Desktop's inherited theme", async (t) => {
  const dom = documentFixture(true); dom.values.set("theme", "light"); dom.raw.documentElement.dataset.theme = "dark";
  const store = new MemoryStore(); const broker = new RemoteChatBroker({ store }); await broker.ready;
  const root = dom.raw.createElement("main"); dom.raw.body.append(root);
  const view = mountMobilePwa(root as unknown as HTMLElement, { broker }); t.after(() => { view.destroy(); broker.close(); });
  assert.equal(dom.raw.documentElement.dataset.theme, "light"); assert.equal(dom.values.get("theme"), "light");
  view.destroy();
  dom.values.set("theme", "dark"); dom.raw.documentElement.dataset.theme = "light";
  const desktop = mountDesktopDrawer(root as unknown as HTMLElement, { broker, capabilities: { serve: false } });
  t.after(() => desktop.destroy());
  assert.equal(dom.raw.documentElement.dataset.theme, "light"); assert.equal(dom.values.get("theme"), "dark");
});

test("scrubbed fallback payload survives direct bootstrap retry and explicit payload takes precedence", async (t) => {
  const dom = documentFixture(true); const store = new MemoryStore(); const payload = pairLink();
  dom.raw.location.hash = new URL(payload).hash;
  const root = dom.raw.createElement("main"); dom.raw.body.append(root);
  const listHosts = store.listHosts.bind(store); let fail = true;
  store.listHosts = async () => { if (fail) throw new Error("storage temporarily unavailable"); return listHosts(); };
  await assert.rejects(bootstrapMobileRemoteChat(root as unknown as HTMLElement, { store }), /storage temporarily/);
  assert.equal(dom.raw.location.hash, ""); assert.equal(dom.history.length, 1);
  fail = false;
  const view = await bootstrapMobileRemoteChat(root as unknown as HTMLElement, { store, locale: "ko", swRegistrationError: "disabled" });
  assert.ok(find(root, ".rc-modal-card").textContent.includes("Office PC")); view.destroy();
  const explicit = pairLink(); dom.raw.location.hash = "#pair=left-alone";
  const next = await bootstrapMobileRemoteChat(root as unknown as HTMLElement, { store, locale: "ko", initialPairPayload: explicit, swRegistrationError: "disabled" });
  t.after(() => next.destroy()); assert.equal(dom.history.length, 1);
  labeled(root, "설치된 앱용 페어링 링크 복사").click(); await drain(next.broker);
  assert.deepEqual(dom.copied, [explicit]);
});

test("mobile chat options expose hold and forwarding; clear and delete require a completed hold", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let now = 0; t.mock.method(performance, "now", () => now);
  const f = await fixture(t, "mobile");
  await f.store.putMessage({ event_id: "message", conv_id: "room", role: "human", text: "Keep until confirmed", ts: "", updated_at: "", receipts: [] });
  await f.broker.reloadFromStore(); await drain(f.broker);
  f.view.focusLatestUnread(); labeled(f.element, "대화 옵션").click();
  let dialog = find(f.element, ".rc-modal-card");
  assert.ok(labeled(dialog, "+ 멤버 추가")); assert.equal(labeled(dialog, "전달하기").disabled, true);
  const mute = labeled(dialog, "음소거");
  mute.click(); await drain(f.broker);
  assert.equal(f.broker.getConversation("room")?.muted, true);
  assert.equal(mute.getAttribute("aria-pressed"), "true");
  labeled(dialog, "음소거 해제").click(); await drain(f.broker);
  assert.equal(f.broker.getConversation("room")?.muted, false);
  assert.equal(mute.getAttribute("aria-pressed"), "false");
  const clear = labeled(dialog, "길게 눌러 대화 비우기 (1.5s)");
  clear.click(); await drain(f.broker); assert.equal((await f.store.listMessages("room")).length, 1);
  clear.dispatchEvent(Object.assign(new Event("keydown"), { key: "Enter", repeat: false }));
  now = 1500; t.mock.timers.tick(1500); await drain(f.broker);
  assert.equal((await f.store.listMessages("room")).length, 0); assert.ok(f.broker.getConversation("room"));
  labeled(f.element, "대화 옵션").click(); dialog = find(f.element, ".rc-modal-card");
  const remove = labeled(dialog, "길게 눌러 채팅방 삭제 (1.5s)");
  remove.dispatchEvent(Object.assign(new Event("keydown"), { key: "Enter", repeat: false }));
  now = 3000; t.mock.timers.tick(1500); await drain(f.broker);
  assert.equal(f.broker.getConversation("room"), undefined);
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
});

test("Markdown uses inert DOM for HTML, schemes and fences while rendering supported formatting", () => {
  const f = documentFixture(false);
  const source = "**bold** *italic* "+String.fromCharCode(96)+"inline"+String.fromCharCode(96)+"\n- one\n- two\n1. numbered\n\n[ok](https://example.com) [bad](javascript:alert(1)) [data](data:text/html,x) [vb](vbscript:x)\n<script>x</script><img onerror=x><svg onload=x><ws:view>\n"+String.fromCharCode(96).repeat(3)+"\n<img onerror=x> **literal**\n"+String.fromCharCode(96).repeat(3);
  const node = markdown(f.doc, source) as unknown as FixtureNode;
  assert.equal(node.querySelectorAll("strong").length, 1);
  assert.equal(node.querySelectorAll("em").length, 1);
  assert.equal(node.querySelectorAll("ul").length, 1);
  assert.equal(node.querySelectorAll("ol").length, 1);
  assert.equal(node.querySelectorAll("a").length, 1);
  assert.equal(node.querySelectorAll("script,img,svg,ws:view").length, 0);
  assert.match(node.textContent, /javascript:alert/);
  assert.match(node.querySelector("pre")!.textContent, /<img onerror=x> \*\*literal\*\*/);
});

test("busy contact toggles accessible working status", async (t) => {
  const f = await fixture(t, "mobile", true);
  const working = find(f.element, ".rc-working");
  assert.equal(working.hidden, true);
  await f.broker.receive("pc", { v: 1, type: "turn_status", event_id: crypto.randomUUID(), conv_id: room.conv_id, session_reply_id: contact.session_reply_id, status: "turn_busy", ts: "1" });
  await drain(f.broker);
  assert.equal(working.hidden, false);
  assert.equal(working.getAttribute("role"), "status");
  assert.equal(working.getAttribute("aria-live"), "polite");
  await f.broker.receive("pc", { v: 1, type: "turn_status", event_id: crypto.randomUUID(), conv_id: room.conv_id, session_reply_id: contact.session_reply_id, status: "turn_idle", ts: "2" });
  await drain(f.broker); assert.equal(working.hidden, true);
});

test("timeline preserves readers away from bottom and explicitly scrolls after send", () => {
  const f = documentFixture(false);
  const frames: FrameRequestCallback[] = [];
  Object.assign(f.raw.defaultView, { requestAnimationFrame(cb: FrameRequestCallback) { frames.push(cb); return frames.length; }, cancelAnimationFrame() {} });
  const timeline = createTimeline(f.doc, translator({ locale: "en" }));
  const node = timeline.element;
  Object.assign(node, { scrollHeight: 1000, clientHeight: 200, scrollTop: 0 });
  timeline.update([], room, { contacts: [], hosts: [] }); frames.shift()!(0);
  node.scrollTop = 100;
  timeline.update([], room, { contacts: [], hosts: [] }); assert.equal(frames.length, 0);
  assert.equal(node.scrollTop, 100);
  timeline.scrollToBottom(); frames.shift()!(0); assert.equal(node.scrollTop, 1000);
  node.scrollTop = 100;
  timeline.update([], { ...room, conv_id: "other-room" }, { contacts: [], hosts: [] }); frames.shift()!(0);
  assert.equal(node.scrollTop, 1000);
  timeline.destroy();
});

test("mobile viewport coalesces events, preserves bottom, navigates Back and tears listeners down", async (t) => {
  const f = await fixture(t, "mobile");
  f.view.destroy();
  await f.store.putMessage(chatRecord("viewport-history", "**stored message**"));
  const events = new Map<string, EventListener>();
  const vpEvents = new Map<string, EventListener>();
  const frames = new Map<number, FrameRequestCallback>(); let seq = 0;
  let state: unknown = null, pushes = 0, replaces = 0, backs = 0;
  const viewport = { offsetTop: 32, offsetLeft: 4, width: 390, height: 400,
    addEventListener(name: string, cb: EventListener) { vpEvents.set(name, cb); },
    removeEventListener(name: string) { vpEvents.delete(name); } };
  Object.assign(f.raw.defaultView, { visualViewport: viewport,
    addEventListener(name: string, cb: EventListener) { events.set(name, cb); },
    removeEventListener(name: string) { events.delete(name); },
    requestAnimationFrame(cb: FrameRequestCallback) { frames.set(++seq, cb); return seq; },
    cancelAnimationFrame(id: number) { frames.delete(id); },
    history: { get state() { return state; }, pushState(value: unknown) { pushes++; state = value; },
      replaceState(value: unknown) { replaces++; state = value; },
      back() { backs++; state = null; events.get("popstate")!({ state } as PopStateEvent); } },
  });
  const view = mountMobilePwa(f.element as unknown as HTMLElement, { broker: f.broker });
  t.after(() => view.destroy());
  view.focusLatestUnread();
  await drain(f.broker);
  pushes = replaces = 0; state = null;
  const messages = find(f.element, ".rc-messages");
  Object.assign(messages, { scrollHeight: 1000, clientHeight: 200, scrollTop: 800 });
  assert.equal(messages.children.length, 1);
  vpEvents.get("resize")!(new Event("resize")); vpEvents.get("scroll")!(new Event("scroll"));
  const flush = () => { for (const [id, cb] of [...frames]) { frames.delete(id); cb(0); } };
  flush(); flush();
  assert.equal((f.element.style as unknown as CSSStyleDeclaration).top, "32px");
  assert.equal((f.element.style as unknown as CSSStyleDeclaration).height, "400px");
  assert.equal((messages as unknown as HTMLElement).scrollTop, 1000);
  Object.assign(messages, { scrollTop: 100 });
  viewport.height = 300;
  vpEvents.get("resize")!(new Event("resize")); flush(); flush();
  assert.equal((messages as unknown as HTMLElement).scrollTop, 100);
  Object.assign(messages, { scrollTop: 800 });
  viewport.height = 250;
  vpEvents.get("resize")!(new Event("resize")); flush(); flush();
  assert.equal((messages as unknown as HTMLElement).scrollTop, 1000);
  view.focusLatestUnread(); assert.equal(pushes, 1);
  view.focusLatestUnread(); assert.equal(replaces, 1);
  find(f.element, ".rc-mobile-back").click(); assert.equal(backs, 1);
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
  view.focusLatestUnread();
  events.get("popstate")!({ state: null } as PopStateEvent);
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
  view.destroy(); assert.equal(events.size, 0); assert.equal(vpEvents.size, 0); assert.equal(frames.size, 0);
});

function chatRecord(id: string, text = "message"): ChatMessage {
  return { event_id: id, conv_id: room.conv_id, role: "human", text, receipts: [], ts: "2026-01-01", updated_at: id };
}
function controlledFrames(f: ReturnType<typeof documentFixture>) {
  const frames = new Map<number, FrameRequestCallback>(); let seq = 0;
  Object.assign(f.raw.defaultView, {
    requestAnimationFrame(cb: FrameRequestCallback) { frames.set(++seq, cb); return seq; },
    cancelAnimationFrame(id: number) { frames.delete(id); },
  });
  return () => { for (const [id, cb] of [...frames]) { frames.delete(id); cb(0); } };
}

test("single-line lists render through the timeline", () => {
  const f = documentFixture(false);
  const timeline = createTimeline(f.doc, translator({ locale: "en" }));
  timeline.update([chatRecord("bullet", "- one"), chatRecord("number", "1. numbered")], room, { contacts: [], hosts: [] });
  const node = timeline.element as unknown as FixtureNode;
  assert.equal(node.querySelectorAll("ul").length, 1);
  assert.equal(node.querySelectorAll("ol").length, 1);
  assert.equal(node.querySelectorAll("li").length, 2);
  timeline.destroy();
});

test("throwing history getter preserves mount and direct Back navigation", async (t) => {
  const f = await fixture(t, "mobile");
  f.view.destroy();
  Object.defineProperty(f.raw.defaultView, "history", { configurable: true, get() { throw new DOMException("Denied", "SecurityError"); } });
  const view = mountMobilePwa(f.element as unknown as HTMLElement, { broker: f.broker });
  t.after(() => view.destroy()); await drain(f.broker);
  view.focusLatestUnread();
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "chat");
  find(f.element, ".rc-mobile-back").click();
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
});

test("nonempty timeline scrolls on entry, incoming near bottom, room switch and local Send", async () => {
  const f = documentFixture(false), flush = controlledFrames(f);
  const records = [chatRecord("1", "**first**")];
  const data = { contacts: [contact], hosts: [] };
  let sent = 0, task: Promise<unknown> | undefined;
  const broker = { async sendHumanMessage(_id: string, text: string) {
    sent++; records.push(chatRecord(String(sent + 10), text)); chat.update(view, records, data);
  } } as unknown as RemoteChatBroker;
  const view = { ...room, read_only: false, section: "active" as const };
  const chat = createChat(f.doc, broker, translator({ locale: "en" }), {
    back() {}, add() {}, run(fn) { task = fn(); },
  });
  const node = (chat.element as unknown as FixtureNode).querySelector(".rc-messages")!;
  Object.defineProperty(node, "scrollHeight", { configurable: true, get() { return 1000 + node.children.length * 100; } });
  Object.assign(node, { clientHeight: 200, scrollTop: 0 });
  chat.update(view, records, data); flush();
  assert.equal((node as unknown as HTMLElement).scrollTop, 1100);
  Object.assign(node, { scrollTop: 900 });
  records.push(chatRecord("2", "**second**")); chat.update(view, records, data); flush();
  assert.equal((node as unknown as HTMLElement).scrollTop, 1200);
  Object.assign(node, { scrollTop: 100 });
  records.push(chatRecord("3")); chat.update(view, records, data); flush();
  assert.equal((node as unknown as HTMLElement).scrollTop, 100);
  chat.input.value = "local message";
  node.parent!.querySelector(".rc-send-btn")!.click();
  await task; flush();
  assert.equal(sent, 1); assert.equal((node as unknown as HTMLElement).scrollTop, 1400);
  Object.assign(node, { scrollTop: 100 });
  chat.update({ ...view, conv_id: "second-room" }, [chatRecord("other")], data); flush();
  assert.equal((node as unknown as HTMLElement).scrollTop, 1100);
  chat.destroy();
});

test("nonempty initial history hydration schedules a bottom scroll", async (t) => {
  const f = await fixture(t, "mobile", true); f.view.destroy();
  await f.store.putMessage(chatRecord("history", "**stored**"));
  const flush = controlledFrames(f);
  const view = mountMobilePwa(f.element as unknown as HTMLElement, { broker: f.broker });
  t.after(() => view.destroy());
  const node = find(f.element, ".rc-messages");
  Object.defineProperty(node, "scrollHeight", { configurable: true, get() { return node.children.length * 1000; } });
  Object.assign(node, { clientHeight: 200, scrollTop: 0 });
  await drain(f.broker); flush();
  assert.equal(node.children.length, 1);
  assert.equal((node as unknown as HTMLElement).scrollTop, 1000);
});

for (const mode of ["mobile", "desktop"] as const) test(mode + " chat integrates status and reconnect", async (t) => {
  const f = await fixture(t, mode, false, {}, true, true);
  let calls = 0;
  const adapter = { connectionState: "connected", reconnectNow() { calls++; } };
  f.broker.getAdapter = () => adapter as unknown as import("./adapters.ts").HostAdapter;
  f.view.focusLatestUnread();
  const header = find(f.element, ".rc-chat-header");
  assert.equal(all(header).some((n) => n.className === "rc-row"), false);
  const dot = find(find(header, ".rc-chat-hd-row"), ".rc-connection-dot");
  const reconnect = labeled(find(header, ".rc-chat-hd-actions"), "재연결");
  assert.equal(reconnect.hidden, false);
  assert.equal(reconnect.title, "재연결");
  reconnect.click(); assert.equal(calls, 1);
  for (const [state, label] of [["connected", "연결됨"], ["connecting", "재연결 중"], ["reconnecting", "재연결 중"], ["disconnected", "연결 끊김"]]) {
    adapter.connectionState = state!; f.view.focusLatestUnread();
    assert.equal(dot.hidden, false);
    assert.equal(dot.dataset.state, state === "connecting" ? "reconnecting" : state);
    assert.equal(dot.getAttribute("role"), "status");
    assert.equal(dot.getAttribute("aria-label"), label);
    assert.equal(dot.title, label);
  }
  labeled(header, "대화 옵션").click();
  labeled(find(f.element, ".rc-modal-card"), "재연결").click();
  assert.equal(calls, 2);
  assert.equal(all(f.element).some((n) => n.className === "rc-modal-card"), false);
  f.broker.listHosts = () => [{host_id: "pc", status: "revoked"} as import("./types.ts").HostRecord];
  f.view.focusLatestUnread();
  assert.equal(dot.hidden, true); assert.equal(reconnect.hidden, true);
  reconnect.click(); assert.equal(calls, 2);
  labeled(header, "대화 옵션").click();
  assert.equal(all(find(f.element, ".rc-modal-card")).some((n) => n.textContent === "재연결"), false);
});
