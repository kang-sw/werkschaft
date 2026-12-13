//go:build browser

package wsdashboard

import (
	"os"
	"testing"
)

func TestCaptureClientCanonicalCodec(t *testing.T) {
	fixture, err := os.ReadFile("../wsinbox/testdata/capture-envelope.json")
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "canonical capture codec", mustAsset(t, "dashboard-bundles.js")+`
const assert = require('node:assert/strict');
const fixtures = `+string(fixture)+`;
for (const c of fixtures.valid) {
  assert.equal(captureEnvelope(c.capture), c.text, c.name + ' serialize');
  assert.deepEqual(parseCaptures(c.text), [{text:c.text,capture:c.capture,opaque:false}], c.name + ' parse');
}
for (const c of fixtures.malformed) {
  const parts = parseCaptures(c.text);
  assert.equal(parts.length, 1, c.name);
  assert.equal(parts[0].text, c.text, c.name);
  assert.equal(parts[0].capture, null, c.name);
}
for (const c of fixtures.documents) {
  assert.deepEqual(parseCaptures(c.text).map(p => ({text:p.text,capture:p.capture})),
    c.parts.map(p => ({text:p.text,capture:p.valid === null ? null : fixtures.valid[p.valid].capture})), c.name);
}
for (const c of fixtures.escape) {
  assert.equal(escapeCaptureText(c.raw), c.text, c.name + ' text');
  assert.equal(escapeCaptureAttr(c.raw), c.attr, c.name + ' attr');
}
for (const c of fixtures.legacy) assert.deepEqual(legacyLineageProjection(c.lineage), c.projection, c.name);
for (const c of fixtures.fits) {
  const before = JSON.stringify(c.input);
  assert.deepEqual(fitCaptureProjection(c.input), c.output, c.name);
  assert.equal(JSON.stringify(c.input), before, c.name + ' no mutation');
}
const valid = fixtures.legacy.find(c => c.projection).projection;
for (const p of [
  {...valid, ancestorsTruncated:true,context:[]}, {...valid,extra:1},
  {...valid,items:[{selector:'button',text:'bad\n'}]}, {...valid,center:'bad selector'},
  {...valid,items:[{selector:'button',text:'\ud800'}]},
  {...valid,context:Array(1)}, {...valid,items:[{selector:'button',text:'x',extra:1}]},
]) assert.equal(validCaptureProjection(p), null);
for (const c of fixtures.valid) {
  assert.equal(captureEnvelope({...c.capture,rect:{...c.capture.rect,width:0}}), '');
}
const block = fixtures.valid[0].text;
assert.equal(parseCaptures('<!--\n'+block+'\n-->')[0].capture,null);
assert.equal(parseCaptures('<?test\n'+block+'\n?>')[0].capture,null);
assert.equal(parseCaptures('<![CDATA[\n'+block+'\n]]>')[0].capture,null);
assert.equal(parseCaptures('<!unknown>\n'+block)[0].capture,null);
`)
}

func captureDeliveryCodecSource(t *testing.T) string {
	t.Helper()
	source := mustAsset(t, "dashboard.js")
	out := mustAsset(t, "dashboard-bundles.js")
	for _, name := range []string{"captureSingleLine", "captureSegment", "boundedCapture", "captureBlock",
		"returnedCaptureSlots", "returnedWindowCaptureSlots", "hasWindowCapture"} {
		out += composerFunc(t, source, name)
	}
	return out
}

