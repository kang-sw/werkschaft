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
  for (const shape of avatarShapes) for (const motif of avatarMotifs) for (let i = 0; i < 2; i++) {
    for (let n = 0; ; n++) {
      const input = { hostId: "pc", sessionReplyId: `probe-${shape}-${motif}-${i}-${n}` };
      const s = sessionAvatarSpec(input);
      if (s.shape !== shape || s.motif !== motif || s.style !== avatarStyles[i]) { if (n > 20000) break; continue; }
      const node = createSessionAvatar(doc, input, 28) as unknown as Parameters<typeof all>[0];
      assert.ok(all(node).length > 2, `${shape}/${motif} rendered primitives`); break;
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
