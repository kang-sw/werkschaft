import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import { PRESETS, TIER_SIZES, validText, validColor, validSize, valid, validPartial, displayHarness, displayTierToken, foreground, contrastRatio, read, resolve, readTiers, resolveTier, isHarness, apply, clear, carried, sync, expectedBadges, expectedTiers, sameBadges, sameTiers, stageBadges } from "./bundle-badge.ts";
import type { Badges, TierBadges, BundleMap } from "./bundle-badge.ts";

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

  assert.equal(valid({ text: "AB", color: "#123456" }), true);
  assert.equal(valid({ text: "AB" }), false);
  assert.equal(valid({ color: "#123456" }), false);
  assert.equal(valid({ text: "", color: "#123456" }), false);
  assert.equal(valid({ text: "AB", color: "" }), false);

  for (const ok of [
    { text: "AB", color: "#123456" },
    { text: "AB" },
    { text: "AB", color: "" },
    { text: "AB", color: undefined },
    { color: "#123456" },
    { text: "", color: "#123456" },
    { text: undefined, color: "#123456" },
  ]) assert.equal(validPartial(ok), true, JSON.stringify(ok));

  for (const bad of [
    null,
    undefined,
    [],
    {},
    { text: "", color: "" },
    { text: "A", color: "#123456" },
    { text: "ABC", color: "#123456" },
    { text: " ", color: "#123456" },
    { text: 12, color: "#123456" },
    { text: "AB", color: "blue" },
    { text: "AB", color: "#fff" },
    { text: "AB", color: " " },
    { text: "AB", color: 123 },
  ]) assert.equal(validPartial(bad), false, JSON.stringify(bad));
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

test("carried reads all four DOM states; sync paints, clears, and skips case-insensitive no-op writes", () => {
  const span = fakeSpan();
  const el = span as unknown as HTMLElement;
  span.setAttribute("data-h", "codex");
  assert.equal(carried(el), null);

  // Dangling --hb-bg without data-hb-bg is ignored by carried.
  span.style.setProperty("--hb-bg", "#6A4FC4");
  assert.equal(carried(el), null);
  span.style.removeProperty("--hb-bg");

  // Server carrier shape (text + bg): attributes plus inline custom properties.
  span.setAttribute("data-tier-bundle", "opus-max");
  span.setAttribute("data-hb-text", "OM");
  span.setAttribute("data-hb-bg", "1");
  span.style.setProperty("--hb-bg", " #6A4FC4");
  span.style.setProperty("--hb-fg", "#ffffff");
  const full = carried(el);
  assert.deepEqual(full, { slug: "opus-max", text: "OM", color: "#6A4FC4" });
  assert.equal("tier" in full!, false);

  span.writes = 0;
  assert.equal(sync(el, "opus-max", { text: "OM", color: "#6a4fc4" }, ""), true);
  assert.equal(span.writes, 0, "unchanged badge with different hex case writes nothing");
  assert.equal(sync(el, "opus-max", { text: "OM", color: "#6a4fc4" }, "opus-max bundle · runs on codex"), true);
  assert.equal(span.attrs.get("title"), "opus-max bundle · runs on codex");
  span.writes = 0;
  assert.equal(sync(el, "opus-max", { text: "OM", color: "#6a4fc4" }, "opus-max bundle · runs on codex"), true);
  assert.equal(span.writes, 0);

  // Server carrier shape (text-only: harness mode with bundle badge).
  clear(el);
  span.setAttribute("data-tier-bundle", "opus-max");
  span.setAttribute("data-hb-text", "OM");
  const textOnly = carried(el);
  assert.deepEqual(textOnly, { slug: "opus-max", text: "OM" });
  assert.equal("color" in textOnly!, false);
  assert.equal("tier" in textOnly!, false);
  span.writes = 0;
  assert.equal(sync(el, "opus-max", { text: "OM" }, ""), true);
  assert.equal(span.writes, 0, "unchanged text-only badge writes nothing");

  // Server carrier shape (bg-only: custom mode without bundle badge).
  clear(el);
  span.setAttribute("data-tier-bundle", "tieronly");
  span.setAttribute("data-hb-bg", "1");
  span.style.setProperty("--hb-bg", "#223344");
  span.style.setProperty("--hb-fg", "#ffffff");
  const bgOnly = carried(el);
  assert.deepEqual(bgOnly, { slug: "tieronly", color: "#223344" });
  assert.equal("text" in bgOnly!, false);
  assert.equal("tier" in bgOnly!, false);
  span.writes = 0;
  assert.equal(sync(el, "tieronly", { color: "#223344" }, ""), true);
  assert.equal(span.writes, 0, "unchanged bg-only badge writes nothing");

  // Clearing from bg-only state checks data-hb-bg and removes all bundle attributes.
  assert.equal(sync(el, "tieronly", null, "t"), false);
  assert.deepEqual([...span.attrs], [["data-h", "codex"]]);
  assert.equal(span.props.size, 0);
  span.writes = 0;
  assert.equal(sync(el, "tieronly", null, "t"), false);
  assert.equal(span.writes, 0, "cleared bg-only span writes nothing");

  for (const [slug, badge] of [
    ["", { text: "OM", color: "#6a4fc4" }],
    ["opus-max", null],
    ["opus-max", {}],
    ["opus-max", { text: "", color: "" }],
    ["opus-max", { text: "O", color: "#6a4fc4" }],
    ["opus-max", { text: "OM", color: "bad" }],
    ["Bad Slug", { text: "OM", color: "#6a4fc4" }],
  ] as const) {
    sync(el, "opus-max", { text: "OM", color: "#6a4fc4" }, "t");
    assert.equal(sync(el, slug, badge, "t"), false, String(slug));
    assert.deepEqual([...span.attrs], [["data-h", "codex"]]);
    assert.equal(span.props.size, 0);
  }
  span.writes = 0;
  assert.equal(sync(el, "", null), false);
  assert.equal(span.writes, 0, "default badge stays untouched");
});

