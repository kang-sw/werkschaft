import test from "node:test";
import assert from "node:assert/strict";
import {
  createBoardIndexCache,
  normalizeBoardRows,
  queryHelpPrefix,
  queryCommandsPrefix,
  queryBoardPrefix,
  queryJumpPrefix,
  queryConvSearch,
  queryFileFind,
  queryFileContent,
  queryTrackerAndAudit,
  createMiniChatClient,
  buildQuickMatchCandidates,
  type BoardIndexRow,
  type BoardPaletteBridge,
  type FetchLike,
} from "./command-modal-adapters.ts";

test("real daemon harness names normalize on reads and mutations", async () => {
  const client = createMiniChatClient(async () => jsonResponse({
    lead_reply_id: "lead", active: true, mini_reply_id: "mini",
    available_harnesses: ["claude", "codex"],
  }));
  assert.deepEqual((await client.getState("lead")).available_harnesses, [
    { harness: "claude", label: "claude" }, { harness: "codex", label: "codex" },
  ]);
  assert.equal((await client.setHarness("lead", { harness: "codex" })).state?.available_harnesses?.[1]?.harness, "codex");
});

test("full-history quick matches and board search retain entries, answers and bodies", () => {
  const rows: BoardIndexRow[] = [
    { kind: "board-entry", topic: "old", entry: "e7657", title: "AncientEntry" },
    { kind: "board-answer", topic: "closed", id: "2541", title: "Closed answer" },
    { kind: "board-body", topic: "closed", title: "Closed body" },
  ];
  assert.deepEqual(buildQuickMatchCandidates(rows, [], [], []).map(row => row.kind), rows.map(row => row.kind));
  assert.equal(queryBoardPrefix("AncientEntry", rows)[0]?.boardRow?.entry, "e7657");
});

test("digest confirmation requires exactly HTTP 200 and ok true", async () => {
  const client = createMiniChatClient(async () => jsonResponse({ ok: true }, 202));
  assert.equal((await client.sendDigest("lead", "digest")).ok, false);
});

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

test("createBoardIndexCache hydrates once per open per lead/epoch and indexes panels", async () => {
  let hydrateCalls = 0;
  let epoch = "v1";
  let rows: BoardIndexRow[] = [
    { group: 1, kind: "board-topic", topic: "arch", title: "Architecture" },
  ];

  const bridge: BoardPaletteBridge = {
    rows: () => rows,
    epoch: () => epoch,
    pick: () => {},
    hydrate: async (onUpdate) => {
      hydrateCalls++;
      rows = [
        ...rows,
        { group: 5, kind: "board-entry", topic: "arch", entry: "e7657", panel: "p1", entryKind: "panel", title: "Design Panel" },
        { group: 3, kind: "board-item", topic: "arch", id: "2541", title: "Pick command prefix" },
      ];
      onUpdate(rows);
    },
  };

  const cache = createBoardIndexCache();
  const first = await cache.ensureHydrated("lead-1", bridge);
  assert.equal(hydrateCalls, 1);
  assert(first.some((r) => r.kind === "board-panel" && r.panel === "p1"), "panel entry promoted to board-panel");

  // Interactive keystrokes reuse cached index with 0 additional hydrations.
  const second = await cache.ensureHydrated("lead-1", bridge);
  assert.equal(hydrateCalls, 1);
  assert.equal(second.length, first.length);

  // Epoch bump triggers re-hydration on next open.
  epoch = "v2";
  await cache.ensureHydrated("lead-1", bridge);
  assert.equal(hydrateCalls, 2);
});

