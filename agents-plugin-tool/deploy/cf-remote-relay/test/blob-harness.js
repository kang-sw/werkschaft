import assert from "node:assert/strict";

// FixedLengthStream is a Workers API. Keep it in the harness, with the same
// known-length requirement that R2 imposes on streamed puts.
const lengths = new WeakMap();
export class MockFixedLengthStream {
  constructor(length) {
    let received = 0;
    const stream = new TransformStream({
      transform(chunk, controller) {
        received += chunk.byteLength;
        if (received > length) throw new TypeError("too many bytes");
        controller.enqueue(chunk);
      },
      flush() {
        if (received !== length) throw new TypeError("too few bytes");
      },
    });
    this.readable = stream.readable;
    this.writable = stream.writable;
    lengths.set(this.readable, length);
  }
}

export class MockR2 {
  constructor() {
    this.objects = new Map();
    this.puts = 0;
    this.gets = 0;
    this.deletes = [];
  }
  metadata(key, object) {
    return { key, size: object.bytes.byteLength, uploaded: new Date(object.uploaded),
      customMetadata: structuredClone(object.customMetadata) };
  }
  async head(key) {
    const object = this.objects.get(key);
    return object ? this.metadata(key, object) : null;
  }
  async put(key, body, options = {}) {
    this.puts++;
    assert.ok(body instanceof ReadableStream, "blob writes stay streamed");
    assert.ok(lengths.has(body), "R2 requires a stream with a known length");
    assert.equal(options.onlyIf?.get("If-None-Match"), "*", "atomic create-only write");
    if (this.objects.has(key)) return null;
    const bytes = new Uint8Array(await new Response(body).arrayBuffer());
    assert.equal(bytes.byteLength, lengths.get(body), "fixed stream enforces size");
    // Recheck after reading: a concurrent put may have committed first.
    if (this.objects.has(key)) return null;
    const object = { bytes, uploaded: new Date(Date.now()), customMetadata: structuredClone(options.customMetadata ?? {}) };
    this.objects.set(key, object);
    return this.metadata(key, object);
  }
  async get(key) {
    this.gets++;
    const object = this.objects.get(key);
    if (!object) return null;
    const bytes = object.bytes.slice();
    let offset = 0;
    const body = new ReadableStream({
      pull(controller) {
        if (offset === bytes.length) { controller.close(); return; }
        const end = Math.min(bytes.length, offset + 65536);
        controller.enqueue(bytes.subarray(offset, end));
        offset = end;
      },
    });
    return { ...this.metadata(key, object), body };
  }
  async delete(key) { this.deletes.push(key); this.objects.delete(key); }
}
