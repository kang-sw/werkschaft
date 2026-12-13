import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import vm from "node:vm";
import { fileURLToPath } from "node:url";
import {
  isSnapshotProtectedExhausted,
  residencyLedgerFor,
  shouldPauseAutoExpand,
  type WsResidencyLedgerGlobal,
} from "./residency-ledger.ts";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const classicPath = path.resolve(__dirname, "../../../internal/wswhiteboard/assets/residency-ledger.js");
const classicSource = fs.readFileSync(classicPath, "utf8");

function loadClassicLedger(extra: Record<string, unknown> = {}) {
  const resets: Array<() => void> = [];
  const win: Record<string, unknown> = { ...extra };
  const ctx = vm.createContext({
    window: win,
    onSessionReset(fn: () => void) {
      resets.push(fn);
    },
  });
  vm.runInContext(classicSource, ctx);
  const ledger = residencyLedgerFor(win);
  assert.ok(ledger, "classic fragment must publish window.wsResidencyLedger");
  return {
    win,
    ledger,
    runSessionReset() {
      for (const fn of resets) fn();
    },
    reinstall() {
      vm.runInContext(classicSource, ctx);
    },
  };
}

test("absent and inaccessible hosts return null", () => {
  assert.equal(residencyLedgerFor(null), null);
  assert.equal(residencyLedgerFor(undefined), null);
  assert.equal(residencyLedgerFor({}), null);
  assert.equal(
    residencyLedgerFor({
      get wsResidencyLedger(): never {
        throw new Error("cross origin");
      },
    }),
    null,
  );
});

test("classic fragment is idempotent and exposes four explicit counters", () => {
  const { ledger, reinstall } = loadClassicLedger();
  reinstall();
  const snap = ledger.snapshot();
  assert.equal(snap.version, 1);
  assert.equal(snap.connectedNodes.total, 0);
  assert.equal(snap.detachedNodes.total, 0);
  assert.equal(snap.cachedBytes.total, 0);
  assert.equal(snap.protectedResidency.leaseCount, 0);
  assert.equal(snap.frames.mounted, 0);
  assert.equal(snap.exhaustion.any, false);
  assert.equal(ledger.SHARED_OWNERS.openAsk, "open-ask");
  assert.equal(ledger.SHARED_OWNERS.docked, "docked");
  assert.equal(ledger.SHARED_OWNERS.terminal, "terminal");
});

test("honest DOM counting includes template.content and DocumentFragment children", () => {
  const { ledger } = loadClassicLedger();
  const templateNode = {
    nodeType: 1,
    tagName: "TEMPLATE",
    content: {
      nodeType: 11,
      childNodes: [
        { nodeType: 1, childNodes: [{ nodeType: 3 }, { nodeType: 1, childNodes: [] }] },
        { nodeType: 1, childNodes: [] },
      ],
    },
    childNodes: [],
  };
  // 1 (<template>) + 4 nodes inside content fragment = 5
  assert.equal(ledger.countDomNodes(templateNode), 5);
  ledger.beginTransition("swap-1", templateNode);
  assert.equal(ledger.snapshot().detachedNodes.transitions, 5);
  assert.equal(ledger.snapshot().detachedNodes.total, 5);
  ledger.endTransition("swap-1");
  assert.equal(ledger.snapshot().detachedNodes.transitions, 0);
  assert.equal(ledger.snapshot().detachedNodes.total, 0);
});