test("prefix adapters ?, >, @, and : match authoritative domains", () => {
  const tr = (k: string) => k;
  const help = queryHelpPrefix("", tr);
  assert.equal(help.length, 8);
  assert.equal(help[0]?.insertPrefix, "?");

  const cmds = queryCommandsPrefix(
    "build",
    [{ id: "c1", label: "Build frontend", line: "npm run build", source: "user" }],
    [{ key: "dashboard.build_mode", section: "dashboard", label: "Build mode" }],
    [{ id: "reload", title: "Reload frame" }],
  );
  assert.equal(cmds[0]?.kind, "ucmd");
  assert(cmds.some((c) => c.kind === "setting"));

  const rows = normalizeBoardRows([
    { group: 1, kind: "board-topic", topic: "auth", title: "Auth Migration" },
    { group: 5, kind: "board-entry", topic: "auth", entry: "e7657", panel: "p2", entryKind: "panel", title: "Auth Panel" },
    { group: 3, kind: "board-item", topic: "auth", id: "2541", title: "Approve token flow" },
  ]);

  const atResults = queryBoardPrefix("auth", rows);
  assert.equal(atResults[0]?.kind, "board-topic");
  assert(atResults.some((r) => r.kind === "board-panel"));

  const jumpItem = queryJumpPrefix("(2541)", rows);
  assert.equal(jumpItem[0]?.kind, "board-item");
  assert.equal(jumpItem[0]?.boardRow?.id, "2541");

  const jumpItemBare = queryJumpPrefix("2541", rows);
  assert.equal(jumpItemBare[0]?.boardRow?.id, "2541");

  const jumpEntry = queryJumpPrefix("e7657", rows);
  assert.equal(jumpEntry[0]?.boardRow?.entry, "e7657");
});

test("async prefix adapters #, /, \", and ! query authoritative routes", async () => {
  const calls: string[] = [];
  const fetchMock: FetchLike = async (url) => {
    calls.push(url);
    if (url.startsWith("/api/conv/search")) {
      return jsonResponse({
        hits: [{ session_id: "s1", session_label: "Lead Alpha", entry_id: "e1", kind: "assistant", snippet: "found needle" }],
        truncated: false,
      });
    }
    if (url.includes("/fs/find")) {
      return jsonResponse({ items: [{ path: "src/app.ts", dir: false }, { path: "src", dir: true }] });
    }
    if (url.includes("/fs/search")) {
      return jsonResponse({ files: [{ path: "src/app.ts", matches: [{ line: 42, pre: "const ", hit: "needle", post: " = 1;" }] }], more: false });
    }
    if (url.includes("/audit/search")) {
      return jsonResponse({ hits: [{ event_id: "ev9", kind: "tool_result", field: "output", line_no: 3, line: "audit needle" }] });
    }
    return jsonResponse({}, 404);
  };

  const conv = await queryConvSearch("needle", fetchMock);
  assert.equal(conv.items.length, 1);
  assert.equal(conv.items[0]?.convHit?.session_id, "s1");

  const files = await queryFileFind("lead-1", "app", fetchMock);
  assert.equal(files.length, 1);
  assert.equal(files[0]?.filePath, "src/app.ts");

  const content = await queryFileContent("lead-1", "needle", fetchMock);
  assert.equal(content.items.length, 1);
  assert.equal(content.items[0]?.fileLine, 42);

  const mixed = await queryTrackerAndAudit(
    "lead-1",
    "needle",
    fetchMock,
    async () => [{ store: "t1", item: "i1", title: "Tracker needle", alias: "7" }],
  );
  assert.equal(mixed.length, 2);
  assert(mixed.some((r) => r.kind === "tracker"));
  assert(mixed.some((r) => r.kind === "audit"));
  assert.equal(calls.length, 4);
});

test("createMiniChatClient handles T0 404 fallback, 503 unavailable, and never fakes digest success", async () => {
  const fetchMock: FetchLike = async (url) => {
    if (url.endsWith("/old-lead/mini-chat")) return jsonResponse({ error: "not found" }, 404);
    if (url.endsWith("/mini-chat/ensure")) {
      return jsonResponse({ error: "unavailable", code: "harness_missing", harness: "codex", message: "codex not installed" }, 503);
    }
    if (url.endsWith("/mini-chat/digest")) {
      if (url.includes("fail-lead")) return jsonResponse({ error: "mailbox enqueue failed" }, 502);
      return jsonResponse({ ok: true, to: "id:ok-lead", sent_at: "2026-12-07T04:00:00Z" }, 200);
    }
    return jsonResponse({ ok: false }, 500);
  };

  const client = createMiniChatClient(fetchMock);

  const unsupported = await client.getState("old-lead");
  assert.equal(unsupported.unsupported, true);

  const ensureFail = await client.ensure("lead-1");
  assert.equal(ensureFail.ok, false);
  assert.equal(ensureFail.status, 503);
  assert.equal(ensureFail.unavailable?.code, "harness_missing");

  const digestFail = await client.sendDigest("fail-lead", "summary");
  assert.equal(digestFail.ok, false);
  assert.equal(digestFail.status, 502);

  const digestOk = await client.sendDigest("ok-lead", "summary");
  assert.equal(digestOk.ok, true);
  assert.equal(digestOk.to, "id:ok-lead");
});

