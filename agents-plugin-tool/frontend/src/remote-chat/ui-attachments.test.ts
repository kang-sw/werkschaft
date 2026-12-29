import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { waitUntil } from "../../../internal/wstestutil/js/testwait.mjs";
import { AttachmentViewer } from "./attachments-viewer.ts";
import { blob, host } from "./attachments-fixture.test.ts";
import type { RemoteChatBroker } from "./broker.ts";
import type { AttachmentDescriptor, ChatMessage, MountOptions } from "./types.ts";
import { createAttachmentCards } from "./ui-attachments.ts";
import { createAttachmentUI } from "./ui-attachments-mount.ts";
import { FixtureNode, documentFixture, find, labeled } from "./ui-fixture.test.ts";
import { createLightbox } from "./ui-lightbox.ts";
import { createModals } from "./ui-modals.ts";
import { attachmentStrings } from "./ui-strings-attachments.ts";
import { translator } from "./ui-strings.ts";

const png = Uint8Array.from([137, 80, 78, 71, 13, 10, 26, 10]);
const thumb = btoa(String.fromCharCode(255, 216, 255, 192, 0, 8, 8, 0, 16, 0, 16, 3));

async function until(check: () => boolean, label: string) {
  await waitUntil(label, check);
}
function urls(t: TestContext) {
  const created: string[] = [], revoked: string[] = [];
  t.mock.method(URL, "createObjectURL", () => { const url = "blob:test-" + (created.length + 1); created.push(url); return url; });
  t.mock.method(URL, "revokeObjectURL", (url: string) => { revoked.push(url); });
  return { created, revoked };
}
function server() {
  const files = new Map<string, Uint8Array | number>(); let fetches = 0;
  const fetch = async (url: string | URL | Request) => {
    fetches++; const value = files.get(String(url).split("/").at(-1)!);
    return typeof value === "number" || !value ? new Response(null, { status: typeof value === "number" ? value : 404 }) : new Response(new Uint8Array(value));
  };
  return { files, fetch: fetch as typeof globalThis.fetch, get fetches() { return fetches; } };
}
const src = (node: FixtureNode) => (node as unknown as HTMLImageElement).src;
const message = (attachments: AttachmentDescriptor[]) => ({ event_id: "m", host_id: "host_one", attachments }) as unknown as ChatMessage;

function intersections() {
  const observed = new Set<FixtureNode>();
  const instances: Observer[] = [];
  class Observer {
    callback: IntersectionObserverCallback;
    options: IntersectionObserverInit;
    disconnected = false;
    constructor(callback: IntersectionObserverCallback, options: IntersectionObserverInit) {
      this.callback = callback; this.options = options; instances.push(this);
    }
    observe(node: FixtureNode) { observed.add(node); }
    unobserve(node: FixtureNode) { observed.delete(node); }
    disconnect() { observed.clear(); this.disconnected = true; }
    // Deliver even after unobserve to exercise callbacks queued before removal.
    emit(target: FixtureNode, isIntersecting: boolean, height = 160) {
      this.callback([{ target, isIntersecting, boundingClientRect: { height } } as unknown as IntersectionObserverEntry],
        this as unknown as IntersectionObserver);
    }
  }
  return { Observer, instances, observed };
}

async function setup(t: TestContext, options: {
  io?: ReturnType<typeof intersections>; mode?: "desktop" | "mobile"; fetch?: typeof globalThis.fetch;
  maxCount?: number; maxBytes?: number;
} = {}) {
  const f = documentFixture(); const tr = translator({ locale: "ko" }); const net = server(); const { created, revoked } = urls(t);
  if (options.io) Object.assign(f.raw.defaultView, { IntersectionObserver: options.io.Observer });
  const viewer = new AttachmentViewer({ host: (id) => host({ host_id: id }), fetch: options.fetch ?? net.fetch,
    maxCount: options.maxCount, maxBytes: options.maxBytes });
  const root = f.raw.createElement("div"); f.raw.body.append(root);
  const mode = options.mode ?? "desktop";
  root.className = "rc-root"; root.dataset.mode = mode;
  const modals = createModals(root as unknown as HTMLElement, {} as MountOptions, mode, tr, () => {});
  const lightbox = createLightbox(f.doc, tr, viewer, modals);
  const cards = createAttachmentCards(f.doc, tr, viewer, (d, source) => lightbox.open(d, source));
  const timeline = f.raw.createElement("div"); root.append(timeline);
  t.after(() => { lightbox.close(); cards.destroy(); viewer.destroy(); });
  async function add(bytes: Uint8Array<ArrayBuffer>, patch: Partial<AttachmentDescriptor> = {}, served: Uint8Array | number | undefined = undefined) {
    const value = await blob(bytes, patch); net.files.set(value.descriptor.blob_id, served ?? value.sealed); return value;
  }
  function row(list: AttachmentDescriptor[], node = f.raw.createElement("article")) {
    if (!node.parent) timeline.append(node);
    cards.render(node as unknown as HTMLElement, message(list)); return node;
  }
  const card = (node: FixtureNode) => find(node, ".rc-att-card");
  return { f, root, timeline, net, viewer, lightbox, cards, created, revoked, add, row, card };
}

