import { userDirectory, button, el, icon, query, report, tr } from './api.ts';
import type { ChatAPI, Conversation, Limits, MailMeta, Message, User, Proposal } from './api.ts';
import { roomVisible } from './capabilities.ts';
import { Composer } from './composer.ts';
import { coveringDetailOpen, detailPanel, ScrollMemory } from './detail-panel.ts';
import { detailOccludes, filterRooms, Generation, KeyedList, mergeMessages, nearBottom, ReadCursor } from './state.ts';
import type { RoomFilter } from './state.ts';
import type { RenderContext } from './wsext-render.ts';
import type { NoticePrefs, NoticeTarget } from './notifications.ts';
import { hydratePeers, hydrateSenders, roomPerson, selfUser, unresolved, noteSenders } from './profiles.ts';
import { ProposalTray } from './proposal-tray.ts';
import {
  bindRoomDropZone,
  findVisibleMessage,
  initChatSidebar,
  openEditDialog,
  openMembersPanel,
  ownMessage,
  pictureKey,
  renderMessageRow,
  renderPrefControls,
  renderRoomListItem,
  roomPicture,
  shedPaneDom,
  syncMuteButton,
  updateTimelineList,
} from './chat-view-render.ts';
import type { Attempt, PrefKey, RowPlace, TimelineRow } from './chat-view-render.ts';
import { buildSendPayload, createPendingMessage, deliverMessageAttempt, fetchRoomMessages, markRoomRead, mutateRoomMessage } from './chat-view-io.ts';
export { Composer } from './composer.ts';
export type { SubmittedValues } from './composer.ts';
export type { Attempt, RowPlace } from './chat-view-render.ts';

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
    bindRoomDropZone(this.host,{get:()=>this.dragDepth,set:v=>{this.dragDepth=v;}},files=>this.composer.addFiles(files));
  }
  target():NoticeTarget { const {plugin,workspace,room}=this.options;return {plugin,workspace,room:room.conversation_ext_id}; }
  toggleMute():void { this.options.notices?.toggleRoom(this.target(),!!this.options.room.is_muted); }
  syncMute():void {
    const {notices,room}=this.options;if(!notices || !this.mute)return;
    syncMuteButton(this.mute,notices.roomMuted(this.target(),!!room.is_muted));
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
    // The button shows the new state at once and goes back if the save fails.
    const save=(b:HTMLButtonElement,k:PrefKey,show:(on:boolean)=>void):void=>{
      if(b.getAttribute('aria-busy')==='true')return;const next=!this.options.room[k];b.setAttribute('aria-busy','true');show(next);
      void api.call(api.room(plugin,room.conversation_ext_id)+'/prefs','PATCH',{workspace_id:workspace,[k]:next}).then(()=>{this.options.room[k]=next;show(next);},e=>{show(!!this.options.room[k]);report(e,this.error);}).finally(()=>b.removeAttribute('aria-busy'));
    };
    renderPrefControls(this.preferences,room,caps,save);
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
      const res=await fetchRoomMessages({
        api,plugin,workspace,room,caps,thread,older,first,anchor,
        rowsLength:this.rows.length,backfillCursor:this.backfillCursor,backfillExhausted:this.backfillExhausted,
        onBackfill:(cursor,exhausted)=>{this.backfillCursor=cursor;this.backfillExhausted=exhausted;},
        isCurrent:()=>!this.disposed && this.generation.current(gen),
      });
      if(res.cancelled)return;
      const messages=res.messages;
      // An echo proves delivery even when the send response itself was lost.
      let settled=false;for(const m of messages)if(m.delivery_state==='committed' && m.client_msg_id && this.attempts.delete(m.client_msg_id))settled=true;
      const retained=older?this.rows:this.rows.filter(m=>m.delivery_state!=='committed' && this.attempts.has(m.client_msg_id));
      this.rows=mergeMessages(retained,messages);
      this.hasOlder=res.hasMoreOlder;this.older.hidden=!this.hasOlder;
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
    const {plugin,workspace,room}=this.options,directory=userDirectory(plugin,workspace);noteSenders(plugin,workspace,room.conversation_ext_id,this.rows);this.me=selfUser(plugin,workspace,this.rows.findLast(m=>m.sender_is_self && m.sender_ext_id)?.sender_ext_id);
    updateTimelineList(this.list,this.rows,this.initialCursor,this.initialCursorID,this.me,directory,(m,place)=>this.message(m,place));
  }
  message(m:Message,place:RowPlace={grouped:false,timed:true}):HTMLElement {
    const {caps,ctx,limits,plugin,workspace,thread}=this.options,own=ownMessage(m);
    const user=(own?this.me:undefined) || userDirectory(plugin,workspace).get(m.sender_ext_id);
    return renderMessageRow(m,place,{caps,ctx,limits,thread:!!thread,user,own,getAttempt:id=>this.attempts.get(id)},{
      onThread:id=>this.openThread(id),
      onQuote:msg=>this.composer.quote(msg),
      onEdit:msg=>this.edit(msg),
      onDelete:msg=>{void this.mutate(msg,'','DELETE').catch(e=>report(e,this.error));},
      onReact:(msg,emoji)=>{void this.mutate(msg,'/reactions','POST',{emoji,action:'toggle'}).catch(e=>report(e,this.error));},
      onRetry:attempt=>{void this.sendAttempt(attempt);},
      onDismiss:attempt=>this.discard(attempt),
      onRetryButton:(id,btn)=>{this.retries.set(id,btn);},
    });
  }
  async mutate(m:Message,suffix:string,method:string,body?:Record<string,unknown>):Promise<void>{
    const {api,plugin,workspace,room}=this.options;
    try{await mutateRoomMessage(api,plugin,workspace,room,m,suffix,method,body);await this.load();}catch(e){report(e,this.error);throw e;}
  }
  edit(m:Message):void {
    openEditDialog(m,text=>this.mutate(m,'','PATCH',{text_md:text}),this.error);
  }
  async members():Promise<void>{
    const parent=this.host.parentElement;if(!parent)return;
    const {api,plugin,workspace,room,ctx}=this.options;
    await openMembersPanel(parent,{api,plugin,workspace,room,ctx},()=>{this.render();this.showIdentity();this.options.hydrated?.();});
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
    shedPaneDom(this.list,this.rowsHost,this.retries,this.older,this.error,this.ephemeral);
    this.hasOlder=false;this.backfillCursor='';this.backfillExhausted=false;this.loadingOlder=false;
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
    const {workspace,room,thread,caps}=this.options;
    const payload=buildSendPayload(workspace,room,thread,caps,this.composer,text,meta);
    const attempt={payload,files:[...files],retryAt:0,error:''};this.attempts.set(payload.client_msg_id,attempt);await this.sendAttempt(attempt);
  }
  async sendAttempt(attempt:Attempt):Promise<void>{
    if(attempt.retryAt>Date.now())return;const {api,plugin,workspace}=this.options,p=attempt.payload;
    const pending=createPendingMessage(plugin,workspace,p);
    this.rows=mergeMessages(this.rows,[pending]);this.render();this.pinBottom();
    const {delivered,echoed}=await deliverMessageAttempt({api,plugin,attempt,pending,isCurrentAttempt:()=>this.attempts.get(p.client_msg_id)===attempt});
    if(delivered){this.rows=mergeMessages(this.rows,[delivered]);this.attempts.delete(p.client_msg_id);}
    else if(!echoed)this.rows=mergeMessages(this.rows,[pending]);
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
    return this.options.thread?undefined:findVisibleMessage(this.timeline,this.rows,this.list.nodes);
  }
  async markVisible():Promise<void>{
    if(!this.readable())return;const latest=this.visibleMessage();
    if(!latest)return;const candidate=new ReadCursor(this.cursor.ts,this.cursor.id);if(!candidate.advance(latest))return;
    const {api,plugin,workspace,room}=this.options;
    try{await markRoomRead(api,plugin,workspace,room,latest);this.cursor.advance(latest);}catch(e){report(e,this.error);}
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
    initChatSidebar(this.sidebar,this.search,this.filters,this.empty,this.roomRows,id=>{this.filter=id;this.renderRooms();},text=>{this.searchText=text;this.renderRooms();});
    this.host.append(this.sidebar,this.content);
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
    this.list.update(visible,c=>c.conversation_ext_id,
      c=>renderRoomListItem(plugin,c,{selected:this.selected===c.conversation_ext_id,muted:this.muted(c),peer:this.peer(c),me},()=>this.pick(c.conversation_ext_id)),
      c=>JSON.stringify([c,this.selected===c.conversation_ext_id,this.muted(c),c.last_message_sender_name===me,...pictureKey(c,this.peer(c))]));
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
