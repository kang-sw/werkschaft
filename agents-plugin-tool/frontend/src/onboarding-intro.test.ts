import assert from "node:assert/strict";
import {test} from "node:test";
import {
  clock, fallbackURL, hasStrip, idleControls, initialSelection, normalizeManifest, switchCC, switchVideo,
} from "./lib/onboarding-intro.ts";

const locales = ["en", "ko", "ja", "zh-Hans", "zh-Hant", "es", "fr", "de", "pt-BR", "ru", "it"];
const asset = "/api/onboarding/intro/asset?path=";
const release = "https://github.com/kang-sw/werkschaft/releases/download/";

function variant(dub: string, captions: string[]) {
  const file = "tour-" + dub + ".mp4";
  return {
    durationSec: 325,
    poster: asset + "posters%2Ftour-" + dub + ".jpg",
    media: {type: "video/mp4", releaseTag: "media-1", file, src: release + "media-1/" + file},
    captions: captions.map(srclang => ({srclang, label: srclang, src: asset + "captions%2Ftour-" + srclang + ".vtt"})),
  };
}

function tour() {
  return {
    id: "tour", title: {en: "Tour", ko: "투어"}, summary: {en: "Guide", ko: "  ", fr: "Visite"}, defaultDub: "en",
    variants: {
      en: variant("en", locales), ja: variant("ja", ["ja", "en"]),
      ko: variant("ko", ["ko", "en"]), "zh-Hans": variant("zh-Hans", ["zh-Hans", "en"]),
    },
  };
}

function library(videos: unknown[] = [tour()], locale = "en") {
  const result = normalizeManifest({schemaVersion: 1, videos, extra: 1}, locale);
  assert.ok(result);
  return result;
}

test("manifest uses exact locale then English independently and preserves tab order and duration", () => {
  const [ko] = library([tour()], "ko").videos;
  assert.equal(ko!.title, "투어");
  assert.equal(ko!.summary, "Guide");
  assert.deepEqual([...ko!.variants.keys()], ["ko", "en", "ja", "zh-Hans"]);
  const [fr] = library([tour()], "fr").videos;
  assert.equal(fr!.title, "Tour");
  assert.equal(fr!.summary, "Visite");
  assert.equal(library([tour()], "fr-CA").videos[0]!.summary, "Guide");
  assert.equal(clock(fr!.defaultVariant.durationSec), "5:25");
  assert.equal(clock(60.8), "1:00");
});

test("invalid root, missing required fields and an invalid default variant yield no player", () => {
  for (const raw of [undefined, null, [], {}, {schemaVersion: 1, videos: {}}, {schemaVersion: 2, videos: [tour()]}]) {
    assert.equal(normalizeManifest(raw, "ko"), null);
  }
  const invalid = [null, {}, {...tour(), id: " "}, {...tour(), title: {ko: "투어"}},
    {...tour(), summary: {en: " "}}, {...tour(), title: {en: "Tour", ko: 2}},
    {...tour(), defaultDub: "it"}, {...tour(), variants: {en: {}, ko: tour().variants.ko}}];
  assert.equal(normalizeManifest({schemaVersion: 1, videos: invalid}, "ko"), null);
  assert.equal(normalizeManifest({schemaVersion: 1, videos: []}, "ko"), null);
  assert.equal(hasStrip(library([...invalid, tour()])), false);
});

test("reject arbitrary media URLs, mismatched release descriptors and invalid proxied posters per variant", () => {
  const {media} = tour().variants.en;
  const invalid = [
    {durationSec: 0}, {durationSec: Infinity}, {captions: {}}, {poster: "posters/a.jpg"},
    {poster: "https://example.org/a.jpg"}, {poster: asset + "posters%2F..%2Fa.jpg"},
    {poster: asset + "posters%2Fx.jpg&path=bad"}, {poster: asset + "posters%2Fx.svg"},
    {media: {...media, src: "https://example.org/a.mp4"}}, {media: {...media, file: "another.mp4"}},
    {media: {...media, type: "video/unknown"}}, {media: {...media, src: undefined}},
    ...["a..b", ".tag", "tag/other", "tag#hash", "a".repeat(129)].map(releaseTag =>
      ({media: {...media, releaseTag, src: release + releaseTag + "/" + media.file}})),
    ...["other.mov", "../tour.mp4", "sub/tour.mp4"].map(file =>
      ({media: {...media, file, src: release + "media-1/" + file}})),
  ];
  for (const bad of invalid) {
    const item = tour();
    const [video] = library([{...item, variants: {...item.variants, ko: {...item.variants.ko, ...bad}}}]).videos;
    assert.equal(video!.variants.has("ko"), false, JSON.stringify(bad));
    assert.equal(video!.defaultVariant.src, media.src);
  }
});