function downloads(t: TestContext, s: Awaited<ReturnType<typeof setup>>) {
  const saves: { link: FixtureNode; url: string; name: string; rel: string; connected: boolean; revoked: boolean }[] = [];
  const events: string[] = [], leases: ReturnType<AttachmentViewer["resolve"]>[] = [];
  const create = s.f.raw.createElement.bind(s.f.raw), resolve = s.viewer.resolve.bind(s.viewer);
  t.mock.method(s.f.raw, "createElement", (tag: string) => {
    const node = create(tag);
    if (tag === "a") node.addEventListener("click", () => {
      const link = node as unknown as HTMLAnchorElement;
      events.push("save");
      saves.push({ link: node, url: link.href, name: link.download, rel: link.rel,
        connected: node.isConnected, revoked: s.revoked.includes(link.href) });
    });
    return node;
  });
  t.mock.method(s.viewer, "resolve", (...args: Parameters<AttachmentViewer["resolve"]>) => {
    const lease = resolve(...args), release = lease.release.bind(lease);
    leases.push(lease);
    t.mock.method(lease, "release", () => { events.push("release"); release(); });
    return lease;
  });
  return { saves, events, leases };
}

test("without IntersectionObserver an image loads eagerly from a blurred thumbnail into the lease URL", async (t) => {
  const s = await setup(t);
  const image = await s.add(png, { kind: "image", mime: "image/png", name: "shot.png", thumb_b64: thumb });
  const node = s.row([image.descriptor]); const card = s.card(node);
  assert.equal(card.dataset.kind, "image"); assert.equal(card.dataset.state, "loading");
  assert.equal(src(find(card, ".rc-att-placeholder").querySelector("img")!), "data:image/jpeg;base64," + thumb);
  await until(() => card.dataset.state === "image", "image resolves");
  const img = find(find(card, ".rc-att-image"), "img");
  assert.equal(src(img), s.created[0]);
  assert.equal((img as unknown as HTMLImageElement).alt, "shot.png");
  assert.match(find(card, ".rc-att-meta").textContent, /8 B · image\/png/);
});

