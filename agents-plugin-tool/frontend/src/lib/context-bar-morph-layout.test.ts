import test from "node:test";
import assert from "node:assert/strict";
import {
  ABSENT,
  CHIP_INSET,
  MIN_GAP,
  RO_LEAD,
  RO_TRAIL,
  defaultReadout,
  freeReadout,
  gutterSpan,
  planThresholds,
  thBox,
  TH_HARD_RIGHT,
  TH_SOFT_LEAD,
  inkFor,
  labelSpan,
  layoutBar,
  orAbsent,
  parseCssColor,
  pickFit,
  planBar,
  planScrub,
  readoutWidth,
  segmentReadout,
  verifyLayout,
} from "./context-bar-morph-layout.ts";
import type { BarFigures, FontKind, Measure, ReadoutVariant, SegmentInput } from "./context-bar-morph-layout.ts";

// A deterministic font model: every glyph of a role is the same width.
const PER: Record<FontKind, number> = { name: 6.5, pct: 6.5, sub: 6, cname: 6, cpct: 6.5, ctok: 6, ro: 6, robig: 8, romono: 6.6, th: 5.5, thb: 6 };
const measure: Measure = (text, kind) => [...text].length * PER[kind];

function seg(key: string, name: string, tokens: number, total: number): SegmentInput {
  const pct = Math.round((tokens / total) * 100);
  const short = tokens >= 1000 ? (tokens / 1000).toFixed(1) + "K" : String(tokens);
  return { key, name, tokens, pctText: pct === 0 ? "<1%" : pct + "%", tokText: "~" + short, tokShort: short };
}

function mix(total: number, shares: Array<[string, string, number]>): SegmentInput[] {
  return shares.map(([key, name, share]) => seg(key, name, Math.round(total * share), total));
}

const TYPICAL = mix(142_609, [
  ["base", "Base", 0.52],
  ["ws", "ws tools", 0.21],
  ["file", "Files", 0.12],
  ["exec", "Exec", 0.06],
  ["agent", "Agents", 0.04],
  ["mailbox", "Mail", 0.025],
  ["ws_prompt", "ws prompt", 0.015],
  ["other", "Other", 0.01],
]);

const FIG: BarFigures = { pct: "47%", tokens: "142,609 / 300K", known: true, used: 142_609, track: 300_000, soft: 200_000 };

test("wide segments carry inline labels; narrow ones are demoted to callouts", () => {
  const plan = planBar(1000, 0.475, TYPICAL, measure);
  const byKey = new Map(plan.segs.map((s) => [s.key, s]));
  assert.equal(byKey.get("base")!.tier, "a");
  for (const k of ["mailbox", "ws_prompt", "other"]) assert.equal(byKey.get(k)!.tier, null, k + " demoted");
  const demoted = plan.segs.filter((s) => !s.tier).map((s) => s.key).sort();
  const called = [...plan.lanes.top, ...plan.lanes.bot].map((c) => c.seg.key).sort();
  assert.deepEqual(called, demoted, "every demoted segment has exactly one callout");
  for (const s of plan.segs) {
    const span = labelSpan(s);
    if (span) assert.ok(span.x0 >= s.x0 - 0.01 && span.x1 <= s.x1 + 0.01, s.key + " label inside its segment");
  }
  assert.ok(Math.abs(plan.segs.at(-1)!.x1 - plan.fillEnd) < 0.01, "segments tile the fill");
});

test("callouts alternate top/bottom left to right without overlap or crossing", () => {
  for (const W of [600, 760, 960, 1280, 1600]) {
    const L = layoutBar({ W, fillFrac: 0.475, softFrac: 2 / 3, softLabelW: 60, hardLabelW: 110, segs: TYPICAL, readout: defaultReadout(FIG), measure });
    const order = [...L.plan.lanes.top.map((c) => ({ c, lane: "top" })), ...L.plan.lanes.bot.map((c) => ({ c, lane: "bot" }))].sort((a, b) => a.c.ax - b.c.ax);
    order.forEach((o, i) => assert.equal(o.lane, i % 2 === 0 ? "top" : "bot", "W=" + W + " callout " + i + " lane"));
    const v = verifyLayout(L);
    assert.deepEqual(v.issues, [], "W=" + W);
    if (v.minGap !== null) assert.ok(v.minGap >= MIN_GAP, "W=" + W + " min gap " + v.minGap);
  }
});

