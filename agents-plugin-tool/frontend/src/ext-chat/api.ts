import { holdConfirm, type HoldOptions } from '../lib/hold-confirm.ts';

export interface Limits { max_text_bytes?: number; max_attachments_per_msg?: number; max_attachment_bytes?: number; supported_reactions?: string[] }
export interface Plugin { plugin_id: string; name: string; domains: string[]; capabilities: string[]; capabilities_known: boolean; limits: Limits; status: string; enabled: boolean }
export interface Drawer { drawer_id: string; plugin_id: string; domain: 'chat' | 'mail'; workspace_ext_id: string; label: string; accent: string; hidden: boolean; plugin_status: string; auth_state: string; unread_count: number; unread_mention_count: number; workspace_removed: boolean }
export interface Workspace { workspace_ext_id: string; display_name: string }
export interface Conversation { last_activity_ts_ms?: number; last_message_preview?: string; last_message_sender_name?: string; last_message_ts_ms?: number; is_muted?: boolean; member_count?: number; workspace_ext_id: string; conversation_ext_id: string; kind: string; display_name: string; parent_ext_id: string; folder_role: string; topic: string; is_archived: boolean; tombstone: boolean; unread_count: number; unread_mention_count: number; agent_read_opt_in: boolean; allow_approval_mode: boolean; pinned_local: boolean; local_last_read_ext_msg_id: string; local_last_read_ts_ms: number }
export interface Attachment { ext_ref: string; blob_id?: string; filename: string; mime: string; size_bytes: number; thumb_ext_ref?: string; sha256?: string; content_id?: string; external_link?: boolean; url?: string }
export interface MailMeta { subject: string; to: string[]; cc?: string[]; bcc?: string[]; in_reply_to?: string; is_starred?: boolean }
export interface Message { sender_display_name?: string; sender_avatar_blob_id?: string; sender_avatar_ext_ref?: string; sender_is_self?: boolean; plugin_id: string; workspace_ext_id: string; conversation_ext_id: string; ext_msg_id: string; client_msg_id: string; delivery_state: string; delivery_error: string; ts_ms: number; sort_key: string; sender_ext_id: string; text_md: string; plain_fallback: string; ext_tags_json: string; thread_root_id: string; thread_broadcast: boolean; reply_to_ext_msg_id: string; reply_preview?: {sender_name: string; snippet: string}; reactions?: {emoji: string; count: number; reacted_by_self: boolean}[]; attachments?: Attachment[]; read_receipt?: {read_count: number; unread_count: number}; mail_meta?: MailMeta; deleted_at_ms: number; tombstone?: boolean }
export interface MessagePage { messages: Message[]; has_more_older: boolean; local_last_read_ext_msg_id: string; local_last_read_ts_ms: number }
export interface User { ext_user_id: string; display_name: string; handle?: string; email?: string; department?: string; title?: string; org_node_ext_id?: string; avatar_ext_ref?: string; avatar_blob_id?: string; is_self?: boolean; is_bot?: boolean }
export interface OrgNode { org_node_ext_id: string; parent_org_node_ext_id: string; display_name: string; member_count: number }
export interface Challenge { challenge_id: string; message?: string; qr_text?: string; challenge_asset_blob_id?: string; fields_schema?: {key: string; type: string; label?: string; placeholder?: string; required?: boolean}[] }
export interface Runtime { workspaces: Workspace[]; capabilities: string[]; limits: Limits; status: string; auth_state: string; active_challenge?: Challenge }
export interface SendPayload { workspace_id: string; conversation_ext_id: string; client_msg_id: string; text_md: string; thread_root_id?: string; thread_broadcast?: boolean; reply_to_ext_msg_id?: string; mail_meta?: MailMeta }
export interface Proposal { proposal_id: string; plugin_id: string; workspace_ext_id: string; conversation_ext_id: string; kind: string; mode: string; status: string; proposer_label: string; payload: Record<string, unknown>; error_text: string }
export interface LiveEvent { plugin_id: string; payload: Record<string, unknown> }
export const eventNames = ['message.upsert', 'message.reconciled', 'message.deleted', 'conversation.updated', 'workspace.updated', 'ephemeral', 'plugin.status', 'proposal.created', 'proposal.updated', 'drawer.changed', 'mail.draft.created', 'mail.draft.updated', 'mail.draft.deleted'] as const;
export class ApiError extends Error {
  readonly detail: Record<string, unknown>;
  constructor(detail: Record<string, unknown>) { super(String(detail.message || detail.error)); this.detail = detail; }
}
export class ChatAPI {
  readonly request: typeof fetch;
  constructor(request: typeof fetch = fetch) { this.request = request; }
  async call<T>(path: string, method = 'GET', body?: unknown, signal?: AbortSignal): Promise<T> {
    const multipart = typeof FormData !== 'undefined' && body instanceof FormData;
    const response = await this.request(path.startsWith('/api/') ? path : '/api/ext/chat' + path, { method, credentials: 'same-origin', cache: 'no-store', ...(signal ? {signal} : {}), ...(body === undefined ? {} : {headers: multipart ? {} : {'Content-Type': 'application/json'}, body: multipart ? body : JSON.stringify(body)}) });
    if (response.status === 204) return undefined as T;
    const result: unknown = await response.json();
    if (!response.ok) throw new ApiError(result as Record<string, unknown>);
    return result as T;
  }
  plugin(id: string): string { return '/plugins/' + encodeURIComponent(id); }
  room(id: string, conv: string): string { return this.plugin(id) + '/conversations/' + encodeURIComponent(conv); }
  send(plugin: string, payload: SendPayload, files: readonly File[]): Promise<{message: Message}> {
    let body: SendPayload | FormData = payload;
    if (files.length) { body = new FormData(); body.append('payload', JSON.stringify(payload)); for (const file of files) body.append('files', file, file.name); }
    return this.call(this.room(plugin, payload.conversation_ext_id) + '/messages', 'POST', body);
  }
}
export function query(values: Record<string, string | number | boolean | undefined>): string {
  const q = new URLSearchParams(); for (const [k,v] of Object.entries(values)) if (v !== undefined && v !== '') q.set(k, String(v)); return '?' + q;
}
export function blobURL(plugin: string, ref: string, purpose = 'full', download = false): string { return '/api/ext/chat/plugins/' + encodeURIComponent(plugin) + '/blobs/resolve' + query({ext_ref: ref, purpose, download: download ? 1 : undefined}); }
export type Translator = (key: string, ...args: (string | number)[]) => string;
export const tr: Translator = (key, ...args) => (window as Window & {wsT: Translator}).wsT(key, ...args);
export function el<K extends keyof HTMLElementTagNameMap>(tag: K, className = '', text?: string): HTMLElementTagNameMap[K] { const n = document.createElement(tag); n.className = className; if (text !== undefined) n.textContent = text; return n; }
export function button(label: string, action: () => void, className = 'ec-button'): HTMLButtonElement { const n = el('button', className, label); n.type = 'button'; n.onclick = action; return n; }
const iconPaths: Record<string,string> = {
  'messages-square':'M3 3h14v11H8l-5 4z M8 18h9l4 3V8h-2',
  reply:'M9 10V5l-7 7 7 7v-5c6 0 9 1 13 5-1-7-5-9-13-9z',
  edit:'M15 4l5 5 M4 15L16 3l5 5L9 20l-6 1z',
  trash:'M3 6h18 M9 6V3h6v3 M5 6l1 15h12l1-15 M10 10v7 M14 10v7',
  mail:'M3 5h18v14H3z M3 5l9 7 9-7',
  'mail-open':'M3 10l9-7 9 7v11H3z M3 10l9 6 9-6',
  star:'M12 3l2.8 5.8 6.2.9-4.5 4.4 1.1 6.3-5.6-3-5.6 3 1.1-6.3L3 9.7l6.2-.9z',
  menu:'M4 6h16 M4 12h16 M4 18h16',
  refresh:'M21 12a9 9 0 1 1-2.64-6.36L21 8 M21 3v5h-5',
  forward:'M15 10V5l7 7-7 7v-5c-6 0-9 1-13 5 1-7 5-9 13-9z',
  'reply-all':'M12 10V5l-7 7 7 7v-5c5 0 7 1 10 5-1-7-4-9-10-9z M7 5l-6 7 6 7',
  folder:'M3 5h6l2 3h10v11H3z',
  archive:'M3 4h18v5H3z M5 9v11h14V9 M10 13h4',
  junk:'M8 3h8l5 5v8l-5 5H8l-5-5V8z M12 8v5 M12 16h.01',
  'arrow-up':'M12 20V4 M5 11l7-7 7 7',
  'arrow-down':'M12 4v16 M5 13l7 7 7-7',
  'layout-list':'M4 6h16 M4 12h16 M4 18h16',
  'layout-right':'M3 4h18v16H3z M10 4v16',
  'layout-bottom':'M3 4h18v16H3z M3 12h18',
  users:'M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2 M16 3a4 4 0 0 1 0 8 M22 21v-2a4 4 0 0 0-3-4 M9 3a4 4 0 1 0 0 8 4 4 0 0 0 0-8',
  network:'M9 3h6v6H9z M2 16h6v6H2z M16 16h6v6h-6z M12 9v4 M5 16v-3h14v3',
  search:'M10 3a7 7 0 1 0 0 14 7 7 0 0 0 0-14 M15 15l6 6',
  plus:'M12 5v14 M5 12h14',
  'chevron-up':'M6 15l6-6 6 6',
  'chevron-down':'M6 9l6 6 6-6',
  paperclip:'M21 11l-9 9a6 6 0 0 1-8-8L14 2a4 4 0 0 1 6 6L10 18a2 2 0 0 1-3-3l9-9',
  'list-checks':'M9 6h12 M9 12h12 M9 18h12 M2 6l2 2 3-4 M2 12l2 2 3-4 M2 18l2 2 3-4',
  dock:'M3 4h18v16H3z M14 4v16 M17 8h1 M17 12h1',
  float:'M14 4h6v6 M20 4l-9 9 M18 14v6H4V6h6',
  bell:'M6 9a6 6 0 0 1 12 0c0 6 2 7 2 8H4c0-1 2-2 2-8 M10 20a2 2 0 0 0 4 0',
  'bell-off':'M8 4.5A6 6 0 0 1 18 9c0 3 .5 4.7 1 5.8 M6.3 7.5C6 13 4 16 4 17h13 M10 20a2 2 0 0 0 4 0 M3 3l18 18',
  'bell-plus':'M13 3.1A6 6 0 0 0 6 9c0 6-2 7-2 8h16c0-1-2-2-2-6 M10 20a2 2 0 0 0 4 0 M19 2v6 M16 5h6',
  pin:'M9 3h6l-1 7 4 3v2H6v-2l4-3z M12 15v6',
  file:'M6 3h8l5 5v13H6z M14 3v5h5',
  copy:'M9 9h10v10H9z M5 15H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v1',
  download:'M12 4v11 M7 11l5 5 5-5 M5 20h14',
  send:'M12 19V5 M6 11l6-6 6 6',
  sort:'M7 4v16 M3 16l4 4 4-4 M17 20V4 M13 8l4-4 4 4',
  settings:'M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8 M12 2v3 M12 19v3 M2 12h3 M19 12h3 M5 5l2 2 M17 17l2 2 M5 19l2-2 M17 7l2-2',
};
export function icon(name: string): SVGSVGElement {
  const n=document.createElementNS('http://www.w3.org/2000/svg','svg');
  n.setAttribute('class','ec-icon');n.setAttribute('aria-hidden','true');n.setAttribute('viewBox','0 0 24 24');
  const path=document.createElementNS(n.namespaceURI,'path');path.setAttribute('d',iconPaths[name] || iconPaths['messages-square']!);n.append(path);return n;
}
export function report(error: unknown, host: HTMLElement): void { host.textContent = error instanceof Error ? error.message : String(error); }
export function field(label: string, input: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement): HTMLLabelElement { const n = el('label','ec-field'); n.append(el('span','',label),input); return n; }

