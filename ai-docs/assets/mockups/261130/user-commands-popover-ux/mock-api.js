/* mock-api.js — in-memory adapter that mirrors the dashboard's
   /s/<rid>/user-commands contract. UI code (app.js) only talks to this file;
   swap it for a real fetch wrapper and nothing else changes.

   Every call resolves (never rejects) with an envelope:
     { ok: boolean, status: number, body: object }
   and announces itself through MockApi.on("call", fn) so the mockup's event
   strip can show the exact request that would fire.

   Endpoints modelled
     GET    /s/<rid>/user-commands                   list    -> { commands: [...] }
     POST   /s/<rid>/user-commands                   create  -> { command }
     PUT    /s/<rid>/user-commands/<id>              put     -> { command }
     DELETE /s/<rid>/user-commands/<id>              remove  -> { ok: true }
     POST   /s/<rid>/user-commands/<id>/run          run     -> { run_id, started_at }   (shell, immediately)
     POST   /s/<rid>/user-commands/<id>/ask          ask     -> { queued, chat }         (hands command + prompt to the agent)
     POST   /s/<rid>/user-commands/request           request -> { queued, chat }         (natural-language "add a command")
   Server push (SSE stand-in): MockApi.on("change", fn) fires after the agent
   "registers" a command (MCP session.register_user_command). */
