'use strict';
// Build-time only. Retain icons, manifests and arbitrary resource entries.
// Rebranding invalidates upstream Authenticode; the generated image is unsigned.
const fs = require('node:fs');
const { NtExecutable, NtExecutableResource, Resource } = require('resedit');

function numericVersion(version) {
  const match = /^(\d+)\.(\d+)\.(\d+)(?:-[0-9A-Za-z.-]+)?$/.exec(version || '');
  if (!match || match.slice(1).some(n => Number(n) > 65535)) throw new Error(`Invalid Windows version: ${version}`);
  return [...match.slice(1).map(Number), 0];
}

function strings(version, kind) {
  numericVersion(version);
  if (!['daemon', 'desktop'].includes(kind)) throw new Error(`Invalid executable kind: ${kind}`);
  return {
    ProductName: 'Werkschaft', CompanyName: 'Werkschaft',
    FileDescription: kind === 'daemon' ? 'Werkschaft ws-mcp runtime' : 'Werkschaft Desktop',
    InternalName: kind === 'daemon' ? 'ws-mcp' : 'werkschaft-desktop',
    OriginalFilename: kind === 'daemon' ? 'ws-mcp.exe' : 'werkschaft-desktop.exe',
    FileVersion: version, ProductVersion: version,
  };
}

function resources(bytes) {
  const exe = NtExecutable.from(bytes, { ignoreCert: true });
  return { exe, res: NtExecutableResource.from(exe) };
}

function retained(entries) {
  return entries.filter(e => e.type !== 16).map(e =>
    [e.type, e.id, e.lang, e.codepage, Buffer.from(e.bin).toString('base64')])
    .sort((a, b) => JSON.stringify(a).localeCompare(JSON.stringify(b)));
}

function verify(bytes, version, kind) {
  const { res } = resources(bytes);
  const expected = strings(version, kind), numeric = numericVersion(version);
  const infos = Resource.VersionInfo.fromEntries(res.entries);
  if (!infos.length) throw new Error('Windows executable has no VERSIONINFO');
  for (const info of infos) {
    const f = info.fixedInfo;
    const ms = ((numeric[0] << 16) | numeric[1]) >>> 0, ls = (numeric[2] << 16) >>> 0;
    if (f.fileVersionMS !== ms || f.fileVersionLS !== ls || f.productVersionMS !== ms || f.productVersionLS !== ls)
      throw new Error('Windows fixed version differs from release');
    const languages = info.getAllLanguagesForStringValues();
    if (!languages.length) throw new Error('Windows VERSIONINFO has no strings');
    for (const language of languages) {
      const actual = info.getStringValues(language);
      for (const [name, value] of Object.entries(expected))
        if (actual[name] !== value) throw new Error(`Windows VERSIONINFO ${name} differs from release`);
    }
  }
  return { version, kind, resources: res.entries.length, languages: infos.map(i => i.lang) };
}

function stamp(file, version, kind) {
  const { exe, res } = resources(fs.readFileSync(file));
  const before = retained(res.entries), values = strings(version, kind);
  const infos = Resource.VersionInfo.fromEntries(res.entries);
  if (!infos.length) infos.push(Resource.VersionInfo.create({ lang: 1033,
    fixedInfo: { fileOS: 0x40004, fileType: 1, fileFlagsMask: 0x3f }, strings: [] }));
  for (const info of infos) {
    let languages = info.getAllLanguagesForStringValues();
    if (!languages.length) languages = [{ lang: 1033, codepage: 1200 }];
    for (const language of languages) {
      info.setFileVersion(...numericVersion(version), language.lang);
      info.setProductVersion(...numericVersion(version), language.lang);
      info.setStringValues(language, values);
    }
    info.outputToResourceEntries(res.entries);
  }
  res.outputResource(exe);
  const output = Buffer.from(exe.generate());
  if (JSON.stringify(before) !== JSON.stringify(retained(resources(output).res.entries)))
    throw new Error('PE stamping changed existing non-version resources');
  const result = verify(output, version, kind);
  fs.writeFileSync(file, output);
  return result;
}

if (require.main === module) {
  try {
    const [file, version, kind] = process.argv.slice(2);
    console.log(JSON.stringify(stamp(file, version, kind)));
  } catch (error) { console.error(error.message); process.exitCode = 1; }
}
module.exports = { numericVersion, strings, resources, retained, stamp, verify };
