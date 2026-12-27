'use strict';
// endpoint.rs: the dashboard daemon's endpoint record, health identity, and the
// bearer-authenticated routes the shell uses (browser cookie, login link, drag
// redeem, full stop). Never log an endpoint or token: the record carries the
// bearer, and browser credentials must not reach diagnostics.
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const {
  FAILURE_CATEGORIES, isFailureCategory, projectRemainingItems, remainingDetails, logFullStopOutcome,
} = require('./full-stop-diagnostics.cjs');
const {
  RESCUE_MAX_BYTES, classifyDaemonVersion, ownerProofFromHealth, sameOwnerProof,
  extractRemainingSource, buildEvidence, locksViewConflicts,
  summarizeHolderCensus, validatePlan, sameEvidence, sameResidualList, freezePlan,
} = require('./remote-lock-rescue.cjs');
const { parseVersion } = require('./daemon-version.cjs');

const MAX_JSON = 64 * 1024;
const STARTUP_STATUS_PATH = '/api/daemon/startup-status';
const FULL_STOP_ROUTE = '/shutdown/all';
const FULL_STOP_TIMEOUT_MS = 150 * 1000;
const RESCUE_READ_TIMEOUT_MS = 10 * 1000;
const RESCUE_FLAG = 'ignore_unverified_remote=1';
const CHANGED = 'Dashboard identity or credential changed; retry';

function fail(message) { return Object.assign(new Error(message), { code: 'endpoint' }); }

// Tag a request error with a safe failure category at the boundary
// that observed it (fetch vs bounded read), without changing the
// error's identity, code or message for existing consumers.
function markFailureCategory(error, category) {
  try {
    if (((typeof error === 'object' && error !== null) || typeof error === 'function') &&
        error.failureCategory !== category) {
      Object.defineProperty(error, 'failureCategory', { value: category, configurable: true });
    }
  } catch {}
  return error;
}

function failureCategoryOf(error) {
  try {
    if (isFailureCategory(error?.failureCategory)) return error.failureCategory;
  } catch {}
  return FAILURE_CATEGORIES.REQUEST_FAILED;
}

// The one error fullStop throws: verification failed before any
// request was sent. Fixed text only — never the raw verification error.
function requestNotSentError() {
  return Object.assign(
    fail('Dashboard could not be verified before the full stop; nothing was sent'),
    { failureCategory: FAILURE_CATEGORIES.REQUEST_NOT_SENT });
}

function responseTooLarge() {
  return Object.assign(fail('response too large'),
    { failureCategory: FAILURE_CATEGORIES.RESPONSE_TOO_LARGE });
}

function cacheRoot(overrideHome, home, cwd, platform = process.platform) {
  const paths = platform === 'win32' ? path.win32 : path.posix;
  let root;
  if (overrideHome) root = overrideHome;
  else {
    if (!home) throw fail('Home directory is unavailable');
    root = paths.join(home, '.cache', 'ws@kang-sw-devenv');
  }
  const absolute = paths.isAbsolute(root) ? root : paths.resolve(cwd, root);
  try { return fs.realpathSync.native(absolute); } catch { return absolute; }
}

function activeCacheRoot({ env = process.env, platform = process.platform, cwd = process.cwd() } = {}) {
  const home = (platform === 'win32' ? env.USERPROFILE || env.HOME : env.HOME) || '';
  return cacheRoot(env.WS_CACHE_HOME || '', home, cwd, platform);
}

const isPort = value => Number.isInteger(value) && value > 0 && value <= 65535;
const isPid = value => Number.isInteger(value) && value > 0 && value <= 0xffffffff;
const normalized = value => (value === undefined ? null : value);
const sameJson = (a, b) => JSON.stringify(normalized(a)) === JSON.stringify(normalized(b));

function readEndpoint(root) {
  let raw;
  try {
    const fd = fs.openSync(path.join(root, 'dashboard', 'endpoint.json'), 'r');
    try {
      const buffer = Buffer.alloc(MAX_JSON + 1);
      let length = 0, read;
      while (length < buffer.length && (read = fs.readSync(fd, buffer, length, buffer.length - length, null)) > 0) length += read;
      raw = buffer.subarray(0, length);
    } finally { fs.closeSync(fd); }
  } catch { throw fail('No readable dashboard endpoint; start the dashboard normally'); }
  if (raw.length > MAX_JSON) throw fail('Dashboard endpoint is too large');
  let value;
  try { value = JSON.parse(raw.toString('utf8')); } catch { throw fail('Invalid dashboard endpoint'); }
  if (!value || typeof value !== 'object' || !Number.isInteger(value.port) || !Number.isInteger(value.pid) ||
      value.port < 0 || value.port > 65535 || value.pid < 0 || value.pid > 0xffffffff) throw fail('Invalid dashboard endpoint');
  if (!isPort(value.port) || !isPid(value.pid)) throw fail('Invalid dashboard endpoint port or PID');
  return { port: value.port, pid: value.pid, token: normalized(value.token) };
}

