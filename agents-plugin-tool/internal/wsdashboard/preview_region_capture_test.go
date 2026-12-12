//go:build browser

package wsdashboard

import "testing"

// previewRegionCaptureSource loads the overlay's classification and lineage
// helpers with the real desktop-caps API and capture projection module.
func previewRegionCaptureSource(t *testing.T) string {
	t.Helper()
	src := mustAsset(t, "preview-region.js")
	out := "var window = {};\n" + mustAsset(t, "dashboard-desktop-caps.js") + `
const compiled = require('../../frontend/node_modules/esbuild').buildSync({
  entryPoints:['../../frontend/src/lib/capture-projection.ts'],bundle:true,write:false,
  format:'cjs',platform:'node',logLevel:'silent'
}).outputFiles[0].text;
const projectionModule = {exports:{}};
new Function('module','exports','require',compiled)(projectionModule,projectionModule.exports,require);
var regionLineageSeq = 0;
`
	for _, name := range []string{"regionWork", "regionInvalidate", "regionLineage", "regionLineageOutcome",
		"regionLineageView", "regionCaptureClassify"} {
		out += composerFunc(t, src, name)
	}
	return out
}

func TestPreviewRegionCaptureClassify(t *testing.T) {
	runNode(t, "preview capture classification", previewRegionCaptureSource(t)+`
const assert = require('node:assert/strict');
const caps = window.WsDesktopCaps;
const bridge = () => ({capture: async () => null});
const declare = features => ({shell:'electron',apiVersion:1,features});
// chain builds a child-first ancestor list; the last window is its own parent.
function chain(...wins) {
  wins.forEach((w, i) => { if (!('parent' in w)) w.parent = wins[i+1] || w; });
  return wins[0];
}
const classify = start => regionCaptureClassify(start, caps);
const cause = start => classify(start).cause;

// A valid host: capture.rect.v1 and a callable bridge, here or on an ancestor.
const host = {__wsDesktopCaps:declare(['capture.rect.v1']),wsDaemonNativeCapture:bridge()};
assert.deepEqual(classify(chain(host)), {host, cause:'ok'});
const outerHost = {__wsDesktopCaps:declare(['capture.rect.v1']),wsDaemonNativeCapture:bridge()};
assert.equal(classify(chain({}, outerHost)).host, outerHost);
// A valid host on the parent wins over a secondary child.
const parentHost = {__wsDesktopCaps:declare(['capture.rect.v1']),wsDaemonNativeCapture:bridge()};
assert.deepEqual(classify(chain({werkschaftSecondary:true}, parentHost)), {host:parentHost, cause:'ok'});
// A declared feature without a callable bridge is not a host.
assert.equal(cause(chain({__wsDesktopCaps:declare(['capture.rect.v1'])})), 'unavailable');

// Secondary outranks an older shell anywhere in the walk.
assert.equal(cause(chain({werkschaftSecondary:true})), 'secondary-window');
assert.equal(cause(chain({werkschaftSecondary:true,__wsDesktopCaps:declare(['capture.v1']),wsDaemonNativeCapture:bridge()})), 'secondary-window');
assert.equal(cause(chain({__wsDesktopCaps:declare(['capture.v1'])}, {werkschaftSecondary:true})), 'secondary-window');
assert.equal(cause(chain({werkschaftSecondary:'yes'})), 'unavailable', 'only a literal true marks a secondary window');

// An older shell: a declaration without capture.rect.v1, or a legacy capture.v1 bridge.
assert.equal(cause(chain({__wsDesktopCaps:declare(['capture.v1']),wsDaemonNativeCapture:bridge()})), 'older-shell');
assert.equal(cause(chain({__wsDesktopCaps:declare([])})), 'older-shell');
assert.equal(cause(chain({wsDaemonNativeCapture:bridge()})), 'older-shell');
assert.equal(cause(chain({}, {wsDaemonNativeCapture:bridge()})), 'older-shell');

// A plain browser, a malformed declaration, or a missing caps API.
assert.equal(cause(chain({})), 'unavailable');
assert.equal(cause(chain({__wsDesktopCaps:{shell:'',apiVersion:1,features:[]}})), 'unavailable');
assert.equal(regionCaptureClassify(chain({wsDaemonNativeCapture:bridge(),werkschaftSecondary:true}), null).cause, 'secondary-window');

// A cross-origin parent throws on access and ends the walk.
const crossOrigin = new Proxy({}, {get() { throw new Error('SecurityError'); }});
assert.equal(cause(chain({}, crossOrigin)), 'unavailable');
assert.equal(cause(chain({__wsDesktopCaps:declare(['capture.v1'])}, crossOrigin)), 'older-shell');
const beyond = {__wsDesktopCaps:declare(['capture.rect.v1']),wsDaemonNativeCapture:bridge()};
assert.equal(cause(chain({}, crossOrigin, beyond)), 'unavailable', 'no host past a cross-origin parent');
`)
}

