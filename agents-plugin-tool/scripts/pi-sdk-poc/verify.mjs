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
import { gunzipSync } from "node:zlib";
import { waitUntil } from "../../internal/wstestutil/js/testwait.mjs";
import resolveCommand from "./resolve-command.cjs";
import { verifyModels, verifyFallback } from "./verify-models.mjs";
import { verifyDegeneration } from "./verify-degeneration.mjs";
import { SessionModels, installOpenRouterIdentity, stampUsageEvent } from "./model-metadata.mjs";

// Run the Windows search algorithm against a case-insensitive file fixture
// on every build machine. No process state changes or host PATH probes.
function checkLookup() {
  const cwd = "C:\\work\\one";
  const env = { Path: ';bin;"..\\with space";D:\\bin;', PathExt: ".CMD;.EXE" };
  function lookup(command, files, options = { cwd, env }) {
    const available = new Set(files.map(file => file.toLowerCase()));
    return resolveCommand({ command, options }, file => available.has(file.toLowerCase()));
  }
  const local = cwd + "\\tool.EXE";
  const shim = cwd + "\\bin\\tool.CMD";
  const script = cwd + "\\bin\\tool";
  const interpreter = "C:\\work\\with space\\node.EXE";
  assert.equal(lookup("tool", [local, shim]), local);
  assert.equal(lookup("tool", [shim, script, cwd + "\\bin\\tool.EXE"]), shim);
  assert.equal(lookup("tool", [script, "D:\\bin\\tool.EXE"]), "D:\\bin\\tool.EXE");
  assert.equal(lookup("tool", [script]), script);
  assert.equal(lookup("node", [interpreter]), interpreter);
  assert.equal(lookup("bin/tool", [shim, local]), shim);
  assert.equal(lookup(".\\tool", [shim]), undefined);
  assert.equal(lookup("tool.exe", [local]), cwd + "\\tool.exe");
  assert.equal(lookup("tool", [local, shim], { cwd, env: { PATH: "", PATHEXT: ".EXE" } }), local);
  assert.equal(lookup("tool", [local, shim], { cwd: "C:\\work\\two", env }), undefined);
  assert.equal(lookup("D:bin\\tool", ["D:\\bin\\tool.EXE"]), "D:\\bin\\tool.EXE");
  console.log("PASS Windows resolver fixtures (simulated filesystem)");
}
checkLookup();

