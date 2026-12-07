import { internalRequest } from "./account.js";
import { hostAuth } from "./account-relay.js";
import { equal, hash } from "./account-records.js";

export const CHUNK_SIZE = 65536;
export const TAG_SIZE = 16;
export const MAX_PLAINTEXT = 26214400;
export const MAX_BLOB_BYTES = MAX_PLAINTEXT + TAG_SIZE * Math.max(1, Math.ceil(MAX_PLAINTEXT / CHUNK_SIZE));
const TTL = 7 * 86400000;
const HOST = /^[a-z0-9_-]{8,64}$/;
const SLOT = /^[A-Za-z0-9_-]{1,64}$/;
const BLOB = /^\/v1\/blobs\/([0-9a-f]{32})$/;
const json = (status, value) => new Response(JSON.stringify(value), {
  status, headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
});
const error = (status, code) => json(status, { error: code });
function withCORS(response) {
  const headers = new Headers(response.headers);
  headers.set("Access-Control-Allow-Origin", "*");
  headers.set("Access-Control-Allow-Methods", "GET, PUT, OPTIONS");
  headers.set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-WS-Host, X-WS-Slot");
  headers.set("Access-Control-Max-Age", "86400");
  return new Response(response.body, { status: response.status, headers });
}

// Called only by the host DO's small serialized metadata request. No blob
// body or R2 operation enters the DO, including while waiting on an upload.
export async function authorizeBlob(relay, request) {
  const { host, token, slot, method } = await request.json();
  if (!HOST.test(host ?? "") || typeof token !== "string" || !token ||
      (slot !== null && !SLOT.test(slot ?? "")) || !["GET", "PUT"].includes(method)) {
    return error(401, "unauthorized");
  }
  const auth = await hostAuth(relay, host, slot === null ? token : "");
  if (slot === null) {
    if (!auth.authorized) return error(401, "unauthorized");
  } else {
    // hostAuth applies the directory's pending revocations before reading
    // the slot, just as device WebSocket authentication does.
    const row = relay.store.get("slot", slot);
    if (!row || !equal(await hash(token), row.hash)) return error(401, "unauthorized");
  }
  const principal = slot === null ? "host/" + host : "slot/" + host + "/" + slot;
  const put = method === "PUT";
  const bucket = relay.store.bucket((put ? "blob-put/" : "blob-get/") + principal,
    put ? 32 : 120, put ? 0.5 : 2, Date.now());
  await relay.store.commit([bucket.change]);
  return bucket.allowed ? json(200, { principal }) : error(429, "rate_limited");
}

async function upload(request, bucket, id, principal) {
  const raw = request.headers.get("Content-Length");
  if (raw === null) return error(411, "length_required");
  if (!/^[0-9]+$/.test(raw)) return error(400, "invalid_body");
  const size = Number(raw);
  if (size > MAX_BLOB_BYTES) return error(413, "blob_too_large");
  if (size < TAG_SIZE || !request.body) return error(400, "invalid_body");
  if (await bucket.head(id)) return error(409, "blob_exists");

  const reader = request.body.getReader();
  let received = 0, invalid = false;
  const checked = new ReadableStream({
    async pull(controller) {
      try {
        const { done, value } = await reader.read();
        if (done) {
          if (received !== size) throw new Error("length mismatch");
          controller.close();
          return;
        }
        received += value.byteLength;
        if (received > size) throw new Error("length mismatch");
        controller.enqueue(value);
      } catch (e) {
        invalid = true;
        controller.error(e);
        await reader.cancel().catch(() => {});
      }
    },
    cancel(reason) { return reader.cancel(reason); },
  });
  // R2 requires a stream with a runtime-known length. A plain TransformStream
  // loses that information; FixedLengthStream also enforces the byte count.
  const fixed = new FixedLengthStream(size);
  const abort = new AbortController();
  const pumping = checked.pipeTo(fixed.writable, { signal: abort.signal }).catch(() => {});
  const stop = async () => {
    abort.abort();
    // An unread destination can leave pipeTo waiting on a backpressured
    // write even after abort. Cancel its readable side to release that write.
    await fixed.readable.cancel(abort.signal.reason).catch(() => {});
    await pumping;
  };
  let stored;
  try {
    stored = await bucket.put(id, fixed.readable, {
      onlyIf: new Headers({ "If-None-Match": "*" }),
      customMetadata: { owner: principal, uploaded_at: String(Date.now()) },
    });
  } catch (e) {
    await stop();
    if (invalid) return error(400, "invalid_body");
    throw e;
  }
  // Another Worker may have won after head(). Conditional put is the actual
  // overwrite guard, and may return without consuming the source stream.
  if (stored === null) await stop();
  else await pumping;
  return stored === null ? error(409, "blob_exists")
    : json(201, { status: "stored", blob_id: id, size });
}

async function handle(request, env, pathname) {
  const match = BLOB.exec(pathname);
  if (!match) return error(404, "not_found");
  if (request.method === "OPTIONS") return new Response(null, { status: 204 });
  if (!["GET", "PUT"].includes(request.method)) return error(405, "method_not_allowed");
  if (!env.BLOBS_R2) return error(501, "blobs_unavailable");
  const host = request.headers.get("X-WS-Host");
  const token = /^Bearer (.+)$/.exec(request.headers.get("Authorization") ?? "")?.[1] ?? "";
  const slot = request.headers.get("X-WS-Slot");
  if (!HOST.test(host ?? "") || !token || (slot !== null && !SLOT.test(slot))) return error(401, "unauthorized");
  const auth = await env.RELAY_DO.get(env.RELAY_DO.idFromName(host)).fetch(internalRequest("blob-auth", {
    host, token, slot, method: request.method,
  }));
  if (!auth.ok) return auth;
  const { principal } = await auth.json();
  const id = match[1];
  if (request.method === "PUT") return upload(request, env.BLOBS_R2, id, principal);
  const blob = await env.BLOBS_R2.get(id);
  if (!blob) return error(404, "not_found");
  if (Date.now() - blob.uploaded.getTime() > TTL) {
    await blob.body.cancel();
    await env.BLOBS_R2.delete(id);
    return error(404, "not_found");
  }
  return new Response(blob.body, { headers: {
    "Content-Type": "application/octet-stream", "Content-Length": String(blob.size),
    "Cache-Control": "private, no-store", "X-Content-Type-Options": "nosniff",
  } });
}

export async function blobHTTP(request, env) {
  const pathname = new URL(request.url).pathname;
  if (!pathname.startsWith("/v1/blobs/")) return null;
  try { return withCORS(await handle(request, env, pathname)); }
  catch { return withCORS(error(500, "store_error")); }
}
