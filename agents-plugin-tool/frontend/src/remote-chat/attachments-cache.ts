interface CachedURL { url: string; bytes: number; evicted(): void; }
/** Caps count every URL, but only released URLs may be evicted. */
export class AttachmentURLCache {
  private readonly entries = new Map<object, CachedURL>();
  // Separate release-order LRU avoids rescanning pinned entries under pressure.
  private readonly idle = new Map<object, CachedURL>();
  private bytes = 0;
  private readonly maxCount: number;
  private readonly maxBytes: number;
  constructor(maxCount = 24, maxBytes = 64 * 1024 * 1024) {
    this.maxCount = Math.max(1, maxCount); this.maxBytes = Math.max(1, maxBytes);
  }
  pin(key: object): void { this.idle.delete(key); }
  release(key: object): void {
    const entry = this.entries.get(key);
    if (!entry) return;
    this.idle.delete(key); this.idle.set(key, entry);
    this.trim();
  }
  /** New URLs already have a lease; even an oversized one stays pinned. */
  put(key: object, blob: Blob, evicted: () => void): string {
    this.delete(key);
    const url = URL.createObjectURL(blob);
    this.entries.set(key, { url, bytes: blob.size, evicted }); this.bytes += blob.size;
    this.trim();
    return url;
  }
  private trim(): void {
    while ((this.entries.size > this.maxCount || this.bytes > this.maxBytes) && this.idle.size) {
      this.delete(this.idle.keys().next().value!);
    }
  }
  delete(key: object): void {
    const entry = this.entries.get(key);
    if (!entry) return;
    this.entries.delete(key); this.idle.delete(key); this.bytes -= entry.bytes;
    URL.revokeObjectURL(entry.url); entry.evicted();
  }
  destroy(): void { for (const key of this.entries.keys()) this.delete(key); }
}