test("the timeline margin gates images, restores thumbnail height and releases the URL on exit", async (t) => {
  const io = intersections(), s = await setup(t, { io });
  const { descriptor } = await s.add(png, { kind: "image", mime: "image/png", thumb_b64: thumb });
  const file = await s.add(new TextEncoder().encode("report"));
  const resolve = t.mock.method(s.viewer, "resolve");
  // Keyed reconciliation renders before insertion, then sweeps the attached rows.
  const row = s.f.raw.createElement("article");
  s.cards.render(row as unknown as HTMLElement, message([descriptor, file.descriptor]));
  s.timeline.append(row); s.cards.sweep(s.timeline as unknown as Node);
  const card = s.card(row), observer = io.instances[0]!;
  assert.equal(observer.options.root, s.timeline);
  assert.match(observer.options.rootMargin!, /^[1-9]\d*px/);
  assert.deepEqual([...io.observed], [card], "files are never observed");
  observer.emit(card, false);
  assert.equal(resolve.mock.callCount(), 0);
  assert.equal(card.dataset.state, "idle");
  assert.equal(src(find(card, "img")), "data:image/jpeg;base64," + thumb);
  observer.emit(card, true); observer.emit(card, true);
  assert.equal(resolve.mock.callCount(), 1);
  await waitUntil("near image loads", () => card.dataset.state === "image");
  assert.equal(s.net.fetches, 1);
  observer.emit(card, false, 212.5);
  assert.equal(card.dataset.state, "idle"); assert.equal(card.style.height, "212.5px");
  assert.equal(src(find(find(card, ".rc-att-placeholder"), "img")), "data:image/jpeg;base64," + thumb);
  observer.emit(card, true);
  assert.equal(resolve.mock.callCount(), 2);
  const cached = find(card, "img");
  assert.equal(src(cached), s.created[0], "re-entry reuses the cached URL");
  assert.equal(s.net.fetches, 1);
  assert.equal(card.style.height, "212.5px");
  observer.emit(card, false, 212.5);
  cached.dispatchEvent(new Event("load"));
  assert.equal(card.style.height, "212.5px", "a late decode cannot collapse the thumbnail");
  s.viewer.purgeHostMemory("host_one");
  assert.deepEqual(s.revoked, [s.created[0]], "no card lease survived either exit");
  observer.emit(card, true);
  assert.equal(card.style.height, "212.5px", "loading after eviction keeps the reading anchor");
  await waitUntil("image resolves again after eviction", () => card.dataset.state === "image");
  assert.equal(src(find(card, "img")), s.created[1]); assert.equal(s.net.fetches, 2);
  find(card, "img").dispatchEvent(new Event("load"));
  assert.equal(card.style.height, "", "decoded image returns to natural sizing");
});

test("exiting during fetch aborts the request and late completion cannot replace a new lease", async (t) => {
  const io = intersections();
  const { descriptor, sealed } = await blob(png, { kind: "image", mime: "image/png" });
  let first: AbortSignal | undefined, finish!: (response: Response) => void;
  const pending = new Promise<Response>(resolve => { finish = resolve; });
  const s = await setup(t, { io, fetch: async (_, init) => {
    if (first) return new Response(new Uint8Array(sealed));
    first = init!.signal!; return pending;
  } });
  const card = s.card(s.row([descriptor])), observer = io.instances[0]!;
  observer.emit(card, true);
  await waitUntil("first fetch starts", () => !!first);
  observer.emit(card, false);
  assert.equal(first?.aborted, true); assert.equal(card.dataset.state, "idle");
  observer.emit(card, true);
  assert.equal(card.dataset.state, "loading");
  finish(new Response(null, { status: 404 }));
  await waitUntil("second fetch displays the image", () => card.dataset.state === "image");
  assert.equal(s.created.length, 1); assert.equal(src(find(card, "img")), s.created[0]);
});

test("replacement, sweep and destroy retire observations and ignore queued entries", async (t) => {
  const io = intersections(), s = await setup(t, { io });
  const a = await s.add(png, { kind: "image", mime: "image/png" });
  const b = await s.add(png, { kind: "image", mime: "image/png" });
  const resolve = t.mock.method(s.viewer, "resolve");
  const row = s.row([a.descriptor]), old = s.card(row), observer = io.instances[0]!;
  const other = s.row([b.descriptor]);
  assert.equal(io.instances.length, 1);
  s.row([b.descriptor], row);
  assert.equal(io.observed.has(old), false);
  const replacement = s.card(row);
  observer.emit(old, true); assert.equal(resolve.mock.callCount(), 0);
  observer.emit(replacement, true);
  await waitUntil("replacement loads", () => replacement.dataset.state === "image");
  row.remove(); s.cards.sweep(s.timeline as unknown as Node);
  assert.deepEqual([...io.observed], [s.card(other)]);
  observer.emit(replacement, true); assert.equal(resolve.mock.callCount(), 1);
  s.viewer.purgeHostMemory("host_one"); assert.deepEqual(s.revoked, [s.created[0]]);
  other.remove(); s.cards.sweep(s.timeline as unknown as Node);
  assert.ok(observer.disconnected);
  const last = s.card(s.row([a.descriptor])), fresh = io.instances[1]!;
  fresh.emit(last, true);
  await waitUntil("new observer loads a later row", () => last.dataset.state === "image");
  s.cards.destroy(); assert.ok(fresh.disconnected); assert.equal(io.observed.size, 0);
  fresh.emit(last, false); fresh.emit(last, true);
  assert.equal(resolve.mock.callCount(), 2);
  s.viewer.purgeHostMemory("host_one"); assert.deepEqual(s.revoked, s.created);
});

