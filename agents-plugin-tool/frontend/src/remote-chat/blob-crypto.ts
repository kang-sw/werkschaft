import { xchacha20poly1305 } from "@noble/ciphers/chacha.js";
export { encodeBase64URL, decodeBase64URL, sha256Hex } from "./crypto.ts";

export const ChunkSize = 65536;
export const TagSize = 16;
export const MaxAttachments = 8;
export const MaxPlaintext = 26214400;
export const MaxBlobBytes = sealedSize(MaxPlaintext);

export interface BlobKey { cek: Uint8Array; nonce: Uint8Array }

export function sealedSize(size: number): number {
  if (!Number.isSafeInteger(size) || size < 0 || size > MaxPlaintext) throw new Error("Invalid blob size");
  return size + TagSize * Math.max(1, Math.ceil(size / ChunkSize));
}

export function newBlobKey(): BlobKey {
  return { cek: crypto.getRandomValues(new Uint8Array(32)), nonce: crypto.getRandomValues(new Uint8Array(24)) };
}

export function newBlobID(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, "0")).join("");
}

function validateKey(key: BlobKey): void {
  if (key.cek.length !== 32 || key.nonce.length !== 24) throw new Error("Invalid blob key");
}

function chunkNonce(base: Uint8Array, index: number): Uint8Array {
  const nonce = new Uint8Array(base);
  // The maximum file has only 400 chunks, but keep the full uint64 framing.
  let value = BigInt(index);
  for (let i = 23; i >= 16; i--) {
    nonce[i] = nonce[i]! ^ Number(value & 255n);
    value >>= 8n;
  }
  return nonce;
}

export function sealBlob(plaintext: Uint8Array, key: BlobKey): Uint8Array {
  validateKey(key);
  const ciphertext = new Uint8Array(sealedSize(plaintext.length));
  const count = Math.max(1, Math.ceil(plaintext.length / ChunkSize));
  for (let i = 0; i < count; i++) {
    const chunk = plaintext.subarray(i * ChunkSize, (i + 1) * ChunkSize);
    const aad = new Uint8Array([i === count - 1 ? 1 : 0]);
    const sealed = xchacha20poly1305(key.cek, chunkNonce(key.nonce, i), aad).encrypt(chunk);
    ciphertext.set(sealed, i * (ChunkSize + TagSize));
  }
  return ciphertext;
}

export function openBlob(ciphertext: Uint8Array, key: BlobKey, size: number): Uint8Array {
  validateKey(key);
  if (ciphertext.length !== sealedSize(size)) throw new Error("Invalid blob length");
  const plaintext = new Uint8Array(size);
  const count = Math.max(1, Math.ceil(size / ChunkSize));
  for (let i = 0; i < count; i++) {
    const start = i * (ChunkSize + TagSize);
    const chunk = ciphertext.subarray(start, start + Math.min(ChunkSize, size - i * ChunkSize) + TagSize);
    const aad = new Uint8Array([i === count - 1 ? 1 : 0]);
    const opened = xchacha20poly1305(key.cek, chunkNonce(key.nonce, i), aad).decrypt(chunk);
    plaintext.set(opened, i * ChunkSize);
  }
  return plaintext;
}
