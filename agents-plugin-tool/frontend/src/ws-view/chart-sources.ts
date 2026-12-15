// Row accounting for the JSON-only chart guard, before loading Vega. The
// caller has already checked size, depth and safety across the entire spec.
import type { JsonObject } from "./chart.ts";

export const VIEW_CHILD_LISTS = ["layer", "hconcat", "vconcat", "concat"];

export function isPlainObject(v: unknown): v is JsonObject {
  if (v === null || typeof v !== "object" || Array.isArray(v)) return false;
  const proto = Object.getPrototypeOf(v);
  return proto === Object.prototype || proto === null;
}

/** Static subset of vega-util splitAccessPath. Consume one property at a
 * time, rejecting malformed separators, brackets, quotes and escapes. */
function select(value: unknown, path: string): unknown {
  let i = 0;
  while (i < path.length) {
    const bracket = path[i] === "[";
    if (bracket) i++;
    else if (i > 0 && path[i++] !== ".") return undefined;
    const quote = bracket && (path[i] === '"' || path[i] === "'") ? path[i++] : undefined;
    let key = "";
    while (i < path.length) {
      const c = path[i]!;
      if (quote ? c === quote : bracket ? c === "]" : c === "." || c === "[") break;
      if (!quote && (c === "[" || c === "]" || c === '"' || c === "'")) return undefined;
      if (c === "\\" && ++i === path.length) return undefined;
      key += path[i++];
    }
    if (quote ? path[i++] !== quote : !key) return undefined;
    if (bracket && path[i++] !== "]") return undefined;
    if (value == null || !Object.hasOwn(value, key)) return undefined;
    value = (value as JsonObject)[key];
  }
  return value;
}

function inlineRows(values: unknown): number {
  if (Array.isArray(values)) return values.length;
  if (isPlainObject(values)) return 1;
  if (typeof values === "string") return values.split("\n").length;
  return 0;
}

interface Source {
  name: string;
  values: unknown;
  property: unknown;
  type: unknown;
}

function sourceRows(source: Source, values: unknown): number | string {
  const { property, type } = source;
  if (!property) return inlineRows(values);
  if (typeof property !== "string" || (type && type !== "json") || (isPlainObject(values) && values.signal)) {
    return "format.property requires a static JSON source and path";
  }
  if (typeof values === "string") {
    try {
      values = JSON.parse(values);
    } catch {
      return "invalid JSON for format.property";
    }
  }
  const selected = select(values, property);
  if (typeof selected === "string") {
    // The JSON reader expands iterables, so an astral character is one row.
    let rows = 0;
    for (const _ of selected) rows++;
    return rows;
  }
  if (Array.isArray(selected) || isPlainObject(selected)) return inlineRows(selected);
  return "invalid or unsupported format.property selection";
}

// Vega-Lite compares inline JSON structurally, ignoring object key order.
// Index each bounded input once instead of comparing every pair of sources.
function valueKey(value: unknown): string {
  if (Array.isArray(value)) return "[" + value.map(valueKey).join(",") + "]";
  if (isPlainObject(value)) {
    return "{" + Object.keys(value).sort().map(k => JSON.stringify(k) + ":" + valueKey(value[k])).join(",") + "}";
  }
  return typeof value === "number" ? String(value) : JSON.stringify(value);
}

export function chartSourceRows(spec: JsonObject): number | string {
  const sources: Source[] = [];
  const used = new Set<Source>();
  const named = new Map<string, Source>();
  const inline = new Map<string, Source>();

  function add(data: unknown, lookup: boolean): Source | undefined {
    if (!isPlainObject(data)) return;
    const name = typeof data.name === "string" ? data.name : "";
    const generator = Object.hasOwn(data, "sequence") || Object.hasOwn(data, "graticule") || Object.hasOwn(data, "sphere");
    const format = !generator && isPlainObject(data.format) ? data.format : {};
    // findSource partitions by feature/mesh, then matches a named reference
    // by name, or inline values by equality unless both names differ.
    const group = JSON.stringify([format.feature || null, format.mesh || null]);
    const nameKey = group + name;
    const key = Object.hasOwn(data, "values") ? group + valueKey(data.values) : undefined;
    let source: Source | undefined;
    if (key !== undefined) {
      const first = inline.get(key);
      source = name && first?.name && first.name !== name ? inline.get(key + ":" + name) : first;
    } else if (name && !generator) {
      source = named.get(nameKey);
    }
    if (source) {
      // LookupNode.make reuses the source unchanged. parseRoot fills only
      // missing format keys and can give an anonymous inline source a name.
      if (lookup) return source;
      if (source.property === undefined) source.property = format.property;
      if (source.type === undefined) source.type = format.type;
      if (source.name || !name) return source;
      source.name = name;
    } else {
      source = { name, values: data.values, property: format.property, type: format.type };
      sources.push(source);
      if (key !== undefined) {
        if (!inline.has(key)) inline.set(key, source);
        else inline.set(key + ":" + name, source);
      }
    }
    if (name && !named.has(nameKey)) named.set(nameKey, source);
    return source;
  }

  function visit(view: JsonObject, inherited?: Source, hoisted = false) {
    const child = isPlainObject(view.spec) ? view.spec : undefined;
    const facet = Object.hasOwn(view, "facet");
    const repeat = Object.hasOwn(view, "repeat");
    // Non-layer repeat moves child data up before parsing parent transforms.
    const hoist = repeat && !(isPlainObject(view.repeat) && Object.hasOwn(view.repeat, "layer"));
    const data = hoisted ? undefined : hoist ? child?.data ?? view.data : view.data;
    // parseRoot creates a named placeholder for an omitted root and an
    // anonymous empty array for explicit null. Children inherit either.
    const source = view === spec
      ? add(data ?? (data === null ? { values: [] } : { name: "source" }), false)
      : add(data, false) ?? inherited;
    if (Array.isArray(view.transform)) {
      for (const t of view.transform) {
        if (!isPlainObject(t) || !Object.hasOwn(t, "lookup") || !isPlainObject(t.from)) continue;
        const lookup = add(t.from.data, true);
        if (lookup) used.add(lookup);
      }
    }
    let hasChildren = false;
    if (child && (facet || repeat)) {
      hasChildren = true;
      visit(child, source, hoist);
    }
    for (const k of VIEW_CHILD_LISTS) {
      const list = view[k];
      if (!Array.isArray(list)) continue;
      for (const entry of list) {
        if (!isPlainObject(entry)) continue;
        hasChildren = true;
        visit(entry, source);
      }
    }
    if (source && (facet || !hasChildren)) used.add(source);
  }
  visit(spec);

  // assembleRootData applies datasets *after* source names and formats
  // settle. Unreferenced datasets still consume the raw inline budget.
  const datasets = isPlainObject(spec.datasets) ? spec.datasets : {};
  const claimed = new Set<string>();
  let rows = 0, index = 0;
  for (const source of sources) {
    // Vega-Lite prunes unused parent sources before allocating source_N.
    // Keep their inline cost without letting them shift a child's override.
    if (!used.has(source) && source.values === undefined && !source.property) continue;
    const name = source.name || (used.has(source) ? "source_" + index++ : "");
    let values = source.values;
    if (name && Object.hasOwn(datasets, name)) {
      if (claimed.has(name)) return "ambiguous dataset override for chart source";
      claimed.add(name);
      values = datasets[name];
    }
    const count = sourceRows(source, values);
    if (typeof count === "string") return count;
    rows += count;
  }
  for (const name of Object.keys(datasets)) {
    if (!claimed.has(name)) rows += inlineRows(datasets[name]);
  }
  return rows;
}