test("a crowded tail of slivers still places cleanly", () => {
  const total = 120_000;
  const segs = mix(total, [["base", "Base", 0.9], ["ws", "ws tools", 0.02], ["file", "Files", 0.02], ["exec", "Exec", 0.02], ["agent", "Agents", 0.015], ["mailbox", "Mail", 0.01], ["ws_prompt", "ws prompt", 0.01], ["other", "Other", 0.005]]);
  for (const W of [760, 960, 1280]) {
    const L = layoutBar({ W, fillFrac: 0.4, softFrac: 2 / 3, softLabelW: 60, hardLabelW: 110, segs, readout: defaultReadout(FIG), measure });
    assert.ok(L.plan.lanes.top.length + L.plan.lanes.bot.length >= 5, "slivers become callouts");
    assert.deepEqual(verifyLayout(L).issues, [], "W=" + W);
  }
});

test("pickFit takes the richest variant that fits, else the narrowest flagged as not fitting", () => {
  const variants = defaultReadout(FIG);
  const widths = variants.map((v) => readoutWidth(v, measure));
  assert.ok(widths[0]! > widths[1]! && widths[1]! > widths[2]!);
  assert.deepEqual(pickFit(variants, widths[0]!, measure), { index: 0, width: widths[0], fits: true });
  assert.deepEqual(pickFit(variants, widths[0]! - 1, measure), { index: 1, width: widths[1], fits: true });
  assert.deepEqual(pickFit(variants, widths[2]!, measure), { index: 2, width: widths[2], fits: true });
  assert.deepEqual(pickFit(variants, widths[2]! - 1, measure), { index: 2, width: widths[2], fits: false });
  const sw: ReadoutVariant = [{ text: "", kind: "ro", role: "swatch" }, { text: "abc", kind: "ro" }];
  assert.equal(readoutWidth(sw, measure), 8 + 6 + 18);
});

test("the gutter runs from the fill end to the soft marker, or to the hard label once past soft", () => {
  const g = (W: number, fillEnd: number, softFrac: number | null, softW: number, hardW: number) => gutterSpan(W, fillEnd, planThresholds(W, fillEnd, softFrac, softW, hardW));
  assert.deepEqual(g(1000, 400, 2 / 3, 60, 110), { x0: 400 + RO_LEAD, x1: 1000 * (2 / 3) - RO_TRAIL });
  assert.deepEqual(g(1000, 700, 2 / 3, 60, 110), { x0: 700 + RO_LEAD, x1: 1000 - (10 + 110 + RO_TRAIL) });
  assert.deepEqual(g(1000, 300, null, 0, 0), { x0: 300 + RO_LEAD, x1: 1000 - RO_TRAIL });
  // Fill just past the soft marker with its label still showing: the gutter starts past the label.
  const past = planThresholds(1000, 670, 2 / 3, 60, 110);
  assert.equal(past.soft!.covered, false);
  assert.deepEqual(gutterSpan(1000, 670, past), { x0: past.soft!.x1 + RO_LEAD, x1: 1000 - (10 + 110 + RO_TRAIL) });
  const L = layoutBar({ W: 1000, fillFrac: 0.475, softFrac: 2 / 3, softLabelW: 60, hardLabelW: 110, segs: TYPICAL, readout: defaultReadout(FIG), measure });
  assert.equal(L.readout.mode, "gutter");
  assert.equal(L.readout.index, 0);
  assert.equal(L.softCovered, false);
});

test("high fill turns the readout into a chip inside the fill and demotes labels under it", () => {
  const fig: BarFigures = { ...FIG, pct: "93%", tokens: "279,000 / 300K", used: 279_000 };
  const segs = mix(279_000, [["base", "Base", 0.3], ["ws", "ws tools", 0.25], ["file", "Files", 0.2], ["exec", "Exec", 0.15], ["agent", "Agents", 0.1]]);
  const variants = defaultReadout(fig);
  const narrowest = readoutWidth(variants[variants.length - 1]!, measure);
  let chips = 0;
  for (const W of [760, 960, 1280]) {
    for (const fillFrac of [0.85, 0.93, 1]) {
      const L = layoutBar({ W, fillFrac, softFrac: 2 / 3, softLabelW: 60, hardLabelW: 110, segs, readout: variants, measure });
      const tag = "W=" + W + " fill=" + fillFrac;
      const g = gutterSpan(W, W * fillFrac, planThresholds(W, W * fillFrac, 2 / 3, 60, 110));
      if (narrowest <= g.x1 - g.x0) {
        // A wide bar still has room past the fill: the readout stays in the gutter.
        assert.equal(L.readout.mode, "gutter", tag);
        assert.deepEqual(verifyLayout(L).issues, [], tag);
        continue;
      }
      chips++;
      assert.equal(L.readout.mode, "chip", tag);
      assert.ok(Math.abs(L.readout.x1 - (W * fillFrac - CHIP_INSET)) < 0.01, tag + " chip right-aligned in the fill");
      assert.equal(L.softCovered, true, tag + " soft label covered");
      for (const s of L.plan.segs) {
        const span = labelSpan(s);
        if (span) assert.ok(span.x1 <= L.readout.x0 || span.x0 >= L.readout.x1, tag + " " + s.key + " clear of the chip");
      }
      const last = L.plan.segs.at(-1)!;
      assert.equal(last.tier, null, tag + " the label under the chip is demoted");
      assert.ok([...L.plan.lanes.top, ...L.plan.lanes.bot].some((c) => c.seg.key === last.key), tag + " and called out");
      assert.deepEqual(verifyLayout(L).issues, [], tag);
    }
  }
  assert.ok(chips >= 8, "chip in " + chips + " of 9 high-fill cases");
});

