import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import vm from "node:vm";
import { createBoardJson } from "../board-json.ts";
import { fileURLToPath } from "node:url";
import { createRequire } from "node:module";

import {
  assembleBoard,
  assembleNode,
  assembleTopic,
  validateTh,
} from "./assemble.ts";
import {
  createBoardJsonState,
  DEFAULT_UNPROTECTED_MAX_BYTES,
  DEFAULT_UNPROTECTED_MAX_ENTRIES,
  estimateFragmentBytes,
  type BoardJsonState,
} from "./state.ts";
import type {
  BoardJsonDelta,
  BoardJsonSnapshot,
  NodeProjection,
  RenderedFragment,
  TopicProjection,
} from "./types.ts";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const GOLDEN_PATH = path.join(__dirname, "testdata", "golden-steps.json");

function frag(hash: string, html: string, kind: RenderedFragment["kind"] = "node"): RenderedFragment {
  return { hash, kind, html };
}

function makeTopic(
  name: string,
  th: string,
  rootRef: string,
  headRef: string,
  extraNodes?: Record<string, NodeProjection>,
  headlineRef?: string,
): TopicProjection {
  const nodes: Record<string, NodeProjection> = {
    topic: {
      kind: "topic",
      ref: rootRef,
      match: "section.topic",
      children: ["head", ...Object.keys(extraNodes ?? {})],
    },
    head: {
      kind: "head",
      ref: headRef,
      match: ".tophead",
    },
    ...extraNodes,
  };
  return {
    name,
    label: name,
    state: "discussing",
    updated_at: "2026-12-01T09:00:00Z",
    ...(headlineRef ? { headline_ref: headlineRef } : {}),
    counts: { open: 0, answered: 0, held: 0, ack: 0 },
    relations: { agents: [], tickets: [], topics: [], deps: [] },
    th,
    after: "\n",
    root: "topic",
    nodes,
    entries_order: [],
    entries: {},
    items_order: [],
    items: {},
    settled_items: [],
    pairings: {},
  };
}

function makeBaselineSnapshot(): BoardJsonSnapshot {
  return {
    rev: "bj1:rev0",
    board_shell: {
      ref: "f_shell0",
      mermaid: false,
      math: false,
      count_policy: 0,
      count_acks: 0,
      lazy_history: true,
    },
    topic_order: ["alpha"],
    topics: {
      alpha: makeTopic(
        "alpha",
        "0123456789abcdef",
        "f_topic_a",
        "f_head_a0",
        {
          doc: {
            kind: "doc",
            ref: "f_doc_a",
            match: ".tdoc",
            slots: ["f_slot_a0"],
          },
        },
        "f_headline_a0",
      ),
    },
    content_dict: {
      f_shell0: frag("f_shell0", `<div class="shell">v0</div>`),
      f_topic_a: frag("f_topic_a", `<section class="topic" data-topic="alpha"><wb-children></wb-children></section>`),
      f_head_a0: frag("f_head_a0", `<header class="tophead">Alpha $& $$ v0</header>`),
      f_doc_a: frag("f_doc_a", `<div class="tdoc"><div class="doc-body"><wb-frag data-ref="f_slot_a0"></wb-frag></div></div>`),
      f_slot_a0: frag("f_slot_a0", `<p>Body $1 $$ v0</p>`, "block"),
      f_headline_a0: frag("f_headline_a0", `<span>Headline v0</span>`, "inline"),
    },
  };
}

function renderBoard(state: BoardJsonState): string {
  const shell = state.shell();
  assert.ok(shell);
  return assembleBoard({ shell, order: state.order(), topics: state.topics() }, state.dict());
}

test("assemble inserts validated data-th and preserves literal dollar sequences", () => {
  assert.equal(validateTh("0123456789abcdef"), "0123456789abcdef");
  assert.throws(() => validateTh("0123456789ABCDEF"), RangeError);
  assert.throws(() => validateTh("short"), RangeError);

  const state = createBoardJsonState();
  const snap = makeBaselineSnapshot();
  assert.deepEqual(state.applySnapshot(snap), { ok: true, rev: "bj1:rev0", topics: ["alpha"] });

  const topic = state.topic("alpha");
  assert.ok(topic);
  const topicHtml = assembleTopic(topic, state.dict());
  assert.equal(
    topicHtml,
    `<section class="topic" data-topic="alpha" data-th="0123456789abcdef"><header class="tophead">Alpha $& $$ v0</header><div class="tdoc"><div class="doc-body"><p>Body $1 $$ v0</p></div></div></section>`,
  );

  const boardHtml = renderBoard(state);
  assert.equal(boardHtml, `${topicHtml}\n<div class="shell">v0</div>`);

  const docHtml = assembleNode(topic, state.dict(), "doc");
  assert.equal(docHtml, `<div class="tdoc"><div class="doc-body"><p>Body $1 $$ v0</p></div></div>`);
});

