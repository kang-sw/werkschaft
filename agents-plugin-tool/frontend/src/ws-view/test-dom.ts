/** Small deterministic DOM fixture for helper tests; no browser globals are installed. */
export interface TestEvent {
  target: TestElement | null;
  relatedTarget: TestElement | null;
  key: string;
  defaultPrevented: boolean;
  stopped: boolean;
  preventDefault(): void;
  stopPropagation(): void;
}
type Listener = (event: TestEvent) => void;

export class TestElement {
  nodeType = 1;
  tagName: string;
  attributes = new Map<string, string>();
  children: TestElement[] = [];
  parentNode: TestElement | null = null;
  style: Record<string, string> & { removeProperty(name: string): void } = Object.assign({} as Record<string, string>, { removeProperty: (name: string) => { delete this.style[name]; } });
  listeners = new Map<string, Set<Listener>>();
  hidden = false;
  clientWidth = 800;
  offsetHeight = 120;
  isConnected = true;
  rect = { left: 0, top: 0, right: 800, bottom: 600, width: 800, height: 600 };
  private text = "";
  ownerDocument: TestDocument;

  constructor(tag: string, doc: TestDocument, attrs: Record<string, string> = {}) {
    this.tagName = tag.toUpperCase();
    this.ownerDocument = doc;
    for (const [name, value] of Object.entries(attrs)) this.setAttribute(name, value);
  }
  get dom(): HTMLElement { return this as unknown as HTMLElement; }
  get id(): string { return this.getAttribute("id") || ""; }
  set id(value: string) { this.setAttribute("id", value); }
  get className(): string { return this.getAttribute("class") || ""; }
  set className(value: string) { this.setAttribute("class", value); }
  get classList(): { contains: (name: string) => boolean; add: (name: string) => void; remove: (name: string) => void } {
    return { contains: name => this.className.split(/\s+/).includes(name), add: name => { if (!this.className.split(/\s+/).includes(name)) this.className = (this.className + " " + name).trim(); }, remove: name => { this.className = this.className.split(/\s+/).filter(c => c !== name).join(" "); } };
  }
  get childNodes(): TestElement[] { return this.children; }
  get firstChild(): TestElement | null { return this.children[0] || null; }
  get firstElementChild(): TestElement | null { return this.firstChild; }
  get parentElement(): TestElement | null { return this.parentNode; }
  get nextSibling(): TestElement | null {
    const siblings = this.parentNode?.children;
    return siblings?.[(siblings.indexOf(this)) + 1] || null;
  }
  get nextElementSibling(): TestElement | null { return this.nextSibling; }
  get textContent(): string { return this.text + this.children.map(c => c.textContent).join(""); }
  set textContent(value: string) { this.clear(); this.text = value; }
  private clear(): void { for (const c of this.children) c.parentNode = null; this.children = []; this.text = ""; }
  set innerHTML(value: string) {
    this.clear();
    const stack: TestElement[] = [this];
    for (const part of value.matchAll(/<\/?([\w:-]+)([^>]*)>|([^<]+)/g)) {
      if (part[3]) { stack.at(-1)!.text += part[3]; continue; }
      if (part[0].startsWith("</")) { stack.pop(); continue; }
      const attrs: Record<string, string> = {};
      for (const attr of part[2]!.matchAll(/([\w:-]+)="([^"]*)"/g)) attrs[attr[1]!] = attr[2]!;
      const child = new TestElement(part[1]!, this.ownerDocument, attrs);
      stack.at(-1)!.appendChild(child);
      if (!part[0].endsWith("/>")) stack.push(child);
    }
  }
  setAttribute(name: string, value: string): void { this.attributes.set(name, String(value)); }
  getAttribute(name: string): string | null { return this.attributes.get(name) ?? null; }
  hasAttribute(name: string): boolean { return this.attributes.has(name); }
  removeAttribute(name: string): void { this.attributes.delete(name); }
  appendChild(child: TestElement): TestElement {
    if (child.tagName === "#FRAGMENT") {
      for (const c of [...child.children]) this.appendChild(c);
      return child;
    }
    if (child.parentNode) child.parentNode.removeChild(child);
    this.children.push(child);
    child.parentNode = this;
    return child;
  }
  removeChild(child: TestElement): TestElement {
    this.children.splice(this.children.indexOf(child), 1);
    child.parentNode = null;
    return child;
  }
  insertBefore(child: TestElement, next: TestElement | null): TestElement {
    if (!next) return this.appendChild(child);
    if (child.parentNode) child.parentNode.removeChild(child);
    this.children.splice(this.children.indexOf(next), 0, child);
    child.parentNode = this;
    return child;
  }
  matches(selector: string): boolean {
    return selector.split(",").some(raw => {
      const s = raw.trim();
      if (s === "*") return true;
      const tag = /^[\w:-]+/.exec(s)?.[0];
      if (tag && this.tagName.toLowerCase() !== tag.toLowerCase()) return false;
      for (const m of s.matchAll(/\.([\w-]+)/g)) if (!this.classList.contains(m[1]!)) return false;
      for (const m of s.matchAll(/\[([\w:-]+)(?:=["']?([^\]"']+)["']?)?\]/g)) {
        if (!this.hasAttribute(m[1]!)) return false;
        if (m[2] !== undefined && this.getAttribute(m[1]!) !== m[2]) return false;
      }
      return true;
    });
  }
  closest(selector: string): TestElement | null {
    for (let n: TestElement | null = this; n; n = n.parentNode) if (n.matches(selector)) return n;
    return null;
  }
  querySelectorAll(selector: string): TestElement[] {
    return this.children.flatMap(c => [...(c.matches(selector) ? [c] : []), ...c.querySelectorAll(selector)]);
  }
  querySelector(selector: string): TestElement | null { return this.querySelectorAll(selector)[0] || null; }
  contains(el: TestElement): boolean { return this === el || this.children.some(c => c.contains(el)); }
  cloneNode(deep: boolean): TestElement {
    const clone = new TestElement(this.tagName, this.ownerDocument, Object.fromEntries(this.attributes));
    clone.text = this.text;
    for (const [key, value] of Object.entries(this.style)) if (typeof value === "string") clone.style[key] = value;
    if (deep) for (const c of this.children) clone.appendChild(c.cloneNode(true));
    return clone;
  }
  getBoundingClientRect(): typeof this.rect { return this.rect; }
  addEventListener(type: string, listener: Listener): void {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type)!.add(listener);
  }
  removeEventListener(type: string, listener: Listener): void { this.listeners.get(type)?.delete(listener); }
  emit(type: string, init: Partial<TestEvent> = {}): TestEvent {
    const event: TestEvent = {
      target: this, relatedTarget: null, key: "", defaultPrevented: false, stopped: false,
      preventDefault() { this.defaultPrevented = true; },
      stopPropagation() { this.stopped = true; }, ...init
    };
    for (const listener of this.listeners.get(type) || []) listener(event);
    return event;
  }
}

export class TestDocument extends TestElement {
  body: TestElement;
  constructor() {
    super("#document", undefined as unknown as TestDocument);
    this.ownerDocument = this;
    this.body = new TestElement("body", this);
    this.appendChild(this.body);
  }
  get doc(): Document { return this as unknown as Document; }
  createElement(tag: string): TestElement { return new TestElement(tag, this); }
  createDocumentFragment(): TestElement { return this.createElement("#fragment"); }
}
