import { usageLineElement } from "./agent-usage-line.ts";
import { holdConfirm, type HoldController } from "./hold-confirm.ts";
import { layoutSchedulerFor, type LayoutScheduler } from "./layout-scheduler.ts";
import type { ControllerOptions } from "../overview-agents.ts";
import {
  FIT_KEY, FIT_OWNER, POPOVER_KEY, button, contextRing, contextRingMetrics, dot, el,
  fitEndedRow, formatBytes, gitLabel, modelLabel, normalizeAgentStatus, queueLabel,
  shortRoleLabel, t,
} from "./overview-agents-model.ts";
import type {
  AgentSelection, FitEntry, FitMeasurement, FitPlan, OverviewAgentChild,
  OverviewAgentItem, OverviewAgentsResponse,
} from "./overview-agents-model.ts";

// Shared live bindings for the fit-measurement and popover/detail slice.
export interface OverviewAgentsPopoverRuntime {
  readonly options: ControllerOptions;
  readonly itemsByID: Map<string, OverviewAgentItem>;
  readonly data: OverviewAgentsResponse;
  readonly entered: boolean;
  readonly mode: "side" | "inline";
  pop: HTMLElement | null;
  opener: HTMLElement | null;
  selection: AgentSelection | null;
  popSignature: string;
  resetWarmState(): void;
  ensureSelectedUsage(): void;
  notifyChanged(): void;
  elapsed(item: OverviewAgentItem): HTMLElement;
  childStrip(children: OverviewAgentChild[], topic: string): HTMLElement;
}

export interface OverviewAgentsPopoverApi {
  cancelFit(): void;
  scheduleFit(): void;
  syncExpanded(): void;
  closePopover(restoreFocus?: boolean): boolean;
  onWindowScroll(): void;
  positionPopover(): void;
  renderPopover(focus?: boolean): void;
}

