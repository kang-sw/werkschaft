import assert from "node:assert/strict";
import { test } from "node:test";
import {
  checkedLabel,
  classifyFailure,
  confirmBody,
  desktopView,
  fetchIsStale,
  harnessRowKind,
  isSlim,
  OUTPUT_TAIL_CHARS,
  parseEnvelope,
  parsePayload,
  parsePlan,
  planMatches,
  retryOpensPlan,
  STALE_AFTER_MS,
  updateCount,
  type DesktopFacts,
  type HarnessUpdate,
} from "./updates-model.ts";

function nth<T>(a: readonly T[], i: number): T {
  const v = a[i];
  assert.ok(v !== undefined, "missing item " + i);
  return v;
}

function harness(over: Partial<HarnessUpdate> = {}): HarnessUpdate {
  return {
    name: "codex",
    label: "Codex",
    available: true,
    current: "1.0.0",
    latest: "1.1.0",
    updateAvailable: true,
    remoteCheck: "ok",
    channel: "npm",
    canAutoUpdate: true,
    cmd: "npm i -g @openai/codex@latest",
    binaryPath: "C:/bin/codex.exe",
    sessions: [],
    ...over,
  };
}

test("parsePayload maps the wire shape and drops nameless harnesses", () => {
  const p = parsePayload({
    checked_at: 1700000000000,
    check_error: "",
    remote_check_enabled: true,
    platform: "windows",
    harnesses: [
      { name: "claude", label: "Claude Code", available: true, current: "2.0.0", latest: "2.1.0", update_available: true, remote_check: "ok", channel: "native", can_auto_update: true, cmd: "claude update", binary_path: "/x/claude", sessions: [{ id: "a1", title: "Fix bug", kind: "hosted" }, { id: "", title: "" }] },
      { label: "no name" },
      "junk",
    ],
  });
  assert.ok(p);
  assert.equal(p.checkedAt, 1700000000000);
  assert.equal(p.platform, "windows");
  assert.equal(p.harnesses.length, 1);
  const h = nth(p.harnesses, 0);
  assert.equal(h.updateAvailable, true);
  assert.equal(h.binaryPath, "/x/claude");
  assert.deepEqual(h.sessions, [{ id: "a1", title: "Fix bug", kind: "hosted" }]);
  assert.equal(parsePayload({ harnesses: "nope" }), null);
  assert.equal(parsePayload(null), null);
});

test("parseEnvelope separates ok data from coded errors", () => {
  assert.deepEqual(parseEnvelope(200, JSON.stringify({ ok: true, data: { x: 1 } })), { ok: true, data: { x: 1 } });
  const locked = parseEnvelope(409, JSON.stringify({ ok: false, error: { code: "binary_locked", message: "busy", details: { pids: [4] } } }));
  assert.equal(locked.ok, false);
  if (!locked.ok) {
    assert.equal(locked.error.code, "binary_locked");
    assert.deepEqual(locked.error.details, { pids: [4] });
  }
  const html = parseEnvelope(502, "<html>bad gateway</html>");
  assert.equal(html.ok, false);
  if (!html.ok) assert.equal(html.error.code, "http_502");
  const net = parseEnvelope(0, "");
  if (!net.ok) assert.equal(net.error.code, "network");
});

test("the confirming stop body carries exactly the planned incarnations, [] when none", () => {
  const h = harness();
  const empty = parsePlan({ sessions: [], external_processes: [] }, h);
  assert.equal(JSON.stringify(confirmBody(empty)), "{\"confirmed_processes\":[]}");
  const plan = parsePlan({
    sessions: [{ id: "s1", title: "Session", kind: "hosted" }],
    external_processes: [
      { pid: 41, birth: "133700", image_path: "C:/bin/codex.exe" },
      { pid: 0, birth: "x" },
      { pid: 42, birth: "" },
      { pid: 1.5, birth: "y" },
    ],
  }, h);
  assert.equal(JSON.stringify(confirmBody(plan)), "{\"confirmed_processes\":[{\"pid\":41,\"birth\":\"133700\"}]}");
  assert.equal(plan.name, "codex");
  assert.equal(plan.binaryPath, h.binaryPath);
  assert.equal(plan.latest, h.latest);
});

