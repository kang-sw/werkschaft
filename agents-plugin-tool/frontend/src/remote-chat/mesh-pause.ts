import { ed25519 } from "@noble/curves/ed25519.js";
import { decode64, fail, fields, hex, recordID } from "./account-records.ts";
import { encodeBase64URL, sha256Hex } from "./crypto.ts";
import type { Roster } from "./account-roster.ts";

export interface MeshPause {
  v: 1; type: "mesh_pause"; account_id: string; pause_seq: number; paused: boolean; issuer: string;
}
export interface SignedMeshPause { record: MeshPause; sig: string }
export type MeshPauseAcceptance =
  | { accepted: true; pause: SignedMeshPause }
  | { accepted: false; code: "unknown_issuer" | "invalid_record" | "account_mismatch" | "invalid_signature" | "issuer_invalid" | "not_approver" | "stale_pause" };
const schema = { v: "number", type: "string", account_id: "string", pause_seq: "number", paused: "boolean", issuer: "string" };
const domain = "ws-remote-account-v1/record\n";
const utf8 = new TextEncoder();

export function canonicalMeshPause(value: unknown): string {
  fields(value, schema);
  if (value.v !== 1 || value.type !== "mesh_pause" || !hex(value.account_id, 32) || value.pause_seq === 0 ||
      typeof value.issuer !== "string" || !value.issuer.startsWith("cert:") || !hex(value.issuer.slice(5), 64)) fail("invalid_record");
  return JSON.stringify(Object.fromEntries(Object.keys(schema).map(key => [key, value[key]])));
}
export function meshPauseID(value: unknown): Promise<string> { return sha256Hex(canonicalMeshPause(value)); }
export function signedMeshPause(value: unknown): SignedMeshPause {
  fields(value, { record: "object", sig: "string" });
  const record = JSON.parse(canonicalMeshPause(value.record)) as MeshPause;
  decode64(value.sig, 64);
  return { record, sig: value.sig as string };
}
export function signMeshPause(privateKey: Uint8Array, value: unknown): SignedMeshPause {
  const bytes = canonicalMeshPause(value);
  try {
    return { record: JSON.parse(bytes) as MeshPause, sig: encodeBase64URL(ed25519.sign(utf8.encode(domain + bytes), privateKey)) };
  } catch { fail("invalid_signature"); }
}
export function verifyMeshPauseSignature(pub: string, signed: SignedMeshPause): void {
  const bytes = canonicalMeshPause(signed.record);
  try {
    if (ed25519.verify(decode64(signed.sig, 64), utf8.encode(domain + bytes), decode64(pub, 32), { zip215: false })) return;
  } catch { /* Match the strict RFC 8032 verification used by account records. */ }
  fail("invalid_signature");
}

// Kept outside AccountRecord: older roster readers must never encounter a pause.
export async function verifyMeshPause(roster: Roster, value: unknown, options: { client?: boolean; highestSeq?: number } = {}): Promise<SignedMeshPause> {
  const signed = signedMeshPause(value), record = signed.record;
  if (record.account_id !== roster.accountID) fail("account_mismatch");
  const id = record.issuer.slice(5);
  let cert;
  for (const entry of roster.entries()) {
    if (entry.record.type === "cert" && await recordID(entry.record) === id) { cert = entry.record; break; }
  }
  if (!cert) fail("unknown_issuer");
  verifyMeshPauseSignature(cert.ed25519_pub, signed);
  const validity = roster.validity(id)!;
  if (!validity.chain_ok || ((!options.client || !record.paused) && !validity.valid)) fail("issuer_invalid");
  if (!record.paused && !cert.approver) fail("not_approver");
  if (options.client && record.pause_seq <= (options.highestSeq ?? 0)) fail("stale_pause");
  return signed;
}
/** Unknown issuer is distinct so a client can sync its roster exactly once. */
export async function acceptMeshPause(roster: Roster, value: unknown, highestSeq: number): Promise<MeshPauseAcceptance> {
  try { return { accepted: true, pause: await verifyMeshPause(roster, value, { client: true, highestSeq }) }; }
  catch (error) {
    const code = (error as { code?: string }).code;
    if (!code || !["unknown_issuer", "invalid_record", "account_mismatch", "invalid_signature", "issuer_invalid", "not_approver", "stale_pause"].includes(code)) throw error;
    return { accepted: false, code: code as Extract<MeshPauseAcceptance, { accepted: false }>["code"] };
  }
}
