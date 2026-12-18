export const LOCK_TRACE_FILE_NAME = "lock-monitor-trace.md";
export const LOCK_TRACE_MAX_BYTES = 10 * 1024 * 1024;

export type LockItemKind = "active" | "queued" | "history";

export interface LockSlotView {
  readonly key: string;
  readonly lane?: string;
  readonly slot_index?: number;
  readonly base_capacity?: number;
  readonly capacity?: number;
  readonly retired?: boolean;
}

export interface LockHostView {
  readonly id: string;
  readonly name?: string;
  readonly domain?: string;
  readonly status?: string;
  readonly retired?: boolean;
  readonly slots?: readonly LockSlotView[];
}

export interface LockFetchStatus {
  readonly state?: string;
  readonly missing?: readonly string[];
  readonly error?: string;
}

export interface LockItem {
  readonly attempt_id: string;
  readonly host_id: string;
  readonly slot?: string;
  readonly lane?: string;
  readonly requested_lane?: string;
  readonly lane_fallback?: boolean;
  readonly slot_index?: number;
  readonly slots?: readonly number[];
  readonly tier?: string;
  readonly capacity?: number;
  readonly exclusive?: boolean;
  readonly priority?: string;
  readonly job_breakaway?: boolean;
  readonly state?: string;
  readonly outcome?: string;
  readonly short_label?: string;
  readonly command?: string;
  readonly cwd?: string;
  readonly pid?: number;
  readonly liveness?: string;
  readonly suspected?: boolean;
  readonly external?: boolean;
  readonly exec_id?: string;
  readonly owner?: string;
  readonly profile?: string;
  readonly started_at?: number;
  readonly enqueued_at?: number;
  readonly seen_at?: number;
  readonly finished_at?: number;
  readonly duration_ms?: number;
  readonly timeout_sec?: number;
  readonly queue_position?: number;
  readonly eta?: string;
  readonly exit_code?: number | null;
  readonly signal?: string;
  readonly notice?: string;
  readonly reason?: string;
  readonly fetch_status?: LockFetchStatus | null;
}

export interface LockViewSnapshot {
  readonly hosts?: readonly LockHostView[];
  readonly active?: readonly LockItem[];
  readonly queued?: readonly LockItem[];
  readonly history?: readonly LockItem[];
}

export type LockTraceMatchFn = (kind: LockItemKind, item: LockItem, hostName: string) => boolean;
export type LockTraceHiddenFn = (hostId: string, slotKey: string | null) => boolean;

export interface LockTraceDumpInput {
  readonly view: LockViewSnapshot | null | undefined;
  readonly filter: string;
  readonly q: string;
  readonly from: number;
  readonly to: number;
  readonly follow: boolean;
  readonly sel: string;
  readonly now: number;
  readonly match: LockTraceMatchFn;
  readonly hidden: LockTraceHiddenFn;
  readonly maxBytes?: number;
}

export interface LockTraceDumpResult {
  readonly name: string;
  readonly text: string;
  readonly rows: number;
  readonly excluded: number;
  readonly truncated: number;
}

function compareText(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

export function utf8ByteLength(text: string): number {
  let bytes = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    if (code <= 0x7f) {
      bytes += 1;
    } else if (code <= 0x7ff) {
      bytes += 2;
    } else if (code >= 0xd800 && code <= 0xdbff && i + 1 < text.length) {
      const next = text.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        bytes += 4;
        i++;
      } else {
        bytes += 3;
      }
    } else {
      bytes += 3;
    }
  }
  return bytes;
}

function truncateUtf8(text: string, maxBytes: number): string {
  if (maxBytes <= 0) return "";
  let bytes = 0;
  let end = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    let step = 3;
    let units = 1;
    if (code <= 0x7f) {
      step = 1;
    } else if (code <= 0x7ff) {
      step = 2;
    } else if (code >= 0xd800 && code <= 0xdbff && i + 1 < text.length) {
      const next = text.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        step = 4;
        units = 2;
      }
    }
    if (bytes + step > maxBytes) break;
    bytes += step;
    end = i + units;
    if (units === 2) i++;
  }
  return text.slice(0, end);
}

function fmtIso(ms: number | undefined): string {
  if (typeof ms !== "number" || !Number.isFinite(ms) || ms <= 0) return "";
  return new Date(ms).toISOString();
}

