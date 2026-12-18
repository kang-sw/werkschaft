import type { ViewBridge, ViewContinuity } from "./continuity.ts";
import type { compile as vegaLiteCompile } from "vega-lite";
import type { parse as vegaParse, View as VegaView } from "vega";
import type { expressionInterpreter } from "vega-interpreter";

export type Rgb = [number, number, number, number];

/**
 * Published on window.__wbVegaLite by the lazy wb-vega-lite bundle
 * (vega-lite-classic.ts). Charts must run through expressionInterpreter so
 * Vega never generates code with Function/eval. The chart runtime (sandbox,
 * theme, controller) rides in the same lazy bundle behind mountChart, so the
 * ws-view bundle and Remote Chat never carry it.
 */
export interface VegaLiteBridge {
  compile: typeof vegaLiteCompile;
  parse: typeof vegaParse;
  View: typeof VegaView;
  expressionInterpreter: typeof expressionInterpreter;
  warnLogLevel: number;
  /** Builds one <v:chart> shell (or its error card) and its controller. */
  mountChart(block: ChartBlockSpec, deps: ChartMountDeps): ChartController;
}

export interface ChartMountDeps {
  doc: Document;
  global: WsViewGlobal;
  /** Terminal failure, with the same reason as the local error card. */
  onError?: (reason: string) => void;
}

export interface Palette {
  bg: string; fg: string; card: string; muted: string; mutedFg: string;
  primary: string; primaryFg: string; now: string; onNow: string;
  ok: string; fail: string; warn: string; hot: string; technical: string;
  announced: string; onAnnounced: string; phThink: string; onPhThink: string;
}

export interface MermaidConfig {
  startOnLoad: boolean;
  securityLevel: string;
  theme: string;
  darkMode: boolean;
  fontFamily: string;
  suppressErrorRendering: boolean;
  flowchart: { htmlLabels: boolean; curve: string; nodeSpacing: number; rankSpacing: number; padding: number };
  themeVariables: {
    darkMode: boolean; background: string; fontFamily: string; fontSize: string;
    primaryColor: string; primaryTextColor: string; primaryBorderColor: string;
    lineColor: string; edgeLabelBackground: string; clusterBkg: string; clusterBorder: string;
  };
  themeCSS: string;
}

export interface SharedMermaidState {
  lock?: Promise<unknown>;
  enqueue?: <T>(fn: () => T | Promise<T>) => Promise<T>;
  config?: unknown;
}

export interface MermaidApi {
  startOnLoad?: boolean;
  initialize(cfg: MermaidConfig): void;
  render(id: string, src: string): Promise<{ svg: string; bindFunctions?: (el: Element) => void }>;
}

export type ViewState = Record<string, string>;
export type ViewTone = "default" | "blue" | "amber" | "green" | "purple" | "red" | "muted";
export type TermData = { id: string; title: string; rawHtml: string; tone: string };

/** The compiler sanitizes definitions once before handing chips to the controller. */
export interface RenderedTermData {
  title: string;
  tone: string;
  tag: string;
  formula: string;
  bodyTemplate: HTMLElement;
}
export interface TermChipElement extends HTMLElement { __wsvTermData?: RenderedTermData }

export interface ViewNodeSpec {
  id: string; title: string; summary: string; badge: string; tone: string;
  explicitW: number; explicitH: number; w: number; h: number; detailHtml: string;
}
export interface ViewSceneSpec { label: string; focus: string[] }
export interface ViewBeatSpec { focus: string[]; title: string; badge: string; tone: string; bodyHtml: string }
export interface MermaidBlockSpec {
  attrs: Record<string, string>;
  source: string;
  nodes: ViewNodeSpec[];
  scenes: ViewSceneSpec[];
  beats: ViewBeatSpec[];
}
/** Raw <v:chart> attributes and verbatim JSON body, extracted before HTML parsing. */
export interface ChartBlockSpec { attrs: Record<string, string>; source: string }
export interface PreprocessResult { html: string; mmdBlocks: MermaidBlockSpec[]; termBodies: string[]; chartBlocks: ChartBlockSpec[] }