const sameEndpoint = (a, b) => !!a && !!b && a.port === b.port && a.pid === b.pid && sameJson(a.token, b.token);

// Cross-platform PID liveness check via signal 0: EPERM proves the process
// exists under another privilege context; ESRCH proves it is gone.
function isPidAlive(pid, kill = (p, sig) => process.kill(p, sig)) {
  if (!isPid(pid)) return false;
  try {
    kill(pid, 0);
    return true;
  } catch (error) {
    return error && error.code === 'EPERM';
  }
}

// Read the short-lived loopback startup discovery hint (<root>/dashboard/startup.json).
// Fail-open: returns null when absent, unreadable, oversized, or malformed.
// Strictly for port/PID/boot_id discovery — never polled for stage transitions.
function readStartupHint(root) {
  if (!root || typeof root !== 'string') return null;
  let raw;
  try {
    const fd = fs.openSync(path.join(root, 'dashboard', 'startup.json'), 'r');
    try {
      const buffer = Buffer.alloc(MAX_JSON + 1);
      let length = 0, read;
      while (length < buffer.length && (read = fs.readSync(fd, buffer, length, buffer.length - length, null)) > 0) length += read;
      raw = buffer.subarray(0, length);
    } finally { fs.closeSync(fd); }
  } catch { return null; }
  if (raw.length > MAX_JSON) return null;
  let value;
  try { value = JSON.parse(raw.toString('utf8')); } catch { return null; }
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  const bootId = typeof value.boot_id === 'string' ? value.boot_id.trim() : '';
  if (!isPort(value.port) || !isPid(value.pid) || !bootId) return null;
  const startedAt = typeof value.started_at === 'string' && value.started_at.trim() ? value.started_at : null;
  return { pid: value.pid, port: value.port, boot_id: bootId, started_at: startedAt };
}

// Unauthenticated loopback probe for GET /api/daemon/startup-status.
// Classifies 401/404/refused/timeout explicitly so callers can fall back to
// indeterminate progress against older or pre-bind daemons without hanging.
async function probeStartupStatus(fetchImpl, port, { timeoutMs = 2000, expectedPid = null, expectedBootId = null } = {}) {
  if (!isPort(port)) return { ok: false, kind: 'invalid-port' };
  const url = `http://127.0.0.1:${port}${STARTUP_STATUS_PATH}`;
  let answer;
  try {
    answer = await request(fetchImpl, url, { timeoutMs });
  } catch (error) {
    const name = error && error.name;
    const code = (error && error.code) || (error && error.cause && error.cause.code);
    if (name === 'TimeoutError' || name === 'AbortError' || code === 'ABORT_ERR') {
      return { ok: false, kind: 'timeout' };
    }
    if (code === 'ECONNREFUSED') return { ok: false, kind: 'refused' };
    return { ok: false, kind: 'error' };
  }
  if (answer.status !== 200) {
    if (answer.status === 401) return { ok: false, kind: 'unauthorized', status: 401 };
    if (answer.status === 404) return { ok: false, kind: 'unsupported', status: 404 };
    if (answer.status === 403) return { ok: false, kind: 'forbidden', status: 403 };
    return { ok: false, kind: 'http-error', status: answer.status };
  }
  let body;
  try { body = parseJson(answer.bytes); } catch { return { ok: false, kind: 'invalid', status: 200 }; }
  if (!body || typeof body !== 'object' || Array.isArray(body)) {
    return { ok: false, kind: 'invalid', status: 200 };
  }
  const bootId = typeof body.boot_id === 'string' ? body.boot_id.trim() : '';
  if (typeof body.ready !== 'boolean' || !isPid(body.pid) || !bootId) {
    return { ok: false, kind: 'invalid', status: 200 };
  }
  if (expectedPid != null && body.pid !== expectedPid) {
    return { ok: false, kind: 'mismatch', status: 200 };
  }
  if (expectedBootId != null && bootId !== expectedBootId) {
    return { ok: false, kind: 'mismatch', status: 200 };
  }
  const stage = typeof body.stage === 'string' ? body.stage.trim() : '';
  const seq = Number.isInteger(body.seq) ? body.seq : null;
  const total = Number.isInteger(body.total) ? body.total : null;
  const label = typeof body.label === 'string' ? body.label : '';
  const rbState = body.remote_bridge && typeof body.remote_bridge === 'object' && typeof body.remote_bridge.state === 'string'
    ? body.remote_bridge.state
    : null;
  return {
    ok: true,
    status: 200,
    ready: body.ready === true,
    stage,
    seq,
    total,
    label,
    pid: body.pid,
    boot_id: bootId,
    remote_bridge: rbState ? { state: rbState } : null,
  };
}

