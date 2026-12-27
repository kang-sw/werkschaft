import type { ActivityLeaseHandle } from "../lib/activity-lease.ts";
import type { Capabilities, Measurement, ProcessRow, ProcessTree, Translator } from "./contract.ts";
import { bytes, percent, rate } from "./format.ts";
import { columns, PROCESS_LIMIT, ProcessModel, throughput, type Column, type VisibleRow } from "./process-model.ts";

const paths = {
  search: "M18 10a7.5 7.5 0 1 1-15 0 7.5 7.5 0 1 1 15 0M16 16l5 5",
  expand: "M6 9l6-6 6 6M6 15l6 6 6-6",
  collapse: "M6 3l6 6 6-6M6 21l6-6 6 6",
  close: "M6 6l12 12M6 18L18 6",
  "ws-mcp": "M2 12h5l3-9 4 18 3-9h5",
  agent: "M12 2l9 5v10l-9 5-9-5V7zM3 7l9 5 9-5m-9 5v10",
  exec: "M4 5l7 7-7 7m9-1h7",
  "": "M3 4h18v16H3zM3 9h18M6 6.5h1m3 0h1",
};

function attr(node: Element, key: string, value: string): void {
  if (node.getAttribute(key) !== value) node.setAttribute(key, value);
}

function text(node: Element, value: string): void {
  if (node.textContent !== value) node.textContent = value;
}

function label(button: HTMLButtonElement, value: string): void {
  attr(button, "title", value);
  attr(button, "aria-label", value);
}

function icon(parent: HTMLElement, name: keyof typeof paths) {
  const doc = parent.ownerDocument;
  const ns = "http://www.w3.org/2000/svg";
  const svg = parent.appendChild(doc.createElementNS(ns, "svg"));
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const path = svg.appendChild(doc.createElementNS(ns, "path"));
  path.setAttribute("d", paths[name]);
  return path;
}

function add<K extends keyof HTMLElementTagNameMap>(parent: HTMLElement, tag: K, className = "") {
  const node = parent.ownerDocument.createElement(tag);
  if (className) node.className = "tasks-process-" + className;
  if (tag === "button") node.setAttribute("type", "button");
  return parent.appendChild(node);
}

function createRow(doc: Document, pid: number) {
  const row = doc.createElement("tr");
  row.className = "tasks-process-row";
  row.setAttribute("data-pid", String(pid));
  const branch = add(add(row, "td"), "div", "branch");
  const twist = add(branch, "button", "twist");
  const name = add(branch, "button", "name");
  const glyph = icon(name, "");
  const caption = add(name, "span");
  const count = add(name, "small");
  return {
    row, branch, twist, name, glyph, caption, count,
    pid: add(row, "td"), cpu: add(row, "td"), rss: add(row, "td"),
    disk: add(row, "td"), fd: add(row, "td"),
  };
}

type RowView = ReturnType<typeof createRow>;

