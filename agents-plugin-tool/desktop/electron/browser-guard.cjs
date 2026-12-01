'use strict';
// The navigation guard of the isolated browser cards (browser-cards.cjs), a
// port of the Tauri shell's desktop/src/browser/guard.rs. A card may show only
// a public http(s) page: it must never reach the dashboard (a loopback origin
// carrying the login cookie), a service on the user's own machine or network,
// or a scheme that reads local data. Every top-level navigation, frame
// navigation, redirect and popup of a card passes `check`.
//
// This judges the URL as written (WHATWG URL, the parser the Rust `url` crate
// also follows). A public name that resolves to a private address (DNS
// rebinding) is outside what a URL check can see; the dashboard's own port is
// refused for every host as a backstop, and a card holds no preload, no node
// and no shell bridge, so a page that gets that far has no native authority.
//
// The boundary, exactly:
//   - GUARDED: where a card navigates (top document, every frame, popups,
//     redirects), by this module.
//   - ISOLATED: what a card can read of the dashboard's session. Its cookie
//     store is its own partition (`persist:ws-browser`).
//   - NOT GUARDED: the subresource requests of a public page (fetch, XHR,
//     WebSocket, images) to loopback or private addresses. Such a request
//     carries no dashboard cookie, but it can reach a service that trusts the
//     local network; the isolated browser must not be described as blocking
//     local-network access.

/** The longest URL a bridge message may carry, in bytes. */
const MAX_URL = 2048;

/** Why a URL may not load: the stable words the dashboard shows and logs. */
const Refusal = Object.freeze({
  INVALID: 'invalid',
  SCHEME: 'scheme',
  CREDENTIALS: 'credentials',
  NO_HOST: 'no_host',
  LOCAL_NAME: 'local_name',
  PRIVATE_ADDRESS: 'private_address',
  DASHBOARD_PORT: 'dashboard_port',
  TOO_LONG: 'too_long',
});

const DEFAULT_PORTS = { 'http:': 80, 'https:': 443, 'ws:': 80, 'wss:': 443, 'ftp:': 21 };

const LOCAL_SUFFIXES = [
  'localhost', 'local', 'localdomain', 'internal', 'intranet',
  'lan', 'corp', 'home', 'private', 'home.arpa',
];

function toUrl(value) {
  if (value instanceof URL) return value;
  if (typeof value !== 'string') return null;
  try {
    return new URL(value);
  } catch (e) {
    return null;
  }
}

function portOrKnownDefault(url) {
  if (url.port !== '') return Number(url.port);
  return Object.prototype.hasOwnProperty.call(DEFAULT_PORTS, url.protocol)
    ? DEFAULT_PORTS[url.protocol]
    : null;
}

/**
 * Parses `raw` and judges it. Returns `{ url }` (the URL the card loads, as
 * normalized) or `{ code }` with the refusal word.
 */
function parse(raw, dashboard) {
  if (typeof raw !== 'string') return { code: Refusal.INVALID };
  if (Buffer.byteLength(raw, 'utf8') > MAX_URL) return { code: Refusal.TOO_LONG };
  let url;
  try {
    url = new URL(raw.trim());
  } catch (e) {
    return { code: Refusal.INVALID };
  }
  const code = check(url, dashboard);
  return code ? { code } : { url };
}

/**
 * Allows only `http` and `https` to a public host: no credentials in the URL,
 * no loopback, private, link-local, shared or reserved address, no local
 * name, and never the dashboard's own port. `url` is a URL or a string;
 * `dashboard` is the pinned dashboard URL (URL, string or null). Returns null
 * when allowed, else the refusal word.
 */
function check(value, dashboard) {
  const url = toUrl(value);
  if (!url) return Refusal.INVALID;
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return Refusal.SCHEME;
  if (url.username !== '' || url.password !== '') return Refusal.CREDENTIALS;
  const root = dashboard == null || dashboard === '' ? null : toUrl(dashboard);
  if (root) {
    const port = portOrKnownDefault(url);
    if (port !== null && port === portOrKnownDefault(root)) return Refusal.DASHBOARD_PORT;
  }
  const host = url.hostname;
  if (host === '') return Refusal.NO_HOST;
  if (host.startsWith('[')) {
    const segments = v6Segments(host.slice(1, -1));
    return segments ? v6(segments) : Refusal.INVALID;
  }
  if (/^\d+\.\d+\.\d+\.\d+$/.test(host)) {
    const octets = host.split('.').map(Number);
    if (octets.every((o) => o >= 0 && o <= 255)) return v4(octets);
  }
  return domain(host);
}

/**
 * The verdict for a navigation a card's engine reports (any frame): the two
 * inert `about:` documents a page makes for its own frames pass; everything
 * else is `check`.
 */
function allowsNavigation(value, dashboard) {
  const url = toUrl(value);
  if (!url) return Refusal.INVALID;
  if (url.href === 'about:blank' || url.href === 'about:srcdoc') return null;
  return check(url, dashboard);
}