test("apply paints full and partial carriers and clear removes exactly that; data-h stays", () => {
  const span = fakeSpan();
  span.setAttribute("data-h", "claude");
  span.setAttribute("class", "hb sm");
  const el = span as unknown as HTMLElement;
  assert.equal(apply(el, { slug: "deep-design", text: "DD", color: "#d95d16", harness: "claude", title: "deep-design bundle · runs on Claude" }), true);
  assert.equal(span.attrs.get("data-tier-bundle"), "deep-design");
  assert.equal(span.attrs.get("data-hb-text"), "DD");
  assert.equal(span.attrs.get("data-hb-bg"), "1");
  assert.equal(span.attrs.get("title"), "deep-design bundle · runs on Claude");
  assert.equal(span.attrs.get("data-h"), "claude");
  assert.deepEqual([...span.props], [["--hb-bg", "#d95d16"], ["--hb-fg", "#000000"]]);
  clear(el);
  assert.deepEqual([...span.attrs], [["data-h", "claude"], ["class", "hb sm"]]);
  assert.equal(span.props.size, 0);

  // Text-only apply clears background axis.
  assert.equal(apply(el, { slug: "deep-design", text: "DD", color: "#d95d16" }), true);
  assert.equal(apply(el, { slug: "deep-design", text: "DD", title: "harness mode" }), true);
  assert.equal(span.attrs.get("data-hb-text"), "DD");
  assert.equal(span.attrs.has("data-hb-bg"), false);
  assert.equal(span.props.size, 0);

  // Background-only apply clears text axis.
  assert.equal(apply(el, { slug: "tieronly", color: "#2457c5", title: "custom bg" }), true);
  assert.equal(span.attrs.has("data-hb-text"), false);
  assert.equal(span.attrs.get("data-hb-bg"), "1");
  assert.deepEqual([...span.props], [["--hb-bg", "#2457c5"], ["--hb-fg", "#ffffff"]]);

  assert.equal(apply(el, { slug: "x", text: "X", color: "#2457c5" }), false, "invalid text falls back");
  assert.equal(span.attrs.has("data-hb-text"), false);
  assert.equal(span.attrs.has("data-hb-bg"), false);
  assert.equal(span.props.size, 0);
  assert.equal(span.attrs.get("data-h"), "claude");

  apply(el, { slug: "x", text: "XY", color: "#2457c5" });
  assert.equal(apply(el, { slug: "x", text: "XY", color: "blue" }), false, "invalid color falls back");
  assert.equal(span.attrs.has("data-hb-text"), false);
  assert.equal(span.attrs.has("data-hb-bg"), false);
  assert.equal(span.props.size, 0);
});

test("readTiers normalizes harness/custom slots, forgivingly strips legacy text, and drops invalid entries", () => {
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
      // Legacy invalid text with valid color is forgivingly read as color-only custom.
      badtext: { mode: "custom", text: "B", color: "#123456" },
      badcolor: { mode: "custom", text: "BC", color: "blue" },
      notobj: "harness",
    },
    legacy: {
      // Legacy valid text without valid color degrades to inherit (omitted).
      small: { mode: "custom", text: "L1" },
      // Legacy valid text + valid color preserves raw color case and drops text.
      medium: { mode: "custom", text: "L2", color: "#AbCdEf" },
    },
    // Only inherit/invalid slots -> slug omitted completely.
    empty: {
      small: { mode: "inherit" },
      medium: { mode: "custom", text: "X" },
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
      medium: { mode: "custom", color: "#aB09Ff" },
    },
    legacy: {
      medium: { mode: "custom", color: "#AbCdEf" },
    },
    constructor: {
      small: { mode: "harness" },
    },
  });
  assert.equal("text" in got.multi!.small!, false);
  assert.equal("color" in got.multi!.small!, false);
  assert.equal("text" in got.multi!.medium!, false);
  assert.equal("text" in got.legacy!.medium!, false);
  assert.deepEqual(readTiers(null), {});
  assert.deepEqual(readTiers(undefined), {});
  assert.deepEqual(readTiers([1]), {});
});

