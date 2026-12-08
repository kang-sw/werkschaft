import { viewT } from "./i18n-theme.ts";

const WRAP_KEY = "ws.wb.codeWrap";
const enhanced = new WeakSet<Element>();
const boundNodes = new WeakSet<Element>();

/** Compiler-owned listeners and watchers must keep their original DOM node. */
export function preserveCodeBinding(node: Element): void { boundNodes.add(node); }

function canSplitCode(code: HTMLElement): boolean {
  return !boundNodes.has(code) && Array.from(code.querySelectorAll("*")).every(node =>
    !boundNodes.has(node) && node.tagName === "SPAN" &&
    Array.from(node.attributes).every(attr => attr.name === "class"));
}
const copyIcon = '<svg viewBox="0 0 16 16" aria-hidden="true"><rect x="5.5" y="5.5" width="8" height="8" rx="1.6"/><path d="M10.5 3V2.2H2.2v8.3H3"/></svg>';
const wrapIcon = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2 3.5h12M2 12.5h4M2 8h9.5a2 2 0 0 1 0 4H9.5M11 10.5 9.5 12 11 13.5"/></svg>';

/** Split DOM tokens at LF boundaries, cloning open ancestors onto each line.
 * Newlines remain text so selection and textContent retain the source bytes. */
export function codeLines(code: HTMLElement): HTMLElement[] {
  const doc = code.ownerDocument;
  const lines: HTMLElement[] = [];
  let line = doc.createElement("span");
  let parents: Node[] = [line];
  const ancestors: Node[] = [];
  function nextLine(): void {
    lines.push(line);
    line = doc.createElement("span");
    parents = [line];
    for (const ancestor of ancestors) {
      const clone = ancestor.cloneNode(false);
      parents.at(-1)!.appendChild(clone);
      parents.push(clone);
    }
  }
  function visit(node: Node): void {
    if (node.nodeType === 3) {
      const parts = (node.textContent || "").split("\n");
      parts.forEach((part, i) => {
        if (part) parents.at(-1)!.appendChild(doc.createTextNode(part));
        if (i < parts.length - 1) {
          parents.at(-1)!.appendChild(doc.createTextNode("\n"));
          nextLine();
        }
      });
    } else if (node.nodeType === 1) {
      const clone = node.cloneNode(false);
      parents.at(-1)!.appendChild(clone);
      parents.push(clone);
      ancestors.push(node);
      Array.from(node.childNodes).forEach(visit);
      ancestors.pop();
      parents.pop();
    }
  }
  Array.from(code.childNodes).forEach(visit);
  // A terminating LF closes the previous line; it does not add a numbered row.
  if (line.textContent || !lines.length) lines.push(line);
  for (const row of lines) row.querySelectorAll("span").forEach(token => {
    if (!token.textContent) token.remove();
  });
  return lines;
}

export function copyCode(doc: Document, source: string): boolean {
  const active = doc.activeElement as HTMLElement | null;
  const textarea = doc.createElement("textarea");
  textarea.value = source;
  textarea.setAttribute("readonly", "");
  textarea.style.cssText = "position:fixed;top:0;left:0;opacity:0;pointer-events:none";
  doc.body.appendChild(textarea);
  try {
    textarea.select();
    return doc.execCommand("copy");
  } catch { return false; }
  finally {
    textarea.remove();
    active?.focus({ preventScroll: true });
  }
}

/** Runs after compilation, including raw pre/code. Repeated passes are inert. */
export function enhanceCodeBlocks(root: HTMLElement): () => void {
  const doc = root.ownerDocument;
  const win = doc.defaultView!;
  const cleanups: Array<() => void> = [];
  root.querySelectorAll<HTMLPreElement>("pre").forEach(pre => {
    const code = Array.from(pre.children).find(el => el.tagName.toLowerCase() === "code") as HTMLElement | undefined;
    if (!code) return;
    if (enhanced.has(pre)) return;
    enhanced.add(pre);
    const source = code.textContent || "";
    // Only inert text/token spans can be cloned. Raw controls keep their live
    // nodes and bindings; Copy and CSS-only Wrap still work without a gutter.
    const rows = canSplitCode(code) ? codeLines(code) : null;
    const box = doc.createElement("div");
    box.className = "wsv-code";
    box.style.setProperty("--wsv-code-digits", String(rows?.length || 1).length.toString());
    pre.parentNode!.insertBefore(box, pre);
    const bar = doc.createElement("div");
    bar.className = "wsv-code-tools";
    const label = doc.createElement("span");
    label.className = "wsv-code-language";
    label.textContent = Array.from(code.classList).find(c => /^language-[a-z0-9_+-]+$/.test(c))?.slice(9) || "";
    label.title = label.textContent;
    bar.appendChild(label);
    function button(key: string, icon: string, className: string): HTMLButtonElement {
      const btn = doc.createElement("button");
      btn.type = "button";
      btn.className = className;
      btn.title = viewT(key);
      btn.setAttribute("aria-label", btn.title);
      btn.innerHTML = icon;
      bar.appendChild(btn);
      return btn;
    }
    const copy = button("js.wb.copy", copyIcon, "wsv-code-copy");
    const wrap = button("js.wb.copy.wrap", wrapIcon, "wsv-code-wrap");
    let timer = 0;
    copy.addEventListener("click", event => {
      event.stopPropagation();
      if (!copyCode(doc, source)) return;
      copy.textContent = viewT("js.wb.copy.done");
      copy.setAttribute("aria-label", copy.textContent);
      win.clearTimeout(timer);
      timer = win.setTimeout(() => {
        copy.innerHTML = copyIcon;
        copy.setAttribute("aria-label", viewT("js.wb.copy"));
      }, 1500);
    });
    function setWrap(on: boolean): void {
      box.classList.toggle("wsv-code-wrapped", on);
      wrap.setAttribute("aria-pressed", String(on));
    }
    wrap.addEventListener("click", event => {
      event.stopPropagation();
      const on = wrap.getAttribute("aria-pressed") !== "true";
      setWrap(on);
      try { win.localStorage.setItem(WRAP_KEY, on ? "1" : "0"); } catch { /* opaque frame */ }
    });
    let saved = false;
    try { saved = win.localStorage.getItem(WRAP_KEY) === "1"; } catch { /* opaque frame */ }
    setWrap(saved);
    box.appendChild(bar);
    box.appendChild(pre);
    pre.tabIndex = 0;
    if (rows) {
      code.replaceChildren();
      rows.forEach((row, i) => {
        row.className = "wsv-code-line";
        if (rows.length > 1) row.setAttribute("data-n", String(i + 1));
        code.appendChild(row);
      });
    }
    cleanups.push(() => win.clearTimeout(timer));
  });
  return () => cleanups.forEach(cleanup => cleanup());
}
