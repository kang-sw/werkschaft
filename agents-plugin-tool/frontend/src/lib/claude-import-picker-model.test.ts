import test from "node:test";
import assert from "node:assert/strict";
import {
  buildJobRequestBody,
  buildJobSteps,
  buildPreviewQuery,
  buildSessionsQuery,
  buildTargetSummary,
  clampPage,
  computeTotalPages,
  createDebouncer,
  extractSessionIdPrefix,
  formatByteSize,
  formatRelativeTime,
  isJobTerminal,
  parseApiError,
  validateManualSource,
  type ClaudeImportLaunchSpec,
  type ClaudeImportSourceSelection,
} from "./claude-import-picker-model.ts";

const sampleLaunch: ClaudeImportLaunchSpec = {
  root: "/workspace/demo",
  harness: "codex",
  provider: "openai",
  model: "gpt-5",
  effort: "high",
  label: "Continued chat",
  permission_level: "workdir-write",
  permission_full_ack: false,
  approval_strategy: "native_auto",
  permission_mode: "",
  isolation: true,
  whiteboard_first: true,
  conversation_history: false,
  dashboard_control: false,
  tier_bundle: "deep",
};

test("validateManualSource accepts valid session IDs and POSIX/Windows absolute .jsonl paths", () => {
  assert.deepEqual(validateManualSource("sess_12345678"), {
    ok: true,
    kind: "session_id",
    session_id: "sess_12345678",
  });
  assert.deepEqual(validateManualSource("  a1b2c3d4-e5f6-7890-abcd-ef1234567890  "), {
    ok: true,
    kind: "session_id",
    session_id: "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
  });
  assert.deepEqual(validateManualSource("/Users/dev/.claude/projects/demo/abc.jsonl"), {
    ok: true,
    kind: "file_path",
    file_path: "/Users/dev/.claude/projects/demo/abc.jsonl",
  });
  assert.deepEqual(validateManualSource('"C:\\Users\\dev\\.claude\\projects\\demo\\abc.jsonl"'), {
    ok: true,
    kind: "file_path",
    file_path: "C:\\Users\\dev\\.claude\\projects\\demo\\abc.jsonl",
  });
  assert.deepEqual(validateManualSource("D:/work/transcript.JSONL"), {
    ok: true,
    kind: "file_path",
    file_path: "D:/work/transcript.JSONL",
  });
  assert.deepEqual(validateManualSource("\\\\server\\share\\claude\\abc.jsonl"), {
    ok: true,
    kind: "file_path",
    file_path: "\\\\server\\share\\claude\\abc.jsonl",
  });
});

test("validateManualSource rejects empty, short/overlong IDs, relative paths, and non-jsonl files", () => {
  assert.deepEqual(validateManualSource(""), { ok: false, reason: "empty" });
  assert.deepEqual(validateManualSource("   "), { ok: false, reason: "empty" });
  assert.deepEqual(validateManualSource("short77"), { ok: false, reason: "invalid" });
  assert.deepEqual(validateManualSource("a".repeat(129)), { ok: false, reason: "invalid" });
  assert.deepEqual(validateManualSource("./relative/session.jsonl"), { ok: false, reason: "invalid" });
  assert.deepEqual(validateManualSource("relative/session.jsonl"), { ok: false, reason: "invalid" });
  assert.deepEqual(validateManualSource("/tmp/session.json"), { ok: false, reason: "invalid" });
  assert.deepEqual(validateManualSource("/tmp/session.txt"), { ok: false, reason: "invalid" });
  assert.deepEqual(validateManualSource("bad id with spaces"), { ok: false, reason: "invalid" });
});

test("pagination math and clamping handle zero, exact multiples, and overflow", () => {
  assert.equal(computeTotalPages(0, 8), 1);
  assert.equal(computeTotalPages(1, 8), 1);
  assert.equal(computeTotalPages(8, 8), 1);
  assert.equal(computeTotalPages(9, 8), 2);
  assert.equal(computeTotalPages(24, 8), 3);
  assert.equal(clampPage(0, 20, 8), 1);
  assert.equal(clampPage(2, 20, 8), 2);
  assert.equal(clampPage(99, 20, 8), 3);
});

test("byte size, session id prefix, and relative time format cleanly", () => {
  assert.equal(formatByteSize(0), "0 B");
  assert.equal(formatByteSize(512), "512 B");
  assert.equal(formatByteSize(1536), "1.5 KiB");
  assert.equal(formatByteSize(6 * 1024 * 1024), "6.0 MiB");
  assert.equal(extractSessionIdPrefix("abcdef1234567890"), "abcdef12");
  assert.equal(extractSessionIdPrefix("short"), "short");

  const tr = (k: string, ...a: Array<string | number>) => (a.length ? `${k}:${a.join(",")}` : k);
  const now = Date.parse("2026-12-13T12:00:00Z");
  assert.equal(formatRelativeTime("2026-12-13T11:59:45Z", now, tr), "js.claude_import.time_now");
  assert.equal(formatRelativeTime("2026-12-13T11:45:00Z", now, tr), "js.claude_import.time_min:15");
  assert.equal(formatRelativeTime("2026-12-13T09:00:00Z", now, tr), "js.claude_import.time_hour:3");
  assert.equal(formatRelativeTime("2026-12-10T12:00:00Z", now, tr), "js.claude_import.time_day:3");
  assert.equal(formatRelativeTime("2026-09-01T12:00:00Z", now, tr), "2026-09-01");
  assert.equal(formatRelativeTime("not-a-date", now, tr), "");
});

