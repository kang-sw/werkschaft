import { avatar, button, el, holdButton, icon, query, report, tr, userDirectory } from './api.ts';
import type { ChatAPI, Conversation, Limits, MembersResult, Message, SendPayload, User } from './api.ts';
import { attachmentNode, dragsFiles } from './attachments.ts';
import { byteCompare } from './capabilities.ts';
import { dropHint } from './composer.ts';
import { detailPanel } from './detail-panel.ts';
import { noteRoster } from './profiles.ts';
import { groupedMessage, localDayKey, messageKey } from './state.ts';
import type { KeyedList, RoomFilter } from './state.ts';
import { renderBody, unescapeText } from './wsext-render.ts';
import type { RenderContext } from './wsext-render.ts';
import { DATE_ONLY_OPTIONS } from '../conv-date-separator.ts';

// One formatter per UI language; building one per row is measurably slow.
let dayFormat: { lang: string | undefined; format: Intl.DateTimeFormat } | undefined;
export function dayLabel(ms: number): string {
  const lang = (window as unknown as { wsI18n?: { lang?: string } }).wsI18n?.lang || undefined;
  if (!dayFormat || dayFormat.lang !== lang) dayFormat = { lang, format: new Intl.DateTimeFormat(lang, DATE_ONLY_OPTIONS) };
  return dayFormat.format.format(ms);
}

// A date separator is anchored to the message it precedes, so a day that
// recurs in non-monotonic display order still gets a unique key.
export type TimelineRow = Message | { divider: true } | { dateMs: number; before: string };
// Message ids are arbitrary adapter strings, so every row kind has its own key
// prefix: no id can name a separator or the unread divider.
export const messageRowKey = (m: Message): string => 'msg:' + messageKey(m);
export const timelineKey = (row: TimelineRow): string => 'divider' in row ? 'unread' : 'dateMs' in row ? 'date:' + row.before : messageRowKey(row);
export interface Attempt { payload: SendPayload; files: File[]; retryAt: number; error: string }
export const you = (): string => tr("js.extchat.you");
export const clock = (ms: number): string => new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
// Compared for every loaded row on each render, where formatting is too slow.
export const minuteOf = (ms: number): number => Math.floor(ms / 60_000);
// One person's photo, or their initials. A room of several people has an icon.
export const roomPicture = (plugin: string, room: Conversation, person: User | undefined): Element => person || room.kind === 'dm'
  ? avatar(plugin, person?.display_name || room.display_name, person?.avatar_blob_id, person?.avatar_ext_ref) : icon(room.kind?.startsWith('channel_') ? 'network' : 'users');
export const pictureKey = (room: Conversation, person: User | undefined): unknown[] => [room.kind, person?.display_name || room.display_name, !!person, person?.avatar_blob_id, person?.avatar_ext_ref];
// A pending row has no sender id yet. Only the user's own messages are pending.
export const ownMessage = (m: Message): boolean => !!m.sender_is_self || !m.sender_ext_id && m.delivery_state !== 'committed';
// Where a row sits in its run: the first one carries the sender, and the last
// one of a minute carries the time.
export interface RowPlace { grouped: boolean; timed: boolean }

export function buildTimelineRows(source: readonly Message[], initialCursor: number, initialCursorID: string): TimelineRow[] {
  let divided = false, day = '';
  const rows: TimelineRow[] = [];
  for (const row of source) {
    const rowDay = localDayKey(row.ts_ms);
    if (rowDay && rowDay !== day) { day = rowDay; rows.push({ dateMs: row.ts_ms, before: messageKey(row) }); }
    if (!divided && (row.ts_ms > initialCursor || (row.ts_ms === initialCursor && byteCompare(row.ext_msg_id, initialCursorID) > 0)) && row.delivery_state === 'committed') {
      if (initialCursor > 0) rows.push({ divider: true });
      divided = true;
    }
    rows.push(row);
  }
  return rows;
}

export function computeRowPlaces(source: readonly Message[]): Map<string, RowPlace> {
  return new Map(source.map((m, i): [string, RowPlace] => {
    const next = source[i + 1];
    return [messageKey(m), { grouped: groupedMessage(source[i - 1], m), timed: !next || !groupedMessage(m, next) || minuteOf(next.ts_ms) !== minuteOf(m.ts_ms) }];
  }));
}

