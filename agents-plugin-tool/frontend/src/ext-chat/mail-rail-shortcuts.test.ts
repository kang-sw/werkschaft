import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { MailFilters, MailFolder } from './mail-list-model.ts';
import type { MailRailHost } from './mail-rail-shortcuts.ts';

// Small DOM that loses focus and scroll the way a browser does when a node is
// taken out, and counts every node put in.
class Node {
  children: Node[] = []; parent: Node | null = null; dataset: Record<string, string> = {}; attributes = new Map<string, string>(); className = ''; text = ''; title = ''; type = ''; hidden = false; top = 0; moves = 0; onclick: (() => void) | null = null; readonly tag: string;
  constructor(tag: string) { this.tag = tag; }
  get firstElementChild(): Node | null { return this.children[0] || null; }
  get lastElementChild(): Node | null { return this.children.at(-1) || null; }
  get nextElementSibling(): Node | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] || null; }
  get textContent(): string { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(text: string) { this.replaceChildren(); this.text = text; }
  get scrollTop(): number { return this.top; }
  set scrollTop(top: number) { this.top = top; }
  contains(node: Node | null): boolean { for (let n = node; n; n = n.parent) if (n === this) return true; return false; }
  remove(): void { if (!this.parent) return; if (this.contains(dom.activeElement)) dom.activeElement = null; this.parent.children.splice(this.parent.children.indexOf(this), 1); this.parent = null; this.top = 0; }
  insertBefore(n: Node, before: Node | null): void { n.remove(); n.moves++; n.parent = this; this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, n); }
  append(...nodes: Node[]): void { for (const n of nodes) this.insertBefore(n, null); }
  replaceChildren(...nodes: Node[]): void { for (const n of [...this.children]) n.remove(); this.text = ''; this.append(...nodes); }
  setAttribute(name: string, value: string): void { this.attributes.set(name, value); }
  getAttribute(name: string): string | null { return this.attributes.get(name) ?? null; }
  removeAttribute(name: string): void { this.attributes.delete(name); }
  focus(): void { dom.activeElement = this; }
}
const dom = { activeElement: null as Node | null, createElement: (tag: string) => new Node(tag), createElementNS: (_: string, tag: string) => new Node(tag) };
for (const [name, value] of Object.entries({ document: dom, window: { wsT: (key: string, ...args: unknown[]) => [key.replace('js.extchat.', ''), ...args].join(' ') } })) Object.defineProperty(globalThis, name, { value, configurable: true });
const { MailRailShortcuts, mailRailState } = await import('./mail-rail-shortcuts.ts');

const folder = (id: string, role = '', unread = 0, extra: Partial<MailFolder> = {}): MailFolder => ({ folder_ext_id: id, folder_role: role, name: id, total_count: 9, unread_count: unread, draft_count: 0, agent_read_opt_in: false, mail: true, mail_triage: true, ...extra });
const mixed = (): MailFolder[] => [folder('Zebra'), folder('Bin', 'trash'), folder('Spam', 'junk'), folder('In', 'inbox', 5), folder('Atlas', '', 120), folder('Old', 'archive'), folder('Notes', 'drafts', 4, { draft_count: 2 }), folder('Out', 'sent')];

function fixture(folders = mixed()) {
  const asked: unknown[] = [], state = { folder: 'In', filters: { starred_only: false, unread_only: false } as MailFilters }, listing = { folders, state }, box = { open: false };
  const view = {
    listing, get rail() { return box.open ? null : mailRailState(view.listing as unknown as MailRailHost['listing']); },
    filter: (change: Partial<MailFilters>) => { asked.push(change); Object.assign(state.filters, change); }, pickFolder: (f: MailFolder) => { asked.push(f); },
  };
  const host = view as unknown as MailRailHost, rail = new MailRailShortcuts(), [divider, slot] = rail.nodes as unknown as [Node, Node];
  const at = (key: string): Node => { const hit = slot.children.find(n => n.dataset.shortcut === key); assert(hit, 'missing ' + key); return hit; };
  dom.activeElement = null; rail.update(host);
  return { asked, state, listing, box, host, rail, divider, slot, at, keys: () => slot.children.map(n => n.dataset.shortcut ?? n.className), badge: (key: string): string => { const n = at(key).lastElementChild!; return n.hidden ? '' : n.textContent; } };
}

test('filters come first, then folders by role, then the others as listed', () => {
  const f = fixture();
  assert.deepEqual(f.keys(), ['starred', 'unread', 'ec-rail-subdivider', 'folder:In', 'folder:Out', 'folder:Notes', 'folder:Old', 'folder:Spam', 'folder:Bin', 'folder:Zebra', 'folder:Atlas']);
  assert(!f.slot.hidden && !f.divider.hidden); assert.equal(f.slot.getAttribute('aria-label'), 'mail_shortcuts');
  assert.deepEqual(f.listing.folders.map(x => x.name).slice(0, 2), ['Zebra', 'Bin'], 'the listing keeps its own order');
});