export function attachOverviewAgentsPopover(rt: OverviewAgentsPopoverRuntime): OverviewAgentsPopoverApi {
  let fitGen = 0, popoverGen = 0;
  let fitMeasure: FitMeasurement | null = null;
  let interruptHold: HoldController | undefined;
  const pendingInterrupts = new Set<string>();

  function fitScheduler() {
    return layoutSchedulerFor(window);
  }
  function removeFitMeasurement() {
    if (!fitMeasure) return;
    const host = fitMeasure.host;
    fitMeasure = null;
    if (host.parentNode) host.remove();
  }
  function cancelFit() {
    fitGen++; popoverGen++;
    const sched = fitScheduler();
    if (sched) sched.cancelOwner(FIT_OWNER);
    removeFitMeasurement();
  }
  function scheduleFit() {
    if (!rt.entered || document.hidden || rt.mode !== "side") return;
    const sched = fitScheduler();
    if (!sched) return;
    const gen = ++fitGen;
    sched.writePhase(() => fitPrepare(sched, gen), { owner: FIT_OWNER, key: FIT_KEY });
  }
  function fitPrepare(sched: LayoutScheduler, gen: number) {
    if (gen !== fitGen || !rt.entered || document.hidden || rt.mode !== "side") return;
    const overlay = rt.options.getOverlay();
    removeFitMeasurement();
    if (!overlay) return;
    const strips = Array.from(overlay.list.querySelectorAll<HTMLElement>(".d-ov-ended-strip"));
    if (!strips.length) return;
    // A hidden off-layout mirror measures static label widths without touching
    // the visible strip or painting an intermediate state.
    const host = document.createElement("div");
    host.setAttribute("aria-hidden", "true");
    host.style.position = "absolute";
    host.style.left = "-10000px";
    host.style.top = "-10000px";
    host.style.visibility = "hidden";
    host.style.pointerEvents = "none";
    host.style.display = "flex";
    host.style.gap = "4px";
    host.style.width = "max-content";
    overlay.panel.append(host);
    const entries: FitEntry[] = [];
    for (const strip of strips) {
      const summary = strip.querySelector<HTMLElement>(".d-ov-ended-summary");
      const more = strip.querySelector<HTMLElement>(".d-ov-echip-more");
      if (!summary || !more) continue;
      const chips = Array.from(strip.querySelectorAll<HTMLElement>(".d-ov-echip"));
      const chipClones = chips.map(chip => {
        const clone = chip.cloneNode(true) as HTMLElement;
        clone.hidden = false;
        clone.removeAttribute("hidden");
        clone.setAttribute("aria-expanded", "false");
        clone.classList.remove("d-ov-measure");
        host.append(clone);
        return clone;
      });
      const moreClone = more.cloneNode(true) as HTMLElement;
      moreClone.hidden = false;
      moreClone.removeAttribute("hidden");
      moreClone.textContent = t("js.overview.agents.ended_more", chips.length);
      host.append(moreClone);
      entries.push({ strip, summary, more, chips, chipClones, moreClone });
    }
    if (!entries.length) { host.remove(); return; }
    fitMeasure = { gen, host, entries };
    sched.readPhase(() => fitRead(sched, gen), { owner: FIT_OWNER, key: FIT_KEY });
  }
  function fitRead(sched: LayoutScheduler, gen: number) {
    const measure = fitMeasure;
    if (gen !== fitGen || !measure || measure.gen !== gen || !rt.entered || document.hidden || rt.mode !== "side") return;
    const overlay = rt.options.getOverlay();
    if (!overlay) return;
    const plans: FitPlan[] = [];
    for (const entry of measure.entries) {
      if (!entry.strip.isConnected || !overlay.list.contains(entry.strip)) continue;
      if (!entry.summary.isConnected || !entry.more.isConnected || !entry.chips.every(chip => chip.isConnected && entry.strip.contains(chip))) continue;
      const containerWidth = entry.strip.getBoundingClientRect().width;
      const summaryWidth = Math.min(containerWidth, entry.summary.scrollWidth);
      const pillWidths = entry.chipClones.map(chip => chip.getBoundingClientRect().width);
      const moreWidth = entry.moreClone.getBoundingClientRect().width;
      plans.push({ entry, containerWidth, summaryWidth, pillWidths, moreWidth });
    }
    sched.writePhase(() => fitApply(sched, gen, plans, measure), { owner: FIT_OWNER, key: FIT_KEY });
  }
  function fitApply(sched: LayoutScheduler, gen: number, plans: FitPlan[], measure: FitMeasurement) {
    if (fitMeasure === measure) removeFitMeasurement();
    else if (measure.host.parentNode) measure.host.remove();
    if (gen !== fitGen || !rt.entered || document.hidden || rt.mode !== "side") return;
    const overlay = rt.options.getOverlay();
    if (!overlay) return;
    for (const plan of plans) {
      const entry = plan.entry;
      if (!entry.strip.isConnected || !overlay.list.contains(entry.strip)) continue;
      // Compute row overflow during write phase so fitRead stays pure DOM reads.
      const fit = fitEndedRow({
        containerWidth: plan.containerWidth, summaryWidth: plan.summaryWidth,
        pillWidths: plan.pillWidths, moreWidth: plan.moreWidth, gap: 4, trayPad: 10,
      });
      const focusedChip = entry.chips.find(chip => chip === document.activeElement);
      const focusedMore = entry.more === document.activeElement;
      entry.chips.forEach((chip, index) => { chip.classList.remove("d-ov-measure"); chip.hidden = index >= fit.visibleCount; });
      entry.more.textContent = t("js.overview.agents.ended_more", fit.overflowCount);
      // On ultra-tight gutters the summary alone still opens the complete list.
      entry.more.hidden = !fit.overflowCount || plan.containerWidth < plan.summaryWidth + 48;
      const tray = entry.more.parentElement;
      if (tray) tray.hidden = fit.visibleCount === 0 && entry.more.hidden;
      if ((focusedChip && (focusedChip.hidden || (tray ? tray.hidden : false))) ||
          (focusedMore && (entry.more.hidden || (tray ? tray.hidden : false)))) {
        (entry.more.hidden || (tray ? tray.hidden : false) ? entry.summary : entry.more).focus({ preventScroll: true });
      }
    }
    if (rt.pop) schedulePopoverPosition(sched);
  }
  function syncExpanded() {
    const list = rt.options.getOverlay()?.list;
    for (const node of list?.querySelectorAll<HTMLElement>("[data-ov-agent-topic]") || []) {
      const expanded = !!rt.selection && node.dataset.ovAgentTopic === rt.selection.topic && node.dataset.ovAgentId === rt.selection.id && node.dataset.ovAgentKind === rt.opener?.dataset.ovAgentKind;
      node.setAttribute("aria-expanded", String(expanded));
    }
  }
  function clearInterruptHold() {
    interruptHold?.destroy();
    interruptHold = undefined;
  }
  function closePopover(restoreFocus = true): boolean {
    if (!rt.pop) return false;
    clearInterruptHold();
    rt.pop.remove(); rt.pop = null; rt.selection = null; rt.popSignature = ""; rt.resetWarmState(); syncExpanded();
    if (restoreFocus && rt.opener?.isConnected) rt.opener.focus({ preventScroll: true });
    rt.opener = null; return true;
  }
  function readPopoverPosition(anchor: HTMLElement, target: HTMLElement) {
    const ar = anchor.getBoundingClientRect(), pr = target.getBoundingClientRect();
    const width = window.innerWidth, height = window.innerHeight;
    const left = ar.right + 10 + pr.width <= width - 12 ? ar.right + 10 : ar.left - pr.width - 10;
    return {
      left: Math.round(Math.max(12, Math.min(left, width - pr.width - 12))),
      top: Math.round(Math.max(12, Math.min(ar.top - 6, height - pr.height - 12))),
    };
  }
  function applyPopoverPosition(target: HTMLElement, position: { left: number; top: number }) {
    target.style.left = position.left + "px";
    target.style.top = position.top + "px";
  }
  function schedulePopoverPosition(sched: LayoutScheduler) {
    if (!rt.pop) return;
    const gen = ++popoverGen;
    sched.readPhase(() => {
      if (gen !== popoverGen || !rt.entered || !rt.pop) return;
      const target = rt.pop;
      if (!rt.opener?.isConnected) {
        sched.writePhase(() => {
          if (gen !== popoverGen || !rt.entered || rt.pop !== target) return;
          closePopover(false);
        }, { owner: FIT_OWNER, key: POPOVER_KEY });
        return;
      }
      const position = readPopoverPosition(rt.opener, target);
      sched.writePhase(() => {
        if (gen !== popoverGen || !rt.entered || rt.pop !== target) return;
        applyPopoverPosition(target, position);
      }, { owner: FIT_OWNER, key: POPOVER_KEY });
    }, { owner: FIT_OWNER, key: POPOVER_KEY });
  }
  function onWindowScroll() {
    if (!rt.pop) return;
    const sched = fitScheduler();
    if (sched) schedulePopoverPosition(sched);
  }
  function positionPopover() {
    if (!rt.pop) return;
    const sched = fitScheduler();
    if (sched && sched.phase() === "write") { schedulePopoverPosition(sched); return; }
    if (!rt.opener?.isConnected) { closePopover(false); return; }
    applyPopoverPosition(rt.pop, readPopoverPosition(rt.opener, rt.pop));
  }
  function section(host: HTMLElement, title: string, text?: string): HTMLElement {
    const box = el("section", "d-ov-pop-section"); box.append(el("h3", "d-ov-pop-heading", title));
    if (text) box.append(el("div", "d-ov-pop-text", text)); host.append(box); return box;
  }
  function metric(host: HTMLElement, label: string, value: string | HTMLElement) {
    const cell = el("div", "d-ov-pop-metric"); cell.append(el("span", "d-ov-pop-heading", label));
    cell.append(typeof value === "string" ? el("span", "d-ov-pop-value", value) : value); host.append(cell);
  }
  function renderPopover(focus = false) {
    if (!rt.selection) return;
    const group = rt.data.topics[rt.selection.topic]; if (!group) { closePopover(false); return; }
    const item = rt.selection.id ? rt.itemsByID.get(rt.selection.id) : null;
    if (rt.selection.id && !item) { closePopover(false); return; }
    const signature = JSON.stringify([rt.selection, item || group.ended, rt.data.canControl, rt.options.canControl()]);
    if (signature === rt.popSignature) return;
    rt.popSignature = signature;
    if (!rt.pop) {
      rt.pop = el("div", "d-ov-agent-pop"); rt.pop.setAttribute("role", "dialog");
      rt.pop.addEventListener("click", event => event.stopPropagation()); document.body.append(rt.pop);
    }
    const focusAction = (document.activeElement as HTMLElement | null)?.dataset.ovAction;
    clearInterruptHold();
    rt.pop.replaceChildren();
    rt.pop.setAttribute("aria-label", item ? t("js.overview.agents.inspector_aria") : t("js.overview.agents.overflow_aria", rt.selection.topic));
    const header = el("div", "d-ov-pop-head");
    if (rt.selection.back) {
      const back = button("d-ov-pop-back", t("js.overview.agents.pop.back")); back.dataset.ovAction = "back";
      back.addEventListener("click", () => { rt.selection = { topic: rt.selection!.topic, back: false }; rt.popSignature = ""; renderPopover(true); rt.ensureSelectedUsage(); });
      header.append(back);
    }
    header.append(el("strong", "d-ov-pop-title", item?.label || t("js.overview.agents.pop.ended_list_title", group.ended.length)));
    const close = button("d-ov-pop-close", "×"); close.dataset.ovAction = "close"; close.setAttribute("aria-label", t("js.overview.agents.pop.close"));
    close.addEventListener("click", () => closePopover()); header.append(close); rt.pop.append(header);
    if (item) renderDetail(rt.pop, item, rt.selection.topic);
    else {
      const list = el("div", "d-ov-pop-ended-list");
      for (const ended of group.ended) {
        const row = button("d-ov-pop-ended-row");
        row.append(dot(ended), el("span", "d-ov-pop-ended-name", ended.label),
          el("span", "d-ov-role", shortRoleLabel(ended)), rt.elapsed(ended));
        if (ended.model) row.append(el("span", "d-ov-model", ended.model));
        if (ended.lastTurn?.error || ended.lastTurn?.summary) row.append(el("span", "d-ov-pop-snippet", ended.lastTurn.error || ended.lastTurn.summary));
        row.addEventListener("click", () => {
          rt.selection = { topic: rt.selection!.topic, id: ended.replyId, back: true }; rt.popSignature = ""; renderPopover(true); rt.ensureSelectedUsage();
        });
        list.append(row);
      }
      rt.pop.append(list);
      const jump = button("d-ov-pop-action", t("js.overview.agents.pop.jump_topic"));
      jump.addEventListener("click", () => rt.options.jumpToTopic(rt.selection!.topic)); rt.pop.append(jump);
    }
    syncExpanded(); positionPopover();
    if (focus || focusAction) (rt.pop.querySelector<HTMLElement>(focusAction ? '[data-ov-action="' + focusAction + '"]' : "button"))?.focus({ preventScroll: true });
  }
  function syncInterruptBusy(id: string) {
    if (rt.selection?.id !== id) return;
    const control = rt.pop?.querySelector<HTMLButtonElement>('[data-ov-action="interrupt"]');
    if (!control) return;
    control.disabled = pendingInterrupts.has(id);
    control.textContent = t(control.disabled ? "js.interrupt.busy" : "js.interrupt");
  }
  async function requestInterrupt(id: string) {
    if (!rt.options.interruptAgent || pendingInterrupts.has(id)) return;
    // Usage updates replace the popover while the request may still be pending.
    pendingInterrupts.add(id);
    syncInterruptBusy(id);
    try {
      rt.options.toast?.(t("js.interrupt.busy"));
      await rt.options.interruptAgent(id);
      rt.options.toast?.(t("js.interrupt.ok"));
      rt.notifyChanged();
    } catch {
      rt.options.toast?.(t("js.interrupt.fail"), { kind: "warn" });
    } finally {
      pendingInterrupts.delete(id);
      syncInterruptBusy(id);
    }
  }
  function renderDetail(host: HTMLElement, item: OverviewAgentItem, topic: string) {
    const st = normalizeAgentStatus(item);
    const state = el("div", "d-ov-pop-state"); state.append(dot(item), el("span", "d-ov-state", t(st.labelKey)));
    if (modelLabel(item)) state.append(el("span", "d-ov-model", modelLabel(item)));
    host.append(state);
    const identity = el("div", "d-ov-pop-metrics");
    if (item.role) metric(identity, t("js.overview.agents.pop.metric_role"), item.role);
    if (item.tier) metric(identity, t("js.overview.agents.pop.metric_tier"), item.tier);
    if (identity.childNodes.length) host.append(identity);
    section(host, t("js.overview.agents.pop.section_activity"), [item.tool, item.activity].filter(Boolean).join(" · ") || t("js.overview.agents.pop.no_activity"));
    // Overview rows are never native, so the usage slot always renders (dashes until the cache warms).
    const usageEl = usageLineElement(document, "d-ov-usage", item.usage, t); let usagePlaced = false;
    if (item.contextPct != null || item.contextUsed != null || item.contextMax || item.compactions || item.lastCompactOrigin) {
      const context = section(host, t("js.overview.agents.pop.section_context"));
      if (item.contextPct != null) {
        context.append(contextRing(item.contextPct));
        const track = el("div", "d-ov-ctx-track"), fill = el("div", "d-ov-ctx-fill");
        const m = contextRingMetrics(item.contextPct); fill.dataset.tone = m.tone; fill.style.width = m.pct + "%";
        track.append(fill); context.append(track);
      }
      context.append(usageEl); usagePlaced = true;
      if (item.contextUsed != null || item.contextMax) context.append(el("span", "d-ov-pop-value", [item.contextUsed, item.contextMax].filter(v => v != null).map(v => v!.toLocaleString()).join(" / ")));
      if (item.compactions) metric(context, t("js.overview.agents.pop.metric_compactions"), String(item.compactions));
      if (item.lastCompactOrigin) {
        const origins: Record<string, string> = { auto: "js.hud.compactorigin.auto", manual: "js.hud.compactorigin.manual", native: "js.hud.compactorigin.native" };
        context.append(el("span", "d-ov-pop-value", origins[item.lastCompactOrigin] ? t(origins[item.lastCompactOrigin]!) : item.lastCompactOrigin));
      }
    }
    if (!usagePlaced) host.append(usageEl);
    if (item.cwd || item.git) section(host, t("js.overview.agents.pop.section_repo"),
      [item.git?.repo, item.git?.worktree, gitLabel(item.git), item.cwd].filter(Boolean).join("\n"));
    const metrics = el("div", "d-ov-pop-metrics");
    metric(metrics, t("js.overview.agents.pop.metric_elapsed"), rt.elapsed(item));
    if (item.rssBytes) metric(metrics, t("js.overview.agents.pop.metric_memory"), formatBytes(item.rssBytes));
    if (queueLabel(item)) metric(metrics, t("js.overview.agents.pop.metric_queue"), queueLabel(item));
    host.append(metrics);
    if (item.children?.length) {
      const children = section(host, t("js.overview.agents.pop.section_children", item.children.length));
      children.append(rt.childStrip(item.children, topic));
    }
    if (item.lastTurn) section(host, t("js.overview.agents.pop.section_turn"),
      [item.lastTurn.error, item.lastTurn.summary, item.lastTurn.outcome || item.lastTurn.status].filter(Boolean).join("\n"));
    const actions = el("div", "d-ov-pop-actions");
    const open = el("a", "d-ov-pop-action d-ov-pop-primary", t("js.overview.agents.pop.open_session"));
    open.href = "/s/" + encodeURIComponent(item.replyId); open.dataset.ovAction = "open";
    open.addEventListener("click", event => { event.preventDefault(); rt.options.openSession(item.replyId); }); actions.append(open);
    const jump = button("d-ov-pop-action", t("js.overview.agents.pop.jump_topic")); jump.dataset.ovAction = "jump";
    jump.addEventListener("click", () => rt.options.jumpToTopic(topic)); actions.append(jump);
    if (rt.data.canControl && rt.options.canControl() && st.active) {
      if (["running", "tool", "permission", "compacting"].includes(st.tone) && rt.options.interruptAgent) {
        const interrupt = button("d-ov-pop-action d-ov-pop-danger", t("js.interrupt")); interrupt.dataset.ovAction = "interrupt";
        interruptHold = holdConfirm(window)?.attach(interrupt, {
          duration: 500,
          rejectText: t("js.interrupt.hold.reject"),
          canStart: () => rt.entered && rt.options.isActive() && rt.options.canControl() && rt.data.canControl &&
            rt.selection?.id === item.replyId && !pendingInterrupts.has(item.replyId),
          onConfirm: (_, held) => { if (held) void requestInterrupt(item.replyId); },
        });
        actions.append(interrupt);
      }
      if (rt.options.closeAgent) {
        const close = button("d-ov-pop-action d-ov-pop-danger", t("js.subagent.close")); close.dataset.ovAction = "delete";
        close.addEventListener("click", () => rt.options.closeAgent!(item.replyId, item.label, item.phase || item.status, close));
        actions.append(close);
      }
    }
    host.append(actions);
    syncInterruptBusy(item.replyId);
  }

  return {
    cancelFit, scheduleFit, syncExpanded, closePopover,
    onWindowScroll, positionPopover, renderPopover,
  };
}
