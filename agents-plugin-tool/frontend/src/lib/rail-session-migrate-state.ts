// Pure model and live controller for session migration notices: the rail's
// data-migration-* row/abort projection, the framed migration-state
// placeholder page, and the transition from a preparing page to the real
// session once the destination is indexed. No polling and no navigation away
// from the user's current view: only a same-URL reload when the viewed page
// itself changes state (source retired, or preparing destination indexed).

export interface AttrReader {
  getAttribute(name: string): string | null;
  hasAttribute(name: string): boolean;
}

export interface TextReader extends AttrReader {
  textContent?: string | null;
}

export interface MigrationRowState {
  rid: string;
  job: string;
  source: string;
  destination: string;
  mode: string;
  status: string;
  key: string;
  fallback: boolean;
  forSource: boolean;
  active: boolean;
  url: string;
}

export interface MigrationAbortState {
  job: string;
  source: string;
  destination: string;
  mode: string;
  status: string;
  text: string;
}

export interface MigrationRailSnapshot {
  rows: MigrationRowState[];
  aborts: MigrationAbortState[];
}

export interface MigrationPageState {
  present: boolean;
  placeholder: boolean;
  status: string;
  key: string;
  fallback: boolean;
  active: boolean;
  forSource: boolean;
  job: string;
  source: string;
  destination: string;
  mode: string;
}

export interface MigrationNotice {
  id: string;
  status: string;
  fallback: boolean;
  forSource: boolean;
  mode: string;
  source: string;
  destination: string;
  job: string;
  keys: string[];
}

export interface MigrationTransitions {
  seen: Record<string, string>;
  notices: MigrationNotice[];
}

export interface PlaceholderPlan {
  reload: boolean;
  status: string;
  key: string;
  fallback: boolean;
  active: boolean;
  forSource: boolean;
  job: string;
  source: string;
  destination: string;
  mode: string;
  showOpen: boolean;
  url: string;
}

export type RailUpdate =
  | { kind: "full"; html: string }
  | { kind: "rows"; order?: string[]; rows?: Array<{ key?: string; html?: string }> };

export interface LiveControllerOptions {
  doc: Document;
  t: (key: string) => string;
  toast?: (text: string, opts: { kind: string }) => void;
  reload?: () => void;
}

export interface MigrationLiveController {
  isPlaceholder(): boolean;
  snapshot(): MigrationRailSnapshot | null;
  prime(snapshot: MigrationRailSnapshot): void;
  railUpdate(update: RailUpdate): void;
}

const STATUS_KEYS: Readonly<Record<string, string>> = {
  preparing: "rail.mig.preparing",
  summarizing: "rail.mig.summarizing",
  publishing: "rail.mig.publishing",
  completed: "rail.mig.completed",
  canceled: "rail.mig.canceled",
  failed: "rail.mig.failed",
};

export function migrationStatusKey(status: string, key = ""): string {
  if (key) return key;
  return STATUS_KEYS[status] ?? "rail.mig.preparing";
}

// The server owns the localized rail.mig.* strings, while page scripts receive
// js.* keys in ClientTable; live status chips and notices look up js keys.
// Keep the client keys explicit so the i18n key sweep sees every lookup.
const CLIENT_MIGRATION_KEYS: Readonly<Record<string, string>> = {
  "rail.mig.preparing": "js.rail.mig.preparing",
  "rail.mig.summarizing": "js.rail.mig.summarizing",
  "rail.mig.publishing": "js.rail.mig.publishing",
  "rail.mig.completed": "js.rail.mig.completed",
  "rail.mig.canceled": "js.rail.mig.canceled",
  "rail.mig.failed": "js.rail.mig.failed",
  "rail.mig.fallback": "js.rail.mig.fallback",
  "rail.mig.moved": "js.rail.mig.moved",
  "rail.mig.open": "js.rail.mig.open",
};

// clientMigrationKey maps a server status key to the page script's wsT table.
export function clientMigrationKey(key: string): string {
  return Object.prototype.hasOwnProperty.call(CLIENT_MIGRATION_KEYS, key) ? CLIENT_MIGRATION_KEYS[key]! : key;
}

