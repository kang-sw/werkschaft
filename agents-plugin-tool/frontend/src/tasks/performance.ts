import type { ActivityLeaseHandle } from "../lib/activity-lease.ts";
import { layoutSchedulerFor } from "../lib/layout-scheduler.ts";
import { ChartLayers, lines, surface, type Palette } from "./charts.ts";
import type { ProcessTree, Snapshot, Translator } from "./contract.ts";
import { bytes } from "./format.ts";
import type { TaskHistory } from "./history.ts";
import { CoreRanking, coreRows, drawCPU, hit, movePin, retained, type Projection, type Selection } from "./iso-cpu.ts";
import { metrics, metricViews, statusText, type Metric, type MetricView } from "./metrics.ts";

const icons = {
  iso: "M2 8l10-5 10 5-10 5zM2 12l10 5 10-5M2 16l10 5 10-5",
  grid: "M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z",
  disk: "M6 4h12l4 10v5H2v-5zM2 14h20M6 16.5h1m3 0h1",
  gpu: "M5 5h14v14H5zM9 9h6v6H9zM9 2v3m6-3v3M9 19v3m6-3v3M2 9h3m-3 6h3m14-6h3m-3 6h3",
};

function icon(parent: HTMLElement, name: keyof typeof icons) {
  const doc = parent.ownerDocument;
  const ns = "http://www.w3.org/2000/svg";
  const svg = parent.appendChild(doc.createElementNS(ns, "svg"));
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const path = svg.appendChild(doc.createElementNS(ns, "path"));
  path.setAttribute("d", icons[name]);
  return path;
}

function attr(node: Element, name: string, value: string) {
  if (node.getAttribute(name) !== value) node.setAttribute(name, value);
}

function text(node: Element, value: string) {
  if (node.textContent !== value) node.textContent = value;
}

function visible(node: HTMLElement, show: boolean) {
  if (node.hidden === show) node.hidden = !show;
}

function add<K extends keyof HTMLElementTagNameMap>(parent: HTMLElement, tag: K, name?: string) {
  const el = parent.appendChild(parent.ownerDocument.createElement(tag));
  if (name) el.className = "tasks-" + name;
  if (tag === "canvas") clear(el as HTMLCanvasElement);
  return el;
}

function clear(canvas: HTMLCanvasElement) {
  if (canvas.width) canvas.width = 0;
  if (canvas.height) canvas.height = 0;
}

function palette(style: CSSStyleDeclaration): Palette {
  const token = (key: string) => style.getPropertyValue("--tasks-" + key).trim();
  return {
    cpu: token("cpu"), ram: token("ram"), disk: token("disk"), network: token("network"), gpu: token("gpu"),
    plot: token("plot"), fg: token("fg"), ink: token("ink"), grid: token("grid"), wash: token("wash"), hot: token("hot"),
  };
}

function projectionControls(plot: HTMLElement, id: string, tr: Translator) {
  const group = add(plot, "div", "projection");
  group.setAttribute("role", "radiogroup");
  group.setAttribute("aria-label", tr("js.tasks.perf.projection"));
  for (const mode of ["iso", "grid"] as const) {
    const label = add(group, "label");
    label.title = mode === "iso" ? tr("js.tasks.perf.iso") : tr("js.tasks.perf.grid");
    const input = add(label, "input");
    input.type = "radio";
    input.name = id;
    input.value = mode;
    input.checked = mode === "iso";
    input.setAttribute("aria-label", label.title);
    icon(add(label, "i"), mode);
  }
  return group;
}

function summary(graph: HTMLElement, tr: Translator) {
  const bar = add(graph, "div", "composition");
  const stats = add(graph, "div", "stats");
  const segments = Array.from({ length: 4 }, () => add(bar, "span"));
  const cells = Array.from({ length: 5 }, () => {
    const cell = add(stats, "div");
    return { cell, label: add(cell, "small"), value: add(cell, "b") };
  });
  return (view: MetricView) => {
    visible(bar, !!view.segments?.length);
    segments.forEach((segment, i) => {
      const item = view.segments?.[i];
      visible(segment, !!item);
      if (!item) return;
      const [name, size, color] = item;
      attr(segment, "data-color", color ?? "");
      attr(segment, "title", name + " " + bytes(size));
      segment.style.flexGrow = String(size);
    });
    visible(stats, !!view.stats.length);
    attr(stats, "data-count", String(view.stats.length));
    cells.forEach(({ cell, label, value }, i) => {
      const item = view.stats[i];
      visible(cell, !!item);
      if (!item) return;
      const [title, v, color, status] = item;
      text(label, title);
      text(value, v);
      attr(value, "data-color", color ?? "");
      attr(cell, "title", [title, v, status && statusText(tr, status)].filter(Boolean).join(" · "));
    });
  };
}

