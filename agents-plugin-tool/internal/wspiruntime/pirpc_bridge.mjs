// Built into the host. Credentials live only in the per-open transport closure.
import { AsyncLocalStorage } from "node:async_hooks";
import { Agent } from "undici";
import { StreamableHttpTransport } from "@earendil-works/pi-mcp";
import { createMcpExtension } from "@earendil-works/pi-coding-agent";
import { loadMcpConfig } from "./node_modules/@earendil-works/pi-coding-agent/dist/extensions/mcp/config.js";
import { createDefaultTransport } from "./node_modules/@earendil-works/pi-coding-agent/dist/extensions/mcp/runtime.js";

const clientName = "ws-pi-rpc-bridge";
// Always use a direct connection for the private endpoint, independent of
// proxy settings and hostname. Share only the pool, never the auth headers.
// The undici default of 300s would cut a ws call before its 600s MCP timeout.
const direct = new Agent({ allowH2: false, connections: 8, maxOrigins: 64, headersTimeout: 605_000, bodyTimeout: 605_000 });

// Pi 1.5.2 hardcodes "pi" in McpServerConnection.connectOnce. Limit the
// initialize correction to this connection, including on reconnect.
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

function retryAfter(record) {
  try {
    const headers = new Headers(record);
    return headers.get("retry-after") || headers.get("x-ratelimit-reset-requests") || "";
  } catch {
    // One malformed, unrelated field must not cost us a valid Retry-After.
    try {
      const entries = Array.isArray(record) ? record : Object.entries(record);
      for (const key of ["retry-after", "x-ratelimit-reset-requests"]) {
        const pair = entries.find(item => typeof item?.[0] === "string" && item[0].toLowerCase() === key);
        if (pair) return new Headers([pair]).get(key);
      }
    } catch { /* Keep the status even when the retry delay is unusable. */ }
    return "";
  }
}

export function createBridge(agentDir, { url, token }) {
  const endpoint = new URL(url);
  if (!["http:", "https:"].includes(endpoint.protocol) || typeof token !== "string" || !token.trim()) {
    throw Error("Invalid bridge credentials");
  }
  const mcp = createMcpExtension({
    loadConfig(ctx) {
      const loaded = loadMcpConfig({ agentDir, cwd: ctx.cwd, projectTrusted: ctx.isProjectTrusted() });
      loaded.servers = loaded.servers.filter(entry => entry.name !== "ws");
      return loaded;
    },
    createTransport(entry, cwd, auth) {
      if (entry.name !== "ws") return createDefaultTransport(entry, cwd, auth);
      return new BridgeTransport({
        url: endpoint, headers: { Authorization: "Bearer " + token },
        // The private route is fixed. Never forward credentials on a redirect
        // or include an HTTP error body in a Pi diagnostic.
        async fetch(input, init) {
          const response = await fetch(input, { ...init, dispatcher: direct, redirect: "error" });
          if (response.ok) return response;
          await response.body?.cancel();
          return new Response(null, { status: response.status });
        },
      });
    },
  });
  return [mcp, pi => {
    // Use a non-routable descriptor for Pi's registry and diagnostics. The
    // authorization marker disables Pi's automatic OAuth discovery for ws.
    pi.registerMcpServer("ws", {
      url: "https://ws.invalid/", headers: { Authorization: "private" },
      exposure: "direct", lifecycle: "eager", clientInfo: { name: clientName },
      // Seconds. Pi 1.5.2 defaults to 60; match the other harnesses' 600.
      timeout: 600,
    });
    pi.on("after_provider_response", (event, ctx) => {
      const status = Number(event.status);
      if (!Number.isInteger(status) || status < 400 || status > 599) return;
      // Status-only private notice for every provider error. Rate-limit
      // notices keep their exact warning shape with retry headers; other
      // errors carry no headers and no body. This notice never authorizes
      // effort fallback: only the exact message_end wsHttpStatus stamp does.
      if (status === 429 || status === 529) {
        ctx.ui.notify(JSON.stringify({
          ws_pi_event: "provider_response", status, retry_after: retryAfter(event.headers),
          provider: ctx.model?.provider ?? "", model: ctx.model?.id ?? "",
        }), "warning");
      } else {
        ctx.ui.notify(JSON.stringify({
          ws_pi_event: "provider_response", status,
          provider: ctx.model?.provider ?? "", model: ctx.model?.id ?? "",
        }), "info");
      }
    });
  }];
}

// These SDK clients throw on non-2xx before Pi calls onResponse. Observe
// those responses on the individual request. Other adapters (pi-messages,
// Codex, Bedrock) already call onResponse, and Google rejects custom fetch.
const throwsBeforeResponse = new Set([
  "openai-completions", "openai-responses", "azure-openai-responses", "anthropic-messages",
]);

// Terminal structured HTTP status and the actual request endpoint are
// attributed per streamSimple call, tagged onto the assistant message that
// stream.result() resolves to, and stamped as top-level message_end fields
// only. Native messages never carry them, so session storage stays clean.
// A value is dropped when it is missing, malformed or ambiguous within the
// request: downstream consumers must fail closed without a stamp.
const providerInfo = new WeakMap();
const providerScopes = new AsyncLocalStorage();

function validStatus(status) {
  return Number.isInteger(status) && status >= 100 && status <= 599 ? status : undefined;
}

function recordStatus(scope, status) {
  const valid = validStatus(status);
  if (valid === undefined) { scope.ambiguousStatus = true; return; }
  if (scope.status === undefined) scope.status = valid;
  else if (scope.status !== valid) scope.ambiguousStatus = true;
}

