import assert from "node:assert/strict";
import type { TestContext } from "node:test";
import { mountDesktopDrawer, mountMobilePwa } from "../remote-chat.ts";
import { RemoteChatBroker } from "./broker.ts";
import { MemoryStore } from "./storage.ts";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import type { ContactSession, ConversationRecord, MountOptions } from "./types.ts";

export class FixtureNode extends EventTarget {
  children: FixtureNode[] = []; parent: FixtureNode | null = null;
  attributes: Record<string, string> = {}; dataset: Record<string, string> = {};
  className = ""; hidden = false; disabled = false; checked = false; value = ""; title = ""; href = "";
  id = ""; localName: string; namespaceURI = "http://www.w3.org/1999/xhtml";
  ownerDocument!: Document; style = { height: "", border: "", setProperty(name: string, value: string) { Object.assign(this, { [name]: value }); }, removeProperty(name: string) { Object.assign(this, { [name]: "" }); return ""; } }; scrollHeight = 32;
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
  appendChild(node: FixtureNode) { return this.insertBefore(node, null); }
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
export function documentFixture(wide = false, standalone = false) {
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
    defaultView: Object.assign(new EventTarget(), {
      indexedDB: indexedDBFixture().factory,
      matchMedia: (query: string) => query === "(min-width: 768px)" ? media : installed,
      localStorage: { getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => { values.set(key, value); } },
      navigator: { standalone: false, clipboard: { writeText: async (value: string) => { copied.push(value); } } },
      history: { replaceState: (_state: unknown, _unused: string, url: string) => { history.push(url); doc.location.hash = ""; } },
    }),
  });
  root.ownerDocument = head.ownerDocument = body.ownerDocument = doc as unknown as Document;
  return { doc: doc as unknown as Document, raw: doc, media, installed, values, copied, history };
}
export function all(root: FixtureNode): FixtureNode[] { return [root, ...root.children.flatMap(all)]; }
export function find(root: FixtureNode, selector: string) { const node = root.querySelector(selector); assert.ok(node, selector); return node; }
export function labeled(root: FixtureNode, label: string) { const node = all(root).find((n) => n.getAttribute("aria-label") === label || n.textContent === label && n.localName === "button"); assert.ok(node, label); return node; }
export function visible(node: FixtureNode): boolean { return !node.hidden && (!node.parent || visible(node.parent)); }
export async function drain(broker: RemoteChatBroker) { await broker.ready; await broker.idle(); await new Promise<void>((resolve) => setImmediate(resolve)); }
export const contact: ContactSession = { host_id: "pc", session_reply_id: "agent", session_label: "Research", dir_name: "project", branch_name: "develop", harness: "codex", hosted: true, binding_mode: "remote_bound", delivery_mode: "auto-wake", turn_state: "idle", status: "active", updated_at: "" };
export const room: ConversationRecord = { conv_id: "room", conv_kind: "dm", room_title: "", members: [{ host_id: "pc", session_reply_id: "agent" }], hop_count: 0, hop_budget: 4, hop_paused: false, muted: false, auto_flush: false, pending_flush_event_ids: [], created_at: "", updated_at: "" };
export async function fixture(t: TestContext, mode: "desktop" | "mobile", wide = false, extra: Partial<MountOptions> = {}, rooms = true, standalone = false) {
  const dom = documentFixture(wide, standalone); const store = new MemoryStore();
  await store.putHost({ host_id: "pc", host_name: "Office PC", relay_url: "https://relay.example", is_local: false, status: "paired", last_seq: 0, updated_at: "" });
  await store.putContact(contact); if (rooms) await store.putConversation(room);
  const broker = new RemoteChatBroker({ store }); await broker.ready;
  const element = dom.raw.createElement("main"); dom.raw.body.append(element);
  const view = (mode === "desktop" ? mountDesktopDrawer : mountMobilePwa)(element as unknown as HTMLElement, { broker, locale: "ko", ...extra });
  t.after(() => { view.destroy(); broker.close(); }); await drain(broker);
  return { ...dom, element, view, broker, store };
}