test("createMiniChatClient returns structured failures on generic 400 and transport errors", async () => {
  const client400 = createMiniChatClient(async () =>
    jsonResponse({ error: "admission denied", code: "mini_request_failed", message: "admission denied" }, 400),
  );
  const rejected = await client400.send("lead-1", "hello");
  assert.equal(rejected.ok, false);
  assert.equal(rejected.status, 400);
  assert.equal(rejected.unavailable, undefined);
  assert.equal(rejected.error, "admission denied");

  const clientNet = createMiniChatClient(async () => {
    throw new TypeError("Failed to fetch");
  });
  const ensureNet = await clientNet.ensure("lead-1");
  assert.equal(ensureNet.ok, false);
  assert.equal(ensureNet.status, 0);
  assert.equal(ensureNet.error, "Failed to fetch");

  const sendNet = await clientNet.send("lead-1", "hello");
  assert.equal(sendNet.ok, false);
  assert.equal(sendNet.status, 0);
  assert.equal(sendNet.error, "Failed to fetch");

  const digestNet = await clientNet.sendDigest("lead-1", "summary");
  assert.equal(digestNet.ok, false);
  assert.equal(digestNet.status, 0);
  assert.equal(digestNet.error, "Failed to fetch");

  const histNet = await clientNet.getHistory("lead-1");
  assert.deepEqual(histNet, { mini_reply_id: "", messages: [], has_more: false });
});

test("createMiniChatClient.reset posts /mini-chat/reset and normalizes state or structured errors", async () => {
  const calls: Array<{ url: string; method?: string; credentials?: RequestCredentials; cache?: RequestCache }> = [];
  const client = createMiniChatClient(async (url, init) => {
    calls.push({ url, method: init?.method, credentials: init?.credentials, cache: init?.cache });
    if (url.includes("lead%20err")) {
      return jsonResponse({ error: "reset failed", code: "mini_request_failed", message: "reset failed" }, 500);
    }
    return jsonResponse({
      lead_reply_id: "lead-1",
      mini_reply_id: "",
      iframe_url: "",
      active: false,
      running: false,
      explicit: { harness: "", provider: "", model: "", effort: "" },
      resolved: { harness: "claude" },
      available_harnesses: ["claude", "codex"],
    });
  });

  const ok = await client.reset("lead-1");
  assert.equal(ok.ok, true);
  assert.equal(ok.status, 200);
  assert.equal(ok.state?.mini_reply_id, "");
  assert.deepEqual(ok.state?.available_harnesses, [
    { harness: "claude", label: "claude" },
    { harness: "codex", label: "codex" },
  ]);
  assert.deepEqual(calls[0], {
    url: "/s/lead-1/mini-chat/reset",
    method: "POST",
    credentials: "same-origin",
    cache: "no-store",
  });

  const fail = await client.reset("lead err");
  assert.equal(fail.ok, false);
  assert.equal(fail.status, 500);
  assert.equal(fail.error, "reset failed");
  assert.equal(calls[1]?.url, "/s/lead%20err/mini-chat/reset");

  const netClient = createMiniChatClient(async () => {
    throw new TypeError("offline");
  });
  const netFail = await netClient.reset("lead-1");
  assert.equal(netFail.ok, false);
  assert.equal(netFail.status, 0);
  assert.equal(netFail.error, "offline");
});
