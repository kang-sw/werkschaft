interface KeyedState { nodes: Map<string, Node>; versions: Map<string, string>; }
const states = new WeakMap<Node, KeyedState>();

/** A dedicated keyed container retains nodes and skips unchanged record updates. */
export function reconcileKeyedChildren<T, N extends Node>(parent: Node, items: readonly T[], getKey: (item: T) => string,
  createNode: (item: T) => N, updateNode: (node: N, item: T) => void): void {
  let state = states.get(parent);
  if (!state) { state = { nodes: new Map(), versions: new Map() }; states.set(parent, state); }
  const keys = items.map(getKey);
  if (new Set(keys).size !== keys.length) throw new Error("Duplicate DOM key");
  const wanted = new Set(keys);
  for (const [key, node] of state.nodes) {
    if (!wanted.has(key)) { parent.removeChild(node); state.nodes.delete(key); state.versions.delete(key); }
  }
  let cursor = parent.firstChild;
  items.forEach((item, index) => {
    const key = keys[index]!;
    let node = state.nodes.get(key) as N | undefined;
    const version = JSON.stringify(item);
    if (!node) { node = createNode(item); state.nodes.set(key, node); }
    if (state.versions.get(key) !== version) { updateNode(node, item); state.versions.set(key, version); }
    if ((node as Node) !== cursor) parent.insertBefore(node, cursor);
    cursor = node.nextSibling;
  });
}

export function el<K extends keyof HTMLElementTagNameMap>(doc: Document, tag: K, className = "", text = ""): HTMLElementTagNameMap[K] {
  const node = doc.createElement(tag);
  node.className = className;
  if (text) node.textContent = text;
  return node;
}
export function setText(node: Node, value: string): void { if (node.textContent !== value) node.textContent = value; }
export function button(doc: Document, text: string, action: () => void, className = "rc-chip-btn"): HTMLButtonElement {
  const node = el(doc, "button", className, text);
  node.type = "button";
  node.addEventListener("click", action);
  return node;
}
export function field(doc: Document, label: string, multiline = false): HTMLInputElement | HTMLTextAreaElement {
  const node = multiline ? el(doc, "textarea", "rc-input") : el(doc, "input", "rc-input");
  node.setAttribute("aria-label", label);
  node.placeholder = label;
  return node;
}

/** Bounded inline parsing; HTML and unsupported links remain text nodes. */
export function markdown(doc: Document, text: string): HTMLElement {
  const host = el(doc, "div", "rc-markdown");
  function inline(parent: HTMLElement, value: string) {
    const pattern = /\[([^\]\n]{1,2048})\]\(([^\s)]{1,2048})\)|\*\*([^*\n]+)\*\*|\*([^*\n]+)\*|\x60([^\x60\n]+)\x60/g;
    let from = 0;
    for (const m of value.matchAll(pattern)) {
      parent.append(doc.createTextNode(value.slice(from, m.index)));
      if (m[1]) {
        let url: URL | undefined;
        try { url = new URL(m[2]!); } catch { /* Unsupported links stay text. */ }
        if (url && ["http:", "https:"].includes(url.protocol)) {
          const a = el(doc, "a", "", m[1]); a.href = url.href; a.target = "_blank"; a.rel = "noopener noreferrer"; parent.append(a);
        } else parent.append(doc.createTextNode(m[0]));
      } else parent.append(el(doc, m[3] ? "strong" : m[4] ? "em" : "code", "", m[3] ?? m[4] ?? m[5]));
      from = m.index! + m[0].length;
    }
    parent.append(doc.createTextNode(value.slice(from)));
  }
  let code: HTMLElement | undefined, list: HTMLElement | undefined, paragraph: HTMLElement | undefined;
  for (const line of text.split("\n")) {
    if (line.startsWith("```")) {
      list = paragraph = undefined;
      if (code) code = undefined;
      else { const pre = el(doc, "pre"); code = el(doc, "code"); pre.append(code); host.append(pre); }
      continue;
    }
    if (code) { code.append(doc.createTextNode(line + "\n")); continue; }
    const item = /^\s*([-*]|\d+\.)\s+(.*)$/.exec(line);
    if (item) {
      paragraph = undefined;
      const tag = item[1]!.endsWith(".") ? "ol" : "ul";
      if (!list || list.localName !== tag) { list = el(doc, tag); host.append(list); }
      const li = el(doc, "li"); inline(li, item[2]!); list.append(li);
    } else {
      list = undefined;
      if (!line) { paragraph = undefined; continue; }
      if (!paragraph) { paragraph = el(doc, "p"); host.append(paragraph); } else paragraph.append(el(doc, "br"));
      inline(paragraph, line);
    }
  }
  return host;
}
