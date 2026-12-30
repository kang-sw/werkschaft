/* Mock adapter. The view talks to it only through mockApi.get/post, with the
 * same envelope the dashboard uses: {ok, status, data}. Fixture storage is
 * private to this file.
 *
 * Existing contracts mirrored:
 *   GET  /api/account/status                  -> {harness_auth:[...], pi_runtime}
 *   POST /api/account/harness-binary/rescan
 *   POST /api/account/harness-binary/select   {harness, path}
 *   POST /api/account/harness-auth/start      {harness}
 *   POST /api/account/harness-auth/cancel     {harness, attempt}
 * Proposed (new) contracts:
 *   harness_auth[].install = {can_run, host_os, shell, command}
 *   POST /api/account/harness-install/start   {harness}      (never a command)
 *   POST /api/account/harness-install/cancel  {harness, attempt}
 *   harness_auth[].install_attempt = {attempt, state, elapsed_ms, log_tail, reason}
 */
(function () {
  "use strict";
  var COMMANDS = {
    claude: { windows: "irm https://claude.ai/install.ps1 | iex", macos: "curl -fsSL https://claude.ai/install.sh | bash" },
    codex: { windows: 'powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 | iex"', macos: "curl -fsSL https://chatgpt.com/codex/install.sh | sh" },
    agy: { windows: "irm https://antigravity.google/cli/install.ps1 | iex", macos: "curl -fsSL https://antigravity.google/cli/install.sh | bash" }
  };
  // Fixture paths and versions are illustrative.
  var BIN = {
    claude: { windows: "C:\\Users\\me\\.local\\bin\\claude.exe", macos: "/Users/me/.local/bin/claude", version: "2.1.0" },
    codex: { windows: "C:\\Users\\me\\AppData\\Local\\Programs\\OpenAI\\Codex\\bin\\codex.exe", macos: "/Users/me/.local/bin/codex", version: "0.98.0" },
    agy: { windows: "C:\\Users\\me\\AppData\\Local\\agy\\bin\\agy.exe", macos: "/Users/me/.local/bin/agy", version: "1.4.2" }
  };
  var IDS = ["claude", "codex", "agy"];
  var cfg = { os: "windows", viewer: "local", scenario: "success" };
  var db, seq = 0;

  function reset() {
    db = {};
    IDS.forEach(function (id) {
      db[id] = { installed: false, onDisk: false, signedIn: false, path: "", source: "", install: null, signIn: null };
    });
  }
  reset();

  function installLines(id) {
    var win = cfg.os === "windows";
    var name = { claude: "Claude Code", codex: "Codex CLI", agy: "Antigravity CLI" }[id];
    return [
      (win ? "PS> " : "$ ") + COMMANDS[id][cfg.os],
      "Detecting platform: " + (win ? "windows-x64" : "darwin-arm64"),
      "Resolving latest " + name + " release…",
      "Downloading " + name + " " + BIN[id].version + "   18%",
      "Downloading " + name + " " + BIN[id].version + "   47%",
      "Downloading " + name + " " + BIN[id].version + "   81%",
      "Downloading " + name + " " + BIN[id].version + "  100%",
      "Verifying checksum… ok",
      "Installing to " + BIN[id][cfg.os],
      "Updating user PATH…",
      "Installation complete."
    ];
  }
  var FAILURES = {
    network: {
      after: 4, reason: "network",
      lines: ["error: request to https://[redacted]@proxy.corp.example:8080 failed", "error: connection timed out after 30s", "installer exited with code 1"]
    },
    prompt: {
      after: 8, reason: "prompt_required",
      lines: ["Do you want to add the install directory to PATH? [y/N]", "error: no terminal available to read a response (stdin is not a TTY)", "installer exited with code 1"]
    }
  };

  // Attempts advance by wall clock, so polling rate does not change the result.
  function advance(id) {
    var h = db[id], a = h.install;
    if (a && (a.state === "starting" || a.state === "running" || a.state === "cancelling")) {
      var ms = Date.now() - a.startedAt;
      a.elapsed_ms = ms;
      if (a.state === "cancelling") {
        if (Date.now() - a.cancelAt > 700) {
          a.state = "cancelled";
          a.log_tail.push("^C", "process tree terminated");
        }
      } else {
        var fail = FAILURES[a.scenario];
        var lines = installLines(id);
        var n = Math.min(lines.length, 1 + Math.floor(ms / 750));
        if (fail && n >= fail.after) {
          a.state = "failed";
          a.reason = fail.reason;
          a.log_tail = lines.slice(0, fail.after).concat(fail.lines);
        } else {
          a.state = n > 1 ? "running" : "starting";
          a.log_tail = lines.slice(0, n);
          if (n === lines.length) { a.state = "succeeded"; h.onDisk = true; }
        }
      }
    }
    var s = h.signIn;
    if (s && s.state === "waiting" && Date.now() - s.startedAt > 2600) { s.state = "succeeded"; h.signedIn = true; }
  }

  function status() {
    return {
      host_os: cfg.os,
      harness_auth: IDS.map(function (id) {
        advance(id);
        var h = db[id];
        var a = h.install;
        return {
          harness: id,
          available: h.installed,
          auth_required: h.installed && !h.signedIn,
          binary_path: h.installed ? h.path : "",
          binary_source: h.installed ? h.source : "",
          version: h.installed ? BIN[id].version : "",
          sign_in: h.signIn ? { attempt: h.signIn.attempt, state: h.signIn.state } : null,
          install: { can_run: cfg.viewer === "local", host_os: cfg.os, shell: cfg.os === "windows" ? "PowerShell" : "Terminal", command: COMMANDS[id][cfg.os] },
          install_attempt: a ? { attempt: a.attempt, state: a.state, elapsed_ms: a.elapsed_ms, log_tail: a.log_tail.slice(-8), reason: a.reason || "" } : null
        };
      }),
      pi_runtime: { installed: true, version: "0.73.1", bundled: true }
    };
  }

  function reply(data, code) {
    code = code || 200;
    return new Promise(function (res) {
      setTimeout(function () { res({ ok: code < 300, status: code, data: data }); }, 120);
    });
  }

  function post(url, body) {
    var h = body && db[body.harness];
    if (url === "/api/account/harness-binary/rescan") {
      return new Promise(function (res) {
        setTimeout(function () {
          IDS.forEach(function (id) {
            var x = db[id];
            if (x.onDisk && !x.installed) { x.installed = true; x.path = BIN[id][cfg.os]; x.source = "heuristic"; }
          });
          res({ ok: true, status: 200, data: status() });
        }, 900);
      });
    }
    if (!h) return reply({ error: "unknown_harness" }, 400);
    if (url === "/api/account/harness-install/start") {
      if (cfg.viewer !== "local") return reply({ error: "local_viewer_required" }, 403);
      var busy = IDS.some(function (id) {
        var a = db[id].install;
        return a && ["starting", "running", "cancelling"].indexOf(a.state) >= 0;
      });
      if (busy) return reply({ error: "install_in_progress" }, 409);
      h.install = { attempt: "in-" + (++seq), state: "starting", startedAt: Date.now(), elapsed_ms: 0, log_tail: [], scenario: cfg.scenario };
      return reply({ attempt: h.install.attempt, state: "starting" }, 202);
    }
    if (url === "/api/account/harness-install/cancel") {
      var a = h.install;
      if (!a || a.attempt !== body.attempt) return reply({ error: "attempt_changed" }, 409);
      if (a.state === "starting" || a.state === "running") { a.state = "cancelling"; a.cancelAt = Date.now(); }
      return reply({ state: a.state });
    }
    if (url === "/api/account/harness-binary/select") {
      var p = String(body.path || "").trim();
      if (!/^([a-zA-Z]:\\|\/)/.test(p)) return reply({ error: "binary_path_not_absolute" }, 400);
      h.installed = true; h.path = p; h.source = "explicit"; h.install = null;
      return reply(status());
    }
    if (url === "/api/account/harness-auth/start") {
      h.signIn = { attempt: "au-" + (++seq), state: "waiting", startedAt: Date.now() };
      return reply({ attempt: h.signIn.attempt, state: "waiting" });
    }
    if (url === "/api/account/harness-auth/cancel") {
      h.signIn = null;
      return reply({ state: "idle" });
    }
    return reply({ error: "not_found" }, 404);
  }

  window.mockApi = {
    get: function (url) { return url === "/api/account/status" ? reply(status()) : reply({ error: "not_found" }, 404); },
    post: post,
    // Mockup-only controls; not part of any production contract.
    control: {
      set: function (k, v) {
        cfg[k] = v;
        if (k === "os") reset();
      },
      reset: reset,
      // Stands in for the user running a copied command on the host.
      installedOnHost: function (id) { db[id].onDisk = true; }
    }
  };
})();