// Endpoint identity without credentials or sensitive query material.
// Credentialed, query/fragment-bearing or template URLs never resolve:
// stripping those parts could merge distinct endpoints into one cache key.
// Distinct paths stay distinct; only URL canonicalization and a single
// standard trailing slash are normalized away.
export function sanitizeBaseUrl(value) {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  if (!trimmed || /[\s\u0000-\u001f{}?#]/.test(trimmed)) return undefined;
  let url;
  try { url = new URL(trimmed); } catch { return undefined; }
  if (!["http:", "https:"].includes(url.protocol)) return undefined;
  if (url.username || url.password || url.search || url.hash) return undefined;
  if (/%7b|%7d/i.test(url.pathname)) return undefined;
  return url.toString().replace(/\/$/, "");
}

function recordEndpoint(scope, value) {
  const clean = sanitizeBaseUrl(value);
  if (clean === undefined) { scope.ambiguousEndpoint = true; return; }
  if (scope.baseUrl === undefined) scope.baseUrl = clean;
  else if (scope.baseUrl !== clean) scope.ambiguousEndpoint = true;
}

function mergeProviderInfo(previous, next) {
  const merged = { ...previous };
  if (next.status !== undefined) {
    if (merged.status !== undefined && merged.status !== next.status) merged.ambiguousStatus = true;
    else merged.status = next.status;
  }
  if (next.ambiguousStatus) merged.ambiguousStatus = true;
  if (next.baseUrl !== undefined) {
    if (merged.baseUrl !== undefined && merged.baseUrl !== next.baseUrl) merged.ambiguousEndpoint = true;
    else merged.baseUrl = next.baseUrl;
  }
  if (next.ambiguousEndpoint) merged.ambiguousEndpoint = true;
  return merged;
}

function tagProviderInfo(message, scope) {
  if (!message || typeof message !== "object") return;
  const snapshot = {
    status: scope.ambiguousStatus ? undefined : scope.status,
    ambiguousStatus: scope.ambiguousStatus,
    baseUrl: scope.ambiguousEndpoint ? undefined : scope.baseUrl,
    ambiguousEndpoint: scope.ambiguousEndpoint,
  };
  providerInfo.set(message, mergeProviderInfo(providerInfo.get(message), snapshot));
}

// Stamp only top-level message_end fields. The status is stamped only on a
// terminal error message; the endpoint is stamped for assistant messages
// whose request endpoint resolved unambiguously.
export function stampProviderResponse(event) {
  if (event?.type !== "message_end" || event.message?.role !== "assistant") return event;
  const info = providerInfo.get(event.message);
  if (!info) return event;
  const stamp = {};
  if (event.message.stopReason === "error" && info.status !== undefined && !info.ambiguousStatus) {
    stamp.wsHttpStatus = info.status;
  }
  if (info.baseUrl !== undefined && !info.ambiguousEndpoint) stamp.wsBaseUrl = info.baseUrl;
  return Object.keys(stamp).length ? { ...event, ...stamp } : event;
}

export function observeProviderErrors(runtime) {
  if (!runtime || typeof runtime.streamSimple !== "function" || runtime.wsProviderObservation) return;
  Object.defineProperty(runtime, "wsProviderObservation", { value: true });
  // prepareRequest resolves the auth endpoint override (for example a
  // provider whose credential carries its own baseUrl). Record the model
  // it actually hands to the provider, attributed by the request scope.
  if (typeof runtime.prepareRequest === "function") {
    const prepareRequest = runtime.prepareRequest;
    runtime.prepareRequest = async function(model, options) {
      const prepared = await prepareRequest.call(this, model, options);
      const scope = providerScopes.getStore();
      if (scope) recordEndpoint(scope, prepared?.model?.baseUrl ?? model?.baseUrl);
      return prepared;
    };
  }
  const stream = runtime.streamSimple.bind(runtime);
  runtime.streamSimple = (model, context, options) => {
    const scope = { status: undefined, ambiguousStatus: false, baseUrl: undefined, ambiguousEndpoint: false };
    const wrapped = {
      ...options,
      onResponse: async (response, responseModel) => {
        recordStatus(scope, response?.status);
        if (options?.onResponse) return options.onResponse(response, responseModel);
      },
    };
    if (throwsBeforeResponse.has(model?.api)) {
      const request = options?.fetch ?? globalThis.fetch;
      wrapped.fetch = async (...args) => {
        // A new attempt invalidates any earlier attempt's status before the
        // await, so a network failure after a 400 cannot inherit it.
        scope.status = undefined; scope.ambiguousStatus = false;
        const response = await request(...args);
        const status = validStatus(response?.status);
        if (status !== undefined && (status < 200 || status >= 300)) {
          recordStatus(scope, status);
          // Account the non-2xx before the adapter throws on it. Status-only
          // for other errors; retry headers flow only for 429/529.
          if (options?.onResponse) {
            const headers = status === 429 || status === 529 ? response.headers : {};
            await options.onResponse({ status, headers }, model);
          }
        }
        return response;
      };
    }
    const result = providerScopes.run(scope, () => stream(model, context, wrapped));
    if (result && typeof result.result === "function") {
      const original = result.result.bind(result);
      let tagged;
      result.result = () => (tagged ??= original().then(message => {
        tagProviderInfo(message, scope);
        return message;
      }));
    }
    return result;
  };
}