test("resolveTier and isHarness enforce 6-case matrix, constructor slug safety, and fallbacks", () => {
  const badges = read({
    multi: { text: "DF", color: "#123456" },
  });
  const tiers = readTiers({
    multi: {
      small: { mode: "custom", text: "S1", color: "#eeeeee" },
      medium: { mode: "harness" },
      large: { mode: "inherit" },
    },
    tieronly: {
      small: { mode: "custom", text: "T1", color: "#223344" },
      medium: { mode: "harness" },
    },
  });

  // Case 1: Bundle set + inherit/omitted/unknown size -> bundle text + bundle color.
  assert.deepEqual(resolveTier(badges, tiers, "multi", "large", "claude"), { text: "DF", color: "#123456" });
  assert.deepEqual(resolveTier(badges, tiers, "multi", "xlarge", "claude"), { text: "DF", color: "#123456" });
  assert.equal(isHarness(tiers, "multi", "large", "claude"), false);

  // Case 2: Bundle set + harness (concrete backend) -> bundle text only (no color key).
  const case2 = resolveTier(badges, tiers, "multi", "medium", "claude");
  assert.deepEqual(case2, { text: "DF" });
  assert.equal("color" in case2!, false);
  assert.equal(isHarness(tiers, "multi", "medium", "claude"), true);

  // Case 3: Bundle set + custom -> bundle text + tier custom color (legacy tier text ignored).
  assert.deepEqual(resolveTier(badges, tiers, "multi", "small", "claude"), { text: "DF", color: "#eeeeee" });
  assert.equal(isHarness(tiers, "multi", "small", "claude"), false);

  // Case 4: Bundle unset + inherit/omitted -> null.
  assert.equal(resolveTier(badges, tiers, "tieronly", "large", "codex"), null);
  assert.equal(resolveTier(null, tiers, "tieronly", "large", "codex"), null);

  // Case 5: Bundle unset + harness (concrete backend) -> null (native harness), isHarness is true.
  assert.equal(resolveTier(badges, tiers, "tieronly", "medium", "codex"), null);
  assert.equal(isHarness(tiers, "tieronly", "medium", "codex"), true);

  // Case 6: Bundle unset + custom -> tier custom color only (no text key), isHarness is false.
  const case6 = resolveTier(badges, tiers, "tieronly", "small", "codex");
  assert.deepEqual(case6, { color: "#223344" });
  assert.equal("text" in case6!, false);
  assert.deepEqual(resolveTier(null, tiers, "tieronly", "small", "codex"), { color: "#223344" });
  assert.equal(isHarness(tiers, "tieronly", "small", "codex"), false);

  // Missing/blank backend in harness mode falls back to inherit (bundle default or null), isHarness is false.
  for (const blank of ["", "   ", null, undefined]) {
    assert.deepEqual(resolveTier(badges, tiers, "multi", "medium", blank), { text: "DF", color: "#123456" });
    assert.equal(isHarness(tiers, "multi", "medium", blank), false);
    assert.equal(resolveTier(badges, tiers, "tieronly", "medium", blank), null);
    assert.equal(isHarness(tiers, "tieronly", "medium", blank), false);
  }

  // Unconfigured, missing, or invalid size falls back to bundle badge.
  for (const size of ["", "tiny", "SMALL", "constructor", "toString", null, undefined]) {
    assert.deepEqual(resolveTier(badges, tiers, "multi", size, "claude"), { text: "DF", color: "#123456" });
    assert.equal(isHarness(tiers, "multi", size, "claude"), false);
    assert.equal(resolveTier(badges, tiers, "tieronly", size, "codex"), null);
  }

  // Raw un-normalized invalid custom/mode falls back to bundle badge (or null when unset);
  // raw custom with legacy text + valid color ignores legacy text and keeps bundle text (or color-only).
  const rawTiers = {
    multi: {
      small: { mode: "custom", text: "<", color: "bad" },
      medium: { mode: "inherit" },
      large: { mode: "bogus" },
      xlarge: {},
    },
    tieronly: {
      small: { mode: "custom", text: "LT", color: "bad" },
      medium: { mode: "custom", text: "LT", color: "#334455" },
    },
  };
  for (const size of TIER_SIZES) {
    assert.deepEqual(resolveTier(badges, rawTiers, "multi", size, "codex"), { text: "DF", color: "#123456" });
    assert.equal(isHarness(rawTiers, "multi", size, "codex"), false);
  }
  assert.equal(resolveTier(null, rawTiers, "tieronly", "small", "codex"), null);
  const rawCase6 = resolveTier(null, rawTiers, "tieronly", "medium", "codex");
  assert.deepEqual(rawCase6, { color: "#334455" });
  assert.equal("text" in rawCase6!, false);

  // Prototype "constructor" slug must not leak when absent, and works when present as own property.
  assert.equal(resolve({}, "constructor"), null);
  assert.equal(resolveTier({}, {}, "constructor", "small", "codex"), null);
  assert.equal(isHarness({}, "constructor", "small", "codex"), false);
  const ctorBadges = { constructor: { text: "CN", color: "#123456" } };
  const ctorTiers = { constructor: { small: { mode: "harness" } } };
  assert.equal(isHarness(ctorTiers, "constructor", "small", "codex"), true);
  assert.deepEqual(resolveTier(ctorBadges, ctorTiers, "constructor", "small", "codex"), { text: "CN" });
  assert.deepEqual(resolveTier(ctorBadges, ctorTiers, "constructor", "small", ""), { text: "CN", color: "#123456" });

  // Invalid slugs (including composite slug:tier) return null / false.
  for (const badSlug of ["", "Bad-Slug", "multi:small", null]) {
    assert.equal(resolveTier(badges, tiers, badSlug, "small", "codex"), null);
    assert.equal(isHarness(tiers, badSlug, "small", "codex"), false);
  }
});