export interface DiffWord { k: "new" | "del" | "equal"; t: string }
export interface DiffItem {
  k: "new" | "mod" | "del";
  loc?: string;
  cont?: string;
  after?: boolean;
  old?: string;
  words?: DiffWord[];
  wd?: boolean;
}
export interface DiffPayload { items: DiffItem[] }
export interface LocatorEntry { host: Element; block: Element }
export interface ResolvedDiffItem {
  change: Omit<DiffItem, "loc" | "cont">;
  block: Element;
  insertHost?: Node;
  insertBefore?: Node | null;
  insertAfter?: Node | null;
}
export interface PopoverEntry {
  el: HTMLElement; expr: string; stateKey: string; anchorEl: Element | null; align: string;
}
export interface TermState { anchorEl: TermChipElement | null; pinned: boolean }
export interface TermController {
  readonly state: TermState;
  readonly popoverEl: HTMLDivElement | null;
  attachTermInteractions(): void;
  clearTermTimers(): void;
  closeTermPopover(): void;
  openTermForChip(chip: TermChipElement, pinned: boolean): void;
  positionTermPopover(chip: HTMLElement): void;
  isTermNarrow(): boolean;
}
export interface ViewFocusSnapshot {
  diagramIndex: number;
  state?: ViewState;
  activeNodeId?: string;
  activeSceneIndex?: number;
  activeBeatIndex?: number;
  title?: string;
}
export interface DiagramController {
  el: HTMLElement;
  render(): Promise<void>;
  focus(snapshot: ViewFocusSnapshot): Promise<void>;
}
/** One mounted <v:chart>; owns its Vega view, observer, listeners and tooltip DOM. */
export interface ChartController {
  el: HTMLElement;
  /** Re-evaluates pending work; renders only when visible with a non-zero stage width. */
  render(): void;
  /** Marks the theme dirty and re-renders on the next visible, non-zero observation. */
  refreshTheme(): void;
  destroy(): void;
}
export interface ViewInstance {
  continuity: ViewContinuity;
  el: HTMLElement; state: ViewState; diagrams: DiagramController[]; charts: ChartController[]; ready: Promise<void>;
  sync(): void;
  rerenderMermaid(): Promise<void>;
  destroy(): void;
}
export interface WsViewApi {
  mount(rawDsl: string, mountTarget: HTMLElement, diffPayload?: DiffPayload | null, sourceEl?: Element | null): ViewInstance | null;
  refreshTheme(): Promise<void[]>;
  focusDiagram(snapshot: ViewFocusSnapshot | null): Promise<boolean>;
  evalExpr(expr: string | null | undefined, state: ViewState): boolean;
}

/** Local structural view: this does not merge declarations into the host's Window. */
export interface WsViewGlobal {
  devicePixelRatio?: number;
  wsT?: (key: string, ...args: unknown[]) => string;
  mermaid?: MermaidApi;
  __wbMermaid?: SharedMermaidState;
  wbPanelDiff?: {
    relayout?(target: Element): void;
    rebind?(source: Element, target: Element): void;
    registerView?(source: Element | null, target: Element, items: ResolvedDiffItem[]): void;
  };
  WsMath?: { render(target: Element): void };
  WsView?: WsViewApi;
  wbDocViews?: ViewBridge;
  __wbVegaLite?: VegaLiteBridge;
  WbFrameHost?: unknown;
  parent?: WsViewGlobal;
  top?: WsViewGlobal;
  document?: Document;
  innerWidth?: number;
  innerHeight?: number;
  postMessage?(message: unknown, targetOrigin: string): void;
  wbDocExpandDiagram?(snapshot: ViewFocusSnapshot, fallback: () => void): void;
  matchMedia?(query: string): MediaQueryList;
  setTimeout(handler: () => void, timeout?: number): number;
  clearTimeout(id: number): void;
  requestAnimationFrame(callback: FrameRequestCallback): number;
  cancelAnimationFrame(id: number): void;
  addEventListener(type: string, listener: EventListener): void;
  removeEventListener(type: string, listener: EventListener): void;
}

/** All createView captures used by buildInteractiveCanvas; shared helpers are imports. */
export interface CanvasBuildDeps {
  continuity?: ViewContinuity;
  doc: Document;
  global: WsViewGlobal;
  state: ViewState;
  cleanups: Array<() => void>;
  popovers: PopoverEntry[];
  mermaidControllers: DiagramController[];
  termController: TermController;
  compileHtmlFragment(html: string, target: HTMLElement): void;
  hydrateViewMath(target?: Element): void;
}
export interface TermControllerDeps {
  doc: Document;
  global: WsViewGlobal;
  viewEl: HTMLElement;
  cleanups: Array<() => void>;
  hydrateViewMath(target?: Element): void;
}
