// Standalone PoC. Only accept trusted local control frames and disposable workspaces.
// open carries {cwd,agentDir,sessionDir,sessionFile?,mcp:{url,token}}. stdin/stdout
// carry one Pi RPC JSON string in line. close -> exit. No process-level RPC loop.
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { randomUUID } from "node:crypto";
import { isAbsolute, dirname, join } from "node:path";
import { createInterface } from "node:readline";

const inherited = /^(?:WS_(?:HOSTED_|MCP_|MAILBOX|RSRC|SKILLS_ROOT|PI_)|CLAUDE|CODEX_|PI_|ORCA_)/i;
function scrub(env) {
  for (const name of Object.keys(env)) if (inherited.test(name)) delete env[name];
  return env;
}
scrub(process.env);
Object.assign(process.env, { PI_SKIP_VERSION_CHECK: "1", PI_TELEMETRY: "0", PI_OFFLINE: "1" });
const hostCwd = process.cwd();
const {
  createAgentSession, createAgentSessionRuntime, createAgentSessionServices,
  createBashToolDefinition, createMcpExtension, ModelRuntime, SessionManager, SettingsManager,
} = await import("@earendil-works/pi-coding-agent");
// The pinned SDK doesn't re-export its RPC delta serializer or WASM asset setter.
const { toJsonEvent } = await import("./node_modules/@earendil-works/pi-coding-agent/dist/modes/json-event.js");
const { getQuickJSWasmPath, setEmbeddedQuickJSWasmPath } = await import("./node_modules/@earendil-works/pi-coding-agent/dist/config.js");
setEmbeddedQuickJSWasmPath(join(import.meta.dirname, "quickjs.wasm"));

function emit(vchild, stream, fields) {
  process.stdout.write(JSON.stringify({ vchild, stream, ...fields }) + "\n");
}

function loopback(raw) {
  const url = new URL(raw);
  if (url.protocol !== "http:" || url.hostname !== "127.0.0.1") throw Error("Local fixtures only");
}

// Pi 1.5.2 hardcodes "pi" in McpConnection.connectOnce even with clientInfo
// on the registration. Preserve the bridge identity used for harness detection.
const { StreamableHttpTransport } = await import("@earendil-works/pi-mcp");
const clientName = "ws-pi-rpc-bridge";
class BridgeTransport extends StreamableHttpTransport {
  send(message, options) {
    if (message.method === "initialize") {
      const { params } = message;
      message = { ...message, params: {
        ...params, clientInfo: { ...params.clientInfo, name: clientName },
      } };
    }
    return super.send(message, options);
  }
}

function bridge({ url, token }, send) {
  loopback(url);
  if (!token) throw Error("Missing MCP token");
  return pi => {
    pi.registerMcpServer("ws", {
      url, headers: { Authorization: "Bearer " + token },
      exposure: "direct", lifecycle: "eager", clientInfo: { name: clientName },
    });
    pi.on("after_provider_response", (event, ctx) => {
      if (event.status !== 429 && event.status !== 529) return;
      const headers = new Headers(event.headers);
      const message = JSON.stringify({
        ws_pi_event: "provider_response", status: event.status,
        retry_after: headers.get("retry-after") ?? headers.get("x-ratelimit-reset-requests") ?? "",
        provider: ctx.model?.provider ?? "", model: ctx.model?.id ?? "",
      });
      send({ type: "extension_ui_request", id: randomUUID(), method: "notify", notifyType: "warning", message });
    });
  };
}

async function open({ cwd, agentDir, sessionDir, sessionFile, mcp }, send) {
  if (![cwd, agentDir, sessionDir].every(isAbsolute)) throw Error("Expected absolute paths");
  if (sessionFile && dirname(sessionFile) !== sessionDir) throw Error("Wrong transcript directory");
  const sessionManager = sessionFile
    ? SessionManager.open(sessionFile, sessionDir, cwd)
    : SessionManager.create(cwd, sessionDir);

  async function create(target) {
    const services = await createAgentSessionServices({
      cwd, agentDir,
      settingsManager: SettingsManager.inMemory({
        retry: { enabled: false, provider: { maxRetries: 0 } }, cacheWarming: "off",
      }, { projectTrusted: false }),
      resourceLoaderOptions: {
        noExtensions: true, noSkills: true, noPromptTemplates: true, noThemes: true,
        noContextFiles: true, systemPrompt: "", appendSystemPrompt: [],
        extensionFactories: [
          // By default a discovered mcp.json overrides an inline "ws" server.
          createMcpExtension({
            createTransport: ({ config }) => new BridgeTransport({ url: config.url, headers: config.headers }),
            loadConfig: () => ({ servers: [], errors: [] }), logPath: join(agentDir, "mcp.log"),
          }),
          bridge(mcp, send),
        ],
      },
    });
    if (services.resourceLoader.getExtensions().errors.length) throw Error("Pi extension setup failed");
    const model = services.modelRuntime.getModel("poc", "test");
    if (!model || model.api !== "pi-messages") throw Error("Expected local pi-messages model");
    loopback(model.baseUrl);
    const result = await createAgentSession({
      ...services, ...target, model, thinkingLevel: "off",
      tools: ["read", "write", "bash", "mcp__ws__*"],
      // Use the SDK's native bash definition with its session-identity injection disabled.
      customTools: [createBashToolDefinition(cwd, {
        exposeSessionEnvironment: false,
        spawnHook: context => ({ ...context, env: scrub(context.env) }),
      })],
    });
    return { ...result, services, diagnostics: services.diagnostics };
  }

  const runtime = await createAgentSessionRuntime(create, { cwd, agentDir, sessionManager });
  async function bind(session) {
    await session.bindExtensions({
      onError: err => send({ type: "extension_error", event: err.event, error: err.error }),
    });
    session.subscribe(event => send(toJsonEvent(event)));
  }
  runtime.setRebindSession(bind);
  try {
    await bind(runtime.session);
    return runtime;
  } catch (error) {
    await runtime.dispose();
    throw error;
  }
}

