/* Frontend dump ZIP writer: builds a standard zip (UTF-8 names, CRC-32) in memory from
   [{name, data: string|Uint8Array}]. Entries are deflated with CompressionStream("deflate-raw") when
   the webview has it and stored otherwise, so the writer never depends on a newer WebKit. */
var WsDumpZip = (function () {
  "use strict";
  var table = null;
  function crcTable() {
    if (table) return table;
    table = new Uint32Array(256);
    for (var n = 0; n < 256; n++) {
      var c = n;
      for (var k = 0; k < 8; k++) c = c & 1 ? 0xEDB88320 ^ (c >>> 1) : c >>> 1;
      table[n] = c >>> 0;
    }
    return table;
  }
  function crc32(u8) {
    var t = crcTable(), c = 0xFFFFFFFF;
    for (var i = 0; i < u8.length; i++) c = t[(c ^ u8[i]) & 0xFF] ^ (c >>> 8);
    return (c ^ 0xFFFFFFFF) >>> 0;
  }
  function bytesOf(data) { return typeof data === "string" ? new TextEncoder().encode(data) : data; }
  // dosTime packs a Date as MS-DOS time and date words (local time, 2s resolution, year >= 1980).
  function dosTime(d) {
    var y = Math.max(1980, d.getFullYear());
    return { time: (d.getHours() << 11) | (d.getMinutes() << 5) | (d.getSeconds() >> 1), date: ((y - 1980) << 9) | ((d.getMonth() + 1) << 5) | d.getDate() };
  }
  function deflateRaw(u8) {
    if (typeof CompressionStream !== "function" || typeof Response !== "function") return Promise.resolve(null);
    try {
      var cs = new CompressionStream("deflate-raw"), w = cs.writable.getWriter();
      w.write(u8).catch(function () {});
      w.close().catch(function () {});
      return new Response(cs.readable).arrayBuffer().then(function (b) { return new Uint8Array(b); }, function () { return null; });
    } catch (e) { return Promise.resolve(null); }
  }
  function put16(v, o, n) { v[o] = n & 0xFF; v[o + 1] = (n >>> 8) & 0xFF; }
  function put32(v, o, n) { v[o] = n & 0xFF; v[o + 1] = (n >>> 8) & 0xFF; v[o + 2] = (n >>> 16) & 0xFF; v[o + 3] = (n >>> 24) & 0xFF; }

  // build returns a Promise of the zip bytes. opts.store forces stored entries; opts.date sets mtime.
  function build(files, opts) {
    opts = opts || {};
    var stamp = dosTime(opts.date || new Date()), parts = [], central = [], offset = 0, enc = new TextEncoder();
    var chain = Promise.resolve();
    files.forEach(function (f) {
      chain = chain.then(function () {
        var raw = bytesOf(f.data), name = enc.encode(f.name), crc = crc32(raw);
        return (opts.store || raw.length < 64 ? Promise.resolve(null) : deflateRaw(raw)).then(function (zipped) {
          var useDeflate = zipped && zipped.length < raw.length, body = useDeflate ? zipped : raw, method = useDeflate ? 8 : 0;
          var lh = new Uint8Array(30 + name.length), v = lh;
          put32(v, 0, 0x04034b50); put16(v, 4, 20); put16(v, 6, 0x0800); put16(v, 8, method); put16(v, 10, stamp.time); put16(v, 12, stamp.date);
          put32(v, 14, crc); put32(v, 18, body.length); put32(v, 22, raw.length); put16(v, 26, name.length); put16(v, 28, 0);
          lh.set(name, 30);
          var ch = new Uint8Array(46 + name.length);
          put32(ch, 0, 0x02014b50); put16(ch, 4, 20); put16(ch, 6, 20); put16(ch, 8, 0x0800); put16(ch, 10, method); put16(ch, 12, stamp.time); put16(ch, 14, stamp.date);
          put32(ch, 16, crc); put32(ch, 20, body.length); put32(ch, 24, raw.length); put16(ch, 28, name.length); put16(ch, 30, 0); put16(ch, 32, 0);
          put16(ch, 34, 0); put16(ch, 36, 0); put32(ch, 38, 0); put32(ch, 42, offset);
          ch.set(name, 46);
          parts.push(lh, body);
          central.push(ch);
          offset += lh.length + body.length;
        });
      });
    });
    return chain.then(function () {
      var cdSize = 0;
      central.forEach(function (c) { cdSize += c.length; });
      var end = new Uint8Array(22);
      put32(end, 0, 0x06054b50); put16(end, 4, 0); put16(end, 6, 0); put16(end, 8, central.length); put16(end, 10, central.length); put32(end, 12, cdSize); put32(end, 16, offset); put16(end, 20, 0);
      var all = parts.concat(central, [end]), total = 0;
      all.forEach(function (p) { total += p.length; });
      var out = new Uint8Array(total), at = 0;
      all.forEach(function (p) { out.set(p, at); at += p.length; });
      return out;
    });
  }

  return { build: build, crc32: crc32 };
})();
if (typeof window !== "undefined") window.WsDumpZip = WsDumpZip;