func TestPreviewRegionCaptureLineageOutcome(t *testing.T) {
	runNode(t, "preview capture lineage outcome", previewRegionCaptureSource(t)+`
const assert = require('node:assert/strict');
const {projectCaptureContext, legacyLineageProjection, captureLineageState} = projectionModule.exports;
function session(deadline, frame) {
  const posted = [];
  return {resultSeq:0, closed:false, work:null, lineagePending:null, posted,
    item: frame === false ? null : {frame:{contentWindow:{postMessage(m) { if (frame === 'throw') throw new Error('detached'); posted.push(m); }}}},
    mod:{CAPTURE_DEADLINE_MS:deadline, previewFrame:() => true, projectCaptureContext, legacyLineageProjection, captureLineageState}};
}
function regionFrameItem(s) { return s.item; }
const context = (hits, partial) => ({v:1,source:'frame',partial,truncated:false,hits,
  nodes:[{id:1,parent:null,segment:'html',children:[2]},{id:2,parent:1,segment:'body',children:[3]},
    {id:3,parent:2,segment:'button#save',text:'Save',children:[]}]});
const view = res => regionLineageView(res.s, {...res.reply, lineageOutcome:regionLineageOutcome(res.reply)});
async function run(deadline, frame, answer) {
  const s = session(deadline, frame), job = regionWork(s);
  const pending = regionLineage(s, job, {x:0,y:0,width:10,height:10});
  if (answer) answer(s);
  const reply = await pending;
  job.stop();
  return {s, reply};
}
(async () => {
  // The deadline elapses with the job still current: timeout.
  let r = await run(20, true);
  assert.equal(r.reply.outcome, 'timeout');
  assert.equal(r.s.posted.length, 1);
  assert.equal(r.s.lineagePending, null, 'the pending request is released');
  assert.deepEqual(view(r), {projection:null, lineageState:'timeout'});

  // A frame that cannot be asked, or a failed post: unavailable.
  r = await run(1000, false);
  assert.deepEqual(r.reply, {outcome:'unavailable', lineage:null, context:null});
  assert.equal(view(r).lineageState, 'unavailable');
  r = await run(1000, 'throw');
  assert.equal(r.reply.outcome, 'unavailable');
  // An invalidation (selection change, camera exit) is not a timeout.
  r = await run(1000, true, s => regionInvalidate(s));
  assert.equal(r.reply.outcome, 'unavailable');

  // A complete answer without hits: empty.
  r = await run(1000, true, s => s.lineagePending.finish({outcome:'answered', lineage:null, context:context([], false)}));
  assert.deepEqual(regionLineageOutcome(r.reply), {timedOut:false, answered:true, hits:0});
  assert.deepEqual(view(r), {projection:null, lineageState:'empty'});
  // A partial context without hits cannot prove an answer.
  r = await run(1000, true, s => s.lineagePending.finish({outcome:'answered', lineage:null, context:context([], true)}));
  assert.equal(view(r).lineageState, 'unavailable');

  // A hit projects the context; Apply stores this projection and "ok".
  r = await run(1000, true, s => s.lineagePending.finish({outcome:'answered', lineage:null, context:context([3], false)}));
  let v = view(r);
  assert.equal(v.lineageState, 'ok');
  assert.deepEqual(v.projection, {v:1,method:'intersect',context:['html','body'],ancestorsTruncated:false,center:null,
    items:[{selector:'button#save',text:'Save'}],itemsTruncated:false,budgetTruncated:false});
  // Without a context, the legacy single lineage still backs "ok".
  v = regionLineageView(r.s, {context:null, lineage:{chain:['html','body'],target:'h1',text:'Title'}, lineageOutcome:{}});
  assert.equal(v.lineageState, 'ok');
  assert.deepEqual(v.projection.items, [{selector:'h1',text:'Title'}]);
  assert.equal(v.projection.method, 'center');
})().catch(e => { console.log(e.stack || String(e)); process.exitCode = 1; });
`)
}
