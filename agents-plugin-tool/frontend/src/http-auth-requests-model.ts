// Owner HTTP auth surfaces model: the Settings "HTTP Auth Store" list
// (filters, counts, search, row kind, rotate wording, OAuth expiry) and the
// single-use curl approvals and lead secret requests (ordering, arrival
// detection, mutation warnings, reason snippets). The classic build
// (window.WsHTTPAuthModel) feeds dashboard-settings-http-auth.js and
// dashboard-http-auth-requests.js. Nothing here ever sees secret material:
// the daemon's slot and request metadata carry none.

/** One stored slot as GET /api/http-auth/slots returns it (extra fields ignored). */
export interface Slot {
  id: string;
  slot: string;
  alias?: string;
  target_url: string;
  allow_http_plaintext?: boolean;
  git_host?: string;
  api_host?: string;
  visibility?: string;
  auth_method: string;
  field?: string;
  prefix?: string;
  token_endpoint?: string;
  client_id?: string;
  scopes?: string[];
  expires_at?: string;
  provider_ref?: string;
}

/** A missing delegation map means this daemon has no delegation controls. */
export function delegationFor(map: Record<string, { delegable: boolean; unavailable?: boolean }> | undefined,
  slotID: string): boolean | "unavailable" | null {
  if (!map) return null;
  const view = map[slotID];
  return !view || view.unavailable || typeof view.delegable !== "boolean" ? "unavailable" : view.delegable;
}

interface CurlApproval {
  approval_id: string;
  requester: string;
  label?: string;
  kind: "curl";
  scope: string;
  digest: string;
  facts: {
    slot_id: string; slot_name: string; generation: number;
    method: string; target: string; has_query: boolean; has_headers: boolean;
    body_bytes: number; file_bytes: number; metadata_unavailable?: boolean;
  };
}

