import { xchacha20poly1305 } from "@noble/ciphers/chacha.js";
import { x25519 } from "@noble/curves/ed25519.js";
import type { VapidPrivateJWK } from "./types.ts";
export type { VapidPrivateJWK } from "./types.ts";

export const MAX_ENCODED_ENVELOPE_BYTES = 65536;
export type Direction = "h2d" | "d2h";
export interface DirectionalKeys { h2d: Uint8Array; d2h: Uint8Array }
export interface X25519KeyPair { privateKey: Uint8Array; publicKey: Uint8Array }
export interface PairURI {
  relayURL: string;
  hostID: string;
  hostPublicKey: Uint8Array;
  pairingCode: string;
  hostName: string;
}
export interface PairingClientPayload {
  devicePublicKey: Uint8Array;
  deviceLabel: string;
  deviceKind: "pwa" | "desktop";
  nonce: string;
}
export interface PairingHostReply {
  hostID: string;
  hostName: string;
  slotID: string;
  slotToken: string;
}
const invalidIDCharacter = /[^A-Za-z0-9_-]/;
const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true });
const clientInfo = "ws-remote-pair-v1/client-blob";
const replyInfo = "ws-remote-pair-v1/host-reply";

function isID(value: string): boolean {
  return value.length >= 1 && value.length <= 64 && !invalidIDCharacter.test(value);
}

function requireID(value: string): void {
  if (!isID(value)) throw new Error("Invalid crypto identity");
}

function requireRemoteSlot(slotID: string): void {
  requireID(slotID);
  if (slotID === "local-drawer") throw new Error("Local drawer has no remote encryption identity");
}

function requireUnicode(value: string): void {
  // TextEncoder replaces isolated surrogates; Go instead rejects invalid UTF-8 names.
  if (decoder.decode(encoder.encode(value)) !== value) throw new Error("Invalid Unicode text");
}

function wireJSON(value: unknown): Uint8Array {
  // Go encoding/json escapes HTML and JavaScript line separators by default.
  return encoder.encode(JSON.stringify(value).replace(/[<>&\u2028\u2029]/g,
    (char) => `\\u${char.charCodeAt(0).toString(16).padStart(4, "0")}`));
}

export function encodeBase64URL(bytes: Uint8Array): string {
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function decodeBase64URL(value: string, size = -1): Uint8Array {
  if (typeof value !== "string" || value.length > MAX_ENCODED_ENVELOPE_BYTES || !/^[A-Za-z0-9_-]*$/.test(value) || value.length % 4 === 1) {
    throw new Error("Invalid or oversized base64url payload");
  }
  const binary = atob(value.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - value.length % 4) % 4));
  const bytes = Uint8Array.from(binary, (char) => char.charCodeAt(0));
  if (encodeBase64URL(bytes) !== value || (size >= 0 && bytes.length !== size)) throw new Error("Invalid base64url payload");
  return bytes;
}

export function generateX25519KeyPair(privateKey: Uint8Array = globalThis.crypto.getRandomValues(new Uint8Array(32))): X25519KeyPair {
  if (privateKey.length !== 32) throw new Error("Invalid X25519 private key");
  return { privateKey: new Uint8Array(privateKey), publicKey: x25519.getPublicKey(privateKey) };
}

export function x25519SharedSecret(privateKey: Uint8Array, peerPublic: Uint8Array): Uint8Array {
  if (privateKey.length !== 32 || peerPublic.length !== 32) throw new Error("Invalid X25519 key");
  const secret = x25519.getSharedSecret(privateKey, peerPublic);
  if (secret.every((byte) => byte === 0)) throw new Error("Invalid X25519 shared secret");
  return secret;
}

function validatePublicKey(key: Uint8Array): void {
  x25519SharedSecret(new Uint8Array(32), key);
}

export async function deriveSharedKey(privateKey: Uint8Array, peerPublic: Uint8Array, salt: string, info: string): Promise<Uint8Array> {
  const secret = x25519SharedSecret(privateKey, peerPublic);
  const material = await globalThis.crypto.subtle.importKey("raw", new Uint8Array(secret), "HKDF", false, ["deriveBits"]);
  return new Uint8Array(await globalThis.crypto.subtle.deriveBits({ name: "HKDF", hash: "SHA-256", salt: encoder.encode(salt), info: encoder.encode(info) }, material, 256));
}

export async function deriveDirectionalKeys(privateKey: Uint8Array, peerPublic: Uint8Array, hostID: string, slotID: string): Promise<DirectionalKeys> {
  requireID(hostID);
  requireRemoteSlot(slotID);
  const salt = `${hostID}:${slotID}`;
  const [h2d, d2h] = await Promise.all([
    deriveSharedKey(privateKey, peerPublic, salt, "ws-remote-e2e-v1/host-to-device"),
    deriveSharedKey(privateKey, peerPublic, salt, "ws-remote-e2e-v1/device-to-host"),
  ]);
  return { h2d, d2h };
}