test("apply, carried, clear, and sync manage four DOM states, transitions, and data-tier-bundle-tier", () => {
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
  assert.equal(apply(el, { slug: "multi", text: "DF", color: "#eeeeee", tier: "small", title: "multi · small" }), true);
  assert.equal(span.attrs.get("data-tier-bundle"), "multi");
  assert.equal(span.attrs.get("data-tier-bundle-tier"), "small");
  assert.equal(span.attrs.get("data-hb-text"), "DF");
  assert.equal(span.attrs.get("data-hb-bg"), "1");
  assert.deepEqual(carried(el), { slug: "multi", text: "DF", color: "#eeeeee", tier: "small" });

  // Applying with invalid tier strips data-tier-bundle-tier and restores legacy shape.
  assert.equal(apply(el, { slug: "multi", text: "DF", color: "#123456", tier: "tiny" }), true);
  assert.equal(span.attrs.has("data-tier-bundle-tier"), false);
  assert.deepEqual(carried(el), { slug: "multi", text: "DF", color: "#123456" });

  // sync writes nothing when slug, badge, title, and tier all match (case-insensitive color).
  assert.equal(sync(el, "multi", { text: "DF", color: "#EEEEEE" }, "t", "small"), true);
  span.writes = 0;
  assert.equal(sync(el, "multi", { text: "DF", color: "#eeeeee" }, "t", "small"), true);
  assert.equal(span.writes, 0);

  // Transition 1: text+bg (small custom) -> text-only (medium harness with bundle badge).
  assert.equal(sync(el, "multi", { text: "DF" }, "t", "medium"), true);
  assert.equal(span.attrs.get("data-tier-bundle"), "multi");
  assert.equal(span.attrs.get("data-tier-bundle-tier"), "medium");
  assert.equal(span.attrs.get("data-hb-text"), "DF");
  assert.equal(span.attrs.has("data-hb-bg"), false);
  assert.equal(span.props.size, 0);
  const textState = carried(el);
  assert.deepEqual(textState, { slug: "multi", text: "DF", tier: "medium" });
  assert.equal("color" in textState!, false);
  span.writes = 0;
  assert.equal(sync(el, "multi", { text: "DF" }, "t", "medium"), true);
  assert.equal(span.writes, 0);

  // Transition 2: text-only -> bg-only (unset bundle + custom tier).
  assert.equal(sync(el, "tieronly", { color: "#223344" }, "t", "small"), true);
  assert.equal(span.attrs.get("data-tier-bundle"), "tieronly");
  assert.equal(span.attrs.get("data-tier-bundle-tier"), "small");
  assert.equal(span.attrs.has("data-hb-text"), false);
  assert.equal(span.attrs.get("data-hb-bg"), "1");
  assert.deepEqual([...span.props], [["--hb-bg", "#223344"], ["--hb-fg", "#ffffff"]]);
  const bgState = carried(el);
  assert.deepEqual(bgState, { slug: "tieronly", color: "#223344", tier: "small" });
  assert.equal("text" in bgState!, false);
  span.writes = 0;
  assert.equal(sync(el, "tieronly", { color: "#223344" }, "t", "small"), true);
  assert.equal(span.writes, 0);

  // Transition 3: bg-only -> text+bg (large fallback).
  assert.equal(sync(el, "multi", { text: "DF", color: "#123456" }, "t", "large"), true);
  assert.equal(span.attrs.get("data-tier-bundle"), "multi");
  assert.equal(span.attrs.get("data-tier-bundle-tier"), "large");
  assert.equal(span.attrs.get("data-hb-text"), "DF");
  assert.equal(span.attrs.get("data-hb-bg"), "1");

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

  // Stale data-hb-text or dangling data-hb-bg are cleaned up by sync instead of no-op.
  span.setAttribute("data-hb-text", "bad");
  assert.equal(sync(el, "multi", { color: "#123456" }, "t"), true);
  assert.equal(span.attrs.has("data-hb-text"), false);
  span.setAttribute("data-hb-bg", "1");
  assert.equal(sync(el, "multi", { text: "DF" }, "t"), true);
  assert.equal(span.attrs.has("data-hb-bg"), false);
  assert.equal(span.props.size, 0);

  // Transition 4: text+bg -> default (null badge) clears bundle + tier + bg, preserves data-h.
  sync(el, "multi", { text: "DF", color: "#eeeeee" }, "t", "small");
  assert.equal(sync(el, "multi", null, "t", "medium"), false);
  assert.deepEqual([...span.attrs], [["data-h", "claude"]]);
  assert.equal(span.props.size, 0);
  assert.equal(carried(el), null);

  // Stale data-tier-bundle-tier or data-hb-bg alone is cleared on null badge, then subsequent sync is a no-op.
  span.setAttribute("data-tier-bundle-tier", "medium");
  span.setAttribute("data-hb-bg", "1");
  assert.equal(sync(el, "multi", null, "t", "medium"), false);
  assert.deepEqual([...span.attrs], [["data-h", "claude"]]);
  span.writes = 0;
  assert.equal(sync(el, "multi", null, "t", "medium"), false);
  assert.equal(span.writes, 0);

  // clear() removes data-tier-bundle-tier and data-hb-bg explicitly.
  apply(el, { slug: "multi", text: "DF", color: "#eeeeee", tier: "medium" });
  clear(el);
  assert.deepEqual([...span.attrs], [["data-h", "claude"]]);
  assert.equal(span.props.size, 0);
});

