/** Ignore local draft rendering before considering an expensive subtree lookup. */
export function inOverlayDraft(node: Node): boolean {
  let el = node.nodeType === 1 ? node as Element : node.parentElement;
  for (; el; el = el.parentElement) {
    if (el.matches("[contenteditable], textarea, input, .wb-treply, .md-editor, .cap-editor, .wbref-pop, [role=tooltip]")) return true;
    for (let i = 0; i < el.classList.length; i++) {
      if (el.classList[i]!.startsWith("bpc-")) return true;
    }
    for (let i = 0; i < el.attributes.length; i++) {
      if (el.attributes[i]!.name.startsWith("data-bpc-")) return true;
    }
  }
  return false;
}

export function changedElements(record: MutationRecord): Element[] {
  return [...record.addedNodes, ...record.removedNodes].filter((node): node is Element => node.nodeType === 1);
}
