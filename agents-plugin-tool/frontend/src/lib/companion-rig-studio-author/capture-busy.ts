// Capture owns the evaluated rig until both renderer and live workspace have been restored.
let depth = 0;
const listeners = new Set<() => void>();
export function captureBusy(): boolean { return depth > 0; }
export function watchCaptureBusy(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}
export function beginCaptureBusy(): () => void {
  depth++;
  if (depth === 1) for (const listener of listeners) listener();
  let done = false;
  return () => {
    if (done) return;
    done = true; depth--;
    if (!depth) for (const listener of listeners) listener();
  };
}
