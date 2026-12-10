// Single controlled HTML parsing and insertion boundary for Go-sanitized board
// fragments. No other module under board-json/ assigns innerHTML, outerHTML,
// or calls insertAdjacentHTML.

export type HydrateFn = (root: Element) => void;
export type PrepareFn = (roots: Element[], replacing?: ChildNode) => void;

/** Parse Go-sanitized HTML via a detached <template> element. */
export function parseSanitizedHTML(doc: Document, html: string): DocumentFragment {
  const tpl = doc.createElement("template");
  tpl.innerHTML = html;
  return tpl.content;
}

function hydrateRoots(roots: Element[], hydrate?: HydrateFn): void {
  if (!hydrate) return;
  for (const root of roots) {
    hydrate(root);
  }
}

/** Replace host's children with parsed sanitized HTML and hydrate newly inserted roots. */
export function replaceChildrenHTML(host: Element, html: string, hydrate?: HydrateFn): Element[] {
  const frag = parseSanitizedHTML(host.ownerDocument, html);
  const roots = Array.from(frag.children);
  host.replaceChildren(frag);
  hydrateRoots(roots, hydrate);
  return roots;
}

/** Insert parsed sanitized HTML before refNode (or append if refNode is null) and hydrate newly inserted roots. */
export function insertBeforeHTML(
  parent: Element,
  refNode: Node | null,
  html: string,
  hydrate?: HydrateFn,
  prepare?: PrepareFn,
): Element[] {
  const frag = parseSanitizedHTML(parent.ownerDocument, html);
  const roots = Array.from(frag.children);
  parent.insertBefore(frag, refNode);
  prepare?.(roots);
  hydrateRoots(roots, hydrate);
  return roots;
}

/** Append parsed sanitized HTML to parent and hydrate newly inserted roots. */
export function appendHTML(parent: Element, html: string, hydrate?: HydrateFn, prepare?: PrepareFn): Element[] {
  return insertBeforeHTML(parent, null, html, hydrate, prepare);
}

/** Replace a single existing child node with parsed sanitized HTML and hydrate newly inserted roots. */
export function replaceNodeHTML(target: ChildNode, html: string, hydrate?: HydrateFn, prepare?: PrepareFn): Element[] {
  const doc = target.ownerDocument;
  if (!doc) return [];
  const frag = parseSanitizedHTML(doc, html);
  const roots = Array.from(frag.children);
  if (prepare && target.parentNode) {
    target.parentNode.insertBefore(frag, target);
    prepare(roots, target);
    target.remove();
  } else target.replaceWith(frag);
  hydrateRoots(roots, hydrate);
  return roots;
}
