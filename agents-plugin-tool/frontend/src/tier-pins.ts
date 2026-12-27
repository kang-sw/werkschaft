// Concrete tier pins: single-slot bundles named ws-pin-<id> that the
// tier routing editor writes when a pointer names one harness, provider, model,
// and effort directly. The stored value is an ordinary bundle, so a pin is
// recognized only by its name prefix plus its single-slot shape; a renamed or
// multi-slot one is an ordinary bundle again. Everything here is pure: callers
// pass the routing draft (edited in place where noted) and the daemon's view.

export const PIN_PREFIX = "ws-pin-";
const PIN_NAME = /^ws-pin-[a-z0-9]+(?:-[a-z0-9]+)*$/;
// The launch shapes the daemon checks before it stores a bundle.
const HARNESS = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
const MODEL = /^[A-Za-z0-9._:/[\]~-]{1,128}$/;
const EFFORT = /^[a-z]{1,16}$/;
const ID_LENGTH = 8;
const ID_ALPHABET = "abcdefghijklmnopqrstuvwxyz0123456789";

export interface PinSlot {
  harness?: string;
  provider?: string;
  model?: string;
  effort?: string;
}

/** A stored bundle or the daemon's description of one. */
export interface BundleLike extends PinSlot {
  name?: string;
  slots?: unknown;
  legacy_project?: boolean;
  references?: readonly { scope?: string }[];
}

export type Pointers = Record<string, string>;

/** The agent.tier_routing value being edited. */
export interface Routing {
  nodes?: Record<string, Pointers>;
  bundles?: Record<string, BundleLike>;
  bare?: Pointers;
}

export interface RenameDraft {
  from: string;
  to: string;
}

/** Fields annotateView adds so graph code needs no bundle lookup per edge. */
export interface PinCarrier {
  pin?: PinSlot;
}
export interface ViewEdge extends PinCarrier {
  kind?: string;
  to?: string;
  dangling?: boolean;
}
export interface ViewRoute extends PinCarrier {
  bundle?: string;
}
export interface ViewNode {
  edges?: ViewEdge[] | null;
  routes?: ViewRoute[] | null;
}
export interface ViewBare extends PinCarrier {
  pointer?: string;
  effective?: string;
  dangling?: boolean;
  route?: ViewRoute | null;
}
export interface TierView {
  nodes?: ViewNode[] | null;
  bundles?: BundleLike[] | null;
  global_bundles?: BundleLike[] | null;
  bare?: ViewBare[] | null;
}

export type SlotError = "" | "missing_harness" | "missing_model" | "invalid_harness" | "invalid_model" | "invalid_effort";

type PinScope = "global" | "project";

export interface PinWrite {
  scope?: PinScope;
  /** Effective Project bundles distinguish inherited pins from legacy entries. */
  view?: TierView;
  /** Project edits must detach even a local pin when Global owns the name too. */
  globalNames?: ReadonlySet<string>;
  node: string;
  selector: string;
  slot: PinSlot;
  /** Every other name in use: nodes, saved bundles, pending rename sources. */
  taken?: Iterable<string>;
  /** References outside the draft (the selected project's) by bundle name. */
  externalRefs?: (name: string) => number;
  /** Injected for deterministic tests. */
  randomId?: () => string;
}

export interface PinWriteResult {
  name: string;
  /** edited in place, detached from a shared pin, or a new pin. */
  action: "edited" | "copied" | "created";
}

function text(value: unknown): string {
  return typeof value === "string" ? value.trim() : "";
}

function own<T>(map: Record<string, T> | null | undefined, key: string): T | undefined {
  return map && Object.prototype.hasOwnProperty.call(map, key) ? map[key] : undefined;
}

function bundleNameOf(pointer: unknown): string {
  const value = text(pointer);
  if (!value || value.startsWith("@") || value.includes(".")) return "";
  const colon = value.indexOf(":");
  return colon < 0 ? value : value.slice(0, colon);
}

// ---- recognition and filtering

export function hasReservedPrefix(name: unknown): boolean {
  return text(name).toLowerCase().startsWith(PIN_PREFIX);
}

/** isPin recognizes a concrete pin; a project's own legacy bundle never is one. */
export function isPin(name: unknown, bundle: BundleLike | null | undefined): boolean {
  if (typeof name !== "string" || !PIN_NAME.test(name) || !bundle) return false;
  return bundle.slots === undefined && !bundle.legacy_project && text(bundle.harness) !== "";
}

