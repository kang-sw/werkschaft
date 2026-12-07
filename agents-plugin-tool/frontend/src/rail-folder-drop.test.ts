import test from "node:test";
import assert from "node:assert/strict";
import {
  DROP_ENDPOINT,
  FRAME_ACTIVE_TTL_MS,
  FRAME_DRAGOVER_THROTTLE_MS,
  FRAME_NATIVE_TTL_MS,
  MAX_DROP_PATHS,
  OVERLAY_ID,
  REVEAL_TIMEOUT_MS,
  buildDropToast,
  collectDropPaths,
  createFrameDragState,
  createPendingRevealController,
  isEligibleFolderDrag,
  matchRailPath,
  mount,
  normalizeRailPath,
} from "./rail-folder-drop.ts";
import type {
  Clock,
  DragTransferLike,
  RailDropHostFramed,
  RailDropHostUnframed,
  Translate,
  WorkspaceDropReply,
} from "./rail-folder-drop.ts";

class FakeClock implements Clock {
  t = 1_000;
  private nextId = 1;
  private timers = new Map<number, { at: number; fn: () => void }>();

  now(): number {
    return this.t;
  }

  setTimeout(fn: () => void, ms: number): number {
    const id = this.nextId++;
    this.timers.set(id, { at: this.t + ms, fn });
    return id;
  }

  clearTimeout(handle: unknown): void {
    this.timers.delete(handle as number);
  }

  advance(ms: number): void {
    const target = this.t + ms;
    while (true) {
      let earliestId: number | null = null;
      let earliestAt = Infinity;
      for (const [id, entry] of this.timers) {
        if (entry.at <= target && entry.at < earliestAt) {
          earliestAt = entry.at;
          earliestId = id;
        }
      }
      if (earliestId === null) break;
      const entry = this.timers.get(earliestId)!;
      this.timers.delete(earliestId);
      this.t = entry.at;
      entry.fn();
    }
    this.t = target;
  }

  pendingCount(): number {
    return this.timers.size;
  }
}

class FakeClassList {
  private set = new Set<string>();
  constructor(initial = "") {
    for (const part of initial.split(/\s+/).filter(Boolean)) this.set.add(part);
  }
  contains(name: string): boolean {
    return this.set.has(name);
  }
  add(name: string): void {
    this.set.add(name);
  }
  remove(name: string): void {
    this.set.delete(name);
  }
}

class FakeTarget {
  private listeners = new Map<string, Set<(e: Event) => void>>();

  addEventListener(type: string, fn: (e: Event) => void): void {
    let bucket = this.listeners.get(type);
    if (!bucket) {
      bucket = new Set();
      this.listeners.set(type, bucket);
    }
    bucket.add(fn);
  }

  removeEventListener(type: string, fn: (e: Event) => void): void {
    this.listeners.get(type)?.delete(fn);
  }

  dispatch(type: string, init: Record<string, unknown> = {}): {
    defaultPrevented: boolean;
    propagationStopped: boolean;
  } {
    let defaultPrevented = false;
    let propagationStopped = false;
    const evt = {
      type,
      ...init,
      preventDefault() {
        defaultPrevented = true;
      },
      stopPropagation() {
        propagationStopped = true;
      },
    } as unknown as Event;
    for (const fn of [...(this.listeners.get(type) ?? [])]) {
      fn(evt);
    }
    return { defaultPrevented, propagationStopped };
  }
}

class FakeEl extends FakeTarget {
  tagName: string;
  id = "";
  private _className = "";
  classList = new FakeClassList();
  textContent = "";
  hidden = false;
  parentNode: FakeEl | null = null;
  children: FakeEl[] = [];
  attrs = new Map<string, string>();

  constructor(tag: string) {
    super();
    this.tagName = tag.toUpperCase();
  }

  get className(): string {
    return this._className;
  }

  set className(val: string) {
    this._className = val;
    this.classList = new FakeClassList(val);
  }

  getAttribute(name: string): string | null {
    return this.attrs.get(name) ?? null;
  }

  setAttribute(name: string, value: string): void {
    this.attrs.set(name, value);
  }

  removeAttribute(name: string): void {
    this.attrs.delete(name);
  }

  hasAttribute(name: string): boolean {
    return this.attrs.has(name);
  }

  appendChild(child: FakeEl): FakeEl {
    child.remove();
    child.parentNode = this;
    this.children.push(child);
    return child;
  }

