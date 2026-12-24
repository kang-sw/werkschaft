import {
  WARM_MAX_POLLS, button, computeAgentElapsedMs, contextRing, contextRingMetrics, dot, el,
  fitEndedRow, formatBytes, formatElapsed, gitLabel, modelLabel, nextWarmDelayMs,
  normalizeAgentStatus, parseOverviewAgentsPayload, queueLabel, shortRoleLabel, t, wsTn,
} from "./lib/overview-agents-model.ts";
import type {
  AgentStatus, OverviewAgentChild, OverviewAgentGit, OverviewAgentItem, OverviewAgentTurn,
  OverviewAgentsResponse, OverviewTopicAgents, Overlay,
} from "./lib/overview-agents-model.ts";
import {
  attachOverviewAgentsPopover, type OverviewAgentsPopoverRuntime,
} from "./lib/overview-agents-popover.ts";

export type {
  OverviewAgentsResponse, OverviewTopicAgents, OverviewAgentChild, OverviewAgentGit,
  OverviewAgentTurn, OverviewAgentItem, AgentStatus,
};
export {
  normalizeAgentStatus, formatElapsed, computeAgentElapsedMs, formatBytes, contextRingMetrics,
  shortRoleLabel, fitEndedRow, parseOverviewAgentsPayload,
};

export interface ControllerOptions {
  rid: string; getOverlay(): Overlay | null; isActive(): boolean;
  openSession(replyId: string): void; jumpToTopic(topic: string): void; canControl(): boolean;
  interruptAgent?(replyId: string): Promise<unknown>;
  closeAgent?(replyId: string, label: string, state: string, trigger: HTMLElement): void;
  toast?(msg: string, opts?: unknown): void;
}

