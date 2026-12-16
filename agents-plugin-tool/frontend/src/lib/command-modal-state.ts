// Pure state machine, 8-prefix parser, hybrid plain-text quick-match ranker,
// keyboard navigation transitions, monotonic async query tracker, and
// draft-only localStorage persistence for the unified Command Search +
// Mini-Assistant Chat modal.

import type {
  MiniFrameDigestSentMessage,
  MiniFrameShortcutMessage,
  MiniFrameStateMessage,
  MiniFrameTurnSettledMessage,
} from "./mini-frame-bridge.ts";

export type PrefixKey = "?" | ">" | "@" | ":" | "#" | "/" | '"' | "!";

export type ModalMode = "hybrid" | "prefix";

export interface PrefixMeta {
  readonly key: PrefixKey;
  readonly labelKey: string;
  readonly descKey: string;
  readonly example: string;
}

// Authoritative 8-prefix table (Decision (2543)=a).
export const PREFIX_TABLE = [
  { key: "?", labelKey: "js.cq.prefix.help.label", descKey: "js.cq.prefix.help.desc", example: "?" },
  { key: ">", labelKey: "js.cq.prefix.commands.label", descKey: "js.cq.prefix.commands.desc", example: ">build" },
  { key: "@", labelKey: "js.cq.prefix.board.label", descKey: "js.cq.prefix.board.desc", example: "@architecture" },
  { key: ":", labelKey: "js.cq.prefix.jump.label", descKey: "js.cq.prefix.jump.desc", example: ":(2541)" },
  { key: "#", labelKey: "js.cq.prefix.conv.label", descKey: "js.cq.prefix.conv.desc", example: "#migration" },
  { key: "/", labelKey: "js.cq.prefix.files.label", descKey: "js.cq.prefix.files.desc", example: "/pages.go" },
  { key: '"', labelKey: "js.cq.prefix.content.label", descKey: "js.cq.prefix.content.desc", example: '"handleMiniChat' },
  { key: "!", labelKey: "js.cq.prefix.tracker.label", descKey: "js.cq.prefix.tracker.desc", example: "!audit" },
] as const satisfies readonly PrefixMeta[];

const PREFIX_SET: ReadonlySet<string> = new Set(PREFIX_TABLE.map((p) => p.key));

export interface ParsedInput {
  readonly raw: string;
  readonly prefix: PrefixKey | null;
  readonly query: string;
  readonly mode: ModalMode;
}

export function isPrefixKey(ch: string): ch is PrefixKey {
  return ch.length === 1 && PREFIX_SET.has(ch);
}

export function parseCommandInput(raw: string): ParsedInput {
  const value = String(raw ?? "");
  const trimmedStart = value.replace(/^\s+/, "");
  const first = trimmedStart.charAt(0);
  if (isPrefixKey(first)) {
    const prefix = first;
    const rest = trimmedStart.slice(1).replace(/^\s+/, "").trimEnd();
    return { raw: value, prefix, query: rest, mode: "prefix" };
  }
  return { raw: value, prefix: null, query: value.trim(), mode: "hybrid" };
}

export function prefixMetaOf(prefix: PrefixKey): PrefixMeta {
  return PREFIX_TABLE.find((p) => p.key === prefix) ?? PREFIX_TABLE[0];
}

export interface FuzzyMatch {
  readonly score: number;
  readonly indices: readonly number[];
}

