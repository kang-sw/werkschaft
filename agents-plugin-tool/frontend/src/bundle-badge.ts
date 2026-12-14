// Custom Global tier bundle badges: the two-character label and/or #RRGGBB fill
// a bundle shows on the canonical span.hb carrier. Pure helpers shared by the
// Settings bundle editor, the Settings badge displays, and the dashboard tier
// picker. The text color rule is bit-identical to Go TierRoutingBadge.Foreground
// (internal/wsconfig), pinned by testdata/tier_routing_badge_foreground.json.

/** One stored badge: agent.tier_routing_badges[<slug>]. */
export interface Badge {
  text: string;
  color: string;
}

export type Badges = Record<string, Badge>;

export type TierSize = "small" | "medium" | "large" | "xlarge";
export type TierMode = "harness" | "custom";

/** One normalized per-tier override: agent.tier_routing_tier_badges[<slug>][<size>]. */
export interface TierBadge {
  mode: TierMode;
  color?: string;
}

export type TierBadges = Record<string, Partial<Record<TierSize, TierBadge>>>;

/** Options for apply(): the bundle slug, partial badge overrides, and hover metadata. */
export interface ApplyOptions extends Partial<Badge> {
  slug: string;
  /** Actual harness the bundle runs on; informational, data-h stays the caller's. */
  harness?: string;
  title?: string;
  tier?: string;
}

const TEXT = /^[A-Za-z0-9]{2}$/;
const COLOR = /^#[0-9a-fA-F]{6}$/;
/** Same shape as Go tierSlugPattern. */
export const SLUG = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
export const TIER_SIZES: readonly TierSize[] = Object.freeze(["small", "medium", "large", "xlarge"]);

/** Eight presets on the dashboard's canonical light-theme accent tokens. */
export const PRESETS: readonly { id: string; color: string }[] = Object.freeze([
  { id: "red", color: "#c0262d" },
  { id: "orange", color: "#d95d16" },
  { id: "amber", color: "#c27a00" },
  { id: "green", color: "#1d7348" },
  { id: "teal", color: "#0e7a83" },
  { id: "blue", color: "#2457c5" },
  { id: "violet", color: "#6a4fc4" },
  { id: "plum", color: "#9a3a73" },
]);

export function validText(text: unknown): boolean {
  return typeof text === "string" && TEXT.test(text);
}

export function validColor(color: unknown): boolean {
  return typeof color === "string" && COLOR.test(color);
}

export function validSize(size: unknown): size is TierSize {
  return size === "small" || size === "medium" || size === "large" || size === "xlarge";
}

function hasOwn(obj: unknown, key: string): obj is Record<string, unknown> {
  return !!obj && typeof obj === "object" && !Array.isArray(obj) && Object.prototype.hasOwnProperty.call(obj, key);
}

function concreteHarness(harness: unknown): boolean {
  return typeof harness === "string" && harness.trim() !== "";
}

function lookupTierSlot(tiers: unknown, slug: unknown, size: unknown): Record<string, unknown> | null {
  if (typeof slug !== "string" || !slug || !SLUG.test(slug) || !validSize(size)) return null;
  if (!hasOwn(tiers, slug)) return null;
  const slots = tiers[slug];
  if (!hasOwn(slots, size)) return null;
  const entry = slots[size];
  return entry && typeof entry === "object" && !Array.isArray(entry) ? (entry as Record<string, unknown>) : null;
}

export function valid(badge: unknown): badge is Badge {
  const b = badge as Badge | null;
  return !!b && typeof b === "object" && validText(b.text) && validColor(b.color);
}

function nonEmptyField(value: unknown): boolean {
  return value !== undefined && value !== null && value !== "";
}

/**
 * Validates a rendered partial badge override: at least one of text or color
 * is valid and no supplied non-empty field is invalid.
 */
export function validPartial(badge: unknown): badge is Partial<Badge> {
  if (!badge || typeof badge !== "object" || Array.isArray(badge)) return false;
  const b = badge as { text?: unknown; color?: unknown };
  const okText = validText(b.text);
  const okColor = validColor(b.color);
  if (!okText && !okColor) return false;
  if (nonEmptyField(b.text) && !okText) return false;
  if (nonEmptyField(b.color) && !okColor) return false;
  return true;
}

function channel(hex: string): number {
  const c = parseInt(hex, 16) / 255;
  return c <= 0.04045 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
}

/** WCAG 2.x relative luminance of a #RRGGBB color; NaN when invalid. */
export function luminance(color: string): number {
  if (!validColor(color)) return NaN;
  return 0.2126 * channel(color.slice(1, 3)) + 0.7152 * channel(color.slice(3, 5)) + 0.0722 * channel(color.slice(5, 7));
}

