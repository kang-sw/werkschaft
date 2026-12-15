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
    // splitAccessPath opens quotes while its substring start still equals
    // the initial or bracket start. Ordinary characters don't advance that
    // start, but a dot separator or a backslash escape does.
    let canQuote = bracket || i === 0;
    let quote: string | undefined;
    let key = "";
    while (i < path.length) {
      const c = path[i++]!;
      if (c === "\\") {
        if (i === path.length) return undefined;
        key += path[i++];
        canQuote = false;
      } else if (quote) {
        if (c === quote) break;
        key += c;
      } else if (canQuote && (c === '"' || c === "'")) {
        if (!bracket) return undefined; // a quoted token must close with ]
        quote = c;
        key = "";
      } else if (bracket ? c === "]" : c === "." || c === "[") {
        i--;
        break;
      } else {
        if (c === "[" || c === "]") return undefined;
        key += c;
      }
    }
    if (!quote && !key) return undefined;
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

function validateData(data: unknown): string | undefined {
  if (data == null) return;
  if (!isPlainObject(data)) return "chart data must be an object";
  if (data.name !== undefined && typeof data.name !== "string") return "data.name must be a string";
  const format = data.format;
  if (format != null) {
    if (!isPlainObject(format) || Object.hasOwn(format, "signal")) return "data.format must be a static object";
    if (format.type !== undefined && typeof format.type !== "string") return "data.format.type must be a static string";
    if (format.property !== undefined && typeof format.property !== "string") return "data.format.property must be a static string";
    for (const key of ["feature", "mesh"]) {
      if (format[key] !== undefined && typeof format[key] !== "string") return "data.format requires a static feature or mesh";
    }
  }
  const kinds = ["values", "sequence", "sphere", "graticule"].filter(k => Object.hasOwn(data, k));
  if (kinds.length > 1) return "ambiguous chart data source";
}

function isGenerator(data: JsonObject): boolean {
  return Object.hasOwn(data, "sequence") || Object.hasOwn(data, "graticule") || Object.hasOwn(data, "sphere");
}

interface SourceView {
  data: unknown;
  lookups: JsonObject[];
  children: SourceView[];
  repeat: number;
  facet: boolean;
}

function repeatCount(repeat: unknown): number {
  if (Array.isArray(repeat)) return repeat.every(v => typeof v === "string") ? repeat.length : 0;
  if (!isPlainObject(repeat)) return 0;
  const keys = Object.keys(repeat);
  if (!keys.length) return 0;
  let count = 1;
  for (const key of keys) {
    if (key !== "row" && key !== "column" && key !== "layer") return 0;
    const fields = repeat[key];
    if (!Array.isArray(fields) || !fields.every(v => typeof v === "string")) return 0;
    count *= fields.length;
  }
  return count;
}

