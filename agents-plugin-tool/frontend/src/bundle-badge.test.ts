import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import { PRESETS, TIER_SIZES, validText, validColor, validSize, foreground, contrastRatio, read, resolve, readTiers, resolveTier, isHarness, apply, clear, carried, sync } from "./bundle-badge.ts";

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

test("readTiers normalizes valid harness/custom slots and drops inherit, invalid sizes, and bad entries", () => {
  assert.deepEqual([...TIER_SIZES], ["small", "medium", "large", "xlarge"]);
  for (const ok of ["small", "medium", "large", "xlarge"]) assert.equal(validSize(ok), true, ok);
  for (const bad of ["", "tiny", "SMALL", "light", "*", "constructor", "toString", null, 1]) assert.equal(validSize(bad), false, String(bad));

  const got = readTiers({
    multi: {
      small: { mode: "harness", text: "XX", color: "#123456", future: 1 },
      medium: { mode: "custom", text: "M2", color: "#aB09Ff", future: 2 },
      large: { mode: "inherit" },
      xlarge: { mode: "unknown" },
      tiny: { mode: "harness" },
      SMALL: { mode: "harness" },
      constructor: { mode: "harness" },
      badcustom: { mode: "custom", text: "B", color: "#123456" },
      badtext: { mode: "custom", text: "B", color: "#123456" },
      badcolor: { mode: "custom", text: "BC", color: "blue" },
      notobj: "harness",
    },
    // Only inherit/invalid slots -> slug omitted completely.
    empty: {
      small: { mode: "inherit" },
      medium: { mode: "custom", text: "X", color: "#123456" },
      tiny: { mode: "harness" },
    },
    "Bad-Slug": { small: { mode: "harness" } },
    "multi:small": { small: { mode: "harness" } },
    "not-object": [],
    constructor: { small: { mode: "harness", future: 9 } },
  });

  assert.deepEqual(got, {
    multi: {
      small: { mode: "harness" },
      medium: { mode: "custom", text: "M2", color: "#aB09Ff" },
    },
    constructor: {
      small: { mode: "harness" },
    },
  });
  assert.equal("text" in got.multi!.small!, false);
  assert.equal("color" in got.multi!.small!, false);
  assert.deepEqual(readTiers(null), {});
  assert.deepEqual(readTiers(undefined), {});
  assert.deepEqual(readTiers([1]), {});
});

test("resolveTier and isHarness enforce 3-level precedence, constructor slug safety, and fallbacks", () => {
  const badges = read({
    multi: { text: "DF", color: "#123456" },
  });
  const tiers = readTiers({
    multi: {
      small: { mode: "custom", text: "S1", color: "#eeeeee" },
      medium: { mode: "harness" },
    },
    tieronly: {
      small: { mode: "custom", text: "T1", color: "#223344" },
      medium: { mode: "harness" },
    },
  });

  // 1. Per-tier custom overrides bundle fallback, and works without a bundle fallback.
  assert.deepEqual(resolveTier(badges, tiers, "multi", "small", "claude"), { text: "S1", color: "#eeeeee" });
  assert.equal(isHarness(tiers, "multi", "small", "claude"), false);
  assert.deepEqual(resolveTier(badges, tiers, "tieronly", "small", "codex"), { text: "T1", color: "#223344" });
  assert.deepEqual(resolveTier(null, tiers, "tieronly", "small", "codex"), { text: "T1", color: "#223344" });

  // 2. Harness mode with concrete backend returns null (use native harness) and isHarness is true.
  assert.equal(resolveTier(badges, tiers, "multi", "medium", "claude"), null);
  assert.equal(isHarness(tiers, "multi", "medium", "claude"), true);
  assert.equal(resolveTier(badges, tiers, "tieronly", "medium", "codex"), null);
  assert.equal(isHarness(tiers, "tieronly", "medium", "codex"), true);

  // 3. Missing/blank backend falls back to bundle badge (or null when no bundle badge), isHarness is false.
  for (const blank of ["", "   ", null, undefined]) {
    assert.deepEqual(resolveTier(badges, tiers, "multi", "medium", blank), { text: "DF", color: "#123456" });
    assert.equal(isHarness(tiers, "multi", "medium", blank), false);
    assert.equal(resolveTier(badges, tiers, "tieronly", "medium", blank), null);
    assert.equal(isHarness(tiers, "tieronly", "medium", blank), false);
  }

  // 4. Unconfigured, missing, or invalid size falls back to bundle badge.
  for (const size of ["large", "", "tiny", "SMALL", "constructor", "toString", null, undefined]) {
    assert.deepEqual(resolveTier(badges, tiers, "multi", size, "claude"), { text: "DF", color: "#123456" });
    assert.equal(isHarness(tiers, "multi", size, "claude"), false);
    assert.equal(resolveTier(badges, tiers, "tieronly", size, "codex"), null);
  }

  // 5. Raw un-normalized invalid custom/mode falls back to bundle badge.
  const rawTiers = {
    multi: {
      small: { mode: "custom", text: "<", color: "bad" },
      medium: { mode: "inherit" },
      large: { mode: "bogus" },
      xlarge: {},
    },
  };
  for (const size of TIER_SIZES) {
    assert.deepEqual(resolveTier(badges, rawTiers, "multi", size, "codex"), { text: "DF", color: "#123456" });
    assert.equal(isHarness(rawTiers, "multi", size, "codex"), false);
  }

  // 6. Prototype "constructor" slug must not leak when absent, and works when present as own property.
  assert.equal(resolve({}, "constructor"), null);
  assert.equal(resolveTier({}, {}, "constructor", "small", "codex"), null);
  assert.equal(isHarness({}, "constructor", "small", "codex"), false);
  const ctorBadges = { constructor: { text: "CN", color: "#123456" } };
  const ctorTiers = { constructor: { small: { mode: "harness" } } };
  assert.equal(isHarness(ctorTiers, "constructor", "small", "codex"), true);
  assert.equal(resolveTier(ctorBadges, ctorTiers, "constructor", "small", "codex"), null);
  assert.deepEqual(resolveTier(ctorBadges, ctorTiers, "constructor", "small", ""), { text: "CN", color: "#123456" });

  // 7. Invalid slugs (including composite slug:tier) return null / false.
  for (const badSlug of ["", "Bad-Slug", "multi:small", null]) {
    assert.equal(resolveTier(badges, tiers, badSlug, "small", "codex"), null);
    assert.equal(isHarness(tiers, badSlug, "small", "codex"), false);
  }
});