  remove(): void {
    if (!this.parentNode) return;
    const idx = this.parentNode.children.indexOf(this);
    if (idx >= 0) this.parentNode.children.splice(idx, 1);
    this.parentNode = null;
  }

  contains(other: unknown): boolean {
    if (other === this) return true;
    return this.children.some((c) => c.contains(other));
  }

  walk(): FakeEl[] {
    return this.children.flatMap((c) => [c, ...c.walk()]);
  }

  querySelectorAll(sel: string): FakeEl[] {
    if (sel === ".rws[data-ws]") {
      return this.walk().filter((el) => el.classList.contains("rws") && el.hasAttribute("data-ws"));
    }
    if (sel === ".rwt[data-g]") {
      return this.walk().filter((el) => el.classList.contains("rwt") && el.hasAttribute("data-g"));
    }
    throw new Error("unsupported selector: " + sel);
  }
}

class FakeDocument extends FakeTarget {
  documentElement = new FakeEl("html");
  private elementsById = new Map<string, FakeEl>();

  register(el: FakeEl): FakeEl {
    if (el.id) this.elementsById.set(el.id, el);
    return el;
  }

  getElementById(id: string): FakeEl | null {
    return this.elementsById.get(id) ?? this.documentElement.walk().find((el) => el.id === id) ?? null;
  }

  createElement(tag: string): FakeEl {
    return new FakeEl(tag);
  }

  createElementNS(_ns: string, tag: string): FakeEl {
    return new FakeEl(tag);
  }
}

function makeFile(name: string, type = ""): File {
  return { name, type } as unknown as File;
}

function makeFolderDt(files: File[]): DragTransferLike {
  return {
    types: ["Files"],
    items: files.map((file) => ({
      kind: "file",
      type: file.type,
      getAsFile: () => file,
    })),
    files,
    dropEffect: "none",
  };
}

const t: Translate = (key, ...args) => (args.length ? `${key}(${args.join(",")})` : key);

test("isEligibleFolderDrag enforces Files type, empty-MIME file item, and native suppression", () => {
  assert.equal(isEligibleFolderDrag(null, false), false);
  assert.equal(isEligibleFolderDrag({ types: ["text/plain"], items: [] }, false), false);
  assert.equal(isEligibleFolderDrag({ types: ["Files"], items: [] }, false), false);
  assert.equal(
    isEligibleFolderDrag(
      {
        types: ["Files"],
        items: [
          { kind: "file", type: "image/png" },
          { kind: "file", type: "text/plain" },
        ],
      },
      false,
    ),
    false,
  );
  assert.equal(
    isEligibleFolderDrag(
      {
        types: ["Files"],
        items: [
          { kind: "file", type: "image/png" },
          { kind: "file", type: "" },
        ],
      },
      false,
    ),
    true,
  );
  assert.equal(
    isEligibleFolderDrag(
      {
        types: ["Files"],
        items: [{ kind: "file", type: "" }],
      },
      true,
    ),
    false,
  );
});

test("collectDropPaths resolves paths via pathFor, skips empties/errors, and caps at 100", () => {
  const files = [makeFile("a"), makeFile("empty"), makeFile("throws"), makeFile("b")];
  const map = new Map<string, string>([
    ["a", "C:\\Work\\Alpha"],
    ["empty", ""],
    ["b", "C:\\Work\\Beta"],
  ]);
  const res = collectDropPaths(makeFolderDt(files), (f) => {
    if (f.name === "throws") throw new Error("boom");
    return map.get(f.name) ?? "";
  });
  assert.deepEqual(res, { paths: ["C:\\Work\\Alpha", "C:\\Work\\Beta"], skipped: 0 });

  // Fallback to dt.files when dt.items yields none.
  const fallback = collectDropPaths(
    { types: ["Files"], items: [], files: [makeFile("a")] },
    (f) => map.get(f.name) ?? "",
  );
  assert.deepEqual(fallback, { paths: ["C:\\Work\\Alpha"], skipped: 0 });

  // Cap at MAX_DROP_PATHS (100) and count skipped valid paths accurately.
  const many: File[] = [];
  for (let i = 0; i < MAX_DROP_PATHS + 17; i++) {
    many.push(makeFile(`dir-${i}`));
  }
  const capped = collectDropPaths(makeFolderDt(many), (f) => `/tmp/${f.name}`);
  assert.equal(capped.paths.length, MAX_DROP_PATHS);
  assert.equal(capped.paths[0], "/tmp/dir-0");
  assert.equal(capped.paths[MAX_DROP_PATHS - 1], `/tmp/dir-${MAX_DROP_PATHS - 1}`);
  assert.equal(capped.skipped, 17);
});

