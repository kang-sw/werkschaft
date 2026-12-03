const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const USAGE_SOURCE = readAssetSource('wsdashboard', 'usage.js');

function environment(now = Date.UTC(2026, 10, 15, 12, 0), locale = 'en') {
  class Element {
    constructor(tag) {
      this.tagName = tag;
      this.children = [];
      this.parentNode = null;
      this.style = { setProperty(k, v) { this[k] = v; } };
      this.attributes = {};
      this.events = {};
      this._text = '';
      this.className = '';
      this.hidden = false;
      this.scrollTop = 0;
      this.scrolledIntoView = null;
    }
    set textContent(value) { this._text = value; this.children.forEach(child => { child.parentNode = null; }); this.children = []; }
    get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
    appendChild(child) { if (child.parentNode) child.parentNode.removeChild(child); child.parentNode = this; this.children.push(child); return child; }
    get firstChild() { return this.children[0] || null; }
    removeAttribute(name) { delete this.attributes[name]; }
    removeChild(child) { const index = this.children.indexOf(child); if (index >= 0) this.children.splice(index, 1); child.parentNode = null; return child; }
    insertBefore(child, ref) {
      if (child === ref) return child;
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      const index = this.children.indexOf(ref);
      this.children.splice(index < 0 ? this.children.length : index, 0, child);
      return child;
    }
    setAttribute(key, value) { this.attributes[key] = String(value); if (key === 'class') this.className = String(value); }
    getAttribute(key) { return Object.prototype.hasOwnProperty.call(this.attributes, key) ? this.attributes[key] : null; }
    addEventListener(key, fn) {
      if (!this.events[key]) this.events[key] = [];
      this.events[key].push(fn);
    }
    emit(key, ev) {
      (this.events[key] || []).forEach(fn => fn(ev));
    }
    focus() { this.focused = true; }
    scrollIntoView(opts) { this.scrolledIntoView = opts || true; }
    querySelector(selector) {
      const cls = selector.startsWith('.') ? selector.slice(1) : null;
      for (const child of this.children) {
        if (cls ? (child.className || '').split(/\s+/).includes(cls) : child.tagName === selector) return child;
        const found = child.querySelector(selector);
        if (found) return found;
      }
      return null;
    }
  }
  const button = new Element('button'); button.className = 'usage-toggle';
  const alert = new Element('span'); alert.className = 'talert'; alert.textContent = 'Alert';
  const center = new Element('span'); center.className = 'tcen'; center.appendChild(button); center.appendChild(alert);
  const top = new Element('div'); top.className = 'top'; top.appendChild(center);
  const doc = {
    hidden: false,
    events: {},
    createElement: tag => new Element(tag),
    createElementNS: (_, tag) => new Element(tag),
    createTextNode: text => { const n = new Element('#text'); n._text = String(text); return n; },
    addEventListener(key, fn) { this.events[key] = fn; }
  };
  const calls = [], ticks = [], timers = [];
  let payload = { entries: [], warnPercent: 80, critPercent: 95 }, fail = false;
  const window = {
    setInterval(fn, ms) { ticks.push({ fn, ms }); },
    setTimeout(fn, ms) { timers.push({ fn, ms, live: true }); return timers.length; },
    clearTimeout(id) { if (timers[id - 1]) timers[id - 1].live = false; },
    fetch(url, options) {
      calls.push({ url, options });
      return fail ? Promise.reject(new Error('fake failure')) : Promise.resolve({ ok: true, json: () => Promise.resolve(payload) });
    }
  };
  window.wsI18n = { lang: locale, t: JSON.parse(fs.readFileSync(__dirname + '/../../wsi18n/tables/' + locale + '.json', 'utf8')) };
  window.wsT = function (key, ...args) {
    assert.ok(Object.hasOwn(window.wsI18n.t, key), key);
    return window.wsI18n.t[key].replace(/\{(\d+)\}/g, (match, i) => i < args.length ? String(args[i]) : match);
  };
  class Clock extends Date { static now() { return now; } }
  vm.runInNewContext(USAGE_SOURCE, { window, Date: Clock });
  return { window, top, doc, button, alert, center, calls, ticks, timers, now(value) { now = value; }, set(value) { payload = value; }, fail() { fail = true; } };
}

const flush = () => new Promise(resolve => setImmediate(resolve));
const groups = button => button.children.filter(c => c.className === 'usage-harness');
function nodes(root, tagOrClass) {
  return root.children.flatMap(child => [
    ...(tagOrClass.startsWith('.') ? (child.className || '').split(/\s+/).includes(tagOrClass.slice(1)) : child.tagName === tagOrClass) ? [child] : [],
    ...nodes(child, tagOrClass)
  ]);
}

module.exports = { environment, flush, groups, nodes, USAGE_SOURCE };