test("atomic snapshot rejection leaves prior state completely untouched", () => {
  const state = createBoardJsonState();
  const base = makeBaselineSnapshot();
  assert.equal(state.applySnapshot(base).ok, true);
  const beforeBoard = renderBoard(state);
  const beforeDictEntries = state.stats().dictEntries;

  const badCases: Array<{ name: string; mutate: (s: BoardJsonSnapshot) => void; reason: string }> = [
    {
      name: "missing shell fragment",
      mutate: (s) => {
        delete s.content_dict["f_shell0"];
      },
      reason: "missing_fragment",
    },
    {
      name: "missing slot fragment",
      mutate: (s) => {
        delete s.content_dict["f_slot_a0"];
      },
      reason: "missing_fragment",
    },
    {
      name: "missing headline_ref fragment",
      mutate: (s) => {
        delete s.content_dict["f_headline_a0"];
      },
      reason: "missing_fragment",
    },
    {
      name: "invalid th",
      mutate: (s) => {
        s.topics["alpha"]!.th = "not-a-valid-th!";
      },
      reason: "invalid_topic",
    },
    {
      name: "inconsistent topic_order",
      mutate: (s) => {
        s.topic_order = ["alpha", "ghost"];
      },
      reason: "inconsistent_order",
    },
    {
      name: "duplicate topic_order",
      mutate: (s) => {
        s.topic_order = ["alpha", "alpha"];
      },
      reason: "inconsistent_order",
    },
    {
      name: "shell fragment missing children marker",
      mutate: (s) => {
        s.content_dict["f_topic_a"] = frag("f_topic_a", `<section class="topic"></section>`);
      },
      reason: "invalid_topic",
    },
  ];

  for (const tc of badCases) {
    const candidate = structuredClone(base);
    candidate.rev = "bj1:bad";
    tc.mutate(candidate);
    const res = state.applySnapshot(candidate);
    assert.equal(res.ok, false, tc.name);
    if (!res.ok) {
      assert.equal(res.reason, tc.reason, tc.name);
    }
    assert.equal(state.rev(), "bj1:rev0", `rev untouched after ${tc.name}`);
    assert.deepEqual(state.order(), ["alpha"], `order untouched after ${tc.name}`);
    assert.equal(renderBoard(state), beforeBoard, `assembled board untouched after ${tc.name}`);
    assert.equal(state.stats().dictEntries, beforeDictEntries, `dict entries untouched after ${tc.name}`);
  }
  assert.equal(state.stats().rejectedSnapshots, badCases.length);
});

test("atomic delta rejection leaves canonical state and dict completely untouched", () => {
  const empty = createBoardJsonState();
  const noBase = empty.applyDelta({ base_rev: "bj1:rev0", rev: "bj1:rev1" });
  assert.equal(noBase.ok, false);
  if (!noBase.ok) assert.equal(noBase.reason, "no_baseline");

  const state = createBoardJsonState();
  assert.equal(state.applySnapshot(makeBaselineSnapshot()).ok, true);
  const beforeBoard = renderBoard(state);
  const beforeDictEntries = state.stats().dictEntries;

  const stale = state.applyDelta({
    base_rev: "bj1:wrong",
    rev: "bj1:rev1",
    content_dict: { f_unused: frag("f_unused", "<span>should not persist</span>") },
  });
  assert.equal(stale.ok, false);
  if (!stale.ok) assert.equal(stale.reason, "base_rev_mismatch");
  assert.equal(state.dict().has("f_unused"), false, "rejected delta must not pollute content_dict");

  const missingFrag = state.applyDelta({
    base_rev: "bj1:rev0",
    rev: "bj1:rev1",
    topic_upserts: {
      alpha: makeTopic("alpha", "fedcba9876543210", "f_topic_a", "f_head_missing"),
    },
    content_dict: { f_orphan: frag("f_orphan", "<span>orphan</span>") },
  });
  assert.equal(missingFrag.ok, false);
  if (!missingFrag.ok) assert.equal(missingFrag.reason, "missing_fragment");
  assert.equal(state.dict().has("f_orphan"), false, "missing_fragment reject must not commit partial dict");

  const missingShell = state.applyDelta({
    base_rev: "bj1:rev0",
    rev: "bj1:rev1",
    board_shell: {
      ref: "f_shell_missing",
      mermaid: false,
      math: false,
      count_policy: 0,
      count_acks: 0,
      lazy_history: true,
    },
  });
  assert.equal(missingShell.ok, false);
  if (!missingShell.ok) assert.equal(missingShell.reason, "missing_fragment");

  const badOrder = state.applyDelta({
    base_rev: "bj1:rev0",
    rev: "bj1:rev1",
    topic_order: ["alpha", "missing_topic"],
  });
  assert.equal(badOrder.ok, false);
  if (!badOrder.ok) assert.equal(badOrder.reason, "inconsistent_order");

  const overlapUpsertRemove = state.applyDelta({
    base_rev: "bj1:rev0",
    rev: "bj1:rev1",
    topic_upserts: {
      alpha: makeTopic("alpha", "fedcba9876543210", "f_topic_a", "f_head_a0"),
    },
    topic_removes: ["alpha"],
    topic_order: [],
  });
  assert.equal(overlapUpsertRemove.ok, false);
  if (!overlapUpsertRemove.ok) assert.equal(overlapUpsertRemove.reason, "inconsistent_topics");

  const newTopicWithoutOrder = state.applyDelta({
    base_rev: "bj1:rev0",
    rev: "bj1:rev1",
    topic_upserts: {
      beta: makeTopic("beta", "1111111111111111", "f_topic_a", "f_head_a0"),
    },
  });
  assert.equal(newTopicWithoutOrder.ok, false);
  if (!newTopicWithoutOrder.ok) assert.equal(newTopicWithoutOrder.reason, "inconsistent_order");

  assert.equal(state.rev(), "bj1:rev0");
  assert.deepEqual(state.order(), ["alpha"]);
  assert.equal(state.stats().dictEntries, beforeDictEntries);
  assert.equal(state.stats().rejectedDeltas, 6);
  assert.equal(renderBoard(state), beforeBoard);
});

