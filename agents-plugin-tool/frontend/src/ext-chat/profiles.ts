import { query, userDirectory, userDirectoryCap } from './api.ts';
import type { ChatAPI, Conversation, MembersResult, Message, User } from './api.ts';

// Lazy profile photos. Adapters put avatar_ext_ref on user profiles, not on
// messages, so a room asks once for the senders it shows. What was asked lives
// on the directory itself and is forgotten together with it.
const batch = 100, listPages = 5, nameLookups = 12, retryDelay = 60_000, roomsKnown = 1024, peopleKnown = 4;

export interface ProfileScope { api: ChatAPI; plugin: string; workspace: string; caps: ReadonlySet<string> }
const pictured = (user: User | undefined): boolean => !!(user?.avatar_ext_ref || user?.avatar_blob_id);

function remember(scope: ProfileScope, users: readonly User[] | undefined): boolean {
  const directory = userDirectory(scope.plugin, scope.workspace); let changed = false;
  for (const user of users || []) {
    const old = directory.get(user.ext_user_id);
    if (old && pictured(old) && !pictured(user)) continue;
    if (JSON.stringify(old) !== JSON.stringify(user)) changed = true;
    directory.set(user.ext_user_id, user);
  }
  return changed;
}

// Who takes part in a room. A few ids settle whether it is one other person, so
// no more are kept. A full roster outranks the senders seen in the timeline.
export function noteMembers(plugin: string, workspace: string, room: string, ids: Iterable<string>, complete: boolean): void {
  const { people } = userDirectory(plugin, workspace), old = people.get(room); if (old?.complete && !complete) return;
  const known = new Set(complete ? [] : old?.ids);
  for (const id of ids) { if (known.size >= peopleKnown) break; if (id && id !== 'system') known.add(id); }
  if (!known.size) return;
  people.delete(room); people.set(room, { ids: known, complete });
  if (people.size > roomsKnown) people.delete(people.keys().next().value!);
}
export function noteSenders(plugin: string, workspace: string, room: string, rows: readonly Message[]): void {
  const directory = userDirectory(plugin, workspace), ids = new Set<string>();
  for (const m of rows) {
    const id = m.sender_ext_id; if (!id || id === 'system' || ids.has(id)) continue;
    ids.add(id); if (m.sender_is_self) directory.setSelf(id);
    // Some adapters put the photo on the message. Then nobody asks for a profile.
    if (m.sender_display_name && (m.sender_avatar_ext_ref || m.sender_avatar_blob_id) && !directory.has(id))
      directory.set(id, { ext_user_id: id, display_name: m.sender_display_name, avatar_ext_ref: m.sender_avatar_ext_ref, avatar_blob_id: m.sender_avatar_blob_id, is_self: !!m.sender_is_self });
  }
  noteMembers(plugin, workspace, room, ids, false);
}
// Takes the first page. Later pages only add to what is a group already.
export function noteRoster(plugin: string, workspace: string, room: string, result: MembersResult): void {
  noteMembers(plugin, workspace, room, (result.members || []).map(m => m.ext_user_id), !result.next_cursor);
}

// Resolves to whether the directory learned something. Photos are decoration:
// a failed read never surfaces, it only waits a while before the next one.
export async function hydrateSenders(scope: ProfileScope, room: string, senders: Iterable<string>, roster = false): Promise<boolean> {
  const { api, plugin, workspace, caps } = scope, directory = userDirectory(plugin, workspace), { asked } = directory;
  const missing = (ids: Iterable<string>): string[] => [...new Set(ids)].filter(id => !!id && id !== 'system' && !pictured(directory.get(id)));
  const wanted = missing(senders), fresh = wanted.filter(id => !asked.users.has(id)).slice(0, batch);
  if (Date.now() < asked.retryAt) return false;
  let changed = false;
  try {
    if (fresh.length && caps.has('user_directory')) {
      if (asked.users.size > 4096) asked.users.clear();
      for (const id of fresh) asked.users.add(id);
      changed = remember(scope, (await api.call<{ users?: User[] }>(api.plugin(plugin) + '/users' + query({ workspace_id: workspace, ids: fresh.join(',') }))).users);
    }
    if (caps.has('member_roster') && !asked.rooms.has(room) && (roster || missing(wanted).length)) {
      if (asked.rooms.size > roomsKnown) asked.rooms.clear();
      asked.rooms.add(room);
      const result = await api.call<MembersResult>(api.room(plugin, room) + '/members' + query({ workspace_id: workspace }));
      changed = remember(scope, result.users) || changed; noteRoster(plugin, workspace, room, result);
    }
  } catch {
    asked.retryAt = Date.now() + retryDelay; asked.rooms.delete(room); for (const id of fresh) asked.users.delete(id);
  }
  return changed;
}