test("absent figures render as placeholders, never zeros", () => {
  assert.equal(orAbsent(""), ABSENT);
  assert.equal(orAbsent("  "), ABSENT);
  assert.equal(orAbsent(undefined), ABSENT);
  assert.equal(orAbsent("$1.20"), "$1.20");
  const unknown: BarFigures = { pct: "?", tokens: "", known: false, used: 0, track: 0, soft: 0 };
  const v = defaultReadout(unknown);
  assert.deepEqual(v[0]!.map((p) => p.text), ["?", ABSENT]);
  assert.deepEqual(v[1]!.map((p) => p.text), ["?", ABSENT]);
  assert.equal(freeReadout(unknown, "free", "to soft"), null);
  const free = freeReadout(FIG, "free", "to soft")!;
  assert.deepEqual(free[0]!.map((p) => p.text), ["free", "157,391", "·", "to soft", "57.4K"]);
  const past = freeReadout({ ...FIG, used: 250_000 }, "free", "to soft")!;
  assert.deepEqual(past[0]!.map((p) => p.text), ["free", "50,000"]);
  assert.deepEqual(segmentReadout(TYPICAL[0]!)[0]!.map((p) => p.role ?? p.text), ["swatch", "Base", "sep", "~74.2K", "sep", "52%"]);
});

test("inline ink takes the higher WCAG contrast", () => {
  assert.deepEqual(parseCssColor("rgb(240, 141, 185)"), [240, 141, 185]);
  assert.deepEqual(parseCssColor("rgba(1, 2, 3, 0.5)"), [1, 2, 3]);
  const srgb = parseCssColor("color(srgb 0.5 0.25 1)")!;
  assert.deepEqual(srgb.map((c) => Math.round(c)), [128, 64, 255]);
  assert.equal(parseCssColor("transparent"), null);
  assert.equal(inkFor([240, 141, 185]), "ink-d");
  assert.equal(inkFor([255, 214, 102]), "ink-d");
  assert.equal(inkFor([40, 60, 140]), "ink-l");
  assert.equal(inkFor([90, 90, 96]), "ink-l");
});

test("scrub re-plans the readout: chip fallback demotes intersecting labels, a fitting variant stays inline", () => {
  const W = 760;
  const fig: BarFigures = { pct: "55%", tokens: "165,000 / 300K", known: true, used: 165_000, track: 300_000, soft: 183_300 };
  const segs = mix(165_000, [["base", "Base", 0.4], ["ws", "ws tools", 0.3], ["file", "Files", 0.2], ["exec", "Exec", 0.1]]);
  const base = { W, fillFrac: 0.55, softFrac: 0.611, softLabelW: 40, hardLabelW: 0, segs, readout: defaultReadout(fig), measure };
  const rest = layoutBar(base);
  assert.equal(rest.readout.mode, "gutter", "default 55% fits the gutter");
  assert.equal(rest.readout.fits, true);
  const last = rest.plan.segs.at(-1)!;
  assert.ok(last.tier, "the last segment keeps an inline label at rest");

  const scrub = planScrub(base, rest, segmentReadout(last.input));
  assert.equal(scrub.scrubbed, true);
  const L = scrub.layout;
  assert.equal(L.readout.mode, "chip", "the segment readout falls back to the chip");
  assert.equal(L.readout.fits, true);
  assert.ok(L.readout.x0 >= 0 && L.readout.x1 <= L.plan.fillEnd + 0.01);
  for (const s of L.plan.segs) {
    const span = labelSpan(s);
    if (span) assert.ok(span.x1 <= L.readout.x0 || span.x0 >= L.readout.x1, s.key + " clear of the chip");
  }
  assert.equal(L.plan.segs.at(-1)!.tier, null, "the intersecting label is demoted");
  assert.ok([...L.plan.lanes.top, ...L.plan.lanes.bot].some((c) => c.seg.key === last.key), "and called out");
  assert.deepEqual(verifyLayout(L).issues, []);

  // A wide gutter (fill 30%) holds the short scrub readout inline.
  const low = { ...base, fillFrac: 0.3 };
  const lowRest = layoutBar(low);
  const inline = planScrub(low, lowRest, segmentReadout(segs[0]!));
  assert.equal(inline.scrubbed, true);
  assert.equal(inline.layout.readout.mode, "gutter");
  assert.equal(inline.layout.readout.fits, true);
  assert.ok(inline.layout.readout.width <= inline.layout.readout.x1 - inline.layout.readout.x0);

  // Nothing fits even the chip: the resting layout is kept, never a clipped readout.
  const tiny = { ...base, W: 60, fillFrac: 0.1 };
  const tinyRest = layoutBar(tiny);
  const kept = planScrub(tiny, tinyRest, segmentReadout(segs[0]!));
  assert.equal(kept.scrubbed, false);
  assert.equal(kept.layout, tinyRest);
});

