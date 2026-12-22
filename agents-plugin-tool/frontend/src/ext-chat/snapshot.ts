import { el, tr } from './api.ts';
import type { Conversation, Message, SendPayload } from './api.ts';
import { RoomPane } from './chat-view.ts';
import type { Attempt } from './chat-view.ts';
import type { ChatView } from './chat-view.ts';
import type { MailView } from './mail-view.ts';
import { detailPanel } from './detail-panel.ts';
import { mergeMessages } from './state.ts';
import type { RoomFilter } from './state.ts';

// Same-document remount fallback only (for example a transient target
// unregistration forces the controller to rebuild the view). Snapshots live
// in memory: nothing here is written to browser storage or sent anywhere.
// Ordinary live Dock/Float moves carry the same root element across and do
// not need these helpers.

export interface ComposerSnapshot {
  text: string; files: File[]; reply: string; replyText: string;
  broadcast: boolean; meta: Record<string, string>; dirty: boolean;
}
export interface AttemptSnapshot {
  payload: SendPayload; files: File[]; retryAt: number; error: string;
  inFlight: boolean; row?: Message;
}
export interface ThreadSnapshot {
  rootId: string; scroll: number[]; composer: ComposerSnapshot; attempts: AttemptSnapshot[];
}
export interface PaneSnapshot {
  roomId: string; room: Conversation; scroll: number[]; selectedMessage: string;
  composer: ComposerSnapshot; attempts: AttemptSnapshot[];
  openThread?: ThreadSnapshot; threads: ThreadSnapshot[]; dirty: boolean;
}
export interface ViewSnapshot {
  mail: boolean; dirty: boolean; selectedRoom: string; sidebarScroll: number;
  chatPane?: 'rooms' | 'timeline'; filter?: RoomFilter; searchText?: string;
  panes: PaneSnapshot[];
}

const splitMeta = (value: string): string[] => value.split(',').map(s => s.trim()).filter(Boolean);
const sameList = (a: readonly string[] | undefined, b: readonly string[]): boolean =>
  (a || []).length === b.length && (a || []).every((v, i) => v === b[i]);
const sameFiles = (a: readonly File[], b: readonly File[]): boolean =>
  a.length === b.length && a.every((f, i) => {
    const o = b[i]!;
    return f === o || (f.name === o.name && f.size === o.size && f.type === o.type && f.lastModified === o.lastModified);
  });

function composerSnapshot(pane: RoomPane): ComposerSnapshot {
  const composer = pane.composer;
  let text = composer.text.value;
  let files = [...composer.files];
  let reply = composer.reply;
  let replyText = reply ? (composer.context.firstElementChild?.textContent ?? '') : '';
  const meta: Record<string, string> = {};
  for (const [key, input] of composer.metaInputs) meta[key] = input.value;
  // While a send is in flight the composer still shows the submitted values;
  // the attempt snapshot carries them. Suppress the fields that belong to
  // that attempt so restoring does not resurrect them as a second draft,
  // while keeping anything changed afterwards (for example a fresh quote).
  // The attempt may live on another pane (mail composed in Inbox is routed
  // through Sent), so consult the originating composer's exact submitted
  // values first; the per-pane attempts below stay as the same-pane path.
  const pending = composer.pendingSubmit;
  if (pending) {
    if (text === pending.text) text = '';
    if (sameFiles(files, pending.files)) files = [];
    if (reply === pending.reply) { reply = ''; replyText = ''; }
    for (const [key, value] of Object.entries(pending.meta)) if ((meta[key] ?? '') === value) meta[key] = '';
  }
  if (composer.text.disabled) {
    for (const attempt of pane.attempts.values()) {
      const p = attempt.payload;
      if (text === p.text_md) text = '';
      if (sameFiles(files, attempt.files)) files = [];
      if (reply === (p.reply_to_ext_msg_id || '')) { reply = ''; replyText = ''; }
      const mm = p.mail_meta;
      if (mm && (meta['subject'] || '') === mm.subject && sameList(mm.to, splitMeta(meta['to'] || '')) &&
          sameList(mm.cc, splitMeta(meta['cc'] || '')) && sameList(mm.bcc, splitMeta(meta['bcc'] || '')) &&
          (meta['in_reply_to'] || '') === (mm.in_reply_to || '')) {
        for (const key of Object.keys(meta)) meta[key] = '';
      }
    }
  }
  const dirty = !!text.trim() || files.length > 0 || !!reply ||
    Object.entries(meta).some(([key, value]) => key !== 'in_reply_to' && !!value.trim());
  return { text, files, reply, replyText, broadcast: composer.broadcast, meta, dirty };
}