function domain(raw) {
  const name = raw.replace(/\.+$/, '').toLowerCase();
  if (name === '') return Refusal.NO_HOST;
  // A name with no dot resolves through the machine's search domains, so it
  // names a host of the local network.
  if (!name.includes('.')) return Refusal.LOCAL_NAME;
  for (const suffix of LOCAL_SUFFIXES) {
    if (name.endsWith(suffix) && name.slice(0, -suffix.length).endsWith('.')) {
      return Refusal.LOCAL_NAME;
    }
  }
  return null;
}

function v4([o0, o1, o2]) {
  const isPrivate = o0 === 0 // "this network", 0.0.0.0
    || o0 === 10
    || (o0 === 100 && o1 >= 64 && o1 <= 127) // shared address space (CGNAT)
    || o0 === 127 // loopback
    || (o0 === 169 && o1 === 254) // link-local
    || (o0 === 172 && o1 >= 16 && o1 <= 31)
    || (o0 === 192 && o1 === 0 && (o2 === 0 || o2 === 2)) // IETF protocol, TEST-NET-1
    || (o0 === 192 && o1 === 88 && o2 === 99) // 6to4 relay anycast (deprecated)
    || (o0 === 192 && o1 === 168)
    || (o0 === 198 && (o1 === 18 || o1 === 19)) // benchmarking
    || (o0 === 198 && o1 === 51 && o2 === 100) // TEST-NET-2
    || (o0 === 203 && o1 === 0 && o2 === 113) // TEST-NET-3
    || o0 >= 224; // multicast, reserved, broadcast
  return isPrivate ? Refusal.PRIVATE_ADDRESS : null;
}

/** The eight 16-bit groups of an IPv6 address text (no brackets), or null. */
function v6Segments(text) {
  const groups = (part) => {
    if (part === '') return [];
    const out = [];
    const items = part.split(':');
    for (let i = 0; i < items.length; i += 1) {
      const item = items[i];
      if (i === items.length - 1 && item.includes('.')) {
        const o = item.split('.').map(Number);
        if (o.length !== 4 || o.some((n) => !Number.isInteger(n) || n < 0 || n > 255)) return null;
        out.push((o[0] << 8) | o[1], (o[2] << 8) | o[3]);
      } else {
        if (!/^[0-9a-f]{1,4}$/i.test(item)) return null;
        out.push(parseInt(item, 16));
      }
    }
    return out;
  };
  const gap = text.indexOf('::');
  if (gap < 0) {
    const all = groups(text);
    return all && all.length === 8 ? all : null;
  }
  const left = groups(text.slice(0, gap));
  const right = groups(text.slice(gap + 2));
  if (!left || !right || left.length + right.length > 7) return null;
  return [...left, ...new Array(8 - left.length - right.length).fill(0), ...right];
}

function v6(s) {
  // Forms that carry an IPv4 address take that address's verdict: mapped
  // (::ffff:a.b.c.d), SIIT (::ffff:0:a.b.c.d), compatible (::a.b.c.d),
  // NAT64 (64:ff9b::/96) and 6to4 (2002::/16).
  const embedded = (hi, lo) => [hi >> 8, hi & 0xff, lo >> 8, lo & 0xff];
  const zero = (from, to) => s.slice(from, to).every((g) => g === 0);
  if (zero(0, 5) && s[5] === 0xffff) return v4(embedded(s[6], s[7]));
  if (zero(0, 4) && s[4] === 0xffff && s[5] === 0) return v4(embedded(s[6], s[7]));
  // `::` and `::1` land here too: 0.0.0.0 and 0.0.0.1 are refused.
  if (zero(0, 6)) return v4(embedded(s[6], s[7]));
  if (s[0] === 0x64 && s[1] === 0xff9b && zero(2, 6)) return v4(embedded(s[6], s[7]));
  if (s[0] === 0x2002) return v4(embedded(s[1], s[2]));
  const isPrivate = (s[0] & 0xfe00) === 0xfc00 // unique local fc00::/7
    || (s[0] & 0xffc0) === 0xfe80 // link-local
    || (s[0] & 0xffc0) === 0xfec0 // site-local (deprecated)
    || (s[0] & 0xff00) === 0xff00 // multicast
    || (s[0] === 0x2001 && s[1] === 0) // Teredo
    || (s[0] === 0x2001 && s[1] === 0x0db8) // documentation
    || (s[0] === 0x3fff && (s[1] & 0xf000) === 0) // documentation 3fff::/20
    || (s[0] === 0x0064 && s[1] === 0xff9b && s[2] === 1) // local-use NAT64 64:ff9b:1::/48
    || (s[0] === 0x0100 && zero(1, 4)); // discard-only
  return isPrivate ? Refusal.PRIVATE_ADDRESS : null;
}

/** The first `limit` characters (code points) of `text`. */
function clip(text, limit) {
  const s = typeof text === 'string' ? text : '';
  if (s.length <= limit) return s;
  return Array.from(s).slice(0, limit).join('');
}

module.exports = { MAX_URL, Refusal, parse, check, allowsNavigation, clip };