test("normalizeRailPath and matchRailPath prefer exact match and fall back to case/separator match", () => {
  assert.equal(normalizeRailPath("C:\\Repo\\WT\\"), "c:/repo/wt");
  assert.equal(normalizeRailPath("c:/repo/wt///"), "c:/repo/wt");
  assert.equal(normalizeRailPath("C:\\"), "c:/");
  assert.equal(normalizeRailPath("/"), "/");
  assert.equal(matchRailPath("C:\\Repo", "C:\\Repo"), "exact");
  assert.equal(matchRailPath("c:/repo/", "C:\\Repo"), "normalized");
  assert.equal(matchRailPath("/a/b", "/a/c"), null);
});

test("pending reveal prefers exact over normalized, waits for admitted worktree across swaps, and expires after 15s", () => {
  const clock = new FakeClock();
  const ctrl = createPendingRevealController({ clock });
  const revealed: FakeEl[] = [];
  const revealRow = (el: Element): void => {
    revealed.push(el as unknown as FakeEl);
  };

  // Exact match beats normalized match even when normalized appears first.
  const rail1 = new FakeEl("div");
  const wsNorm = new FakeEl("section");
  wsNorm.className = "rws";
  wsNorm.setAttribute("data-ws", "c:/repo/");
  const wsExact = new FakeEl("section");
  wsExact.className = "rws";
  wsExact.setAttribute("data-ws", "C:\\Repo");
  rail1.appendChild(wsNorm);
  rail1.appendChild(wsExact);

  ctrl.set({ root: "C:\\Repo", worktree: "" });
  assert.equal(ctrl.tryReveal(rail1 as unknown as ParentNode, revealRow), true);
  assert.equal(revealed[0], wsExact);
  assert.equal(ctrl.current(), null);

  // Linked worktree reveal ignores pending/rejected rows and survives intermediate swaps.
  revealed.length = 0;
  ctrl.set({ root: "C:\\Repo", worktree: "C:\\Repo-WT" });

  const railBefore = new FakeEl("div");
  const ws1 = new FakeEl("section");
  ws1.className = "rws";
  ws1.setAttribute("data-ws", "c:/repo");
  const pendingWt = new FakeEl("div");
  pendingWt.className = "rwt d-pend";
  pendingWt.setAttribute("data-g", "C:\\Repo-WT");
  pendingWt.setAttribute("data-admission", "pending");
  ws1.appendChild(pendingWt);
  railBefore.appendChild(ws1);

  assert.equal(ctrl.tryReveal(railBefore as unknown as ParentNode, revealRow), false);
  assert.equal(revealed.length, 0);
  assert.notEqual(ctrl.current(), null);

  // Next SSE swap lands with admitted worktree (normalized path match).
  clock.advance(4_000);
  const railAfter = new FakeEl("div");
  const ws2 = new FakeEl("section");
  ws2.className = "rws";
  ws2.setAttribute("data-ws", "c:/repo");
  const admittedWt = new FakeEl("div");
  admittedWt.className = "rwt";
  admittedWt.setAttribute("data-g", "c:/repo-wt/");
  ws2.appendChild(admittedWt);
  railAfter.appendChild(ws2);

  assert.equal(ctrl.tryReveal(railAfter as unknown as ParentNode, revealRow), true);
  assert.equal(revealed[0], admittedWt);
  assert.equal(ctrl.current(), null);

  // Timeout after 15s clears pending cleanly.
  revealed.length = 0;
  ctrl.set({ root: "C:\\Missing", worktree: "" });
  clock.advance(REVEAL_TIMEOUT_MS - 1);
  assert.notEqual(ctrl.current(), null);
  clock.advance(1);
  assert.equal(ctrl.current(), null);
  assert.equal(ctrl.tryReveal(railAfter as unknown as ParentNode, revealRow), false);
  assert.equal(clock.pendingCount(), 0);
});