test("a plan only confirms against the unchanged harness target", () => {
  const h = harness();
  const plan = parsePlan({}, h);
  assert.equal(planMatches(plan, h), true);
  assert.equal(planMatches(plan, harness({ binaryPath: "D:/other/codex.exe" })), false);
  assert.equal(planMatches(plan, harness({ latest: "1.2.0" })), false);
  assert.equal(planMatches(plan, harness({ updateAvailable: false })), false);
  assert.equal(planMatches(plan, harness({ name: "claude" })), false);
  assert.equal(planMatches(plan, undefined), false);
  assert.equal(planMatches(null, h), false);
});

test("the header counts available harness updates and only a stable desktop offer", () => {
  const p = parsePayload({ harnesses: [
    { name: "a", available: true, update_available: true },
    { name: "b", available: true, update_available: false },
    { name: "c", available: false, update_available: true },
  ] });
  assert.equal(updateCount(p, null), 1);
  assert.equal(updateCount(p, { phase: "available", version: "2", action: "", skipped: false }), 2);
  assert.equal(updateCount(p, { phase: "ready", version: "2", action: "", skipped: false }), 2);
  assert.equal(updateCount(p, { phase: "available", version: "2", action: "canary", skipped: false }), 1);
  assert.equal(updateCount(p, { phase: "ready", version: "2", action: "stable-return", skipped: false }), 1);
  assert.equal(updateCount(p, { phase: "none", version: "", action: "", skipped: false }), 1);
  assert.equal(updateCount(null, null), 0);
});

test("checkedLabel and fetchIsStale bucket elapsed time", () => {
  const now = 10 * 24 * 3600 * 1000;
  assert.deepEqual(checkedLabel(now, 0), { key: "js.updates.checked.never", args: [] });
  assert.deepEqual(checkedLabel(now, now - 30 * 1000), { key: "js.updates.checked.now", args: [] });
  assert.deepEqual(checkedLabel(now, now - 5 * 60000), { key: "js.updates.checked.min", args: [5] });
  assert.deepEqual(checkedLabel(now, now - 3 * 3600000), { key: "js.updates.checked.hour", args: [3] });
  assert.deepEqual(checkedLabel(now, now - 50 * 3600000), { key: "js.updates.checked.day", args: [2] });
  assert.equal(fetchIsStale(now, 0), true);
  assert.equal(fetchIsStale(now, now - STALE_AFTER_MS), false);
  assert.equal(fetchIsStale(now, now - STALE_AFTER_MS - 1), true);
});

function facts(over: Partial<DesktopFacts> = {}): DesktopFacts {
  return { phase: null, state: "", running: "0.57.0", runningCanary: false, caps: { canary: true, stable: true }, canaryOpen: false, ...over };
}

test("desktopView keeps the stable primary and folds manual selections underneath", () => {
  assert.deepEqual(desktopView(facts()).primary, { kind: "unchecked" });
  const latest = desktopView(facts({ phase: { phase: "none", version: "", action: "", skipped: false } }));
  assert.equal(latest.primary.kind, "latest");
  assert.equal(latest.canaryLink, true);
  assert.equal(latest.stableReturn, false);

  const offer = desktopView(facts({ phase: { phase: "available", version: "0.58.0", action: "", skipped: true }, state: "downloading" }));
  assert.deepEqual(offer.primary, { kind: "offer", version: "0.58.0", downloading: true, skipped: true });

  const canary = desktopView(facts({ phase: { phase: "available", version: "0.58.0-canary.1", action: "canary", skipped: false } }));
  assert.equal(canary.primary.kind, "latest");
  assert.deepEqual(canary.selection, { kind: "canary-offer", version: "0.58.0-canary.1", downloading: false });
  assert.equal(canary.canaryLink, false);

  const back = desktopView(facts({ runningCanary: true, phase: { phase: "ready", version: "0.57.0", action: "stable-return", skipped: false } }));
  assert.deepEqual(back.selection, { kind: "stable-ready", version: "0.57.0" });
  assert.equal(back.stableReturn, false);
});

