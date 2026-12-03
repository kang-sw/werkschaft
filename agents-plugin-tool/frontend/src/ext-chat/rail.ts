import { button, el, icon, tr } from './api.ts';
import { tabs } from './capabilities.ts';
import type { Tab } from './capabilities.ts';
export const tabLabels: Record<Tab,string> = {chat:"js.extchat.chat",contacts:"js.extchat.contacts",org:"js.extchat.org",mail:"js.extchat.mail",search:"js.extchat.search"};
const icons: Record<Tab,string> = {chat:'messages-square',contacts:'users',org:'network',mail:'mail',search:'search'};
export function rail(caps: ReadonlySet<string>, current: Tab, pick: (tab:Tab)=>void): HTMLElement {
  const n = el('nav','ec-rail'); n.setAttribute('aria-label',tr("js.extchat.navigation"));
  for (const tab of tabs(caps)) { const b = button('',()=>pick(tab),'ec-nav' + (current === tab ? ' active' : '')); b.dataset.tab = tab; b.setAttribute('aria-pressed',String(current === tab)); b.append(icon(icons[tab]),el('span','',tr(tabLabels[tab]))); n.append(b); } return n;
}