export async function sha256Hex(value: string | Uint8Array): Promise<string> {
  const bytes = typeof value === "string" ? encoder.encode(value) : new Uint8Array(value);
  const hash = new Uint8Array(await globalThis.crypto.subtle.digest("SHA-256", bytes));
  return Array.from(hash, (byte) => byte.toString(16).padStart(2, "0")).join("");
}

export async function normalizeWireEnvelopeId(eventID: string): Promise<string> {
  return isID(eventID) ? eventID : sha256Hex(eventID);
}

export function envelopeAAD(hostID: string, slotID: string, direction: Direction, envelopeID: string): Uint8Array {
  requireID(hostID);
  requireRemoteSlot(slotID);
  requireID(envelopeID);
  if (direction !== "h2d" && direction !== "d2h") throw new Error("Invalid envelope direction");
  return wireJSON({ v: 1, host_id: hostID, slot_id: slotID, direction, envelope_id: envelopeID });
}

export function sealWire(key: Uint8Array, nonce: Uint8Array, plaintext: Uint8Array, aad: Uint8Array): string {
  const encodedLength = Math.ceil((plaintext.length + 24 + 16) * 4 / 3);
  if (key.length !== 32 || nonce.length !== 24 || encodedLength > MAX_ENCODED_ENVELOPE_BYTES) throw new Error("Invalid or oversized encrypted payload");
  const encrypted = xchacha20poly1305(key, nonce, aad).encrypt(plaintext);
  const wire = new Uint8Array(24 + encrypted.length);
  wire.set(nonce);
  wire.set(encrypted, 24);
  return encodeBase64URL(wire);
}

export function openWire(key: Uint8Array, ciphertext: string, aad: Uint8Array): Uint8Array {
  const wire = decodeBase64URL(ciphertext);
  if (key.length !== 32 || wire.length < 40) throw new Error("Invalid or truncated encrypted payload");
  return xchacha20poly1305(key, wire.subarray(0, 24), aad).decrypt(wire.subarray(24));
}

export function sealEnvelope(key: Uint8Array, hostID: string, slotID: string, direction: Direction, envelopeID: string, plaintext: Uint8Array, nonce: Uint8Array = globalThis.crypto.getRandomValues(new Uint8Array(24))): string {
  return sealWire(key, nonce, plaintext, envelopeAAD(hostID, slotID, direction, envelopeID));
}

export function openEnvelope(key: Uint8Array, hostID: string, slotID: string, direction: Direction, envelopeID: string, ciphertext: string): Uint8Array {
  return openWire(key, ciphertext, envelopeAAD(hostID, slotID, direction, envelopeID));
}