test("desktopView gates the canary disclosure and stable return on bridge capabilities", () => {
  const open = desktopView(facts({ canaryOpen: true, phase: { phase: "none", version: "", action: "", skipped: false } }));
  assert.deepEqual(open.selection, { kind: "canary-confirm" });
  assert.equal(open.canaryLink, false);
  const old = desktopView(facts({ canaryOpen: true, runningCanary: true, caps: { canary: false, stable: false } }));
  assert.deepEqual(old.selection, { kind: "none" });
  assert.equal(old.canaryLink, false);
  assert.equal(old.stableReturn, false);
  const onCanary = desktopView(facts({ runningCanary: true, phase: { phase: "none", version: "", action: "", skipped: false } }));
  assert.equal(onCanary.stableReturn, true);
  const staged = desktopView(facts({ runningCanary: true, phase: { phase: "ready", version: "0.58.0", action: "", skipped: false } }));
  assert.equal(staged.stableReturn, false);
});

test("harnessRowKind: Windows gets plan actions, other platforms copy commands", () => {
  assert.equal(harnessRowKind(harness({ available: false }), "windows"), "missing");
  assert.equal(harnessRowKind(harness({ updateAvailable: false }), "windows"), "latest");
  assert.equal(harnessRowKind(harness({ updateAvailable: false, remoteCheck: "unsupported" }), "darwin"), "unsupported");
  assert.equal(harnessRowKind(harness({ updateAvailable: false, remoteCheck: "disabled" }), "darwin"), "disabled");
  assert.equal(harnessRowKind(harness({ updateAvailable: false, remoteCheck: "error" }), "darwin"), "error");
  assert.equal(harnessRowKind(harness(), "windows"), "auto");
  assert.equal(harnessRowKind(harness({ canAutoUpdate: false }), "windows"), "manual-windows");
  assert.equal(harnessRowKind(harness(), "darwin"), "copy");
  assert.equal(harnessRowKind(harness({ cmd: "" }), "linux"), "manual");
  for (const k of ["missing", "latest", "unsupported", "disabled", "error"] as const) assert.equal(isSlim(k), true);
  for (const k of ["auto", "manual-windows", "copy", "manual"] as const) assert.equal(isSlim(k), false);
});

test("classifyFailure maps coded errors; only locked/failed/timeout retry through a fresh plan", () => {
  const f = (code: string, details: Record<string, unknown> = {}, message = "") => classifyFailure({ status: 409, code, message, details });
  assert.equal(f("binary_locked", { pids: [1] }).kind, "locked");
  assert.equal(f("harness_busy").kind, "busy");
  assert.equal(f("binary_changed").kind, "changed");
  assert.deepEqual(f("manual_update_required", { channel: "brew", cmd: "brew upgrade x" }), { kind: "manual", detail: "brew upgrade x", output: "" });
  assert.equal(f("unsupported_platform").kind, "unsupported");
  assert.deepEqual(f("update_failed", { exit_code: 3, output: "boom" }), { kind: "failed", detail: "3", output: "boom" });
  assert.equal(f("update_failed", { timed_out: true }).kind, "timeout");
  const long = "x".repeat(OUTPUT_TAIL_CHARS + 10) + "END";
  assert.equal(f("update_failed", { output: long }).output.length, OUTPUT_TAIL_CHARS);
  assert.ok(f("update_failed", { output: long }).output.endsWith("END"));
  assert.deepEqual(f("internal_error", {}, "oops"), { kind: "other", detail: "oops", output: "" });
  assert.equal(retryOpensPlan("locked"), true);
  assert.equal(retryOpensPlan("failed"), true);
  assert.equal(retryOpensPlan("timeout"), true);
  for (const k of ["busy", "changed", "manual", "unsupported", "other"] as const) assert.equal(retryOpensPlan(k), false);
});
