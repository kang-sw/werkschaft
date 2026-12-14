import assert from "node:assert/strict";
import test from "node:test";
import { createTimeline } from "./ui-chat.ts";
import { translator } from "./ui-strings.ts";
import type { ChatMessage } from "./types.ts";
import { FixtureNode, documentFixture, room } from "./ui-fixture.test.ts";

const VIEW = "<ws:view>\n<v:card title=\"Status\">ok</v:card>\n</ws:view>";
const data = { contacts: [], hosts: [] };

function agent(id: string, text: string, extra: Partial<ChatMessage> = {}): ChatMessage {
  return { event_id: id, conv_id: room.conv_id, role: "agent", text, receipts: [], ts: "2026-01-01T10:00:00", updated_at: id, ...extra };
}
function setup() {
  const f = documentFixture(false);
  const timeline = createTimeline(f.doc, translator({ locale: "en" }), undefined, "en");
  const node = timeline.element as unknown as FixtureNode;
  return { f, timeline, node };
}
function only(root: FixtureNode, selector: string): FixtureNode {
  const found = root.querySelectorAll(selector);
  assert.equal(found.length, 1, selector);
  return found[0]!;
}
function classes(node: FixtureNode): string[] { return node.className.split(" ").filter(Boolean); }
/** Counts detaches of `node` (a moved or removed iframe reloads, so a stable slot must never be detached). */
function countDetaches(node: FixtureNode): () => number {
  let detached = 0;
  const remove = node.remove.bind(node);
  node.remove = () => { if (node.parent) detached++; remove(); };
  return () => detached;
}

test("agent <ws:split/> renders one row with two bubbles, one head and one receipt", () => {
  const { timeline, node } = setup();
  timeline.update([agent("a1", "First **part**\n<ws:split/>\nSecond part", { receipts: [{ host_id: "pc", session_reply_id: "agent", status: "rejected", updated_at: "" }] })], room, data);
  const row = only(node, ".rc-msg-row");
  assert.ok(classes(row).includes("rc-split-row"));
  assert.ok(!classes(row).includes("rc-view-row"));
  assert.deepEqual(row.children.map((child) => classes(child)[0]), ["rc-msg-head", "rc-msg-bubble", "rc-msg-bubble", "rc-msg-receipt"]);
  only(row, ".rc-msg-head"); only(row, ".rc-msg-receipt");
  const [first, second] = row.querySelectorAll(".rc-msg-bubble");
  assert.ok(first!.querySelector(".rc-markdown"), "markdown stays nested inside its bubble");
  assert.ok(!classes(first!).includes("rc-markdown"));
  assert.equal(second!.textContent, "Second part");
  assert.match(row.getAttribute("aria-label") ?? "", /First part\nSecond part/);
  timeline.destroy();
});

test("mixed prose and <ws:view> renders a bubble and a sandboxed full-width view slot", () => {
  const { timeline, node } = setup();
  timeline.update([agent("a1", `Summary below\n${VIEW}`)], room, data);
  const row = only(node, ".rc-msg-row");
  assert.ok(classes(row).includes("rc-view-row"));
  assert.ok(classes(row).includes("rc-split-row"));
  assert.deepEqual(row.children.map((child) => classes(child)[0]), ["rc-msg-head", "rc-msg-bubble", "rc-view-slot", "rc-msg-receipt"]);
  const frame = only(only(row, ".rc-view-slot"), "iframe");
  assert.equal(frame.getAttribute("sandbox"), "allow-scripts");
  assert.match(row.getAttribute("aria-label") ?? "", /Summary below\nInteractive card/);
  timeline.destroy();
});

test("human messages never split or render views", () => {
  const { timeline, node } = setup();
  const text = `one\n<ws:split/>\ntwo\n${VIEW}`;
  timeline.update([{ ...agent("h1", text), role: "human" }], room, data);
  const row = only(node, ".rc-msg-row");
  assert.ok(!classes(row).includes("rc-split-row"));
  assert.ok(!classes(row).includes("rc-view-row"));
  only(row, ".rc-msg-bubble");
  assert.equal(row.querySelectorAll(".rc-view-slot").length, 0);
  assert.match(row.textContent, /<ws:split\/>/);
  timeline.destroy();
});

test("re-rendering with unchanged text keeps the view slot and its iframe attached", () => {
  const { timeline, node } = setup();
  const text = `Intro\n${VIEW}`;
  timeline.update([agent("a1", text)], room, data);
  const slot = only(node, ".rc-view-slot"); const frame = only(slot, "iframe"); const bubble = only(node, ".rc-msg-bubble");
  const slotDetaches = countDetaches(slot); const frameDetaches = countDetaches(frame);
  timeline.update([agent("a1", text, { updated_at: "later", receipts: [{ host_id: "pc", session_reply_id: "agent", status: "rejected", updated_at: "" }] })], room, data);
  assert.equal(only(node, ".rc-msg-receipt").textContent, "Delivery rejected");
  timeline.update([agent("a1", text, { updated_at: "latest", forwarding_stopped: true })], room, data);
  assert.ok(only(node, ".rc-msg-badge"), "status badge renders");
  assert.equal(only(node, ".rc-view-slot"), slot);
  assert.equal(only(slot, "iframe"), frame);
  assert.equal(only(node, ".rc-msg-bubble"), bubble, "the badge lands in the prose bubble");
  // An edited prose part re-renders while the unchanged view part keeps its live frame.
  timeline.update([agent("a1", `Intro, edited\n${VIEW}`, { updated_at: "edit" })], room, data);
  assert.equal(only(node, ".rc-view-slot"), slot);
  assert.equal(only(slot, "iframe"), frame);
  assert.equal(slotDetaches(), 0); assert.equal(frameDetaches(), 0);
  assert.match(bubble.textContent, /Intro, edited/);
  timeline.destroy();
});

test("a view-only reply hosts its status badge in a trailing aux bubble", () => {
  const { timeline, node } = setup();
  timeline.update([agent("a1", VIEW, { forwarding_stopped: true })], room, data);
  const row = only(node, ".rc-msg-row");
  assert.deepEqual(row.children.map((child) => classes(child)[0]), ["rc-msg-head", "rc-view-slot", "rc-msg-bubble", "rc-msg-receipt"]);
  assert.ok(only(only(row, ".rc-msg-aux"), ".rc-msg-badge"));
  timeline.update([agent("a1", VIEW, { updated_at: "later" })], room, data);
  assert.equal(row.querySelectorAll(".rc-msg-bubble").length, 0);
  timeline.destroy();
});

test("removed rows and timeline destroy release live frames", () => {
  const { timeline, node } = setup();
  timeline.update([agent("a1", VIEW), agent("a2", `x\n${VIEW}`)], room, data);
  const [first, second] = node.querySelectorAll(".rc-view-slot");
  const firstFrame = only(first!, "iframe");
  timeline.update([agent("a2", `x\n${VIEW}`)], room, data);
  assert.equal(firstFrame.parent, null, "removed row parks its frame");
  const secondFrame = only(second!, "iframe");
  timeline.destroy();
  assert.equal(secondFrame.parent, null, "destroy parks every live frame");
  assert.equal(second!.querySelectorAll("iframe").length, 0);
});
