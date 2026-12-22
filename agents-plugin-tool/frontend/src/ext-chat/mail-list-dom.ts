import { button, el, icon } from './api.ts';

// Writes happen only on a real change, so a refresh leaves focus, hover and
// assistive technology alone.
export const show = (node: HTMLElement, visible: boolean): void => { if (node.hidden === visible) node.hidden = !visible; };
export const setText = (node: HTMLElement, text: string): void => { if (node.textContent !== text) node.textContent = text; };
export const setTitle = (node: HTMLElement, text: string): void => { if (node.title !== text) node.title = text; };
export const setAttr = (node: HTMLElement, name: string, value: string): void => { if (node.getAttribute(name) !== value) node.setAttribute(name, value); };
export const setData = (node: HTMLElement, name: string, value: string): void => { if (node.dataset[name] !== value) node.dataset[name] = value; };
export const flag = (node: HTMLElement, name: string, on: boolean): void => { node.classList.toggle(name, on); };
export const setIcon = (node: HTMLElement, name: string): void => { if (node.dataset.icon !== name) { node.dataset.icon = name; node.replaceChildren(...(name ? [icon(name)] : [])); } };
export const label = (node: HTMLElement, text: string): void => { setTitle(node, text); setAttr(node, 'aria-label', text); };

export function iconButton(name: string, text: string, action: () => void, className = ''): HTMLButtonElement {
  const n = button('', action, 'em-ibtn' + (className ? ' ' + className : '')); n.append(icon(name)); label(n, text); return n;
}
export function check(text: string, change: (on: boolean) => void, className = ''): HTMLInputElement {
  const n = el('input', className); n.type = 'checkbox'; n.setAttribute('aria-label', text); n.onchange = () => change(n.checked); return n;
}

/** A disclosure that closes on Escape and on a press outside. Nothing listens while it is closed. */
export class Menu {
  readonly host = el('details', 'em-menu'); readonly summary = el('summary', 'em-tb-btn'); readonly body = el('div', 'em-popover');
  private readonly outside = (event: Event): void => { if (!this.host.contains(event.target as Node)) this.close(); };
  constructor(text: string, className = '', opened: () => void = () => {}) {
    if (className) this.host.className += ' ' + className;
    this.summary.append(el('span', '', text), icon('chevron-down')); this.host.append(this.summary, this.body);
    this.host.addEventListener('toggle', () => { document.removeEventListener('pointerdown', this.outside, true); if (this.host.open) { document.addEventListener('pointerdown', this.outside, true); opened(); } });
    this.host.addEventListener('keydown', event => { if ((event as KeyboardEvent).key === 'Escape' && this.host.open) { event.preventDefault(); event.stopPropagation(); this.close(); this.summary.focus(); } });
  }
  item(text: string, action: () => void, className = ''): HTMLButtonElement { return button(text, () => { this.close(); action(); }, 'em-pop-item' + (className ? ' ' + className : '')); }
  close(): void { document.removeEventListener('pointerdown', this.outside, true); if (this.host.open) this.host.open = false; }
}
