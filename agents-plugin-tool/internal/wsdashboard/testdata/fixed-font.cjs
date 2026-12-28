// A TrueType font in which every covered character is the same box and advances by the
// same share of the font size: text has one width on every host.
const COVERED = /^[\x20-\x7e\n·]*$/;
const CHARS = [...Array.from({ length: 95 }, (_, i) => 0x20 + i), 0xb7];
const UNITS = 1000, ASCENT = 800, DESCENT = -200;

const u16 = (...values) => { const b = Buffer.alloc(values.length * 2); values.forEach((v, i) => b.writeUInt16BE(v & 0xffff, i * 2)); return b; };
const u32 = (...values) => { const b = Buffer.alloc(values.length * 4); values.forEach((v, i) => b.writeUInt32BE(v >>> 0, i * 4)); return b; };
const padded = b => Buffer.concat([b, Buffer.alloc(-b.length & 3)]);
const checksum = b => { const p = padded(b); let sum = 0; for (let i = 0; i < p.length; i += 4) sum = (sum + p.readUInt32BE(i)) >>> 0; return sum; };

// Format 4, one segment per character, all of them on glyph 1.
function cmap() {
  const codes = [...CHARS, 0xffff], n = codes.length, log = Math.floor(Math.log2(n)), range = 2 ** (log + 1);
  const body = u16(4, 16 + n * 8, 0, n * 2, range, log, n * 2 - range, ...codes, 0, ...codes,
    ...codes.map(code => code === 0xffff ? 1 : 1 - code), ...codes.map(() => 0));
  return Buffer.concat([u16(0, 1, 3, 1), u32(12), body]);
}

function names(family) {
  const entries = [[1, family], [2, 'Regular'], [3, family], [4, family], [6, family]];
  const texts = entries.map(([, text]) => u16(...[...text].map(c => c.charCodeAt(0))));
  let at = 0;
  const records = entries.map(([id], i) => { const r = u16(3, 1, 0x409, id, texts[i].length, at); at += texts[i].length; return r; });
  return Buffer.concat([u16(0, entries.length, 6 + 12 * entries.length), ...records, ...texts]);
}

// advance: the width of a character in thousandths of the font size. Returns base64.
function fixedFont(family, advance) {
  const left = 50, right = advance - 50, top = 700;
  // One closed contour of four on-curve points, coordinates as 16-bit deltas.
  const box = padded(Buffer.concat([u16(1, left, 0, right, top, 3, 0), Buffer.from([1, 1, 1, 1]),
    u16(left, 0, right - left, 0), u16(0, top, 0, -top)]));
  const tables = {
    'OS/2': Buffer.concat([u16(4, advance, 400, 5, 0, 650, 600, 0, 75, 650, 600, 0, 350, 50, 300, 0), Buffer.alloc(10), u32(1, 0, 0, 0), Buffer.from('TEST'),
      u16(0x40, CHARS[0], CHARS.at(-1), ASCENT, DESCENT, 0, ASCENT, -DESCENT), u32(1, 0), u16(500, 700, 0, 0x20, 0)]),
    cmap: cmap(),
    glyf: Buffer.concat([box, box]),
    head: Buffer.concat([u32(0x10000, 0x10000, 0, 0x5f0f3cf5), u16(3, UNITS), Buffer.alloc(16), u16(left, 0, right, top, 0, 8, 2, 1, 0)]),
    hhea: Buffer.concat([u32(0x10000), u16(ASCENT, DESCENT, 0, advance, left, advance - right, right, 1, 0, 0, 0, 0, 0, 0, 0, 1)]),
    hmtx: u16(advance, left, left),
    loca: u32(0, box.length, box.length * 2),
    maxp: Buffer.concat([u32(0x10000), u16(2, 4, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0)]),
    name: names(family),
    post: Buffer.concat([u32(0x30000, 0), u16(-100, 50), u32(1, 0, 0, 0, 0)]),
  };
  const tags = Object.keys(tables), log = Math.floor(Math.log2(tags.length)), range = 2 ** log * 16;
  let at = 12 + 16 * tags.length;
  const directory = tags.map(tag => {
    const entry = Buffer.concat([Buffer.from(tag.padEnd(4)), u32(checksum(tables[tag]), at, tables[tag].length)]);
    at += padded(tables[tag]).length;
    return entry;
  });
  const font = Buffer.concat([u32(0x10000), u16(tags.length, range, log, tags.length * 16 - range), ...directory, ...tags.map(tag => padded(tables[tag]))]);
  // head.checkSumAdjustment, the third word of the table.
  font.writeUInt32BE((0xb1b0afba - checksum(font)) >>> 0, directory[tags.indexOf('head')].readUInt32BE(8) + 8);
  return font.toString('base64');
}

module.exports = { fixedFont, COVERED };
