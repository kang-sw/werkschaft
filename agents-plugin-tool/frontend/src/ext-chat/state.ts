import type { Conversation, Message } from './api.ts';
import { byteCompare } from './capabilities.ts';
import { localDayKey as dayKeyOf, validTimestamp } from '../conv-date-separator.ts';
export function messageKey(m: Message): string { return m.client_msg_id || m.ext_msg_id; }
export function mergeMessages(previous: readonly Message[], incoming: readonly Message[]): Message[] {
  const rows = new Map(previous.map(m => [messageKey(m),m]));
  for (const m of incoming) { const key = messageKey(m); const old = rows.get(key); if (old?.delivery_state === 'committed' && m.delivery_state !== 'committed') continue; if (m.tombstone) rows.delete(key); else rows.set(key,m); }
  return [...rows.values()].sort((a,b)=>byteCompare(a.sort_key,b.sort_key) || byteCompare(a.ext_msg_id,b.ext_msg_id));
}
export class ReadCursor {
  ts: number; id: string;
  constructor(ts = 0, id = '') { this.ts = ts; this.id = id; }
  advance(m: Message): boolean { if (m.delivery_state !== 'committed' || m.ts_ms < this.ts || (m.ts_ms === this.ts && byteCompare(m.ext_msg_id,this.id) <= 0)) return false; this.ts = m.ts_ms; this.id = m.ext_msg_id; return true; }
}
// Stable keys keep focus, lazy images and unchanged messages alive through events.
export class KeyedList<T> {
  readonly host: HTMLElement; readonly nodes = new Map<string, {node: HTMLElement; signature: string}>();
  constructor(host: HTMLElement) { this.host = host; }
  update(rows: readonly T[], key: (row:T)=>string, render: (row:T)=>HTMLElement, signature: (row:T)=>string = JSON.stringify): void {
    const keep = new Set<string>(); let cursor = this.host.firstElementChild;
    for (const row of rows) { const id = key(row), sig = signature(row); keep.add(id); let item = this.nodes.get(id);
      if (!item || item.signature !== sig) { const node = render(row); if (item) { if (cursor === item.node) cursor = node; item.node.replaceWith(node); } item = {node,signature:sig}; this.nodes.set(id,item); }
      if (item.node !== cursor) this.host.insertBefore(item.node,cursor); cursor = item.node.nextElementSibling;
    }
    for (const [id,item] of this.nodes) if (!keep.has(id)) { item.node.remove(); this.nodes.delete(id); }
  }
}
export class Generation { value = 0; next(): number { return ++this.value; } current(n: number): boolean { return n === this.value; } }

export interface EventWork { list:boolean; runtime:boolean; rooms:boolean; messages:boolean; proposals:boolean }
export function eventWork(kind:string, event:{plugin_id:string;payload:Record<string,unknown>}, active:{plugin:string;workspace:string;room:string}|null):EventWork {
  const work:EventWork={list:kind!=='ephemeral',runtime:false,rooms:false,messages:false,proposals:false};
  if(!active || event.plugin_id && event.plugin_id!==active.plugin)return work;
  const p=event.payload,ws=p.workspace_ext_id ?? p.workspace_id,room=p.conversation_ext_id ?? p.conv_id;
  if(p.refetch){work.runtime=work.rooms=work.messages=work.proposals=true;return work;}
  work.runtime=['drawer.changed','plugin.status','workspace.updated'].includes(kind);
  const workspaceMatches=!ws || ws===active.workspace,roomMatches=!room || room===active.room;
  work.rooms=workspaceMatches && (kind==='conversation.updated' || kind==='workspace.updated' || kind.startsWith('message.'));
  work.messages=workspaceMatches && roomMatches && kind.startsWith('message.');
  work.proposals=workspaceMatches && roomMatches && kind.startsWith('proposal.');
  return work;
}

// An optimistic row has no sender id yet, but it is already the user's own.
const senderKey=(m:Message):string=>m.sender_is_self?'self:':m.sender_ext_id;
export function groupedMessage(previous:Message|undefined,current:Message):boolean {
  return !!previous && !!senderKey(current) && senderKey(previous)===senderKey(current) &&
    !previous.deleted_at_ms && !current.deleted_at_ms && !previous.tombstone && !current.tombstone &&
    previous.sender_ext_id!=='system' && !current.reply_to_ext_msg_id && !previous.reply_to_ext_msg_id &&
    current.ts_ms>=previous.ts_ms && current.ts_ms-previous.ts_ms<=300_000 &&
    new Date(previous.ts_ms).toDateString()===new Date(current.ts_ms).toDateString();
}

// Local calendar day of a timeline row, with groupedMessage's local-day
// boundary. A missing or unusable timestamp yields '' so the caller neither
// dates the row nor resets day continuity.
export function localDayKey(tsMs:unknown):string {
  const ms=validTimestamp(tsMs);
  return ms===null?'':dayKeyOf(ms);
}

export type RoomFilter = 'all'|'unread'|'dm'|'channel';
export function filterRooms(rooms:readonly Conversation[],filter:RoomFilter,text=''):Conversation[] {
  const q=text.trim().toLocaleLowerCase();
  return rooms.filter(c=>(filter==='all' || filter==='unread' && (c.unread_count>0 || c.unread_mention_count>0) ||
    filter==='dm' && c.kind==='dm' || filter==='channel' && c.kind.startsWith('channel_')) &&
    (!q || [c.display_name,c.topic,c.last_message_preview].some(v=>v?.toLocaleLowerCase().includes(q))))
    .sort((a,b)=>(b.last_activity_ts_ms || b.last_message_ts_ms || 0)-(a.last_activity_ts_ms || a.last_message_ts_ms || 0) ||
      byteCompare(a.conversation_ext_id,b.conversation_ext_id));
}
// Close enough to the end that new messages should keep the end in view.
export function nearBottom(host:{scrollHeight:number;scrollTop:number;clientHeight:number},slack=48):boolean { return host.scrollHeight-host.scrollTop-host.clientHeight<=slack; }
export function detailMode(width:number):'overlay'|'split' { return width<1100?'overlay':'split'; }
export function detailOccludes(mode:string|undefined,detailOpen:boolean):boolean { return detailOpen && mode==='overlay'; }