test("expectedBadges supports empty maps, null/undefined rename, prune/rename COW identity, and own keys", () => {
  const empty: Badges = {};
  const bundles: BundleMap = {
    alpha: { harness: "claude", model: "m-a" },
    beta: { slots: { small: { harness: "codex", model: "m-s" } } },
  };
  assert.equal(expectedBadges(empty, bundles), empty);
  assert.equal(expectedBadges(empty, bundles, null), empty);
  assert.equal(expectedBadges(empty, bundles, undefined), empty);
  assert.equal(expectedBadges(empty, bundles, { from: "missing", to: "beta" }), empty);
  assert.deepEqual(expectedBadges(null, bundles), {});
  assert.deepEqual(expectedBadges(undefined, null), {});

  const saved: Badges = Object.freeze({
    alpha: Object.freeze({ text: "AL", color: "#123456" }),
    beta: Object.freeze({ text: "BE", color: "#ABCDEF" }),
  });
  // Unchanged inputs return exact saved identity across null/undefined/noop/unrelated rename.
  assert.equal(expectedBadges(saved, bundles), saved);
  assert.equal(expectedBadges(saved, bundles, null), saved);
  assert.equal(expectedBadges(saved, bundles, { from: "missing", to: "gamma" }), saved);
  assert.equal(expectedBadges(saved, bundles, { from: "alpha", to: "alpha" }), saved);

  // Pruned bundle creates a new map, reuses retained entries, and never mutates saved.
  const pruned = expectedBadges(saved, { alpha: { harness: "claude" } });
  assert.notEqual(pruned, saved);
  assert.deepEqual(pruned, { alpha: { text: "AL", color: "#123456" } });
  assert.equal(pruned.alpha, saved.alpha);
  assert.deepEqual(Object.keys(saved), ["alpha", "beta"]);

  // Null/empty bundles prunes everything without mutating saved.
  assert.deepEqual(expectedBadges(saved, {}), {});
  assert.deepEqual(expectedBadges(saved, null), {});
  assert.deepEqual(Object.keys(saved), ["alpha", "beta"]);

  // Rename to an existing target bundle moves entry by identity and keeps siblings by identity.
  const renamed = expectedBadges(
    saved,
    { alpha: { harness: "claude" }, beta: { harness: "codex" }, gamma: { harness: "agy" } },
    { from: "alpha", to: "gamma" },
  );
  assert.notEqual(renamed, saved);
  assert.deepEqual(renamed, {
    beta: { text: "BE", color: "#ABCDEF" },
    gamma: { text: "AL", color: "#123456" },
  });
  assert.equal(renamed.gamma, saved.alpha);
  assert.equal(renamed.beta, saved.beta);
  assert.equal("alpha" in saved, true);

  // Rename to a missing target bundle drops source without adding target.
  const droppedRename = expectedBadges(saved, bundles, { from: "alpha", to: "missing" });
  assert.notEqual(droppedRename, saved);
  assert.deepEqual(droppedRename, { beta: { text: "BE", color: "#ABCDEF" } });
  assert.equal(droppedRename.beta, saved.beta);

  // Own-keys check: prototype "constructor" is pruned unless owned by bundles.
  const ctorSaved: Badges = { constructor: { text: "CN", color: "#112233" } };
  assert.deepEqual(expectedBadges(ctorSaved, {}), {});
  assert.equal(expectedBadges(ctorSaved, { constructor: { harness: "codex" } }), ctorSaved);
});

