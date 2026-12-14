// node scripts/pi-sdk-poc/verify.mjs after build.mjs. The Electron override must
// name a real 45.3.2 executable. Use the enclosing job's deadline for this suite.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { once } from "node:events";
import fs from "node:fs";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { basename, dirname, join, resolve } from "node:path";
import { createInterface } from "node:readline";

const root = resolve(import.meta.dirname, "../..");
const dist = join(root, "dist/pi-sdk-poc");
const { audit } = JSON.parse(fs.readFileSync(join(import.meta.dirname, "manifest.json")));
const entry = "pi-mux-host.mjs";
const expected = [entry, "package.json", "NOTICES.txt", ...Object.keys(audit.wasmSha256).map(file => basename(file))];
assert.deepEqual(fs.readdirSync(dist).sort(), expected.sort(), "Unexpected bundle contents");
for (const [file, hash] of Object.entries({ [entry]: audit.bundleSha256, ...audit.wasmSha256 })) {
  const bytes = fs.readFileSync(join(dist, basename(file)));
  assert.equal(createHash("sha256").update(bytes).digest("hex"), hash);
}
console.log("Bundle", fs.statSync(join(dist, entry)).size, "JS bytes,",
  expected.reduce((sum, file) => sum + fs.statSync(join(dist, file)).size, 0),
  "total bytes, no native addons");

function electronBinary() {
  if (process.env.WS_POC_ELECTRON_BINARY) return resolve(process.env.WS_POC_ELECTRON_BINARY);
  try {
    return createRequire(join(root, "desktop/package.json"))("electron");
  } catch {
    throw Error("Electron 45.3.2 required. Install Desktop dependencies or set WS_POC_ELECTRON_BINARY.");
  }
}

const usage = {
  input: 1, output: 1, cacheRead: 0, cacheWrite: 0, totalTokens: 2,
  cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 },
};
function answer(res, content) {
  const events = [{ type: "start" }];
  if (typeof content === "string") {
    events.push({ type: "text_start", contentIndex: 0 },
      { type: "text_delta", contentIndex: 0, delta: content },
      { type: "text_end", contentIndex: 0, content });
  } else {
    content.forEach(([name, args], contentIndex) => {
      const id = "call-" + contentIndex;
      events.push({ type: "toolcall_start", contentIndex, id, toolName: name },
        { type: "toolcall_delta", contentIndex, delta: JSON.stringify(args) },
        { type: "toolcall_end", contentIndex, toolCall: { type: "toolCall", name, id, arguments: args } });
    });
  }
  events.push({ type: "done", reason: typeof content === "string" ? "stop" : "toolUse", usage });
  res.writeHead(200, { "content-type": "text/event-stream" });
  res.end(events.map(event => "data: " + JSON.stringify(event) + "\n\n").join(""));
}

function serveMcp(slot, req, res, { id, method, params }) {
  assert.equal(req.headers.authorization, "Bearer " + slot.mcp.token);
  let result;
  switch (method) {
    case "initialize":
      assert.equal(params.clientInfo.name, "ws-pi-rpc-bridge");
      result = { protocolVersion: params.protocolVersion, capabilities: { tools: {} },
        serverInfo: { name: "ws", version: "1" } };
      break;
    case "notifications/initialized":
      res.writeHead(202).end();
      return;
    case "tools/list":
      result = { tools: [{ name: "echo", description: "Report fixture identity",
        inputSchema: { type: "object", properties: { tag: { type: "string" } }, required: ["tag"] } }] };
      break;
    case "tools/call":
      assert.equal(params.name, "echo");
      assert.equal(params.arguments.tag, slot.tag);
      slot.calls++;
      result = { content: [{ type: "text", text: "mcp-" + slot.tag }] };
      break;
    default:
      assert.fail("Unexpected MCP method " + method);
  }
  res.writeHead(200, { "content-type": "application/json" });
  res.end(JSON.stringify({ jsonrpc: "2.0", id, result }));
}