test("optional html fragments work and malformed fragments reject atomically without mutating", () => {
  const state = createBoardJsonState();
  const base = makeBaselineSnapshot();
  // Wire omits html when empty (json:"html,omitempty"); shell fragment without html must work.
  const noHtmlShell: RenderedFragment = {
    hash: "f_shell_empty",
    kind: "node",
    frame: { key: "topic:alpha", topic: "alpha", sandbox: "allow-scripts", relay: ["/img/a"] },
  };
  assert.ok(estimateFragmentBytes(noHtmlShell) > 64, "frame bytes must be counted even when html is omitted");
  base.board_shell.ref = "f_shell_empty";
  base.content_dict["f_shell_empty"] = noHtmlShell;
  delete base.content_dict["f_shell0"];
  assert.equal(state.applySnapshot(base).ok, true);
  assert.equal(renderBoard(state).endsWith("</section>\n"), true);

  const beforeBoard = renderBoard(state);
  const beforeEntries = state.stats().dictEntries;

  const badFragments: Array<{ name: string; entry: unknown }> = [
    { name: "hash mismatch", entry: { hash: "wrong", kind: "node", html: "<div/>" } },
    { name: "missing hash", entry: { kind: "node", html: "<div/>" } },
    { name: "unknown kind", entry: { hash: "f_bad", kind: "bogus", html: "<div/>" } },
    { name: "non-string html", entry: { hash: "f_bad", kind: "node", html: 123 } },
    {
      name: "frame missing topic",
      entry: { hash: "f_bad", kind: "framed_doc", html: "<div/>", frame: { key: "k", sandbox: "allow-scripts" } },
    },
    {
      name: "frame non-string relay",
      entry: {
        hash: "f_bad",
        kind: "framed_doc",
        frame: { key: "k", topic: "alpha", sandbox: "allow-scripts", relay: [42] },
      },
    },
  ];

  for (const tc of badFragments) {
    const res = state.applyDelta({
      base_rev: "bj1:rev0",
      rev: "bj1:bad",
      content_dict: {
        f_good_but_rolled_back: frag("f_good_but_rolled_back", "<span>nope</span>"),
        f_bad: tc.entry as RenderedFragment,
      },
    });
    assert.equal(res.ok, false, `delta ${tc.name} must reject`);
    if (!res.ok) assert.equal(res.reason, "invalid_payload", tc.name);
    assert.equal(state.rev(), "bj1:rev0", `rev untouched after ${tc.name}`);
    assert.equal(state.dict().has("f_good_but_rolled_back"), false, `dict untouched after ${tc.name}`);
    assert.equal(state.dict().has("f_bad"), false, `bad frag not committed after ${tc.name}`);
    assert.equal(state.stats().dictEntries, beforeEntries, `dictEntries untouched after ${tc.name}`);
    assert.equal(renderBoard(state), beforeBoard, `board untouched after ${tc.name}`);
  }
});


