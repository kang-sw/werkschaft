/** One echo per submitted snapshot, correlated with its acknowledged pack revision. */
export function createStudioEchoGuard() {
  const pending = new Map<string, { revision?: string }>();
  const key = (name: string, clip: unknown) => name + ":" + JSON.stringify(clip);
  const revision = (value: string) => value.replace(/^"|"$/g, "");
  return {
    begin(name: string, clip: unknown) { pending.set(key(name, clip), {}); },
    settle(name: string, clip: unknown, rev?: string) {
      const id = key(name, clip), request = pending.get(id);
      if (!rev) pending.delete(id);
      else if (request) request.revision = revision(rev);
    },
    consume(name: string, clip: unknown, rev: string) {
      const id = key(name, clip), request = pending.get(id);
      if (!request || request.revision && request.revision !== revision(rev)) return false;
      pending.delete(id);
      return true;
    },
    clear() { pending.clear(); }
  };
}
