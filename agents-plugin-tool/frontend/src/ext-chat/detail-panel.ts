import { button, el, tr } from './api.ts';

// Live registry of detail-panel hosts created through detailPanel(). A panel
// counts as covering only while it is still attached (parentElement set and
// connected), so DOM removal without close() — room switches, view teardown —
// can never leave stale occlusion behind. The drawer listens for
// 'ec-detail-closed' (dispatched before removal) to settle the room pane.
const liveDetailHosts = new Set<HTMLElement>();
export function coveringDetailOpen(drawer: HTMLElement): boolean {
  let open = false;
  for (const host of liveDetailHosts) {
    if (!host.parentElement || !host.isConnected) { liveDetailHosts.delete(host); continue; }
    if (typeof drawer.contains === 'function' && !drawer.contains(host)) continue;
    open = true;
  }
  return open;
}

// The drawer owns Escape dispatch; detached panels carry no document listeners.
export function detailPanel(parent:HTMLElement,title:string,onClose:()=>void=()=>{},host=el('aside','ec-detail')):{host:HTMLElement;body:HTMLElement;close:()=>void} {
  host.classList.add('ec-detail');host.setAttribute('aria-label',title);
  const previous=document.activeElement;
  const close=():void=>{liveDetailHosts.delete(host);host.dispatchEvent(new CustomEvent('ec-detail-closed',{bubbles:true}));host.remove();onClose();if(previous instanceof HTMLElement && previous.isConnected)previous.focus();};
  const scrim=button(tr("js.extchat.close"),close,'ec-detail-scrim'),sheet=el('section','ec-detail-sheet');
  const header=el('header','ec-detail-header'),dismiss=button(tr("js.extchat.close"),close,'ec-detail-close'),body=el('div','ec-detail-body');
  scrim.tabIndex=-1;header.append(el('strong','',title),dismiss);sheet.append(header,body);host.replaceChildren(scrim,sheet);parent.append(host);liveDetailHosts.add(host);
  dismiss.focus({preventScroll:true});return {host,body,close};
}