test("expectedTiers supports empty maps, null/undefined rename, slot prune/rename COW identity, and own keys", () => {
  const empty: TierBadges = {};
  const bundles: BundleMap = {
    multi: {
      slots: {
        small: { harness: "codex", model: "m-s" },
        medium: { harness: "claude", model: "m-m" },
      },
    },
    other: {
      slots: {
        large: { harness: "agy", model: "o-l" },
      },
    },
    single: { harness: "codex", model: "s" },
  };
  assert.equal(expectedTiers(empty, bundles), empty);
  assert.equal(expectedTiers(empty, bundles, null), empty);
  assert.equal(expectedTiers(empty, bundles, undefined), empty);
  assert.deepEqual(expectedTiers(null, bundles), {});
  assert.deepEqual(expectedTiers(undefined, null), {});

  const smallEntry = Object.freeze({ mode: "harness" as const });
  const medEntry = Object.freeze({ mode: "custom" as const, color: "#AbCdEf" });
  const otherEntry = Object.freeze({ mode: "custom" as const, color: "#223344" });
  const multiSlots = Object.freeze({ small: smallEntry, medium: medEntry });
  const otherSlots = Object.freeze({ large: otherEntry });
  const saved: TierBadges = Object.freeze({ multi: multiSlots, other: otherSlots });

  // Unchanged inputs return exact saved identity across null/undefined/noop/unrelated rename.
  assert.equal(expectedTiers(saved, bundles), saved);
  assert.equal(expectedTiers(saved, bundles, null), saved);
  assert.equal(expectedTiers(saved, bundles, { from: "missing", to: "next" }), saved);
  assert.equal(expectedTiers(saved, bundles, { from: "multi", to: "multi" }), saved);

  // Empty slot map on saved is pruned even when the bundle exists.
  assert.deepEqual(expectedTiers({ multi: {} }, bundles), {});

  // Removing a single slot creates a new slot map for multi, reuses retained entry & sibling slot map.
  const slotPruned = expectedTiers(saved, {
    multi: { slots: { small: { harness: "codex" }, medium: null } },
    other: { slots: { large: { harness: "agy" } } },
  });
  assert.notEqual(slotPruned, saved);
  assert.notEqual(slotPruned.multi, saved.multi);
  assert.equal(slotPruned.multi?.small, smallEntry);
  assert.equal(slotPruned.other, otherSlots);
  assert.deepEqual(slotPruned, { multi: { small: { mode: "harness" } }, other: { large: { mode: "custom", color: "#223344" } } });
  assert.deepEqual(Object.keys(saved.multi!), ["small", "medium"]);

  // Converting multi to single-slot drops its tier overrides while reusing unaffected bundles.
  const bundlePruned = expectedTiers(saved, {
    multi: { harness: "codex" },
    other: { slots: { large: { harness: "agy" } } },
  });
  assert.notEqual(bundlePruned, saved);
  assert.equal("multi" in bundlePruned, false);
  assert.equal(bundlePruned.other, otherSlots);

  // Renaming when all slots survive reuses the entire slot map by identity.
  const fullRenamed = expectedTiers(
    saved,
    {
      renamed: { slots: { small: { harness: "codex" }, medium: { harness: "claude" } } },
      other: { slots: { large: { harness: "agy" } } },
    },
    { from: "multi", to: "renamed" },
  );
  assert.notEqual(fullRenamed, saved);
  assert.equal(fullRenamed.renamed, multiSlots);
  assert.equal(fullRenamed.other, otherSlots);
  assert.equal("multi" in saved, true);

  // Renaming when only a subset of slots exists on target prunes cleanly without mutating saved.
  const partialRenamed = expectedTiers(
    saved,
    {
      renamed: { slots: { small: { harness: "codex" } } },
      other: { slots: { large: { harness: "agy" } } },
    },
    { from: "multi", to: "renamed" },
  );
  assert.notEqual(partialRenamed, saved);
  assert.notEqual(partialRenamed.renamed, multiSlots);
  assert.equal(partialRenamed.renamed?.small, smallEntry);
  assert.equal("medium" in (partialRenamed.renamed ?? {}), false);
  assert.equal(partialRenamed.other, otherSlots);

  // Renaming to a single-slot or absent bundle drops source tiers.
  const singleRenamed = expectedTiers(saved, { ...bundles, dest: { harness: "codex" } }, { from: "multi", to: "dest" });
  assert.deepEqual(singleRenamed, { other: { large: { mode: "custom", color: "#223344" } } });
  assert.equal(singleRenamed.other, otherSlots);

  // Own-keys check: prototype "constructor" is ignored as both bundle slug and slot size.
  const ctorTiers: TierBadges = { constructor: { small: { mode: "harness" as const } } };
  assert.deepEqual(expectedTiers(ctorTiers, {}), {});
  assert.equal(expectedTiers(ctorTiers, { constructor: { slots: { small: { harness: "codex" } } } }), ctorTiers);
});