test("mobile lightbox owns its lease while the source card is off screen and cleans up on stage close", async (t) => {
  const io = intersections(), s = await setup(t, { io, mode: "mobile" });
  s.root.dataset.layout = "tablet";
  const name = "long-".repeat(28) + ".png";
  const { descriptor } = await s.add(png, { kind: "image", mime: "image/png", name });
  const card = s.card(s.row([descriptor])), observer = io.instances[0]!;
  observer.emit(card, true);
  await waitUntil("preview loads", () => card.dataset.state === "image");
  find(card, ".rc-att-image").click();
  const backdrop = find(s.root, ".rc-lightbox-backdrop");
  assert.ok(backdrop.matches(".rc-modal-backdrop")); assert.ok(s.root.matches(".rc-lightbox-open"));
  assert.equal(find(backdrop, ".rc-modal-title").textContent, name);
  observer.emit(card, false); s.viewer.purgeHostMemory("host_one");
  assert.deepEqual(s.revoked, []);
  assert.equal(src(find(backdrop, ".rc-lightbox-img")), s.created[0]);
  find(backdrop, ".rc-lightbox-stage").click();
  assert.equal(s.lightbox.isOpen, false); assert.equal(s.root.matches(".rc-lightbox-open"), false);
  assert.deepEqual(s.revoked, [s.created[0]]);
});

test("non-image descriptors download on demand and repeat saves resolve the idle cache", async (t) => {
  const s = await setup(t), handoff = downloads(t, s);
  const file = await s.add(new TextEncoder().encode("report"), { name: "report.pdf", mime: "application/pdf" });
  const card = s.card(s.row([file.descriptor]));
  assert.equal(card.dataset.kind, "file"); assert.equal(card.dataset.state, "idle");
  assert.equal(card.querySelector("img"), null); assert.equal(s.net.fetches, 0);
  find(card, ".rc-att-download").click();
  await waitUntil("file handed to the browser", () => handoff.saves.length === 1);
  const save = handoff.saves[0]!;
  assert.equal(save.link.localName, "a"); assert.equal(save.url, s.created[0]);
  assert.equal(save.name, "report.pdf"); assert.equal(save.rel, "noopener");
  assert.equal(save.connected, true); assert.equal(save.revoked, false);
  assert.deepEqual(handoff.events, ["save", "release"]);
  assert.equal(card.dataset.state, "idle"); assert.equal(card.querySelector("a"), null);
  assert.equal(save.link.isConnected, false);
  assert.equal(find(card, ".rc-att-download").localName, "button");
  find(card, ".rc-att-download").click();
  assert.equal(handoff.saves.length, 2); assert.equal(handoff.saves[1]!.url, save.url);
  assert.deepEqual(handoff.events, ["save", "release", "save", "release"]);
  assert.equal(s.net.fetches, 1); assert.equal(s.created.length, 1);
  await s.viewer.purgeHost("host_one");
  assert.deepEqual(s.revoked, s.created, "completed saves leave no pinned URL");
});