export function isTerminalMigrationStatus(status: string): boolean {
  return status === "completed" || status === "failed" || status === "canceled";
}

function attr(el: AttrReader, name: string): string {
  const value = el.getAttribute(name);
  return typeof value === "string" ? value : "";
}

function flag(el: AttrReader, name: string): boolean {
  return typeof el.hasAttribute === "function" && el.hasAttribute(name);
}

function destinationURL(destination: string, explicit = ""): string {
  if (explicit) return explicit;
  return destination ? "/s/" + encodeURIComponent(destination) : "";
}

// readRowState reads one .rs row's migration projection; null when the row
// carries no migration status.
export function readRowState(el: AttrReader): MigrationRowState | null {
  const status = attr(el, "data-migration-status");
  if (!status) return null;
  const destination = attr(el, "data-migration-destination");
  return {
    rid: attr(el, "data-rid"),
    job: attr(el, "data-migration-job"),
    source: attr(el, "data-migration-source"),
    destination,
    mode: attr(el, "data-migration-mode"),
    status,
    key: attr(el, "data-migration-key"),
    fallback: flag(el, "data-migration-fallback"),
    forSource: flag(el, "data-migration-for-source"),
    active: flag(el, "data-migration-active"),
    url: destinationURL(destination, attr(el, "data-migration-url")),
  };
}

// readAbortState reads one hidden abort notice span[data-migration-abort].
export function readAbortState(el: TextReader): MigrationAbortState | null {
  if (!flag(el, "data-migration-abort")) return null;
  const text = typeof el.textContent === "string" ? el.textContent : "";
  return {
    job: attr(el, "data-migration-job"),
    source: attr(el, "data-migration-source"),
    destination: attr(el, "data-migration-destination"),
    mode: attr(el, "data-migration-mode"),
    status: attr(el, "data-migration-status"),
    text,
  };
}

// readPageState reads the server-rendered #migration-state section and the
// html[data-migration-placeholder] marker of a framed session page.
export function readPageState(doc: Pick<Document, "documentElement" | "querySelector">): MigrationPageState {
  const root = doc.documentElement;
  const section = typeof doc.querySelector === "function" ? doc.querySelector("#migration-state") : null;
  const placeholder = !!(
    (root && typeof root.hasAttribute === "function" && root.hasAttribute("data-migration-placeholder")) ||
    (section && flag(section, "data-migration-placeholder"))
  );
  if (!section) {
    return {
      present: false,
      placeholder,
      status: "",
      key: "",
      fallback: false,
      active: false,
      forSource: false,
      job: "",
      source: "",
      destination: "",
      mode: "",
    };
  }
  return {
    present: true,
    placeholder,
    status: attr(section, "data-migration-status"),
    key: attr(section, "data-migration-key"),
    fallback: flag(section, "data-migration-fallback"),
    active: flag(section, "data-migration-active"),
    forSource: flag(section, "data-migration-for-source"),
    job: attr(section, "data-migration-job"),
    source: attr(section, "data-migration-source"),
    destination: attr(section, "data-migration-destination"),
    mode: attr(section, "data-migration-mode"),
  };
}

// collectRailSnapshot reads every annotated row and hidden abort span in a
// rail region (full HTML container or the live rail DOM).
export function collectRailSnapshot(root: { querySelectorAll(selector: string): ArrayLike<TextReader> }): MigrationRailSnapshot {
  const rows: MigrationRowState[] = [];
  const aborts: MigrationAbortState[] = [];
  if (typeof root.querySelectorAll !== "function") return { rows, aborts };
  const rowEls = root.querySelectorAll(".rs");
  for (let i = 0; i < rowEls.length; i++) {
    const el = rowEls[i];
    if (!el) continue;
    const row = readRowState(el);
    if (row) rows.push(row);
  }
  const abortEls = root.querySelectorAll("[data-migration-abort]");
  for (let i = 0; i < abortEls.length; i++) {
    const el = abortEls[i];
    if (!el) continue;
    const abort = readAbortState(el);
    if (abort) aborts.push(abort);
  }
  return { rows, aborts };
}