func TestCaptureClientDeliveryAndReturn(t *testing.T) {
	fixture, err := os.ReadFile("../wsinbox/testdata/capture-envelope.json")
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "capture send and return", captureDeliveryCodecSource(t)+`
const assert = require('node:assert/strict');
const fixtures = `+string(fixture)+`;
const compiled = require('../../frontend/node_modules/esbuild').buildSync({
  entryPoints:['../../frontend/src/lib/capture-serialization.ts'],bundle:true,write:false,
  format:'cjs',platform:'node',logLevel:'silent'
}).outputFiles[0].text;
var window = {}, mod = {exports:{}};
new Function('module','exports','require',compiled)(mod,mod.exports,require);
window.WsCaptureSerialization = mod.exports;
const base = {card:'frame',path:'/p.html',rect:{x:1,y:2,width:3,height:4},image:null,
  raster:'browser-fallback',lineage:null,lineageState:'unavailable',note:'\r\n Why?\r\n'};
const read = c => {
  const wire = captureBlock(c);
  assert(wire.startsWith('<ws:capture'), wire);
  assert(!wire.includes('Preview capture:') && !wire.includes('Window capture v1'));
  const parts = parseCaptures(wire);
  assert.equal(parts.length,1);
  assert(parts[0].capture,wire);
  return parts[0].capture;
};
assert.equal(read(base).raster,'unavailable');
assert.equal(read(base).note,'Why?');
for (const state of ['empty','timeout']) {
  assert.equal(boundedCapture({...base,lineageState:state}).lineageState,state);
  assert.equal(read({...base,lineageState:state}).lineageState,state);
}
for (const raster of ['ok','older-shell','secondary-window','unavailable','capture-failed','image-removed']) {
  assert.equal(boundedCapture({...base,raster}).raster,raster);
  assert.equal(read({...base,raster,image:7}).raster,'attached');
}
assert.equal(boundedCapture({...base,raster:'future'}).raster,'capture-failed');
assert.equal(read({...base,lineageState:'ok'}).lineageState,'unavailable');
assert.equal(read({...base,lineageState:'future'}).lineageState,'unavailable');
const lineage = {chain:['html','body','main'],target:'button#save',text:'Save'};
const legacy = read({...base,lineage});
assert.equal(legacy.lineageState,'ok');
assert.deepEqual(legacy.dom,{method:'center',context:lineage.chain,ancestorsTruncated:false,
  center:null,items:[{selector:'button#save',text:'Save'}],itemsTruncated:false,budgetTruncated:false});
for (const f of fixtures.fits) {
  const c = read({...base,lineageState:'ok',projection:f.input});
  assert.equal(c.lineageState,'ok',f.name);
  const {v,...dom} = f.output;
  assert.deepEqual(c.dom,dom,f.name);
}
const malformed = {...fixtures.fits[0].input,ancestorsTruncated:true,context:[]};
assert.equal(boundedCapture({...base,projection:malformed}).projection,undefined);
assert.equal(read({...base,projection:malformed,lineageState:'ok'}).dom,null);
const context = {v:1,source:'main',hits:[],nodes:[],partial:false,truncated:false};
const win = {card:'window',rect:base.rect,image:null,raster:'image-removed',
  lineage:null,lineageState:'none',note:'window',context};
assert.equal(read(win).dom,null);
assert.equal(read(win).lineageState,'unavailable');
assert.equal(read(win).raster,'image-removed');
const windowNote = '  window note\n[Image #9] <ucmd>\n';
assert.equal(read({...win,note:windowNote}).note,windowNote,'window notes retain whitespace through envelope round trips');
assert.equal(read({...win,image:9,raster:'ok'}).raster,'attached');
assert.equal(read({...win,lineageState:'timeout'}).lineageState,'timeout');
const windowProjection = {v:1,...fixtures.valid[2].capture.dom};
const projectedWindow = {...win,context:undefined,projection:windowProjection,lineageState:'ok'};
assert.deepEqual(read(projectedWindow).dom,fixtures.valid[2].capture.dom);
assert.equal(read({...win,lineageState:'ok'}).lineageState,'unavailable');
assert.equal(captureBlock({...projectedWindow,projection:malformed}), '');
const all = fixtures.valid.map(c => c.text).join('\n\n');
const res = {text:all,images:['a','b','c','d'],nums:[2,12,999999,7]};
const slots = returnedCaptureSlots(res);
assert.equal(slots.length,fixtures.valid.length);
slots.forEach((row,i) => {
  const c = fixtures.valid[i].capture;
  assert.equal(res.text.slice(row.start,row.end),fixtures.valid[i].text);
  assert.equal(row.capture.card,c.card);
  assert.equal(row.capture.raster,c.raster==='attached'?'ok':c.raster);
  assert.equal(row.capture.image,c.image);
  assert.equal(row.capture.lineage,null);
  assert.equal(row.capture.lineageState,c.lineageState===null?'none':c.lineageState);
  assert.equal(row.capture.context,undefined);
  assert.equal(row.capture.note,c.note);
  assert.deepEqual(row.capture.rect,c.rect);
  assert.equal(row.capture.path,c.path);
  if (c.dom) assert.deepEqual(row.capture.projection,{v:1,...c.dom});
  else assert.equal(row.capture.projection,undefined);
  assert.deepEqual(row.imageSlots,c.image===null?[]:[res.nums.indexOf(c.image)]);
});
assert(returnedWindowCaptureSlots(res).every(r=>r.capture.card==='window'));
assert.equal(returnedWindowCaptureSlots(res).length,2);
assert(hasWindowCapture({text:all}));
assert(!hasWindowCapture({text:fixtures.valid[0].text}));
assert(!hasWindowCapture({text:'Preview capture: /old.html'}));
const attached = fixtures.valid[0].text;
for (const invalid of [
  {images:[],nums:[]},{images:['a','b'],nums:[2,2]},{images:[''],nums:[2]},
  {images:['a'],nums:[0]},{images:['a'],nums:[2,3]},{images:['a'],nums:'bad'},
  {images:['a'],nums:[1000000]},{images:Array(9).fill('a'),nums:Array(9).fill(2)},
]) assert.deepEqual(returnedCaptureSlots({text:attached,...invalid}),[]);
assert.deepEqual(returnedCaptureSlots({text:attached,images:['unused','image']} )[0].imageSlots,[1]);
const oldWire = window.WsCaptureSerialization.windowCaptureBlock({...win,image:3,raster:'ok'});
assert(oldWire.startsWith('Window capture v1'));
const old = {text:oldWire,images:['old.png'],nums:[3]};
assert.equal(returnedCaptureSlots(old)[0].capture.card,'window');
assert.deepEqual(returnedCaptureSlots(old)[0].imageSlots,[0]);
assert(hasWindowCapture(old));
const saved = window.WsCaptureSerialization;
delete window.WsCaptureSerialization;
assert(hasWindowCapture({text:all}),'classic classifier before module import');
assert.equal(returnedWindowCaptureSlots(res).length,2);
window.WsCaptureSerialization = saved;
const outer = '<ws:capture broken>\n'+oldWire+'\n</ws:capture>';
assert.deepEqual(returnedCaptureSlots({...old,text:outer}),[]);
for (const raw of [oldWire,fixtures.valid[2].text]) {
  const opaque = '<wb:selection broken>\n'+raw+'\n</wb:selection>';
  assert(!hasWindowCapture({text:opaque}), 'selection group owns window-like contents');
  assert.deepEqual(returnedCaptureSlots({...old,text:opaque}),[]);
  const sibling = opaque+'\n'+fixtures.valid[2].text;
  assert.equal(returnedCaptureSlots({...old,text:sibling}).length,1);
  assert(hasWindowCapture({text:sibling}));
}
const frameOnly = {text:fixtures.valid[0].text,images:['frame.png'],nums:[2]};
assert.deepEqual(returnedWindowCaptureSlots(frameOnly),[]);
assert(!hasWindowCapture(frameOnly), 'frame images never enter protected window storage');
`)
}

