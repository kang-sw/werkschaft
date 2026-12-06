import {
  deriveSharedKey, encodeBase64URL, generateX25519KeyPair, openWire, sealWire,
  validateRelayURL, x25519SharedSecret,
} from "./crypto.ts";
import type { PairingClientPayload, PairingHostReply } from "./crypto.ts";
import { accountID, decode64, fail, fields, parseJSON, validateSigned } from "./account-records.ts";
import type { SignedRecord } from "./account-records.ts";

const GRANT_INFO = "ws-remote-account-v1/slot-grant";
const CLIENT_INFO = "ws-remote-pair-v1/client-blob";
const REPLY_INFO = "ws-remote-pair-v1/host-reply";
const utf8 = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true });
export interface AccountPairingClientPayload extends PairingClientPayload { deviceEd25519PublicKey: Uint8Array }
// A candidate is authenticated by the QR host's AEAD and bound to our keys.
// It becomes an account pin only after a roster sync proves device_cert's chain.
export interface PairingAccountCandidate {
  account_id: string; root_pub: string; relay_url: string; device_cert: SignedRecord;
}
export interface AccountPairingHostReply extends PairingHostReply { account?: PairingAccountCandidate }
function requireID(value: string): void {
  if (typeof value !== "string" || value.length < 1 || value.length > 64 || /[^A-Za-z0-9_-]/.test(value)) throw new Error("Invalid crypto identity");
}
function requireUnicode(value: string): void {
  if (decoder.decode(utf8.encode(value)) !== value) throw new Error("Invalid Unicode text");
}
function context(hostID: string, id: string, nonce: string): string {
  requireID(hostID); requireID(id); decode64(nonce, 16);
  return `${hostID}:${id}:${nonce}`;
}
function wireJSON(value: unknown): Uint8Array {
  return utf8.encode(JSON.stringify(value).replace(/[<>&\u2028\u2029]/g,
    char => `\\u${char.charCodeAt(0).toString(16).padStart(4, "0")}`));
}
export function parsePairingReplyWire(value: unknown, hostID: string): PairingHostReply {
  requireID(hostID);
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("Invalid host reply payload");
  const r = value as Record<string, unknown>;
  if (r.v !== 1 || r.host_id !== hostID || typeof r.host_name !== "string" || typeof r.slot_id !== "string" || typeof r.slot_token !== "string") throw new Error("Invalid host reply payload");
  requireID(r.slot_id);
  if (r.slot_id === "local-drawer") throw new Error("Invalid remote slot");
  requireUnicode(r.host_name); decode64(r.slot_token, 32);
  return { hostID, hostName: r.host_name, slotID: r.slot_id, slotToken: r.slot_token };
}
export async function openSlotGrant(devicePrivateKey: Uint8Array, hostPublicKey: Uint8Array, hostID: string, grantID: string, nonce: string, sealed: string): Promise<PairingHostReply> {
  const salt = context(hostID, grantID, nonce);
  const key = await deriveSharedKey(devicePrivateKey, hostPublicKey, salt, GRANT_INFO);
  const plain = openWire(key, sealed, utf8.encode(`${GRANT_INFO}:${salt}`));
  return parsePairingReplyWire(JSON.parse(decoder.decode(plain)), hostID);
}
export function accountPairingClientWire(payload: AccountPairingClientPayload): {
  v: number; device_pub: string; device_label: string; device_kind: string; nonce: string; device_ed25519_pub: string;
} {
  if (payload.deviceKind !== "pwa" && payload.deviceKind !== "desktop") throw new Error("Invalid pairing device kind");
  requireUnicode(payload.deviceLabel); decode64(payload.nonce, 16);
  x25519SharedSecret(new Uint8Array(32), payload.devicePublicKey);
  if (payload.deviceEd25519PublicKey.length !== 32) throw new Error("Invalid device Ed25519 key");
  return { v: 1, device_pub: encodeBase64URL(payload.devicePublicKey), device_label: payload.deviceLabel,
    device_kind: payload.deviceKind, nonce: payload.nonce, device_ed25519_pub: encodeBase64URL(payload.deviceEd25519PublicKey) };
}
export async function buildAccountPairingClientBlob(hostPublicKey: Uint8Array, hostID: string, code: string, payload: AccountPairingClientPayload,
  deterministic: { ephemeralPrivateKey?: Uint8Array; nonce?: Uint8Array } = {}): Promise<string> {
  requireID(hostID); requireID(code);
  const wire = accountPairingClientWire(payload);
  const ephemeral = generateX25519KeyPair(deterministic.ephemeralPrivateKey);
  const key = await deriveSharedKey(ephemeral.privateKey, hostPublicKey, `${hostID}:${code}`, CLIENT_INFO);
  const ct = sealWire(key, deterministic.nonce ?? crypto.getRandomValues(new Uint8Array(24)), wireJSON(wire), utf8.encode(`${CLIENT_INFO}:${hostID}:${code}`));
  const blob = encodeBase64URL(wireJSON({ v: 1, eph_pub: encodeBase64URL(ephemeral.publicKey), ct }));
  if (blob.length > 65536) throw new Error("Oversized pairing blob");
  return blob;
}
export async function parsePairingAccount(value: unknown, deviceEd25519PublicKey: Uint8Array, deviceX25519PublicKey: Uint8Array): Promise<PairingAccountCandidate> {
  fields(value, { account_id: "string", root_pub: "string", relay_url: "string", device_cert: "object" });
  const root_pub = value.root_pub as string;
  if (await accountID(decode64(root_pub, 32)) !== value.account_id) fail("account_mismatch");
  const device_cert = await validateSigned(value.device_cert), c = device_cert.record;
  if (c.type !== "cert" || c.kind !== "device" || c.account_id !== value.account_id ||
      c.ed25519_pub !== encodeBase64URL(deviceEd25519PublicKey) || c.x25519_pub !== encodeBase64URL(deviceX25519PublicKey)) fail("invalid_record");
  return { account_id: value.account_id as string, root_pub, relay_url: validateRelayURL(value.relay_url as string), device_cert };
}
export async function parseAccountPairingReply(value: unknown, hostID: string, deviceEd25519PublicKey: Uint8Array, deviceX25519PublicKey: Uint8Array): Promise<AccountPairingHostReply> {
  const wire: unknown = typeof value === "string" ? JSON.parse(value) : value;
  const reply: AccountPairingHostReply = parsePairingReplyWire(wire, hostID);
  try {
    // Preserve legacy host parsing, but never erase duplicate signed members or
    // noncanonical integer tokens before validating the additive account.
    const strict = (typeof value === "string" ? parseJSON(value) : wire) as Record<string, unknown>;
    if (strict.account !== undefined) reply.account = await parsePairingAccount(strict.account, deviceEd25519PublicKey, deviceX25519PublicKey);
  } catch { /* Invalid account metadata keeps the authenticated host-scoped pairing. */ }
  return reply;
}
export async function openAccountPairingHostReply(devicePrivateKey: Uint8Array, hostPublicKey: Uint8Array, hostID: string, code: string, clientNonce: string, blob: string,
  deviceEd25519PublicKey: Uint8Array): Promise<AccountPairingHostReply> {
  const salt = context(hostID, code, clientNonce);
  const key = await deriveSharedKey(devicePrivateKey, hostPublicKey, salt, REPLY_INFO);
  const wire = decoder.decode(openWire(key, blob, utf8.encode(`${REPLY_INFO}:${salt}`)));
  return parseAccountPairingReply(wire, hostID, deviceEd25519PublicKey, generateX25519KeyPair(devicePrivateKey).publicKey);
}
