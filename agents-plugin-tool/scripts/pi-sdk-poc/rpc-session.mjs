import { existsSync } from "node:fs";
import { isAbsolute, resolve } from "node:path";
import {
  createAgentSessionFromServices, createAgentSessionRuntime, createAgentSessionServices,
  SessionManager, SettingsManager,
} from "@earendil-works/pi-coding-agent";
import { parseArgs } from "./node_modules/@earendil-works/pi-coding-agent/dist/cli/args.js";
import { buildSessionOptions } from "./node_modules/@earendil-works/pi-coding-agent/dist/main.js";
import { applyHttpProxySettings, configureHttpDispatcher } from "./node_modules/@earendil-works/pi-coding-agent/dist/core/http-dispatcher.js";
import { resolveModelScope } from "./node_modules/@earendil-works/pi-coding-agent/dist/core/model-resolver.js";
import { runRpcMode } from "./node_modules/@earendil-works/pi-coding-agent/dist/modes/rpc/rpc-mode.js";
import { createBridge, observeProviderErrors } from "./pirpc_bridge.mjs";
import login from "./pi_login_bridge.mjs";

export class SessionNotFound extends Error {}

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

function validate({ type, cwd, agentDir, args, mcp }, shared) {
  if (type !== "open" || !isAbsolute(cwd) || !isAbsolute(agentDir) ||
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

async function createRuntime(cwd, agentDir, parsed, extensions, probeSignal) {
  const settings = () => SettingsManager.create(cwd, agentDir, { projectTrusted: parsed.projectTrustOverride });
  const initialSettings = settings();
  configureSlotHttp(initialSettings);
  const dir = parsed.sessionDir ?? initialSettings.getSessionDir();
  const sessionManager = await history(parsed, cwd, dir ? resolve(cwd, dir) : undefined);
  async function create(target) {
    const settingsManager = target.sessionManager === sessionManager ? initialSettings : settings();
    const services = await createAgentSessionServices({
      cwd, agentDir, settingsManager,
      resourceLoaderOptions: {
        probeSignal,
        noExtensions: parsed.noExtensions, noSkills: parsed.noSkills,
        noPromptTemplates: parsed.noPromptTemplates, noThemes: parsed.noThemes,
        noContextFiles: parsed.noContextFiles, appendSystemPrompt: parsed.appendSystemPrompt,
        extensionFactories: extensions,
      },
    });
    const { modelRuntime, resourceLoader, diagnostics } = services;
    if (resourceLoader.getExtensions().errors.length || diagnostics.some(d => d.type === "error")) {
      throw Error("Pi extension setup failed");
    }
    const patterns = settingsManager.getEnabledModels();
    const scope = patterns?.length ? await resolveModelScope(patterns, modelRuntime) : [];
    const resumed = target.sessionManager.buildSessionContext().messages.length > 0;
    const selection = buildSessionOptions(parsed, scope, resumed, modelRuntime, settingsManager);
    if (selection.diagnostics.some(d => d.type === "error")) throw Error("Invalid model");
    observeProviderErrors(modelRuntime);
    const created = await createAgentSessionFromServices({ ...target, services, ...selection.options });
    if (created.session.model && (parsed.thinking || selection.cliThinkingFromModel)) {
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
  const runtime = await createRuntime(cwd, agentDir, parsed, mcp ? createBridge(agentDir, mcp) : [], channel.probes.signal);
  await bindSession(runtime, channel);
}

export async function bindSession(runtime, channel) {
  // Child.close owns disposal even if RPC binding fails partway through open.
  channel.session = {
    abort: () => runtime.session.abort(),
    dispose: () => runtime.dispose(),
  };
  const handle = await runRpcMode(runtime, channel);
  channel.session.input = command => {
    const { type, id } = command;
    if (!commands.has(type)) {
      channel.send({ type: "response", id, success: false, error: "Unsupported RPC command" });
      return;
    }
    return handle(command);
  };
}

// Native login starts with an empty slot, before any model is available.
// Leave stdin, cancellation, dialogs and process shutdown to Pi's RPC mode.
export async function nativeLogin() {
  const parsed = parseArgs(["--mode", "rpc", "--no-session", "-ne", "-ns", "-np", "--no-themes", "-na", "-nc"]);
  const runtime = await createRuntime(process.cwd(), process.env.PI_CODING_AGENT_DIR, parsed, [login]);
  await runRpcMode(runtime);
}