// mergeRowSnapshot folds keyed rail-rows updates (only changed rows) into the
// previous full snapshot. The order lists every live row id; aborts only travel
// on full rail updates because they live in the rail shell.
export function mergeRowSnapshot(
  previous: MigrationRailSnapshot,
  order: string[],
  changed: MigrationRowState[],
  removed: string[] = [],
): MigrationRailSnapshot {
  const rowsByID = new Map<string, MigrationRowState>();
  for (const row of previous.rows) if (row.rid) rowsByID.set(row.rid, row);
  for (const id of removed) if (id) rowsByID.delete(id);
  for (const row of changed) if (row.rid) rowsByID.set(row.rid, row);
  const rows: MigrationRowState[] = [];
  const seen = new Set<string>();
  for (const id of order) {
    if (!id || seen.has(id)) continue;
    const row = rowsByID.get(id);
    if (row) {
      rows.push(row);
      seen.add(id);
    }
  }
  return { rows, aborts: previous.aborts.slice() };
}

export function noticeTextKeys(status: string, fallback: boolean, forSource: boolean, mode: string): string[] {
  if (status === "completed") {
    const keys = [forSource && mode === "move" ? "rail.mig.moved" : "rail.mig.completed"];
    if (fallback) keys.push("rail.mig.fallback");
    return keys;
  }
  if (status === "failed") return ["rail.mig.failed"];
  if (status === "canceled") return ["rail.mig.canceled"];
  return [];
}

function noticeSignature(status: string, fallback: boolean): string {
  return status + "|" + (fallback ? "1" : "0");
}

// The seen record is a bounded recent-signature cache: current terminal rows
// and aborts always remain, and a fixed small tail keeps recently hidden terminal
// rows from re-notifying without growing across an indefinitely live page.
export const MIGRATION_NOTICE_SEEN_CAP = 64;

// noticeTransitions compares a snapshot against the last seen signatures and
// emits one notice for each newly terminal migration job. The first snapshot
// (baseline) only seeds seen state so opening the page never replays history.
export function noticeTransitions(
  seen: Record<string, string>,
  snapshot: MigrationRailSnapshot,
  baseline: boolean,
): MigrationTransitions {
  const notices: MigrationNotice[] = [];
  const grouped = new Map<string, MigrationNotice>();
  const add = (
    id: string,
    status: string,
    fallback: boolean,
    forSource: boolean,
    mode: string,
    source: string,
    destination: string,
    job: string,
  ) => {
    if (!isTerminalMigrationStatus(status)) return;
    const existing = grouped.get(id);
    const candidate: MigrationNotice = {
      id,
      status,
      fallback,
      forSource,
      mode,
      source,
      destination,
      job,
      keys: noticeTextKeys(status, fallback, forSource, mode),
    };
    if (!existing || (candidate.forSource && !existing.forSource)) grouped.set(id, candidate);
  };
  for (const row of snapshot.rows) {
    const id = row.job || "row:" + row.rid;
    add(id, row.status, row.fallback, row.forSource, row.mode, row.source, row.destination, row.job);
  }
  for (const abort of snapshot.aborts) {
    const id = abort.job || "abort:" + abort.destination + ":" + abort.status;
    add(id, abort.status, false, false, abort.mode, abort.source, abort.destination, abort.job);
  }
  const currentIDs = new Set(grouped.keys());
  const next: Record<string, string> = {};
  for (const id of Object.keys(seen)) {
    if (!currentIDs.has(id)) next[id] = seen[id]!;
  }
  for (const [id, notice] of grouped) {
    const sig = noticeSignature(notice.status, notice.fallback);
    const prior = seen[id];
    next[id] = sig;
    if (!baseline && prior !== sig) notices.push(notice);
  }
  const keys = Object.keys(next);
  for (let i = 0; i < keys.length - MIGRATION_NOTICE_SEEN_CAP; i++) delete next[keys[i]!];
  return { seen: next, notices };
}

