// Each shared host serves one slot and launch profile. Only the first private line binds a virtual child.
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { randomUUID } from "node:crypto";
import { join } from "node:path";

const mode = process.argv[2];
const shared = mode === "--mux" || mode === "--sdk-smoke";
// The one JS copy of wsharnessenv.WorkerMarker. A Go test compares the two.
const workerMarker = "WS_MCP_WORKER";
// The shared host receives its shard role as an argument, because every
// filter on the way here drops inherited WS_MCP_* variables.
const role = mode === "--mux" ? process.argv[3] : undefined;
const inherited = /^(?:WS_(?:HOSTED_|MCP_|MAILBOX|RSRC|SKILLS_ROOT|PI_)|CLAUDE|CODEX_|PI_|ORCA_)/i;
// Go has already separated inherited values from explicit custom overrides
// for a dedicated lead. Only drop reserved identities and private controls there.
const reserved = /^(?:WS_(?:HOSTED_|MCP_|MAILBOX|RSRC|SKILLS_ROOT|PI_LOGIN)|PI_(?:OFFLINE|SESSION_|PROVIDER|MODEL|REASONING_LEVEL))/i;
for (const key of Object.keys(process.env)) {
  if (key === "PI_CODING_AGENT_DIR" || (mode === "--login" && key.startsWith("WS_PI_LOGIN_"))) continue;
  if ((mode === "--stdio" ? reserved : inherited).test(key)) delete process.env[key];
}
// Fail closed: only an explicit lead shard leaves the marker unset.
if (mode === "--mux" && role !== "lead") process.env[workerMarker] = "1";
Object.assign(process.env, { PI_SKIP_VERSION_CHECK: "1", PI_TELEMETRY: "0" });

const hostCwd = process.cwd();
const { getQuickJSWasmPath, setEmbeddedQuickJSWasmPath } = await import("./node_modules/@earendil-works/pi-coding-agent/dist/config.js");
setEmbeddedQuickJSWasmPath(join(import.meta.dirname, "quickjs.wasm"));
// The default OAuth loader imports sibling source files by variable name.
// Register Pi's literal imports so login and refresh work from the bundle.
const { registerLazyOAuthFlows } = await import("@earendil-works/pi-ai/lazy-oauth");
registerLazyOAuthFlows();
const { ModelRuntime } = await import("@earendil-works/pi-coding-agent");
const { bindSession, nativeLogin, openSession, installOpenRouterFallback, SessionNotFound } = await import("./rpc-session.mjs");

const frameLimit = 16 * 1024 * 1024;
// A single UTF-8 byte can become a six-byte JSON escape in the outer frame.
const lineLimit = shared ? 6 * frameLimit + 4096 : frameLimit;
const children = new Map();
const write = process.stdout.write.bind(process.stdout);
const errorWrite = process.stderr.write.bind(process.stderr);

// Scrub both literal text and JSON-escaped representations at the final IPC
// boundary, including provider diagnostics and RPC failure responses.
function redact(value, key) {
  if (!key) return value;
  return value.split(JSON.stringify(key).slice(1, -1)).join("[REDACTED]").split(key).join("[REDACTED]");
}
function output(vchild, stream, fields, done) {
  if (typeof fields.line === "string") fields = { ...fields, line: redact(fields.line, children.get(vchild)?.fallbackKey) };
  if (shared) write(JSON.stringify({ vchild, stream, ...fields }) + "\n", done);
  else if (stream === "stdout") write(fields.line + "\n", done);
  else if (stream === "stderr") errorWrite(fields.line + "\n");
  else process.exitCode = fields.code;
}

class Child {
  pending = 0;
  pendingCompactions = 0;
  bytes = 0;
  writing = 0;
  buffered = 0;
  queue = Promise.resolve();
  dialogs = new Map();
  probes = new AbortController();

  constructor(id) {
    this.id = id;
  }

