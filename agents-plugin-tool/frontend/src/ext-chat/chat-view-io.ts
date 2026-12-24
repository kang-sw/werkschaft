import { ApiError, query } from './api.ts';
import type { ChatAPI, Conversation, MailMeta, Message, MessagePage, SendPayload } from './api.ts';
import { byteCompare } from './capabilities.ts';
import type { Attempt } from './chat-view-render.ts';

export interface FetchRoomMessagesInput {
  api: ChatAPI;
  plugin: string;
  workspace: string;
  room: Conversation;
  caps: ReadonlySet<string>;
  thread?: string;
  older: boolean;
  first?: Message;
  anchor?: Message;
  rowsLength: number;
  backfillCursor: string;
  backfillExhausted: boolean;
  isCurrent(): boolean;
}

export interface FetchRoomMessagesResult {
  cancelled: boolean;
  messages: Message[];
  hasMoreOlder: boolean;
  backfillCursor: string;
  backfillExhausted: boolean;
}

export async function fetchRoomMessages(input: FetchRoomMessagesInput): Promise<FetchRoomMessagesResult> {
  const { api, plugin, workspace, room, caps, thread, older, first, anchor, rowsLength, isCurrent } = input;
  let { backfillCursor, backfillExhausted } = input;
  const page = await api.call<MessagePage>(api.room(plugin, room.conversation_ext_id) + '/messages' + query({
    workspace_id: workspace,
    thread_root_id: thread,
    limit: older ? 50 : Math.min(200, Math.max(50, rowsLength)),
    before_sort_key: older ? first?.sort_key : undefined,
    before_ext_msg_id: older ? first?.ext_msg_id : undefined,
  }));
  if (!isCurrent()) return { cancelled: true, messages: [], hasMoreOlder: false, backfillCursor, backfillExhausted };
  let messages = page.messages || [];
  if (older && !messages.length && caps.has('sync_backfill') && !backfillExhausted) {
    const fetched = await api.call<{ next_cursor: string; fetched: number }>(api.room(plugin, room.conversation_ext_id) + '/backfill', 'POST', {
      workspace_id: workspace, cursor: backfillCursor, limit: 50, direction: 'older',
    });
    backfillCursor = fetched.next_cursor || '';
    backfillExhausted = !backfillCursor;
    if (!isCurrent()) return { cancelled: true, messages: [], hasMoreOlder: false, backfillCursor, backfillExhausted };
    const back = await api.call<MessagePage>(api.room(plugin, room.conversation_ext_id) + '/messages' + query({
      workspace_id: workspace, thread_root_id: thread, before_sort_key: first?.sort_key, before_ext_msg_id: first?.ext_msg_id,
    }));
    messages = back.messages || [];
    page.has_more_older = back.has_more_older || !!backfillCursor;
  }
  // Revalidate every loaded page on reconnect or invalidation. Keeping an
  // old page unchanged would preserve deleted or edited rows beyond the
  // HTTP page limit even though the latest window was authoritative.
  if (!older && anchor) {
    const compare = (a: Message, b: Message): number => byteCompare(a.sort_key, b.sort_key) || byteCompare(a.ext_msg_id, b.ext_msg_id);
    while (page.has_more_older && messages[0] && compare(messages[0], anchor) > 0) {
      const before = messages[0];
      const previous = await api.call<MessagePage>(api.room(plugin, room.conversation_ext_id) + '/messages' + query({
        workspace_id: workspace, thread_root_id: thread, limit: 200, before_sort_key: before.sort_key, before_ext_msg_id: before.ext_msg_id,
      }));
      if (!isCurrent()) return { cancelled: true, messages: [], hasMoreOlder: false, backfillCursor, backfillExhausted };
      const rows = previous.messages || [];
      if (!rows.length || compare(rows[0]!, before) >= 0) break;
      messages = [...rows, ...messages];
      page.has_more_older = previous.has_more_older;
    }
    const within = messages.filter(m => compare(m, anchor) >= 0);
    page.has_more_older ||= within.length < messages.length;
    messages = within;
  }
  return {
    cancelled: false,
    messages,
    hasMoreOlder: page.has_more_older || (caps.has('sync_backfill') && !backfillExhausted),
    backfillCursor,
    backfillExhausted,
  };
}