/** WCAG contrast ratio between two #RRGGBB colors; NaN when either is invalid. */
export function contrastRatio(a: string, b: string): number {
  const la = luminance(a), lb = luminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

/** Text color for a badge fill: white when white meets 4.5:1, else black. */
export function foreground(color: string): string {
  if (!validColor(color)) return "#ffffff";
  return 1.05 / (luminance(color) + 0.05) >= 4.5 ? "#ffffff" : "#000000";
}

/**
 * Forgiving reader like Go ReadTierRoutingBadges: keeps every valid entry under
 * a slug key, drops malformed ones, and ignores fields a newer binary adds.
 */
export function read(raw: unknown): Badges {
  const out: Badges = {};
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return out;
  for (const slug of Object.keys(raw)) {
    const entry = (raw as Record<string, unknown>)[slug];
    if (SLUG.test(slug) && valid(entry)) out[slug] = { text: entry.text, color: entry.color };
  }
  return out;
}

/** The valid badge stored for slug, or null. Lookup is flat by slug. */
export function resolve(badges: unknown, slug: string): Badge | null {
  if (!slug || !SLUG.test(slug) || !hasOwn(badges, slug)) return null;
  const entry = badges[slug];
  return valid(entry) ? { text: entry.text, color: entry.color } : null;
}

/**
 * Forgiving reader like Go ReadTierRoutingTierBadges: keeps every valid
 * harness/custom slot (color only; legacy text ignored) under a slug and
 * valid tier size, drops inherit and malformed entries, and strips unknown
 * fields.
 */
export function readTiers(raw: unknown): TierBadges {
  const out: TierBadges = {};
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return out;
  for (const slug of Object.keys(raw)) {
    if (!SLUG.test(slug)) continue;
    const bundle = (raw as Record<string, unknown>)[slug];
    if (!bundle || typeof bundle !== "object" || Array.isArray(bundle)) continue;
    const slots: Partial<Record<TierSize, TierBadge>> = {};
    let count = 0;
    for (const size of Object.keys(bundle)) {
      if (!validSize(size)) continue;
      const entry = (bundle as Record<string, unknown>)[size];
      if (!entry || typeof entry !== "object" || Array.isArray(entry)) continue;
      const mode = (entry as { mode?: unknown }).mode;
      if (mode === "harness") {
        slots[size] = { mode: "harness" };
        count++;
      } else if (mode === "custom" && validColor((entry as { color?: unknown }).color)) {
        slots[size] = { mode: "custom", color: (entry as { color: string }).color };
        count++;
      }
    }
    if (count > 0) out[slug] = slots;
  }
  return out;
}

/**
 * Whether slug at size resolves to its native harness badge (mode === "harness"
 * with a concrete backend). Picker and graph surfaces use this to show the
 * native span.hb where custom-only badges would otherwise stay hidden.
 */
export function isHarness(tiers: unknown, slug: unknown, size: unknown, harness: unknown): boolean {
  const slot = lookupTierSlot(tiers, slug, size);
  return !!slot && slot.mode === "harness" && concreteHarness(harness);
}

/**
 * Resolves the effective partial badge for (slug, size, harness) using the
 * 6-case background-only matrix: per-tier custom (bundle text + tier color, or
 * tier color alone when bundle is unset) -> per-tier harness (bundle text with
 * native harness background, or null when bundle is unset) -> bundle fallback
 * via resolve(badges, slug).
 */
export function resolveTier(
  badges: unknown,
  tiers: unknown,
  slug: unknown,
  size: unknown,
  harness: unknown,
): Partial<Badge> | null {
  if (typeof slug !== "string" || !slug || !SLUG.test(slug)) return null;
  const base = resolve(badges, slug);
  const slot = lookupTierSlot(tiers, slug, size);
  if (slot) {
    if (slot.mode === "custom" && validColor(slot.color)) {
      const color = slot.color as string;
      return base ? { text: base.text, color } : { color };
    }
    if (slot.mode === "harness" && concreteHarness(harness)) {
      return base ? { text: base.text } : null;
    }
  }
  return base;
}

/**
 * Paints a partial or full custom badge on a canonical span.hb. data-h is
 * never touched: it keeps naming the actual harness. An invalid badge clears
 * instead, so the default harness badge shows. Returns whether any custom
 * badge axis (text and/or background) is shown.
 */
export function apply(span: HTMLElement, opts: ApplyOptions): boolean {
  if (!span || !opts || !validPartial(opts)) {
    if (span) clear(span);
    return false;
  }
  span.setAttribute("data-tier-bundle", String(opts.slug || ""));
  if (validSize(opts.tier)) span.setAttribute("data-tier-bundle-tier", opts.tier);
  else span.removeAttribute("data-tier-bundle-tier");
  if (validText(opts.text)) {
    span.setAttribute("data-hb-text", opts.text as string);
  } else {
    span.removeAttribute("data-hb-text");
  }
  if (validColor(opts.color)) {
    const color = opts.color as string;
    span.setAttribute("data-hb-bg", "1");
    span.style.setProperty("--hb-bg", color);
    span.style.setProperty("--hb-fg", foreground(color));
  } else {
    span.removeAttribute("data-hb-bg");
    span.style.removeProperty("--hb-bg");
    span.style.removeProperty("--hb-fg");
  }
  if (opts.title) span.setAttribute("title", opts.title);
  else span.removeAttribute("title");
  return true;
}

/** Removes exactly what apply() sets. */
export function clear(span: HTMLElement): void {
  if (!span) return;
  span.removeAttribute("data-tier-bundle");
  span.removeAttribute("data-tier-bundle-tier");
  span.removeAttribute("data-hb-text");
  span.removeAttribute("data-hb-bg");
  span.style.removeProperty("--hb-bg");
  span.style.removeProperty("--hb-fg");
  span.removeAttribute("title");
}

/** A carried badge together with the bundle slug and optional tier slot it belongs to. */
export interface Carried extends Partial<Badge> {
  slug: string;
  tier?: TierSize;
}

/**
 * The custom badge a span.hb carries now, whether the server rendered it or
 * apply() painted it; null when the span shows the default harness badge.
 */
export function carried(span: HTMLElement): Carried | null {
  if (!span) return null;
  const rawText = span.getAttribute("data-hb-text");
  const hasText = validText(rawText);
  const hasBgAttr = span.getAttribute("data-hb-bg") !== null;
  const rawColor = hasBgAttr ? span.style.getPropertyValue("--hb-bg").trim() : "";
  const hasColor = hasBgAttr && validColor(rawColor);
  if (!hasText && !hasColor) return null;
  const out: Carried = { slug: span.getAttribute("data-tier-bundle") || "" };
  if (hasText) out.text = rawText as string;
  if (hasColor) out.color = rawColor;
  const tier = span.getAttribute("data-tier-bundle-tier");
  if (validSize(tier)) out.tier = tier;
  return out;
}

/**
 * Shows badge for slug on span when both are valid, else the default harness
 * badge. Surfaces that rebuild from JSON call it on every update: it writes
 * nothing when the span already shows the wanted state. Returns whether any
 * custom badge axis is shown.
 */
export function sync(span: HTMLElement, slug: unknown, badge: unknown, title?: string, tier?: unknown): boolean {
  if (!span) return false;
  const s = typeof slug === "string" ? slug : "";
  if (!s || !SLUG.test(s) || !validPartial(badge)) {
    if (
      span.getAttribute("data-tier-bundle") !== null ||
      span.getAttribute("data-tier-bundle-tier") !== null ||
      span.getAttribute("data-hb-text") !== null ||
      span.getAttribute("data-hb-bg") !== null ||
      span.style.getPropertyValue("--hb-bg") !== "" ||
      span.style.getPropertyValue("--hb-fg") !== ""
    ) clear(span);
    return false;
  }
  const wantText = validText(badge.text) ? (badge.text as string) : "";
  const wantColor = validColor(badge.color) ? (badge.color as string) : "";
  const t = validSize(tier) ? tier : "";
  const cur = carried(span);
  if (
    cur &&
    cur.slug === s &&
    (cur.text || "") === wantText &&
    (cur.color || "").toLowerCase() === wantColor.toLowerCase() &&
    (span.getAttribute("data-hb-text") || "") === wantText &&
    (span.getAttribute("data-hb-bg") !== null) === Boolean(wantColor) &&
    span.style.getPropertyValue("--hb-bg").trim().toLowerCase() === wantColor.toLowerCase() &&
    (Boolean(wantColor) || span.style.getPropertyValue("--hb-fg").trim() === "") &&
    (span.getAttribute("title") || "") === (title || "") &&
    (span.getAttribute("data-tier-bundle-tier") || "") === t
  ) return true;
  const opts: ApplyOptions = { slug: s, title, tier: t || undefined };
  if (wantText) opts.text = wantText;
  if (wantColor) opts.color = wantColor;
  return apply(span, opts);
}
