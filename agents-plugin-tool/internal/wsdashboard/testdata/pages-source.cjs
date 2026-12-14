"use strict";
// Source-order contract helper: returns pages.go with every ordered script
// manifest that moved to script_bundles.go (`var dashboard*ScriptFiles =
// []string{...}`) inlined at its use site as `get("name") + ...`, so source
// order checks written against the pre-split pages.go keep reading the real
// serving order.
const fs = require("node:fs");
const path = require("node:path");

const pkgDir = path.join(__dirname, "..");

function bundleManifests() {
  const src = fs.readFileSync(path.join(pkgDir, "script_bundles.go"), "utf8");
  const out = new Map();
  for (const m of src.matchAll(/^var (dashboard[A-Za-z]*ScriptFiles) = \[\]string\{([^}]*)\}/gm)) {
    const items = m[2].split(",").map((s) => s.trim()).filter(Boolean);
    out.set(m[1], items.map((it) => (it.startsWith("\"") ? `get(${it})` : it)).join(" + "));
  }
  return out;
}

function pagesSource() {
  const pages = fs.readFileSync(path.join(pkgDir, "pages.go"), "utf8");
  const manifests = bundleManifests();
  return pages.replace(/\b(dashboard[A-Za-z]*ScriptFiles)\b/g, (name) => manifests.get(name) || name);
}

module.exports = { pagesSource, bundleManifests };
