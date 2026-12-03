"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const css = name => fs.readFileSync(path.join(__dirname, "../assets", name), "utf8");
function rule(source, selector) {
  const body = source.split(selector + " {")[1];
  assert.ok(body, selector);
  return body.split("}")[0];
}

test("motion state changes keep activity height and token box metrics stable", () => {
  assert.match(rule(css("dashboard-conversation.css"), ".activity"), /min-height: 22px/);
  const motion = css("dashboard-conv-motion.css");
  for (const state of ["flash", "shake"]) {
    const body = rule(motion, ".d-turn-tok.d-motion-tok-" + state);
    assert.doesNotMatch(body, /(?:padding|margin|border-width|width|height|font-size)\s*:/);
    assert.match(body, /background:/);
  }
});

test("spinner wrappers contain rotated overflow with room for the circle", () => {
  const conversation = css("dashboard-conversation.css");
  const turn = rule(css("dashboard-conv-turns.css"), ".d-turn > summary.d-turn-sum > .row-icon.d-turn-ico");
  const system = rule(conversation, ".sysline.running .mk");
  for (const body of [turn, system, rule(conversation, ".activity")]) {
    assert.match(body, /contain: layout paint/);
  }
  // 18px leaves room for the 11px circle plus its 2px content-box borders;
  // 16px accommodates the system spinner's 10px circle plus its 2px borders.
  assert.match(turn, /width: 18px/);
  assert.match(turn, /height: 18px/);
  assert.match(system, /min-width: 16px/);
  assert.match(system, /min-height: 16px/);
});