function fmtDuration(ms: number): string {
  const clamped = Math.max(0, Math.round(ms));
  if (clamped < 1000) return `${clamped}ms`;
  const totalSec = clamped / 1000;
  if (totalSec < 60) {
    return `${totalSec >= 10 ? Math.round(totalSec) : totalSec.toFixed(1)}s`;
  }
  const sec = Math.floor(totalSec);
  const mins = Math.floor(sec / 60);
  const remSec = sec % 60;
  if (mins < 60) {
    return remSec > 0 ? `${mins}m${String(remSec).padStart(2, "0")}s` : `${mins}m`;
  }
  const hours = Math.floor(mins / 60);
  const remMin = mins % 60;
  return remMin > 0 ? `${hours}h${String(remMin).padStart(2, "0")}m` : `${hours}h`;
}

function cleanInline(value: string | undefined, maxLen = 0): string {
  const s = String(value ?? "").replace(/[\r\n\t]+/g, " ").trim();
  if (maxLen > 0 && s.length > maxLen) {
    return `${s.slice(0, Math.max(1, maxLen - 1))}…`;
  }
  return s;
}

function codeSpan(value: string): string {
  let ticks = "`";
  while (value.includes(ticks)) {
    ticks += "`";
  }
  const pad = value.startsWith("`") || value.endsWith("`") ? " " : "";
  return `${ticks}${pad}${value}${pad}${ticks}`;
}

function effectiveLane(item: LockItem): string {
  return item.lane || item.slot || "";
}

function itemStartTime(kind: LockItemKind, item: LockItem): number {
  if (kind === "active") return item.started_at || item.seen_at || item.enqueued_at || 0;
  if (kind === "queued") return item.enqueued_at || 0;
  return item.started_at || item.enqueued_at || item.finished_at || 0;
}

function isInWindow(kind: LockItemKind, item: LockItem, from: number, to: number, now: number): boolean {
  if (kind === "queued") return true;
  if (kind === "active") {
    const started = item.started_at || item.seen_at || now;
    return now >= from && started <= to;
  }
  const start = item.started_at || item.enqueued_at || item.finished_at || 0;
  const end = item.finished_at || start;
  return start > 0 && end > from && start < to;
}

interface IndexedItem {
  readonly kind: LockItemKind;
  readonly item: LockItem;
  readonly hostName: string;
}

function compareItems(a: IndexedItem, b: IndexedItem): number {
  const byHostName = compareText(a.hostName, b.hostName);
  if (byHostName !== 0) return byHostName;
  const byHostId = compareText(a.item.host_id || "", b.item.host_id || "");
  if (byHostId !== 0) return byHostId;
  const byLane = compareText(effectiveLane(a.item), effectiveLane(b.item));
  if (byLane !== 0) return byLane;
  const byTime = itemStartTime(a.kind, a.item) - itemStartTime(b.kind, b.item);
  if (byTime !== 0) return byTime;
  return compareText(a.item.attempt_id || "", b.item.attempt_id || "");
}

function historyAgeTime(entry: IndexedItem): number {
  return entry.item.finished_at || entry.item.started_at || entry.item.enqueued_at || 0;
}

function compareHistoryByAge(a: IndexedItem, b: IndexedItem): number {
  const byAge = historyAgeTime(a) - historyAgeTime(b);
  if (byAge !== 0) return byAge;
  return compareItems(a, b);
}

interface LaneSummary {
  readonly lane: string;
  capacity: number;
  baseCapacity: number;
  liveSlots: number;
  retiredSlots: number;
}

