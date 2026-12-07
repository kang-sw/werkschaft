import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { validateAttachments } from "./attachments-model.ts";
import { AttachmentInputError } from "./attachments-transfer.ts";
import type { PreparedAttachments } from "./attachments-transfer.ts";
import type { RemoteChatBroker } from "./broker.ts";
import type { ConversationRecord, HostRecord } from "./types.ts";
import { createAttachmentCards } from "./ui-attachments.ts";
import { createChat } from "./ui-chat.ts";
import { createComposerAttachments, fileDrag } from "./ui-composer-attachments.ts";
import type { ComposerUploads } from "./ui-composer-attachments.ts";
import { FixtureNode, contact, documentFixture, drain, find, fixture, room } from "./ui-fixture.test.ts";
import { translator } from "./ui-strings.ts";

const incapable = "이 대화의 모든 PC가 연결되어 있고 첨부 파일을 지원해야 합니다";
const localOnly = "로컬 PC 대화에서는 파일을 첨부할 수 없습니다";
const pc = (patch: Partial<HostRecord> = {}): HostRecord => ({ host_id: "pc", host_name: "Office PC", relay_url: "https://relay.example", is_local: false, status: "paired", last_seq: 0, updated_at: "", ...patch });
const image = (name = "shot.png") => new File([Uint8Array.from([137, 80, 78, 71, 13, 10, 26, 10])], name, { type: "image/png" });
const text = (name = "notes.txt", body = "hello") => new File([body], name, { type: "text/plain" });

function setup(t: TestContext, options: { capable?: boolean; hosts?: HostRecord[] } = {}) {
  const f = documentFixture(); const tr = translator({ locale: "ko" });
  const created: string[] = [], revoked: string[] = [];
  t.mock.method(URL, "createObjectURL", () => { const url = "blob:chip-" + (created.length + 1); created.push(url); return url; });
  t.mock.method(URL, "revokeObjectURL", (url: string) => { revoked.push(url); });
  const prepared = { descriptors: [], targets: [] } as unknown as PreparedAttachments;
  const calls = { prepare: [] as File[][], send: [] as { id: string; text: string; prepared: PreparedAttachments }[], texts: [] as string[], signals: [] as AbortSignal[] };
  const control = { gate: undefined as Promise<void> | undefined, fail: undefined as Error | undefined };
  const uploads: ComposerUploads = {
    canUpload: () => options.capable ?? true, validate: validateAttachments,
    prepare: async (_room, files, signal) => { calls.prepare.push([...files]); calls.signals.push(signal!); await control.gate; return prepared; },
    send: async (id, value, p) => {
      const failure = control.fail; control.fail = undefined; if (failure) throw failure;
      calls.send.push({ id, text: value, prepared: p }); return {} as never;
    },
  };
  const composer = createComposerAttachments(f.doc, tr, { uploads, hosts: () => options.hosts ?? [pc()] });
  const cards = createAttachmentCards(f.doc, tr, { resolve: () => { throw new Error("unused"); } }, () => {});
  let task: Promise<unknown> | undefined;
  const broker = { async sendHumanMessage(_id: string, value: string) { calls.texts.push(value); } } as unknown as RemoteChatBroker;
  const chat = createChat(f.doc, broker, tr, { back() {}, add() {}, run(fn) { task = fn(); }, attachments: { cards, composer } });
  const element = chat.element as unknown as FixtureNode;
  const show = (record: ConversationRecord = room) => chat.update({ ...record, read_only: false, section: "active" }, [], { contacts: [contact], hosts: [] });
  show();
  t.after(() => { composer.destroy(); chat.destroy(); });
  async function submit(value = "") { chat.input.value = value; task = undefined; find(element, ".rc-send-btn").click(); await task; }
  const chips = () => element.querySelectorAll(".rc-att-chip");
  const error = () => find(element, ".rc-att-error");
  function pick(files: File[]) { const picker = find(element, ".rc-att-picker"); Object.assign(picker, { files }); picker.dispatchEvent(new Event("change")); }
  function transfer(files: File[], types = ["Files"]) {
    return { types, files, dropEffect: "", items: files.map((file) => ({ kind: "file", getAsFile: () => file })) };
  }
  function drag(type: "dragover" | "drop", data: unknown) {
    const event = Object.assign(new Event(type, { cancelable: true }), { dataTransfer: data }); element.dispatchEvent(event); return event;
  }
  return { f, chat, element, composer, calls, control, prepared, created, revoked, show, submit, chips, error, pick, transfer, drag };
}

