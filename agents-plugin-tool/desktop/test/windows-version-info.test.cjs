'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { NtExecutable, NtExecutableResource } = require('resedit');
const { stamp, verify, retained, resources } = require('../scripts/windows-version-info.cjs');

test('VERSIONINFO stamps both executables and preserves icons, manifests and arbitrary resources', t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-version-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  for (const kind of ['daemon', 'desktop']) {
    const exe = NtExecutable.createEmpty(false), res = NtExecutableResource.from(exe);
    for (const type of [3, 14, 24, 1234]) res.entries.push({ type, id: 1, lang: 1033, codepage: 0,
      bin: Buffer.from(`retained resource ${type}`).buffer.slice(0, 0) });
    // Give each resource actual distinct bytes (without Buffer's backing pool).
    res.entries.forEach(e => { e.bin = Uint8Array.from([e.type & 255, 7, 8, 9]).buffer; });
    res.outputResource(exe);
    const file = path.join(root, `${kind}.exe`);
    fs.writeFileSync(file, Buffer.from(exe.generate()));
    const before = retained(resources(fs.readFileSync(file)).res.entries);
    for (const version of ['0.55.0-canary.12', '0.55.0']) {
      stamp(file, version, kind);
      assert.equal(verify(fs.readFileSync(file), version, kind).kind, kind);
      assert.deepEqual(retained(resources(fs.readFileSync(file)).res.entries), before);
    }
    assert.throws(() => verify(fs.readFileSync(file), '0.56.0', kind), /version differs/);
    assert.throws(() => verify(fs.readFileSync(file), '0.55.0', kind === 'daemon' ? 'desktop' : 'daemon'), /differs/);
  }
});