  send = event => {
    if (this.closing) {
      this.cancelDialogs();
      return;
    }
    const line = JSON.stringify(event);
    // Bound each producer independently so a stalled child cannot consume
    // the output allowance of the next sibling that emits a small event.
    const size = Buffer.byteLength(line);
    if (size > frameLimit || this.buffered + size > 2 * frameLimit || this.writing >= 4096) {
      this.close(1);
      return;
    }
    this.writing++;
    this.buffered += size;
    output(this.id, "stdout", { line }, () => {
      this.writing--;
      this.buffered -= size;
    });
  };

  answerDialog(response) {
    const pending = this.dialogs.get(response.id);
    this.dialogs.delete(response.id);
    pending?.resolve(response);
  }

  cancelDialogs() {
    for (const id of this.dialogs.keys()) this.answerDialog({ id, cancelled: true });
  }

  // Serialize setup and commands per child. Pi acknowledges a prompt at
  // preflight and runs the turn asynchronously, leaving abort available.
  enqueue(stream, line) {
    if (this.closing) return;
    const size = Buffer.byteLength(line);
    if (size > frameLimit) return void this.close(1);
    let frame;
    try {
      frame = JSON.parse(line);
      if (stream === "open" && typeof frame.openRouterFallbackKey === "string") {
        this.fallbackKey = frame.openRouterFallbackKey;
      }
      // A control queued behind manual compaction could silently take effect
      // after the caller has already timed out. Include queued compactions.
      if (stream === "stdin" && frame.type === "ws_compaction_policy" && this.pendingCompactions) {
        this.send({ type: "response", command: frame.type, id: frame.id, success: false, error: "Pi session is busy" });
        return;
      }
      // Pi may be waiting for this very response inside bindExtensions,
      // compaction or prompt handling. Never queue it behind that command.
      if (stream === "stdin" && frame.type === "extension_ui_response") {
        this.answerDialog(frame);
        return;
      }
    } catch {
      this.close(1, "Pi RPC session failed");
      return;
    }
    if (++this.pending > 64 || (this.bytes += size) > 2 * frameLimit) return void this.close(1);
    if (frame.type === "compact") this.pendingCompactions++;
    if (stream === "stdin" && frame.type === "abort" && this.compacting) {
      // Interrupt compact immediately, but join the interrupt before disposal.
      const interrupt = Promise.resolve().then(() => this.session.abort()).catch(() => {
        this.close(1);
      });
      this.queue = Promise.all([this.queue, interrupt]);
    }
    this.queue = this.queue.then(async () => {
      if (this.closing) return;
      if (process.cwd() !== hostCwd) throw Error("Invalid cwd");
      if (stream === "open") {
        await openSession(frame, this, shared);
      } else {
        this.compacting = frame.type === "compact";
        await this.session.input(frame);
        this.compacting = false;
      }
    }).catch(error => {
      this.close(1, error instanceof SessionNotFound ? "Session not found" : "Pi RPC session failed");
    }).finally(() => {
      if (frame.type === "compact") this.pendingCompactions--;
      this.pending--;
      this.bytes -= size;
    });
  }

  close = (code = 0, message) => {
    if (this.closing) return this.closing;
    // Abort active work even when an RPC command (e.g. compact) is waiting.
    this.closing = Promise.resolve().then(async () => {
      if (message) output(this.id, "stderr", { line: message });
      try {
        this.probes.abort();
        this.cancelDialogs();
        await this.session?.abort();
      } catch {
        code = 1;
      }
      // Open may still be installing the session. Join even if abort failed.
      await this.queue;
      try {
        await this.session?.dispose();
      } catch {
        code = 1;
        output(this.id, "stderr", { line: "Pi RPC session disposal failed" });
        // An exit confirms disposal. Keep this reservation until the holder
        // retires the physical host after healthy siblings have left.
        if (shared) return;
      }
      children.delete(this.id);
      output(this.id, "exit", { code });
      if (!shared) process.stdin.destroy();
    });
    return this.closing;
  };
}