export function createController(options: ControllerOptions) {
  let data: OverviewAgentsResponse = { owner: "", canControl: false, topics: {} };
  let entered = false, mode: "side" | "inline" = "inline", gutterWidth = 0;
  let pendingRefresh = false, urgentRefresh = false;
  let request: AbortController | null = null, generation = 0, etag = "", lastFetch = 0;
  let fetchTimer: ReturnType<typeof setTimeout> | undefined, ticker: ReturnType<typeof setInterval> | undefined;
  let warmTargetId = "", warmAttempt = 0, warmRequested = false, warmTimer: ReturnType<typeof setTimeout> | undefined;
  let resize: ResizeObserver | null = null, observed: HTMLElement | null = null;
  const signatures = new WeakMap<HTMLElement, string>();
  const itemsByID = new Map<string, OverviewAgentItem>();

  const rt: OverviewAgentsPopoverRuntime = {
    options, itemsByID,
    get data() { return data; },
    get entered() { return entered; },
    get mode() { return mode; },
    pop: null, opener: null, selection: null, popSignature: "",
    resetWarmState, ensureSelectedUsage, notifyChanged, elapsed, childStrip,
  };
  const popover = attachOverviewAgentsPopover(rt);

  function clearWarmTimer() {
    if (warmTimer) clearTimeout(warmTimer);
    warmTimer = undefined;
  }
  function resetWarmState() {
    warmTargetId = ""; warmAttempt = 0; warmRequested = false; clearWarmTimer();
  }
  function selectedColdId(): string {
    const id = rt.selection?.id;
    if (!id) return "";
    const item = itemsByID.get(id);
    return item && item.usage == null ? id : "";
  }
  function ensureSelectedUsage() {
    const coldId = selectedColdId();
    if (!coldId) { resetWarmState(); return; }
    if (coldId === warmTargetId) return;
    warmTargetId = coldId; warmAttempt = 0; warmRequested = false; clearWarmTimer();
    if (!entered || !options.isActive() || document.hidden) return;
    if (request) { pendingRefresh = true; urgentRefresh = true; return; }
    void fetchData();
  }

  function elapsed(item: OverviewAgentItem): HTMLElement {
    const node = el("span", "d-ov-elapsed", formatElapsed(computeAgentElapsedMs(item, Date.now())));
    node.dataset.ovElapsed = item.replyId; return node;
  }
  function wire(node: HTMLElement, topic: string, id?: string) {
    node.dataset.ovAgentTopic = topic;
    node.dataset.ovAgentKind = node.classList.contains("d-ov-ribbon") ? "ribbon" :
      node.classList.contains("d-ov-child-chip") ? (mode === "inline" ? "inline-active" : "child") :
      node.classList.contains("d-ov-echip") ? "echip" :
      node.classList.contains("d-ov-echip-more") ? "ended-more" : "ended-summary";
    if (id) node.dataset.ovAgentId = id;
    node.setAttribute("aria-haspopup", "dialog"); node.setAttribute("aria-expanded", "false");
    node.addEventListener("click", event => {
      event.stopPropagation();
      if (rt.selection?.topic === topic && rt.selection.id === id) { popover.closePopover(); return; }
      const inPopover = !!rt.pop?.contains(node);
      if (!inPopover) { rt.opener?.setAttribute("aria-expanded", "false"); rt.opener = node; }
      rt.selection = { topic, id, back: inPopover && !!rt.selection?.back }; rt.popSignature = ""; popover.renderPopover(true); ensureSelectedUsage();
    });
  }
  function ribbon(item: OverviewAgentItem, topic: string): HTMLButtonElement {
    const node = button("d-ov-ribbon"); wire(node, topic, item.replyId);
    node.dataset.tone = normalizeAgentStatus(item).tone;
    const identity = el("span", "d-ov-ribbon-line");
    identity.append(dot(item), el("span", "d-ov-role", shortRoleLabel(item)),
      el("span", "d-ov-name", item.label));
    if (modelLabel(item)) identity.append(el("span", "d-ov-model", modelLabel(item)));
    identity.append(elapsed(item)); node.append(identity);
    const workspace = el("span", "d-ov-ribbon-workspace");
    if (item.git) workspace.append(el("span", "d-ov-git", gitLabel(item.git)));
    if (item.rssBytes) workspace.append(el("span", "d-ov-rss", formatBytes(item.rssBytes)));
    if (workspace.childNodes.length) node.append(workspace);
    const activity = el("span", "d-ov-ribbon-line");
    activity.append(el("span", "d-ov-state", t(normalizeAgentStatus(item).labelKey)));
    if (item.tool) activity.append(el("span", "d-ov-tool", item.tool));
    activity.append(el("span", "d-ov-activity", item.activity || ""));
    const telemetry = el("span", "d-ov-telemetry");
    if (item.contextPct != null) telemetry.append(contextRing(item.contextPct));
    if (item.compactions) {
      const badge = el("span", "d-ov-compactions", t("js.overview.agents.compact_short", item.compactions));
      badge.title = t("js.hud.compactions", item.compactions); telemetry.append(badge);
    }
    if (queueLabel(item)) telemetry.append(el("span", "d-ov-queue", queueLabel(item)));
    activity.append(telemetry); node.append(activity); return node;
  }
  function childChip(child: OverviewAgentChild, topic: string): HTMLButtonElement {
    const item: OverviewAgentItem = child, node = button("d-ov-child-chip");
    wire(node, topic, child.replyId);
    node.append(dot(item), el("span", "d-ov-name", child.role || child.label));
    if (child.tool) node.append(el("span", "d-ov-tool", child.tool));
    return node;
  }
  function childStrip(children: OverviewAgentChild[], topic: string): HTMLElement {
    const strip = el("div", "d-ov-child-strip"); strip.setAttribute("aria-label", t("js.overview.agents.children_aria"));
    for (const child of children) strip.append(childChip(child, topic));
    return strip;
  }
  function endedLabel(items: OverviewAgentItem[]) {
    const failed = items.filter(item => item.status === "failed").length;
    return failed ? wsTn("js.overview.agents.ended_failed", items.length, failed) : wsTn("js.overview.agents.ended", items.length);
  }
  function endedStrip(items: OverviewAgentItem[], topic: string): HTMLElement {
    const strip = el("div", "d-ov-ended-strip"); strip.setAttribute("aria-label", t("js.overview.agents.ended_aria"));
    const summary = button("d-ov-ended-summary", endedLabel(items)); wire(summary, topic);
    if (items.some(item => item.status === "failed")) summary.dataset.failed = "true";
    const tray = el("div", "d-ov-ended-chips");
    for (const item of items) {
      const chip = button("d-ov-echip"); wire(chip, topic, item.replyId);
      chip.dataset.tone = normalizeAgentStatus(item).tone; chip.title = item.label;
      chip.append(dot(item), el("span", "d-ov-echip-role", shortRoleLabel(item)));
      const expand = el("span", "d-ov-echip-expand");
      expand.append(el("span", "d-ov-echip-metric",
        [item.status === "failed" ? t("js.hud.state.failed") : item.model,
          formatElapsed(computeAgentElapsedMs(item, Date.now()))].filter(Boolean).join(" · ")));
      chip.append(expand); tray.append(chip);
    }
    const more = button("d-ov-echip-more", t("js.overview.agents.ended_more", items.length));
    more.setAttribute("aria-label", t("js.overview.agents.ended_more_aria", items.length));
    wire(more, topic); tray.append(more); strip.append(summary, tray); return strip;
  }
  // Match nested interactive shells by identity; text/telemetry inside buttons
  // can change without restarting their hover transition or detaching focus.
  function updateShell(node: HTMLElement, fresh: HTMLElement) {
    if (node.tagName === "BUTTON") {
      node.replaceChildren(...Array.from(fresh.childNodes));
    } else {
      const key = (n: HTMLElement) => n.dataset.ovAgentId || n.className;
      const old = new Map(Array.from(node.children, n => [key(n as HTMLElement), n as HTMLElement]));
      let cursor = node.firstElementChild;
      for (const child of Array.from(fresh.children) as HTMLElement[]) {
        const retained = old.get(key(child));
        const next = retained || child;
        if (retained) { old.delete(key(child)); updateShell(retained, child); }
        if (next !== cursor) node.insertBefore(next, cursor);
        cursor = next.nextElementSibling;
      }
      for (const stale of old.values()) stale.remove();
    }
    node.dataset.tone = fresh.dataset.tone || "";
    if (fresh.dataset.failed) node.dataset.failed = fresh.dataset.failed; else delete node.dataset.failed;
    node.title = fresh.title;
    const label = fresh.getAttribute("aria-label");
    if (label !== null) node.setAttribute("aria-label", label);
  }
  function matchingButton(list: HTMLElement, meta: DOMStringMap): HTMLElement | null {
    const nodes = Array.from(list.querySelectorAll<HTMLElement>("button[data-ov-agent-topic]"));
    const topic = nodes.filter(n => n.dataset.ovAgentTopic === meta.ovAgentTopic);
    return topic.find(n => n.dataset.ovAgentId === meta.ovAgentId && n.dataset.ovAgentKind === meta.ovAgentKind)
      || topic.find(n => meta.ovAgentId && n.dataset.ovAgentId === meta.ovAgentId)
      || topic.find(n => n.dataset.ovAgentKind === "ended-summary") || null;
  }
  function reconcile(parent: HTMLElement, entries: { key: string; signature: string; build(): HTMLElement }[]) {
    const old = new Map(Array.from(parent.children).map(node => [(node as HTMLElement).dataset.ovAgentKey, node as HTMLElement]));
    let cursor = parent.firstElementChild;
    for (const entry of entries) {
      let node = old.get(entry.key); old.delete(entry.key);
      if (!node) { node = entry.build(); node.dataset.ovAgentKey = entry.key; signatures.set(node, entry.signature); }
      else if (signatures.get(node) !== entry.signature) {
        const fresh = entry.build();
        updateShell(node, fresh); signatures.set(node, entry.signature);
      }
      if (node !== cursor) parent.insertBefore(node, cursor);
      cursor = node.nextElementSibling;
    }
    for (const node of old.values()) node.remove();
  }
  function refreshRows() {
    const overlay = options.getOverlay(); if (!entered || !overlay) return;
    const prevActive = document.activeElement as HTMLElement | null;
    const focused = prevActive && prevActive.dataset.ovAgentTopic != null && overlay.list.contains(prevActive) && !rt.pop?.contains(prevActive)
      ? { ...prevActive.dataset } : null;
    itemsByID.clear();
    for (const group of Object.values(data.topics)) for (const item of [...group.active, ...group.ended]) {
      itemsByID.set(item.replyId, item);
      for (const child of item.children || []) if (!itemsByID.has(child.replyId)) itemsByID.set(child.replyId, child);
    }
    for (const row of overlay.rows.values()) {
      const topic = row.topic, group = topic != null ? data.topics[topic] : undefined;
      let inline = row.card.querySelector<HTMLElement>(".d-ov-card-agents");
      if (!inline && group && (group.active.length || group.ended.length)) {
        inline = el("div", "d-ov-card-agents");
        inline.addEventListener("click", event => event.stopPropagation()); row.card.append(inline);
      }
      row.gutter.setAttribute("aria-label", t("js.overview.agents.gutter_aria", topic || ""));
      if (!group || topic == null) { row.gutter.replaceChildren(); inline?.remove(); continue; }
      if (mode === "inline") {
        row.gutter.replaceChildren();
        if (inline) {
          inline.setAttribute("aria-label", wsTn("js.overview.agents.inline_active", group.active.length));
          reconcile(inline, [
            ...group.active.map(item => ({ key: item.replyId, signature: JSON.stringify(item),
              build: () => childChip(item, topic) })),
            ...(group.ended.length ? [{ key: "ended", signature: JSON.stringify(group.ended),
              build: () => { const btn = button("d-ov-ended-summary", endedLabel(group.ended)); wire(btn, topic); return btn; } }] : []),
          ]);
        }
      } else {
        inline?.remove();
        reconcile(row.gutter, [
          ...group.active.map(item => ({ key: item.replyId, signature: JSON.stringify(item),
            build: () => {
              const pack = el("div", "d-ov-ribbon-group"); pack.append(ribbon(item, topic));
              if (item.children?.length) pack.append(childStrip(item.children, topic)); return pack;
            } })),
          ...(group.ended.length ? [{ key: "ended", signature: JSON.stringify(group.ended),
            build: () => endedStrip(group.ended, topic) }] : []),
        ]);
      }
    }
    if (rt.opener && !rt.opener.isConnected) rt.opener = matchingButton(overlay.list, rt.opener.dataset);
    if (focused && document.activeElement !== prevActive) matchingButton(overlay.list, focused)?.focus({ preventScroll: true });
    popover.syncExpanded(); popover.renderPopover(); popover.scheduleFit();
  }
  function tick() {
    if (!entered || !options.isActive() || document.hidden) return;
    const overlay = options.getOverlay();
    const nodes = [...(overlay ? overlay.list.querySelectorAll<HTMLElement>("[data-ov-elapsed]") : []),
      ...(rt.pop ? rt.pop.querySelectorAll<HTMLElement>("[data-ov-elapsed]") : [])];
    const now = Date.now();
    for (const node of nodes) {
      const item = itemsByID.get(node.dataset.ovElapsed || "");
      if (item) {
        const value = formatElapsed(computeAgentElapsedMs(item, now));
        if (node.textContent !== value) node.textContent = value;
      }
    }
  }
  function syncTicker() {
    if (ticker) clearInterval(ticker); ticker = undefined;
    if (entered && !document.hidden) { tick(); ticker = setInterval(tick, 1000); }
  }
  function outside(event: MouseEvent) {
    if (!rt.pop || !(event.target instanceof Node)) return;
    if (rt.pop.contains(event.target) || rt.opener?.contains(event.target)) return;
    popover.closePopover(false);
  }
  function popKey(event: KeyboardEvent) {
    if (event.key === "Escape" && rt.pop) { event.preventDefault(); event.stopImmediatePropagation(); popover.closePopover(); }
  }
  async function fetchData() {
    if (fetchTimer) { clearTimeout(fetchTimer); fetchTimer = undefined; }
    clearWarmTimer();
    if (!entered || !options.isActive() || document.hidden) return;
    if (request) { pendingRefresh = true; return; }
    pendingRefresh = false; urgentRefresh = false;
    const coldId = selectedColdId();
    if (coldId && coldId !== warmTargetId) { warmTargetId = coldId; warmAttempt = 0; warmRequested = false; }
    const requestedWarmId = coldId && !warmRequested ? coldId : "";
    const controller = new AbortController(); request = controller;
    const token = ++generation; lastFetch = Date.now();
    let canRetryWarm = false;
    try {
      const url = "/s/" + encodeURIComponent(options.rid) + "/board/overview-agents"
        + (requestedWarmId ? "?selected=" + encodeURIComponent(requestedWarmId) : "");
      const response = await fetch(url, {
        credentials: "same-origin", cache: "no-cache", signal: controller.signal,
        headers: etag ? { "If-None-Match": etag } : {},
      });
      if (token !== generation || !entered) return;
      if (response.status === 304) {
        if (requestedWarmId && requestedWarmId === warmTargetId) warmRequested = true;
        canRetryWarm = true;
        return;
      }
      if (!response.ok) return;
      if (requestedWarmId && requestedWarmId === warmTargetId) warmRequested = true;
      const payload = parseOverviewAgentsPayload(await response.json());
      if (token !== generation || !entered || !payload) return;
      data = payload; etag = response.headers.get("ETag") || ""; refreshRows();
      canRetryWarm = true;
    } catch { /* An old daemon or a cancelled session leaves ordinary Overview usable. */ }
    finally {
      if (token === generation) {
        request = null;
        const stillActive = entered && options.isActive() && !document.hidden;
        const nextCold = selectedColdId();
        if (!nextCold) resetWarmState();
        if (pendingRefresh && stillActive) {
          pendingRefresh = false;
          const immediate = urgentRefresh || (nextCold !== "" && !warmRequested);
          urgentRefresh = false;
          if (!fetchTimer) fetchTimer = setTimeout(fetchData, immediate ? 0 : Math.max(0, 1000 - (Date.now() - lastFetch)));
        } else if (canRetryWarm && stillActive && nextCold && nextCold === warmTargetId) {
          const delay = nextWarmDelayMs(warmAttempt++);
          if (delay !== null) warmTimer = setTimeout(() => { warmTimer = undefined; void fetchData(); }, delay);
        }
      }
    }
  }
  function notifyChanged() {
    if (!entered || !options.isActive() || document.hidden) return;
    if (request) { pendingRefresh = true; return; }
    if (!fetchTimer) fetchTimer = setTimeout(fetchData, Math.max(0, 1000 - (Date.now() - lastFetch)));
  }
  function visibility() {
    syncTicker();
    if (document.hidden) {
      request?.abort(); request = null; generation++; pendingRefresh = false; urgentRefresh = false;
      if (fetchTimer) clearTimeout(fetchTimer); fetchTimer = undefined; clearWarmTimer();
      popover.cancelFit();
    } else {
      if (selectedColdId() && warmAttempt < WARM_MAX_POLLS) {
        if (fetchTimer) { clearTimeout(fetchTimer); fetchTimer = undefined; }
        void fetchData();
      } else {
        notifyChanged();
      }
      popover.scheduleFit();
    }
  }
  function enter() {
    if (entered) return; entered = true;
    document.addEventListener("visibilitychange", visibility);
    document.addEventListener("ws:subagent-closed", notifyChanged);
    document.addEventListener("click", outside);
    document.addEventListener("keydown", popKey);
    window.addEventListener("resize", popover.positionPopover);
    window.addEventListener("scroll", popover.onWindowScroll, true);
    observed = options.getOverlay()?.list || null;
    if (typeof ResizeObserver !== "undefined" && observed) {
      resize = new ResizeObserver(popover.scheduleFit); resize.observe(observed);
    }
    syncTicker(); refreshRows(); void fetchData();
  }
  function exit() {
    entered = false; generation++; request?.abort(); request = null; pendingRefresh = false; urgentRefresh = false;
    if (fetchTimer) clearTimeout(fetchTimer); fetchTimer = undefined;
    resetWarmState();
    if (ticker) clearInterval(ticker); ticker = undefined;
    popover.cancelFit();
    resize?.disconnect(); resize = null; observed = null;
    document.removeEventListener("visibilitychange", visibility);
    document.removeEventListener("ws:subagent-closed", notifyChanged);
    document.removeEventListener("click", outside); document.removeEventListener("keydown", popKey);
    window.removeEventListener("resize", popover.positionPopover); window.removeEventListener("scroll", popover.onWindowScroll, true);
    popover.closePopover(false); itemsByID.clear();
  }
  return {
    enter, refreshRows, notifyChanged,
    onLayoutMode(next: "side" | "inline", width: number) {
      const changed = mode !== next; const resized = gutterWidth !== width;
      if (changed || resized) popover.cancelFit();
      mode = next; gutterWidth = width;
      if (changed) refreshRows(); else if (resized) popover.scheduleFit();
    },
    hasOpenPopover: () => rt.pop !== null, closePopover: popover.closePopover,
    exit,
    reset() { exit(); data = { owner: "", canControl: false, topics: {} }; etag = ""; lastFetch = 0; },
  };
}
