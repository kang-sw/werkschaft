const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const { gzipSync } = require("node:zlib");

const assets = path.join(__dirname, "assets");
const loader = "dashboard-companion-clip-v2.js";

for (const [surface, scripts] of [["Dashboard", "pages.go"], ["Rig Studio", "companion_rig_studio.go"]]) {
  test(`${surface} Companion clip engine gzip payload stays within 64 KiB`, (t) => {
    assert.ok(fs.readFileSync(path.join(__dirname, scripts), "utf8").includes(`"${loader}"`));
    const loaderSource = fs.readFileSync(path.join(assets, loader), "utf8");
    const modules = new Set([...loaderSource.matchAll(/import\("\/s\/([a-z0-9.-]+\.mjs)"\)/g)].map(match => match[1]));
    assert.deepEqual([...modules], ["companion-clip-v2.mjs"]);
    let bytes = 0;
    for (const name of modules) {
      const file = path.join(assets, "generated", name);
      if (!fs.existsSync(file) && process.env.WS_REQUIRE_FRONTEND_BUILD !== "1") {
        t.skip("run the frontend build to measure generated modules");
        return;
      }
      const module = fs.readFileSync(file);
      assert.doesNotMatch(module.toString(), /^\s*import\b/m, "generated module must be self-contained");
      bytes += gzipSync(module, { level: 9 }).length;
    }
    assert.ok(bytes <= 64 * 1024, `${surface} loads ${bytes} B of gzip clip engine`);
    t.diagnostic(`${bytes} B gzip`);
  });
}
