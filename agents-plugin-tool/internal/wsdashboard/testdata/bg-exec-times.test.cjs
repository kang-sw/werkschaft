const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const src = readAssetSource('wsdashboard', 'dashboard-bg-exec-monitor.js');
function el(tag, cls, text) {
 return { className: cls, textContent: text, children: [], attrs: {}, classList: {toggle() {}},
 appendChild(e) { this.children.push(e); }, setAttribute(k,v) {this.attrs[k]=v;} };
}
const c = {bgEl: el, bgOwnerParts: () => ({depth:1,badge:'L1',full:'worker',crumb:''}),
 bgStateText: j => j.state, bgDotClass: () => 'is-ok', bgJobState: () => 'ok',
 relAgo: ms => `${Math.floor(ms/60000)}m ago`};
vm.createContext(c);
for (const [start,end] of [['bgFmtElapsed','bgFmtBytes'],['bgShortCwd','bgJobState'],['bgRenderRow','bgCopyText']]) {
 vm.runInContext(src.slice(src.indexOf('  function '+start),src.indexOf('  function '+end)),c);
}
test('row one contains relative activity and runtime or exit; row two spans width', () => {
 for (const state of ['running','exited']) {
 const row = el();
 c.bgRenderRow(row,{id:'a',state,started_at:1000,last_output_at:61000,ended_at:121000,exit_code:0,cwd:'/work/path'},181000);
 assert.equal(row.children[2].className,'bgp-sub');
 const meta = row.children[3];
 assert.equal(meta.className,'bgp-times');
 assert.equal(meta.children[0].textContent,state === 'running' ? '2m ago' : '1m ago');
 assert.equal(meta.children[1].textContent,state === 'running' ? '03:00' : '0');
 }
 const row = el();
 c.bgRenderRow(row,{id:'b',state:'running',started_at:61000},181000);
 assert.equal(row.children[3].children[0].textContent,'2m ago');
 const css = readAssetSource('wsdashboard','dashboard-bg-exec-monitor.css');
 assert.match(css,/\.bgp-times\s*\{[^}]*grid-row: 1/s);
 assert.match(css,/\.bgp-sub\s*\{[^}]*grid-column: 2 \/ -1;[^}]*grid-row: 2/s);
});