func TestCaptureClientRestoreAllCards(t *testing.T) {
	src := mustAsset(t, "dashboard.js")
	runNode(t, "capture restore all cards", captureDeliveryCodecSource(t)+composerFunc(t, src, "restoreHeldNow")+`
const assert = require('node:assert/strict');
var window = {}, crypto = require('node:crypto'), rows = [];
var ctext={value:''}, imgSeq=8, imgs=[], bselections=[], bmentions=[], closeRequests=[], wpicks=[], wconsoles=[];
var chips={}, chipOrder=[], textRefs=[], textFiles=[], txtSeq=0, cmdSel=null, voiceInput=false;
var composerVoiceInput=false,voiceInputDismissed=false;
var MARKER='\\[Image #([1-9][0-9]{0,5})\\]';
function inlineRows(){return [];}
function inlineEditor(){return {snapshot:()=>[],restore:r=>{rows=r;}};}
function allNums(){return {};}
function markerNums(){return {};}
function marker(n){return "[Image #"+n+"]";}
function attachSrc(n){return n;}
function restoreTopics(){return [];}
function validMentions(){return [];}
function validCloseRequests(){return [];}
function validPicks(){return [];}
function validConsoles(){return [];}
function grow(){}
function shiftMentions(){}
function recomputeVoiceInput(){}
function renderChips(){}
function wsT(k){return k;}
const rect={x:1,y:2,width:3,height:4};
const captures=['frame','image','window'].map((card,i)=>({
  card,...(card==='window'?{}:{path:i===0?'C:\\work\\view.html':'/p.png'}),
  rect,image:i+1,raster:'attached',dom:null,note:'note '+card,lineageState:card==='image'?null:'timeout'
}));
const legacy='Preview capture: /old.html (frame) [Image #1]';
const text=captures.map(captureEnvelope).join('\n\n')+'\n'+legacy;
restoreHeldNow([{text,images:['a.png','b.png','c.png'],nums:[1,2,3]}]);
assert.equal(rows.length,3);
assert.deepEqual(rows.map(r=>r.payload.capture.card),['frame','image','window']);
assert.deepEqual(rows.map(r=>r.payload.capture.image),[9,10,11]);
assert.deepEqual(rows.map(r=>r.label),['view.html · 3×4','p.png · 3×4','js.camera.note.title']);
assert.deepEqual(rows.map(r=>r.payload.anchor),['[capture:C:\\work\\view.html]','[capture:/p.png]','[capture:window]']);
assert(rows.every(r=>ctext.value.slice(r.start,r.end)===r.payload.anchor));
assert(ctext.value.includes('Preview capture: /old.html'),'legacy preview text stays literal');
`)
}
