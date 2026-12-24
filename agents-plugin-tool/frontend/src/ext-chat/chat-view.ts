import { ApiError, avatar, userDirectory, button, el, holdButton, icon, query, report, tr } from './api.ts';
import type { ChatAPI, Conversation, Limits, MailMeta, Message, MessagePage, SendPayload, MembersResult, User } from './api.ts';
import { attachmentNode, dragsFiles } from './attachments.ts';
import { byteCompare, roomVisible } from './capabilities.ts';
import { Composer, dropHint } from './composer.ts';
import { coveringDetailOpen, detailPanel, ScrollMemory } from './detail-panel.ts';
import { detailOccludes, filterRooms, groupedMessage, Generation, KeyedList, localDayKey, mergeMessages, messageKey, nearBottom, ReadCursor } from './state.ts';
import { renderBody, unescapeText } from './wsext-render.ts';
import type { RenderContext } from './wsext-render.ts';
import { say } from './local-text.ts';
import type { NoticePrefs, NoticeTarget } from './notifications.ts';
import { hydratePeers, hydrateSenders, noteRoster, noteSenders, roomPerson, selfUser, unresolved } from './profiles.ts';
import { ProposalTray } from './proposal-tray.ts';
import { DATE_ONLY_OPTIONS } from '../conv-date-separator.ts';
import type { RoomFilter } from './state.ts';
import type { Proposal } from './api.ts';
export { Composer } from './composer.ts';
export type { SubmittedValues } from './composer.ts';

// One formatter per UI language; building one per row is measurably slow.
let dayFormat:{lang:string|undefined;format:Intl.DateTimeFormat}|undefined;
function dayLabel(ms:number):string {
  const lang=(window as unknown as {wsI18n?:{lang?:string}}).wsI18n?.lang || undefined;
  if(!dayFormat || dayFormat.lang!==lang)dayFormat={lang,format:new Intl.DateTimeFormat(lang,DATE_ONLY_OPTIONS)};
  return dayFormat.format.format(ms);
}
// A date separator is anchored to the message it precedes, so a day that
// recurs in non-monotonic display order still gets a unique key.
type TimelineRow = Message | {divider:true} | {dateMs:number;before:string};
// Message ids are arbitrary adapter strings, so every row kind has its own key
// prefix: no id can name a separator or the unread divider.
const messageRowKey=(m:Message):string=>'msg:'+messageKey(m);
const timelineKey=(row:TimelineRow):string=>'divider' in row?'unread':'dateMs' in row?'date:'+row.before:messageRowKey(row);
export interface Attempt {payload:SendPayload;files:File[];retryAt:number;error:string}
const you=():string=>tr("js.extchat.you") || say('나','You');
const clock=(ms:number):string=>new Date(ms).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'});
// One person's photo, or their initials. A room of several people has an icon.
const roomPicture=(plugin:string,room:Conversation,person:User|undefined):Element=>person || room.kind==='dm'
  ?avatar(plugin,person?.display_name || room.display_name,person?.avatar_blob_id,person?.avatar_ext_ref):icon(room.kind?.startsWith('channel_')?'network':'users');
