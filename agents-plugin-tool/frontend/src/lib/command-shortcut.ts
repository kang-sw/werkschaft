export type CommandMode = "toggle" | "open";
export type CommandKey = "ctrl-space" | "cmd-k" | "slash";
export type CommandMatch = { mode: CommandMode; key: CommandKey };
type FocusNode = { closest?(selector: string): unknown; isContentEditable?: boolean };
export type ShortcutEvent = Pick<KeyboardEvent, "key" | "code" | "ctrlKey" | "metaKey" | "altKey" | "shiftKey" | "isComposing" | "keyCode" | "defaultPrevented" | "repeat"> & { target: EventTarget | null };
export function hasTerminalFocus(event: Pick<ShortcutEvent, "target">, doc: Pick<Document, "activeElement">): boolean {
  return ([event.target, doc.activeElement] as (FocusNode | null)[]).some(node => !!node?.closest?.(".xterm, .tm-host"));
}
export function matchShortcut(event: ShortcutEvent, doc: Pick<Document, "activeElement">): CommandMatch | null {
  if (event.defaultPrevented || event.repeat || event.isComposing || event.keyCode === 229 || hasTerminalFocus(event, doc)) return null;
  const nodes = [event.target, doc.activeElement] as (FocusNode | null)[];
  if (event.altKey) return null;
  const space = event.code === "Space" || event.key === " ";
  if (event.ctrlKey && !event.metaKey && !event.shiftKey && space) return { mode: "toggle", key: "ctrl-space" };
  if ((event.ctrlKey || event.metaKey) && !event.shiftKey && ((event.key || "").toLowerCase() === "k" || event.code === "KeyK")) return { mode: "toggle", key: "cmd-k" };
  if (!event.ctrlKey && !event.metaKey && (event.key === "/" || (event.code === "Slash" && !event.shiftKey))
    && !nodes.some(node => node?.isContentEditable || node?.closest?.('input, textarea, select, [contenteditable]:not([contenteditable="false"])'))) {
    return { mode: "open", key: "slash" };
  }
  return null;
}
export function commandMessage(data: unknown): CommandMatch | null {
  if (!data || typeof data !== "object") return null;
  const m = data as Record<string, unknown>;
  if (m.key === "ctrl-space") return { mode: "toggle", key: "ctrl-space" };
  if (m.key === "search") return { mode: "open", key: "cmd-k" };
  if (m.key !== "command-modal") return null;
  if (m.mode === "open" && m.shortcut === "slash") return { mode: "open", key: "slash" };
  if (m.mode === "toggle" && (m.shortcut === "ctrl-space" || m.shortcut === "cmd-k")) return { mode: "toggle", key: m.shortcut };
  return null;
}
export type CommandHandler = {
  open(source: string): void | boolean;
  toggle(source: string): void | boolean;
  close(): void;
  isOpen(): boolean;
};
export function createCommandOwner() {
  let handler: CommandHandler | null = null;
  let fallback: CommandHandler | null = null;
  let pendingOpen = false;
  function trigger(source: string, mode: CommandMode = "toggle") {
    const active = handler || fallback;
    if (!active) { pendingOpen = true; return; }
    pendingOpen = (mode === "open" ? active.open(source) : active.toggle(source)) === false;
  }
  return {
    registerHandler(next: CommandHandler) {
      handler = next;
      if (pendingOpen) { pendingOpen = false; trigger("pending", "open"); }
      return () => { if (handler === next) handler = null; };
    },
    registerFallback(next: CommandHandler) {
      fallback = next;
      if (pendingOpen && !handler) { pendingOpen = false; trigger("pending", "open"); }
    },
    trigger,
    close() { pendingOpen = false; (handler || fallback)?.close(); },
    isOpen() { return (handler || fallback)?.isOpen() || false; },
  };
}
export type CommandOwner = ReturnType<typeof installCommandShortcut>;
export function installCommandShortcut(win: Window) {
  const owner = createCommandOwner();
  const bindings = new WeakMap<Document, () => void>();
  return {
    ...owner, matchShortcut, commandMessage, hasTerminalFocus,
    bind(doc: Document, options: { active?(): boolean; route?(match: CommandMatch): void } = {}) {
      bindings.get(doc)?.();
      const onKey = (event: KeyboardEvent) => {
        if (options.active && !options.active()) return;
        const match = matchShortcut(event, doc);
        if (!match) return;
        event.preventDefault();
        event.stopImmediatePropagation();
        if (options.route) options.route(match);
        else owner.trigger(match.key, match.mode);
      };
      doc.addEventListener("keydown", onKey, true);
      const unbind = () => { doc.removeEventListener("keydown", onKey, true); if (bindings.get(doc) === unbind) bindings.delete(doc); };
      bindings.set(doc, unbind);
      return unbind;
    },
    isBound(doc: Document) { return bindings.has(doc); },
  };
}
