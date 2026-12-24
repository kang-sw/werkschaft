// Run through verify.mjs so both runtimes exercise the audited dist bundle.
import assert from "node:assert/strict";
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs";
import { join } from "node:path";
import { waitUntil } from "../../internal/wstestutil/js/testwait.mjs";

const provider = "openrouter";
const kimi = "moonshotai/kimi-k2.7-code";
const catalog = {
  provider, id: "deepseek/deepseek-v4.1-flash-1214", source: "catalog",
  contextWindow: 1_000_000, maxTokens: 32_768, reasoning: true, input: ["text", "image"],
  cost: { input: 0.04, output: 0.2, cacheRead: 0.01, cacheWrite: 0.05 },
};
const neutral = {
  provider, id: "fixture/unknown:free", source: "provisional", contextWindow: 128000, maxTokens: 8192,
};
const policy = "ws_compaction_policy";

function completion(res, model, input, content, providerCost) {
  // Let Pi derive component prices. No provider-supplied total masks a bad rate.
  const usage = {
    prompt_tokens: input + 30, completion_tokens: 8, total_tokens: input + 38,
    prompt_tokens_details: { cached_tokens: 20, cache_write_tokens: 10 },
  };
  if (providerCost !== undefined) Object.assign(usage, { cost: providerCost, is_byok: false });
  const chunks = [
    { choices: [{ index: 0, delta: { role: "assistant", content }, finish_reason: null }] },
    { choices: [{ index: 0, delta: {}, finish_reason: "stop" }], usage },
  ];
  res.writeHead(200, { "content-type": "text/event-stream" });
  for (const chunk of chunks) {
    res.write("data: " + JSON.stringify({ id: "chatcmpl-test", object: "chat.completion.chunk", model, ...chunk }) + "\n\n");
  }
  res.end("data: [DONE]\n\n");
}

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;
const fingerprintOf = key => createHash("sha256").update(key.trim()).digest("hex");
function checkStamp(event, source, expectedFingerprint) {
  assert.match(event.wsUsageID, uuid);
  assert.ok(Number.isSafeInteger(event.wsObservedAt) && event.wsObservedAt >= 1_700_000_000_000);
  assert.ok(event.wsObservedAt <= Date.now());
  if (expectedFingerprint === undefined) {
    assert.ok(!("wsOpenRouterFingerprint" in event), "unexpected OpenRouter fingerprint");
  } else {
    assert.equal(event.wsOpenRouterFingerprint, expectedFingerprint);
  }
  assert.ok(!("wsUsageID" in source) && !("wsObservedAt" in source));
  assert.ok(!("wsOpenRouterFingerprint" in source));
}
function checkStamps(events, expectedFingerprint) {
  for (const event of events) {
    if (event.type === "message_end" && event.message?.role === "assistant" && event.message.usage) {
      checkStamp(event, event.message, expectedFingerprint);
    }
    if (event.type === "compaction_end" && event.result?.usage) {
      checkStamp(event, event.result, expectedFingerprint);
    }
  }
}

function checkUsage(events, model, input, expectedFingerprint) {
  checkStamps(events, expectedFingerprint);
  const end = events.find(e => e.type === "message_end" && e.message.role === "assistant");
  assert.equal(end.message.responseId, "chatcmpl-test");
  assert.ok(Number.isSafeInteger(end.message.timestamp));
  const assistant = end.message;
  assert.equal(assistant?.stopReason, "stop", assistant?.errorMessage);
  assert.equal(assistant.model, model.id);
  const { usage } = assistant;
  assert.equal(usage.totalTokens, input + 38);
  for (const [key, value] of Object.entries({ input, output: 8, cacheRead: 20, cacheWrite: 10 })) {
    assert.equal(usage[key], value);
    if (model.cost) assert.ok(Math.abs(usage.cost[key] - value * model.cost[key] / 1e6) < 1e-12, key);
  }
  if (!model.cost) {
    for (const event of events) {
      for (const item of [event, event.message, event.entry?.message, event.assistantMessageEvent?.message,
        ...(event.messages ?? [])]) {
        if (item?.usage) assert.ok(!("cost" in item.usage), "Unknown price in " + event.type);
      }
    }
  }
  return usage;
}