function dispatch({ vchild, stream, line }) {
  if (typeof vchild !== "string" || !vchild || vchild.length > 256) throw Error("Invalid child");
  let child = children.get(vchild);
  if (stream === "open" && !child) {
    if (children.size >= 8) {
      output(vchild, "exit", { code: 1 });
      return;
    }
    child = new Child(vchild);
    children.set(vchild, child);
  } else if (!child) {
    return; // Late input for a closed child.
  } else if (stream === "close") {
    child.close();
    return;
  } else if (stream !== "stdin") {
    child.close(1);
    return;
  }
  if (typeof line !== "string") child.close(1);
  else child.enqueue(stream, line);
}

async function serve() {
  // Only our explicit writer owns stdout. Never forward unstructured SDK
  // diagnostics, including parser errors that may quote a private open line.
  const discard = (_chunk, encoding, callback) => {
    (typeof encoding === "function" ? encoding : callback)?.();
    return true;
  };
  process.stdout.write = process.stderr.write = discard;
  let first = true;
  let chunks = [], bytes = 0;
  try {
    for await (const chunk of process.stdin) {
      let start = 0;
      while (start < chunk.length) {
        const end = chunk.indexOf(10, start);
        const part = chunk.subarray(start, end < 0 ? undefined : end);
        bytes += part.length;
        if (bytes > lineLimit) throw Error("Frame too large");
        chunks.push(part);
        if (end < 0) break;
        const line = Buffer.concat(chunks, bytes).toString("utf8");
        chunks = [];
        bytes = 0;
        dispatch(shared ? JSON.parse(line) : { vchild: "stdio", stream: first ? "open" : "stdin", line });
        first = false;
        start = end + 1;
        if (process.stdout.writableNeedDrain) await new Promise(resolve => process.stdout.once("drain", resolve));
      }
    }
    if (bytes || (!shared && first)) throw Error("Incomplete input");
    // A probe may close stdin immediately after writing its choice requests.
    if (!shared) await children.get("stdio")?.queue;
    await Promise.all([...children.values()].map(child => child.close()));
  } catch {
    await Promise.all([...children.values()].map(child => child.close(1)));
    process.exitCode = 1;
  }
}

async function checkClose() {
  const opening = new Child("opening");
  const active = new Child("active");
  children.set(opening.id, opening);
  children.set(active.id, active);

  // The session becomes available only after close has cancelled its probes.
  const opened = Promise.withResolvers();
  opening.probes.signal.addEventListener("abort", () => setImmediate(opened.resolve));
  opening.queue = opened.promise.then(() => assert.rejects(bindSession({
    setRebindSession() {},
    session: { async bindExtensions() { throw Error("fixture binding failure"); } },
    async dispose() { throw Error("fixture disposal failure"); },
  }, opening), /fixture binding failure/));
  await opening.close();
  assert.equal(children.get(opening.id), opening);

  // Abort throws while a command is still completing. Emit a marker through
  // the same pipe as exit so the verifier can check the order on the wire.
  const started = Promise.withResolvers(), finished = Promise.withResolvers();
  const events = [];
  active.session = {
    async input() {
      started.resolve();
      await finished.promise;
      events.push("joined");
    },
    abort() {
      events.push("abort");
      setImmediate(finished.resolve);
      throw Error("fixture abort failure");
    },
    async dispose() {
      events.push("dispose");
      await Promise.resolve();
      output(active.id, "stdout", { line: "disposed" });
    },
  };
  active.enqueue("stdin", JSON.stringify({ type: "get_state" }));
  await started.promise;
  const closing = active.close();
  assert.equal(active.close(), closing);
  await closing;
  assert.deepEqual(events, ["abort", "joined", "dispose"]);
  assert.equal(children.has(active.id), false);
}