test('every button says what it is, what is unread and what is current', () => {
  const f = fixture(), said = (key: string): unknown[] => { const n = f.at(key); assert.equal(n.title, n.getAttribute('aria-label')); return [n.title, f.badge(key), n.getAttribute('aria-current')]; };
  assert.deepEqual(said('folder:In'), ['mail_shortcut_unread In 5', '5', 'true']); assert.deepEqual(said('folder:Atlas'), ['mail_shortcut_unread Atlas 120', '99+', null]); assert.deepEqual(said('folder:Out'), ['Out', '', null]);
  assert.deepEqual(said('folder:Notes'), ['Notes', '', null], 'own drafts are not unread mail');
  assert.deepEqual(['starred', 'unread'].map(key => [f.at(key).title, f.at(key).getAttribute('aria-pressed')]), [['mail_filter_starred', 'false'], ['mail_filter_unread', 'false']]);
  // Folders without a sign of their own differ by their first letter.
  assert.deepEqual(['In', 'Old', 'Spam', 'Zebra', 'Atlas'].map(id => f.at('folder:' + id).firstElementChild!.dataset.initial), ['', '', '', 'Z', 'A']);
  f.state.folder = 'Out'; f.state.filters.starred_only = true; f.rail.update(f.host);
  assert.deepEqual([f.at('folder:In').getAttribute('aria-current'), f.at('folder:Out').getAttribute('aria-current'), f.at('starred').getAttribute('aria-pressed')], [null, 'true', 'true']);
});

test('a press goes to the view, with the folder as it is now', () => {
  const f = fixture(), press = (key: string): void => f.at(key).onclick!();
  press('starred'); press('starred'); press('unread');
  assert.deepEqual(f.asked.splice(0), [{ starred_only: true }, { starred_only: false }, { unread_only: true }]);
  const fresh = folder('Notes', 'drafts', 0, { draft_count: 3 }); f.listing.folders = [...f.listing.folders.filter(x => x.name !== 'Notes'), fresh]; f.rail.update(f.host);
  press('folder:Notes'); assert.equal(f.asked[0], fresh);
});

test('new counts leave every button, the focus and the scroll where they are', () => {
  const f = fixture(), before = [...f.slot.children], moves = before.map(n => n.moves), glyphs = before.map(n => n.firstElementChild?.firstElementChild); f.at('folder:In').focus(); f.slot.scrollTop = 40;
  f.listing.folders = mixed().map(x => ({ ...x, unread_count: x.name === 'In' ? 6 : 0 })); f.rail.update(f.host);
  assert.equal(f.badge('folder:In'), '6'); assert.equal(f.badge('folder:Atlas'), ''); assert.equal(f.at('folder:Atlas').title, 'Atlas');
  assert.deepEqual(f.slot.children.map((n, i) => n === before[i]), before.map(() => true)); assert.deepEqual(before.map(n => n.moves), moves, 'no button is put in again'); assert.deepEqual(before.map(n => n.firstElementChild?.firstElementChild === glyphs[before.indexOf(n)]), before.map(() => true));
  assert.equal(dom.activeElement, f.at('folder:In')); assert.equal(f.slot.scrollTop, 40);
});

test('a folder that comes or goes does not move the focused one', () => {
  const f = fixture(), inbox = f.at('folder:In'), atlas = f.at('folder:Atlas'); atlas.focus();
  f.listing.folders = [...mixed().filter(x => x.name !== 'Zebra' && x.name !== 'Out'), folder('New')]; f.rail.update(f.host);
  assert.deepEqual(f.keys().slice(3), ['folder:In', 'folder:Notes', 'folder:Old', 'folder:Spam', 'folder:Bin', 'folder:Atlas', 'folder:New']);
  assert.equal(f.at('folder:In'), inbox); assert.equal(f.at('folder:Atlas'), atlas); assert.equal(dom.activeElement, atlas); assert.equal(atlas.moves, 1);
});

test('nothing is left without a view or beside an open folder pane', () => {
  const f = fixture(), empty = (): void => { assert(f.slot.hidden && f.divider.hidden); assert.equal(f.slot.children.length, 0); }, stale = f.at('starred');
  f.box.open = true; f.rail.update(f.host); empty(); stale.onclick!(); assert.deepEqual(f.asked, [], 'a removed button does nothing');
  f.box.open = false; f.rail.update(f.host); assert(!f.slot.hidden); assert.equal(f.slot.children.length, 11);
  f.rail.update(null); empty(); f.rail.update(null); empty();
});
