import { unescapeText } from './wsext-render.ts';
import { button, el, icon, query, report, tr, userDirectory } from './api.ts';
import type { ChatAPI, Message } from './api.ts';
import { KeyedList } from './state.ts';
import { ScrollMemory } from './detail-panel.ts';
import { fullDate, listDate } from './mail-list-model.ts';
import { validTimestamp } from '../conv-date-separator.ts';

export type SearchDomain = 'mail' | 'chat';
export interface SearchHit extends Message { snippet?: string; mail_subject?: string }
export interface SearchOptions {
  /** Limits hits to mail or to chat. Without it the server searches both. */
  domain?: SearchDomain;
}

const placeholder = (domain?: SearchDomain): string => domain === 'mail'
  ? tr("js.extchat.search_ph_mail")
  : domain === 'chat'
    ? tr("js.extchat.search_ph_chat")
    : tr("js.extchat.search");
const hint = (domain?: SearchDomain): string => domain === 'mail'
  ? tr("js.extchat.search_hint_mail")
  : tr("js.extchat.search_hint_chat");

/** The words the server looks for, longest first so a short one never splits a longer match. */
export function searchTokens(text: string): string[] {
  return [...new Set(text.split(/\s+/).map(word => word.replaceAll('"', '').toLowerCase()).filter(Boolean))].sort((a, b) => b.length - a.length).slice(0, 16);
}
const matcher = (tokens: readonly string[]): RegExp | null => tokens.length ? new RegExp(tokens.map(token => token.replace(/[\\^$.*+?()[\]{}|/]/g, '\\$&')).join('|'), 'giu') : null;

// Two lines of a wide card hold about this much.
const excerptCap = 280, excerptLead = 48;
/** One line of text around the first match. A hit can carry a whole mail body. */
export function excerpt(text: string, tokens: readonly string[]): string {
  const flat = text.replace(/[\s\u200b\u2060]+/g, ' ').trim(); if (flat.length <= excerptCap) return flat;
  const at = matcher(tokens)?.exec(flat)?.index ?? 0; let from = 0;
  if (at > excerptLead * 2) { from = at - excerptLead; const word = flat.indexOf(' ', from); if (word >= 0 && word < at) from = word + 1; }
  // A cut must not leave half of a surrogate pair at either end.
  const part = flat.slice(from, from + excerptCap).replace(/^[\udc00-\udfff]|[\ud800-\udbff]$/g, '');
  return (from ? '…' : '') + part + (from + excerptCap < flat.length ? '…' : '');
}
/** Text with every match in a mark. Only text nodes are built, so markup in it stays text. */
export function highlight(host: HTMLElement, text: string, tokens: readonly string[]): HTMLElement {
  const pattern = matcher(tokens); let from = 0;
  if (pattern) for (const match of text.matchAll(pattern)) {
    if (match.index > from) host.append(document.createTextNode(text.slice(from, match.index)));
    host.append(el('mark', '', match[0])); from = match.index + match[0].length;
  }
  if (from < text.length) host.append(document.createTextNode(text.slice(from)));
  return host;
}

const pill = (name: string, text: string, title: string): HTMLElement => {
  const n = el('span', 'ec-hit-pill'); n.title = title; if (name) n.append(icon(name)); n.append(el('span', '', text)); return n;
};

export class SearchView {
  readonly host = el('section', 'ec-pane ec-search'); readonly api: ChatAPI; readonly domain: SearchDomain | undefined;
  generation = 0; suspended = false; disposed = false; inflight: AbortController | null = null; readonly scroll = new ScrollMemory(); readonly scrollers: HTMLElement[]; readonly run: (append: boolean) => Promise<void>; readonly search: (text: string, domain?: SearchDomain) => Promise<void>;
  // The page that suspension interrupted, repeated on resume.
  request: { append: boolean } | null = null;