function renderHostsSection(hosts: readonly LockHostView[]): string {
  const sortedHosts = [...hosts].sort((a, b) => {
    const aLocal = a.id === "local" ? 0 : 1;
    const bLocal = b.id === "local" ? 0 : 1;
    if (aLocal !== bLocal) return aLocal - bLocal;
    const byName = compareText(a.name || a.id, b.name || b.id);
    if (byName !== 0) return byName;
    return compareText(a.id, b.id);
  });

  const lines: string[] = ["## Hosts"];
  if (sortedHosts.length === 0) {
    lines.push("- (none)");
    return lines.join("\n");
  }

  for (const host of sortedHosts) {
    const name = host.name || host.id;
    const attrs: string[] = [`id=${host.id}`];
    if (host.domain) attrs.push(`domain=${host.domain}`);
    if (host.status) attrs.push(`status=${host.status}`);
    if (host.retired) attrs.push("retired=true");
    lines.push(`- **${cleanInline(name)}** (${attrs.join(", ")})`);

    const byLane = new Map<string, LaneSummary>();
    for (const sl of host.slots ?? []) {
      const lane = sl.lane || sl.key;
      let summary = byLane.get(lane);
      if (!summary) {
        summary = { lane, capacity: 0, baseCapacity: 0, liveSlots: 0, retiredSlots: 0 };
        byLane.set(lane, summary);
      }
      if (sl.retired || host.retired) {
        summary.retiredSlots += 1;
      } else {
        summary.liveSlots += 1;
        if ((sl.capacity ?? 0) > summary.capacity) {
          summary.capacity = sl.capacity ?? 0;
        }
        if ((sl.base_capacity ?? 0) > summary.baseCapacity) {
          summary.baseCapacity = sl.base_capacity ?? 0;
        }
      }
    }

    const lanes = [...byLane.values()].sort((a, b) => compareText(a.lane, b.lane));
    for (const ls of lanes) {
      const cap = ls.liveSlots > 0 ? Math.max(ls.capacity, ls.liveSlots) : 0;
      const parts: string[] = [];
      if (cap > 0) parts.push(`capacity=${cap}`);
      if (ls.baseCapacity > 0) {
        parts.push(ls.baseCapacity < cap ? `base_capacity=${ls.baseCapacity} (elastic)` : `base_capacity=${ls.baseCapacity}`);
      }
      if (ls.retiredSlots > 0) {
        parts.push(ls.liveSlots === 0 ? `retired (${ls.retiredSlots} slots)` : `retired_slots=${ls.retiredSlots}`);
      }
      lines.push(`  - lane ${codeSpan(ls.lane)}: ${parts.join(", ") || "capacity=0"}`);
    }
  }
  return lines.join("\n");
}

function renderItemBlock(entry: IndexedItem, now: number, cmdLimit = 0): string {
  const { kind, item, hostName } = entry;
  const lane = effectiveLane(item);
  const hostLabel = hostName && hostName !== item.host_id ? `${hostName} (${item.host_id})` : item.host_id;
  const headerBits: string[] = [
    `attempt=${codeSpan(item.attempt_id)}`,
    `host=${codeSpan(hostLabel)}`,
    `lane=${codeSpan(lane)}`,
  ];
  if (item.lane_fallback && item.requested_lane) {
    headerBits.push(`requested_lane=${codeSpan(item.requested_lane)} (not in lane profile; default fallback)`);
  }
  if (item.slot && item.slot !== lane) {
    headerBits.push(`slot=${codeSpan(item.slot)}`);
  }
  if (item.exclusive) {
    const slotSpan = item.slots && item.slots.length > 1
      ? ` (#${item.slots[0]}..#${item.slots[item.slots.length - 1]})`
      : "";
    headerBits.push(`exclusive=true${slotSpan}`);
  }
  if (item.tier) {
    headerBits.push(`tier=${item.tier}`);
  }
  if (item.priority === "user") {
    headerBits.push("priority=user");
  }
  if (item.job_breakaway) {
    headerBits.push("job_breakaway=true");
  }

  if (kind === "active") {
    const st = item.suspected ? "suspect" : item.state || "running";
    headerBits.push(`state=${st}`);
  } else if (kind === "queued") {
    headerBits.push(item.queue_position ? `state=queued (#${item.queue_position})` : "state=queued");
    if (item.eta) headerBits.push(`eta=${cleanInline(item.eta)}`);
  } else {
    headerBits.push(`outcome=${item.outcome || "unknown"}`);
    if (item.exit_code != null) {
      headerBits.push(`exit_code=${item.exit_code}`);
    }
    if (item.signal) {
      headerBits.push(`signal=${cleanInline(item.signal)}`);
    }
  }

  const lines: string[] = [`- ${headerBits.join(" | ")}`];

  const timing: string[] = [];
  const enq = fmtIso(item.enqueued_at);
  const startedTs = item.started_at || (kind === "active" ? item.seen_at : 0) || 0;
  const stIso = fmtIso(startedTs);
  const finIso = fmtIso(item.finished_at);
  if (enq) timing.push(`enqueued=${enq}`);
  if (stIso) timing.push(`started=${stIso}`);
  if (finIso) timing.push(`finished=${finIso}`);

  if (kind === "queued" && item.enqueued_at) {
    timing.push(`wait=${fmtDuration(Math.max(0, now - item.enqueued_at))}`);
  } else if (item.enqueued_at && startedTs && startedTs >= item.enqueued_at) {
    timing.push(`wait=${fmtDuration(startedTs - item.enqueued_at)}`);
  } else if (kind === "history" && item.enqueued_at && !startedTs && item.finished_at && item.finished_at >= item.enqueued_at) {
    timing.push(`wait=${fmtDuration(item.finished_at - item.enqueued_at)}`);
  }

  if (kind === "active" && startedTs) {
    timing.push(`run=${fmtDuration(Math.max(0, now - startedTs))}`);
  } else if (kind === "history") {
    const rawDur = typeof item.duration_ms === "number" && Number.isFinite(item.duration_ms)
      ? item.duration_ms
      : item.finished_at && startedTs
        ? Math.max(0, item.finished_at - startedTs)
        : null;
    const dur = rawDur != null && (startedTs > 0 || rawDur > 0) ? rawDur : null;
    if (dur != null) timing.push(`run=${fmtDuration(dur)}`);
  }

  if (item.timeout_sec && item.timeout_sec > 0) {
    timing.push(`timeout=${item.timeout_sec}s`);
  }
  if (timing.length > 0) {
    lines.push(`  - timing: ${timing.join(", ")}`);
  }

  const meta: string[] = [];
  if (item.owner) meta.push(`owner=${codeSpan(cleanInline(item.owner))}`);
  if (item.exec_id) meta.push(`exec_id=${codeSpan(cleanInline(item.exec_id))}`);
  if (item.pid && item.pid > 0) meta.push(`pid=${item.pid}`);
  if (item.external) meta.push("external=true");
  if (item.cwd) meta.push(`cwd=${codeSpan(cleanInline(item.cwd, cmdLimit))}`);
  if (meta.length > 0) {
    lines.push(`  - context: ${meta.join(", ")}`);
  }

  const command = item.command;
  if (command) {
    lines.push(`  - command: ${codeSpan(cleanInline(command, cmdLimit))}`);
  }

  const note = item.notice || item.reason;
  if (note) {
    lines.push(`  - note: ${cleanInline(note, cmdLimit)}`);
  }
  if (item.fetch_status && item.fetch_status.state) {
    const fsParts = [`state=${item.fetch_status.state}`];
    if (item.fetch_status.missing && item.fetch_status.missing.length > 0) {
      fsParts.push(`missing=${item.fetch_status.missing.length}`);
    }
    if (item.fetch_status.error) {
      fsParts.push(`error=${cleanInline(item.fetch_status.error, cmdLimit)}`);
    }
    lines.push(`  - fetch: ${fsParts.join(", ")}`);
  }

  return lines.join("\n");
}