test("picker, paste and file drop each draft files that upload through prepare and then send", async (t) => {
  const s = setup(t);
  const button = find(s.element, ".rc-att-button"), picker = find(s.element, ".rc-att-picker");
  assert.equal(button.disabled, false); assert.equal(button.title, "파일 첨부");
  assert.equal(picker.hidden, true); assert.equal((picker as unknown as HTMLInputElement).multiple, true);
  let opened = 0; picker.addEventListener("click", () => opened++); button.click(); assert.equal(opened, 1);

  const shot = image(); s.pick([shot]);
  assert.equal(s.chips().length, 1); assert.equal(find(s.element, ".rc-att-tray").hidden, false);
  assert.equal((find(s.chips()[0]!, ".rc-att-chip-thumb") as unknown as HTMLImageElement).src, s.created[0]);
  assert.match(find(s.chips()[0]!, ".rc-att-meta").textContent, /8 B · image\/png/);
  await s.submit();
  assert.deepEqual(s.calls.prepare, [[shot]]);
  assert.deepEqual(s.calls.send, [{ id: "room", text: "", prepared: s.prepared }]);
  assert.equal(s.chips().length, 0); assert.deepEqual(s.revoked, [s.created[0]]); assert.equal(find(s.element, ".rc-att-tray").hidden, true);

  const pasted = text("clip.txt");
  const paste = Object.assign(new Event("paste", { cancelable: true }), { clipboardData: { items: [{ kind: "file", getAsFile: () => pasted }], getData: () => "" } });
  s.chat.input.dispatchEvent(paste);
  assert.equal(paste.defaultPrevented, true); assert.equal(s.chips().length, 1);
  assert.equal(s.chips()[0]!.querySelector(".rc-att-chip-thumb"), null, "non-raster files show a glyph, not a preview");
  assert.ok(s.chips()[0]!.querySelector(".rc-icon")); assert.equal(s.created.length, 1);
  await s.submit("with text");
  assert.deepEqual(s.calls.prepare.at(-1), [pasted]); assert.equal(s.calls.send.at(-1)!.text, "with text");
  assert.equal(s.chat.input.value, "");

  const dropped = text("drop.txt");
  const over = s.drag("dragover", s.transfer([dropped]));
  assert.equal(over.defaultPrevented, true); assert.ok(s.element.className.includes("rc-file-drop"));
  const drop = s.drag("drop", s.transfer([dropped]));
  assert.equal(drop.defaultPrevented, true); assert.ok(!s.element.className.includes("rc-file-drop"));
  await s.submit("dropped");
  assert.deepEqual(s.calls.prepare.at(-1), [dropped]); assert.equal(s.calls.send.length, 3); assert.deepEqual(s.calls.texts, []);
});

test("text pastes, rail DragPayload drops and text-only sends keep their existing behavior", async (t) => {
  const s = setup(t);
  const both = Object.assign(new Event("paste", { cancelable: true }), { clipboardData: { items: [{ kind: "file", getAsFile: () => text() }], getData: () => "plain text" } });
  s.chat.input.dispatchEvent(both); assert.equal(both.defaultPrevented, false); assert.equal(s.chips().length, 0);
  const rail = s.transfer([text()], ["application/x-ws-drag", "Files"]);
  assert.equal(fileDrag(rail as unknown as DataTransfer), false);
  assert.equal(s.drag("dragover", rail).defaultPrevented, false);
  assert.equal(s.drag("drop", rail).defaultPrevented, false);
  assert.ok(!s.element.className.includes("rc-file-drop")); assert.equal(s.chips().length, 0);
  await s.submit("just text");
  assert.deepEqual(s.calls.texts, ["just text"]); assert.deepEqual(s.calls.prepare, []);
  await s.submit("");
  assert.deepEqual(s.calls.texts, ["just text"], "empty text without attachments still sends nothing");
});

test("validation errors render localized and keep only acceptable files", async (t) => {
  const s = setup(t);
  const huge = { name: "huge.bin", size: 25 * 1024 * 1024 + 1, type: "" } as File;
  s.pick([huge, new File([], "empty.txt"), text("ok.txt")]);
  assert.equal(s.error().hidden, false); assert.equal(s.error().getAttribute("role"), "alert");
  assert.equal(s.error().textContent, "huge.bin: 파일이 너무 큽니다 (최대 25 MiB)\nempty.txt: 빈 파일은 첨부할 수 없습니다");
  assert.equal(s.chips().length, 1);
  s.pick(Array.from({ length: 9 }, (_, i) => text(`f${i}.txt`)));
  assert.equal(s.error().textContent, "첨부 파일은 최대 8개까지 보낼 수 있습니다");
  assert.equal(s.chips().length, 8);
  find(s.chips()[0]!, ".rc-att-remove").click();
  assert.equal(s.chips().length, 7); assert.equal(s.error().hidden, true);
});

