const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const {harness}=require('./conv-live-harness.cjs');
test('live dogfood reply is retired and finished frame registered exactly once',()=>{
 const h=harness({});
 const raw=fs.readFileSync(path.join(__dirname,'../../wswhiteboard/testdata/dogfood-reply.md'),'utf8');
 const escaped=raw.replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;');
 h.swapLive('<div class="conv clive"><div class="msg fromlead streaming" data-live-start="1"><div class="bub md">'+escaped+'</div></div></div>');
 let scans=0,syncs=0;
 h.sandbox.convoFramesSync=()=>syncs++;
 h.sandbox.convoFrameScan=n=>{ if(n.querySelector('.doc-frame')) scans++; };
 const finished='<div class="msg fromlead" data-entry="002"><div class="bub md"><div class="doc-frame" data-doc="reply:002:0:0" data-doc-key="reply:002:0:0" data-srcdoc="trusted"></div></div></div>';
 const [row]=h.merge(finished);
 h.swapLive('<div class="conv clive"></div>');
 assert.equal(h.convlive.querySelector('.streaming'),null);
 assert.ok(row.querySelector('.doc-frame'));
 assert.equal(scans,1); assert.equal(syncs,1);
 assert.equal(h.merge(finished).length,0);
 assert.equal(scans,1);
});

test('a full refresh upgrades a retained same-key literal reply to its finished server view',()=>{
 const h=harness({});
 const raw=fs.readFileSync(path.join(__dirname,'../../wswhiteboard/testdata/dogfood-reply.md'),'utf8');
 const escaped=raw.replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;');
 const [old]=h.merge('<div class="msg fromlead" data-entry="002"><div class="bub md">'+escaped+'</div></div>');
 const finished='<div class="msg fromlead" data-entry="002"><div class="bub md"><div class="doc-frame" data-doc="reply:002:0:0" data-doc-key="reply:002:0:0" data-srcdoc="trusted"></div></div></div>';
 const added=h.merge(finished);
 assert.equal(added.length,1,'same-key literal bubble must accept its compiled frame');
 assert.notEqual(added[0],old);
 assert.ok(added[0].querySelector('.doc-frame'));
 assert.equal(h.merge(finished).length,0,'hydrated frames retain their DOM on repeated full events');
});
