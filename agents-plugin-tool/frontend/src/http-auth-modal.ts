// Shared owner registration modal for daemon-private HTTP auth slots.
//
// One modal serves every entry point: Settings (new slot, edit, rotate),
// Forge direct sign-in (GitHub device flow, GitLab PKCE, or a pasted PAT),
// and lead request cards (a lead's http_auth.request_secret proposal, new or
// mutating an existing slot). Callers open it with
//
//   window.openHTTPAuthRegistration(options?: HTTPAuthOpenOptions): Promise<boolean>
//
// which resolves true once the modal is shown (an error modal counts) and
// false when a newer open superseded it. Options:
//   request_id  lead request to review (locks target, slot, alias, slot id)
//   slot_id     stored slot to edit; with request_id it must equal the
//               request's target slot (or be omitted)
//   forge       "github" | "gitlab": open on the Forge sign-in method
//   git_host    forge host preset (e.g. "github.com", "gitlab.corp.example")
//   target_url  target preset for a new Settings slot
//   rotate      open an edit with secret replacement already selected
//   entry       "settings" | "forge" | "lead" source label
//   onDone      called with the outcome after a save or reject
//
// Every outcome is also announced as a "ws:http-auth-changed" window event
// whose detail carries metadata only (never secret material).
//
// Security invariants (ticket decisions on the owner-only secret path):
//   - Save, Reject, sign-in start/cancel/open and every consent toggle
//     require event.isTrusted; synthetic events are ignored or reverted.
//   - The scrim, modal, and every secret input carry data-ws-dom-exclude so
//     daemon.dom observation and agent DOM snapshots never see them.
//   - Secret values live only in their input elements. They are read once
//     into the request body, never stored in state, logged, or echoed.
//     Save secrets survive a failed save. A generic client secret is cleared
//     on dispatch of Start. All are cleared on close.
//   - Each daemon nonce is single-use. Every retry mints a fresh nonce from
//     POST /api/http-auth/registrations with the identical request_id/slot_id
//     tuple; when the server's request or slot metadata changed meanwhile, the
//     modal re-renders the new metadata and requires the owner to review and
//     click again instead of sending.

import { genericScopes, genericStartError } from "./lib/http-auth-generic.ts";
import { requesterLabel } from "./http-auth-requests-model.ts";

export type HTTPAuthMode = "user-new" | "user-edit" | "lead-new" | "lead-mutation";
export type HTTPAuthMethodKey = "bearer" | "header" | "basic" | "query" | "oauth2_client_credentials" | "forge" | "generic";
export type ForgeProvider = "github" | "gitlab";

export interface HTTPAuthSlot {
  id?: string;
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
  linked_provider?: string;
}

export interface HTTPAuthRecipe {
  target_url: string;
  slot: string;
  alias?: string;
  target_slot_id?: string;
  auth_method: string;
  field?: string;
  prefix?: string;
  token_endpoint?: string;
  visibility?: string;
  reason?: string;
}

export interface HTTPAuthProposal {
  id: string;
  requester: string;
  recipe: HTTPAuthRecipe;
  domain?: string;
  status?: string;
  created_at?: string;
  save_interrupted?: boolean;
}

export interface HTTPAuthRegistration {
  nonce: string;
  existing?: HTTPAuthSlot | null;
  request?: HTTPAuthProposal | null;
}

export interface HTTPAuthOAuthConfig {
  github_com_device: boolean;
  github_com_device_reason?: string;
  callback_url?: string;
  scopes?: Record<string, string[]>;
  default_scopes?: Record<string, string[]>;
}

export interface HTTPAuthFlowView {
  flow_id: string;
  provider: string;
  auth_method: string;
  git_host: string;
  target_url: string;
  api_host: string;
  slot_id?: string;
  scopes: string[];
  status: string;
  error?: string;
  expires_at: string;
  user_code?: string;
  verification_uri?: string;
  interval?: number;
  authorize_path?: string;
  callback_url?: string;
}

export interface HTTPAuthOpenOptions {
  request_id?: string;
  slot_id?: string;
  forge?: ForgeProvider;
  git_host?: string;
  target_url?: string;
  rotate?: boolean;
  entry?: "settings" | "forge" | "lead";
  onDone?: (outcome: HTTPAuthOutcome) => void;
}

export interface HTTPAuthOutcome {
  action: "saved" | "rejected";
  request_id?: string;
  slot?: HTTPAuthSlot;
  granted?: boolean;
  grant_error?: string;
  status?: string;
}

export interface HTTPAuthState {
  mode: HTTPAuthMode;
  entry: "settings" | "forge" | "lead";
  tuple: { request_id?: string; slot_id?: string };
  nonce: string;
  nonceSpent: boolean;
  fingerprint: string;
  request: HTTPAuthProposal | null;
  existing: HTTPAuthSlot | null;
  linked: boolean;
  url: string;
  slot: string;
  alias: string;
  method: HTTPAuthMethodKey;
  proposedMethod: HTTPAuthMethodKey | null;
  field: string;
  prefix: string;
  tokenEndpoint: string;
  authorizeEndpoint: string;
  extraAuthorizeParams: string;
  clientId: string;
  scopesText: string;
  httpOptin: boolean;
  visibility: "default-shared" | "explicit-grant";
  grantSession: boolean;
  replaceSecret: boolean;
  forcedReplace: boolean;
  mut: { ack: boolean; choice: "new" | "keep"; reuse: boolean };
  forge: {
    provider: ForgeProvider;
    host: string;
    tab: "browser" | "pat";
    scopes: string[];
    clientId: string;
    // One shared sign-in lifecycle for Forge and generic PKCE.
    flow: HTTPAuthFlowView | null;
    busy: boolean;
    error: string;
  };
  config: HTTPAuthOAuthConfig | null;
  busy: boolean;
  error: string;
  settled: boolean;
  done: HTTPAuthOutcome | null;
}

export const API = "/api/http-auth";
const OPENROUTER_ORIGIN = "https://openrouter.ai";
export const DEFAULT_SCOPES: Record<ForgeProvider, string[]> = { github: ["repo", "read:org"], gitlab: ["api", "read_user"] };
export const ALL_SCOPES: Record<ForgeProvider, string[]> = {
  github: ["repo", "read:org", "workflow", "gist"],
  gitlab: ["api", "read_user", "read_repository", "write_repository"],
};
export const METHOD_KEYS: HTTPAuthMethodKey[] = ["bearer", "header", "basic", "query", "oauth2_client_credentials", "forge", "generic"];
const FORBIDDEN_HEADERS = new Set(["host", "content-length", "transfer-encoding", "connection", "upgrade", "te", "trailer", "keep-alive", "proxy-connection", "cookie", "proxy-authorization"]);
const TERMINAL_FLOW = new Set(["denied", "expired", "failed", "cancelled", "saved"]);

// Localized error text for every route error code. Keys stay literal so the
// i18n key scans and the Settings subset see them.
const ERROR_KEYS: Record<string, string> = {
  not_found: "js.http_auth.modal.err.not_found",
  cross_origin: "js.http_auth.modal.err.cross_origin",
  method_not_allowed: "js.http_auth.modal.err.method_not_allowed",
  invalid_json: "js.http_auth.modal.err.invalid_json",
  payload_too_large: "js.http_auth.modal.err.payload_too_large",
  http_auth_unavailable: "js.http_auth.modal.err.http_auth_unavailable",
  store_unavailable: "js.http_auth.modal.err.store_unavailable",
  stale: "js.http_auth.modal.err.stale",
  slot_not_found: "js.http_auth.modal.err.slot_not_found",
  read_only: "js.http_auth.modal.err.read_only",
  linked_key_missing: "js.http_auth.modal.err.linked_key_missing",
  linked_requires_settings: "js.http_auth.modal.err.linked_requires_settings",
  secret_required: "js.http_auth.modal.err.secret_required",
  store_full: "js.http_auth.modal.err.store_full",
  conflict: "js.http_auth.modal.err.conflict",
  invalid_profile: "js.http_auth.modal.err.invalid_profile",
  invalid_authorize_endpoint: "js.http_auth.modal.err.invalid_authorize_endpoint",
  invalid_authorize_params: "js.http_auth.modal.err.invalid_authorize_params",
  generic_secret: "js.http_auth.modal.err.generic_secret",
  target_empty: "js.http_auth.modal.block.target_empty",
  target_invalid: "js.http_auth.modal.block.target_invalid",
  token_endpoint: "js.http_auth.modal.block.token_endpoint",
  https_required: "js.http_auth.modal.generic.https",
  request_not_found: "js.http_auth.modal.err.request_not_found",
  request_settled: "js.http_auth.modal.err.request_settled",
  requests_unavailable: "js.http_auth.modal.err.requests_unavailable",
  unavailable: "js.http_auth.modal.err.unavailable",
  internal: "js.http_auth.modal.err.internal",
  nonce_unavailable: "js.http_auth.modal.err.nonce_unavailable",
  slot_mismatch: "js.http_auth.modal.err.slot_mismatch",
  invalid_nonce: "js.http_auth.modal.err.invalid_nonce",
  secret_conflict: "js.http_auth.modal.err.secret_conflict",
  grant_requires_request: "js.http_auth.modal.err.grant_requires_request",
  interactive_oauth_unsupported: "js.http_auth.modal.err.interactive_oauth_unsupported",
  grant_requires_explicit_grant: "js.http_auth.modal.err.grant_requires_explicit_grant",
  confirm_mutation_required: "js.http_auth.modal.err.confirm_mutation_required",
  secret_reuse_forbidden: "js.http_auth.modal.err.secret_reuse_forbidden",
  confirm_secret_reuse_required: "js.http_auth.modal.err.confirm_secret_reuse_required",
  locked_field: "js.http_auth.modal.err.locked_field",
  request_required: "js.http_auth.modal.err.request_required",
  invalid_git_host: "js.http_auth.modal.err.invalid_git_host",
  client_id_not_allowed: "js.http_auth.modal.err.client_id_not_allowed",
  github_oauth_app_unconfigured: "js.http_auth.modal.err.github_oauth_app_unconfigured",
  client_id_required: "js.http_auth.modal.err.client_id_required",
  invalid_client_id: "js.http_auth.modal.err.invalid_client_id",
  invalid_scope: "js.http_auth.modal.err.invalid_scope",
  too_many_flows: "js.http_auth.modal.err.too_many_flows",
  provider_unreachable: "js.http_auth.modal.err.provider_unreachable",
  provider_response_invalid: "js.http_auth.modal.err.provider_response_invalid",
  provider_refused: "js.http_auth.modal.err.provider_refused",
  access_denied: "js.http_auth.modal.err.access_denied",
  expired_token: "js.http_auth.modal.err.expired_token",
  device_flow_disabled: "js.http_auth.modal.err.device_flow_disabled",
  flow_not_found: "js.http_auth.modal.err.flow_not_found",
  flow_not_authorized: "js.http_auth.modal.err.flow_not_authorized",
  save_failed: "js.http_auth.modal.err.save_failed",
  session_not_running: "js.http_auth.modal.err.session_not_running",
  grant_refused: "js.http_auth.modal.err.grant_refused",
  slot_not_grantable: "js.http_auth.modal.err.slot_not_grantable",
  grant_unavailable: "js.http_auth.modal.err.grant_unavailable",
  grant_failed: "js.http_auth.modal.err.grant_failed",
  network: "js.http_auth.modal.err.network",
  stale_review: "js.http_auth.modal.err.stale_review",
  synthetic: "js.http_auth.modal.err.synthetic",
  denied: "js.http_auth.modal.err.flow_denied",
  expired: "js.http_auth.modal.err.flow_expired",
  failed: "js.http_auth.modal.err.flow_failed",
  cancelled: "js.http_auth.modal.err.flow_cancelled",
};

const METHOD_LABEL_KEYS: Record<string, string> = {
  bearer: "js.http_auth.modal.method.bearer",
  header: "js.http_auth.modal.method.header",
  basic: "js.http_auth.modal.method.basic",
  query: "js.http_auth.modal.method.query",
  oauth2_client_credentials: "js.http_auth.modal.method.client_credentials",
  forge: "js.http_auth.modal.method.forge",
  generic: "js.http_auth.modal.method.generic",
  oauth2_device: "js.http_auth.modal.method.device",
  oauth2_pkce: "js.http_auth.modal.method.pkce",
};
const METHOD_SUB_KEYS: Record<string, string> = {
  bearer: "js.http_auth.modal.method.bearer_sub",
  header: "js.http_auth.modal.method.header_sub",
  basic: "js.http_auth.modal.method.basic_sub",
  query: "js.http_auth.modal.method.query_sub",
  oauth2_client_credentials: "js.http_auth.modal.method.client_credentials_sub",
  forge: "js.http_auth.modal.method.forge_sub",
  generic: "js.http_auth.modal.method.generic_sub",
};

// ------------------------------------------------------------------ model