test("upload failures keep the draft; changed targets re-prepare on the next send", async (t) => {
  const s = setup(t);
  s.pick([text()]); s.control.fail = new Error("attachment_targets_changed");
  await s.submit("retry me");
  assert.equal(s.error().textContent, "대화 참여 PC가 바뀌었습니다. 첨부 파일을 다시 업로드합니다");
  assert.equal(s.chips().length, 1); assert.equal(s.chat.input.value, "retry me");
  await s.submit("retry me");
  assert.equal(s.calls.prepare.length, 2, "a changed target set uploads again"); assert.equal(s.calls.send.length, 1);
  assert.equal(s.chips().length, 0); assert.equal(s.error().hidden, true);
  s.pick([text("again.txt")]); s.control.fail = new AttachmentInputError([{ code: "too_large", index: 0, name: "again.txt", limit: 1 }]);
  await s.submit("x");
  assert.equal(s.error().textContent, "again.txt: 파일이 너무 큽니다 (최대 25 MiB)"); assert.equal(s.chips().length, 1);
  s.control.fail = new Error("relay down"); s.calls.prepare.length = 0;
  await s.submit("x");
  assert.equal(s.error().textContent, "첨부 파일을 보내지 못했습니다. 다시 시도하세요");
  assert.equal(s.calls.prepare.length, 0, "a prepared upload is reused after a send failure");
});

test("switching conversations aborts an in-flight upload and keeps the draft for later", async (t) => {
  const s = setup(t);
  let release!: () => void;
  s.control.gate = new Promise<void>((resolve) => { release = resolve; });
  s.pick([text()]);
  s.chat.input.value = "slow"; find(s.element, ".rc-send-btn").click();
  await new Promise<void>((resolve) => setImmediate(resolve));
  assert.equal(find(s.element, ".rc-att-progress").hidden, false);
  assert.equal(find(s.element, ".rc-att-button").disabled, true);
  assert.equal(find(s.element, ".rc-att-remove").disabled, true);
  const signal = s.calls.signals[0]!; assert.equal(signal.aborted, false);
  s.show({ ...room, conv_id: "other" });
  assert.equal(signal.aborted, true); assert.equal(s.chips().length, 0);
  release(); await new Promise<void>((resolve) => setImmediate(resolve));
  s.show();
  assert.equal(s.chips().length, 1); assert.equal(find(s.element, ".rc-att-progress").hidden, true);
  assert.equal(s.error().hidden, true); assert.deepEqual(s.calls.send, []);
});

test("attach controls are disabled with a reason for incapable hosts and local PC conversations", async (t) => {
  const cases: [{ capable?: boolean; hosts?: HostRecord[] }, string][] = [[{ capable: false }, incapable], [{ hosts: [pc({ is_local: true })] }, localOnly]];
  for (const [options, reason] of cases) {
    const s = setup(t, options);
    const button = find(s.element, ".rc-att-button");
    assert.equal(button.disabled, true); assert.equal(button.title, reason); assert.equal(button.getAttribute("aria-description"), reason);
    s.drag("drop", s.transfer([text()]));
    assert.equal(s.chips().length, 0); assert.equal(s.error().textContent, reason);
    s.chat.update({ ...room, read_only: true, section: "active" }, [], { contacts: [contact], hosts: [] });
    assert.equal(button.disabled, true); assert.equal(button.title, "파일 첨부");
  }
});

test("mounted PWA and drawer show the attach control disabled for a host without attachment support", async (t) => {
  for (const mode of ["mobile", "desktop"] as const) {
    const f = await fixture(t, mode, true);
    const root = f.element as unknown as FixtureNode;
    find(root, ".rc-conv-item").click(); await drain(f.broker);
    const button = find(root, ".rc-att-button");
    assert.equal(button.disabled, true, mode); assert.equal(button.title, incapable, mode);
    assert.ok(find(root, ".rc-chat-col").contains(find(root, ".rc-att-tray")), mode);
    assert.equal(root.querySelectorAll(".rc-apv-banner").length, 2, mode);
    assert.ok(root.querySelectorAll(".rc-apv-banner").every((banner) => banner.hidden), mode);
  }
});