export function bindRoomDropZone(host: HTMLElement, depth: { get(): number; set(v: number): void }, onFiles: (files: File[]) => void): void {
  const end = (): void => { depth.set(0); delete host.dataset.dropping; };
  const over = (run: (e: DragEvent) => void) => (e: DragEvent): void => { if (!dragsFiles(e.dataTransfer)) return; e.preventDefault(); e.stopPropagation(); run(e); };
  host.ondragenter = over(() => { depth.set(depth.get() + 1); host.dataset.dropping = dropHint(); });
  host.ondragover = over(e => { e.dataTransfer!.dropEffect = 'copy'; });
  host.ondragleave = over(() => { const next = depth.get() - 1; depth.set(next); if (next <= 0) end(); });
  host.ondrop = over(e => { end(); onFiles(Array.from(e.dataTransfer!.files)); });
}

export type PrefKey = 'agent_read_opt_in' | 'allow_approval_mode' | 'pinned_local';

export function renderPrefControls(
  preferences: HTMLElement,
  room: Conversation,
  caps: ReadonlySet<string>,
  save: (b: HTMLButtonElement, k: PrefKey, show: (on: boolean) => void) => void,
): void {
  preferences.replaceChildren();
  for (const [k, label, hint] of [
    ['agent_read_opt_in', "js.extchat.agent_read", tr("js.extchat.agent_read_hint")],
    ['allow_approval_mode', "js.extchat.allow_approval", tr("js.extchat.allow_approval_hint")],
  ] as const) {
    const b = button('', () => save(b, k, show), 'ec-switch'), show = (on: boolean): void => { b.setAttribute('aria-checked', String(on)); b.title = hint + ' · ' + tr(on ? "js.dc.on" : "js.dc.off"); };
    b.setAttribute('role', 'switch'); b.append(el('span', 'ec-switch-label', tr(label)), el('i', 'ec-switch-track')); show(!!room[k]); preferences.append(b);
  }
  if (caps.has('pin')) {
    const b = button('', () => save(b, 'pinned_local', show), 'ec-icon-button ec-room-pin'), show = (on: boolean): void => { b.setAttribute('aria-pressed', String(on)); };
    b.title = tr("js.extchat.pin"); b.setAttribute('aria-label', b.title); b.append(icon('pin')); show(!!room.pinned_local); preferences.append(b);
  }
}

export interface MessageRowOptions {
  caps: ReadonlySet<string>;
  ctx: RenderContext;
  limits: Limits;
  thread: boolean;
  user: User | undefined;
  own: boolean;
  getAttempt(clientMsgId: string): Attempt | undefined;
}

export interface MessageRowCallbacks {
  onThread(id: string): void;
  onQuote(m: Message): void;
  onEdit(m: Message): void;
  onDelete(m: Message): void;
  onReact(m: Message, emoji: string): void;
  onRetry(attempt: Attempt): void;
  onDismiss(attempt: Attempt): void;
  onRetryButton(clientMsgId: string, btn: HTMLButtonElement): void;
}

