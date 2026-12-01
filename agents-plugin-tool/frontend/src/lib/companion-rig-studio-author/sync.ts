/** One echo per submitted snapshot, correlated with its acknowledged pack revision. */
export function createStudioEchoGuard() {
  const pending = new Map<string, { revision?: string; done: Promise<void>; resolve(): void }>();
  const key = (name: string, clip: unknown) => name + ":" + JSON.stringify(clip);
  const revision = (value: string) => value.replace(/^"|"$/g, "");
  return {
    begin(name: string, clip: unknown) {
      // A pack's save queue submits one snapshot at a time. Retire missed old echoes.
      for (const [id, request] of pending) if (id.startsWith(name + ":")) { request.resolve(); pending.delete(id); }
      let resolve!: () => void;
      const done = new Promise<void>(finish => { resolve = finish; });
      pending.set(key(name, clip), { done, resolve });
    },
    settle(name: string, clip: unknown, rev?: string) {
      const id = key(name, clip), request = pending.get(id);
      if (!request) return;
      if (!rev) pending.delete(id);
      else request.revision = revision(rev);
      request.resolve();
    },
    async consume(name: string, clip: unknown, rev: string) {
      const id = key(name, clip), request = pending.get(id);
      if (!request) return false;
      // Source:'put' is shared by every window. Only the actual ACK identifies ours.
      await request.done;
      if (!request.revision || request.revision !== revision(rev) || pending.get(id) !== request) return false;
      pending.delete(id);
      return true;
    },
    clear() { for (const request of pending.values()) request.resolve(); pending.clear(); }
  };
}