function renderDocument(
  input: LockTraceDumpInput,
  hostsSection: string,
  active: readonly string[],
  queued: readonly string[],
  history: readonly string[],
  excluded: number,
  truncatedHistory: number,
  maxBytes: number,
  historyCount = history.length,
): string {
  const totalShown = active.length + queued.length + historyCount;
  const header: string[] = [
    "# Lock Monitor Trace",
    "",
    `- generated_at: ${fmtIso(input.now) || new Date(0).toISOString()}`,
    `- window: ${fmtIso(input.from)} .. ${fmtIso(input.to)} (follow: ${input.follow ? "true" : "false"})`,
    `- filter: ${input.filter || "all"}`,
    `- query: ${input.q.trim() ? codeSpan(cleanInline(input.q)) : "(none)"}`,
    `- selected: ${input.sel ? codeSpan(input.sel) : "(none)"}`,
    `- visible_rows: ${totalShown} (active: ${active.length}, queued: ${queued.length}, history: ${historyCount})`,
    `- excluded_dimmed: ${excluded}`,
  ];
  if (truncatedHistory > 0) {
    header.push(`- truncated_history_rows: ${truncatedHistory} (oldest history rows omitted to stay under ${maxBytes} bytes)`);
  }

  const sections: string[] = [header.join("\n"), hostsSection];

  const activeLines = [`## Active (${active.length})`];
  if (active.length === 0) activeLines.push("- (none)");
  else for (const block of active) activeLines.push(block);
  sections.push(activeLines.join("\n"));

  const queuedLines = [`## Queued (${queued.length})`];
  if (queued.length === 0) queuedLines.push("- (none)");
  else for (const block of queued) queuedLines.push(block);
  sections.push(queuedLines.join("\n"));

  const histTitle = truncatedHistory > 0
    ? `## History (${historyCount} shown, ${truncatedHistory} oldest omitted)`
    : `## History (${historyCount})`;
  const histLines = [histTitle];
  if (history.length === 0) {
    histLines.push(truncatedHistory > 0
      ? `- (${truncatedHistory} oldest history rows omitted to fit the ${maxBytes}-byte trace limit)`
      : "- (none)");
  } else {
    for (const block of history) histLines.push(block);
    if (truncatedHistory > 0) {
      histLines.push(`- ... (${truncatedHistory} oldest history rows omitted to fit the ${maxBytes}-byte trace limit)`);
    }
  }
  sections.push(histLines.join("\n"));

  return `${sections.join("\n\n")}\n`;
}