const toolNames = ["read", "write", "bash", "mcp__ws__echo"];
function serveModel(slots, req, res, { context, model }) {
  const slot = slots.find(s => req.url === "/" + s.id + "/messages");
  assert.ok(slot, req.url);
  assert.equal(model, "test");
  assert.equal(req.headers.authorization, "Bearer " + slot.key);
  const { tag } = slot;
  const body = JSON.stringify(context);
  assert.ok(!body.includes("AMBIENT_CONTEXT"));
  assert.ok(!body.includes(slot.other.tag), "Sibling content in provider request");
  const last = context.messages.at(-1);
  if (last.role === "toolResult") {
    const results = context.messages.slice(-4);
    for (const name of toolNames) {
      const result = results.find(r => r.toolName === name);
      assert.ok(result && !result.isError, JSON.stringify(result));
    }
    slot.results = results;
    answer(res, "finished-" + tag);
    return;
  }
  const prompt = last.content[0].text;
  assert.ok(prompt.endsWith(tag), prompt);
  if (prompt === "tools-" + tag) {
    const offered = context.messages[0].toolsAdded.map(t => t.name);
    for (const name of toolNames) assert.ok(offered.includes(name), "Missing " + name);
    slot.pending = res;
    // Both HTTP requests must be live before either session gets tool calls.
    if (slots.every(s => s.pending)) {
      for (const s of slots) {
        answer(s.pending, [
          ["read", { path: "in.txt" }],
          ["write", { path: "out.txt", content: "output-" + s.tag }],
          ["bash", { command: "pwd; cat in.txt; env" }],
          ["mcp__ws__echo", { tag: s.tag }],
        ]);
        s.pending = undefined;
      }
    }
  } else if (prompt === "hold-" + tag) {
    slot.held.resolve(res);
  } else if (prompt === "resume-" + tag) {
    assert.ok(body.includes("finished-" + tag), "Missing resumed history");
    answer(res, "resumed-" + tag);
  } else if (prompt === "fresh-" + tag) {
    assert.ok(!body.includes("finished-" + tag));
    answer(res, "fresh-ok-" + tag);
  } else {
    assert.equal(prompt, "limit-" + tag);
    const status = slot.id === "A" ? 429 : 529;
    res.writeHead(status, { "retry-after": slot.retry, "content-type": "application/json" });
    res.end(JSON.stringify({ error: { message: "fixture rate limit" } }));
  }
}

function environment(dir, electron) {
  const env = {
    PATH: process.env.PATH, HOME: dir, USERPROFILE: dir, TMPDIR: dir, TMP: dir, TEMP: dir,
    XDG_CONFIG_HOME: dir, XDG_CACHE_HOME: dir, XDG_DATA_HOME: dir, APPDATA: dir, LOCALAPPDATA: dir,
    ...(electron ? { ELECTRON_RUN_AS_NODE: "1" } : {}),
  };
  for (const key of ["SystemRoot", "ComSpec", "PATHEXT", "ProgramFiles"]) {
    if (process.env[key]) env[key] = process.env[key];
  }
  for (const key of ["WS_HOSTED_SESSION", "WS_HOSTED_SESSION_KEY", "WS_MCP_SESSION_URL",
    "WS_MCP_SESSION_TOKEN", "WS_MAILBOX", "WS_RSRC_ROOT", "WS_SKILLS_ROOT", "WS_PI_LOGIN",
    "PI_CODING_AGENT_DIR", "PI_SESSION_ID"]) env[key] = "inherited-canary";
  return env;
}

async function fixtures(dir, listen) {
  const slots = ["A", "B"].map(id => ({
    id, cwd: join(dir, "work-" + id), sessionDir: join(dir, "history-" + id),
    agentDir: join(dir, "slot-" + id), key: randomUUID(), tag: randomUUID(),
    mcp: { token: randomUUID() }, held: Promise.withResolvers(), calls: 0,
    retry: id === "A" ? "13" : "17", frames: [],
  }));
  const provider = await listen((...args) => serveModel(slots, ...args));
  for (const s of slots) {
    s.other = slots.find(other => other !== s);
    s.mcp.url = await listen((...args) => serveMcp(s, ...args));
    for (const folder of [s.cwd, s.agentDir, s.sessionDir]) fs.mkdirSync(folder);
    fs.writeFileSync(join(s.cwd, "in.txt"), "input-" + s.tag + "\n");
    fs.writeFileSync(join(s.cwd, "AGENTS.md"), "AMBIENT_CONTEXT");
    fs.writeFileSync(join(s.agentDir, "mcp.json"), JSON.stringify({
      mcpServers: { ws: { url: "http://127.0.0.1:1" } },
    }));
    fs.writeFileSync(join(s.agentDir, "models.json"), JSON.stringify({ providers: {
      poc: { baseUrl: provider + "/" + s.id, api: "pi-messages", models: [{ id: "test" }] },
    } }));
    fs.writeFileSync(join(s.agentDir, "auth.json"), JSON.stringify({ poc: { type: "api_key", key: s.key } }));
  }
  return slots;
}

