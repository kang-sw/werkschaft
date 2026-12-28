// The dashboard receives the daemon's rewritten manifest, never public paths.
export const TOUR_URL = "https://kang-sw.github.io/werkschaft/#tour";
const RELEASE = "https://github.com/kang-sw/werkschaft/releases/download/";
const ASSET = "/api/onboarding/intro/asset?path=";

interface Caption {
  srclang: string;
  label: string;
  src: string;
}

export interface Variant {
  dub: string;
  durationSec: number;
  poster: string;
  src: string;
  captions: Caption[];
}

export interface IntroVideo {
  id: string;
  title: string;
  summary: string;
  variants: Map<string, Variant>;
  defaultVariant: Variant;
}

export interface Manifest {
  videos: IntroVideo[];
  fallbackUrl: string;
}

export interface Selection {
  video: IntroVideo;
  variant: Variant;
  cc: string;
  autoCC: boolean;
}

export function fallbackURL(value: unknown): string {
  if (typeof value !== "string" || !/^https:\/\/[^/\\?#\s@]+(?:[/?#]|$)/i.test(value) || /[\\\s]/.test(value)) return TOUR_URL;
  try {
    const url = new URL(value);
    if (url.protocol === "https:" && !url.username && !url.password) return url.href;
  } catch { /* Use the built-in link even before a successful fetch. */ }
  return TOUR_URL;
}

function record(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function text(value: unknown): value is string {
  return typeof value === "string" && value.trim().length > 0;
}

function localized(value: unknown, locale: string): string | undefined {
  if (!record(value) || !text(value.en) || Object.values(value).some(v => typeof v !== "string")) return;
  return text(value[locale]) ? value[locale] : value.en;
}

function safeName(value: unknown): value is string {
  return typeof value === "string" && /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/.test(value) && !value.includes("..");
}

function asset(value: unknown, directory: "posters" | "captions"): value is string {
  const prefix = ASSET + directory + "%2F";
  if (typeof value !== "string" || !value.startsWith(prefix)) return false;
  const name = value.slice(prefix.length);
  return safeName(name) && (directory === "posters" ? /\.(jpe?g|png|webp)$/.test(name) : name.endsWith(".vtt"));
}

function parseVariant(dub: string, value: unknown): Variant | undefined {
  if (!text(dub) || !record(value)) return;
  const {durationSec, poster, media, captions} = value;
  if (typeof durationSec !== "number" || !Number.isFinite(durationSec) || durationSec <= 0 ||
      !asset(poster, "posters") || !Array.isArray(captions) || !record(media) || media.type !== "video/mp4" ||
      !safeName(media.releaseTag) || !safeName(media.file) || !media.file.endsWith(".mp4")) return;
  const src = RELEASE + media.releaseTag + "/" + media.file;
  if (media.src !== src) return;
  const tracks = new Map<string, Caption>();
  for (const track of captions) {
    if (!record(track)) continue;
    const {srclang, label, src} = track;
    if (text(srclang) && srclang !== "off" && !tracks.has(srclang) && text(label) && asset(src, "captions")) {
      tracks.set(srclang, {srclang, label, src});
    }
  }
  return {dub, durationSec, poster, src, captions: [...tracks.values()]};
}

export function normalizeManifest(raw: unknown, locale: string): Manifest | null {
  if (!record(raw) || raw.schemaVersion !== 1 || !Array.isArray(raw.videos)) return null;
  const videos: IntroVideo[] = [];
  for (const item of raw.videos) {
    if (!record(item) || !text(item.id) || !record(item.variants) || !text(item.defaultDub)) continue;
    const title = localized(item.title, locale);
    const summary = localized(item.summary, locale);
    if (!title || !summary) continue;
    const variants = new Map<string, Variant>();
    // JSON object order may change in transit. Keep the published tab order.
    for (const dub of new Set(["ko", "en", "ja", "zh-Hans", ...Object.keys(item.variants)])) {
      const variant = parseVariant(dub, item.variants[dub]);
      if (variant) variants.set(dub, variant);
    }
    const defaultVariant = variants.get(item.defaultDub);
    if (defaultVariant) videos.push({id: item.id, title, summary, variants, defaultVariant});
  }
  return videos.length ? {videos, fallbackUrl: fallbackURL(raw.fallbackUrl)} : null;
}

export function hasStrip(manifest: Manifest): boolean {
  return manifest.videos.length > 1;
}

function availableCC(variant: Variant, locale: string): string {
  return variant.captions.some(c => c.srclang === locale) ? locale : "off";
}

export function initialSelection(video: IntroVideo, locale: string): Selection {
  const variant = video.variants.get(locale) ?? video.variants.get("en") ?? video.defaultVariant;
  const cc = variant.dub === locale ? "off" : availableCC(variant, locale);
  return {video, variant, cc, autoCC: cc !== "off"};
}

export function switchVideo(current: Selection, video: IntroVideo, dub = current.variant.dub): Selection {
  const variant = video.variants.get(dub) ?? video.defaultVariant;
  return {video, variant, cc: availableCC(variant, current.cc), autoCC: false};
}

export function switchCC(current: Selection, locale: string): Selection {
  return {...current, cc: availableCC(current.variant, locale), autoCC: false};
}

export function clock(seconds: number): string {
  return Math.floor(seconds / 60) + ":" + String(Math.floor(seconds % 60)).padStart(2, "0");
}

interface Activity {
  playing: boolean;
  seeking: boolean;
  picking: boolean;
  keyboardFocus: boolean;
}

interface Timer {
  setTimeout(fn: () => void, ms: number): number;
  clearTimeout(id: number): void;
}

// Activity restarts a single countdown. Recheck pinning at expiry too, since
// native media state and focus can change before their events are dispatched.
export function idleControls(timer: Timer, read: () => Activity, setHidden: (hidden: boolean) => void) {
  let pending: number | undefined;
  function pinned() {
    const {playing, seeking, picking, keyboardFocus} = read();
    return !playing || seeking || picking || keyboardFocus;
  }
  function clear() {
    if (pending !== undefined) timer.clearTimeout(pending);
    pending = undefined;
  }
  function activity() {
    clear();
    setHidden(false);
    if (!pinned()) {
      pending = timer.setTimeout(() => {
        pending = undefined;
        if (!pinned()) setHidden(true);
      }, 2500);
    }
  }
  return {activity, clear};
}
