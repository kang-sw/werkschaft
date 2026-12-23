import { unescapeText } from './wsext-render.ts';
import { button, el, field, query, report, tr } from './api.ts';
import type { ChatAPI, Message } from './api.ts';
import { KeyedList } from './state.ts';
import { ScrollMemory } from './detail-panel.ts';
export class SearchView {
  readonly host = el('section','ec-pane ec-search'); readonly api: ChatAPI;
  generation=0; suspended=false; disposed=false; inflight:AbortController|null=null; readonly scroll=new ScrollMemory(); readonly scrollers:HTMLElement[]; readonly run:(append:boolean)=>Promise<void>;
  // The page that suspension interrupted, repeated on resume.
  request:{append:boolean}|null=null;
  constructor(api: ChatAPI, plugin: string, workspace: string, caps: ReadonlySet<string>, jump: (m:Message)=>void) {
    this.api = api;
    const form = el('form','ec-search-form'), input = el('input'), remote = el('input'), results = el('div','ec-scroll'), error = el('div','ec-error'), more = button(tr("js.extchat.more"),()=>{void search(true);});
    input.type = 'search'; input.required = true; input.placeholder = tr("js.extchat.search"); remote.type='checkbox'; remote.disabled = !caps.has('search_remote');
    form.append(field(tr("js.extchat.search"),input),field(tr(caps.has('search_remote') ? "js.extchat.remote" : "js.extchat.local"),remote),button(tr("js.extchat.search"),()=>{void search(false);}));
    let cursor = '', submitted = {q:'',remote:false}, rows: (Message & {snippet?:string})[] = []; const keyed = new KeyedList<Message & {snippet?:string}>(results);
    const search = async (append: boolean): Promise<void> => {
      if (!append) { if (!input.value.trim()) return; submitted = {q:input.value,remote:remote.checked}; }
      await run(append);
    };
    const run = async (append: boolean): Promise<void> => {
      if (this.disposed) return; this.request={append}; if (this.suspended) return;
      const gen = ++this.generation; this.inflight?.abort(); const controller = new AbortController(); this.inflight=controller; more.disabled=true;
      try { const page = await api.call<{hits: (Message & {snippet?:string})[]; next_cursor?: string}>('/search' + query({...submitted,plugin_id:plugin,workspace_id:workspace,cursor:append ? cursor : undefined}),'GET',undefined,controller.signal);
        if (gen !== this.generation) return;
        rows = append ? [...rows,...(page.hits || [])] : page.hits || []; cursor = page.next_cursor || '';
        keyed.update(rows,m=>[m.plugin_id,m.workspace_ext_id,m.conversation_ext_id,m.ext_msg_id].join('\0'),m=>button((m.mail_meta?.subject || m.sender_ext_id) + ' · ' + unescapeText(m.snippet || m.plain_fallback),()=>jump(m),'ec-search-hit'));
        error.textContent = rows.length ? '' : tr("js.extchat.no_results"); more.hidden=!cursor;
      } catch(e) { if (gen === this.generation) report(e,error); } finally { if (gen === this.generation) { this.request=null; this.inflight=null; more.disabled=false; } }
    };
    this.run=run; this.scrollers=[this.host,results];
    form.onsubmit=e=>{e.preventDefault();void search(false);}; more.hidden=true; this.host.append(form,error,results,more);
  }
  setActive(active: boolean): void {
    if (this.disposed || this.suspended === !active) return;
    if (!active) { this.suspended=true; this.scroll.capture(this.scrollers); this.generation++; this.inflight?.abort(); this.inflight=null; return; }
    this.suspended=false; this.scroll.restore(); if (this.request) void this.run(this.request.append);
  }
  dispose(): void { if (this.disposed) return; this.disposed=true; this.generation++; this.request=null; this.inflight?.abort(); this.inflight=null; }
}
