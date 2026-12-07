import { validateRelayURL } from "./crypto.ts";
import type { HostRecord } from "./types.ts";

export function blobEndpoint(host: HostRecord, blobId: string): { url: string; headers: Record<string, string> } {
  if (host.is_local || host.status !== "paired" || !host.slot_id || !host.slot_token || !/^[0-9a-f]{32}$/.test(blobId)) throw new Error("attachment_unavailable");
  const url = new URL(validateRelayURL(host.relay_url));
  url.protocol = url.protocol === "wss:" ? "https:" : url.protocol === "ws:" ? "http:" : url.protocol;
  url.pathname = url.pathname.replace(/\/+$/, "") + "/v1/blobs/" + blobId;
  return { url: url.href, headers: { Authorization: "Bearer " + host.slot_token, "X-WS-Host": host.host_id, "X-WS-Slot": host.slot_id } };
}
export function relayIdentity(host: HostRecord): string {
  return blobEndpoint(host, "0".repeat(32)).url.replace(/\/v1\/blobs\/0{32}$/, "");
}
export function retryDelay(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    signal?.throwIfAborted();
    const abort = () => { clearTimeout(timer); reject(signal?.reason); };
    const timer = setTimeout(() => { signal?.removeEventListener("abort", abort); resolve(); }, ms);
    signal?.addEventListener("abort", abort, { once: true });
  });
}
/** Read at most the declared sealed size, even if a relay streams an oversized response. */
export async function readBlobResponse(response: Response, size: number): Promise<Uint8Array> {
  const length = response.headers.get("Content-Length");
  if (length !== null && length !== String(size)) { await response.body?.cancel(); throw new Error("attachment_integrity"); }
  const bytes = new Uint8Array(size);
  const reader = response.body?.getReader();
  if (!reader) throw new Error("attachment_integrity");
  let offset = 0;
  try {
    for (;;) {
      const chunk = await reader.read();
      if (chunk.done) break;
      if (offset + chunk.value.length > size) throw new Error("attachment_integrity");
      bytes.set(chunk.value, offset); offset += chunk.value.length;
    }
    if (offset !== size) throw new Error("attachment_integrity");
    return bytes;
  } finally { await reader.cancel().catch(() => {}); reader.releaseLock(); }
}
