/** A lookup starts before the relay fetch. The write stays bound to that
 * host, blob and purge generation even across a revoke followed by re-pair. */
export interface AttachmentCacheSlot {
  /** Untrusted relay ciphertext. Always open and check the descriptor hash. */
  readonly sealed?: ArrayBuffer;
  /** Discard a corrupt hit before retrying the relay. */
  corrupt(): Promise<void>;
  /** Only after successful decryption and SHA-256 verification. */
  put(sealed: ArrayBuffer): Promise<void>;
}

/** Best-effort per-mount cache. Storage failures resolve as misses or no-ops. */
export interface AttachmentDiskCache {
  lookup(hostId: string, blobId: string): Promise<AttachmentCacheSlot | undefined>;
  /** Fence outstanding slots synchronously, then remove stored ciphertext. */
  purgeHost(hostId: string): Promise<void>;
  clearAll(): Promise<void>;
  close(): void;
}
