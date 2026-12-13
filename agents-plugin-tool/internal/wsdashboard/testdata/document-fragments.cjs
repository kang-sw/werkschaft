"use strict";
// Production bundles concatenate the per-document layout scheduler and the
// activity-lease registry ahead of their consumers (pages.go
// dashboardScriptFiles and companionScriptFiles). VM fixtures install the same
// real fragments instead of stubbing wsReadPhase/wsWritePhase or
// window.wsActivityLease. The scheduler frames on window.requestAnimationFrame,
// else on the context's setTimeout, so a fixture's fake frame or timer queue
// also drives the read and write phases.
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const WB_ASSETS = path.join(__dirname, "..", "..", "wswhiteboard", "assets");
const source = ["layout-phase.js", "activity-lease.js"]
  .map(name => fs.readFileSync(path.join(WB_ASSETS, name), "utf8"))
  .join("\n;\n");

function installDocumentFragments(ctx) {
  vm.runInContext(source, ctx, { filename: "document-fragments.js" });
}

module.exports = { installDocumentFragments };