test("invalid captions are removed without losing a playable video", () => {
  const item = tour();
  const track = item.variants.ko.captions[0]!;
  item.variants.ko.captions.push({...track, srclang: ""}, {...track, srclang: "de", label: " "},
    {...track, srclang: "fr", src: "https://example.org/a.vtt"},
    {...track, srclang: "it", src: asset + "posters%2Fa.vtt"}, track);
  const {variant} = initialSelection(library([item]).videos[0]!, "ko");
  assert.deepEqual(variant.captions.map(c => c.srclang), ["ko", "en"]);
});

test("external fallback works without a manifest and only accepts credential-free HTTPS overrides", () => {
  const builtIn = "https://kang-sw.github.io/werkschaft/#tour";
  for (const value of [undefined, null, 42, "http://example.org/", "javascript:alert(1)", "/relative",
    "//example.org", "https://", "https:///missing", "https://user@example.org/", "https://u:p@example.org/",
    "https://@example.org/", "https://example.org\\bad", "https://example.org:bad/"]) {
    assert.equal(fallbackURL(value), builtIn);
  }
  assert.equal(library().fallbackUrl, builtIn);
  const fallbackUrl = "https://example.org/tour?a=b#intro";
  assert.equal(normalizeManifest({schemaVersion: 1, videos: [tour()], fallbackUrl}, "en")?.fallbackUrl, fallbackUrl);
});

test("matching dub starts off, other locales get available English-dub captions automatically", () => {
  const video = library().videos[0]!;
  assert.deepEqual(video.defaultVariant.captions.map(c => c.srclang), locales);
  for (const locale of locales) {
    const {variant, cc, autoCC} = initialSelection(video, locale);
    const direct = ["ko", "en", "ja", "zh-Hans"].includes(locale);
    assert.equal(variant.dub, direct ? locale : "en");
    assert.equal(cc, direct ? "off" : locale);
    assert.equal(autoCC, !direct);
  }
  assert.equal(initialSelection(video, "other").cc, "off");
});

test("no English dub falls back to default and enables only available captions", () => {
  const [video] = library([{...tour(), defaultDub: "ja", variants: {ja: variant("ja", ["de"])}}]).videos;
  const initial = initialSelection(video!, "de");
  assert.equal(initial.variant.dub, "ja");
  assert.equal(initial.cc, "de");
  assert.equal(initial.autoCC, true);
  assert.equal(initialSelection(video!, "it").cc, "off");
});

test("manual CC and dub choices clear automatic mode and keep only available tracks", () => {
  const video = library().videos[0]!;
  const initial = initialSelection(video, "es");
  assert.equal(switchCC(initial, "es").autoCC, false);
  const ko = switchVideo(initial, video, "ko");
  assert.equal(ko.cc, "off");
  assert.equal(ko.autoCC, false);
  assert.equal(switchCC(ko, "ja").cc, "off");
  assert.equal(switchVideo(ko, video, "en").cc, "off");
  const en = switchCC(ko, "en");
  assert.equal(switchVideo(en, video, "ja").cc, "en");
  assert.equal(switchCC(en, "off").cc, "off");
});

test("multiple videos show the strip and carry dub and CC only when available", () => {
  const second = {...tour(), id: "second", defaultDub: "ja", variants: {en: variant("en", ["es"]), ja: variant("ja", [])}};
  const data = library([tour(), second]);
  assert.equal(hasStrip(data), true);
  const [first, next] = data.videos;
  const kept = switchVideo(initialSelection(first!, "es"), next!);
  assert.equal(kept.variant.dub, "en");
  assert.equal(kept.cc, "es");
  assert.equal(kept.autoCC, false);
  const changed = switchVideo(switchCC(initialSelection(first!, "ko"), "ko"), next!);
  assert.equal(changed.variant.dub, "ja");
  assert.equal(changed.cc, "off");
  assert.equal(changed.autoCC, false);
});

test("idle timer resets, rechecks pinning, reveals on activity and cancels on disposal", () => {
  const state = {playing: true, seeking: false, picking: false, keyboardFocus: false};
  let hidden = false;
  let id = 0;
  const pending = new Map<number, () => void>();
  const idle = idleControls({
    setTimeout(fn, ms) {
      assert.equal(ms, 2500);
      pending.set(++id, fn);
      return id;
    },
    clearTimeout(key) { pending.delete(key); },
  }, () => state, value => { hidden = value; });
  function expire() {
    const fn = pending.get(id);
    assert.ok(fn);
    pending.delete(id);
    fn();
  }
  idle.activity();
  idle.activity();
  assert.deepEqual([...pending.keys()], [2]);
  expire();
  assert.equal(hidden, true);
  for (const key of ["playing", "seeking", "picking", "keyboardFocus"] as const) {
    idle.activity();
    assert.equal(hidden, false);
    state[key] = key !== "playing";
    expire();
    assert.equal(hidden, false);
    idle.activity();
    assert.equal(pending.size, 0);
    state[key] = !state[key];
  }
  idle.activity();
  idle.clear();
  assert.equal(pending.size, 0);
});