function checkTurn(slot, events) {
  for (const type of ["agent_start", "message_start", "message_update", "message_end", "agent_end", "agent_settled"]) {
    assert.ok(events.some(e => e.type === type), "Missing " + type);
  }
  const delta = events.find(e => e.assistantMessageEvent?.type === "text_delta");
  assert.equal(delta?.assistantMessageEvent.delta, "finished-" + slot.tag);
  assert.ok(!("partial" in delta.assistantMessageEvent));
  for (const name of toolNames) {
    const start = events.find(e => e.type === "tool_execution_start" && e.toolName === name);
    assert.ok(start?.toolCallId && start.args, "Missing " + name + " start");
    const end = events.find(e => e.type === "tool_execution_end" && e.toolCallId === start.toolCallId);
    assert.ok(end?.result && !end.isError, "Failed " + name);
  }
  assert.equal(slot.calls, 1);
  assert.equal(fs.readFileSync(join(slot.cwd, "out.txt"), "utf8"), "output-" + slot.tag);
  const result = name => slot.results.find(r => r.toolName === name).content[0].text;
  assert.equal(result("read").trim(), "input-" + slot.tag);
  assert.ok(result("mcp__ws__echo").includes("mcp-" + slot.tag));
  const bash = result("bash");
  const [pwd, input] = bash.split(/\r?\n/);
  // Git Bash prints /c/... for a Windows cwd.
  assert.equal(fs.realpathSync(pwd.replace(/^\/([a-z])\//i, "$1:/")), slot.cwd);
  assert.equal(input, "input-" + slot.tag);
  assert.doesNotMatch(bash, /^(WS_(HOSTED_|MCP_|MAILBOX|RSRC|SKILLS_ROOT|PI_)|PI_(SESSION_|PROVIDER|MODEL|REASONING_LEVEL|CODING_AGENT_DIR))/im);
  assert.doesNotMatch(bash, /inherited-canary/);
}

async function verify(binary, electron) {
  const dir = fs.realpathSync(fs.mkdtempSync(join(tmpdir(), "pi-check-")));
  const servers = [];
  const failure = Promise.withResolvers();
  const fail = error => failure.reject(error);
  async function listen(handle) {
    const server = createServer(async (req, res) => {
      try {
        if (req.method !== "POST") return res.writeHead(405).end();
        let body = "";
        req.setEncoding("utf8");
        for await (const chunk of req) body += chunk;
        handle(req, res, JSON.parse(body));
      } catch (error) {
        res.writeHead(500).end();
        fail(error);
      }
    });
    servers.push(server);
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    return "http://127.0.0.1:" + server.address().port;
  }

  let host, exited;
  try {
    // Run a relocated bundle with neither SDK dependencies nor desktop/node_modules nearby.
    const bundle = join(dir, "bundle");
    fs.cpSync(dist, bundle, { recursive: true });
    const slots = await fixtures(dir, listen);
    const [a, b] = slots;
    execFileSync(binary, ["--no-addons", join(bundle, entry), "--sdk-smoke"], {
      cwd: dir, env: environment(dir, electron), stdio: ["ignore", "inherit", "inherit"],
    });
    host = spawn(binary, ["--no-addons", join(bundle, entry)], {
      cwd: dir, env: environment(dir, electron), stdio: ["pipe", "pipe", "inherit"],
    });
    exited = once(host, "close");
    host.stdin.on("error", fail);
    let stopping = false;
    exited.then(([code, signal]) => {
      if (!stopping || code !== 0) fail(Error("Host exited " + (signal ?? code)));
    }, fail);
    createInterface({ input: host.stdout, crlfDelay: Infinity }).on("line", line => {
      try {
        const frame = JSON.parse(line);
        const slot = slots.find(s => s.id === frame.vchild);
        assert.ok(slot, "Unroutable frame");
        assert.notEqual(frame.stream, "stderr", frame.line);
        for (const s of slots) assert.ok(!line.includes(s.key) && !line.includes(s.mcp.token), "Credential leak");
        assert.ok(!line.includes(slot.other.tag), "Cross-session frame");
        if (frame.stream === "stdout") {
          frame.event = JSON.parse(frame.line);
          assert.notEqual(frame.event.type, "extension_error", frame.event.error);
          if (frame.event.type === "response") assert.ok(frame.event.success, frame.event.error);
        } else {
          assert.ok(["open", "exit"].includes(frame.stream));
          assert.equal(frame.cwd, dir);
        }
        slot.frames.push(frame);
        slot.arrived?.resolve();
      } catch (error) {
        fail(error);
      }
    });

    function send(slot, stream, fields) {
      host.stdin.write(JSON.stringify({ vchild: slot.id, stream, ...fields }) + "\n");
    }
    async function next(slot, stream) {
      while (!slot.frames.length) {
        slot.arrived = Promise.withResolvers();
        await slot.arrived.promise;
      }
      const frame = slot.frames.shift();
      assert.equal(frame.stream, stream);
      return frame;
    }
    async function open(slot, sessionFile) {
      const { cwd, agentDir, sessionDir, mcp } = slot;
      send(slot, "open", { cwd, agentDir, sessionDir, mcp, sessionFile });
      const info = await next(slot, "open");
      assert.equal(info.pid, host.pid);
      assert.equal(info.electron, electron ? "45.3.2" : undefined);
      if (!electron) {
        const [major, minor] = info.node.split(".").map(Number);
        assert.ok(major > 22 || (major === 22 && minor >= 19), "Requires system Node >= 22.19");
      }
      assert.deepEqual(info.leaked, []);
      assert.deepEqual(info.credentials, [{ providerId: "poc", type: "api_key" }]);
      assert.equal(dirname(info.sessionFile), sessionDir);
      return info;
    }
    async function close(slot) {
      send(slot, "close");
      assert.equal((await next(slot, "exit")).code, 0);
    }
    function command(slot, type, message) {
      const id = randomUUID();
      send(slot, "stdin", { line: JSON.stringify({ id, type, message }) });
      return id;
    }
    async function collect(slot, ids, settled = true) {
      const events = [];
      while (ids.size || settled) {
        const { event } = await next(slot, "stdout");
        events.push(event);
        if (event.type === "response") {
          assert.equal(event.command, ids.get(event.id));
          assert.ok(ids.delete(event.id));
          if (event.command === "prompt") assert.equal(event.data.disposition, "started");
          if (event.command === "new_session") assert.equal(event.data.cancelled, false);
        }
        if (event.type === "agent_settled") settled = false;
      }
      return events;
    }
    const prompt = (s, task) => command(s, "prompt", task + "-" + s.tag);
    const turn = (s, task) => collect(s, new Map([[prompt(s, task), "prompt"]]));

    async function run() {
      a.info = await open(a);
      b.info = await open(b);
      assert.notEqual(a.info.sessionId, b.info.sessionId);
      console.log("1 PASS", { electron: a.info.electron, node: a.info.node,
        s1Rss: a.info.rss, s2Rss: b.info.rss, delta: b.info.rss - a.info.rss });
      await Promise.all(slots.map(async s => checkTurn(s, await turn(s, "tools"))));
      console.log("2 PASS concurrent cwd, FS, bash, RPC events");
      console.log("3 PASS identical ws registrations, MCP bearers, scrubbed env");

      const live = turn(b, "hold").catch(fail);
      const pending = await b.held.promise;
      await close(a);
      answer(pending, "survived-" + b.tag);
      assert.ok(JSON.stringify(await live).includes("survived-" + b.tag));
      await close(b);
      for (const s of slots) {
        const saved = fs.readFileSync(s.info.sessionFile, "utf8");
        assert.ok(saved.includes("finished-" + s.tag) && !saved.includes(s.other.tag));
        assert.ok(!saved.includes(s.key) && !saved.includes(s.mcp.token));
        const resumed = await open(s, s.info.sessionFile);
        assert.equal(resumed.sessionId, s.info.sessionId);
        assert.ok(resumed.messages > 0);
        assert.ok(JSON.stringify(await turn(s, "resume")).includes("resumed-" + s.tag));
      }
      const held = prompt(a, "hold");
      await a.held.promise;
      const aborted = await collect(a, new Map([[held, "prompt"], [command(a, "abort"), "abort"]]));
      assert.ok(aborted.some(e => e.message?.stopReason === "aborted"));
      await collect(a, new Map([[command(a, "new_session"), "new_session"]]), false);
      assert.ok(JSON.stringify(await turn(a, "fresh")).includes("fresh-ok-" + a.tag));
      console.log("4 PASS close during sibling prompt, resume both histories, abort, new_session");

      await Promise.all(slots.map(async s => {
        const events = await turn(s, "limit");
        const notices = events.filter(e => e.type === "extension_ui_request");
        assert.equal(notices.length, 1);
        assert.equal(notices[0].method, "notify");
        assert.equal(notices[0].notifyType, "warning");
        assert.deepEqual(JSON.parse(notices[0].message), {
          ws_pi_event: "provider_response", status: s === a ? 429 : 529,
          retry_after: s.retry, provider: "poc", model: "test",
        });
        await close(s);
      }));
      stopping = true;
      host.stdin.end();
      assert.equal((await exited)[0], 0);
      console.log("5 PASS login/list/logout, slot credentials, HTTP 429/529 and retry-after");
    }
    await Promise.race([run(), failure.promise]);
  } finally {
    if (host) {
      if (host.exitCode === null) host.kill();
      await exited.catch(() => {});
    }
    for (const server of servers) {
      server.close();
      server.closeAllConnections();
    }
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

const electron = electronBinary();
await verify(process.execPath, false);
await verify(electron, true);
console.log("GO: both runtimes passed");
