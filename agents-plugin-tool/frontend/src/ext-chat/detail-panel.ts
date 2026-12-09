import { button, el, tr } from './api.ts';

// The drawer owns Escape dispatch; detached panels carry no document listeners.
export function detailPanel(parent:HTMLElement,title:string,onClose:()=>void=()=>{},host=el('aside','ec-detail')):{host:HTMLElement;body:HTMLElement;close:()=>void} {
  host.classList.add('ec-detail');host.setAttribute('aria-label',title);
  const previous=document.activeElement;
  const close=():void=>{host.remove();onClose();if(previous instanceof HTMLElement && previous.isConnected)previous.focus();};
  const scrim=button(tr("js.extchat.close"),close,'ec-detail-scrim'),sheet=el('section','ec-detail-sheet');
  const header=el('header','ec-detail-header'),dismiss=button(tr("js.extchat.close"),close,'ec-detail-close'),body=el('div','ec-detail-body');
  scrim.tabIndex=-1;header.append(el('strong','',title),dismiss);sheet.append(header,body);host.replaceChildren(scrim,sheet);parent.append(host);
  dismiss.focus({preventScroll:true});return {host,body,close};
}
