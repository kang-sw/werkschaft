import { button, el, field, icon, report, tr } from './api.ts';
import type { ChatAPI, Drawer, Plugin, Runtime } from './api.ts';
import { available, drawerAccents } from './capabilities.ts';

export interface HostBridge { openRegister():void; closeStore():void; height():number }
export class AddPopover {
  readonly host=el('div','ec-popover');readonly api:ChatAPI;
  readonly plugins:()=>Plugin[];readonly created:(drawer:Drawer)=>void;readonly bridge:()=>HostBridge|undefined;
  constructor(api:ChatAPI,plugins:()=>Plugin[],created:(drawer:Drawer)=>void,bridge:()=>HostBridge|undefined){
    this.api=api;this.plugins=plugins;this.created=created;this.bridge=bridge;this.host.id='ec-add-popover';this.host.hidden=true;this.host.setAttribute('role','menu');
    this.host.append(el('div','ec-menu-label',tr('js.extchat.add')));
    for(const [domain,label,name] of [['chat',"js.extchat.add_chat",'messages-square'],['tracker',"js.extchat.add_tracker",'list-checks'],['mail',"js.extchat.add_mail",'mail'],['settings',"js.extchat.settings",'settings']] as const){
      const b=button('',()=>{this.close();if(domain==='tracker')this.bridge()?.openRegister();else if(domain==='settings'){const href='/settings?section=extensions',open=(window as Window & {wsOpenSettings?:(href:string)=>boolean}).wsOpenSettings;if(open)open(href);else location.assign(href);}else this.dialog(domain);},'ec-menu-item');
      b.setAttribute('role','menuitem');const badge=el('span','ec-menu-icon ec-menu-'+domain),text=el('span','ec-menu-text');badge.append(icon(name));text.append(el('strong','',tr(label)),el('small','',tr(domain==='settings'?'js.extchat.settings':domain==='tracker'?'js.extchat.workspace':'js.extchat.available')));b.append(badge,text);this.host.append(b);
    }
    document.body.append(this.host);
  }
  toggle(anchor:HTMLElement):void{
    if(!this.host.hidden){this.close();return;}
    const box=anchor.getBoundingClientRect();this.host.style.right=Math.max(8,document.documentElement.clientWidth-box.right)+'px';this.host.style.top=(box.bottom+6)+'px';this.host.hidden=false;anchor.setAttribute('aria-expanded','true');
    this.host.querySelector('button')?.focus();
  }
  close():void{this.host.hidden=true;document.getElementById('tkadd')?.setAttribute('aria-expanded','false');}
  dialog(domain:'chat'|'mail'):void{
    const dlg=el('dialog','ec-dialog'),form=el('form'),select=el('select'),label=el('input'),workspace=el('select'),accent=accentSelect(domain==='chat'?'blue':'amber'),error=el('div','ec-error');
    dlg.append(el('h3','',tr(domain==='chat'?"js.extchat.add_chat":"js.extchat.add_mail")),form);
    const groups=available(this.plugins(),domain);
    for(const [key,items] of [["js.extchat.available",groups.known],["js.extchat.unknown_until_started",groups.unknown]] as const){
      if(!items.length)continue;const group=el('optgroup');group.label=tr(key);
      for(const p of items){const op=el('option','',p.name || p.plugin_id);op.value=p.plugin_id;group.append(op);}select.append(group);
    }
    let generation=0;
    const load=async():Promise<void>=>{
      const gen=++generation;workspace.replaceChildren();const all=el('option','',tr("js.extchat.all_workspaces"));all.value='';workspace.append(all);
      const plugin=this.plugins().find(p=>p.plugin_id===select.value);label.value=plugin?.name || '';
      if(!plugin?.capabilities_known)return;
      try{const r=await this.api.call<Runtime>(this.api.plugin(select.value)+'/workspaces');if(gen!==generation)return;for(const w of r.workspaces || []){const op=el('option','',w.display_name);op.value=w.workspace_ext_id;workspace.append(op);}}catch(e){report(e,error);}
    };
    select.onchange=()=>{void load();};
    const save=button(tr("js.extchat.add"),()=>{void create();},'ec-primary');save.disabled=!select.options.length;
    const create=async():Promise<void>=>{
      save.disabled=true;
      try{const r=await this.api.call<{drawer:Drawer}>('/drawers','POST',{plugin_id:select.value,domain,workspace_ext_id:workspace.value,label:label.value,accent:accent.value});this.created(r.drawer);dlg.close();}
      catch(e){report(e,error);save.disabled=false;}
    };
    if(!select.options.length)form.append(el('p','ec-empty',tr("js.extchat.no_plugins")));
    form.append(field(tr("js.extchat.plugin"),select),field(tr("js.extchat.label"),label),field(tr("js.extchat.workspace"),workspace),field(tr("js.extchat.accent"),accent),error,save,button(tr("js.extchat.close"),()=>dlg.close()));
    form.onsubmit=e=>{e.preventDefault();void create();};dlg.onclose=()=>dlg.remove();document.body.append(dlg);dlg.showModal();void load();
  }
}

export function accentSelect(value:string):HTMLSelectElement {
  const select=el('select');
  for(const [name,color] of Object.entries(drawerAccents)){const option=el('option','',color);option.value=name;select.append(option);}
  select.value=Object.hasOwn(drawerAccents,value)?value:'blue';return select;
}
