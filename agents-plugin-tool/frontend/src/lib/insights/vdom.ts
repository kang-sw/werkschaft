// A keyed patcher just wide enough for the Insights page. A view is a tree of
// plain VNodes; render() diffs it against the tree it drew last time into the
// same parent and writes only what changed: an unchanged subtree costs no DOM
// operation, a changed number costs one text write, a new row one insert.
// It never reads the DOM (no layout, no queries), so a patch is a pure batch
// of writes. Inline styles go through the CSSOM (style.setProperty), which a
// nonce-only style-src admits, never a style attribute.

export const SVG_NS = "http://www.w3.org/2000/svg";

export interface VNode {
  tag: string; // "#text" for a text node
  key?: string;
  attrs?: Record<string, string>;
  style?: Record<string, string>;
  props?: Record<string, string | boolean>;
  text?: string;
  kids?: VNode[];
}

export type AttrValue = string | number | boolean | null | undefined;
// Attribute bag for h(): "key" keys the node, "style" is a CSSOM map, a
// ".name" entry is a DOM property (applied after the children, so a select's
// value finds its options); true writes an empty attribute, false/null omit.
export type Attrs = Record<string, AttrValue | Record<string, string>>;
export type Child = VNode | string | number | null | undefined | false;

export function text(value: string): VNode {
  return { tag: "#text", text: value };
}

function pushKids(out: VNode[], kids: (Child | Child[])[]): void {
  for (const kid of kids) {
    if (Array.isArray(kid)) pushKids(out, kid);
    else if (kid === null || kid === undefined || kid === false) continue;
    else if (typeof kid === "string" || typeof kid === "number") out.push(text(String(kid)));
    else out.push(kid);
  }
}

export function h(tag: string, attrs?: Attrs | null, ...kids: (Child | Child[])[]): VNode {
  const v: VNode = { tag };
  if (attrs) {
    for (const [name, value] of Object.entries(attrs)) {
      // A false DOM property is a value to write (an unchecked box), not an
      // omission: keep it so a true-to-false change patches the node.
      if (name.startsWith(".")) {
        if (value !== null && value !== undefined && typeof value !== "object") (v.props ??= {})[name.slice(1)] = typeof value === "boolean" ? value : String(value);
        continue;
      }
      if (value === null || value === undefined || value === false) continue;
      if (name === "key") v.key = String(value);
      else if (name === "style") {
        if (typeof value === "object") v.style = value;
      } else if (typeof value !== "object") {
        (v.attrs ??= {})[name] = value === true ? "" : String(value);
      }
    }
  }
  const list: VNode[] = [];
  pushKids(list, kids);
  if (list.length > 0) v.kids = list;
  return v;
}

interface Mounted {
  v: VNode;
  node: Node;
  kids: Mounted[];
}

const roots = new WeakMap<Node, Mounted[]>();

// render draws vnodes as parent's children, patching what it drew there
// before. parent's other children are left alone only if render never ran on
// it; callers hand it an element it owns.
export function render(doc: Document, parent: Node, vnodes: VNode[], svg = false): void {
  roots.set(parent, patchKids(doc, parent, roots.get(parent) ?? [], vnodes, svg));
}

function keyOf(v: VNode, i: number): string {
  return v.key !== undefined ? "k\u0000" + v.key : "i\u0000" + i + "\u0000" + v.tag;
}

function create(doc: Document, v: VNode, svg: boolean): Mounted {
  if (v.tag === "#text") return { v, node: doc.createTextNode(v.text ?? ""), kids: [] };
  const inSvg = svg || v.tag === "svg";
  const el = inSvg ? doc.createElementNS(SVG_NS, v.tag) : doc.createElement(v.tag);
  if (v.attrs) for (const [k, val] of Object.entries(v.attrs)) el.setAttribute(k, val);
  if (v.style) {
    const style = (el as HTMLElement).style;
    for (const [k, val] of Object.entries(v.style)) style.setProperty(k, val);
  }
  const kids: Mounted[] = [];
  for (const kid of v.kids ?? []) {
    const m = create(doc, kid, inSvg);
    el.appendChild(m.node);
    kids.push(m);
  }
  if (v.props) for (const [k, val] of Object.entries(v.props)) (el as unknown as Record<string, unknown>)[k] = val;
  return { v, node: el, kids };
}

function update(doc: Document, m: Mounted, v: VNode, svg: boolean): Mounted {
  if (m.v === v) return m;
  if (v.tag === "#text") {
    if (m.v.text !== v.text) m.node.nodeValue = v.text ?? "";
    return { v, node: m.node, kids: [] };
  }
  const el = m.node as Element;
  const inSvg = svg || v.tag === "svg";
  const prevAttrs = m.v.attrs ?? {};
  const nextAttrs = v.attrs ?? {};
  for (const [k, val] of Object.entries(nextAttrs)) if (prevAttrs[k] !== val) el.setAttribute(k, val);
  for (const k of Object.keys(prevAttrs)) if (!(k in nextAttrs)) el.removeAttribute(k);
  const prevStyle = m.v.style ?? {};
  const nextStyle = v.style ?? {};
  if (m.v.style || v.style) {
    const style = (el as HTMLElement).style;
    for (const [k, val] of Object.entries(nextStyle)) if (prevStyle[k] !== val) style.setProperty(k, val);
    for (const k of Object.keys(prevStyle)) if (!(k in nextStyle)) style.removeProperty(k);
  }
  const kids = patchKids(doc, el, m.kids, v.kids ?? [], inSvg);
  if (v.props) {
    const prevProps = m.v.props ?? {};
    for (const [k, val] of Object.entries(v.props)) {
      if (prevProps[k] !== val) (el as unknown as Record<string, unknown>)[k] = val;
    }
  }
  return { v, node: el, kids };
}

function patchKids(doc: Document, parent: Node, prev: Mounted[], next: VNode[], svg: boolean): Mounted[] {
  if (prev.length === 0 && next.length === 0) return prev;
  const byKey = new Map<string, Mounted>();
  prev.forEach((m, i) => {
    const k = keyOf(m.v, i);
    if (!byKey.has(k)) byKey.set(k, m);
  });
  const kept = new Set<Mounted>();
  const out: Mounted[] = [];
  next.forEach((v, i) => {
    const m = byKey.get(keyOf(v, i));
    if (m && m.v.tag === v.tag && !kept.has(m)) {
      kept.add(m);
      out.push(update(doc, m, v, svg));
    } else {
      out.push(create(doc, v, svg));
    }
  });
  // Removals first, then one walk that inserts new nodes and moves kept ones
  // only where the order changed. cur mirrors the parent's managed children,
  // so the walk needs no DOM read.
  for (const m of prev) if (!kept.has(m)) parent.removeChild(m.node);
  const cur = prev.filter((m) => kept.has(m)).map((m) => m.node);
  let ci = 0;
  for (const m of out) {
    if (ci < cur.length && cur[ci] === m.node) {
      ci++;
      continue;
    }
    const at = cur.indexOf(m.node, ci);
    if (at > ci) cur.splice(at, 1);
    parent.insertBefore(m.node, ci < cur.length ? (cur[ci] ?? null) : null);
  }
  return out;
}