/** visibleBundles drops recognized pins from a list offered to the user. */
export function visibleBundles<T extends BundleLike>(bundles: readonly T[] | null | undefined): T[] {
  return (bundles ?? []).filter((bundle) => !isPin(bundle.name, bundle));
}

/**
 * isPinToken recognizes a pin in lists that carry launch tokens only: the bare
 * name is a single-slot bundle, while name:size belongs to a multi-slot one.
 */
export function isPinToken(token: unknown): boolean {
  return typeof token === "string" && PIN_NAME.test(token);
}

/** slotOf reads a bundle's concrete fields. */
export function slotOf(bundle: BundleLike | PinSlot | null | undefined): PinSlot {
  return {
    harness: text(bundle?.harness),
    provider: text(bundle?.provider),
    model: text(bundle?.model),
    effort: text(bundle?.effort),
  };
}

/** label is the readable route text shown instead of a generated pin name. */
export function label(slot: BundleLike | PinSlot | null | undefined): string {
  const s = slotOf(slot);
  return [s.harness, s.provider, s.model, s.effort].filter(Boolean).join(" · ");
}

/** pinForPointer returns the recognized pin a stored pointer names. */
export function pinForPointer(pointer: unknown, bundles: readonly BundleLike[] | null | undefined): (BundleLike & { name: string }) | null {
  const name = bundleNameOf(pointer);
  const found = name ? (bundles ?? []).find((bundle) => bundle.name === name) : undefined;
  return found && isPin(name, found) ? { ...found, name } : null;
}

/**
 * annotateView sets pin on every edge, route, and bare row that ends at a
 * recognized pin and returns the same view. Bundles stay listed: resolution
 * lookups need them, and only displays filter.
 */
export function annotateView<V extends TierView | null | undefined>(view: V): V {
  if (!view) return view;
  const pins = new Map<string, PinSlot>();
  for (const bundle of [...(view.global_bundles ?? []), ...(view.bundles ?? [])]) {
    if (typeof bundle.name === "string" && isPin(bundle.name, bundle)) pins.set(bundle.name, slotOf(bundle));
    else if (typeof bundle.name === "string") pins.delete(bundle.name);
  }
  const mark = (carrier: PinCarrier, name: string): void => {
    const pin = pins.get(bundleNameOf(name));
    if (pin) carrier.pin = pin;
    else delete carrier.pin;
  };
  for (const node of view.nodes ?? []) {
    for (const edge of node.edges ?? []) mark(edge, edge.kind === "bundle" && !edge.dangling ? text(edge.to) : "");
    for (const route of node.routes ?? []) mark(route, text(route.bundle));
  }
  for (const row of view.bare ?? []) {
    mark(row, row.dangling ? "" : bundleNameOf(row.effective || row.pointer));
    if (row.route) mark(row.route, text(row.route.bundle));
  }
  return view;
}

// ---- names

/**
 * reservedNameError says whether a typed bundle name may not use the pin
 * prefix. An existing fallback bundle keeps its stored name, including when a
 * staged rename is taken back to it.
 */
export function reservedNameError(
  name: unknown,
  ctx: { isNew?: boolean; originalName?: string; pendingRename?: RenameDraft | null } = {},
): boolean {
  if (!hasReservedPrefix(name)) return false;
  if (ctx.isNew) return true;
  const typed = text(name);
  if (typed === ctx.originalName) return false;
  const pending = ctx.pendingRename;
  return !(pending && pending.to === ctx.originalName && pending.from === typed);
}

/** unreservedBase turns a pin-prefixed name into one a clone may be named after. */
export function unreservedBase(name: unknown): string {
  return text(name).replace(/^(?:ws-pin-)+/i, "pin-");
}

function randomId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(ID_LENGTH));
  return Array.from(bytes, (byte) => ID_ALPHABET.charAt(byte % ID_ALPHABET.length)).join("");
}

/** newPinName draws ids until one is free; each pointer gets its own identity. */
export function newPinName(taken: Iterable<string>, draw: () => string = randomId): string {
  const used = new Set(taken);
  let id = draw();
  let candidate = PIN_PREFIX + id;
  for (let n = 2; used.has(candidate) || !PIN_NAME.test(candidate); n++) {
    id = n > 16 ? `${id.replace(/[^a-z0-9]/g, "") || "pin"}-${n}` : draw();
    candidate = PIN_PREFIX + id;
  }
  return candidate;
}

// ---- writes on the routing draft

export function slotError(slot: PinSlot | null | undefined): SlotError {
  const s = slotOf(slot);
  if (!s.harness) return "missing_harness";
  if (!HARNESS.test(s.harness)) return "invalid_harness";
  if (!s.model) return "missing_model";
  if (!MODEL.test(s.model)) return "invalid_model";
  return s.effort && !EFFORT.test(s.effort) ? "invalid_effort" : "";
}