test("referenced node and slot roles reject atomically in snapshots and deltas", () => {
  const cases: Array<{ name: string; mutate(s: BoardJsonSnapshot): void }> = [
    ...["f_topic_a", "f_live", "f_head_a0"].map(ref => ({
      name: "omitted html " + ref,
      mutate(s: BoardJsonSnapshot) { delete s.content_dict[ref]!.html; },
    })),
    { name: "root is not section", mutate(s) { s.content_dict.f_topic_a!.html = "<div><wb-children></wb-children></div>"; } },
    { name: "node has body kind", mutate(s) { s.content_dict.f_head_a0!.kind = "block"; } },
    { name: "slot has node kind", mutate(s) { s.content_dict.f_slot_a0!.kind = "node"; } },
    { name: "slot missing html", mutate(s) { delete s.content_dict.f_slot_a0!.html; } },
    { name: "frame missing spec", mutate(s) { s.content_dict.f_slot_a0!.kind = "framed_doc"; } },
  ];
  for (const mode of ["snapshot", "delta"]) for (const c of cases) {
    const state = createBoardJsonState();
    const base = makeBaselineSnapshot();
    assert.equal(state.applySnapshot(base).ok, true);
    const board = renderBoard(state), entries = state.stats().dictEntries;
    const originals = new Map(Object.keys(base.content_dict).map(ref => [ref, state.fragment(ref)]));
    const incoming = structuredClone(base);
    incoming.rev = "bj1:invalid";
    incoming.topics.alpha!.nodes.topic!.children = ["live", "doc"];
    incoming.topics.alpha!.nodes.live = { kind: "stream", ref: "f_live", match: ".history-live", children: ["head"] };
    incoming.content_dict.f_live = frag("f_live", '<div class="history-live"><wb-children></wb-children></div>');
    c.mutate(incoming);
    const result = mode === "snapshot" ? state.applySnapshot(incoming) : state.applyDelta({
      base_rev: base.rev, rev: incoming.rev, topic_upserts: incoming.topics, content_dict: incoming.content_dict,
    });
    assert.equal(result.ok, false, mode + ": " + c.name);
    if (!result.ok) assert.equal(result.reason, "invalid_payload", c.name);
    assert.equal(state.rev(), base.rev);
    assert.equal(state.stats().dictEntries, entries);
    for (const [ref, original] of originals) assert.equal(state.fragment(ref), original, ref);
    assert.equal(state.fragment("f_live"), undefined);
    assert.equal(renderBoard(state), board);
  }
});

test("children markers are unique and framed body metadata may replace omitted html", () => {
  const snap = makeBaselineSnapshot(), state = createBoardJsonState();
  snap.content_dict.f_slot_a0 = {
    hash: "f_slot_a0", kind: "framed_doc",
    frame: { key: "doc", topic: "alpha", sandbox: "allow-scripts" },
  };
  assert.equal(state.applySnapshot(snap).ok, true);
  snap.content_dict.f_topic_a!.html = '<section><wb-children></wb-children><wb-children></wb-children></section>';
  assert.equal(state.applySnapshot(snap).ok, false);
});


test("adapter rejects malformed referenced html and reconnects without a revision", () => {
  const adapter = createRequire(import.meta.url)("../../../internal/wsdashboard/testdata/asset-source.cjs").readAssetSource("wsdashboard", "dashboard-board-json.js");
  const stream = [
    "dashboard-stream.js",
    "dashboard-stream-patches.js",
    "dashboard-stream-reload.js",
    "dashboard-stream-connect.js",
  ].map(name => fs.readFileSync(path.join(__dirname, "../../../internal/wsdashboard/assets", name), "utf8")).join("");
  const start = stream.indexOf("    function onBoardJSON(");
  const handler = stream.slice(start, stream.indexOf("    function onBoardTopics(", start));
  for (const snapshot of [true, false]) {
    let closed = 0, resumed: boolean | undefined;
    const baselines: Record<string, unknown> = { board: "bj1:rev0" };
    const context = vm.createContext({
      window: {}, doc: { addEventListener() {} }, onSessionReset() {}, wsT: (key: string) => key,
      shell: false, worktree: false, mode: "session", streamBaselines: baselines,
      current: () => true, assetsSkewed: false, railNoteDisconnect() {},
      st: { close() { closed++; } }, connected() {},
      retry: (callback: () => void) => callback(), connect: (withoutBoard: boolean) => { resumed = withoutBoard; },
      streamInputRecord() { assert.fail("invalid input reached region recording"); },
      receiveRegion() { assert.fail("invalid input reached region application"); },
    });
    vm.runInContext(adapter + handler, context);
    context.boardJsonModule = { createBoardJson };
    context.boardJsonComposition = { isComposing: () => false };
    vm.runInContext("boardJsonCreate()", context);
    const ctrl = context.boardJsonCtrl as ReturnType<typeof createBoardJson>;
    assert.equal(ctrl.applySnapshot(makeBaselineSnapshot()).ok, true);
    assert.match(vm.runInContext("boardJsonQuery(false)", context) as string, /board_json_rev=/);
    const bad = makeBaselineSnapshot();
    bad.rev = "bj1:bad";
    delete bad.content_dict.f_topic_a!.html;
    context.payload = snapshot ? bad : { base_rev: "bj1:rev0", rev: bad.rev, topic_upserts: bad.topics, content_dict: bad.content_dict };
    assert.doesNotThrow(() => vm.runInContext("onBoardJSON(payload, " + snapshot + ")", context));
    assert.equal(vm.runInContext("boardJsonStats.rejections", context), 1);
    assert.equal(closed, 1);
    assert.equal(resumed, true);
    assert.equal(baselines.board, undefined);
    assert.equal(vm.runInContext("boardJsonQuery(false)", context), "&board_json_v1=1");
  }
});

