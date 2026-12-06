/* mock-api.js — adapter layer mirroring the real contracts:
 *   GET  /api/alerts/history?filter=&limit=   -> { alerts: HistoryItem[], unread_count, armed_count, retention }
 *   POST /api/alerts/read   { ids?: string[], all?: boolean } -> { ok, unread_count }
 *   POST /api/alerts/clear  { read_only?: boolean }           -> { ok, removed }
 *   GET  /s/:id/alarms                                         -> { alarms: Alarm[] }
 *   POST /s/:id/alarms/:alarm_id/cancel                        -> { ok }
 *   SSE  user-alert  (payload = UserAlertPayload, see user-alert.ts)
 * UI code (app.js) only talks to window.MockApi; fixtures never leak into views.
 * Every call is async, has simulated latency, and can fail (setFailNext).
 */
(function () {
  "use strict";
  var MIN = 60e3, HOUR = 36e5, DAY = 864e5;
  var now = function () { return Date.now(); };
  var ago = function (ms) { return new Date(now() - ms).toISOString(); };

  var SESSIONS = {
    lead:   { id: "s-lead",  label: "리드",       workspace: "devenv", worktree: "main",              branch: "main", harness: "claude" },
    sub:    { id: "s-sub",   label: "서브 리드",   workspace: "devenv", worktree: "appraisal-scallion", branch: "impl/develop/plan-usage-slot", harness: "claude" },
    worker: { id: "s-work",  label: "워커 #3",     workspace: "devenv", worktree: "kettle-ember",       branch: "impl/develop/fix-rail-resize", harness: "codex" },
    docs:   { id: "s-docs",  label: "문서 정리",   workspace: "devenv", worktree: "main",              branch: "docs/manual-sweep", harness: "claude" }
  };

  var seq = 0;
  function item(o) {
    seq += 1;
    return Object.assign({
      alert_id: "al-" + seq, reply_id: "rp-" + seq, kind: "call_user", event: null,
      urgency: "normal", title: "", message: "", topic: "", alarm_id: "", condition: "",
      session: SESSIONS.lead, created_at: ago(MIN), read: false
    }, o);
  }

  function liveFeed() {
    return [
      item({ urgency: "alarm", title: "배포 승인이 필요합니다", message: "릴리스 브랜치 병합 전 사용자 확인이 필요합니다. 마이그레이션 2건 포함.", topic: "release-0-55-2", session: SESSIONS.sub, created_at: ago(2 * MIN) }),
      item({ kind: "user_alarm", event: "fired", urgency: "alarm", title: "예약 알람 발화", message: "조건 충족: 빌드 파이프라인 완료", condition: "CI green on impl/develop/plan-usage-slot", alarm_id: "ua-11", session: SESSIONS.sub, created_at: ago(9 * MIN) }),
      item({ title: "서브 리드 작업 완료", message: "plan-usage 현재 슬롯 하이라이트 구현을 마쳤습니다. 리뷰 대기 중입니다.", topic: "plan-usage-current-slot-highlight", session: SESSIONS.sub, created_at: ago(26 * MIN) }),
      item({ kind: "user_alarm", event: "armed", title: "예약 알람 등록", message: "30분 뒤 또는 워커 종료 시 알림", condition: "워커 #3 종료 또는 +30m", alarm_id: "ua-12", session: SESSIONS.worker, created_at: ago(31 * MIN) }),
      item({ title: "질문: 레일 최소 폭", message: "레일 최소 폭을 220px로 유지할까요? 현재 코드는 200px까지 허용합니다.", topic: "rail-width-clamp", session: SESSIONS.worker, created_at: ago(1.4 * HOUR), read: true }),
      item({ urgency: "alarm", title: "테스트 3건 실패", message: "wsdashboard 패키지에서 TestShellTopbarGrid 외 2건이 실패했습니다.", topic: "shell-topbar-grid", session: SESSIONS.worker, created_at: ago(3 * HOUR), read: true }),
      item({ kind: "user_alarm", event: "cancelled", title: "예약 알람 취소됨", message: "사용자가 취소함", condition: "매일 09:00 요약", alarm_id: "ua-09", session: SESSIONS.lead, created_at: ago(5 * HOUR), read: true }),
      item({ title: "문서 점검 결과", message: "매뉴얼 4건에서 오래된 경로를 발견해 수정했습니다.", topic: "manual-sweep", session: SESSIONS.docs, created_at: ago(1.2 * DAY), read: true })
    ];
  }
  function burstFeed() {
    var f = liveFeed();
    f.unshift(
      item({ urgency: "alarm", title: "데몬 재시작 필요", message: "설정 변경이 데몬 재시작 후에만 적용됩니다.", topic: "daemon-config", session: SESSIONS.lead, created_at: ago(20e3) }),
      item({ urgency: "alarm", title: "디스크 여유 공간 5% 미만", message: "워크트리 풀이 가득 찼습니다. 오래된 체크아웃 정리를 권장합니다.", topic: "worktree-pool", session: SESSIONS.worker, created_at: ago(55e3) }),
      item({ urgency: "alarm", title: "권한 요청 대기", message: "워커 #3이 외부 네트워크 접근 권한을 기다리고 있습니다.", topic: "perm-network", session: SESSIONS.worker, created_at: ago(70e3) })
    );
    return f;
  }
  function normalOnly() {
    return liveFeed().filter(function (a) { return a.urgency !== "alarm" || a.read; }).map(function (a) { return a; });
  }

  var db = { alerts: [], alarms: [] };
  var failNext = false;
  var subs = [];

  function armedFrom(alerts) {
    return alerts.filter(function (a) { return a.kind === "user_alarm" && a.event === "armed"; }).map(function (a) {
      return { alarm_id: a.alarm_id, session_id: a.session.id, session: a.session, condition: a.condition, armed_at: a.created_at, state: "armed" };
    });
  }
  function reset(scenario) {
    seq = 0;
    if (scenario === "empty") db.alerts = [];
    else if (scenario === "burst") db.alerts = burstFeed();
    else if (scenario === "calm") db.alerts = normalOnly();
    else db.alerts = liveFeed();
    db.alarms = armedFrom(db.alerts);
  }
  reset("live");

  function latency(v, ms) {
    return new Promise(function (res, rej) {
      setTimeout(function () {
        if (failNext) { failNext = false; rej(Object.assign(new Error("네트워크 오류 (503)"), { status: 503 })); }
        else res(JSON.parse(JSON.stringify(v())));
      }, ms == null ? 260 : ms);
    });
  }
  function unread() { return db.alerts.filter(function (a) { return !a.read; }).length; }

  function matches(a, filter) {
    if (filter === "unread") return !a.read;
    if (filter === "alarm") return a.urgency === "alarm";
    if (filter === "scheduled") return a.kind === "user_alarm";
    return true;
  }

  window.MockApi = {
    SESSIONS: SESSIONS,
    /* GET /api/alerts/history */
    getHistory: function (q) {
      q = q || {};
      return latency(function () {
        var list = db.alerts.filter(function (a) { return matches(a, q.filter); })
          .sort(function (a, b) { return Date.parse(b.created_at) - Date.parse(a.created_at); })
          .slice(0, q.limit || 200);
        return {
          alerts: list, unread_count: unread(),
          unread_alarm_count: db.alerts.filter(function (a) { return !a.read && a.urgency === "alarm"; }).length,
          armed_count: db.alarms.length, total: db.alerts.length,
          retention: { max_items: 200, max_days: 30 }
        };
      });
    },
    /* POST /api/alerts/read */
    markRead: function (body) {
      return latency(function () {
        db.alerts.forEach(function (a) { if (body.all || (body.ids || []).indexOf(a.alert_id) >= 0) a.read = true; });
        return { ok: true, unread_count: unread() };
      }, 120);
    },
    /* POST /api/alerts/clear */
    clear: function (body) {
      return latency(function () {
        var before = db.alerts.length;
        db.alerts = body && body.read_only ? db.alerts.filter(function (a) { return !a.read; }) : [];
        if (!(body && body.read_only)) db.alarms = db.alarms; // armed alarms survive history clear
        return { ok: true, removed: before - db.alerts.length };
      }, 160);
    },
    /* GET /s/:id/alarms (aggregated across sessions in the mock) */
    listAlarms: function () {
      return latency(function () { return { alarms: db.alarms }; }, 140);
    },
    /* POST /s/:id/alarms/:alarm_id/cancel */
    cancelAlarm: function (alarmId) {
      return latency(function () {
        var al = db.alarms.filter(function (x) { return x.alarm_id === alarmId; })[0];
        db.alarms = db.alarms.filter(function (x) { return x.alarm_id !== alarmId; });
        db.alerts.forEach(function (a) { if (a.alarm_id === alarmId && a.event === "armed") { a.event = "cancelled"; a.title = "예약 알람 취소됨"; a.message = "사용자가 취소함"; a.read = true; } });
        return { ok: !!al };
      }, 180);
    },
    /* SSE `user-alert` subscription (EventSource stand-in) */
    onUserAlert: function (fn) { subs.push(fn); return function () { subs = subs.filter(function (s) { return s !== fn; }); }; },
    /* demo hook: server pushes a new alert */
    emitUserAlert: function (urgency) {
      var pool = urgency === "alarm"
        ? [{ title: "긴급: 리뷰어가 Critical 발견", message: "Critical 1건이 열려 있습니다. 병합을 보류하세요.", topic: "review-critical", session: SESSIONS.sub },
           { title: "긴급: 빌드 실패", message: "main 브랜치 빌드가 실패했습니다.", topic: "ci-main", session: SESSIONS.lead }]
        : [{ title: "워커 보고 도착", message: "mockup 작성이 완료되어 커밋 대기 중입니다.", topic: "mockup-topbar-alarm-history", session: SESSIONS.worker },
           { title: "결정 요청", message: "옵션 A/B 중 하나를 선택해 주세요.", topic: "agent-tree-tier-insignia", session: SESSIONS.sub }];
      var p = pool[Math.floor(Math.random() * pool.length)];
      var a = item(Object.assign({ urgency: urgency, created_at: ago(0) }, p));
      db.alerts.unshift(a);
      var payload = { alert_id: a.alert_id, reply_id: a.reply_id, title: a.title, message: a.message, urgency: a.urgency, topic: a.topic, created_at: a.created_at, session: a.session };
      subs.forEach(function (s) { s(payload); });
      return payload;
    },
    setScenario: function (name) { reset(name); },
    setFailNext: function () { failNext = true; }
  };
})();