function pagePlan(
  page: MigrationPageState,
  status: string,
  key: string,
  fallback: boolean,
  active: boolean,
  forSource: boolean,
  destination: string,
  url: string,
  showOpen: boolean,
  reload: boolean,
): PlaceholderPlan {
  return {
    reload,
    status,
    key,
    fallback,
    active,
    forSource,
    job: page.job,
    source: page.source,
    destination: destination || page.destination,
    mode: page.mode,
    showOpen,
    url,
  };
}

// planPlaceholder decides what a framed migration-state page should show from
// the current rail snapshot. It never navigates: reload is true only when the
// viewed preparing destination became indexed and the same URL now serves the
// real session.
export function planPlaceholder(page: MigrationPageState, snapshot: MigrationRailSnapshot): PlaceholderPlan {
  const completedSourceLink = page.forSource && page.status === "completed" && !!page.destination;
  const current = (reload = false): PlaceholderPlan =>
    pagePlan(
      page,
      page.status,
      page.key,
      page.fallback,
      page.active,
      page.forSource,
      page.destination,
      page.forSource && page.destination ? destinationURL(page.destination) : "",
      completedSourceLink,
      reload,
    );
  if (!page.present) return current();
  const matchesPage = (row: MigrationRowState): boolean => {
    if (page.job && row.job && row.job !== page.job) return false;
    if (page.destination && row.destination && row.destination !== page.destination) return false;
    return true;
  };
  const destRow =
    snapshot.rows.find((row) => !row.forSource && !!page.destination && row.rid === page.destination && matchesPage(row)) ??
    snapshot.rows.find(
      (row) => !row.forSource && !!page.destination && row.destination === page.destination && matchesPage(row),
    ) ??
    null;
  const sourceRow =
    snapshot.rows.find(
      (row) =>
        row.forSource &&
        matchesPage(row) &&
        ((!!row.rid && row.rid === page.source) ||
          (!!row.source && row.source === page.source) ||
          (!!row.destination && row.destination === page.destination)),
    ) ?? null;
  const abort =
    snapshot.aborts.find((item) => {
      if (page.job && item.job) return item.job === page.job;
      if (page.destination && item.destination) return item.destination === page.destination;
      return !!(
        item.source &&
        page.source &&
        item.source === page.source &&
        item.mode &&
        page.mode &&
        item.mode === page.mode
      );
    }) ?? null;

  if (page.forSource) {
    if (sourceRow && sourceRow.status === "completed" && (sourceRow.destination || page.destination)) {
      const destination = sourceRow.destination || page.destination;
      const key = migrationStatusKey("completed", sourceRow.key || (sourceRow.mode === "move" ? "rail.mig.moved" : ""));
      return pagePlan(page, "completed", key, sourceRow.fallback, false, true, destination, destinationURL(destination, sourceRow.url), true, false);
    }
    if (abort && (abort.status === "failed" || abort.status === "canceled")) {
      return pagePlan(page, abort.status, migrationStatusKey(abort.status), false, false, true, page.destination, "", false, false);
    }
    if (sourceRow) {
      return pagePlan(
        page,
        sourceRow.status,
        migrationStatusKey(sourceRow.status, sourceRow.key),
        sourceRow.fallback,
        sourceRow.active,
        true,
        page.destination,
        "",
        false,
        false,
      );
    }
    if (destRow && destRow.status === "completed" && page.destination) {
      const destination = destRow.destination || page.destination;
      return pagePlan(page, "completed", "rail.mig.moved", destRow.fallback, false, true, destination, destinationURL(destination, destRow.url), true, false);
    }
    return current();
  }

  if (abort && (abort.status === "failed" || abort.status === "canceled")) {
    return pagePlan(page, abort.status, migrationStatusKey(abort.status), false, false, false, page.destination, "", false, false);
  }
  if (destRow) {
    const destination = destRow.destination || page.destination;
    const url = destinationURL(destination, destRow.url);
    // An empty migration key on a completed destination row means the
    // destination is indexed (the server clears only the key then). The
    // server serves indexed destinations as real session pages even for
    // mechanical fallback, where migrationNoticeForReply keeps the fallback
    // notice visible. A framed placeholder therefore reloads the same URL
    // once, while a normal page keeps the in-place notice without reloading.
    if (destRow.status === "completed" && !destRow.key) {
      return pagePlan(
        page,
        "completed",
        destRow.fallback ? "rail.mig.completed" : "",
        destRow.fallback,
        false,
        false,
        destination,
        url,
        false,
        page.placeholder,
      );
    }
    return pagePlan(
      page,
      destRow.status,
      migrationStatusKey(destRow.status, destRow.key),
      destRow.fallback,
      destRow.active,
      false,
      destination,
      url,
      false,
      false,
    );
  }
  return current();
}