test("protection leases deduplicate per owner, enforce exhaustion, and fire disposeOwner", () => {
  const { ledger } = loadClassicLedger();
  ledger.configure({ connectedNodes: 1000, frames: 2 });

  const disposed: string[] = [];
  const unsubDispose = ledger.onDisposeOwner((owner) => disposed.push(owner));
  const exhaustionEvents: boolean[] = [];
  const unsubEx = ledger.onExhaustionChange((ex) => exhaustionEvents.push(ex.autoExpandPaused));

  // Two leases on same owner must not double-count nodes.
  const h1 = ledger.acquireLease({ owner: "topic:alpha", surface: "board", reason: "docked", nodes: 600 });
  const h2 = ledger.acquireLease({ owner: "topic:alpha", surface: "board", reason: "open-ask", nodes: 600 });
  assert.equal(ledger.snapshot().protectedResidency.leaseCount, 2);
  assert.equal(ledger.snapshot().protectedResidency.nodes, 600);
  assert.equal(ledger.canAutoExpand("board", 100), true);

  // Second owner pushes protected nodes over ceiling -> exhaustion triggers.
  const h3 = ledger.acquireLease({ owner: "topic:beta", surface: "board", reason: "focus-ime", nodes: 500 });
  const snap = ledger.snapshot();
  assert.equal(snap.protectedResidency.nodes, 1100);
  assert.equal(ledger.isProtectedExhausted("board"), true);
  assert.equal(isSnapshotProtectedExhausted(snap, "board"), true);
  assert.equal(shouldPauseAutoExpand(snap, "board"), true);
  assert.equal(ledger.canAutoExpand("board", 10), false);
  assert.ok(exhaustionEvents.includes(true));

  // Frame exhaustion independently pauses auto-mounting frames.
  ledger.acquireLease({ owner: "frame:1", surface: "frames", reason: "docked", frames: 1 });
  ledger.acquireLease({ owner: "frame:2", surface: "frames", reason: "viewport", frames: 1 });
  assert.equal(ledger.isProtectedExhausted("frames"), true);
  assert.equal(ledger.canAutoExpand("frames", 0, 1), false);

  // disposeOwner releases all leases for owner and notifies subscribers.
  assert.equal(ledger.disposeOwner("topic:alpha"), 2);
  assert.equal(h1.active(), false);
  assert.equal(h2.active(), false);
  assert.equal(h3.active(), true);
  assert.deepEqual(disposed, ["topic:alpha"]);
  assert.equal(ledger.isProtectedExhausted("board"), false);

  unsubDispose();
  unsubEx();
});

test("byte cache tracks UTF-16 bytes, respects droppable=false, and skips protected keys", () => {
  const { ledger } = loadClassicLedger();
  ledger.configure({ cacheBytes: 200 });

  const dropped: string[] = [];
  const boardCache = ledger.createByteCache<string>("board", {
    name: "test-board",
    droppable: true,
    onDrop: (k) => dropped.push(k),
  });
  // Protect topic:a via lease so LRU trim skips it.
  ledger.acquireLease({ owner: "topic:a", surface: "board", reason: "docked", nodes: 10 });
  boardCache.set("a", "x".repeat(40), { owner: "topic:a" }); // 80 bytes
  boardCache.set("b", "y".repeat(40)); // 80 bytes
  boardCache.set("c", "z".repeat(40)); // 80 bytes -> total 240 > 200 -> drops 'b' (not protected 'a')

  assert.equal(boardCache.has("a"), true);
  assert.equal(boardCache.has("b"), false);
  assert.equal(boardCache.has("c"), true);
  assert.deepEqual(dropped, ["b"]);
  assert.equal(ledger.snapshot().cachedBytes.board, 160);

  // Non-droppable standalone whiteboard cache never drops entries even over cacheBytes.
  const wbCache = ledger.createByteCache<string>("whiteboard", {
    name: "test-wb-standalone",
    droppable: false,
  });
  wbCache.set("r1", "a".repeat(80)); // 160 bytes
  wbCache.set("r2", "b".repeat(80)); // 160 bytes
  assert.equal(wbCache.has("r1"), true);
  assert.equal(wbCache.has("r2"), true);
  assert.equal(ledger.snapshot().cachedBytes.whiteboard, 320);
});

test("never-dropped bytes cannot starve droppable caches below their reserve", () => {
  const { ledger } = loadClassicLedger();
  ledger.configure({ cacheBytes: 1000 });
  const rows = ledger.createByteCache<string>("whiteboard", { name: "rows", droppable: false });
  rows.set("r", "x".repeat(2000)); // 4000 bytes, far over cacheBytes, never dropped
  const convo = ledger.createByteCache<string>("conversation", { name: "convo", droppable: true });
  const board = ledger.createByteCache<string>("board", { name: "board", droppable: true });
  convo.set("c1", "c".repeat(50)); // 100 bytes
  assert.equal(convo.has("c1"), true, "the entry just inserted survives non-droppable pressure");
  board.set("b1", "b".repeat(50)); // 100 bytes
  assert.equal(board.has("b1"), true);
  assert.equal(convo.has("c1"), true, "droppable caches within the reserve are kept");
  // Past the reserve (25% of cacheBytes = 250), older droppable entries go first.
  convo.set("c2", "c".repeat(50));
  assert.deepEqual([convo.has("c1"), board.has("b1"), convo.has("c2")], [false, true, true]);
  const snap = ledger.snapshot();
  assert.equal(snap.cachedBytes.nonDroppable, 4000);
  assert.equal(snap.cachedBytes.total, 4200);
  // Droppable bytes alone over cacheBytes may still drop the newest entry.
  convo.set("big", "z".repeat(600)); // 1200 bytes
  assert.equal(convo.has("big"), false);
  assert.equal(rows.has("r"), true);
});

