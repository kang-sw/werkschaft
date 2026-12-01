/** All callers share one drain, including saves queued while a request is pending. */
export function createStudioSaveQueue(batch: () => Promise<void>, dirty: () => boolean) {
  let pending: Promise<void> | undefined;
  return function flush(): Promise<void> {
    if (pending) return pending;
    pending = (async () => {
      while (dirty()) await batch();
    })().finally(() => { pending = undefined; });
    return pending;
  };
}
