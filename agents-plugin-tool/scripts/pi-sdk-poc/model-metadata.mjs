import { createHash, randomUUID } from "node:crypto";
import { AsyncLocalStorage } from "node:async_hooks";

const provider = "openrouter";
const fields = ["provider", "id", "source", "contextWindow", "maxTokens", "reasoning", "input", "cost", "thinkingLevelMap"];
const thinkingLevels = ["off", "minimal", "low", "medium", "high", "xhigh", "max"];
const validThinkingLevelMap = value => object(value) && Object.entries(value).every(([level, mapped]) =>
  thinkingLevels.includes(level) && (mapped === null || thinkingLevels.includes(mapped)));
// A version-stripped bundled base (meta/muse-ember-1.1 -> meta/muse-ember)
// contributes its thinkingLevelMap to the registered model only; the
// validated DTO echoed as wsMetadata never changes. Inheritance and any
// explicit map apply only to reasoning models: provisional entries carry
// no reasoning flag, and non-reasoning models get no map at all.
function inheritedThinkingLevelMap(originals, id) {
  let candidate = id;
  while (/-[0-9]+(?:\.[0-9]+)*$/.test(candidate)) {
    candidate = candidate.replace(/-[0-9]+(?:\.[0-9]+)*$/, "");
    const base = originals.find(m => m.id === candidate);
    if (base && object(base.thinkingLevelMap)) return { ...base.thinkingLevelMap };
  }
  return undefined;
}
const rates = ["input", "output", "cacheRead", "cacheWrite"];
const tokens = n => Number.isInteger(n) && n > 0 && n <= 100_000_000;
const validInput = input => Array.isArray(input) && input[0] === "text" &&
  (input.length === 1 || (input.length === 2 && input[1] === "image"));
const object = value => value !== null && typeof value === "object" && !Array.isArray(value);
const modelId = id => typeof id === "string" && id.isWellFormed() && Buffer.byteLength(id) <= 512 &&
  /^[^/\s\p{Cc}]+\/[^/\s\p{Cc}]+$/u.test(id);
const reportedCost = cost => cost?.totalFromProvider === true && Number.isFinite(cost.total) && cost.total >= 0
  ? { total: cost.total, totalFromProvider: true } : undefined;
const usageStamps = new WeakMap();
const openRouterFingerprints = new WeakMap();
const requestScopes = new AsyncLocalStorage();
const compactionScopes = new AsyncLocalStorage();
const fingerprintPattern = /^[0-9a-f]{64}$/;
const validFingerprint = value => typeof value === "string" && fingerprintPattern.test(value);

function openRouterFingerprint(key) {
  if (typeof key !== "string") return "";
  const trimmed = key.trim();
  return trimmed ? createHash("sha256").update(trimmed).digest("hex") : "";
}

function rememberFingerprint(value, fingerprint) {
  if (!object(value) || !validFingerprint(fingerprint)) return;
  openRouterFingerprints.set(value, fingerprint);
  if (object(value.usage)) openRouterFingerprints.set(value.usage, fingerprint);
}

// Capture the OpenRouter credential actually resolved by the SDK for each
// request. Two resolved shapes carry the consumed credential as
// auth.apiKey: "stored credential" (literal API key) and "OAuth" (the SDK
// has already resolved/refreshed the OAuth access token before getAuth
// returns it — this wrapper never rereads auth.json or refreshes anything).
// Provider metadata and current auth.json are never consulted at event
// serialization time, and ambient env-only credentials are not attributed.
// Only the non-reversible SHA-256 fingerprint leaves this module.
export function installOpenRouterIdentity(modelRuntime, session) {
  if (!modelRuntime || typeof modelRuntime.getAuth !== "function" || typeof modelRuntime.streamSimple !== "function") {
    throw Error("Unsupported SDK credential capture");
  }
  if (!modelRuntime.wsOpenRouterIdentity) {
    const getAuth = modelRuntime.getAuth;
    const streamSimple = modelRuntime.streamSimple;
    Object.defineProperty(modelRuntime, "wsOpenRouterIdentity", { value: true });
    modelRuntime.getAuth = async function(providerOrModel, overrides = {}) {
      const result = await getAuth.call(this, providerOrModel, overrides);
      const scope = requestScopes.getStore();
      if (scope && !scope.fingerprint && providerOrModel && typeof providerOrModel === "object" &&
          providerOrModel.provider === "openrouter" && overrides?.apiKey === undefined &&
          (result?.source === "stored credential" || result?.source === "OAuth" || result?.source === "ws fallback") &&
          typeof result.auth?.apiKey === "string") {
        scope.fingerprint = openRouterFingerprint(result.auth.apiKey);
      }
      return result;
    };
    modelRuntime.streamSimple = function(model, context, options) {
      const scope = { fingerprint: "", compaction: compactionScopes.getStore() };
      const stream = requestScopes.run(scope, () => streamSimple.call(this, model, context, options));
      if (!stream || typeof stream.result !== "function") return stream;
      const result = stream.result.bind(stream);
      let tagged;
      stream.result = () => (tagged ??= result().then(message => {
        if (scope.compaction) {
          scope.compaction.results.add(validFingerprint(scope.fingerprint) ? scope.fingerprint : "");
        }
        if (validFingerprint(scope.fingerprint)) rememberFingerprint(message, scope.fingerprint);
        return message;
      }));
      return stream;
    };
  }
  if (session && typeof session._runDefaultCompaction === "function" && !session.wsOpenRouterCompaction) {
    const runCompaction = session._runDefaultCompaction;
    Object.defineProperty(session, "wsOpenRouterCompaction", { value: true });
    session._runDefaultCompaction = function(...args) {
      const tracker = { results: new Set() };
      return compactionScopes.run(tracker, async () => {
        const result = await runCompaction.apply(this, args);
        // A split-turn compaction combines two requests into a new usage object.
        // Attribute it only when every request used the same stored credential.
        if (tracker.results.size === 1) {
          const [fingerprint] = tracker.results;
          if (validFingerprint(fingerprint)) rememberFingerprint(result, fingerprint);
        }
        return result;
      });
    };
  }
}

