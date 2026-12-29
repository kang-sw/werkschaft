import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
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
  for (let i = 0; i < 2000 && !check(); i++) await new Promise<void>((resolve) => setImmediate(resolve));
  assert.ok(check(), label);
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

async function setup(t: TestContext) {
  const f = documentFixture(); const tr = translator({ locale: "ko" }); const net = server(); const { created, revoked } = urls(t);
  const viewer = new AttachmentViewer({ host: (id) => host({ host_id: id }), fetch: net.fetch });
  const root = f.raw.createElement("div"); f.raw.body.append(root);
  const modals = createModals(root as unknown as HTMLElement, {} as MountOptions, "desktop", tr, () => {});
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

test("image cards show a blurred thumbnail while loading, then an <img> from the lease object URL", async (t) => {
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

test("non-image descriptors are file cards that fetch only when the owner downloads", async (t) => {
  const s = await setup(t);
  const file = await s.add(new TextEncoder().encode("report"), { name: "report.pdf", mime: "application/pdf" });
  const card = s.card(s.row([file.descriptor]));
  assert.equal(card.dataset.kind, "file"); assert.equal(card.dataset.state, "idle");
  assert.equal(card.querySelector("img"), null); assert.equal(s.net.fetches, 0);
  let saved = 0;
  find(card, ".rc-att-download").click();
  await until(() => card.dataset.state === "file", "file resolves");
  const link = find(card, ".rc-att-download");
  assert.equal(link.localName, "a"); assert.equal(link.href, s.created[0]);
  assert.equal((link as unknown as HTMLAnchorElement).download, "report.pdf");
  link.addEventListener("click", () => saved++); link.click(); assert.equal(saved, 1);
  assert.equal(s.net.fetches, 1);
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