// ---- threshold labels (soft above hard when one row cannot hold both) ----

// Hangul is about 1.7x a Latin glyph of the same role in the dashboard fonts.
const measureKo: Measure = (text, kind) => [...text].reduce((w, ch) => w + PER[kind] * (ch.codePointAt(0)! >= 0x1100 ? 1.7 : 1), 0);

// The reported popup: Korean labels, soft at 87.5% of the hard 206,720 track,
// the hard label carrying the appended window ("하드 206,720 · 창 258,400").
const KO_SOFT_W = 76;
const KO_HARD_W = 132;
const KO_FIG: BarFigures = { pct: "17%", tokens: "35,911 / 206,720", known: true, used: 35_911, track: 206_720, soft: 180_880 };
const KO_SEGS = mix(35_911, [["ws_prompt", "ws 지침", 0.5], ["base", "기본", 0.47], ["ws", "ws 도구", 0.02], ["mailbox", "메일", 0.01]]);
const koInput = (W: number, fillFrac: number, softFrac = 180_880 / 206_720, softLabelW = KO_SOFT_W, hardLabelW = KO_HARD_W) =>
  ({ W, fillFrac, softFrac, softLabelW, hardLabelW, segs: KO_SEGS, readout: defaultReadout(KO_FIG), measure: measureKo });
const thIssues = (L: ReturnType<typeof layoutBar>) => verifyLayout(L).issues.filter((i) => /threshold|readout/.test(i));

test("regression: the reported soft and hard + window labels stack instead of overlapping", () => {
  const W = 667;
  const base = koInput(W, 35_911 / 206_720);
  const L = layoutBar(base);
  const softX = W * (180_880 / 206_720);
  // The pre-fix single row: soft TH_SOFT_LEAD past its marker, hard TH_HARD_RIGHT from the end.
  const naive = { ...L, th: { ...L.th, stacked: false, soft: { x0: softX + TH_SOFT_LEAD, x1: softX + TH_SOFT_LEAD + KO_SOFT_W, row: "mid" as const, covered: false }, hard: { ...L.th.hard!, row: "mid" as const } } };
  const before = verifyLayout(naive).issues;
  assert.ok(before.includes("threshold labels collide"), "pre-fix placement collides: " + before.join("; "));
  assert.ok(before.includes("soft threshold label clipped"), "pre-fix soft label runs off the bar: " + before.join("; "));

  const th = L.th;
  assert.equal(th.stacked, true);
  assert.equal(th.soft!.row, "hi");
  assert.equal(th.hard!.row, "lo");
  assert.ok(Math.abs(th.soft!.x1 - (softX - TH_SOFT_LEAD)) < 0.01, "soft flips before its marker rather than clip");
  assert.ok(Math.abs(th.hard!.x1 - (W - TH_HARD_RIGHT)) < 0.01, "hard keeps its inset");
  const sb = thBox(th.soft!), hb = thBox(th.hard!);
  assert.ok(sb.y1 <= hb.y0 && sb.y0 >= 0 && hb.y1 <= 30, "rows are disjoint inside the 30px bar " + JSON.stringify([sb, hb]));
  assert.ok(L.readout.x1 <= th.soft!.x0 - RO_TRAIL + 0.01, "the readout stops short of the soft label");
  assert.deepEqual(verifyLayout(L).issues, []);

  // Scrubbing the free track ("여유 170,809 · 소프트까지 145K") and every segment keeps the same labels clear.
  const free = freeReadout(KO_FIG, "여유", "소프트까지")!;
  assert.deepEqual(free[0]!.map((p) => p.text), ["여유", "170,809", "·", "소프트까지", "145K"]);
  for (const variants of [free, ...KO_SEGS.map(segmentReadout)]) {
    const sc = planScrub(base, L, variants);
    assert.deepEqual(sc.layout.th, th, "scrub keeps the threshold plan");
    assert.deepEqual(verifyLayout(sc.layout).issues, [], variants[0]!.map((p) => p.text).join(" "));
  }
});

