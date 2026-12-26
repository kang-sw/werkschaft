import { cleanEntry, type Batch, type Breadcrumb, type Kind } from "./wire.ts";

export interface RawEntry {
  t: number;
  kind: Kind;
  msg?: string;
  file?: string;
  stack?: string;
  name?: string;
  info?: string;
  tag?: string;
  url?: string;
  directive?: string;
  blocked?: string;
}

export interface Capture {
  snapshot(): { entries: RawEntry[] };
  subscribe(listener: (entry: RawEntry) => void): () => void;
  incident(kind: "boot" | "intervention" | "unclean-exit", msg: string, source?: string): void;
  bootComplete?: () => void;
  beforeReload?: () => void;
  documentId?: string;
  sessionFor?: (source: Window) => string;
  resumeRelay?: () => void;
  relayEnabled?: () => boolean;
}

export interface RecoveryWindow extends Window {
  WsFrontendLog?: Capture;
  WsFrontendRecoveryBanner?: { show(): void };
  werkschaftFrontendLog?: { mirror(batch: Batch): void };
  wsIsLocalViewer?: (doc?: Document) => boolean;
}

// A cached session can be hidden by the shell while the tab stays visible.
// syncPageVisibility publishes this attribute before ws-page-visibility.
export function hidden(doc: Document) {
  return doc.hidden || doc.visibilityState === "hidden" || doc.documentElement.hasAttribute?.("data-animation-paused");
}

export function breadcrumb(doc: Document, raw: RawEntry): Breadcrumb {
  const { kind, t } = raw;
  let message = raw.msg || kind;
  if (kind === "resource-error") message = raw.tag || kind;
  if (kind === "csp") message = raw.directive || kind;
  if (kind === "lifecycle" || kind === "webgl" || kind === "canvas") {
    message = [raw.name, raw.info].filter(Boolean).join(" ");
  }
  return cleanEntry({
    seq: 0, t, kind, message,
    source: raw.blocked || raw.url || raw.file,
    session: doc.documentElement.getAttribute("data-rid") || "",
    tab: doc.getElementById?.("grid")?.getAttribute("data-tab") || doc.documentElement.getAttribute("data-mode") || "",
  });
}
