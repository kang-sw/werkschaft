import { avatar, userDirectory, blobURL, button, el, field, query, report, tr } from './api.ts';
import type { ChatAPI, OrgNode, User } from './api.ts';
import { detailPanel, ScrollMemory } from './detail-panel.ts';
import { KeyedList } from './state.ts';
export function hierarchy<T>(rows: readonly T[], id: (r:T)=>string, parent: (r:T)=>string): {row:T; depth:number}[] {
  const result: {row:T; depth:number}[] = [], seen = new Set<string>(), ids = new Set(rows.map(id));
  const visit = (row:T,depth:number): void => { if (seen.has(id(row))) return; seen.add(id(row)); result.push({row,depth}); for (const child of rows) if (parent(child) === id(row)) visit(child,Math.min(12,depth+1)); };
  for (const row of rows) if (!parent(row) || !ids.has(parent(row))) visit(row,0);
  for (const row of rows) visit(row,0); return result;
}
export function profile(api: ChatAPI, plugin: string, workspace: string, id: string, caps: ReadonlySet<string>, openDM: (ids:string[])=>void, parent: HTMLElement|null = document.querySelector<HTMLElement>('#ecdrawer .ec-view-slot'), searchMail?: (text: string) => void): void {
  if (!id || !parent) return;
  const panel=detailPanel(parent,tr("js.extchat.contacts")),body=panel.body,error=el('div','ec-error');body.append(error);
  void api.call<{users:User[]}>(api.plugin(plugin) + '/users' + query({workspace_id:workspace,ids:id})).then(result=>{
    for(const u of result.users || [])userDirectory(plugin,workspace).set(u.ext_user_id,u);
    if (!panel.host.isConnected) return; const user = result.users?.[0];
    if (!user) { body.textContent=tr("js.extchat.no_results");return; }
    if (user.avatar_ext_ref || user.avatar_blob_id) { const img=el('img','ec-avatar');img.alt='';img.src=blobURL(plugin,user.avatar_ext_ref || 'blob:'+user.avatar_blob_id,'avatar');body.append(img); }
    body.append(el('h3','',user.display_name),el('p','',[user.title,user.department,user.email,user.handle].filter(Boolean).join(' · ')));
    if (caps.has('mail') && searchMail) body.append(button(tr("js.extchat.mail_search"), () => { panel.close(); searchMail(user.email || user.display_name); }, 'ec-contact-mail-search'));
    if (caps.has('open_dm')) body.append(button(tr("js.extchat.open_dm"),()=>{panel.close();openDM([id]);}));
  }).catch(e=>report(e,error));
}
interface OrgSnapshot { nodes:OrgNode[]; users:User[]; fallback_mode:string }
export class ContactsOrgView {
  readonly host = el('section','ec-pane ec-directory'); readonly api: ChatAPI; generation=0;
  searchTimer=0; inflight:AbortController|null=null; disposed=false; suspended=false;
  // The load that suspension interrupted, repeated on resume.
  request:{append:boolean;refresh:boolean}|null=null; readonly scroll=new ScrollMemory(); readonly scrollers:HTMLElement[];
  readonly load:(append:boolean,refresh:boolean)=>Promise<void>; readonly cancel:()=>void;
  constructor(api: ChatAPI, plugin: string, workspace: string, caps: ReadonlySet<string>, org: boolean, openDM: (ids:string[])=>void, searchMail?: (text: string) => void) {
    this.api=api;
    const form = el('form','ec-search-form'), input = el('input'), remote = el('input'), list = el('div','ec-scroll'), error = el('div','ec-error'), more = button(tr("js.extchat.more"),()=>{void load(true);});
    input.type='search'; input.placeholder=tr("js.extchat.contacts"); remote.type='checkbox'; let cursor='', users:User[]=[], orgSnapshot:OrgSnapshot|null=null;
    const keyed = new KeyedList<User>(list);
    const renderUser = (u:User): HTMLElement => {
      const row=el('div','ec-person'), choose=button(u.display_name,()=>profile(api,plugin,workspace,u.ext_user_id,caps,openDM,this.host.parentElement,searchMail));
      choose.title=u.display_name;const text=el('div','ec-person-text'),meta=el('div','ec-person-meta');for(const value of [u.title,u.department,u.email].filter(Boolean))meta.append(el('small','ec-muted',value));text.append(choose,meta);row.append(avatar(plugin,u.display_name,u.avatar_blob_id,u.avatar_ext_ref),text);
      if (caps.has('open_dm')) row.append(button(tr("js.extchat.open_dm"),()=>openDM([u.ext_user_id]))); return row;
    };
    const renderOrg = (res:OrgSnapshot): void => {
      list.replaceChildren();
      const q=input.value.trim().toLocaleLowerCase(),matched=new Set<string>();
      const matches=(u:User):boolean=>[u.display_name,u.title,u.department,u.email].some(v=>v?.toLocaleLowerCase().includes(q));
      for(const node of res.nodes || [])if(!q || node.display_name.toLocaleLowerCase().includes(q) || (res.users || []).some(u=>(u.org_node_ext_id===node.org_node_ext_id || u.department===node.display_name) && matches(u)))matched.add(node.org_node_ext_id);
      for(const id of [...matched]){let n=res.nodes.find(n=>n.org_node_ext_id===id);const seen=new Set<string>();while(n?.parent_org_node_ext_id && !seen.has(n.parent_org_node_ext_id)){seen.add(n.parent_org_node_ext_id);matched.add(n.parent_org_node_ext_id);n=res.nodes.find(p=>p.org_node_ext_id===n!.parent_org_node_ext_id);}}
      for (const {row,depth} of hierarchy(res.nodes || [],n=>n.org_node_ext_id,n=>n.parent_org_node_ext_id)) {
        if(!matched.has(row.org_node_ext_id))continue;const group=el('details','ec-org-group');group.open=true;group.dataset.depth=String(Math.min(3,depth));
        const summary=el('summary');summary.append(el('h4','',row.display_name),el('span','ec-unread',String(row.member_count)));group.append(summary);
        for (const user of res.users || []) if ((user.org_node_ext_id===row.org_node_ext_id || (res.fallback_mode==='department_group' && user.department===row.display_name)) && (!q || matches(user) || row.display_name.toLocaleLowerCase().includes(q))) group.append(renderUser(user));
        list.append(group);
      }
      if (!list.childElementCount) list.append(el('p','ec-empty',tr("js.extchat.no_results")));
    };
    let orgFetch:{promise:Promise<OrgSnapshot>;controller:AbortController}|null=null;
    const fetchOrg=(refresh:boolean):Promise<OrgSnapshot>=>{
      if(orgFetch && !refresh) return orgFetch.promise;
      orgFetch?.controller.abort();
      const controller=new AbortController(); this.inflight=controller;
      let promise!:Promise<OrgSnapshot>;
      promise=(async():Promise<OrgSnapshot>=>{
        try{
          const res=await api.call<OrgSnapshot>(api.plugin(plugin)+'/org-tree'+query({workspace_id:workspace,refresh}),'GET',undefined,controller.signal);
          if(controller.signal.aborted)return res;
          orgSnapshot=res;
          for(const u of res.users || [])userDirectory(plugin,workspace).set(u.ext_user_id,u);
          if(orgFetch?.promise===promise)orgFetch=null;
          if(this.inflight===controller)this.inflight=null;
          return res;
        }catch(e){
          if(orgFetch?.promise===promise)orgFetch=null;
          if(this.inflight===controller)this.inflight=null;
          throw e;
        }
      })();
      orgFetch={promise,controller};
      return promise;
    };
    const load = async (append=false, explicitRefresh=false): Promise<void> => {
      if (this.disposed) return;
      this.request={append,refresh:explicitRefresh};if(this.suspended)return;
      const gen=++this.generation;
      try {
        error.textContent='';more.hidden=true;
        if (org) {
          if (orgSnapshot && !explicitRefresh) { renderOrg(orgSnapshot); return; }
          const res=await fetchOrg(explicitRefresh);
          if (gen!==this.generation) return;
          renderOrg(res);
          return;
        }
        this.inflight?.abort(); const controller=new AbortController(); this.inflight=controller;
        {
          const res=await api.call<{users:User[];next_cursor?:string}>(api.plugin(plugin)+'/users'+query({workspace_id:workspace,q:input.value,remote:remote.checked,cursor:append?cursor:undefined}),'GET',undefined,controller.signal);
          if (gen!==this.generation) return; for(const u of res.users || [])userDirectory(plugin,workspace).set(u.ext_user_id,u);users=append?[...users,...(res.users || [])]:res.users || [];cursor=res.next_cursor || '';
          keyed.update(users,u=>u.ext_user_id,renderUser); more.hidden=!cursor; error.textContent=users.length?'':tr("js.extchat.no_results");
        }
      } catch(e) { if(gen===this.generation) report(e,error); }
      finally { if(gen===this.generation) this.request=null; }
    };
    this.load=load;this.cancel=()=>{this.inflight?.abort();this.inflight=null;orgFetch?.controller.abort();orgFetch=null;};this.scrollers=[this.host,list];
    form.append(field(tr(org?"js.extchat.org":"js.extchat.contacts"),input),field(tr("js.extchat.remote"),remote),button(tr("js.extchat.refresh"),()=>{window.clearTimeout(this.searchTimer);void load(false,true);}));
    const toggle=el('div','ec-directory-toggle');toggle.setAttribute('role','tablist');
    const listLabel=tr("js.extchat.directory_list");
    const listTab=button(listLabel==="js.extchat.directory_list"?tr("js.extchat.contacts"):listLabel,()=>{org=false;update();void load();});
    const orgTab=button(tr("js.extchat.org"),()=>{org=true;update();void load();});
    const update=():void=>{for(const [b,active] of [[listTab,!org],[orgTab,org]] as const){b.setAttribute('role','tab');b.setAttribute('aria-selected',String(active));}more.hidden=true;list.replaceChildren();keyed.nodes.clear();};
    listTab.disabled=!caps.has('user_directory');toggle.append(listTab,orgTab);form.prepend(toggle);update();
    input.oninput=()=>{
      if (org) { if (orgSnapshot) renderOrg(orgSnapshot); else void load(); return; }
      window.clearTimeout(this.searchTimer);
      this.searchTimer=window.setTimeout(()=>{this.searchTimer=0;void load();},250);
    };
    form.onsubmit=e=>{e.preventDefault();window.clearTimeout(this.searchTimer);if(org&&orgSnapshot)renderOrg(orgSnapshot);else void load();}; more.hidden=true;this.host.append(form,error,list,more);void load();
  }
  setActive(active:boolean):void{
    if(this.disposed || this.suspended===!active)return;
    if(!active){
      this.suspended=true;this.scroll.capture(this.scrollers);
      if(this.searchTimer){window.clearTimeout(this.searchTimer);this.searchTimer=0;this.request={append:false,refresh:false};}
      this.generation++;this.cancel();return;
    }
    this.suspended=false;this.scroll.restore();if(this.request)void this.load(this.request.append,this.request.refresh);
  }
  dispose():void{if(this.disposed)return;this.disposed=true;this.generation++;this.request=null;window.clearTimeout(this.searchTimer);this.cancel();}
}
