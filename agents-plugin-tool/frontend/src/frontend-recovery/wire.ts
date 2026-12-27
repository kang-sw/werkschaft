const kinds = [
  "console.error", "console.warn", "resource-error", "error", "unhandledrejection",
  "csp", "webgl", "canvas", "lifecycle", "boot", "intervention", "unclean-exit",
] as const;
export type Kind = typeof kinds[number];
export function isKind(value: unknown): value is Kind {
  return kinds.includes(value as Kind);
}

export interface Breadcrumb {
  seq: number;
  t: number;
  kind: Kind;
  message: string;
  source?: string;
  session?: string;
  tab?: string;
}
export interface Batch { entries: Breadcrumb[]; fatal?: boolean }
export const MAX_BYTES = 65_536;
const limits = { message: 2048, source: 512, session: 128, tab: 128 };

export function bytes(text: string): number {
  let n = 0;
  for (const char of text) {
    const code = char.codePointAt(0)!;
    n += code < 128 ? 1 : code < 2048 ? 2 : code < 65536 ? 3 : 4;
  }
  return n;
}

// The manual ring may have cut off the end of a credential (including the
// '@' in URL userinfo). Omit ambiguous fields before doing any wire clipping.
const secret = /(?:ws_dashboard_(?:localhost|screenshot_render)|token|secret|passw|pwd|auth|cookie|bearer|credential|signature|ticket|session[-_. ]?(?:key|link)|(?:api|access|private)[-_. ]?key|code_challenge|(?:user|device)_?code|verifier)[\w.-]*\\*["']?\s*[:=]/i;
const shortSecret = /(?:^|[^a-z0-9])(?:session|login|key|link|sig|code|(?:state|otp|private)(?:[-_. ][\w.-]*)?)\\*["']?\s*[:=]/i;
const credential = /\b(?:bearer|basic|digest)\s+\S|\/\/[^\s/]*@|(?:^|[\s"'<(=,;])[^\s:@/]+:[^\s@/]+@|<(?:input|script|style)\b|…\(\+/i;

// The token prefixes wsredact.Credentials masks (gh[pousr]_, github_pat_,
// glpat-, sk-, AIza), pinned by the shared wsredact/testdata/http_redaction.json
// fixture, plus JWTs. Bearer, Authorization and PRIVATE-TOKEN values already
// redact the whole text above.
const tokenShapes = /\b(?:sk-[\w-]{16,}|gh[pousr]_[A-Za-z0-9]{8,}|github_pat_\w{8,}|glpat-[\w-]{8,}|AIza[\w-]{16,}|eyJ[\w-]+\.[\w-]+\.[\w-]*)/g;

export function sanitize(text: string, max: number): string {
  if (typeof text !== "string" || !text) return "";
  if (text.length > 8192) return "[redacted]";
  const normalized = text.replace(/[\x00-\x1f\x7f\u2028\u2029]/g, " ");
  if (credential.test(normalized) || secret.test(normalized) || shortSecret.test(normalized)) return "[redacted]";
  const safe = normalized.replace(/(?:data|blob):[^\s<>]+|[?#][^\s<>]+/gi, "[url]")
    .replace(tokenShapes, "[redacted]")
    .replace(/[a-f0-9]{32,}/gi, "[hex]");
  if (safe.length * 3 <= max) return safe;
  let size = 0, end = 0;
  for (const char of safe) {
    size += bytes(char);
    if (size > max) break;
    end += char.length;
  }
  return safe.slice(0, end);
}

export function cleanEntry(entry: Breadcrumb): Breadcrumb {
  const { seq, t, kind, message, source, session, tab } = entry;
  const clean: Breadcrumb = { seq, t, kind, message: sanitize(message, limits.message) || kind };
  if (source) clean.source = sanitize(source, limits.source);
  if (session) clean.session = sanitize(session, limits.session);
  if (tab) clean.tab = sanitize(tab, limits.tab);
  return clean;
}

export function flatRecord(value: unknown, fields: string[]): value is Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const proto = Object.getPrototypeOf(value);
  if (proto !== null && proto !== Object.prototype) return false;
  return Reflect.ownKeys(value).every(key => {
    const desc = Object.getOwnPropertyDescriptor(value, key);
    return typeof key === "string" && fields.includes(key) && desc?.enumerable && "value" in desc;
  });
}

export function validBatch(batch: unknown, previous = 0): batch is Batch {
  if (!flatRecord(batch, ["entries", "fatal"]) || !Object.hasOwn(batch, "entries") ||
      (Object.hasOwn(batch, "fatal") && typeof batch.fatal !== "boolean")) return false;
  const entries = batch.entries;
  if (!Array.isArray(entries) || !entries.length || entries.length > 32 ||
      Object.getPrototypeOf(entries) !== Array.prototype || Reflect.ownKeys(entries).length !== entries.length + 1) return false;
  for (let i = 0; i < entries.length; i++) {
    const entry = Object.getOwnPropertyDescriptor(entries, i)?.value;
    if (!flatRecord(entry, ["seq", "t", "kind", ...Object.keys(limits)]) ||
        !["seq", "t", "kind", "message"].every(k => Object.hasOwn(entry, k)) ||
        typeof entry.seq !== "number" || !Number.isSafeInteger(entry.seq) || entry.seq <= previous ||
        typeof entry.t !== "number" || !Number.isSafeInteger(entry.t) || entry.t <= 0 || entry.t > 8_640_000_000_000_000 ||
        !isKind(entry.kind)) return false;
    for (const [key, max] of Object.entries(limits)) {
      if (!Object.hasOwn(entry, key)) continue;
      const text = entry[key];
      if (typeof text !== "string" || text.length > max || bytes(text) > max) return false;
    }
    previous = entry.seq;
  }
  return bytes(JSON.stringify(batch)) <= MAX_BYTES;
}
