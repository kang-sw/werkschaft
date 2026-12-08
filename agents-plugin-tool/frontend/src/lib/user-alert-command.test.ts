import { test } from "node:test";
import assert from "node:assert/strict";
import { normalizeAlertCommand, commandStatus, canRunCommand } from "./user-alert-command.ts";

test("one-shot metadata is conservative and terminal status is retained", () => {
  assert.equal(normalizeAlertCommand({}), undefined);
  const c = normalizeAlertCommand({label:"Run",line:"echo hi",status:"pending"})!;
  assert.equal(commandStatus(c), "unavailable"); assert.equal(canRunCommand(c), false);
  c.available = true; assert.equal(canRunCommand(c), true);
  for (const status of ["running", "succeeded", "failed", "lost", "expired"]) {
    c.status = status; assert.equal(canRunCommand(c), false); assert.equal(commandStatus(c), status);
  }
  assert.equal(normalizeAlertCommand({label:"Run",line:"true",exit_code:0})?.exit_code,0);
});
