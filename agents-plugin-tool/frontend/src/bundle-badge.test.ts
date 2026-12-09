import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import { PRESETS, validText, validColor, foreground, contrastRatio, read, resolve, apply, clear } from "./bundle-badge.ts";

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
    attrs, props,
    setAttribute: (k: string, v: string) => void attrs.set(k, String(v)),
    removeAttribute: (k: string) => void attrs.delete(k),
    getAttribute: (k: string) => attrs.get(k) ?? null,
    style: {
      setProperty: (k: string, v: string) => void props.set(k, v),
      removeProperty: (k: string) => void props.delete(k),
    },
  };
  return span;
}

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