test("createFrameDragState expires active after 1s, refreshes on updates, and suppresses native up to 30s", () => {
  const clock = new FakeClock();
  let changes = 0;
  const state = createFrameDragState({
    clock,
    onChange: () => {
      changes++;
    },
  });

  state.onFrameDrag(true, false);
  assert.equal(state.isActive(), true);
  assert.equal(state.isNative(), false);
  assert.equal(changes, 1);

  // Refresh before 1s extends active window.
  clock.advance(700);
  state.onFrameDrag(true, false);
  clock.advance(700);
  assert.equal(state.isActive(), true);
  clock.advance(300);
  assert.equal(state.isActive(), false);
  assert.equal(changes, 2);

  // Native suppresses active and expires after 30s if frame never reports end.
  state.onFrameDrag(true, true);
  assert.equal(state.isNative(), true);
  assert.equal(state.isActive(), false);
  clock.advance(FRAME_NATIVE_TTL_MS - 1);
  assert.equal(state.isNative(), true);
  clock.advance(1);
  assert.equal(state.isNative(), false);

  // Reset clears both immediately.
  state.onFrameDrag(true, false);
  state.onFrameDrag(false, true);
  state.onFrameReset();
  assert.equal(state.isActive(), false);
  assert.equal(state.isNative(), false);
  assert.equal(clock.pendingCount(), 0);
});

test("buildDropToast uses server summary, skipped line, noteworthy items, and ok status", () => {
  const reply: WorkspaceDropReply = {
    summary: "Added: 1 · Already present: 0 · Refused: 1",
    items: [
      {
        path: "C:\\Work\\Repo",
        ok: true,
        result: "added",
        root: "C:\\Work\\Repo",
        repo: true,
        worktree: "C:\\Work\\Repo-wt",
        admitted: true,
        pooled: false,
        refusal: "",
        message: "Worktree approved and ready in the session rail.",
      },
      {
        path: "C:\\Work\\Repo\\.git",
        ok: false,
        result: "",
        root: "",
        repo: false,
        worktree: "",
        admitted: false,
        pooled: false,
        refusal: "gitdir",
        message: "This is inside .git. Drop the repository folder instead.",
      },
      {
        path: "C:\\Work\\Repo\\node_modules",
        ok: false,
        result: "",
        root: "",
        repo: false,
        worktree: "",
        admitted: false,
        pooled: false,
        refusal: "ignored",
        message: "This folder is ignored by Git. Drop the repository folder instead.",
      },
    ],
  };
  const toast = buildDropToast(reply, 3, t);
  assert.equal(toast.ok, false);
  assert.deepEqual(toast.lines, [
    "Added: 1 · Already present: 0 · Refused: 1",
    "js.rail.drop.skipped(3)",
    "Repo: Worktree approved and ready in the session rail.",
    "This is inside .git. Drop the repository folder instead.",
    "node_modules: This folder is ignored by Git. Drop the repository folder instead.",
  ]);

  const clean = buildDropToast(
    {
      summary: "Added: 1 · Already present: 0 · Refused: 0",
      items: [
        {
          path: "/tmp/plain",
          ok: true,
          result: "added",
          root: "/tmp/plain",
          repo: false,
          worktree: "",
          admitted: false,
          pooled: false,
          refusal: "",
          message: "Added plain",
        },
      ],
    },
    0,
    t,
  );
  assert.equal(clean.ok, true);
  assert.deepEqual(clean.lines, ["Added: 1 · Already present: 0 · Refused: 0"]);
});

test("forwarder mode posts throttled drag state and immediate native changes without checking caps", () => {
  const clock = new FakeClock();
  const doc = new FakeDocument();
  const winTarget = new FakeTarget();
  const posted: Array<{ active: boolean; native: boolean }> = [];
  let nativeCb: ((active: boolean) => void) | null = null;
  let nativePaths: string[] | null = null;

  const host: RailDropHostFramed = {
    framed: true,
    postFrameDrag(active, native) {
      posted.push({ active, native });
    },
  };

  const win = Object.assign(winTarget, {
    WsRailDropHost: host,
    WsFilesDnd: {
      nativePaths: () => nativePaths,
      onNativeChange: (fn: (active: boolean) => void) => {
        nativeCb = fn;
        return () => {
          nativeCb = null;
        };
      },
    },
  }) as unknown as Window;

  const destroy = mount(doc as unknown as Document, win, { clock });

  const folderDt = makeFolderDt([makeFile("proj")]);
  const enterRes = doc.dispatch("dragenter", { dataTransfer: folderDt });
  assert.equal(enterRes.defaultPrevented, false);
  assert.deepEqual(posted, [{ active: true, native: false }]);

  // Throttled dragover skips posting within 250ms and refreshes after 250ms.
  clock.advance(100);
  doc.dispatch("dragover", { dataTransfer: folderDt });
  assert.equal(posted.length, 1);
  clock.advance(FRAME_DRAGOVER_THROTTLE_MS);
  doc.dispatch("dragover", { dataTransfer: folderDt });
  assert.equal(posted.length, 2);

  // Leaving document clears active immediately.
  doc.dispatch("dragleave", { relatedTarget: null });
  assert.deepEqual(posted[2], { active: false, native: false });

  // Native explorer drag start/end posts immediately even when active is false.
  nativePaths = ["/tmp/x"];
  nativeCb!(true);
  assert.deepEqual(posted[3], { active: false, native: true });
  nativePaths = null;
  nativeCb!(false);
  assert.deepEqual(posted[4], { active: false, native: false });

  destroy();
  assert.equal(nativeCb, null);
});