export function errorKey(code: string): string {
  return ERROR_KEYS[code] || "js.http_auth.modal.err.unknown";
}

type Binding = Pick<HTTPAuthSlot, "git_host" | "api_host">;

function genericPKCE(method: string, slot?: Binding): boolean {
  return method === "oauth2_pkce" && !!slot && !slot.git_host && !slot.api_host;
}

export function methodLabelKey(method: string, slot?: Binding): string {
  if (genericPKCE(method, slot)) return METHOD_LABEL_KEYS.generic!;
  return METHOD_LABEL_KEYS[method] || "js.http_auth.modal.method.unknown";
}

function ipv4(host: string): number[] | null {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host);
  if (!m) return null;
  const out = m.slice(1).map((x) => Number(x));
  return out.every((n) => n >= 0 && n <= 255) ? out : null;
}

// plaintextHostAllowed mirrors the daemon's (7590)=a set: localhost and
// loopback, RFC1918, or ULA IP literals; other hostnames never qualify.
export function plaintextHostAllowed(host: string): boolean {
  const h = host.toLowerCase().replace(/^\[|\]$/g, "");
  if (h === "localhost") return true;
  const v4 = ipv4(h);
  if (v4) {
    const [a = 0, b = 0] = v4;
    return a === 127 || a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168);
  }
  if (h.includes(":")) {
    if (h === "::1") return true;
    return /^f[cd][0-9a-f]{0,2}:/.test(h);
  }
  return false;
}

export interface TargetClass {
  code: "empty" | "invalid" | "https" | "http_private" | "http_public";
  ok: boolean;
  scheme?: string;
  host?: string;
  authority?: string;
  path?: string;
}

export function classifyTarget(raw: string): TargetClass {
  const s = (raw || "").trim();
  if (!s) return { code: "empty", ok: false };
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return { code: "invalid", ok: false };
  }
  if ((u.protocol !== "https:" && u.protocol !== "http:") || !u.hostname || u.username || u.password || u.search || u.hash) {
    return { code: "invalid", ok: false };
  }
  const scheme = u.protocol.slice(0, -1);
  const base = { scheme, host: u.hostname, authority: u.host, path: u.pathname || "/" };
  if (scheme === "https") return { code: "https", ok: true, ...base };
  return plaintextHostAllowed(u.hostname) ? { code: "http_private", ok: true, ...base } : { code: "http_public", ok: false, ...base };
}

// forgeTarget mirrors wshttpauth.ForgeTarget: github.com maps to
// https://api.github.com/, a GitHub Enterprise host to https://<host>/api/v3,
// and a GitLab host to https://<host>/api/v4. The daemon re-derives and
// verifies this binding; the modal only displays and submits it.
export function forgeTarget(provider: ForgeProvider, gitHost: string): { target_url: string; api_host: string } | null {
  const h = (gitHost || "").trim();
  if (!/^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$/.test(h) || h.includes("..")) return null;
  const port = h.includes(":") ? Number(h.split(":")[1]) : 443;
  if (!(port > 0 && port < 65536)) return null;
  if (h.endsWith(":443")) return null;
  if (provider === "github") {
    if (h === "github.com") return { target_url: "https://api.github.com/", api_host: "api.github.com" };
    return { target_url: "https://" + h + "/api/v3", api_host: h };
  }
  return { target_url: "https://" + h + "/api/v4", api_host: h };
}

export function isInteractive(method: string): boolean {
  return method === "oauth2_device" || method === "oauth2_pkce";
}

function forgeOfSlot(s: HTTPAuthSlot): ForgeProvider | null {
  if (!s.git_host) return null;
  if (s.auth_method === "oauth2_pkce") return "gitlab";
  if (s.auth_method === "oauth2_device") return "github";
  if (s.auth_method === "header" && (s.field || "").toUpperCase() === "PRIVATE-TOKEN") return "gitlab";
  if (s.auth_method === "bearer") return /\/api\/v4\/?$/.test(s.target_url) ? "gitlab" : "github";
  return null;
}

export function methodKeyOf(s: Binding & { auth_method: string; field?: string; target_url?: string }): HTTPAuthMethodKey {
  if (genericPKCE(s.auth_method, s)) return "generic";
  if (isInteractive(s.auth_method)) return "forge";
  if (s.git_host && forgeOfSlot(s as HTTPAuthSlot)) return "forge";
  switch (s.auth_method) {
    case "header":
    case "basic":
    case "query":
    case "oauth2_client_credentials":
      return s.auth_method;
    default:
      return "bearer";
  }
}

export function injectionText(p: { auth_method: string; field?: string; prefix?: string }): string {
  switch (p.auth_method) {
    case "header":
      return (p.field || "?") + ": " + (p.prefix || "") + "••••";
    case "query":
      return "?" + (p.field || "?") + "=••••";
    case "basic":
      return "Authorization: Basic ‹base64›";
    default:
      return "Authorization: Bearer ••••";
  }
}

function stripSlot(s: HTTPAuthSlot | null | undefined): Record<string, unknown> | null {
  if (!s) return null;
  return {
    id: s.id, slot: s.slot, alias: s.alias || "", target_url: s.target_url, allow_http_plaintext: !!s.allow_http_plaintext,
    git_host: s.git_host || "", api_host: s.api_host || "", visibility: s.visibility || "", auth_method: s.auth_method,
    field: s.field || "", prefix: s.prefix || "", token_endpoint: s.token_endpoint || "", client_id: s.client_id || "",
    scopes: (s.scopes || []).join(" "), linked_provider: s.linked_provider || "",
  };
}

// fingerprint is the owner-reviewed server metadata: a fresh registration
// whose fingerprint differs must be re-reviewed before anything is sent.
export function fingerprint(reg: { request?: HTTPAuthProposal | null; existing?: HTTPAuthSlot | null }): string {
  const r = reg.request;
  return JSON.stringify({
    r: r ? { id: r.id, requester: r.requester, status: r.status || "", recipe: r.recipe, interrupted: !!r.save_interrupted } : null,
    e: stripSlot(reg.existing),
  });
}

export function initialState(reg: HTTPAuthRegistration, opts: HTTPAuthOpenOptions, config: HTTPAuthOAuthConfig | null): HTTPAuthState {
  const tuple: { request_id?: string; slot_id?: string } = {};
  if (opts.request_id) tuple.request_id = opts.request_id;
  if (opts.slot_id) tuple.slot_id = opts.slot_id;
  const request = reg.request || null;
  const existing = reg.existing || null;
  const st: HTTPAuthState = {
    mode: "user-new",
    entry: opts.entry || (opts.request_id ? "lead" : opts.forge ? "forge" : "settings"),
    tuple,
    nonce: reg.nonce,
    nonceSpent: false,
    fingerprint: fingerprint(reg),
    request,
    existing,
    linked: false,
    url: "",
    slot: "",
    alias: "",
    method: "bearer",
    proposedMethod: null,
    field: "",
    prefix: "",
    tokenEndpoint: "",
    authorizeEndpoint: "",
    extraAuthorizeParams: "",
    clientId: "",
    scopesText: "",
    httpOptin: false,
    visibility: "explicit-grant",
    grantSession: false,
    replaceSecret: true,
    forcedReplace: false,
    mut: { ack: false, choice: "new", reuse: false },
    forge: { provider: "github", host: "github.com", tab: "browser", scopes: [], clientId: "", flow: null, busy: false, error: "" },
    config,
    busy: false,
    error: "",
    settled: false,
    done: null,
  };
  const setForge = (provider: ForgeProvider, host: string) => {
    st.forge.provider = provider;
    st.forge.host = host;
    st.forge.scopes = defaultScopes(config, provider);
    st.forge.tab = githubDeviceBlocked(st) ? "pat" : "browser";
  };
  if (opts.request_id && request) {
    const rec = request.recipe;
    st.mode = rec.target_slot_id ? "lead-mutation" : "lead-new";
    st.url = rec.target_url;
    st.slot = rec.slot;
    st.alias = rec.alias || "";
    st.method = isInteractive(rec.auth_method) ? "bearer" : methodKeyOf({ auth_method: rec.auth_method });
    st.proposedMethod = st.method;
    st.field = rec.field || "";
    st.prefix = rec.prefix || "";
    st.tokenEndpoint = rec.token_endpoint || "";
    st.visibility = rec.visibility === "default-shared" ? "default-shared" : "explicit-grant";
    st.settled = !!request.status && request.status !== "pending";
    return st;
  }
  if (existing) {
    st.mode = "user-edit";
    st.url = existing.target_url;
    st.slot = existing.slot;
    st.alias = existing.alias || "";
    st.method = methodKeyOf(existing);
    st.field = existing.field || "";
    st.prefix = existing.prefix || "";
    st.tokenEndpoint = existing.token_endpoint || "";
    st.clientId = existing.client_id || "";
    st.scopesText = (existing.scopes || []).join(" ");
    st.httpOptin = !!existing.allow_http_plaintext;
    st.visibility = existing.visibility === "default-shared" ? "default-shared" : "explicit-grant";
    st.linked = existing.linked_provider === "openrouter";
    st.replaceSecret = !st.linked && !!opts.rotate && !isInteractive(existing.auth_method);
    const provider = forgeOfSlot(existing);
    if (st.method === "forge" && provider) {
      st.forge.provider = provider;
      st.forge.host = existing.git_host || "";
      st.forge.scopes = existing.scopes && existing.scopes.length ? existing.scopes.slice() : defaultScopes(config, provider);
      st.forge.clientId = existing.client_id || "";
      st.forge.tab = isInteractive(existing.auth_method) ? "browser" : "pat";
    }
    return st;
  }
  if (opts.target_url) st.url = opts.target_url;
  if (opts.forge) {
    st.method = "forge";
    setForge(opts.forge, opts.git_host || (opts.forge === "github" ? "github.com" : "gitlab.com"));
    st.slot = opts.forge === "github" ? "github" : "gitlab";
  } else {
    setForge("github", "github.com");
  }
  return st;
}

export function defaultScopes(config: HTTPAuthOAuthConfig | null, provider: ForgeProvider): string[] {
  const d = config && config.default_scopes && config.default_scopes[provider];
  return (d && d.length ? d : DEFAULT_SCOPES[provider]).slice();
}

export function scopeChoices(config: HTTPAuthOAuthConfig | null, provider: ForgeProvider): string[] {
  const d = config && config.scopes && config.scopes[provider];
  return (d && d.length ? d : ALL_SCOPES[provider]).slice();
}

// githubDeviceBlocked: github.com device sign-in needs the built-in OAuth
// App; when the daemon reports it unconfigured the browser path is disabled
// and the PAT tab is the default.
export function githubDeviceBlocked(st: HTTPAuthState): boolean {
  return st.method !== "generic" && st.forge.provider === "github" && st.forge.host.trim() === "github.com" && !(st.config && st.config.github_com_device);
}

export function isLead(st: HTTPAuthState): boolean {
  return st.mode === "lead-new" || st.mode === "lead-mutation";
}

export function forgeBrowser(st: HTTPAuthState): boolean {
  return st.method === "forge" && st.forge.tab === "browser";
}

export function interactiveEdit(st: HTTPAuthState): boolean {
  return st.mode === "user-edit" && !!st.existing && isInteractive(st.existing.auth_method);
}

function genericAllowed(s: HTTPAuthState): boolean {
  if (s.entry !== "settings" || isLead(s) || s.tuple.request_id || s.linked) return false;
  return s.existing ? genericPKCE(s.existing.auth_method, s.existing) : !s.tuple.slot_id;
}

function browserSignIn(s: HTTPAuthState): boolean {
  return s.method === "generic" || forgeBrowser(s);
}

function signInLocked(s: HTTPAuthState): boolean {
  return s.busy || s.forge.busy || !!s.forge.flow;
}

function genericBindingsChanged(s: HTTPAuthState): boolean {
  const ex = s.existing;
  return !!ex && (s.url !== ex.target_url || s.tokenEndpoint !== ex.token_endpoint || s.clientId !== ex.client_id);
}

const GENERIC_SECRET = "generic_client_secret";

// secretKinds lists only secrets used at Save. Generic PKCE reads its
// optional client secret exclusively at Start.
export function secretKinds(st: HTTPAuthState): string[] {
  if (st.linked || browserSignIn(st)) return [];
  switch (st.method) {
    case "basic":
      return ["username", "password"];
    case "oauth2_client_credentials":
      return ["client_secret"];
    default:
      return ["value"];
  }
}

// oauthSave: the save completes an authorized interactive sign-in flow.
export function oauthSave(st: HTTPAuthState): boolean {
  const flow = st.forge.flow;
  return browserSignIn(st) && flow?.status === "authorized" &&
    flow.provider === (st.method === "generic" ? "generic" : st.forge.provider);
}

export function needsNewSecret(st: HTTPAuthState): boolean {
  if (st.linked || browserSignIn(st)) return false;
  if (st.mode === "user-new" || st.mode === "lead-new") return true;
  if (st.mode === "lead-mutation") return st.mut.choice === "new";
  return st.replaceSecret;
}