export function buildLockTraceDump(input: LockTraceDumpInput): LockTraceDumpResult {
  const view = input.view;
  const maxBytes = typeof input.maxBytes === "number" && Number.isFinite(input.maxBytes) && input.maxBytes > 0
    ? Math.floor(input.maxBytes)
    : LOCK_TRACE_MAX_BYTES;

  const hosts = view?.hosts ?? [];
  const hostNames = new Map<string, string>();
  for (const h of hosts) {
    hostNames.set(h.id, h.name || h.id);
  }
  const resolveHost = (hostId: string): string => hostNames.get(hostId) || hostId || "";

  const active: IndexedItem[] = [];
  const queued: IndexedItem[] = [];
  const history: IndexedItem[] = [];
  let excluded = 0;

  const collect = (kind: LockItemKind, list: readonly LockItem[] | undefined, target: IndexedItem[]): void => {
    for (const item of list ?? []) {
      if (!isInWindow(kind, item, input.from, input.to, input.now)) continue;
      if (input.hidden(item.host_id || "", item.slot ?? null)) continue;
      const hName = resolveHost(item.host_id || "");
      if (!input.match(kind, item, hName)) {
        excluded += 1;
        continue;
      }
      target.push({ kind, item, hostName: hName });
    }
  };

  collect("active", view?.active, active);
  collect("queued", view?.queued, queued);
  collect("history", view?.history, history);

  active.sort(compareItems);
  queued.sort(compareItems);
  const hostsSection = renderHostsSection(hosts);
  const activeBlocks = active.map(entry => renderItemBlock(entry, input.now));
  const queuedBlocks = queued.map(entry => renderItemBlock(entry, input.now));
  const fixedBytes = utf8ByteLength(hostsSection)
    + activeBlocks.reduce((sum, block) => sum + utf8ByteLength(block), 0)
    + queuedBlocks.reduce((sum, block) => sum + utf8ByteLength(block), 0);
  const framingBytes = (truncated: number, count: number): number =>
    utf8ByteLength(renderDocument(input, "", activeBlocks.map(() => ""),
      queuedBlocks.map(() => ""), count > 0 ? [""] : [], excluded, truncated, maxBytes, count)) - (count > 0 ? 1 : 0);
  const fullBudget = maxBytes - fixedBytes - framingBytes(0, history.length);
  const reservedBudget = maxBytes - fixedBytes - framingBytes(history.length, history.length);
  const kept: { entry: IndexedItem; block: string; bytes: number }[] = [];
  let used = 0;
  history.sort((a, b) => compareHistoryByAge(b, a));
  for (const entry of history) {
    const block = renderItemBlock(entry, input.now);
    const bytes = utf8ByteLength(block) + 1;
    if (used + bytes > fullBudget) break;
    kept.push({ entry, block, bytes });
    used += bytes;
  }
  // Fully fitting documents keep their original bytes. Overflow reserves maximum
  // count widths for the omission lines; this may omit one extra boundary row.
  if (kept.length < history.length) {
    while (kept.length > 0 && used > reservedBudget) used -= kept.pop()!.bytes;
  }
  const truncated = history.length - kept.length;
  if (used <= (truncated > 0 ? reservedBudget : fullBudget)) {
    kept.sort((a, b) => compareItems(a.entry, b.entry));
    return {
      name: LOCK_TRACE_FILE_NAME,
      text: renderDocument(input, hostsSection, activeBlocks, queuedBlocks,
        kept.map(pair => pair.block), excluded, truncated, maxBytes),
      rows: active.length + queued.length + history.length,
      excluded,
      truncated,
    };
  }

  // Fallback when active/queued rows alone exceed maxBytes: cap long strings, then hard-trim UTF-8 safely.
  let compact = renderDocument(input, hostsSection, active.map(entry => renderItemBlock(entry, input.now, 240)),
    queued.map(entry => renderItemBlock(entry, input.now, 240)), [], excluded, history.length, maxBytes);
  if (utf8ByteLength(compact) > maxBytes) {
    const note = `\n\n[truncated to fit ${maxBytes}-byte limit]\n`;
    const budget = Math.max(0, maxBytes - utf8ByteLength(note));
    compact = budget > 0 ? `${truncateUtf8(compact, budget)}${note}` : truncateUtf8(compact, maxBytes);
  }
  return {
    name: LOCK_TRACE_FILE_NAME,
    text: compact,
    rows: active.length + queued.length + history.length,
    excluded,
    truncated: history.length,
  };
}
