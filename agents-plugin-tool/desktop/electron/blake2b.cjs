'use strict';
// Unkeyed BLAKE2b-512 (RFC 7693) in plain JavaScript, ported from
// internal/wsruntimeupdate/blake2b.go. Electron links BoringSSL, whose
// node:crypto has no 'blake2b512' digest ("Digest method not supported"), yet
// minisign's prehashed ("ED") signatures sign exactly this digest. 64-bit words
// are (low, high) uint32 pairs; no BigInt on the hot path.

const IV = Int32Array.from([
  0xf3bcc908, 0x6a09e667, 0x84caa73b, 0xbb67ae85, 0xfe94f82b, 0x3c6ef372, 0x5f1d36f1, 0xa54ff53a,
  0xade682d1, 0x510e527f, 0x2b3e6c1f, 0x9b05688c, 0xfb41bd6b, 0x1f83d9ab, 0x137e2179, 0x5be0cd19,
]);

const SIGMA = [
  [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15],
  [14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3],
  [11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4],
  [7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8],
  [9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13],
  [2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9],
  [12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11],
  [13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10],
  [6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5],
  [10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0],
  [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15],
  [14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3],
];
// Message word offsets into the (low, high) pair array, flattened.
const SIGMA2 = Uint8Array.from(SIGMA.flat().map(i => i * 2));

const BLOCK = 128;
const TWO32 = 0x100000000;

// The mixing function G on pair offsets a, b, c, d of v with message words
// x, y. Everything stays int32 (V8 small integers): a 64-bit add carries
// ((x & y) | ((x | y) & ~sum)) >>> 31 out of the low words.
function g(v, m, a, b, c, d, x, y) {
  let al = v[a], ah = v[a + 1], bl = v[b], bh = v[b + 1];
  let cl = v[c], ch = v[c + 1], dl = v[d], dh = v[d + 1];
  let t, u, xl, xh;
  // a = a + b + x
  t = (al + bl) | 0; ah = (ah + bh + (((al & bl) | ((al | bl) & ~t)) >>> 31)) | 0;
  u = m[x]; al = (t + u) | 0; ah = (ah + m[x + 1] + (((t & u) | ((t | u) & ~al)) >>> 31)) | 0;
  // d = (d ^ a) >>> 32
  xl = dl ^ al; dl = dh ^ ah; dh = xl;
  // c = c + d
  t = (cl + dl) | 0; ch = (ch + dh + (((cl & dl) | ((cl | dl) & ~t)) >>> 31)) | 0; cl = t;
  // b = (b ^ c) >>> 24
  xl = bl ^ cl; xh = bh ^ ch;
  bl = (xl >>> 24) | (xh << 8); bh = (xh >>> 24) | (xl << 8);
  // a = a + b + y
  t = (al + bl) | 0; ah = (ah + bh + (((al & bl) | ((al | bl) & ~t)) >>> 31)) | 0;
  u = m[y]; al = (t + u) | 0; ah = (ah + m[y + 1] + (((t & u) | ((t | u) & ~al)) >>> 31)) | 0;
  // d = (d ^ a) >>> 16
  xl = dl ^ al; xh = dh ^ ah;
  dl = (xl >>> 16) | (xh << 16); dh = (xh >>> 16) | (xl << 16);
  // c = c + d
  t = (cl + dl) | 0; ch = (ch + dh + (((cl & dl) | ((cl | dl) & ~t)) >>> 31)) | 0; cl = t;
  // b = (b ^ c) >>> 63, i.e. a left rotation by one
  xl = bl ^ cl; xh = bh ^ ch;
  bl = (xl << 1) | (xh >>> 31); bh = (xh << 1) | (xl >>> 31);
  v[a] = al; v[a + 1] = ah; v[b] = bl; v[b + 1] = bh;
  v[c] = cl; v[c + 1] = ch; v[d] = dl; v[d + 1] = dh;
}

