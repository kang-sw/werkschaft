import {
  FILE_NAME_PATTERN, MAX_FILE_NAME_LENGTH, NAME_PATTERN, PACK_LIMITS,
} from "./manifest-types.ts";
import type { ValidationCode } from "./manifest-types.ts";
import { parseExpression } from "./expr.ts";

export interface ShaderPackFile {
  name: string;
  size: number;
  /** Raw UTF-8 text, required for JSON data; optional for GLSL. */
  text?: string;
}

export interface ValidationIssue { code: ValidationCode; path: string; file?: string; message: string }
export type ObjectValue = Record<string, unknown>;

export const matches = (pattern: RegExp, value: string): boolean => pattern.exec(value)?.[0] === value;

export const MANIFEST = "shader-pack.json";
export const own = (o: ObjectValue, key: string): boolean => Object.hasOwn(o, key);
export const string = (v: unknown): string => typeof v === "string" ? v : "";
export const object = (v: unknown): ObjectValue | null =>
  v !== null && typeof v === "object" && !Array.isArray(v) ? v as ObjectValue : null;
export const fields = (v: unknown): ObjectValue => object(v) ?? {};
export const array = (v: unknown): unknown[] => Array.isArray(v) ? v : [];
export const numeric = (v: unknown): v is number => typeof v === "number" && Number.isFinite(v);
export const range = (v: unknown, low: number, high: number, integral = false): v is number =>
  numeric(v) && v >= low && v <= high && (!integral || Number.isInteger(v));
export const vector = (v: unknown, n: number, low = -Number.MAX_VALUE, high = Number.MAX_VALUE, integral = false): v is number[] =>
  Array.isArray(v) && v.length === n && v.every(x => range(x, low, high, integral));
export const keys = (o: ObjectValue): string[] => Object.keys(o).sort();
export const extension = (name: string): string => {
  const last = name.slice(name.lastIndexOf("/") + 1);
  const dot = last.lastIndexOf(".");
  return dot < 0 ? "" : last.slice(dot);
};
const encoder = new TextEncoder();
export const bytes = (text: string): number => encoder.encode(text).length;

/** Go unmarshals JSON numbers to float64 and rejects overflow even in unknown fields. */
export function parseJSON(text: string): unknown {
  return JSON.parse(text, (_key: string, value: unknown) => {
    if (typeof value === "number" && !Number.isFinite(value)) throw new SyntaxError("number overflows float64");
    return value;
  }) as unknown;
}

export class ValidationContext {
  issues: ValidationIssue[] = [];
  files = new Map<string, ShaderPackFile>();
  targets: ObjectValue = {};
  textures: ObjectValue = {};
  identifiers = new Set<string>();
  signals = new Set<string>();
  allSignals = new Set<string>();
  simOutputs = new Set<string>();
  budget = 0;

  issue(code: ValidationCode, path: string, file: string, message: string): void {
    this.issues.push({ code, path, file, message });
  }
  bad(code: ValidationCode, path: string, message: string): void { this.issue(code, path, MANIFEST, message); }
  object(value: unknown, code: ValidationCode, path: string): ObjectValue {
    const obj = object(value);
    if (!obj) this.bad(code, path, "expected an object");
    return obj ?? {};
  }
  collection(root: ObjectValue, key: string, code: ValidationCode, cap: number): ObjectValue {
    if (!own(root, key)) return {};
    const obj = this.object(root[key], code, key);
    if (cap >= 0 && keys(obj).length > cap) this.bad(code, key, "collection exceeds " + cap + " entries");
    for (const name of keys(obj)) if (!matches(NAME_PATTERN, name)) this.bad("name", key + "." + name, "invalid member name");
    return obj;
  }
  optionalRange(obj: ObjectValue, key: string, code: ValidationCode, path: string, low: number, high: number, integral = false): void {
    if (own(obj, key) && !range(obj[key], low, high, integral)) this.bad(code, path + "." + key, "number outside permitted range");
  }
  optionalBool(obj: ObjectValue, key: string, code: ValidationCode, path: string): void {
    if (own(obj, key) && typeof obj[key] !== "boolean") this.bad(code, path + "." + key, "expected a boolean");
  }
  enum(obj: ObjectValue, key: string, code: ValidationCode, path: string, required: boolean, ...options: string[]): void {
    if (!own(obj, key) && !required) return;
    if (!options.includes(string(obj[key]))) this.bad(code, path + "." + key, "unknown or missing enum value");
  }
  expression(value: unknown, path: string, earlierOnly = false): void {
    if (typeof value !== "string") { this.bad("expr", path, "expected an expression string"); return; }
    let names: readonly string[];
    try { names = parseExpression(value).identifiers; }
    catch (error) { this.bad("expr", path, (error as Error).message); return; }
    for (const name of names) if (!this.identifiers.has(name)) {
      this.bad(earlierOnly && this.allSignals.has(name) ? "signals" : "expr", path, "unknown or unavailable identifier: " + name);
      return;
    }
  }
  fileReference(value: unknown, path: string, ...extensions: string[]): string {
    const name = string(value);
    if (!matches(FILE_NAME_PATTERN, name) || bytes(name) > MAX_FILE_NAME_LENGTH || !extensions.includes(extension(name))) {
      this.bad("file_name", path, "invalid file name or extension for this role"); return "";
    }
    if (!this.files.has(name)) { this.issue("file_missing", path, name, "referenced file is missing"); return ""; }
    return name;
  }
  validateFiles(files: readonly ShaderPackFile[], manifestText: string): void {
    if (files.length > PACK_LIMITS.maxFiles) this.bad("file_count", "", "pack contains more than 64 files");
    let total = 0;
    for (const raw of files) {
      const file = raw.name === MANIFEST ? { ...raw, text: manifestText } : raw;
      if (!matches(FILE_NAME_PATTERN, file.name) || bytes(file.name) > MAX_FILE_NAME_LENGTH) this.issue("file_name", "", file.name, "invalid flat file name");
      if (this.files.has(file.name)) this.issue("file_name", "", file.name, "duplicate file name");
      this.files.set(file.name, file);
      let cap = 0;
      switch (extension(file.name)) {
        case ".glsl": cap = PACK_LIMITS.maxGlslBytes; break;
        case ".json":
          cap = file.name === MANIFEST ? PACK_LIMITS.maxManifestBytes : PACK_LIMITS.maxJsonDataBytes;
          if (file.name !== MANIFEST) {
            // json.Valid accepts syntactically valid numbers of any magnitude.
            try { JSON.parse(file.text ?? ""); }
            catch { this.issue("data_file", "", file.name, "data file must contain JSON"); }
          }
          break;
        case ".png": case ".webp": cap = PACK_LIMITS.maxImageBytes; break;
        default: this.issue("file_type", "", file.name, "unsupported file type or directory");
      }
      const size = Math.max(file.size, bytes(file.text ?? ""));
      if (file.size < 0 || cap > 0 && size > cap) this.issue("file_size", "", file.name, "file exceeds its byte cap");
      total += Math.min(Math.max(size, 0), PACK_LIMITS.maxPackBytes + 1);
    }
    if (total > PACK_LIMITS.maxPackBytes) this.bad("pack_size", "", "pack exceeds 4 MiB");
  }
}