const pictureKey=(room:Conversation,person:User|undefined):unknown[]=>[room.kind,person?.display_name || room.display_name,!!person,person?.avatar_blob_id,person?.avatar_ext_ref];
// A pending row has no sender id yet. Only the user's own messages are pending.
const ownMessage=(m:Message):boolean=>!!m.sender_is_self || !m.sender_ext_id && m.delivery_state!=='committed';
// Where a row sits in its run: the first one carries the sender, and the last
// one of a minute carries the time.
export interface RowPlace { grouped:boolean; timed:boolean }
export interface RoomOptions { api:ChatAPI; plugin:string; workspace:string; room:Conversation; caps:ReadonlySet<string>; limits:Limits; ctx:RenderContext; thread?:string; mail?:boolean; submitTo?(text:string,files:File[],meta?:MailMeta):Promise<void>; sent?(m:Message):void; selected?():void; settled?():void; relocate?(source:RoomPane,m:Message,attempt?:Attempt):Promise<void>; notices?:NoticePrefs; hydrated?():void }
export class RoomPane {
  readonly host=el('section','ec-pane ec-room'); readonly timeline=el('div','ec-timeline'); readonly rowsHost=el('div');
  readonly list=new KeyedList<TimelineRow>(this.rowsHost); readonly composer:Composer; readonly tray:ProposalTray;
  readonly options:RoomOptions; readonly generation=new Generation(); readonly proposalGeneration=new Generation(); readonly error=el('div','ec-error'); readonly ephemeral=el('div','ec-ephemeral');
  readonly older:HTMLButtonElement; readonly cursor:ReadCursor; readonly initialCursor:number; readonly initialCursorID:string; readonly attempts=new Map<string,Attempt>();
  rows:Message[]=[]; hasOlder=false; backfillCursor=''; backfillExhausted=false; loadingOlder=false; settleTimer=0; disposed=false; threadPane:RoomPane|null=null;
  readonly title=el('strong');readonly topic=el('small','ec-muted');readonly identity=el('span','ec-room-identity');identitySignature='';readonly mute=button('',()=>this.toggleMute(),'ec-icon-button ec-room-mute');
  // The end of the timeline is in view and should stay there. Scrolling up ends it.
  following=false;resized:ResizeObserver|undefined;dragDepth=0;me:User|undefined;
  readonly threadHost=el('aside','ec-thread ec-detail'); readonly preferences=el('div','ec-room-prefs'); readonly header=el('header','ec-room-header');
  // Closed threads that still hold a draft or an undelivered send, by root id.
  readonly threads=new Map<string,RoomPane>(); readonly scroll=new ScrollMemory(); readonly retries=new Map<string,HTMLButtonElement>();
  // Scroll tops from a remount snapshot, applied once the first load renders
  // (the element is too short before that for a scroll offset to stick).
  pendingScroll:number[]|null=null;
  // Last timeline offset seen while attached. Detaching (the detail panel
  // closes before closeThread runs) can lose the element's own offset, so
  // shedHistory falls back to this scalar; snapshot reads pendingScroll.
  scrollTopSaved=0;
  suspended=false; renderPending=false; retryTimer=0;
  constructor(options:RoomOptions,active=true) {
    this.suspended=!active;this.options=options;const {room,caps,limits,api}=options;this.cursor=new ReadCursor(room.local_last_read_ts_ms,room.local_last_read_ext_msg_id);this.initialCursor=this.cursor.ts;this.initialCursorID=this.cursor.id;
    const header=this.header;this.title.textContent=options.thread?tr("js.extchat.thread"):room.display_name;this.topic.textContent=room.topic;
    const heading=el('div','ec-room-heading');heading.append(this.title,this.topic);header.append(this.identity,heading);
    // The panel around a thread already names it.
    header.hidden=!!options.thread;
    if(!options.thread) {
      this.showIdentity();this.prefControls();header.append(this.preferences);
      if(options.notices){this.syncMute();header.append(this.mute);}
      if(caps.has('member_roster')){const members=button('',()=>{void this.members();},'ec-room-members');members.append(icon('users'),el('span','',tr("js.extchat.members")));header.append(members);}
    }
    this.older=button(tr("js.extchat.older"),()=>{void this.load(true);});this.timeline.tabIndex=0;this.timeline.setAttribute('aria-label',tr("js.extchat.messages"));
    this.timeline.append(this.older,this.rowsHost);this.timeline.onscroll=()=>{const before=this.scrollTopSaved;this.scrollTopSaved=this.timeline.scrollTop;if(this.scrollTopSaved<before)this.following=false;if(this.timeline.scrollTop<8 && this.hasOlder) void this.load(true);this.settle();};
    this.composer=new Composer(caps,limits,(text,files,meta)=>options.submitTo ? options.submitTo(text,files,meta) : this.submit(text,files,meta),!!options.mail);
    this.composer.settled=()=>this.options.settled?.();
    // A growing composer or a panel beside the room changes the timeline's box.
    if(typeof ResizeObserver!=='undefined'){this.resized=new ResizeObserver(()=>{if(this.following)this.pinBottom();});this.resized.observe(this.timeline);}
    // Load events do not bubble. Pictures arrive after the row was measured.
    this.timeline.addEventListener('load',()=>{if(this.following)this.pinBottom();},true);
    if(this.composer.attaches)this.acceptDrops();
    if(!options.thread) { const broadcast=this.composer.host.querySelector('input[type=checkbox]')?.closest('label');if(broadcast)broadcast.remove(); }
    this.tray=new ProposalTray(api);this.host.append(header,this.error,this.timeline,this.ephemeral,this.tray.host,this.composer.host);
    if(active){void this.load();void this.proposals();}
  }
  pinBottom():void { if(!this.timeline || this.suspended)return;this.following=true;this.timeline.scrollTop=this.timeline.scrollHeight;this.scrollTopSaved=this.timeline.scrollTop; }
  acceptDrops():void {
    const {host}=this,end=():void=>{this.dragDepth=0;delete host.dataset.dropping;};
    const over=(run:(e:DragEvent)=>void)=>(e:DragEvent):void=>{if(!dragsFiles(e.dataTransfer))return;e.preventDefault();e.stopPropagation();run(e);};
    host.ondragenter=over(()=>{this.dragDepth++;host.dataset.dropping=dropHint();});
    host.ondragover=over(e=>{e.dataTransfer!.dropEffect='copy';});
    host.ondragleave=over(()=>{if(--this.dragDepth<=0)end();});
    host.ondrop=over(e=>{end();this.composer.addFiles(Array.from(e.dataTransfer!.files));});
  }
  target():NoticeTarget { const {plugin,workspace,room}=this.options;return {plugin,workspace,room:room.conversation_ext_id}; }
  toggleMute():void { this.options.notices?.toggleRoom(this.target(),!!this.options.room.is_muted); }
  syncMute():void {
    const {notices,room}=this.options;if(!notices || !this.mute)return;
    const muted=notices.roomMuted(this.target(),!!room.is_muted),label=muted?say('이 대화 알림 켜기','Unmute this chat'):say('이 대화 알림 끄기','Mute this chat');
    if(this.mute.title===label)return;
    this.mute.title=label;this.mute.setAttribute('aria-label',label);this.mute.setAttribute('aria-pressed',String(muted));this.mute.replaceChildren(icon(muted?'bell-off':'bell'));
  }
  showIdentity():void {
    if(!this.identity || this.options.thread)return;const {plugin,workspace,room}=this.options,person=roomPerson(plugin,workspace,room);
    const signature=JSON.stringify(pictureKey(room,person));if(signature===this.identitySignature)return;
    this.identitySignature=signature;this.identity.replaceChildren(roomPicture(plugin,room,person));
  }
  async hydrate():Promise<void> {
    const {api,plugin,workspace,caps,room}=this.options;if(this.disposed || this.suspended || !caps)return;
    const senders=this.rows.filter(m=>m.sender_ext_id && !m.sender_avatar_blob_id && !m.sender_avatar_ext_ref).map(m=>m.sender_ext_id);
    const roster=!this.options.thread && unresolved(plugin,workspace,room);
    if((senders.length || roster) && await hydrateSenders({api,plugin,workspace,caps},room.conversation_ext_id,senders,roster) && !this.disposed)this.render();
    if(!this.disposed && !this.suspended){this.showIdentity();this.options.hydrated?.();}
  }
  *retainedPanes():Generator<RoomPane> { yield this;if(this.threadPane)yield this.threadPane;yield* this.threads.values(); }
  hasUnsavedDrafts():boolean { for(const pane of this.retainedPanes())if(pane.attempts.size || pane.composer.hasUnsavedDraft())return true;return false; }
  scrollers():HTMLElement[] { return [this.timeline]; }
  // Suspension drops in-flight projections. Resuming revalidates, so nothing
  // that arrived meanwhile has to be replayed. Drafts and sends are untouched.
  setActive(active:boolean):void {
    if(this.disposed || !!this.suspended===!active)return;
    if(!active){
      this.suspended=true;window.clearTimeout(this.settleTimer);window.clearTimeout(this.retryTimer);
      this.generation.next();this.proposalGeneration.next();
      if(this.timeline.isConnected)this.scrollTopSaved=this.timeline.scrollTop;
      this.scroll.capture(this.scrollers());this.threadPane?.setActive(false);return;
    }
    this.suspended=false;if(this.renderPending)this.render();else this.armRetries();
    this.scroll.restore();void this.load();void this.proposals();this.threadPane?.setActive(true);this.settle();
  }
  updateRoom(room:Conversation):void {
    const old=this.options.room;
    this.options.room=room;
    if(!this.options.thread && this.title.textContent!==room.display_name)this.title.textContent=room.display_name;
    if(this.topic.textContent!==room.topic)this.topic.textContent=room.topic;
    if(old.agent_read_opt_in!==room.agent_read_opt_in || old.allow_approval_mode!==room.allow_approval_mode || old.pinned_local!==room.pinned_local)this.prefControls();
    this.showIdentity();this.syncMute();
    this.threadPane?.updateRoom(room);for(const thread of this.threads.values())thread.updateRoom(room);
  }
  prefControls():void {
    const {api,plugin,workspace,room,caps}=this.options;
    this.preferences.replaceChildren();
    // The button shows the new state at once and goes back if the save fails.
    const save=(b:HTMLButtonElement,k:'agent_read_opt_in'|'allow_approval_mode'|'pinned_local',show:(on:boolean)=>void):void=>{
      if(b.getAttribute('aria-busy')==='true')return;const next=!this.options.room[k];b.setAttribute('aria-busy','true');show(next);
      void api.call(api.room(plugin,room.conversation_ext_id)+'/prefs','PATCH',{workspace_id:workspace,[k]:next}).then(()=>{this.options.room[k]=next;show(next);},e=>{show(!!this.options.room[k]);report(e,this.error);}).finally(()=>b.removeAttribute('aria-busy'));
    };
    for(const [k,label,hint] of [
      ['agent_read_opt_in',"js.extchat.agent_read",say('에이전트가 이 대화의 메시지를 읽을 수 있습니다','Agents can read the messages in this chat')],
      ['allow_approval_mode',"js.extchat.allow_approval",say('에이전트가 이 대화로 보낼 메시지의 승인을 요청할 수 있습니다','Agents can ask you to approve messages to this chat')],
    ] as const) {
      const b=button('',()=>save(b,k,show),'ec-switch'),show=(on:boolean):void=>{b.setAttribute('aria-checked',String(on));b.title=hint+' · '+tr(on?"js.dc.on":"js.dc.off");};
      b.setAttribute('role','switch');b.append(el('span','ec-switch-label',tr(label)),el('i','ec-switch-track'));show(!!room[k]);this.preferences.append(b);
    }
    if(caps.has('pin')){
      const b=button('',()=>save(b,'pinned_local',show),'ec-icon-button ec-room-pin'),show=(on:boolean):void=>{b.setAttribute('aria-pressed',String(on));};
      b.title=tr("js.extchat.pin");b.setAttribute('aria-label',b.title);b.append(icon('pin'));show(!!room.pinned_local);this.preferences.append(b);
    }
  }
  async proposals():Promise<void> {
    if(this.options.thread || this.disposed || this.suspended) return; const {api,plugin,workspace,room}=this.options; const gen=this.proposalGeneration.next();
    try {const result=await api.call<{proposals:Proposal[]}>('/proposals'+query({plugin_id:plugin,workspace_id:workspace,conv_id:room.conversation_ext_id}));if(!this.disposed && this.proposalGeneration.current(gen))this.tray.update(result.proposals || []);}catch(e){if(!this.disposed && this.proposalGeneration.current(gen))report(e,this.error);}
  }
  async load(older=false):Promise<void> {
    if(this.disposed || this.suspended || (older && this.loadingOlder))return;const {api,plugin,workspace,room,caps,thread}=this.options;
    const gen=older?this.generation.value:this.generation.next();if(older)this.loadingOlder=true;
    const first=this.rows[0],anchor=this.rows.find(m=>m.delivery_state==='committed'),beforeHeight=older?this.timeline.scrollHeight:0;
    try {
      const page=await api.call<MessagePage>(api.room(plugin,room.conversation_ext_id)+'/messages'+query({workspace_id:workspace,thread_root_id:thread,limit:older?50:Math.min(200,Math.max(50,this.rows.length)),before_sort_key:older?first?.sort_key:undefined,before_ext_msg_id:older?first?.ext_msg_id:undefined}));
      if(this.disposed || !this.generation.current(gen))return;
      let messages=page.messages || [];
      if(older && !messages.length && caps.has('sync_backfill') && !this.backfillExhausted) {
        const fetched=await api.call<{next_cursor:string;fetched:number}>(api.room(plugin,room.conversation_ext_id)+'/backfill','POST',{workspace_id:workspace,cursor:this.backfillCursor,limit:50,direction:'older'});this.backfillCursor=fetched.next_cursor || '';this.backfillExhausted=!this.backfillCursor;
        if(this.disposed || !this.generation.current(gen))return;
        const back=await api.call<MessagePage>(api.room(plugin,room.conversation_ext_id)+'/messages'+query({workspace_id:workspace,thread_root_id:thread,before_sort_key:first?.sort_key,before_ext_msg_id:first?.ext_msg_id}));messages=back.messages || [];page.has_more_older=back.has_more_older || !!this.backfillCursor;
      }
      // Revalidate every loaded page on reconnect or invalidation. Keeping an
      // old page unchanged would preserve deleted or edited rows beyond the
      // HTTP page limit even though the latest window was authoritative.
      if(!older && anchor){
        const compare=(a:Message,b:Message):number=>byteCompare(a.sort_key,b.sort_key) || byteCompare(a.ext_msg_id,b.ext_msg_id);
        while(page.has_more_older && messages[0] && compare(messages[0],anchor)>0){
          const before=messages[0];
          const previous=await api.call<MessagePage>(api.room(plugin,room.conversation_ext_id)+'/messages'+query({workspace_id:workspace,thread_root_id:thread,limit:200,before_sort_key:before.sort_key,before_ext_msg_id:before.ext_msg_id}));
          if(this.disposed || !this.generation.current(gen))return;
          const rows=previous.messages || [];
          if(!rows.length || compare(rows[0]!,before)>=0)break;
          messages=[...rows,...messages];page.has_more_older=previous.has_more_older;
        }
        const within=messages.filter(m=>compare(m,anchor)>=0);
        page.has_more_older ||= within.length<messages.length;messages=within;
      }
      // An echo proves delivery even when the send response itself was lost.
      let settled=false;for(const m of messages)if(m.delivery_state==='committed' && m.client_msg_id && this.attempts.delete(m.client_msg_id))settled=true;
      const retained=older?this.rows:this.rows.filter(m=>m.delivery_state!=='committed' && this.attempts.has(m.client_msg_id));
      this.rows=mergeMessages(retained,messages);
      this.hasOlder=page.has_more_older || (caps.has('sync_backfill') && !this.backfillExhausted);this.older.hidden=!this.hasOlder;
      const firstLoad=!this.list.nodes.size,atEnd=!older && (firstLoad || nearBottom(this.timeline));this.render();
      if(older)this.timeline.scrollTop+=this.timeline.scrollHeight-beforeHeight;
      else if(this.pendingScroll){const tops=this.pendingScroll;this.pendingScroll=null;const hosts=this.scrollers();tops.forEach((top,i)=>{const host=hosts[i];if(host)host.scrollTop=top;});}
      else if(atEnd)this.pinBottom();else this.following=false;
      void this.hydrate();this.settle();if(settled)this.options.settled?.();
    }catch(e){if(!this.disposed && this.generation.current(gen))report(e,this.error);}finally{if(older)this.loadingOlder=false;}
  }
  render():void {
    if(this.disposed || this.suspended){this.renderPending=true;return;}
    this.renderPending=false;this.project();this.armRetries();
  }
  // One pane-owned timer enables whichever Retry becomes due next.
  armRetries():void {
    window.clearTimeout(this.retryTimer);if(this.disposed || this.suspended)return;
    const now=Date.now();let next=Infinity;
    for(const [id,retry] of this.retries){const attempt=this.attempts.get(id);if(!attempt){this.retries.delete(id);continue;}const wait=attempt.retryAt-now;retry.disabled=wait>0;if(wait>0)next=Math.min(next,wait);}
    if(next<Infinity)this.retryTimer=window.setTimeout(()=>this.armRetries(),Math.min(next,0x7fffffff));
  }
  project():void {
    let divided=false,day='';const rows:TimelineRow[]=[];
    for(const row of this.rows){const rowDay=localDayKey(row.ts_ms);if(rowDay && rowDay!==day){day=rowDay;rows.push({dateMs:row.ts_ms,before:messageKey(row)});}if(!divided && (row.ts_ms>this.initialCursor || (row.ts_ms===this.initialCursor && byteCompare(row.ext_msg_id,this.initialCursorID)>0)) && row.delivery_state==='committed'){if(this.initialCursor>0)rows.push({divider:true});divided=true;}rows.push(row);}
    const {plugin,workspace,room}=this.options,directory=userDirectory(plugin,workspace);noteSenders(plugin,workspace,room.conversation_ext_id,this.rows);this.me=selfUser(plugin,workspace,this.rows.findLast(m=>m.sender_is_self && m.sender_ext_id)?.sender_ext_id);
    const places=new Map(this.rows.map((m,i):[string,RowPlace]=>{const next=this.rows[i+1];return [messageKey(m),{grouped:groupedMessage(this.rows[i-1],m),timed:!next || !groupedMessage(m,next) || clock(next.ts_ms)!==clock(m.ts_ms)}];}));
    this.list.update(rows,
      timelineKey,
      m=>'divider' in m?el('div','ec-new',tr("js.extchat.new_messages")):'dateMs' in m?el('div','ec-date-sep',dayLabel(m.dateMs)):this.message(m,places.get(messageKey(m))),
      m=>'divider' in m?'new':'dateMs' in m?dayLabel(m.dateMs):JSON.stringify([m,places.get(messageKey(m)),ownMessage(m)?this.me:directory.get(m.sender_ext_id)]));
  }
  message(m:Message,{grouped,timed}:RowPlace={grouped:false,timed:true}):HTMLElement {
    const {caps,ctx,limits,plugin,workspace}=this.options, row=el('article','ec-message'),own=ownMessage(m);row.dataset.message=m.ext_msg_id;
    const user=(own?this.me:undefined) || userDirectory(plugin,workspace).get(m.sender_ext_id),name=m.sender_display_name || user?.display_name || m.sender_ext_id;
    if(grouped)row.classList.add('ec-msg-grouped');if(own)row.classList.add('ec-msg-self');
    if(!grouped){
      const head=el('div','ec-message-head'),label=own || !m.sender_ext_id?you():name,sender=m.sender_ext_id?button(label,()=>ctx.mention(m.sender_ext_id),'ec-sender'):el('span','ec-sender',label);if(own && name)sender.title=name;head.append(sender);
      row.append(avatar(ctx.plugin,name || you(),m.sender_avatar_blob_id || user?.avatar_blob_id,m.sender_avatar_ext_ref || user?.avatar_ext_ref),head);
    }
    const line=el('div','ec-bubble-line'),stack=el('div','ec-bubble-stack'),bubble=el('div','ec-bubble'),time=el('time','ec-muted ec-message-time'+(timed?'':' quiet'),clock(m.ts_ms));time.title=new Date(m.ts_ms).toLocaleString();
    line.append(stack,time);row.append(line);
    if(m.deleted_at_ms){bubble.classList.add('deleted');bubble.append(el('span','ec-muted',tr("js.extchat.deleted")));stack.append(bubble);return row;}
    if(m.reply_to_ext_msg_id)bubble.append(button([m.reply_preview?.sender_name,m.reply_preview?.snippet || tr("js.extchat.quote")].filter(Boolean).join(' · '),()=>ctx.quote(m.reply_to_ext_msg_id),'ec-quote'));
    if(m.text_md || !m.attachments?.length)bubble.append(renderBody(m.text_md,m.ext_tags_json,ctx));
    if(bubble.childElementCount)stack.append(bubble);
    for(const a of m.attachments || [])stack.append(attachmentNode(ctx.plugin,a,caps.has('attachments_in')));
    const acts=el('div',m.delivery_state==='committed'?'ec-message-actions':'ec-delivery-actions'),meta=el('div','ec-message-meta');
    const action=(b:HTMLButtonElement,name:string):HTMLButtonElement=>{const label=b.textContent || '';b.title=label;b.setAttribute('aria-label',label);b.replaceChildren(icon(name));return b;};
    if(m.delivery_state==='committed'){
      if(caps.has('threads') && !this.options.thread)acts.append(action(button(tr("js.extchat.thread"),()=>this.openThread(m.ext_msg_id)),'messages-square'));
      if(caps.has('quoted_replies'))acts.append(action(button(tr("js.extchat.quote"),()=>this.composer.quote(m)),'reply'));
      if(caps.has('edit'))acts.append(action(button(tr("js.extchat.edit"),()=>this.edit(m)),'edit'));
      if(caps.has('delete'))acts.append(action(holdButton(tr("js.extchat.delete"),()=>{void this.mutate(m,'','DELETE').catch(e=>report(e,this.error));}),'trash'));
      if(caps.has('reactions')){
        for(const r of m.reactions || [])meta.append(button(r.emoji+' '+r.count,()=>{void this.mutate(m,'/reactions','POST',{emoji:r.emoji,action:'toggle'}).catch(e=>report(e,this.error));},r.reacted_by_self?'ec-pill active':'ec-pill'));
        const react=el('select');react.setAttribute('aria-label',tr("js.extchat.react"));react.append(el('option','',tr("js.extchat.react")));
        for(const emoji of limits.supported_reactions?.length?limits.supported_reactions:['👍','❤️','✅']){const op=el('option','',emoji);op.value=emoji;react.append(op);}
        react.onchange=()=>{if(react.selectedIndex>0)void this.mutate(m,'/reactions','POST',{emoji:react.value,action:'toggle'}).catch(e=>report(e,this.error));};acts.append(react);
      }
      if(caps.has('read_receipts') && m.read_receipt)meta.append(el('small','ec-muted',tr("js.extchat.read_count",m.read_receipt.read_count)));
    }else{
      acts.append(el('small','ec-error',m.delivery_error || tr("js.extchat.sending")));
      const attempt=this.attempts.get(m.client_msg_id);
      if(m.delivery_state==='failed' && attempt){
        const retry=button(tr("js.extchat.retry"),()=>{void this.sendAttempt(attempt);},'ec-retry');retry.disabled=attempt.retryAt>Date.now();
        this.retries.set(m.client_msg_id,retry);acts.append(retry,holdButton(tr("js.extchat.dismiss"),()=>this.discard(attempt)));
      }
    }
    if(meta.childElementCount)stack.append(meta);if(acts.childElementCount)stack.append(acts);return row;
  }
  async mutate(m:Message,suffix:string,method:string,body?:Record<string,unknown>):Promise<void>{
    const {api,plugin,workspace,room}=this.options;
    try{await api.call(api.room(plugin,room.conversation_ext_id)+'/messages/'+encodeURIComponent(m.ext_msg_id)+suffix+(method==='DELETE'?query({workspace_id:workspace}):''),method,method==='DELETE'?undefined:{workspace_id:workspace,...body});await this.load();}catch(e){report(e,this.error);throw e;}
  }
  edit(m:Message):void {
    const dlg=el('dialog','ec-dialog'),input=el('textarea');input.value=unescapeText(m.text_md);input.setAttribute('aria-label',tr("js.extchat.edit"));
    dlg.append(input,button(tr("js.extchat.save"),()=>{void this.mutate(m,'','PATCH',{text_md:input.value}).then(()=>dlg.close()).catch(e=>report(e,this.error));}),button(tr("js.extchat.close"),()=>dlg.close()));dlg.onclose=()=>dlg.remove();document.body.append(dlg);dlg.showModal();
  }
  async members():Promise<void>{
    const {api,plugin,workspace,room,ctx}=this.options,parent=this.host.parentElement;if(!parent)return;const panel=detailPanel(parent,tr("js.extchat.members")),body=panel.body,error=el('div','ec-error');let cursor='';
    panel.host.classList.add('ec-members');const count=el('span','ec-count'),rows=el('div','ec-member-list');count.hidden=true;panel.heading.append(count);
    const more=button(tr("js.extchat.more"),()=>{void load();});more.hidden=true;
    const load=async():Promise<void>=>{try{
      const r=await api.call<MembersResult>(api.room(plugin,room.conversation_ext_id)+'/members'+query({workspace_id:workspace,cursor}));const users=userDirectory(plugin,workspace);for(const u of r.users || [])users.set(u.ext_user_id,u);if(!cursor)noteRoster(plugin,workspace,room.conversation_ext_id,r);
      for(const m of r.members || [])rows.append(this.memberRow(m,users.get(m.ext_user_id),()=>ctx.mention(m.ext_user_id)));
      this.render();this.showIdentity();this.options.hydrated?.();cursor=r.next_cursor || '';more.hidden=!cursor;count.hidden=false;count.textContent=rows.childElementCount+(cursor?'+':'');
    }catch(e){report(e,error);}};
    body.append(error,rows,more);await load();
  }
  memberRow(m:{ext_user_id:string;role:string},user:User|undefined,open:()=>void):HTMLElement {
    const name=user?.display_name || m.ext_user_id,row=button('',open,'ec-member-row'),text=el('span','ec-member-text'),line=el('span','ec-member-line');
    if(user?.is_self)line.append(el('strong','',you()),el('small','ec-muted ec-member-real',name));else line.append(el('strong','',name));
    if(m.role==='owner' || m.role==='admin')line.append(el('span','ec-role',m.role==='owner'?say('소유자','Owner'):say('관리자','Admin')));
    const detail=[user?.department,user?.title].filter(Boolean).join(' · ');text.append(line);if(detail)text.append(el('small','ec-muted ec-member-detail',detail));
    row.append(avatar(this.options.plugin,name,user?.avatar_blob_id,user?.avatar_ext_ref),text);return row;
  }
  openThread(id:string):void {
    const parent=this.host.parentElement;if(!parent)return;
    if(this.threadPane?.options.thread===id && this.threadHost.parentElement===parent){void this.threadPane.load();return;}
    this.closeThread();const retained=this.threads.get(id);this.threads.delete(id);
    const thread=retained || new RoomPane({...this.options,thread:id,settled:()=>{this.pruneThreads();this.options.settled?.();}},false);this.threadPane=thread;
    const panel=detailPanel(parent,tr("js.extchat.thread"),()=>this.closeThread(),this.threadHost);
    panel.body.append(thread.host);if(retained)thread.timeline.scrollTop=thread.timeline.scrollHeight;
    if(!this.suspended)thread.setActive(true);
  }
  // A closed thread kept only for its draft/attempts must not keep its
  // history alive: drop committed rows, keyed DOM (plus signature strings),
  // retry buttons and pagination state, and invalidate in-flight loads.
  // The composer object, outstanding attempt rows and a pendingScroll top
  // survive, so snapshot capture/restore and a later reopen (which lazily
  // refetches) reconcile exactly as for a hand-built minimal pane. Sends
  // still in flight settle against the reduced rows only. Identity is
  // preserved: the same pane stays in `threads`.
  shedHistory():void {
    if(this.disposed)return;
    if(!this.pendingScroll){
      this.pendingScroll=this.scrollers().map(host=>{
        const saved=this.scroll.saved.find(s=>s.host===host)?.top;
        if(saved!==undefined)return saved;
        if(host===this.timeline&&!host.isConnected)return host.scrollTop||this.scrollTopSaved;
        return host.scrollTop;
      });
    }
    this.scroll.saved=[];
    this.generation.next();this.proposalGeneration.next();
    window.clearTimeout(this.settleTimer);window.clearTimeout(this.retryTimer);
    this.rows=this.rows.filter(m=>!!m.client_msg_id&&this.attempts.has(m.client_msg_id));
    this.list.nodes.clear();this.rowsHost.replaceChildren();this.retries.clear();
    this.hasOlder=false;this.backfillCursor='';this.backfillExhausted=false;this.loadingOlder=false;this.older.hidden=true;
    this.error.textContent='';this.ephemeral.textContent='';
    this.renderPending=true;
  }
  closeThread():void {
    const thread=this.threadPane;if(!thread)return;this.threadPane=null;thread.setActive(false);
    if(thread.hasUnsavedDrafts()){thread.shedHistory();this.threads.set(thread.options.thread!,thread);}else thread.dispose();
  }
  pruneThreads():void { for(const [id,thread] of this.threads)if(!thread.hasUnsavedDrafts()){thread.dispose();this.threads.delete(id);} }
  discard(attempt:Attempt):void {
    const id=attempt.payload.client_msg_id;if(this.attempts.get(id)!==attempt)return;
    this.attempts.delete(id);this.rows=this.rows.filter(m=>m.client_msg_id!==id || m.delivery_state==='committed');this.render();this.options.settled?.();
  }
  async submit(text:string,files:File[],meta?:MailMeta):Promise<void>{
    const {workspace,room,thread}=this.options;
    const payload:SendPayload={workspace_id:workspace,conversation_ext_id:room.conversation_ext_id,client_msg_id:'cmsg_'+crypto.randomUUID(),text_md:text};
    if(thread){payload.thread_root_id=thread;if(this.options.caps.has('thread_broadcast'))payload.thread_broadcast=this.composer.broadcast;}
    if(this.composer.reply)payload.reply_to_ext_msg_id=this.composer.reply;if(meta)payload.mail_meta=meta;
    const attempt={payload,files:[...files],retryAt:0,error:''};this.attempts.set(payload.client_msg_id,attempt);await this.sendAttempt(attempt);
  }
  async sendAttempt(attempt:Attempt):Promise<void>{
    if(attempt.retryAt>Date.now())return;const {api,plugin,workspace}=this.options,p=attempt.payload;
    const now=Date.now(),pending:Message={plugin_id:plugin,workspace_ext_id:workspace,conversation_ext_id:p.conversation_ext_id,client_msg_id:p.client_msg_id,ext_msg_id:'pending:'+p.client_msg_id,delivery_state:'sending',delivery_error:'',ts_ms:now,sort_key:String(now).padStart(20,'0')+':00000000000000000000',sender_ext_id:'',sender_is_self:true,text_md:p.text_md,plain_fallback:p.text_md,ext_tags_json:'',thread_root_id:p.thread_root_id || '',thread_broadcast:!!p.thread_broadcast,reply_to_ext_msg_id:p.reply_to_ext_msg_id || '',mail_meta:p.mail_meta,deleted_at_ms:0};
    this.rows=mergeMessages(this.rows,[pending]);this.render();this.pinBottom();
    let delivered:Message|undefined,echoed=false;
    try{const result=await api.send(plugin,p,attempt.files);delivered=result.message;this.rows=mergeMessages(this.rows,[delivered]);this.attempts.delete(p.client_msg_id);}
    catch(e){
      if(e instanceof ApiError){attempt.retryAt=Date.now()+Math.max(0,Number(e.detail.retry_after_ms) || 0);if(typeof e.detail.conversation_ext_id==='string')p.conversation_ext_id=e.detail.conversation_ext_id;}
      echoed=this.attempts.get(p.client_msg_id)!==attempt;
      attempt.error=e instanceof Error?e.message:String(e);pending.conversation_ext_id=p.conversation_ext_id;pending.delivery_state='failed';pending.delivery_error=attempt.error;if(!echoed)this.rows=mergeMessages(this.rows,[pending]);
    }
    this.render();if(this.following)this.pinBottom();
    // Resolving a folder is separate from delivery: a refresh failure must never
    // turn an authoritative successful send back into a retryable send.
    if(!this.disposed && !echoed)try{await this.options.relocate?.(this,delivered || pending,delivered?undefined:attempt);}catch(e){report(e,this.error);}
    if(delivered)this.options.sent?.(delivered);
    this.settle();this.options.settled?.();
  }
  settle():void{
    window.clearTimeout(this.settleTimer);if(this.disposed || this.suspended)return;this.settleTimer=window.setTimeout(()=>{void this.markVisible();},120);
  }
  detailOccluded():boolean { const drawer=this.host.closest<HTMLElement>('[data-detail-mode]'); return !!drawer && detailOccludes(drawer.dataset.detailMode,coveringDetailOpen(drawer)); }
  readable():boolean { return !this.disposed && !this.suspended && !document.hidden && this.host.isConnected && !this.detailOccluded(); }
  visibleMessage():Message|undefined {
    if(this.options.thread)return;
    const viewport=this.timeline.getBoundingClientRect();let latest:Message|undefined;if(viewport.bottom<=viewport.top || viewport.right<=viewport.left)return;
    for(const m of this.rows){const node=this.list.nodes.get(messageRowKey(m))?.node;if(!node)continue;const box=node.getBoundingClientRect();if(box.bottom>viewport.top && box.bottom<=viewport.bottom+1 && m.delivery_state==='committed')latest=m;}
    return latest;
  }
  async markVisible():Promise<void>{
    if(!this.readable())return;const latest=this.visibleMessage();
    if(!latest)return;const candidate=new ReadCursor(this.cursor.ts,this.cursor.id);if(!candidate.advance(latest))return;
    const {api,plugin,workspace,room}=this.options;
    try{await api.call(api.room(plugin,room.conversation_ext_id)+'/mark-read','POST',{workspace_id:workspace,up_to_ext_msg_id:latest.ext_msg_id,up_to_ts_ms:latest.ts_ms});this.cursor.advance(latest);}catch(e){report(e,this.error);}
  }
  dispose():void{
    if(this.disposed)return;this.disposed=true;this.generation.next();this.proposalGeneration.next();window.clearTimeout(this.settleTimer);window.clearTimeout(this.retryTimer);
    this.threadPane?.dispose();for(const thread of this.threads.values())thread.dispose();this.threads.clear();this.retries.clear();this.threadHost.remove();this.composer.release();this.resized?.disconnect();
  }
}
// Clean panes kept for quick switching. Panes with drafts, undelivered sends or
// pending proposals are protected and do not count against it.
export const cleanPaneCap=8;
export abstract class PaneView<P extends RoomPane> {
  readonly host=el('div','ec-content');abstract readonly sidebar:HTMLElement;
  readonly options:Omit<RoomOptions,'room'>;readonly panes=new Map<string,P>();readonly scroll=new ScrollMemory();
  pane:P|null=null;selected='';rooms:Conversation[]=[];suspended=false;disposed=false;
  // Last server list, and rooms missing from it that stay listed for their drafts.
  source:Conversation[]=[];orphans=new Set<string>();roomsPending=false;synced:P|null=null;
  constructor(options:Omit<RoomOptions,'room'>){this.options=options;}
  get mail():boolean { return false; }
  abstract renderRooms():void;
  paneVisible():boolean { return !this.suspended && !this.disposed; }
  *retainedPanes():Generator<RoomPane> { for(const pane of this.panes.values())yield* pane.retainedPanes(); }
  hasUnsavedDrafts():boolean { for(const pane of this.panes.values())if(pane.hasUnsavedDrafts())return true;return false; }
  // Suspend before detaching the host and resume after attaching it, so the
  // scroll offsets a detached element loses can be carried across.
  setActive(active:boolean):void {
    if(this.disposed || !!this.suspended===!active)return;
    if(!active){this.scroll.capture([this.sidebar]);this.pane?.setActive(false);this.suspended=true;return;}
    this.suspended=false;if(this.roomsPending)this.refreshRooms();this.scroll.restore();this.activate();
  }
  activate():void { if(this.pane && this.paneVisible()){this.pane.setActive(true);this.syncNow(this.pane);} }
  syncNow(pane:P):void {
    if(this.synced===pane)return;this.synced=pane;const {api,plugin,workspace}=this.options;
    void api.call(api.plugin(plugin)+'/sync-now','POST',{workspace_id:workspace,conversation_ext_id:pane.options.room.conversation_ext_id}).catch(e=>report(e,pane.error));
  }
  refreshRooms():void { this.roomsPending=!!this.suspended;if(!this.suspended)this.renderRooms(); }
  update(rooms:Conversation[]):void {
    if(this.disposed)return;
    this.source=rooms;const next=rooms.filter(c=>roomVisible(c,this.options.caps,this.mail)),live=new Map(next.map(c=>[c.conversation_ext_id,c])),orphans=new Set<string>();
    for(const [id,pane] of this.panes){
      const room=live.get(id);
      if(room)pane.updateRoom(room);
      else if(pane.hasUnsavedDrafts()){orphans.add(id);next.push({...pane.options.room,is_archived:true});}
      else{pane.dispose();this.panes.delete(id);if(this.pane===pane)this.pane=null;}
    }
    this.orphans=orphans;this.rooms=next;this.refreshRooms();
  }
  keep(id:string,pane:P):void { this.panes.delete(id);this.panes.set(id,pane);this.trim(); }
  trim():void {
    if(this.panes.size<=cleanPaneCap)return;
    const clean=[...this.panes].filter(([,pane])=>pane!==this.pane && !pane.hasUnsavedDrafts() && !pane.tray.list.nodes.size);
    for(const [id,pane] of clean.slice(0,Math.max(0,clean.length-cleanPaneCap))){pane.dispose();this.panes.delete(id);}
  }
  settled():void {
    if(this.disposed)return;this.trim();
    for(const id of this.orphans)if(!this.panes.get(id)?.hasUnsavedDrafts()){this.update(this.source);return;}
  }
  refresh():void{void this.pane?.load();void this.pane?.proposals();void this.pane?.threadPane?.load();}
  dispose():void{if(this.disposed)return;this.disposed=true;for(const pane of this.panes.values())pane.dispose();this.panes.clear();this.pane=null;}
}
export type ChatPane='rooms'|'timeline';
export class ChatView extends PaneView<RoomPane> {
  readonly sidebar=el('aside','ec-pane ec-sidebar');readonly content=el('div','ec-room-slot');readonly roomRows=el('div','ec-room-rows');readonly list=new KeyedList<Conversation>(this.roomRows);readonly empty=el('p','ec-empty');readonly filters=el('div','ec-room-filters');readonly search=el('input','ec-room-search');filter:RoomFilter='all';searchText='';
  narrow=false;chatPane:ChatPane='rooms';readonly back=button(tr("js.files.back"),()=>this.showPane('rooms'),'ec-button ec-back');
  constructor(options:Omit<RoomOptions,'room'>){
    super(options);
    const localized=(value:string,fallback:string):string=>value.startsWith('js.extchat.')?fallback:value;
    const labels:{id:RoomFilter;label:string}[]=[{id:'all',label:localized(tr("js.extchat.filter_all"),"All")},{id:'unread',label:localized(tr("js.extchat.filter_unread"),"Unread")},{id:'dm',label:localized(tr("js.extchat.filter_dm"),"DM")},{id:'channel',label:localized(tr("js.extchat.filter_channels"),"Channels")}];
    for(const {id,label} of labels){const b=button(label,()=>{this.filter=id;this.renderRooms();},'ec-filter');b.dataset.filter=id;this.filters.append(b);}
    this.search.type='search';this.search.placeholder=tr("js.extchat.search");this.search.setAttribute('aria-label',tr("js.extchat.search"));
    this.search.oninput=()=>{this.searchText=this.search.value;this.renderRooms();};
    this.empty.textContent=tr("js.extchat.no_results");this.empty.hidden=true;this.sidebar.append(this.search,this.filters,this.empty,this.roomRows);this.host.append(this.sidebar,this.content);
  }
  // In one-pane layout the timeline is on screen only after it is opened.
  override paneVisible():boolean { return super.paneVisible() && !(this.narrow && this.chatPane==='rooms'); }
  setNarrow(narrow:boolean):void {
    if(this.disposed || this.narrow===narrow)return;
    const active=document.activeElement;
    // Collapsing must not hide the field in use, nor an unsent draft.
    if(narrow){if(this.sidebar.contains(active))this.chatPane='rooms';else if(this.content.contains(active) || this.pane?.hasUnsavedDrafts())this.chatPane='timeline';}
    this.narrow=narrow;this.layout();
    if(!narrow && active===this.back)this.pane?.timeline.focus({preventScroll:true});
  }
  showPane(next:ChatPane):void {
    if(!this.narrow || this.chatPane===next){this.chatPane=next;return;}
    const active=document.activeElement,hiding=next==='timeline'?this.sidebar:this.content,move=!active || active===document.body || hiding.contains(active);
    this.chatPane=next;this.layout();if(!move || this.suspended)return;
    const target=next==='timeline'?this.pane?.timeline:this.list.nodes.get(this.selected)?.node || this.search;target?.focus({preventScroll:true});
  }
  layout():void {
    if(!this.paneVisible())this.pane?.setActive(false);
    if(this.narrow)this.host.dataset.chatPane=this.chatPane;else delete this.host.dataset.chatPane;
    this.placeBack();this.activate();
  }
  // Reads the directory once per workspace, then only names it did not hold.
  pictureList():void { if(!this.suspended && !this.disposed && this.rooms.length)void this.hydratePeers(); }
  override activate():void { super.activate();this.pictureList(); }
  override update(rooms:Conversation[]):void { super.update(rooms);this.pictureList(); }
  noticesChanged():void { for(const pane of this.retainedPanes())pane.syncMute();this.refreshRooms(); }
  muted(c:Conversation):boolean { const {notices,plugin,workspace}=this.options;return notices?notices.roomMuted({plugin,workspace,room:c.conversation_ext_id},!!c.is_muted):!!c.is_muted; }
  peer(c:Conversation):User|undefined { return roomPerson(this.options.plugin,this.options.workspace,c); }
  async hydratePeers():Promise<void> {
    const {api,plugin,workspace,caps}=this.options;
    if(await hydratePeers({api,plugin,workspace,caps},this.rooms) && !this.disposed){this.refreshRooms();this.pane?.render();this.pane?.showIdentity();}
  }
  placeBack():void {
    if(!this.narrow || !this.pane)this.back.remove();
    else if(this.back.parentElement!==this.pane.header)this.pane.header.prepend(this.back);
  }
  override renderRooms():void{
    const visible=filterRooms(this.rooms,this.filter || 'all',this.searchText);
    const {plugin,workspace}=this.options,me=selfUser(plugin,workspace)?.display_name;this.empty.hidden=visible.length>0;
    for(const b of this.filters.querySelectorAll('button'))b.setAttribute('aria-pressed',String(b.dataset.filter===this.filter));
    this.list.update(visible,c=>c.conversation_ext_id,c=>{const b=button('',()=>this.pick(c.conversation_ext_id),'ec-room-link'+(this.selected===c.conversation_ext_id?' active':''));
      if(this.selected===c.conversation_ext_id)b.setAttribute('aria-current','true');
      b.append(roomPicture(plugin,c,this.peer(c)));
      const text=el('span','ec-room-text'),top=el('span','ec-room-line'),bottom=el('span','ec-room-line');
      top.append(el('strong','',(c.kind.startsWith('channel_')?'# ':'')+c.display_name));
      const mark=(name:string,label:string):void=>{const n=el('span','ec-room-mark ec-mark-'+name);n.title=label;n.setAttribute('role','img');n.setAttribute('aria-label',label);n.append(icon(name));top.append(n);};
      if(c.pinned_local)mark('pin',tr("js.extchat.pin"));if(this.muted(c))mark('bell-off',say('알림 꺼짐','Muted'));
      const ts=c.last_activity_ts_ms || c.last_message_ts_ms;if(ts)top.append(el('time','ec-muted',new Date(ts).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})));
      const sender=c.last_message_sender_name && c.last_message_sender_name===me?you():c.last_message_sender_name;
      const preview=c.last_message_preview?(c.kind!=='dm' && sender?sender+': ':'')+c.last_message_preview:c.topic;
      if(preview)bottom.append(el('small','ec-room-preview',preview));
      if(c.unread_count)bottom.append(el('span','ec-unread'+(c.unread_mention_count?' mention':''),String(c.unread_count)));
      text.append(top);if(bottom.childElementCount)text.append(bottom);b.append(text);return b;},c=>JSON.stringify([c,this.selected===c.conversation_ext_id,this.muted(c),c.last_message_sender_name===me,...pictureKey(c,this.peer(c))]));
    if(!this.rooms.length){this.selected='';this.pane=null;this.content.replaceChildren(el('p','ec-empty',tr("js.extchat.no_rooms")));this.showPane('rooms');}
    else if(!this.rooms.some(c=>c.conversation_ext_id===this.selected))this.select(filterRooms(this.rooms,'all')[0]!.conversation_ext_id);
  }
  // An explicit pick opens the timeline. Automatic selection leaves the pane alone.
  pick(id:string):void{
    if(id!==this.selected || (!this.pane && id))this.select(id);
    if(this.pane)this.showPane('timeline');
  }
  select(id:string):void{
    this.pane?.setActive(false);this.pane?.threadHost.remove();this.selected=id;this.synced=null;const room=this.rooms.find(c=>c.conversation_ext_id===id);
    if(room){
      const pane=this.panes.get(id) || new RoomPane({...this.options,room,settled:()=>this.settled(),hydrated:()=>{this.refreshRooms();void this.hydratePeers();}},false);this.pane=pane;this.keep(id,pane);
      this.content.replaceChildren(pane.host,...(pane.threadPane?[pane.threadHost]:[]));if(this.narrow)this.placeBack();this.activate();
    }else{this.pane=null;this.content.replaceChildren(el('p','ec-empty',tr("js.extchat.no_rooms")));}
    this.refreshRooms();this.options.selected?.();
  }
}
