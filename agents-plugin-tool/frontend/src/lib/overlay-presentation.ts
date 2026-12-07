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
  let released = false;
  return () => {
    if (released) return;
    released = true;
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
    const focus = doc.activeElement as HTMLElement | null;
    const finish = () => { doc.removeEventListener("wbviewerclose", finish); unlock(); focus?.focus({ preventScroll: true }); closed(); };
    viewer.local(d.kind === "svg" ? { svg: d.svg } : d);
    const overlay = doc.querySelector<HTMLElement>(".wbv")!;
    const unlock = lock(overlay.parentElement!, overlay);
    doc.addEventListener("wbviewerclose", finish, { once: true });
    return { close() { doc.removeEventListener("wbviewerclose", finish); unlock(); viewer.close(); focus?.focus({ preventScroll: true }); } };
  }
  type DocumentDescriptor = Extract<Descriptor, { srcdoc: string }>;
  const overlay = doc.createElement("div"); overlay.className = "wsv-fullscreen";
  overlay.setAttribute("role", "dialog"); overlay.setAttribute("aria-modal", "true");
  const sheet = doc.createElement("div"); sheet.className = "wsv-fullscreen-sheet";
  const bar = doc.createElement("div"); bar.className = "wsv-fullscreen-bar";
  const title = doc.createElement("span"); title.textContent = typeof d.snapshot.title === "string" ? d.snapshot.title.slice(0, 500) : "Fullscreen diagram";
  overlay.setAttribute("aria-label", title.textContent);
  const exit = doc.createElement("button"); exit.className = "wsv-fullscreen-close"; exit.textContent = "×"; exit.setAttribute("aria-label", "Close");
  const width = doc.createElement("button"); width.className = "wsv-fullscreen-width"; width.textContent = "↔"; width.setAttribute("aria-label", "Extend to full width");
  // Each document owns its handshake and descriptor, including on nonced hosts
  // where a network bootstrap must receive the document before initialization.
  const bootstrap = doc.documentElement.getAttribute("data-ws-overlay-sandbox");
  type Canvas = { frame: HTMLIFrameElement; descriptor: DocumentDescriptor; booting: boolean; initialized: boolean; timer?: number };
  let active = true, pending: Canvas | null = null;
  const theme = () => doc.documentElement.getAttribute("data-theme") === "light" ? "light" : "dark";
  const postTo = (canvas: Canvas, message: object) =>
    canvas.frame.contentWindow?.postMessage({ ...message, docKey: canvas.descriptor.docKey }, "*");
  const init = (canvas: Canvas) => {
    if (!active || canvas !== live && canvas !== pending || canvas.initialized || canvas.booting) return;
    canvas.initialized = true;
    postTo(canvas, { wbDoc: "diagram-init", snapshot: canvas.descriptor.snapshot, theme: theme() });
  };
  const create = (descriptor: DocumentDescriptor, staged: boolean): Canvas => {
    const frame = doc.createElement("iframe"); frame.className = "wsv-fullscreen-frame"; frame.title = title.textContent;
    frame.setAttribute("sandbox", sandbox);
    frame.setAttribute("allow", "focus-without-user-activation");
    if (staged) {
      frame.setAttribute("data-wsv-staged", "");
      frame.setAttribute("aria-hidden", "true");
      frame.setAttribute("tabindex", "-1");
    }
    const canvas: Canvas = { frame, descriptor, booting: !!bootstrap, initialized: false };
    frame.addEventListener("load", () => { if (!bootstrap) init(canvas); });
    if (bootstrap) frame.src = bootstrap;
    else frame.srcdoc = documentAtBase(descriptor.srcdoc, descriptor.baseURL, win.location.href);
    return canvas;
  };
  let live = create(d, false);
  const discard = () => {
    if (!pending) return;
    win.clearTimeout(pending.timer);
    pending.frame.remove();
    pending = null;
  };
  const promote = (canvas: Canvas) => {
    // Identity is the generation guard for timers and queued paint callbacks.
    if (!active || pending !== canvas) return;
    win.clearTimeout(canvas.timer);
    const old = live;
    live = canvas; pending = null;
    live.frame.removeAttribute("data-wsv-staged");
    live.frame.removeAttribute("aria-hidden");
    live.frame.removeAttribute("tabindex");
    old.frame.remove();
    postTo(live, { wbDoc: "theme", theme: theme() });
  };
  bar.append(title, width, exit); sheet.append(bar, live.frame); overlay.append(sheet);
  const host = mount(doc), focus = doc.activeElement as HTMLElement | null;
  const post = (message: object) => postTo(live, message);
  const message = (e: MessageEvent) => {
    if (!active || e.origin !== "null") return;
    const canvas = e.source === live.frame.contentWindow ? live :
      pending && e.source === pending.frame.contentWindow ? pending : null;
    if (!canvas) return;
    if (canvas.booting && e.data?.wsOverlayBoot === "ready") {
      canvas.booting = false;
      const next = canvas.descriptor;
      canvas.frame.contentWindow?.postMessage({ wsOverlayBoot: "document", srcdoc: documentAtBase(next.srcdoc, next.baseURL, win.location.href) }, "*");
      return;
    }
    if (e.data?.docKey !== canvas.descriptor.docKey) return;
    if (e.data.wbDoc === "diagram-ready") init(canvas);
    if (e.data.wbDoc === "diagram-focused" && canvas === pending) {
      win.requestAnimationFrame(() => win.requestAnimationFrame(() => promote(canvas)));
    }
    if (e.data.wbDoc === "diagram-close") { if (canvas === pending) discard(); else closed(); }
  };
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
    const controls = [width, exit, live.frame].filter(n => !n.hidden), i = controls.indexOf(doc.activeElement as HTMLButtonElement);
    e.preventDefault(); controls[(i + (e.shiftKey ? controls.length - 1 : 1)) % controls.length]!.focus();
  };
  host.append(overlay);
  const unlock = lock(host, overlay);
  doc.documentElement.classList.add("wsv-fullscreen-open"); exit.focus({ preventScroll: true });
  return {
    close() {
      active = false; discard();
      win.removeEventListener("message", message); win.removeEventListener("resize", resize);
      observer.disconnect(); overlay.remove(); unlock(); doc.documentElement.classList.remove("wsv-fullscreen-open");
      focus?.focus({ preventScroll: true });
    },
    replace(next) {
      if (next.kind !== "diagram" && next.kind !== "sandbox-doc") return;
      if (!active) return;
      discard();
      const canvas = create(next, true);
      pending = canvas;
      canvas.timer = win.setTimeout(() => promote(canvas), 1500);
      sheet.append(canvas.frame);
    },
  };
}
/** Lift geometry in place: moving a live iframe would reload its browsing context. */
export function expandFrame(frame: HTMLIFrameElement, closed: () => void): Presentation {
  const doc = frame.ownerDocument, focus = doc.activeElement as HTMLElement | null;
  const expanded = frame.getAttribute("data-ws-overlay-expanded");
  const layer = Math.max(70, Number.parseInt(getComputedStyle(doc.documentElement).getPropertyValue("--z-modal")) || 0);
  const saved: Array<[HTMLElement, string | null]> = [];
  const retain = (n: HTMLElement) => saved.push([n, n.getAttribute("style")]);
  for (let n = frame.parentElement; n; n = n.parentElement) {
    retain(n);
    const computed = getComputedStyle(n);
    // Fixed ancestors remain stacking contexts even at z-index:auto. Lift them
    // to the shell modal layer, below native caption controls (modal + 10).
    if (computed.position !== "static" || computed.zIndex !== "auto") {
      n.style.setProperty("z-index", String(Math.max(layer, Number.parseInt(computed.zIndex) || 0)), "important");
    }
    for (const [k, v] of Object.entries({ transform: "none", filter: "none", perspective: "none", contain: "none", "content-visibility": "visible", overflow: "visible", "clip-path": "none", isolation: "auto" })) n.style.setProperty(k, v, "important");
  }
  retain(frame);
  for (const [k, v] of Object.entries({ position: "fixed", inset: "0", width: "100vw", height: "100vh", "max-width": "none", "max-height": "none", margin: "0", border: "0", "z-index": String(layer) })) frame.style.setProperty(k, v, "important");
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
    if (expanded === null) frame.removeAttribute("data-ws-overlay-expanded");
    else frame.setAttribute("data-ws-overlay-expanded", expanded);
    saved.reverse().forEach(([n, style]) => { if (style === null) n.removeAttribute("style"); else n.style.cssText = style; });
    inert.forEach(n => { n.inert = false; }); focus?.focus({ preventScroll: true });
  } };
}
