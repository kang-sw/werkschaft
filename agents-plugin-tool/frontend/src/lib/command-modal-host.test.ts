import test from "node:test";
import assert from "node:assert/strict";
import { buildQuickMatchCandidates, queryCommandsPrefix } from "./command-modal-adapters.ts";
import { defaultSettingsSpecs, type HostWindow } from "./command-modal-host.ts";

function executionSettings() {
  const win: Partial<HostWindow> = {
    WsSettingsCatalog: [
      { key: "fs.read_confinement", section: "execution", surface: "hidden" },
      { key: "code_index.enabled", section: "execution" },
    ],
  };
  return defaultSettingsSpecs(key => key, win as HostWindow);
}

test("quick matches include visible execution settings and omit hidden ones", () => {
  const candidates = buildQuickMatchCandidates([], [], executionSettings(), []);
  assert.deepEqual(candidates.map(item => item.id), ["setting:code_index.enabled"]);
});

test("the > prefix offers visible settings and cannot find a hidden key by name", () => {
  const settings = executionSettings();
  const visible = queryCommandsPrefix("code_index.enabled", [], settings, []);
  assert.equal(visible[0]?.setting?.key, "code_index.enabled");
  assert.deepEqual(queryCommandsPrefix("fs.read_confinement", [], settings, []), []);
});