async function checkUsageBridge() {
  const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;
  const models = new SessionModels({ getAllModels: () => [] });
  models.active = { id: "fixture/provisional", provider: "openrouter" };
  const cost = { input: 1, output: 2, cacheRead: 3, cacheWrite: 4, total: 0.00001126, totalFromProvider: true };
  const message = {
    role: "assistant", provider: "openrouter", model: models.active.id, responseId: "gen-1",
    timestamp: 1700000000123, usage: { input: 1, output: 2, cacheRead: 3, cacheWrite: 4, totalTokens: 10, cost },
  };
  const event = { type: "message_end", message };
  const stamped = stampUsageEvent(event);
  assert.match(stamped.wsUsageID, uuid);
  assert.ok(Number.isSafeInteger(stamped.wsObservedAt));
  assert.deepEqual(Object.keys(stamped).sort(), ["message", "type", "wsObservedAt", "wsUsageID"]);
  assert.equal(stamped.message, message);
  assert.equal(message.responseId, "gen-1");
  assert.equal(message.timestamp, 1700000000123);
  assert.ok(!("wsUsageID" in event) && !("wsObservedAt" in event));
  assert.ok(!("wsUsageID" in message) && !("wsObservedAt" in message));
  const again = stampUsageEvent({ type: "message_end", message });
  assert.equal(again.wsUsageID, stamped.wsUsageID);
  assert.equal(again.wsObservedAt, stamped.wsObservedAt);
  const other = stampUsageEvent({ type: "message_end", message: { ...message } });
  assert.notEqual(other.wsUsageID, stamped.wsUsageID);

  const projected = models.filterUsage(stamped);
  assert.deepEqual(projected.message.usage.cost, { total: 0.00001126, totalFromProvider: true });
  assert.equal(projected.wsUsageID, stamped.wsUsageID);
  assert.equal(projected.message.responseId, "gen-1");
  assert.equal(projected.message.timestamp, 1700000000123);
  const projectCost = value => {
    const result = models.filterUsage({
      type: "message_end",
      message: { role: "assistant", provider: "openrouter", model: models.active.id, usage: { cost: value } },
    });
    return JSON.parse(JSON.stringify(result.message.usage));
  };
  assert.deepEqual(projectCost({ ...cost, total: 0 }).cost, { total: 0, totalFromProvider: true });
  for (const value of [
    { ...cost, total: 0.5, totalFromProvider: false },
    { ...cost, total: -1 },
    { ...cost, total: Number.NaN },
    { ...cost, total: Number.POSITIVE_INFINITY },
    { ...cost, totalFromProvider: "true" },
    { ...cost, totalFromProvider: undefined },
  ]) assert.ok(!("cost" in projectCost(value)));

  const result = { summary: "s", usage: { cost: { ...cost } } };
  const compacted = stampUsageEvent({ type: "compaction_end", reason: "manual", result });
  assert.match(compacted.wsUsageID, uuid);
  assert.equal(compacted.result, result);
  assert.ok(!("wsUsageID" in result));
  const compactedAgain = stampUsageEvent({ type: "compaction_end", reason: "auto", result });
  assert.equal(compactedAgain.wsUsageID, compacted.wsUsageID);
  assert.equal(compactedAgain.wsObservedAt, compacted.wsObservedAt);
  const plain = { type: "message_end", message: { role: "assistant", content: [] } };
  assert.equal(stampUsageEvent(plain), plain);

  const cold = new SessionModels({ getAllModels: () => [] });
  cold.active = { id: "fixture/cold", provider: "openrouter" };
  const storedBilledCost = { ...cost };
  const storedEstimateCost = { ...cost, total: 0.9, totalFromProvider: false };
  cold.restoreUsage([
    { type: "message", message: { role: "assistant", provider: "openrouter", model: "fixture/cold", usage: { cost: storedBilledCost } } },
    { type: "message", message: { role: "assistant", provider: "openrouter", model: "fixture/cold", usage: { cost: storedEstimateCost } } },
  ]);
  const coldEvent = cold.filterUsage({ type: "response", command: "get_messages", data: { messages: [
    { role: "assistant", provider: "openrouter", model: "fixture/cold", usage: { cost: storedBilledCost } },
    { role: "assistant", provider: "openrouter", model: "fixture/cold", usage: { cost: storedEstimateCost } },
  ] } });
  assert.deepEqual(coldEvent.data.messages.map(m => m.usage.cost), [
    { total: 0.00001126, totalFromProvider: true }, undefined,
  ]);

  // Credential-at-consumption identity: stamp only the OpenRouter credential
  // actually consumed by the request — a stored literal key or the already-
  // resolved OAuth access token (source "OAuth", auth.apiKey) — never
  // env-only credentials or caller overrides, and keep repeated event
  // stamps stable after rotation. Offline fakes only; no live calls.
  const digest = key => createHash("sha256").update(key.trim()).digest("hex");
  let authState = { source: "stored credential", key: "  stored-key-fixture  " };
  const runtime = {
    async getAuth() { return { source: authState.source, auth: { apiKey: authState.key } }; },
    streamSimple(model, context, options) {
      const response = (async () => {
        await this.getAuth(model, { apiKey: options?.apiKey, env: options?.env });
        return { role: "assistant", provider: model.provider, model: model.id,
          content: [{ type: "text", text: "ok" }], responseId: "identity-resp",
          usage: { input: 1, output: 2, cacheRead: 0, cacheWrite: 0, totalTokens: 3 } };
      })();
      return { result: () => response };
    },
  };
  const identityModel = { provider: "openrouter", id: "fixture/identity" };
  const identitySession = {
    async _runDefaultCompaction() {
      const first = await runtime.streamSimple(identityModel, {}, {}).result();
      const second = await runtime.streamSimple(identityModel, {}, {}).result();
      return { summary: "combined", usage: {
        input: first.usage.input + second.usage.input, output: first.usage.output + second.usage.output,
        cacheRead: 0, cacheWrite: 0, totalTokens: first.usage.totalTokens + second.usage.totalTokens,
      } };
    },
  };
  installOpenRouterIdentity(runtime, identitySession);
  // Split-turn compaction whose two requests consume different tokens
  // (OAuth first, stored second): the combined usage must stay unattributed.
  const mixedSession = {
    async _runDefaultCompaction() {
      authState = { source: "OAuth", key: "mixed-first-fixture" };
      const first = await runtime.streamSimple(identityModel, {}, {}).result();
      authState = { source: "stored credential", key: "mixed-second-fixture" };
      const second = await runtime.streamSimple(identityModel, {}, {}).result();
      return { summary: "mixed", usage: {
        input: first.usage.input + second.usage.input, output: first.usage.output + second.usage.output,
        cacheRead: 0, cacheWrite: 0, totalTokens: first.usage.totalTokens + second.usage.totalTokens,
      } };
    },
  };
  installOpenRouterIdentity(runtime, mixedSession);
  const stampedIdentity = async (options = {}) => {
    const message = await runtime.streamSimple(identityModel, {}, options).result();
    return stampUsageEvent({ type: "message_end", message });
  };
  const storedEvent = await stampedIdentity();
  assert.equal(storedEvent.wsOpenRouterFingerprint, digest(authState.key));
  assert.deepEqual(Object.keys(storedEvent).sort(), ["message", "type", "wsObservedAt", "wsOpenRouterFingerprint", "wsUsageID"]);
  assert.ok(!JSON.stringify(storedEvent).includes(authState.key.trim()));
  assert.ok(!("wsOpenRouterFingerprint" in storedEvent.message));
  authState = { source: "stored credential", key: "rotated-key-fixture" };
  const stableEvent = stampUsageEvent({ type: "message_end", message: storedEvent.message });
  assert.equal(stableEvent.wsUsageID, storedEvent.wsUsageID);
  assert.equal(stableEvent.wsOpenRouterFingerprint, storedEvent.wsOpenRouterFingerprint);
  const rotatedEvent = await stampedIdentity();
  assert.equal(rotatedEvent.wsOpenRouterFingerprint, digest(authState.key));
  assert.notEqual(rotatedEvent.wsUsageID, storedEvent.wsUsageID);
  // OAuth: the pinned SDK resolves a stored OAuth credential to
  // { source: "OAuth", auth: { apiKey: <access token> } } before getAuth
  // returns (its own refresh path runs first). Capture that resolved
  // apiKey's fingerprint only — no auth.json reread, no refresh here.
  authState = { source: "OAuth", key: "  oauth-token-fixture  " };
  const oauthEvent = await stampedIdentity();
  assert.equal(oauthEvent.wsOpenRouterFingerprint, digest(authState.key));
  assert.deepEqual(Object.keys(oauthEvent).sort(), ["message", "type", "wsObservedAt", "wsOpenRouterFingerprint", "wsUsageID"]);
  assert.ok(!JSON.stringify(oauthEvent).includes(authState.key.trim()));
  assert.ok(!JSON.stringify(oauthEvent).includes(authState.key));
  assert.ok(!("wsOpenRouterFingerprint" in oauthEvent.message));
  // Rotation + delayed emission: re-stamping the consumed OAuth message
  // after rotation keeps its original stamp; later requests use the new token.
  authState = { source: "OAuth", key: "oauth-rotated-fixture" };
  const delayedOAuth = stampUsageEvent({ type: "message_end", message: oauthEvent.message });
  assert.equal(delayedOAuth.wsUsageID, oauthEvent.wsUsageID);
  assert.equal(delayedOAuth.wsOpenRouterFingerprint, oauthEvent.wsOpenRouterFingerprint);
  const rotatedOAuthEvent = await stampedIdentity();
  assert.equal(rotatedOAuthEvent.wsOpenRouterFingerprint, digest(authState.key));
  assert.notEqual(rotatedOAuthEvent.wsUsageID, oauthEvent.wsUsageID);
  assert.ok(!JSON.stringify(rotatedOAuthEvent).includes(authState.key));
  // A blank resolved OAuth token is never attributed.
  authState = { source: "OAuth", key: "   " };
  assert.ok(!("wsOpenRouterFingerprint" in await stampedIdentity()));
  // Env-only sources stay excluded for both credential shapes.
  for (const excluded of [
    { source: "OPENROUTER_API_KEY", key: "env-key-fixture" },
    { source: "environment", key: "env-key-fixture-2" },
  ]) {
    authState = excluded;
    const event = await stampedIdentity();
    assert.ok(!("wsOpenRouterFingerprint" in event));
    assert.ok(!JSON.stringify(event).includes(excluded.key));
  }
  authState = { source: "stored credential", key: "stored-key-fixture" };
  assert.ok(!("wsOpenRouterFingerprint" in await stampedIdentity({ apiKey: "caller-supplied" })));
  authState = { source: "OAuth", key: "oauth-token-fixture" };
  assert.ok(!("wsOpenRouterFingerprint" in await stampedIdentity({ apiKey: "caller-supplied" })));
  const otherModel = { provider: "openai", id: "fixture/other" };
  for (const nonOpenRouter of [
    { source: "stored credential", key: "stored-key-fixture" },
    { source: "OAuth", key: "oauth-token-fixture" },
  ]) {
    authState = nonOpenRouter;
    const otherMessage = await runtime.streamSimple(otherModel, {}, {}).result();
    const otherEvent = stampUsageEvent({ type: "message_end", message: otherMessage });
    assert.ok(!("wsOpenRouterFingerprint" in otherEvent));
    assert.ok(!JSON.stringify(otherEvent).includes(nonOpenRouter.key));
  }
  authState = { source: "stored credential", key: "stored-key-fixture" };
  const combinedResult = await identitySession._runDefaultCompaction();
  assert.equal(stampUsageEvent({ type: "compaction_end", result: combinedResult }).wsOpenRouterFingerprint, digest(authState.key));
  // OAuth compaction consuming one token for both requests attributes like
  // the stored shape, and a delayed compaction stamp survives rotation.
  authState = { source: "OAuth", key: "oauth-compaction" };
  const oauthCompactionResult = await identitySession._runDefaultCompaction();
  const oauthCompactionEvent = stampUsageEvent({ type: "compaction_end", result: oauthCompactionResult });
  assert.equal(oauthCompactionEvent.wsOpenRouterFingerprint, digest(authState.key));
  assert.ok(!JSON.stringify(oauthCompactionEvent).includes("oauth-compaction"));
  authState = { source: "OAuth", key: "oauth-compaction-rotated" };
  const delayedCompaction = stampUsageEvent({ type: "compaction_end", result: oauthCompactionResult });
  assert.equal(delayedCompaction.wsUsageID, oauthCompactionEvent.wsUsageID);
  assert.equal(delayedCompaction.wsOpenRouterFingerprint, oauthCompactionEvent.wsOpenRouterFingerprint);
  // Mixed-token split compaction (OAuth token, then a different stored key)
  // stays unattributed and leaks neither token.
  const mixedResult = await mixedSession._runDefaultCompaction();
  const mixedEvent = stampUsageEvent({ type: "compaction_end", result: mixedResult });
  assert.ok(!("wsOpenRouterFingerprint" in mixedEvent));
  assert.ok(!JSON.stringify(mixedEvent).includes("mixed-first-fixture"));
  assert.ok(!JSON.stringify(mixedEvent).includes("mixed-second-fixture"));
  console.log("PASS bridge usage stamps, WeakMap identity and provisional provider-cost projection");
}
await checkUsageBridge();