export function chartSourceRows(spec: JsonObject, generated: ReadonlyMap<JsonObject, number>, maxRows: number): number | string {
  if (spec.datasets !== undefined && !isPlainObject(spec.datasets)) return "datasets must be an object";
  const datasets = spec.datasets ?? {};

  // Normalize each input view once. Bound the sum of expanded views and
  // transforms across siblings and nested products before replaying any.
  let remaining = maxRows;
  let rows = 0;
  function prepare(view: JsonObject, copies = 0, hoisted = false, inLayer = false): SourceView | string {
    const transforms = Array.isArray(view.transform) ? view.transform : [];
    remaining -= copies * (1 + transforms.length);
    if (remaining < 0) return "chart repeat expansion exceeds " + maxRows + " nodes";
    const err = validateData(view.data);
    if (err) return err;
    const facet = Object.hasOwn(view, "facet");
    const repeat = Object.hasOwn(view, "repeat");
    const lists = VIEW_CHILD_LISTS.filter(k => Object.hasOwn(view, k));
    if (Number(facet) + Number(repeat) + lists.length > 1 || (repeat && Object.hasOwn(view, "mark"))) {
      return "ambiguous chart composition or repeat";
    }
    const child = isPlainObject(view.spec) ? view.spec : undefined;
    const layer = isPlainObject(view.repeat) && Object.hasOwn(view.repeat, "layer");
    const count = repeat ? repeatCount(view.repeat) : 1;
    if (repeat && (!child || inLayer || !count)) return "invalid or unsupported chart repeat";
    if (inLayer && (facet || (lists.length && lists[0] !== "layer"))) return "invalid chart repeat or layer child";
    if (copies && !repeat && !lists.length && (facet ? !child : !view.mark)) return "invalid chart repeat child";

    // mapNonLayerRepeat uses the original child's data and strips data
    // from each normalized copy. Layer repeats retain each child's data,
    // including a layer nested under a row/column cross product.
    const hoist = repeat && !layer;
    const data = hoisted ? undefined : hoist ? child?.data ?? view.data : view.data;
    if (copies > 1 && isPlainObject(data) && data.name && isGenerator(data)) {
      return "ambiguous dataset override for repeated generator name";
    }
    const plan: SourceView = { data, lookups: [], children: [], repeat: count, facet };
    // walkSpec has already charged one copy of each impute key sequence.
    if (copies > 1) rows += (copies - 1) * (generated.get(view) ?? 0);
    for (const t of transforms) {
      if (!isPlainObject(t) || !Object.hasOwn(t, "lookup") || !isPlainObject(t.from)) continue;
      // parseTransformArray handles these keys ahead of lookup. Treating
      // one as a lookup would shift every subsequent anonymous override.
      if (["calculate", "filter", "bin", "timeUnit", "aggregate"].some(k => Object.hasOwn(t, k))) {
        return "ambiguous chart lookup transform";
      }
      const error = validateData(t.from.data);
      if (error) return error;
      if (isPlainObject(t.from.data)) {
        if (copies > 1 && t.from.data.name && isGenerator(t.from.data)) return "ambiguous dataset override for repeated lookup";
        plan.lookups.push(t.from.data);
      }
    }
    if (child && (facet || repeat)) {
      const next = prepare(child, repeat ? (copies || 1) * count : copies, hoist, layer);
      if (typeof next === "string") return next;
      plan.children.push(next);
    }
    for (const k of lists) {
      const list = view[k];
      if (!Array.isArray(list) || !list.length) return "invalid chart composition or repeat";
      for (const entry of list) {
        if (!isPlainObject(entry)) return "invalid chart composition or repeat";
        const next = prepare(entry, copies, false, k === "layer");
        if (typeof next === "string") return next;
        plan.children.push(next);
      }
    }
    return plan;
  }
  const root = prepare(spec);
  if (typeof root === "string") return root;

  const sources: Source[] = [];
  const used = new Set<Source>();
  const named = new Map<string, Source>();
  const inline = new Map<string, Source>();
  const resolved = new Map<JsonObject, Source>();
  const sphere = [{ type: "Sphere" }];
  const sphereKey = valueKey(sphere);

  function add(data: unknown, lookup: boolean): Source | undefined {
    if (!isPlainObject(data)) return;
    // Repeated references keep the same input identity. Cache their
    // resolution so even a large inline value is hashed only once.
    const cached = resolved.get(data);
    const name = typeof data.name === "string" ? data.name : "";
    // A named lookup can match an anonymous inline source without
    // naming it. Re-resolve if another view subsequently renamed it.
    if (cached && (!lookup || !name || !cached.name || name === cached.name)) return cached;
    const generator = isGenerator(data);
    // LookupNode.make creates a source but doesn't install sequence or
    // graticule transforms. parseRoot's main pipeline installs them once.
    if (generator && !lookup) rows += generated.get(data) ?? (Object.hasOwn(data, "graticule") ? 1 : 0);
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
      resolved.set(data, source);
      if (lookup) return source;
      if (source.property === undefined) source.property = format.property;
      if (source.type === undefined) source.type = format.type;
      if (source.name || !name) return source;
      source.name = name;
    } else {
      const values = Object.hasOwn(data, "sphere") ? sphere : data.values;
      source = { name, values, property: format.property, type: format.type };
      if (!generator && (key !== undefined || name)) resolved.set(data, source);
      sources.push(source);
      // SourceNode materializes a sphere as inline GeoJSON, so a
      // subsequent inline reference can match it too.
      const storedKey = values === sphere ? group + sphereKey : key;
      if (storedKey !== undefined) {
        if (!inline.has(storedKey)) inline.set(storedKey, source);
        else if (!inline.has(storedKey + ":" + name)) inline.set(storedKey + ":" + name, source);
      }
    }
    if (name && !named.has(nameKey)) named.set(nameKey, source);
    return source;
  }

  function visit(view: SourceView, inherited?: Source) {
    // parseRoot creates a named placeholder for an omitted root and an
    // anonymous empty array for explicit null. Children inherit either.
    const source = view === root
      ? add(view.data ?? (view.data === null ? { values: [] } : { name: "source" }), false)
      : add(view.data, false) ?? inherited;
    for (const data of view.lookups) {
      const lookup = add(data, true);
      if (lookup) used.add(lookup);
    }
    for (let i = 0; i < view.repeat; i++) {
      for (const child of view.children) visit(child, source);
    }
    if (source && (view.facet || !view.children.length)) used.add(source);
  }
  visit(root);

  // assembleRootData applies datasets *after* source names and formats
  // settle. Unreferenced datasets still consume the raw inline budget.
  const claimed = new Set<string>();
  let index = 0;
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