for (const [limit, budget] of [
  ["count", { maxCount: 1, maxBytes: 64 }],
  ["bytes", { maxCount: 4, maxBytes: 10 }],
] as const) test(`mounted file cards release downloads under ${limit} pressure without IntersectionObserver`, async (t) => {
  const s = await setup(t, budget), handoff = downloads(t, s);
  const files = await Promise.all([1, 2, 3].map(n => s.add(new Uint8Array(6).fill(n), { name: `report-${n}.pdf` })));
  const cards = files.map(file => s.card(s.row([file.descriptor])));
  assert.equal(s.net.fetches, 0);
  for (const [index, card] of cards.entries()) {
    find(card, ".rc-att-download").click();
    await waitUntil(`file ${index} handed off`, () => handoff.saves.length === index + 1);
    assert.equal(card.dataset.state, "idle");
    assert.equal(card.querySelector("a"), null, "no mounted link retains an evictable URL");
    assert.equal(card.isConnected, true, "eviction does not depend on row removal");
    assert.equal(handoff.saves[index]!.revoked, false);
    assert.equal(handoff.saves[index]!.connected, true);
    assert.equal(s.revoked.length, index);
  }
  assert.deepEqual(handoff.events, ["save", "release", "save", "release", "save", "release"]);
  assert.deepEqual(s.revoked, s.created.slice(0, 2));
  find(cards[0]!, ".rc-att-download").click();
  await waitUntil("repeat save reloads an evicted file", () => handoff.saves.length === 4);
  assert.equal(s.net.fetches, 4); assert.equal(handoff.saves[3]!.url, s.created[3]);
  assert.notEqual(handoff.saves[3]!.url, handoff.saves[0]!.url);
  await s.viewer.purgeHost("host_one");
  assert.deepEqual(s.revoked, s.created);
  find(cards[0]!, ".rc-att-download").click();
  await waitUntil("purged file downloads again", () => handoff.saves.length === 5);
  s.cards.destroy(); s.viewer.destroy();
  assert.deepEqual(s.revoked, s.created); assert.equal(s.created.length, 5);
  assert.equal(s.timeline.querySelector(".rc-att-list"), null);
});

test("an oversized file stays leased through handoff and releases immediately afterwards", async (t) => {
  const s = await setup(t, { maxBytes: 1 }), handoff = downloads(t, s);
  const file = await s.add(new TextEncoder().encode("report"), { name: "report.pdf" });
  const card = s.card(s.row([file.descriptor]));
  find(card, ".rc-att-download").click();
  await waitUntil("oversized file handed off", () => handoff.saves.length === 1);
  assert.equal(handoff.saves[0]!.revoked, false);
  assert.deepEqual(handoff.events, ["save", "release"]);
  assert.deepEqual(s.revoked, s.created);
  assert.equal(card.dataset.state, "idle"); assert.equal(card.querySelector("a"), null);
});

test("file download retry hands off once and releases its lease", async (t) => {
  const s = await setup(t), handoff = downloads(t, s);
  const file = await s.add(new TextEncoder().encode("report"), { name: "report.pdf" }, 503);
  const card = s.card(s.row([file.descriptor]));
  find(card, ".rc-att-download").click();
  await waitUntil("file outage shows retry", () => card.dataset.state === "unavailable");
  assert.equal(handoff.saves.length, 0);
  s.net.files.set(file.descriptor.blob_id, file.sealed);
  find(card, ".rc-att-retry").click();
  await waitUntil("retry handed off", () => handoff.saves.length === 1);
  assert.equal(handoff.saves[0]!.name, "report.pdf");
  assert.equal(handoff.events.at(-1), "release");
  assert.equal(card.dataset.state, "idle");
  await s.viewer.purgeHost("host_one"); assert.deepEqual(s.revoked, s.created);
});

test("teardown cancels a pending file download before browser handoff", async (t) => {
  let started: AbortSignal | undefined, finish!: (response: Response) => void;
  const pending = new Promise<Response>(resolve => { finish = resolve; });
  const s = await setup(t, { fetch: async (_, init) => { started = init!.signal!; return pending; } });
  const handoff = downloads(t, s);
  const file = await s.add(new TextEncoder().encode("report"), { name: "report.pdf" });
  const card = s.card(s.row([file.descriptor]));
  find(card, ".rc-att-download").click();
  await waitUntil("file fetch starts", () => !!started);
  s.cards.destroy(); s.viewer.destroy();
  assert.equal(started?.aborted, true);
  finish(new Response(new Uint8Array(file.sealed)));
  await handoff.leases[0]!.ready;
  assert.equal(handoff.saves.length, 0); assert.deepEqual(s.created, []);
  assert.equal(s.timeline.querySelector(".rc-att-list"), null);
});

test("SVG bytes claimed as an image render as a file card without any <img>", async (t) => {
  const s = await setup(t);
  const svg = await s.add(new TextEncoder().encode("<svg onload='bad()'/>"), { kind: "image", mime: "image/png", name: "logo.png" });
  const card = s.card(s.row([svg.descriptor]));
  await until(() => card.dataset.state === "file", "svg resolves as a file");
  assert.equal(card.querySelector("img"), null); assert.equal(card.querySelector(".rc-att-image"), null);
  assert.equal(find(card, ".rc-att-download").localName, "a");
});