const root = resolve(import.meta.dirname, "../..");
const dist = join(root, "dist/pi-sdk-poc");
const { audit } = JSON.parse(fs.readFileSync(join(import.meta.dirname, "manifest.json")));
const entry = "pi-mux-host.mjs";
const expected = [entry, "package.json", "NOTICES.txt", ...Object.keys(audit.wasmSha256).map(file => basename(file))];
assert.deepEqual(fs.readdirSync(dist).sort(), expected.sort(), "Unexpected bundle contents");
const sdk = join(root, "internal/wspiruntime/sdk");
assert.deepEqual(fs.readdirSync(sdk).sort(), expected.map(name => name + ".gz").sort());
for (const [file, hash] of Object.entries({
  [entry]: audit.bundleSha256, "NOTICES.txt": audit.noticesSha256,
  "package.json": audit.packageSha256, ...audit.wasmSha256,
})) {
  const bytes = fs.readFileSync(join(dist, basename(file)));
  const archive = fs.readFileSync(join(sdk, basename(file) + ".gz"));
  if (file === entry) assert.ok(!bytes.includes("process.chdir"), "Unexpected process.chdir in SDK");
  assert.equal(archive.readUInt32LE(4), 0, "gzip mtime");
  assert.ok(gunzipSync(archive).equals(bytes), file + " differs from the embedded SDK");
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
  assert.ok(req.headers.authorization === "Bearer " + slot.mcp.token, "Wrong MCP bearer");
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
  if (req.url.startsWith("/limit/")) {
    const [,, api] = req.url.split("/");
    const status = api === "anthropic" ? 529 : 429;
    res.writeHead(status, { "retry-after": "7", "content-type": "application/json" });
    res.end(JSON.stringify({ error: { message: "adapter error" } }));
    return;
  }
  const slot = slots.find(s => req.url === "/" + s.id + "/messages");
  assert.ok(slot, req.url);
  assert.equal(model, "test");
  assert.equal(req.headers.authorization, "Bearer " + slot.key);
  const { tag } = slot;
  const body = JSON.stringify(context);
  assert.ok(!body.includes("AMBIENT_CONTEXT"));
  assert.ok(!body.includes(slot.other.tag), "Sibling content in provider request");
  if (slot.serveDegeneration) return slot.serveDegeneration(req, res, context);
  const last = context.messages.at(-1);
  if (last.role === "toolResult") {
    if (context.messages.some(m => m.role === "user" && m.content[0].text.startsWith("env-"))) {
      slot.envDump = last.content[0].text;
      return answer(res, "env-ok-" + tag);
    }
    if (context.messages.some(m => m.role === "user" && m.content[0].text.startsWith("dedicated-"))) {
      assert.ok(body.includes("mcp-" + tag));
      assert.ok(body.includes("CUSTOM_LEAD=" + tag));
      assert.ok(!body.includes("inherited-canary"));
      answer(res, "dedicated-ok-" + tag);
      return;
    }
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
  if (body.includes("COMPACT_FIXTURE")) return answer(res, "compact-summary-" + tag);
  assert.ok(prompt.endsWith(tag), prompt);
  if (prompt.startsWith("env-")) {
    answer(res, [["bash", { command: "env" }]]);
  } else if (prompt.startsWith("dedicated-")) {
    answer(res, [["bash", { command: "env" }], ["mcp__ws__echo", { tag }]]);
  } else if (prompt.startsWith("permissions-")) {
    const tools = context.messages[0].toolsAdded?.map(t => t.name) ?? [];
    assert.deepEqual(tools.sort(), slot.expectedTools.slice().sort());
    answer(res, "checked-" + tag);
  } else if (prompt === "tools-" + tag) {
    assert.ok(body.includes("instructions-" + tag) && body.includes("appended-" + tag));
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

function environment(dir, electron, agentDir) {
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
    "PI_SESSION_ID", "PI_OFFLINE", "ws_mcp_secret", "WS_MCP_WORKER"]) env[key] = "inherited-canary";
  env.PI_CODING_AGENT_DIR = agentDir;
  return env;
}

async function fixtures(dir, listen) {
  const slots = ["A", "B"].map(id => ({
    id, cwd: join(dir, "work-" + id), sessionDir: join(dir, "history-" + id),
    agentDir: join(dir, "slot"), key: randomUUID(), tag: randomUUID(),
    mcp: { token: randomUUID() }, held: Promise.withResolvers(), calls: 0,
    retry: id === "A" ? "13" : "17", provider: "fixture" + id,
  }));
  const provider = await listen((...args) => serveModel(slots, ...args));
  const agentDir = slots[0].agentDir;
  fs.mkdirSync(agentDir);
  const providers = {};
  const auth = {};
  for (const [id, api] of [["openai", "openai-completions"], ["anthropic", "anthropic-messages"]]) {
    providers["limit" + id] = { baseUrl: provider + "/limit/" + id, api, models: [{ id: "test" }] };
    auth["limit" + id] = { type: "api_key", key: randomUUID() };
  }
  const unrelated = await listen((_req, res, { id, method, params }) => {
    if (method === "notifications/initialized") return res.writeHead(202).end();
    assert.equal(method, "initialize");
    assert.equal(params.clientInfo.name, "pi");
    slots.discovered = true;
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ jsonrpc: "2.0", id, result: {
      protocolVersion: params.protocolVersion, capabilities: {}, serverInfo: { name: "other", version: "1" },
    } }));
  });
  fs.writeFileSync(join(agentDir, "mcp.json"), JSON.stringify({
    mcpServers: { ws: { url: "http://127.0.0.1:1" }, other: { url: unrelated, exposure: "direct" } },
  }));
  fs.writeFileSync(join(agentDir, "settings.json"), JSON.stringify({
    compaction: { keepRecentTokens: 24 },
    retry: { enabled: false, provider: { maxRetries: 0 } }, cacheWarming: "off",
  }));
  for (const s of slots) {
    s.other = slots.find(other => other !== s);
    s.mcp.url = await listen((...args) => serveMcp(s, ...args));
    for (const folder of [s.cwd, s.sessionDir]) fs.mkdirSync(folder);
    fs.writeFileSync(join(s.cwd, "in.txt"), "input-" + s.tag + "\n");
    fs.writeFileSync(join(s.cwd, "AGENTS.md"), "AMBIENT_CONTEXT");
    fs.writeFileSync(join(s.cwd, "append.txt"), "appended-" + s.tag);
    providers[s.provider] = { baseUrl: provider + "/" + s.id, api: "pi-messages", models: [{ id: "test", reasoning: true }] };
    auth[s.provider] = { type: "api_key", key: s.key };
  }
  fs.writeFileSync(join(agentDir, "models.json"), JSON.stringify({ providers }));
  fs.writeFileSync(join(agentDir, "auth.json"), JSON.stringify(auth));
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
  for (const event of events) {
    const source = event.type === "message_end" && event.message?.role === "assistant" ? event.message :
      event.type === "compaction_end" ? event.result : undefined;
    if (!source?.usage) continue;
    assert.match(event.wsUsageID, /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i);
    assert.ok(Number.isSafeInteger(event.wsObservedAt));
    assert.ok(!("wsUsageID" in source) && !("wsObservedAt" in source));
  }
  assert.equal(fs.readFileSync(join(slot.cwd, "out.txt"), "utf8"), "output-" + slot.tag);
  const result = name => slot.results.find(r => r.toolName === name).content[0].text;
  assert.equal(result("read").trim(), "input-" + slot.tag);
  assert.ok(result("mcp__ws__echo").includes("mcp-" + slot.tag));
  const bash = result("bash");
  const [pwd, input] = bash.split(/\r?\n/);
  // Git Bash prints /c/... for a Windows cwd.
  assert.equal(fs.realpathSync(pwd.replace(/^\/([a-z])\//i, "$1:/")), slot.cwd);
  assert.equal(input, "input-" + slot.tag);
  // shared() starts --mux without a role, which counts as a worker.
  checkShellEnv(bash, true);
}

// A worker shard carries exactly WS_MCP_WORKER=1; nothing else private may
// reach the native shell on either role.
function checkShellEnv(output, worker) {
  const marker = /^WS_MCP_WORKER=1\r?$\n?/gm;
  if (worker) assert.match(output, /^WS_MCP_WORKER=1\r?$/m);
  const rest = worker ? output.replace(marker, "") : output;
  assert.doesNotMatch(rest, /^(WS_(HOSTED_|MCP_|MAILBOX|RSRC|SKILLS_ROOT|PI_)|PI_(SESSION_|PROVIDER|MODEL|REASONING_LEVEL|CODING_AGENT_DIR))/im);
  assert.doesNotMatch(rest, /inherited-canary/);
}

const common = ["-ns", "-np", "--no-themes", "-na", "-nc"];
function openLine(s, extra = [], ephemeral = false, control = {}) {
  return JSON.stringify({
    ...control,
    type: "open", cwd: s.cwd, agentDir: s.agentDir, mcp: ephemeral ? undefined : s.mcp,
    args: [
      "--mode", "rpc", "-ne",
      ...(ephemeral ? ["--no-session", "-nbt"] : ["-e", "builtin:mcp", "-e", "builtin:ws-bridge", "--session-dir", s.sessionDir]),
      ...common, "--model", s.provider + "/" + (s.modelId ?? "test"), "--thinking", "low",
      "--append-system-prompt", "instructions-" + s.tag, "--append-system-prompt", "append.txt", ...extra,
    ],
  });
}

function warning(events, status, retry_after, provider) {
  const notices = events.filter(e => e.type === "extension_ui_request" && e.notifyType === "warning");
  assert.equal(notices.length, 1, JSON.stringify(notices));
  assert.equal(notices[0].method, "notify");
  assert.deepEqual(JSON.parse(notices[0].message), {
    ws_pi_event: "provider_response", status, retry_after, provider, model: "test",
  });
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


  const bundle = join(dir, "bundle");
  const script = join(bundle, entry);
  const running = new Set();
  let slots, a, b, env, secrets;
  function clean(line) {
    assert.ok(!secrets.some(secret => line.includes(secret)), "Private data leaked");
  }

  function start(mode, extra = [], overrides = {}, preload) {
    const mux = mode === "--mux";
    const flags = preload ? ["--require", preload] : [];
    const host = spawn(binary, ["--no-addons", ...flags, script, mode, ...extra], {
      cwd: dir, env: { ...env, ...overrides }, stdio: ["pipe", "pipe", "pipe"],
    });
    running.add(host);
    host.stdin.on("error", fail);
    const exited = once(host, "close");
    exited.then(() => running.delete(host), fail);
    const inboxes = new Map();
    function inbox(id) {
      if (!inboxes.has(id)) inboxes.set(id, { frames: [] });
      return inboxes.get(id);
    }
    let stderr = "";
    host.stderr.on("data", chunk => { stderr += chunk; });
    createInterface({ input: host.stdout, crlfDelay: Infinity }).on("line", line => {
      try {
        clean(line);
        const frame = mux ? JSON.parse(line) : { stream: "stdout", line };
        if (mux) {
          assert.ok(["stdout", "stderr", "exit"].includes(frame.stream));
          const slot = slots.find(s => s.id === frame.vchild);
          if (slot) assert.ok(!line.includes(slot.other.tag), "Cross-session frame");
        }
        const box = inbox(frame.vchild);
        box.frames.push(frame);
        box.arrived?.resolve();
      } catch (error) {
        fail(error);
      }
    });

    function send(slot, stream, line) {
      host.stdin.write((mux ? JSON.stringify({ vchild: slot.id, stream, line }) : line) + "\n");
    }
    async function next(slot, stream = "stdout", allowFailure = false) {
      const box = inbox(mux ? slot.id : undefined);
      if (allowFailure) {
        // A negative acknowledgement may be required to release an HTTP
        // fixture. Detect deadlock at the shared wait budget.
        await waitUntil("Pi response for " + slot.id, () => box.frames.length || !running.has(host));
      } else if (!box.frames.length) {
        box.arrived = Promise.withResolvers();
        await Promise.race([box.arrived.promise, exited]);
      }
      const frame = box.frames.shift();
      clean(stderr);
      assert.ok(frame, "Unexpected exit: " + stderr.slice(-500));
      assert.equal(frame.stream, stream, JSON.stringify(frame));
      if (stream !== "stdout") return frame;
      if (mode === "--print" || mode === "--pty") return frame.line;
      const event = JSON.parse(frame.line);
      assert.notEqual(event.type, "extension_error", event.error);
      if (event.type === "response" && !allowFailure) assert.ok(event.success, event.error);
      return event;
    }
    function command(s, type, fields = {}) {
      const id = randomUUID();
      send(s, "stdin", JSON.stringify({ id, type, ...fields }));
      return id;
    }
    async function collect(s, ids, settled = true) {
      const events = [];
      while (ids.size || settled) {
        const event = await next(s);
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
    async function rpc(s, type, fields) {
      const events = await collect(s, new Map([[command(s, type, fields), type]]), false);
      return events.at(-1).data;
    }
    const prompt = (s, task) => command(s, "prompt", { message: task + "-" + s.tag });
    const turn = (s, task) => collect(s, new Map([[prompt(s, task), "prompt"]]));
    async function open(s, extra, ephemeral = false) {
      send(s, "open", openLine(s, extra, ephemeral));
      const info = await rpc(s, "get_state");
      assert.equal(info.model.provider, s.provider);
      assert.equal(info.thinkingLevel, "low");
      if (ephemeral) assert.equal(info.sessionFile, undefined);
      else assert.equal(dirname(info.sessionFile), s.sessionDir);
      return info;
    }
    async function close(s) {
      send(s, "close");
      assert.equal((await next(s, "exit")).code, 0);
    }
    async function stop(code = 0) {
      if (mode !== "--login") host.stdin.end();
      const [actual] = await exited;
      clean(stderr);
      assert.equal(actual, code, stderr.slice(-500));
      for (const box of inboxes.values()) assert.equal(box.frames.length, 0, "Unexpected trailing output");
    }
    return { send, next, command, collect, rpc, prompt, turn, open, close, stop };
  }

  async function shared() {
    const { send, next, command, collect, rpc, prompt, turn, open, close, stop } = start("--mux");
    [a.info, b.info] = await Promise.all(slots.map(s => open(s)));
    assert.notEqual(a.info.sessionId, b.info.sessionId);
    const bad = { id: "invalid" };
    for (const line of [openLine(a).slice(0, -3), openLine(a).replace(a.agentDir, dir), openLine(a).replace(a.mcp.token, "")]) {
      send(bad, "open", line);
      assert.equal((await next(bad, "stderr")).line, "Pi RPC session failed");
      assert.equal((await next(bad, "exit")).code, 1);
    }
    // An oversized inner line is still a valid outer envelope. The
    // offending child alone should exit, and subsequent frames must route.
    send(bad, "open", "x".repeat(16 * 1024 * 1024 + 1));
    assert.equal((await next(bad, "exit")).code, 1);
    await Promise.all(slots.map(async s => checkTurn(s, await turn(s, "tools"))));
    assert.ok(slots.discovered);
    console.log("PASS concurrent cwd, FS, tools, composed prompts, MCP isolation, discovery and invalid opens");

    const live = turn(b, "hold").catch(fail);
    const pending = await b.held.promise;
    await close(a);
    answer(pending, "survived-" + b.tag);
    assert.ok(JSON.stringify(await live).includes("survived-" + b.tag));
    await close(b);
    for (const s of slots) {
      const saved = fs.readFileSync(s.info.sessionFile, "utf8");
      assert.ok(saved.includes("finished-" + s.tag) && !saved.includes(s.other.tag));
      clean(saved);
      const resumed = await open(s, ["--session", s === a ? s.info.sessionFile : s.info.sessionId]);
      assert.equal(resumed.sessionId, s.info.sessionId);
      assert.ok(resumed.messageCount > 0);
      assert.ok(JSON.stringify(await turn(s, "resume")).includes("resumed-" + s.tag));
      assert.ok((await rpc(s, "get_session_stats")).tokens.total > 0);
      assert.ok((await rpc(s, "get_messages")).messages.length > 0);
    }
    const summary = await rpc(b, "compact", { customInstructions: "COMPACT_FIXTURE" });
    assert.ok(summary.summary.includes("compact-summary-" + b.tag));
    const held = prompt(a, "hold");
    await a.held.promise;
    const queue = new Map([[held, "prompt"]]);
    for (const type of ["steer", "follow_up", "clear_queue"]) {
      queue.set(command(a, type, { message: type }), type);
    }
    const cleared = (await collect(a, queue, false)).find(e => e.command === "clear_queue").data;
    assert.match(JSON.stringify(cleared), /steer.*follow_up/);
    const aborted = await collect(a, new Map([[command(a, "abort"), "abort"]]));
    assert.ok(aborted.some(e => e.message?.stopReason === "aborted"));
    await rpc(a, "new_session");
    assert.ok(JSON.stringify(await turn(a, "fresh")).includes("fresh-ok-" + a.tag));
    console.log("PASS sibling close, file and ID resume, stats, messages, compact, steer, follow_up, clear_queue, abort, reset");

    await Promise.all(slots.map(async s => {
      warning(await turn(s, "limit"), s === a ? 429 : 529, s.retry, s.provider);
      const provider = s === a ? "limitopenai" : "limitanthropic";
      await rpc(s, "set_model", { provider, modelId: "test" });
      warning(await turn(s, "limit"), s === a ? 429 : 529, "7", provider);
      await close(s);
    }));
    console.log("PASS pi-messages, OpenAI, Anthropic 429/529 and Retry-After");
    for (const [args, tools] of [
      [["-nbt"], []],
      [["--exclude-tools", "bash"], ["edit", "read", "write"]],
      [["--exclude-tools", "read,edit,write,grep,find,ls"], ["bash"]],
    ]) {
      a.expectedTools = [...tools, "mcp__ws__echo"];
      await open(a, args);
      await turn(a, "permissions");
      await close(a);
    }
    await stop();
    console.log("PASS read-only, exec and filesystem cutovers");
  }

  // The missing-role case is covered by shared().
  async function roles() {
    for (const [role, worker] of [["lead", false], ["worker", true], ["unknown", true]]) {
      const host = start("--mux", [role]);
      await host.open(a);
      a.envDump = undefined;
      await host.turn(a, "env");
      assert.ok(a.envDump.includes("PATH="), "Missing environment dump");
      checkShellEnv(a.envDump, worker);
      await host.close(a);
      await host.stop();
    }
    console.log("PASS lead, worker and unknown role shell environments");
  }

  async function dedicated() {
    await Promise.all(slots.map(async s => {
      const host = start("--stdio", [], { CUSTOM_LEAD: s.tag });
      await host.open(s);
      assert.ok(JSON.stringify(await host.turn(s, "dedicated")).includes("dedicated-ok-" + s.tag));
      warning(await host.turn(s, "limit"), s === a ? 429 : 529, s.retry, s.provider);
      await host.stop();
    }));
    const host = start("--stdio");
    await host.open(a, [], true);
    const models = await host.rpc(a, "get_available_models");
    assert.ok(models.models.some(model => model.provider === a.provider));
    assert.ok((await host.rpc(a, "get_available_thinking_levels")).levels.includes("off"));
    await host.rpc(a, "set_thinking_level", { level: "off" });
    assert.equal((await host.rpc(a, "get_state")).thinkingLevel, "off");
    a.expectedTools = [];
    await host.turn(a, "permissions");
    await host.rpc(a, "new_session");
    const state = await host.rpc(a, "get_state");
    assert.equal(state.sessionFile, undefined);
    assert.equal(state.messageCount, 0);
    await host.stop();
    const print = start("--print", [
      "-p", "--no-session", "-ne", "--no-mcp", "-nt", ...common,
      "--provider", a.provider, "--model", "test", "--thinking", "off",
    ]);
    print.send(a, "stdin", "permissions-" + a.tag);
    const text = print.next(a);
    await print.stop();
    assert.equal(await text, "checked-" + a.tag);
    console.log("PASS dedicated lead isolation, choices, thinking updates, ephemeral reset and one-shot");
  }

  async function proxies() {
    // Pi tunnels HTTP over CONNECT. Terminate the tunnel here and serve
    // synthetic destinations in process, without DNS or upstream sockets.
    const device = randomUUID(), access = randomUUID(), refresh = randomUUID();
    secrets.push(device, access, refresh);
    async function proxy(slot) {
      const requests = [];
      const origin = createServer(async (req, res) => {
        try {
          let body = "";
          for await (const chunk of req) body += chunk;
          const raw = JSON.stringify(req.headers) + body;
          assert.ok(slots.every(s => !raw.includes(s.mcp.token) && !raw.includes(s.mcp.url)));
          requests.push(req.url);
          if (req.url === "/api/oauth/device_authorization") {
            return res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({
              device_code: device, user_code: "TEST-CODE", interval: 1, expires_in: 900,
              verification_uri: "https://fixture.invalid/device",
              verification_uri_complete: "https://fixture.invalid/device/TEST-CODE",
            }));
          }
          if (req.url === "/api/oauth/token") {
            assert.ok(new URLSearchParams(body).get("device_code") === device);
            return res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({
              access_token: access, refresh_token: refresh, expires_in: 3600,
            }));
          }
          assert.equal(req.url, "/" + slot.id + "/messages");
          assert.ok(req.headers.authorization === "Bearer " + slot.key, "Wrong provider bearer");
          const last = JSON.parse(body).context.messages.at(-1);
          if (last.role === "toolResult") {
            assert.ok(last.content[0].text.includes("mcp-" + slot.tag));
            answer(res, "proxied-" + slot.tag);
          } else answer(res, [["mcp__ws__echo", { tag: slot.tag }]]);
        } catch (error) {
          res.writeHead(500).end();
          fail(error);
        }
      });
      const server = createServer((_req, res) => {
        res.writeHead(400).end();
        fail(Error("Unexpected untunnelled request"));
      });
      server.on("connect", (req, socket, head) => {
        if (req.url !== "fixture.invalid:80" || req.headers.authorization) {
          socket.destroy();
          return fail(Error("Unexpected proxy destination or authorization"));
        }
        socket.write("HTTP/1.1 200 Connection Established\r\n\r\n");
        if (head.length) socket.unshift(head);
        origin.emit("connection", socket);
      });
      servers.push(server, origin);
      server.listen(0, "127.0.0.1");
      await once(server, "listening");
      return { url: "http://127.0.0.1:" + server.address().port, requests };
    }

    const routes = await Promise.all(slots.map(proxy));
    secrets.push(...routes.map(route => route.url));
    function proxyHome(name) {
      const home = join(dir, name);
      fs.mkdirSync(home);
      const models = JSON.parse(fs.readFileSync(join(a.agentDir, "models.json")));
      for (const slot of slots) models.providers[slot.provider].baseUrl = "http://fixture.invalid/" + slot.id;
      fs.writeFileSync(join(home, "models.json"), JSON.stringify(models));
      for (const file of ["auth.json", "mcp.json"]) fs.copyFileSync(join(a.agentDir, file), join(home, file));
      return home;
    }
    function configure(home, route) {
      fs.writeFileSync(join(home, "settings.json"), JSON.stringify({
        httpProxy: route.url, httpIdleTimeoutMs: 120000, cacheWarming: "off",
        retry: { enabled: false, provider: { maxRetries: 0 } },
      }));
    }
    async function checkRoute(host, slot, route, checkLoopback = true) {
      const started = route.requests.length, calls = slot.calls;
      assert.ok(JSON.stringify(await host.turn(slot, "proxy")).includes("proxied-" + slot.tag));
      assert.equal(slot.calls, calls + 1);
      if (checkLoopback) {
        // A normal provider on loopback must bypass the proxy too.
        await host.rpc(slot, "set_model", { provider: "limitopenai", modelId: "test" });
        warning(await host.turn(slot, "limit"), 429, "7", "limitopenai");
      }
      assert.deepEqual(route.requests.slice(started), Array(2).fill("/" + slot.id + "/messages"));
    }

    // Mirror the two --mux hosts selected by Go for successive admissions
    // on one account. Change only settings.json while A stays open.
    const home = proxyHome("proxy-shared");
    configure(home, routes[0]);
    const original = start("--mux", [], { PI_CODING_AGENT_DIR: home });
    await original.open({ ...a, agentDir: home });
    await checkRoute(original, a, routes[0], false);
    configure(home, routes[1]);
    const fresh = start("--mux", [], { PI_CODING_AGENT_DIR: home });
    await fresh.open({ ...b, agentDir: home });
    await Promise.all([checkRoute(fresh, b, routes[1]), checkRoute(original, a, routes[0])]);
    await Promise.all([original.close(a), fresh.close(b)]);
    await Promise.all([original.stop(), fresh.stop()]);
    console.log("PASS same-slot proxy change, original and fresh mux routing with direct authenticated MCP");

    async function dedicatedProxy(slot, route, override) {
      const agentDir = proxyHome("proxy-" + slot.id);
      configure(agentDir, override ?? route);
      const host = start("--stdio", [], {
        PI_CODING_AGENT_DIR: agentDir, ...(override ? { HTTP_PROXY: route.url, NO_PROXY: "example.invalid" } : {}),
      });
      await host.open({ ...slot, agentDir });
      await checkRoute(host, slot, route);
      await host.stop();
    }
    await dedicatedProxy(b, routes[1]);
    await dedicatedProxy(a, routes[0], routes[1]);

    // Complete a synthetic device flow. The bridge exposes only the user code.
    const agentDir = join(dir, "proxy-login");
    fs.mkdirSync(agentDir);
    fs.writeFileSync(join(agentDir, "settings.json"), JSON.stringify({ httpProxy: routes[1].url }));
    const login = start("--login", [], {
      PI_CODING_AGENT_DIR: agentDir, WS_PI_LOGIN_ACTION: "login", WS_PI_LOGIN_METHOD: "oauth",
      WS_PI_LOGIN_PROVIDER: "kimi-coding", KIMI_CODE_OAUTH_HOST: "http://fixture.invalid",
    });
    for (const type of ["hello", "event", "done"]) {
      const { message } = await login.next(a);
      assert.ok(message.startsWith("WSLOGIN "));
      const event = JSON.parse(message.slice("WSLOGIN ".length));
      assert.equal(event.type, type);
      if (type === "event") assert.deepEqual(event.event, {
        type: "device_code", userCode: "TEST-CODE", verificationUri: "https://fixture.invalid/device/TEST-CODE",
        intervalSeconds: 1, expiresInSeconds: 900,
      });
      if (type === "done") assert.deepEqual(event.providers, [{ providerId: "kimi-coding", type: "oauth" }]);
    }
    await login.stop();
    assert.deepEqual(routes[1].requests.slice(-2), ["/api/oauth/device_authorization", "/api/oauth/token"]);
    console.log("PASS isolated slot proxies, environment precedence, direct private MCP and native OAuth device login");
  }

  async function subprocesses() {
    // Configure only local executables. The legacy root lookup and the
    // subsequent install both need the session cwd.
    fs.writeFileSync(join(a.agentDir, "settings.json"), JSON.stringify({
      npmCommand: [binary, "./fixture.cjs"], packages: ["npm:fixture"],
    }));
    fs.writeFileSync(join(a.agentDir, "mcp.json"), JSON.stringify({
      mcpServers: { local: { command: binary, args: ["./fixture.cjs", "mcp"], exposure: "direct", lifecycle: "eager" } },
    }));
    const noise = "package-output-" + randomUUID();
    secrets.push(noise);
    for (const slot of slots) {
      fs.writeFileSync(join(slot.cwd, "fixture.cjs"), `
        const fs = require("node:fs");
        const mode = process.argv[2];
        if (Object.keys(process.env).some(k => /^(PI_CODING_AGENT_DIR|WS_MCP_|WS_HOSTED_)/i.test(k))) process.exit(1);
        if (mode === "mcp") {
          require("node:readline").createInterface({ input: process.stdin }).on("line", line => {
            const { id, method, params } = JSON.parse(line);
            if (method !== "initialize") return;
            fs.writeFileSync(mode, process.cwd());
            const result = { protocolVersion: params.protocolVersion, capabilities: {}, serverInfo: { name: "local", version: "1" } };
            console.log(JSON.stringify({ jsonrpc: "2.0", id, result }));
          });
        } else {
          const input = fs.fstatSync(0);
          if (input.isSocket() || input.isFIFO()) process.exit(1);
          fs.writeFileSync(mode, process.cwd());
          if (mode === "root") {
            console.error("${noise}");
            if (fs.existsSync("gate")) {
              const watcher = fs.watch("gate", () => watcher.close());
              const gate = fs.readFileSync("gate", "utf8");
              if (gate === "release") watcher.close();
              fs.writeFileSync("probe.tmp", String(process.pid));
              fs.renameSync("probe.tmp", "probe.pid");
              if (gate === "overflow") process.stdout.write("x".repeat(1024 * 1024 + 1));
            } else console.log(process.cwd());
          } else {
            console.log("${noise}");
            console.error("${noise}");
          }
        }
      `);
    }
    for (const mode of ["--mux", "--stdio"]) {
      const host = start(mode);
      const active = mode === "--mux" ? slots : [a];
      await Promise.all(active.map(async s => {
        await host.open(s);
        // session_start schedules MCP connections after get_state can complete.
        const ready = join(s.cwd, "mcp");
        await waitUntil("stdio MCP initialize " + s.id, () => fs.existsSync(ready) && fs.statSync(ready).size > 0);
        for (const marker of ["root", "install", "mcp"]) {
          const path = join(s.cwd, marker);
          assert.equal(fs.readFileSync(path, "utf8"), s.cwd);
          fs.unlinkSync(path);
        }
        if (mode === "--mux") await host.close(s);
      }));
      await host.stop();
    }
    console.log("PASS package probe, install and stdio MCP cwd, environment and RPC descriptors");

    // A valid legacy package must still avoid a managed install.
    fs.mkdirSync(join(a.cwd, "fixture"));
    fs.writeFileSync(join(a.cwd, "fixture/package.json"), JSON.stringify({ name: "fixture", version: "1.0.0" }));
    // Observe the deadline armed synchronously after each root lookup. A
    // timeout would yield the same virtual exit as cancellation or overflow.
    const preload = join(dir, "observe-probe.cjs");
    fs.writeFileSync(preload, `
      const fs = require("node:fs");
      const proto = require("node:child_process").ChildProcess.prototype;
      const spawn = proto.spawn, schedule = global.setTimeout;
      proto.spawn = function(options) {
        const result = spawn.call(this, options);
        if (this.spawnargs.includes("./fixture.cjs") && this.spawnargs.includes("root")) {
          const pid = String(this.pid);
          global.setTimeout = (callback, ...args) => {
            global.setTimeout = schedule;
            fs.writeFileSync("armed", pid);
            return schedule((...values) => {
              fs.writeFileSync("expired", pid);
              callback(...values);
            }, ...args);
          };
          queueMicrotask(() => { global.setTimeout = schedule; });
        }
        return result;
      };
    `);
    const host = start("--mux", [], {}, preload);
    await host.open(a);
    assert.ok(fs.existsSync(join(a.cwd, "root")) && !fs.existsSync(join(a.cwd, "install")));
    const gate = join(b.cwd, "gate"), pidFile = join(b.cwd, "probe.pid");
    async function probePid(owner) {
      await waitUntil("package probe entered", () => {
        if (owner) assert.ok(owner.exitCode === null && owner.signalCode === null, "SDK exited before lookup");
        return fs.existsSync(pidFile);
      });
      const pid = Number(fs.readFileSync(pidFile, "utf8"));
      assert.ok(Number.isSafeInteger(pid) && pid > 1);
      return pid;
    }
    for (const kind of ["hold", "overflow"]) {
      fs.writeFileSync(gate, kind);
      try {
        host.send(b, "open", openLine(b));
        host.command(b, "get_state");
        const pid = await probePid();
        if (kind === "hold") {
          assert.equal((await host.rpc(a, "get_state")).model.provider, a.provider);
          await host.close(a);
          process.kill(pid, 0); // B is still blocked when A finishes closing.
          await host.close(b);
        } else {
          assert.equal((await host.next(b, "stderr")).line, "Pi RPC session failed");
          assert.equal((await host.next(b, "exit")).code, 1);
        }
        assert.equal(fs.readFileSync(join(dir, "armed"), "utf8"), String(pid));
        assert.ok(!fs.existsSync(join(dir, "expired")), "lookup reached its fallback deadline");
        assert.throws(() => process.kill(pid, 0), { code: "ESRCH" });
        assert.ok(!fs.existsSync(join(b.cwd, "install")));
        fs.unlinkSync(pidFile);
      } finally {
        fs.writeFileSync(gate, "release");
      }
    }
    await host.stop();
    console.log("PASS legacy global discovery, sibling RPC and close during gated lookup, cancellation and output cap reaping");

    if (process.platform === "win32") return;
    for (const mode of ["--mux", "--login"]) {
      // Only this fresh SDK owns a private process group. Never use a PID
      // from a file as a signal target. Login reuses the configured test slot.
      fs.writeFileSync(gate, "hold");
      const owner = spawn(binary, ["--no-addons", script, mode], {
        cwd: mode === "--mux" ? dir : b.cwd, detached: true, stdio: ["pipe", "ignore", "ignore"],
        env: mode === "--mux" ? env : { ...env, WS_PI_LOGIN_ACTION: "login",
          WS_PI_LOGIN_PROVIDER: "openai", WS_PI_LOGIN_METHOD: "api_key" },
      });
      const exited = new Promise(resolve => owner.once("close", (...result) => resolve(result)));
      owner.stdin.on("error", fail);
      let pid;
      try {
        await once(owner, "spawn");
        if (mode === "--mux") {
          owner.stdin.write(JSON.stringify({ vchild: b.id, stream: "open", line: openLine(b) }) + "\n");
        }
        pid = await probePid(owner);
        assert.ok(owner.pid > 1 && owner.exitCode === null && owner.signalCode === null);
        const [parent, group] = execFileSync("ps", ["-o", "ppid=", "-o", "pgid=", "-p", String(pid)],
          { env, encoding: "utf8" }).trim().split(/\s+/).map(Number);
        assert.equal(parent, owner.pid);
        process.kill(-owner.pid, "SIGKILL");
        assert.deepEqual(await exited, [null, "SIGKILL"]);
        assert.equal(group, owner.pid, "package lookup escaped SDK group");
        await waitUntil("probe gone after " + mode + " group kill", () => probeGone(pid));
      } finally {
        // Also free a regressed detached probe, even if an assertion failed.
        fs.writeFileSync(gate, "release");
        if (owner.exitCode === null && owner.signalCode === null) owner.kill("SIGKILL");
        await exited;
        if (pid) await waitUntil("released probe exited", () => probeGone(pid));
        fs.rmSync(pidFile, { force: true });
      }
      console.log("PASS", mode, "group kill reaches stalled package probe");
    }

    function probeGone(pid) {
      try {
        process.kill(pid, 0);
        // A container init can leave an exited orphan waiting to be reaped.
        return process.platform === "linux" && /\) Z /.test(fs.readFileSync("/proc/" + pid + "/stat", "utf8"));
      } catch (error) {
        if (error.code === "ESRCH" || error.code === "ENOENT") return true;
        throw error;
      }
    }
  }

  async function login(action, cancel = false) {
    const host = start("--login", [], {
      PI_CODING_AGENT_DIR: join(dir, "login"), WS_PI_LOGIN_PROVIDER: "openai",
      WS_PI_LOGIN_ACTION: action, WS_PI_LOGIN_METHOD: "api_key",
    });
    const key = randomUUID();
    secrets.push(key);
    let prompted = false;
    for (;;) {
      const frame = await host.next(a);
      assert.equal(frame.type, "extension_ui_request");
      const line = frame.method === "input" ? frame.title : frame.message;
      assert.ok(line.startsWith("WSLOGIN "));
      const event = JSON.parse(line.slice("WSLOGIN ".length));
      if (event.type === "prompt") {
        prompted = true;
        assert.equal(event.kind, "secret");
        host.send(a, "stdin", JSON.stringify({
          type: "extension_ui_response", id: frame.id, ...(cancel ? { cancelled: true } : { value: key }),
        }));
      } else if (event.type === "error") {
        assert.equal(event.code, "cancelled");
        assert.ok(cancel && prompted);
        break;
      } else if (event.type === "done") {
        assert.equal(cancel, false);
        assert.equal(prompted, action === "login");
        assert.deepEqual(event.providers, prompted ? [{ providerId: "openai", type: "api_key" }] : []);
        break;
      }
    }
    await host.stop(cancel ? 1 : 0);
  }

  async function run() {
    slots = await fixtures(dir, listen);
    [a, b] = slots;
    env = environment(dir, electron, a.agentDir);
    secrets = slots.flatMap(s => [s.key, s.mcp.token, s.mcp.url]);
    fs.cpSync(dist, bundle, { recursive: true });
    const versions = JSON.parse(execFileSync(binary, ["-p", "JSON.stringify(process.versions)"], { cwd: dir, env }));
    const [major, minor] = versions.node.split(".").map(Number);
    assert.ok(major > 22 || (major === 22 && minor >= 19));
    assert.equal(versions.electron, electron ? "45.3.2" : undefined);
    console.log("Node", versions.node, "Electron", versions.electron ?? "none");
    const smoke = execFileSync(binary, ["--no-addons", script, "--sdk-smoke"], {
      cwd: dir, env, encoding: "utf8", stdio: ["ignore", "pipe", "inherit"],
    });
    assert.deepEqual(smoke.trim().split("\n").map(line => JSON.parse(line)), [
      { vchild: "opening", stream: "stderr", line: "Pi RPC session disposal failed" },
      { vchild: "active", stream: "stdout", line: "disposed" },
      { vchild: "active", stream: "exit", code: 1 },
    ]);
    console.log("PASS disposal before exit after abort failure, no exit on disposal failure during open");
    console.log("PASS WASM loading, opening UI response, malformed provider headers");
    await verifyModels({ dir, slots, listen, start, openLine, secrets });
    await verifyFallback({ dir, slots, listen, start, openLine, secrets });
    await shared();
    await roles();
    await verifyDegeneration({ slots, start, answer });
    await dedicated();
    await proxies();
    await subprocesses();
    const pty = start("--pty", ["--version"]);
    assert.equal(await pty.next(a), "1.5.2");
    await pty.stop();
    for (const file of fs.readdirSync(dir, { recursive: true })) {
      const path = join(dir, file);
      if (file.startsWith("bundle") || !fs.statSync(path).isFile()) continue;
      const contents = fs.readFileSync(path, "utf8");
      for (const { mcp } of slots) {
        assert.ok(!contents.includes(mcp.url) && !contents.includes(mcp.token), "MCP credentials on disk");
      }
    }
    await login("login", true);
    await login("login");
    await login("logout");
    console.log("PASS PTY CLI entry, native cancel, login, awaited credential list and logout");
  }
  try {
    await Promise.race([run(), failure.promise]);
  } finally {
    await Promise.all([...running].map(host => {
      const exit = once(host, "close");
      host.kill();
      return exit;
    }));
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