(function () {
  "use strict";

  var listeners = { call: [], change: [], chat: [] };
  var cfg = { min: 140, max: 360, fail: false };
  var seq = 100;
  var runSeq = 0;
  var store = [];

  function seed() {
    seq = 100;
    runSeq = 0;
    store = [
      {
        id: "uc_1", source: "user",
        label: "strata demo (Release + VS 디버거)",
        description: "Release 빌드 후 Visual Studio 디버거에 바로 붙입니다.",
        cwd: "D:/Workspace/Repos/strata",
        line: "set -e\ncmake --build build --config Release --target strata_demo\ndevenv.exe build/Release/strata_demo.exe /debugexe",
        prompt: ""
      },
      {
        id: "uc_2", source: "agent",
        label: "strata demo: Release 빌드(sys_lock) + 실행 (디버그 모드)",
        description: "sys_lock 타깃만 빌드하고 디버그 플래그로 데모를 실행합니다.",
        cwd: "",
        line: "set -e\ncd strata\ncmake --build build --config Release --target sys_lock\n./build/Release/strata_demo --debug --log-level=trace",
        prompt: "빌드가 실패하면 첫 번째 오류 로그만 요약해서 알려줘."
      },
      {
        id: "uc_3", source: "agent",
        label: "Release 빌드 후 Strata Demo 실행",
        description: "",
        cwd: "strata",
        line: "set -e\ncmake --build build --config Release\n./build/Release/strata_demo",
        prompt: ""
      },
      {
        id: "uc_4", source: "agent",
        label: "Release 빌드 후 Strata Demo-Live 실행",
        description: "",
        cwd: "strata",
        line: "set -e\ncmake --build build --config Release\n./build/Release/strata_demo_live --port 7788",
        prompt: ""
      },
      {
        id: "uc_5", source: "user",
        label: "git 상태 + 최근 커밋 요약",
        description: "작업 시작 전 현황 점검용",
        cwd: "agents-plugin-tool",
        line: "git status -sb\ngit log --oneline -n 8",
        prompt: "변경된 파일 중 위험해 보이는 것만 골라서 알려줘."
      },
      {
        id: "uc_6", source: "user",
        label: "wsdashboard Go 테스트 (race)",
        description: "",
        cwd: "agents-plugin-tool/internal/wsdashboard",
        line: "go test -race ./... 2>&1 | tail -40",
        prompt: ""
      }
    ];
  }
  seed();

  function clone(o) { return JSON.parse(JSON.stringify(o)); }
  function emit(kind, ev) {
    listeners[kind].forEach(function (fn) { try { fn(ev); } catch (e) { /* ignore */ } });
  }
  function delay() { return cfg.min + Math.random() * (cfg.max - cfg.min); }

  /* Run one simulated HTTP exchange. `handler` returns {status, body}. */
  function call(method, path, req, handler) {
    return new Promise(function (resolve) {
      var ms = Math.round(delay());
      setTimeout(function () {
        var out;
        if (cfg.fail && method !== "GET") {
          out = { status: 503, body: { error: "agent_unavailable", detail: "시뮬레이션된 서버 오류 (툴바에서 해제)" } };
        } else {
          out = handler();
        }
        var env = { ok: out.status >= 200 && out.status < 300, status: out.status, body: out.body };
        emit("call", { method: method, path: path, req: req === undefined ? null : req, status: out.status, body: out.body, ms: ms });
        resolve(env);
      }, ms);
    });
  }

  function find(id) {
    for (var i = 0; i < store.length; i++) if (store[i].id === id) return i;
    return -1;
  }
  function base(rid) { return "/s/" + rid + "/user-commands"; }
  function sanitize(d, src) {
    return {
      source: src || d.source || "user",
      label: String(d.label || "").trim(),
      description: String(d.description || "").trim(),
      cwd: String(d.cwd || "").trim(),
      line: String(d.line || "").replace(/\s+$/, ""),
      prompt: String(d.prompt || "").trim()
    };
  }

  function chatText(c, line, prompt) {
    var t = "[유저 커맨드 실행 요청] " + c.label + "\n```bash\n" + line + "\n```";
    if (c.cwd) t += "\ncwd: " + c.cwd;
    if (prompt) t += "\n\n지시문: " + prompt;
    return t;
  }

  var api = {
    on: function (kind, fn) { if (listeners[kind]) listeners[kind].push(fn); },
    configure: function (o) { for (var k in o) cfg[k] = o[k]; },
    isFailing: function () { return cfg.fail; },
    reset: function () { seed(); emit("change", { reason: "reset" }); },

    list: function (rid) {
      return call("GET", base(rid), undefined, function () {
        return { status: 200, body: { commands: clone(store) } };
      });
    },

    create: function (rid, draft) {
      var req = sanitize(draft, "user");
      return call("POST", base(rid), req, function () {
        if (!req.label || !req.line) return { status: 422, body: { error: "invalid", detail: "label and line are required" } };
        var c = Object.assign({ id: "uc_" + (++seq) }, req);
        store.push(c);
        return { status: 201, body: { command: clone(c) } };
      });
    },

    put: function (rid, id, draft) {
      var req = sanitize(draft);
      return call("PUT", base(rid) + "/" + id, req, function () {
        var i = find(id);
        if (i < 0) return { status: 404, body: { error: "not_found" } };
        if (!req.label || !req.line) return { status: 422, body: { error: "invalid", detail: "label and line are required" } };
        store[i] = Object.assign({ id: id }, req, { source: store[i].source });
        return { status: 200, body: { command: clone(store[i]) } };
      });
    },

    remove: function (rid, id) {
      return call("DELETE", base(rid) + "/" + id, undefined, function () {
        var i = find(id);
        if (i < 0) return { status: 404, body: { error: "not_found" } };
        store.splice(i, 1);
        return { status: 200, body: { ok: true } };
      });
    },

    /* Run a shell line right now (no agent involved).
       - quick ▶ (template):  run(rid, id)                          body {}
       - instance drawer:     run(rid, id, {line, persist?, prompt?}) body {line, persist?}
       persist=true also writes the edited line (and prompt, when sent) back
       to the template. Without it the saved template is never mutated. */
    run: function (rid, id, o) {
      var req = {};
      if (o && o.line != null) {
        req.line = String(o.line).replace(/\s+$/, "");
        if (o.persist) { req.persist = true; req.prompt = String(o.prompt || "").trim(); }
      }
      return call("POST", base(rid) + "/" + id + "/run", req, function () {
        var i = find(id);
        if (i < 0) return { status: 404, body: { error: "not_found" } };
        if (req.line !== undefined && !req.line) return { status: 422, body: { error: "invalid", detail: "line is required" } };
        var line = req.line !== undefined ? req.line : store[i].line;
        if (req.persist) { store[i].line = line; store[i].prompt = req.prompt; }
        var run = "run_" + (++runSeq);
        return { status: 202, body: { run_id: run, started_at: new Date().toISOString(), cwd: store[i].cwd || null, line: line, instance: req.line !== undefined, persisted: !!req.persist } };
      });
    },

    /* Hand the (possibly edited) command + prompt to the lead agent as a chat
       message. persist=true additionally writes the edits back to the template. */
    ask: function (rid, id, o) {
      var req = { line: String(o.line || "").replace(/\s+$/, ""), prompt: String(o.prompt || "").trim(), persist: !!o.persist };
      return call("POST", base(rid) + "/" + id + "/ask", req, function () {
        var i = find(id);
        if (i < 0) return { status: 404, body: { error: "not_found" } };
        if (!req.line) return { status: 422, body: { error: "invalid", detail: "line is required" } };
        var chat = { to: "lead", role: "user", text: chatText(store[i], req.line, req.prompt) };
        if (req.persist) {
          store[i].line = req.line;
          store[i].prompt = req.prompt;
        }
        emit("chat", chat);
        return { status: 202, body: { queued: true, persisted: req.persist, chat: chat } };
      });
    },

    /* "+ 새 커맨드 -> 에이전트에게 요청": ask the agent to register one. */
    request: function (rid, text) {
      var req = { request: String(text || "").trim() };
      return call("POST", base(rid) + "/request", req, function () {
        if (!req.request) return { status: 422, body: { error: "invalid", detail: "request is empty" } };
        var chat = { to: "lead", role: "user", text: "[유저 커맨드 추가 요청]\n" + req.request + "\n\n(session.register_user_command 로 등록해 주세요)" };
        emit("chat", chat);
        /* Simulated agent follow-up: MCP register_user_command -> SSE change. */
        setTimeout(function () {
          var c = {
            id: "uc_" + (++seq), source: "agent",
            label: req.request.length > 34 ? req.request.slice(0, 33) + "…" : req.request,
            description: "에이전트가 요청을 바탕으로 등록했습니다.",
            cwd: "",
            line: "echo \"TODO: " + req.request.replace(/["`$\\]/g, "").slice(0, 60) + "\"",
            prompt: ""
          };
          store.push(c);
          emit("call", { method: "MCP", path: "session.register_user_command", req: { label: c.label, line: c.line }, status: 200, body: { id: c.id }, ms: 0 });
          emit("change", { reason: "agent_registered", id: c.id });
        }, 1500);
        return { status: 202, body: { queued: true, chat: chat } };
      });
    }
  };

  window.MockApi = api;
})();