// Keep only the redacted curl projection. Do not offer a decision for an
// unknown capability, an inconsistent scope or an incomplete request.
export function curlApprovals(raw: readonly CurlApproval[] | undefined): CurlApproval[] {
  const out: CurlApproval[] = [];
  const cards: readonly CurlApproval[] = Array.isArray(raw) ? raw : [];
  for (const card of cards) {
    const f = card?.facts;
    if (card?.kind !== "curl" || !f || card.scope !== f.slot_id ||
        ![card.approval_id, card.requester, card.digest, f.slot_id, f.slot_name, f.method, f.target]
          .every(s => typeof s === "string" && s.length) ||
        typeof f.has_query !== "boolean" || typeof f.has_headers !== "boolean" ||
        ![f.generation, f.body_bytes, f.file_bytes].every(n => Number.isSafeInteger(n) && n >= 0)) continue;
    const target = f.target.replace(/[?#].*$/s, "");
    if (!/^https?:\/\/[^/@\s]+(?:\/|$)/i.test(target)) continue;
    out.push({
      approval_id: card.approval_id, requester: card.requester, label: requesterLabel(card.label, card.requester),
      kind: card.kind, scope: card.scope, digest: card.digest,
      facts: {
        slot_id: f.slot_id, slot_name: f.slot_name, generation: f.generation,
        method: f.method, target, has_query: f.has_query || target !== f.target, has_headers: f.has_headers,
        body_bytes: f.body_bytes, file_bytes: f.file_bytes, metadata_unavailable: !!f.metadata_unavailable,
      },
    });
  }
  return out;
}

/** A lead's proposed recipe (metadata only; never a secret). */
export interface Recipe {
  target_url?: string;
  slot?: string;
  alias?: string;
  target_slot_id?: string;
  auth_method?: string;
  field?: string;
  prefix?: string;
  token_endpoint?: string;
  visibility?: string;
  reason?: string;
}

/** One lead request as GET /api/http-auth/requests returns it. */
export interface Request {
  id: string;
  requester?: string;
  recipe?: Recipe;
  domain?: string;
  status?: string;
  saved_method?: string;
  created_at?: string | number;
  decided_at?: string | number;
  save_interrupted?: boolean;
}

export type StoreFilter = "all" | "shared" | "explicit" | "oauth";
export const FILTERS: StoreFilter[] = ["all", "shared", "explicit", "oauth"];

/** The read-only slot that links the OpenRouter provider key (no copy). */
export const LINKED_OPENROUTER_ID = "provider:openrouter";

export interface TargetParts {
  scheme: string;
  host: string;
  /** Path prefix without query or fragment; "" for the root. */
  path: string;
}

export interface MonoKind {
  kind: "or" | "gh" | "gl" | "loc" | "x";
  letter: string;
}

export type RotateKind = "reauth" | "client_secret" | "secret";

export function isLinked(s: Slot | null | undefined): boolean {
  return !!s && (!!s.provider_ref || s.id === LINKED_OPENROUTER_ID);
}

export function isOAuth(method: unknown): boolean {
  return typeof method === "string" && method.startsWith("oauth2_");
}

export function isShared(s: Slot | null | undefined): boolean {
  return !!s && s.visibility === "default-shared";
}

export function targetParts(url: unknown): TargetParts | null {
  const m = /^([a-z][a-z0-9+.-]*):\/\/([^/?#]+)([^?#]*)/i.exec(String(url == null ? "" : url));
  if (!m) return null;
  const path = (m[3] || "").replace(/\/+$/, "");
  return { scheme: (m[1] || "").toLowerCase(), host: (m[2] || "").toLowerCase(), path };
}

/** filterMatch reports whether a slot belongs to a segment filter. */
export function filterMatch(s: Slot, f: StoreFilter): boolean {
  if (f === "shared") return isShared(s);
  if (f === "explicit") return !isShared(s);
  if (f === "oauth") return isOAuth(s.auth_method);
  return true;
}

export function counts(slots: readonly Slot[] | null | undefined): Record<StoreFilter, number> {
  const out: Record<StoreFilter, number> = { all: 0, shared: 0, explicit: 0, oauth: 0 };
  for (const s of slots || []) {
    for (const f of FILTERS) if (filterMatch(s, f)) out[f]++;
  }
  return out;
}

/** textMatch matches the search box against host, URL, slot, alias, git host and method label. */
export function textMatch(s: Slot, query: unknown, methodLabel?: string): boolean {
  const q = String(query == null ? "" : query).trim().toLowerCase();
  if (!q) return true;
  return [s.target_url, s.slot, s.alias, s.git_host, s.api_host, s.auth_method, methodLabel]
    .filter(Boolean).join(" ").toLowerCase().includes(q);
}

/** visibleSlots keeps daemon order, filtered by segment and search. */
export function visibleSlots(slots: readonly Slot[] | null | undefined, f: StoreFilter, query: unknown,
  label?: (method: string) => string): Slot[] {
  return (slots || []).filter((s) => filterMatch(s, f) && textMatch(s, query, label ? label(s.auth_method) : ""));
}

function isPrivateHost(host: string): boolean {
  const h = host.replace(/:\d+$/, "").replace(/^\[|\]$/g, "");
  return h === "localhost" || /^127\./.test(h) || /^10\./.test(h) || /^192\.168\./.test(h) ||
    /^172\.(1[6-9]|2\d|3[01])\./.test(h) || h === "::1" || /^f[cd][0-9a-f]{2}:/i.test(h);
}

/** monoKind picks the row's two-letter mono tile. */
export function monoKind(s: Slot): MonoKind {
  if (s.provider_ref === "openrouter" || s.id === LINKED_OPENROUTER_ID) return { kind: "or", letter: "R" };
  const host = (targetParts(s.target_url)?.host || "") + " " + (s.git_host || "").toLowerCase();
  if (host.includes("github")) return { kind: "gh", letter: "GH" };
  if (host.includes("gitlab")) return { kind: "gl", letter: "GL" };
  const own = targetParts(s.target_url)?.host || "";
  if (own && isPrivateHost(own)) return { kind: "loc", letter: "L" };
  return { kind: "x", letter: (own.replace(/^www\./, "").charAt(0) || "?").toUpperCase() };
}

/** rotateKind picks the rotate action wording: browser re-auth, client secret, or secret. */
export function rotateKind(s: Slot): RotateKind {
  if (s.auth_method === "oauth2_device" || s.auth_method === "oauth2_pkce") return "reauth";
  if (s.auth_method === "oauth2_client_credentials") return "client_secret";
  return "secret";
}

export function timeMs(v: unknown): number {
  if (typeof v === "number") return Number.isFinite(v) ? v : 0;
  if (typeof v !== "string" || !v) return 0;
  const n = Date.parse(v);
  return Number.isFinite(n) ? n : 0;
}

/** expiresIn returns whole minutes until an OAuth access token expires (negative once past), or null. */
export function expiresIn(expiresAt: unknown, nowMs: number): number | null {
  const at = timeMs(expiresAt);
  if (!at || at < 86_400_000) return null; // zero time / unset
  return Math.floor((at - nowMs) / 60_000);
}

/** orderRequests keeps pending requests, newest first (stable for equal times). */
export function orderRequests<T extends Request>(list: readonly T[] | null | undefined): T[] {
  return (list || [])
    .filter((r) => r && typeof r.id === "string" && r.id && (!r.status || r.status === "pending"))
    .map((r, i) => ({ r, i, t: timeMs(r.created_at) }))
    .sort((a, b) => b.t - a.t || a.i - b.i)
    .map((x) => x.r);
}

/** newArrivals lists ids first seen now; the first load (restart recovery) never counts as an arrival. */
export function newArrivals(seenIds: Iterable<string>, currentIds: Iterable<string>, firstLoad: boolean): string[] {
  if (firstLoad) return [];
  const seen = new Set(seenIds);
  const out: string[] = [];
  for (const id of currentIds) if (id && !seen.has(id) && !out.includes(id)) out.push(id);
  return out;
}

/** isMutation reports a request that would change an existing slot (confused-deputy risk). */
export function isMutation(r: Request | null | undefined): boolean {
  return !!(r && r.recipe && r.recipe.target_slot_id);
}

/** snippet flattens untrusted agent text to one line, capped with an ellipsis. */
export function snippet(text: unknown, max: number): string {
  const flat = String(text == null ? "" : text).replace(/[\u0000-\u001f\u007f\u2028\u2029]+/g, " ").replace(/\s+/g, " ").trim();
  if (max <= 0 || flat.length <= max) return flat;
  return flat.slice(0, Math.max(0, max - 1)).trimEnd() + "…";
}

/** The longest session label shown beside a requester's reply ID, in characters. */
export const REQUESTER_LABEL_MAX = 48;

/**
 * requesterLabel makes a session's free-form rail label safe to show beside its
 * reply ID: one line, without control, bidirectional or invisible characters,
 * and capped. "" when nothing distinct from the ID remains. The ID is what
 * identifies a requester; the label is only ever shown next to it.
 */
export function requesterLabel(name: unknown, id: string): string {
  const flat = String(name == null ? "" : name)
    .replace(/[\t\n\v\f\r\u0085\u2028\u2029]+/g, " ")
    .replace(/[\p{Cc}\p{Cf}\p{Default_Ignorable_Code_Point}]/gu, "")
    .replace(/\s+/g, " ").trim();
  if (!flat || flat === id) return "";
  const chars = Array.from(flat);
  return chars.length > REQUESTER_LABEL_MAX ? chars.slice(0, REQUESTER_LABEL_MAX - 1).join("").trimEnd() + "…" : flat;
}

/** requestSig changes whenever anything a card shows changes. */
export function requestSig(list: readonly Request[] | null | undefined): string {
  return (list || []).map((r) => {
    const x = r.recipe || {};
    return [r.id, r.status || "", r.requester || "", r.save_interrupted ? "1" : "", x.target_url || "", x.slot || "", x.alias || "",
      x.target_slot_id || "", x.auth_method || "", x.field || "", x.prefix || "", x.visibility || "", x.reason || ""].join("\u0000");
  }).join("\n");
}

/** slotSig changes whenever anything a store row shows changes. */
export function slotSig(list: readonly Slot[] | null | undefined): string {
  return (list || []).map((s) => [s.id, s.slot, s.alias || "", s.target_url, s.allow_http_plaintext ? "1" : "", s.git_host || "",
    s.visibility || "", s.auth_method, s.field || "", s.prefix || "", (s.scopes || []).join(" "), s.expires_at || "",
    s.provider_ref || "", s.client_id || ""].join("\u0000")).join("\n");
}

/** errorCode reads a daemon {error: code} failure, mapping transport failures to stable codes. */
export function errorCode(status: number, body: unknown): string {
  const e = body && typeof body === "object" ? (body as { error?: unknown }).error : undefined;
  if (typeof e === "string" && /^[a-z0-9_]+$/.test(e)) return e;
  if (e && typeof e === "object" && typeof (e as { code?: unknown }).code === "string") return (e as { code: string }).code;
  if (status === 0) return "network";
  if (status === 404) return "http_auth_unavailable";
  return "unknown";
}
