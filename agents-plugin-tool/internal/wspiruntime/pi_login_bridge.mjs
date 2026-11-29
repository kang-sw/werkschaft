// Embedded ws native-login bridge extension for managed Pi v1.5.2.
// Loaded via: pi --mode rpc --no-session -ne -ns -np --no-themes -na -nc -e <this file>
// Drives ctx.modelRegistry.runtime.login()/logout() and relays the
// AuthInteraction (prompts + events) to the ws daemon over the RPC
// extension-UI sub-protocol:
//   * unsolicited frames: ctx.ui.notify("WSLOGIN " + JSON, "info")
//   * blocking prompts:   ctx.ui.input("WSLOGIN " + JSON)  (daemon answers on stdin)
// Credentials are persisted by Pi itself; this file never writes auth.json and
// never echoes prompt answers or tokens back out.
//
// Pi v1.5.2 pitfalls handled here:
//   * never await inside session_start (an empty event loop exits 0 silently);
//     the work is scheduled with setTimeout and the handler returns at once
//   * a missing `done` frame means failure; the daemon ignores the exit code
//   * cancellation is classified by signal.aborted, never by message text

import crypto from "node:crypto";

const PFX = "WSLOGIN ";
let seq = 0;

export default function (pi) {
  if (typeof pi.on !== "function") return;
  pi.on("session_start", (_ev, ctx) => {
    setTimeout(() => {
      run(ctx).catch(() => finish(1));
    }, 100);
  });
}

function finish(code) {
  setTimeout(() => process.exit(code), 20);
}

function emit(ctx, msg) {
  ctx.ui.notify(PFX + JSON.stringify(msg), "info");
}

// Stable per-agent-dir UUID: Pi's OpenAI sign-in requires a device id and its
// settings store is not touched by this bridge.
function deviceId() {
  const h = crypto
    .createHash("sha256")
    .update("ws-pi-login:" + (process.env.PI_CODING_AGENT_DIR || ""))
    .digest("hex");
  const v = "4" + h.slice(13, 16);
  const variant = "89ab"[parseInt(h.slice(16, 17), 16) & 3] + h.slice(17, 20);
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${v}-${variant}-${h.slice(20, 32)}`;
}

function credentials(rt) {
  try {
    return (rt.listCredentials() || []).map((c) => ({
      providerId: String(c.providerId ?? ""),
      type: String(c.type ?? ""),
    }));
  } catch {
    return [];
  }
}

async function run(ctx) {
  const action = process.env.WS_PI_LOGIN_ACTION || "";
  const providerId = process.env.WS_PI_LOGIN_PROVIDER || "";
  const method = process.env.WS_PI_LOGIN_METHOD || "";
  const rt = ctx.modelRegistry.runtime;
  const ac = new AbortController();
  const fail = (code, message) => {
    emit(ctx, { type: "error", code, message: String(message || "").slice(0, 300) });
    finish(1);
  };

  // stdin EOF is a clean cancel: abort any pending login work.
  try {
    process.stdin.once("end", () => ac.abort());
    process.stdin.once("close", () => ac.abort());
  } catch {
    // best effort
  }

  if (action !== "login" && action !== "logout") return fail("bad_action", "unsupported action");
  if (!providerId) return fail("bad_provider", "provider is required");
  if (action === "login" && method !== "oauth" && method !== "api_key") {
    return fail("bad_method", "unsupported login method");
  }

  let ids = [];
  try {
    ids = rt.getProviders().map((p) => p.id);
  } catch {
    // reported below
  }
  emit(ctx, { type: "hello", action, provider: providerId, method, providers: ids });
  if (!ids.includes(providerId)) return fail("unknown_provider", "unknown provider");

  const prompt = async (p) => {
    if (ac.signal.aborted) throw new Error("Login cancelled");
    const id = "p" + ++seq;
    const local = new AbortController();
    let promptAborted = false;
    const onPromptAbort = () => {
      promptAborted = true;
      emit(ctx, { type: "prompt_cancel", prompt_id: id });
      local.abort();
    };
    const onLoginAbort = () => local.abort();
    if (p.signal) {
      if (p.signal.aborted) throw new Error("Prompt aborted");
      p.signal.addEventListener("abort", onPromptAbort, { once: true });
    }
    ac.signal.addEventListener("abort", onLoginAbort, { once: true });
    const req = {
      type: "prompt",
      prompt_id: id,
      kind: String(p.type || "text"),
      message: String(p.message || ""),
    };
    if (p.placeholder) req.placeholder = String(p.placeholder);
    if (Array.isArray(p.options)) {
      req.options = p.options.map((o) => ({
        id: String(o.id),
        label: String(o.label ?? o.id),
        ...(o.description ? { description: String(o.description) } : {}),
      }));
    }
    let val;
    try {
      val = await ctx.ui.input(PFX + JSON.stringify(req), undefined, { signal: local.signal });
    } finally {
      ac.signal.removeEventListener("abort", onLoginAbort);
      if (p.signal) p.signal.removeEventListener("abort", onPromptAbort);
    }
    if (val === undefined) {
      if (promptAborted && !ac.signal.aborted) throw new Error("Prompt aborted");
      if (!ac.signal.aborted) ac.abort();
      throw new Error("Login cancelled");
    }
    return String(val);
  };
  const notify = (event) => emit(ctx, { type: "event", event });

  try {
    if (action === "login") {
      await rt.login(providerId, method, { signal: ac.signal, prompt, notify }, { getDeviceId: deviceId });
    } else {
      await rt.logout(providerId, { signal: ac.signal });
    }
  } catch (err) {
    if (ac.signal.aborted) return fail("cancelled", "login cancelled");
    return fail("login_failed", "login failed" /* never forward err.message: it may echo provider internals */);
  }
  emit(ctx, { type: "done", providers: credentials(rt) });
  finish(0);
}
