import { startBlobWorker } from '../../lib/offscreen-worker.ts';
import type { Look } from './place.ts';
import type { PlaceCommand, PlaceMessage, PlaceReply } from './search.ts';

/** How long a search may take to be released before its worker is stopped anyway. */
export const placeReleaseMs = 5000;

/**
 * Reads places in a worker of its own. Looks and saved places share one row of
 * generations, whole numbers from 1 that only grow. Any other one throws. Each
 * replaces what was asked for before, of which nothing more is received.
 *
 * A look brings a sketch and waits. It is completed and saved only once settled,
 * which can be said right after the look. A saved place needs no settling.
 */
export type PlaceSearch = {
  look(look: Look): void;
  /** Has no effect unless this is still the current look. */
  settle(generation: number): void;
  catalog(): void;
  saved(id: string, generation: number): void;
  /**
   * Both stop all work, release the search and end the worker, and nothing is
   * received or done afterwards. They resolve in any case, at the latest after
   * placeReleaseMs. A search that could not be released ends by itself.
   */
  abort(): Promise<void>;
  close(): Promise<void>;
};

/** Starts the worker and nothing else. Rejects if the page cannot run one. */
export async function startPlaceSearch(win: Window, receive: (message: PlaceMessage) => void): Promise<PlaceSearch> {
  const { default: source } = await import('./worker-source.ts');
  return connectPlaceSearch(win, source, receive);
}

/** The same with a given worker script. */
export function connectPlaceSearch(win: Window, source: string, receive: (message: PlaceMessage) => void): PlaceSearch {
  const started = startBlobWorker(win, source, 'scenery-place');
  if (!started) throw new Error('the place search could not start its worker');
  const { worker } = started;
  let latest = 0, failed = false, ending: Promise<void> | undefined, release = () => {};

  const send = (command: PlaceCommand) => worker.postMessage(command);
  const fail = (generation: number) =>
    receive({ type: 'error', message: 'the worker of the place search has failed', ...(generation > 0 ? { generation } : {}) });

  worker.onmessage = ({ data }: MessageEvent<PlaceReply>) => {
    if (data.type === 'ended') release();
    else if (!ending && !failed && isCurrent(data)) receive(data);
  };
  worker.onerror = worker.onmessageerror = () => {
    if (failed) return;
    failed = true;
    started.terminate();
    if (ending) release();
    else fail(latest);
  };

  /** A message can already be on its way when the page moves on. */
  function isCurrent(message: PlaceMessage): boolean {
    switch (message.type) {
      case 'sketch': return message.sketch.generation === latest;
      case 'complete': return message.place.generation === latest;
      case 'error': return message.generation === undefined || message.generation === latest;
      default: return true;
    }
  }

  function ask(generation: number, command: PlaceCommand): void {
    if (ending) return;
    if (!Number.isSafeInteger(generation) || generation <= latest) throw new RangeError('the generation is not a whole number above the last one');
    if (!failed) send(command);
    latest = generation;
    // The caller gets the answer after this call, as always.
    if (failed) queueMicrotask(() => { if (!ending && generation === latest) fail(generation); });
  }

  function end(type: 'abort' | 'close'): Promise<void> {
    return ending ??= new Promise(resolve => {
      if (failed) return resolve();
      const timer = win.setTimeout(() => release(), placeReleaseMs);
      release = () => {
        win.clearTimeout(timer);
        started!.terminate();
        resolve();
      };
      send({ type });
    });
  }

  return {
    look: look => ask(look.generation, { type: 'look', look }),
    settle: generation => { if (!ending && !failed) send({ type: 'settle', generation }); },
    catalog: () => {
      if (ending) return;
      if (failed) queueMicrotask(() => { if (!ending) fail(0); });
      else send({ type: 'catalog' });
    },
    saved: (id, generation) => ask(generation, { type: 'saved', id, generation }),
    abort: () => end('abort'),
    close: () => end('close'),
  };
}