export function validateRelayURL(raw: string): string {
  // Inspect the authority before WHATWG URL normalizes alternate IPv4 spellings.
  const match = /^(https|wss|http|ws):\/\/([^/?#]+)(?:\/[^?#]*)?$/.exec(raw);
  if (!match || /[\\\s]/.test(raw) || match[2]!.includes("@")) throw new Error("Invalid relay URL");
  const url = new URL(raw);
  if (!url.hostname || url.username || url.password || url.search || url.hash) throw new Error("Invalid relay URL");
  if ((match[1] === "http" || match[1] === "ws") && !/^(127\.0\.0\.1|\[::1\])(?::[0-9]+)?$/.test(match[2]!)) {
    throw new Error("Plaintext relay URL requires literal 127.0.0.1 or ::1");
  }
  return raw;
}

export const DEFAULT_PWA_ORIGIN = "https://kang-sw.github.io/werkschaft/remote/";

function parseStrictIPv4Octets(raw: string): number[] | null {
  const parts = raw.split(".");
  if (parts.length !== 4) return null;
  const octets: number[] = [];
  for (const part of parts) {
    if (!/^(?:0|[1-9][0-9]{0,2})$/.test(part)) return null;
    const value = Number(part);
    if (value > 255) return null;
    octets.push(value);
  }
  return octets;
}

function isIPv6LoopbackLiteral(raw: string): boolean {
  if (!raw || raw.includes("%")) return false;
  const halves = raw.split("::");
  if (halves.length > 2) return false;
  const parseSide = (side: string, allowIPv4Tail: boolean): number[] | null => {
    if (!side) return [];
    const tokens = side.split(":");
    const groups: number[] = [];
    for (let i = 0; i < tokens.length; i++) {
      const token = tokens[i]!;
      if (allowIPv4Tail && i === tokens.length - 1 && token.includes(".")) {
        const octets = parseStrictIPv4Octets(token);
        if (!octets) return null;
        groups.push((octets[0]! << 8) | octets[1]!, (octets[2]! << 8) | octets[3]!);
      } else {
        if (!/^[0-9a-fA-F]{1,4}$/.test(token)) return null;
        groups.push(parseInt(token, 16));
      }
    }
    return groups;
  };
  const left = parseSide(halves[0]!, halves.length === 1);
  const right = halves.length === 2 ? parseSide(halves[1]!, true) : [];
  if (!left || !right) return false;
  const missing = halves.length === 2 ? 8 - (left.length + right.length) : 0;
  if ((halves.length === 1 && left.length !== 8) || (halves.length === 2 && missing < 1)) return false;
  const groups = [...left, ...Array<number>(missing).fill(0), ...right];
  if (groups.length !== 8) return false;
  const isV6Loopback = groups.slice(0, 7).every((g) => g === 0) && groups[7] === 1;
  const isV4MappedLoopback = groups.slice(0, 5).every((g) => g === 0) && groups[5] === 0xffff && (groups[6]! >> 8) === 127;
  return isV6Loopback || isV4MappedLoopback;
}

// Mirror Go netip.ParseAddr(...).IsLoopback() on the raw authority before WHATWG
// URL parsing normalizes shorthand IPv4 spellings like 127.1 or numeric integers.
function isLiteralLoopbackAuthority(authority: string): boolean {
  const v6 = /^\[([^\]]+)\](?::[0-9]+)?$/.exec(authority);
  if (v6) return isIPv6LoopbackLiteral(v6[1]!);
  const v4 = /^([^:[\]]+)(?::[0-9]+)?$/.exec(authority);
  if (!v4) return false;
  const octets = parseStrictIPv4Octets(v4[1]!);
  return octets !== null && octets[0] === 127;
}

export function validatePWAOrigin(raw: string): string {
  raw = raw.trim();
  if (!raw) return "";
  const match = /^(https|http):\/\/([^/?#]+)(?:\/[^?#]*)?$/i.exec(raw);
  if (!match || /[\\\s\u0000-\u001f\u007f]/.test(raw) || match[2]!.includes("@")) throw new Error("Invalid PWA origin");
  if (match[1]!.toLowerCase() === "http" && !isLiteralLoopbackAuthority(match[2]!)) {
    throw new Error("Plaintext PWA origin requires a literal loopback address");
  }
  const url = new URL(raw);
  if (!url.hostname || url.username || url.password || url.search || url.hash) throw new Error("Invalid PWA origin");
  url.pathname = url.pathname.replace(/\/+$/, "") + "/";
  return url.href;
}

export function decodePairHash(hash: string): string {
  hash = hash.trim();
  if (hash.startsWith("#")) hash = hash.slice(1);
  if (!/^pair=[A-Za-z0-9_-]+$/.test(hash)) throw new Error("Invalid pair hash");
  const raw = decoder.decode(decodeBase64URL(hash.slice(5)));
  if (!raw.startsWith("ws-pair://")) throw new Error("Invalid raw pair URI");
  parsePairURI(raw);
  return raw;
}

export function formatPWAPairURL(pwaOrigin: string, pairURI: string): string {
  const origin = validatePWAOrigin(pwaOrigin) || DEFAULT_PWA_ORIGIN;
  pairURI = pairURI.trim();
  if (!pairURI.startsWith("ws-pair://")) throw new Error("Invalid raw pair URI");
  parsePairURI(pairURI);
  return origin + "#pair=" + encodeBase64URL(encoder.encode(pairURI));
}

export function parsePairURI(raw: string): PairURI {
  raw = raw.trim();
  if (!raw.startsWith("ws-pair://")) {
    if (/[\\\s\u0000-\u001f\u007f]/.test(raw)) throw new Error("Invalid PWA pair URL");
    const index = raw.indexOf("#");
    if (index < 0 || !validatePWAOrigin(raw.slice(0, index))) throw new Error("Invalid PWA pair URL");
    return parsePairURI(decodePairHash(raw.slice(index)));
  }
  const match = /^ws-pair:\/\/v1\?([^#]*)$/.exec(raw);
  if (!match || /[\u0000-\u001f\u007f]/.test(raw)) throw new Error("Invalid pair URI");
  const query = new Map<string, string>();
  for (const entry of match[1]!.split("&")) {
    if (!entry) continue;
    if (entry.includes(";")) throw new Error("Invalid pair URI query");
    const index = entry.indexOf("=");
    const key = decodeURIComponent((index < 0 ? entry : entry.slice(0, index)).replace(/\+/g, " "));
    const value = decodeURIComponent((index < 0 ? "" : entry.slice(index + 1)).replace(/\+/g, " "));
    if (query.has(key)) throw new Error("Duplicate pair URI field");
    query.set(key, value);
  }
  if (query.size !== 5 || ["relay", "host", "pk", "code", "name"].some((key) => !query.has(key))) throw new Error("Invalid pair URI query");
  const pair: PairURI = {
    relayURL: validateRelayURL(query.get("relay")!), hostID: query.get("host")!,
    hostPublicKey: decodeBase64URL(query.get("pk")!, 32), pairingCode: query.get("code")!, hostName: query.get("name")!,
  };
  requireID(pair.hostID);
  requireID(pair.pairingCode);
  requireUnicode(pair.hostName);
  validatePublicKey(pair.hostPublicKey);
  return pair;
}

export async function buildPairingClientBlob(hostPublicKey: Uint8Array, hostID: string, code: string, payload: PairingClientPayload, deterministic: { ephemeralPrivateKey?: Uint8Array; nonce?: Uint8Array } = {}): Promise<string> {
  requireID(hostID);
  requireID(code);
  if (payload.deviceKind !== "pwa" && payload.deviceKind !== "desktop") throw new Error("Invalid pairing device kind");
  requireUnicode(payload.deviceLabel);
  decodeBase64URL(payload.nonce, 16);
  validatePublicKey(payload.devicePublicKey);
  const ephemeral = generateX25519KeyPair(deterministic.ephemeralPrivateKey);
  const nonce = deterministic.nonce ?? globalThis.crypto.getRandomValues(new Uint8Array(24));
  const key = await deriveSharedKey(ephemeral.privateKey, hostPublicKey, `${hostID}:${code}`, clientInfo);
  const plaintext = wireJSON({ v: 1, device_pub: encodeBase64URL(payload.devicePublicKey), device_label: payload.deviceLabel, device_kind: payload.deviceKind, nonce: payload.nonce });
  const ct = sealWire(key, nonce, plaintext, encoder.encode(`${clientInfo}:${hostID}:${code}`));
  const blob = encodeBase64URL(wireJSON({ v: 1, eph_pub: encodeBase64URL(ephemeral.publicKey), ct }));
  if (blob.length > MAX_ENCODED_ENVELOPE_BYTES) throw new Error("Oversized pairing blob");
  return blob;
}

export async function openPairingHostReply(devicePrivateKey: Uint8Array, hostPublicKey: Uint8Array, hostID: string, code: string, clientNonce: string, blob: string): Promise<PairingHostReply> {
  requireID(hostID);
  requireID(code);
  decodeBase64URL(clientNonce, 16);
  const context = `${hostID}:${code}:${clientNonce}`;
  const key = await deriveSharedKey(devicePrivateKey, hostPublicKey, context, replyInfo);
  const wire: unknown = JSON.parse(decoder.decode(openWire(key, blob, encoder.encode(`${replyInfo}:${context}`))));
  if (!wire || typeof wire !== "object") throw new Error("Invalid host reply payload");
  const reply = wire as Record<string, unknown>;
  if (reply.v !== 1 || reply.host_id !== hostID || typeof reply.host_name !== "string" || typeof reply.slot_id !== "string" || typeof reply.slot_token !== "string") throw new Error("Invalid host reply payload");
  requireRemoteSlot(reply.slot_id);
  requireUnicode(reply.host_name);
  decodeBase64URL(reply.slot_token, 32);
  return { hostID, hostName: reply.host_name, slotID: reply.slot_id, slotToken: reply.slot_token };
}

export function encodeWsAuthProtocol(token: string): string {
  requireUnicode(token);
  if (!token) throw new Error("Missing WebSocket authentication token");
  return `ws-auth.${encodeBase64URL(encoder.encode(token))}`;
}

export async function generateVapidKeyPair(): Promise<{ publicKey: string; privateKey: VapidPrivateJWK }> {
  const key = await globalThis.crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, ["sign", "verify"]);
  const [raw, jwk] = await Promise.all([
    globalThis.crypto.subtle.exportKey("raw", key.publicKey),
    globalThis.crypto.subtle.exportKey("jwk", key.privateKey),
  ]);
  if (jwk.kty !== "EC" || jwk.crv !== "P-256" || !jwk.x || !jwk.y || !jwk.d) throw new Error("Invalid VAPID private key");
  return { publicKey: encodeBase64URL(new Uint8Array(raw)), privateKey: { kty: "EC", crv: "P-256", x: jwk.x, y: jwk.y, d: jwk.d } };
}

export const generateVAPIDKeyPair = generateVapidKeyPair;
