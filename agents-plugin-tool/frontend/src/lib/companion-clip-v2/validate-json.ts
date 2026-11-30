import { MAX_EXPRESSION_NODES } from "./validate-value.ts";

const MAX_CLIP_BYTES = 256 << 10;
const MAX_JSON_DEPTH = MAX_EXPRESSION_NODES + 8;

// A Unicode-mode surrogate class matches only unpaired UTF-16 code units.
const loneSurrogate = /[\uD800-\uDFFF]/gu;

export function parseClipJSON(raw: string): unknown {
  if (raw.length > MAX_CLIP_BYTES || new TextEncoder().encode(raw).length > MAX_CLIP_BYTES) {
    throw new Error("clip exceeds the 256 KiB limit");
  }
  if (raw.search(loneSurrogate) !== -1) throw new Error("clip must be UTF-8 JSON");

  let at = 0;
  const whitespace = /[ \t\n\r]*/y;
  const string = /"(?:[^"\\\x00-\x1f]|\\(?:["\\/bfnrt]|u[0-9a-fA-F]{4}))*"/y;
  const literal = /true|false|null|-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/y;

  function token(pattern: RegExp): string | undefined {
    pattern.lastIndex = at;
    const match = pattern.exec(raw);
    if (!match) return undefined;
    at = pattern.lastIndex;
    return match[0];
  }

  function consume(char: string): boolean {
    token(whitespace);
    if (raw[at] !== char) return false;
    at++;
    return true;
  }

  function readString(): string {
    const source = token(string);
    if (source === undefined) throw new Error("invalid JSON string");
    // Go's JSON decoder replaces an unpaired escaped surrogate with U+FFFD.
    return (JSON.parse(source) as string).replace(loneSurrogate, "\uFFFD");
  }

  function value(depth: number): unknown {
    if (depth > MAX_JSON_DEPTH) throw new Error("clip JSON nesting exceeds the expression node limit");
    if (consume("{")) {
      const object: Record<string, unknown> = Object.create(null);
      if (consume("}")) return object;
      do {
        token(whitespace);
        if (raw[at] !== '"') throw new Error("invalid JSON object key");
        const key = readString();
        if (Object.hasOwn(object, key)) throw new Error("duplicate key " + JSON.stringify(key));
        if (!consume(":")) throw new Error("invalid JSON: expected ':'");
        object[key] = value(depth + 1);
      } while (consume(","));
      if (!consume("}")) throw new Error("invalid JSON: expected '}'");
      return object;
    }
    if (consume("[")) {
      const array: unknown[] = [];
      if (consume("]")) return array;
      do {
        array.push(value(depth + 1));
      } while (consume(","));
      if (!consume("]")) throw new Error("invalid JSON: expected ']'");
      return array;
    }
    if (raw[at] === '"') return readString();
    const source = token(literal);
    if (source === undefined) throw new Error("invalid JSON value");
    if (source === "true") return true;
    if (source === "false") return false;
    if (source === "null") return null;
    const number = Number(source);
    if (!Number.isFinite(number)) throw new Error("JSON numbers must be finite");
    return number;
  }

  const result = value(0);
  token(whitespace);
  if (at !== raw.length) throw new Error("unexpected data after clip JSON");
  return result;
}
