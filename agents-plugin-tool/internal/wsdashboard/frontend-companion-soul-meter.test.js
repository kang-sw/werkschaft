const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

function load() {
  const win = { WsSettingsCompanionShared: { state: {} } };
  vm.runInNewContext(fs.readFileSync(__dirname + "/assets/dashboard-settings-companion-soul.js", "utf8"), { window: win, TextEncoder });
  return win.WsSettingsCompanionSoul;
}

test("persona meter anchors on the server's formatted launch-sheet size and tracks edit deltas", () => {
  const soul = load();
  const persona = "# Mina\n\nVoice: warm\n";
  const data = { persona, launchSheetBytes: 120 };
  assert.equal(soul.personaSheetBytes(data, persona), 120, "unedited value shows the stored formatted size, not raw bytes");
  assert.equal(soul.personaSheetBytes(data, persona + "가나"), 126, "an edit shifts by its raw UTF-8 delta");
  assert.equal(soul.personaSheetBytes(data, ""), 100, "deleting text shrinks the estimate");
  assert.equal(soul.personaSheetBytes({ persona: "x".repeat(500), launchSheetBytes: 10 }, ""), 0, "never negative");
});

test("persona meter falls back to raw bytes without a server measurement", () => {
  const soul = load();
  assert.equal(soul.personaSheetBytes(null, "가a"), 4);
  assert.equal(soul.personaSheetBytes({ persona: "abc" }, "가a"), 4);
  assert.equal(soul.personaSheetBytes({ persona: "abc", launchSheetBytes: "n/a" }, "가a"), 4);
});
