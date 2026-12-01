import fs from 'node:fs';
import path from 'node:path';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
const root=path.dirname(fileURLToPath(import.meta.url));
const files=fs.readdirSync(root),allowed=new Set(['.html','.htm','.css','.js','.mjs','.json','.svg','.md','.txt']);
let bytes=0;for(const name of files){const stat=fs.lstatSync(path.join(root,name));assert(stat.isFile()&&!stat.isSymbolicLink()&&!name.startsWith('.'),name+' must be a regular non-dot file');assert(allowed.has(path.extname(name)),name+' extension');bytes+=stat.size;}
assert(bytes<8*1024*1024);assert(files.length<=256);
const authored=files.filter(f=>f!=='companion-vrm-runtime.mjs');const sources=authored.map(f=>fs.readFileSync(path.join(root,f),'utf8'));
for(let i=0;i<authored.length;i++){assert(!new RegExp('https?'+':/'+'/','i').test(sources[i]),'External URL: '+authored[i]);if(/\.(mjs|js)$/.test(authored[i])){const r=spawnSync(process.execPath,['--check',path.join(root,authored[i])],{encoding:'utf8'});assert.equal(r.status,0,r.stderr);console.log('syntax:',authored[i],'pass');}}
const r=await import('./companion-vrm-runtime.mjs');assert(r.THREE.REVISION==='187');for(const n of ['THREE','GLTFLoader','VRMLoaderPlugin','VRMUtils'])assert(r[n],n);
const used=new Set();for(const src of sources)for(const match of src.matchAll(/\bT\.([A-Za-z0-9_]+)/g))used.add(match[1]);for(const n of used)assert(n in r.THREE,'Missing Three.js export: '+n);console.log('runtime:',Object.keys(r).join(', '));console.log('Three.js symbols:',used.size,'verified');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');assert(html.startsWith('<!DOCTYPE html>'));for(const m of html.matchAll(/(?:src|href)="(\.\/[^"#]+)"/g))assert(fs.statSync(path.resolve(root,m[1])).isFile(),m[1]);
for(const src of sources)for(const m of src.matchAll(/(?:from\s*|import\()'((?:\.\/)[^']+)'/g))assert(fs.statSync(path.resolve(root,m[1])).isFile(),m[1]);
const api=await import('./mock-api.js');assert((await api.getWorlds()).data.scenes.length===2);assert.equal((await api.patchSettings({scene:'invalid'})).error.code,'INVALID_SETTINGS');assert.equal((await api.patchSettings({style:2})).error.code,'OUT_OF_RANGE');assert.equal((await api.patchSettings({autoRide:2})).error.code,'INVALID_TYPE');assert.equal((await api.readAvatar({name:'no.txt'})).error.code,'INVALID_AVATAR');assert((await api.patchSettings({scene:'lake',elevation:.75})).data.elevation===.75);
console.log('API contracts: scene switching, validation, elevation and invalid avatar pass');
console.log('bundle:',files.length,'files,',bytes,'bytes; allowlist, regular files, local references and authored URL scan pass');
