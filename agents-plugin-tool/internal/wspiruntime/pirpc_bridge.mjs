// Built into the host. Credentials live only in the per-open transport closure.
import { Agent } from "undici";
import { StreamableHttpTransport } from "@earendil-works/pi-mcp";
import { createMcpExtension } from "@earendil-works/pi-coding-agent";
import { loadMcpConfig } from "./node_modules/@earendil-works/pi-coding-agent/dist/extensions/mcp/config.js";
import { createDefaultTransport } from "./node_modules/@earendil-works/pi-coding-agent/dist/extensions/mcp/runtime.js";

const clientName = "ws-pi-rpc-bridge";
// Always use a direct connection for the private endpoint, independent of
// proxy settings and hostname. Share only the pool, never the auth headers.
const direct = new Agent({ allowH2: false, connections: 8, maxOrigins: 64 });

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
    });
    pi.on("after_provider_response", (event, ctx) => {
      const status = Number(event.status);
      if (status === 429 || status === 529) {
        ctx.ui.notify(JSON.stringify({
          ws_pi_event: "provider_response", status, retry_after: retryAfter(event.headers),
          provider: ctx.model?.provider ?? "", model: ctx.model?.id ?? "",
        }), "warning");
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
export function observeProviderErrors(runtime) {
  const stream = runtime.streamSimple.bind(runtime);
  runtime.streamSimple = (model, context, options) => {
    if (!options?.onResponse || !throwsBeforeResponse.has(model.api)) return stream(model, context, options);
    const request = options.fetch ?? globalThis.fetch;
    return stream(model, context, {
      ...options,
      async fetch(...args) {
        const response = await request(...args);
        if (response.status === 429 || response.status === 529) {
          await options.onResponse({ status: response.status, headers: response.headers }, model);
        }
        return response;
      },
    });
  };
}
