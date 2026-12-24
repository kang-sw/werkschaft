import { existsSync } from "node:fs";
import { isAbsolute, resolve, join } from "node:path";
import {
  createAgentSessionFromServices, createAgentSessionRuntime, createAgentSessionServices,
  SessionManager, SettingsManager, ModelRuntime,
} from "@earendil-works/pi-coding-agent";
import { AuthStorage } from "./node_modules/@earendil-works/pi-coding-agent/dist/core/auth-storage.js";
import { parseArgs } from "./node_modules/@earendil-works/pi-coding-agent/dist/cli/args.js";
import { buildSessionOptions } from "./node_modules/@earendil-works/pi-coding-agent/dist/main.js";
import { applyHttpProxySettings, configureHttpDispatcher } from "./node_modules/@earendil-works/pi-coding-agent/dist/core/http-dispatcher.js";
import { resolveModelScope } from "./node_modules/@earendil-works/pi-coding-agent/dist/core/model-resolver.js";
import { runRpcMode } from "./node_modules/@earendil-works/pi-coding-agent/dist/modes/rpc/rpc-mode.js";
import { getSupportedThinkingLevels } from "./node_modules/@earendil-works/pi-ai/dist/models.js";
import { createBridge, observeProviderErrors, sanitizeBaseUrl, stampProviderResponse } from "./pirpc_bridge.mjs";
import login from "./pi_login_bridge.mjs";
import { SessionModels, installOpenRouterIdentity, openRouterTarget, stampUsageEvent } from "./model-metadata.mjs";
import { CompactionPolicy } from "./compaction-policy.mjs";
import { SessionCheckpoint, RESTORE_COMMAND } from "./session-checkpoint.mjs";

export class SessionNotFound extends Error {}

// Private RPC projections only: the SDK level list for the exact registered
// or inventoried model object. Native session models stay untouched.
function withThinkingLevels(model) {
  if (!model || typeof model !== "object") return model;
  try {
    return { ...model, wsThinkingLevels: getSupportedThinkingLevels(model) };
  } catch {
    return model;
  }
}

// Projection endpoint identity uses the same sanitization as the
// message_end wsBaseUrl stamp. Unresolvable endpoints (credentials, query,
// fragment or templates) become absent instead of a merged guess. For
// github-copilot the effective endpoint is derived from the OAuth token
// only during request preparation, so the static catalog baseUrl would
// key caches against the wrong endpoint: leave it absent in projections
// (the actual request endpoint is still stamped via prepareRequest).
// Active selections for every other provider keep their sanitized
// endpoint when unambiguous.
function withBaseUrl(model) {
  if (!model || typeof model !== "object") return model;
  const copy = { ...model };
  const clean = model.provider === "github-copilot" ? undefined : sanitizeBaseUrl(model.baseUrl);
  if (clean === undefined) delete copy.baseUrl;
  else copy.baseUrl = clean;
  return copy;
}

async function history(parsed, cwd, sessionDir) {
  if (parsed.noSession) return SessionManager.inMemory(cwd);
  if (!parsed.session) return SessionManager.create(cwd, sessionDir);
  const id = parsed.session;
  // Never fall through to Pi's cross-project search or interactive fork.
  let path = /[\\/]|\.jsonl$/.test(id)
    ? resolve(cwd, id)
    : SessionManager.findById(cwd, id, sessionDir);
  if (!path) {
    const sessions = await SessionManager.list(cwd, sessionDir);
    path = sessions.find(s => s.id.startsWith(id))?.path;
  }
  if (!path || !existsSync(path)) throw new SessionNotFound();
  return SessionManager.open(path, sessionDir, cwd);
}

