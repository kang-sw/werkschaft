// Host window bridge interfaces, DOM lead resolution, and core/settings
// action builders shared by the Command Search + Mini-Assistant modal.

import type { PrefixKey } from "./command-modal-state.ts";
import type {
  BoardPaletteBridge,
  CoreActionItem,
  SettingsActionSpec,
  TrackerSearchHit,
  UcmdItem,
} from "./command-modal-adapters.ts";
import type { UcmdCardRenderer } from "./command-modal-render.ts";
import type {
  CommandModalEscapeDeps,
  EscapeResolution,
  MiniFrameBridgeOptions,
  MiniOverlayBroker,
} from "./mini-frame-bridge.ts";
import type { CommandOwner } from "./command-shortcut.ts";

export interface CompactComposerInstance {
  el: HTMLElement;
  ta: HTMLTextAreaElement;
  sendBtn: HTMLButtonElement;
  harnessBtn: HTMLButtonElement;
  /** A null stop target suspends the control without changing turn state. */
  setRunning(running: boolean, stopTarget?: string | null): void;
  setSelection(sel: { harness?: string; model?: string; effort?: string }): void;
  setSendDisabled(disabled: boolean): void;
  setPickerOpen(open: boolean): void;
  grow(): void;
  destroy(): void;
}

export interface WsInputInstance {
  getValue(): string;
  setValue(val: string): void;
  focus(): void;
  destroy(): void;
}

export interface MiniFrameBridgeInstance {
  getMiniRid(): string;
  setMiniRid(nextRid: string): boolean;
  syncTheme(theme: "light" | "dark"): boolean;
  destroy(): void;
}

export interface SessionWindowLike extends Window {
  WsBoardPaletteBridge?: BoardPaletteBridge;
  WsUcmdBridge?: {
    list(): UcmdItem[];
    run(item: UcmdItem): void;
    ask(item: UcmdItem): void;
    edit(item: UcmdItem): void;
  };
  WsPreview?: { open(path: string, opts?: { line?: number }): void };
  WsAudit?: { openEvent?(id: string): void; openCall?(id: string): void };
  WsTracker?: {
    searchAll?(query: string, signal?: AbortSignal): Promise<readonly TrackerSearchHit[]>;
    openItem?(store: string, item: string, opts?: { focus?: string }): boolean;
  };
  wsJumpToEntry?(entryId: string): void;
}

export interface HostWindow extends Window {
  WsRail?: { fullName?(row: Element): string };
  WsCompactComposer?: {
    create(
      doc: Document,
      opts?: {
        placeholder?: string;
        toolbar?: {
          mic?: boolean;
          harness?: boolean;
          model?: boolean;
          effort?: boolean;
          ctx?: boolean;
          stop?: boolean;
          agents?: boolean;
        };
        onSend?: () => void;
        onStop?: () => void | Promise<void>;
        onPick?: (kind: string) => void;
      },
    ): CompactComposerInstance;
  };
  WsInput?: {
    attach(
      el: HTMLTextAreaElement,
      opts?: {
        keymap?: string;
        features?: Record<string, boolean>;
        onBeforeKeyDown?: (ev: KeyboardEvent) => boolean | void;
        onChange?: () => void;
        onSubmit?: () => void;
      },
    ): WsInputInstance;
  };
  WsUcmdCard?: UcmdCardRenderer;
  WsShellHost?: {
    activeLead?(): { rid: string; label: string; win: SessionWindowLike | null };
    navigate?(href: string, entryId?: string): void;
    openSettings?(section?: string, query?: string): void;
    toggleTheme?(): void;
    toggleRail?(): void;
    reloadFrame?(): void;
    goHome?(): void;
  };
  WsSettingsCatalog?: ReadonlyArray<{
    key: string;
    section: string;
    label?: string;
    description?: string;
    surface?: string;
  }>;
  WsCommandModal?: {
    mount(): void;
    open(initialPrefix?: PrefixKey): void;
    toggle(): void;
    close(): void;
    isOpen(): boolean;
    activeLeadRid(): string;
  };
}

export interface MiniFrameBridgeHostApi {
  createMiniFrameBridge(opts: MiniFrameBridgeOptions): MiniFrameBridgeInstance;
  handleCommandModalEscape(deps: CommandModalEscapeDeps): EscapeResolution;
}

export function getOverlayBroker(win: HostWindow): MiniOverlayBroker | null {
  return (win as { WsOverlayBroker?: MiniOverlayBroker }).WsOverlayBroker ?? null;
}

