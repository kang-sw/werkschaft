"use strict";
// The dashboard bundle concatenates the per-document layout scheduler and the
// activity-lease registry ahead of dashboard-companion-relay.js
// (pages.go dashboardScriptFiles). Relay VM fixtures install the same real
// fragments instead of stubbing wsReadPhase or window.wsActivityLease.
// With no window.requestAnimationFrame the scheduler frames on the context's
// setTimeout, so a fixture's fake timer queue also drives the read phase.
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const WB_ASSETS = path.join(__dirname, "..", "..", "wswhiteboard", "assets");
const source = ["layout-phase.js", "activity-lease.js"]
  .map(name => fs.readFileSync(path.join(WB_ASSETS, name), "utf8"))
  .join("\n;\n");

function installRelayPrelude(ctx) {
  vm.runInContext(source, ctx, { filename: "relay-prelude.js" });
}

module.exports = { installRelayPrelude };