test("apply, carried, clear, and sync manage data-tier-bundle-tier transitions and keep legacy shape when absent", () => {
  const span = fakeSpan();
  const el = span as unknown as HTMLElement;
  span.setAttribute("data-h", "claude");

  // Applying without tier keeps legacy shape (no data-tier-bundle-tier attr, no tier key on carried).
  assert.equal(apply(el, { slug: "multi", text: "DF", color: "#123456" }), true);
  assert.equal(span.attrs.has("data-tier-bundle-tier"), false);
  const legacy = carried(el);
  assert.deepEqual(legacy, { slug: "multi", text: "DF", color: "#123456" });
  assert.equal("tier" in legacy!, false);

  // Applying with valid tier keeps slug bare and records data-tier-bundle-tier.
  assert.equal(apply(el, { slug: "multi", text: "S1", color: "#eeeeee", tier: "small", title: "multi · small" }), true);
  assert.equal(span.attrs.get("data-tier-bundle"), "multi");
  assert.equal(span.attrs.get("data-tier-bundle-tier"), "small");
  assert.deepEqual(carried(el), { slug: "multi", text: "S1", color: "#eeeeee", tier: "small" });

  // Applying with invalid tier strips data-tier-bundle-tier and restores legacy shape.
  assert.equal(apply(el, { slug: "multi", text: "DF", color: "#123456", tier: "tiny" }), true);
  assert.equal(span.attrs.has("data-tier-bundle-tier"), false);
  assert.deepEqual(carried(el), { slug: "multi", text: "DF", color: "#123456" });

  // sync writes nothing when slug, badge, title, and tier all match.
  assert.equal(sync(el, "multi", { text: "S1", color: "#eeeeee" }, "t", "small"), true);
  span.writes = 0;
  assert.equal(sync(el, "multi", { text: "S1", color: "#eeeeee" }, "t", "small"), true);
  assert.equal(span.writes, 0);

  // Transition: small custom -> large fallback (same slug, badge and tier change).
  assert.equal(sync(el, "multi", { text: "DF", color: "#123456" }, "t", "large"), true);
  assert.equal(span.attrs.get("data-tier-bundle"), "multi");
  assert.equal(span.attrs.get("data-tier-bundle-tier"), "large");
  assert.equal(span.attrs.get("data-hb-text"), "DF");

  // Transition: same slug + badge, tier changes large -> xlarge.
  assert.equal(sync(el, "multi", { text: "DF", color: "#123456" }, "t", "xlarge"), true);
  assert.equal(span.attrs.get("data-tier-bundle-tier"), "xlarge");
  assert.deepEqual(carried(el), { slug: "multi", text: "DF", color: "#123456", tier: "xlarge" });

  // Transition: tier becomes absent or invalid -> clears data-tier-bundle-tier, keeps legacy shape.
  assert.equal(sync(el, "multi", { text: "DF", color: "#123456" }, "t"), true);
  assert.equal(span.attrs.has("data-tier-bundle-tier"), false);
  assert.deepEqual(carried(el), { slug: "multi", text: "DF", color: "#123456" });

  // Invalid data-tier-bundle-tier attribute on span is ignored by carried and cleared by sync.
  span.setAttribute("data-tier-bundle-tier", "bogus");
  assert.deepEqual(carried(el), { slug: "multi", text: "DF", color: "#123456" });
  assert.equal(sync(el, "multi", { text: "DF", color: "#123456" }, "t"), true);
  assert.equal(span.attrs.has("data-tier-bundle-tier"), false);

  // Transition: custom tier -> harness mode (null badge) clears bundle + tier, preserves data-h.
  sync(el, "multi", { text: "S1", color: "#eeeeee" }, "t", "small");
  assert.equal(sync(el, "multi", null, "t", "medium"), false);
  assert.deepEqual([...span.attrs], [["data-h", "claude"]]);
  assert.equal(span.props.size, 0);
  assert.equal(carried(el), null);

  // Stale data-tier-bundle-tier alone is cleared on null badge, then subsequent sync is a no-op.
  span.setAttribute("data-tier-bundle-tier", "medium");
  assert.equal(sync(el, "multi", null, "t", "medium"), false);
  assert.deepEqual([...span.attrs], [["data-h", "claude"]]);
  span.writes = 0;
  assert.equal(sync(el, "multi", null, "t", "medium"), false);
  assert.equal(span.writes, 0);

  // clear() removes data-tier-bundle-tier explicitly.
  apply(el, { slug: "multi", text: "S1", color: "#eeeeee", tier: "medium" });
  clear(el);
  assert.deepEqual([...span.attrs], [["data-h", "claude"]]);
  assert.equal(span.props.size, 0);
});