export async function verifyModels({ dir, slots, listen, start, openLine, secrets }) {
  const agentDir = join(dir, "openrouter");
  fs.mkdirSync(agentDir);
  const [managed, native] = slots.map(s => {
    const sessionDir = join(agentDir, s.id);
    fs.mkdirSync(sessionDir);
    return { ...s, provider, agentDir, sessionDir };
  });
  const key = randomUUID();
  secrets.push(key);
  let expectedKey = key;
  const fingerprint1 = fingerprintOf(key);
  const requests = [];
  const googleRequests = [];
  const googleKey = randomUUID();
  secrets.push(googleKey);
  let expectSummary = false, held;
  const baseUrl = await listen((req, res, body) => {
    if (req.url.includes(":streamGenerateContent") || req.url.includes(":generateContent")) {
      assert.equal(req.headers["x-goog-api-key"], googleKey);
      googleRequests.push(body);
      const googleText = JSON.stringify(body);
      if (googleText.includes("GOOGLE_NETWORK")) { req.socket.destroy(); return; }
      if (googleText.includes("GOOGLE_AUTH401")) {
        res.writeHead(401, { "content-type": "application/json" }).end(JSON.stringify({
          error: { message: "invalid api key GOOGLE_BODY_SECRET", status: "UNAUTHENTICATED" },
        }));
        return;
      }
      if (googleText.includes("GOOGLE_EFFORT400")) {
        // Reject only while a thinking effort is actually sent: the same
        // prompt must succeed once the session effort is changed to off
        // (thinkingBudget 0 / no thinking level).
        const thinkingConfig = body.generationConfig?.thinkingConfig ?? body.thinkingConfig ?? {};
        // The fixture model uses token budgets: a supported level sends a
        // nonzero budget (-1 means dynamic), off sends thinkingBudget 0.
        const effortSent = (typeof thinkingConfig.thinkingBudget === "number" && thinkingConfig.thinkingBudget !== 0) ||
          (typeof thinkingConfig.thinkingLevel === "string" && thinkingConfig.thinkingLevel !== "OFF");
        if (effortSent) {
          res.writeHead(400, { "content-type": "application/json" }).end(JSON.stringify({
            error: { message: "thinking_config.thinkingLevel is unsupported GOOGLE_BODY_SECRET", status: "INVALID_ARGUMENT" },
          }));
          return;
        }
      }
      res.writeHead(200, { "content-type": "text/event-stream" });
      res.end("data: " + JSON.stringify({
        responseId: "google-fixture",
        candidates: [{ content: { role: "model", parts: [{ text: "google-ok" }] }, finishReason: "STOP" }],
        usageMetadata: { promptTokenCount: 10, candidatesTokenCount: 2, totalTokenCount: 12 },
      }) + "\n\n");
      return;
    }
    assert.equal(req.url, "/chat/completions");
    assert.ok(req.headers.authorization === "Bearer " + expectedKey);
    assert.equal(req.headers["x-fixture"], "provider");
    assert.equal(req.headers["x-original"], body.model === kimi ? "kimi" : undefined);
    assert.equal(body.stream, true);
    requests.push(body.model);
    const text = JSON.stringify(body.messages.at(-1).content);
    if (text.includes("EFFORT400")) {
      res.writeHead(400, { "content-type": "application/json" }).end(JSON.stringify({
        error: { message: "reasoning.effort is unsupported EFFORT_BODY_SECRET", code: "invalid_request" },
      }));
      return;
    }
    if (text.includes("HOLD_SUMMARY") || text.includes("<conversation>")) {
      assert.ok(expectSummary && !held, "Unexpected or competing summaries");
      held = () => completion(res, body.model, 100, "fixture summary");
    } else if (text.includes("PROVIDER_BILLED")) {
      completion(res, body.model, 100, "fixture reply", 0.00001126);
    } else if (text.includes("PROVIDER_ZERO")) {
      completion(res, body.model, 100, "fixture reply", 0);
    } else {
      completion(res, body.model, text.includes("HIGH_USAGE") ? 999000 : 100, "fixture reply");
    }
  });
  const modelsFile = join(agentDir, "models.json");
  const modelsJSON = JSON.stringify({ providers: {
    openrouter: {
      baseUrl, headers: { "X-Fixture": "provider" },
      modelOverrides: { [kimi]: { headers: { "X-Original": "kimi" } } },
    },
    google: {
      baseUrl, api: "google-generative-ai",
      models: [{ id: "fixture-google", reasoning: true, input: ["text"], contextWindow: 1000000, maxTokens: 8192 }],
    },
  } });
  fs.writeFileSync(modelsFile, modelsJSON);
  fs.writeFileSync(join(agentDir, "auth.json"), JSON.stringify({
    openrouter: { type: "api_key", key }, google: { type: "api_key", key: googleKey },
  }));
  const settingsFile = join(agentDir, "settings.json");
  const preferences = {
    steeringMode: "all", cacheWarming: "off", retry: { enabled: false, provider: { maxRetries: 0 } },
    compaction: { enabled: true, keepRecentTokens: 24, reserveTokens: 16384 },
  };
  const save = () => fs.writeFileSync(settingsFile, JSON.stringify(preferences));
  function checkDisk() {
    const disk = JSON.parse(fs.readFileSync(settingsFile));
    assert.deepEqual(disk.compaction, preferences.compaction);
    assert.equal(disk.steeringMode, preferences.steeringMode);
    assert.equal(fs.readFileSync(modelsFile, "utf8"), modelsJSON);
  }
  save();
  // The isolated host has no ambient credentials. Also trap any attempts to
  // use a non-loopback endpoint if provider composition regresses.
  const host = start("--mux", [], { PI_CODING_AGENT_DIR: agentDir, HTTPS_PROXY: baseUrl, HTTP_PROXY: baseUrl });
  function open(s, modelId, control, sessionFile) {
    const extra = sessionFile ? ["-nbt", "--session", sessionFile] : ["-nbt"];
    host.send(s, "open", openLine({ ...s, modelId }, extra, false, control));
  }
  const inventory = async s => (await host.rpc(s, "get_available_models")).models;
  async function state(s, managed, enabled) {
    const info = await host.rpc(s, "get_state");
    assert.equal(info.wsManagedCompaction, managed);
    assert.equal(info.autoCompactionEnabled, enabled);
    return info;
  }
  async function change(s, wsManagedCompaction, autoCompactionEnabled) {
    assert.deepEqual(await host.rpc(s, policy, { wsManagedCompaction }), { wsManagedCompaction, autoCompactionEnabled });
    await state(s, wsManagedCompaction, autoCompactionEnabled);
    checkDisk();
  }
  async function refused(s, type, fields, error) {
    const id = host.command(s, type, fields);
    let response;
    do {
      response = await host.next(s, "stdout", true);
      assert.notEqual(response.type, "compaction_end", "Policy reply arrived after compaction");
    } while (response.type !== "response");
    assert.equal(response.id, id);
    if (type !== "set_auto_compaction") assert.equal(response.command, type);
    assert.equal(response.success, false);
    assert.match(response.error, error);
  }

  open(native, kimi);
  const original = (await state(native, false, true)).model;
  assert.equal(original.id, kimi);
  assert.equal(original.wsBundled, true);
  assert.ok(!("wsMetadata" in original));
  assert.equal(original.baseUrl, baseUrl);
  const bundled = await inventory(native);
  assert.ok(bundled.some(m => m.provider === provider && m.id === kimi));
  assert.ok(!bundled.some(m => m.provider === provider && m.id === catalog.id));
  const inventoryInfo = await host.rpc(native, "get_available_models");
  assert.equal(inventoryInfo.wsOpenRouterBaseUrl, baseUrl);
  const kimiInfo = bundled.find(m => m.provider === provider && m.id === kimi);
  assert.equal(kimiInfo.baseUrl, baseUrl);
  assert.ok(Array.isArray(kimiInfo.wsThinkingLevels));
  assert.ok(bundled.every(m => Array.isArray(m.wsThinkingLevels)), "inventory models carry thinking levels");

  function injected(model, dto) {
    assert.deepEqual(model.wsMetadata, dto);
    assert.ok(!("wsBundled" in model));
    assert.equal(model.provider, provider);
    assert.equal(model.id, dto.id);
    assert.equal(model.api, "openai-completions");
    assert.equal(model.baseUrl, baseUrl);
    assert.equal(model.contextWindow, dto.contextWindow);
    assert.equal(model.maxTokens, dto.maxTokens ?? 8192);
    assert.equal(model.reasoning, dto.reasoning ?? false);
    assert.deepEqual(model.input, dto.input ?? ["text"]);
    if (!model.reasoning) {
      // Non-reasoning registrations never carry a thinkingLevelMap, even
      // for a version variant of a bundled reasoning base or with an
      // explicit DTO map.
      assert.equal(model.thinkingLevelMap, undefined);
    } else if (dto.id === "meta/muse-ember-1.1") {
      // Bundled base inheritance reaches the registered model only; the
      // echoed DTO above stays exactly as sent.
      assert.equal(model.thinkingLevelMap.off, null);
      assert.equal(model.thinkingLevelMap.xhigh, "xhigh");
      assert.equal(model.thinkingLevelMap.max, "max");
    } else if (dto.id === "deepseek/deepseek-v4.1-flash-1214") {
      // The bundled deepseek-v4.1-flash base (date suffix stripped) is the
      // inheritance source here as well.
      assert.deepEqual(model.thinkingLevelMap, {
        off: "none", minimal: null, low: "low", medium: null, high: "high", xhigh: null, max: "max",
      });
    } else if (dto.thinkingLevelMap) {
      assert.deepEqual(model.thinkingLevelMap, dto.thinkingLevelMap);
    } else {
      assert.equal(model.thinkingLevelMap, undefined);
    }
    const levels = ["off", "minimal", "low", "medium", "high", "xhigh", "max"]
      .filter(level => !model.reasoning ? level === "off"
        : model.thinkingLevelMap?.[level] !== null &&
          (!["xhigh", "max"].includes(level) || model.thinkingLevelMap?.[level] !== undefined));
    assert.deepEqual(model.wsThinkingLevels, levels);
    assert.equal(model.compat, undefined);
    if (dto.cost) assert.deepEqual(model.cost, dto.cost);
    else assert.ok(!("cost" in model));
  }
  async function select(s, dto) {
    const selected = await host.rpc(s, "set_model", { provider, modelId: dto.id, modelMetadata: dto });
    injected(selected, dto);
    const info = await host.rpc(s, "get_state");
    assert.equal(selected.wsThinkingLevel, info.thinkingLevel);
    const { wsThinkingLevel, ...selectedModel } = selected;
    assert.deepEqual(info.model, selectedModel);
    assert.equal((await host.rpc(s, "get_session_stats")).contextUsage.contextWindow, dto.contextWindow);
  }
  open(managed, catalog.id, { modelMetadata: catalog, wsManagedCompaction: true });
  const initial = await state(managed, true, false);
  injected(initial.model, catalog);
  assert.equal(initial.steeringMode, "all");
  assert.deepEqual(await inventory(managed), bundled);
  await state(native, false, true);
  await refused(managed, "set_auto_compaction", { enabled: true }, /Unsupported RPC command/);
  await refused(managed, policy, { wsManagedCompaction: "false" }, /Invalid compaction policy/);
  await state(managed, true, false);
  checkDisk();

  // Two turns leave a complete earlier turn to summarize. The same reported
  // usage must cross Pi's threshold in the native sibling only.
  const high = "HIGH_USAGE " + "context ".repeat(32);
  await select(native, catalog);
  for (const s of [managed, native]) {
    const seed = checkUsage(await host.turn(s, "seed"), catalog, 100, fingerprint1);
    const stats = await host.rpc(s, "get_session_stats");
    assert.equal(stats.contextUsage.contextWindow, catalog.contextWindow);
    assert.equal(stats.cost, seed.cost.total);
    assert.deepEqual(stats.tokens, { input: 100, output: 8, cacheRead: 20, cacheWrite: 10, total: 138 });
  }
  const managedTurn = await host.turn(managed, high);
  const usage = checkUsage(managedTurn, catalog, 999000, fingerprint1);
  assert.ok(!managedTurn.some(e => ["compaction_start", "compaction_end"].includes(e.type)));
  assert.equal(requests.length, 3);
  console.log("PASS local OpenRouter SSE", catalog.id, initial.model.contextWindow, initial.model.maxTokens,
    "component cost", usage.cost, "managed auto-compactions 0");

  // Hold the HTTP response through the policy reply. A busy refusal must
  // precede completion and leave the old owner in charge until an idle retry.
  async function duringCompaction(s, reason, target) {
    expectSummary = true;
    const manual = reason === "manual";
    const id = manual ? host.command(s, "compact", { customInstructions: "HOLD_SUMMARY" }) : host.prompt(s, high);
    const events = [];
    for (;;) {
      const event = await host.next(s);
      events.push(event);
      assert.notEqual(event.type, "agent_settled", "Expected native compaction");
      if (event.type === "response") {
        assert.equal(event.id, id);
        assert.equal(event.command, "prompt");
      }
      if (event.type === "compaction_start") {
        assert.equal(event.reason, reason);
        break;
      }
    }
    await waitUntil("Pi submitted the summary", () => !!held);
    try {
      await refused(s, policy, { wsManagedCompaction: target }, /busy/);
    } finally {
      expectSummary = false;
      held();
      held = undefined;
    }
    events.push(...await host.collect(s, manual ? new Map([[id, "compact"]]) : new Map(), !manual));
    checkStamps(events, fingerprint1);
    const end = events.filter(e => e.type === "compaction_end");
    assert.equal(end.length, 1);
    assert.equal(end[0].reason, reason);
    assert.equal(end[0].aborted, false);
    assert.match(end[0].result.summary, /fixture summary/);
    assert.ok(end[0].result.usage);
    checkStamp(end[0], end[0].result, fingerprint1);
    if (!manual) checkUsage(events, catalog, 999000, fingerprint1);
    await state(s, !target, target);
  }
  await duringCompaction(native, "threshold", true);
  await duringCompaction(managed, "manual", false);
  await change(native, true, false);
  await host.rpc(native, "new_session");
  injected((await state(native, true, false)).model, catalog);
  checkUsage(await host.turn(native, "seed"), catalog, 100, fingerprint1);
  const switched = await host.turn(native, high);
  checkUsage(switched, catalog, 999000, fingerprint1);
  assert.ok(!switched.some(e => ["compaction_start", "compaction_end"].includes(e.type)));
  await change(native, false, true);
  fs.writeFileSync(settingsFile, "{");
  await refused(managed, policy, { wsManagedCompaction: false }, /reload Pi settings/);
  await state(managed, true, false);
  preferences.compaction.enabled = false;
  preferences.steeringMode = "one-at-a-time";
  save();
  await change(managed, false, false);
  await change(managed, true, false);
  preferences.compaction.enabled = true;
  save();
  await change(managed, false, true);
  await change(managed, true, false);
  await state(native, false, true);
  console.log("PASS same-home managed/manual and native/threshold compaction, busy refusal, disk reload and policy acknowledgements");

  // Fail after Pi has assigned the new model. A validation failure alone
  // would never exercise restoration of the agent and registered inventory.
  const second = { ...catalog, id: "fixture/second", contextWindow: 512000, maxTokens: 16384 };
  const sessionFile = initial.sessionFile;
  fs.renameSync(sessionFile, sessionFile + ".saved");
  fs.mkdirSync(sessionFile);
  try {
    await refused(managed, "set_model", { provider, modelId: second.id, modelMetadata: second },
      /EISDIR|EACCES|EPERM/);
  } finally {
    fs.rmdirSync(sessionFile);
    fs.renameSync(sessionFile + ".saved", sessionFile);
  }
  const restored = await state(managed, true, false);
  assert.deepEqual(restored.model, initial.model);
  assert.equal(restored.thinkingLevel, initial.thinkingLevel);
  checkUsage(await host.turn(managed, "restored"), catalog, 100, fingerprint1);

  // Every valid field is individually bounded. Exceeding the aggregate
  // envelope also violates the field allowlist or a field limit.
  const oversized = { ...second, extra: "x".repeat(4096) };
  const invalid = [
    null, [], { ...second, provider: "other" }, { ...second, source: "custom" },
    { ...second, contextWindow: 0 }, { ...second, contextWindow: 100000001 },
    { ...second, maxTokens: 1.5 }, { ...second, maxTokens: 100000001 },
    { ...second, reasoning: 1 }, { ...second, input: ["image"] }, { ...second, compat: {} },
    { ...second, cost: { input: 0 } }, { ...second, cost: { ...second.cost, output: -1 } },
    { ...second, cost: { ...second.cost, cacheRead: null } }, oversized,
    { ...neutral, contextWindow: 262144 }, { ...neutral, maxTokens: 235929 },
    { ...neutral, cost: catalog.cost }, { ...neutral, reasoning: false }, { ...neutral, input: ["text", "image"] },
    { ...neutral, id: "single" }, { ...neutral, id: "x/y/z" }, { ...neutral, id: "x/a b" },
    { ...neutral, id: "x/" + "é".repeat(255) + "a" },
    { ...second, thinkingLevelMap: null }, { ...second, thinkingLevelMap: { bogus: "high" } },
    { ...second, thinkingLevelMap: { high: "bogus" } }, { ...second, thinkingLevelMap: { high: "" } },
    { ...second, thinkingLevelMap: { high: 1 } },
    { ...neutral, thinkingLevelMap: { high: "high" } },
  ];
  for (const modelMetadata of invalid) {
    await refused(managed, "set_model", { provider, modelId: modelMetadata?.id ?? second.id, modelMetadata },
      /Invalid model metadata/);
  }
  await refused(managed, "set_model", { provider, modelId: second.id, modelMetadata: catalog }, /Invalid model metadata/);
  assert.deepEqual((await state(managed, true, false)).model, initial.model);
  for (const control of [{ modelMetadata: oversized }, { modelMetadata: catalog }, { wsManagedCompaction: 1 }]) {
    const bad = { ...managed, id: "bad" };
    open(bad, second.id, control);
    host.command(bad, "get_state");
    assert.equal((await host.next(bad, "stderr")).line, "Pi RPC session failed");
    assert.equal((await host.next(bad, "exit")).code, 1);
  }
  await select(managed, { ...neutral, id: "x/" + "é".repeat(255) });
  await select(managed, second);
  await select(managed, { ...second, source: "stale" });
  // An explicit DTO map reaches the registered model verbatim; a missing
  // map on a version variant inherits the bundled base model's map.
  const mapped = {
    ...catalog, id: "fixture/mapped",
    thinkingLevelMap: { minimal: "minimal", low: "low", medium: "medium", high: "high", xhigh: "xhigh" },
  };
  await select(managed, mapped);
  assert.deepEqual((await host.rpc(managed, "get_available_thinking_levels")).levels,
    ["off", "minimal", "low", "medium", "high", "xhigh"]);
  assert.equal((await host.rpc(managed, "set_thinking_level", { level: "xhigh" })).thinkingLevel, "xhigh");
  assert.equal((await host.rpc(managed, "set_thinking_level", { level: "max" })).thinkingLevel, "xhigh",
    "set_thinking_level must report the session's clamped level");
  await select(managed, { ...catalog, id: "meta/muse-ember-1.1" });
  assert.deepEqual((await host.rpc(managed, "get_available_thinking_levels")).levels,
    ["minimal", "low", "medium", "high", "xhigh", "max"]);
  assert.equal((await host.rpc(managed, "set_thinking_level", { level: "max" })).thinkingLevel, "max");
  assert.equal((await host.rpc(managed, "set_thinking_level", { level: "off" })).thinkingLevel, "minimal",
    "off is null-mapped by the bundled base, so the session clamps upward");
  await select(managed, { ...second, id: "fixture/plain", reasoning: false });
  assert.deepEqual((await host.rpc(managed, "get_available_thinking_levels")).levels, ["off"]);
  // The versioned sibling of a bundled reasoning base inherits nothing
  // when the DTO is non-reasoning, even with an explicit map.
  await select(managed, {
    ...catalog, id: "meta/muse-ember-1.1", reasoning: false,
    thinkingLevelMap: { minimal: "minimal", low: "low", medium: "medium", high: "high", xhigh: "xhigh" },
  });
  assert.deepEqual((await host.rpc(managed, "get_available_thinking_levels")).levels, ["off"]);
  // Provisional entries carry no reasoning flag and inherit nothing either.
  await select(managed, {
    provider, id: "meta/muse-ember-1.1", source: "provisional", contextWindow: 128000, maxTokens: 8192,
  });
  assert.deepEqual((await host.rpc(managed, "get_available_thinking_levels")).levels, ["off"]);
  await select(managed, { ...second, source: "stale" });
  await host.rpc(managed, "new_session");
  const successor = await state(managed, true, false);
  assert.notEqual(successor.sessionId, initial.sessionId);
  assert.equal(successor.steeringMode, preferences.steeringMode);
  injected(successor.model, { ...second, source: "stale" });
  assert.deepEqual(await inventory(managed), bundled);
  const selected = await host.rpc(managed, "set_model", {
    provider, modelId: kimi, modelMetadata: { ...second, id: kimi },
  });
  const { wsThinkingLevel: selectedLevel, ...selectedModel } = selected;
  assert.equal(selectedLevel, (await state(managed, true, false)).thinkingLevel);
  assert.deepEqual(selectedModel, original);
  assert.deepEqual((await state(managed, true, false)).model, original);
  const kimiUsage = checkUsage(await host.turn(managed, "original"), original, 100, fingerprint1);
  assert.equal(requests.at(-1), kimi);
  await select(managed, neutral);
  await select(managed, { provider, id: "fixture/unpriced", source: "catalog", contextWindow: 100000000 });
  const fallback = await host.rpc(managed, "set_model", { provider, modelId: neutral.id });
  injected(fallback, neutral);
  assert.deepEqual(await inventory(managed), bundled);
  await host.close(managed);
  console.log("PASS metadata bounds, failed selection rollback, original transport, inventory, stale selection and managed successor");

  // Start with no metadata at all, then recover on the same literal ID.
  open(managed, neutral.id, { wsManagedCompaction: true });
  injected((await state(managed, true, false)).model, neutral);
  checkUsage(await host.turn(managed, "unpriced"), neutral, 100, fingerprint1);
  const stats = await host.rpc(managed, "get_session_stats");
  assert.equal(stats.contextUsage.contextWindow, neutral.contextWindow);
  assert.ok(!("cost" in stats));
  const recovered = { ...catalog, id: neutral.id };
  await select(managed, recovered);
  checkUsage(await host.turn(managed, "recovered"), recovered, 100, fingerprint1);
  const history = (await host.rpc(managed, "get_messages")).messages.filter(m => m.role === "assistant");
  assert.equal(history.length, 2);
  assert.ok(!("cost" in history[0].usage));
  assert.ok(history[1].usage.cost.total > 0);
  const mixedStats = await host.rpc(managed, "get_session_stats");
  assert.ok(!("cost" in mixedStats));
  assert.deepEqual(await inventory(managed), bundled);
  assert.deepEqual(await inventory(native), bundled);
  await host.close(managed);

  // Reopen the actual SDK transcript under recovered rates. The zero placeholder
  // and the later estimate have no durable proof of which rates Pi applied.
  const assistants = async () => (await host.rpc(managed, "get_messages")).messages.filter(m => m.role === "assistant");
  const resume = file => open(managed, recovered.id, { modelMetadata: recovered, wsManagedCompaction: true }, file);
  const raw = fs.readFileSync(stats.sessionFile, "utf8");
  const entries = raw.trim().split("\n").map(line => JSON.parse(line));
  const stored = entries.filter(e => e.message?.role === "assistant");
  assert.equal(stored[0].message.usage.cost.total, 0);
  assert.deepEqual(stored[1].message.usage.cost, history[1].usage.cost);
  resume(stats.sessionFile);
  const reopened = await host.rpc(managed, "get_session_stats");
  assert.equal(reopened.sessionId, stats.sessionId);
  assert.equal(reopened.contextUsage.contextWindow, recovered.contextWindow);
  assert.equal(reopened.tokens.total, mixedStats.tokens.total);
  assert.ok(!("cost" in reopened));
  assert.deepEqual((await assistants()).map(m => m.usage.cost), [undefined, undefined]);
  assert.equal(fs.readFileSync(stats.sessionFile, "utf8"), raw);
  const fresh = checkUsage(await host.turn(managed, "priced after resume"), recovered, 100, fingerprint1);
  await select(managed, neutral);
  assert.deepEqual((await assistants()).map(m => m.usage.cost), [undefined, undefined, fresh.cost]);
  await select(managed, recovered);
  assert.ok(!("cost" in await host.rpc(managed, "get_session_stats")));
  await host.rpc(managed, "new_session");
  const clean = checkUsage(await host.turn(managed, "clean successor"), recovered, 100, fingerprint1);
  assert.equal((await host.rpc(managed, "get_session_stats")).cost, clean.cost.total);
  assert.deepEqual((await assistants()).map(m => m.usage.cost), [clean.cost]);
  await host.close(managed);

  // Reproduce a pre-fix clone using the real bundled Kimi component prices.
  // Reuse the SDK's entry shape and vary only the stored usage and attribution.
  const legacy = { ...history[1], model: catalog.id, usage: kimiUsage };
  const billed = { total: 0.00001126, totalFromProvider: true };
  const reported = { ...legacy, usage: { ...kimiUsage, cost: { ...kimiUsage.cost, ...billed } } };
  const bundledMessage = { ...legacy, model: kimi };
  const unrelated = { ...history[1], provider: "other" };
  async function fixture(messages, extra) {
    const file = join(managed.sessionDir, randomUUID() + ".jsonl");
    const timestamp = new Date().toISOString();
    const rows = messages.map((message, i) => ({
      type: "message", id: String(i + 1), parentId: i ? String(i) : null, timestamp, message,
    }));
    if (extra) rows.push({ id: "extra", parentId: rows.at(-1).id, timestamp, ...extra });
    const header = { ...entries[0], id: randomUUID() };
    fs.writeFileSync(file, [header, ...rows].map(row => JSON.stringify(row) + "\n").join(""));
    resume(file);
    const stats = await host.rpc(managed, "get_session_stats");
    assert.equal(stats.assistantMessages, messages.length);
    const costs = (await assistants()).map(m => m.usage.cost);
    await host.close(managed);
    return { stats, costs };
  }
  const clone = await fixture([legacy, reported, bundledMessage, unrelated]);
  assert.ok(!("cost" in clone.stats));
  assert.deepEqual(clone.costs, [undefined, billed, kimiUsage.cost, unrelated.usage.cost]);
  const summary = { type: "compaction", summary: "earlier turn", firstKeptEntryId: "2", tokensBefore: 138 };
  const compacted = await fixture([legacy, bundledMessage], summary);
  assert.deepEqual(compacted.costs, [kimiUsage.cost]);
  assert.ok(!("cost" in compacted.stats));
  const warmed = await fixture([bundledMessage], {
    type: "usage", kind: "cache_warm", provider, model: catalog.id, usage: kimiUsage,
  });
  assert.ok(!("cost" in warmed.stats));
  const summaryUsage = { ...summary, usage: kimiUsage };
  const ambiguous = await fixture([reported, bundledMessage], summaryUsage);
  assert.ok(!("cost" in ambiguous.stats));
  const cleanSummary = await fixture([unrelated, bundledMessage], summaryUsage);
  assert.equal(cleanSummary.stats.cost, unrelated.usage.cost.total + kimiUsage.cost.total + kimiUsage.cost.total);
  const trusted = await fixture([reported, bundledMessage, unrelated]);
  assert.deepEqual(trusted.costs, [billed, kimiUsage.cost, unrelated.usage.cost]);
  assert.equal(trusted.stats.cost, billed.total + kimiUsage.cost.total + unrelated.usage.cost.total);
  console.log("PASS cold resume, unknown and legacy costs, pre-compaction stats, billed totals and clean successor");

  // A provider total survives provisional/unknown rates; estimated totals and
  // fallback components remain unverified, explicit zero is retained, and
  // bridge stamps never enter raw session storage.
  open(managed, neutral.id, { wsManagedCompaction: true });
  injected((await state(managed, true, false)).model, neutral);
  const provisionalAssistant = (events, label) => {
    checkStamps(events, fingerprint1);
    const end = events.find(e => e.type === "message_end" && e.message.role === "assistant");
    assert.ok(end, "Missing assistant message_end for " + label);
    assert.equal(end.message.responseId, "chatcmpl-test");
    assert.ok(Number.isSafeInteger(end.message.timestamp));
    return end.message;
  };
  const billedProvisional = provisionalAssistant(await host.turn(managed, "PROVIDER_BILLED"), "billed");
  assert.deepEqual(billedProvisional.usage.cost, { total: 0.00001126, totalFromProvider: true });
  const zeroProvisional = provisionalAssistant(await host.turn(managed, "PROVIDER_ZERO"), "zero");
  assert.deepEqual(zeroProvisional.usage.cost, { total: 0, totalFromProvider: true });
  const estimateProvisional = provisionalAssistant(await host.turn(managed, "PROVIDER_ESTIMATE"), "estimate");
  assert.ok(!("cost" in JSON.parse(JSON.stringify(estimateProvisional.usage))));
  const provisionalStats = await host.rpc(managed, "get_session_stats");
  assert.ok(!("cost" in provisionalStats));
  const provisionalHistory = (await host.rpc(managed, "get_messages")).messages.filter(m => m.role === "assistant");
  assert.deepEqual(provisionalHistory.map(m => m.usage.cost), [
    { total: 0.00001126, totalFromProvider: true },
    { total: 0, totalFromProvider: true },
    undefined,
  ]);
  const rawProvisional = fs.readFileSync(provisionalStats.sessionFile, "utf8");
  assert.ok(!rawProvisional.includes("wsUsageID") && !rawProvisional.includes("wsObservedAt"));
  await host.close(managed);
  console.log("PASS provisional provider totals, explicit zero, unverified estimate filtering and raw storage");
  await host.close(native);

  // Credential-at-consumption identity: rotate the same slot's auth.json
  // between turns, keep event stamps stable, attribute the OAuth access
  // token the SDK resolves (auth.apiKey), and exclude environment-only
  // credentials from OpenRouter attribution. Loopback fixture only: the
  // listener asserts the bearer key, so no outbound call is made.
  fs.writeFileSync(join(agentDir, "auth.json"), JSON.stringify({ openrouter: { type: "api_key", key } }));
  expectedKey = key;
  open(managed, catalog.id, { modelMetadata: catalog, wsManagedCompaction: true });
  const identityBefore = await host.turn(managed, "identity-stored");
  checkUsage(identityBefore, catalog, 100, fingerprint1);
  const identityAssistant = identityBefore.find(e => e.type === "message_end" && e.message?.role === "assistant");
  assert.ok(identityAssistant?.wsOpenRouterFingerprint === fingerprint1);
  const rotatedKey = randomUUID() + "-rotated";
  secrets.push(rotatedKey);
  fs.writeFileSync(join(agentDir, "auth.json"), JSON.stringify({ openrouter: { type: "api_key", key: rotatedKey } }));
  expectedKey = rotatedKey;
  const identityRotated = await host.turn(managed, "identity-rotated");
  checkUsage(identityRotated, catalog, 100, fingerprintOf(rotatedKey));
  assert.equal(identityAssistant.wsOpenRouterFingerprint, fingerprint1);
  const oauthToken = randomUUID() + "-oauth";
  secrets.push(oauthToken);
  fs.writeFileSync(join(agentDir, "auth.json"), JSON.stringify({ openrouter: {
    type: "oauth", access: oauthToken, refresh: "", expires: Date.now() + 3_600_000,
  } }));
  expectedKey = oauthToken;
  const identityOAuth = await host.turn(managed, "identity-oauth");
  checkUsage(identityOAuth, catalog, 100, fingerprintOf(oauthToken));
  const oauthAssistant = identityOAuth.find(e => e.type === "message_end" && e.message?.role === "assistant");
  assert.ok(oauthAssistant?.wsOpenRouterFingerprint === fingerprintOf(oauthToken));
  assert.ok(!JSON.stringify(identityOAuth).includes(oauthToken), "OAuth token leaked into identity events");
  const identityStats = await host.rpc(managed, "get_session_stats");
  const rawIdentity = fs.readFileSync(identityStats.sessionFile, "utf8");
  for (const [label, field] of [
    ["wsUsageID", "wsUsageID"], ["wsObservedAt", "wsObservedAt"], ["wsOpenRouterFingerprint", "wsOpenRouterFingerprint"],
    ["initial api key", key], ["rotated api key", rotatedKey], ["oauth token", oauthToken],
  ]) {
    assert.ok(!rawIdentity.includes(field), "raw session storage retained " + label);
  }
  await host.close(managed);
  await host.stop();

  const envAgentDir = join(dir, "openrouter-env");
  fs.mkdirSync(envAgentDir);
  fs.writeFileSync(join(envAgentDir, "models.json"), modelsJSON);
  fs.writeFileSync(join(envAgentDir, "settings.json"), JSON.stringify(preferences));
  const envKey = randomUUID() + "-env";
  secrets.push(envKey);
  expectedKey = envKey;
  const envHost = start("--mux", [], {
    PI_CODING_AGENT_DIR: envAgentDir, OPENROUTER_API_KEY: envKey, HTTPS_PROXY: baseUrl, HTTP_PROXY: baseUrl,
  });
  const envSlot = { ...managed, agentDir: envAgentDir };
  envHost.send(envSlot, "open", openLine({ ...envSlot, modelId: catalog.id }, ["-nbt"], false,
    { modelMetadata: catalog, wsManagedCompaction: true }));
  await envHost.rpc(envSlot, "get_state");
  checkUsage(await envHost.turn(envSlot, "identity-env"), catalog, 100, undefined);
  await envHost.close(envSlot);
  await envHost.stop();
  fs.writeFileSync(join(agentDir, "auth.json"), JSON.stringify({ openrouter: { type: "api_key", key } }));
  expectedKey = key;
  checkDisk();
  console.log("PASS credential-at-consumption fingerprint rotation, stable stamps, OAuth fingerprint attribution and environment exclusion");
  console.log("PASS cold provisional ID, absent unknown costs and same-ID catalog recovery");

  // Terminal structured HTTP status over real bundled HTTP: Google reaches
  // the stamp through the adapter splice, OpenRouter through the fetch
  // wrapper. Every provider error raises a status-only provider_response
  // info notice (never a body, never fallback authority: only the exact
  // message_end wsHttpStatus stamp authorizes fallback), the native
  // message never carries the stamp, and a checkpoint restore plus a
  // changed effort lets the SAME prompt succeed with no leaked error.
  fs.writeFileSync(join(agentDir, "auth.json"), JSON.stringify({
    openrouter: { type: "api_key", key }, google: { type: "api_key", key: googleKey },
  }));
  const statusHost = start("--mux", [], {
    PI_CODING_AGENT_DIR: agentDir, HTTPS_PROXY: baseUrl, HTTP_PROXY: baseUrl,
  });
  const googleSlot = { ...native, id: "google-fixture", provider: "google", tag: "google", modelId: "fixture-google" };
  statusHost.send(googleSlot, "open", openLine(googleSlot, ["-nbt"]));
  const googleState = await statusHost.rpc(googleSlot, "get_state");
  assert.equal(googleState.model.baseUrl, baseUrl);
  assert.deepEqual(googleState.model.wsThinkingLevels, ["off", "minimal", "low", "medium", "high"]);
  // get_state, set_model and inventory projections carry the same
  // sanitized endpoint that message_end stamps as wsBaseUrl below.
  const googleInventory = (await statusHost.rpc(googleSlot, "get_available_models")).models
    .find(m => m.provider === "google" && m.id === "fixture-google");
  assert.equal(googleInventory.baseUrl, baseUrl);
  assert.equal(googleInventory.baseUrl, googleState.model.baseUrl);
  const reselected = await statusHost.rpc(googleSlot, "set_model", { provider: "google", modelId: "fixture-google" });
  assert.equal(reselected.baseUrl, baseUrl);
  assert.equal(reselected.baseUrl, googleState.model.baseUrl);
  const notices = events => events.filter(e => e.type === "extension_ui_request");
  function providerNotices(events) {
    return events.filter(e => e.type === "extension_ui_request" && e.method === "notify" &&
      String(e.message).includes("\"provider_response\""))
      .map(e => ({ type: e.notifyType, payload: JSON.parse(e.message) }));
  }
  function failedEnd(events) {
    const end = events.find(e => e.type === "message_end" && e.message?.role === "assistant");
    assert.ok(end, "missing terminal message_end");
    assert.equal(end.message.stopReason, "error", end.message.errorMessage);
    assert.ok(!("wsHttpStatus" in end.message) && !("wsBaseUrl" in end.message), "stamp leaked into native message");
    return end;
  }
  const baseline = await statusHost.rpc(googleSlot, "get_messages");
  const failedTurn = await statusHost.turn(googleSlot, "GOOGLE_EFFORT400");
  const failedEndEvent = failedEnd(failedTurn);
  assert.equal(failedEndEvent.wsHttpStatus, 400);
  assert.equal(failedEndEvent.wsBaseUrl, baseUrl);
  assert.match(failedEndEvent.message.errorMessage, /thinking_config/);
  assert.match(failedEndEvent.message.errorMessage, /unsupported/);
  assert.ok(JSON.stringify(googleRequests.at(-1)).includes("thinkingConfig"), "fixture sent a thinking config");
  const firstThinking = googleRequests.at(-1).generationConfig?.thinkingConfig ??
    googleRequests.at(-1).thinkingConfig ?? {};
  assert.ok((typeof firstThinking.thinkingBudget === "number" && firstThinking.thinkingBudget !== 0) ||
    firstThinking.thinkingLevel, "first request must carry the rejected effort");
  assert.deepEqual(providerNotices(failedTurn), [{
    type: "info",
    payload: { ws_pi_event: "provider_response", status: 400, provider: "google", model: "fixture-google" },
  }], "400 must raise a status-only provider_response info notice");
  for (const notice of notices(failedTurn)) {
    assert.ok(!String(notice.message).includes("GOOGLE_BODY_SECRET"), "provider body relayed in a notice");
  }
  const checkpoint = failedTurn.find(e => e.type === "response" && e.command === "prompt")?.data?.wsCheckpoint;
  assert.ok(checkpoint, "failed prompt must provide a checkpoint");
  assert.deepEqual(await statusHost.rpc(googleSlot, "ws_restore_checkpoint", { checkpoint }), { restored: true });
  assert.deepEqual(await statusHost.rpc(googleSlot, "get_messages"), baseline);
  // Retry the SAME prompt at a changed effort: the fixture rejects the
  // marker only while a thinking effort is sent, so acceptance proves
  // the restored session re-sent the original prompt at the new level.
  assert.deepEqual(await statusHost.rpc(googleSlot, "set_thinking_level", { level: "off" }),
    { thinkingLevel: "off" });
  const retryTurn = await statusHost.turn(googleSlot, "GOOGLE_EFFORT400");
  const retryEnd = retryTurn.find(e => e.type === "message_end" && e.message?.role === "assistant");
  assert.equal(retryEnd.message.stopReason, "stop", retryEnd.message.errorMessage);
  assert.ok(!("wsHttpStatus" in retryEnd));
  assert.equal(retryEnd.wsBaseUrl, baseUrl);
  assert.equal(retryEnd.wsBaseUrl, googleState.model.baseUrl);
  assert.ok(retryTurn.some(e => e.message?.content?.some?.(b => b.text === "google-ok")) ||
    JSON.stringify(retryTurn).includes("google-ok"));
  const retryRequest = googleRequests.at(-1);
  assert.ok(JSON.stringify(retryRequest).includes("GOOGLE_EFFORT400"),
    "retry must resend the same prompt, not a different one");
  const retryThinking = retryRequest.generationConfig?.thinkingConfig ?? retryRequest.thinkingConfig ?? {};
  assert.ok(!retryThinking.thinkingBudget &&
    (!retryThinking.thinkingLevel || retryThinking.thinkingLevel === "OFF"),
    "retry must carry the changed effort (off)");
  assert.ok(!JSON.stringify(retryRequest).includes("GOOGLE_BODY_SECRET"),
    "retried request carried the failed turn");
  const afterRetry = await statusHost.rpc(googleSlot, "get_messages");
  const retryAssistants = afterRetry.messages.filter(m => m.role === "assistant");
  assert.equal(retryAssistants.length, 1, "only the successful retry may remain in session");
  assert.equal(retryAssistants[0].stopReason, "stop", retryAssistants[0].errorMessage);
  assert.equal(afterRetry.messages.filter(m => m.role === "user" &&
    JSON.stringify(m.content).includes("GOOGLE_EFFORT400")).length, 1);
  assert.ok(!JSON.stringify(afterRetry).includes("GOOGLE_BODY_SECRET"),
    "failed provider body leaked into the session");
  assert.ok(!JSON.stringify(afterRetry).includes("thinking_config"),
    "failed error message leaked into the session");
  const authTurn = await statusHost.turn(googleSlot, "GOOGLE_AUTH401");
  assert.equal(failedEnd(authTurn).wsHttpStatus, 401);
  assert.deepEqual(providerNotices(authTurn), [{
    type: "info",
    payload: { ws_pi_event: "provider_response", status: 401, provider: "google", model: "fixture-google" },
  }], "401 must raise a status-only provider_response info notice");
  for (const notice of notices(authTurn)) {
    assert.ok(!String(notice.message).includes("GOOGLE_BODY_SECRET"), "401 body relayed in a notice");
  }
  const networkTurn = await statusHost.turn(googleSlot, "GOOGLE_NETWORK");
  const networkEnd = failedEnd(networkTurn);
  assert.ok(!("wsHttpStatus" in networkEnd), "missing status must fail closed without a stamp");
  assert.equal(networkEnd.wsBaseUrl, baseUrl);
  assert.deepEqual(providerNotices(networkTurn), [], "a response-less failure raises no provider notice");
  await statusHost.close(googleSlot);

  // Non-Google (OpenAI completions through OpenRouter) accounts a 400
  // before the adapter throws, with the same top-level-only stamp.
  statusHost.send(managed, "open", openLine({ ...managed, modelId: catalog.id }, ["-nbt"], false,
    { modelMetadata: catalog, wsManagedCompaction: true }));
  await statusHost.rpc(managed, "get_state");
  const effortTurn = await statusHost.turn(managed, "EFFORT400");
  const effortEnd = failedEnd(effortTurn);
  assert.equal(effortEnd.wsHttpStatus, 400);
  assert.equal(effortEnd.wsBaseUrl, baseUrl);
  const effortState = await statusHost.rpc(managed, "get_state");
  assert.equal(effortState.model.baseUrl, baseUrl);
  assert.equal(effortState.model.baseUrl, effortEnd.wsBaseUrl);
  assert.match(effortEnd.message.errorMessage, /reasoning\.effort/);
  assert.deepEqual(providerNotices(effortTurn), [{
    type: "info",
    payload: { ws_pi_event: "provider_response", status: 400, provider: "openrouter", model: catalog.id },
  }], "OpenRouter 400 must raise a status-only provider_response info notice");
  for (const notice of notices(effortTurn)) {
    assert.ok(!String(notice.message).includes("EFFORT_BODY_SECRET"), "provider body relayed in a notice");
  }
  await statusHost.close(managed);
  await statusHost.stop();
  console.log("PASS terminal HTTP status stamps (Google splice and non-Google fetch), " +
    "no body relay, checkpoint restore and clean retry");
}

