const { readAssetSource } = require('./testdata/asset-source.cjs');
const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
function makeEnv(opts = {}) {
  class Element {
    constructor(tag, cls = '', text = '') {
      this.tag = tag; this.cls = cls || ''; this.children = []; this.attrs = {}; this.events = {};
      this.style = {}; this.hidden = false; this.disabled = false; this._value = ''; this.parentNode = null;
      this.text = text == null ? '' : String(text);
      const classes = new Set((this.cls).split(' ').filter(Boolean));
      const self = this;
      this.classList = {
        toggle(k, on) { if (on === undefined ? !classes.has(k) : on) classes.add(k); else classes.delete(k); self.cls = [...classes].join(' '); },
        add(k) { this.toggle(k, true); },
        remove(k) { this.toggle(k, false); },
        contains(k) { return classes.has(k); }
      };
    }
    appendChild(c) { c.parentNode = this; this.children.push(c); return c; }
    insertBefore(c) { c.parentNode = this; if (!this.children.includes(c)) this.children.push(c); return c; }
    set textContent(v) { this.children = []; this.text = v == null ? '' : String(v); }
    get textContent() { return this.text || ''; }
    set value(v) { this._value = v; }
    get value() { return this._value || (this.tag === 'select' && this.children[0] ? this.children[0].value : ''); }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : ''; }
    removeAttribute(k) { delete this.attrs[k]; }
    toggleAttribute(k, on) { if (on) this.attrs[k] = ''; else delete this.attrs[k]; }
    addEventListener(k, f) { this.events[k] = f; }
    focus() {}
    blur() { if (this.events.blur) this.events.blur({}); }
    showModal() { this.open = true; }
    close() { this.open = false; }
  }
  const dialogs = [], sessionWrites = [], docEvents = [];
  class CustomEventPolyfill {
    constructor(type, init = {}) {
      this.type = type;
      this.detail = init.detail;
    }
  }
  const c = {
    window: {},
    CustomEvent: CustomEventPolyfill,
    mode: 'index', root: { hasAttribute: () => false }, supChoices: opts.supChoices ?? null,
    localStorage: opts.localStorage || { getItem: () => null, setItem() {} },
    sessionStorage: { setItem(k, v) { sessionWrites.push([k, v]); } },
    doc: {
      body: { appendChild(e) { e.parentNode = this; dialogs.push(e); return e; } },
      dispatchEvent(ev) { docEvents.push(ev); return true; }
    },
    supHarness(k) { return c.supChoices && c.supChoices.harnesses.find(h => h.harness === k); },
    tkFetch: opts.tkFetch || (() => {}),
    wsT: opts.wsT || ((k, ...a) => a.length ? [k, ...a].join('|') : k),
    mk: (tag, cls, text) => new Element(tag, cls, text),
    rpPop: () => new Element('div', 'rpop'),
    rpBtn: (cls, text) => new Element('button', cls, text),
    rpId: () => 'id',
    gIcon: () => new Element('icon'),
    rpLive: () => true, railPopPlace() {}, railPopClose() {}, railOpen() {}, saveDraft() {}, notifAsk() {}, go() {}, toast() {},
    WsRail: { leadBody: (root, v) => v },
    railPost: opts.railPost || (() => {})
  };
  vm.createContext(c);
  const source = fs.readFileSync(__dirname + '/assets/dashboard-lead-permissions.js', 'utf8');
  const modal = fs.readFileSync(__dirname + '/assets/dashboard-new-session.js', 'utf8');
  vm.runInContext(fs.readFileSync(__dirname + '/assets/dashboard-tier-picker.js', 'utf8') + source + modal, c);
  const p = c.rpLeadMake(), btn = new Element('button');
  const all = (el, pred) => [ ...(pred(el) ? [el] : []), ...el.children.flatMap(x => all(x, pred)) ];
  const find = (el, pred) => all(el, pred)[0];
  const texts = (el) => [el.text || '', ...el.children.flatMap(texts)].join(' ');
  const tierInput = find(p.el, e => e.attrs['data-tier-picker']);
  const tierBox = tierInput.parentNode.parentNode;
  const tierList = tierBox.children[1];
  const modelInput = find(p.el, e => e.attrs['data-model-input']);
  const modelList = modelInput.parentNode.parentNode.children[1];
  const modelTag = find(p.el, e => e.cls.includes('ns-tag'));
  const effortKnob = find(p.el, e => e.attrs['data-effort-knob']);
  const effortReset = find(p.el, e => e.cls.includes('ns-rst'));
  const start = find(p.el, e => e.cls.includes('ns-cta') && e.tag === 'button');
  const closeBtn = find(p.el, e => e.cls.includes('ns-x'));
  const nativeCap = find(p.el, e => e.cls.includes('ns-native-cap'));
  const seg = find(p.el, e => e.attrs['aria-label'] === 'js.sup.harness');
  function pickTier(val) {
    const li = tierList.children.find(x => x.attrs['data-val'] === val);
    assert(li, 'tier option exists: ' + val);
    li.events.mousedown({ preventDefault() {} });
  }
  function typeModel(val) {
    modelInput.value = val;
    modelInput.events.input();
  }
  function pickModel(val) {
    const li = modelList.children.find(x => x.attrs['data-val'] === val);
    assert(li, 'model option exists: ' + val);
    li.events.mousedown({ preventDefault() {} });
  }
  function modelOptions() {
    return modelList.children.filter(li => !li.cls.includes('none')).map(li => li.attrs['data-val']);
  }
  function effortDots() {
    return effortKnob.children[0].children.filter(d => d.cls.includes('kdot')).map(d => d.attrs['data-effort']);
  }
  function pickEffort(val) {
    if (!val) { effortKnob.events.keydown({ key: 'Backspace', preventDefault() {} }); return; }
    const dots = effortDots();
    const idx = dots.indexOf(val);
    assert(idx >= 0, 'effort dot exists: ' + val);
    effortKnob.events.keydown({ key: 'Home', preventDefault() {} });
    for (let i = 0; i < idx; i++) effortKnob.events.keydown({ key: 'ArrowRight', preventDefault() {} });
  }
  function pickMode(m) {
    const b = nativeCap.children.find(x => x.attrs['data-mode'] === m);
    assert(b, 'native mode capsule exists: ' + m);
    b.events.click();
  }
  function checkedMode() {
    const b = nativeCap.children.find(x => x.attrs['aria-checked'] === 'true');
    return b ? b.attrs['data-mode'] : '';
  }
  function pickHarness(h) {
    const b = find(seg, e => e.attrs['data-harness'] === h);
    assert(b, 'harness button exists: ' + h);
    seg.events.click({ target: { closest: () => b } });
    return b;
  }
  return {
    c, p, btn, dialogs, sessionWrites, docEvents, all, find, texts,
    tierInput, tierBox, tierList, pickTier,
    modelInput, modelList, modelTag, typeModel, pickModel, modelOptions,
    effortKnob, effortReset, effortDots, pickEffort,
    nativeCap, pickMode, checkedMode,
    seg, pickHarness, start, closeBtn
  };
}

module.exports = { makeEnv };
