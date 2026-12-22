import { unescapeText } from './wsext-render.ts';
import { button, el, tr } from './api.ts';
import type { Conversation, MailMeta, Message } from './api.ts';
import { composeTarget } from './capabilities.ts';
import { hierarchy } from './contacts-org-view.ts';
import { PaneView, RoomPane } from './chat-view.ts';
import type { Attempt, RoomOptions } from './chat-view.ts';
import { KeyedList, mergeMessages, messageKey } from './state.ts';
class MailRoom extends RoomPane {
  readonly mailList=el('div','ec-mail-list');readonly reader=el('div','ec-mail-reader');
  readonly mailBody=el('div','ec-mail-body');
  readonly mailRows=new KeyedList<Message>(this.mailList);selectedMessage='';bodySeen:IntersectionObserver|null=null;
  override scrollers():HTMLElement[]{return [this.timeline,this.mailList,this.reader];}
  override setActive(active:boolean):void{
    if(this.disposed || !!this.suspended===!active)return;
    super.setActive(active);this.bodySeen?.disconnect();this.bodySeen=null;
    // Scrolling the body back into the reader has to settle a read it missed.
    if(active && typeof IntersectionObserver==='function'){this.bodySeen=new IntersectionObserver(()=>this.settle());this.bodySeen.observe(this.mailBody);}
  }
  override dispose():void{this.bodySeen?.disconnect();this.bodySeen=null;super.dispose();}
  override project():void{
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
  override visibleMessage():Message|undefined{
    const message=this.rows.find(m=>m.ext_msg_id===this.selectedMessage);if(!message || this.options.thread)return;
    return this.bodyShown()?message:undefined;
  }
  // A narrow card scrolls sideways around the reader, so the body has to be
  // inside every box that clips it, up to the card itself.
  bodyShown():boolean{
    let {left,top,right,bottom}=this.mailBody.getBoundingClientRect();
    for(let n:HTMLElement|null=this.reader;n;n=n.parentElement){
      const root=!!n.dataset.detailMode;
      if(n===this.reader || root || getComputedStyle(n).overflow!=='visible'){
        const box=n.getBoundingClientRect();left=Math.max(left,box.left);top=Math.max(top,box.top);right=Math.min(right,box.right);bottom=Math.min(bottom,box.bottom);
      }
      if(right<=left || bottom<=top)return false;
      if(root)break;
    }
    return true;
  }
}
export class MailView extends PaneView<MailRoom> {
  readonly sidebar=el('aside','ec-pane ec-sidebar ec-folders');readonly slot=el('div','ec-room-slot');readonly list=new KeyedList<{row:Conversation;depth:number}>(this.sidebar);
  constructor(options:Omit<RoomOptions,'room'>){super(options);this.host.append(this.sidebar,this.slot);}
  override get mail():boolean{return true;}
  override renderRooms():void{
    this.list.update(hierarchy(this.rooms,c=>c.conversation_ext_id,c=>c.parent_ext_id),c=>c.row.conversation_ext_id,c=>{
      const active=c.row.conversation_ext_id===this.selected,b=button(c.row.display_name+(c.row.unread_count?' · '+c.row.unread_count:''),()=>this.pick(c.row.conversation_ext_id),'ec-room-link'+(active?' active':''));b.style.paddingInlineStart=(12+c.depth*12)+'px';if(active)b.setAttribute('aria-current','true');return b;
    },c=>JSON.stringify([c,c.row.conversation_ext_id===this.selected]));
    if(this.rooms.length && !this.rooms.some(c=>c.conversation_ext_id===this.selected))this.pick(this.rooms[0]!.conversation_ext_id);
    else if(!this.rooms.length){this.selected='';this.pane=null;this.slot.replaceChildren(el('p','ec-empty',tr("js.extchat.no_rooms")));}
  }
  getPane(id:string):MailRoom|null{
    let pane=this.panes.get(id);const room=this.rooms.find(c=>c.conversation_ext_id===id);if(!room)return null;
    if(!pane){pane=new MailRoom({...this.options,room,mail:true,settled:()=>this.settled(),submitTo:(text,files,meta)=>this.send(text,files,meta),relocate:(source,m,attempt)=>this.relocate(source,m,attempt),sent:m=>{this.options.sent?.(m);}},false);this.panes.set(id,pane);}
    return pane;
  }
  async relocate(source:RoomPane,message:Message,attempt?:Attempt):Promise<void>{
    const id=message.conversation_ext_id;
    if(id!==source.options.room.conversation_ext_id){
      if(!this.rooms.some(c=>c.conversation_ext_id===id)){
        const r=await this.options.api.call<{conversations:Conversation[]}>(this.options.api.plugin(this.options.plugin)+'/conversations?'+new URLSearchParams({workspace_id:this.options.workspace}));
        // The view may have closed, or the attempt settled, during the refetch.
        if(this.disposed || attempt && source.attempts.get(message.client_msg_id)!==attempt)return;
        this.update(r.conversations || []);
      }
      const target=this.getPane(id);if(!target)return;
      target.rows=mergeMessages(target.rows,[message]);
      if(attempt)target.attempts.set(message.client_msg_id,attempt);
      source.rows=source.rows.filter(m=>messageKey(m)!==messageKey(message));source.attempts.delete(message.client_msg_id);
      source.render();target.render();
    }
    // Follow the send only while its folder is still the one being viewed.
    if(!this.pane || this.pane===source || this.pane.options.room.conversation_ext_id===id)this.pick(id);
  }
  pick(id:string):void{
    const pane=this.getPane(id);if(!pane)return;
    if(this.pane!==pane)this.pane?.setActive(false);
    this.selected=id;this.pane=pane;this.synced=null;this.keep(id,pane);
    // Reattaching the current pane would drop its focus and any composition.
    if(this.slot.firstElementChild!==pane.host)this.slot.replaceChildren(pane.host);
    this.refreshRooms();
    if(!pane.suspended){void pane.load();void pane.proposals();pane.settle();}
    this.activate();this.options.selected?.();
  }
  async send(text:string,files:File[],meta?:MailMeta):Promise<void>{
    const target=composeTarget(this.rooms,this.selected),pane=this.getPane(target);if(!pane)throw Error(tr("js.extchat.no_rooms"));
    this.pick(target);await pane.submit(text,files,meta);
  }
}
