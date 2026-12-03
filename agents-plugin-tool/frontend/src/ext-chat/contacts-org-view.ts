import { blobURL, button, el, field, query, report, tr } from './api.ts';
import type { ChatAPI, OrgNode, User } from './api.ts';
import { KeyedList } from './state.ts';
export function hierarchy<T>(rows: readonly T[], id: (r:T)=>string, parent: (r:T)=>string): {row:T; depth:number}[] {
  const result: {row:T; depth:number}[] = [], seen = new Set<string>(), ids = new Set(rows.map(id));
  const visit = (row:T,depth:number): void => { if (seen.has(id(row))) return; seen.add(id(row)); result.push({row,depth}); for (const child of rows) if (parent(child) === id(row)) visit(child,Math.min(12,depth+1)); };
  for (const row of rows) if (!parent(row) || !ids.has(parent(row))) visit(row,0);
  for (const row of rows) visit(row,0); return result;
}
export function profile(api: ChatAPI, plugin: string, workspace: string, id: string, caps: ReadonlySet<string>, openDM: (ids:string[])=>void): void {
  if (!id) return;
  const dialog = el('dialog','ec-dialog'), body = el('div'), error = el('div','ec-error');
  dialog.append(body,error,button(tr("js.extchat.close"),()=>dialog.close())); dialog.onclose=()=>dialog.remove();
  document.body.append(dialog); dialog.showModal();
  void api.call<{users:User[]}>(api.plugin(plugin) + '/users' + query({workspace_id:workspace,ids:id})).then(result=>{
    if (!dialog.open) return; const user = result.users?.[0];
    if (!user) { body.textContent=tr("js.extchat.no_results");return; }
    if (user.avatar_ext_ref || user.avatar_blob_id) { const img=el('img','ec-avatar');img.alt='';img.src=blobURL(plugin,user.avatar_ext_ref || 'blob:'+user.avatar_blob_id,'avatar');body.append(img); }
    body.append(el('h3','',user.display_name),el('p','',[user.title,user.department,user.email,user.handle].filter(Boolean).join(' · ')));
    if (caps.has('open_dm')) body.append(button(tr("js.extchat.open_dm"),()=>{dialog.close();openDM([id]);}));
  }).catch(e=>report(e,error));
}
export class ContactsOrgView {
  readonly host = el('section','ec-pane ec-directory'); readonly api: ChatAPI; generation=0;
  constructor(api: ChatAPI, plugin: string, workspace: string, caps: ReadonlySet<string>, org: boolean, openDM: (ids:string[])=>void) {
    this.api=api;
    const form = el('form','ec-search-form'), input = el('input'), remote = el('input'), list = el('div','ec-scroll'), error = el('div','ec-error'), more = button(tr("js.extchat.more"),()=>{void load(true);});
    input.type='search'; input.placeholder=tr("js.extchat.contacts"); remote.type='checkbox'; let cursor='', users:User[]=[];
    const keyed = new KeyedList<User>(list);
    const renderUser = (u:User): HTMLElement => {
      const row=el('div','ec-person'), choose=button(u.display_name,()=>profile(api,plugin,workspace,u.ext_user_id,caps,openDM));
      row.append(choose,el('span','ec-muted',[u.department,u.title,u.email].filter(Boolean).join(' · ')));
      if (caps.has('open_dm')) row.append(button(tr("js.extchat.open_dm"),()=>openDM([u.ext_user_id]))); return row;
    };
    const load = async (append=false): Promise<void> => {
      const gen=++this.generation;
      try {
        if (org) {
          const res=await api.call<{nodes:OrgNode[];users:User[];fallback_mode:string}>(api.plugin(plugin)+'/org-tree'+query({workspace_id:workspace,refresh:remote.checked}));
          if (gen!==this.generation) return; list.replaceChildren();
          for (const {row,depth} of hierarchy(res.nodes || [],n=>n.org_node_ext_id,n=>n.parent_org_node_ext_id)) {
            const group=el('section','ec-org-group'); group.style.marginInlineStart=depth*14+'px';
            group.append(el('h4','',row.display_name+' · '+row.member_count));
            for (const user of res.users || []) if (user.org_node_ext_id===row.org_node_ext_id || (res.fallback_mode==='department_group' && user.department===row.display_name)) group.append(renderUser(user));
            list.append(group);
          }
          if (!(res.nodes || []).length) list.append(el('p','ec-empty',tr("js.extchat.no_results")));
        } else {
          const res=await api.call<{users:User[];next_cursor?:string}>(api.plugin(plugin)+'/users'+query({workspace_id:workspace,q:input.value,remote:remote.checked,cursor:append?cursor:undefined}));
          if (gen!==this.generation) return; users=append?[...users,...(res.users || [])]:res.users || [];cursor=res.next_cursor || '';
          keyed.update(users,u=>u.ext_user_id,renderUser); more.hidden=!cursor; error.textContent=users.length?'':tr("js.extchat.no_results");
        }
      } catch(e) { if(gen===this.generation) report(e,error); }
    };
    form.append(field(tr(org?"js.extchat.org":"js.extchat.contacts"),input),field(tr("js.extchat.remote"),remote),button(tr("js.extchat.refresh"),()=>{void load();}));
    if (org) input.hidden=true;
    form.onsubmit=e=>{e.preventDefault();void load();}; more.hidden=true;this.host.append(form,error,list,more);void load();
  }
}