function validate({ type, cwd, agentDir, args, mcp, openRouterFallbackKey }, shared) {
  if ((openRouterFallbackKey !== undefined && (typeof openRouterFallbackKey !== "string" || !openRouterFallbackKey.trim())) ||
      type !== "open" || !isAbsolute(cwd) || !isAbsolute(agentDir) ||
      resolve(agentDir) !== resolve(process.env.PI_CODING_AGENT_DIR) ||
      !Array.isArray(args) || !args.every(arg => typeof arg === "string")) {
    throw Error("Invalid session");
  }
  const parsed = parseArgs(args);
  const expected = parsed.noSession ? [] : ["builtin:mcp", "builtin:ws-bridge"];
  if (parsed.mode !== "rpc" || !parsed.noExtensions || !parsed.noSkills || !parsed.noPromptTemplates ||
      !parsed.noThemes || !parsed.noContextFiles || parsed.projectTrustOverride !== false ||
      parsed.offline || parsed.apiKey || parsed.unknownFlags.size || parsed.messages.length ||
      parsed.diagnostics.some(item => item.type === "error") ||
      (parsed.extensions?.length ?? 0) !== expected.length ||
      expected.some((name, i) => name !== parsed.extensions[i]) ||
      (parsed.noSession ? shared || mcp || !parsed.noBuiltinTools : !mcp)) {
    throw Error("Invalid Pi options");
  }
  return parsed;
}

// A host has exactly one validated agentDir. Establish Pi's process-wide
// defaults once, before model discovery or login can start any requests.
let httpReady = false;
function configureSlotHttp(settings) {
  if (httpReady) return;
  applyHttpProxySettings(settings.getGlobalSettings().httpProxy);
  configureHttpDispatcher(settings.getHttpIdleTimeoutMs());
  httpReady = true;
}

// The pinned SDK routes ModelRegistry, prompt preflight and availability through
// this collection. Keep native resolution (including OAuth, $ENV and !command)
// first; the fallback never enters credential storage or the process environment.
export async function installOpenRouterFallback(runtime, key) {
  if (!key) return;
  const models = runtime.models;
  const getAuth = models.getAuth;
  const check = models.checkProviderAuth;
  models.getAuth = async function(target, overrides) {
    const native = await getAuth.call(this, target, overrides);
    const provider = typeof target === "string" ? target : target.provider;
    if (provider !== "openrouter" || native?.auth?.apiKey?.trim() || native?.auth?.headers ||
        overrides?.apiKey !== undefined) return native;
    return { source: "ws fallback", auth: { apiKey: key } };
  };
  models.checkProviderAuth = async function(provider, credential, signal) {
    const native = await check.call(this, provider, credential, signal);
    if (native || provider.id !== "openrouter") return native;
    signal?.throwIfAborted();
    return { type: "api_key", source: "ws fallback" };
  };
  // Sanitize provider failures before the agent stores assistant diagnostics
  // in native session history, as well as at the final IPC output boundary.
  const streamSimple = runtime.streamSimple;
  runtime.streamSimple = function(...args) {
    const stream = streamSimple.apply(this, args);
    const scrub = message => {
      if (typeof message?.errorMessage === "string") {
        message.errorMessage = message.errorMessage.split(key).join("[REDACTED]");
      }
      return message;
    };
    const iterate = stream[Symbol.asyncIterator].bind(stream);
    stream[Symbol.asyncIterator] = async function*() {
      for await (const event of { [Symbol.asyncIterator]: iterate }) {
        scrub(event.error); scrub(event.partial); scrub(event.message);
        yield event;
      }
    };
    const result = stream.result.bind(stream);
    let cleaned;
    stream.result = () => (cleaned ??= result().then(scrub));
    return stream;
  };
  // Refresh the synchronous snapshot before any model selection or preflight.
  await runtime.getAvailable();
}