test("host mode gates activation, opens drawer/IDE rail, handles drop + reveal, and respects native suppression", async () => {
  const clock = new FakeClock();

  // Missing capability gate -> does not mount overlay.
  const gatedDoc = new FakeDocument();
  gatedDoc.documentElement.setAttribute("data-sysopen", "1");
  const gatedRail = gatedDoc.register(Object.assign(new FakeEl("aside"), { id: "rail" }));
  gatedDoc.documentElement.appendChild(gatedRail);
  const gatedWin = Object.assign(new FakeTarget(), {
    WsRailDropHost: {
      framed: false,
      openDrawer() {},
      isWide: () => true,
      isIdeCollapsed: () => false,
      expandIdeRail() {},
      showToast() {},
      onAfterSwap() {},
      revealRow() {},
    } satisfies RailDropHostUnframed,
    WsDesktopCaps: { has: () => false },
    werkschaftFolderDrop: { pathFor: () => "/x" },
  }) as unknown as Window;
  mount(gatedDoc as unknown as Document, gatedWin, { clock })();
  assert.equal(gatedDoc.getElementById(OVERLAY_ID), null);

  // Full host mode setup.
  const doc = new FakeDocument();
  doc.documentElement.setAttribute("data-sysopen", "1");
  const rail = doc.register(Object.assign(new FakeEl("aside"), { id: "rail" }));
  const railRegion = doc.register(Object.assign(new FakeEl("div"), { id: "r-rail" }));
  const railBtn = doc.register(Object.assign(new FakeEl("a"), { id: "railbtn" }));
  rail.appendChild(railRegion);
  doc.documentElement.appendChild(rail);
  doc.documentElement.appendChild(railBtn);

  let wide = false;
  let ideCollapsed = false;
  let openedDrawer = 0;
  let expandedIde = 0;
  let afterSwap: ((r: Element) => void) | null = null;
  const toasts: Array<{ lines: string[]; ok: boolean }> = [];
  const revealed: FakeEl[] = [];
  const fetches: Array<{ url: string; body: string }> = [];

  const host: RailDropHostUnframed = {
    framed: false,
    openDrawer() {
      openedDrawer++;
    },
    isWide: () => wide,
    isIdeCollapsed: () => ideCollapsed,
    expandIdeRail() {
      expandedIde++;
      ideCollapsed = false;
    },
    showToast(lines, ok) {
      toasts.push({ lines, ok });
    },
    onAfterSwap(fn) {
      afterSwap = fn;
    },
    revealRow(el) {
      revealed.push(el as unknown as FakeEl);
    },
  };

  let nativePaths: string[] | null = null;
  let nativeCb: ((active: boolean) => void) | null = null;
  const win = Object.assign(new FakeTarget(), {
    WsRailDropHost: host,
    WsDesktopCaps: { has: (f: string) => f === "folder-drop.v1" },
    werkschaftFolderDrop: { pathFor: (f: File) => `/work/${f.name}` },
    WsFilesDnd: {
      nativePaths: () => nativePaths,
      onNativeChange: (fn: (active: boolean) => void) => {
        nativeCb = fn;
        return () => {
          nativeCb = null;
        };
      },
    },
  }) as unknown as Window;

  const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    fetches.push({ url: String(input), body: String(init?.body ?? "") });
    const reply: WorkspaceDropReply = {
      summary: "Added: 1 · Already present: 0 · Refused: 0",
      items: [
        {
          path: "/work/wt1",
          ok: true,
          result: "added",
          root: "/work/repo",
          repo: true,
          worktree: "/work/wt1",
          admitted: true,
          pooled: false,
          refusal: "",
          message: "Worktree approved.",
        },
      ],
      reveal: { root: "/work/repo", worktree: "/work/wt1" },
    };
    return {
      ok: true,
      status: 200,
      text: async () => JSON.stringify(reply),
    } as unknown as Response;
  }) as typeof globalThis.fetch;

  const destroy = mount(doc as unknown as Document, win, { clock, fetch: fakeFetch, t });

  const overlay = doc.getElementById(OVERLAY_ID);
  assert.ok(overlay, "overlay must mount on #rail");
  assert.equal(overlay.parentNode, rail, "overlay must be a direct sibling on #rail, outside #r-rail");
  assert.equal(overlay.hidden, true);
  assert.equal(overlay.walk().find((el) => el.className === "rail-drop-label")?.textContent, "js.rail.drop.here");

  const folderDt = makeFolderDt([makeFile("wt1")]);
  const imgDt = makeFolderDt([makeFile("pic.png", "image/png")]);

  // Image-only drag never shows overlay.
  doc.dispatch("dragenter", { dataTransfer: imgDt });
  assert.equal(overlay.hidden, true);

  // Eligible drag on document shows overlay without calling preventDefault on document.
  const docOver = doc.dispatch("dragover", { dataTransfer: folderDt });
  assert.equal(docOver.defaultPrevented, false);
  assert.equal(overlay.hidden, false);

  // Narrow #railbtn opens drawer.
  const btnRes1 = railBtn.dispatch("dragenter", { dataTransfer: folderDt });
  assert.equal(btnRes1.defaultPrevented, true);
  assert.equal(openedDrawer, 1);

  // Wide collapsed #railbtn expands IDE rail once and never collapses when expanded.
  wide = true;
  ideCollapsed = true;
  railBtn.dispatch("dragover", { dataTransfer: folderDt });
  assert.equal(expandedIde, 1);
  railBtn.dispatch("dragover", { dataTransfer: folderDt });
  assert.equal(expandedIde, 1);

  // Forwarded native drag suppresses overlay and blocks drops.
  win.WsRailFolderDrop!.onFrameDrag(false, true);
  assert.equal(overlay.hidden, true);
  rail.dispatch("drop", { dataTransfer: folderDt });
  assert.equal(fetches.length, 0);

  // Clear forwarded native drag, then drop on #rail.
  win.WsRailFolderDrop!.onFrameReset();
  const railOver = rail.dispatch("dragover", { dataTransfer: folderDt });
  assert.equal(railOver.defaultPrevented, true);
  assert.equal(overlay.getAttribute("data-over"), "1");

  const dropRes = rail.dispatch("drop", { dataTransfer: folderDt });
  assert.equal(dropRes.defaultPrevented, true);
  assert.equal(dropRes.propagationStopped, true);
  assert.equal(overlay.hidden, true);

  // Wait for async fetch resolution.
  await Promise.resolve();
  await Promise.resolve();
  assert.equal(fetches.length, 1);
  assert.equal(fetches[0]!.url, DROP_ENDPOINT);
  assert.deepEqual(JSON.parse(fetches[0]!.body), { paths: ["/work/wt1"] });
  assert.equal(toasts.length, 1);
  assert.equal(toasts[0]!.ok, true);
  assert.deepEqual(toasts[0]!.lines, [
    "Added: 1 · Already present: 0 · Refused: 0",
    "Worktree approved.",
  ]);

  // Simulate SSE rail swap delivering the admitted worktree row.
  const wsEl = new FakeEl("section");
  wsEl.className = "rws";
  wsEl.setAttribute("data-ws", "/work/repo");
  const wtEl = new FakeEl("div");
  wtEl.className = "rwt";
  wtEl.setAttribute("data-g", "/work/wt1");
  wsEl.appendChild(wtEl);
  railRegion.appendChild(wsEl);
  afterSwap!(railRegion as unknown as Element);
  assert.equal(revealed.length, 1);
  assert.equal(revealed[0], wtEl);

  // Forwarded frame active shows overlay and expires after 1s.
  win.WsRailFolderDrop!.onFrameDrag(true, false);
  assert.equal(overlay.hidden, false);
  clock.advance(FRAME_ACTIVE_TTL_MS);
  assert.equal(overlay.hidden, true);

  // Local native change hides active overlay immediately.
  doc.dispatch("dragenter", { dataTransfer: folderDt });
  assert.equal(overlay.hidden, false);
  nativePaths = ["/local/file"];
  nativeCb!(true);
  assert.equal(overlay.hidden, true);

  destroy();
  assert.equal(win.WsRailFolderDrop, undefined);
  assert.equal(doc.getElementById(OVERLAY_ID), null);
});