// Run with the audited bundle on both Node and Electron through verify.mjs.
export async function verifyFallback({ dir, slots, listen, start, openLine, secrets }) {
  const agentDir = join(dir, "fallback");
  fs.mkdirSync(agentDir);
  const fallback = randomUUID(), native = randomUUID();
  secrets.push(fallback, native);
  let expected = fallback, diagnostic = false, hits = 0;
  const baseUrl = await listen((req, res, body) => {
    assert.equal(req.headers.authorization, "Bearer " + expected);
    hits++;
    if (diagnostic) {
      res.writeHead(400, { "content-type": "application/json" });
      res.end(JSON.stringify({ error: { message: "rejected " + fallback } }));
    } else completion(res, kimi, 10, "ok", 0.01);
  });
  fs.writeFileSync(join(agentDir, "models.json"), JSON.stringify({ providers: { openrouter: { baseUrl } } }));
  fs.writeFileSync(join(agentDir, "settings.json"), JSON.stringify({
    cacheWarming: "off", retry: { enabled: false, provider: { maxRetries: 0 } },
  }));
  const authPath = join(agentDir, "auth.json");
  for (const mode of ["missing", "empty", "literal", "env", "reference", "command"]) {
    if (mode !== "missing") fs.writeFileSync(authPath, mode === "empty" || mode === "env" ? "{}" :
      JSON.stringify({ openrouter: { type: "api_key", key:
        mode === "reference" ? "$WS_FALLBACK_NATIVE" :
        mode === "command" ? '!node -e "process.stdout.write(process.env.WS_FALLBACK_NATIVE)"' : native } }));
    const before = fs.existsSync(authPath) ? fs.readFileSync(authPath, "utf8") : undefined;
    expected = ["literal", "env", "reference", "command"].includes(mode) ? native : fallback;
    const slot = { ...slots[0], provider: "openrouter", modelId: kimi, agentDir };
    const host = start("--mux", [], {
      PI_CODING_AGENT_DIR: agentDir, OPENROUTER_API_KEY: mode === "env" ? native : "",
      WS_FALLBACK_NATIVE: native, HTTPS_PROXY: baseUrl, HTTP_PROXY: baseUrl,
    });
    host.send(slot, "open", openLine(slot, ["-nbt"], false, { openRouterFallbackKey: fallback }));
    await host.rpc(slot, "get_state");
    for (const invalid of [null, false, 17, {}, "", "   "]) {
      const bad = { id: "invalid-fallback" };
      host.send(bad, "open", openLine(slot, ["-nbt"], false, { openRouterFallbackKey: invalid }));
      assert.equal((await host.next(bad, "stderr")).line, "Pi RPC session failed");
      assert.equal((await host.next(bad, "exit")).code, 1);
    }
    const inventory = await host.rpc(slot, "get_available_models");
    assert.ok(inventory.models.some(m => m.provider === "openrouter" && m.id === kimi));
    // Native/env behavior keeps its existing attribution contract.
    const fingerprint = mode === "env" ? undefined : fingerprintOf(expected);
    const turn = await host.turn(slot, "fallback");
    checkStamps(turn, fingerprint);
    assert.equal(turn.find(e => e.type === "message_end" && e.message.role === "assistant").message.stopReason, "stop");
    await host.rpc(slot, "new_session");
    checkStamps(await host.turn(slot, "recreated"), fingerprint);
    diagnostic = true;
    const failed = await host.turn(slot, "diagnostic");
    assert.ok(JSON.stringify(failed).includes("[REDACTED]"), "provider diagnostic was not redacted");
    diagnostic = false;
    const { sessionFile } = await host.rpc(slot, "get_state");
    await host.close(slot);
    await host.stop();
    assert.ok(!fs.readFileSync(sessionFile, "utf8").includes(fallback), "fallback leaked into native diagnostic history");
    assert.equal(fs.existsSync(authPath) ? fs.readFileSync(authPath, "utf8") : undefined, before,
      "fallback must not create or mutate auth.json");
  }
  assert.ok(hits >= 18);
  console.log("PASS memory-only fallback, native/env/command precedence, recreation, fingerprints and diagnostic redaction");
}