function splitScopes(text: string): string[] {
  return text.split(/[\s,]+/).filter(Boolean);
}

// buildProfile is the slot metadata the owner reviews and submits. Forge
// bindings are derived from git_host exactly as the daemon maps them; lead
// requests keep the recipe's locked target, slot, and alias.
export function buildProfile(st: HTTPAuthState): HTTPAuthSlot {
  const out: HTTPAuthSlot = { slot: st.slot.trim(), target_url: st.url.trim(), visibility: st.visibility, auth_method: "bearer" };
  const alias = st.alias.trim();
  if (alias) out.alias = alias;
  if (isLead(st) && st.request) {
    const rec = st.request.recipe;
    out.slot = rec.slot;
    out.target_url = rec.target_url;
    if (rec.alias) out.alias = rec.alias;
    else delete out.alias;
  }
  if (interactiveEdit(st) && st.existing) {
    const ex = st.existing;
    const p: HTTPAuthSlot = { ...ex, visibility: st.visibility };
    delete p.expires_at;
    delete p.linked_provider;
    if (alias) p.alias = alias;
    else delete p.alias;
    return p;
  }
  switch (st.method) {
    case "header":
      out.auth_method = "header";
      out.field = st.field.trim();
      if (st.prefix) out.prefix = st.prefix;
      break;
    case "basic":
      out.auth_method = "basic";
      break;
    case "query":
      out.auth_method = "query";
      out.field = st.field.trim();
      break;
    case "oauth2_client_credentials":
      out.auth_method = "oauth2_client_credentials";
      out.token_endpoint = st.tokenEndpoint.trim();
      out.client_id = st.clientId.trim();
      if (splitScopes(st.scopesText).length) out.scopes = splitScopes(st.scopesText);
      break;
    case "generic":
      out.auth_method = "oauth2_pkce";
      out.token_endpoint = st.tokenEndpoint;
      out.client_id = st.clientId;
      out.scopes = genericScopes(st.scopesText);
      break;
    case "forge": {
      const map = forgeTarget(st.forge.provider, st.forge.host);
      out.git_host = st.forge.host.trim();
      out.api_host = map ? map.api_host : "";
      out.target_url = map ? map.target_url : "";
      if (st.forge.tab === "browser") {
        out.auth_method = st.forge.provider === "github" ? "oauth2_device" : "oauth2_pkce";
      } else if (st.forge.provider === "github") {
        out.auth_method = "bearer";
      } else {
        out.auth_method = "header";
        out.field = "PRIVATE-TOKEN";
      }
      break;
    }
    default:
      out.auth_method = "bearer";
  }
  if (isLead(st) && st.request && out.auth_method === st.request.recipe.auth_method) {
    const rec = st.request.recipe;
    if (rec.field) out.field = rec.field;
    else delete out.field;
    if (rec.prefix) out.prefix = rec.prefix;
    else delete out.prefix;
    if (rec.token_endpoint) out.token_endpoint = rec.token_endpoint;
    else delete out.token_endpoint;
  }
  // A lead recipe cannot name a forge binding. An unchanged destination keeps
  // the stored one; a different destination cannot carry it.
  const bound = st.mode === "lead-mutation" ? st.existing : null;
  if (bound && out.target_url === bound.target_url && (bound.git_host || bound.api_host)) {
    out.git_host = bound.git_host;
    out.api_host = bound.api_host;
  }
  if (st.method !== "generic" && classifyTarget(out.target_url).code === "http_private" && st.httpOptin) out.allow_http_plaintext = true;
  if (st.mode === "user-edit" && st.existing && st.existing.id) out.id = st.existing.id;
  return out;
}

// protectedChanged: the store keeps a stored secret only when the
// destination and injection are unchanged, so any change forces re-entry.
export function protectedChanged(st: HTTPAuthState, p: HTTPAuthSlot): boolean {
  if (st.mode !== "user-edit" || !st.existing || st.linked) return false;
  const ex = st.existing;
  const norm = (v: string | undefined) => (v || "").trim();
  return norm(p.target_url) !== norm(ex.target_url) || p.auth_method !== ex.auth_method || norm(p.field) !== norm(ex.field) ||
    (p.prefix || "") !== (ex.prefix || "") || norm(p.token_endpoint) !== norm(ex.token_endpoint) || norm(p.client_id) !== norm(ex.client_id) ||
    !!p.allow_http_plaintext !== !!ex.allow_http_plaintext || norm(p.git_host) !== norm(ex.git_host);
}

