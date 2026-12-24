import { button, el, field, icon, report, tr } from './api.ts';
import type { Limits, MailMeta, Message } from './api.ts';
import { clipboardFiles, PendingFiles } from './attachments.ts';
import { preflight } from './capabilities.ts';
import { say } from './local-text.ts';
import { unescapeText } from './wsext-render.ts';

const validationKeys: Record<string,string> = {empty:"js.extchat.empty",text_limit:"js.extchat.text_limit",count_limit:"js.extchat.count_limit",file_limit:"js.extchat.file_limit"};
const maxHeight=160;
const nativeGrow=():boolean=>typeof CSS==='undefined' || !CSS.supports || CSS.supports('field-sizing','content');
const modKey=():string=>typeof navigator!=='undefined' && /Mac|iP(hone|ad|od)/.test(navigator.platform || '')?'⌘+Enter':'Ctrl+Enter';
// Exact values handed to submit() by one in-flight send, kept on the
// originating composer. A routed send (mail composed in Inbox, delivered
// through Sent) records its attempt on another pane, so the origin is the
// only place that still knows which visible fields it submitted.
export interface SubmittedValues { text:string; files:File[]; reply:string; meta:Record<string,string> }
export class Composer {
  readonly host=el('form','ec-composer'); readonly text=el('textarea','ec-compose-text');
  readonly error=el('div','ec-error'); readonly context=el('div','ec-compose-context');
  readonly filesInput=el('input'); readonly filesRow=el('div','ec-files'); readonly sendButton: HTMLButtonElement;
  readonly counter=el('small','ec-muted ec-compose-counter'); readonly sendSlot=el('span','ec-send-slot'); readonly revert:HTMLButtonElement;
  readonly pending=new PendingFiles(this.filesRow,index=>{this.files.splice(index,1);this.updateFiles();this.text.dispatchEvent(new Event('input'));this.text.focus();});
  readonly limits:Limits; readonly mail:boolean; readonly attaches:boolean;
  files:File[]=[]; reply=''; broadcast=false; settled:()=>void=()=>{}; readonly metaInputs=new Map<string,HTMLInputElement>();
  pendingSubmit:SubmittedValues|null=null;
  // Enter sends until the text needs lines of its own: Shift+Enter or a pasted
  // paragraph. Reverting keeps the text and lets Enter send again.
  autoMultiline=false; reverted=false; composing=false; allowBreak=false;
  constructor(caps:ReadonlySet<string>, limits:Limits, submit:(text:string,files:File[],meta?:MailMeta)=>Promise<void>, mail=false) {
    this.limits=limits;this.mail=mail;this.attaches=caps.has('attachments_out') && caps.has('send');
    this.text.placeholder=tr("js.extchat.compose");this.text.rows=mail?2:1;this.text.setAttribute('aria-label',tr("js.extchat.compose"));
    this.context.hidden=true;this.filesRow.hidden=true;
    const actions=el('div',mail?'ec-compose-actions':'ec-compose-row'), tools=el('div','ec-tools');
    if (mail) {
      this.host.classList.add('ec-mail-composer');
      for (const [key,label] of [['to',"js.extchat.to"],['cc',"js.extchat.cc"],['subject',"js.extchat.subject"],['bcc',"js.extchat.bcc"],['in_reply_to',"js.extchat.in_reply_to"]] as const) {
        const input=el('input');input.name=key;this.metaInputs.set(key,input);
        if(key==='in_reply_to'){input.type='hidden';this.host.append(input);}else this.host.append(field(tr(label),input));
      }
    }
    if (caps.has('attachments_out')) {
      this.filesInput.type='file';this.filesInput.multiple=true;this.filesInput.hidden=true;
      this.filesInput.onchange=()=>{this.addFiles(Array.from(this.filesInput.files || []));this.filesInput.value='';};
      const attach=button('',()=>this.filesInput.click(),'ec-button ec-attach');attach.title=tr("js.extchat.attach");attach.setAttribute('aria-label',attach.title);attach.append(icon('paperclip'));tools.append(attach,this.filesInput);
    }
    this.sendButton=button(tr("js.extchat.send"),()=>{void send();},'ec-primary ec-send');
    this.revert=button('↩',()=>{this.reverted=true;this.setMultiline(false);this.text.focus();},'ec-send-revert');
    this.revert.title=tr("js.composer.multiline.revert");this.revert.setAttribute('aria-label',this.revert.title);
    this.sendSlot.append(this.sendButton);
    const send=async():Promise<void>=>{
      if(this.pendingSubmit)return;
      const invalid=preflight(this.text.value,this.files,limits);if(invalid){this.error.textContent=tr(validationKeys[invalid]!);return;}
      const split=(key:string):string[]=>(this.metaInputs.get(key)?.value || '').split(',').map(s=>s.trim()).filter(Boolean);
      const meta=mail?{subject:this.metaInputs.get('subject')?.value || '',to:split('to'),cc:split('cc'),bcc:split('bcc'),in_reply_to:this.metaInputs.get('in_reply_to')?.value}:undefined;
      const focused=document.activeElement===this.text || document.activeElement===this.sendButton;
      this.sendButton.disabled=true;this.text.disabled=true;this.filesInput.disabled=true;
      for(const input of this.metaInputs.values())input.disabled=true;
      // Submission transfers a snapshot to the failed-send registry before the
      // composer is cleared. Editing a new draft cannot change an explicit retry.
      const text=this.text.value,files=[...this.files],reply=this.reply,fields=[...this.metaInputs.values()].map(input=>[input,input.value] as const);
      const pending:SubmittedValues={text,files:[...files],reply,meta:Object.fromEntries(fields.map(([input,value])=>[input.name,value]))};
      this.pendingSubmit=pending;
      try {
        await submit(text,files,meta);this.text.value='';this.files=[];this.updateFiles();
        // Quote and Reply stay clickable while sending. Keep what they started.
        if(this.reply===reply){this.reply='';this.context.hidden=true;}
        for(const [input,value] of fields)if(input.value===value)input.value='';
      }
      catch(e){report(e,this.error);}finally{
        if(this.pendingSubmit===pending)this.pendingSubmit=null;this.text.disabled=false;this.filesInput.disabled=false;for(const input of this.metaInputs.values())input.disabled=false;
        this.sync();
        // Disabling the field dropped its focus. Take it back unless it moved on.
        if(focused && !mail && this.text.isConnected && (!document.activeElement || document.activeElement===document.body))this.text.focus({preventScroll:true});
        this.settled();
      }
    };
    if (caps.has('thread_broadcast') && !mail) { const input=el('input');input.type='checkbox';input.onchange=()=>{this.broadcast=input.checked;}; tools.append(field(tr("js.extchat.broadcast"),input)); }
    this.text.oninput=()=>this.sync();
    this.text.onkeydown=e=>this.keydown(e,()=>{void send();});
    this.text.onblur=()=>{this.allowBreak=false;this.composing=false;};
    this.text.onpaste=e=>this.pasted(e);
    this.text.addEventListener('compositionstart',()=>{this.composing=true;});
    this.text.addEventListener('compositionend',()=>{this.composing=false;});
    // An Enter that ends a Korean or Japanese composition can still ask the
    // field for a line break after its keydown was ignored.
    this.text.addEventListener('beforeinput',e=>{
      const {inputType}=e as InputEvent;if(inputType!=='insertParagraph' && inputType!=='insertLineBreak')return;
      if(this.enterSends() && !this.allowBreak)e.preventDefault();this.allowBreak=false;
    });
    this.host.onsubmit=e=>{e.preventDefault();void send();};
    if(mail){actions.append(tools,this.counter,this.sendSlot);this.host.append(this.context,this.text,this.filesRow,actions,this.error);}
    else{actions.append(tools,this.text,this.sendSlot);this.host.append(this.context,this.filesRow,actions,this.counter,this.error);}
    this.host.hidden=!caps.has('send');this.renderMode();this.sync();
  }
  enterSends():boolean { return !this.mail && !this.autoMultiline; }
  keydown(e:KeyboardEvent,send:()=>void):void {
    if(e.key==='Enter')this.allowBreak=e.shiftKey || e.altKey;else if(e.key!=='Shift' && e.key!=='Alt')this.allowBreak=false;
    if(e.key!=='Enter' || e.defaultPrevented || this.composing || e.isComposing || e.keyCode===229)return;
    const mod=e.ctrlKey || e.metaKey,sends=this.enterSends()?!e.shiftKey && !e.altKey:mod;
    if(sends){
      e.preventDefault();this.allowBreak=false;
      // A held key must not send twice, and Enter in an empty field is not an error.
      if(!e.repeat && preflight(this.text.value,this.files,this.limits)!=='empty')send();return;
    }
    if(this.enterSends() && e.shiftKey && !e.altKey && !mod){this.reverted=false;this.setMultiline(true);}
  }
  pasted(e:ClipboardEvent):void {
    const files=this.attaches?clipboardFiles(e.clipboardData):[];if(files.length){e.preventDefault();this.addFiles(files);return;}
    if(!this.mail && (e.clipboardData?.getData('text/plain') || '').trim().includes('\n')){this.reverted=false;this.setMultiline(true);}
  }
  setMultiline(on:boolean):void { if(this.mail || this.autoMultiline===on)return;this.autoMultiline=on;this.renderMode(); }
  renderMode():void {
    const multiline=this.autoMultiline,label=tr("js.extchat.send"),keys=multiline || this.mail?modKey():'Enter';
    this.sendButton.className='ec-primary ec-send'+(multiline?' is-multiline':'');this.sendButton.title=label+' ('+keys+')';
    if(!this.mail)this.sendButton.replaceChildren(icon('send'),el('span','ec-send-label',label),...(multiline?[el('kbd','ec-send-kbd',keys)]:[]));
    this.sendButton.setAttribute('aria-label',label);
    this.host.dataset.multiline=String(multiline);if(multiline)this.sendSlot.append(this.revert);else this.revert.remove();
  }
  // Everything that follows from the current text and files.
  sync():void {
    const {value}=this.text,{limits}=this,bytes=limits.max_text_bytes?new TextEncoder().encode(value).length:0;
    if(!value.includes('\n')){this.setMultiline(false);this.reverted=false;}
    else if(!this.reverted && value.replace(/^\n+|\n+$/g,'').includes('\n'))this.setMultiline(true);
    this.counter.hidden=!limits.max_text_bytes || !value;
    this.counter.textContent=this.counter.hidden?'':tr("js.extchat.counter",value.length,bytes,limits.max_text_bytes!);
    if(limits.max_text_bytes && bytes>limits.max_text_bytes)this.counter.dataset.over='1';else delete this.counter.dataset.over;
    const invalid=preflight(value,this.files,limits);this.sendButton.disabled=!!invalid || !!this.pendingSubmit;
    this.error.textContent=invalid && invalid!=='empty'?tr(validationKeys[invalid]!):'';
    if(!this.mail && !nativeGrow()){this.text.style.height='auto';this.text.style.height=Math.min(maxHeight,this.text.scrollHeight)+'px';}
  }
  // in_reply_to has no visible control, so it cannot hold a draft open by itself.
  hasUnsavedDraft():boolean { return !!this.text.value.trim() || this.files.length>0 || !!this.reply || [...this.metaInputs].some(([key,input])=>key!=='in_reply_to' && !!input.value.trim()); }
  // While a send is in flight its files are fixed.
  addFiles(files:readonly File[]):void { if(!files.length || this.pendingSubmit)return;this.files.push(...files);this.updateFiles();this.sync();this.text.focus(); }
  updateFiles():void { this.pending.update(this.files); }
  showContext(text:string):void {
    const close=button('×',()=>{this.reply='';this.context.hidden=true;},'ec-button ec-context-close');close.title=tr("js.extchat.close");close.setAttribute('aria-label',close.title);
    this.context.replaceChildren(el('span','',text),close);this.context.hidden=false;
  }
  quote(m:Message):void {this.reply=m.ext_msg_id;this.showContext(unescapeText(m.plain_fallback || m.text_md));this.text.focus();}
  mailReply(m:Message):void {this.metaInputs.get('subject')!.value=m.mail_meta?.subject || '';this.metaInputs.get('to')!.value=m.sender_ext_id;this.metaInputs.get('in_reply_to')!.value=m.ext_msg_id;this.text.focus();}
  // Same-document remount only: reinstall a captured draft verbatim. The
  // quoted-reply label is carried separately because the quoted message may
  // not be loaded yet; focus is never taken.
  restoreDraft(text:string,files:File[],reply:string,replyText:string,broadcast:boolean,meta:Readonly<Record<string,string>>):void {
    this.text.value=text;this.files=[...files];this.reply=reply;this.broadcast=broadcast;
    for(const [key,input] of this.metaInputs)input.value=meta[key] ?? '';
    this.updateFiles();
    if(reply)this.showContext(replyText);else{this.context.hidden=true;this.context.replaceChildren();}
    const box=this.host.querySelector('input[type=checkbox]') as HTMLInputElement|null;if(box)box.checked=broadcast;
    this.text.dispatchEvent(new Event('input'));
  }
  // Object URLs of the chips outlive the DOM unless they are revoked.
  release():void { this.pending.release(); }
}
export const dropHint=():string=>say('여기에 놓아 파일 첨부','Drop files to attach');
