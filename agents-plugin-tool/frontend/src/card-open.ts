// Opens the cards an agent asked for with ws/session.open_card
// (window.WsCardOpen). The session stream hands over each card-open event; the
// server has already dropped the request, so an event that cannot be shown yet
// waits here until the page's card framework is mounted.

interface Card {
  _deferredOpen?: boolean;
}
interface CardHost {
  WsCards?: { bound(): boolean };
  WsPreview?: { open(path: string, options: PreviewOptions): Card | null };
  WsFiles?: { open(location: { dir: string }, options: ExplorerOptions): Card | null };
}
export interface PreviewOptions { keep: true; quiet: true; show: boolean; line?: number }
export interface ExplorerOptions { reuse: true; show: boolean }
export type CardOpenRequest =
  | { id: string; kind: 'preview'; path: string; line?: number; focus: boolean }
  | { id: string; kind: 'explorer'; dir: string; focus: boolean };

// SEEN_LIMIT and HELD_LIMIT are far above the 16 requests the server keeps for
// a session; the oldest entry goes first.
export const SEEN_LIMIT = 512;
export const HELD_LIMIT = 64;

// relative accepts a canonical path below the session root, or the root itself.
function relative(path: unknown): path is string {
  return typeof path === 'string' && !path.startsWith('/') && !path.split('/').includes('..');
}

// parseCardOpen returns null for anything that is not a card-open event.
export function parseCardOpen(raw: unknown): CardOpenRequest | null {
  if (!raw || typeof raw !== 'object') return null;
  const { request_id: id, kind, path, dir, line, focus } = raw as Record<string, unknown>;
  if (typeof id !== 'string' || !id || typeof focus !== 'boolean') return null;
  if (kind === 'explorer') return relative(dir) ? { id, kind, dir, focus } : null;
  if (kind !== 'preview' || !path || !relative(path)) return null;
  if (line === undefined) return { id, kind, path, focus };
  return typeof line === 'number' && Number.isSafeInteger(line) && line > 0 ? { id, kind, path, line, focus } : null;
}

export function createCardOpen(host: () => CardHost) {
  const seen = new Set<string>();
  let held: { session: string; request: CardOpenRequest }[] = [];

  function show(request: CardOpenRequest): void {
    const { WsPreview, WsFiles } = host();
    if (request.kind === 'explorer') {
      WsFiles?.open({ dir: request.dir }, { reuse: true, show: request.focus });
      return;
    }
    const options: PreviewOptions = { keep: true, quiet: true, show: request.focus };
    if (request.line) options.line = request.line;
    WsPreview?.open(request.path, options);
  }

  // flush opens what waits for session, in the order it came. pending tells
  // that the page is about to reload for new assets: it opens nothing then.
  function flush(session: string, pending: boolean): void {
    if (pending || !held.length || !host().WsCards?.bound()) return;
    const ready = held.filter((item) => item.session === session);
    held = held.filter((item) => item.session !== session);
    for (const { request } of ready) {
      // One card that fails to open must not cost the others.
      try { show(request); } catch (error) { console.error('card-open failed', error); }
    }
  }

  // receive takes one event of session's stream. Every request ID counts once
  // per page, also when a reconnected stream repeats it.
  function receive(session: string, raw: unknown, pending: boolean): void {
    const request = parseCardOpen(raw);
    if (!request || seen.has(request.id)) return;
    seen.add(request.id);
    if (seen.size > SEEN_LIMIT) seen.delete(seen.values().next().value!);
    held.push({ session, request });
    if (held.length > HELD_LIMIT) held.shift();
    flush(session, pending);
  }

  return { receive, flush };
}

export const { receive, flush } = createCardOpen(() => window as unknown as CardHost);
