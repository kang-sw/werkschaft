import { test } from "node:test";
import assert from "node:assert/strict";
import {
  SettingsTransferModel, TransferError, applySettingsTransfer, checkboxState,
  diagnosticKey, encodeTransferUpload, MAX_TRANSFER_ZIP_BYTES, selectable,
} from "./settings-transfer-model.ts";
import type { TransferRow, TransferScope, TransferApplyRequest } from "./settings-transfer-model.ts";

const selection = { scope: "global" as const, target: "", context: { worktree: "tree", session: "session" } };
const row = (id: string, category = "workflow", extra: Partial<TransferRow> = {}): TransferRow => ({
  id, scope: "global", key: id, category, applicable: true, status: "changed", value: "yes", warnings: [], ...extra,
});
const snapshot = (rows: TransferRow[], revision = "revision") => ({ rows, revision, diagnostics: [] });
function ready(scope: TransferScope = "global") {
  const model = new SettingsTransferModel("import", { ...selection, scope });
  model.setBundle("zip");
  model.install(snapshot([row("a"), row("b")]));
  return model;
}

test("category check propagation ignores disabled leaves and returns only changed keys", () => {
  const rows = [row("a"), row("b"), row("skip", "workflow", { applicable: false, status: "excluded" })];
  const model = new SettingsTransferModel("export", selection, []);
  model.install(snapshot(rows));
  assert.deepEqual(checkboxState(rows, model.selected), { checked: false, mixed: false, disabled: false });
  assert.deepEqual(model.check(["a"], true), ["a"]);
  assert.deepEqual(checkboxState(rows, model.selected), { checked: false, mixed: true, disabled: false });
  assert.deepEqual(model.check(rows.map(row => row.id), true), ["b"]);
  assert.deepEqual(checkboxState(rows, model.selected), { checked: true, mixed: false, disabled: false });
  assert.deepEqual(model.check(["a", "b"], true), []);
  model.check(["a", "b"], false);
  assert.equal(model.selected.size, 0);
  assert.equal(checkboxState([rows[2]!], model.selected).disabled, true);
});

test("sugar defaults survive mode switches and uploads; header defaults include all eligible categories", () => {
  const rows = [row("routing", "tier_routing"), row("tiers", "fixed_tiers"), row("flow")];
  const sugar = new SettingsTransferModel("export", selection, ["tier_routing", "fixed_tiers"]);
  sugar.install(snapshot(rows));
  assert.deepEqual([...sugar.selected], ["routing", "tiers"]);
  sugar.check(["routing"], false);
  sugar.setMode("import");
  sugar.setBundle("zip");
  sugar.install(snapshot(rows));
  assert.deepEqual([...sugar.selected], ["routing", "tiers"]);
  sugar.setMode("export");
  sugar.install(snapshot(rows));
  assert.deepEqual([...sugar.selected], ["tiers"]);
  sugar.setMode("import");
  sugar.setBundle("another zip");
  sugar.install(snapshot(rows));
  assert.deepEqual([...sugar.selected], ["routing", "tiers"]);
  const header = new SettingsTransferModel("export", selection);
  header.install(snapshot(rows));
  assert.equal(header.selected.size, 3);
});

test("all skipped statuses are disabled even if applicability is inconsistent; provider warnings do not block", () => {
  const statuses = ["unknown_key", "excluded", "unsafe_value", "invalid_value", "companion_unavailable", "global_only", "project_bundle", "future_status"];
  const rows = statuses.map(status => row(status, "workflow", { status }));
  const provider = row("tier", "fixed_tiers", { warnings: ["missing_provider"] });
  const model = ready();
  model.install(snapshot([...rows, provider]));
  assert.deepEqual([...model.selected], []); // previously chosen a/b are absent
  model.check([...rows, provider].map(row => row.id), true);
  assert.deepEqual([...model.selected], ["tier"]);
  assert.ok(rows.every(row => !selectable(row)));
  assert.equal(selectable(provider), true);
  assert.equal(diagnosticKey("missing_provider"), "js.settings.transfer.missing_provider");
  assert.equal(diagnosticKey("companion_unavailable"), "js.settings.transfer.companion_unavailable");
  assert.equal(diagnosticKey("project_bundle"), "js.settings.transfer.project_bundle");
  assert.equal(diagnosticKey("<img>"), "js.settings.transfer.skipped");
});