export function createProcessTree(doc: Document, tr: Translator) {
  const model = new ProcessModel();
  const mounted = new Map<number, RowView>();
  let selected: number | null = null;
  let failure = "";
  const labels: Record<Column, string> = {
    name: tr("js.tasks.process.name"), pid: tr("js.tasks.process.pid"),
    cpu: tr("js.tasks.process.cpu"), rss: tr("js.tasks.process.rss"),
    disk: tr("js.tasks.process.disk"), fd: tr("js.tasks.process.fd"),
  };
  const roles = {
    "": "", "ws-mcp": tr("js.tasks.process.daemon"),
    agent: tr("js.tasks.process.agent"), exec: tr("js.tasks.process.exec"),
  };
  const status = {
    ok: "", failed: tr("js.tasks.process.unavailable"), warming: tr("js.tasks.process.warming"),
  };

  const root = doc.createElement("section");
  root.className = "tasks-processes";
  const title = tr("js.tasks.process.title");
  root.setAttribute("aria-label", title);
  const filters = add(root, "div", "filters");
  const heading = add(filters, "h2");
  add(heading, "span").textContent = title;
  const total = add(heading, "span", "count");
  const notice = add(filters, "span", "notice");
  const search = add(filters, "label", "search");
  icon(search, "search");
  const input = add(search, "input");
  input.type = "search";
  input.placeholder = tr("js.tasks.process.search_hint");
  const searchLabel = tr("js.tasks.process.search");
  input.setAttribute("aria-label", searchLabel);
  search.setAttribute("title", searchLabel);
  const expand = add(filters, "button", "expand");
  const expandIcon = icon(expand, "expand");

  const scroll = add(root, "div", "scroll");
  const table = add(scroll, "table");
  table.setAttribute("aria-label", title);
  const header = add(add(table, "thead"), "tr");
  const headers = columns.map(key => {
    const cell = add(header, "th");
    cell.scope = "col";
    const button = add(cell, "button");
    button.setAttribute("data-key", key);
    return { key, cell, button };
  });
  const body = add(table, "tbody");
  const empty = add(scroll, "p", "empty");
  empty.setAttribute("role", "status");
  const detail = add(root, "aside", "detail");
  detail.setAttribute("aria-label", tr("js.tasks.process.detail"));
  const identity = add(detail, "div");
  const name = add(identity, "code");
  const role = add(identity, "span", "role");
  const ids = add(identity, "span", "ids");
  const close = add(identity, "button", "close");
  label(close, tr("js.tasks.process.close"));
  icon(close, "close");
  const metrics = add(detail, "p");

  function statusNote(value: Measurement, state: ProcessRow["status"]["cpu"]) {
    if (state === "ok" || value === null) return status[state];
    return tr("js.tasks.process.partial") + " · " + status[state];
  }

  function metric(cell: HTMLElement, value: Measurement, display: string, max: number,
                  state: ProcessRow["status"]["cpu"]): void {
    const heat = value === null ? 0 : 2 + Math.min(28, Math.round(Math.sqrt(value / max) * 27));
    attr(cell, "style", "--tasks-heat:" + heat + "%");
    const note = statusNote(value, state);
    attr(cell, "title", note ? display + " · " + note : display);
    text(cell, display + (note && value !== null ? "*" : ""));
  }

  function summaryName(row: ProcessRow): string {
    return row.summary ? tr("js.tasks.process.summary", row.child_count) : row.name;
  }

  function patch(view: RowView, item: VisibleRow, searching: boolean) {
    const { row, depth, count, open } = item;
    attr(view.branch, "style", "--tasks-depth:" + depth);
    if (view.twist.hidden !== !count) view.twist.hidden = !count;
    if (count) {
      if (view.twist.disabled !== searching) view.twist.disabled = searching;
      attr(view.twist, "aria-expanded", String(open));
      label(view.twist, tr("js.tasks.process.group", row.name));
    }
    attr(view.row, "data-selected", String(selected === row.pid));
    attr(view.name, "aria-expanded", String(selected === row.pid));
    attr(view.name, "data-role", row.role);
    attr(view.glyph, "d", paths[row.role]);
    const caption = summaryName(row);
    attr(view.name, "title", [caption, roles[row.role]].filter(Boolean).join(" · "));
    text(view.caption, caption);
    text(view.count, count ? "(" + count + ")" : "");
    text(view.pid, row.summary ? "—" : String(row.pid));
    metric(view.cpu, row.cpu_pct, percent(row.cpu_pct), 7, row.status.cpu);
    metric(view.rss, row.rss_bytes, bytes(row.rss_bytes), 1.25e9, row.status.rss);
    const io = throughput(row);
    metric(view.disk, io, rate(io), 9e6, row.status.io);
    metric(view.fd, row.handles, String(row.handles ?? "—"), 1800, row.status.handles);
  }

  function showDetail(row: ProcessRow | undefined): void {
    if (detail.hidden !== !row) detail.hidden = !row;
    if (!row) {
      selected = null;
      return;
    }
    const caption = summaryName(row);
    text(name, caption);
    attr(name, "title", caption);
    text(role, roles[row.role]);
    attr(role, "data-role", row.role);
    text(ids, (row.summary ? "" : labels.pid + " " + row.pid + " · ") + tr("js.tasks.process.ppid") + " " + row.ppid);
    const describe = (key: string, display: string, value: Measurement, kind: keyof ProcessRow["status"]) => {
      const note = statusNote(value, row.status[kind]);
      return key + " " + display + (note ? " (" + note + ")" : "");
    };
    text(metrics, [
      row.state,
      describe(labels.cpu, percent(row.cpu_pct), row.cpu_pct, "cpu"),
      describe(labels.rss, bytes(row.rss_bytes), row.rss_bytes, "rss"),
      describe(labels.fd, String(row.handles ?? "—"), row.handles, "handles"),
      describe(tr("js.tasks.process.read"), rate(row.io_read_bps), row.io_read_bps, "io"),
      describe(tr("js.tasks.process.write"), rate(row.io_write_bps), row.io_write_bps, "io"),
    ].filter(Boolean).join(" · "));
  }

  function render(): void {
    const query = input.value.trim();
    const rows = failure ? [] : model.visible(query);
    const allOpen = model.allOpen;
    attr(expandIcon, "d", allOpen ? paths.collapse : paths.expand);
    label(expand, allOpen ? tr("js.tasks.process.collapse") : tr("js.tasks.process.expand"));
    const disabled = !!query || !!failure || model.groups === 0;
    if (expand.disabled !== disabled) expand.disabled = disabled;
    for (const { key, cell, button } of headers) {
      attr(cell, "aria-sort", key !== model.sort ? "none" : model.descending ? "descending" : "ascending");
      text(button, labels[key]);
      attr(button, "title", labels[key]);
    }
    if (empty.hidden !== !!rows.length) empty.hidden = !!rows.length;
    if (!rows.length) text(empty, failure || tr("js.tasks.process.empty"));

    // Remove old keys first so even a full turnover stays within the DOM cap.
    const visible = new Set(rows.map(item => item.row.pid));
    for (const [pid, view] of mounted) {
      if (visible.has(pid)) continue;
      body.removeChild(view.row);
      mounted.delete(pid);
    }
    let cursor = body.firstElementChild;
    for (const item of rows) {
      const pid = item.row.pid;
      let view = mounted.get(pid);
      if (!view) {
        view = createRow(doc, pid);
        mounted.set(pid, view);
      }
      patch(view, item, !!query);
      const node = view.row;
      if (node !== cursor) {
        if (node.parentNode === body && body.moveBefore) body.moveBefore(node, cursor);
        else body.insertBefore(node, cursor);
      }
      cursor = node.nextElementSibling;
    }
    showDetail(rows.find(item => item.row.pid === selected)?.row);
  }

  function update(tree: ProcessTree, capabilities: Capabilities): void {
    labels.fd = capabilities.handles === "handle" ? tr("js.tasks.process.handles") : tr("js.tasks.process.fd");
    failure = tree.process_status === "failed" ? tr("js.tasks.process.failed")
      : tree.process_status === "unsupported" ? tr("js.tasks.process.unsupported") : "";
    text(total, failure ? "—" : String(tree.total_processes));
    text(notice, [
      tree.truncated || tree.processes.length > PROCESS_LIMIT ? tr("js.tasks.process.truncated") : "",
      tree.attribution === "degraded" ? tr("js.tasks.process.degraded") : "",
    ].filter(Boolean).map(part => part.replaceAll(" ", "\u00a0")).join("\u00a0· "));
    if (!failure) model.update(tree.processes);
    render();
  }

  function onClick(event: Event): void {
    const target = event.target as Element;
    const button = target.closest("button");
    if (button === expand) model.toggle();
    else if (button === close) selected = null;
    else {
      const column = headers.find(entry => entry.button === button);
      if (column) {
        model.setSort(column.key);
        scroll.scrollTop = 0;
      } else {
        const row = target.closest(".tasks-process-row");
        if (!row) return;
        const pid = Number(row.getAttribute("data-pid"));
        if (button?.classList.contains("tasks-process-twist")) model.toggle(pid);
        else selected = selected === pid ? null : pid;
      }
    }
    render();
  }

  function resume(lease: ActivityLeaseHandle): () => void {
    const off = [
      lease.addListener(root, "click", onClick),
      lease.addListener(input, "input", () => {
        scroll.scrollTop = 0;
        render();
      }),
      lease.addListener(root, "keydown", event => {
        if ((event as KeyboardEvent).key !== "Escape" || selected === null) return;
        event.stopPropagation();
        showDetail(undefined);
        render();
      }),
    ];
    return () => { for (const remove of off.splice(0)) remove(); };
  }

  input.value = "";
  render();
  empty.hidden = true;
  return { root, update, resume };
}