async function createRuntime(cwd, agentDir, parsed, extensions, probeSignal, control) {
  const settings = () => SettingsManager.create(cwd, agentDir, { projectTrusted: parsed.projectTrustOverride });
  const initialSettings = settings();
  configureSlotHttp(initialSettings);
  const dir = parsed.sessionDir ?? initialSettings.getSessionDir();
  const sessionManager = await history(parsed, cwd, dir ? resolve(cwd, dir) : undefined);
  async function create(target) {
    const settingsManager = target.sessionManager === sessionManager ? initialSettings : settings();
    control?.policy.install(settingsManager);
    // Pi's default AuthStorage constructor creates auth.json even on reads.
    // A missing native store needs only an empty in-memory store; login runs
    // separately and existing native stores retain Pi's normal refresh/writes.
    const authPath = join(agentDir, "auth.json");
    const modelRuntimeOptions = control?.fallbackKey && !existsSync(authPath)
      ? { modelRuntime: await ModelRuntime.create({
          credentials: AuthStorage.inMemory(), modelsPath: join(agentDir, "models.json"),
        }) } : {};
    const services = await createAgentSessionServices({
      cwd, agentDir, settingsManager, ...modelRuntimeOptions,
      resourceLoaderOptions: {
        probeSignal,
        noExtensions: parsed.noExtensions, noSkills: parsed.noSkills,
        noPromptTemplates: parsed.noPromptTemplates, noThemes: parsed.noThemes,
        noContextFiles: parsed.noContextFiles, appendSystemPrompt: parsed.appendSystemPrompt,
        extensionFactories: extensions,
      },
    });
    const { modelRuntime, resourceLoader, diagnostics } = services;
    await installOpenRouterFallback(modelRuntime, control?.fallbackKey);
    if (resourceLoader.getExtensions().errors.length || diagnostics.some(d => d.type === "error")) {
      throw Error("Pi extension setup failed");
    }
    const models = control && new SessionModels(modelRuntime);
    if (models && parsed.session && target.sessionManager === sessionManager) {
      models.restoreUsage(sessionManager.getEntries());
    }
    const args = control?.selection ?? parsed;
    const id = openRouterTarget(args);
    models?.prepare(id, control.metadata);
    const patterns = settingsManager.getEnabledModels();
    const scope = patterns?.length ? await resolveModelScope(patterns, modelRuntime) : [];
    const resumed = target.sessionManager.buildSessionContext().messages.length > 0;
    const selection = buildSessionOptions(args, scope, resumed, modelRuntime, settingsManager);
    if (selection.diagnostics.some(d => d.type === "error")) throw Error("Invalid model");
    // Resolve from the registered inventory even if the SDK omits its
    // custom-id diagnostic. Never launch a fabricated OpenRouter clone.
    if (models && (id !== undefined || selection.options.model?.provider === "openrouter")) {
      const exact = modelRuntime.getModel("openrouter", id ?? selection.options.model.id);
      if (!exact || selection.diagnostics.some(d => d.message.includes("Using custom model id"))) {
        throw Error("Invalid OpenRouter selection");
      }
      selection.options.model = exact;
    }
    observeProviderErrors(modelRuntime);
    const created = await createAgentSessionFromServices({ ...target, services, ...selection.options });
    installOpenRouterIdentity(modelRuntime, created.session);
    if (control) {
      control.policy.apply(created.session);
      control.models = models;
      models.active = models.injected;
    }
    if (created.session.model && (args.thinking || selection.cliThinkingFromModel)) {
      created.session.setThinkingLevel(created.session.thinkingLevel);
    }
    return { ...created, services, diagnostics };
  }
  return createAgentSessionRuntime(create, { cwd, agentDir, sessionManager });
}

// Only expose commands used by the Go client. In particular, arbitrary CLI
// session switches and the out-of-band bash command bypass launch policy.
const commands = new Set([
  "prompt", "follow_up", "steer", "clear_queue", "abort", "new_session", "get_state",
  "get_available_models", "get_available_thinking_levels", "set_model", "set_thinking_level",
  "get_messages", "get_session_stats", "compact",
]);

export async function openSession(frame, channel, shared) {
  const parsed = validate(frame, shared);
  const { cwd, agentDir, mcp } = frame;
  const control = {
    fallbackKey: frame.openRouterFallbackKey,
    policy: new CompactionPolicy(frame.wsManagedCompaction), metadata: frame.modelMetadata, selection: parsed,
  };
  const runtime = await createRuntime(cwd, agentDir, parsed, mcp ? createBridge(agentDir, mcp) : [], channel.probes.signal, control);
  await bindSession(runtime, channel, control);
}

