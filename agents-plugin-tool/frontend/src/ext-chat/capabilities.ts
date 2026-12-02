import type { Conversation, Limits, Plugin } from './api.ts';
export type Tab = 'chat' | 'contacts' | 'org' | 'mail' | 'search';
export function tabs(caps: ReadonlySet<string>): Tab[] { return [caps.has('chat') ? 'chat' : null, caps.has('user_directory') ? 'contacts' : null, caps.has('org_tree') || caps.has('user_directory') ? 'org' : null, caps.has('mail') ? 'mail' : null, 'search'].filter((v): v is Tab => v !== null); }
export function available(plugins: readonly Plugin[], domain: string): {known: Plugin[]; unknown: Plugin[]} { return {known: plugins.filter(p => p.capabilities_known && p.domains.includes(domain)), unknown: plugins.filter(p => !p.capabilities_known)}; }
export function composeTarget(rooms: readonly Conversation[], selected: string): string { return rooms.filter(c => c.kind === 'mail_folder' && c.folder_role === 'sent' && !c.is_archived && !c.tombstone).map(c=>c.conversation_ext_id).sort(byteCompare)[0] || selected; }
export function byteCompare(a: string, b: string): number { const x = new TextEncoder().encode(a), y = new TextEncoder().encode(b); for (let i = 0; i < Math.min(x.length,y.length); i++) { const d = x[i]! - y[i]!; if (d) return d; } return x.length-y.length; }
export function preflight(text: string, files: readonly {size: number}[], limits: Limits): string | null {
  if (!text.trim() && !files.length) return 'empty';
  if (limits.max_text_bytes && new TextEncoder().encode(text).length > limits.max_text_bytes) return 'text_limit';
  if (files.length > Math.min(32, limits.max_attachments_per_msg || 32)) return 'count_limit';
  if (files.some(f => f.size > Math.min(25*1024*1024,limits.max_attachment_bytes || 25*1024*1024)) || files.reduce((n,f)=>n+f.size,0) > 128*1024*1024) return 'file_limit';
  return null;
}
export function roomVisible(room: Conversation, caps: ReadonlySet<string>, mail: boolean): boolean { if (room.is_archived || room.tombstone) return false; if (mail) return room.kind === 'mail_folder'; return room.kind !== 'mail_folder' && (room.kind.startsWith('channel_') ? caps.has('channels') : room.kind === 'dm' ? caps.has('dm') : room.kind === 'mpim' ? caps.has('mpim') : true); }

export const drawerAccents: Record<string,string> = {blue:'#7aa2ff',green:'#6cc39a',amber:'#e0a36c',purple:'#b89cff',teal:'#67d3dc'};
export function drawerAccent(value:string):string { return Object.hasOwn(drawerAccents,value)?drawerAccents[value]!:'var(--wb-primary)'; }
