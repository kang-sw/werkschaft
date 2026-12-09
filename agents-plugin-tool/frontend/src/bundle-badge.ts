// Custom Global tier bundle badges: the two-character label and #RRGGBB fill a
// bundle shows on the canonical span.hb carrier. Pure helpers shared by the
// Settings bundle editor, the Settings badge displays, and the dashboard tier
// picker. The text color rule is bit-identical to Go TierRoutingBadge.Foreground
// (internal/wsconfig), pinned by testdata/tier_routing_badge_foreground.json.

/** One stored badge: agent.tier_routing_badges[<slug>]. */
export interface Badge {
  text: string;
  color: string;
}

export type Badges = Record<string, Badge>;

/** Options for apply(): the bundle slug, its badge, and the hover title. */
export interface ApplyOptions {
  slug: string;
  text: string;
  color: string;
  /** Actual harness the bundle runs on; informational, data-h stays the caller's. */
  harness?: string;
  title?: string;
}

const TEXT = /^[A-Za-z0-9]{2}$/;
const COLOR = /^#[0-9a-fA-F]{6}$/;
/** Same shape as Go tierSlugPattern. */
export const SLUG = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;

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

export function valid(badge: unknown): badge is Badge {
  const b = badge as Badge | null;
  return !!b && typeof b === "object" && validText(b.text) && validColor(b.color);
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
  if (!slug || !SLUG.test(slug) || !badges || typeof badges !== "object") return null;
  if (!Object.prototype.hasOwnProperty.call(badges, slug)) return null;
  const entry = (badges as Record<string, unknown>)[slug];
  return valid(entry) ? { text: entry.text, color: entry.color } : null;
}

/**
 * Paints a custom badge on a canonical span.hb. data-h is never touched: it
 * keeps naming the actual harness. An invalid badge clears instead, so the
 * default harness badge shows. Returns whether a custom badge is shown.
 */
export function apply(span: HTMLElement, opts: ApplyOptions): boolean {
  if (!span || !opts || !valid(opts)) {
    if (span) clear(span);
    return false;
  }
  span.setAttribute("data-tier-bundle", String(opts.slug || ""));
  span.setAttribute("data-hb-text", opts.text);
  span.style.setProperty("--hb-bg", opts.color);
  span.style.setProperty("--hb-fg", foreground(opts.color));
  if (opts.title) span.setAttribute("title", opts.title);
  else span.removeAttribute("title");
  return true;
}

/** Removes exactly what apply() sets. */
export function clear(span: HTMLElement): void {
  if (!span) return;
  span.removeAttribute("data-tier-bundle");
  span.removeAttribute("data-hb-text");
  span.style.removeProperty("--hb-bg");
  span.style.removeProperty("--hb-fg");
  span.removeAttribute("title");
}

/** A badge together with the bundle slug it belongs to. */
export interface Carried extends Badge {
  slug: string;
}

/**
 * The custom badge a span.hb carries now, whether the server rendered it or
 * apply() painted it; null when the span shows the default harness badge.
 */
export function carried(span: HTMLElement): Carried | null {
  if (!span) return null;
  const text = span.getAttribute("data-hb-text");
  const color = span.style.getPropertyValue("--hb-bg").trim();
  if (!validText(text) || !validColor(color)) return null;
  return { slug: span.getAttribute("data-tier-bundle") || "", text: text as string, color };
}

/**
 * Shows badge for slug on span when both are valid, else the default harness
 * badge. Surfaces that rebuild from JSON call it on every update: it writes
 * nothing when the span already shows the wanted state. Returns whether a
 * custom badge is shown.
 */
export function sync(span: HTMLElement, slug: unknown, badge: unknown, title?: string): boolean {
  if (!span) return false;
  const s = typeof slug === "string" ? slug : "";
  if (!s || !SLUG.test(s) || !valid(badge)) {
    if (span.getAttribute("data-tier-bundle") !== null || span.getAttribute("data-hb-text") !== null) clear(span);
    return false;
  }
  const cur = carried(span);
  if (cur && cur.slug === s && cur.text === badge.text && cur.color.toLowerCase() === badge.color.toLowerCase() &&
    (span.getAttribute("title") || "") === (title || "")) return true;
  return apply(span, { slug: s, text: badge.text, color: badge.color, title });
}

const followed = new WeakMap<HTMLElement, Carried>();

/**
 * Keeps a server-rendered carrier in step with live session state that names
 * only the bundle slug (no badge payload): an empty or different slug shows
 * the default badge at once, and the same slug restores the badge the span
 * last carried, so a cancelled or failed override brings it back without a
 * fetch. The next server render of the span is authoritative.
 */
export function follow(span: HTMLElement, slug: unknown, title?: string): boolean {
  if (!span) return false;
  const cur = carried(span);
  if (cur && cur.slug) followed.set(span, cur);
  const memo = followed.get(span);
  return sync(span, slug, memo && memo.slug === slug ? memo : null, title);
}
