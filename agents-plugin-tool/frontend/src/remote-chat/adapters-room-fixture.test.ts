import { decodeBase64URL, deriveDirectionalKeys, openEnvelope } from "./crypto.ts";
import type { HostRecord } from "./types.ts";

export async function dataFrames(socket: { json(): Record<string, unknown>[] }, host: HostRecord): Promise<Record<string, unknown>[]> {
  const keys = await deriveDirectionalKeys(decodeBase64URL(host.device_private_key!, 32),
    decodeBase64URL(host.host_public_key!, 32), host.host_id, host.slot_id!);
  return socket.json().filter(frame => {
    if (frame.type !== "send") return true;
    const raw = openEnvelope(keys.d2h, host.host_id, host.slot_id!, "d2h", String(frame.envelope_id), String(frame.ciphertext));
    return JSON.parse(new TextDecoder().decode(raw)).type !== "device_capabilities";
  });
}