// One read of the organization per workspace, or a few pages of the directory
// where there is none. People the room list names always fit; the rest may fill
// half of the directory, so that they never push out anyone on screen.
async function warm(scope: ProfileScope, names: ReadonlySet<string>): Promise<boolean> {
  const { api, plugin, workspace, caps } = scope, directory = userDirectory(plugin, workspace);
  const keep = (users: readonly User[] | undefined): boolean => {
    const named: User[] = [], rest: User[] = [];
    for (const user of users || []) (user.is_self || names.has(user.display_name) || directory.has(user.ext_user_id) ? named : rest).push(user);
    const changed = remember(scope, rest.slice(0, Math.max(0, userDirectoryCap / 2 - directory.size)));
    return remember(scope, named) || changed;
  };
  if (caps.has('org_tree')) {
    try {
      const { users } = await api.call<{ users?: User[] }>(api.plugin(plugin) + '/org-tree' + query({ workspace_id: workspace }));
      if (users?.length) return keep(users);
    } catch (error) { if (!caps.has('user_directory')) throw error; }
  }
  let changed = false, cursor = '';
  if (caps.has('user_directory')) for (let page = 0; page < listPages; page++) {
    const result = await api.call<{ users?: User[]; next_cursor?: string }>(api.plugin(plugin) + '/users' + query({ workspace_id: workspace, limit: batch, cursor }));
    changed = keep(result.users) || changed; if (!result.next_cursor || result.next_cursor === cursor) break; cursor = result.next_cursor;
  }
  return changed;
}

// The room list names a one-to-one chat after its peer but carries no user id.
export async function hydratePeers(scope: ProfileScope, rooms: readonly Conversation[]): Promise<boolean> {
  const { api, plugin, workspace, caps } = scope, { asked } = userDirectory(plugin, workspace);
  if (Date.now() < asked.retryAt || !rooms.length) return false;
  let changed = false;
  try {
    const early = !asked.warmed; asked.warm ??= warm(scope, new Set(rooms.map(room => room.display_name)));
    changed = await asked.warm && early; asked.warmed = true;
    if (!caps.has('user_directory')) return changed;
    const names = new Set(rooms.filter(room => namesPeer(room) && !asked.names.has(room.display_name) && !roomPerson(plugin, workspace, room)).map(room => room.display_name));
    for (const name of [...names].slice(0, nameLookups)) {
      if (asked.names.has(name)) continue; // An overlapping call asked meanwhile.
      if (asked.names.size > 1024) asked.names.clear();
      asked.names.add(name); changed = remember(scope, (await api.call<{ users?: User[] }>(api.plugin(plugin) + '/users' + query({ workspace_id: workspace, limit: batch, q: name }))).users) || changed;
    }
  } catch { asked.warm = undefined; asked.retryAt = Date.now() + retryDelay; }
  return changed;
}

// How messengers title the chat a user has with themselves.
const selfChat = /^(나와의 ?(대화|채팅)|나에게( 쓰기| 보내기)?|내게 쓰기|나|me|you|notes? to self|message yourself|saved messages)$/i;
const small = (room: Conversation): boolean => (room.kind === 'dm' || room.kind === 'mpim') && (room.member_count || 0) <= 2;
const ownChat = (room: Conversation): boolean => room.kind === 'dm' && selfChat.test(room.display_name);
const namesPeer = (room: Conversation): boolean => small(room) && !!room.display_name && !room.display_name.includes(',') && !ownChat(room);
// Whether only the roster can tell who a room is with.
export function unresolved(plugin: string, workspace: string, room: Conversation): boolean {
  return small(room) && !userDirectory(plugin, workspace).people.get(room.conversation_ext_id)?.complete && !roomPerson(plugin, workspace, room);
}

// The one person a room stands for: its peer, or the user in a chat with
// themselves. Some adapters report one-to-one chats as mpim without a count, so
// the kind alone does not tell. Undefined means a group, or not known: two
// people can share a name, and no photo beats the wrong one.
export function roomPerson(plugin: string, workspace: string, room: Conversation): User | undefined {
  if (!small(room)) return undefined;
  const directory = userDirectory(plugin, workspace), known = directory.people.get(room.conversation_ext_id), me = selfUser(plugin, workspace);
  const others = [...known?.ids || []].filter(id => id !== me?.ext_user_id && id !== directory.self);
  if (others.length > 1) return undefined;
  const other = others.length ? directory.get(others[0]!) : undefined;
  // One speaker in the timeline is not yet a room of two, unless it is named so.
  if (other && (known!.complete || room.kind === 'dm' || room.member_count === 2 || other.display_name === room.display_name)) return other;
  if (known?.complete) return others.length ? undefined : me;
  if (!namesPeer(room)) return ownChat(room) && !others.length ? me : undefined;
  const named = directory.byName(room.display_name);
  if (named) return others.length && others[0] !== named.ext_user_id ? undefined : named;
  return named === undefined && room.kind === 'dm' && !others.length && !!me && me.display_name === room.display_name ? me : undefined;
}
export function selfUser(plugin: string, workspace: string, sender = ''): User | undefined {
  const directory = userDirectory(plugin, workspace);
  return directory.get(sender) || directory.get(directory.self);
}
