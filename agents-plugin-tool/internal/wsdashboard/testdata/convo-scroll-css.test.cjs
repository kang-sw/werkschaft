"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readAssetSource } = require("./asset-source.cjs");
const css = name => readAssetSource("wsdashboard", name);
function rule(source, selector) {
  const body = source.split(selector + " {")[1];
  assert.ok(body, selector);
  return body.split("}")[0];
}

test("motion state changes keep activity height and token box metrics stable", () => {
  assert.match(rule(css("dashboard-conversation.css"), ".activity"), /min-height: 22px/);
  const motion = css("dashboard-conv-motion.css");
  const body = rule(motion, ".au-do-child .au-tok.d-motion-tok-flash");
  assert.doesNotMatch(body, /(?:padding|margin|border-width|width|height|font-size)\s*:/);
  assert.match(body, /background:/);
});

test("spinner wrappers contain rotated overflow with room for the circle", () => {
  const conversation = css("dashboard-conversation.css");
  const system = rule(conversation, ".sysline.running .mk");
  for (const body of [system, rule(conversation, ".activity")]) {
    assert.match(body, /contain: layout paint/);
  }
  // The flat footer has no spinner; the live system spinner retains its box.
  assert.match(system, /min-width: 16px/);
  assert.match(system, /min-height: 16px/);
});
