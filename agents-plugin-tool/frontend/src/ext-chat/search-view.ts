import { unescapeText } from './wsext-render.ts';
import { button, el, field, query, report, tr } from './api.ts';
import type { ChatAPI, Message } from './api.ts';
import { KeyedList } from './state.ts';
export class SearchView {
  readonly host = el('section','ec-pane ec-search'); readonly api: ChatAPI;
  constructor(api: ChatAPI, plugin: string, workspace: string, caps: ReadonlySet<string>, jump: (m:Message)=>void) {
    this.api = api;
    const form = el('form','ec-search-form'), input = el('input'), remote = el('input'), results = el('div','ec-scroll'), error = el('div','ec-error'), more = button(tr("js.extchat.more"),()=>{void search(true);});
    input.type = 'search'; input.required = true; input.placeholder = tr("js.extchat.search"); remote.type='checkbox'; remote.disabled = !caps.has('search_remote');
    form.append(field(tr("js.extchat.search"),input),field(tr(caps.has('search_remote') ? "js.extchat.remote" : "js.extchat.local"),remote),button(tr("js.extchat.search"),()=>{void search(false);}));
    let cursor = '', generation = 0, rows: (Message & {snippet?:string})[] = []; const keyed = new KeyedList<Message & {snippet?:string}>(results);
    const search = async (append: boolean): Promise<void> => {
      if (!input.value.trim()) return; const gen = ++generation; more.disabled=true;
      try { const page = await api.call<{hits: (Message & {snippet?:string})[]; next_cursor?: string}>('/search' + query({q:input.value,plugin_id:plugin,workspace_id:workspace,remote:remote.checked,cursor:append ? cursor : undefined}));
        if (gen !== generation || !this.host.isConnected) return;
        rows = append ? [...rows,...(page.hits || [])] : page.hits || []; cursor = page.next_cursor || '';
        keyed.update(rows,m=>[m.plugin_id,m.workspace_ext_id,m.conversation_ext_id,m.ext_msg_id].join('\0'),m=>button((m.mail_meta?.subject || m.sender_ext_id) + ' · ' + unescapeText(m.snippet || m.plain_fallback),()=>jump(m),'ec-search-hit'));
        error.textContent = rows.length ? '' : tr("js.extchat.no_results"); more.hidden=!cursor;
      } catch(e) { if (gen === generation) report(e,error); } finally { more.disabled=false; }
    };
    form.onsubmit=e=>{e.preventDefault();void search(false);}; more.hidden=true; this.host.append(form,error,results,more);
  }
}