test("parseApiError reads JSON error/message, plain text http.Error bodies, and status fallback", () => {
  assert.equal(parseApiError(429, "too many concurrent imports", "fallback"), "too many concurrent imports");
  assert.equal(parseApiError(403, '{"error":"full permission requires ack"}', "fallback"), "full permission requires ack");
  assert.equal(parseApiError(400, '{"message":"bad launch"}', "fallback"), "bad launch");
  assert.equal(parseApiError(500, "", "Request failed"), "Request failed (HTTP 500)");
});

test("buildJobSteps maps running, done, failed, and cancelled states to 4 ordered steps", () => {
  assert.deepEqual(
    buildJobSteps({ job_id: "j1", status: "running", step: "summarize", progress_pct: 45 }),
    {
      progressPct: 45,
      steps: [
        { key: "preprocess", state: "done" },
        { key: "summarize", state: "active" },
        { key: "create_session", state: "pending" },
        { key: "done", state: "pending" },
      ],
    },
  );
  assert.deepEqual(
    buildJobSteps({ job_id: "j1", status: "done", step: "done", progress_pct: 100 }),
    {
      progressPct: 100,
      steps: [
        { key: "preprocess", state: "done" },
        { key: "summarize", state: "done" },
        { key: "create_session", state: "done" },
        { key: "done", state: "done" },
      ],
    },
  );
  assert.deepEqual(
    buildJobSteps({ job_id: "j1", status: "failed", step: "create_session", progress_pct: 80 }),
    {
      progressPct: 80,
      steps: [
        { key: "preprocess", state: "done" },
        { key: "summarize", state: "done" },
        { key: "create_session", state: "failed" },
        { key: "done", state: "pending" },
      ],
    },
  );
  assert.equal(isJobTerminal("running"), false);
  assert.equal(isJobTerminal("done"), true);
  assert.equal(isJobTerminal("failed"), true);
  assert.equal(isJobTerminal("cancelled"), true);
});

test("query and job request builders pass mutually exclusive source selectors and exact 15 launch fields", () => {
  assert.equal(
    buildSessionsQuery("/work/a b", "auth bug", 2, 8),
    "/api/claude-import/sessions?workspace=%2Fwork%2Fa+b&q=auth+bug&page=2&page_size=8",
  );
  const pathSel: ClaudeImportSourceSelection = {
    kind: "manual_path",
    file_path: "/home/u/s.jsonl",
    raw: "/home/u/s.jsonl",
  };
  assert.equal(
    buildPreviewQuery(pathSel, "/work/a"),
    "/api/claude-import/preview?path=%2Fhome%2Fu%2Fs.jsonl",
  );
  const idSel: ClaudeImportSourceSelection = {
    kind: "manual_id",
    session_id: "sess_12345678",
    raw: "sess_12345678",
  };
  assert.equal(
    buildPreviewQuery(idSel, "/work/a"),
    "/api/claude-import/preview?session_id=sess_12345678&workspace=%2Fwork%2Fa",
  );

  const reqPath = buildJobRequestBody(pathSel, sampleLaunch);
  assert.deepEqual(reqPath.source, { file_path: "/home/u/s.jsonl", session_id: "" });
  assert.deepEqual(reqPath.launch, sampleLaunch);

  const reqId = buildJobRequestBody(idSel, sampleLaunch);
  assert.deepEqual(reqId.source, { file_path: "", session_id: "sess_12345678" });
  assert.equal("tier_bundle_tier" in reqPath.launch, false);
  assert.equal(buildTargetSummary(sampleLaunch), "codex · gpt-5 · high");
  assert.equal(buildTargetSummary(sampleLaunch, "Codex · gpt-5 · high"), "Codex · gpt-5 · high");

  const withTier = buildJobRequestBody(pathSel, { ...sampleLaunch, tier_bundle: "multi", tier_bundle_tier: " large " });
  assert.equal(withTier.launch.tier_bundle, "multi");
  assert.equal(withTier.launch.tier_bundle_tier, "large");

  const emptyTier = buildJobRequestBody(pathSel, { ...sampleLaunch, tier_bundle: "multi", tier_bundle_tier: "   " });
  assert.equal("tier_bundle_tier" in emptyTier.launch, false);

  const orphanTier = buildJobRequestBody(pathSel, { ...sampleLaunch, tier_bundle: "", tier_bundle_tier: "large" });
  assert.equal("tier_bundle_tier" in orphanTier.launch, false);
});

test("createDebouncer coalesces rapid calls and supports cancellation", () => {
  let nextId = 1;
  const scheduled = new Map<number, { fn: () => void; ms: number }>();
  const debouncer = createDebouncer(180, {
    setTimeout(fn, ms) {
      const id = nextId++;
      scheduled.set(id, { fn, ms });
      return id;
    },
    clearTimeout(id) {
      scheduled.delete(id as number);
    },
  });
  const calls: string[] = [];
  debouncer.schedule(() => calls.push("first"));
  assert.equal(debouncer.pending(), true);
  debouncer.schedule(() => calls.push("second"));
  assert.equal(scheduled.size, 1);
  const [firstEntry] = [...scheduled.entries()];
  assert.ok(firstEntry);
  assert.equal(firstEntry[1].ms, 180);
  scheduled.delete(firstEntry[0]);
  firstEntry[1].fn();
  assert.deepEqual(calls, ["second"]);
  assert.equal(debouncer.pending(), false);

  debouncer.schedule(() => calls.push("third"));
  debouncer.cancel();
  assert.equal(debouncer.pending(), false);
  assert.equal(scheduled.size, 0);
});