function clonePayload(p: SendPayload): SendPayload {
  const copy: SendPayload = { ...p };
  if (p.mail_meta) copy.mail_meta = { ...p.mail_meta, to: [...p.mail_meta.to], cc: p.mail_meta.cc ? [...p.mail_meta.cc] : undefined, bcc: p.mail_meta.bcc ? [...p.mail_meta.bcc] : undefined };
  return copy;
}

function attemptSnapshots(pane: RoomPane): AttemptSnapshot[] {
  const out: AttemptSnapshot[] = [];
  for (const attempt of pane.attempts.values()) {
    const row = pane.rows.find(m => m.client_msg_id === attempt.payload.client_msg_id);
    out.push({
      payload: clonePayload(attempt.payload), files: [...attempt.files],
      retryAt: attempt.retryAt, error: attempt.error,
      inFlight: row?.delivery_state === 'sending',
      row: row ? { ...row, mail_meta: row.mail_meta ? { ...row.mail_meta } : undefined } : undefined,
    });
  }
  return out;
}

function scrollTops(pane: RoomPane): number[] {
  if (pane.pendingScroll) return [...pane.pendingScroll];
  return pane.scrollers().map(host => pane.scroll.saved.find(s => s.host === host)?.top ?? host.scrollTop);
}

function threadSnapshot(pane: RoomPane): ThreadSnapshot {
  return { rootId: pane.options.thread!, scroll: scrollTops(pane), composer: composerSnapshot(pane), attempts: attemptSnapshots(pane) };
}
const threadDirty = (t: ThreadSnapshot): boolean => t.composer.dirty || t.attempts.length > 0;
const entryDirty = (p: PaneSnapshot): boolean => p.dirty;

export function captureView(view: ChatView | MailView): ViewSnapshot {
  const panes: PaneSnapshot[] = [];
  for (const [roomId, pane] of view.panes) {
    const composer = composerSnapshot(pane);
    const attempts = attemptSnapshots(pane);
    const threads = [...pane.threads.values()].map(threadSnapshot);
    const openThread = pane.threadPane ? threadSnapshot(pane.threadPane) : undefined;
    const selectedMessage = (pane as { selectedMessage?: string }).selectedMessage ?? '';
    panes.push({
      roomId, room: { ...pane.options.room }, scroll: scrollTops(pane), selectedMessage,
      composer, attempts, openThread, threads,
      dirty: composer.dirty || attempts.length > 0 || threads.some(threadDirty) || (openThread ? threadDirty(openThread) : false),
    });
  }
  const chat = view.mail ? null : view as ChatView;
  return {
    mail: view.mail,
    dirty: panes.some(entryDirty),
    selectedRoom: view.selected,
    sidebarScroll: view.scroll.saved.find(s => s.host === view.sidebar)?.top ?? view.sidebar.scrollTop,
    chatPane: chat?.chatPane, filter: chat?.filter, searchText: chat?.searchText,
    panes,
  };
}

