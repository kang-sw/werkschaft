export type StudioSaveScope = "v2" | "all";
/** One drain; explicit Save/chat promote an active v2 autosave to include legacy/calibration. */
export function createStudioSaveQueue(batch: (scope: StudioSaveScope) => Promise<void>, dirty: (scope: StudioSaveScope) => boolean) {
  let pending: Promise<void> | undefined, scope: StudioSaveScope = "v2";
  return function flush(requested: StudioSaveScope = "all"): Promise<void> {
    if (pending) { if (requested === "all") scope = "all"; return pending; }
    scope = requested;
    let succeed!: () => void, fail!: (error: unknown) => void;
    const completion = pending = new Promise<void>((resolve, reject) => { succeed = resolve; fail = reject; });
    void (async () => {
      try { while (dirty(scope)) await batch(scope); succeed(); }
      catch (error) { fail(error); }
      finally { pending = undefined; }
    })();
    return completion;
  };
}