export function holdButton(label:string, action:()=>void, options?: HoldOptions):HTMLButtonElement {
  const n=button(label,()=>{},'ec-button danger');
  n.title=tr("js.hold.hint");
  const hold=holdConfirm(window);
  if(hold)hold.attach(n,{...options,onConfirm:action});else n.disabled=true;
  return n;
}

export interface MembersResult { members: {ext_user_id:string;role:string}[]; users?: User[]; next_cursor?: string }
export const userDirectoryCap = 512;
class BoundedUserMap extends Map<string,User> {
  // What profile hydration already asked for. It is dropped with the directory.
  readonly asked:{users:Set<string>;names:Set<string>;rooms:Set<string>;warm?:Promise<boolean>;warmed:boolean;retryAt:number}={users:new Set(),names:new Set(),rooms:new Set(),warmed:false,retryAt:0};
  // Who is in each room, as far as rosters and messages told. See profiles.ts.
  readonly people=new Map<string,{ids:Set<string>;complete:boolean}>();self='';
  // Everyone but the user by display name. Null marks a shared name.
  private named:Map<string,User|null>|undefined;
  byName(name:string):User|null|undefined {
    if(!this.named){this.named=new Map();for(const user of this.values())if(!user.is_self && user.ext_user_id!==this.self)this.named.set(user.display_name,this.named.has(user.display_name)?null:user);}
    return this.named.get(name);
  }
  setSelf(id:string):void { if(id && id!==this.self){this.self=id;this.named=undefined;} }
  override delete(id:string):boolean { this.named=undefined;return super.delete(id); }
  override set(id: string, user: User): this {
    this.named=undefined;if (user.is_self) this.self=id;
    if (this.has(id)) this.delete(id);
    super.set(id, user);
    while (this.size > userDirectoryCap) { const oldest = this.keys().next().value; if (oldest === undefined) break; this.delete(oldest); }
    return this;
  }
}
const directories = new Map<string,BoundedUserMap>();
export const userDirectoryWorkspaceCap = 8;
export function userDirectory(plugin:string, workspace:string):BoundedUserMap {
  const key=JSON.stringify([plugin,workspace]);let users=directories.get(key);
  if(!users){users=new BoundedUserMap();directories.set(key,users);while(directories.size>userDirectoryWorkspaceCap){const oldest=directories.keys().next().value;if(oldest===undefined)break;directories.delete(oldest);}}return users;
}
export function releaseUserDirectory(plugin:string, workspace:string):void { directories.delete(JSON.stringify([plugin,workspace])); }
export function avatar(plugin:string,name:string,blob?:string,extRef?:string):HTMLElement {
  const n=el('span','ec-initial',name.trim().split(/\s+/).map(s=>Array.from(s)[0]).slice(0,2).join('').toUpperCase());
  let hue=0;for(const c of name)hue=(hue*31+c.charCodeAt(0))%360;
  n.style.backgroundColor='hsl('+hue+' 22% 48% / .18)';
  if(blob || extRef){const img=el('img');img.alt='';img.loading='lazy';img.src=blobURL(plugin,extRef || (blob!.startsWith('blob:')?blob!:'blob:'+blob),'avatar');img.onerror=()=>img.remove();n.append(img);}return n;
}
