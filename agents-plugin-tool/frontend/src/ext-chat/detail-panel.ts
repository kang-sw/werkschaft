import { button, el, tr } from './api.ts';

// A detail panel is covering exactly while a host marked here is a live
// descendant of the drawer. There is no global registry: temporarily
// detached hosts (room switch hides a cached thread) simply are not
// descendants, restored hosts count again as soon as they are re-appended,
// and permanently removed hosts leave no strong reference behind.
export function coveringDetailOpen(drawer: HTMLElement): boolean {
  const walk = (node: HTMLElement): boolean => {
    if (node.dataset?.ecDetailPanel === '1') return true;
    for (const child of Array.from(node.children)) if (walk(child as HTMLElement)) return true;
    return false;
  };
  for (const child of Array.from(drawer.children)) if (walk(child as HTMLElement)) return true;
  return false;
}

// Elements lose their scroll offset when they leave the document. A view saves
// it before its host is detached and puts it back once the host is attached.
export class ScrollMemory {
  saved:{host:HTMLElement;top:number}[]=[];
  capture(hosts:readonly HTMLElement[]):void { this.saved=hosts.filter(h=>h.isConnected).map(host=>({host,top:host.scrollTop})); }
  restore():void { for(const {host,top} of this.saved)host.scrollTop=top;this.saved=[]; }
}

// The drawer owns Escape dispatch; detached panels carry no document listeners.
export function detailPanel(parent:HTMLElement,title:string,onClose:()=>void=()=>{},host=el('aside','ec-detail')):{host:HTMLElement;body:HTMLElement;heading:HTMLElement;close:()=>void} {
  host.classList.add('ec-detail');host.setAttribute('aria-label',title);host.dataset.ecDetailPanel='1';
  const previous=document.activeElement;
  let closed=false;
  const close=():void=>{
    if(closed)return;closed=true;
    const parentElement=host.parentElement;
    host.remove();
    if(parentElement)parentElement.dispatchEvent(new CustomEvent('ec-detail-closed',{bubbles:true}));
    onClose();
    if(previous instanceof HTMLElement && previous.isConnected)previous.focus();
  };
  const scrim=button(tr("js.extchat.close"),close,'ec-detail-scrim'),sheet=el('section','ec-detail-sheet');
  const header=el('header','ec-detail-header'),dismiss=button('×',close,'ec-detail-close'),body=el('div','ec-detail-body'),heading=el('div','ec-detail-heading');
  dismiss.title=tr("js.extchat.close");dismiss.setAttribute('aria-label',dismiss.title);
  scrim.tabIndex=-1;heading.append(el('strong','',title));header.append(heading,dismiss);sheet.append(header,body);host.replaceChildren(scrim,sheet);parent.append(host);
  dismiss.focus({preventScroll:true});return {host,body,heading,close};
}
