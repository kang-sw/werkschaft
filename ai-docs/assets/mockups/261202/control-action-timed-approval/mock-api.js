/* ==========================================================================
   Mock API Adapter Layer (mock-api.js)
   Mirrors Werkschaft daemon control-action approval & TTL grant endpoints:
     - POST /api/daemon/bridge-reply  ({ request_id, nonce, tab_id, decision, ttl_sec })
     - GET  /api/daemon/grants
     - POST /api/daemon/grants/revoke ({ grant_id? | all?: true })
   Decoupled from DOM/view code so app.js can port cleanly to live fetch().
   ========================================================================== */

(function (global) {
  "use strict";

  var seq = 1;
  function nextId(prefix) {
    seq += 1;
    return prefix + "-" + String(seq).padStart(3, "0");
  }

  var SINGLE_PRESETS = {
    curl: {
      tool: "daemon.curl",
      kind: "curl",
      method: "POST",
      path: "/api/config/set",
      badge: "POST /api/config/set",
      scope: "daemon.curl · POST /api/config",
      scopeLabel: "설정 API 저장",
      summary: "대시보드 설정값 ui.theme을 'dark'로 저장합니다.",
      expires_in_ms: 118000
    },
    ui: {
      tool: "daemon.ui",
      kind: "ui",
      action: "click_ref",
      badge: "daemon.ui · click_ref",
      scope: "daemon.ui · click_ref",
      scopeLabel: "화면 요소 클릭",
      summary: "설정 패널의 '다크 테마 적용' 버튼(ref: #btn-theme-dark)을 클릭합니다.",
      expires_in_ms: 118000
    },
    mcp: {
      tool: "companion-work",
      kind: "mcp",
      action: "mailbox.send",
      badge: "mcp · mailbox.send",
      scope: "mcp · mailbox.send",
      scopeLabel: "리드 세션 메일 발송",
      summary: "리드 세션(lead@devenv)으로 설정 변경 결과를 보고합니다.",
      expires_in_ms: 118000
    }
  };

  function buildSingleRequest(variant, expiresOverrideMs) {
    var preset = SINGLE_PRESETS[variant] || SINGLE_PRESETS.curl;
    var expiresMs = typeof expiresOverrideMs === "number" ? expiresOverrideMs : preset.expires_in_ms;
    return {
      request_id: nextId("req"),
      nonce: nextId("nonce"),
      tab_id: "tab-demo-main",
      mode: "single",
      tool: preset.tool,
      kind: preset.kind,
      method: preset.method || "",
      path: preset.path || "",
      action: preset.action || "",
      badge: preset.badge,
      scope: preset.scope,
      scope_label: preset.scopeLabel,
      summary: preset.summary,
      expires_in_ms: expiresMs,
      deadline: Date.now() + expiresMs
    };
  }

  function buildBundleRequest() {
    var expiresMs = 118000;
    return {
      request_id: nextId("req-bundle"),
      nonce: nextId("nonce"),
      tab_id: "tab-demo-main",
      mode: "bundle",
      tool: "daemon.request_permission",
      requested_ttl_sec: 900,
      shorter_ttl_sec: 300,
      reason: "대시보드 설정을 열고 테마를 변경한 뒤 결과를 리드 세션에 보고합니다.",
      scopes: [
        { scope: "daemon.ui · click_ref", kind: "ui", label: "화면 요소 클릭" },
        { scope: "daemon.ui · fill_ref", kind: "ui", label: "입력 필드 작성" },
        { scope: "daemon.curl · POST /api/config", kind: "curl", label: "설정 API 저장" },
        { scope: "mcp · mailbox.send", kind: "mcp", label: "리드 세션 메일 발송" }
      ],
      expires_in_ms: expiresMs,
      deadline: Date.now() + expiresMs
    };
  }

  function createMockDaemonApi() {
    var state = {
      activeRequest: null,
      queue: [],
      grants: []
    };
    var listeners = [];

    function snapshot() {
      return {
        active_request: state.activeRequest ? Object.assign({}, state.activeRequest) : null,
        queue_count: state.queue.length,
        queue: state.queue.map(function (q) { return Object.assign({}, q); }),
        active_grants: state.grants.map(function (g) { return Object.assign({}, g); })
      };
    }

    function emit(eventType, detail) {
      var snap = snapshot();
      listeners.forEach(function (fn) {
        try {
          fn(eventType, snap, detail || {});
        } catch (err) {
          console.error("[mock-api] listener error:", err);
        }
      });
    }

    function upsertGrant(scope, kind, label, ttlSec, source) {
      var now = Date.now();
      var expiresAt = now + ttlSec * 1000;
      var existing = state.grants.find(function (g) { return g.scope === scope; });
      if (existing) {
        existing.expires_at = Math.max(existing.expires_at, expiresAt);
        existing.ttl_sec = ttlSec;
        existing.source = source;
        return existing;
      }
      var item = {
        grant_id: nextId("grant"),
        scope: scope,
        kind: kind || "curl",
        label: label || scope,
        source: source,
        ttl_sec: ttlSec,
        created_at: now,
        expires_at: expiresAt
      };
      state.grants.push(item);
      return item;
    }

    function hasActiveGrantFor(scope) {
      var now = Date.now();
      return state.grants.some(function (g) {
        return g.scope === scope && g.expires_at > now;
      });
    }

    function pruneExpired() {
      var now = Date.now();
      var changed = false;
      var beforeGrants = state.grants.length;
      state.grants = state.grants.filter(function (g) { return g.expires_at > now; });
      if (state.grants.length !== beforeGrants) {
        changed = true;
      }
      if (state.activeRequest && state.activeRequest.deadline <= now) {
        var expiredReq = state.activeRequest;
        state.activeRequest = state.queue.length ? state.queue.shift() : null;
        changed = true;
        emit("request_expired", { expired: expiredReq });
        return true;
      }
      if (changed) {
        emit("grants_expired", {});
      }
      return changed;
    }

    function delay(ms) {
      return new Promise(function (resolve) {
        setTimeout(resolve, ms);
      });
    }

    function bridgeReply(payload) {
      return delay(110).then(function () {
        if (!state.activeRequest || state.activeRequest.request_id !== payload.request_id || state.activeRequest.nonce !== payload.nonce) {
          return {
            ok: false,
            status: 409,
            error: "stale_request",
            snapshot: snapshot()
          };
        }

        var req = state.activeRequest;
        var decision = payload.decision;
        var ttlSec = Number(payload.ttl_sec) || 0;
        var grantedScopes = [];
        var autoApproved = [];

        if (decision === "approve" && ttlSec > 0) {
          var mins = Math.round(ttlSec / 60);
          if (req.mode === "bundle" && Array.isArray(req.scopes)) {
            req.scopes.forEach(function (s) {
              upsertGrant(s.scope, s.kind, s.label, ttlSec, "일괄 " + mins + "분 승인");
              grantedScopes.push(s.scope);
            });
          } else {
            upsertGrant(req.scope, req.kind, req.scope_label, ttlSec, "개별 " + mins + "분 승인");
            grantedScopes.push(req.scope);
          }
        }

        // Advance queue, automatically approving any queued items now covered by TTL grants.
        var nextReq = null;
        while (state.queue.length > 0) {
          var cand = state.queue.shift();
          if (cand.mode === "single" && hasActiveGrantFor(cand.scope)) {
            autoApproved.push(cand);
          } else {
            nextReq = cand;
            break;
          }
        }
        state.activeRequest = nextReq;

        var result = {
          ok: true,
          status: 200,
          request_id: req.request_id,
          decision: decision,
          ttl_sec: ttlSec,
          granted_scopes: grantedScopes,
          auto_approved: autoApproved,
          resolved_request: req,
          snapshot: snapshot()
        };
        emit("bridge_reply", result);
        return result;
      });
    }

    function getGrants() {
      pruneExpired();
      return Promise.resolve({
        ok: true,
        status: 200,
        grants: snapshot().active_grants
      });
    }

    function revokeGrants(payload) {
      return delay(75).then(function () {
        var req = payload || {};
        var revoked = [];
        if (req.all) {
          revoked = state.grants.slice();
          state.grants = [];
        } else if (req.grant_id) {
          var next = [];
          state.grants.forEach(function (g) {
            if (g.grant_id === req.grant_id) revoked.push(g);
            else next.push(g);
          });
          state.grants = next;
        }
        var result = {
          ok: true,
          status: 200,
          revoked_count: revoked.length,
          revoked_scopes: revoked.map(function (g) { return g.scope; }),
          all: Boolean(req.all),
          snapshot: snapshot()
        };
        emit("grants_revoked", result);
        return result;
      });
    }

    function loadScenario(scenario, opts) {
      var options = opts || {};
      var now = Date.now();

      if (scenario === "single") {
        var variant = options.variant || "curl";
        state.activeRequest = buildSingleRequest(variant, 118000);
        state.queue = [];
        emit("scenario_loaded", { scenario: "single", variant: variant });
        return snapshot();
      }

      if (scenario === "bundle") {
        state.activeRequest = buildBundleRequest();
        state.queue = [];
        emit("scenario_loaded", { scenario: "bundle" });
        return snapshot();
      }

      if (scenario === "grants") {
        state.activeRequest = null;
        state.queue = [];
        state.grants = [
          {
            grant_id: nextId("grant"),
            scope: "daemon.ui · click_ref",
            kind: "ui",
            label: "화면 요소 클릭",
            source: "일괄 15분 승인",
            ttl_sec: 900,
            created_at: now - 18000,
            expires_at: now + 882000 // 14:42
          },
          {
            grant_id: nextId("grant"),
            scope: "daemon.curl · POST /api/config",
            kind: "curl",
            label: "설정 API 저장",
            source: "일괄 15분 승인",
            ttl_sec: 900,
            created_at: now - 18000,
            expires_at: now + 882000 // 14:42
          },
          {
            grant_id: nextId("grant"),
            scope: "mcp · mailbox.send",
            kind: "mcp",
            label: "리드 세션 메일 발송",
            source: "개별 5분 승인",
            ttl_sec: 300,
            created_at: now - 42000,
            expires_at: now + 258000 // 04:18
          }
        ];
        emit("scenario_loaded", { scenario: "grants" });
        return snapshot();
      }

      if (scenario === "queue") {
        state.activeRequest = buildSingleRequest("ui", 114000);
        state.queue = [
          buildSingleRequest("curl", 117000),
          buildSingleRequest("mcp", 119000)
        ];
        emit("scenario_loaded", { scenario: "queue" });
        return snapshot();
      }

      if (scenario === "reset") {
        state.activeRequest = null;
        state.queue = [];
        state.grants = [];
        emit("scenario_loaded", { scenario: "reset" });
        return snapshot();
      }

      return snapshot();
    }

    function subscribe(fn) {
      listeners.push(fn);
      return function unsubscribe() {
        listeners = listeners.filter(function (item) { return item !== fn; });
      };
    }

    return {
      bridgeReply: bridgeReply,
      getGrants: getGrants,
      revokeGrants: revokeGrants,
      loadScenario: loadScenario,
      pruneExpired: pruneExpired,
      snapshot: snapshot,
      subscribe: subscribe
    };
  }

  global.createMockDaemonApi = createMockDaemonApi;
})(window);