async function readLimited(response, limit) {
  if (response.body && typeof response.body.getReader === 'function') {
    const reader = response.body.getReader();
    const chunks = [];
    let total = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      total += value.length;
      if (total > limit) {
        try { await reader.cancel(); } catch {}
        throw responseTooLarge();
      }
      chunks.push(Buffer.from(value));
    }
    return Buffer.concat(chunks);
  }
  const bytes = Buffer.from(await response.arrayBuffer());
  if (bytes.length > limit) throw responseTooLarge();
  return bytes;
}

// One request with no redirects, a global timeout and a bounded body.
async function request(fetchImpl, url, { method = 'GET', headers = {}, body, timeoutMs, limit = MAX_JSON } = {}) {
  const options = { method, headers, redirect: 'manual', signal: AbortSignal.timeout(timeoutMs) };
  if (body !== undefined) options.body = body;
  let response;
  try {
    response = await fetchImpl(url, options);
  } catch (error) {
    throw markFailureCategory(error, FAILURE_CATEGORIES.REQUEST_FAILED);
  }
  try {
    return { status: response.status, bytes: await readLimited(response, limit) };
  } catch (error) {
    try {
      if (!isFailureCategory(error?.failureCategory)) {
        markFailureCategory(error, FAILURE_CATEGORIES.RESPONSE_READ_FAILED);
      }
    } catch {}
    throw error;
  }
}

const parseJson = bytes => JSON.parse(Buffer.from(bytes).toString('utf8'));

async function checkHealth(fetchImpl, endpoint) {
  const root = `http://127.0.0.1:${endpoint.port}/`;
  let answer;
  try { answer = await request(fetchImpl, root + 'health', { timeoutMs: 2000 }); } catch {
    throw fail('Dashboard health check failed; start the dashboard normally');
  }
  if (answer.status !== 200) throw fail('Dashboard health check did not return HTTP 200');
  let health;
  try { health = parseJson(answer.bytes); } catch { throw fail('Invalid dashboard health response'); }
  if (!health || typeof health !== 'object' || typeof health.service !== 'string' || !isPid(health.pid) ||
      (health.version != null && typeof health.version !== 'string') ||
      (health.port != null && !(Number.isInteger(health.port) && health.port >= 0 && health.port <= 65535))) {
    throw fail('Invalid dashboard health response');
  }
  if (health.service !== 'ws-dashboard' || health.pid !== endpoint.pid || (health.port != null && health.port !== endpoint.port)) {
    throw fail('Health response is not from the recorded dashboard daemon');
  }
  return { url: root, health: { ...health, version: health.version || '', started_at: normalized(health.started_at) } };
}