test("sameBadges and sameTiers compare own keys without sorting, ignore color case and tier text", () => {
  // Empty / null / undefined equivalence and identity.
  assert.equal(sameBadges({}, {}), true);
  assert.equal(sameBadges(null, undefined), true);
  assert.equal(sameBadges({}, null), true);
  assert.equal(sameTiers({}, {}), true);
  assert.equal(sameTiers(null, undefined), true);
  assert.equal(sameTiers({}, null), true);

  // Badge comparison: insertion order independent, color case-insensitive, text case-sensitive.
  const b1: Badges = {
    alpha: { text: "AL", color: "#AbCdEf" },
    beta: { text: "BE", color: "#112233" },
  };
  const b2: Badges = {
    beta: { text: "BE", color: "#112233" },
    alpha: { text: "AL", color: "#abcdef" },
  };
  assert.equal(sameBadges(b1, b1), true);
  assert.equal(sameBadges(b1, b2), true);
  assert.equal(sameBadges(b1, { alpha: { text: "al", color: "#abcdef" }, beta: b1.beta! }), false);
  assert.equal(sameBadges(b1, { alpha: { text: "AL", color: "#000000" }, beta: b1.beta! }), false);
  assert.equal(sameBadges(b1, { alpha: b1.alpha! }), false);
  assert.equal(sameBadges({ constructor: { text: "CN", color: "#123456" } }, {}), false);
  assert.equal(
    sameBadges({ constructor: { text: "CN", color: "#123456" } }, { constructor: { text: "CN", color: "#123456" } }),
    true,
  );

  // Tier comparison: insertion order independent, color case-insensitive, legacy tier text ignored.
  const t1: TierBadges = {
    alpha: {
      small: { mode: "harness" },
      medium: { mode: "custom", color: "#AbCdEf" },
    },
    beta: {
      large: { mode: "custom", color: "#123456" },
    },
  };
  const t2: TierBadges = {
    beta: {
      large: { mode: "custom", color: "#123456" },
    },
    alpha: {
      medium: { mode: "custom", color: "#abcdef" },
      small: { mode: "harness" },
    },
  };
  assert.equal(sameTiers(t1, t1), true);
  assert.equal(sameTiers(t1, t2), true);

  // Legacy tier text property attached at runtime does not affect equality.
  const legacyText = {
    alpha: {
      small: { mode: "harness", text: "S1" },
      medium: { mode: "custom", text: "M2", color: "#abcdef" },
    },
    beta: {
      large: { mode: "custom", text: "L3", color: "#123456" },
    },
  } as unknown as TierBadges;
  assert.equal(sameTiers(t1, legacyText), true);

  // Mode, color, slot key, and prototype key mismatches return false.
  assert.equal(
    sameTiers(t1, {
      alpha: { small: { mode: "custom", color: "#123456" }, medium: t1.alpha!.medium },
      beta: t1.beta!,
    }),
    false,
  );
  assert.equal(
    sameTiers(t1, {
      alpha: { small: { mode: "harness" }, medium: { mode: "custom", color: "#654321" } },
      beta: t1.beta!,
    }),
    false,
  );
  assert.equal(sameTiers(t1, { alpha: { small: { mode: "harness" } }, beta: t1.beta! }), false);
  assert.equal(sameTiers({ constructor: { small: { mode: "harness" as const } } }, {}), false);
  assert.equal(
    sameTiers({ constructor: { small: { mode: "harness" as const } } }, { other: { small: { mode: "harness" } } }),
    false,
  );
  assert.equal(
    sameTiers({ alpha: { constructor: { mode: "harness" } } } as unknown as TierBadges, { alpha: {} }),
    false,
  );
});

test("stageBadges immutably handles saved vs edited, preserve, clear, and rename", () => {
  const alphaBadge = Object.freeze({ text: "AL", color: "#ABCDEF" });
  const betaBadge = Object.freeze({ text: "BE", color: "#112233" });
  const savedBadges: Badges = Object.freeze({ alpha: alphaBadge, beta: betaBadge });

  const alphaSmall = Object.freeze({ mode: "harness" as const });
  const alphaMed = Object.freeze({ mode: "custom" as const, color: "#ABCDEF" });
  const alphaSlots = Object.freeze({ small: alphaSmall, medium: alphaMed });
  const betaSlots = Object.freeze({ large: Object.freeze({ mode: "custom" as const, color: "#223344" }) });
  const savedTiers: TierBadges = Object.freeze({ alpha: alphaSlots, beta: betaSlots });

  // Saved vs edited match (including hex case difference and legacy tier text): exact identity preserved.
  const caseMatch = stageBadges(
    savedBadges,
    savedTiers,
    "alpha",
    "alpha",
    { text: "AL", color: "#abcdef" },
    { small: { mode: "harness", text: "XX" }, medium: { mode: "custom", text: "M2", color: "#abcdef" } },
  );
  assert.equal(caseMatch.badges, savedBadges);
  assert.equal(caseMatch.tierBadges, savedTiers);

  // Preserve mode (undefined badge and undefined tiers) on same name returns exact identity.
  const preservedSame = stageBadges(savedBadges, savedTiers, "alpha", "alpha", undefined, undefined);
  assert.equal(preservedSame.badges, savedBadges);
  assert.equal(preservedSame.tierBadges, savedTiers);

  // Edit badge only (tiers preserved via undefined): tierBadges keeps identity; sibling badge keeps identity.
  const badgeEdited = stageBadges(savedBadges, savedTiers, "alpha", "alpha", { text: "AX", color: "#123456" }, undefined);
  assert.notEqual(badgeEdited.badges, savedBadges);
  assert.equal(badgeEdited.tierBadges, savedTiers);
  assert.equal(badgeEdited.badges.beta, betaBadge);
  assert.deepEqual(badgeEdited.badges.alpha, { text: "AX", color: "#123456" });

  // Edit one tier slot only (badge preserved via undefined): badges keeps identity; unchanged slot and sibling keep identity.
  const tierEdited = stageBadges(
    savedBadges,
    savedTiers,
    "alpha",
    "alpha",
    undefined,
    { small: { mode: "harness" }, medium: { mode: "custom", color: "#1d7348" } },
  );
  assert.equal(tierEdited.badges, savedBadges);
  assert.notEqual(tierEdited.tierBadges, savedTiers);
  assert.equal(tierEdited.tierBadges.beta, betaSlots);
  assert.equal(tierEdited.tierBadges.alpha?.small, alphaSmall);
  assert.deepEqual(tierEdited.tierBadges.alpha?.medium, { mode: "custom", color: "#1d7348" });

  // Clear badge (null) while preserving tiers, and clear tiers (null or inherit-only) while preserving badge.
  const badgeCleared = stageBadges(savedBadges, savedTiers, "alpha", "alpha", null, undefined);
  assert.equal("alpha" in badgeCleared.badges, false);
  assert.equal(badgeCleared.badges.beta, betaBadge);
  assert.equal(badgeCleared.tierBadges, savedTiers);

  const tiersCleared = stageBadges(savedBadges, savedTiers, "alpha", "alpha", undefined, { small: { mode: "inherit" } });
  assert.equal(tiersCleared.badges, savedBadges);
  assert.equal("alpha" in tiersCleared.tierBadges, false);
  assert.equal(tiersCleared.tierBadges.beta, betaSlots);

  // Clearing an already-absent entry is a no-op by identity.
  const clearMissing = stageBadges(savedBadges, savedTiers, "missing", "missing", null, null);
  assert.equal(clearMissing.badges, savedBadges);
  assert.equal(clearMissing.tierBadges, savedTiers);

  // Rename with preserve (undefined) moves both entries by identity without mutating saved maps.
  const renamedPreserve = stageBadges(savedBadges, savedTiers, "alpha", "gamma", undefined, undefined);
  assert.notEqual(renamedPreserve.badges, savedBadges);
  assert.notEqual(renamedPreserve.tierBadges, savedTiers);
  assert.equal("alpha" in renamedPreserve.badges, false);
  assert.equal("alpha" in renamedPreserve.tierBadges, false);
  assert.equal(renamedPreserve.badges.gamma, alphaBadge);
  assert.equal(renamedPreserve.badges.beta, betaBadge);
  assert.equal(renamedPreserve.tierBadges.gamma, alphaSlots);
  assert.equal(renamedPreserve.tierBadges.beta, betaSlots);
  assert.equal("alpha" in savedBadges, true);
  assert.equal("alpha" in savedTiers, true);

  // Rename + clear badge + edit tiers in one call.
  const renameMixed = stageBadges(
    savedBadges,
    savedTiers,
    "alpha",
    "gamma",
    null,
    { small: { mode: "harness" } },
  );
  assert.equal("alpha" in renameMixed.badges, false);
  assert.equal("gamma" in renameMixed.badges, false);
  assert.equal(renameMixed.badges.beta, betaBadge);
  assert.equal("alpha" in renameMixed.tierBadges, false);
  assert.equal(renameMixed.tierBadges.gamma?.small, alphaSmall);
  assert.deepEqual(renameMixed.tierBadges.gamma, { small: { mode: "harness" } });
  assert.equal(renameMixed.tierBadges.beta, betaSlots);

  // New bundle creation and null/undefined maps + prototype-safe keys.
  const created = stageBadges(null, undefined, "", "constructor", { text: "CN", color: "#2457c5" }, { small: { mode: "custom", color: "#1d7348" } });
  assert.equal(Object.hasOwn(created.badges, "constructor"), true);
  assert.deepEqual(created.badges.constructor, { text: "CN", color: "#2457c5" });
  assert.deepEqual(created.tierBadges.constructor, { small: { mode: "custom", color: "#1d7348" } });

  // Deleting via empty finalName drops orig without touching sibling.
  const deleted = stageBadges(savedBadges, savedTiers, "alpha", "", undefined, undefined);
  assert.deepEqual(deleted.badges, { beta: betaBadge });
  assert.deepEqual(deleted.tierBadges, { beta: betaSlots });
});

