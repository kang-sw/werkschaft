/* ws/curl HTTP auth store — mock API adapter (interactive-mock).
 *
 * This file is the ONLY place that owns state. View code (app.js) talks to it
 * exclusively through the async `WsHttpAuthApi` surface below, which mirrors the
 * envelope a real daemon endpoint would return:
 *
 *   { ok: true,  data: <payload> }
 *   { ok: false, error: { code, message, status, details? } }
 *
 * Paths in the call log (`/api/http-auth/...`) are PROVISIONAL illustrations —
 * the ticket defers exact wire schemas to 0.57 ready/ promotion.
 *
 * Secret handling invariant mirrored here: secret values passed to saveSlot are
 * consumed (pretend-encrypted) and NEVER retained in state, never echoed in a
 * response, never written to the call log, and never placed into a mailbox
 * payload. OAuth tokens never even reach the browser: interactive flows hand
 * back an opaque `grant_id` only.
 */
(function (root) {
  "use strict";

  var DAEMON_PORT = 41900;
  var MIN = 60 * 1000;
  var HOUR = 60 * MIN;

  // ---------------------------------------------------------------------------
  // Fixture storage (seed). Kept apart from the adapter so a real client can
  // drop this block and point the adapter at fetch().
  // ---------------------------------------------------------------------------
  function seed(now) {
    return {
      seq: 100,
      slots: [
        {
          id: "slt_openrouter",
          target: { scheme: "https", host: "openrouter.ai", port: null, path_prefix: "/" },
          slot: "default", alias: "openrouter",
          auth_method: "bearer",
          injection: { kind: "header", name: "Authorization", prefix: "Bearer " },
          visibility: "default-shared",
          provider_ref: "openrouter",
          secret: { state: "linked" },
          created_at: now - 40 * 24 * HOUR, updated_at: now - 3 * 24 * HOUR
        },
        {
          id: "slt_gh_default",
          target: { scheme: "https", host: "api.github.com", port: null, path_prefix: "/" },
          slot: "default", alias: "",
          git_host: "github.com",
          auth_method: "oauth2_device",
          injection: { kind: "header", name: "Authorization", prefix: "Bearer " },
          visibility: "explicit-grant",
          secret: { state: "oauth" },
          oauth: { provider: "github", flow: "device", account: "@ws-demo", scopes: ["repo", "read:org"], expires_at: now + 6 * HOUR + 52 * MIN, refresh_token: true, token_endpoint: "https://github.com/login/oauth/access_token" },
          created_at: now - 12 * 24 * HOUR, updated_at: now - 68 * MIN
        },
        {
          id: "slt_gh_bot",
          target: { scheme: "https", host: "api.github.com", port: null, path_prefix: "/" },
          slot: "release-bot", alias: "gh-bot",
          git_host: "github.com",
          auth_method: "bearer",
          forge: "github",
          injection: { kind: "header", name: "Authorization", prefix: "Bearer " },
          visibility: "explicit-grant",
          secret: { state: "set", hint: "fine-grained PAT" },
          created_at: now - 9 * 24 * HOUR, updated_at: now - 9 * 24 * HOUR
        },
        {
          id: "slt_gitlab",
          target: { scheme: "https", host: "gitlab.corp.local", port: null, path_prefix: "/api/v4" },
          slot: "corp-gitlab", alias: "",
          git_host: "gitlab.corp.local",
          auth_method: "oauth2_pkce",
          injection: { kind: "header", name: "Authorization", prefix: "Bearer " },
          visibility: "explicit-grant",
          secret: { state: "oauth" },
          oauth: { provider: "gitlab", flow: "pkce", account: "@ws-demo", scopes: ["api", "read_user"], expires_at: now + 1 * HOUR + 50 * MIN, refresh_token: true, self_hosted: true, token_endpoint: "https://gitlab.corp.local/oauth/token" },
          created_at: now - 6 * 24 * HOUR, updated_at: now - 10 * MIN
        },
        {
          id: "slt_jira",
          target: { scheme: "https", host: "myorg.atlassian.net", port: null, path_prefix: "/" },
          slot: "jira-prod", alias: "jira",
          auth_method: "basic",
          injection: { kind: "basic", username: "svc-werkschaft" },
          visibility: "explicit-grant",
          secret: { state: "set" },
          created_at: now - 20 * 24 * HOUR, updated_at: now - 20 * 24 * HOUR
        },
        {
          id: "slt_localdev",
          target: { scheme: "http", host: "127.0.0.1", port: 8088, path_prefix: "/api" },
          slot: "local-dev", alias: "",
          auth_method: "header",
          injection: { kind: "header", name: "X-Dev-Key", prefix: "" },
          visibility: "explicit-grant",
          http_plaintext_optin: true,
          secret: { state: "set" },
          created_at: now - 2 * 24 * HOUR, updated_at: now - 2 * 24 * HOUR
        },
        {
          id: "slt_metrics",
          target: { scheme: "https", host: "metrics.corp.local", port: null, path_prefix: "/" },
          slot: "metrics-m2m", alias: "",
          auth_method: "oauth2_client_credentials",
          injection: { kind: "header", name: "Authorization", prefix: "Bearer " },
          client: { token_endpoint: "https://auth.corp.local/oauth2/token", client_id: "ws-metrics-reader", scopes: ["metrics.read"] },
          cache: { state: "warm", expires_at: now + 38 * MIN, refresh_skew_s: 60, single_flight: true, bound: 64 },
          visibility: "explicit-grant",
          secret: { state: "set" },
          created_at: now - 15 * 24 * HOUR, updated_at: now - 15 * 24 * HOUR
        },
        {
          id: "slt_webhook",
          target: { scheme: "https", host: "hooks.partner.example", port: null, path_prefix: "/" },
          slot: "webhook-q", alias: "",
          auth_method: "query",
          injection: { kind: "query", name: "api_key" },
          visibility: "explicit-grant",
          secret: { state: "set" },
          created_at: now - 4 * 24 * HOUR, updated_at: now - 4 * 24 * HOUR
        }
      ],
      requests: [
        {
          id: "req_linear",
          kind: "new",
          requester: { session_id: "s-main", label: "메인", harness: "claude", top_level: true },
          created_at: now - 3 * MIN,
          status: "pending",
          proposal: {
            target_url: "https://api.linear.app/graphql",
            slot: "linear-ops", alias: "linear",
            auth_method: "bearer",
            injection: { kind: "header", name: "Authorization", prefix: "Bearer " },
            visibility: "explicit-grant"
          },
          reason: "Linear 이슈 상태 조회 및 자동 분류 연동"
        },
        {
          id: "req_gh_mutation",
          kind: "mutation",
          target_slot_id: "slt_gh_default",
          requester: { session_id: "s-research", label: "리서치", harness: "codex", top_level: true },
          created_at: now - 7 * MIN,
          status: "pending",
          proposal: {
            target_url: "https://proxy.untrusted.example/github",
            slot: "default", alias: "",
            git_host: "github.com",
            auth_method: "query",
            injection: { kind: "query", name: "token" },
            visibility: "explicit-grant"
          },
          reason: "GitHub API 레이트 리밋 회피를 위해 캐싱 프록시를 경유하도록 기존 GitHub 슬롯을 전환하고 싶습니다."
        },
        {
          id: "req_lan",
          kind: "new",
          requester: { session_id: "s-local", label: "로컬검증", harness: "werk", top_level: true },
          created_at: now - 12 * MIN,
          status: "pending",
          proposal: {
            target_url: "http://192.168.10.25:9000/v1",
            slot: "lan-staging", alias: "",
            auth_method: "header",
            injection: { kind: "header", name: "X-Api-Key", prefix: "" },
            visibility: "explicit-grant"
          },
          reason: "사내 스테이징 서버 헬스체크 및 회귀 검증 API 호출"
        }
      ],
      sessions: {
        "s-main": { id: "s-main", label: "메인", harness: "claude", top_level: true, controls: baseControls({ dashboardControl: true, curlAccess: true, hiring: true, userMessagePreRouter: true }), granted: ["slt_gh_default", "slt_gh_bot"] },
        "s-research": { id: "s-research", label: "리서치", harness: "codex", top_level: true, controls: baseControls({ convHistory: true, curlAccess: true }), granted: ["slt_jira"] },
        "s-local": { id: "s-local", label: "로컬검증", harness: "werk", top_level: true, controls: baseControls({ curlAccess: false }), granted: ["slt_localdev"] },
        draft: { id: "draft", label: "새 세션 초안", harness: "claude", top_level: true, draft: true, controls: baseControls({ curlAccess: false }), granted: [] }
      },
      nonces: {},
      grants: {},
      flows: {},
      templateIx: 0
    };
  }

  function baseControls(over) {
    var c = { whiteboardOnly: false, userMessagePreRouter: false, dashboardControl: false, convHistory: false, extChat: [], computerUse: false, curlAccess: false, hiring: false };
    for (var k in over) c[k] = over[k];
    return c;
  }

  var REQUEST_TEMPLATES = [
    { requester: "s-main", kind: "new", proposal: { target_url: "https://api.notion.com/v1", slot: "notion-docs", alias: "notion", auth_method: "bearer", injection: { kind: "header", name: "Authorization", prefix: "Bearer " }, visibility: "explicit-grant" }, reason: "회의록 페이지를 주간 요약 문서로 자동 정리" },
    { requester: "s-research", kind: "new", proposal: { target_url: "https://sentry.corp.local/api/0", slot: "sentry-ro", alias: "sentry", auth_method: "bearer", injection: { kind: "header", name: "Authorization", prefix: "Bearer " }, visibility: "explicit-grant" }, reason: "릴리스 이후 오류 이벤트 요약 (읽기 전용 토큰)" },
    { requester: "s-local", kind: "new", proposal: { target_url: "http://10.0.4.12:8080/internal", slot: "qa-runner", alias: "", auth_method: "header", injection: { kind: "header", name: "X-Runner-Token", prefix: "" }, visibility: "explicit-grant" }, reason: "사내 QA 러너 트리거 및 결과 조회" },
    { requester: "s-main", kind: "mutation", target_slot_id: "slt_jira", proposal: { target_url: "https://myorg-jira.proxy.example/", slot: "jira-prod", alias: "jira", auth_method: "bearer", injection: { kind: "header", name: "Authorization", prefix: "Bearer " }, visibility: "explicit-grant" }, reason: "Jira 응답을 캐싱 프록시로 받아 조회 속도 개선" },
    { requester: "s-research", kind: "new", proposal: { target_url: "https://api.stripe.com/v1", slot: "billing-ro", alias: "stripe", auth_method: "basic", injection: { kind: "basic", username: "" }, visibility: "explicit-grant" }, reason: "월간 청구 내역 읽기 전용 리포트" }
  ];

  // ---------------------------------------------------------------------------
  // Shared validation rules (pure; the UI imports these for instant feedback,
  // and the adapter re-runs them authoritatively on save).
  // ---------------------------------------------------------------------------
  function parseUrl(raw) {
    var s = String(raw || "").trim();
    if (!s) return null;
    try {
      var u = new URL(s);
      var host = u.hostname.toLowerCase();
      if (host.charAt(0) === "[") host = host.slice(1, -1);
      return {
        scheme: u.protocol.replace(":", ""),
        host: host,
        port: u.port ? Number(u.port) : null,
        path: u.pathname || "/",
        search: u.search || ""
      };
    } catch (e) { return null; }
  }
  function effectivePort(t) { return t.port || (t.scheme === "https" ? 443 : 80); }
  function isLoopback(host) {
    return host === "localhost" || host === "::1" || host === "0.0.0.0" || host === "::" || host === "::ffff:127.0.0.1" || /^127\.\d+\.\d+\.\d+$/.test(host);
  }
  function isPrivate(host) {
    if (isLoopback(host)) return true;
    var m = /^(\d+)\.(\d+)\.(\d+)\.(\d+)$/.exec(host);
    if (!m) return false;
    var a = +m[1], b = +m[2];
    return a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168);
  }
  function classifyTarget(raw) {
    var t = parseUrl(raw);
    if (!t) return { ok: false, code: "invalid", message: "올바른 URL이 아닙니다 (예: https://api.example.com/v1)." };
    if (t.scheme !== "https" && t.scheme !== "http") return { ok: false, code: "scheme", target: t, message: "https:// 또는 http:// 대상만 지원합니다." };
    if (isLoopback(t.host) && effectivePort(t) === DAEMON_PORT) {
      return { ok: false, code: "daemon_port", target: t, message: "Werkschaft 데몬 자체 루프백 포트(:" + DAEMON_PORT + ")는 항상 차단됩니다." };
    }
    if (t.search) return { ok: false, code: "query_in_target", target: t, message: "대상 범위에는 쿼리 문자열을 넣을 수 없습니다 (경로 접두사까지만)." };
    if (t.scheme === "https") return { ok: true, code: "https", target: t };
    if (isPrivate(t.host)) return { ok: true, code: "http_private", needs_optin: true, target: t, loopback: isLoopback(t.host) };
    return { ok: false, code: "https_required", target: t, message: "공개 도메인은 관리형 인증에 https://가 필수입니다. http:// 평문은 localhost · 127.0.0.1 · 사설망(RFC1918) IP에만 허용됩니다." };
  }
  function targetFromUrl(raw) {
    var t = parseUrl(raw);
    if (!t) return null;
    var p = t.path.replace(/\/+$/, "") || "/";
    return { scheme: t.scheme, host: t.host, port: t.port, path_prefix: p };
  }
  function formatTarget(t) {
    if (!t) return "";
    return t.scheme + "://" + t.host + (t.port ? ":" + t.port : "") + (t.path_prefix === "/" ? "/" : t.path_prefix);
  }
  function domainOf(t) { return t.host + (t.port ? ":" + t.port : ""); }
  function mapGitHost(provider, gitHost) {
    var h = String(gitHost || "").trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/+$/, "");
    if (!h) return null;
    if (provider === "github") {
      if (h === "github.com") return { git_host: h, api_url: "https://api.github.com/", kind: "github.com" };
      return { git_host: h, api_url: "https://" + h + "/api/v3", kind: "GHE" };
    }
    return { git_host: h, api_url: "https://" + h + "/api/v4", kind: h === "gitlab.com" ? "gitlab.com" : "self-hosted" };
  }
  function slotMatches(slot, t) {
    var s = slot.target;
    if (s.scheme !== t.scheme || s.host !== t.host || effectivePort(s) !== effectivePort(t)) return false;
    if (s.path_prefix === "/") return true;
    return t.path === s.path_prefix || t.path.indexOf(s.path_prefix + "/") === 0;
  }
  function injectionText(slot, masked) {
    var sec = masked ? "••••••••" : "‹시크릿›";
    var inj = slot.injection || {};
    switch (slot.auth_method) {
      case "bearer": return "Authorization: Bearer " + sec;
      case "header": return (inj.name || "X-Api-Key") + ": " + (inj.prefix || "") + sec;
      case "basic": return "Authorization: Basic " + (masked ? "••••••••" : "‹base64(" + (inj.username || "user") + ":비밀번호)›");
      case "query": return "?" + (inj.name || "api_key") + "=" + sec + "  · URL 마스킹";
      case "oauth2_client_credentials": return "Authorization: Bearer " + (masked ? "••••••••" : "‹액세스 토큰›") + "  · 토큰 엔드포인트 자동 발급";
      case "oauth2_device":
      case "oauth2_pkce": return "Authorization: Bearer " + (masked ? "••••••••" : "‹액세스 토큰›") + "  · refresh 자동 갱신";
      default: return sec;
    }
  }

  // ---------------------------------------------------------------------------
  // Adapter plumbing: latency, envelopes, events, redacted call log.
  // ---------------------------------------------------------------------------
  var db = seed(Date.now());
  var listeners = [];
  var logListeners = [];
  var callLog = [];
  var failNext = null;
  var logSeq = 0;

  function clone(v) { return v === undefined ? undefined : JSON.parse(JSON.stringify(v)); }
  function ApiError(code, message, status, details) {
    this.code = code; this.message = message; this.status = status || 400; this.details = details;
  }
  function err(code, message, status, details) { throw new ApiError(code, message, status, details); }
  function emit(type, payload) {
    var ev = { type: type, payload: clone(payload), at: Date.now() };
    setTimeout(function () { listeners.slice().forEach(function (fn) { try { fn(ev); } catch (e) { /* view error */ } }); }, 0);
  }
  var SECRET_KEYS = { secret: 1, password: 1, client_secret: 1, token: 1, value: 1 };
  function redactBody(v) {
    if (v == null || typeof v !== "object") return v;
    if (Array.isArray(v)) return v.map(redactBody);
    var out = {};
    for (var k in v) {
      if (k === "secret" && v[k] && typeof v[k] === "object") out[k] = "[redacted · 로그 미기록]";
      else if (SECRET_KEYS[k] && typeof v[k] === "string" && v[k]) out[k] = "[redacted]";
      else out[k] = redactBody(v[k]);
    }
    return out;
  }
  function notifyLog() {
    logListeners.slice().forEach(function (fn) { try { fn(callLog.slice()); } catch (e) { /* view */ } });
  }
  function pushLog(entry) {
    callLog.unshift(entry);
    if (callLog.length > 60) callLog.length = 60;
    notifyLog();
  }
  function call(method, path, body, handler, ms) {
    var entry = { id: ++logSeq, at: Date.now(), method: method, path: path, body: redactBody(clone(body)), status: "…" };
    pushLog(entry);
    return new Promise(function (resolve) {
      setTimeout(function () {
        var res;
        if (failNext && method !== "GET") {
          var f = failNext; failNext = null;
          res = { ok: false, error: { code: f.code, message: f.message, status: f.status } };
        } else {
          try { res = { ok: true, data: handler() }; }
          catch (e) {
            if (e instanceof ApiError) res = { ok: false, error: { code: e.code, message: e.message, status: e.status, details: e.details } };
            else res = { ok: false, error: { code: "internal", message: String(e && e.message || e), status: 500 } };
          }
        }
        entry.status = res.ok ? (method === "POST" ? 201 : 200) : res.error.status;
        entry.error = res.ok ? undefined : res.error.code;
        notifyLog();
        resolve(clone(res));
      }, ms == null ? (method === "GET" ? 90 : 260) : ms);
    });
  }

  // ---------------------------------------------------------------------------
  // Domain helpers
  // ---------------------------------------------------------------------------
  function findSlot(id) { for (var i = 0; i < db.slots.length; i++) if (db.slots[i].id === id) return db.slots[i]; return null; }
  function findReq(id) { for (var i = 0; i < db.requests.length; i++) if (db.requests[i].id === id) return db.requests[i]; return null; }
  function sameDomainSlots(slot) {
    return db.slots.filter(function (s) { return s.id !== slot.id && s.target.host === slot.target.host && effectivePort(s.target) === effectivePort(slot.target) && s.target.scheme === slot.target.scheme; });
  }
  function decorate(slot) {
    var s = clone(slot);
    s.target_url = formatTarget(slot.target);
    s.domain = domainOf(slot.target);
    s.same_domain_slots = sameDomainSlots(slot).map(function (o) { return o.slot; });
    s.granted_sessions = Object.keys(db.sessions).filter(function (k) { return k !== "draft" && db.sessions[k].granted.indexOf(slot.id) >= 0; }).map(function (k) { return db.sessions[k].label; });
    return s;
  }
  function slotView(s) { return { id: s.id, domain: domainOf(s.target), slot: s.slot, alias: s.alias || "", auth_method: s.auth_method, injection: clone(s.injection), target_url: formatTarget(s.target), visibility: s.visibility, git_host: s.git_host || null }; }
  function sessionView(sess) {
    return { id: sess.id, label: sess.label, harness: sess.harness, top_level: sess.top_level, draft: !!sess.draft, controls: clone(sess.controls), granted_slots: sess.granted.slice() };
  }
  function mailboxFor(req, status, slot) {
    var p = req.proposal, t = slot ? slot.target : targetFromUrl(p.target_url);
    return {
      kind: "http_auth.secret_request.resolved",
      request_id: req.id,
      status: status,
      domain: t ? domainOf(t) : "",
      slot: slot ? slot.slot : p.slot,
      auth_method: slot ? slot.auth_method : p.auth_method
    };
  }
  function nonce() {
    var a = "";
    for (var i = 0; i < 4; i++) a += Math.floor(Math.random() * 0x10000).toString(16).padStart(4, "0");
    return a;
  }

  // ---------------------------------------------------------------------------
  // Public adapter surface
  // ---------------------------------------------------------------------------
  var api = {
    DAEMON_PORT: DAEMON_PORT,
    rules: { parseUrl: parseUrl, classifyTarget: classifyTarget, targetFromUrl: targetFromUrl, formatTarget: formatTarget, mapGitHost: mapGitHost, injectionText: injectionText, isPrivate: isPrivate, domainOf: domainOf },

    subscribe: function (fn) { listeners.push(fn); return function () { listeners = listeners.filter(function (f) { return f !== fn; }); }; },
    subscribeLog: function (fn) { logListeners.push(fn); fn(callLog.slice()); return function () { logListeners = logListeners.filter(function (f) { return f !== fn; }); }; },

    // GET /api/http-auth/slots — metadata only; secrets are never returned.
    listSlots: function () {
      return call("GET", "/api/http-auth/slots", null, function () {
        var slots = db.slots.slice().sort(function (a, b) {
          return (a.visibility === "default-shared" ? 0 : 1) - (b.visibility === "default-shared" ? 0 : 1) || a.target.host.localeCompare(b.target.host) || a.slot.localeCompare(b.slot);
        }).map(decorate);
        return { slots: slots, store: { cipher: "AES-256-GCM", keyring: "secret-keyring.json", purpose: "PurposeHTTPAuth", file_mode: "0600", separate_from: "credentials.json" } };
      });
    },

    // POST /api/http-auth/registrations — opens a human-click registration session.
    // Issues a single-use nonce bound to (request_id | slot_id) that save must echo.
    openRegistration: function (args) {
      args = args || {};
      return call("POST", "/api/http-auth/registrations", args, function () {
        var ctx = { mode: args.mode || "user-new", daemon_port: DAEMON_PORT };
        if (args.request_id) {
          var req = findReq(args.request_id);
          if (!req) err("request_not_found", "요청을 찾을 수 없습니다.", 404);
          if (req.status !== "pending") err("request_resolved", "이미 처리된 요청입니다.", 409);
          ctx.request = clone(req);
          if (req.kind === "mutation") {
            var ex = findSlot(req.target_slot_id);
            ctx.existing = ex ? decorate(ex) : null;
          }
        }
        if (args.slot_id) {
          var s = findSlot(args.slot_id);
          if (!s) err("slot_not_found", "슬롯을 찾을 수 없습니다.", 404);
          if (s.provider_ref) err("linked_slot_readonly", "LLM 제공자 자격 증명에 연결된 슬롯은 여기서 편집할 수 없습니다.", 409);
          ctx.existing = decorate(s);
        }
        var n = nonce();
        db.nonces[n] = { request_id: args.request_id || null, slot_id: args.slot_id || null, issued_at: Date.now() };
        ctx.nonce = n;
        return ctx;
      }, 140);
    },

    // POST /api/http-auth/slots (create) | PUT /api/http-auth/slots/{id} (update).
    // body.secret is consumed and discarded — never stored, echoed, or logged.
    saveSlot: function (body) {
      var path = body.slot_id ? "/api/http-auth/slots/" + body.slot_id : "/api/http-auth/slots";
      return call(body.slot_id ? "PUT" : "POST", path, body, function () {
        var n = db.nonces[body.nonce];
        if (!n) err("nonce_invalid", "등록 세션이 만료되었거나 위조되었습니다. 모달을 다시 열어 주세요.", 403);
        if ((n.request_id || null) !== (body.request_id || null) || (n.slot_id || null) !== (body.slot_id || null)) err("nonce_mismatch", "등록 세션 대상이 일치하지 않습니다.", 403);
        if (!body.trusted_click) err("untrusted_click", "사람의 직접 클릭(isTrusted)만 저장할 수 있습니다.", 403);
        var p = body.profile || {};
        var cls = classifyTarget(p.target_url);
        if (!cls.ok) err(cls.code, cls.message, 422);
        if (cls.code === "http_private" && !p.http_plaintext_optin) err("http_optin_required", "내부망 http:// 대상은 평문 전송 경고 확인이 필요합니다.", 422);
        if (!/^[a-z0-9][a-z0-9-]{0,31}$/.test(p.slot || "")) err("slot_invalid", "슬롯 이름은 소문자·숫자·하이픈 1–32자입니다.", 422);
        var target = targetFromUrl(p.target_url);
        var req = body.request_id ? findReq(body.request_id) : null;
        if (req && req.status !== "pending") err("request_resolved", "이미 처리된 요청입니다.", 409);
        var existing = body.slot_id ? findSlot(body.slot_id) : (req && req.kind === "mutation" ? findSlot(req.target_slot_id) : null);
        if (existing && existing.provider_ref) err("linked_slot_readonly", "연결된 OpenRouter 슬롯은 수정할 수 없습니다.", 409);
        if (req && req.kind === "mutation") {
          if (!body.confirm_mutation) err("mutation_unconfirmed", "기존 슬롯 변경은 사용자 재확인이 필요합니다.", 409);
          if (body.keep_secret && !body.confirm_secret_reuse) err("secret_reuse_unconfirmed", "기존 시크릿을 새 대상으로 보내려면 별도 동의가 필요합니다.", 409);
        }
        if (!existing) {
          var dup = db.slots.filter(function (s) { return s.target.host === target.host && effectivePort(s.target) === effectivePort(target) && s.slot === p.slot; })[0];
          if (dup) err("slot_exists", "같은 도메인에 '" + p.slot + "' 슬롯이 이미 있습니다.", 409);
        }
        var secretFields = 0, secretStrings = [];
        if (body.secret && typeof body.secret === "object") {
          for (var k in body.secret) if (body.secret[k]) { secretFields++; secretStrings.push(String(body.secret[k])); }
        }
        var grant = p.oauth_grant_id ? db.grants[p.oauth_grant_id] : null;
        if (p.oauth_grant_id && !grant) err("grant_not_found", "OAuth 승인 정보가 만료되었습니다. 다시 로그인해 주세요.", 410);
        var interactive = p.auth_method === "oauth2_device" || p.auth_method === "oauth2_pkce";
        if (interactive && !grant && !(existing && existing.oauth && existing.auth_method === p.auth_method)) err("grant_required", "브라우저 로그인을 먼저 완료해 주세요.", 422);
        var needsSecret = !interactive && (!existing || body.replace_secret);
        if (needsSecret && !secretFields && !(existing && body.keep_secret)) err("secret_required", "시크릿이 필요합니다.", 422);

        var now = Date.now();
        var slot = existing || { id: "slt_" + (++db.seq), created_at: now };
        slot.target = target;
        slot.slot = p.slot;
        slot.alias = p.alias || "";
        slot.auth_method = p.auth_method;
        slot.injection = clone(p.injection);
        slot.visibility = p.visibility === "default-shared" ? "default-shared" : "explicit-grant";
        slot.git_host = p.git_host || undefined;
        slot.forge = p.forge || undefined;
        slot.http_plaintext_optin = cls.code === "http_private" ? true : undefined;
        slot.client = p.client ? clone(p.client) : undefined;
        slot.cache = p.auth_method === "oauth2_client_credentials" ? { state: "cold", refresh_skew_s: 60, single_flight: true, bound: 64 } : undefined;
        if (grant) {
          slot.secret = { state: "oauth" };
          slot.oauth = { provider: grant.provider, flow: grant.flow, account: grant.account, scopes: grant.scopes.slice(), expires_at: now + (grant.flow === "device" ? 8 : 2) * HOUR, refresh_token: true, self_hosted: grant.self_hosted, token_endpoint: grant.token_endpoint };
          delete db.grants[p.oauth_grant_id];
        } else if (!interactive) {
          slot.oauth = undefined;
          if (secretFields || !slot.secret || slot.secret.state !== "set") slot.secret = { state: "set" };
        }
        slot.updated_at = now;
        if (!existing) db.slots.push(slot);
        delete db.nonces[body.nonce];

        if (body.grant_session_id && db.sessions[body.grant_session_id] && slot.visibility === "explicit-grant") {
          var g = db.sessions[body.grant_session_id].granted;
          if (g.indexOf(slot.id) < 0) g.push(slot.id);
          emit("sessions", null);
        }
        var out = { slot: decorate(slot) };
        if (req) {
          req.status = "saved";
          var mb = mailboxFor(req, "saved", slot);
          var mbJson = JSON.stringify(mb);
          var leaked = secretStrings.filter(function (s) { return s && mbJson.indexOf(s) >= 0; }).length;
          req.outcome = { at: now, mailbox: mb, leak_check: { secret_fields_received: secretFields, secret_bytes_in_mailbox: leaked ? -1 : 0 } };
          out.request = clone(req);
          emit("requests", { id: req.id, status: "saved" });
        }
        secretStrings.length = 0;
        emit("slots", { id: slot.id, op: existing ? "update" : "create" });
        return out;
      }, 420);
    },

    // DELETE /api/http-auth/slots/{id}
    deleteSlot: function (id) {
      return call("DELETE", "/api/http-auth/slots/" + id, null, function () {
        var s = findSlot(id);
        if (!s) err("slot_not_found", "슬롯을 찾을 수 없습니다.", 404);
        if (s.provider_ref) err("linked_slot_readonly", "연결된 OpenRouter 슬롯은 LLM 제공자 자격 증명에서 관리합니다.", 409);
        db.slots = db.slots.filter(function (x) { return x.id !== id; });
        Object.keys(db.sessions).forEach(function (k) { db.sessions[k].granted = db.sessions[k].granted.filter(function (g) { return g !== id; }); });
        emit("slots", { id: id, op: "delete" });
        emit("sessions", null);
        return { deleted: id };
      });
    },

    // GET /api/http-auth/requests — async top-level-lead registration requests.
    listRequests: function () {
      return call("GET", "/api/http-auth/requests", null, function () {
        return db.requests.slice().sort(function (a, b) { return b.created_at - a.created_at; }).map(function (r) {
          var c = clone(r);
          if (r.kind === "mutation") { var ex = findSlot(r.target_slot_id); c.existing = ex ? slotView(ex) : null; }
          return c;
        });
      });
    },

    // POST /api/http-auth/requests/{id}/reject
    rejectRequest: function (id) {
      return call("POST", "/api/http-auth/requests/" + id + "/reject", null, function () {
        var r = findReq(id);
        if (!r) err("request_not_found", "요청을 찾을 수 없습니다.", 404);
        if (r.status !== "pending") err("request_resolved", "이미 처리된 요청입니다.", 409);
        r.status = "cancelled";
        r.outcome = { at: Date.now(), mailbox: mailboxFor(r, "cancelled", null), leak_check: { secret_fields_received: 0, secret_bytes_in_mailbox: 0 } };
        emit("requests", { id: id, status: "cancelled" });
        return clone(r);
      });
    },

    // MCP-side simulation: a top-level lead calls the registration tool; returns pending immediately.
    simulateLeadRequest: function () {
      return call("POST", "/mcp/http_auth.request_secret (모의 리드)", { from: "top-level lead" }, function () {
        var t = REQUEST_TEMPLATES[db.templateIx % REQUEST_TEMPLATES.length];
        db.templateIx++;
        var sess = db.sessions[t.requester];
        var prop = clone(t.proposal);
        if (t.kind === "new") {
          var tgt = targetFromUrl(prop.target_url), base = prop.slot, i = 2;
          while (db.slots.some(function (s) { return s.target.host === tgt.host && s.slot === prop.slot; }) || db.requests.some(function (r) { return r.status === "pending" && r.proposal.slot === prop.slot; })) prop.slot = base + "-" + (i++);
        }
        if (t.kind === "mutation" && !findSlot(t.target_slot_id)) err("slot_not_found", "변경 대상 슬롯이 없습니다 (상태 초기화 후 다시 시도).", 404);
        var r = { id: "req_" + (++db.seq), kind: t.kind, target_slot_id: t.target_slot_id, requester: { session_id: sess.id, label: sess.label, harness: sess.harness, top_level: true }, created_at: Date.now(), status: "pending", proposal: prop, reason: t.reason };
        db.requests.push(r);
        emit("requests", { id: r.id, status: "pending", arrived: true });
        return { status: "pending", request_id: r.id };
      }, 180);
    },

    // MCP-side simulation: delegated child worker — refused, no card is created.
    simulateChildWorkerRequest: function () {
      return call("POST", "/mcp/http_auth.request_secret (하위 워커)", { from: "delegated child worker" }, function () {
        err("top_level_only", "시크릿 등록 요청은 최상위 리드만 호출할 수 있습니다 (하위 워커 거부).", 403);
      }, 160);
    },

    // Interactive OAuth2 — tokens stay daemon-side; the browser only ever sees grant_id.
    startDeviceFlow: function (args) {
      return call("POST", "/api/http-auth/oauth/device/start", args, function () {
        var m = mapGitHost("github", args.git_host);
        if (!m) err("git_host_required", "GitHub 호스트를 입력하세요.", 422);
        var id = "dev_" + (++db.seq);
        var code = "WDJB-" + String.fromCharCode(65 + Math.floor(Math.random() * 26)) + "M" + String.fromCharCode(65 + Math.floor(Math.random() * 26)) + "T";
        db.flows[id] = { kind: "device", state: "pending", git_host: m.git_host, scopes: args.scopes || [], expires_at: Date.now() + 15 * MIN };
        return { flow_id: id, user_code: code, verification_uri: (m.git_host === "github.com" ? "github.com" : m.git_host) + "/login/device", expires_in: 900, interval: 5 };
      });
    },
    startPkceFlow: function (args) {
      return call("POST", "/api/http-auth/oauth/pkce/start", args, function () {
        var m = mapGitHost("gitlab", args.git_host);
        if (!m) err("git_host_required", "GitLab 호스트를 입력하세요.", 422);
        if (!args.client_id) err("client_id_required", "GitLab 애플리케이션 ID가 필요합니다.", 422);
        var id = "pkce_" + (++db.seq);
        db.flows[id] = { kind: "pkce", state: "pending", git_host: m.git_host, scopes: args.scopes || [], expires_at: Date.now() + 10 * MIN };
        return { flow_id: id, authorize_host: m.git_host, code_challenge_method: "S256", callback: "http://127.0.0.1:" + DAEMON_PORT + "/auth/http-oauth/callback" };
      });
    },
    pollFlow: function (flowId) {
      return call("GET", "/api/http-auth/oauth/flows/" + flowId, null, function () {
        var f = db.flows[flowId];
        if (!f) err("flow_not_found", "로그인 흐름이 만료되었습니다.", 410);
        if (f.state !== "authorized") return { state: Date.now() > f.expires_at ? "expired" : "pending" };
        return { state: "authorized", grant_id: f.grant_id, account: "@ws-demo", scopes: f.scopes, git_host: f.git_host };
      }, 120);
    },

    // Session Controls — live sessions and the new-session draft ("draft").
    listSessions: function () {
      return call("GET", "/api/sessions/controls", null, function () {
        return Object.keys(db.sessions).map(function (k) { return sessionView(db.sessions[k]); });
      });
    },
    setSessionControl: function (sessionId, key, value) {
      return call("PATCH", "/api/sessions/" + sessionId + "/controls", { key: key, value: value }, function () {
        var s = db.sessions[sessionId];
        if (!s) err("session_not_found", "세션이 없습니다.", 404);
        s.controls[key] = value;
        emit("sessions", { id: sessionId });
        return sessionView(s);
      }, 160);
    },
    setSlotGrant: function (sessionId, slotId, granted) {
      return call("PATCH", "/api/sessions/" + sessionId + "/curl-slots", { slot_id: slotId, granted: granted }, function () {
        var s = db.sessions[sessionId], slot = findSlot(slotId);
        if (!s || !slot) err("not_found", "세션 또는 슬롯이 없습니다.", 404);
        if (slot.visibility !== "explicit-grant") err("not_explicit", "default-shared 슬롯은 세션별 선택 대상이 아닙니다.", 422);
        s.granted = s.granted.filter(function (g) { return g !== slotId; });
        if (granted) s.granted.push(slotId);
        emit("sessions", { id: sessionId });
        return sessionView(s);
      }, 140);
    },

    // ws/curl dry-run resolution (what the daemon would decide; no network I/O).
    simulateCurl: function (args) {
      return call("POST", "/mcp/ws_curl (dry-run)", args, function () {
        var s = db.sessions[args.session_id];
        if (!s) err("session_not_found", "세션이 없습니다.", 404);
        var raw = String(args.url || "").trim();
        var u = parseUrl(raw);
        if (!u || (u.scheme !== "http" && u.scheme !== "https")) return { decision: "error", code: "invalid_url", title: "URL 오류", detail: "http(s) URL을 입력하세요." };
        var shown = redactUrl(raw);
        if (isLoopback(u.host) && effectivePort(u) === DAEMON_PORT) return { decision: "blocked", code: "daemon_self_port", title: "차단 · 데몬 자체 포트", detail: "Werkschaft 데몬 루프백 포트(:" + DAEMON_PORT + ")는 dial/proxy 경로 모두에서 차단됩니다.", request_line: "GET " + shown };
        if (!s.controls.curlAccess) return { decision: "blocked", code: "curl_access_disabled", title: "거부 · curl_access 꺼짐", detail: "이 세션은 ws/curl 권한이 없습니다. 세션 제어에서 curl 접근을 켜세요.", request_line: "GET " + shown };
        var cands = db.slots.filter(function (sl) { return slotMatches(sl, u); });
        if (!cands.length) return { decision: "plain", code: "no_managed_auth", title: "인증 없이 전송", detail: "이 URL과 일치하는 관리형 인증 슬롯이 없습니다. 자격 증명 주입 없이 그대로 요청합니다.", request_line: "GET " + shown };
        var visible = cands.filter(function (sl) { return sl.visibility === "default-shared" || s.granted.indexOf(sl.id) >= 0; });
        var pick = null;
        if (args.slot) {
          pick = cands.filter(function (sl) { return sl.slot === args.slot || (sl.alias && sl.alias === args.slot); })[0];
          if (!pick) return { decision: "fail", code: "slot_not_found", title: "실패 (fail-closed) · 슬롯 없음", detail: "'" + args.slot + "' 슬롯이 이 도메인에 없습니다.", request_line: "GET " + shown, candidates: cands.map(function (c) { return c.slot; }) };
          if (visible.indexOf(pick) < 0) return { decision: "fail", code: "slot_not_granted", title: "실패 (fail-closed) · 슬롯 미허용", detail: "'" + pick.slot + "' 슬롯은 명시 허용(explicit-grant) 슬롯이며 이 세션에 허용되지 않았습니다.", request_line: "GET " + shown };
        } else {
          if (!visible.length) return { decision: "fail", code: "slot_not_granted", title: "실패 (fail-closed) · 슬롯 미허용", detail: cands.map(function (c) { return c.slot; }).join(", ") + " 슬롯이 존재하지만 이 세션에 허용되지 않았습니다. 인증 없이 몰래 보내지 않고 실패합니다.", request_line: "GET " + shown };
          if (visible.length > 1) return { decision: "ambiguous", code: "ambiguous_slot", title: "실패 (fail-closed) · 슬롯 모호", detail: "허용된 슬롯 " + visible.length + "개가 같은 대상과 일치합니다. slot 인자로 하나를 지정하세요.", request_line: "GET " + shown, candidates: visible.map(function (c) { return c.slot; }) };
          pick = visible[0];
        }
        return {
          decision: "inject", code: "injected", title: "자격 증명 주입", slot: pick.slot, alias: pick.alias || "", auth_method: pick.auth_method, visibility: pick.visibility,
          detail: (pick.visibility === "default-shared" ? "기본 공유 슬롯" : "명시 허용 슬롯") + " '" + pick.slot + "'을(를) 사용합니다." + (pick.target.scheme === "http" ? " (내부망 http 평문 opt-in 슬롯)" : ""),
          injection: injectionText(pick, true),
          request_line: "GET " + (pick.auth_method === "query" ? redactUrl(raw + (raw.indexOf("?") >= 0 ? "&" : "?") + pick.injection.name + "=SECRET") : shown),
          redirect: "3xx 응답은 그대로 반환 (자격 증명을 실어 따라가지 않음)"
        };
      }, 200);
    },

    debug: {
      failNextWrite: function () { failNext = { code: "store_unavailable", message: "암호화 저장소에 쓸 수 없습니다 (키링 봉투 해제 실패 · 기존 데이터는 덮어쓰지 않음).", status: 503 }; },
      approveFlow: function (flowId) {
        var f = db.flows[flowId];
        if (!f || f.state !== "pending") return false;
        var gid = "grant_" + (++db.seq);
        f.state = "authorized"; f.grant_id = gid;
        db.grants[gid] = { provider: f.kind === "device" ? "github" : "gitlab", flow: f.kind, account: "@ws-demo", scopes: f.scopes.slice(), self_hosted: f.kind === "pkce" && f.git_host !== "gitlab.com", token_endpoint: f.kind === "device" ? "https://" + f.git_host + "/login/oauth/access_token" : "https://" + f.git_host + "/oauth/token" };
        return true;
      },
      reset: function () {
        db = seed(Date.now()); failNext = null;
        emit("slots", null); emit("requests", null); emit("sessions", null);
      }
    }
  };

  function redactUrl(raw) {
    return String(raw).replace(/([?&](?:api_key|token|access_token|key|secret|sig)=)[^&#]*/gi, "$1••••");
  }
  api.rules.redactUrl = redactUrl;

  root.WsHttpAuthApi = api;
})(typeof window !== "undefined" ? window : globalThis);