test("expired, rejected and unavailable cards render their state and unavailable retries", async (t) => {
  const s = await setup(t);
  const expired = await s.add(png, { kind: "image", mime: "image/png" }, 404);
  const rejected = await s.add(png, { kind: "image", mime: "image/png" }); rejected.descriptor.sha256 = "0".repeat(64);
  const outage = await s.add(png, { kind: "image", mime: "image/png" }, 503);
  const cards = [expired, rejected, outage].map((x) => s.card(s.row([x.descriptor])));
  await until(() => cards.every((c) => c.dataset.state !== "loading"), "all settle");
  assert.deepEqual(cards.map((c) => c.dataset.state), ["expired", "rejected", "unavailable"]);
  assert.deepEqual(cards.map((c) => find(c, ".rc-att-status").textContent),
    ["첨부 파일이 만료되었습니다", "무결성 확인에 실패한 첨부 파일입니다", "첨부 파일을 불러올 수 없습니다"]);
  assert.equal(cards[0]!.querySelector(".rc-att-retry"), null); assert.equal(cards[1]!.querySelector(".rc-att-retry"), null);
  s.net.files.set(outage.descriptor.blob_id, outage.sealed);
  find(cards[2]!, ".rc-att-retry").click();
  await until(() => cards[2]!.dataset.state === "image", "retry loads the image");
});

test("removed and re-rendered rows release their leases; destroy releases the rest", async (t) => {
  const s = await setup(t);
  const [a, b, c] = await Promise.all([1, 2, 3].map((n) => s.add(Uint8Array.from([...png, n]), { kind: "image", mime: "image/png" })));
  const first = s.row([a!.descriptor]), second = s.row([b!.descriptor]);
  await until(() => s.created.length === 2 && [first, second].every((n) => s.card(n).dataset.state === "image"), "both load");
  const [urlA, urlB] = [src(find(s.card(first), "img")), src(find(s.card(second), "img"))];
  s.row([b!.descriptor], second); assert.deepEqual(s.revoked, [], "an unchanged row keeps its lease");
  first.remove(); s.cards.sweep(s.timeline as unknown as Node);
  assert.deepEqual(s.revoked, [], "released URLs remain in the bounded cache");
  s.viewer.purgeHostMemory("host_one");
  assert.deepEqual(s.revoked, [urlA], "only the removed row is unleased at purge");
  s.row([c!.descriptor], second);
  assert.deepEqual(s.revoked, [urlA, urlB]); assert.equal(second.querySelectorAll(".rc-att-card").length, 1);
  await until(() => s.card(second).dataset.state === "image", "replacement loads");
  s.cards.destroy();
  s.viewer.purgeHostMemory("host_one");
  assert.equal(s.revoked.length, 3); assert.equal(second.querySelector(".rc-att-list"), null);
});

test("the lightbox toggles zoom and closes by button, Escape and backdrop", async (t) => {
  const s = await setup(t);
  const image = await s.add(png, { kind: "image", mime: "image/png", name: "shot.png" });
  const card = s.card(s.row([image.descriptor]));
  await until(() => card.dataset.state === "image", "image resolves");
  const open = () => { find(card, ".rc-att-image").click(); return find(s.root, ".rc-modal-card"); };
  let modal = open();
  assert.equal(s.root.matches(".rc-lightbox-open"), false, "desktop keeps the normal modal geometry");
  assert.ok(modal.className.includes("rc-lightbox-card")); assert.equal(modal.getAttribute("aria-label"), "shot.png");
  assert.equal(s.f.raw.activeElement, modal);
  await until(() => !find(modal, ".rc-lightbox-img").hidden, "lightbox image shows");
  assert.equal(src(find(modal, ".rc-lightbox-img")), s.created[0]);
  const box = find(modal, ".rc-lightbox"), zoom = find(modal, ".rc-lightbox-zoom");
  assert.equal(box.dataset.zoom, "fit"); zoom.click();
  assert.equal(box.dataset.zoom, "actual"); assert.equal(zoom.getAttribute("aria-pressed"), "true"); assert.equal(zoom.textContent, "화면에 맞춤");
  find(modal, ".rc-lightbox-img").click(); assert.equal(box.dataset.zoom, "fit");
  assert.equal((find(modal, ".rc-lightbox-img").style as unknown as CSSStyleDeclaration).transform, "translate(0px, 0px) scale(1)");
  const save = find(modal, ".rc-lightbox-download");
  assert.equal(save.href, s.created[0]); assert.equal((save as unknown as HTMLAnchorElement).download, "shot.png");
  labeled(modal, "닫기").click();
  assert.equal(s.root.querySelector(".rc-modal-backdrop"), null); assert.equal(s.lightbox.isOpen, false);
  modal = open(); assert.equal(s.lightbox.isOpen, true);
  assert.equal((find(modal, ".rc-lightbox-img").style as unknown as CSSStyleDeclaration).transform, "translate(0px, 0px) scale(1)");
  modal.dispatchEvent(Object.assign(new Event("keydown"), { key: "Escape" }));
  assert.equal(s.root.querySelector(".rc-modal-backdrop"), null); assert.equal(s.lightbox.isOpen, false);
  open(); find(s.root, ".rc-modal-backdrop").dispatchEvent(new Event("click"));
  assert.equal(s.root.querySelector(".rc-modal-backdrop"), null); assert.equal(s.lightbox.isOpen, false);
  assert.deepEqual(s.revoked, [], "the card still holds the shared URL");
});