test("displayHarness and displayTierToken format exact pi-rpc surfaces while preserving canonical values, retired pi, and arbitrary aliases/bundles", () => {
  assert.equal(displayHarness("pi-rpc"), "Pi");
  for (const unchanged of ["pi", "codex", "claude", "agy", "werk", "", "pi-rpc-custom", "my-pi-rpc", "PI-RPC"]) {
    assert.equal(displayHarness(unchanged), unchanged, unchanged);
  }

  assert.equal(displayTierToken("pi-rpc.*"), "pi.*");
  for (const size of TIER_SIZES) {
    assert.equal(displayTierToken(`pi-rpc.${size}`), `pi.${size}`, size);
  }
  for (const preserved of [
    "pi.small",
    "pi.*",
    "pi-rpc",
    "pi-rpc.",
    "pi-rpc.tiny",
    "pi-rpc.SMALL",
    "pi-rpc.light",
    "pi-rpc.custom",
    "pi-rpc-custom.small",
    "pi-rpc:small",
    "codex.small",
    "my-bundle",
    "my-bundle:small",
    "@caller.small",
    "@lead.*",
    "",
  ]) {
    assert.equal(displayTierToken(preserved), preserved, preserved);
  }

  const span = fakeSpan();
  const el = span as unknown as HTMLElement;
  span.setAttribute("data-h", "pi-rpc");
  assert.equal(apply(el, { slug: "pi-bundle", text: "PB", color: "#2457c5", harness: "pi-rpc", title: "pi-bundle bundle · runs on Pi" }), true);
  assert.equal(span.attrs.get("data-h"), "pi-rpc");
  assert.equal(span.attrs.get("data-tier-bundle"), "pi-bundle");
  assert.equal(span.attrs.get("title"), "pi-bundle bundle · runs on Pi");
  assert.equal(sync(el, "pi-bundle", { text: "PB", color: "#2457c5" }, "pi-bundle bundle · runs on Pi", "small"), true);
  assert.equal(span.attrs.get("data-h"), "pi-rpc");
  assert.equal(span.attrs.get("data-tier-bundle-tier"), "small");
});