  constructor(api: ChatAPI, plugin: string, workspace: string, caps: ReadonlySet<string>, jump: (m: Message, domain?: SearchDomain) => void, options: SearchOptions = {}) {
    this.api = api; const defaultDomain = this.domain = options.domain, canRemote = caps.has('search_remote');
    let domain = defaultDomain;
    const form = el('form', 'ec-search-form'), well = el('div', 'ec-search-well'), input = el('input'), clear = button('×', () => { input.value = ''; clear.hidden = true; input.focus(); }, 'ec-icon-button ec-search-clear'), submit = button(tr("js.extchat.search"), () => {}, 'ec-primary ec-search-submit');
    const tools = el('div', 'ec-search-tools'), remoteLabel = el('label', 'ec-search-remote'), remote = el('input'), scope = el('span', 'ec-search-scope'), count = el('span', 'ec-search-count');
    const error = el('div', 'ec-error'), results = el('div', 'ec-scroll'), state = el('div', 'ec-search-state'), footer = el('div', 'ec-search-footer'), more = button(tr("js.extchat.more"), () => { void search(true); });
    input.type = 'search'; input.required = true; input.placeholder = placeholder(domain); input.setAttribute('aria-label', tr(domain === 'mail' ? "js.extchat.mail_search" : "js.extchat.search"));
    clear.title = tr("js.extchat.mail_search_clear"); clear.setAttribute('aria-label', clear.title); clear.hidden = true; submit.type = 'submit';
    // Without remote search the box could never be used, so only its label shows.
    remote.type = 'checkbox'; remote.disabled = remote.hidden = !canRemote; remoteLabel.append(remote, el('span', '', tr(canRemote ? "js.extchat.remote" : "js.extchat.local")));
    if (domain) scope.textContent = tr(domain === 'mail' ? "js.extchat.mail" : "js.extchat.chat"); scope.hidden = !domain; count.setAttribute('role', 'status');
    well.append(icon('search'), input, clear, submit); tools.append(remoteLabel, scope, count); form.noValidate = true; form.append(well, tools); footer.append(more);

    let cursor = '', submitted: { q: string; remote: boolean; domain?: SearchDomain } = { q: '', remote: false, domain }, tokens: string[] = [], rows: SearchHit[] = [], loaded = false; const keyed = new KeyedList<SearchHit>(results);
    const senderOf = (m: SearchHit): string => m.sender_display_name || userDirectory(plugin, workspace).get(m.sender_ext_id)?.display_name || m.sender_ext_id || '';
    const card = (m: SearchHit): HTMLElement => {
      const foundDomain = domain, node = button('', () => jump(m, foundDomain), 'ec-search-hit'), top = el('span', 'ec-hit-top'), meta = el('span', 'ec-hit-meta'), sender = senderOf(m), mail = domain === 'mail' || !!m.mail_meta;
      // A hit only the service knows may come without any subject, and then its sender names it.
      const title = (m.mail_meta?.subject || m.mail_subject || (m.mail_meta ? '' : sender)) || (mail ? tr("js.extchat.no_subject") : ''), at = validTimestamp(m.ts_ms), text = excerpt(unescapeText(m.snippet || m.plain_fallback || ''), tokens);
      // Not drawn. Keeps the parts apart in the button's name and in copied text.
      const gap = (): HTMLElement => el('span', 'ec-hit-gap', ' · ');
      top.append(highlight(el('span', 'ec-hit-title'), title, tokens));
      if (at !== null) { const iso = new Date(at).toISOString(), time = el('time', 'ec-hit-time', listDate(iso)); time.dateTime = iso; time.title = fullDate(iso); top.append(gap(), time); }
      node.append(top);
      if (sender && sender !== title) meta.append(gap(), highlight(el('span', 'ec-hit-sender'), sender, tokens));
      if (m.attachments?.length) meta.append(gap(), pill('paperclip', String(m.attachments.length), tr("js.extchat.mail_attachments")));
      // Every archived mail is marked as such. Only one the server no longer has is worth a word.
      if (mail && m.deleted_at_ms > 0) meta.append(gap(), pill('', tr("js.extchat.mail_local_copy"), tr("js.extchat.mail_local_copy_hint")));
      if (meta.childElementCount) node.append(meta);
      if (text) node.append(gap(), highlight(el('span', 'ec-hit-snippet'), text, tokens));
      return node;
    };
    const render = (busy = false): void => {
      const failed = !!error.textContent; results.setAttribute('aria-busy', String(busy)); count.className = 'ec-search-count' + (busy ? ' busy' : '');
      results.hidden = !rows.length; footer.hidden = !cursor; more.disabled = busy; state.hidden = !!rows.length || busy || failed;
      count.textContent = busy ? tr("js.extchat.mail_loading") : rows.length ? tr(cursor ? "js.extchat.mail_shown" : "js.extchat.mail_all_shown", rows.length) : '';
      if (!state.hidden) state.replaceChildren(icon(domain === 'mail' ? 'mail' : 'search'), ...(loaded ? [el('strong', '', tr("js.extchat.no_results")), el('span', '', '“' + submitted.q.trim() + '”')] : [el('span', '', hint(domain))]));
    };
    const search = async (append: boolean): Promise<void> => {
      if (!append) { if (!input.value.trim()) { input.focus(); return; } submitted = { q: input.value, remote: remote.checked, domain: defaultDomain }; }
      await run(append);
    };
    const run = async (append: boolean): Promise<void> => {
      if (this.disposed) return; this.request = { append }; if (this.suspended) return;
      const gen = ++this.generation; this.inflight?.abort(); const controller = new AbortController(); this.inflight = controller; error.textContent = ''; render(true);
      try {
        const page = await api.call<{ hits: SearchHit[]; next_cursor?: string }>('/search' + query({ ...submitted, plugin_id: plugin, workspace_id: workspace, cursor: append ? cursor : undefined }), 'GET', undefined, controller.signal);
        if (gen !== this.generation) return;
        // The box keeps naming the drawer's own domain, which the next submitted search uses.
        domain = submitted.domain;
        scope.textContent = domain ? tr(domain === 'mail' ? "js.extchat.mail" : "js.extchat.chat") : ''; scope.hidden = !domain;
        rows = append ? [...rows, ...(page.hits || [])] : page.hits || []; cursor = page.next_cursor || ''; loaded = true;
        if (!append) { tokens = searchTokens(submitted.q); results.scrollTop = 0; }
        // The words are part of a card, so a new search marks a kept hit again.
        keyed.update(rows, m => [m.plugin_id, m.workspace_ext_id, m.conversation_ext_id, m.ext_msg_id].join('\0'), card, m => JSON.stringify([domain, tokens, senderOf(m), m]));
      } catch (e) { if (gen === this.generation) report(e, error); } finally { if (gen === this.generation) { this.request = null; this.inflight = null; render(); } }
    };
    this.search = async (text, override = defaultDomain) => { if (!text.trim() || this.disposed) return; input.value = text; clear.hidden = false; submitted = { q: text, remote: remote.checked, domain: override }; await run(false); };
    this.run = run; this.scrollers = [this.host, results];
    input.oninput = () => { clear.hidden = !input.value; };
    form.onsubmit = e => { e.preventDefault(); void search(false); }; this.host.append(form, error, results, state, footer); render();
  }
  setActive(active: boolean): void {
    if (this.disposed || this.suspended === !active) return;
    if (!active) { this.suspended = true; this.scroll.capture(this.scrollers); this.generation++; this.inflight?.abort(); this.inflight = null; return; }
    this.suspended = false; this.scroll.restore(); if (this.request) void this.run(this.request.append);
  }
  dispose(): void { if (this.disposed) return; this.disposed = true; this.generation++; this.request = null; this.inflight?.abort(); this.inflight = null; }
}
