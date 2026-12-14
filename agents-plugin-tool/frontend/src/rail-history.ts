import {
  RAIL_HISTORY_DOM as dom, RAIL_HISTORY_LEDGER_PREFIX as prefix,
  RAIL_HISTORY_LEDGER_SURFACE as surface, railHistoryPageURL, railHistorySinceURL,
  type RailHistoryPage, type RailHistoryRow, type RailHistorySince,
} from "./lib/rail-history-contract.ts";
import { RailHistoryModel, type Gap, type Segment } from "./lib/rail-history-model.ts";
import { residencyLedgerFor, type ResidencyLeaseHandle } from "./lib/residency-ledger.ts";
import { layoutSchedulerFor } from "./lib/layout-scheduler.ts";

declare global {
  interface Window {
    wsFmtTimes(root: Element): void;
    wsUntrackTimes(root: Element): void;
    WsRailHistory?: {
      stats(): { segments: number; residentRows: number; fetches: number; domMutations: number };
    };
  }
}

type Request = { mode: "page"; gap?: Gap } | { mode: "since" };
type Slot = Segment | Gap;
const toggleSelector = `[${dom.toggleAttr}]`;
const hotSelector = ".rs[data-rid]";

export function mount(rail: HTMLElement, panel: HTMLElement): void {
  const hotRegion = rail.querySelector<HTMLElement>("#r-rail")!;
  const signal = document.getElementById(dom.seqRegionId)!;
  const list = panel.querySelector<HTMLElement>(`[${dom.listAttr}]`)!;
  const more = panel.querySelector<HTMLButtonElement>(`[${dom.moreAttr}]`)!;
  const close = panel.querySelector<HTMLButtonElement>(`[${dom.closeAttr}]`)!;
  const status = panel.querySelector<HTMLElement>(`[${dom.statusAttr}]`)!;
  const strings = panel.dataset;
  const moreLabel = more.textContent;
  const ledger = residencyLedgerFor(window)!;
  const scheduler = layoutSchedulerFor(window)!;
  const model = new RailHistoryModel();
  const hot = new Set<string>();
  const elements = new Map<Slot, HTMLElement>();
  const rows = new Map<string, HTMLElement>();
  const visible = new Set<Segment>();
  const segments = new Map<Element, Segment>();
  const gaps = new Map<Element, Gap>();
  let selected = "";
  let pinned: ResidencyLeaseHandle | undefined;
  let focused: ResidencyLeaseHandle | undefined;
  let fetches = 0, domMutations = 0;
  let running: AbortController | undefined;
  let retry: Request | undefined;
  let indexing = false;
  let active = false;

  window.WsRailHistory = {
    stats: () => ({ segments: segments.size, residentRows: model.byId.size, fetches, domMutations }),
  };

  const viewport = new IntersectionObserver(entries => {
    for (const entry of entries) {
      const segment = segments.get(entry.target);
      if (!segment) continue;
      if (entry.isIntersecting) visible.add(segment);
      else visible.delete(segment);
    }
  }, { root: list });

  function focusedId(): string {
    return document.activeElement?.closest(`.${dom.rowClass}`)?.getAttribute(dom.rowIdAttr) ?? "";
  }

  function reading() {
    return { selected, focused: focusedId(), anchor: visible.values().next().value };
  }

  function lease(handle: ResidencyLeaseHandle | undefined, id: string, reason: "pinned" | "focus-ime") {
    const segment = active && model.byId.get(id);
    const owner = segment && prefix + segment.number;
    if (!owner) {
      handle?.release();
      return;
    }
    const nodes = ledger.surfaceItemNodes(surface, owner);
    if (handle?.owner === owner && handle.active()) return handle.update({ nodes, meta: { id } });
    handle?.release();
    return ledger.acquireLease({ owner, surface, reason, nodes, meta: { id } });
  }

  function selection(): void {
    const id = /^\/s\/([^/]+)$/.exec(location.pathname)?.[1] ?? "";
    if (selected !== id) {
      const old = rows.get(selected);
      old?.classList.remove("cur");
      old?.querySelector("a")?.removeAttribute("aria-current");
      selected = id;
    }
    const current = rows.get(id);
    if (current && !current.classList.contains("cur")) {
      current.classList.add("cur");
      current.querySelector("a")?.setAttribute("aria-current", "page");
    }
    pinned = lease(pinned, selected, "pinned");
    focused = lease(focused, focusedId(), "focus-ime");
  }

  function account(segment: Segment): void {
    const el = elements.get(segment);
    if (el && active) ledger.setSurfaceItemNodes(surface, prefix + segment.number, ledger.countDomNodes(el));
  }

  function parse(row: RailHistoryRow): HTMLElement {
    const template = document.createElement("template");
    template.innerHTML = row.html!;
    const el = template.content.firstElementChild as HTMLElement;
    rows.set(row.id, el);
    domMutations++;
    return el;
  }

  function removeRow(id: string, dirty: Set<Segment>): void {
    const el = rows.get(id);
    if (!el) return;
    const parent = el.parentElement!;
    window.wsUntrackTimes(el);
    el.remove();
    rows.delete(id);
    const segment = segments.get(parent);
    if (segment) dirty.add(segment);
  }

  // Reconcile only page wrappers and gaps. Rows of surviving pages are never
  // visited here. A page is assembled off-document and attached in one write.
  function reconcile(incoming?: Segment, payload: readonly RailHistoryRow[] = []): void {
    const keep = new Set(model.slots);
    for (const [slot, el] of elements) {
      if (keep.has(slot)) continue;
      if ("rows" in slot) {
        viewport.unobserve(el);
        visible.delete(slot);
        segments.delete(el);
        window.wsUntrackTimes(el);
        for (const item of slot.rows) rows.delete(item.id);
        ledger.deleteSurfaceItemNodes(surface, prefix + slot.number);
      } else {
        gaps.delete(el);
      }
      elements.delete(slot);
      el.remove();
    }
    let before: HTMLElement | null = null;
    for (let i = model.slots.length - 1; i >= 0; --i) {
      const slot = model.slots[i]!;
      let el = elements.get(slot);
      if (!el) {
        el = document.createElement("div");
        elements.set(slot, el);
        if ("rows" in slot) {
          el.className = "rhist-seg";
          el.dataset.seg = String(slot.number);
          el.setAttribute("role", "presentation");
          segments.set(el, slot);
          if (slot === incoming) {
            const byId = new Map(payload.map(row => [row.id, row]));
            for (const item of slot.rows) el.append(parse(byId.get(item.id)!));
          }
          window.wsFmtTimes(el);
          account(slot);
          viewport.observe(el);
        } else {
          el.className = "rhist-gap";
          el.dataset.cursor = slot.cursor;
          el.setAttribute("role", "listitem");
          const reload = document.createElement("button");
          reload.type = "button";
          reload.textContent = strings.strEarlier!;
          el.append(reload);
          gaps.set(el, slot);
        }
        list.insertBefore(el, before);
      }
      before = el;
    }
  }

  function applySince(data: RailHistorySince): boolean {
    const { removed, inserted, paused } = model.since(data.rows, hot, reading());
    const focus = focusedId();
    const dirty = new Set<Segment>();
    for (const id of removed) removeRow(id, dirty);
    reconcile();
    const additions = new Map<string, RailHistoryRow>();
    for (const { segment, row } of inserted) {
      if (model.byId.get(row.id) !== segment) continue;
      additions.set(row.id, row);
      dirty.add(segment);
    }
    // An insertion's successor may itself move or be promoted in this batch.
    // Use final neighbors on the affected pages, leaving surviving DOM intact.
    for (const segment of dirty) {
      const parent = elements.get(segment);
      if (!parent || !additions.size) continue;
      let before: HTMLElement | null = null;
      for (let i = segment.rows.length - 1; i >= 0; --i) {
        const id = segment.rows[i]!.id;
        const row = additions.get(id);
        if (row) {
          const el = parse(row);
          parent.insertBefore(el, before);
          window.wsFmtTimes(el);
        }
        before = rows.get(id)!;
      }
    }
    dirty.forEach(account);
    if (focus && removed.includes(focus)) rows.get(focus)?.querySelector("a")?.focus({ preventScroll: true });
    selection();
    if (!paused && (model.seq === undefined || data.seq > model.seq)) model.seq = data.seq;
    return paused;
  }

  function showState(): void {
    const busy = !!running;
    list.setAttribute("aria-busy", String(busy));
    more.setAttribute("aria-disabled", String(busy));
    const exhausted = model.exhausted && !retry && !busy;
    if (exhausted && document.activeElement === more) {
      status.tabIndex = -1;
      status.focus({ preventScroll: true });
    }
    more.hidden = exhausted;
    more.textContent = retry ? strings.strRetry! : moreLabel;
    status.textContent = busy ? strings.strLoading! : indexing ? strings.strIndexing! :
      retry ? strings.strFailed! : model.exhausted ? strings.strExhausted! : "";
  }

  function sequence(): number {
    return Number(signal.firstElementChild?.getAttribute(dom.archiveSeqAttr) ?? 0);
  }

  function catchUp(): void {
    if (active && !running && !retry && model.seq !== undefined && sequence() > model.seq) {
      void load({ mode: "since" });
    }
  }

  // One serialized fetch stream prevents a late page response from reinstating
  // a promotion. The sequence region itself holds the coalesced trailing value.
  async function load(request: Request): Promise<void> {
    if (!active || running) return;
    const controller = new AbortController();
    running = controller;
    retry = undefined;
    indexing = false;
    showState();
    let restarted = false;
    let suppressCatchUp = false;
    try {
      while (active) {
        const gap = request.mode === "page" ? request.gap : undefined;
        const url = request.mode === "since" ? railHistorySinceURL(model.seq!) :
          railHistoryPageURL(gap?.cursor ?? model.next);
        fetches++;
        const response = await fetch(url, { signal: controller.signal, credentials: "same-origin" });
        if (controller.signal.aborted) return;
        if (response.status === 400 && !restarted) {
          model.restart();
          reconcile();
          selection();
          request = { mode: "page" };
          restarted = true;
          continue;
        }
        if (!response.ok) throw new Error(String(response.status));
        const data: RailHistoryPage | RailHistorySince = await response.json();
        if (controller.signal.aborted) return;
        if (data.state === "indexing") {
          model.restart();
          reconcile();
          selection();
          indexing = true;
          retry = { mode: "page" };
          break;
        }
        if ("more" in data) {
          if (data.more && data.seq <= model.seq!) throw new Error("Stalled history cursor");
          const prevSeq = model.seq;
          if (applySince(data)) {
            retry = request;
            break;
          }
          if (data.more) continue;
          if (prevSeq !== undefined && data.seq <= prevSeq) suppressCatchUp = true;
        } else {
          const restoreFocus = gap && elements.get(gap)?.contains(document.activeElement);
          const segment = model.page(data, hot, reading(), gap);
          reconcile(segment, data.rows);
          selection();
          if (restoreFocus) (segment && elements.get(segment)?.querySelector("a") || close).focus({ preventScroll: true });
        }
        break;
      }
    } catch {
      if (!controller.signal.aborted) retry = request;
    } finally {
      if (running === controller) {
        running = undefined;
        showState();
        if (!suppressCatchUp) catchUp();
      }
    }
  }

  function syncHeader(): void {
    hotRegion.querySelector(toggleSelector)?.setAttribute("aria-expanded", String(!panel.hidden));
    const hotList = hotRegion.querySelector<HTMLElement>("#rlist");
    if (hotList) hotList.inert = !panel.hidden;
  }

  const seqObserver = new MutationObserver(() => {
    scheduler.writePhase(catchUp, { owner: prefix, key: "sequence" });
  });

  const overlaps = new Set<string>();

  function removeOverlaps(): void {
    const dirty = new Set<Segment>();
    for (const id of overlaps) {
      if (hot.has(id) && rows.get(id)?.getAttribute(dom.rowLocationAttr) !== "conflict" && model.remove(id)) removeRow(id, dirty);
    }
    overlaps.clear();
    if (dirty.size) {
      reconcile();
      dirty.forEach(account);
      selection();
    }
  }

  function indexHot(root: Node, added: boolean): void {
    if (!(root instanceof Element)) return;
    const visit = (row: Element) => {
      const id = row.getAttribute(dom.rowIdAttr)!;
      if (added) {
        hot.add(id);
        if (model.byId.has(id) && rows.get(id)?.getAttribute(dom.rowLocationAttr) !== "conflict") overlaps.add(id);
      } else hot.delete(id);
    };
    if (root.matches(hotSelector)) visit(root);
    root.querySelectorAll(hotSelector).forEach(visit);
  }

  // Track changed hot subtrees only while open. A full shell swap also replaces
  // the toggle and #rlist, but never the history panel or the delegated handler.
  const swaps = new MutationObserver(records => {
    let header = false;
    for (const record of records) {
      if (record.target === hotRegion) header = true;
      record.removedNodes.forEach(node => indexHot(node, false));
      record.addedNodes.forEach(node => indexHot(node, true));
    }
    if (overlaps.size) scheduler.writePhase(removeOverlaps, { owner: prefix, key: "hot" });
    if (header) scheduler.writePhase(syncHeader, { owner: prefix, key: "header" });
  });

  function resume(): void {
    if (active || panel.hidden || document.hidden) return;
    active = true;
    syncHeader();
    indexHot(hotRegion, true);
    removeOverlaps();
    swaps.observe(hotRegion, { childList: true, subtree: true });
    seqObserver.observe(signal, { childList: true });
    for (const [el, segment] of segments) {
      viewport.observe(el);
      window.wsFmtTimes(el);
      account(segment);
    }
    selection();
    if (model.seq === undefined) void load({ mode: "page" });
    else {
      showState();
      catchUp();
    }
  }

  function suspend(): void {
    if (!active) return;
    active = false;
    running?.abort();
    running = undefined;
    scheduler.cancelOwner(prefix);
    swaps.disconnect();
    seqObserver.disconnect();
    viewport.disconnect();
    visible.clear();
    hot.clear();
    overlaps.clear();
    pinned?.release();
    focused?.release();
    pinned = focused = undefined;
    window.wsUntrackTimes(list);
  }

  // The narrow rail can slide off screen without closing the panel itself.
  const visibility = new IntersectionObserver(entries => {
    if (entries.at(-1)?.isIntersecting) resume();
    else suspend();
  });

  function hide(): void {
    visibility.disconnect();
    panel.hidden = true;
    suspend();
    syncHeader();
    hotRegion.querySelector<HTMLButtonElement>(toggleSelector)?.focus({ preventScroll: true });
  }

  // Row anchors deliberately bubble through the existing rail draft handler
  // and shellNavigationClick, including the server's ?copy=archive selector.
  rail.addEventListener("click", event => {
    const target = event.target;
    if (!(target instanceof Element)) return;
    if (target.closest(toggleSelector)) {
      if (!panel.hidden) return hide();
      panel.hidden = false;
      visibility.observe(panel);
      resume();
      close.focus({ preventScroll: true });
    } else if (close.contains(target)) {
      hide();
    } else if (more.contains(target)) {
      if (!running) {
        more.focus({ preventScroll: true });
        void load(retry ?? { mode: "page" });
      }
    } else {
      const gap = target.closest(".rhist-gap");
      if (gap && target.closest("button")) void load({ mode: "page", gap: gaps.get(gap) });
    }
  });
  document.addEventListener("keydown", event => {
    if (active && event.key === "Escape" && !event.isComposing &&
        (event.target === document.body || (event.target instanceof Node && rail.contains(event.target)))) {
      event.preventDefault();
      event.stopPropagation();
      hide();
    }
  }, true);
  list.addEventListener("focusin", () => { focused = lease(focused, focusedId(), "focus-ime"); });
  list.addEventListener("focusout", () => {
    focused?.release();
    focused = undefined;
  });
  document.addEventListener("ws-shell-route", selection);
  window.addEventListener("popstate", selection);
  document.addEventListener("visibilitychange", () => document.hidden ? suspend() : resume());
  window.addEventListener("pagehide", suspend);
  window.addEventListener("pageshow", resume);
}

const rail = document.querySelector<HTMLElement>("aside#rail");
const panel = document.getElementById(dom.panelId);
if (rail && panel) mount(rail, panel);