export function createPendingMessage(plugin: string, workspace: string, p: SendPayload, now = Date.now()): Message {
  return {
    plugin_id: plugin,
    workspace_ext_id: workspace,
    conversation_ext_id: p.conversation_ext_id,
    client_msg_id: p.client_msg_id,
    ext_msg_id: 'pending:' + p.client_msg_id,
    delivery_state: 'sending',
    delivery_error: '',
    ts_ms: now,
    sort_key: String(now).padStart(20, '0') + ':00000000000000000000',
    sender_ext_id: '',
    sender_is_self: true,
    text_md: p.text_md,
    plain_fallback: p.text_md,
    ext_tags_json: '',
    thread_root_id: p.thread_root_id || '',
    thread_broadcast: !!p.thread_broadcast,
    reply_to_ext_msg_id: p.reply_to_ext_msg_id || '',
    mail_meta: p.mail_meta,
    deleted_at_ms: 0,
  };
}

export interface DeliverMessageResult {
  delivered?: Message;
  echoed: boolean;
}

export async function deliverMessageAttempt(opts: {
  api: ChatAPI;
  plugin: string;
  attempt: Attempt;
  pending: Message;
  isCurrentAttempt(): boolean;
}): Promise<DeliverMessageResult> {
  const { api, plugin, attempt, pending, isCurrentAttempt } = opts;
  const p = attempt.payload;
  try {
    const result = await api.send(plugin, p, attempt.files);
    return { delivered: result.message, echoed: false };
  } catch (e) {
    if (e instanceof ApiError) {
      attempt.retryAt = Date.now() + Math.max(0, Number(e.detail.retry_after_ms) || 0);
      if (typeof e.detail.conversation_ext_id === 'string') p.conversation_ext_id = e.detail.conversation_ext_id;
    }
    const echoed = !isCurrentAttempt();
    attempt.error = e instanceof Error ? e.message : String(e);
    pending.conversation_ext_id = p.conversation_ext_id;
    pending.delivery_state = 'failed';
    pending.delivery_error = attempt.error;
    return { echoed };
  }
}

export function buildSendPayload(
  workspace: string,
  room: Conversation,
  thread: string | undefined,
  caps: ReadonlySet<string>,
  composer: { broadcast: boolean; reply: string },
  text: string,
  meta?: MailMeta,
): SendPayload {
  const payload: SendPayload = { workspace_id: workspace, conversation_ext_id: room.conversation_ext_id, client_msg_id: 'cmsg_' + crypto.randomUUID(), text_md: text };
  if (thread) { payload.thread_root_id = thread; if (caps.has('thread_broadcast')) payload.thread_broadcast = composer.broadcast; }
  if (composer.reply) payload.reply_to_ext_msg_id = composer.reply;
  if (meta) payload.mail_meta = meta;
  return payload;
}

export async function mutateRoomMessage(
  api: ChatAPI,
  plugin: string,
  workspace: string,
  room: Conversation,
  m: Message,
  suffix: string,
  method: string,
  body?: Record<string, unknown>,
): Promise<void> {
  await api.call(
    api.room(plugin, room.conversation_ext_id) + '/messages/' + encodeURIComponent(m.ext_msg_id) + suffix + (method === 'DELETE' ? query({ workspace_id: workspace }) : ''),
    method,
    method === 'DELETE' ? undefined : { workspace_id: workspace, ...body },
  );
}

export async function markRoomRead(
  api: ChatAPI,
  plugin: string,
  workspace: string,
  room: Conversation,
  latest: Message,
): Promise<void> {
  await api.call(api.room(plugin, room.conversation_ext_id) + '/mark-read', 'POST', {
    workspace_id: workspace,
    up_to_ext_msg_id: latest.ext_msg_id,
    up_to_ts_ms: latest.ts_ms,
  });
}