test("delta chains support upsert, reorder, add, remove, and shell update", () => {
  const state = createBoardJsonState();
  assert.equal(state.applySnapshot(makeBaselineSnapshot()).ok, true);

  // Add beta and reorder [beta, alpha].
  const r1 = state.applyDelta({
    base_rev: "bj1:rev0",
    rev: "bj1:rev1",
    topic_order: ["beta", "alpha"],
    topic_upserts: {
      beta: makeTopic("beta", "1111222233334444", "f_topic_b", "f_head_b0"),
    },
    content_dict: {
      f_topic_b: frag("f_topic_b", `<section class="topic" data-topic="beta"><wb-children></wb-children></section>`),
      f_head_b0: frag("f_head_b0", `<header class="tophead">Beta v0</header>`),
    },
  });
  assert.equal(r1.ok, true);
  assert.deepEqual(state.order(), ["beta", "alpha"]);

  // Reorder only -> [alpha, beta].
  const r2 = state.applyDelta({
    base_rev: "bj1:rev1",
    rev: "bj1:rev2",
    topic_order: ["alpha", "beta"],
  });
  assert.equal(r2.ok, true);
  assert.deepEqual(state.order(), ["alpha", "beta"]);

  // Remove beta + update shell.
  const r3 = state.applyDelta({
    base_rev: "bj1:rev2",
    rev: "bj1:rev3",
    topic_order: ["alpha"],
    topic_removes: ["beta"],
    board_shell: {
      ref: "f_shell1",
      mermaid: false,
      math: false,
      count_policy: 0,
      count_acks: 0,
      lazy_history: true,
    },
    content_dict: {
      f_shell1: frag("f_shell1", `<div class="shell">v1</div>`),
    },
  });
  assert.equal(r3.ok, true);
  assert.deepEqual(state.order(), ["alpha"]);
  assert.equal(state.topic("beta"), undefined);
  assert.match(renderBoard(state), /<div class="shell">v1<\/div>$/);
});