const COOKIE_NAME = /^[A-Za-z0-9!#$%&'*+.^_`|~-]+$/;
// RFC 6265 cookie-octet: 0x21, 0x23-0x2B, 0x2D-0x3A, 0x3C-0x5B, 0x5D-0x7E.
const COOKIE_VALUE = /^[\x21\x23-\x2B\x2D-\x3A\x3C-\x5B\x5D-\x7E]+$/;

class Daemon {
  constructor({ url, version, root, endpoint, startedAt, buildTime = 0, contentHash = '' }, io) {
    this.url = url;
    this.version = version;
    this.buildTime = Number.isSafeInteger(buildTime) ? buildTime : 0;
    this.contentHash = typeof contentHash === 'string' ? contentHash : '';
    this.root = root;
    this.endpoint = endpoint;
    this.startedAt = normalized(startedAt);
    Object.defineProperty(this, 'io', { value: io, enumerable: false });
  }

  get origin() { return new URL(this.url).origin; }

  equals(other) {
    return !!other && this.url === other.url && this.version === other.version && this.root === other.root &&
      sameEndpoint(this.endpoint, other.endpoint) && sameJson(this.startedAt, other.startedAt);
  }

  async isHealthy() {
    try {
      const { health } = await checkHealth(this.io.fetch, this.endpoint);
      return sameJson(health.started_at, this.startedAt) && health.version === this.version;
    } catch { return false; }
  }

  async isCurrent() {
    if (!(await this.isHealthy())) return false;
    try { return sameEndpoint(readEndpoint(this.root), this.endpoint); } catch { return false; }
  }

  // Whether endpoint.json still records exactly this daemon (port,
  // pid and bearer), compared privately here so the token never
  // leaves this module. The cutover reproof path consults this when
  // fresh health is unavailable after a graceful stall: an endpoint
  // owner change fails closed there.
  endpointUnchanged() {
    try { return sameEndpoint(readEndpoint(this.root), this.endpoint); } catch { return false; }
  }

  // Whether endpoint.json now records a different daemon. A missing
  // or unreadable record is not a replacement (the daemon exits by
  // removing its record); the direct-cutover exit wait uses this to
  // refuse the endpoint-replaced shortcut unless the OS positively
  // proves the captured process dead.
  endpointReplaced() {
    try { return !sameEndpoint(readEndpoint(this.root), this.endpoint); } catch { return false; }
  }

  token() {
    const token = this.endpoint.token;
    if (typeof token !== 'string' || !/^[0-9a-f]{64}$/.test(token)) throw fail(CHANGED);
    return token;
  }

  // The replacement starter's identity of this daemon (keys in serde_json's
  // sorted order); the bearer itself never leaves this process.
  predecessor() {
    const tokenSha = crypto.createHash('sha256').update(this.token()).digest('hex');
    return {
      pid: this.endpoint.pid,
      port: this.endpoint.port,
      started_at: typeof this.startedAt === 'string' ? this.startedAt : '',
      token_sha256: tokenSha,
      version: this.version,
    };
  }

  // The normalized dead-owner proof for the one-step direct cutover
  // stop: re-discovered through authenticated health (recorded endpoint
  // and answering daemon must still be this one) and normalized by
  // ownerProofFromHealth to {pid, 0.55.<patch>, content_hash}, or null
  // when this daemon is not a provable 0.55.x owner. Never throws.
  async cutoverOwnerProof() {
    try {
      const fresh = await this._freshVerified();
      if (!fresh) return null;
      return ownerProofFromHealth({
        pid: fresh.endpoint.pid, version: fresh.version, contentHash: fresh.contentHash,
      });
    } catch { return null; }
  }

  // The bearer, once the recorded and answering daemon are still this one.
  async verifiedToken() {
    const initial = readEndpoint(this.root);
    const token = this.token();
    if (!sameEndpoint(initial, this.endpoint)) throw fail(CHANGED);
    const current = await discoverAt(this.root, this.io);
    if (!current.equals(this) || !sameEndpoint(readEndpoint(this.root), initial)) {
      throw fail('Dashboard changed before authenticated request; retry');
    }
    return token;
  }

  // null means the service is unavailable; every other answer is terminal.
  async runtimeFetch(body) {
    let token;
    try { token = await this.verifiedToken(); } catch { return null; }
    let answer;
    try {
      answer = await request(this.io.fetch, new URL('/api/runtime/fetch', this.url).href, {
        method: 'POST', timeoutMs: require('./runtime-fetch.cjs').FETCH_TIMEOUT_MS,
        body: JSON.stringify(body),
        headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
      });
    } catch (error) {
      if (error?.code === 'ECONNREFUSED' || error?.cause?.code === 'ECONNREFUSED') return null;
      try { if (!sameEndpoint(readEndpoint(this.root), this.endpoint)) return null; } catch { return null; }
      throw fail('Runtime update service request failed');
    }
    if (answer.status === 404 || answer.status === 405) return null;
    if (answer.status !== 200) throw fail('Runtime update service refused the request');
    const result = require('./runtime-fetch.cjs').parseResult(answer.bytes.toString('utf8'));
    if (!result) throw fail('Invalid runtime update service response');
    return result;
  }

  async authJson(route, body) {
    const token = await this.verifiedToken();
    let answer;
    try {
      answer = await request(this.io.fetch, new URL(route, this.url).href, {
        method: 'POST', timeoutMs: 3000, body: JSON.stringify(body),
        headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
      });
    } catch { throw fail('Dashboard browser login request failed'); }
    if (answer.status === 404) return null;
    if (answer.status !== 200) throw fail('Dashboard browser login request failed');
    try { return parseJson(answer.bytes); } catch { throw fail('Dashboard browser login request failed'); }
  }

  // { name, value, maxAge } | null (an older daemon without the route).
  async browserCookie() {
    const value = await this.authJson('/auth/cookie', {});
    if (value === null) return null;
    const invalid = 'Invalid dashboard browser cookie response';
    if (!value || typeof value.name !== 'string' || !COOKIE_NAME.test(value.name) ||
        typeof value.value !== 'string' || !COOKIE_VALUE.test(value.value) ||
        !Number.isSafeInteger(value.maxAge) || value.maxAge <= 0 || value.maxAge > 34_560_000) throw fail(invalid);
    return { name: value.name, value: value.value, maxAge: value.maxAge };
  }

  async browserLoginLink(pathname) {
    const value = await this.authJson('/auth/link', { path: pathname });
    if (value === null) return null;
    const invalid = 'Invalid dashboard browser login link';
    let url;
    try { url = new URL(value.url); } catch { throw fail(invalid); }
    const own = new URL(this.url);
    if (url.protocol !== own.protocol || url.origin !== own.origin || url.username || url.password ||
        ![...url.searchParams].some(([key, item]) => key === 'login' && item)) throw fail(invalid);
    return url.href;
  }

  // Every holder the daemon lists (sessions, subagents, terminals, exec jobs).
  async runningSessions() {
    const unavailable = 'Could not count the running sessions';
    const cookie = await this.browserCookie();
    if (!cookie) throw fail(unavailable);
    let answer;
    try {
      answer = await request(this.io.fetch, new URL('/holders', this.url).href, {
        timeoutMs: 3000, limit: MAX_JSON * 16, headers: { Cookie: `${cookie.name}=${cookie.value}` },
      });
    } catch { throw fail(unavailable); }
    if (answer.status !== 200) throw fail(unavailable);
    try {
      const listing = parseJson(answer.bytes);
      if (!Array.isArray(listing?.holders)) throw new Error();
      return listing.holders.length;
    } catch { throw fail(unavailable); }
  }

  // drag.rs: redeem a drag ticket once, with the browser credential, the
  // daemon's own Origin and the endpoint bearer only this process holds.
  async dragPaths(ticket) {
    const refused = 'The daemon refused the drag ticket';
    let token;
    try { token = await this.verifiedToken(); } catch { throw fail(refused); }
    const cookie = await this.browserCookie();
    if (!cookie) throw fail(refused);
    let answer;
    try {
      answer = await request(this.io.fetch, new URL('/s/host0/fs/drag-redeem', this.url).href, {
        method: 'POST', timeoutMs: 5000, limit: MAX_JSON * 16, body: JSON.stringify({ ticket }),
        headers: { Cookie: `${cookie.name}=${cookie.value}`, Origin: this.origin,
          Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
      });
    } catch { throw fail(refused); }
    if (answer.status !== 200) throw fail(refused);
    try {
      const redeemed = parseJson(answer.bytes);
      if (!Array.isArray(redeemed?.paths) || redeemed.paths.some(item => typeof item !== 'string')) throw new Error();
      return redeemed.paths;
    } catch { throw fail(refused); }
  }

  // Drain only the daemon; live session holders survive app updates.
  async shutdown({ callerVersion, intent }) {
    const token = await this.verifiedToken();
    const answer = await request(this.io.fetch, new URL('/shutdown', this.url).href, {
      method: 'POST', timeoutMs: 5000, headers: { Authorization: `Bearer ${token}`,
        'X-WS-Caller-Version': callerVersion, 'X-WS-Shutdown-Intent': intent },
    });
    if (answer.status !== 202) throw fail('Dashboard shutdown was refused');
  }

  // POST /shutdown/all with the bearer. Throws only when nothing was
  // sent (verification failed): a fixed typed endpoint error carrying
  // failureCategory 'request-not-sent', never the raw verification
  // error. A failure once the request is in flight returns
  // { kind: 'unknown', failureCategory } instead — the stop may
  // already have happened, so the outcome stays uncertain.
  async fullStop() {
    try {
      return await this._postShutdownAll(FULL_STOP_ROUTE);
    } catch { throw requestNotSentError(); }
  }

  // One POST /shutdown/all attempt. Verification (verifiedToken) throws
  // before anything is sent; an in-flight failure returns unknown.
  async _postShutdownAll(route) {
    const token = await this.verifiedToken();
    const url = new URL(route, this.url).href;
    let answer;
    try {
      answer = await request(this.io.fetch, url, {
        method: 'POST', timeoutMs: FULL_STOP_TIMEOUT_MS, limit: RESCUE_MAX_BYTES,
        headers: { Authorization: `Bearer ${token}` },
      });
    } catch (error) {
      return { kind: 'unknown', failureCategory: failureCategoryOf(error) };
    }
    return classifyFullStop(answer.status, answer.bytes);
  }

  // --- guided remote-lock rescue -------------------------------------------
  // inspectRemoteRescue(outcome, { legacyCutover }) builds a sanitized,
  // comparable plan from a fullStop() 409 outcome without sending
  // anything destructive, or returns null when the original remaining
  // items are not strict remote-only evidence on this verified daemon.
  // resumeRemoteRescue(plan, { legacyCutover, callerVersion }) runs only
  // after the user consented to that plan: it re-verifies the same
  // daemon, re-reads the holder census and current locks view read-only,
  // stops verified PTY residuals in legacy cutover only (never via
  // /holders on modern), rechecks with an unflagged
  // /shutdown/all (modern daemons only then receive
  // ?ignore_unverified_remote=1; legacy daemons are drained with
  // POST /shutdown upgrade intent), and returns a standard fullStop
  // outcome. A legacy success also carries rescuedLegacy:true and
  // rescueOwnerProof {pid, version, content_hash} (normalized 0.55.x
  // core) for the staged flagged launch. Resume never throws: a
  // pre-destructive abort is an unknown/request-not-sent outcome and
  // changed blockers return the recheck's incomplete outcome.

  async _freshVerified() {
    try {
      const fresh = await discoverAt(this.root, this.io);
      return fresh.equals(this) ? fresh : null;
    } catch { return null; }
  }

  // The localhost cookie plus this daemon's own Origin: the credentials
  // the 0.55.x locks/holders routes actually require (outer guard
  // localhost cookie; handlers local-viewer / same-origin). Minted
  // fresh through the bearer on every rescue read and stop.
  async _rescueCookieHeaders() {
    const cookie = await this.browserCookie();
    if (!cookie) throw fail('Dashboard browser cookie unavailable');
    return { Cookie: `${cookie.name}=${cookie.value}`, Origin: this.origin };
  }

  async _readRescueJson(route) {
    const headers = await this._rescueCookieHeaders();
    const answer = await request(this.io.fetch, new URL(route, this.url).href, {
      timeoutMs: RESCUE_READ_TIMEOUT_MS, limit: RESCUE_MAX_BYTES, headers,
    });
    if (answer.status !== 200) throw fail('Dashboard evidence read refused');
    let value;
    try { value = parseJson(answer.bytes); } catch { throw fail('Invalid dashboard evidence response'); }
    if (!value || typeof value !== 'object' || Array.isArray(value)) throw fail('Invalid dashboard evidence response');
    return value;
  }

  // Every rescue locks read uses the literal ?history=0 route: the
  // frozen 0.55.x route decodes any other history value (including a
  // bare /api/locks) as include-history, whose snapshot can overflow
  // the rescue read bound and is never consulted for eligibility
  // ((6427)=a). Both legacy and modern daemons retain summary and the
  // current active/queued lists on this route.
  _locksRoute() {
    return '/api/locks?history=0';
  }

  async _stopVerifiedHolder(id) {
    const headers = await this._rescueCookieHeaders();
    const answer = await request(this.io.fetch,
      new URL(`/holders/${encodeURIComponent(id)}/stop`, this.url).href, {
        method: 'POST', timeoutMs: RESCUE_READ_TIMEOUT_MS, limit: RESCUE_MAX_BYTES, headers,
      });
    return answer.status;
  }

  async inspectRemoteRescue(outcome, { legacyCutover = false } = {}) {
    try {
      if (ownField(outcome, 'kind') !== 'incomplete') return null;
      const source = ownField(outcome, 'rescueSource');
      if (!Array.isArray(source) || source.length === 0) return null;
      const fresh = await this._freshVerified();
      if (!fresh) return null;
      const gate = classifyDaemonVersion(fresh.version);
      if (!gate) return null;
      const legacy = gate.kind === 'legacy';
      if (legacy && legacyCutover !== true) return null;
      const locksView = await this._readRescueJson(this._locksRoute());
      const evidence = buildEvidence(source, { version: fresh.version, legacyCutover, locksView });
      if (!evidence) return null;
      const listing = await this._readRescueJson('/holders');
      const census = summarizeHolderCensus(listing, new Set(evidence.holderIds), { allowResiduals: legacy });
      if (!census) return null;
      let ownerProof = null;
      if (legacy) {
        ownerProof = ownerProofFromHealth({
          pid: fresh.endpoint.pid, version: fresh.version, contentHash: fresh.contentHash,
        });
        if (!ownerProof) return null;
      }
      return freezePlan({
        version: fresh.version, legacy, count: evidence.count,
        profiles: evidence.profiles, domains: evidence.domains,
        holderIds: evidence.holderIds, entries: evidence.entries,
        residuals: census.residuals, ownerProof,
      });
    } catch { return null; }
  }

  async resumeRemoteRescue(planInput, { legacyCutover = false, callerVersion } = {}) {
    const notSent = () => ({ kind: 'unknown', failureCategory: FAILURE_CATEGORIES.REQUEST_NOT_SENT });
    const failed = () => ({ kind: 'unknown', failureCategory: FAILURE_CATEGORIES.REQUEST_FAILED });
    let plan = null;
    try { plan = validatePlan(planInput); } catch { plan = null; }
    if (!plan) return notSent();
    if (plan.legacy && legacyCutover !== true) return notSent();
    if (plan.legacy && !parseVersion(callerVersion)) return notSent();
    try {
      const fresh = await this._freshVerified();
      if (!fresh || fresh.version !== plan.version) return notSent();
      if (plan.legacy) {
        const proof = ownerProofFromHealth({
          pid: fresh.endpoint.pid, version: fresh.version, contentHash: fresh.contentHash,
        });
        if (!proof || !sameOwnerProof(proof, plan.ownerProof)) return notSent();
      }
      // Read-only revalidation of the same identity, census, and
      // current locks view before any destructive POST (the unflagged
      // /shutdown/all below stops holders itself).
      let census;
      try {
        const listing = await this._readRescueJson('/holders');
        census = summarizeHolderCensus(listing, new Set(plan.holderIds), { allowResiduals: plan.legacy });
        if (!census || !sameResidualList(census.residuals, plan.residuals)) return notSent();
        const locksView = await this._readRescueJson(this._locksRoute());
        if (!locksViewMatchesPlan(plan, locksView)) return notSent();
      } catch { return notSent(); }
      // Verified PTY residuals are stopped via /holders in legacy
      // cutover only; on modern the daemon's own full stop owns
      // holder stops and desktop never stops a residual here.
      if (plan.legacy) {
        for (const residual of census.residuals) {
          let status;
          try { status = await this._stopVerifiedHolder(residual.id); } catch { return failed(); }
          if (status !== 204) return failed();
        }
      }
      if (census.residuals.length > 0) {
        let after = null;
        try {
          const listing = await this._readRescueJson('/holders');
          after = summarizeHolderCensus(listing, new Set(plan.holderIds), { allowResiduals: plan.legacy });
        } catch { return notSent(); }
        if (!after || after.residuals.length !== 0) return notSent();
      }
      let recheck;
      try { recheck = await this._postShutdownAll(FULL_STOP_ROUTE); } catch { return notSent(); }
      if (ownField(recheck, 'kind') === 'stopped') {
        // The unflagged recheck stopped everything itself: the
        // blockers disappeared, so this is a normal stop with no
        // legacy rescue exception or dead-owner proof.
        return recheck;
      }
      if (ownField(recheck, 'kind') !== 'incomplete') return recheck;
      let evidence = null;
      try {
        const freshLocks = await this._readRescueJson(this._locksRoute());
        evidence = buildEvidence(ownField(recheck, 'rescueSource'), {
          version: plan.version, legacyCutover, locksView: freshLocks,
        });
      } catch { evidence = null; }
      if (!evidence || !sameEvidence(evidence, plan)) return recheck;
      if (!plan.legacy) {
        try { return await this._postShutdownAll(`${FULL_STOP_ROUTE}?${RESCUE_FLAG}`); }
        catch { return notSent(); }
      }
      let token;
      try { token = await this.verifiedToken(); } catch { return notSent(); }
      let answer;
      try {
        answer = await request(this.io.fetch, new URL('/shutdown', this.url).href, {
          method: 'POST', timeoutMs: 5000, limit: MAX_JSON,
          headers: { Authorization: `Bearer ${token}`,
            'X-WS-Caller-Version': callerVersion, 'X-WS-Shutdown-Intent': 'upgrade' },
        });
      } catch (error) {
        return { kind: 'unknown', failureCategory: failureCategoryOf(error) };
      }
      if (answer.status !== 202) return failed();
      return { kind: 'stopped', rescuedLegacy: true, rescueOwnerProof: { ...plan.ownerProof } };
    } catch {
      return failed();
    }
  }

  // Until this daemon no longer answers and its endpoint is gone or replaced.
  async waitStopped(timeoutMs) {
    const { timers, now } = this.io;
    const deadline = now() + timeoutMs;
    const gone = () => {
      try { return !sameEndpoint(readEndpoint(this.root), this.endpoint); } catch { return true; }
    };
    for (;;) {
      if (!(await this.isHealthy()) && gone()) return true;
      if (now() >= deadline) return false;
      await delay(timers, 200);
    }
  }

  // Another daemon now recorded and answering under this one's cache root.
  async successor() {
    try {
      const daemon = await discoverAt(this.root, this.io);
      return daemon.equals(this) ? null : daemon;
    } catch { return null; }
  }
}

// Read one own field without a hostile getter escaping (mirrors the
// diagnostics projection): a throwing accessor reads as absent.
function ownField(item, key) {
  try {
    return (item !== null && (typeof item === 'object' || typeof item === 'function') &&
      Object.prototype.hasOwnProperty.call(item, key)) ? item[key] : undefined;
  } catch { return undefined; }
}

// Fresh locks-view agreement with a plan through the shared
// classifier: legacy passes only the (6427)=a current-view check
// (history never consulted); modern is unchanged - no domain may
// have turned active/queued.
function locksViewMatchesPlan(plan, locksView) {
  return !locksViewConflicts(locksView, plan.domains, { legacy: plan.legacy === true });
}

// The daemon's count of external launcher MCP sessions open at the stop
// (proxy_sessions), or undefined when it is absent (an older daemon) or
// not a non-negative safe integer: callers read undefined as unknown.
function proxySessionsOf(answer) {
  const value = ownField(answer, 'proxy_sessions');
  return Number.isSafeInteger(value) && value >= 0 ? value : undefined;
}

// { kind: 'stopped' (proxySessions?) | 'incomplete' (remaining, remainingItems) |
// 'unsupported' | 'unauthorized' | 'already-stopping' | 'unknown' }.
// On 409, remaining is the original wire count and remainingItems the
// projected records (see full-stop-diagnostics.cjs). A stopped outcome
// carries proxySessions only when the daemon reported a valid count.
function classifyFullStop(status, body) {
  let answer = null;
  try {
    const value = parseJson(body);
    if (value && typeof value === 'object' && !Array.isArray(value)) answer = value;
  } catch {}
  const error = typeof answer?.error === 'string' ? answer.error : null;
  const remaining = Array.isArray(answer?.remaining) ? answer.remaining : null;
  switch (status) {
    case 202: {
      if (!(answer && answer.shutting_down === true && remaining && remaining.length === 0)) return { kind: 'unknown' };
      const proxySessions = proxySessionsOf(answer);
      return proxySessions === undefined ? { kind: 'stopped' } : { kind: 'stopped', proxySessions };
    }
    case 409: {
      if (!(remaining && remaining.length)) return { kind: 'unknown' };
      // A 409 claiming shutting_down is contradictory (the daemon
      // sets it only on a completed stop): fail closed as unknown
      // with diagnostics preserved and no rescue evidence attached.
      if (answer.shutting_down === true) {
        return { kind: 'unknown', remaining: remaining.length, remainingItems: projectRemainingItems(remaining) };
      }
      const outcome = { kind: 'incomplete', remaining: remaining.length, remainingItems: projectRemainingItems(remaining) };
      // The original-item evidence source for a later remote-rescue
      // inspection rides along non-enumerably: it extracts only
      // allowlisted own fields (never the session blob, never spread or
      // stringified), and a copied outcome loses it fail-closed.
      try {
        Object.defineProperty(outcome, 'rescueSource', {
          value: extractRemainingSource(remaining), enumerable: false,
        });
      } catch {}
      return outcome;
    }
    case 404: return { kind: 'unsupported' };
    case 401: return error === 'login_required' ? { kind: 'unsupported' } : { kind: 'unauthorized' };
    case 503: return error === 'shutting_down' ? { kind: 'already-stopping' } : { kind: 'unknown' };
    default: return { kind: 'unknown' };
  }
}

function delay(timers, ms) {
  return new Promise(resolve => timers.setTimeout(resolve, ms));
}

async function discoverAt(root, io) {
  const endpoint = readEndpoint(root);
  const { url, health } = await checkHealth(io.fetch, endpoint);
  if (!sameEndpoint(readEndpoint(root), endpoint)) throw fail('Dashboard endpoint changed; retry discovery');
  return new Daemon({ url, version: health.version, root, endpoint, startedAt: health.started_at, buildTime: health.build_time, contentHash: health.content_hash }, io);
}

module.exports = {
  MAX_JSON, STARTUP_STATUS_PATH, FULL_STOP_TIMEOUT_MS, RESCUE_MAX_BYTES, cacheRoot, activeCacheRoot,
  readEndpoint, sameEndpoint, isPidAlive, readStartupHint, probeStartupStatus, checkHealth,
  discoverAt, classifyFullStop, Daemon, delay, request,
  FAILURE_CATEGORIES, isFailureCategory, projectRemainingItems, remainingDetails, logFullStopOutcome,
};