function setAttr(section: Element, name: string, value: string | null): boolean {
  const current = section.getAttribute(name);
  if (value === null) {
    if (current === null) return false;
    section.removeAttribute(name);
    return true;
  }
  if (current === value) return false;
  section.setAttribute(name, value);
  return true;
}

// applyPlaceholderState updates #migration-state in place, keeping the page
// and its focus alive across status changes. It returns true when anything
// changed. A session page opened before its Move acquired a notice section
// gets one inserted at the top of #grid.
export function applyPlaceholderState(
  doc: Pick<Document, "querySelector" | "createElement">,
  plan: PlaceholderPlan,
  t: (key: string) => string,
): boolean {
  let section = typeof doc.querySelector === "function" ? doc.querySelector("#migration-state") : null;
  if (!section) {
    if (!plan.status) return false;
    const grid = typeof doc.querySelector === "function" ? doc.querySelector("#grid") : null;
    if (!grid || typeof doc.createElement !== "function") return false;
    const created = doc.createElement("section");
    created.className = "migstate";
    created.setAttribute("id", "migration-state");
    created.setAttribute("role", "status");
    created.setAttribute("aria-live", "polite");
    if (grid.firstChild && typeof grid.insertBefore === "function") grid.insertBefore(created, grid.firstChild);
    else grid.appendChild(created);
    section = created;
  }
  let changed = false;
  changed = setAttr(section, "data-migration-status", plan.status || null) || changed;
  changed = setAttr(section, "data-migration-job", plan.job || null) || changed;
  changed = setAttr(section, "data-migration-source", plan.source || null) || changed;
  changed = setAttr(section, "data-migration-destination", plan.destination || null) || changed;
  changed = setAttr(section, "data-migration-mode", plan.mode || null) || changed;
  changed = setAttr(section, "data-migration-key", plan.key || null) || changed;
  changed = setAttr(section, "data-migration-active", plan.active ? "1" : null) || changed;
  changed = setAttr(section, "data-migration-fallback", plan.fallback ? "1" : null) || changed;
  changed = setAttr(section, "data-migration-for-source", plan.forSource ? "1" : null) || changed;

  const key = migrationStatusKey(plan.status, plan.key);
  let chip = section.querySelector(".migst") as HTMLElement | null;
  if (!chip) {
    chip = doc.createElement("span");
    chip.className = "chip migst";
    chip.setAttribute("role", "status");
    const before = section.querySelector(".migfb, .migopen");
    if (before && before.parentNode === section) section.insertBefore(chip, before);
    else section.appendChild(chip);
    changed = true;
  }
  if (chip.getAttribute("data-migration-label") !== key) {
    chip.setAttribute("data-migration-label", key);
    changed = true;
  }
  const chipText = t(clientMigrationKey(key));
  if (chip.textContent !== chipText) {
    chip.textContent = chipText;
    changed = true;
  }

  let fallbackChip = section.querySelector(".migfb") as HTMLElement | null;
  if (plan.fallback) {
    if (!fallbackChip) {
      fallbackChip = doc.createElement("span");
      fallbackChip.className = "chip migfb";
      fallbackChip.setAttribute("role", "status");
      const before = section.querySelector(".migopen");
      if (before && before.parentNode === section) section.insertBefore(fallbackChip, before);
      else section.appendChild(fallbackChip);
      changed = true;
    }
    if (fallbackChip.getAttribute("data-migration-label") !== "rail.mig.fallback") {
      fallbackChip.setAttribute("data-migration-label", "rail.mig.fallback");
      changed = true;
    }
    const fallbackText = t(clientMigrationKey("rail.mig.fallback"));
    if (fallbackChip.textContent !== fallbackText) {
      fallbackChip.textContent = fallbackText;
      changed = true;
    }
  } else if (fallbackChip && fallbackChip.parentNode === section) {
    fallbackChip.parentNode.removeChild(fallbackChip);
    changed = true;
  }

  let open = section.querySelector(".migopen") as HTMLAnchorElement | null;
  if (plan.showOpen && plan.url) {
    if (!open) {
      open = doc.createElement("a");
      open.className = "migopen";
      section.appendChild(open);
      changed = true;
    }
    if (open.getAttribute("href") !== plan.url) {
      open.setAttribute("href", plan.url);
      changed = true;
    }
    const openText = t(clientMigrationKey("rail.mig.open"));
    if (open.textContent !== openText) {
      open.textContent = openText;
      changed = true;
    }
  } else if (open && open.parentNode === section) {
    open.parentNode.removeChild(open);
    changed = true;
  }
  return changed;
}

