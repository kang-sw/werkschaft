import { unescapeText } from './wsext-render.ts';
import { button, el, tr } from './api.ts';
import type { Conversation, MailMeta, Message } from './api.ts';
import { composeTarget, roomVisible } from './capabilities.ts';
import { hierarchy } from './contacts-org-view.ts';
import { RoomPane } from './chat-view.ts';
import type { Attempt, RoomOptions } from './chat-view.ts';
import { KeyedList, mergeMessages, messageKey, ReadCursor } from './state.ts';
class MailRoom extends RoomPane {
  readonly mailList=el('div','ec-mail-list');readonly reader=el('div','ec-mail-reader');
  readonly mailBody=el('div','ec-mail-body');
  readonly mailRows=new KeyedList<Message>(this.mailList);selectedMessage='';
  override render():void{
    if(!this.timeline.contains(this.mailList)){this.rowsHost.hidden=true;this.timeline.classList.add('ec-mail-split');this.mailList.append(this.older);this.reader.append(this.mailBody,this.composer.host);this.timeline.append(this.mailList,this.reader);}
    if(!this.rows.some(m=>m.ext_msg_id===this.selectedMessage))this.selectedMessage=this.rows.at(-1)?.ext_msg_id || '';
    this.mailRows.update([...this.rows].reverse(),messageKey,m=>{
      const b=button('',()=>{this.selectedMessage=m.ext_msg_id;this.render();this.settle();},'ec-mail-row'+(m.ext_msg_id===this.selectedMessage?' active':''));
      b.append(el('strong','',(m.mail_meta?.is_starred?'★ ':'')+(m.mail_meta?.subject || tr("js.extchat.no_subject"))),el('small','',m.sender_ext_id+' → '+(m.mail_meta?.to || []).join(', ')),el('span','ec-muted',unescapeText(m.plain_fallback || m.text_md)));
      return b;
    },m=>JSON.stringify([m,m.ext_msg_id===this.selectedMessage]));
    const message=this.rows.find(m=>m.ext_msg_id===this.selectedMessage);
    const signature=message?JSON.stringify(message):'';
    if(this.reader.dataset.signature!==signature){
      this.reader.dataset.signature=signature;this.mailBody.replaceChildren();
      if(message){
        const meta=message.mail_meta;
        const card=el('div','ec-mail-meta');card.append(el('h3','',meta?.subject || tr("js.extchat.no_subject")));
        for(const [label,value] of [[tr("js.extchat.from"),message.sender_ext_id],[tr("js.extchat.to"),meta?.to?.join(', ')],[tr("js.extchat.cc"),meta?.cc?.join(', ')],[tr("js.extchat.bcc"),meta?.bcc?.join(', ')]]){if(value)card.append(el('p','',label+': '+value));}
        this.mailBody.append(card,this.message(message));
        if(this.options.caps.has('send'))this.mailBody.append(button(tr("js.extchat.reply"),()=>this.composer.mailReply(message)));
      }else this.mailBody.append(el('p','ec-empty',tr("js.extchat.no_results")));
    }
  }
  override async markVisible():Promise<void>{
    if(this.disposed || document.hidden || !this.host.isConnected || !this.host.closest('[open]'))return;
    const message=this.rows.find(m=>m.ext_msg_id===this.selectedMessage);if(!message || !new ReadCursor(this.cursor.ts,this.cursor.id).advance(message))return;
    const {api,plugin,workspace,room}=this.options;
    try{await api.call(api.room(plugin,room.conversation_ext_id)+'/mark-read','POST',{workspace_id:workspace,up_to_ext_msg_id:message.ext_msg_id,up_to_ts_ms:message.ts_ms});this.cursor.advance(message);}catch(e){this.error.textContent=e instanceof Error?e.message:String(e);}
  }
}
export class MailView {
  readonly host=el('div','ec-content');readonly sidebar=el('aside','ec-pane ec-sidebar ec-folders');readonly slot=el('div','ec-room-slot');readonly list=new KeyedList<{row:Conversation;depth:number}>(this.sidebar);
  readonly options:Omit<RoomOptions,'room'>;readonly panes=new Map<string,MailRoom>();rooms:Conversation[]=[];selected='';pane:MailRoom|null=null;
  constructor(options:Omit<RoomOptions,'room'>){this.options=options;this.host.append(this.sidebar,this.slot);}
  update(rooms:Conversation[]):void{
    this.rooms=rooms.filter(c=>roomVisible(c,this.options.caps,true));
    for(const [id,pane] of this.panes){
      const room=this.rooms.find(c=>c.conversation_ext_id===id);
      if(room)pane.updateRoom(room);else{pane.dispose();this.panes.delete(id);}
    }
    this.list.update(hierarchy(this.rooms,c=>c.conversation_ext_id,c=>c.parent_ext_id),c=>c.row.conversation_ext_id,c=>{
      const b=button(c.row.display_name+(c.row.unread_count?' · '+c.row.unread_count:''),()=>this.pick(c.row.conversation_ext_id),'ec-room-link'+(c.row.conversation_ext_id===this.selected?' active':''));b.style.paddingInlineStart=(12+c.depth*12)+'px';return b;
    },c=>JSON.stringify([c,c.row.conversation_ext_id===this.selected]));
    if(this.rooms.length && !this.rooms.some(c=>c.conversation_ext_id===this.selected))this.pick(this.rooms[0]!.conversation_ext_id);
    else if(!this.rooms.length){this.selected='';this.pane=null;this.slot.replaceChildren(el('p','ec-empty',tr("js.extchat.no_rooms")));}
  }
  getPane(id:string):MailRoom|null{
    let pane=this.panes.get(id);const room=this.rooms.find(c=>c.conversation_ext_id===id);if(!room)return null;
    if(!pane){pane=new MailRoom({...this.options,room,mail:true,submitTo:(text,files,meta)=>this.send(text,files,meta),relocate:(source,m,attempt)=>this.relocate(source,m,attempt),sent:m=>{this.options.sent?.(m);}});this.panes.set(id,pane);}
    return pane;
  }
  async relocate(source:RoomPane,message:Message,attempt?:Attempt):Promise<void>{
    const id=message.conversation_ext_id;
    if(id!==source.options.room.conversation_ext_id){
      if(!this.rooms.some(c=>c.conversation_ext_id===id)){
        const r=await this.options.api.call<{conversations:Conversation[]}>(this.options.api.plugin(this.options.plugin)+'/conversations?'+new URLSearchParams({workspace_id:this.options.workspace}));
        this.update(r.conversations || []);
      }
      const target=this.getPane(id);if(!target)return;
      target.rows=mergeMessages(target.rows,[message]);
      if(attempt)target.attempts.set(message.client_msg_id,attempt);
      source.rows=source.rows.filter(m=>messageKey(m)!==messageKey(message));source.attempts.delete(message.client_msg_id);
      source.render();target.render();
    }
    this.pick(id);
  }
  pick(id:string):void{
    const cached=this.panes.has(id),pane=this.getPane(id);if(!pane)return;this.selected=id;this.pane=pane;this.slot.replaceChildren(pane.host);this.update(this.rooms);if(cached){void pane.load();void pane.proposals();}
    void this.options.api.call(this.options.api.plugin(this.options.plugin)+'/sync-now','POST',{workspace_id:this.options.workspace,conversation_ext_id:id}).catch(e=>{pane.error.textContent=e instanceof Error?e.message:String(e);});
    pane.settle();this.options.selected?.();
  }
  async send(text:string,files:File[],meta?:MailMeta):Promise<void>{
    const target=composeTarget(this.rooms,this.selected),pane=this.getPane(target);if(!pane)return;
    this.pick(target);await pane.submit(text,files,meta);
  }
  refresh():void{void this.pane?.load();void this.pane?.proposals();}
  dispose():void{for(const p of this.panes.values())p.dispose();}
}
