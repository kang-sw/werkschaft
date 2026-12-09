/* mock-api.js — fixture adapter for the file-explorer Details sort/group mockup.
 *
 * Mirrors the real `fs/list` route (fs_routes.go `fsListAnswer` / `fsEntry`),
 * plus the two T0-extended entry fields this mockup proposes:
 *
 *   fsEntry      { name, dir?, link?, ign?, st?, gone?, size?, mtime? }
 *                  size  = bytes (files only; omitted/0 on directories)
 *                  mtime = Unix seconds (omitted when unknown)
 *   fsListAnswer { root, name, session, dir, abs, sep, repo, more?, entries[] }
 *
 * The UI (explorer.js) only calls MockApi.request("fs/list", {dir, scenario})
 * and handles the same three states the real pane has: loading, error, answer.
 * Everything below this line is fixture storage; nothing here is UI logic.
 */
(function () {
  "use strict";

  var FS_LIST_MAX = 2000; // fs_routes.go fsListMax
  // Deterministic mock "now": 2026-12-18 14:30 KST (a Friday, mid-month, so every
  // standard Windows bucket is reachable).
  var NOW_SEC = Date.UTC(2026, 11, 18, 5, 30) / 1000;

  // KST wall-clock -> Unix seconds.
  function t(y, m, d, h, mi) { return Date.UTC(y, m - 1, d, h - 9, mi || 0) / 1000; }
  function dir(name, mtime, extra) { return Object.assign({ name: name, dir: true, mtime: mtime }, extra || {}); }
  function file(name, size, mtime, extra) { return Object.assign({ name: name, size: size, mtime: mtime }, extra || {}); }
  var KB = 1024, MB = 1024 * 1024;

  // One entry per Windows-Explorer date bucket at least, spanning bytes -> 100+ MB.
  function baseEntries() {
    return [
      // 오늘 (Fri 2026-12-18)
      dir("assets", t(2026, 12, 18, 14, 15), { st: "*" }),
      dir("tmp", t(2026, 12, 18, 9, 12), { ign: true }),
      file("ROADMAP.md", 12.4 * KB, t(2026, 12, 18, 14, 15), { st: "M" }),
      file("bench_render.py", 3.8 * KB, t(2026, 12, 18, 11, 2), { st: "M" }),
      file("notes-2026-12.md", 8.9 * KB, t(2026, 12, 18, 9, 48), { st: "A" }),
      file("bundle.js", 1.3 * MB, t(2026, 12, 18, 13, 50), { ign: true }),
      // 어제 (12-17)
      dir("drafts", t(2026, 12, 17, 13, 35), { st: "U" }),
      file("design-review.pdf", 3.8 * MB, t(2026, 12, 17, 13, 35)),
      file("meeting-1217.md", 5.2 * KB, t(2026, 12, 17, 18, 20), { st: "U" }),
      file("config.yaml", 2.2 * KB, t(2026, 12, 17, 9, 5)),
      // 이번 주 초 (Sun 12-13 .. Wed 12-16)
      dir("figures", t(2026, 12, 16, 16, 5)),
      file("plan-v2.md", 22.7 * KB, t(2026, 12, 16, 10, 15)),
      file("sync-log.txt", 640 * KB, t(2026, 12, 14, 22, 40)),
      file(".env.local", 214, t(2026, 12, 15, 21, 0), { ign: true }),
      file("build.log", 2.4 * MB, t(2026, 12, 13, 8, 0), { ign: true }),
      // 지난 주 (Sun 12-06 .. Sat 12-12)
      dir("exports", t(2026, 12, 10, 17, 45)),
      dir(".cache", t(2026, 12, 11, 10, 10), { ign: true }),
      file("wireframe.png", 842 * KB, t(2026, 12, 10, 15, 30)),
      file("export-0412.csv", 4.8 * MB, t(2026, 12, 8, 9, 0)),
      file("spec-draft.md", 31 * KB, t(2026, 12, 7, 18, 5)),
      file("Beta.md", 1.2 * KB, t(2026, 12, 6, 12, 0)),
      // 이번 달 초 (12-01 .. 12-05)
      dir("snapshots", t(2026, 12, 3, 10, 30)),
      file("release-notes.md", 9.7 * KB, t(2026, 12, 4, 11, 20)),
      file("bench-baseline.json", 188 * KB, t(2026, 12, 2, 16, 40)),
      // 지난 달 (November)
      dir("node_modules", t(2026, 11, 28, 9, 40), { ign: true }),
      { name: "deps-link", link: true, mtime: t(2026, 11, 20, 8, 0) }, // symlink: neither dir nor sized
      file("renderer-0f3a.heapsnapshot", 12.1 * MB, t(2026, 11, 28, 9, 40)),
      file("metrics.json", 96.4 * KB, t(2026, 11, 14, 14, 0)),
      // 올해 초 (Jan–Oct 2026)
      file("arch.svg", 48 * KB, t(2026, 10, 30, 11, 20)),
      file("trace-export.json.gz", 118.6 * MB, t(2026, 10, 14, 19, 45)),
      file("q3-summary.pdf", 1.6 * MB, t(2026, 9, 22, 10, 0)),
      file("dataset.parquet", 104.2 * MB, t(2026, 8, 15, 15, 30)),
      file("Makefile", 1.8 * KB, t(2026, 1, 12, 10, 0)),
      file("api-notes.md", 7.5 * KB, t(2026, 1, 5, 9, 30)),
      // 오래 전 (before 2026)
      dir("archive", t(2025, 9, 12, 11, 20)),
      dir("legacy", t(2024, 3, 4, 10, 0)),
      file("old-notes.txt", 2.1 * KB, t(2025, 11, 10, 20, 10)),
      file("Zeta.md", 6.4 * KB, t(2025, 6, 3, 9, 0)),
      file("thesis.docx", 1.9 * MB, t(2024, 6, 18, 14, 25)),
      file(".gitignore", 512, t(2024, 3, 2, 9, 0)),
      file("LICENSE", 11358, t(2024, 3, 2, 9, 0)),
      file("512-bytes.bin", 512, t(2024, 2, 20, 8, 0))
    ].map(function (e) { if (e.size) e.size = Math.round(e.size); return e; });
  }

  // 1,962 deterministic filler files so the "more: true" scenario really carries
  // fsListMax entries (the server cuts there and sets more).
  function fillerEntries(count) {
    var out = [], seed = 20261209;
    function rnd() { seed = (seed * 1664525 + 1013904223) >>> 0; return seed / 4294967296; }
    for (var i = 1; i <= count; i++) {
      var days = Math.floor(Math.pow(rnd(), 2.2) * 700); // skew to recent
      var mtime = NOW_SEC - days * 86400 - Math.floor(rnd() * 86400);
      var ext = rnd() < 0.7 ? "json" : rnd() < 0.5 ? "log" : "txt";
      out.push(file("trace-" + String(i).padStart(4, "0") + "." + ext, Math.round(200 + rnd() * rnd() * 5 * MB), mtime));
    }
    return out;
  }

  function answer(scenario, dirPath) {
    var entries = baseEntries(), more = false;
    if (scenario === "more") {
      entries = entries.concat(fillerEntries(FS_LIST_MAX - entries.length)).slice(0, FS_LIST_MAX);
      more = true;
    }
    // The server lists folders first, then name, case-insensitively (fs_routes.go sortEntries).
    entries.sort(function (a, b) {
      if (!!a.dir !== !!b.dir) return a.dir ? -1 : 1;
      var la = a.name.toLowerCase(), lb = b.name.toLowerCase();
      return la < lb ? -1 : la > lb ? 1 : a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
    });
    var res = {
      root: "D:/Workspace/Repos/devenv", name: "devenv", session: true, dir: dirPath || "ai-docs/reports",
      abs: "D:\\Workspace\\Repos\\devenv\\" + (dirPath || "ai-docs/reports").replace(/\//g, "\\"), sep: "\\", repo: true, entries: entries
    };
    if (more) res.more = true;
    return res;
  }

  var failNext = false, latency = 140;
  window.MockApi = {
    NOW_SEC: NOW_SEC,
    FS_LIST_MAX: FS_LIST_MAX,
    failNext: function () { failNext = true; },
    setLatency: function (ms) { latency = ms; },
    // Resolves with the same JSON the real route answers, or rejects with the
    // {status, message} shape the pane's error row prints.
    request: function (route, params) {
      params = params || {};
      return new Promise(function (resolve, reject) {
        setTimeout(function () {
          if (failNext) { failNext = false; reject({ status: 500, message: "목록을 읽지 못했습니다 (모의 오류)" }); return; }
          if (route !== "fs/list") { reject({ status: 404, message: "unknown route " + route }); return; }
          resolve(JSON.parse(JSON.stringify(answer(params.scenario, params.dir))));
        }, latency);
      });
    }
  };
})();
