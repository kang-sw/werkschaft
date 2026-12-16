import test from "node:test";
import assert from "node:assert/strict";
import {
  fuzzyScore, rankQuickMatches, mergeRanked, compareQuickMatches,
} from "./command-modal-state.ts";
import {
  boardRowIdentity, boardHitToQuickMatch, boardHitToResult, compareBoardResults,
  buildQuickMatchCandidates, queryBoardPrefix, queryJumpPrefix, queryBoardSearch,
  type BoardIndexRow, type BoardSearchHit,
} from "./command-modal-adapters.ts";

test("Go and TypeScript fuzzy fixtures agree numerically and use UTF-16 highlight offsets", () => {
  for (const [text, query, score, indices] of [
    ["검색 기능", "검", 290, [0]],
    ["검색 기능", "검색", 300, [0, 1]],
    ["검색 기능", "검능", 30.2, [0, 4]],
    ["command", "cmd", 33.6, [0, 2, 6]],
    ["😀 검색 기능", "검색", 263.5, [3, 4]],
    ["😀 검색 기능", "검능", 18.2, [3, 7]],
    ["😀 검색 기능", "😀", 300, [0, 1]],
    ["검색", "검색", 360, [0, 1]],
  ] as const) {
    const match = fuzzyScore(text, query)!;
    assert(Math.abs(match.score - score) < 1e-9, `${text}/${query}: ${match.score}`);
    assert.deepEqual(match.indices, indices);
  }
  const topic: BoardIndexRow = { kind: "board-topic", topic: "korean", title: "검색 기능" };
  assert.equal(rankQuickMatches("검능", buildQuickMatchCandidates([topic], [], [], []), Infinity)[0]?.score, 1150.2);
  assert.equal(queryBoardPrefix("검능", [topic])[0]?.score, 430.2);
});

test("kind-specific identities deduplicate drafts while preserving topics, versions and body anchors", () => {
  const fixtures: BoardIndexRow[] = [
    { kind: "board-topic", topic: "a", title: "needle" },
    { kind: "board-panel", topic: "a", panel: "p1", entry: "e9", title: "needle" },
    { kind: "board-item", topic: "a", id: "7", entry: "e8", title: "needle" },
    { kind: "board-answer", topic: "a", id: "7", entry: "e8", title: "needle" },
    { kind: "board-entry", topic: "a", entry: "e1", panel: "p1", title: "needle" },
    { kind: "board-entry", topic: "a", entry: "e2", panel: "p1", title: "needle" },
    { kind: "board-body", topic: "a", entry: "e1", title: "needle" },
    { kind: "board-body", topic: "a", entry: "e2", title: "needle" },
  ];
  assert.equal(new Set(fixtures.map(boardRowIdentity)).size, fixtures.length);
  for (const row of fixtures) {
    assert.notEqual(boardRowIdentity(row), boardRowIdentity({ ...row, topic: "b" }));
    const changed = { ...row, title: "changed draft", entry: "e99" };
    assert.equal(boardRowIdentity(row) === boardRowIdentity(changed),
      ["board-topic", "board-panel", "board-item", "board-answer"].includes(row.kind));
  }
  // Equal final rank must retain the local draft object, not its daemon copy.
  const local = queryBoardPrefix("needle", fixtures);
  const remote = local.map(r => boardHitToResult("@", { ...r.boardRow!, topic: "a", entry: "e99", score: r.score! }));
  const merged = mergeRanked(local, remote.sort(compareBoardResults), compareBoardResults);
  for (const row of local.filter(r => ["board-topic", "board-panel", "board-item", "board-answer"].includes(r.kind))) {
    assert.equal(merged.find(r => r.id === row.id), row);
  }
  assert(merged.some(r => r.boardRow?.entry === "e1"));
  assert(merged.some(r => r.boardRow?.entry === "e2"));
  assert(merged.some(r => r.boardRow?.entry === "e99"));
});

test("merge chooses final score then recency, keeps stable local ties and quick kind tiers", () => {
  const make = (topic: string, score: number, at = 0, kind = "board-topic"): BoardSearchHit =>
    ({ kind, topic, id: topic, entry: topic, title: "needle", score, at });
  const local = [
    boardHitToResult("@", make("high", 100, 1)),
    boardHitToResult("@", make("same", 50, 20)),
    boardHitToResult("@", make("tie", 10)),
  ].sort(compareBoardResults);
  const remote = [
    boardHitToResult("@", make("same", 50, 30)),
    boardHitToResult("@", make("high", 90, 100)),
    boardHitToResult("@", make("tie", 10)),
    boardHitToResult("@", make("stable", 10)),
  ].sort(compareBoardResults);
  const merged = mergeRanked(local, remote, compareBoardResults);
  assert.deepEqual(merged.map(r => r.boardRow?.topic), ["high", "same", "tie", "stable"]);
  assert.equal(merged[0], local[0]);
  assert.equal(merged[1], remote[1]); // sorted: high first, then same
  assert.equal(merged[2], local[2]);
  const quickLocal = [
    boardHitToQuickMatch(make("topic", 1)),
    boardHitToQuickMatch(make("draft", 5, 2, "board-answer")),
  ].sort(compareQuickMatches);
  const quickRemote = [
    boardHitToQuickMatch(make("answer", 99999, 99, "board-answer")),
    boardHitToQuickMatch(make("draft", 5, 1, "board-answer")),
  ].sort(compareQuickMatches);
  const quick = mergeRanked(quickLocal, quickRemote, compareQuickMatches);
  assert.deepEqual(quick.map(r => (r.payload as BoardSearchHit).topic), ["topic", "answer", "draft"]);
  assert.equal(quick[2], quickLocal[1]);
});