function persisted(slot: PinSlot): BundleLike {
  const s = slotOf(slot);
  const out: BundleLike = { harness: s.harness, model: s.model };
  if (s.harness === "werk" && s.provider) out.provider = s.provider;
  if (s.effort) out.effort = s.effort;
  return out;
}

function* referencedNames(routing: Routing | null | undefined): Iterable<string> {
  for (const pointers of [...Object.values(routing?.nodes ?? {}), routing?.bare ?? {}]) {
    for (const pointer of Object.values(pointers)) yield bundleNameOf(pointer);
  }
}

/** countRefs counts the draft's pointers to a bundle, bare sizes included. */
export function countRefs(routing: Routing | null | undefined, name: string): number {
  let count = 0;
  for (const target of referencedNames(routing)) if (target === name) count++;
  return count;
}

/** Only Global needs references from outside the active draft. */
export function externalRefs(view: TierView | null | undefined, name: string, scope: PinScope = "global"): number {
  if (scope === "project") return 0;
  const bundle = (view?.global_bundles ?? view?.bundles ?? []).find((b) => b.name === name);
  return (bundle?.references ?? []).filter((ref) => ref.scope === "project").length;
}

/**
 * writePin stores slot as a pin and points node's selector at it, as one
 * mutation of routing. Edit only unshared pins owned by the draft's scope.
 * An invalid slot throws before anything changes.
 */
export function writePin(routing: Routing, write: PinWrite): PinWriteResult {
  const error = slotError(write.slot);
  if (error) throw new Error(`tier pin: ${error}`);
  const value = persisted(write.slot);
  const bundles = (routing.bundles ??= {});
  const nodes = (routing.nodes ??= {});
  const pointers = own(nodes, write.node) ?? (nodes[write.node] = {});
  const current = bundleNameOf(pointers[write.selector]);
  const project = write.scope === "project";
  const local = own(bundles, current);
  const effective = project ? write.view?.bundles?.find((b) => b.name === current) : undefined;
  const pinned = project ? !effective?.legacy_project && isProjectPin(current, local) : isPin(current, local);
  const canEdit = pinned && (project ? !write.globalNames?.has(current) : !write.externalRefs?.(current));
  if (canEdit && countRefs(routing, current) === 1) {
    bundles[current] = value;
    pointers[write.selector] = current;
    return { name: current, action: "edited" };
  }
  const name = newPinName([
    ...(write.taken ?? []), ...(write.globalNames ?? []), ...Object.keys(nodes), ...Object.keys(bundles),
  ], write.randomId);
  bundles[name] = value;
  pointers[write.selector] = name;
  const inherited = !local && isPin(current, effective);
  return { name, action: pinned || inherited ? "copied" : "created" };
}

// Raw drafts lack the view's legacy_project flag. Before mutating a stored
// Project bundle, require the full single-slot shape accepted by IsTierPin.
function isProjectPin(name: string, bundle: BundleLike | undefined): boolean {
  if (!bundle || !isPin(name, bundle) || slotError(bundle)) return false;
  if (bundle.effort !== undefined && typeof bundle.effort !== "string") return false;
  if (bundle.provider !== undefined && typeof bundle.provider !== "string") return false;
  const provider = text(bundle.provider);
  return !provider || (text(bundle.harness) === "werk" && /^(?:openrouter|openai|local\/[a-z0-9][a-z0-9-]{0,63})$/.test(provider));
}

/**
 * Every Project reference is in its draft. Saved Global pins may still be
 * referenced by projects this editor has not loaded.
 */
export function pruneDraftPins(
  routing: Routing | null | undefined,
  saved: Routing | null | undefined,
  scope: PinScope = "global",
  view?: TierView | null,
): string[] {
  const dropped: string[] = [];
  if (!routing?.bundles) return dropped;
  const keep = new Set(referencedNames(routing));
  if (scope === "project") {
    for (const bundle of view?.bundles ?? []) {
      if (bundle.legacy_project && bundle.name) keep.add(bundle.name);
    }
  }
  for (const [name, bundle] of Object.entries(routing.bundles)) {
    if (keep.has(name)) continue;
    if (scope === "project") {
      if (!isProjectPin(name, bundle) || own(saved?.bundles, name)?.legacy_project) continue;
    } else if (!isPin(name, bundle) || own(saved?.bundles, name)) continue;
    delete routing.bundles[name];
    dropped.push(name);
  }
  return dropped;
}
