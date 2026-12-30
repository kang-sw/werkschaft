// Opens the cards an agent asked for with ws/session.open_card
// (window.WsCardOpen). In-root opens wait here for the card framework.
// Outside requests stay on the server until a local owner decides.
import { createConfirmations, type ConfirmHost, type ConfirmRequest } from './lib/card-open-confirm.ts';

interface Card {
  _deferredOpen?: boolean;
  el?: HTMLElement;
}
interface CardHost extends ConfirmHost {
  WsCards?: { bound(): boolean };
  WsPreview?: { open(path: string, options: PreviewOptions): Card | null };
  WsFiles?: { open(location: { dir: string; root?: string }, options: ExplorerOptions): Card | null };
}
export interface PreviewOptions { keep: true; quiet: true; show: boolean; out?: true; line?: number }
export interface ExplorerOptions { reuse: true; show: boolean }
export type CardOpenRequest =
  | ConfirmRequest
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
  if (kind === 'confirm') {
    if (!/^[a-zA-Z0-9_-]{1,128}$/.test(id) || Object.keys(raw).length !== 3) return null;
    return { id, kind, focus };
  }
  if (kind === 'explorer') return relative(dir) ? { id, kind, dir, focus } : null;
  if (kind !== 'preview' || !path || !relative(path)) return null;
  if (line === undefined) return { id, kind, path, focus };
  return typeof line === 'number' && Number.isSafeInteger(line) && line > 0 ? { id, kind, path, line, focus } : null;
}

export function createCardOpen(host: () => CardHost) {
  const seen = new Set<string>();
  let held: { session: string; request: CardOpenRequest }[] = [];

  let active = (_session: string) => true;

  function remember(id: string) {
    seen.add(id);
    if (seen.size > SEEN_LIMIT) seen.delete(seen.values().next().value!);
  }

  const confirmations = createConfirmations(host, (target, show) => {
    const { WsPreview, WsFiles } = host();
    const path = target.resolved_path;
    const card = target.target_kind === 'dir'
      ? WsFiles?.open({ root: path, dir: '' }, { reuse: true, show })
      : WsPreview?.open(path, { out: true, keep: true, quiet: true, show, ...(target.line && { line: target.line }) });
    card?.el?.setAttribute('data-ws-dom-exclude', '1');
  }, remember);

  function reset(): void {
    // A new stream may replay *pending* confirmations. Only the server knows
    // which survived a visit to another session or a decision in another tab.
    confirmations.reset();
    held = held.filter(item => item.request.kind !== 'confirm');
  }

  function show(session: string, request: CardOpenRequest): void {
    if (request.kind === 'confirm') {
      confirmations.show(request, () => active(session) && !!host().WsCards?.bound());
      return;
    }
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
  function flush(session: string, pending: boolean, isActive?: (session: string) => boolean): void {
    if (isActive) active = isActive;
    if (pending || !held.length || !host().WsCards?.bound()) return;
    const ready = (item: typeof held[number]) =>
      item.session === session && (item.request.kind !== 'confirm' || active(session));
    const batch = held.filter(ready);
    held = held.filter(item => !ready(item));
    for (const { request } of batch) {
      // One card that fails to open must not cost the others. Errors can contain paths.
      try { show(session, request); } catch { console.error('card-open failed'); }
    }
  }

  // Deduplicate queued and loading prompts separately from completed opens.
  function receive(session: string, raw: unknown, pending: boolean): void {
    const request = parseCardOpen(raw);
    if (!request || seen.has(request.id)) return;
    if (request.kind === 'confirm') {
      if (!session || held.some(item => item.request.id === request.id)) return;
    } else remember(request.id);
    held.push({ session, request });
    if (held.length > HELD_LIMIT) held.shift();
    flush(session, pending);
  }

  return { receive, flush, reset };
}

export const { receive, flush, reset } = createCardOpen(() => window as unknown as CardHost);
