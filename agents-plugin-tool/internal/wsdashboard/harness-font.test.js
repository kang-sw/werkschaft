'use strict';

const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { test } = require('node:test');
const { brotliDecompressSync } = require('node:zlib');

// Predefined tag order in the WOFF2 table directory specification.
const tags = [
  'cmap','head','hhea','hmtx','maxp','name','OS/2','post','cvt ','fpgm','glyf','loca',
  'prep','CFF ','VORG','EBDT','EBLC','gasp','hdmx','kern','LTSH','PCLT','VDMX','vhea',
  'vmtx','BASE','GDEF','GPOS','GSUB','EBSC','JSTF','MATH','CBDT','CBLC','COLR','CPAL',
  'SVG ','sbix','acnt','avar','bdat','bloc','bsln','cvar','fdsc','feat','fmtx','fvar',
  'gvar','hsty','just','lcar','mort','morx','opbd','prop','trak','Zapf','Silf','Glat',
  'Gloc','Feat','Sill',
];

function tables(font) {
  assert.equal(font.toString('ascii', 0, 4), 'wOF2');
  assert.equal(font.readUInt32BE(8), font.length);
  assert.equal(font.readUInt16BE(14), 0);
  let cursor = 48;
  function base128() {
    let value = 0;
    for (let i = 0; i < 5; i++) {
      const byte = font[cursor++];
      assert.notEqual(byte, undefined);
      assert.ok(i !== 0 || byte !== 0x80, 'canonical UIntBase128');
      assert.ok(value <= 0x1ffffff, 'UIntBase128 overflow');
      value = value * 128 + (byte & 127);
      if (!(byte & 128)) return value;
    }
    assert.fail('invalid UIntBase128');
  }
  const entries = [];
  for (let i = 0; i < font.readUInt16BE(12); i++) {
    const flags = font[cursor++];
    const index = flags & 63;
    let tag = tags[index];
    if (index === 63) {
      tag = font.toString('ascii', cursor, cursor + 4);
      cursor += 4;
    }
    const originalLength = base128();
    const version = flags >> 6;
    const transformed = tag === 'glyf' || tag === 'loca' ? version !== 3 : version !== 0;
    const length = transformed ? base128() : originalLength;
    entries.push({ tag, length, transformed });
  }
  const stream = brotliDecompressSync(font.subarray(cursor, cursor + font.readUInt32BE(20)));
  assert.equal(stream.length, entries.reduce((sum, entry) => sum + entry.length, 0));
  const result = new Map();
  let offset = 0;
  for (const entry of entries) {
    if (entry.tag === 'cmap' || entry.tag === 'maxp') assert.equal(entry.transformed, false);
    result.set(entry.tag, stream.subarray(offset, offset + entry.length));
    offset += entry.length;
  }
  return result;
}

function mappedCodePoints(cmap) {
  const sets = [];
  for (let i = 0; i < cmap.readUInt16BE(2); i++) {
    const record = 4 + i * 8;
    const platform = cmap.readUInt16BE(record);
    const encoding = cmap.readUInt16BE(record + 2);
    if (platform !== 0 && !(platform === 3 && (encoding === 1 || encoding === 10))) continue;
    const offset = cmap.readUInt32BE(record + 4);
    const format = cmap.readUInt16BE(offset);
    assert.ok(format === 4 || format === 12, 'supported Unicode cmap format');
    const points = new Set();
    if (format === 4) {
      const count = cmap.readUInt16BE(offset + 6) / 2;
      const ends = offset + 14;
      const starts = ends + count * 2 + 2;
      const deltas = starts + count * 2;
      const ranges = deltas + count * 2;
      for (let segment = 0; segment < count; segment++) {
        const end = cmap.readUInt16BE(ends + segment * 2);
        const start = cmap.readUInt16BE(starts + segment * 2);
        const delta = cmap.readInt16BE(deltas + segment * 2);
        const rangeAddress = ranges + segment * 2;
        const range = cmap.readUInt16BE(rangeAddress);
        for (let cp = start; cp <= end && cp < 0xffff; cp++) {
          let glyph = range ? cmap.readUInt16BE(rangeAddress + range + 2 * (cp - start)) : cp;
          if (!range || glyph) glyph = (glyph + delta) & 0xffff;
          if (glyph) points.add(cp);
        }
      }
    } else {
      for (let group = 0; group < cmap.readUInt32BE(offset + 12); group++) {
        const pos = offset + 16 + group * 12;
        const start = cmap.readUInt32BE(pos);
        const end = cmap.readUInt32BE(pos + 4);
        const glyph = cmap.readUInt32BE(pos + 8);
        assert.ok(end <= 0x10ffff && start <= end);
        for (let cp = start; cp <= end; cp++) if (glyph + cp - start) points.add(cp);
      }
    }
    sets.push([...points].sort((a, b) => a - b));
  }
  assert.ok(sets.length > 0, 'Unicode cmap exists');
  return sets;
}

test('badge font maps exactly A-Z a-z 0-9 ? and pi, with 65 glyphs', () => {
  const font = readFileSync(join(__dirname, 'assets/harness-font/Nunito-ExtraBold-subset.woff2'));
  const decoded = tables(font);
  const expected = [...'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789?π']
    .map(char => char.codePointAt(0)).sort((a, b) => a - b);
  for (const points of mappedCodePoints(decoded.get('cmap'))) assert.deepEqual(points, expected);
  assert.equal(decoded.get('maxp').readUInt16BE(4), 65);
});