// Unicode-safe fuzzy scorer supporting exact, word-boundary, prefix, and compact
// subsequence matching.
export function fuzzyScore(text: string, needle: string, compact = false, prepared = false): FuzzyMatch | null {
  const q = prepared ? needle : String(needle ?? "").trim().toLocaleLowerCase();
  if (!q) return { score: 0, indices: [] };
  const raw = String(text ?? "");
  const lower = prepared ? raw : raw.toLocaleLowerCase();
  if (!lower) return null;

  const exactIdx = lower.indexOf(q);
  if (exactIdx >= 0) {
    const indices: number[] = [];
    for (let i = 0; i < q.length; i++) indices.push(exactIdx + i);
    let score = 200 + q.length * 10 - exactIdx * 0.5;
    if (exactIdx === 0) score += 80;
    else if (/[\s/_.:(-]/.test(lower.charAt(exactIdx - 1))) score += 45;
    if (lower.length === q.length) score += 60;
    return { score, indices };
  }

  let qi = 0;
  let score = 0;
  let last = -2;
  const indices: number[] = [];
  for (let i = 0; i < lower.length && qi < q.length; i++) {
    if (lower[i] === q[qi]) {
      indices.push(i);
      if (i === 0) score += 28;
      else if (i === last + 1) score += 20;
      else if (/[\s/_.:(-]/.test(lower.charAt(i - 1))) score += 16;
      else score += 4;
      last = i;
      qi++;
    }
  }
  if (qi < q.length) return null;
  const span = indices.length > 1 ? indices[indices.length - 1]! - indices[0]! + 1 : 1;
  if (compact && span > Math.max(40, q.length * 6)) return null;
  score -= (span - q.length) * 0.6;
  return { score: Math.max(1, score), indices };
}

export type QuickMatchKind =
  | "board-topic"
  | "board-panel"
  | "board-item"
  | "board-entry"
  | "board-answer"
  | "board-body"
  | "command"
  | "setting"
  | "session";

export interface QuickMatchCandidate {
  readonly id: string;
  readonly kind: QuickMatchKind;
  readonly title: string;
  readonly subtitle?: string;
  readonly searchText?: string;
  readonly preparedSearch?: { title: string; extra: string };
  readonly updatedAt?: number;
  readonly payload?: unknown;
}

export interface RankedQuickMatch extends QuickMatchCandidate {
  readonly score: number;
  readonly indices: readonly number[];
}

// Whiteboard topic titles are prioritized first in hybrid plain-text quick
// matches, followed by panels, items, commands, settings, and sessions.
const QUICK_KIND_TIER: Readonly<Record<QuickMatchKind, number>> = {
  "board-topic": 1000,
  "board-panel": 700,
  "board-item": 550,
  "board-entry": 500,
  "board-answer": 480,
  "board-body": 460,
  command: 420,
  setting: 340,
  session: 260,
};

// Orders local and daemon quick matches alike: kind tier, score, then recency.
export function compareQuickMatches(a: RankedQuickMatch, b: RankedQuickMatch): number {
  return (QUICK_KIND_TIER[b.kind] ?? 0) - (QUICK_KIND_TIER[a.kind] ?? 0)
    || b.score - a.score
    || (b.updatedAt ?? 0) - (a.updatedAt ?? 0);
}

// Merges two lists already ordered by `compare` in linear time. The first
// occurrence of an identity wins, so the higher-ranked row survives, and local
// rows win ties.
export function mergeRanked<T extends { readonly id: string }>(
  local: readonly T[],
  remote: readonly T[],
  compare: (a: T, b: T) => number,
): T[] {
  const out: T[] = [];
  const seen = new Set<string>();
  let i = 0;
  let j = 0;
  while (i < local.length || j < remote.length) {
    const takeLocal = j >= remote.length || (i < local.length && compare(local[i]!, remote[j]!) <= 0);
    const next = takeLocal ? local[i++]! : remote[j++]!;
    if (seen.has(next.id)) continue;
    seen.add(next.id);
    out.push(next);
  }
  return out;
}

export function rankQuickMatches(
  query: string,
  candidates: readonly QuickMatchCandidate[],
  limit = 4,
): RankedQuickMatch[] {
  const q = String(query ?? "").trim().toLocaleLowerCase();
  if (!q || limit <= 0) return [];

  const scored: RankedQuickMatch[] = [];
  const seen = new Set<string>();
  for (const cand of candidates) {
    if (!cand || !cand.id || seen.has(cand.id)) continue;
    const titleHit = fuzzyScore(cand.preparedSearch?.title ?? cand.title, q, false, Boolean(cand.preparedSearch));
    const extraHit =
      !titleHit && cand.preparedSearch
        ? fuzzyScore(cand.preparedSearch.extra, q, true, true)
        : !titleHit && cand.searchText
        ? fuzzyScore(cand.searchText, q, true)
        : !titleHit && cand.subtitle
          ? fuzzyScore(cand.subtitle, q, true)
          : null;
    if (!titleHit && !extraHit) continue;
    seen.add(cand.id);
    const tier = QUICK_KIND_TIER[cand.kind] ?? 100;
    const base = titleHit ? titleHit.score + 120 : (extraHit?.score ?? 0);
    scored.push({
      ...cand,
      score: tier + base,
      indices: titleHit ? titleHit.indices : [],
    });
  }

  scored.sort(compareQuickMatches);

  return scored.slice(0, limit);
}

export interface KeyNavInput {
  readonly mode: ModalMode;
  readonly selectedIndex: number;
  readonly itemCount: number;
  readonly key: string;
  readonly text: string;
}

export type KeyNavOutcome =
  | { readonly handled: false; readonly selectedIndex: number }
  | { readonly handled: true; readonly selectedIndex: number; readonly action: "move" }
  | { readonly handled: true; readonly selectedIndex: number; readonly action: "submit-chat"; readonly text: string }
  | { readonly handled: true; readonly selectedIndex: number; readonly action: "pick-quick"; readonly index: number }
  | { readonly handled: true; readonly selectedIndex: number; readonly action: "pick-result"; readonly index: number };

// Keyboard selection & Enter semantics:
// - Hybrid mode starts with selectedIndex === -1 so plain Enter ALWAYS submits
//   to the mini-assistant (even when 0 quick matches exist). ArrowDown enters
//   the quick-match strip (0..N-1) where Enter jumps to the selected match;
//   ArrowUp from 0 returns to -1.
// - Prefix mode navigates the full-body result list with ArrowDown/ArrowUp and
//   Enter executes/jumps to the selected (or first) match. PageDown/PageUp
//   move by RESULT_PAGE so long result lists stay reachable from the keyboard.
const RESULT_PAGE = 10;

export function stepKeyNavigation(input: KeyNavInput): KeyNavOutcome {
  const { mode, itemCount, key, text } = input;
  const cur = Math.max(-1, Math.min(input.selectedIndex, itemCount - 1));

  if (key === "ArrowDown") {
    if (itemCount <= 0) return { handled: false, selectedIndex: -1 };
    const next = cur < itemCount - 1 ? cur + 1 : cur;
    return { handled: true, selectedIndex: next, action: "move" };
  }

  if (key === "ArrowUp") {
    if (cur < 0) return { handled: false, selectedIndex: -1 };
    const next = cur === 0 ? -1 : cur - 1;
    return { handled: true, selectedIndex: next, action: "move" };
  }

  if (mode === "prefix" && itemCount > 0 && (key === "PageDown" || key === "PageUp")) {
    const next = key === "PageDown" ? Math.min(itemCount - 1, cur + RESULT_PAGE) : Math.max(0, cur - RESULT_PAGE);
    return { handled: true, selectedIndex: next, action: "move" };
  }

  if (key === "Enter") {
    if (mode === "hybrid") {
      if (cur >= 0 && cur < itemCount) {
        return { handled: true, selectedIndex: cur, action: "pick-quick", index: cur };
      }
      const prompt = String(text ?? "").trim();
      if (!prompt) return { handled: true, selectedIndex: -1, action: "move" };
      return { handled: true, selectedIndex: -1, action: "submit-chat", text: prompt };
    }
    if (itemCount > 0) {
      const idx = cur >= 0 ? cur : 0;
      return { handled: true, selectedIndex: idx, action: "pick-result", index: idx };
    }
    return { handled: true, selectedIndex: -1, action: "move" };
  }

  return { handled: false, selectedIndex: cur };
}

export interface QueryToken {
  readonly seq: number;
  readonly signal: AbortSignal;
  isCurrent(): boolean;
}

export interface QueryTracker {
  begin(): QueryToken;
  cancel(): void;
  currentSeq(): number;
}

// Monotonic sequence + AbortController guard so stale async responses can never
// overwrite a newer query, prefix switch, or lead switch.
export function createQueryTracker(): QueryTracker {
  let seq = 0;
  let controller: AbortController | null = null;

  function abortCurrent(): void {
    if (controller) {
      try {
        controller.abort();
      } catch {
        // Ignore already-aborted controllers.
      }
      controller = null;
    }
  }

  return {
    begin(): QueryToken {
      abortCurrent();
      const mySeq = ++seq;
      controller = new AbortController();
      return {
        seq: mySeq,
        signal: controller.signal,
        isCurrent(): boolean {
          return mySeq === seq && !controller?.signal.aborted;
        },
      };
    },
    cancel(): void {
      seq++;
      abortCurrent();
    },
    currentSeq(): number {
      return seq;
    },
  };
}

export interface StorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

const DRAFT_PREFIX = "ws.command_modal.draft.";

export interface DraftStore {
  loadDraft(leadRid: string): string;
  saveDraft(leadRid: string, text: string): void;
  clearDraft(leadRid: string): void;
}

// Draft-only persistence: stores ONLY per-lead unsent input text, never
// transcripts or authoritative harness choices.
export function createDraftStore(storage?: StorageLike | null): DraftStore {
  function keyFor(leadRid: string): string {
    return DRAFT_PREFIX + (leadRid || "__default__");
  }

  return {
    loadDraft(leadRid: string): string {
      if (!storage) return "";
      try {
        return storage.getItem(keyFor(leadRid)) ?? "";
      } catch {
        return "";
      }
    },
    saveDraft(leadRid: string, text: string): void {
      if (!storage) return;
      try {
        if (!text) storage.removeItem(keyFor(leadRid));
        else storage.setItem(keyFor(leadRid), text);
      } catch {
        // Ignore quota / private-mode failures.
      }
    },
    clearDraft(leadRid: string): void {
      if (!storage) return;
      try {
        storage.removeItem(keyFor(leadRid));
      } catch {
        // Ignore storage failures.
      }
    },
  };
}

export interface ResettableChatSnapshot {
  readonly hasLead: boolean;
  readonly unsupported: boolean;
  readonly resetPending: boolean;
  readonly hasMiniSession: boolean;
  readonly isActive: boolean;
  readonly isRunning: boolean;
  readonly hasPendingOp: boolean;
}

export function canResetMiniChat(snap: ResettableChatSnapshot): boolean {
  if (!snap.hasLead || snap.unsupported || snap.resetPending) return false;
  return snap.hasMiniSession || snap.isActive || snap.isRunning || snap.hasPendingOp;
}

export type HeldBridgeEvent =
  | { readonly kind: "state"; readonly lead: string; readonly epoch: number; readonly msg: MiniFrameStateMessage }
  | { readonly kind: "turn-settled"; readonly lead: string; readonly epoch: number; readonly msg: MiniFrameTurnSettledMessage }
  | { readonly kind: "digest-sent"; readonly lead: string; readonly epoch: number; readonly msg: MiniFrameDigestSentMessage };

export interface BridgeCallbackHost {
  isResetPending(): boolean;
  isCurrent(lead: string, epoch: number, seq: number): boolean;
  isReplayTarget(lead: string, epoch: number): boolean;
  bumpStateGen(): void;
  applyState(msg: MiniFrameStateMessage): void;
  applyTurnSettled(msg: MiniFrameTurnSettledMessage): void;
  applyDigestSent(msg: MiniFrameDigestSentMessage): void;
  onShortcut(msg: MiniFrameShortcutMessage): void;
  onEscape(): void;
}

export interface BoundBridgeCallbacks {
  onState(msg: MiniFrameStateMessage): void;
  onTurnSettled(msg: MiniFrameTurnSettledMessage): void;
  onDigestSent(msg: MiniFrameDigestSentMessage): void;
  onShortcut(msg: MiniFrameShortcutMessage): void;
  onEscape(): void;
}

export interface BridgeEventHold {
  push(event: HeldBridgeEvent): void;
  drainFor(lead: string, epoch: number): HeldBridgeEvent[];
  bind(lead: string, epoch: number, seq: number, host: BridgeCallbackHost): BoundBridgeCallbacks;
  replay(lead: string, epoch: number, host: BridgeCallbackHost): void;
  discardByEpoch(lead: string, epoch: number): void;
  clear(): void;
  size(): number;
}

/**
 * Buffers read-only mini-frame bridge callbacks arriving while a reset is
 * pending, keyed by originating lead and reset epoch so failed resets can
 * replay them before HTTP waiters release and successful resets discard them.
 */
export function createBridgeEventHold(): BridgeEventHold {
  let held: HeldBridgeEvent[] = [];

  function push(event: HeldBridgeEvent): void {
    if ((event.kind === "state" || event.kind === "turn-settled") && held.length > 0) {
      const last = held[held.length - 1]!;
      if (last.kind === event.kind && last.lead === event.lead && last.epoch === event.epoch) {
        held[held.length - 1] = event;
        return;
      }
    }
    held.push(event);
  }

  function drainFor(lead: string, epoch: number): HeldBridgeEvent[] {
    const matched = held.filter((ev) => ev.lead === lead && ev.epoch === epoch);
    held = [];
    return matched;
  }

  return {
    push,
    drainFor,
    bind(lead: string, epoch: number, seq: number, host: BridgeCallbackHost): BoundBridgeCallbacks {
      return {
        onState(msg) {
          if (!host.isCurrent(lead, epoch, seq)) return;
          if (host.isResetPending()) {
            push({ kind: "state", lead, epoch, msg });
            return;
          }
          host.applyState(msg);
        },
        onTurnSettled(msg) {
          if (!host.isCurrent(lead, epoch, seq)) return;
          if (host.isResetPending()) {
            push({ kind: "turn-settled", lead, epoch, msg });
            return;
          }
          host.applyTurnSettled(msg);
        },
        onDigestSent(msg) {
          if (!host.isCurrent(lead, epoch, seq)) return;
          if (host.isResetPending()) {
            push({ kind: "digest-sent", lead, epoch, msg });
            return;
          }
          host.applyDigestSent(msg);
        },
        onShortcut(msg) {
          if (host.isCurrent(lead, epoch, seq)) host.onShortcut(msg);
        },
        onEscape() {
          if (host.isCurrent(lead, epoch, seq)) host.onEscape();
        },
      };
    },
    replay(lead: string, epoch: number, host: BridgeCallbackHost): void {
      const events = drainFor(lead, epoch);
      if (events.length === 0) return;
      if (events.some((ev) => ev.kind === "state" || ev.kind === "turn-settled")) {
        host.bumpStateGen();
      }
      for (const ev of events) {
        if (!host.isReplayTarget(lead, epoch)) return;
        if (ev.kind === "state") host.applyState(ev.msg);
        else if (ev.kind === "turn-settled") host.applyTurnSettled(ev.msg);
        else host.applyDigestSent(ev.msg);
      }
    },
    discardByEpoch(lead: string, epoch: number): void {
      held = held.filter((ev) => ev.lead === lead && ev.epoch === epoch);
    },
    clear(): void {
      held = [];
    },
    size(): number {
      return held.length;
    },
  };
}
