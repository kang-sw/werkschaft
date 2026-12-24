import { button, el, tr } from './api.ts';
import { folderIcon } from './mail-folders.ts';
import { label, setAttr, setData, setIcon, setText, show } from './mail-list-dom.ts';
import type { MailFilters, MailFolder, MailListing } from './mail-list-model.ts';

/** Only what the shortcuts draw, so that nothing else about the mails can disturb them. */
export interface MailRailState { folder: string; starred: boolean; unread: boolean; folders: { id: string; role: string; name: string; unread: number }[] }
export interface MailRailHost { readonly rail: MailRailState | null; readonly listing: MailListing; filter(change: Partial<MailFilters>): void; pickFolder(folder: MailFolder): void }

const roles = ['inbox', 'sent', 'drafts', 'archive', 'junk', 'trash'];
const rank = (role: string): number => { const at = roles.indexOf(role); return at < 0 ? roles.length : at; };

/** Folders by role, then the others as listed. Drafts are the user's own, so none of them counts as unread. */
export function mailRailState({ folders, state }: Pick<MailListing, 'folders' | 'state'>): MailRailState {
  const rows = folders.map(f => ({ id: f.folder_ext_id, role: f.folder_role || '', name: f.name, unread: f.folder_role === 'drafts' ? 0 : f.unread_count }));
  return { folder: state.folder, starred: state.filters.starred_only, unread: state.filters.unread_only, folders: rows.sort((a, b) => rank(a.role) - rank(b.role)) };
}

/**
 * Mail filters and folders in the rail, for as long as the folder pane is
 * hidden. The nodes stay the same: whoever rebuilds the rail puts them back.
 */
export class MailRailShortcuts {
  private readonly divider = el('div', 'ec-rail-divider'); private readonly host = el('div', 'ec-rail-mail-shortcuts'); private readonly items = new Map<string, HTMLElement>(); private view: MailRailHost | null = null;
  readonly nodes: readonly HTMLElement[] = [this.divider, this.host];

  constructor() { this.divider.hidden = this.host.hidden = true; this.host.setAttribute('role', 'group'); this.host.setAttribute('aria-label', tr("js.extchat.mail_shortcuts")); }

  /** Shows what the view offers. Without a view, or while its folder pane is open, nothing is left here. */
  update(view: MailRailHost | null): void {
    const state = view?.rail; this.view = state ? view : null; show(this.divider, !!state); show(this.host, !!state);
    if (!state) { if (this.items.size) { this.items.clear(); this.host.replaceChildren(); } return; }
    const keys = ['starred', 'unread', '', ...state.folders.map(f => 'folder:' + f.id)], keep = new Set(keys);
    // Gone ones leave first, so the rest need not move and the focused button keeps the focus.
    for (const [key, item] of this.items) if (!keep.has(key)) { item.remove(); this.items.delete(key); }
    let at = this.host.firstElementChild;
    for (const key of keys) { let item = this.items.get(key); if (!item) { item = this.make(key); this.items.set(key, item); } if (item === at) at = at.nextElementSibling; else this.host.insertBefore(item, at); }
    this.toggle('starred', state.starred, tr("js.extchat.mail_filter_starred")); this.toggle('unread', state.unread, tr("js.extchat.mail_filter_unread"));
    for (const f of state.folders) {
      const item = this.items.get('folder:' + f.id)!, glyph = item.firstElementChild as HTMLElement, badge = item.lastElementChild as HTMLElement, sign = folderIcon(f.role);
      // Several folders share the plain sign, so the first letter tells them apart.
      setIcon(glyph, sign); setData(glyph, 'initial', sign === 'folder' ? (Array.from(f.name.trim())[0] || '').toLocaleUpperCase() : '');
      show(badge, f.unread > 0); setText(badge, f.unread > 99 ? '99+' : String(f.unread)); label(item, f.unread > 0 ? tr("js.extchat.mail_shortcut_unread", f.name, f.unread) : f.name);
      if (f.id === state.folder) setAttr(item, 'aria-current', 'true'); else if (item.getAttribute('aria-current')) item.removeAttribute('aria-current');
    }
  }
  private toggle(key: string, on: boolean, text: string): void { const item = this.items.get(key)!; label(item, text); setAttr(item, 'aria-pressed', String(on)); }
  private make(key: string): HTMLElement {
    if (!key) return el('div', 'ec-rail-subdivider');
    const item = button('', () => this.press(key), 'ec-rail-shortcut'), glyph = el('span', 'ec-rail-glyph'); item.dataset.shortcut = key; item.append(glyph);
    if (key === 'starred') setIcon(glyph, 'star'); else if (key === 'unread') glyph.append(el('span', 'ec-rail-dot')); else item.append(el('span', 'ec-rail-badge'));
    return item;
  }
  private press(key: string): void {
    const { view } = this; if (!view) return; const { filters } = view.listing.state;
    if (key === 'starred') { view.filter({ starred_only: !filters.starred_only }); return; }
    if (key === 'unread') { view.filter({ unread_only: !filters.unread_only }); return; }
    const folder = view.listing.folders.find(f => 'folder:' + f.folder_ext_id === key); if (folder) view.pickFolder(folder);
  }
}