let serial = 0;

export function createPerformance(doc: Document, tr: Translator) {
  const owner = "tasks-performance-" + ++serial;
  const root = doc.createElement("section");
  root.className = "tasks-performance";
  const strip = add(root, "div", "metrics");
  const graph = add(root, "div", "graph");
  graph.id = owner + "-graph";
  const cards = metrics.map(metric => {
    const button = add(strip, "button", "metric");
    button.type = "button";
    button.dataset.metric = metric;
    button.setAttribute("aria-controls", graph.id);
    const head = add(button, "span");
    const name = add(head, "span"), badge = add(head, "small");
    const value = add(button, "strong");
    const number = add(value, "span"), unit = add(value, "small");
    const spark = add(button, "canvas", "spark");
    spark.setAttribute("aria-hidden", "true");
    return { button, metric, name, badge, number, unit, spark };
  });
  const plot = add(graph, "div", "plot");
  const projection = projectionControls(plot, owner + "-projection", tr);
  const chart = add(plot, "canvas", "chart");
  const tip = add(plot, "div", "tip");
  tip.id = owner + "-tip";
  tip.setAttribute("role", "status");
  tip.hidden = true;
  const caveat = add(plot, "div", "caveat");
  caveat.hidden = true;
  const notice = add(plot, "div", "notice");
  const path = icon(notice, "gpu");
  const heading = add(notice, "b"), description = add(notice, "p");
  const renderSummary = summary(graph, tr);
  const split = add(root, "div", "split");
  split.tabIndex = 0;
  split.setAttribute("role", "separator");
  split.setAttribute("aria-orientation", "horizontal");
  split.setAttribute("aria-controls", graph.id);
  split.setAttribute("aria-label", tr("js.tasks.perf.split"));
  split.title = tr("js.tasks.perf.resize");
  root.hidden = true;

  let metric: Metric = "cpu";
  let collapsed = false;
  let mode: Projection = "iso";
  let ratio: number | undefined;
  let pin: Selection | undefined;
  const ranking = new CoreRanking();
  let data: { top: readonly number[]; views: Record<Metric, MetricView>; history: TaskHistory } | undefined;
  let schedule: (() => void) | undefined;
  let changed = true;

  function update(snapshot: Snapshot, history: TaskHistory, tree: ProcessTree | undefined): void {
    data = { top: ranking.update(history), views: metricViews(tr, snapshot, history, tree), history };
    pin = retained(history, pin);
    changed = true;
    schedule?.();
  }

  function render(views: Record<Metric, MetricView>) {
    visible(root, true);
    for (const card of cards) {
      const view = views[card.metric];
      const active = !collapsed && metric === card.metric;
      const off = !!view.notice;
      const status = statusText(tr, view.status);
      const action = active ? tr("js.tasks.perf.collapse", view.name) : tr("js.tasks.perf.expand", view.name);
      attr(card.button, "title", [action, view.value, status, view.caveat].filter(Boolean).join(" · "));
      attr(card.button, "aria-pressed", String(active));
      attr(card.button, "aria-expanded", String(active));
      attr(card.button, "data-status", view.status);
      text(card.name, view.name);
      text(card.badge, off && view.status === "unsupported" ? tr("js.tasks.perf.v2") : "");
      const [number, unit] = !off && (card.metric === "network" || card.metric === "disk")
        ? view.value.split(" ") : [view.value];
      text(card.number, number!);
      text(card.unit, unit ? " " + unit : "");
      visible(card.spark, !off);
    }
    visible(graph, !collapsed);
    visible(split, !collapsed);
    const view = views[metric];
    const cpu = metric === "cpu";
    visible(projection, cpu);
    visible(notice, !!view.notice);
    visible(chart, !view.notice);
    attr(chart, "tabindex", cpu ? "0" : "-1");
    attr(chart, "aria-label", cpu ? tr("js.tasks.perf.navigate") : tr("js.tasks.perf.window", view.name));
    if (view.notice) {
      attr(path, "d", metric === "disk" ? icons.disk : icons.gpu);
      text(heading, view.status === "unsupported" ? view.name + " · " + tr("js.tasks.perf.planned") : view.name);
      text(description, view.notice);
    }
    const status = statusText(tr, view.status);
    const hint = [status, view.caveat].filter(Boolean).join(" · ");
    visible(caveat, !view.notice && !!hint);
    text(caveat, hint);
    attr(caveat, "title", hint);
    renderSummary(view);
  }

  function resume(lease: ActivityLeaseHandle): () => void {
    const win = doc.defaultView!;
    const scheduler = layoutSchedulerFor(win);
    if (!scheduler) throw new Error("tasks-performance: missing layout scheduler");
    const layers = new ChartLayers(doc);
    const showingIso = () => !collapsed && metric === "cpu" && mode === "iso" && !data?.views.cpu.notice;
    const job = { owner, key: "paint" };
    const panel = root.parentElement!;
    let panelWidth = 0, panelHeight = 0, width = 0, height = 0, sparkWidth = 0, sparkHeight = 0;
    let drag: { pointerId: number; offset: number } | undefined;
    let colors: Palette | undefined;
    let hover: Selection | undefined;
    let pointer: { x: number; y: number; click: boolean } | undefined;
    let disposed = false, sparks = true;
    const min = 136;
    const available = () => Math.max(min, panelHeight - 35);
    const max = () => Math.max(min, available() - 278);
    const clamp = (h: number) => Math.max(min, Math.min(max(), h));
    const resize = (h: number) => {
      ratio = clamp(h) / available();
      queue();
    };

    function paint(scale: number, theme: Palette, badgeY: number, px?: number, py?: number) {
      if (disposed || !lease.isActive() || !data) return;
      const { history, views } = data;
      if (changed) render(views);
      const initial = panelWidth <= 465 ? 160 : 176;
      const next = Math.round(clamp(ratio === undefined ? initial : available() * ratio));
      if (height !== next) {
        height = next;
        plot.style.height = height + "px";
      }
      attr(split, "aria-valuemin", String(min));
      attr(split, "aria-valuemax", String(Math.round(max())));
      attr(split, "aria-valuenow", String(height));

      if (changed || sparks) {
        for (const { spark, metric: key } of cards) {
          if (views[key].notice) {
            clear(spark);
            continue;
          }
          const mini = surface(spark, sparkWidth, sparkHeight, scale, theme, tr, layers);
          if (mini) lines(mini, history, key, true);
        }
      }
      changed = sparks = false;
      const hidden = collapsed || views[metric].notice;
      if (hidden) clear(chart);
      const s = hidden ? undefined : surface(chart, width, height, scale, theme, tr, layers);
      let tooltip;
      if (s && metric === "cpu") {
        const rows = coreRows(width, height, history, mode);
        if (pointer && px !== undefined && py !== undefined) {
          const target = hit(history, rows, px, py);
          if (pointer.click) {
            pin = pin && pin.core === target?.core && pin.ts === target.ts ? undefined : target;
            hover = undefined;
          } else hover = target;
        }
        hover = retained(history, hover);
        tooltip = drawCPU(s, history, rows, mode, pin ?? hover, !!pin, data.top, badgeY);
      } else if (s) lines(s, history, metric);
      pointer = undefined;
      visible(tip, !!tooltip);
      if (tooltip) {
        attr(tip, "data-pinned", String(!!pin));
        text(tip, tooltip.text);
        // Align the same fraction of the tip and plot, avoiding a post-write measurement.
        const fraction = Math.min(1, Math.max(0, tooltip.x / width));
        const above = tooltip.y >= 80;
        tip.style.left = 4 + (width - 8) * fraction + "px";
        tip.style.top = (above ? tooltip.y - 7 : Math.max(34, tooltip.y + 8)) + "px";
        tip.style.transform = "translate(" + -100 * fraction + "%," + (above ? "-100%" : "0") + ")";
      }
    }

    function queue() {
      if (disposed || !lease.isActive() || !data) return;
      scheduler!.readPhase(() => {
        const theme = colors ??= palette(win.getComputedStyle(root));
        const scale = Math.min(2, win.devicePixelRatio || 1);
        const rect = pointer && chart.getBoundingClientRect();
        const x = rect && pointer!.x - rect.left, y = rect && pointer!.y - rect.top;
        const clearance = showingIso() && !caveat.hidden ? caveat.getBoundingClientRect().height + 2 : 0;
        scheduler!.writePhase(() => paint(scale, theme, 5 + clearance, x, y), job);
      }, job);
    }

    const sizes = new win.ResizeObserver(entries => {
      let repaint = false;
      for (const { target, contentRect: rect } of entries) {
        // render() changes the hint after measurement. Only the iso badges
        // need another read when the hint appears or disappears.
        if (target === caveat) {
          repaint ||= showingIso();
          continue;
        }
        repaint = true;
        if (target === panel) {
          panelWidth = rect.width;
          panelHeight = rect.height;
        } else if (target === strip) width = rect.width;
        else {
          sparkWidth = rect.width;
          sparkHeight = rect.height;
          sparks = true;
        }
      }
      if (repaint) queue();
    });
    const theme = new win.MutationObserver(() => {
      colors = undefined;
      sparks = true;
      queue();
    });
    function point(event: Event) {
      const click = event.type === "click";
      if (metric !== "cpu" || (!click && (pin || pointer?.click))) return;
      const e = event as MouseEvent;
      pointer = { x: e.clientX, y: e.clientY, click };
      queue();
    }
    function navigate(event: Event) {
      const e = event as KeyboardEvent;
      if (!data || metric !== "cpu" || !["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Escape"].includes(e.key)) return;
      if (e.key === "Escape" && !pin && !hover) return;
      e.preventDefault();
      e.stopPropagation();
      pin = movePin(data.history, e.key, pin ?? hover);
      hover = pointer = undefined;
      queue();
    }

    const off = [
      lease.observe(sizes, panel),
      lease.observe(sizes, strip),
      lease.observe(sizes, caveat),
      lease.observe(sizes, cards[0]!.spark),
      lease.observe(theme, doc.documentElement, { attributes: true, attributeFilter: ["data-theme"] }),
      lease.addListener(win, "resize", () => { sparks = true; queue(); }),
      ...cards.map(card => lease.addListener(card.button, "click", () => {
        collapsed = !collapsed && metric === card.metric;
        metric = card.metric;
        hover = pointer = undefined;
        changed = true;
        queue();
      })),
      lease.addListener(projection, "change", event => {
        mode = (event.target as HTMLInputElement).value === "grid" ? "grid" : "iso";
        hover = pointer = undefined;
        queue();
      }),
      lease.addListener(chart, "pointermove", point),
      lease.addListener(chart, "click", point),
      lease.addListener(chart, "pointerleave", () => {
        if (pointer?.click || (!hover && !pointer)) return;
        hover = pointer = undefined;
        queue();
      }),
      lease.addListener(chart, "keydown", navigate),
      lease.addListener(split, "pointerdown", event => {
        const e = event as PointerEvent;
        if (e.button !== 0 || drag) return;
        e.preventDefault();
        split.setPointerCapture(e.pointerId);
        drag = { pointerId: e.pointerId, offset: height - e.clientY };
      }),
      lease.addListener(split, "pointermove", event => {
        const e = event as PointerEvent;
        if (drag?.pointerId === e.pointerId) resize(e.clientY + drag.offset);
      }),
      lease.addListener(split, "lostpointercapture", () => { drag = undefined; }),
      lease.addListener(split, "dblclick", () => { ratio = undefined; queue(); }),
      lease.addListener(split, "keydown", event => {
        const e = event as KeyboardEvent;
        if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) return;
        e.preventDefault();
        e.stopPropagation();
        const current = ratio === undefined ? height : clamp(available() * ratio);
        resize(e.key === "Home" ? min : e.key === "End" ? max() : current + (e.key === "ArrowDown" ? 14 : -14));
      }),
    ];
    schedule = queue;
    changed = true;
    queue();
    return () => {
      if (disposed) return;
      disposed = true;
      schedule = undefined;
      scheduler.cancelOwner(owner);
      for (const remove of off) remove();
      if (drag && split.hasPointerCapture(drag.pointerId)) split.releasePointerCapture(drag.pointerId);
      for (const { spark } of cards) clear(spark);
      clear(chart);
      layers.release();
      visible(tip, false);
    };
  }

  return { root, update, resume };
}