test("protected vs unprotected LRU caps, markApplied/forgetApplied, and content_evict", () => {
  assert.ok(DEFAULT_UNPROTECTED_MAX_BYTES > 0);
  assert.ok(DEFAULT_UNPROTECTED_MAX_ENTRIES > 0);

  const state = createBoardJsonState({
    maxUnprotectedEntries: 2,
    maxUnprotectedBytes: 1024,
  });
  const base = makeBaselineSnapshot();
  assert.equal(state.applySnapshot(base).ok, true);

  // Pin alpha's v0 projection as what the live DOM currently reflects.
  const v0Alpha = state.topic("alpha")!;
  state.markApplied("alpha", v0Alpha);

  const applyHead = (prevRev: string, nextRev: string, headRef: string, text: string, evict?: string[]) => {
    const d: BoardJsonDelta = {
      base_rev: prevRev,
      rev: nextRev,
      topic_upserts: {
        alpha: makeTopic("alpha", "aaaaaaaaaaaaaaaa", "f_topic_a", headRef),
      },
      content_dict: {
        [headRef]: frag(headRef, `<header class="tophead">${text}</header>`),
      },
      ...(evict ? { content_evict: evict } : {}),
    };
    const r = state.applyDelta(d);
    assert.equal(r.ok, true, `apply ${nextRev}`);
  };

  // Even when server sends content_evict for v0's head/slot/headline, they stay protected
  // because markApplied("alpha", v0Alpha) holds refs to them.
  applyHead("bj1:rev0", "bj1:rev1", "f_head_v1", "v1", ["f_head_a0", "f_slot_a0", "f_headline_a0"]);
  assert.equal(state.dict().has("f_head_a0"), true, "applied projection head ref must survive content_evict");
  assert.equal(state.dict().has("f_slot_a0"), true, "applied projection slot ref must survive content_evict");
  assert.equal(state.dict().has("f_headline_a0"), true, "applied projection headline ref must survive content_evict");

  // v1 -> v2 -> v3 -> v4: v1, v2, v3 become unprotected in order.
  // Cap maxUnprotectedEntries = 2, so when v3 becomes unprotected, v1 must evict.
  applyHead("bj1:rev1", "bj1:rev2", "f_head_v2", "v2");
  applyHead("bj1:rev2", "bj1:rev3", "f_head_v3", "v3");
  assert.equal(state.dict().has("f_head_v1"), true, "v1 still within 2-entry cap");
  assert.equal(state.dict().has("f_head_v2"), true, "v2 within 2-entry cap");

  applyHead("bj1:rev3", "bj1:rev4", "f_head_v4", "v4");
  assert.equal(state.dict().has("f_head_v1"), false, "oldest unprotected v1 evicted by entry cap");
  assert.equal(state.dict().has("f_head_v2"), true, "v2 retained");
  assert.equal(state.dict().has("f_head_v3"), true, "v3 retained");
  assert.equal(state.dict().has("f_head_v4"), true, "canonical v4 protected");
  assert.equal(state.dict().has("f_head_a0"), true, "applied v0 still protected");

  // content_evict drops unprotected v2, never canonical v4 or applied v0.
  const evictRes = state.applyDelta({
    base_rev: "bj1:rev4",
    rev: "bj1:rev5",
    content_evict: ["f_head_v2", "f_head_v4", "f_head_a0"],
  });
  assert.equal(evictRes.ok, true);
  assert.equal(state.dict().has("f_head_v2"), false, "unprotected v2 dropped by content_evict");
  assert.equal(state.dict().has("f_head_v4"), true, "canonical v4 protected from content_evict");
  assert.equal(state.dict().has("f_head_a0"), true, "applied v0 protected from content_evict");

  // Virtual eviction calls forgetApplied("alpha"): v0's refs become unprotected and
  // immediately obey the 2-entry cap.
  assert.equal(state.forgetApplied("alpha"), true);
  assert.equal(state.applied("alpha"), undefined);
  const statsAfterForget = state.stats();
  assert.ok(
    statsAfterForget.unprotectedEntries <= 2,
    `expected <= 2 unprotected entries after forgetApplied, got ${statsAfterForget.unprotectedEntries}`,
  );
  // Canonical refs remain intact.
  assert.equal(state.dict().has("f_head_v4"), true);
  assert.equal(state.dict().has("f_topic_a"), true);
  assert.equal(state.dict().has("f_shell0"), true);
});

test("default cache stays bounded through entry and byte churn with virtual forgetApplied", () => {
  for (const size of [32, 12_000]) {
    const state = createBoardJsonState();
    assert.equal(state.applySnapshot(makeBaselineSnapshot()).ok, true);
    let previous = state.rev()!;
    for (let i = 0; i < 650; i++) {
      state.markApplied("alpha", state.topic("alpha")!);
      const ref = "churn_" + i;
      const next = "bj1:churn" + i;
      assert.equal(state.applyDelta({
        base_rev: previous, rev: next,
        topic_upserts: { alpha: makeTopic("alpha", "aaaaaaaaaaaaaaaa", "f_topic_a", ref) },
        content_dict: { [ref]: frag(ref, '<header class="tophead">' + "x".repeat(size) + "</header>") },
      }).ok, true);
      // A virtual topic's applied refs are released at every eviction.
      assert.equal(state.forgetApplied("alpha"), true);
      const stats = state.stats();
      assert.equal(stats.appliedCount, 0);
      assert(stats.unprotectedEntries <= 512);
      assert(stats.unprotectedBytes <= 4 * 1024 * 1024);
      assert(stats.dictEntries <= stats.protectedEntries + 512);
      previous = next;
    }
    assert(state.stats().evictions > 0, "churn reaches the configured cap");
  }
});

test("byte cap evicts oversized unprotected fragments while never evicting protected refs", () => {
  const state = createBoardJsonState({
    maxUnprotectedEntries: 100,
    maxUnprotectedBytes: 80,
  });
  assert.equal(state.applySnapshot(makeBaselineSnapshot()).ok, true);
  const bigHtml = `<header class="tophead">${"x".repeat(120)}</header>`;
  const r1 = state.applyDelta({
    base_rev: "bj1:rev0",
    rev: "bj1:rev1",
    topic_upserts: {
      alpha: makeTopic("alpha", "1111111111111111", "f_topic_a", "f_big"),
    },
    content_dict: { f_big: frag("f_big", bigHtml) },
  });
  assert.equal(r1.ok, true);
  // While canonical, f_big exceeds 80 bytes and MUST stay protected.
  assert.equal(state.dict().has("f_big"), true);

  // Replace f_big with a small head; now f_big is unprotected (> 80 bytes) and must evict immediately.
  const r2 = state.applyDelta({
    base_rev: "bj1:rev1",
    rev: "bj1:rev2",
    topic_upserts: {
      alpha: makeTopic("alpha", "2222222222222222", "f_topic_a", "f_small"),
    },
    content_dict: { f_small: frag("f_small", `<header class="tophead">ok</header>`) },
  });
  assert.equal(r2.ok, true);
  assert.equal(state.dict().has("f_big"), false, "oversized unprotected fragment evicted by byte cap");
  assert.equal(state.dict().has("f_small"), true);
  assert.ok(state.stats().unprotectedBytes <= 80);
});