function parseHTMLRows(doc: Document, html: string): MigrationRowState[] {
  const rows: MigrationRowState[] = [];
  if (typeof html !== "string" || !html || html.indexOf("data-migration-") < 0) return rows;
  const box = doc.createElement("div");
  box.innerHTML = html;
  const els = box.querySelectorAll(".rs");
  for (let i = 0; i < els.length; i++) {
    const el = els[i];
    if (!el) continue;
    const row = readRowState(el);
    if (row) rows.push(row);
  }
  return rows;
}

export function createMigrationLiveController(opts: LiveControllerOptions): MigrationLiveController {
  const doc = opts.doc;
  const root = doc.documentElement;
  const placeholder = !!(root && typeof root.hasAttribute === "function" && root.hasAttribute("data-migration-placeholder"));
  let last: MigrationRailSnapshot | null = null;
  let seen: Record<string, string> = {};
  let reloading = false;

  function showNotices(notices: MigrationNotice[]): void {
    if (!opts.toast) return;
    for (const notice of notices) {
      const text = notice.keys.map((key) => opts.t(clientMigrationKey(key))).filter(Boolean).join(" · ");
      if (!text) continue;
      const kind = notice.status === "failed" || notice.status === "canceled" ? "warn" : notice.fallback ? "notice" : "info";
      opts.toast(text, { kind });
    }
  }

  function activeFrameDocument(): Document | null {
    if (typeof doc.querySelector !== "function") return null;
    let el: HTMLIFrameElement | null = null;
    try {
      el = doc.querySelector("iframe.sframe.on") as HTMLIFrameElement | null;
    } catch (_) {
      return null;
    }
    if (!el) return null;
    try {
      const frameDoc = el.contentDocument || (el.contentWindow && (el.contentWindow as Window & { document?: Document }).document) || null;
      return frameDoc && frameDoc.documentElement ? frameDoc : null;
    } catch (_) {
      return null;
    }
  }

  function syntheticMoveSourcePage(targetDoc: Document, snapshot: MigrationRailSnapshot): MigrationPageState | null {
    const root = targetDoc.documentElement;
    const rid = root && typeof root.getAttribute === "function" ? root.getAttribute("data-rid") || "" : "";
    if (!rid) return null;
    const rank = (row: MigrationRowState): number => {
      if (row.active || row.status === "preparing" || row.status === "summarizing" || row.status === "publishing") return 0;
      return row.status === "completed" ? 1 : 2;
    };
    let row: MigrationRowState | null = null;
    for (const candidate of snapshot.rows) {
      if (!candidate.destination) continue;
      const forRid = candidate.forSource
        ? candidate.rid === rid || candidate.source === rid
        : candidate.mode === "move" && candidate.source === rid;
      if (!forRid) continue;
      if (!row || rank(candidate) < rank(row) || (rank(candidate) === rank(row) && candidate.forSource && !row.forSource)) {
        row = candidate;
      }
    }
    if (!row) return null;
    return {
      present: true,
      placeholder: false,
      status: row.status,
      key: row.key,
      fallback: row.fallback,
      active: row.active,
      forSource: true,
      job: row.job,
      source: rid,
      destination: row.destination,
      mode: row.mode || "move",
    };
  }

  function isCurrentMoveProjection(page: MigrationPageState): boolean {
    return (
      page.active ||
      page.status === "preparing" ||
      page.status === "summarizing" ||
      page.status === "publishing" ||
      page.status === "completed"
    );
  }

  function frameTarget(snapshot: MigrationRailSnapshot): { doc: Document; page: MigrationPageState; own: boolean } | null {
    const own = readPageState(doc);
    if (own.placeholder) return { doc, page: own, own: true };
    if (own.present) {
      // A normal session page can carry an older notice section (for example a
      // canceled/failed Move source notice or a previous destination fallback).
      // Prefer a current Move projection for the same root so retries update
      // that section in place with its own job identity and destination.
      const synthetic = syntheticMoveSourcePage(doc, snapshot);
      const page = synthetic && isCurrentMoveProjection(synthetic) ? synthetic : own;
      return { doc, page, own: true };
    }
    if (placeholder) return null;
    const frameDoc = activeFrameDocument();
    if (!frameDoc) return null;
    const page = readPageState(frameDoc);
    if (page.placeholder) return null;
    const synthetic = syntheticMoveSourcePage(frameDoc, snapshot);
    if (page.present) {
      const preferred = synthetic && isCurrentMoveProjection(synthetic) ? synthetic : page;
      return { doc: frameDoc, page: preferred, own: false };
    }
    if (synthetic) return { doc: frameDoc, page: synthetic, own: false };
    return null;
  }

  function accept(snapshot: MigrationRailSnapshot): void {
    const baseline = last === null;
    const transitions = noticeTransitions(seen, snapshot, baseline);
    seen = transitions.seen;
    last = snapshot;
    const target = frameTarget(snapshot);
    if (target) {
      const plan = planPlaceholder(target.page, snapshot);
      if (plan.reload && target.page.placeholder && target.own) {
        if (!reloading) {
          reloading = true;
          if (opts.reload) opts.reload();
          else {
            const win = doc.defaultView;
            if (win && win.location) win.location.reload();
          }
        }
        return;
      }
      applyPlaceholderState(target.doc, plan, opts.t);
    }
    if (!baseline && transitions.notices.length) showNotices(transitions.notices);
  }

  return {
    isPlaceholder: () => placeholder,
    snapshot: () => last,
    prime(snapshot) {
      last = snapshot;
      const transitions = noticeTransitions({}, snapshot, true);
      seen = transitions.seen;
    },
    railUpdate(update) {
      if (!update || typeof update !== "object") return;
      if (update.kind === "full") {
        if (typeof update.html !== "string") return;
        // A full rail render without migration markup can only remove any
        // previous migration rows/aborts; skip parsing the whole rail DOM.
        if (update.html.indexOf("data-migration-") < 0) {
          accept({ rows: [], aborts: [] });
          return;
        }
        const box = doc.createElement("div");
        box.innerHTML = update.html;
        accept(collectRailSnapshot(box));
        return;
      }
      if (update.kind === "rows") {
        if (!Array.isArray(update.rows)) return;
        const previous = last ?? { rows: [], aborts: [] };
        const changed: MigrationRowState[] = [];
        const removed: string[] = [];
        for (const entry of update.rows) {
          if (!entry || typeof entry.html !== "string") continue;
          const rows = parseHTMLRows(doc, entry.html);
          if (rows.length) changed.push(...rows);
          else if (typeof entry.key === "string" && entry.key) removed.push(entry.key);
        }
        const order = Array.isArray(update.order) ? update.order.filter((id): id is string => typeof id === "string") : previous.rows.map((row) => row.rid);
        accept(mergeRowSnapshot(previous, order, changed, removed));
      }
    },
  };
}