function restoredRow(view: ChatView | MailView, snap: AttemptSnapshot, payload: SendPayload): Message {
  if (snap.row) {
    return {
      ...snap.row, conversation_ext_id: payload.conversation_ext_id, delivery_state: 'failed',
      delivery_error: snap.inFlight ? (snap.error || snap.row.delivery_error || '') : snap.row.delivery_error,
      mail_meta: payload.mail_meta ? { ...payload.mail_meta } : snap.row.mail_meta,
    };
  }
  const now = Date.now();
  return {
    plugin_id: view.options.plugin, workspace_ext_id: view.options.workspace,
    conversation_ext_id: payload.conversation_ext_id, client_msg_id: payload.client_msg_id,
    ext_msg_id: 'pending:' + payload.client_msg_id, delivery_state: 'failed', delivery_error: snap.error,
    ts_ms: now, sort_key: String(now).padStart(20, '0'), sender_ext_id: '',
    text_md: payload.text_md, plain_fallback: payload.text_md, ext_tags_json: '',
    thread_root_id: payload.thread_root_id || '', thread_broadcast: !!payload.thread_broadcast,
    reply_to_ext_msg_id: payload.reply_to_ext_msg_id || '', deleted_at_ms: 0, mail_meta: payload.mail_meta,
  } as Message;
}

function applyAttempts(view: ChatView | MailView, pane: RoomPane, snaps: readonly AttemptSnapshot[]): void {
  const rows: Message[] = [];
  for (const snap of snaps) {
    const id = snap.payload.client_msg_id;
    // A committed echo already loaded proves delivery: no phantom attempt.
    if (pane.rows.some(m => m.delivery_state === 'committed' && m.client_msg_id === id)) continue;
    const payload = clonePayload(snap.payload);
    const attempt: Attempt = {
      payload, files: [...snap.files],
      // An attempt captured mid-flight has an unknown outcome on the new
      // view: restore it as immediately retryable with the same client id.
      // Retry (or the load-time echo) reconciles it by that id.
      retryAt: snap.inFlight ? 0 : snap.retryAt, error: snap.error,
    };
    pane.attempts.set(id, attempt);
    rows.push(restoredRow(view, snap, payload));
  }
  if (rows.length) pane.rows = mergeMessages(pane.rows, rows);
}

function applyComposer(pane: RoomPane, snap: ComposerSnapshot): void {
  pane.composer.restoreDraft(snap.text, snap.files, snap.reply, snap.replyText, snap.broadcast, snap.meta);
}

function applyScroll(pane: RoomPane, tops: readonly number[]): void {
  pane.pendingScroll = [...tops];
  pane.scroll.saved = pane.scrollers().map((host, i) => ({ host, top: tops[i] ?? host.scrollTop }));
  // Rows already rendered: put the offsets back now. Otherwise the first
  // load applies them after rendering (see RoomPane.load).
  if (!pane.suspended && pane.list.nodes.size) { pane.scroll.restore(); pane.pendingScroll = null; }
}

function projectRestored(pane: RoomPane): void {
  if (pane.suspended || pane.disposed) return;
  // A mail reader must not project before its rows arrive: projecting an
  // empty page would reset the restored selection.
  if ('selectedMessage' in pane && !pane.rows.some(m => m.delivery_state === 'committed')) return;
  pane.render();
}

function applyPaneState(view: ChatView | MailView, pane: RoomPane, snap: PaneSnapshot): void {
  if ('selectedMessage' in pane) (pane as unknown as { selectedMessage: string }).selectedMessage = snap.selectedMessage;
  applyComposer(pane, snap.composer);
  applyAttempts(view, pane, snap.attempts);
  applyScroll(pane, snap.scroll);
}