test("only insert.ts performs HTML sink writes in board-json modules", () => {
  const dir = __dirname;
  const files = fs
    .readdirSync(dir)
    .filter((f) => f.endsWith(".ts") && !f.endsWith(".test.ts"))
    .map((f) => path.join(dir, f));
  files.push(path.join(dir, "..", "board-json.ts"));

  const forbidden = /\.(?:innerHTML|outerHTML)\s*=(?!=)|\binsertAdjacentHTML\s*\(/;
  for (const file of files) {
    const base = path.basename(file);
    const src = fs.readFileSync(file, "utf8");
    if (base === "insert.ts") {
      assert.match(src, /innerHTML\s*=/, "insert.ts must own the template parsing boundary");
    } else {
      assert.doesNotMatch(src, forbidden, `${base} must not write HTML sinks directly; use insert.ts`);
    }
  }
});

interface GoldenFile {
  version: number;
  steps: Array<{
    name: string;
    kind: "snapshot" | "delta";
    snapshot?: BoardJsonSnapshot;
    delta?: BoardJsonDelta;
    expected_board_sha256: string;
    expected_board_len: number;
    expected_topic_sha256: Record<string, string>;
    expected_topic_len: Record<string, number>;
  }>;
}

function sha256Hex(text: string): string {
  return crypto.createHash("sha256").update(text, "utf8").digest("hex");
}

test("Go-generated golden replay achieves byte-identical board and topic HTML at every step", () => {
  assert.ok(
    fs.existsSync(GOLDEN_PATH),
    `missing golden fixture ${GOLDEN_PATH}; run Go TestBoardJSONGoldenParity with WS_UPDATE_BOARD_JSON_GOLDEN=1`,
  );
  const golden = JSON.parse(fs.readFileSync(GOLDEN_PATH, "utf8")) as GoldenFile;
  assert.equal(golden.version, 1);
  assert.ok(golden.steps.length >= 6, `expected >= 6 golden steps, got ${golden.steps.length}`);

  const state = createBoardJsonState();
  for (let i = 0; i < golden.steps.length; i++) {
    const step = golden.steps[i]!;
    if (step.kind === "snapshot") {
      assert.ok(step.snapshot, `step ${step.name} missing snapshot`);
      const res = state.applySnapshot(step.snapshot);
      assert.equal(res.ok, true, `step ${step.name} applySnapshot failed: ${JSON.stringify(res)}`);
    } else {
      assert.ok(step.delta, `step ${step.name} missing delta`);
      const res = state.applyDelta(step.delta);
      assert.equal(res.ok, true, `step ${step.name} applyDelta failed: ${JSON.stringify(res)}`);
    }

    const gotBoard = renderBoard(state);
    assert.equal(
      Buffer.byteLength(gotBoard, "utf8"),
      step.expected_board_len,
      `step ${i} (${step.name}): assembled board byte length diverged from Go AssembleBoardHTML`,
    );
    assert.equal(
      sha256Hex(gotBoard),
      step.expected_board_sha256,
      `step ${i} (${step.name}): assembled board SHA-256 diverged from Go AssembleBoardHTML`,
    );

    const expectedTopics = Object.keys(step.expected_topic_sha256).sort();
    assert.deepEqual(
      [...state.order()].sort(),
      expectedTopics,
      `step ${i} (${step.name}): topic order keys mismatch`,
    );
    for (const [name, wantSha] of Object.entries(step.expected_topic_sha256)) {
      const topic = state.topic(name);
      assert.ok(topic, `step ${i} (${step.name}): missing topic ${name}`);
      const gotTopic = assembleTopic(topic, state.dict());
      assert.equal(
        Buffer.byteLength(gotTopic, "utf8"),
        step.expected_topic_len[name],
        `step ${i} (${step.name}): assembled topic ${name} byte length diverged`,
      );
      assert.equal(
        sha256Hex(gotTopic),
        wantSha,
        `step ${i} (${step.name}): assembled topic ${name} SHA-256 diverged`,
      );
      // Independently verify topic.th matches sha256(rawSectionWithoutDataTh + after)[:16].
      const rawNode = assembleNode(topic, state.dict(), topic.root);
      assert.equal(
        sha256Hex(rawNode + topic.after).slice(0, 16),
        topic.th,
        `step ${i} (${step.name}): topic ${name} th digest mismatch`,
      );
    }
  }
});


test("lazy transport captures keep immutable topic bytes after canonical replacement", async () => {
  const { createBoardJson } = await import("../board-json.ts");
  const ctrl = createBoardJson({ wsT: (key) => key, caps: { maxUnprotectedBytes: 0, maxUnprotectedEntries: 0 } });
  const first = makeBaselineSnapshot();
  assert.equal(ctrl.applySnapshot(first).ok, true);
  const render = ctrl.captureTopic("alpha");
  const html = ctrl.assembleTopic("alpha");
  assert.ok(first.content_dict.f_shell0);
  assert.equal(ctrl.assembleShell(), first.content_dict.f_shell0.html);
  const next = makeBaselineSnapshot();
  next.rev = "bj1:next";
  const alpha = next.topics.alpha;
  assert.ok(alpha);
  const head = alpha.nodes.head;
  assert.ok(head);
  alpha.th = "fedcba9876543210";
  head.ref = "f_new_head";
  delete next.content_dict.f_head_a0;
  next.content_dict.f_new_head = frag("f_new_head", '<header class="tophead">Updated</header>');
  assert.equal(ctrl.applySnapshot(next).ok, true);
  assert.equal(render?.(), html);
  assert.equal(render?.(), html);
  assert.notEqual(ctrl.assembleTopic("alpha"), html);
});


test("a topic shell is its root fragment alone", async () => {
  const { createBoardJson } = await import("../board-json.ts");
  const ctrl = createBoardJson({ wsT: (key) => key });
  assert.equal(ctrl.topicShell("alpha"), null);
  const snapshot = makeBaselineSnapshot();
  const alpha = snapshot.topics.alpha;
  assert.ok(alpha);
  const ref = alpha.nodes[alpha.root]?.ref;
  assert.ok(ref);
  assert.equal(ctrl.applySnapshot(snapshot).ok, true);
  assert.equal(ctrl.topicShell("alpha"), snapshot.content_dict[ref]?.html);
  assert.match(ctrl.topicShell("alpha") ?? "", /^<section\b[^>]*>/);
  assert.equal(ctrl.topicShell("missing"), null);
});

test("topic-removal churn releases applied pins and bounds entry and byte retention", () => {
  for (const size of [32, 12_000]) {
    const state = createBoardJsonState();
    const base = makeBaselineSnapshot();
    base.topics = {}; base.topic_order = [];
    assert.equal(state.applySnapshot(base).ok, true);
    for (let i = 0; i < 650; i++) {
      const name = "closed-" + i, root = "root-" + i, head = "head-" + i;
      assert.equal(state.applyDelta({
        base_rev: state.rev()!, rev: "add-" + i, topic_order: [name],
        topic_upserts: { [name]: makeTopic(name, "aaaaaaaaaaaaaaaa", root, head) },
        content_dict: {
          [root]: frag(root, '<section class="topic"><wb-children></wb-children></section>'),
          [head]: frag(head, '<header>' + "x".repeat(size) + '</header>'),
        },
      }).ok, true);
      state.markApplied(name, state.topic(name)!);
      assert.equal(state.applyDelta({base_rev: state.rev()!, rev: "remove-" + i,
        topic_order: [], topic_removes: [name]}).ok, true);
      assert.equal(state.applied(name), undefined);
      const stats = state.stats();
      assert.equal(stats.appliedCount, 0);
      assert.equal(stats.protectedEntries, 1, "only the shell remains protected");
      assert(stats.unprotectedEntries <= 512);
      assert(stats.unprotectedBytes <= 4 * 1024 * 1024);
      assert(stats.dictEntries <= 513);
    }
    assert(state.stats().evictions > 0);
  }
});

test("snapshot drops absent applied topics while retaining surviving older projections", () => {
  const state = createBoardJsonState({maxUnprotectedEntries: 0});
  const base = makeBaselineSnapshot();
  assert.equal(state.applySnapshot(base).ok, true);
  state.markApplied("alpha", state.topic("alpha")!);
  const survivor = state.applied("alpha");
  const next = makeBaselineSnapshot();
  next.rev = "next";
  next.topics.alpha = makeTopic("alpha", "aaaaaaaaaaaaaaaa", "f_topic_a", "new_head");
  next.content_dict.new_head = frag("new_head", "<header>new</header>");
  assert.equal(state.applySnapshot(next).ok, true);
  assert.equal(state.applied("alpha"), survivor);
  assert.equal(state.dict().has("f_head_a0"), true);
  next.rev = "empty"; next.topics = {}; next.topic_order = [];
  assert.equal(state.applySnapshot(next).ok, true);
  assert.equal(state.applied("alpha"), undefined);
  assert.equal(state.stats().appliedCount, 0);
  assert.equal(state.stats().protectedEntries, 1);
  assert.equal(state.dict().has("f_head_a0"), false);
});
