import assert from "node:assert/strict";
import test from "node:test";
import * as m from "./preview-region-capture.ts";
const r = {x:10,y:20,width:30,height:40};
const b = {x:0,y:0,width:100,height:100};
test("normalization, intersections and outward rounding",()=>{
 assert.deepEqual(m.rectFromPoints(40,60,10,20),r);
 assert.equal(m.intersectRect(r,{x:40,y:0,width:4,height:100}),null);
 assert.equal(m.intersectRect({...r,width:0}),null);
 assert.deepEqual(m.intersectRect({x:-10,y:-10,width:30,height:30},b),{x:0,y:0,width:20,height:20});
 assert.deepEqual(m.outwardInt({x:-0.2,y:1.2,width:2.4,height:3.1}),{x:-1,y:1,width:4,height:4});
});
test("all handles stop at the minimum and clamp to bounds",()=>{
 for(const h of ["n","s","e","w","ne","nw","se","sw"] as const){
  const q=m.adjustRect(r,h,h.includes("w")?100:-100,h.includes("n")?100:-100,b);
  assert.equal(q.width,h.includes("w")||h.includes("e")?4:30);
  assert.equal(q.height,h.includes("n")||h.includes("s")?4:40);
  const outer=m.adjustRect(r,h,h.includes("w")?-100:100,h.includes("n")?-100:100,b);
  assert.equal(outer.x,h.includes("w")?0:10);
  assert.equal(outer.y,h.includes("n")?0:20);
  assert.equal(outer.x+outer.width,h.includes("e")?100:40);
  assert.equal(outer.y+outer.height,h.includes("s")?100:60);
 }
 assert.deepEqual(m.adjustRect(r,"move",100,-100,b),{x:70,y:0,width:30,height:40});
});
test("image fits and intrinsic intersection round outward",()=>{
 const natural={width:200,height:100};
 const content=m.imageContentRect(b,natural,"contain");
 assert.deepEqual(content,{x:0,y:25,width:100,height:50});
 assert.deepEqual(m.intrinsicCrop({x:-10,y:20,width:30,height:20},content,natural),{x:0,y:0,width:40,height:30});
 assert.equal(m.intrinsicCrop({x:0,y:0,width:10,height:20},content,natural),null);
 assert.equal(m.intrinsicCrop({x:101,y:25,width:10,height:10},content,natural),null);
 assert.deepEqual(m.intrinsicCrop({x:0.2,y:25.2,width:1.1,height:1.1},content,natural),{x:0,y:0,width:3,height:3});
 assert.deepEqual(m.imageContentRect(b,natural,"cover"),{x:-50,y:0,width:200,height:100});
 assert.deepEqual(m.imageContentRect(b,natural,"none"),{x:-50,y:0,width:200,height:100});
 assert.deepEqual(m.imageContentRect(b,{width:20,height:10},"scale-down"),{x:40,y:45,width:20,height:10});
 assert.deepEqual(m.imageContentRect(b,natural,"fill"),b);
});
test("capture density and frame zoom conversion",()=>{
 for(const z of [0.5,1.25]){
  assert.deepEqual(m.toFrameRect({x:5,y:10,width:55,height:70},{x:10,y:20,width:100,height:100},z),{x:0,y:0,width:50/z,height:60/z});
  assert.deepEqual(m.captureScale({width:100*z,height:50*z},{width:200*z,height:100*z}),{sx:2,sy:2});
 }
 assert.deepEqual(m.captureScale({width:0,height:Infinity},{width:100,height:NaN}),{sx:1,sy:1});
 assert.deepEqual(m.toFrameRect(r,b,0),r);
});
test("untrusted lineage envelope and caps",()=>{
 for(const id of [undefined,0,-1,1.2,"1",Number.MAX_SAFE_INTEGER+1]) assert.equal(m.parseLineageResponse({wsPreviewLineage:{id}}),null);
 assert.equal(m.parseLineageResponse(null),null);
 assert.deepEqual(m.parseLineageResponse({wsPreviewLineage:{id:1,ok:false,target:"div"}}),{id:1,ok:false,lineage:null});
 assert.equal(m.sanitizeLineage({target:3}),null);
 assert.equal(m.sanitizeLineage({target:"\n\x00"}),null);
 const v=m.sanitizeLineage({target:"svg#icon.a.b.c",chain:[false,...Array.from({length:20},(_,i)=>String(i)+"x".repeat(200)),null],text:"a\n\x00\x7f b"+"x".repeat(300)})!;
 assert.equal(v.chain.length,m.LINEAGE_MAX_SEGMENTS);
 assert.ok(v.chain[0]!.startsWith("8"));
 assert.equal(v.chain[0]!.length,m.LINEAGE_SEGMENT_MAX);
 assert.equal(v.text.length,m.LINEAGE_TEXT_MAX);
 assert.ok(v.text.startsWith("a b"));
 assert.equal(v.target,"svg#icon.a.b.c");
 assert.equal(m.sanitizeLineage({target:"div\n\x00 hi"})!.target,"div hi");
 const classes=m.sanitizeLineage({target:"button#go.a.b.c.d.e",chain:["main.x.y.z.w","","\n"]})!;
 assert.equal(classes.target,"button#go.a.b.c");
 assert.deepEqual(classes.chain,["main.x.y.z"]);
 assert.equal(m.parseLineageResponse({wsPreviewLineage:{id:1,ok:true,target:"div"}})!.ok,true);
});
test("re-exports annotation engine and Step 2 UI controller symbols",()=>{
 assert.equal(typeof m.createAnnotationEngine,"function");
 assert.equal(typeof m.createAnnotationOverlay,"function");
 assert.equal(typeof m.compositeStrokesOnCanvas,"function");
 assert.equal(typeof m.compositeStrokesOnBlob,"function");
 assert.equal(m.ANNOTATION_COLORS.length,6);
 assert.deepEqual(m.ANNOTATION_WIDTHS,[2,4,8]);
 assert.equal(m.ANNOTATION_HISTORY_CAP,100);
});
