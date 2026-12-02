'use strict';
// A small XML property list reader and writer for the Electron packaging.
// Electron's Info.plist files and desktop/Info.plist are XML plists; binary
// plists are refused rather than guessed at. Values map to plain JS:
// dict -> object, array -> array, string -> string, integer -> number,
// true/false -> boolean, data -> Buffer, real -> { real: '<text>' },
// date -> { date: '<text>' }.

const ENTITIES = { lt: '<', gt: '>', amp: '&', quot: '"', apos: "'" };

function decodeText(text) {
  return text.replace(/&(#x[0-9a-fA-F]+|#\d+|lt|gt|amp|quot|apos);/g, (_, name) => {
    if (name[0] !== '#') return ENTITIES[name];
    return String.fromCodePoint(name[1] === 'x' ? parseInt(name.slice(2), 16) : parseInt(name.slice(1), 10));
  });
}

function encodeText(text) {
  return String(text).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

// Tokens: { open: name } | { close: name } | { empty: name } | { text }.
// Comments, the XML declaration and the DOCTYPE are dropped.
function tokenize(xml) {
  const tokens = [];
  let at = 0;
  while (at < xml.length) {
    const lt = xml.indexOf('<', at);
    if (lt < 0) { tokens.push({ text: xml.slice(at) }); break; }
    if (lt > at) tokens.push({ text: xml.slice(at, lt) });
    const comment = xml.startsWith('<!--', lt);
    const end = comment ? xml.indexOf('-->', lt + 4) : xml.indexOf('>', lt);
    if (end < 0) throw new Error('Unterminated plist markup');
    at = end + (comment ? 3 : 1);
    if (comment || xml.startsWith('<?', lt) || xml.startsWith('<!', lt)) continue;
    const body = xml.slice(lt + 1, end).trim();
    const name = /^\/?\s*([A-Za-z]+)/.exec(body)?.[1];
    if (!name) throw new Error(`Invalid plist tag: <${body}>`);
    if (body.startsWith('/')) tokens.push({ close: name });
    else if (body.endsWith('/')) tokens.push({ empty: name });
    else tokens.push({ open: name });
  }
  return tokens;
}

const EMPTY = { true: () => true, false: () => false, dict: () => ({}), array: () => [], string: () => '',
  data: () => Buffer.alloc(0) };

function parse(input) {
  const xml = Buffer.isBuffer(input) ? input.toString('utf8') : String(input);
  if (xml.startsWith('bplist')) throw new Error('Binary plists are not supported; expected an XML plist');
  const tokens = tokenize(xml);
  let at = 0;
  // The next element token, skipping whitespace between elements.
  const next = () => {
    while (at < tokens.length && 'text' in tokens[at]) {
      if (tokens[at].text.trim()) throw new Error(`Unexpected text in plist: ${tokens[at].text.trim().slice(0, 40)}`);
      at++;
    }
    return tokens[at++];
  };
  const textUntil = (name) => {
    let text = '';
    while (at < tokens.length && 'text' in tokens[at]) text += tokens[at++].text;
    const close = tokens[at++];
    if (!close || close.close !== name) throw new Error(`Expected </${name}> in plist`);
    return decodeText(text);
  };
  const value = (token) => {
    if (!token) throw new Error('Unexpected end of plist');
    if (token.empty) {
      if (!EMPTY[token.empty]) throw new Error(`Unsupported empty plist element <${token.empty}/>`);
      return EMPTY[token.empty]();
    }
    switch (token.open) {
      case 'dict': {
        const dict = {};
        for (;;) {
          const t = next();
          if (t && t.close === 'dict') return dict;
          if (!t || t.open !== 'key') throw new Error('Expected <key> in plist dict');
          const key = textUntil('key');
          dict[key] = value(next());
        }
      }
      case 'array': {
        const list = [];
        for (;;) {
          const t = next();
          if (t && t.close === 'array') return list;
          list.push(value(t));
        }
      }
      case 'string': return textUntil('string');
      case 'integer': {
        const text = textUntil('integer').trim();
        if (!/^[+-]?\d+$/.test(text)) throw new Error(`Invalid plist integer: ${text}`);
        return Number(text);
      }
      case 'real': return { real: textUntil('real').trim() };
      case 'date': return { date: textUntil('date').trim() };
      case 'data': return Buffer.from(textUntil('data').replace(/\s+/g, ''), 'base64');
      case 'true': textUntil('true'); return true;
      case 'false': textUntil('false'); return false;
      default: throw new Error(`Unsupported plist element <${token.open || token.close}>`);
    }
  };
  const root = next();
  if (!root || root.open !== 'plist') throw new Error('Expected a <plist> root element');
  const result = value(next());
  const close = next();
  if (!close || close.close !== 'plist') throw new Error('Expected </plist>');
  return result;
}

function serializeValue(value, indent) {
  const pad = '\t'.repeat(indent);
  if (value === true) return `${pad}<true/>`;
  if (value === false) return `${pad}<false/>`;
  if (typeof value === 'string') return `${pad}<string>${encodeText(value)}</string>`;
  if (typeof value === 'number') {
    if (!Number.isFinite(value)) throw new Error('Plist numbers must be finite');
    return Number.isInteger(value) ? `${pad}<integer>${value}</integer>` : `${pad}<real>${value}</real>`;
  }
  if (Buffer.isBuffer(value)) return `${pad}<data>${value.toString('base64')}</data>`;
  if (Array.isArray(value)) {
    if (!value.length) return `${pad}<array/>`;
    return [`${pad}<array>`, ...value.map(item => serializeValue(item, indent + 1)), `${pad}</array>`].join('\n');
  }
  if (value && typeof value === 'object') {
    const keys = Object.keys(value).filter(key => value[key] !== undefined);
    if (keys.length === 1 && typeof value.real === 'string') return `${pad}<real>${encodeText(value.real)}</real>`;
    if (keys.length === 1 && typeof value.date === 'string') return `${pad}<date>${encodeText(value.date)}</date>`;
    if (!keys.length) return `${pad}<dict/>`;
    const lines = [`${pad}<dict>`];
    for (const key of keys) lines.push(`${pad}\t<key>${encodeText(key)}</key>`, serializeValue(value[key], indent + 1));
    lines.push(`${pad}</dict>`);
    return lines.join('\n');
  }
  throw new Error(`Unsupported plist value: ${typeof value}`);
}

function serialize(value) {
  return [
    '<?xml version="1.0" encoding="UTF-8"?>',
    '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">',
    '<plist version="1.0">',
    serializeValue(value, 0),
    '</plist>',
    '',
  ].join('\n');
}

module.exports = { parse, serialize };