export function getMiniFrameBridge(win: HostWindow): MiniFrameBridgeHostApi | null {
  return (win as { WsMiniFrameBridge?: MiniFrameBridgeHostApi }).WsMiniFrameBridge ?? null;
}

export function getCommandModalOwner(win: HostWindow): CommandOwner | null {
  return (win as { WsCommandModalOwner?: CommandOwner }).WsCommandModalOwner ?? null;
}

export function getTr(win: HostWindow): (key: string, ...args: string[]) => string {
  return (key: string, ...args: string[]) => {
    const fn = (win as { wsT?: (k: string, ...a: string[]) => string }).wsT;
    if (typeof fn === "function") return fn(key, ...args);
    return args.length ? `${key}(${args.join(",")})` : key;
  };
}

export function resolveLeadFromDOM(win: HostWindow): { rid: string; label: string; win: SessionWindowLike | null } {
  const hostApi = win.WsShellHost;
  if (hostApi && typeof hostApi.activeLead === "function") {
    const info = hostApi.activeLead();
    if (info && info.rid) return info;
  }
  const doc = win.document;
  const activeFrame = doc.querySelector("#frames > iframe.sframe.on") as HTMLIFrameElement | null;
  if (activeFrame) {
    let fWin: SessionWindowLike | null = null;
    let fRid = "";
    let fLabel = "";
    try {
      fWin = activeFrame.contentWindow as SessionWindowLike | null;
      const fDoc = activeFrame.contentDocument;
      fRid = fDoc?.documentElement?.getAttribute("data-rid") || "";
      fLabel = fDoc?.querySelector(".sname .snm")?.textContent?.trim() || "";
    } catch {
      fWin = null;
    }
    if (!fRid) fRid = doc.documentElement.getAttribute("data-rid") || "";
    if (!fLabel) {
      const row = doc.querySelector(`.rs[data-rid="${fRid}"]`);
      fLabel =
        (row && win.WsRail?.fullName?.(row)) || row?.querySelector(".rid")?.textContent?.trim() ||
        doc.querySelector(".top .sname .snm")?.textContent?.trim() ||
        fRid;
    }
    return { rid: fRid, label: fLabel, win: fWin };
  }
  const ownRid = doc.documentElement.getAttribute("data-rid") || "";
  const ownLabel = doc.querySelector(".sname .snm")?.textContent?.trim() || ownRid;
  return { rid: ownRid, label: ownLabel, win: win as unknown as SessionWindowLike };
}

export function defaultSettingsSpecs(tr: (key: string) => string, win: HostWindow): SettingsActionSpec[] {
  const cat = win.WsSettingsCatalog;
  if (Array.isArray(cat) && cat.length > 0) {
    const out: SettingsActionSpec[] = [];
    for (const s of cat) {
      if (!s || !s.key || s.surface === "hidden" || s.surface === "deprecated" || s.surface === "unimplemented") continue;
      out.push({
        key: s.key,
        section: s.section || "workflow",
        label: s.label ? tr(s.label) : s.key,
        description: s.description ? tr(s.description) : "",
      });
    }
    return out;
  }
  return [
    { key: "settings.workflow", section: "workflow", label: "Workflow settings" },
    { key: "settings.execution", section: "execution", label: "Execution & Harnesses" },
    { key: "settings.appearance", section: "appearance", label: "Appearance & Fonts" },
    { key: "settings.tiers", section: "tiers", label: "Tier Routing" },
    { key: "settings.account", section: "account", label: "Account & Providers" },
    { key: "settings.voice", section: "voice", label: "Voice Input" },
    { key: "settings.companion", section: "companion", label: "Companion" },
    { key: "settings.adapters", section: "adapters", label: "Adapters & Dashboard" },
  ];
}

export function buildCoreActions(tr: (key: string) => string): CoreActionItem[] {
  return [
    { id: "theme", title: tr("js.cq.action.theme"), subtitle: tr("js.cq.action.theme.sub"), keywords: "theme dark light" },
    { id: "settings", title: tr("js.cq.action.settings"), subtitle: tr("js.cq.action.settings.sub"), keywords: "settings config preferences" },
    { id: "rail", title: tr("js.cq.action.rail"), subtitle: tr("js.cq.action.rail.sub"), keywords: "rail sidebar toggle" },
    { id: "reload", title: tr("js.cq.action.reload"), subtitle: tr("js.cq.action.reload.sub"), keywords: "reload refresh frame" },
    { id: "home", title: tr("js.cq.action.home"), subtitle: tr("js.cq.action.home.sub"), keywords: "home index sessions" },
  ];
}