function restoreThread(view: ChatView | MailView, parent: RoomPane, snap: ThreadSnapshot, open: boolean, parentActive: boolean): void {
  let thread = parent.threadPane?.options.thread === snap.rootId ? parent.threadPane : parent.threads.get(snap.rootId);
  if (!thread) {
    thread = new RoomPane({
      ...parent.options, thread: snap.rootId,
      settled: () => { parent.pruneThreads(); parent.options.settled?.(); },
    }, false);
  }
  applyComposer(thread, snap.composer);
  applyAttempts(view, thread, snap.attempts);
  applyScroll(thread, snap.scroll);
  if (open) {
    if (parent.threadPane === thread) return;
    // Only a thread that is visible right now opens through the live panel
    // (and loads). Every other open thread gets the same panel structure
    // built off-document, so merely restoring an inactive room's thread
    // loads nothing; selecting the room later activates it in place.
    if (parentActive && view.pane === parent && parent.host.parentElement) {
      parent.threads.set(snap.rootId, thread);
      parent.openThread(snap.rootId);
    } else {
      // The room itself is inactive and detached: build the same detail
      // panel structure off-document so picking the room later shows the
      // thread exactly as a room switch would have kept it.
      parent.threads.delete(snap.rootId);
      parent.threadPane = thread;
      const panel = detailPanel(el('div'), tr('js.extchat.thread'), () => parent.closeThread(), parent.threadHost);
      panel.body.append(thread.host);
      parent.threadHost.remove();
    }
  } else {
    parent.threads.set(snap.rootId, thread);
    if (parent.threadPane === thread) parent.closeThread();
  }
}

function ensureRootPane(view: ChatView | MailView, roomId: string, room: Conversation): RoomPane | null {
  const existing = view.panes.get(roomId) as RoomPane | undefined;
  if (existing) return existing;
  if (view.mail) return (view as MailView).getPane(roomId) as unknown as RoomPane | null;
  const pane = new RoomPane({ ...view.options, room, settled: () => view.settled() }, false);
  (view.panes as Map<string, RoomPane>).set(roomId, pane);
  return pane;
}

export function restoreView(view: ChatView | MailView, snapshot: ViewSnapshot): void {
  if (view.disposed || !snapshot) return;
  const chat = view.mail ? null : view as ChatView;
  if (chat) {
    if (snapshot.chatPane) chat.chatPane = snapshot.chatPane;
    if (snapshot.filter) chat.filter = snapshot.filter;
    if (snapshot.searchText !== undefined) { chat.searchText = snapshot.searchText; chat.search.value = snapshot.searchText; }
  }
  const restored = new Map<string, RoomPane>();
  let orphanRestored = false;
  for (const entry of snapshot.panes) {
    let room = view.rooms.find(c => c.conversation_ext_id === entry.roomId);
    if (!room) {
      // Clean state for a room that no longer exists is dropped, not
      // resurrected. Dirty state stays reachable as an archived orphan,
      // mirroring PaneView.update's handling of departed draft rooms.
      if (!entryDirty(entry)) continue;
      room = { ...entry.room, is_archived: true };
      view.rooms.push(room);
      view.orphans.add(entry.roomId);
      orphanRestored = true;
    }
    const pane = ensureRootPane(view, entry.roomId, room);
    if (!pane) continue;
    applyPaneState(view, pane, entry);
    for (const thread of entry.threads) restoreThread(view, pane, thread, false, entry.roomId === snapshot.selectedRoom);
    if (entry.openThread) restoreThread(view, pane, entry.openThread, true, entry.roomId === snapshot.selectedRoom);
    if (!pane.suspended && view.pane !== pane) pane.setActive(false);
    projectRestored(pane);
    restored.set(entry.roomId, pane);
  }
  const activePane = snapshot.selectedRoom ? restored.get(snapshot.selectedRoom) : undefined;
  if (activePane) {
    if (view.selected !== snapshot.selectedRoom || view.pane !== activePane) {
      // Activating through the view's own pick/select attaches the pane and
      // refreshes the room list; inactive panes above stay suspended and
      // load nothing.
      if (view.mail) (view as MailView).pick(snapshot.selectedRoom);
      else (view as ChatView).select(snapshot.selectedRoom);
    } else if (chat) chat.layout();
    else view.activate();
  } else {
    if (orphanRestored) view.refreshRooms();
    if (chat && view.pane) chat.layout();
  }
  view.scroll.saved = [{ host: view.sidebar, top: snapshot.sidebarScroll }];
  if (!view.suspended) view.scroll.restore();
}