export function renderMessageRow(m: Message, { grouped, timed }: RowPlace, opts: MessageRowOptions, cb: MessageRowCallbacks): HTMLElement {
  const { caps, ctx, limits, thread, user, own, getAttempt } = opts;
  const row = el('article', 'ec-message'); row.dataset.message = m.ext_msg_id;
  const name = m.sender_display_name || user?.display_name || m.sender_ext_id;
  if (grouped) row.classList.add('ec-msg-grouped'); if (own) row.classList.add('ec-msg-self');
  if (!grouped) {
    const head = el('div', 'ec-message-head'), label = own || !m.sender_ext_id ? you() : name, sender = m.sender_ext_id ? button(label, () => ctx.mention(m.sender_ext_id), 'ec-sender') : el('span', 'ec-sender', label); if (own && name) sender.title = name; head.append(sender);
    row.append(avatar(ctx.plugin, name || you(), m.sender_avatar_blob_id || user?.avatar_blob_id, m.sender_avatar_ext_ref || user?.avatar_ext_ref), head);
  }
  const line = el('div', 'ec-bubble-line'), stack = el('div', 'ec-bubble-stack'), bubble = el('div', 'ec-bubble'), time = el('time', 'ec-muted ec-message-time' + (timed ? '' : ' quiet'), clock(m.ts_ms)); time.title = new Date(m.ts_ms).toLocaleString();
  line.append(stack, time); row.append(line);
  if (m.deleted_at_ms) { bubble.classList.add('deleted'); bubble.append(el('span', 'ec-muted', tr("js.extchat.deleted"))); stack.append(bubble); return row; }
  if (m.reply_to_ext_msg_id) bubble.append(button([m.reply_preview?.sender_name, m.reply_preview?.snippet || tr("js.extchat.quote")].filter(Boolean).join(' · '), () => ctx.quote(m.reply_to_ext_msg_id), 'ec-quote'));
  if (m.text_md || !m.attachments?.length) bubble.append(renderBody(m.text_md, m.ext_tags_json, ctx));
  if (bubble.childElementCount) stack.append(bubble);
  for (const a of m.attachments || []) stack.append(attachmentNode(ctx.plugin, a, caps.has('attachments_in')));
  const acts = el('div', m.delivery_state === 'committed' ? 'ec-message-actions' : 'ec-delivery-actions'), meta = el('div', 'ec-message-meta');
  const action = (b: HTMLButtonElement, iconName: string): HTMLButtonElement => { const label = b.textContent || ''; b.title = label; b.setAttribute('aria-label', label); b.replaceChildren(icon(iconName)); return b; };
  if (m.delivery_state === 'committed') {
    if (caps.has('threads') && !thread) acts.append(action(button(tr("js.extchat.thread"), () => cb.onThread(m.ext_msg_id)), 'messages-square'));
    if (caps.has('quoted_replies')) acts.append(action(button(tr("js.extchat.quote"), () => cb.onQuote(m)), 'reply'));
    if (caps.has('edit')) acts.append(action(button(tr("js.extchat.edit"), () => cb.onEdit(m)), 'edit'));
    if (caps.has('delete')) acts.append(action(holdButton(tr("js.extchat.delete"), () => cb.onDelete(m)), 'trash'));
    if (caps.has('reactions')) {
      for (const r of m.reactions || []) meta.append(button(r.emoji + ' ' + r.count, () => cb.onReact(m, r.emoji), r.reacted_by_self ? 'ec-pill active' : 'ec-pill'));
      const react = el('select'); react.setAttribute('aria-label', tr("js.extchat.react")); react.append(el('option', '', tr("js.extchat.react")));
      for (const emoji of limits.supported_reactions?.length ? limits.supported_reactions : ['👍', '❤️', '✅']) { const op = el('option', '', emoji); op.value = emoji; react.append(op); }
      react.onchange = () => { if (react.selectedIndex > 0) cb.onReact(m, react.value); }; acts.append(react);
    }
    if (caps.has('read_receipts') && m.read_receipt) meta.append(el('small', 'ec-muted', tr("js.extchat.read_count", m.read_receipt.read_count)));
  } else {
    acts.append(el('small', 'ec-error', m.delivery_error || tr("js.extchat.sending")));
    const attempt = getAttempt(m.client_msg_id);
    if (m.delivery_state === 'failed' && attempt) {
      const retry = button(tr("js.extchat.retry"), () => cb.onRetry(attempt), 'ec-retry'); retry.disabled = attempt.retryAt > Date.now();
      cb.onRetryButton(m.client_msg_id, retry); acts.append(retry, holdButton(tr("js.extchat.dismiss"), () => cb.onDismiss(attempt)));
    }
  }
  if (meta.childElementCount) stack.append(meta); if (acts.childElementCount) stack.append(acts); return row;
}

export function openEditDialog(m: Message, onSave: (text: string) => Promise<void>, errorEl: HTMLElement): void {
  const dlg = el('dialog', 'ec-dialog'), input = el('textarea'); input.value = unescapeText(m.text_md); input.setAttribute('aria-label', tr("js.extchat.edit"));
  dlg.append(input, button(tr("js.extchat.save"), () => { void onSave(input.value).then(() => dlg.close()).catch(e => report(e, errorEl)); }), button(tr("js.extchat.close"), () => dlg.close())); dlg.onclose = () => dlg.remove(); document.body.append(dlg); dlg.showModal();
}

