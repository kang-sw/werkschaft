import { sandbox, type Descriptor, type Presentation } from "./overlay-protocol.ts";
type Viewer = { local(spec: unknown): boolean; close(): void };
type ViewerWindow = Window & { WsWhiteboardViewer?: Viewer };
function mount(doc: Document) {
  try { const dialogs = doc.querySelectorAll("dialog:modal"); return dialogs[dialogs.length - 1] ?? doc.body; }
  catch { return doc.body; }
}
/** Inert only siblings of the overlay's mounting point, retaining earlier owners. */
function lock(host: Element, overlay: HTMLElement) {
  const doc = host.ownerDocument, inert: HTMLElement[] = [];
  for (const n of Array.from(host.children)) if (n !== overlay && n instanceof HTMLElement && !n.inert) { n.inert = true; inert.push(n); }
  const overflow = doc.documentElement.style.overflow, body = doc.body.style.overflow;
  doc.documentElement.style.overflow = doc.body.style.overflow = "hidden";
  return () => {
    inert.forEach(n => { n.inert = false; });
    doc.documentElement.style.overflow = overflow; doc.body.style.overflow = body;
  };
}
/** Keep relative sandbox assets at their authoritative source URL after routing. */
export function documentAtBase(srcdoc: string, baseURL: string | undefined, hostURL: string) {
  if (!baseURL || new URL(".", baseURL).href === new URL(".", hostURL).href) return srcdoc;
  const href = baseURL.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
  const base = '<base href="' + href + '">';
  if (/<head\b[^>]*>/i.test(srcdoc)) return srcdoc.replace(/<head\b[^>]*>/i, head => head + base);
  return srcdoc.replace(/^(<!doctype[^>]*>)?/i, first => first + "<head>" + base + "</head>");
}
export function present(win: Window, d: Descriptor, closed: () => void): Presentation | null {
  const doc = win.document;
  if (d.kind === "frame-expand") return { close() {} };
  if (d.kind === "image" || d.kind === "svg") {
    const viewer = (win as ViewerWindow).WsWhiteboardViewer;
    if (!viewer) return null;
    const finish = () => { doc.removeEventListener("wbviewerclose", finish); closed(); };
    viewer.local(d.kind === "svg" ? { svg: d.svg } : d);
    const overlay = doc.querySelector<HTMLElement>(".wbv")!;
    const unlock = lock(overlay.parentElement!, overlay);
    doc.addEventListener("wbviewerclose", finish, { once: true });
    return { close() { doc.removeEventListener("wbviewerclose", finish); viewer.close(); unlock(); } };
  }
  let current = d;
  const overlay = doc.createElement("div"); overlay.className = "wsv-fullscreen";
  overlay.setAttribute("role", "dialog"); overlay.setAttribute("aria-modal", "true");
  const sheet = doc.createElement("div"); sheet.className = "wsv-fullscreen-sheet";
  const bar = doc.createElement("div"); bar.className = "wsv-fullscreen-bar";
  const title = doc.createElement("span"); title.textContent = typeof d.snapshot.title === "string" ? d.snapshot.title.slice(0, 500) : "Fullscreen diagram";
  overlay.setAttribute("aria-label", title.textContent);
  const exit = doc.createElement("button"); exit.className = "wsv-fullscreen-close"; exit.textContent = "×"; exit.setAttribute("aria-label", "Close");
  const width = doc.createElement("button"); width.className = "wsv-fullscreen-width"; width.textContent = "↔"; width.setAttribute("aria-label", "Extend to full width");
  const frame = doc.createElement("iframe"); frame.className = "wsv-fullscreen-frame"; frame.title = title.textContent;
  frame.setAttribute("sandbox", sandbox); frame.srcdoc = documentAtBase(d.srcdoc, d.baseURL, win.location.href);
  bar.append(title, width, exit); sheet.append(bar, frame); overlay.append(sheet);
  const host = mount(doc), focus = doc.activeElement as HTMLElement | null;
  const post = (message: object) => frame.contentWindow?.postMessage({ ...message, docKey: current.docKey }, "*");
  let initialized = false;
  const init = () => {
    if (initialized) return;
    initialized = true;
    post({ wbDoc: "diagram-init", snapshot: current.snapshot, theme: doc.documentElement.dataset.theme === "light" ? "light" : "dark" });
  };
  const message = (e: MessageEvent) => {
    if (e.source !== frame.contentWindow || e.data?.docKey !== current.docKey) return;
    if (e.data.wbDoc === "diagram-ready") init();
    if (e.data.wbDoc === "diagram-close") closed();
  };
  frame.addEventListener("load", init);
  win.addEventListener("message", message);
  const observer = new MutationObserver(() => post({ wbDoc: "theme", theme: doc.documentElement.dataset.theme || "dark" }));
  observer.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
  let extended = false;
  const size = () => {
    sheet.classList.toggle("wsv-fullscreen-extended", extended);
    sheet.style.setProperty("--sheet-inset", (extended ? 16 : Math.max(16, (win.innerWidth - 1280) / 2)) + "px");
    width.hidden = win.innerWidth - 32 <= 1280;
    width.setAttribute("aria-pressed", String(extended));
    width.title = extended ? "Restore normal width" : "Extend to full width";
    width.setAttribute("aria-label", width.title);
  };
  width.onclick = () => { extended = !extended; size(); post({ wbDoc: "diagram-refit" }); };
  const resize = () => { size(); post({ wbDoc: "diagram-refit" }); };
  win.addEventListener("resize", resize); size();
  exit.onclick = closed;
  overlay.onclick = e => { if (e.target === overlay) closed(); };
  overlay.onkeydown = e => {
    if (e.key !== "Tab") return;
    const controls = [width, exit, frame].filter(n => !n.hidden), i = controls.indexOf(doc.activeElement as HTMLButtonElement);
    e.preventDefault(); controls[(i + (e.shiftKey ? controls.length - 1 : 1)) % controls.length]!.focus();
  };
  host.append(overlay);
  const unlock = lock(host, overlay);
  doc.documentElement.classList.add("wsv-fullscreen-open"); exit.focus({ preventScroll: true });
  return {
    close() {
      win.removeEventListener("message", message); win.removeEventListener("resize", resize);
      observer.disconnect(); overlay.remove(); unlock(); doc.documentElement.classList.remove("wsv-fullscreen-open");
      focus?.focus({ preventScroll: true });
    },
    replace(next) {
      if (next.kind !== "diagram" && next.kind !== "sandbox-doc") return;
      current = next; initialized = false; frame.srcdoc = documentAtBase(next.srcdoc, next.baseURL, win.location.href);
    },
  };
}
/** Lift geometry in place: moving a live iframe would reload its browsing context. */
export function expandFrame(frame: HTMLIFrameElement, closed: () => void): Presentation {
  const doc = frame.ownerDocument, focus = doc.activeElement as HTMLElement | null;
  const saved: Array<[HTMLElement, string | null]> = [];
  const retain = (n: HTMLElement) => saved.push([n, n.getAttribute("style")]);
  for (let n = frame.parentElement; n; n = n.parentElement) {
    retain(n);
    for (const [k, v] of Object.entries({ transform: "none", filter: "none", perspective: "none", contain: "none", "content-visibility": "visible", overflow: "visible", "clip-path": "none", isolation: "auto", "z-index": "auto" })) n.style.setProperty(k, v, "important");
  }
  retain(frame);
  for (const [k, v] of Object.entries({ position: "fixed", inset: "0", width: "100vw", height: "100vh", "max-width": "none", "max-height": "none", margin: "0", border: "0", "z-index": "2147483000" })) frame.style.setProperty(k, v, "important");
  frame.setAttribute("data-ws-overlay-expanded", "");
  const inert: HTMLElement[] = [];
  for (let n: HTMLElement = frame; n.parentElement; n = n.parentElement) {
    for (const sibling of Array.from(n.parentElement.children)) {
      if (sibling !== n && sibling instanceof HTMLElement && !sibling.inert) { sibling.inert = true; inert.push(sibling); }
    }
  }
  const loaded = () => closed();
  frame.addEventListener("load", loaded);
  const observer = new MutationObserver(() => {
    if (!frame.isConnected || frame.hidden || frame.getAttribute("aria-hidden") === "true" ||
        getComputedStyle(frame).display === "none" || !frame.getClientRects().length) closed();
  });
  observer.observe(doc.body, { attributes: true, childList: true, subtree: true, attributeFilter: ["hidden", "class", "aria-hidden", "style"] });
  return { close() {
    observer.disconnect(); frame.removeEventListener("load", loaded);
    frame.removeAttribute("data-ws-overlay-expanded");
    saved.reverse().forEach(([n, style]) => { if (style === null) n.removeAttribute("style"); else n.setAttribute("style", style); });
    inert.forEach(n => { n.inert = false; }); focus?.focus({ preventScroll: true });
  } };
}