test("the lightbox releases its own lease on close and on unmount", async (t) => {
  const { created, revoked } = urls(t); const net = server(); const f = documentFixture(); const tr = translator({ locale: "ko" });
  const a = await blob(png, { kind: "image", mime: "image/png" }), b = await blob(Uint8Array.from([...png, 1]), { kind: "image", mime: "image/png" });
  net.files.set(a.descriptor.blob_id, a.sealed); net.files.set(b.descriptor.blob_id, b.sealed);
  const broker = { store: { getHost: (id: string) => host({ host_id: id }) }, listHosts: () => [host()], getHostColors: () => ({}),
    attachments: { canUpload: () => true, validate: () => [], prepare: async () => ({}), send: async () => ({}) },
    approvals: { ready: Promise.resolve(), list: () => [], subscribe: () => () => {}, decide: async () => {} } } as unknown as RemoteChatBroker;
  const root = f.raw.createElement("div"); f.raw.body.append(root);
  const modals = createModals(root as unknown as HTMLElement, {} as MountOptions, "desktop", tr, () => {});
  const ui = createAttachmentUI(f.doc, tr, broker, modals, net.fetch);
  ui.lightbox.open(a.descriptor, { host_id: "host_one" });
  await until(() => created.length === 1 && !find(root, ".rc-lightbox-img").hidden, "lightbox loads");
  modals.close(); assert.deepEqual(revoked, [], "closing releases the lease into the bounded cache");
  ui.viewer.purgeHostMemory("host_one"); assert.deepEqual(revoked, [created[0]], "purge proves the lightbox released its lease");
  ui.lightbox.open(b.descriptor, { host_id: "host_one" });
  await until(() => created.length === 2, "second image loads");
  ui.destroy();
  assert.deepEqual(revoked, [created[0], created[1]]); assert.equal(root.querySelector(".rc-modal-backdrop"), null);
});

test("every attachment string exists for all 11 locales with no Korean leaking into other locales", () => {
  const locales = ["ko", "en", "de", "es", "fr", "it", "ja", "pt-br", "ru", "zh-hans", "zh-hant"];
  assert.deepEqual(Object.keys(attachmentStrings).sort(), [...locales].sort());
  const keys = attachmentStrings.ko!;
  for (const locale of locales) {
    const values = attachmentStrings[locale]!; const t = translator({ locale });
    assert.equal(values.length, keys.length, locale);
    keys.forEach((key, i) => {
      assert.ok(values[i]!.trim(), `${locale}: ${key}`);
      assert.equal(t(key), values[i], `${locale}: ${key}`);
      assert.equal(values[i]!.includes("{0}"), key.includes("{0}"), `${locale} placeholder: ${key}`);
      if (locale !== "ko") assert.doesNotMatch(values[i]!, /[가-힯]/u, `${locale}: ${key}`);
      if (locale !== "ko" && locale !== "en") assert.notEqual(values[i], attachmentStrings.en![i], `${locale} is an English copy: ${key}`);
    });
  }
});