test("selection and target invalidate preview; refreshed preview preserves eligible selection", () => {
  const model = ready();
  assert.equal(model.canApply, true);
  model.check(["b"], false);
  assert.equal(model.canApply, false);
  assert.equal(model.revision, "");
  model.install(snapshot(model.rows, "second"));
  assert.deepEqual([...model.selected], ["a"]);
  assert.equal(model.canApply, true);
  model.setTarget({ ...selection, scope: "project", target: "project-id" });
  assert.equal(model.canApply, false);
  model.install(snapshot(model.rows.map(row => row.id === "a" ? { ...row, applicable: false, status: "global_only" } : row)));
  assert.equal(model.selected.size, 0);
  assert.equal(model.canApply, false);
  assert.throws(() => model.captureApply(), /preview_required/);
});

test("conflicting source values block import but remain exportable; equivalent object ordering is allowed", () => {
  const model = new SettingsTransferModel("import", selection);
  model.setBundle("zip");
  const global = row("global", "workflow", { key: "key", value: { a: 1, b: 2 } });
  const project = row("project", "workflow", { key: "key", scope: "project", value: { b: 2, a: 1 } });
  model.install(snapshot([global, project]));
  assert.equal(model.conflictingSources, false);
  model.install(snapshot([global, { ...project, value: "different" }]));
  assert.equal(model.conflictingSources, true);
  assert.equal(model.canApply, false);
  model.check(["project"], false);
  model.install(snapshot(model.rows));
  assert.equal(model.canApply, true);
  model.setMode("export");
  model.install(snapshot([global, { ...project, value: "different" }]));
  assert.equal(model.conflictingSources, false);
});

test("stale apply keeps ZIP/selection and requires an explicit preview before another apply", async () => {
  const model = ready();
  let writes = 0;
  let refreshes = 0;
  await assert.rejects(applySettingsTransfer(model, async () => {
    writes++;
    throw new TransferError("stale_revision");
  }, async () => { refreshes++; return false; }), /stale_revision/);
  assert.equal(writes, 1);
  assert.equal(refreshes, 0);
  assert.equal(model.bundle, "zip");
  assert.deepEqual([...model.selected], ["a", "b"]);
  assert.equal(model.canApply, false);
  await assert.rejects(applySettingsTransfer(model, async () => { writes++; }, async () => false), /preview_required/);
  assert.equal(writes, 1);
  model.install(snapshot(model.rows, "fresh"));
  assert.equal(model.captureApply().revision, "fresh");
});

test("both target scopes call the parent's both-scope refresh once and show preserved-draft status", async () => {
  for (const scope of ["global", "project"] as const) {
    const model = ready(scope);
    let refreshes = 0;
    const result = await applySettingsTransfer(model, async request => {
      assert.equal(request.scope, scope);
      assert.deepEqual(request.selection, ["a", "b"]);
    }, async () => {
      refreshes++;
      assert.equal(model.revision, "");
      return scope === "project";
    });
    assert.equal(refreshes, 1);
    assert.equal(result, scope === "project" ? "draft_conflict" : "applied");
    assert.equal(model.canApply, false);
  }
});

test("apply captures immutable intent and locks changes across request and refresh", async () => {
  const model = ready();
  let release!: () => void;
  let captured!: TransferApplyRequest;
  const pending = applySettingsTransfer(model, async request => {
    captured = request;
    await new Promise<void>(resolve => { release = resolve; });
  }, async () => {
    assert.equal(model.busy, true);
    return false;
  });
  assert.equal(model.busy, true);
  model.check(["b"], false);
  model.setMode("export");
  model.setBundle("replacement");
  model.setTarget({ ...selection, scope: "project" });
  assert.deepEqual(captured, { ...selection, bundle: "zip", selection: ["a", "b"], revision: "revision" });
  assert.deepEqual([...model.selected], ["a", "b"]);
  assert.equal(model.mode, "import");
  assert.equal(model.bundle, "zip");
  assert.equal(model.target.scope, "global");
  release();
  await pending;
  assert.equal(model.busy, false);
});

test("refresh rejection reports committed success separately and cannot repeat the write", async () => {
  const model = ready();
  let writes = 0;
  await assert.rejects(applySettingsTransfer(model, async () => { writes++; }, async () => { throw new Error("offline"); }), /refresh_error/);
  assert.equal(writes, 1);
  assert.equal(model.revision, "");
  assert.equal(model.canApply, false);
  assert.equal(model.busy, false);
});

test("oversized ZIP is rejected before reading or base64 encoding; small bytes round trip", async () => {
  let reads = 0;
  await assert.rejects(encodeTransferUpload({
    size: MAX_TRANSFER_ZIP_BYTES + 1, arrayBuffer: async () => { reads++; return new ArrayBuffer(0); },
  }), /too_large/);
  assert.equal(reads, 0);
  const bytes = new Uint8Array([80, 75, 0, 255]);
  assert.equal(await encodeTransferUpload({ size: bytes.length, arrayBuffer: async () => bytes.buffer }), "UEsA/w==");
});