export function renderMemberRow(plugin: string, m: { ext_user_id: string; role: string }, user: User | undefined, open: () => void): HTMLElement {
  const name = user?.display_name || m.ext_user_id, row = button('', open, 'ec-member-row'), text = el('span', 'ec-member-text'), line = el('span', 'ec-member-line');
  if (user?.is_self) line.append(el('strong', '', you()), el('small', 'ec-muted ec-member-real', name)); else line.append(el('strong', '', name));
  if (m.role === 'owner' || m.role === 'admin') line.append(el('span', 'ec-role', m.role === 'owner' ? tr("js.extchat.role_owner") : tr("js.extchat.role_admin")));
  const detail = [user?.department, user?.title].filter(Boolean).join(' · '); text.append(line); if (detail) text.append(el('small', 'ec-muted ec-member-detail', detail));
  row.append(avatar(plugin, name, user?.avatar_blob_id, user?.avatar_ext_ref), text); return row;
}

export async function openMembersPanel(
  parent: HTMLElement,
  opts: { api: ChatAPI; plugin: string; workspace: string; room: Conversation; ctx: RenderContext },
  onPage: () => void,
): Promise<void> {
  const { api, plugin, workspace, room, ctx } = opts;
  const panel = detailPanel(parent, tr("js.extchat.members")), body = panel.body, error = el('div', 'ec-error'); let cursor = '';
  panel.host.classList.add('ec-members'); const count = el('span', 'ec-count'), rows = el('div', 'ec-member-list'); count.hidden = true; panel.heading.append(count);
  const more = button(tr("js.extchat.more"), () => { void load(); }); more.hidden = true;
  const load = async (): Promise<void> => {
    try {
      const r = await api.call<MembersResult>(api.room(plugin, room.conversation_ext_id) + '/members' + query({ workspace_id: workspace, cursor }));
      const users = userDirectory(plugin, workspace); for (const u of r.users || []) users.set(u.ext_user_id, u);
      if (!cursor) noteRoster(plugin, workspace, room.conversation_ext_id, r);
      for (const m of r.members || []) rows.append(renderMemberRow(plugin, m, users.get(m.ext_user_id), () => ctx.mention(m.ext_user_id)));
      onPage(); cursor = r.next_cursor || ''; more.hidden = !cursor; count.hidden = false; count.textContent = rows.childElementCount + (cursor ? '+' : '');
    } catch (e) { report(e, error); }
  };
  body.append(error, rows, more); await load();
}

export function renderRoomListItem(
  plugin: string,
  c: Conversation,
  opts: { selected: boolean; muted: boolean; peer: User | undefined; me: string | undefined },
  onPick: () => void,
): HTMLElement {
  const { selected, muted, peer, me } = opts;
  const b = button('', onPick, 'ec-room-link' + (selected ? ' active' : ''));
  if (selected) b.setAttribute('aria-current', 'true');
  b.append(roomPicture(plugin, c, peer));
  const text = el('span', 'ec-room-text'), top = el('span', 'ec-room-line'), bottom = el('span', 'ec-room-line');
  top.append(el('strong', '', (c.kind.startsWith('channel_') ? '# ' : '') + c.display_name));
  const mark = (name: string, label: string): void => { const n = el('span', 'ec-room-mark ec-mark-' + name); n.title = label; n.setAttribute('role', 'img'); n.setAttribute('aria-label', label); n.append(icon(name)); top.append(n); };
  if (c.pinned_local) mark('pin', tr("js.extchat.pin")); if (muted) mark('bell-off', tr("js.extchat.muted"));
  const ts = c.last_activity_ts_ms || c.last_message_ts_ms; if (ts) top.append(el('time', 'ec-muted', new Date(ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })));
  const sender = c.last_message_sender_name && c.last_message_sender_name === me ? you() : c.last_message_sender_name;
  const preview = c.last_message_preview ? (c.kind !== 'dm' && sender ? sender + ': ' : '') + c.last_message_preview : c.topic;
  if (preview) bottom.append(el('small', 'ec-room-preview', preview));
  if (c.unread_count) bottom.append(el('span', 'ec-unread' + (c.unread_mention_count ? ' mention' : ''), String(c.unread_count)));
  text.append(top); if (bottom.childElementCount) text.append(bottom); b.append(text); return b;
}