// blockers returns i18n keys (with args) explaining why Save is disabled.
export function blockers(st: HTTPAuthState, p: HTTPAuthSlot, filled: Record<string, boolean>): Array<[string, ...string[]]> {
  const b: Array<[string, ...string[]]> = [];
  if (st.settled) b.push(["js.http_auth.modal.block.settled"]);
  const cls = classifyTarget(p.target_url);
  if (st.linked && cls.ok && (cls.scheme !== "https" || cls.authority !== "openrouter.ai" || p.auth_method !== "bearer")) {
    b.push(["js.http_auth.modal.err.read_only"]);
  }
  if (st.method === "forge" && !forgeTarget(st.forge.provider, st.forge.host)) b.push(["js.http_auth.modal.block.git_host"]);
  else if (cls.code === "empty") b.push(["js.http_auth.modal.block.target_empty"]);
  else if (cls.code === "invalid") b.push(["js.http_auth.modal.block.target_invalid"]);
  else if (st.method === "generic" && cls.code !== "https") b.push(["js.http_auth.modal.generic.https"]);
  else if (cls.code === "http_public") b.push(["js.http_auth.modal.block.https_required"]);
  else if (cls.code === "http_private" && !st.httpOptin) b.push(["js.http_auth.modal.block.optin"]);
  if (!/^[a-z0-9][a-z0-9._-]{0,63}$/.test(p.slot)) b.push(["js.http_auth.modal.block.slot_name"]);
  if (p.alias && (!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(p.alias) || p.alias === "localhost")) b.push(["js.http_auth.modal.block.alias"]);
  if (p.auth_method === "header" && (!/^[!#$%&'*+\-.^_`|~0-9A-Za-z]{1,64}$/.test(p.field || "") || FORBIDDEN_HEADERS.has((p.field || "").toLowerCase()))) b.push(["js.http_auth.modal.block.header"]);
  if (p.auth_method === "query" && !/^[A-Za-z0-9._~-]{1,64}$/.test(p.field || "")) b.push(["js.http_auth.modal.block.query"]);
  if (p.auth_method === "oauth2_client_credentials") {
    const tc = classifyTarget(p.token_endpoint || "");
    if (!p.token_endpoint) b.push(["js.http_auth.modal.block.token_endpoint"]);
    else if (!(tc.code === "https" || (tc.code === "http_private" && cls.code === "http_private" && st.httpOptin))) b.push(["js.http_auth.modal.block.token_endpoint_https"]);
    if (!p.client_id) b.push(["js.http_auth.modal.block.client_id"]);
  }
  if (st.method === "generic" && (!genericAllowed(st) || genericBindingsChanged(st))) b.push(["js.http_auth.modal.err.locked_field"]);
  if (browserSignIn(st) && !oauthSave(st)) {
    // Only a pure metadata edit can keep the stored OAuth token.
    const edited = st.method === "generic" && (st.authorizeEndpoint || st.extraAuthorizeParams || filled[GENERIC_SECRET] ||
      genericScopes(st.scopesText).join(" ") !== (st.existing?.scopes || []).join(" "));
    if (!interactiveEdit(st) || st.forge.flow || st.forge.busy || edited) b.push(["js.http_auth.modal.block.sign_in"]);
  }
  if (needsNewSecret(st)) {
    for (const kind of secretKinds(st)) {
      if (kind === "password") continue;
      if (!filled[kind]) b.push([kind === "username" ? "js.http_auth.modal.block.username" : kind === "client_secret" ? "js.http_auth.modal.block.client_secret" : "js.http_auth.modal.block.secret"]);
    }
  }
  if (st.mode === "lead-mutation") {
    if (!st.existing) b.push(["js.http_auth.modal.block.existing_missing"]);
    if (!st.mut.ack) b.push(["js.http_auth.modal.block.ack"]);
    else if (st.mut.choice === "keep" && !st.mut.reuse) b.push(["js.http_auth.modal.block.reuse"]);
  }
  return b;
}

export function keepAllowed(st: HTTPAuthState, p: HTTPAuthSlot): boolean {
  return !st.linked && !!st.existing && st.existing.auth_method === p.auth_method;
}

// buildSaveBody assembles the POST /save body. Secret material comes from
// the caller (the live inputs) and is never copied into state.
export function buildSaveBody(st: HTTPAuthState, p: HTTPAuthSlot, secrets: Record<string, string>): Record<string, unknown> {
  const body: Record<string, unknown> = { nonce: st.nonce };
  if (st.tuple.request_id) body.request_id = st.tuple.request_id;
  if (st.tuple.slot_id) body.slot_id = st.tuple.slot_id;
  if (st.linked) {
    body.profile = p;
    return body;
  }
  if (oauthSave(st) && st.forge.flow) {
    const prof: Record<string, unknown> = { slot: p.slot, visibility: p.visibility };
    if (p.alias) prof.alias = p.alias;
    body.profile = prof;
    body.oauth_flow_id = st.forge.flow.flow_id;
    return body;
  }
  body.profile = p;
  const fresh = needsNewSecret(st);
  if (fresh) {
    const secret: Record<string, string> = {};
    for (const kind of secretKinds(st)) {
      const v = secrets[kind];
      if (v) secret[kind] = v;
    }
    body.secret = secret;
  } else if (st.mode === "user-edit" || st.mode === "lead-mutation") {
    body.keep_secret = true;
  }
  if (st.mode === "lead-mutation") {
    body.confirm_mutation = st.mut.ack;
    if (!fresh) body.confirm_secret_reuse = st.mut.reuse;
  }
  if (st.mode === "lead-new" && st.grantSession && p.visibility === "explicit-grant") body.grant_session = true;
  return body;
}

// A literal row label is a field name shown as is, not a translation key.
export function diffRows(st: HTTPAuthState, p: HTTPAuthSlot): Array<{ label: string; old: string; now: string; changed: boolean; literal?: boolean }> {
  const ex = st.existing;
  if (!ex) return [];
  const rows: Array<[string, string, string]> = [
    ["js.http_auth.modal.diff.target", ex.target_url, p.target_url],
    ["js.http_auth.modal.diff.method", ex.auth_method, p.auth_method],
    ["js.http_auth.modal.diff.injection", injectionText(ex), injectionText(p)],
    ["js.http_auth.modal.diff.token_endpoint", ex.token_endpoint || "—", p.token_endpoint || "—"],
    ["js.http_auth.modal.diff.slot", ex.slot + (ex.alias ? " · " + ex.alias : ""), p.slot + (p.alias ? " · " + p.alias : "")],
    ["js.http_auth.modal.diff.visibility", ex.visibility || "", p.visibility || ""],
  ];
  const out: ReturnType<typeof diffRows> = rows.map(([label, a, b]) => ({ label, old: a, now: b, changed: a !== b }));
  if (ex.git_host || ex.api_host || p.git_host || p.api_host) {
    for (const label of ["git_host", "api_host"] as const) {
      const a = ex[label] || "—";
      const b = p[label] || "—";
      out.push({ label, old: a, now: b, changed: a !== b, literal: true });
    }
  }
  return out;
}

export function safeAuthorizePath(path: string | undefined): string {
  return path && /^\/[^/\\]/.test(path) ? path : "";
}

export function safeVerificationURI(uri: string | undefined): string {
  if (!uri) return "";
  try {
    const u = new URL(uri);
    return u.protocol === "https:" ? u.href : "";
  } catch {
    return "";
  }
}

// ------------------------------------------------------------- controller

export interface HTTPAuthEnv {
  doc: Document;
  win?: { dispatchEvent?: (e: Event) => boolean; CustomEvent?: typeof CustomEvent } | null;
  fetch: (url: string, init?: RequestInit) => Promise<Response>;
  t: (key: string, ...args: unknown[]) => string;
  now: () => number;
  setTimeout: (fn: () => void, ms: number) => unknown;
  clearTimeout: (id: unknown) => void;
  open?: (url: string, target: string, features: string) => unknown;
  clipboard?: { writeText(text: string): Promise<void> } | null;
  mount?: () => Element | null;
  /** The rail label of a session by reply ID, "" when the page shows none. */
  railName?: (replyID: string) => string;
}

export interface HTTPAuthController {
  open(opts?: HTTPAuthOpenOptions): Promise<boolean>;
  close(): void;
  isOpen(): boolean;
  // Test/diagnostic view; never carries secret material.
  state(): HTTPAuthState | null;
}

interface ApiResult<T> {
  ok: boolean;
  status: number;
  data: T | null;
  code: string;
}

type Child = Node | string | null | undefined | false | Child[];

export function createHTTPAuthModal(env: HTTPAuthEnv): HTTPAuthController {
  const doc = env.doc;
  const tips = doc.defaultView!.WsInfoTip;
  const T = (key: string, ...args: unknown[]) => env.t(key, ...args);
  let st: HTTPAuthState | null = null;
  let opts: HTTPAuthOpenOptions = {};
  let openSeq = 0;
  let pollTimer: unknown = null;
  let focusTimer: unknown = null;
  const secretEls: Record<string, HTMLInputElement> = {};
  const secretTrusted: Record<string, boolean> = {};
  let els: Record<string, HTMLElement> = {};
  let root: HTMLElement | null = null;
  let pendingRefocus = "";
  // The requester's display label, resolved once per render so the badge,
  // warning, consent and lock texts cannot disagree.
  let requesterName = "";

  function h(tag: string, attrs?: Record<string, unknown> | null, ...kids: Child[]): HTMLElement {
    const n = doc.createElement(tag);
    if (attrs) {
      for (const k of Object.keys(attrs)) {
        const v = attrs[k];
        if (v === undefined || v === null || v === false) continue;
        if (k === "class") n.className = String(v);
        else if (k === "text") n.textContent = String(v);
        else if (k.startsWith("on") && typeof v === "function") n.addEventListener(k.slice(2), v as EventListener);
        else if (k === "value" || k === "checked" || k === "disabled" || k === "readOnly" || k === "type" || k === "hidden" || k === "tabIndex") (n as unknown as Record<string, unknown>)[k] = v;
        else n.setAttribute(k, v === true ? "" : String(v));
      }
    }
    if (pendingRefocus && attrs?.["data-ha"] === pendingRefocus && !attrs.disabled) els.focus = n;
    append(n, kids);
    return n;
  }
  function append(n: Node, kids: Child[]) {
    for (const k of kids) {
      if (k === null || k === undefined || k === false) continue;
      if (Array.isArray(k)) append(n, k);
      else n.appendChild(typeof k === "string" ? doc.createTextNode(k) : k);
    }
  }
  function help(label: string, text: string): HTMLElement {
    return tips.create(doc, text, label).el;
  }
  function unmount() {
    if (!root) return;
    tips.dismiss(root);
    root.parentNode?.removeChild(root);
    root = null;
  }
  function clear(n: Node) {
    tips.dismiss(n);
    while (n.firstChild) n.removeChild(n.firstChild);
  }

  async function api<R>(method: string, path: string, body?: unknown): Promise<ApiResult<R>> {
    let res: Response;
    try {
      const init: RequestInit = { method, credentials: "same-origin", headers: { Accept: "application/json" } };
      if (body !== undefined) {
        init.headers = { Accept: "application/json", "Content-Type": "application/json" };
        init.body = JSON.stringify(body);
      }
      res = await env.fetch(API + path, init);
    } catch {
      return { ok: false, status: 0, data: null, code: "network" };
    }
    let data: unknown = null;
    try {
      data = await res.json();
    } catch {
      data = null;
    }
    if (!res.ok) {
      const code = data && typeof (data as { error?: unknown }).error === "string" ? (data as { error: string }).error : "unavailable";
      return { ok: false, status: res.status, data: null, code };
    }
    return { ok: true, status: res.status, data: data as R, code: "" };
  }

  // requesterIdentity shows who is asking: the rail label when there is one,
  // always followed by the reply ID in its own element, so a label cannot pass
  // for another session. Both come from the registration's requester ID.
  function requesterIdentity(): Child {
    const id = st && st.request ? st.request.requester : "";
    return h("span", { class: "d-ha-who" },
      requesterName ? [h("bdi", { class: "d-ha-who-label", "data-ha": "requester-label", text: requesterName }), " "] : null,
      h("code", { class: "d-ha-who-id", "data-ha": "requester-id", text: id }));
  }

  // withRequester renders a translated sentence whose {0} is the requester.
  function withRequester(key: string, ...rest: unknown[]): Child[] {
    const mark = "\uE000";
    return T(key, mark, ...rest).split(mark).map((text, i) => (i ? [requesterIdentity(), text] : text));
  }

  function errText(code: string): string {
    return T(errorKey(code), code);
  }

  function trusted<E extends Event>(fn: (e: E) => void, onSynthetic?: (e: E) => void) {
    return (e: E) => {
      if (!e || e.isTrusted !== true) {
        if (onSynthetic) onSynthetic(e);
        else if (st) {
          st.error = errText("synthetic");
          refresh();
        }
        return;
      }
      fn(e);
    };
  }

  function notifyChange(outcome: HTTPAuthOutcome) {
    const w = env.win;
    if (w && typeof w.dispatchEvent === "function" && typeof w.CustomEvent === "function") {
      w.dispatchEvent(new w.CustomEvent("ws:http-auth-changed", { detail: outcome }));
    }
  }

  function emit(outcome: HTTPAuthOutcome) {
    notifyChange(outcome);
    if (opts.onDone) {
      try {
        opts.onDone(outcome);
      } catch {
        // A caller's refresh failure must not break the modal.
      }
    }
  }

  function stopPoll() {
    if (pollTimer !== null) env.clearTimeout(pollTimer);
    pollTimer = null;
  }

  function wipeSecrets() {
    for (const k of Object.keys(secretEls)) {
      const el = secretEls[k];
      if (el) el.value = "";
      delete secretEls[k];
      delete secretTrusted[k];
    }
  }

  function abandonFlow(flow?: HTTPAuthFlowView | null) {
    if (flow && (flow.status === "pending" || flow.status === "authorized")) {
      // Best effort, including a Start response that arrived after close.
      void api("POST", "/oauth/cancel", { flow_id: flow.flow_id });
    }
  }

  function close() {
    openSeq++;
    stopPoll();
    if (focusTimer !== null) env.clearTimeout(focusTimer);
    focusTimer = null;
    abandonFlow(st?.forge.flow);
    wipeSecrets();
    unmount();
    els = {};
    st = null;
  }

  async function mint(tuple: { request_id?: string; slot_id?: string }): Promise<ApiResult<HTTPAuthRegistration>> {
    return api<HTTPAuthRegistration>("POST", "/registrations", tuple);
  }

  // freshNonce re-mints a spent nonce with the identical tuple. When the
  // server metadata changed it re-renders the new metadata and returns false
  // so the owner reviews again instead of the action proceeding.
  async function freshNonce(): Promise<boolean> {
    const cur = st;
    if (!cur) return false;
    if (!cur.nonceSpent) return true;
    const r = await mint(cur.tuple);
    if (st !== cur) return false;
    if (!r.ok || !r.data) {
      cur.error = errText(r.code);
      if (r.code === "request_settled" || r.code === "request_not_found") cur.settled = true;
      return false;
    }
    const fp = fingerprint(r.data);
    if (fp !== cur.fingerprint) {
      const next = initialState(r.data, opts, cur.config);
      stopPoll();
      abandonFlow(cur.forge.flow);
      if (next.linked || next.method !== cur.method || cur.method === "generic") wipeSecrets();
      next.error = errText("stale_review");
      st = next;
      render();
      return false;
    }
    cur.nonce = r.data.nonce;
    cur.nonceSpent = false;
    return true;
  }

  async function open(o?: HTTPAuthOpenOptions): Promise<boolean> {
    const next = o || {};
    if (st && root && !st.done && !next.forge &&
        (st.tuple.request_id || "") === (next.request_id || "") && (st.tuple.slot_id || "") === (next.slot_id || "")) {
      // Re-entry for the same target keeps the in-progress review (and any
      // owner-entered secret) instead of minting a second form.
      focusModal();
      return true;
    }
    if (st) close();
    opts = next;
    const seq = ++openSeq;
    const tuple: { request_id?: string; slot_id?: string } = {};
    if (next.request_id) tuple.request_id = next.request_id;
    if (next.slot_id) tuple.slot_id = next.slot_id;
    const reg = await mint(tuple);
    if (seq !== openSeq) return false;
    if (!reg.ok || !reg.data) {
      renderFailure(reg.code);
      return true;
    }
    if (next.request_id && !reg.data.request) {
      renderFailure("request_not_found");
      return true;
    }
    let config: HTTPAuthOAuthConfig | null = null;
    if (!next.request_id) {
      const c = await api<HTTPAuthOAuthConfig>("GET", "/oauth/config");
      if (seq !== openSeq) return false;
      config = c.ok ? c.data : null;
    }
    st = initialState(reg.data, next, config);
    if (st.settled) st.error = errText("request_settled");
    render();
    return true;
  }

  function focusModal() {
    if (focusTimer !== null) env.clearTimeout(focusTimer);
    focusTimer = env.setTimeout(() => {
      focusTimer = null;
      const target = els.focus || els.modal;
      if (target && typeof (target as HTMLElement).focus === "function") (target as HTMLElement).focus();
    }, 0);
  }

  function mountRoot(): Element {
    const m = env.mount ? env.mount() : null;
    return m || doc.body;
  }

  function scrimShell(): { scrim: HTMLElement; modal: HTMLElement } {
    const scrim = h("div", { class: "d-ha-scrim", "data-ws-dom-exclude": "1" });
    const modal = h("div", { class: "d-ha-modal", role: "dialog", "aria-modal": "true", "aria-labelledby": "d-ha-m-title", "data-ws-dom-exclude": "1", tabIndex: -1 });
    scrim.appendChild(modal);
    // Native checkbox/radio activation can emit trusted change events even
    // for a scripted click. Cancel that activation before change is dispatched.
    scrim.addEventListener("click", e => {
      if (!e.isTrusted && (e.target as Element).matches('input[type="checkbox"], input[type="radio"], label, label *')) {
        e.preventDefault();
      }
    }, true);
    scrim.addEventListener("keydown", (e: Event) => {
      if ((e as KeyboardEvent).key === "Escape") {
        e.preventDefault();
        close();
      }
    });
    return { scrim, modal };
  }

  function renderFailure(code: string) {
    unmount();
    const { scrim, modal } = scrimShell();
    append(modal, [
      h("div", { class: "d-ha-m-hd" }, h("h3", { id: "d-ha-m-title", text: T("js.http_auth.modal.title.error") }), h("span", { class: "d-ha-sp" }), closeX()),
      h("div", { class: "d-ha-m-body" }, h("div", { class: "d-ha-err", role: "alert", text: errText(code) })),
      h("div", { class: "d-ha-m-ft" }, h("span", { class: "why" }), h("button", { class: "d-ha-btn", type: "button", onclick: () => close(), text: T("js.http_auth.modal.close") })),
    ]);
    root = scrim;
    els = { modal, scrim };
    mountRoot().appendChild(scrim);
    focusModal();
  }

  function closeX(): HTMLElement {
    const lead = !!st && isLead(st);
    return h("button", {
      class: "d-ha-x", type: "button", "data-ha": "close",
      "aria-label": T(lead ? "js.http_auth.modal.close_pending" : "js.http_auth.modal.close"),
      onclick: () => close(),
    }, "×");
  }

  function title(s: HTTPAuthState): string {
    switch (s.mode) {
      case "lead-new":
        return T("js.http_auth.modal.title.lead_new");
      case "lead-mutation":
        return T("js.http_auth.modal.title.lead_mutation");
      case "user-edit":
        return s.replaceSecret && opts.rotate ? T("js.http_auth.modal.title.rotate", s.slot) : T("js.http_auth.modal.title.edit", s.slot);
      default:
        return s.method === "forge" ? T("js.http_auth.modal.title.forge") : T("js.http_auth.modal.title.new");
    }
  }

  function secretInput(kind: string, labelKey: string, placeholder: string): HTMLElement {
    const s = st as HTTPAuthState;
    if (kind !== GENERIC_SECRET && !needsNewSecret(s) && (s.mode === "user-edit" || s.mode === "lead-mutation")) {
      return h("div", { class: "d-ha-field" },
        h("span", { class: "flbl" }, T(labelKey), h("span", { class: "d-ha-opt", text: T(s.mode === "lead-mutation" ? "js.http_auth.modal.secret.reused" : "js.http_auth.modal.secret.stored") })),
        h("div", { class: "d-ha-masked" }, h("code", null, "••••••••"),
          s.mode === "user-edit" && !s.forcedReplace ? h("button", {
            class: "d-ha-btn sm", type: "button", "data-ha": "replace",
            onclick: trusted(() => {
              s.replaceSecret = true;
              render();
            }),
            text: T("js.http_auth.modal.secret.replace"),
          }) : null));
    }
    let inp = secretEls[kind];
    if (!inp) {
      inp = h("input", {
        class: "d-ha-inp mono", type: kind === "username" ? "text" : "password", autocomplete: kind === "username" ? "off" : "new-password",
        spellcheck: "false", "data-ws-dom-exclude": "1", "data-ha-secret": kind,
      }) as HTMLInputElement;
      const el = inp;
      el.addEventListener("input", (e: Event) => {
        if (!e || e.isTrusted !== true || el.readOnly) {
          // A value written by script is not owner-entered: drop it.
          el.value = "";
          secretTrusted[kind] = false;
        } else {
          secretTrusted[kind] = el.value !== "";
        }
        refresh();
      });
      secretEls[kind] = el;
    }
    inp.readOnly = kind === GENERIC_SECRET && signInLocked(s);
    inp.setAttribute("aria-label", T(labelKey));
    inp.setAttribute("placeholder", placeholder);
    const field = h("div", { class: "d-ha-field" }, h("label", null, T(labelKey), kind === "password" || kind === GENERIC_SECRET ? h("span", { class: "d-ha-opt", text: T("js.http_auth.modal.optional") }) : null));
    if (kind === "username") {
      field.appendChild(inp);
      return field;
    }
    // A redraw creates a new, unpressed reveal button for the retained input.
    inp.type = "password";
    const el = inp;
    const eye = h("button", {
      class: "d-ha-ibtn", type: "button", "aria-pressed": "false", "aria-label": T("js.http_auth.modal.secret.reveal"),
      onclick: trusted(() => {
        const show = el.type === "password";
        el.type = show ? "text" : "password";
        eye.setAttribute("aria-pressed", String(show));
      }),
    }, h("span", { class: "d-ha-eye", "aria-hidden": "true" }));
    field.appendChild(h("div", { class: "d-ha-secret" }, el, eye));
    return field;
  }

  function textField(labelKey: string, value: string, set: (v: string) => void, o: { placeholder?: string; readOnly?: boolean; optKey?: string; ha?: string } = {}): HTMLElement {
    const inp = h("input", { class: "d-ha-inp mono", value, readOnly: !!o.readOnly, spellcheck: "false", "aria-label": T(labelKey), placeholder: o.placeholder || "", "data-ha": o.ha || null }) as HTMLInputElement;
    inp.addEventListener("input", (e: Event) => {
      if (!e || e.isTrusted !== true || o.readOnly) {
        inp.value = value;
        return;
      }
      value = inp.value;
      set(inp.value);
      refresh();
    });
    return h("div", { class: "d-ha-field" }, h("label", null, T(labelKey), o.optKey ? h("span", { class: "d-ha-opt", text: T(o.optKey) }) : null), inp);
  }

  function checkbox(checked: boolean, set: (v: boolean) => void, ha: string, disabled?: boolean): HTMLInputElement {
    const c = h("input", { type: "checkbox", checked, disabled: !!disabled, "data-ha": ha }) as HTMLInputElement;
    c.addEventListener("change", (e: Event) => {
      if (!e || e.isTrusted !== true) {
        // Consent must come from the owner's own click.
        c.checked = checked;
        return;
      }
      checked = c.checked;
      set(c.checked);
    });
    return c;
  }

  function note(kind: string, kids: Child[]): HTMLElement {
    return h("div", { class: "d-ha-note " + kind }, h("div", null, kids));
  }

  // render rebuilds the modal structure. Cached secret inputs are re-used so
  // owner-entered values survive redraws within the same method.
  function render(refocus?: string) {
    const s = st;
    if (!s) return;
    pendingRefocus = refocus || doc.activeElement?.getAttribute("data-ha") || "";
    unmount();
    const { scrim, modal } = scrimShell();
    els = { scrim, modal };
    const lead = isLead(s);
    requesterName = lead && s.request && env.railName ? requesterLabel(env.railName(s.request.requester), s.request.requester) : "";
    const src = lead && s.request
      ? h("span", { class: "d-ha-src d-ha-lead" }, h("span", null, withRequester("js.http_auth.modal.src.lead")))
      : h("span", { class: "d-ha-src", text: T(s.entry === "forge" ? "js.http_auth.modal.src.forge" : "js.http_auth.modal.src.settings") });
    append(modal, [h("div", { class: "d-ha-m-hd" }, h("h3", { id: "d-ha-m-title", text: title(s) }), src, h("span", { class: "d-ha-sp" }), closeX())]);
    const body = h("div", { class: "d-ha-m-body" });
    els.err = h("div", { class: "d-ha-err", role: "alert", hidden: true });
    body.appendChild(els.err);
    if (s.done) {
      renderDone(s, body);
      modal.appendChild(body);
      modal.appendChild(h("div", { class: "d-ha-m-ft" }, h("span", { class: "why" }), h("button", { class: "d-ha-btn pri", type: "button", "data-ha": "done-close", onclick: () => close(), text: T("js.http_auth.modal.close") })));
      mount(scrim);
      return;
    }
    if (lead && s.request && s.request.save_interrupted) {
      body.appendChild(note("warn", [h("b", { text: T("js.http_auth.modal.interrupted.title") }), " ", T("js.http_auth.modal.interrupted.body")]));
    }
    els.lock = h("section", { class: "d-ha-lock", "aria-label": T("js.http_auth.modal.lock.aria") });
    body.appendChild(els.lock);
    if (lead && s.request) {
      body.appendChild(h("p", { class: "d-ha-reason" }, h("span", { class: "q", text: T("js.http_auth.modal.reason") }), h("span", { class: "txt", text: s.request.recipe.reason || "—" })));
    } else if (s.method !== "forge") {
      body.appendChild(targetSection(s));
    } else if (s.mode === "user-new" || s.mode === "user-edit") {
      body.appendChild(slotSection(s));
    }
    if (s.method !== "generic") {
      els.optin = h("div", { class: "d-ha-optin", hidden: true, role: "group" },
        h("div", { class: "hd", text: T("js.http_auth.modal.optin.title") }),
        h("p", { text: T("js.http_auth.modal.optin.body") }),
        h("label", { class: "d-ha-chk" }, checkbox(s.httpOptin, (v) => {
          s.httpOptin = v;
          refresh();
        }, "optin"), h("span", { text: T("js.http_auth.modal.optin.check") })));
      body.appendChild(els.optin);
    }
    const credentials = methodSection(s);
    if (!s.linked) {
      els.fields = h("div", { class: "d-ha-fields" });
      buildFields(s, els.fields);
      credentials.appendChild(els.fields);
    }
    body.appendChild(credentials);
    body.appendChild(visibilitySection(s));
    if (s.mode === "lead-mutation") body.appendChild(mutationSection(s));
    if (s.mode === "user-edit") {
      els.diffTbl = h("div", { class: "d-ha-diff-tbl", role: "table", "aria-label": T("js.http_auth.modal.diff.aria") });
      els.editDiff = h("section", { class: "d-ha-diff", hidden: true }, els.diffTbl);
      body.appendChild(els.editDiff);
    }
    modal.appendChild(body);
    modal.appendChild(footer(s));
    modal.appendChild(h("div", { class: "d-ha-foot-trust", text: T(s.linked ? "js.http_auth.store.linked_note" : "js.http_auth.modal.trust_footer") }));
    mount(scrim);
  }

  function mount(scrim: HTMLElement) {
    root = scrim;
    mountRoot().appendChild(scrim);
    refresh();
    if (scrim !== root) return;
    pendingRefocus = "";
    focusModal();
  }

  function renderDone(s: HTTPAuthState, body: HTMLElement) {
    const d = s.done as HTTPAuthOutcome;
    const slot = d.slot;
    body.appendChild(note("ok", [h("b", { text: T("js.http_auth.modal.done.saved") }), " ", slot ? slot.slot + " · " + slot.target_url + " · " + T(methodLabelKey(slot.auth_method, slot)) : ""]));
    if (d.grant_error) {
      els.grantError = note("warn", [h("b", { text: T("js.http_auth.modal.done.grant_failed") }), " ", errText(d.grant_error), " ", T("js.http_auth.modal.done.grant_manual")]);
      body.appendChild(els.grantError);
    }
  }

  function mutationSection(s: HTTPAuthState): HTMLElement {
    const ex = s.existing;
    els.diffTbl = h("div", { class: "d-ha-diff-tbl", role: "table", "aria-label": T("js.http_auth.modal.diff.aria") });
    const ack = checkbox(s.mut.ack, (v) => {
      s.mut.ack = v;
      if (!v) {
        s.mut.choice = "new";
        s.mut.reuse = false;
      }
      render();
    }, "mut-ack");
    const rNew = h("input", { type: "radio", name: "d-ha-mut-secret", checked: s.mut.choice === "new", disabled: !s.mut.ack, "data-ha": "mut-new" }) as HTMLInputElement;
    const rKeep = h("input", { type: "radio", name: "d-ha-mut-secret", checked: s.mut.choice === "keep", disabled: !s.mut.ack || !keepAllowed(s, buildProfile(s)), "data-ha": "mut-keep" }) as HTMLInputElement;
    rNew.addEventListener("change", trusted(() => {
      s.mut.choice = "new";
      s.mut.reuse = false;
      render();
    }, () => {
      rNew.checked = s.mut.choice === "new";
    }));
    rKeep.addEventListener("change", trusted(() => {
      s.mut.choice = "keep";
      render();
    }, () => {
      rKeep.checked = s.mut.choice === "keep";
    }));
    const reuse = checkbox(s.mut.reuse, (v) => {
      s.mut.reuse = v;
      refresh();
    }, "mut-reuse");
    els.keepLbl = h("span", null);
    els.reuseWrap = h("label", { class: "d-ha-chk sub2", hidden: s.mut.choice !== "keep" }, reuse, h("span", { text: T("js.http_auth.modal.mut.reuse_check", ex ? ex.target_url : "?", s.request ? s.request.recipe.target_url : "?") }));
    return h("section", { class: "d-ha-diff", "aria-label": T("js.http_auth.modal.mut.aria") },
      h("div", { class: "d-ha-diff-hd" }, h("div", null,
        h("b", { text: T("js.http_auth.modal.mut.title") }),
        h("p", null, withRequester("js.http_auth.modal.mut.body", ex ? ex.slot : "?")))),
      els.diffTbl,
      h("div", { class: "d-ha-diff-confirm" },
        h("label", { class: "d-ha-chk" }, ack, h("span", { text: T("js.http_auth.modal.mut.ack") })),
        h("div", { class: "sub" },
          h("label", { class: "d-ha-chk" }, rNew, h("span", null, h("b", { text: T("js.http_auth.modal.mut.new") }), " ", T("js.http_auth.modal.mut.new_hint"))),
          h("label", { class: "d-ha-chk" }, rKeep, els.keepLbl),
          els.reuseWrap)));
  }

  function targetSection(s: HTTPAuthState): HTMLElement {
    const edit = s.mode === "user-edit";
    const url = s.linked
      ? textField("js.http_auth.modal.target.path", s.url.slice(OPENROUTER_ORIGIN.length).replace(/^:443/, "") || "/", (v) => {
          // Concatenate an absolute path. URL resolution would let //host replace the origin.
          s.url = OPENROUTER_ORIGIN + (v.startsWith("/") ? v : "/" + v);
        }, { placeholder: "/", ha: "path" })
      : textField("js.http_auth.modal.target.url", s.url, (v) => {
          s.url = v;
        }, { placeholder: "https://api.example.com/v1", ha: "url", readOnly: interactiveEdit(s) || signInLocked(s) });
    els.url = url.lastChild as HTMLElement;
    return h("section", { class: "d-ha-sec" },
      h("div", { class: "d-ha-sec-hd" }, h("span", { class: "lbl", text: T("js.http_auth.modal.target.section") }), help(T("js.http_auth.modal.target.section"), T("js.http_auth.modal.target.hint"))),
      s.linked ? h("div", { class: "d-ha-grid2" },
        textField("js.http_auth.modal.target.url", OPENROUTER_ORIGIN, () => {}, { ha: "url", readOnly: true }), url) : url,
      h("div", { class: "d-ha-grid2" },
        textField("js.http_auth.modal.slot.name", s.slot, (v) => {
          s.slot = v;
        }, { placeholder: "default", readOnly: edit, optKey: edit ? "js.http_auth.modal.slot.immutable" : undefined, ha: "slot" }),
        textField("js.http_auth.modal.slot.alias", s.alias, (v) => {
          s.alias = v;
        }, { placeholder: s.method === "generic" ? "" : "github", optKey: "js.http_auth.modal.slot.alias_opt", ha: "alias" })));
  }

  function slotSection(s: HTTPAuthState): HTMLElement {
    const edit = s.mode === "user-edit";
    return h("section", { class: "d-ha-sec" }, h("div", { class: "d-ha-grid2" },
      textField("js.http_auth.modal.slot.name", s.slot, (v) => {
        s.slot = v;
      }, { placeholder: "github", readOnly: edit, optKey: edit ? "js.http_auth.modal.slot.immutable" : undefined, ha: "slot" }),
      textField("js.http_auth.modal.slot.alias", s.alias, (v) => {
        s.alias = v;
      }, { placeholder: "gh", optKey: "js.http_auth.modal.slot.alias_opt", ha: "alias" })));
  }

  function methodSection(s: HTTPAuthState): HTMLElement {
    if (s.linked) {
      return h("section", { class: "d-ha-sec d-ha-credentials" },
        h("div", { class: "d-ha-sec-hd" },
          h("span", { class: "lbl", text: T(methodLabelKey("bearer")) }),
          h("span", { class: "d-ha-pill pri", text: T("js.http_auth.store.badge.linked") })));
    }
    const box = h("div", { class: "d-ha-methods", role: "radiogroup", "aria-label": T("js.http_auth.modal.method.section") });
    const lockedEdit = interactiveEdit(s);
    const methods = METHOD_KEYS.filter(key => key !== "generic" || genericAllowed(s));
    for (const key of methods) {
      const disabled = (key === "forge" && isLead(s)) || (lockedEdit && key !== s.method) || s.settled || signInLocked(s);
      box.appendChild(h("button", {
        class: "d-ha-method", type: "button", role: "radio", "aria-checked": String(s.method === key), disabled,
        "data-ha": "method-" + key,
        onclick: trusted(() => {
          if (disabled || signInLocked(s) || key === s.method) return;
          if (key === "generic" || s.method === "generic") {
            wipeSecrets();
            s.tokenEndpoint = s.clientId = s.scopesText = "";
            s.authorizeEndpoint = s.extraAuthorizeParams = "";
            s.httpOptin = false;
            if (s.method === "forge" && s.slot === s.forge.provider) s.slot = "";
          }
          s.forge.error = s.error = "";
          s.method = key;
          if (key === "forge" && s.mode === "user-new" && !s.slot) s.slot = s.forge.provider;
          render();
        }),
      }, h("b", null, T(methodLabelKey(key)), isLead(s) && s.proposedMethod === key ? h("span", { class: "req", text: " · " + T("js.http_auth.modal.method.requested") }) : null)));
    }
    const hints = methods.map(key => T(methodLabelKey(key)) + " · " + T(METHOD_SUB_KEYS[key]!));
    if (isLead(s)) hints.push(T("js.http_auth.modal.method.forge_lead_disabled"));
    const label = T("js.http_auth.modal.method.section");
    return h("section", { class: "d-ha-sec d-ha-credentials" },
      h("div", { class: "d-ha-sec-hd" }, h("span", { class: "lbl", text: label }), help(label, hints.join("\n")),
        isLead(s) ? h("span", { class: "d-ha-hint", text: T("js.http_auth.modal.method.lead_hint") }) : null,
        s.forcedReplace ? h("span", { class: "d-ha-change", text: T("js.http_auth.modal.method.forced_hint") }) : null),
      box);
  }

  function lockedLead(s: HTTPAuthState, method: string): boolean {
    return isLead(s) && !!s.request && s.request.recipe.auth_method === method;
  }

  function buildFields(s: HTTPAuthState, f: HTMLElement) {
    const p = buildProfile(s);
    switch (s.method) {
      case "bearer":
        f.appendChild(secretInput("value", "js.http_auth.modal.field.token", "••••"));
        break;
      case "header":
        f.appendChild(h("div", { class: "d-ha-grid2" },
          textField("js.http_auth.modal.field.header_name", lockedLead(s, "header") ? p.field || "" : s.field, (v) => {
            s.field = v;
          }, { placeholder: "X-Api-Key", readOnly: lockedLead(s, "header"), ha: "field" }),
          textField("js.http_auth.modal.field.prefix", lockedLead(s, "header") ? p.prefix || "" : s.prefix, (v) => {
            s.prefix = v;
          }, { placeholder: "Token ", readOnly: lockedLead(s, "header"), optKey: "js.http_auth.modal.optional", ha: "prefix" })));
        f.appendChild(secretInput("value", "js.http_auth.modal.field.secret", ""));
        break;
      case "basic":
        f.appendChild(h("div", { class: "d-ha-grid2" }, secretInput("username", "js.http_auth.modal.field.username", ""), secretInput("password", "js.http_auth.modal.field.password", "")));
        f.appendChild(note("", [T("js.http_auth.modal.field.basic_note")]));
        break;
      case "query":
        f.appendChild(textField("js.http_auth.modal.field.query_name", lockedLead(s, "query") ? p.field || "" : s.field, (v) => {
          s.field = v;
        }, { placeholder: "api_key", readOnly: lockedLead(s, "query"), ha: "field" }));
        f.appendChild(secretInput("value", "js.http_auth.modal.field.secret", ""));
        f.appendChild(note("warn", [T("js.http_auth.modal.field.query_note")]));
        break;
      case "oauth2_client_credentials":
        f.appendChild(textField("js.http_auth.modal.field.token_endpoint", lockedLead(s, "oauth2_client_credentials") ? p.token_endpoint || "" : s.tokenEndpoint, (v) => {
          s.tokenEndpoint = v;
        }, { placeholder: "https://auth.example.com/oauth2/token", readOnly: lockedLead(s, "oauth2_client_credentials"), ha: "token-endpoint" }));
        f.appendChild(h("div", { class: "d-ha-grid2" },
          textField("js.http_auth.modal.field.client_id", s.clientId, (v) => {
            s.clientId = v;
          }, { placeholder: "client-id", ha: "client-id" }),
          secretInput("client_secret", "js.http_auth.modal.field.client_secret", "")));
        f.appendChild(textField("js.http_auth.modal.field.scopes", s.scopesText, (v) => {
          s.scopesText = v;
        }, { placeholder: "read write", optKey: "js.http_auth.modal.field.scopes_opt", ha: "scopes" }));
        f.appendChild(note("", [T("js.http_auth.modal.field.cc_note")]));
        break;
      case "generic":
        if (genericAllowed(s)) buildGenericFields(s, f);
        break;
      case "forge":
        buildForgeFields(s, f);
        break;
    }
    if (isLead(s) && s.method !== s.proposedMethod) {
      f.appendChild(note("warn", [T("js.http_auth.modal.method.changed", T(methodLabelKey(s.proposedMethod || "")))]));
    }
  }

  function buildGenericFields(s: HTTPAuthState, f: HTMLElement) {
    const locked = signInLocked(s);
    const fixed = locked || interactiveEdit(s);
    f.appendChild(note("", [T("js.http_auth.modal.generic.https")]));
    if (interactiveEdit(s)) f.appendChild(note("", [T("js.http_auth.modal.generic.relogin")]));
    f.appendChild(textField("js.http_auth.modal.field.authorize_endpoint", s.authorizeEndpoint, v => {
      s.authorizeEndpoint = v;
    }, { ha: "authorize-endpoint", readOnly: locked }));
    f.appendChild(textField("js.http_auth.modal.field.token_endpoint", s.tokenEndpoint, v => {
      s.tokenEndpoint = v;
    }, { ha: "token-endpoint", readOnly: fixed }));
    f.appendChild(h("div", { class: "d-ha-grid2" },
      textField("js.http_auth.modal.field.client_id", s.clientId, v => {
        s.clientId = v;
      }, { ha: "client-id", readOnly: fixed }),
      secretInput(GENERIC_SECRET, "js.http_auth.modal.field.client_secret", "")));
    f.appendChild(note("", [T("js.http_auth.modal.generic.secret_hint")]));
    f.appendChild(textField("js.http_auth.modal.field.scopes", s.scopesText, v => {
      s.scopesText = v;
    }, { ha: "scopes", optKey: "js.http_auth.modal.field.scopes_opt", readOnly: locked }));
    f.appendChild(textField("js.http_auth.modal.field.extra_authorize_params", s.extraAuthorizeParams, v => {
      s.extraAuthorizeParams = v;
    }, { ha: "extra-authorize-params", placeholder: "access_type=offline&prompt=consent", optKey: "js.http_auth.modal.optional", readOnly: locked }));
    f.appendChild(note("", [T("js.http_auth.modal.generic.callback", s.config?.callback_url || s.forge.flow?.callback_url || "—")]));
    els.flow = h("div", { class: "d-ha-flowbox" });
    f.appendChild(els.flow);
  }

  function buildForgeFields(s: HTTPAuthState, f: HTMLElement) {
    const o = s.forge;
    const edit = s.mode === "user-edit";
    const busyFlow = signInLocked(s);
    const prov = h("div", { class: "d-ha-seg", role: "radiogroup", "aria-label": T("js.http_auth.modal.forge.provider") },
      (["github", "gitlab"] as ForgeProvider[]).map((pv) => h("button", {
        type: "button", role: "radio", "aria-checked": String(o.provider === pv), disabled: edit || busyFlow, "data-ha": "provider-" + pv,
        onclick: trusted(() => {
          o.provider = pv;
          o.host = pv === "github" ? "github.com" : "gitlab.com";
          o.scopes = defaultScopes(s.config, pv);
          o.clientId = "";
          o.error = "";
          o.tab = githubDeviceBlocked(s) ? "pat" : "browser";
          if (s.mode === "user-new" && (!s.slot || s.slot === "github" || s.slot === "gitlab")) s.slot = pv;
          render();
        }),
        text: T(pv === "github" ? "js.http_auth.modal.forge.github" : "js.http_auth.modal.forge.gitlab"),
      })));
    const blocked = githubDeviceBlocked(s);
    const tabs = h("div", { class: "d-ha-seg", role: "tablist", "aria-label": T("js.http_auth.modal.forge.tabs") },
      h("button", {
        type: "button", role: "tab", "aria-selected": String(o.tab === "browser"), disabled: blocked || busyFlow || (edit && !interactiveEdit(s)), "data-ha": "tab-browser",
        onclick: trusted(() => {
          o.tab = "browser";
          render();
        }),
        text: T("js.http_auth.modal.forge.tab_browser"),
      }),
      h("button", {
        type: "button", role: "tab", "aria-selected": String(o.tab === "pat"), disabled: busyFlow || interactiveEdit(s), "data-ha": "tab-pat",
        onclick: trusted(() => {
          o.tab = "pat";
          render();
        }),
        text: T("js.http_auth.modal.forge.tab_pat"),
      }));
    f.appendChild(h("div", { class: "d-ha-sec-hd" }, prov, h("span", { class: "d-ha-sp" }), tabs));
    const shape = () => String(githubDeviceBlocked(s)) + "/" + String(o.provider === "github" && o.host.trim() === "github.com");
    const hostField = textField("js.http_auth.modal.forge.host", o.host, (v) => {
      const before = shape();
      o.host = v.trim().toLowerCase();
      if (o.tab === "browser" && githubDeviceBlocked(s)) o.tab = "pat";
      // The client-ID field and the device-flow availability follow the
      // host; rebuild then return focus to the host input.
      if (shape() !== before) render("git-host");
    }, { placeholder: o.provider === "github" ? "github.com" : "gitlab.com", readOnly: edit || busyFlow, ha: "git-host" });
    f.appendChild(hostField);
    els.map = h("div", { class: "d-ha-map" });
    f.appendChild(els.map);
    if (blocked) f.appendChild(note("warn", [T("js.http_auth.modal.forge.github_unconfigured")]));
    if (o.tab === "pat") {
      f.appendChild(secretInput("value", "js.http_auth.modal.forge.pat", o.provider === "github" ? "ghp_… / github_pat_…" : "glpat-…"));
      f.appendChild(note("", [T(o.provider === "github" ? "js.http_auth.modal.forge.pat_note_github" : "js.http_auth.modal.forge.pat_note_gitlab")]));
      return;
    }
    if (interactiveEdit(s)) {
      const ex = s.existing as HTTPAuthSlot;
      f.appendChild(note("ok", [h("b", { text: T("js.http_auth.modal.forge.connected") }), " ", (ex.scopes || []).join(", ")]));
    }
    const needClient = !(o.provider === "github" && o.host.trim() === "github.com");
    if (needClient && !edit) {
      f.appendChild(textField("js.http_auth.modal.forge.client_id", o.clientId, (v) => {
        o.clientId = v.trim();
      }, { placeholder: "client-id", readOnly: busyFlow, ha: "forge-client-id" }));
    }
    const scopeBox = h("div", { class: "d-ha-scopes" });
    for (const sc of scopeChoices(s.config, o.provider)) {
      scopeBox.appendChild(h("button", {
        class: "d-ha-scope", type: "button", "aria-pressed": String(o.scopes.includes(sc)), disabled: busyFlow, "data-ha": "scope-" + sc,
        onclick: trusted(() => {
          o.scopes = o.scopes.includes(sc) ? o.scopes.filter((x) => x !== sc) : scopeChoices(s.config, o.provider).filter((x) => x === sc || o.scopes.includes(x));
          render();
        }),
        text: sc,
      }));
    }
    f.appendChild(h("div", { class: "d-ha-field" }, h("span", { class: "flbl", text: T("js.http_auth.modal.forge.scopes") }), scopeBox));
    els.flow = h("div", { class: "d-ha-flowbox" });
    f.appendChild(els.flow);
  }

  function flowSection(s: HTTPAuthState, box: HTMLElement) {
    clear(box);
    const o = s.forge;
    const fl = o.flow;
    const endpoint = fl && h("code", { "data-ha": "flow-endpoint", text: s.method === "generic"
      ? T("js.http_auth.modal.generic.target", fl.target_url)
      : T("js.http_auth.modal.flow.endpoint", fl.target_url, fl.api_host) });
    if (fl && fl.status === "authorized") {
      box.appendChild(h("div", { class: "d-ha-connected", role: "status" },
        h("b", { text: T("js.http_auth.modal.flow.authorized") }), h("span", { text: T("js.http_auth.modal.flow.scopes", fl.scopes.join(", ")) }),
        endpoint,
        h("span", { class: "d-ha-hint", text: T("js.http_auth.modal.flow.daemon_only") })));
      return;
    }
    if (fl && !TERMINAL_FLOW.has(fl.status)) {
      const left = Math.max(0, Math.round((Date.parse(fl.expires_at) - env.now()) / 60000));
      const cancel = h("button", { class: "d-ha-btn sm d-ha-ghost", type: "button", "data-ha": "flow-cancel", onclick: trusted(() => void cancelFlow()), text: T("js.http_auth.modal.flow.cancel") });
      const status = h("div", { class: "d-ha-st" }, h("b", { text: T(fl.status === "saving" ? "js.http_auth.modal.flow.saving" : "js.http_auth.modal.flow.waiting") }), h("span", { text: T("js.http_auth.modal.flow.expires", left) }),
        endpoint);
      if (fl.user_code) {
        const uri = safeVerificationURI(fl.verification_uri);
        box.appendChild(h("div", { class: "d-ha-flow" },
          h("div", { class: "d-ha-code" }, h("span", { class: "uc", "aria-label": T("js.http_auth.modal.flow.user_code"), "data-ha": "user-code", text: fl.user_code }),
            h("button", { class: "d-ha-btn sm", type: "button", "data-ha": "copy-code", onclick: trusted(() => copyCode(fl.user_code || "")), text: T("js.http_auth.modal.flow.copy") }),
            uri ? h("button", { class: "d-ha-btn sm", type: "button", "data-ha": "open-verify", onclick: trusted(() => openTab(uri)), text: T("js.http_auth.modal.flow.open_verify") }) : null,
            h("span", { class: "d-ha-hint", text: T("js.http_auth.modal.flow.device_hint", uri || "—") })),
          status, h("div", { class: "sim" }, cancel)));
      } else {
        const path = safeAuthorizePath(fl.authorize_path);
        box.appendChild(h("div", { class: "d-ha-flow" },
          h("div", { class: "d-ha-code" },
            path ? h("button", { class: "d-ha-btn pri sm", type: "button", "data-ha": "open-authorize", onclick: trusted(() => openTab(path)), text: T("js.http_auth.modal.flow.open_authorize") }) : null,
            h("span", { class: "d-ha-hint", text: T("js.http_auth.modal.flow.pkce_hint", fl.callback_url || (s.config && s.config.callback_url) || "—") })),
          status, h("div", { class: "sim" }, cancel)));
      }
      return;
    }
    const again = interactiveEdit(s);
    box.appendChild(h("button", {
      class: "d-ha-btn" + (again ? "" : " pri"), type: "button", disabled: signInLocked(s) || s.settled || githubDeviceBlocked(s), "data-ha": "flow-start",
      onclick: trusted(() => void startFlow()),
      text: T(again ? "js.http_auth.modal.flow.reauth" : s.method === "generic" ? "js.http_auth.modal.flow.start_generic" :
        o.provider === "github" ? "js.http_auth.modal.flow.start_device" : "js.http_auth.modal.flow.start_pkce"),
    }));
    if (o.error && o.error !== s.error) box.appendChild(h("div", { class: "d-ha-err", role: "alert", text: o.error }));
  }

  function copyCode(code: string) {
    const c = env.clipboard;
    if (c && code) c.writeText(code).catch(() => undefined);
  }

  function openTab(url: string) {
    if (env.open) env.open(url, "_blank", "noopener,noreferrer");
  }

  async function startFlow() {
    const s = st;
    if (!s || signInLocked(s) || s.settled || isLead(s) || !browserSignIn(s) || githubDeviceBlocked(s)) return;
    const o = s.forge;
    o.busy = true;
    s.error = o.error = "";
    render();
    if (!(await freshNonce()) || st !== s) {
      if (st === s) {
        o.busy = false;
        render();
      }
      return;
    }
    const body: Record<string, unknown> = { nonce: s.nonce };
    if (s.tuple.slot_id) body.slot_id = s.tuple.slot_id;
    const generic = s.method === "generic";
    if (generic) {
      const secret = secretTrusted[GENERIC_SECRET] ? secretEls[GENERIC_SECRET]?.value || "" : "";
      const code = !genericAllowed(s) || genericBindingsChanged(s) ? "locked_field" : genericStartError(s, secret);
      if (code) {
        o.busy = false;
        o.error = errText(code);
        render();
        return;
      }
      body.provider = "generic";
      body.target_url = s.url;
      body.token_endpoint = s.tokenEndpoint;
      body.authorize_endpoint = s.authorizeEndpoint;
      body.client_id = s.clientId;
      const scopes = genericScopes(s.scopesText);
      if (scopes.length) body.scopes = scopes;
      if (s.extraAuthorizeParams) body.extra_authorize_params = s.extraAuthorizeParams;
      if (secret) body.client_secret = secret;
    } else {
      body.git_host = o.host.trim();
      body.scopes = o.scopes.slice();
      if (!(o.provider === "github" && o.host.trim() === "github.com")) {
        const cid = interactiveEdit(s) && s.existing ? s.existing.client_id || "" : o.clientId.trim();
        if (cid) body.client_id = cid;
      }
    }
    s.nonceSpent = true;
    const path = !generic && o.provider === "github" ? "/oauth/device/start" : "/oauth/pkce/start";
    const pending = api<HTTPAuthFlowView>("POST", path, body);
    if (generic) {
      // api has serialized the request. Do not keep a secret for retries.
      delete body.client_secret;
      wipeSecrets();
    }
    const r = await pending;
    if (st !== s) {
      abandonFlow(r.data);
      return;
    }
    o.busy = false;
    if (!r.ok || !r.data) {
      o.error = errText(r.code);
      render();
      return;
    }
    o.flow = r.data;
    render();
    schedulePoll();
  }

  function schedulePoll() {
    stopPoll();
    const s = st;
    if (!s || !s.forge.flow || TERMINAL_FLOW.has(s.forge.flow.status) || s.forge.flow.status === "authorized") return;
    const fl = s.forge.flow;
    const ms = Math.max(1, fl.interval || 2) * 1000;
    pollTimer = env.setTimeout(() => {
      pollTimer = null;
      void pollFlow();
    }, ms);
  }

  async function pollFlow() {
    const s = st;
    if (!s || !s.forge.flow) return;
    const id = s.forge.flow.flow_id;
    const r = await api<HTTPAuthFlowView>("GET", "/oauth/flows/" + encodeURIComponent(id));
    if (st !== s || !s.forge.flow || s.forge.flow.flow_id !== id) return;
    if (!r.ok || !r.data) {
      if (r.code === "flow_not_found") {
        s.forge.flow = null;
        s.forge.error = errText(r.code);
        render();
        return;
      }
      schedulePoll();
      return;
    }
    const prev = s.forge.flow.status;
    s.forge.flow = r.data;
    if (TERMINAL_FLOW.has(r.data.status) && r.data.status !== "saved") {
      // A failed exchange reports the specific provider error on Save and
      // only "save_failed" on the status route.
      s.forge.error = r.data.error === "save_failed" && s.error ? s.error : errText(r.data.error || r.data.status);
      s.forge.flow = null;
      render();
      return;
    }
    if (prev !== r.data.status) render();
    else refresh();
    schedulePoll();
  }

  async function cancelFlow() {
    const s = st;
    if (!s || !s.forge.flow) return;
    const id = s.forge.flow.flow_id;
    stopPoll();
    s.forge.flow = null;
    render();
    await api("POST", "/oauth/cancel", { flow_id: id });
  }

  function visibilitySection(s: HTTPAuthState): HTMLElement {
    const vis = h("div", { class: "d-ha-vis", role: "radiogroup", "aria-label": T("js.http_auth.modal.vis.section") });
    const opts2: Array<["default-shared" | "explicit-grant", string, string]> = [
      ["default-shared", "js.http_auth.modal.vis.shared", "js.http_auth.modal.vis.shared_sub"],
      ["explicit-grant", "js.http_auth.modal.vis.explicit", "js.http_auth.modal.vis.explicit_sub"],
    ];
    for (const [v, label, sub] of opts2) {
      vis.appendChild(h("div", { class: "d-ha-option" }, h("button", {
        type: "button", role: "radio", "aria-checked": String(s.visibility === v), "data-ha": "vis-" + v, disabled: s.settled,
        onclick: trusted(() => {
          s.visibility = v;
          if (v !== "explicit-grant") s.grantSession = false;
          render();
        }),
      }, T(label)), help(T(label), T(sub))));
    }
    const sec = h("section", { class: "d-ha-sec" }, h("div", { class: "d-ha-sec-hd" }, h("span", { class: "lbl", text: T("js.http_auth.modal.vis.section") })), vis);
    if (s.visibility === "default-shared") {
      const proposed = isLead(s) && s.request?.recipe.visibility === "default-shared";
      sec.appendChild(note("fail", [T(proposed ? "js.http_auth.modal.vis.lead_shared_warn" : "js.http_auth.modal.vis.shared_sub")]));
    }
    if (s.mode === "lead-new" && s.visibility === "explicit-grant" && s.request) {
      sec.appendChild(h("label", { class: "d-ha-chk" }, checkbox(s.grantSession, (v) => {
        s.grantSession = v;
        refresh();
      }, "grant"), h("span", null, withRequester("js.http_auth.modal.vis.grant"))));
    }
    return sec;
  }

  function footer(s: HTTPAuthState): HTMLElement {
    els.why = h("span", { class: "why", "aria-live": "polite" });
    els.save = h("button", { class: "d-ha-btn " + (s.mode === "lead-mutation" ? "danger" : "pri"), type: "button", "data-ha": "save", onclick: trusted(() => void save()) });
    const ft = h("div", { class: "d-ha-m-ft" }, els.why);
    if (isLead(s)) {
      ft.appendChild(h("button", {
        class: "d-ha-btn " + (s.mode === "lead-mutation" ? "pri" : "danger"), type: "button", "data-ha": "reject", disabled: s.settled || s.busy,
        onclick: trusted(() => void reject()),
        text: T(s.mode === "lead-mutation" ? "js.http_auth.modal.reject_recommended" : "js.http_auth.modal.reject"),
      }));
      ft.appendChild(h("button", { class: "d-ha-btn d-ha-ghost", type: "button", "data-ha": "later", onclick: () => close(), text: T("js.http_auth.modal.later") }));
    } else {
      ft.appendChild(h("button", { class: "d-ha-btn d-ha-ghost", type: "button", "data-ha": "cancel", onclick: () => close(), text: T("js.http_auth.modal.cancel") }));
    }
    ft.appendChild(els.save);
    return ft;
  }

  function filledSecrets(): Record<string, boolean> {
    const out: Record<string, boolean> = {};
    for (const k of Object.keys(secretEls)) {
      const el = secretEls[k];
      out[k] = !!el && secretTrusted[k] === true && (k === GENERIC_SECRET || el.value !== "");
    }
    return out;
  }

  // refresh updates the dynamic parts without touching inputs, so typing
  // keeps focus and caret.
  function refresh() {
    const s = st;
    if (!s || !root) return;
    if (els.err) {
      els.err.hidden = !s.error;
      els.err.textContent = s.error;
    }
    if (s.done) return;
    const p = buildProfile(s);
    if (protectedChanged(s, p) && !s.replaceSecret && !interactiveEdit(s)) {
      s.replaceSecret = true;
      s.forcedReplace = true;
      render();
      return;
    }
    renderLock(s, p);
    const cls = classifyTarget(p.target_url);
    if (els.optin) els.optin.hidden = cls.code !== "http_private";
    if (els.url) els.url.classList.toggle("bad", !!s.url && !cls.ok);
    if (els.map) {
      clear(els.map);
      const m = forgeTarget(s.forge.provider, s.forge.host);
      append(els.map, m ? [T("js.http_auth.modal.forge.map", s.forge.host), " ", h("code", { text: m.target_url }), " · api_host ", h("code", { text: m.api_host })] : [T("js.http_auth.modal.forge.map_empty")]);
    }
    if (els.flow) flowSection(s, els.flow);
    if (els.diffTbl) renderDiff(s, p);
    const b = blockers(s, p, filledSecrets());
    const save = els.save;
    if (save) {
      const danger = s.mode === "lead-mutation" || !!(els.editDiff && !els.editDiff.hidden);
      save.className = "d-ha-btn " + (danger ? "danger" : "pri");
      (save as HTMLButtonElement).disabled = s.busy || b.length > 0;
      save.textContent = T(s.busy ? "js.http_auth.modal.saving" : s.mode === "lead-mutation" ? "js.http_auth.modal.save_mutation" : s.mode === "user-edit" ? "js.http_auth.modal.save_edit" : isLead(s) ? "js.http_auth.modal.save_lead" : "js.http_auth.modal.save");
    }
    if (els.why) {
      els.why.className = "why " + (b.length ? "bad" : "ok");
      const first = b[0];
      els.why.textContent = first
        ? b.length > 1
          ? T("js.http_auth.modal.why.blocked", T(first[0], ...first.slice(1)), b.length - 1)
          : T(first[0], ...first.slice(1))
        : T(isLead(s) ? "js.http_auth.modal.why.ready_lead" : "js.http_auth.modal.why.ready");
    }
  }

  function renderLock(s: HTTPAuthState, p: HTTPAuthSlot) {
    const lock = els.lock;
    if (!lock) return;
    const cls = classifyTarget(p.target_url);
    lock.className = "d-ha-lock" + (s.mode === "lead-mutation" ? " is-danger" : "") + (!cls.ok && p.target_url ? " is-blocked" : "");
    clear(lock);
    const ttl = s.mode === "lead-mutation" ? "js.http_auth.modal.lock.mutation" : isLead(s) ? "js.http_auth.modal.lock.locked" : "js.http_auth.modal.lock.preview";
    append(lock, [
      h("div", { class: "d-ha-lock-hd" }, h("span", { class: "ttl", text: T(ttl) }), h("span", { class: "d-ha-sp" }), h("span", { class: "d-ha-trust", text: T("js.http_auth.modal.lock.trust") })),
      h("div", { class: "d-ha-lock-url", "data-ha": "lock-url" },
        cls.scheme ? [h("span", { class: "sch" + (cls.code === "https" ? "" : cls.ok ? " http" : " bad"), text: cls.scheme + "://" }), h("span", { text: cls.authority || "" }), h("span", { class: "path", text: cls.path || "/" })]
          : h("span", { class: "ph", text: p.target_url || T("js.http_auth.modal.lock.no_target") })),
    ]);
    const kv = h("div", { class: "d-ha-lock-kv" },
      h("span", { text: T("js.http_auth.modal.lock.slot") }), h("span", null, h("code", { text: p.slot || "—" }), p.alias ? [" · ", h("code", { text: p.alias })] : null),
      h("span", { text: T("js.http_auth.modal.lock.injection") }), h("code", { class: "inj", text: injectionText(p) }),
      h("span", { text: T("js.http_auth.modal.lock.method") }), h("span", { text: T(methodLabelKey(p.auth_method, p)) }));
    if (p.git_host) append(kv, [h("span", { text: "git_host" }), h("span", null, h("code", { text: p.git_host }), " → ", h("code", { text: p.api_host || "?" }))]);
    if (p.token_endpoint) append(kv, [h("span", { text: T("js.http_auth.modal.lock.token_endpoint") }), h("code", { text: p.token_endpoint })]);
    append(kv, [h("span", { text: T("js.http_auth.modal.lock.visibility") }), h("span", { text: T(p.visibility === "default-shared" ? "js.http_auth.modal.vis.shared" : "js.http_auth.modal.vis.explicit") })]);
    if (s.existing && s.existing.id) append(kv, [h("span", { text: T("js.http_auth.modal.lock.slot_id") }), h("code", { text: s.existing.id })]);
    if (isLead(s) && s.request) append(kv, [h("span", { text: T("js.http_auth.modal.lock.requester") }), h("span", null, requesterIdentity())]);
    lock.appendChild(kv);
    const guards = h("div", { class: "d-ha-guards" });
    const head = lock.firstChild!;
    const policy = [T("js.http_auth.modal.guard.no_redirect"), T("js.http_auth.modal.guard.exact_scope"), T("js.http_auth.modal.guard.conflict")];
    if (isLead(s)) policy.push(T("js.http_auth.modal.lead_locked_hint"));
    head.appendChild(help(T("js.http_auth.modal.lock.aria"), policy.join("\n")));
    if (s.method !== "generic" && cls.code === "http_private") guards.appendChild(h("span", { class: "d-ha-pill warn", text: T(s.httpOptin ? "js.http_auth.modal.guard.plaintext_ok" : "js.http_auth.modal.guard.plaintext") }));
    if (p.auth_method === "query") guards.appendChild(h("span", { class: "d-ha-pill pri", text: T("js.http_auth.modal.guard.query_mask") }));
    if (guards.firstChild) lock.appendChild(guards);
  }

  // diffCell shows method and visibility by their labels; diffRows compares
  // the raw values, so two labels that read alike still show as changed.
  function diffCell(label: string, v: string, slot: HTTPAuthSlot): HTMLElement {
    if (label === "js.http_auth.modal.diff.method" && v) return h("span", { text: T(methodLabelKey(v, slot)) });
    if (v === "default-shared" || v === "explicit-grant") {
      if (label === "js.http_auth.modal.diff.visibility") return h("span", { text: T(v === "default-shared" ? "js.http_auth.modal.vis.shared" : "js.http_auth.modal.vis.explicit") });
    }
    return h("code", { text: v });
  }

  function renderDiff(s: HTTPAuthState, p: HTTPAuthSlot) {
    const tbl = els.diffTbl;
    if (!tbl) return;
    clear(tbl);
    if (!s.existing) {
      tbl.appendChild(h("div", { class: "full", text: T("js.http_auth.modal.diff.missing") }));
      return;
    }
    append(tbl, [
      h("div", { class: "h", role: "columnheader", text: T("js.http_auth.modal.diff.field") }),
      h("div", { class: "h", role: "columnheader", text: T("js.http_auth.modal.diff.current") }),
      h("div", { class: "h", role: "columnheader", text: T("js.http_auth.modal.diff.proposed") }),
    ]);
    const rows = diffRows(s, p);
    const ex = s.existing;
    function change(label: string, old: string, now: string) {
      if (old !== now) rows.push({ label, old: old || "—", now: now || "—", changed: true });
    }
    change("js.http_auth.modal.field.client_id", ex.client_id || "", p.client_id || "");
    const proposed = s.method === "generic" ? genericScopes(s.scopesText) : forgeBrowser(s) ? s.forge.scopes : p.scopes;
    const scopes = s.forge.flow?.scopes ?? proposed;
    change("js.http_auth.modal.field.scopes", (ex.scopes || []).join(", "), (scopes || []).join(", "));
    if (needsNewSecret(s) || oauthSave(s)) {
      change("js.http_auth.modal.field.secret", T("js.http_auth.modal.secret.stored"), T("js.http_auth.modal.secret.replace"));
    }
    if (els.editDiff) {
      els.editDiff.hidden = !rows.some(r => r.changed);
      if (els.editDiff.hidden) return;
    }
    for (const r of rows) {
      if (els.editDiff && !r.changed) continue;
      append(tbl, [h("div", { class: "f", text: r.literal ? r.label : T(r.label) }), h("div", { class: r.changed ? "chg-old" : "same" }, diffCell(r.label, r.old, ex)), h("div", { class: r.changed ? "chg-new" : "same", "data-ha-changed": r.changed ? "1" : null }, diffCell(r.label, r.now, p))]);
    }
    const allowed = keepAllowed(s, p);
    if (els.keepLbl) {
      clear(els.keepLbl);
      append(els.keepLbl, [h("b", { text: T("js.http_auth.modal.mut.keep") }), " ", allowed ? T("js.http_auth.modal.mut.keep_hint") : T("js.http_auth.modal.mut.keep_blocked")]);
    }
    if (!allowed && s.mut.choice === "keep") {
      s.mut.choice = "new";
      s.mut.reuse = false;
      render();
    }
  }

  async function save() {
    const s = st;
    if (!s || s.busy || s.forge.busy || s.settled) return;
    const p0 = buildProfile(s);
    if (blockers(s, p0, filledSecrets()).length) return;
    s.busy = true;
    s.error = "";
    if (browserSignIn(s)) render();
    else refresh();
    const fresh = await freshNonce();
    if (st !== s) return;
    if (!fresh) {
      s.busy = false;
      render();
      return;
    }
    const p = buildProfile(s);
    const secrets: Record<string, string> = {};
    for (const k of secretKinds(s)) {
      const el = secretEls[k];
      if (el && el.value && secretTrusted[k]) secrets[k] = el.value;
    }
    const body = buildSaveBody(s, p, secrets);
    s.nonceSpent = true;
    const r = await api<{ slot: HTTPAuthSlot; granted?: boolean; grant_error?: string }>("POST", "/save", body);
    if (st !== s) {
      // Closing the form cannot cancel a committed link. Invalidate the
      // visible Settings panel without invoking a newer form's callback.
      if (s.linked && r.ok && r.data) notifyChange({ action: "saved", slot: r.data.slot });
      return;
    }
    s.busy = false;
    if (!r.ok || !r.data) {
      // Secrets stay in their inputs for a retry; the retry re-mints.
      s.error = errText(r.code);
      if (r.code === "request_settled" || r.code === "request_not_found") s.settled = true;
      if (s.forge.flow) {
        void pollFlow();
      }
      render();
      return;
    }
    const outcome: HTTPAuthOutcome = { action: "saved", slot: r.data.slot };
    if (s.tuple.request_id) outcome.request_id = s.tuple.request_id;
    if (r.data.granted !== undefined) outcome.granted = r.data.granted;
    if (r.data.grant_error) outcome.grant_error = r.data.grant_error;
    s.forge.flow = null;
    wipeSecrets();
    emit(outcome);
    if (outcome.grant_error) {
      s.done = outcome;
      render();
      return;
    }
    close();
  }

  async function reject() {
    const s = st;
    if (!s || !s.tuple.request_id || s.busy || s.settled) return;
    s.busy = true;
    s.error = "";
    refresh();
    // Rejecting is always safe, so a stale review does not block it; only
    // a spent nonce needs re-minting with the same tuple.
    if (s.nonceSpent) {
      const r0 = await mint(s.tuple);
      if (st !== s) return;
      if (!r0.ok || !r0.data) {
        s.busy = false;
        s.error = errText(r0.code);
        if (r0.code === "request_settled" || r0.code === "request_not_found") s.settled = true;
        render();
        return;
      }
      s.nonce = r0.data.nonce;
      s.nonceSpent = false;
    }
    s.nonceSpent = true;
    const r = await api<{ request_id: string; status: string }>("POST", "/reject", { request_id: s.tuple.request_id, nonce: s.nonce });
    if (st !== s) return;
    s.busy = false;
    if (!r.ok || !r.data) {
      s.error = errText(r.code);
      if (r.code === "request_settled" || r.code === "request_not_found") s.settled = true;
      render();
      return;
    }
    emit({ action: "rejected", request_id: s.tuple.request_id, status: r.data.status });
    close();
  }

  return {
    open,
    close,
    isOpen: () => !!root,
    state: () => st,
  };
}

// ------------------------------------------------------------ global hook

let shared: HTTPAuthController | null = null;

function browserEnv(): HTTPAuthEnv {
  const w = window as unknown as Window & { wsT?: (key: string, ...args: unknown[]) => string };
  return {
    doc: document,
    win: w,
    fetch: (url, init) => w.fetch(url, init),
    t: (key, ...args) => {
      if (typeof w.wsT === "function") return w.wsT(key, ...args);
      let out = key;
      args.forEach((a, i) => {
        out = out.replace("{" + i + "}", String(a));
      });
      return out;
    },
    now: () => Date.now(),
    setTimeout: (fn, ms) => w.setTimeout(fn, ms),
    clearTimeout: (id) => w.clearTimeout(id as number),
    open: (url, target, features) => w.open(url, target, features),
    clipboard: w.navigator && w.navigator.clipboard ? w.navigator.clipboard : null,
    railName: (replyID) => {
      const cards = (w as unknown as { WsHTTPAuthRequests?: { railName?: (id: string) => string } }).WsHTTPAuthRequests;
      return cards && cards.railName ? cards.railName(replyID) : "";
    },
  };
}

// openHTTPAuthRegistration is the shared entry point for Settings, Forge,
// and lead request cards. See the header comment for the options contract.
export function openHTTPAuthRegistration(opts?: HTTPAuthOpenOptions): Promise<boolean> {
  if (!shared) shared = createHTTPAuthModal(browserEnv());
  return shared.open(opts);
}

export function closeHTTPAuthRegistration(): void {
  if (shared) shared.close();
}

if (typeof window !== "undefined" && window.document) {
  (window as unknown as { openHTTPAuthRegistration?: typeof openHTTPAuthRegistration }).openHTTPAuthRegistration = openHTTPAuthRegistration;
}
