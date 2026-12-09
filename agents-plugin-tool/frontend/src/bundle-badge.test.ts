import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import { PRESETS, validText, validColor, foreground, contrastRatio, read, resolve, apply, clear, carried, sync, follow } from "./bundle-badge.ts";

interface Fixture {
  presets: { id: string; color: string }[];
  cases: { color: string; foreground: string }[];
}
const fixture = JSON.parse(fs.readFileSync(new URL("../../internal/wsconfig/testdata/tier_routing_badge_foreground.json", import.meta.url), "utf8")) as Fixture;

test("foreground matches the shared Go parity fixture", () => {
  assert.ok(fixture.cases.length > 0);
  for (const c of fixture.cases) assert.equal(foreground(c.color), c.foreground, c.color);
});

test("eight distinct presets match the fixture and meet AA contrast", () => {
  assert.equal(PRESETS.length, 8);
  assert.deepEqual(PRESETS.map((p) => ({ id: p.id, color: p.color })), fixture.presets);
  assert.equal(new Set(PRESETS.map((p) => p.color.toLowerCase())).size, 8);
  for (const p of PRESETS) {
    assert.ok(validColor(p.color), p.id);
    assert.ok(contrastRatio(p.color, foreground(p.color)) >= 4.5, p.id);
  }
});

test("text and color validation", () => {
  for (const ok of ["AB", "a1", "9z", "Zz"]) assert.equal(validText(ok), true, ok);
  for (const bad of ["", "A", "ABC", "A ", "π1", "a-", null, 12]) assert.equal(validText(bad), false, String(bad));
  for (const ok of ["#000000", "#AbCdEf", "#ffffff"]) assert.equal(validColor(ok), true, ok);
  for (const bad of ["#fff", "000000", "#GGGGGG", "#1234567", "", undefined]) assert.equal(validColor(bad), false, String(bad));
  assert.ok(Number.isNaN(contrastRatio("#fff", "#000000")));
  assert.equal(contrastRatio("#000000", "#ffffff"), 21);
});

test("read is forgiving like ReadTierRoutingBadges; resolve is a flat slug lookup", () => {
  const got = read({
    "deep-design": { text: "DD", color: "#2457c5", future: 1 },
    "Bad-Slug": { text: "BS", color: "#2457c5" },
    "bad-text": { text: "B", color: "#2457c5" },
    "bad-color": { text: "BC", color: "blue" },
    "not-object": "DD",
  });
  assert.deepEqual(got, { "deep-design": { text: "DD", color: "#2457c5" } });
  assert.deepEqual(read(null), {});
  assert.deepEqual(read([1]), {});
  assert.deepEqual(resolve(got, "deep-design"), { text: "DD", color: "#2457c5" });
  assert.equal(resolve(got, "missing"), null);
  assert.equal(resolve(got, "toString"), null);
  assert.equal(resolve(null, "deep-design"), null);
  assert.equal(resolve({ x: { text: "X", color: "#000000" } }, "x"), null);
});

function fakeSpan() {
  const attrs = new Map<string, string>(), props = new Map<string, string>();
  const span = {
    attrs, props, writes: 0,
    setAttribute: (k: string, v: string) => { span.writes++; attrs.set(k, String(v)); },
    removeAttribute: (k: string) => { if (attrs.has(k)) span.writes++; attrs.delete(k); },
    getAttribute: (k: string) => attrs.get(k) ?? null,
    style: {
      setProperty: (k: string, v: string) => { span.writes++; props.set(k, v); },
      removeProperty: (k: string) => { if (props.has(k)) span.writes++; props.delete(k); },
      getPropertyValue: (k: string) => props.get(k) ?? "",
    },
  };
  return span;
}

