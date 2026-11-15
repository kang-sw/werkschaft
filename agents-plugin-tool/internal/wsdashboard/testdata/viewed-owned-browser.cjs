'use strict';
const assert = require('node:assert/strict');
const {execFileSync} = require('node:child_process');

// Track only this fixture's browser subtree, never another session's browser.
// Do not emit command lines: cached dependency paths are private test inputs.
const processes = () => execFileSync('ps',['-axo','pid=,ppid='],{encoding:'utf8'})
 .trim().split('\n').map(row=>{const [pid,ppid]=row.trim().split(/\s+/).map(Number);return {pid,ppid};});
exports.launchOwned = async (chromium, options) => {
 const server = await chromium.launchServer(options), rootPID=server.process().pid;
 let browser;
 async function close() {
  const before=processes(), ids=new Set([rootPID]);
  for(let i=0;i<8;i++)for(const p of before)if(ids.has(p.ppid))ids.add(p.pid);
  try { if(browser)await browser.close(); } finally { await server.close(); }
  const remaining=processes().filter(p=>ids.has(p.pid));
  console.log('OWNED_PROCESS_SCAN',JSON.stringify({rootPID,tracked:[...ids],remaining}));
  assert.deepEqual(remaining,[],'owned browser processes must exit');
 }
 try { browser=await chromium.connect(server.wsEndpoint()); }
 catch(error) { await close(); throw error; }
 return {browser,close};
};