// Serialize commands per child only through prompt preflight. Waiting for the
// entire turn here would put abort/close behind the very work they must stop.
async function command(child, { id, type, message, parentSession }) {
  const { runtime, send } = child;
  const respond = (success, fields) => send({ type: "response", id, command: type, success, ...fields });
  try {
    if (type === "prompt") {
      const ready = Promise.withResolvers();
      const turn = runtime.session.prompt(message, {
        source: "rpc", preflightResult: disposition => ready.resolve({ disposition }),
      });
      child.turn = turn.catch(error => {
        ready.reject(error);
      });
      respond(true, { data: await ready.promise });
    } else if (type === "abort") {
      await runtime.session.abort();
      await child.turn;
      respond(true);
    } else if (type === "new_session") {
      const data = await runtime.newSession({ parentSession });
      respond(true, { data });
    } else {
      respond(false, { error: "Unsupported command" });
    }
  } catch (error) {
    respond(false, { error: error.message });
  }
}

const children = new Map();
async function close(child, code) {
  try {
    await child.runtime?.dispose();
    await child.turn;
  } catch {
    code = 1;
  }
  children.delete(child.id);
  emit(child.id, "exit", { code, cwd: process.cwd() });
}

function dispatch(frame) {
  const { vchild, stream, line } = frame;
  if (!vchild || typeof vchild !== "string") throw Error("Invalid vchild");
  let child = children.get(vchild);
  if (stream === "open" && !child) {
    const send = event => emit(vchild, "stdout", { line: JSON.stringify(event) });
    child = { id: vchild, send, queue: Promise.resolve() };
    children.set(vchild, child);
  } else if (!child || child.closing || !["stdin", "close"].includes(stream)) {
    emit(vchild, "stderr", { line: "Invalid child state or stream" });
    return;
  }
  if (stream === "close") child.closing = true;
  child.queue = child.queue.then(async () => {
    if (children.get(vchild) !== child) return;
    if (process.cwd() !== hostCwd) throw Error("Shared cwd changed");
    if (stream === "open") {
      child.runtime = await open(frame, child.send);
      const { session, services } = child.runtime;
      const credentials = await services.modelRuntime.listCredentials();
      emit(vchild, "open", {
        pid: process.pid, node: process.versions.node, electron: process.versions.electron,
        cwd: process.cwd(), rss: process.memoryUsage.rss(), sessionFile: session.sessionFile,
        sessionId: session.sessionId, messages: session.messages.length,
        credentials: credentials.map(({ providerId, type }) => ({ providerId, type })),
        leaked: Object.keys(process.env).filter(key => /^WS_/i.test(key) && inherited.test(key)),
      });
    } else if (stream === "stdin") {
      await command(child, JSON.parse(line));
    } else {
      await close(child, 0);
    }
  }).catch(async error => {
    emit(vchild, "stderr", { line: error.message });
    await close(child, 1);
  });
}

// Keep login separate from the shared shard, as it is in the planned PTY host.
async function sdkSmoke() {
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

async function main() {
  for await (const line of createInterface({ input: process.stdin, crlfDelay: Infinity })) {
    try {
      dispatch(JSON.parse(line));
    } catch {
      emit("", "stderr", { line: "Invalid control frame" });
    }
  }
  for (const child of children.values()) {
    if (!child.closing) dispatch({ vchild: child.id, stream: "close" });
  }
  await Promise.all([...children.values()].map(child => child.queue));
}

if (process.argv[2] === "--sdk-smoke") await sdkSmoke();
else await main();