test("carried reads a server-rendered or applied carrier; sync paints, clears, and skips no-op writes", () => {
  const span = fakeSpan();
  const el = span as unknown as HTMLElement;
  span.setAttribute("data-h", "codex");
  assert.equal(carried(el), null);
  // Server carrier shape: attributes plus inline custom properties.
  span.setAttribute("data-tier-bundle", "opus-max");
  span.setAttribute("data-hb-text", "OM");
  span.style.setProperty("--hb-bg", " #6A4FC4");
  span.style.setProperty("--hb-fg", "#ffffff");
  assert.deepEqual(carried(el), { slug: "opus-max", text: "OM", color: "#6A4FC4" });

  span.writes = 0;
  assert.equal(sync(el, "opus-max", { text: "OM", color: "#6a4fc4" }, ""), true);
  assert.equal(span.writes, 0, "unchanged badge writes nothing");
  assert.equal(sync(el, "opus-max", { text: "OM", color: "#6a4fc4" }, "opus-max bundle · runs on codex"), true);
  assert.equal(span.attrs.get("title"), "opus-max bundle · runs on codex");
  span.writes = 0;
  assert.equal(sync(el, "opus-max", { text: "OM", color: "#6a4fc4" }, "opus-max bundle · runs on codex"), true);
  assert.equal(span.writes, 0);

  for (const [slug, badge] of [["", { text: "OM", color: "#6a4fc4" }], ["opus-max", null], ["opus-max", { text: "O", color: "#6a4fc4" }], ["Bad Slug", { text: "OM", color: "#6a4fc4" }]] as const) {
    sync(el, "opus-max", { text: "OM", color: "#6a4fc4" }, "t");
    assert.equal(sync(el, slug, badge, "t"), false, String(slug));
    assert.deepEqual([...span.attrs], [["data-h", "codex"]]);
    assert.equal(span.props.size, 0);
  }
  span.writes = 0;
  assert.equal(sync(el, "", null), false);
  assert.equal(span.writes, 0, "default badge stays untouched");
});

test("follow clears on override and restores the carried badge on rollback", () => {
  const span = fakeSpan();
  const el = span as unknown as HTMLElement;
  span.setAttribute("data-h", "claude");
  apply(el, { slug: "opus-max", text: "OM", color: "#6a4fc4", title: "server title" });
  assert.equal(follow(el, "opus-max", "opus-max bundle · runs on claude"), true);
  assert.equal(span.attrs.get("title"), "opus-max bundle · runs on claude");
  assert.equal(follow(el, "", "ignored"), false, "override in flight clears at once");
  assert.equal(carried(el), null);
  assert.equal(span.attrs.get("data-h"), "claude");
  assert.equal(follow(el, "opus-max", "opus-max bundle · runs on claude"), true, "rollback restores");
  assert.deepEqual(carried(el), { slug: "opus-max", text: "OM", color: "#6a4fc4" });
  assert.equal(follow(el, "other-bundle", "x"), false, "another bundle has no payload here");
  assert.equal(carried(el), null);
  const bare = fakeSpan() as unknown as HTMLElement;
  assert.equal(follow(bare, "opus-max", "x"), false, "nothing carried, nothing to restore");
  assert.equal(carried(bare), null);
});

test("apply paints the canonical carrier and clear removes exactly that; data-h stays", () => {
  const span = fakeSpan();
  span.setAttribute("data-h", "claude");
  span.setAttribute("class", "hb sm");
  const el = span as unknown as HTMLElement;
  assert.equal(apply(el, { slug: "deep-design", text: "DD", color: "#d95d16", harness: "claude", title: "deep-design bundle · runs on Claude" }), true);
  assert.equal(span.attrs.get("data-tier-bundle"), "deep-design");
  assert.equal(span.attrs.get("data-hb-text"), "DD");
  assert.equal(span.attrs.get("title"), "deep-design bundle · runs on Claude");
  assert.equal(span.attrs.get("data-h"), "claude");
  assert.deepEqual([...span.props], [["--hb-bg", "#d95d16"], ["--hb-fg", "#000000"]]);
  clear(el);
  assert.deepEqual([...span.attrs], [["data-h", "claude"], ["class", "hb sm"]]);
  assert.equal(span.props.size, 0);
  apply(el, { slug: "x", text: "XY", color: "#2457c5" });
  assert.equal(apply(el, { slug: "x", text: "X", color: "#2457c5" }), false, "invalid badge falls back");
  assert.equal(span.attrs.has("data-hb-text"), false);
  assert.equal(span.props.size, 0);
  assert.equal(span.attrs.get("data-h"), "claude");
});