function fingerprintOf(value) {
  return object(value) ? openRouterFingerprints.get(value) : undefined;
}

// Stamp usage-bearing events before output buffering without mutating source
// objects. Weak keys keep repeated emission of one source object stable and
// avoid retaining session history. Raw session storage never sees these IDs.
export function stampUsageEvent(event) {
  let source, usage;
  if (event?.type === "message_end" && event.message?.role === "assistant") {
    source = event.message;
    usage = source.usage;
  } else if (event?.type === "compaction_end") {
    source = event.result;
    usage = source?.usage;
  } else return event;
  if (!object(source) || !object(usage)) return event;
  let stamp = usageStamps.get(source);
  if (!stamp) {
    stamp = { wsUsageID: randomUUID(), wsObservedAt: Date.now() };
    const fingerprint = fingerprintOf(source) ?? fingerprintOf(usage);
    if (validFingerprint(fingerprint)) stamp.wsOpenRouterFingerprint = fingerprint;
    usageStamps.set(source, stamp);
  }
  return { ...event, ...stamp };
}

function validate(metadata, id) {
  if (!object(metadata) || metadata.provider !== provider || metadata.id !== id || !modelId(id) ||
      !["catalog", "stale", "provisional"].includes(metadata.source) ||
      Object.keys(metadata).some(key => !fields.includes(key)) ||
      !tokens(metadata.contextWindow) || ("maxTokens" in metadata && !tokens(metadata.maxTokens)) ||
      ("reasoning" in metadata && typeof metadata.reasoning !== "boolean") ||
      ("input" in metadata && !validInput(metadata.input)) ||
      ("cost" in metadata && !(object(metadata.cost) && Object.keys(metadata.cost).length === rates.length &&
        rates.every(key => Number.isFinite(metadata.cost[key]) && metadata.cost[key] >= 0))) ||
      ("thinkingLevelMap" in metadata && !validThinkingLevelMap(metadata.thinkingLevelMap)) ||
      (metadata.source === "provisional" && (metadata.contextWindow !== 128000 || metadata.maxTokens !== 8192 ||
        "cost" in metadata || "reasoning" in metadata || "thinkingLevelMap" in metadata || metadata.input?.includes("image"))) ||
      Buffer.byteLength(JSON.stringify(metadata)) > 4096) {
    throw Error("Invalid model metadata");
  }
}

// Pi can fuzzy-match a prefix or interpret a colon suffix as a thinking level.
// A provider-qualified RPC target is literal, including OpenRouter route suffixes.
export function openRouterTarget({ provider: name, model }) {
  if (name) return name === provider ? model : undefined;
  return model?.startsWith(provider + "/") ? model.slice(provider.length + 1) : undefined;
}

export class SessionModels {
  constructor(runtime) {
    this.runtime = runtime;
    this.originals = runtime.getAllModels(provider);
    this.ids = new Set(this.originals.filter(m => (m.type ?? "chat") === "chat").map(m => m.id));
  }