export function syncMuteButton(mute: HTMLButtonElement, muted: boolean): void {
  const label = muted ? tr("js.extchat.unmute_chat") : tr("js.extchat.mute_chat");
  if (mute.title === label) return;
  mute.title = label; mute.setAttribute('aria-label', label); mute.setAttribute('aria-pressed', String(muted)); mute.replaceChildren(icon(muted ? 'bell-off' : 'bell'));
}

export function updateTimelineList(
  list: KeyedList<TimelineRow>,
  source: readonly Message[],
  initialCursor: number,
  initialCursorID: string,
  me: User | undefined,
  directory: ReadonlyMap<string, User>,
  renderMsg: (m: Message, place: RowPlace | undefined) => HTMLElement,
): void {
  const rows = buildTimelineRows(source, initialCursor, initialCursorID);
  const places = computeRowPlaces(source);
  list.update(
    rows,
    timelineKey,
    m => 'divider' in m ? el('div', 'ec-new', tr("js.extchat.new_messages")) : 'dateMs' in m ? el('div', 'ec-date-sep', dayLabel(m.dateMs)) : renderMsg(m, places.get(messageKey(m))),
    m => 'divider' in m ? 'new' : 'dateMs' in m ? dayLabel(m.dateMs) : JSON.stringify([m, places.get(messageKey(m)), ownMessage(m) ? me : directory.get(m.sender_ext_id)]),
  );
}

export function findVisibleMessage(
  timeline: HTMLElement,
  rows: readonly Message[],
  nodes: ReadonlyMap<string, { node: HTMLElement }>,
): Message | undefined {
  const viewport = timeline.getBoundingClientRect();
  let latest: Message | undefined;
  if (viewport.bottom <= viewport.top || viewport.right <= viewport.left) return;
  for (const m of rows) {
    const node = nodes.get(messageRowKey(m))?.node;
    if (!node) continue;
    const box = node.getBoundingClientRect();
    if (box.bottom > viewport.top && box.bottom <= viewport.bottom + 1 && m.delivery_state === 'committed') latest = m;
  }
  return latest;
}

export function initChatSidebar(
  sidebar: HTMLElement,
  search: HTMLInputElement,
  filters: HTMLElement,
  empty: HTMLElement,
  roomRows: HTMLElement,
  onFilter: (id: RoomFilter) => void,
  onSearch: (text: string) => void,
): void {
  const localized = (value: string, fallback: string): string => value.startsWith('js.extchat.') ? fallback : value;
  const labels: { id: RoomFilter; label: string }[] = [
    { id: 'all', label: localized(tr("js.extchat.filter_all"), "All") },
    { id: 'unread', label: localized(tr("js.extchat.filter_unread"), "Unread") },
    { id: 'dm', label: localized(tr("js.extchat.filter_dm"), "DM") },
    { id: 'channel', label: localized(tr("js.extchat.filter_channels"), "Channels") },
  ];
  for (const { id, label } of labels) {
    const b = button(label, () => onFilter(id), 'ec-filter');
    b.dataset.filter = id;
    filters.append(b);
  }
  search.type = 'search';
  search.placeholder = tr("js.extchat.search");
  search.setAttribute('aria-label', tr("js.extchat.search"));
  search.oninput = () => onSearch(search.value);
  empty.textContent = tr("js.extchat.no_results");
  empty.hidden = true;
  sidebar.append(search, filters, empty, roomRows);
}

export function shedPaneDom(
  list: KeyedList<TimelineRow>,
  rowsHost: HTMLElement,
  retries: Map<string, HTMLButtonElement>,
  older: HTMLButtonElement,
  error: HTMLElement,
  ephemeral: HTMLElement,
): void {
  list.nodes.clear();
  rowsHost.replaceChildren();
  retries.clear();
  older.hidden = true;
  error.textContent = '';
  ephemeral.textContent = '';
}