test("labels that clear each other by RO_TRAIL keep the single centred row", () => {
  const L = layoutBar({ W: 1280, fillFrac: 0.475, softFrac: 2 / 3, softLabelW: 60, hardLabelW: 110, segs: TYPICAL, readout: defaultReadout(FIG), measure });
  assert.equal(L.th.stacked, false);
  assert.equal(L.th.soft!.row, "mid");
  assert.equal(L.th.hard!.row, "mid");
  assert.ok(Math.abs(L.th.soft!.x0 - (1280 * (2 / 3) + TH_SOFT_LEAD)) < 0.01, "soft stays past its marker");
  assert.ok(L.th.hard!.x0 - L.th.soft!.x1 >= RO_TRAIL);
  assert.deepEqual(verifyLayout(L).issues, []);
  // The reported Korean labels too, once the bar is wide enough.
  const wide = layoutBar(koInput(1600, 0.3, 0.6));
  assert.equal(wide.th.stacked, false);
  assert.deepEqual(verifyLayout(wide).issues, []);
});

test("threshold labels stay clear from narrow to wide at every fill, honouring the covered rule and the chip", () => {
  let stacked = 0, single = 0, chips = 0;
  for (const W of [360, 480, 600, 667, 760, 960, 1280]) {
    for (const softFrac of [0.6, 0.875, 0.95]) {
      for (const [sw, hw] of [[KO_SOFT_W, KO_HARD_W], [60, 110]] as const) {
        for (let f = 0; f <= 100; f++) {
          const base = koInput(W, f / 100, softFrac, sw, hw);
          const L = layoutBar(base);
          const tag = `W=${W} soft=${softFrac} labels=${sw}/${hw} fill=${f}%`;
          assert.deepEqual(thIssues(L), [], tag);
          const fillEnd = W * f / 100;
          const { soft, hard } = L.th;
          assert.equal(soft!.covered, fillEnd > soft!.x0 - 2, tag + " soft covered once the fill reaches it");
          assert.equal(hard!.covered, fillEnd > hard!.x0 - 4, tag + " hard covered once the fill reaches it");
          assert.equal(L.softCovered, soft!.covered, tag);
          assert.equal(L.hardCovered, hard!.covered, tag);
          const close = soft!.x0 < hard!.x1 + RO_TRAIL && hard!.x0 < soft!.x1 + RO_TRAIL;
          assert.equal(L.th.stacked, !soft!.covered && !hard!.covered && close, tag + " stacks only when both show and crowd");
          if (L.th.stacked) stacked++; else if (!soft!.covered && !hard!.covered) single++;
          if (L.readout.mode === "chip") chips++;
          // Scrub over a segment re-plans only the readout; the labels stay put and clear.
          if (f % 10 === 5 && f > 0) {
            const sc = planScrub(base, L, segmentReadout(KO_SEGS[0]!));
            assert.deepEqual(sc.layout.th, L.th, tag + " scrub");
            assert.deepEqual(thIssues(sc.layout), [], tag + " scrub");
          }
        }
      }
    }
  }
  assert.ok(stacked > 100 && single > 100 && chips > 100, JSON.stringify({ stacked, single, chips }));
});

test("high fill covers both labels and keeps the in-fill chip", () => {
  for (const W of [600, 760, 1280]) {
    for (const fillFrac of [0.93, 0.97, 1]) {
      const L = layoutBar(koInput(W, fillFrac));
      const tag = "W=" + W + " fill=" + fillFrac;
      assert.equal(L.softCovered, true, tag);
      assert.equal(L.hardCovered, true, tag);
      assert.equal(L.th.stacked, false, tag);
      assert.equal(L.readout.mode, "chip", tag);
      assert.deepEqual(thIssues(L), [], tag);
    }
  }
});