  // registerProvider replaces the whole inventory. Keep every original operation
  // (including images/classifiers), plus at most one session-only chat model.
  register(metadata) {
    const models = this.originals.slice();
    if (metadata) {
      const { id, contextWindow, input, reasoning, maxTokens, cost, thinkingLevelMap } = metadata;
      const settings = this.runtime.config.getProvider(provider);
      const registeredMap = reasoning === true
        ? inheritedThinkingLevelMap(this.originals, id) ??
          (thinkingLevelMap ? { ...thinkingLevelMap } : undefined)
        : undefined;
      models.push({
        type: "chat", provider, id, name: id,
        api: settings?.api ?? "openai-completions", baseUrl: this.runtime.getProvider(provider).baseUrl,
        compat: settings?.compat, contextWindow, maxTokens: maxTokens ?? Math.min(contextWindow, 8192),
        input: input ?? ["text"], reasoning: reasoning ?? false,
        ...(registeredMap ? { thinkingLevelMap: registeredMap } : {}),
        // Pi's accounting requires numeric rates. The RPC projection omits the
        // placeholder from both model prices and assistant usage.
        cost: cost ?? { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
      });
    }
    this.runtime.registerProvider(provider, { models, wsComposed: true });
    this.injected = metadata;
  }

  prepare(id, metadata) {
    if (metadata !== undefined) validate(metadata, id);
    if (id === undefined || this.ids.has(id)) return;
    if (!modelId(id)) throw Error("Invalid OpenRouter model");
    this.register(metadata ?? {
      provider, id, source: "provisional", contextWindow: 128000, maxTokens: 8192,
    });
  }

  project(model) {
    if (model?.provider !== provider) return model;
    if (this.ids.has(model.id)) return { ...model, wsBundled: true };
    if (!this.injected || model.id !== this.injected.id) throw Error("Unregistered OpenRouter model");
    return { ...model, cost: this.injected.cost, wsMetadata: this.injected };
  }

  // getSessionStats counts entries outside the active context, including
  // pre-compaction messages. Pi 1.5.2 restores the same nested cost objects
  // into session.messages, even when context edits shallow-copy a message.
  restoreUsage(entries) {
    let sawCustomModel = false;
    for (const entry of entries) {
      const item = entry.type === "message" ? entry.message : entry;
      const custom = item.provider === provider && !this.ids.has(item.model ?? item.modelId);
      sawCustomModel ||= custom;
      // Pi does not attribute summaries or tool usage to a model. Keep clean
      // histories intact, but avoid assuming the current model priced them.
      const unattributed = !item.provider && (entry.type === "compaction" ||
        entry.type === "branch_summary" || item.role === "toolResult");
      if (!custom && !(sawCustomModel && unattributed)) continue;
      const cost = item.usage?.cost;
      if (!object(cost)) continue;
      // Stored estimates carry no rate provenance. Even with a billed total
      // the components may have been calculated from a fallback model.
      this.recordCost(cost, reportedCost(cost));
    }
  }

  // Only project copies at the RPC boundary. Weak keys preserve provenance
  // across model changes without keeping transcript objects alive.
  recordCost(cost, projection) {
    this.costProjections ??= new WeakMap();
    this.costProjections.set(cost, projection);
    if (!projection) this.hasUnpricedUsage = true;
  }

  get unknownCost() {
    return this.hasUnpricedUsage || (this.active !== undefined && !this.active.cost);
  }

  filterUsage(event) {
    // Reading history must never reclassify a priced turn when the same ID
    // is later selected without rates.
    const unknown = event.command !== "get_messages" && this.active !== undefined && !this.active.cost;
    if (!unknown && !this.costProjections) return event;
    const strip = item => {
      const usage = item?.usage;
      if (!usage?.cost) return item;
      if (unknown && (!item.model || (item.provider === provider && item.model === this.active.id))) {
        // Keep a finite nonnegative provider total even when rates are unknown;
        // estimated totals and fallback components remain unverified.
        this.recordCost(usage.cost, reportedCost(usage.cost));
      }
      if (!this.costProjections?.has(usage.cost)) return item;
      return { ...item, usage: { ...usage, cost: this.costProjections.get(usage.cost) } };
    };
    const project = item => {
      const result = { ...strip(item) };
      if (item.message?.role) result.message = strip(item.message);
      if (Array.isArray(item.messages)) result.messages = item.messages.map(strip);
      if (item.error?.role) result.error = strip(item.error);
      return result;
    };
    const result = project(event);
    if (event.assistantMessageEvent) result.assistantMessageEvent = project(event.assistantMessageEvent);
    if (event.type === "entry_appended") result.entry = project(event.entry);
    if (event.type === "compaction_end" && event.result) result.result = strip(event.result);
    if (event.type === "response" && event.data) result.data = project(event.data);
    return result;
  }

  inventory(models) {
    return models.filter(m => m.provider !== provider || this.ids.has(m.id));
  }
}
