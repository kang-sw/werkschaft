import { decode64, fail, hash } from "./account-records.js";

const fields = ["v", "type", "account_id", "pause_seq", "paused", "issuer"];
const exact = (value, names) => value !== null && typeof value === "object" && !Array.isArray(value) &&
  Object.keys(value).length === names.length && names.every(name => Object.hasOwn(value, name));

export function canonicalPause(record) {
  if (!exact(record, fields) || record.v !== 1 || record.type !== "mesh_pause" ||
    typeof record.account_id !== "string" || !/^[0-9a-f]{32}$/.test(record.account_id) ||
    !Number.isSafeInteger(record.pause_seq) || record.pause_seq <= 0 || typeof record.paused !== "boolean" ||
    typeof record.issuer !== "string" || !/^cert:[0-9a-f]{64}$/.test(record.issuer)) fail("invalid_record");
  return JSON.stringify(Object.fromEntries(fields.map(name => [name, record[name]])));
}
export async function pauseID(record) { return hash(canonicalPause(record)); }
export function signedPause(value) {
  if (!exact(value, ["record", "sig"])) fail("invalid_record");
  const record = JSON.parse(canonicalPause(value.record));
  decode64(value.sig, 64);
  return { record, sig: value.sig };
}
export async function verifyPause(roster, value, { client = false, highestSeq = 0 } = {}) {
  const signed = signedPause(value), record = signed.record;
  if (record.account_id !== roster.accountID) fail("account_mismatch");
  const cert = roster.certificate(record.issuer.slice(5));
  if (!cert) fail("unknown_issuer");
  const key = await crypto.subtle.importKey("raw", decode64(cert.record.ed25519_pub, 32), "Ed25519", false, ["verify"]);
  const bytes = new TextEncoder().encode("ws-remote-account-v1/record\n" + canonicalPause(record));
  if (!await crypto.subtle.verify("Ed25519", key, decode64(signed.sig, 64), bytes)) fail("invalid_signature");
  if (!cert.chain || ((!client || !record.paused) && cert.revoked)) fail("issuer_invalid");
  if (!record.paused && !cert.record.approver) fail("not_approver");
  if (client && record.pause_seq <= highestSeq) fail("stale_pause");
  return signed;
}
export const pauseFrame = pause => ({ type: pause.record.paused ? "mesh_paused" : "mesh_resumed", pause });
