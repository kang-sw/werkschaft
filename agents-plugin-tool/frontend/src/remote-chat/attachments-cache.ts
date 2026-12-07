interface CachedURL { url: string; bytes: number; evicted(): void; }
/** Hard count/byte caps include visible entries; eviction tells their views to drop the URL. */
export class AttachmentURLCache {
  private readonly entries = new Map<string, CachedURL>();
  private bytes = 0;
  private readonly maxCount: number;
  private readonly maxBytes: number;
  constructor(maxCount = 24, maxBytes = 64 * 1024 * 1024) {
    this.maxCount = Math.max(1, maxCount); this.maxBytes = Math.max(1, maxBytes);
  }
  touch(key: string): void {
    const entry = this.entries.get(key);
    if (entry) { this.entries.delete(key); this.entries.set(key, entry); }
  }
  put(key: string, blob: Blob, evicted: () => void): string | undefined {
    this.delete(key);
    if (blob.size > this.maxBytes) return;
    while (this.entries.size >= this.maxCount || this.bytes + blob.size > this.maxBytes) this.delete(this.entries.keys().next().value!);
    const url = URL.createObjectURL(blob);
    this.entries.set(key, { url, bytes: blob.size, evicted }); this.bytes += blob.size;
    return url;
  }
  delete(key: string): void {
    const entry = this.entries.get(key);
    if (!entry) return;
    this.entries.delete(key); this.bytes -= entry.bytes;
    URL.revokeObjectURL(entry.url); entry.evicted();
  }
  destroy(): void { for (const key of [...this.entries.keys()]) this.delete(key); }
}
