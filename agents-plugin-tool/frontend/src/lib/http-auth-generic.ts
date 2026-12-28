// Owner-entered generic PKCE fields. Check the original strings before
// URL can normalize a malformed authority, strip controls or hide a fragment.
const reserved = new Set(["client_id", "redirect_uri", "response_type", "scope", "state", "code_challenge", "code_challenge_method"]);
const unsafeURL = /[\x00-\x20\x7f\\#]/;
const utf8 = new TextEncoder();

function fits(value: string, limit: number): boolean {
  // An unpaired surrogate would be silently replaced by the JSON decoder.
  return value.length <= limit && !/[\ud800-\udfff]/u.test(value) && utf8.encode(value).length <= limit;
}

function httpsEndpoint(raw: string, authorize = false): boolean {
  if (!fits(raw, authorize ? 4096 : 2048) || unsafeURL.test(raw)) return false;
  const parts = /^https:\/\/([^/?]+)([^?]*)(\?.*)?$/is.exec(raw);
  if (!parts) return false;
  const [, authority = "", path = "", query] = parts;
  if (/[@%]|:$/.test(authority) || /%(?![a-f\d]{2})/i.test(path)) return false;
  try {
    const u = new URL(raw);
    if (!u.hostname || u.port === "0") return false;
    if (!authority.startsWith("[")) {
      const host = authority.split(":")[0]!;
      if (host.length > 253 || host.split(".").some(label => !/^[a-z\d](?:[a-z\d-]{0,61}[a-z\d])?$/i.test(label))) return false;
    }
    if (authorize) return true;
    if (query || u.hostname === "0.0.0.0" || u.hostname === "[::]") return false;
  } catch {
    return false;
  }
  // The target prefix and exact token path disallow traversal, including
  // mixed nested escapes. The daemon also checks its own port and policy.
  if (/\/\/|\/\.{1,2}(?:\/|$)/.test(path)) return false;
  let current = path;
  for (let depth = 0; depth <= 8; depth++) {
    if (/%(?:2e|2f|5c|[01][a-f\d]|7f)/i.test(current)) return false;
    const next = current.replace(/%([a-f\d]{2})/gi, (_, hex) => String.fromCharCode(parseInt(hex, 16)));
    if (next === current) return true;
    current = next;
  }
  return false;
}

// URLSearchParams tolerates malformed escapes and replaces invalid UTF-8.
// Decode both names and values strictly, but send the original strings so
// repeated names in either source retain all their values in order.
function queryNames(raw: string): Set<string> | null {
  if (raw.includes(";") || unsafeURL.test(raw) || !fits(raw, 4096)) return null;
  const names = new Set<string>();
  try {
    for (const pair of raw.split("&")) {
      if (!pair) continue;
      const eq = pair.indexOf("=");
      const name = decodeURIComponent((eq < 0 ? pair : pair.slice(0, eq)).replace(/\+/g, " "));
      if (reserved.has(name)) return null;
      if (eq >= 0) decodeURIComponent(pair.slice(eq + 1).replace(/\+/g, " "));
      names.add(name);
    }
    return names;
  } catch {
    return null;
  }
}

export function genericScopes(text: string): string[] {
  return text.split(" ").filter(Boolean);
}

export function genericStartError(fields: {
  url: string; tokenEndpoint: string; clientId: string; authorizeEndpoint: string; extraAuthorizeParams: string; scopesText: string;
}, secret: string): string {
  const { url, tokenEndpoint, clientId, authorizeEndpoint, extraAuthorizeParams, scopesText } = fields;
  if (!url) return "target_empty";
  if (!tokenEndpoint) return "token_endpoint";
  if (!/^https:\/\//i.test(url) || !/^https:\/\//i.test(tokenEndpoint)) return "https_required";
  if (!httpsEndpoint(url)) return "target_invalid";
  if (!httpsEndpoint(tokenEndpoint)) return "invalid_profile";
  if (!httpsEndpoint(authorizeEndpoint, true)) return "invalid_authorize_endpoint";
  const query = authorizeEndpoint.indexOf("?");
  const names = queryNames(query < 0 ? "" : authorizeEndpoint.slice(query + 1));
  const extra = queryNames(extraAuthorizeParams);
  if (!names || !extra || extraAuthorizeParams.startsWith("?")) return "invalid_authorize_params";
  for (const name of extra) if (names.has(name)) return "invalid_authorize_params";
  if (!clientId || !fits(clientId, 256) || /[\x00-\x20\x7f:]/.test(clientId)) return "invalid_client_id";
  const scopes = genericScopes(scopesText);
  if (scopes.length > 32 || scopes.some(scope => !fits(scope, 128) || /[\x00-\x20\x7f"\\]/.test(scope))) return "invalid_scope";
  if (!fits(secret, 16 * 1024) || /[\x00-\x1f\x7f]/.test(secret)) return "generic_secret";
  return "";
}
