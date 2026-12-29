'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { NtExecutable, NtExecutableResource, Resource } = require('resedit');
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

test('icon override replaces every group/language and orphan while retaining other resources', t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-icons-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const exe = NtExecutable.createEmpty(false), res = NtExecutableResource.from(exe);
  const iconPath = path.resolve(__dirname, '../icons/icon.ico');
  const ico = fs.readFileSync(iconPath);
  for (const [id, lang] of [[1, 1033], [2, 0], ['alternate', 1041]]) {
    res.entries.push({ type: 14, id, lang, codepage: 0, bin: new ArrayBuffer(6) });
    res.entries.push({ type: 3, id: 99, lang, codepage: 0, bin: Uint8Array.from([1, 2, 3]).buffer });
  }
  res.entries.push({ type: 24, id: 1, lang: 1033, codepage: 0, bin: Uint8Array.from([4, 5, 6]).buffer });
  res.outputResource(exe);
  const file = path.join(root, 'desktop.exe');
  fs.writeFileSync(file, Buffer.from(exe.generate()));
  const before = retained(resources(fs.readFileSync(file)).res.entries, true);
  for (let pass = 0; pass < 2; pass++) {
    stamp(file, '0.55.0', 'desktop', { iconPath });
    const bytes = fs.readFileSync(file), entries = resources(bytes).res.entries;
    verify(bytes, '0.55.0', 'desktop');
    assert.deepEqual(retained(entries, true), before);
    const groups = require('resedit').Resource.IconGroupEntry.fromEntries(entries);
    assert.deepEqual(groups.map(g => [g.id, g.lang]).sort(), [[1, 1033], [2, 0], ['alternate', 1041]].sort());
    assert.equal(entries.filter(e => e.type === 3).length, groups.length * ico.readUInt16LE(4));
    for (const group of groups) {
      assert.equal(group.icons.length, ico.readUInt16LE(4));
      group.icons.forEach((frame, i) => {
        const p = 6 + i * 16, offset = ico.readUInt32LE(p + 12), size = ico.readUInt32LE(p + 8);
        assert.equal(frame.width, ico[p]);
        assert.equal(frame.height, ico[p + 1]);
        assert.equal(frame.bitCount, ico.readUInt16LE(p + 6));
        const entry = entries.find(e => e.type === 3 && e.id === frame.iconID && e.lang === group.lang);
        assert.deepEqual(Buffer.from(entry.bin), ico.subarray(offset, offset + size));
      });
    }
  }
});

test('speech VERSIONINFO updates existing resources to release VFT_DLL and rejects type, numeric and string mismatches', t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-speech-version-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  for (const originalType of [1, 2]) {
    const exe = NtExecutable.createEmpty(false), res = NtExecutableResource.from(exe);
    const info = Resource.VersionInfo.create({ lang: 1033, fixedInfo: { fileType: originalType }, strings: [] });
    for (const lang of [1033, 1041]) info.setStringValues({ lang, codepage: 1200 }, { ProductName: 'old addon' });
    info.outputToResourceEntries(res.entries);
    res.entries.push({ type: 24, id: 1, lang: 1033, codepage: 0, bin: Uint8Array.from([1, 2, 3]).buffer });
    res.outputResource(exe);
    const file = path.join(root, `speech-${originalType}.node`);
    fs.writeFileSync(file, Buffer.from(exe.generate()));
    const before = retained(resources(fs.readFileSync(file)).res.entries);
    stamp(file, '9.8.7', 'speech');
    const stamped = fs.readFileSync(file);
    assert.equal(verify(stamped, '9.8.7', 'speech').kind, 'speech');
    assert.deepEqual(retained(resources(stamped).res.entries), before);
    const actual = Resource.VersionInfo.fromEntries(resources(stamped).res.entries)[0];
    assert.equal(actual.fixedInfo.fileType, 2);
    assert.equal(actual.getAllLanguagesForStringValues().length, 2);
    for (const language of actual.getAllLanguagesForStringValues()) {
      const values = actual.getStringValues(language);
      assert.equal(values.OriginalFilename, 'werkschaft-speech.node');
      assert.equal(values.FileVersion, '9.8.7');
      assert.equal(values.ProductVersion, '9.8.7');
    }
    assert.throws(() => verify(stamped, '9.8.6', 'speech'), /version differs/);
    assert.throws(() => verify(stamped, '9.8.7', 'desktop'), /file type/);
    for (const [mutate, expected] of [
      [value => { value.fixedInfo.fileType = 1; }, /file type/],
      [value => { value.fixedInfo.fileVersionLS = 0; }, /fixed version/],
      [value => value.setStringValues({ lang: 1041, codepage: 1200 }, { OriginalFilename: 'wrong.node' }), /OriginalFilename/],
    ]) {
      const { exe: changed, res: entries } = resources(stamped);
      const value = Resource.VersionInfo.fromEntries(entries.entries)[0];
      mutate(value);
      value.outputToResourceEntries(entries.entries);
      entries.outputResource(changed);
      assert.throws(() => verify(Buffer.from(changed.generate()), '9.8.7', 'speech'), expected);
    }
  }
});
