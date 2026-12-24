import { button, el, holdButton, icon, report, tr } from './api.ts';
import { hierarchy } from './contacts-org-view.ts';
import { check, flag, iconButton, show } from './mail-list-dom.ts';
import type { MailFolder, MailListing } from './mail-list-model.ts';
import { KeyedList } from './state.ts';

export interface FolderHost { readonly listing: MailListing; readonly canCompose: boolean; pickFolder(folder: MailFolder): void; compose(): void; showDrafts(): void; allowAI(folder: MailFolder, on: boolean): Promise<void>; emptyFolder(folder: MailFolder): Promise<void>; createFolder(name: string): Promise<void> }

const icons: Record<string, string> = { inbox: 'mail', sent: 'forward', drafts: 'edit', archive: 'archive', junk: 'junk', trash: 'trash' };
/** Folders without a sign of their own share the plain one. */
export const folderIcon = (role = ''): string => icons[role] || 'folder';

/** Folder sidebar: a column in a wide card, a drawer over the list otherwise. */
export class FolderSidebar {
  readonly host = el('aside', 'em-mail-sidebar'); readonly scrim = el('div', 'em-sidebar-scrim'); readonly scroll = el('div', 'em-sidebar-scroll'); open = false;
  private readonly view: FolderHost; private readonly listHost = el('div', 'em-folder-list'); private readonly list = new KeyedList<{ row: MailFolder; depth: number }>(this.listHost); private readonly error = el('div', 'ec-error'); private readonly add: HTMLButtonElement; private readonly form = el('form', 'em-sb-add-folder-form'); private readonly name = el('input'); private busy = false;

  constructor(view: FolderHost, closed: () => void) {
    this.view = view; this.host.setAttribute('aria-label', tr("js.extchat.mail_folders")); this.scrim.onclick = closed; this.error.setAttribute('role', 'alert');
    const cta = el('div', 'em-compose-cta-row'), head = el('div', 'em-sb-section-head'), submit = button(tr("js.extchat.mail_folder_add"), () => { /* The form submits. */ }, 'ec-button em-sb-add-submit');
    if (view.canCompose) { const compose = button('', () => view.compose(), 'ec-button primary em-compose-btn'); compose.append(icon('plus'), el('span', '', tr("js.extchat.mail_compose"))); cta.append(compose); }
    cta.append(button(tr("js.extchat.mail_drafts_saved"), () => view.showDrafts(), 'ec-button em-drafts-btn'));
    this.add = iconButton('plus', tr("js.extchat.mail_folder_new"), () => { show(this.form, !!this.form.hidden); this.add.setAttribute('aria-expanded', String(!this.form.hidden)); if (!this.form.hidden) this.name.focus(); }, 'em-sb-add-btn'); head.append(el('span', '', tr("js.extchat.mail_folders")), this.add);
    this.name.type = 'text'; this.name.maxLength = 120; this.name.autocomplete = 'off'; this.name.placeholder = tr("js.extchat.mail_folder_name"); this.name.setAttribute('aria-label', tr("js.extchat.mail_folder_name")); submit.type = 'submit'; this.form.hidden = true; this.form.append(this.name, submit);
    this.form.onsubmit = event => { event.preventDefault(); const name = this.name.value.trim(); if (name) void this.run(async () => { await view.createFolder(name); this.name.value = ''; show(this.form, false); this.add.setAttribute('aria-expanded', 'false'); }); };
    this.host.onkeydown = event => { if (event.key === 'Escape' && this.open) { event.preventDefault(); event.stopPropagation(); closed(); } };
    this.scroll.append(head, this.form, this.error, this.listHost); this.host.append(cta, this.scroll);
  }

  private async run(action: () => Promise<void>): Promise<void> {
    if (this.busy) return;
    this.busy = true; this.error.textContent = ''; try { await action(); } catch (error) { report(error, this.error); } finally { this.busy = false; }
  }

  update(wide: boolean): void {
    const { listing } = this.view, { state, folders } = listing;
    flag(this.host, 'collapsed', wide && state.sidebarCollapsed); flag(this.host, 'drawer-closed', !wide && !this.open); flag(this.scrim, 'open', !wide && this.open);
    const create = folders.some(f => listing.allows('folder-create', f)); show(this.add, create); if (!create) show(this.form, false);
    this.list.update(hierarchy(folders, f => f.folder_ext_id, f => f.parent_ext_id || ''), f => f.row.folder_ext_id, ({ row: f, depth }) => {
      const active = f.folder_ext_id === state.folder, row = el('div', 'em-folder-row' + (active ? ' active' : '')), pick = button('', () => this.view.pickFolder(f), 'em-folder-btn'), drafts = f.folder_role === 'drafts', count = drafts ? f.total_count + f.draft_count : f.unread_count;
      row.dataset.folder = f.folder_ext_id; row.style.paddingInlineStart = depth * 12 + 'px'; if (active) pick.setAttribute('aria-current', 'true');
      pick.append(icon(folderIcon(f.folder_role)), el('span', 'em-folder-name', f.name)); if (count) pick.append(el('span', 'em-folder-count' + (drafts ? ' muted' : ''), String(count))); row.append(pick);
      if (this.clearable(f)) { const label = tr("js.extchat.mail_folder_empty"), empty = holdButton(label, () => { void this.run(() => this.view.emptyFolder(f)); }); empty.className += ' em-inline-chip em-empty-btn'; empty.title = label + ' · ' + empty.title; row.append(empty); }
      const perm = el('label', 'em-ai-perm ' + (f.agent_read_opt_in ? 'allowed' : 'excluded')), box = check(tr("js.extchat.mail_ai_read_folder", f.name), on => { void this.run(async () => { try { await this.view.allowAI(f, on); } catch (error) { box.checked = !on; throw error; } }); }, 'em-ai-perm-input');
      box.checked = f.agent_read_opt_in; perm.title = f.agent_read_opt_in ? tr("js.extchat.mail_ai_allowed") : tr("js.extchat.mail_ai_excluded"); perm.append(box, el('span', '', 'AI')); row.append(perm); return row;
    }, f => JSON.stringify([f.row, f.depth, f.row.folder_ext_id === state.folder, this.clearable(f.row)]));
  }
  private clearable(f: MailFolder): boolean { return ['trash', 'junk'].includes(f.folder_role || '') && f.total_count > 0 && this.view.listing.allows('folder-empty', f); }
}