export async function bindSession(runtime, channel, control) {
  // Child.close owns disposal even if RPC binding fails partway through open.
  const checkpoint = new SessionCheckpoint(() => runtime.session);
  channel.session = {
    abort: () => runtime.session.abort(),
    dispose: () => runtime.dispose(),
  };
  const { handleInputLine, busy } = await runRpcMode(runtime, {
    dialogs: channel.dialogs, close: channel.close,
    send: event => {
      const observed = checkpoint.observe(stampProviderResponse(stampUsageEvent(event)));
      return channel.send(control ? control.models.filterUsage(observed) : observed);
    },
  });
  channel.session.input = async command => {
    const { type, id } = command;
    const envelope = { type: "response", id, command: type };
    try {
      if (type === "ws_compaction_policy") {
        const data = await control.policy.change(runtime.session, command.wsManagedCompaction, busy);
        return channel.send({ ...envelope, success: true, data });
      }
      if (type === RESTORE_COMMAND) {
        return channel.send(checkpoint.restore(command, busy));
      }
      if (type === "prompt") checkpoint.preparePrompt(command);
      else if (type === "steer" || type === "follow_up" || type === "new_session") checkpoint.noteInput();
      if (!commands.has(type)) {
        return channel.send({ type: "response", id, success: false, error: "Unsupported RPC command" });
      }
      if (type === "set_model") {
        return channel.send(await setModel(runtime.session, control, command, handleInputLine));
      }
      if (type === "new_session") {
        // Pi tears down the old session before calling our factory. Capture
        // the live selection, including defaults, restored models and effort.
        const { model, thinkingLevel } = runtime.session;
        if (model) {
          control.selection = { ...control.selection, provider: model.provider, model: model.id, thinking: thinkingLevel };
          control.metadata = control.models.active;
        }
      }
      const response = await handleInputLine(command);
      if (!response) return; // prompt acknowledges asynchronously
      const { models, policy } = control;
      if (response.success) {
        const { data } = response;
        if (type === "get_state") {
          data.wsManagedCompaction = policy.managed;
          data.model = withThinkingLevels(withBaseUrl(models.project(data.model)));
        } else if (type === "get_available_models") {
          data.models = models.inventory(data.models).map(m => withThinkingLevels(withBaseUrl(m)));
          try {
            const openRouterBaseUrl = sanitizeBaseUrl(models.runtime?.getProvider?.("openrouter")?.baseUrl);
            if (openRouterBaseUrl) data.wsOpenRouterBaseUrl = openRouterBaseUrl;
          } catch { /* Unresolved provider default stays absent. */ }
        } else if (type === "set_thinking_level") {
          response.data = { thinkingLevel: runtime.session.thinkingLevel };
        } else if (type === "get_session_stats" && models.unknownCost) {
          delete data.cost;
        }
      }
      channel.send(type === "get_messages" || type === "compact" ? models.filterUsage(response) : response);
    } catch (error) {
      const failure = { ...envelope, success: false, error: error.message };
      channel.send(type === "prompt" ? checkpoint.observe(failure) : failure);
    }
  };
}

async function setModel(session, control, command, handle) {
  const { models } = control;
  const previousInjection = models.injected;
  const { provider, modelId, modelMetadata } = command;
  const previous = session.model;
  const thinking = session.thinkingLevel;
  let committed = false;
  try {
    models.prepare(provider === "openrouter" ? modelId : undefined, modelMetadata);
    const response = await handle(command);
    if (!response.success) return response;
    response.data = withThinkingLevels(withBaseUrl(models.project(response.data)));
    if (response.data && typeof response.data === "object") {
      response.data.wsThinkingLevel = session.thinkingLevel;
    }
    models.active = response.data.wsMetadata;
    committed = true;
    return response;
  } finally {
    if (!committed) {
      // Pi checks auth before mutating the agent, but a transcript write
      // or extension can still fail after it has assigned the new model.
      if (session.model !== previous) {
        session.agent.state.model = previous;
        session.agent.state.thinkingLevel = thinking;
      }
      if (models.injected !== previousInjection) models.register(previousInjection);
    }
  }
}

// Native login starts with an empty slot, before any model is available.
// Leave stdin, cancellation, dialogs and process shutdown to Pi's RPC mode.
export async function nativeLogin() {
  const parsed = parseArgs(["--mode", "rpc", "--no-session", "-ne", "-ns", "-np", "--no-themes", "-na", "-nc"]);
  const runtime = await createRuntime(process.cwd(), process.env.PI_CODING_AGENT_DIR, parsed, [login]);
  await runRpcMode(runtime);
}