test("all local draft kinds and rail sessions merge with commands and settings without clipping", () => {
  const rows: BoardIndexRow[] = [
    ...Array.from({ length: 70 }, (_, n) => ({ kind: "board-answer", topic: "drafts", id: String(n), title: "needle draft" })),
    { kind: "board-entry", topic: "drafts", entry: "e1", title: "needle note" },
    { kind: "session", href: "/s/other", title: "needle session" },
  ];
  const quick = rankQuickMatches("needle", buildQuickMatchCandidates(rows,
    [{ id: "cmd", label: "needle command", line: "run" }],
    [{ key: "needle.setting", label: "needle setting", section: "dashboard" }], []), Infinity);
  assert.equal(quick.length, 74);
  assert(quick.some(r => r.kind === "session"));
  assert(quick.some(r => r.kind === "command"));
  assert(quick.some(r => r.kind === "setting"));
  assert.equal(queryBoardPrefix("needle", rows).length, 71);
  assert.equal(queryJumpPrefix("e1", rows)[0]?.boardRow?.entry, "e1");
});

test("JSON adapter preserves server scores, long deep hits, latest panel anchors and every historical version", async () => {
  const results: BoardSearchHit[] = [
    { kind: "board-panel", topic: "closed", panel: "p1", entry: "e99", title: "latest", score: 123, at: 1 },
    ...[1, 2].map(n => ({ kind: "board-entry", topic: "closed", panel: "p1", entry: `e${n}`, title: "old", score: 100 - n, at: n })),
    ...Array.from({ length: 75 }, (_, n) => ({ kind: "board-body", topic: "closed", entry: `e${n + 100}`, title: "😀 검색 " + "x".repeat(1025), score: 90 - n, at: 0, indices: [3, 4] })),
  ];
  const controller = new AbortController();
  const response = await queryBoardSearch("lead /한", "quick", "검능 " + "q".repeat(1025), async (url, init) => {
    assert(url.startsWith("/s/lead%20%2F%ED%95%9C/board/search?mode=quick&q="));
    assert.equal(new URL(url, "http://test").searchParams.get("q")?.length, 1028);
    assert.equal(init?.signal, controller.signal);
    assert.equal(init?.cache, "no-store");
    assert.equal(init?.credentials, "same-origin");
    return new Response(JSON.stringify({ revision: 42, complete: true, results }));
  }, controller.signal);
  assert.equal(response.revision, 42);
  assert.deepEqual(response.results, results);
  assert.equal(new Set(response.results.map(boardRowIdentity)).size, 78);
  assert.equal(boardHitToQuickMatch(results[3]!).score, 90);
  assert.deepEqual(boardHitToQuickMatch(results[3]!).indices, [3, 4]);
});

test("body target namespaces ignore mutable text and preserve ranked merge winners", () => {
  const bodies: BoardIndexRow[] = [
    { kind: "board-body", topic: "same", panel: "same", title: "needle" },
    { kind: "board-body", topic: "same", panel: "other", title: "needle" },
    { kind: "board-body", topic: "same", title: "needle" },
    { kind: "board-body", topic: "same", entry: "same", panel: "same", title: "needle" },
  ];
  assert.equal(new Set(bodies.map(boardRowIdentity)).size, 4);
  for (const body of bodies) {
    assert.equal(boardRowIdentity(body), boardRowIdentity({ ...body, title: "edited" }));
  }
  for (const quick of [false, true]) {
    const convert = (row: BoardIndexRow, score: number) => quick
      ? boardHitToQuickMatch({ ...row, topic: row.topic!, score })
      : boardHitToResult("@", { ...row, topic: row.topic!, score });
    // Both adapters expose the same identity; their comparators use score/recency.
    const local = bodies.map(body => convert(body, 100));
    const remote = bodies.map((body, n) => convert({ ...body, title: "persisted" }, n === 0 ? 101 : 100));
    const compare = quick ? compareQuickMatches : compareBoardResults;
    const merged = mergeRanked(local, remote, compare as (a: typeof local[number], b: typeof local[number]) => number);
    assert.equal(merged.length, 4);
    assert.equal(merged.find(r => r.id === local[0]!.id), remote[0]);
    for (let n = 1; n < 4; n++) assert.equal(merged.find(r => r.id === local[n]!.id), local[n]);
  }
});