test("incremental protected totals match the snapshot walk and coalesce reconcile notifications", () => {
  const { ledger, runSessionReset } = loadClassicLedger();
  ledger.configure({ connectedNodes: 100, frames: 3 });
  const events: boolean[] = [];
  ledger.onExhaustionChange((ex) => events.push(ex.protectedNodes));
  const agree = (label: string) => {
    const snap = ledger.snapshot();
    const ex = ledger.exhaustionState();
    assert.deepEqual(ex, snap.exhaustion, label);
    assert.equal(ledger.isProtectedExhausted("board"), snap.protectedResidency.nodes >= 100, label);
    assert.equal(ledger.isProtectedExhausted("frames"), snap.protectedResidency.frames >= 3, label);
  };
  const a = ledger.acquireLease({ owner: "o1", surface: "board", reason: "docked", nodes: 40 });
  ledger.acquireLease({ owner: "o1", surface: "board", reason: "open-ask", nodes: 70 });
  agree("owner max");
  a.update({ nodes: 90 });
  agree("update raises owner max");
  ledger.acquireLease({ owner: "o2", surface: "frames", reason: "viewport", frames: 3, persistent: true });
  agree("frames");
  // Re-acquiring an id under a new owner moves its contribution.
  ledger.acquireLease({ id: a.id, owner: "o3", surface: "board", reason: "docked", nodes: 5 });
  agree("owner change");
  events.length = 0;
  ledger.syncOwnerLeases("o4", "board", [
    { reason: "focus-ime", nodes: 60 },
    { reason: "selection", nodes: 60 },
    { reason: "terminal", nodes: 60 },
  ]);
  assert.deepEqual(events, [true], "a reconcile notifies once, after all its leases");
  agree("sync");
  ledger.syncOwnerLeases("o4", "board", []);
  agree("sync release");
  ledger.releaseSurface("board");
  agree("surface release");
  runSessionReset();
  agree("reset keeps persistent frames lease");
  assert.equal(ledger.exhaustionState().protectedFrames, true);
  ledger.disposeOwner("o2");
  agree("empty");
  assert.equal(ledger.snapshot().protectedResidency.nodes, 0);
});

test("session reset clears transient state while preserving persistent leases and listeners", () => {
  const { ledger, runSessionReset } = loadClassicLedger();
  const cache = ledger.createByteCache<string>("conversation", { name: "convo-cache" });
  cache.set("k1", "hello");
  ledger.setSurfaceItemNodes("board", "t1", 300);
  ledger.setFrameMounted("f1", true);
  ledger.beginTransition("tr1", 25);
  ledger.acquireLease({ owner: "tmp", surface: "board", reason: "viewport", nodes: 100 });
  ledger.acquireLease({ owner: "docked", surface: "board", reason: "docked", nodes: 50, persistent: true });

  const disposed: string[] = [];
  ledger.onDisposeOwner((o) => disposed.push(o));

  runSessionReset();

  const snap = ledger.snapshot();
  assert.equal(snap.connectedNodes.total, 0);
  assert.equal(snap.detachedNodes.total, 0);
  assert.equal(snap.cachedBytes.total, 0);
  assert.equal(snap.frames.mounted, 0);
  assert.equal(snap.protectedResidency.leaseCount, 1);
  assert.equal(ledger.hasLease("docked", "docked"), true);

  // Dispose listener survives session reset.
  ledger.disposeOwner("docked");
  assert.deepEqual(disposed, ["docked"]);
  // Type guard sanity check.
  const typed: WsResidencyLedgerGlobal = ledger;
  assert.equal(typed.version, 1);
});
