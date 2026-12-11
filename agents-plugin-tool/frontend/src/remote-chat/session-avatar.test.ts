import assert from "node:assert/strict";
import test from "node:test";
import { avatarMotifs, avatarShapes, avatarStyles, createSessionAvatar, renderSessionAvatar, sessionAvatarKey, sessionAvatarSpec } from "./session-avatar.ts";
import { hostColor } from "./host-colors.ts";
import { documentFixture, all } from "./ui-fixture.test.ts";

test("avatar spec is deterministic, in range and independent of labels", () => {
  const a = sessionAvatarSpec({ hostId: "pc", sessionReplyId: "agent" });
  assert.deepEqual(a, sessionAvatarSpec({ hostId: "pc", sessionReplyId: "agent", convId: "other-room" }));
  assert.equal(a.color, hostColor("pc"));
  const seen = { shape: new Set<string>(), style: new Set<string>(), motif: new Set<string>() };
  for (let i = 0; i < 4000; i++) {
    const s = sessionAvatarSpec({ hostId: "pc", sessionReplyId: `s${i}` });
    assert.ok(avatarShapes.includes(s.shape)); assert.ok(avatarStyles.includes(s.style)); assert.ok(avatarMotifs.includes(s.motif));
    seen.shape.add(s.shape); seen.style.add(s.style); seen.motif.add(s.motif);
  }
  assert.equal(seen.shape.size, 10); assert.equal(seen.style.size, 2); assert.equal(seen.motif.size, 24);
  assert.equal(avatarShapes.length * avatarStyles.length * avatarMotifs.length, 480);
});

test("avatar color follows host overrides and falls back without host or session ids", () => {
  assert.equal(sessionAvatarSpec({ hostId: "pc", sessionReplyId: "a", colors: { pc: "#abcdef" } }).color, "#abcdef");
  assert.equal(sessionAvatarSpec({ sessionReplyId: "a" }).color, "var(--wb-muted-fg)");
  assert.equal(sessionAvatarKey({ sessionReplyId: "a" }), "a");
  assert.equal(sessionAvatarKey({ hostId: "pc", convId: "room" }), "room");
  assert.equal(sessionAvatarKey({ convId: "room" }), "room");
  assert.deepEqual(sessionAvatarSpec({}), sessionAvatarSpec({}));
});

test("avatar SVG is decorative DOM built without markup injection for every frame and motif", () => {
  const { doc } = documentFixture();
  const svg = createSessionAvatar(doc, { hostId: "pc", sessionReplyId: "agent" }, 34);
  assert.equal(svg.getAttribute("viewBox"), "0 0 36 36"); assert.equal(svg.getAttribute("aria-hidden"), "true");
  assert.equal(svg.getAttribute("width"), "34"); assert.equal(svg.getAttribute("height"), "34");
  const spec = sessionAvatarSpec({ hostId: "pc", sessionReplyId: "agent" });
  assert.equal(svg.dataset.avatarShape, spec.shape); assert.equal(svg.dataset.avatarStyle, spec.style); assert.equal(svg.dataset.avatarMotif, spec.motif);
  const inputs = new Map<string, { hostId: string; sessionReplyId: string }>();
  for (let n = 0; n < 100000 && inputs.size < 480; n++) {
    const input = { hostId: "pc", sessionReplyId: `probe-${n}` }, s = sessionAvatarSpec(input);
    const key = `${s.shape}/${s.style}/${s.motif}`;
    if (!inputs.has(key)) inputs.set(key, input);
  }
  assert.equal(inputs.size, 480, "all 480 shape/style/motif tuples must be reachable");
  for (const [key, input] of inputs) {
    const node = createSessionAvatar(doc, input, 28) as unknown as Parameters<typeof all>[0];
    assert.ok(all(node).length > 2, `${key} rendered primitives`);
  }
});

test("ring avatars keep visible base paint when the browser drops CSS color functions", () => {
  const { doc, raw } = documentFixture();
  const create = raw.createElementNS;
  raw.createElementNS = function (ns: string, tag: string) {
    const node = create.call(this, ns, tag);
    node.style.setProperty = () => { /* every CSS function is rejected */ };
    return node;
  };
  let ring: { hostId: string; sessionReplyId: string } | undefined;
  for (let n = 0; !ring; n++) { const input = { hostId: "pc", sessionReplyId: `ring-${n}` }; if (sessionAvatarSpec(input).style === "ring") ring = input; }
  const color = hostColor("pc");
  const nodes = all(createSessionAvatar(doc, ring, 34) as unknown as Parameters<typeof all>[0]);
  const frame = nodes[1]!;
  assert.equal(frame.getAttribute("fill"), color); assert.equal(frame.getAttribute("fill-opacity"), "0.16"); assert.equal(frame.getAttribute("stroke"), color);
  for (const node of nodes.slice(2)) {
    for (const attr of ["fill", "stroke"]) {
      const value = node.getAttribute(attr);
      if (value === null) continue;
      assert.ok(value === "none" || /^#[0-9a-f]{6}$/i.test(value) || value === "currentColor", `${node.localName}.${attr}=${value}`);
      assert.notEqual(value, "#000000");
    }
  }
});

test("renderSessionAvatar re-renders only when the signature changes", () => {
  const { raw, doc } = documentFixture();
  const host = raw.createElement("span") as unknown as HTMLElement;
  renderSessionAvatar(doc, host, { hostId: "pc", sessionReplyId: "agent" }, 34);
  const first = host.children[0];
  renderSessionAvatar(doc, host, { hostId: "pc", sessionReplyId: "agent" }, 34);
  assert.equal(host.children[0], first); assert.equal(host.children.length, 1);
  renderSessionAvatar(doc, host, { hostId: "pc", sessionReplyId: "agent", colors: { pc: "#abcdef" } }, 34);
  assert.notEqual(host.children[0], first); assert.equal(host.children.length, 1);
});
