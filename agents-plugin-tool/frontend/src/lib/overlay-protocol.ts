export type Descriptor =
  | { kind: "image"; src: string; alt?: string; href?: string }
  | { kind: "svg"; svg: string }
  | { kind: "diagram" | "sandbox-doc"; srcdoc: string; docKey: string; baseURL?: string; snapshot: { diagramIndex: number; title?: string; [key: string]: unknown } }
  | { kind: "frame-expand" };
export type Action = "open" | "accepted" | "opened" | "rejected" | "close" | "cancel" | "closed" | "source-replaced";
export type Packet = { wsOverlay: true; v: 1; id: string; action: Action; descriptor?: Descriptor };
export const sandbox = "allow-scripts allow-popups allow-popups-to-escape-sandbox";
export const routeWindow = 250;
export function descriptor(value: unknown, base: string): Descriptor | null {
  if (!value || typeof value !== "object") return null;
  const d = value as Record<string, unknown>;
  if (d.kind === "frame-expand") return { kind: d.kind };
  if (d.kind === "image" && typeof d.src === "string" && d.src.length <= 30_000_000 && !/[\x00-\x20]/.test(d.src)) {
    try {
      const url = new URL(d.src, base);
      if (/^(https?:|blob:)$/.test(url.protocol) || /^data:image\//i.test(d.src))
        return { kind: d.kind, src: url.href, alt: typeof d.alt === "string" ? d.alt.slice(0, 500) : "", ...(typeof d.href === "string" && /^https?:\/\//i.test(d.href) && d.href.length <= 8000 ? { href: new URL(d.href).href } : {}) };
    } catch { return null; }
  }
  if (d.kind === "svg" && typeof d.svg === "string" && d.svg.length <= 30_000_000 && /^<svg[\s>]/.test(d.svg))
    return { kind: d.kind, svg: d.svg };
  if ((d.kind === "diagram" || d.kind === "sandbox-doc") && typeof d.srcdoc === "string" && d.srcdoc.length <= 30_000_000 &&
      typeof d.docKey === "string" && d.docKey.length <= 500 && d.snapshot && typeof d.snapshot === "object") {
    const snapshot = d.snapshot as { diagramIndex: number; title?: string };
    let baseURL: string | undefined;
    if (d.baseURL !== undefined) {
      if (typeof d.baseURL !== "string" || d.baseURL.length > 8000) return null;
      try {
        const url = new URL(d.baseURL);
        if (!/^https?:$/.test(url.protocol) || url.origin !== new URL(base).origin) return null;
        baseURL = url.href;
      } catch { return null; }
    }
    if (Number.isInteger(snapshot.diagramIndex) && snapshot.diagramIndex >= 0 && JSON.stringify(snapshot).length <= 100_000)
      return { kind: d.kind, srcdoc: d.srcdoc, docKey: d.docKey, ...(baseURL ? { baseURL } : {}), snapshot };
  }
  return null;
}
export interface Presentation { close(): void; replace?(d: Descriptor): void }
export interface Hooks {
  opened?(): void;
  closed?(): void;
  fallback?(): void;
}
export interface Transport {
  parent: object | null;
  origin: string;
  base: string;
  send(to: object, packet: Packet): void;
  delay(fn: () => void): unknown;
  clear(timer: unknown): void;
  present(d: Descriptor, child: object | null, closed: () => void): Presentation | null;
  expand?(child: object, closed: () => void): Presentation | null;
}
type Entry = { id: string; child: object | null; descriptor: Descriptor; hooks: Hooks; timer?: unknown; accepted: boolean; presentation?: Presentation; expansion?: Presentation; };
/** One owner per hop; acceptance stops only the routing timer, never reports presentation. */
export class OverlayRouter {
  readonly children = new Set<object>();
  private entries = new Map<string, Entry>();
  private sequence = 0;
  private prefix = Math.random().toString(36).slice(2);
  private io: Transport;
  constructor(io: Transport) { this.io = io; }
  request(d: Descriptor, hooks: Hooks = {}) {
    const id = this.prefix + ":" + ++this.sequence;
    this.start({ id, descriptor: d, hooks, child: null, accepted: false });
    return { close: () => this.finish(id, "cancel"), replace: (next: Descriptor) => this.replace(id, next) };
  }
  closeTop() {
    const e = [...this.entries.values()].at(-1);
    if (!e) return false;
    this.finish(e.id, "close"); return true;
  }
  unregister(child: object) {
    this.children.delete(child);
    for (const e of [...this.entries.values()]) if (e.child === child) this.finish(e.id, "cancel");
  }
  receive(source: object | null, origin: string, raw: unknown) {
    if (!source || origin !== this.io.origin || !raw || typeof raw !== "object") return;
    const m = raw as Packet;
    if (m.wsOverlay !== true || m.v !== 1 || typeof m.id !== "string" || m.id.length > 160) return;
    const e = this.entries.get(m.id);
    if (source === this.io.parent && e) {
      if (m.action === "accepted") { e.accepted = true; this.io.clear(e.timer); }
      if (m.action === "opened") { this.io.clear(e.timer); this.outcome(e, "opened"); }
      if (m.action === "rejected") { this.io.clear(e.timer); this.local(e); }
      if (m.action === "closed") this.finish(e.id, "closed", false);
      return;
    }
    if (!this.children.has(source)) return;
    if (m.action === "open") {
      const d = descriptor(m.descriptor, this.io.base);
      if (!d || e) return;
      this.send(source, m.id, "accepted");
      this.start({ id: m.id, child: source, descriptor: d, hooks: {}, accepted: false });
    } else if (e?.child === source) {
      if (m.action === "close" || m.action === "cancel") this.finish(e.id, m.action);
      if (m.action === "source-replaced") {
        const d = descriptor(m.descriptor, this.io.base);
        if (d && d.kind === e.descriptor.kind) this.replace(e.id, d);
      }
    }
  }
  private send(to: object, id: string, action: Action, d?: Descriptor) {
    this.io.send(to, { wsOverlay: true, v: 1, id, action, ...(d ? { descriptor: d } : {}) });
  }
  private start(e: Entry) {
    this.entries.set(e.id, e);
    if (e.descriptor.kind === "frame-expand" && e.child) e.expansion = this.io.expand?.(e.child, () => this.finish(e.id, "close")) ?? undefined;
    if (!this.io.parent) { this.local(e); return; }
    e.timer = this.io.delay(() => {
      if (!this.entries.has(e.id) || e.accepted) return;
      this.send(this.io.parent!, e.id, "cancel");
      if (!e.child && e.hooks.fallback) { this.entries.delete(e.id); e.hooks.fallback(); }
      else this.local(e);
    });
    try { this.send(this.io.parent, e.id, "open", e.descriptor); }
    catch { this.io.clear(e.timer); this.local(e); }
  }
  private local(e: Entry) {
    if (!this.entries.has(e.id) || e.presentation) return;
    if (e.descriptor.kind !== "frame-expand") for (const previous of [...this.entries.values()]) {
      if (previous !== e && previous.presentation && previous.descriptor.kind !== "frame-expand") this.finish(previous.id, "closed", false);
    }
    e.presentation = e.expansion ?? this.io.present(e.descriptor, e.child, () => this.finish(e.id, "closed", false)) ?? undefined;
    if (e.presentation) this.outcome(e, "opened");
    else {
      if (e.child) this.send(e.child, e.id, "rejected");
      else e.hooks.fallback?.();
      this.entries.delete(e.id);
    }
  }
  private outcome(e: Entry, action: "opened") {
    if (e.child) this.send(e.child, e.id, action);
    else e.hooks.opened?.();
  }
  private replace(id: string, d: Descriptor) {
    const e = this.entries.get(id);
    if (!e) return;
    e.descriptor = d;
    if (e.presentation) e.presentation.replace?.(d);
    else if (this.io.parent) this.send(this.io.parent, id, "source-replaced", d);
  }
  private finish(id: string, action: "close" | "cancel" | "closed", upward = true) {
    const e = this.entries.get(id);
    if (!e) return;
    this.entries.delete(id);
    this.io.clear(e.timer);
    if (e.expansion && e.expansion !== e.presentation) e.expansion.close();
    if (e.presentation) e.presentation.close();
    else if (upward && this.io.parent) this.send(this.io.parent, id, action);
    if (e.child) this.send(e.child, id, "closed");
    else e.hooks.closed?.();
  }
}
