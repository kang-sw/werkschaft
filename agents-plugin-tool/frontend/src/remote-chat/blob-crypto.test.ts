import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import {
  ChunkSize, TagSize, MaxAttachments, MaxPlaintext, MaxBlobBytes,
  sealedSize, sealBlob, openBlob, newBlobKey, newBlobID,
  decodeBase64URL, encodeBase64URL, sha256Hex,
} from "./blob-crypto.ts";

interface Vector {
  size: number; cek: string; nonce: string;
  plaintext_hex?: string; ciphertext_hex?: string; ciphertext_sha256: string;
}
const vectors = JSON.parse(readFileSync(new URL("../../../internal/wsblob/testdata/vectors.json", import.meta.url), "utf8")) as { pattern: string; cases: Vector[] };
const pattern = (size: number) => Uint8Array.from({ length: size }, (_, i) => (i * 31 + 7) % 251);
const hex = (value: Uint8Array) => Buffer.from(value).toString("hex");

test("shared Go vectors pin every ciphertext byte and plaintext hash", async t => {
  assert.equal(vectors.cases.length, 6);
  for (const v of vectors.cases) {
    await t.test(String(v.size), async () => {
      const plain = v.plaintext_hex !== undefined ? new Uint8Array(Buffer.from(v.plaintext_hex, "hex")) : pattern(v.size);
      const key = { cek: decodeBase64URL(v.cek, 32), nonce: decodeBase64URL(v.nonce, 24) };
      assert.equal(plain.length, v.size);
      const sealed = sealBlob(plain, key);
      assert.equal(sealed.length, sealedSize(v.size));
      assert.equal(await sha256Hex(sealed), v.ciphertext_sha256);
      if (v.ciphertext_hex !== undefined) assert.equal(hex(sealed), v.ciphertext_hex);
      assert.deepEqual(openBlob(sealed, key, v.size), plain);
      assert.equal(await sha256Hex(plain), Buffer.from(await crypto.subtle.digest("SHA-256", new Uint8Array(plain))).toString("hex"));
    });
  }
});

test("final flag, nonce order, lengths and tags reject damaged blobs", () => {
  const key = newBlobKey();
  const sealed = sealBlob(pattern(200000), key);
  const block = ChunkSize + TagSize;
  assert.throws(() => openBlob(sealed.subarray(0, block), key, 200000));
  assert.throws(() => openBlob(sealed.subarray(0, block), key, ChunkSize));
  const swapped = sealed.slice();
  swapped.set(sealed.subarray(block, 2 * block));
  swapped.set(sealed.subarray(0, block), block);
  assert.throws(() => openBlob(swapped, key, 200000));
  const tampered = sealed.slice();
  tampered[10] = tampered[10]! ^ 1;
  assert.throws(() => openBlob(tampered, key, 200000));
  assert.throws(() => openBlob(sealed.subarray(0, sealed.length - 1), key, 200000));
  assert.throws(() => openBlob(new Uint8Array([...sealed, 0]), key, 200000));
  assert.throws(() => openBlob(sealed, key, 199999));
  assert.throws(() => openBlob(sealed, newBlobKey(), 200000));
});

test("limits, strict key encodings and random generation", () => {
  assert.equal(MaxAttachments, 8);
  assert.equal(MaxBlobBytes, 26220800);
  assert.equal(sealedSize(MaxPlaintext), MaxBlobBytes);
  assert.equal(sealedSize(0), 16);
  for (const size of [-1, 0.5, NaN, Infinity, MaxPlaintext + 1]) assert.throws(() => sealedSize(size));
  const key = newBlobKey();
  assert.equal(key.cek.length, 32);
  assert.equal(key.nonce.length, 24);
  assert.notDeepEqual(newBlobKey(), key);
  assert.match(newBlobID(), /^[0-9a-f]{32}$/);
  assert.notEqual(newBlobID(), newBlobID());
  assert.throws(() => sealBlob(new Uint8Array(MaxPlaintext + 1), key));
  assert.throws(() => sealBlob(new Uint8Array(), { ...key, cek: new Uint8Array(31) }));
  assert.throws(() => openBlob(new Uint8Array(16), { ...key, nonce: new Uint8Array(23) }, 0));
  const encoded = encodeBase64URL(key.cek);
  for (const value of [encoded + "=", encoded + "\n", "+" + encoded.slice(1), encoded.slice(1)]) assert.throws(() => decodeBase64URL(value, 32));
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
  const badBits = encoded.slice(0, 42) + alphabet[alphabet.indexOf(encoded[42]!) | 1];
  assert.throws(() => decodeBase64URL(badBits, 32));
});