async function sdkSmoke() {
  await checkClose();
  const fallback = randomUUID();
  const { AuthStorage } = await import("./node_modules/@earendil-works/pi-coding-agent/dist/core/auth-storage.js");
  const { ModelRegistry } = await import("./node_modules/@earendil-works/pi-coding-agent/dist/core/model-registry.js");
  const rt = await ModelRuntime.create({ credentials: AuthStorage.inMemory(), modelsPath: null });
  await installOpenRouterFallback(rt, fallback);
  assert.equal(rt.hasConfiguredAuth("openrouter"), true);
  assert.equal((await rt.getAuth("openrouter")).source, "ws fallback");
  assert.equal((await rt.getAuth("openrouter")).auth.apiKey, fallback);
  assert.ok((await rt.getAvailable()).some(m => m.provider === "openrouter"));
  const registry = new ModelRegistry(rt);
  assert.ok(registry.getAvailable().some(m => m.provider === "openrouter"));
  assert.equal(await registry.getApiKeyForProvider("openrouter"), fallback);
  assert.equal((await rt.getAuth("openai", { apiKey: "native-override" })).auth.apiKey, "native-override");
  assert.equal((await rt.getAuth("openrouter", { apiKey: "native-override" })).auth.apiKey, "native-override");
  assert.equal(redact(JSON.stringify({ error: "key " + fallback }), fallback).includes(fallback), false);
  // Exercise the same channel that handles a dialog during session binding,
  // before open has installed an input handler or can drain its command queue.
  const { createBridge } = await import("./pirpc_bridge.mjs");
  const fixture = new Child("test");
  const notifications = [];
  fixture.send = request => {
    if (request.method === "input") {
      fixture.enqueue("stdin", JSON.stringify({ type: "extension_ui_response", id: request.id, value: "reply" }));
    } else notifications.push(JSON.parse(request.message));
  };
  const session = {
    async bindExtensions({ uiContext: ui }) {
      assert.equal(await ui.input("ready"), "reply");
      const [, register] = createBridge(hostCwd, { url: "http://127.0.0.1", token: randomUUID() });
      register({
        registerMcpServer() {},
        on(name, handler) {
          assert.equal(name, "after_provider_response");
          handler({ status: 429, headers: { "bad key": "invalid", "Retry-After": "7" } }, { ui });
          handler({ status: 529, headers: [["bad"]] }, { ui });
        },
      });
    },
    subscribe() {}, agent: { subscribe() {} },
  };
  await bindSession({ session, setRebindSession() {} }, fixture);
  assert.deepEqual(notifications.map(e => [e.status, e.retry_after]), [[429, "7"], [529, ""]]);
  const { loadQuickJSWasm } = await import("@earendil-works/pi-codemode");
  assert.ok(await loadQuickJSWasm(getQuickJSWasmPath()) instanceof WebAssembly.Module);
  const photon = await import("@silvia-odwyer/photon-node");
  assert.ok(photon.default.__wasm.memory instanceof WebAssembly.Memory);
  const dir = mkdtempSync(join(tmpdir(), "pi-login-"));
  try {
    const options = { authPath: join(dir, "auth.json"), modelsPath: null };
    const rt = await ModelRuntime.create(options);
    const signal = new AbortController().signal;
    await rt.login("openai", "api_key", {
      signal, notify() {}, prompt: async p => {
        assert.equal(p.type, "secret");
        return randomUUID();
      },
    });
    const reopened = await ModelRuntime.create(options);
    assert.deepEqual(await reopened.listCredentials(), [{ providerId: "openai", type: "api_key" }]);
    await reopened.logout("openai", { signal });
    assert.deepEqual(await reopened.listCredentials(), []);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

if (mode === "--sdk-smoke") await sdkSmoke();
else if (mode === "--login") await nativeLogin();
else if (mode === "--pty" || mode === "--print") {
  const { setupCli } = await import("./node_modules/@earendil-works/pi-coding-agent/dist/cli/setup.js");
  const { main } = await import("./node_modules/@earendil-works/pi-coding-agent/dist/main.js");
  setupCli();
  await main(process.argv.slice(3));
} else if (shared || mode === "--stdio") {
  await serve();
  // Avoid waiting on keepalive sockets and SDK timers after the last child.
  await Promise.all([write, errorWrite].map(flush => new Promise(resolve => flush("", resolve))));
  process.exit(process.exitCode ?? 0);
} else process.exitCode = 1;