// Compresses the 128-byte block at bytes[offset] into h; count is the total
// byte count so far (below 2**53, so the counter's upper word stays zero).
function compress(h, v, m, bytes, offset, count, last) {
  for (let i = 0, o = offset; i < 32; i++, o += 4) {
    m[i] = bytes[o] | (bytes[o + 1] << 8) | (bytes[o + 2] << 16) | (bytes[o + 3] << 24);
  }
  for (let i = 0; i < 16; i++) { v[i] = h[i]; v[i + 16] = IV[i]; }
  v[24] ^= count | 0;
  v[25] ^= Math.floor(count / TWO32) | 0;
  if (last) { v[28] = ~v[28]; v[29] = ~v[29]; }
  for (let r = 0; r < 192; r += 16) {
    const s = SIGMA2;
    g(v, m, 0, 8, 16, 24, s[r], s[r + 1]);
    g(v, m, 2, 10, 18, 26, s[r + 2], s[r + 3]);
    g(v, m, 4, 12, 20, 28, s[r + 4], s[r + 5]);
    g(v, m, 6, 14, 22, 30, s[r + 6], s[r + 7]);
    g(v, m, 0, 10, 20, 30, s[r + 8], s[r + 9]);
    g(v, m, 2, 12, 22, 24, s[r + 10], s[r + 11]);
    g(v, m, 4, 14, 16, 26, s[r + 12], s[r + 13]);
    g(v, m, 6, 8, 18, 28, s[r + 14], s[r + 15]);
  }
  for (let i = 0; i < 16; i++) h[i] = h[i] ^ v[i] ^ v[i + 16];
}

function toBytes(data) {
  if (typeof data === 'string') return Buffer.from(data, 'utf8');
  if (data instanceof Uint8Array) return data;
  if (ArrayBuffer.isView(data)) return new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
  if (data instanceof ArrayBuffer) return new Uint8Array(data);
  throw new TypeError('blake2b512: data must be a string, Buffer, TypedArray or ArrayBuffer');
}

// Streaming digest with the createHash shape: update(data) -> this, digest().
class Blake2b512 {
  constructor() {
    this.h = IV.slice();
    this.h[0] ^= 0x01010040; // parameter block: depth 1, fanout 1, no key, 64-byte digest
    this.v = new Int32Array(32);
    this.m = new Int32Array(32);
    this.buffer = new Uint8Array(BLOCK);
    this.filled = 0;
    this.count = 0;
    this.done = false;
  }

  update(data) {
    if (this.done) throw new Error('blake2b512: digest already called');
    const bytes = toBytes(data);
    const length = bytes.length;
    let i = 0;
    // A block is compressed only once more input follows: the last one is final.
    while (i < length) {
      if (this.filled === BLOCK) {
        this.count += BLOCK;
        compress(this.h, this.v, this.m, this.buffer, 0, this.count, false);
        this.filled = 0;
      }
      if (this.filled === 0) {
        while (length - i > BLOCK) {
          this.count += BLOCK;
          compress(this.h, this.v, this.m, bytes, i, this.count, false);
          i += BLOCK;
        }
      }
      const take = Math.min(BLOCK - this.filled, length - i);
      this.buffer.set(bytes.subarray(i, i + take), this.filled);
      this.filled += take;
      i += take;
    }
    return this;
  }

  digest(encoding) {
    if (this.done) throw new Error('blake2b512: digest already called');
    this.done = true;
    this.count += this.filled;
    this.buffer.fill(0, this.filled);
    compress(this.h, this.v, this.m, this.buffer, 0, this.count, true);
    const out = Buffer.alloc(64);
    for (let i = 0; i < 16; i++) out.writeInt32LE(this.h[i], i * 4);
    return encoding ? out.toString(encoding) : out;
  }
}

// One-shot BLAKE2b-512 of data as a 64-byte Buffer.
function blake2b512(data) {
  return new Blake2b512().update(data).digest();
}

module.exports = { Blake2b512, blake2b512 };
