const test = require("node:test"), assert = require("node:assert/strict");
const fs = require("node:fs"), vm = require("node:vm"), path = require("node:path");
function harness(state) {
  const nodes = [], calls = [], writes = [], timers = new Map(), events = {};
  let mounted = true, shown = true;
  function el(tag, cls, text) {
    const n = {tag, className: cls, textContent: text, dataset: {}, children: [], value: "", listeners: {},
      append(...v) { this.children.push(...v); }, replaceChildren(...v) { this.children = v; },
      setAttribute() {}, addEventListener(k, fn) { this.listeners[k] = fn; },
      get isConnected() { return mounted; }, getClientRects() { return shown ? [1] : []; }};
    nodes.push(n); return n;
  }
  const win = {addEventListener(k, fn) { events[k] = fn; }, removeEventListener() {},
    localStorage: {setItem(k,v) { writes.push([k,v]); }}};
  const doc = {hidden: false, addEventListener(k, fn) { events[k] = fn; }, removeEventListener() {}};
  const values = {enabled: state.enabled, location_mode: "manual", city: "", coords: ""};
  const snap = {entries: Object.entries(values).map(([key,value]) => ({key: "dashboard.weather_"+key,value}))};
  const context = {window: win, document: doc, Intl, Date, setInterval(fn) { timers.set(1,fn); return 1; },
    clearInterval(id) { timers.delete(id); },
    fetch: async (url, options) => {
      calls.push([url,options]);
      return {ok: true, status: 200, json: async () => url.includes("/cities") ?
        {cities: [{label: "Seoul", lat: 37.566, lon: 126.978}]} : state};
    }};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname,"assets/dashboard-settings-weather.js"),"utf8"), context);
  const panel = win.WsSettingsAppearanceWeather.create({el, button(cls,text,fn) {
    const n = el("button",cls,text); n.click = fn; return n;
  }, tr: k=>k, getSnapshot: ()=>snap, getRows: ()=>({submitConfig: async (row,op,value,opts)=>{
    writes.push({key:row.key,value,opts}); row.value=value;
  }})});
  return {panel, nodes, calls, writes, timers, win, doc, events,
    find: cls=>nodes.find(n=>n.className===cls),
    mount(v) {mounted=v;}, show(v) {shown=v;}};
}
const settle = async ()=>{for(let i=0;i<8;i++) await new Promise(setImmediate);};
test("weather cache expiry never blocks manual refresh; city search is explicit and selections save global rounded coordinates", async ()=>{
  const h=harness({enabled:true, weather:"clear", source:"cache", nextRefreshAt:"2099-01-01T00:00:00Z",cooldownRemainingSec:0});
  await settle();
  assert.equal(h.find("weather-refresh").disabled,false);
  assert.equal(h.timers.size,0);
  assert.equal(h.calls.filter(([url])=>url.includes("/cities")).length,1);
  h.find("weather-query").value="Seoul";
  assert.equal(h.calls.filter(([url])=>url.includes("q=Seoul")).length,0);
  await h.find("weather-search").click();
  await h.find("weather-city").click();
  await settle();
  const coords=h.writes.find(w=>w.key==="dashboard.weather_coords");
  assert.equal(coords.value,"37.6,127.0");
  assert.equal(coords.opts.selection.scope,"global");
  assert.ok(h.writes.some(w=>Array.isArray(w)&&w[0]==="ws.weather.config.changed.v1"));
  await h.find("weather-refresh").click();
  assert.ok(h.calls.some(([url,opts])=>url.includes("/refresh?tz=")&&opts.method==="POST"));
  h.panel.destroy();
});
test("cooldown ticks only while mounted, visible and enabled; hiding and destroying release the timer",async()=>{
  const h=harness({enabled:true,weather:"rain",source:"provider",cooldownRemainingSec:900});
  await settle();
  assert.equal(h.timers.size,1);
  h.doc.hidden=true; h.events.visibilitychange();
  assert.equal(h.timers.size,0);
  h.doc.hidden=false; h.events.visibilitychange();
  assert.equal(h.timers.size,1);
  h.mount(false); h.events["ws-page-visibility"]();
  assert.equal(h.timers.size,0);
  h.mount(true); h.events["ws-page-visibility"]();
  assert.equal(h.timers.size,1);
  h.panel.destroy(); assert.equal(h.timers.size,0);
});

test("disabled weather permits curated city selection but never submits query search or refresh",async()=>{
  const h=harness({enabled:false,source:"disabled",cooldownRemainingSec:900});
  await settle();
  assert.equal(h.timers.size,0);
  assert.equal(h.find("weather-refresh").disabled,true);
  assert.equal(h.find("weather-search").disabled,true);
  h.find("weather-query").value="Seoul";
  await h.find("weather-search").click();
  assert.equal(h.calls.filter(([url])=>url.includes("q=Seoul")).length,0);
  await h.find("weather-city").click(); await settle();
  assert.ok(h.writes.some(w=>w.key==="dashboard.weather_coords"));
  assert.equal(h.timers.size,0);
  h.panel.destroy();
});
