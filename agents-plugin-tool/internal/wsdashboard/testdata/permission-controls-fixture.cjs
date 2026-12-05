// Run locally: node agents-plugin-tool/internal/wsdashboard/testdata/permission-controls.test.cjs
// Common permission level controls (dashboard-leads.js): the creation
// popover and the session menu against the production source, on a small
// DOM that keeps parent links, so the native mode row's moves and the
// warning dialog are observable. Checks: absent support sends no level
// (never a silent fallback), the three levels and their native mapping,
// "full" needs the warning's box and only its grant carries
// permission_full_ack (cancel leaves the selection and sends nothing), a
// stream drop (a replaced daemon) makes support unknown until a fresh
// read, a refused selection route is never retried on the legacy route,
// and the session menu's state/selection consumer.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const source = readAssetSource('wsdashboard', 'dashboard.js');
// The choices and permission helpers live in dashboard-lead-permissions.js ahead of the
// session menu; the creation popover maker is dashboard-new-session.js.
const leadsHead = [["dashboard-lead-permissions.js", "dashboard-lead-hero.js",
  "dashboard-harness-popover.js", "dashboard-harness-switch.js"]
  .map(name => { const src = readAssetSource("wsdashboard", name);
    return name === "dashboard-lead-permissions.js" ? src.slice(src.indexOf("  var LEAD_MODES")) : src; }).join("\n")];
const modalMaker = readAssetSource('wsdashboard', 'dashboard-new-session.js').match(/  var LEAD_DANGER_MODE = [\s\S]*?\n  function rpLeadMake\(\) \{[\s\S]*?\n  \}\n/);
const region = leadsHead && modalMaker && [leadsHead[0] + modalMaker[0]];
assert(region,'production lead choices, permission helpers and creation popover exist');
const sessMaker = source.match(/\n  var leadActions = new Set\(\);\n  function rpSessMake\(inRow\) \{[\s\S]*?\n  \}\n/);
assert(sessMaker, 'production session menu maker exists');
const gone = source.match(/\n  function leadGone\(st\) \{.*\}\n/);
const connected = source.match(/\n  function connected\(on\) \{[\s\S]*?\n  \}\n/);
assert(gone && connected, 'leadGone and the stream connected hook exist');
const supHarness = source.match(/\n  function supHarness\(name\) \{[\s\S]*?\n  \}\n/)[0];
const tierPicker = readAssetSource('wsdashboard', 'dashboard-tier-picker.js');
const rail = readAssetSource('wsdashboard', 'rail.js');

class Node {
  constructor(tag, cls, text) {
    this.tag = tag; this.cls = cls || ''; this.children = []; this.parentNode = null;
    this.attrs = {}; this.listeners = {}; this.style = {}; this.hidden = false; this.disabled = false; this.value = ''; this.text = '';
    if (text != null) this.text = String(text);
    const self = this;
    this.classList = {
      toggle(k, on) { const s = new Set(self.cls.split(' ').filter(Boolean)); if (on === undefined ? !s.has(k) : on) s.add(k); else s.delete(k); self.cls = [...s].join(' '); },
      contains(k) { return self.cls.split(' ').includes(k); },
      add(k) { this.toggle(k, true); },
      remove(k) { this.toggle(k, false); }
    };
  }
  appendChild(c) { if (c.parentNode) c.parentNode.removeChild(c); c.parentNode = this; this.children.push(c); return c; }
  insertBefore(c, ref) {
    if (c.parentNode) c.parentNode.removeChild(c);
    const i = ref ? this.children.indexOf(ref) : -1;
    c.parentNode = this;
    if (i < 0) this.children.push(c); else this.children.splice(i, 0, c);
    return c;
  }
  removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) this.children.splice(i, 1); c.parentNode = null; return c; }
  remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  get firstChild() { return this.children[0] || null; }
  get lastChild() { return this.children[this.children.length - 1] || null; }
  replaceChild(c, old) { this.insertBefore(c, old); this.removeChild(old); return old; }
  get textContent() { return this.text + this.children.map(c => c.textContent).join(''); }
  set textContent(v) { this.children.forEach(c => { c.parentNode = null; }); this.children = []; this.text = String(v); }
  setAttribute(k, v) { this.attrs[k] = String(v); if (k === 'class') this.cls = String(v); }
  getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
  removeAttribute(k) { delete this.attrs[k]; }
  toggleAttribute(k, on) { if (on) this.attrs[k] = ''; else delete this.attrs[k]; }
  addEventListener(k, f) { (this.listeners[k] = this.listeners[k] || []).push(f); }
  fire(k, e) { (this.listeners[k] || []).forEach(f => f(Object.assign({ target: this, preventDefault() {} }, e))); }
  click() { this.fire('click'); }
  focus() { Node.focused = this; }
  showModal() { this.open = true; }
  close() { this.open = false; }
  matches(sel) {
    const a = /^\[([a-z-]+)\]$/.exec(sel);
    if (a) return this.getAttribute(a[1]) !== null;
    return this.cls.split(' ').includes(sel.replace(/^\./, ''));
  }
  closest(sel) { for (let n = this; n; n = n.parentNode) if (n.matches(sel)) return n; return null; }
  all(pred) { return [...(pred(this) ? [this] : []), ...this.children.flatMap(c => c.all(pred))]; }
  find(pred) { return this.all(pred)[0]; }
}
const shown = n => { for (; n; n = n.parentNode) if (n.hidden) return false; return true; };
const byCls = (root, cls) => root.find(n => n.cls.split(' ').includes(cls));
const plain = v => JSON.parse(JSON.stringify(v));
// selectOf is the option row's select labelled key, wherever the row is.
const selectOf = (root, key) => root.find(n => n.tag === 'select' && n.parentNode.children[0].textContent === key);

const LEVELS = ['read-only', 'workdir-write', 'full'];
const MODES = ['auto', 'default', 'acceptEdits', 'plan', 'dontAsk', 'bypassPermissions'];
function choices(levels = LEVELS, piLevels = LEVELS, claude = {}) {
  return { harnesses: [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: MODES, ...(levels ? { permission_levels: levels } : {}), ...claude },
    { harness: 'pi', lead: true, available: true, models: [{ id: 'pi-model' }], efforts: ['off'], permission_modes: [], ...(piLevels ? { permission_levels: piLevels } : {}) },
    { harness: 'codex', lead: true, available: true, models: [{ id: 'codex-model' }], efforts: ['high'], permission_modes: ['read-only', 'workspace-write', 'danger-full-access'], ...(levels ? { permission_levels: levels } : {}) }
  ] };
}

module.exports = { source, leadsHead, modalMaker, region, sessMaker, gone, connected, supHarness, tierPicker, rail, Node, shown, byCls, plain, selectOf, LEVELS, MODES, choices };
