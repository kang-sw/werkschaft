/* ws/curl HTTP auth store mockup — view layer.
 * Talks to state ONLY through window.WsHttpAuthApi (mock-api.js) envelopes.
 * Four surfaces share that live state:
 *   ① Settings → HTTP 인증 저장소   ② 시크릿 등록 · OAuth 로그인 모달
 *   ③ 비동기 리드 요청 카드          ④ 세션 제어 curl_access 슬롯 허용
 */
(function () {
  "use strict";
  var api = window.WsHttpAuthApi;
  var R = api.rules;

  // ------------------------------------------------------------------ helpers
  function $(sel, root) { return (root || document).querySelector(sel); }
  var PROPS = { value: 1, checked: 1, disabled: 1, readOnly: 1, hidden: 1, type: 1, name: 1, placeholder: 1, title: 1, tabIndex: 1, id: 1, autocomplete: 1, spellcheck: 1 };
  function h(tag, props) {
    var el = document.createElement(tag);
    if (props) for (var k in props) {
      var v = props[k];
      if (v == null || v === false) continue;
      if (k === "class") el.className = v;
      else if (k === "text") el.textContent = v;
      else if (k.slice(0, 2) === "on" && typeof v === "function") el.addEventListener(k.slice(2), v);
      else if (k === "data") { for (var d in v) el.dataset[d] = v[d]; }
      else if (PROPS[k]) el[k] = v;
      else el.setAttribute(k, v === true ? "" : String(v));
    }
    add(el, Array.prototype.slice.call(arguments, 2));
    return el;
  }
  function add(el, kids) {
    (function walk(list) {
      for (var i = 0; i < list.length; i++) {
        var k = list[i];
        if (k == null || k === false) continue;
        if (Array.isArray(k)) walk(k);
        else el.appendChild(typeof k === "object" ? k : document.createTextNode(String(k)));
      }
    })(kids);
    return el;
  }
  var ICONS = {
    lock: '<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>',
    edit: '<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z"/>',
    rotate: '<path d="M21 12a9 9 0 1 1-3-6.7L21 8"/><path d="M21 3v5h-5"/>',
    trash: '<path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="M19 6l-1 14H6L5 6"/>',
    search: '<circle cx="11" cy="11" r="7"/><path d="M21 21l-4.3-4.3"/>',
    warn: '<path d="M12 3l10 18H2z"/><path d="M12 10v5"/><path d="M12 18h.01"/>',
    shield: '<path d="M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z"/><path d="M9 12l2 2 4-4"/>',
    check: '<path d="M5 12l5 5L20 7"/>',
    info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v6"/><path d="M12 7h.01"/>',
    link: '<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1"/><path d="M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1"/>',
    key: '<circle cx="8" cy="15" r="4"/><path d="M11 12l9-9"/><path d="M16 7l3 3"/>',
    copy: '<rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/>',
    eye: '<path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/>',
    login: '<path d="M15 3h4a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-4"/><path d="M10 17l5-5-5-5"/><path d="M15 12H3"/>',
    plus: '<path d="M12 5v14"/><path d="M5 12h14"/>',
    mail: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 7l9 6 9-6"/>'
  };
  function icon(name) {
    var s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    s.setAttribute("viewBox", "0 0 24 24");
    s.setAttribute("class", "i");
    s.setAttribute("aria-hidden", "true");
    s.innerHTML = ICONS[name] || "";
    return s;
  }
  function ago(ts) {
    var s = Math.max(0, Math.round((Date.now() - ts) / 1000));
    if (s < 45) return "방금";
    var m = Math.round(s / 60);
    if (m < 60) return m + "분 전";
    var hh = Math.round(m / 60);
    if (hh < 24) return hh + "시간 전";
    return Math.round(hh / 24) + "일 전";
  }
  function remain(ts) {
    var m = Math.max(0, Math.round((ts - Date.now()) / 60000)), hh = Math.floor(m / 60);
    m %= 60;
    return hh ? hh + "시간 " + m + "분" : m + "분";
  }
  function mmss(ms) {
    var s = Math.max(0, Math.round(ms / 1000));
    return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0");
  }
  function keepFocus(fn) {
    var a = document.activeElement, fk = a && a.dataset ? a.dataset.fk : null;
    fn();
    if (fk) {
      var n = document.querySelector('[data-fk="' + fk.replace(/"/g, '\\"') + '"]');
      if (n && n !== document.activeElement) n.focus();
    }
  }
  function hb(harness) { return h("span", { class: "hb", "data-h": harness, "aria-hidden": "true" }, harness === "claude" ? "CC" : harness === "codex" ? "CX" : "WK"); }
  function urlParts(url, extraCls) {
    var t = R.targetFromUrl(url);
    if (!t) return [h("span", { class: "ph" }, url || "대상 URL을 입력하세요")];
    return [
      h("span", { class: "sch" + (t.scheme === "http" ? " http" : "") + (extraCls ? " " + extraCls : "") }, t.scheme + "://"),
      t.host + (t.port ? ":" + t.port : ""),
      h("span", { class: "path" }, t.path_prefix === "/" ? "/" : t.path_prefix)
    ];
  }

  var METHOD_LABEL = { bearer: "Bearer", header: "사용자 지정 헤더", basic: "Basic", query: "쿼리 파라미터", oauth2_client_credentials: "OAuth2 client_credentials", oauth2_device: "OAuth2 Device Flow", oauth2_pkce: "OAuth2 PKCE" };
  var METHODS = [
    { key: "bearer", label: "Bearer 헤더", sub: "Authorization: Bearer …" },
    { key: "header", label: "사용자 지정 헤더", sub: "X-Api-Key: [접두사]…" },
    { key: "basic", label: "Basic 인증", sub: "사용자 이름 + 비밀번호" },
    { key: "query", label: "쿼리 파라미터", sub: "?api_key=… · URL 마스킹" },
    { key: "cc", label: "OAuth2 클라이언트 자격 증명", sub: "client_credentials · M2M" },
    { key: "oauth", label: "대화형 OAuth2 · PAT", sub: "GitHub Device · GitLab PKCE" }
  ];
  var SCOPES = { github: ["repo", "read:org", "workflow", "gist"], gitlab: ["api", "read_user", "read_repository", "write_repository"] };

  // -------------------------------------------------------------------- state
  var S = {
    view: "all",
    slots: [], store: null, requests: [], sessions: [],
    set: { filter: "all", q: "", deleting: null, flash: null },
    sc: { mode: "live", session: "s-main", pending: {} },
    sim: { url: "", slot: "", result: null, busy: false, last: null },
    openMbx: {}, arrived: {}, rejecting: {}
  };
  function sess(id) { for (var i = 0; i < S.sessions.length; i++) if (S.sessions[i].id === id) return S.sessions[i]; return null; }
  function slotById(id) { for (var i = 0; i < S.slots.length; i++) if (S.slots[i].id === id) return S.slots[i]; return null; }
  function scSessionId() { return S.sc.mode === "draft" ? "draft" : S.sc.session; }
  function pendingReqs() { return S.requests.filter(function (r) { return r.status === "pending"; }); }

  function loadSlots() { return api.listSlots().then(function (r) { if (r.ok) { S.slots = r.data.slots; S.store = r.data.store; } }); }
  function loadRequests() { return api.listRequests().then(function (r) { if (r.ok) S.requests = r.data; }); }
  function loadSessions() { return api.listSessions().then(function (r) { if (r.ok) S.sessions = r.data; }); }

  // -------------------------------------------------------------------- toast
  function toast(o) {
    var t = h("div", { class: "d-hire-toast " + (o.kind || ""), role: "status" });
    var x = h("button", { class: "d-hire-x", type: "button", "aria-label": "닫기", onclick: function () { t.remove(); } }, "×");
    add(t, [h("div", { class: "d-hire-toast-hd" }, h("b", { class: "d-hire-toast-title" }, o.title), x)]);
    if (o.line) add(t, [h("div", { class: "d-hire-toast-line" }, o.line)]);
    if (o.action) add(t, [h("button", { class: "d-hire-toast-review", type: "button", onclick: function () { t.remove(); o.action.fn(); } }, o.action.label)]);
    $("#toast-stack").appendChild(t);
    setTimeout(function () { t.remove(); }, o.ms || 6500);
  }

  // ======================================================= ① Settings surface
  function buildSettings() {
    var list = h("div", { class: "d-ha-list", role: "list" });
    var seg = h("div", { class: "seg", role: "radiogroup", "aria-label": "슬롯 필터" });
    var envelope = h("div", { class: "d-ha-envelope" });
    var search = h("input", { class: "inp", type: "search", placeholder: "도메인 · 슬롯 · 별칭 검색", "aria-label": "검색", data: { fk: "set-search" },
      oninput: function (e) { S.set.q = e.target.value; renderList(); } });
    var nav = h("nav", { class: "card set-nav", "aria-label": "설정 메뉴" },
      h("div", { class: "navh" }, "설정"),
      ["일반", "계정 · LLM 제공자 자격 증명", "원격 · LAN", "알림"].map(function (n) {
        return h("button", { type: "button", onclick: function () { toast({ title: "목업 범위 밖", line: "설정 → " + n + " 화면은 이 목업에 포함되지 않습니다.", kind: "info", ms: 2600 }); } }, n);
      }),
      h("button", { type: "button", class: "cur", "aria-current": "page" }, icon("key"), "HTTP 인증 저장소", h("span", { class: "new" }, "0.57")),
      h("button", { type: "button" }, "고급"));
    var store = h("section", { class: "card d-ha-store", "aria-label": "HTTP 인증 저장소" },
      h("div", { class: "d-ha-hd" },
        h("div", { class: "d-ha-hd-top" },
          h("div", { class: "d-ha-hd-title" },
            h("h2", null, "HTTP 인증 저장소"),
            h("p", null, "ws/curl과 내장 Forge가 도메인·슬롯별로 쓰는 자격 증명입니다. 저장된 시크릿은 다시 표시되지 않으며 에이전트(LLM)에게 절대 전달되지 않습니다.")),
          h("div", { class: "d-ha-hd-acts" },
            h("button", { class: "btn", type: "button", onclick: function () { openModal({ mode: "user-new", preset: { method: "oauth", provider: "github" }, entry: "settings" }); } }, icon("login"), "GitHub / GitLab 로그인"),
            h("button", { class: "btn pri", type: "button", onclick: function () { openModal({ mode: "user-new", entry: "settings" }); } }, "+ 새 인증 슬롯 추가"))),
        envelope,
        h("div", { class: "d-ha-tools" }, seg, h("label", { class: "d-ha-search" }, icon("search"), search))),
      list);
    var el = h("div", { class: "set-wrap" }, nav, store);

    function renderEnvelope() {
      var st = S.store || {};
      envelope.textContent = "";
      add(envelope, [
        h("span", { class: "lock" }, icon("lock"), (st.cipher || "AES-256-GCM") + " 봉투 암호화"),
        h("span", { class: "sep" }, "·"),
        h("span", null, "키링 ", h("code", null, st.keyring || "secret-keyring.json"), " 공유 · ", h("code", null, st.purpose || "PurposeHTTPAuth")),
        h("span", { class: "sep" }, "·"),
        h("span", null, "전용 저장소 파일 · ", h("code", null, st.separate_from || "credentials.json"), "과 분리"),
        h("span", { class: "sep" }, "·"),
        h("span", null, "소유자 전용 ", h("code", null, st.file_mode || "0600"))
      ]);
    }
    function counts() {
      var c = { all: S.slots.length, shared: 0, explicit: 0, oauth: 0 };
      S.slots.forEach(function (s) {
        if (s.visibility === "default-shared") c.shared++; else c.explicit++;
        if (/^oauth2_/.test(s.auth_method)) c.oauth++;
      });
      return c;
    }
    function renderSeg() {
      var c = counts();
      seg.textContent = "";
      [["all", "전체"], ["shared", "기본 공유"], ["explicit", "명시 허용"], ["oauth", "OAuth2"]].forEach(function (f) {
        add(seg, [h("button", { type: "button", role: "radio", "aria-checked": String(S.set.filter === f[0]), data: { fk: "set-f-" + f[0] },
          onclick: function () { S.set.filter = f[0]; keepFocus(function () { renderSeg(); renderList(); }); } }, f[1], h("span", { class: "n" }, c[f[0]]))]);
      });
    }
    function matches(s) {
      var f = S.set.filter;
      if (f === "shared" && s.visibility !== "default-shared") return false;
      if (f === "explicit" && s.visibility !== "explicit-grant") return false;
      if (f === "oauth" && !/^oauth2_/.test(s.auth_method)) return false;
      var q = S.set.q.trim().toLowerCase();
      if (!q) return true;
      return [s.domain, s.target_url, s.slot, s.alias, METHOD_LABEL[s.auth_method], s.git_host].join(" ").toLowerCase().indexOf(q) >= 0;
    }
    function monoKind(s) {
      if (s.provider_ref === "openrouter") return ["or", "R"];
      if (s.target.host.indexOf("github") >= 0) return ["gh", "GH"];
      if (s.target.host.indexOf("gitlab") >= 0) return ["gl", "GL"];
      if (s.target.host.indexOf("atlassian") >= 0) return ["jira", "J"];
      if (R.isPrivate(s.target.host)) return ["loc", "L"];
      return ["x", s.target.host.charAt(0).toUpperCase()];
    }
    function slotRow(s) {
      var linked = !!s.provider_ref, mk = monoKind(s);
      var badges = [];
      if (s.visibility === "default-shared") badges.push(h("span", { class: "pill ok" }, h("span", { class: "dot" }), "기본 공유"));
      else badges.push(h("span", { class: "pill tech", title: s.granted_sessions.length ? "허용 세션: " + s.granted_sessions.join(", ") : "아직 어떤 세션에도 허용되지 않음" }, "명시 허용 · 세션 " + s.granted_sessions.length));
      if (linked) badges.push(h("span", { class: "pill pri" }, icon("link"), "공유 키 연결 · 무복제"));
      if (s.oauth) {
        badges.push(h("span", { class: "pill ok" }, "연결됨 " + s.oauth.account));
        badges.push(h("span", { class: "pill ghost" }, "범위 " + s.oauth.scopes.join(", ")));
        badges.push(h("span", { class: "pill ghost num" }, "액세스 토큰 " + remain(s.oauth.expires_at) + " 남음"));
        if (s.oauth.refresh_token) badges.push(h("span", { class: "pill pri" }, icon("lock"), "refresh 토큰 암호화"));
        if (s.oauth.self_hosted) badges.push(h("span", { class: "pill ghost" }, "자체 호스팅"));
      }
      if (s.auth_method === "oauth2_client_credentials") {
        var c = s.cache || {};
        badges.push(h("span", { class: "pill ghost num" }, c.state === "warm" ? "메모리 토큰 캐시 · " + remain(c.expires_at) + " 남음" : "토큰 캐시 비어 있음 · 첫 호출 시 발급"));
        badges.push(h("span", { class: "pill ghost" }, "single-flight · 만료 60초 전 갱신 · 최대 " + (c.bound || 64)));
      }
      if (s.auth_method === "query") badges.push(h("span", { class: "pill pri" }, "URL 자동 마스킹"));
      if (s.http_plaintext_optin) badges.push(h("span", { class: "pill warn" }, icon("warn"), "내부망 HTTP 평문 허용"));
      if (s.forge) badges.push(h("span", { class: "pill ghost" }, "PAT"));
      if (s.same_domain_slots && s.same_domain_slots.length) badges.push(h("span", { class: "pill warn", title: "같은 도메인 슬롯: " + s.same_domain_slots.join(", ") }, "동일 도메인 슬롯 " + (s.same_domain_slots.length + 1) + "개 · slot 지정 필요"));
      if (!linked && s.secret && s.secret.state === "set") badges.push(h("span", { class: "pill ghost num" }, "시크릿 •••••••• · " + ago(s.updated_at) + " 변경"));

      var rotLabel = s.oauth ? "재인증 (브라우저 로그인)" : s.auth_method === "oauth2_client_credentials" ? "클라이언트 시크릿 교체" : "시크릿 교체";
      var row = h("div", { class: "d-ha-row" + (S.set.flash === s.id ? " is-new" : ""), role: "listitem", data: { slot: s.id } },
        h("span", { class: "d-ha-mono", "data-k": mk[0], "aria-hidden": "true" }, mk[1]),
        h("div", { class: "d-ha-main" },
          h("div", { class: "d-ha-l1" },
            h("span", { class: "d-ha-host" }, urlParts(s.target_url)),
            h("span", { class: "d-ha-slot" }, "slot " + s.slot),
            s.alias ? h("span", { class: "d-ha-alias" }, "별칭 " + s.alias) : null),
          h("div", { class: "d-ha-l2" },
            h("span", { class: "meth" }, METHOD_LABEL[s.auth_method] || s.auth_method),
            h("code", null, R.injectionText(s, false)),
            s.git_host ? h("span", null, "git_host ", h("code", null, s.git_host), " → ", h("code", null, s.domain + (s.target.path_prefix !== "/" ? s.target.path_prefix : ""))) : null,
            s.auth_method === "oauth2_client_credentials" && s.client ? h("span", null, "client ", h("code", null, s.client.client_id)) : null),
          h("div", { class: "d-ha-l3" }, badges)),
        h("div", { class: "d-ha-acts" },
          h("button", { class: "ibtn", type: "button", disabled: linked, title: linked ? "LLM 제공자 자격 증명에서 관리되는 연결 슬롯 — 여기서 편집할 수 없습니다" : "편집", "aria-label": "편집", data: { fk: "edit-" + s.id },
            onclick: function () { openModal({ mode: "user-edit", slot_id: s.id, entry: "settings" }); } }, icon("edit")),
          h("button", { class: "ibtn", type: "button", disabled: linked, title: linked ? "연결 슬롯 — 키 교체는 LLM 제공자 자격 증명에서" : rotLabel, "aria-label": rotLabel, data: { fk: "rot-" + s.id },
            onclick: function () { openModal({ mode: "user-edit", slot_id: s.id, entry: "settings", rotate: true }); } }, icon("rotate")),
          h("button", { class: "ibtn danger", type: "button", disabled: linked, title: linked ? "연결 슬롯은 삭제할 수 없습니다 (키 복제 없음 · 원본은 LLM 제공자 자격 증명)" : "삭제", "aria-label": "삭제", data: { fk: "del-" + s.id },
            onclick: function () { S.set.deleting = S.set.deleting === s.id ? null : s.id; renderList(); } }, icon("trash"))));
      if (linked) {
        add(row, [h("div", { class: "d-ha-readonly-note" }, "OpenRouter 공유 키(wscred.ProviderOpenRouter)를 참조합니다 — 키를 복제하지 않으므로 편집·삭제는 원본에서만 가능합니다. ",
          h("button", { class: "d-ha-link", type: "button", onclick: function () { toast({ title: "LLM 제공자 자격 증명으로 이동", line: "설정 → 계정 → OpenRouter (목업 범위 밖)", kind: "info", ms: 3000 }); } }, "LLM 제공자 자격 증명에서 관리 →"))]);
      }
      if (S.set.deleting === s.id) {
        var who = s.granted_sessions.length ? " 이 슬롯을 허용한 세션(" + s.granted_sessions.join(", ") + ")의 ws/curl 호출은 즉시 실패(fail-closed)합니다." : "";
        add(row, [h("div", { class: "d-ha-del", role: "group", "aria-label": "삭제 확인" },
          h("p", null, h("b", null, s.domain + " · " + s.slot), " 슬롯과 암호화된 시크릿을 삭제합니다." + who),
          h("button", { class: "btn sm ghost", type: "button", onclick: function () { S.set.deleting = null; renderList(); } }, "취소"),
          holdButton("1.5초 길게 눌러 삭제", function () {
            api.deleteSlot(s.id).then(function (r) {
              if (!r.ok) return toast({ title: "삭제 실패", line: r.error.message, kind: "fail" });
              S.set.deleting = null;
              toast({ title: "슬롯 삭제됨", line: s.domain + " · " + s.slot + " — 모든 세션 허용 목록에서도 제거", kind: "ok", ms: 3500 });
            });
          }))]);
      }
      return row;
    }
    function renderList() {
      keepFocus(function () {
        list.textContent = "";
        var rows = S.slots.filter(matches);
        if (!rows.length) add(list, [h("div", { class: "d-ha-empty" }, S.slots.length ? "조건에 맞는 슬롯이 없습니다." : "저장된 인증 슬롯이 없습니다.")]);
        rows.forEach(function (s) { list.appendChild(slotRow(s)); });
      });
    }
    return { el: el, update: function () { renderEnvelope(); renderSeg(); renderList(); } };
  }

  function holdButton(label, onConfirm) {
    var b = h("button", { class: "btn sm danger d-hold-btn", type: "button", title: "실수 방지를 위해 1.5초간 누르고 있어야 합니다" }, label);
    var t = 0;
    function start(e) {
      if (e.type === "keydown") { if (e.key !== " " && e.key !== "Enter") return; e.preventDefault(); if (e.repeat) return; }
      b.dataset.holdState = "holding";
      t = setTimeout(function () { b.dataset.holdState = "ready"; setTimeout(onConfirm, 140); }, 1500);
    }
    function cancel() { if (b.dataset.holdState === "holding") { clearTimeout(t); b.dataset.holdState = ""; } }
    b.addEventListener("pointerdown", start);
    ["pointerup", "pointerleave", "keyup", "blur"].forEach(function (ev) { b.addEventListener(ev, cancel); });
    return b;
  }

  // ===================================================== ③ Request card feed
  function buildFeed() {
    var list = h("div", { class: "d-ha-feed" });
    var el = h("div", null, list);
    function card(r) {
      var p = r.proposal, t = R.targetFromUrl(p.target_url), cls = R.classifyTarget(p.target_url);
      var mut = r.kind === "mutation", lan = cls.code === "http_private";
      var stateCls = r.status === "saved" ? " is-saved" : r.status === "cancelled" ? " is-cancelled" : "";
      var c = h("article", { class: "d-ha-req" + (mut ? " is-mut" : "") + stateCls + (S.arrived[r.id] ? " is-arrived" : ""), "data-ws-dom-exclude": "1", "aria-label": "시크릿 등록 요청 " + p.slot });
      delete S.arrived[r.id];
      var status = r.status === "pending" ? h("span", { class: "pill warn" }, h("span", { class: "dot" }), "대기 중")
        : r.status === "saved" ? h("span", { class: "pill ok" }, icon("check"), "등록 완료") : h("span", { class: "pill" }, "취소됨");
      add(c, [h("div", { class: "d-ha-req-hd" },
        h("strong", null, mut ? "기존 슬롯 변경 요청" : "시크릿 등록 요청"),
        h("span", { class: "dc-caller-badge", title: "요청자: 최상위 리드 (하위 워커는 요청 불가)" }, hb(r.requester.harness), r.requester.label, h("span", { style: "opacity:.6;font-weight:600" }, "· 최상위 리드")),
        mut ? h("span", { class: "pill fail" }, icon("warn"), "기존 슬롯 변경 요청 · Diff 확인 필요") : null,
        lan ? h("span", { class: "pill warn" }, "내부망 HTTP") : null,
        status,
        h("span", { class: "d-ha-req-time num" }, ago(r.created_at)))]);
      add(c, [h("div", { class: "dc-target-row" },
        h("span", { class: "daemon-confirm-badge", title: p.target_url }, h("span", { class: "dc-kind-dot", "aria-hidden": "true" }), t ? [h("span", { class: t.scheme === "http" ? "http" : "" }, t.scheme + "://"), R.formatTarget(t).replace(/^https?:\/\//, "")] : p.target_url),
        h("span", { class: "d-ha-slot" }, "slot " + p.slot),
        p.alias ? h("span", { class: "d-ha-alias" }, "별칭 " + p.alias) : null)]);
      add(c, [h("div", { class: "d-ha-req-meta" },
        h("span", { class: "pill ghost" }, METHOD_LABEL[p.auth_method] || p.auth_method),
        h("span", { class: "mono-chip" }, R.injectionText({ auth_method: p.auth_method, injection: p.injection }, false)),
        h("span", { class: "pill tech" }, p.visibility === "default-shared" ? "기본 공유 제안" : "명시 허용"))]);
      if (mut && r.existing) {
        var ex = r.existing;
        add(c, [h("div", { class: "d-ha-req-mut" },
          h("div", { class: "ln" }, h("span", { class: "lbl" }, "대상"), h("del", null, ex.target_url), "→", h("ins", null, p.target_url)),
          h("div", { class: "ln" }, h("span", { class: "lbl" }, "주입"), h("del", null, R.injectionText(ex, false)), "→", h("ins", null, R.injectionText({ auth_method: p.auth_method, injection: p.injection }, false))))]);
      }
      add(c, [h("p", { class: "dc-reason-box" }, h("span", { class: "q" }, "리드가 밝힌 이유 (검증되지 않은 에이전트 텍스트)"), r.reason)]);
      if (r.status === "pending") {
        add(c, [h("div", { class: "d-ha-req-acts" },
          h("button", { class: "btn sm " + (mut ? "danger" : "pri"), type: "button", data: { fk: "rq-open-" + r.id }, onclick: function () { openModal({ mode: "lead", request_id: r.id }); } }, mut ? "변경 내용 검토…" : "검토 후 시크릿 입력…"),
          h("button", { class: "btn sm ghost", type: "button", disabled: !!S.rejecting[r.id], data: { fk: "rq-rej-" + r.id }, onclick: function () { rejectRequest(r); } }, S.rejecting[r.id] ? "거절 중…" : "거절"),
          h("span", { class: "sp" }),
          h("span", { class: "hint" }, "시크릿은 모달에서 직접 입력 · 리드에게는 메타데이터만"))]);
      } else if (r.outcome) {
        add(c, [h("div", { class: "d-ha-done" }, r.status === "saved" ? "암호화 저장소에 저장 · 리드 메일박스로 통지됨" : "취소 · 리드 메일박스로 통지됨", h("span", { class: "num" }, "· " + ago(r.outcome.at)))]);
        var d = h("details", { class: "d-ha-mbx", open: !!S.openMbx[r.id] });
        if (S.openMbx[r.id]) d.setAttribute("open", "");
        d.addEventListener("toggle", function () { S.openMbx[r.id] = d.open; });
        var lc = r.outcome.leak_check || {};
        add(d, [
          h("summary", null, icon("mail"), "리드 메일박스 통지 페이로드 미리보기 (시크릿 0바이트)", h("span", { class: "pill ok zero" }, "시크릿 " + Math.max(0, lc.secret_bytes_in_mailbox || 0) + "바이트")),
          h("pre", null, JSON.stringify(r.outcome.mailbox, null, 2)),
          h("div", { class: "chkline" },
            h("span", null, "받는 이: ", h("b", null, r.requester.label), " (요청한 최상위 리드) · 웨이크업 메일 1건"),
            h("span", null, "모달이 받은 시크릿 필드 ", h("b", null, String(lc.secret_fields_received || 0) + "개"), " → 통지 페이로드에 포함된 시크릿 ", h("b", null, "0바이트"), " · 값은 암호화 저장소로만 전달"))
        ]);
        add(c, [d]);
      }
      return c;
    }
    function update() {
      keepFocus(function () {
        list.textContent = "";
        var pend = pendingReqs().length;
        add(list, [h("div", { class: "d-ha-feed-hd" }, h("b", null, "시크릿 등록 요청 " + (pend ? "· 대기 " + pend : "")), h("span", null, "최상위 리드 전용 · 비동기 (MCP 호출은 즉시 pending 반환)"))]);
        if (!S.requests.length) add(list, [h("div", { class: "card d-ha-empty" }, "요청이 없습니다. 워크벤치의 ‘+ 새 모의 리드 요청 추가’로 만들어 보세요.")]);
        var sorted = S.requests.slice().sort(function (a, b) { return (a.status === "pending" ? 0 : 1) - (b.status === "pending" ? 0 : 1) || b.created_at - a.created_at; });
        sorted.forEach(function (r) { list.appendChild(card(r)); });
      });
    }
    return { el: el, update: update };
  }
  function rejectRequest(r) {
    S.rejecting[r.id] = true; surf.feed.update();
    return api.rejectRequest(r.id).then(function (res) {
      delete S.rejecting[r.id];
      if (!res.ok) { toast({ title: "거절 실패", line: res.error.message, kind: "fail" }); surf.feed.update(); return false; }
      S.openMbx[r.id] = true;
      toast({ title: "요청 거절 · 리드 " + r.requester.label + "에게 통지", line: "status: cancelled · " + r.proposal.slot + " — 시크릿 0바이트", kind: "info", ms: 3800 });
      return true;
    });
  }

  // ================================================== ④ Session controls
  var SAMPLES = [
    "https://openrouter.ai/api/v1/models",
    "https://api.github.com/repos/acme/app/issues",
    "https://api.linear.app/graphql",
    "http://127.0.0.1:8088/api/health",
    "https://hooks.partner.example/q/ingest",
    "https://myorg.atlassian.net/rest/api/3/myself",
    "http://127.0.0.1:41900/api/sessions",
    "https://example.com/"
  ];
  function buildSession() {
    var harness = h("div", { class: "sc-harness" });
    var panelHost = h("div", { class: "sc-cq" });
    var simResult = h("div", null);
    var samples = h("div", { class: "d-ha-samples" });
    var simCtx = h("span", null);
    var urlIn = h("input", { class: "inp mono", type: "url", placeholder: "https://api.github.com/user", "aria-label": "요청 URL", data: { fk: "sim-url" },
      oninput: function () { S.sim.url = urlIn.value; fillSlotSelect(); }, onkeydown: function (e) { if (e.key === "Enter") runSim(); } });
    var slotSel = h("select", { class: "inp mono", "aria-label": "slot 인자", onchange: function () { S.sim.slot = slotSel.value; } });
    var sim = h("section", { class: "card d-ha-sim", "aria-label": "ws/curl 권한 시뮬레이터" },
      h("div", { class: "d-ha-sim-hd" }, h("b", null, "ws/curl 권한 시뮬레이터"), simCtx),
      samples,
      h("div", { class: "d-ha-sim-form" }, urlIn, slotSel, h("button", { class: "btn pri", type: "button", onclick: function () { runSim(); } }, "dry-run")),
      simResult);
    var el = h("div", { class: "sc-surface" }, harness, panelHost, sim);

    function fillSlotSelect() {
      var u = R.parseUrl(S.sim.url), cur = S.sim.slot;
      slotSel.textContent = "";
      add(slotSel, [h("option", { value: "" }, "slot 인자 없음")]);
      if (u) S.slots.filter(function (s) { return s.target.host === u.host; }).forEach(function (s) {
        add(slotSel, [h("option", { value: s.slot }, 'slot: "' + s.slot + '"')]);
      });
      slotSel.value = cur;
      if (slotSel.value !== cur) { S.sim.slot = ""; slotSel.value = ""; }
    }
    function renderHarness() {
      keepFocus(function () {
        harness.textContent = "";
        var modeSeg = h("div", { class: "seg", role: "radiogroup", "aria-label": "세션 모드" },
          [["live", "라이브 세션"], ["draft", "새 세션 초안"]].map(function (m) {
            return h("button", { type: "button", role: "radio", "aria-checked": String(S.sc.mode === m[0]), data: { fk: "sc-mode-" + m[0] },
              onclick: function () { S.sc.mode = m[0]; surf.session.update(); rerunSim(); } }, m[1]);
          }));
        add(harness, [h("span", { class: "lbl" }, "모드"), modeSeg]);
        if (S.sc.mode === "live") {
          add(harness, [h("span", { class: "lbl" }, "세션"), h("div", { class: "seg", role: "radiogroup", "aria-label": "라이브 세션" },
            S.sessions.filter(function (s) { return !s.draft; }).map(function (s) {
              return h("button", { type: "button", role: "radio", "aria-checked": String(S.sc.session === s.id), data: { fk: "sc-s-" + s.id },
                onclick: function () { S.sc.session = s.id; surf.session.update(); renderRail(); rerunSim(); } }, s.label);
            }))]);
        }
        add(harness, [h("span", { class: "hint" }, S.sc.mode === "live" ? "composer 하단 세션 제어 팝오버 · 즉시 적용" : "새 세션 모달의 세션 제어 · 시작 시 적용")]);
      });
    }
    function swRow(label, hint, key, on, opts) {
      opts = opts || {};
      var pend = S.sc.pending[key];
      return h("button", { class: "d-sc-row" + (opts.cls ? " " + opts.cls : "") + (pend ? " is-pending" : ""), type: "button", role: opts.role || "switch", "aria-checked": String(!!on), disabled: !!opts.disabled, data: { control: key, fk: "sc-" + key },
        onclick: opts.onclick || function () { setControl(key, !on); } },
        h("span", { class: "d-sc-meta" }, h("span", { class: "d-sc-name" }, label), h("span", { class: "d-sc-hint" }, hint || "")),
        h("span", { class: opts.indicator || "d-sc-switch", "aria-hidden": "true" }));
    }
    function setControl(key, value) {
      var id = scSessionId();
      S.sc.pending[key] = true; renderPanel();
      api.setSessionControl(id, key, value).then(function (r) {
        delete S.sc.pending[key];
        if (!r.ok) toast({ title: "변경 실패", line: r.error.message, kind: "fail" });
        renderPanel();
      });
    }
    function setGrant(slot, granted) {
      var id = scSessionId(), key = "grant:" + slot.id;
      S.sc.pending[key] = true; renderPanel();
      api.setSlotGrant(id, slot.id, granted).then(function (r) {
        delete S.sc.pending[key];
        if (!r.ok) toast({ title: "슬롯 허용 변경 실패", line: r.error.message, kind: "fail" });
        renderPanel();
      });
    }
    function curlSub(s) {
      var sub = h("div", { class: "d-sc-sub d-ha-curl-sub", role: "group", "aria-label": "curl 인증 슬롯" });
      var shared = S.slots.filter(function (x) { return x.visibility === "default-shared"; });
      var explicit = S.slots.filter(function (x) { return x.visibility === "explicit-grant"; });
      var granted = explicit.filter(function (x) { return s.granted_slots.indexOf(x.id) >= 0; });
      add(sub, [h("div", { class: "d-ha-sub-lbl" }, "자동 공유", h("code", null, "default-shared"), h("span", { class: "n" }, String(shared.length)))]);
      add(sub, [h("div", { class: "d-ha-shared" }, shared.length ? shared.map(function (x) {
        return h("span", { class: "pill ok", title: "curl_access가 켜지면 자동 사용 — 선택 불필요" }, x.domain + " · " + (x.provider_ref ? "공유 키 연결" : "slot " + x.slot));
      }) : h("span", { class: "hint" }, "기본 공유 슬롯 없음"))]);
      add(sub, [h("div", { class: "d-ha-sub-lbl" }, "세션별 명시 허용", h("code", null, "explicit-grant"), h("span", { class: "n" }, granted.length + " / " + explicit.length))]);
      explicit.forEach(function (x) {
        var on = s.granted_slots.indexOf(x.id) >= 0, key = "grant:" + x.id;
        var hint = [METHOD_LABEL[x.auth_method]];
        if (x.git_host) hint.push("git_host " + x.git_host);
        if (x.alias) hint.push("별칭 " + x.alias);
        if (x.http_plaintext_optin) hint.push("⚠ 내부망 http 평문");
        add(sub, [h("button", { class: "d-sc-row" + (S.sc.pending[key] ? " is-pending" : ""), type: "button", role: "checkbox", "aria-checked": String(on), data: { fk: "sc-" + key },
          onclick: function () { setGrant(x, !on); } },
          h("span", { class: "d-sc-meta" }, h("span", { class: "d-sc-name" }, h("code", null, x.domain + (x.target.path_prefix !== "/" ? x.target.path_prefix : "")), " · ", h("span", { class: "slot" }, x.slot)), h("span", { class: "d-sc-hint" }, hint.join(" · "))),
          h("span", { class: "d-ha-check", "aria-hidden": "true" }))]);
      });
      if (!explicit.length) add(sub, [h("div", { class: "hint", style: "padding:4px 6px" }, "명시 허용 슬롯이 없습니다.")]);
      // collision detection: >=2 usable slots for the same scheme+host(+port)
      var byDomain = {};
      shared.concat(granted).forEach(function (x) { var k = x.target.scheme + "://" + x.domain; (byDomain[k] = byDomain[k] || []).push(x); });
      Object.keys(byDomain).forEach(function (k) {
        var xs = byDomain[k];
        if (xs.length < 2) return;
        add(sub, [h("div", { class: "d-ha-collide", role: "status" },
          h("span", null, h("b", null, "⚠ " + xs[0].domain + "에 사용 가능한 슬롯 " + xs.length + "개"), " (" + xs.map(function (x) { return x.slot; }).join(", ") + ")"),
          h("span", null, h("code", null, "ws/curl"), "을 ", h("code", null, "slot"), " 인자 없이 호출하면 모호함으로 실패(fail-closed)합니다. 호출자가 ", h("code", null, '"slot": "' + xs[xs.length - 1].slot + '"'), "처럼 명시해야 합니다."))]);
      });
      add(sub, [h("div", { class: "d-ha-sub-foot" }, h("span", null, "새 슬롯은 어떤 세션에도 자동 허용되지 않습니다"),
        h("button", { type: "button", onclick: function () { setView("settings"); } }, "저장소 관리 →"))]);
      return sub;
    }
    function renderPanel() {
      var s = sess(scSessionId());
      if (!s) return;
      var draft = !!s.draft, c = s.controls;
      keepFocus(function () {
        panelHost.textContent = "";
        var root = h("div", { class: "d-session-controls", "data-surface": draft ? "new" : "composer", role: draft ? "group" : "dialog", "aria-label": "세션 제어" });
        add(root, [h("div", { class: "d-sc-header" },
          h("div", { class: "d-sc-caption" }, h("span", { class: "d-sc-eyebrow" }, draft ? "새 세션 초안" : "라이브 세션 · " + s.label), h("strong", { class: "d-sc-heading-text" }, "세션 제어")),
          h("button", { class: "d-sc-close", type: "button", "aria-label": "닫기", onclick: function () { toast({ title: "목업: 팝오버 닫기", line: "실제 대시보드에서는 composer 트리거로 다시 엽니다.", kind: "info", ms: 2200 }); } }, "×"))]);
        var keys = ["dashboardControl", "convHistory", "extChat", "computerUse", "curlAccess"].concat(draft ? [] : ["hiring"]);
        var n = keys.reduce(function (a, k) { return a + (k === "extChat" ? (c.extChat.length > 0 ? 1 : 0) : (c[k] ? 1 : 0)); }, 0);
        var chips = h("div", { class: "d-sc-chips" });
        if (c.whiteboardOnly) add(chips, [h("span", { class: "d-sc-chip" }, "화이트보드 전용")]);
        if (c.userMessagePreRouter) add(chips, [h("span", { class: "d-sc-chip" }, "사전 라우터")]);
        if (!c.whiteboardOnly && !c.userMessagePreRouter) add(chips, [h("span", { class: "d-sc-empty" }, "기본 모드")]);
        add(root, [h("div", { class: "d-sc-summary" }, chips,
          h("div", { class: "d-sc-counter" }, h("span", null, "권한"), h("b", { class: "d-sc-count" }, n + " / " + keys.length),
            h("span", { class: "d-sc-meter", "aria-hidden": "true" }, keys.map(function (_, i) { return h("i", { class: "d-sc-segment" + (i < n ? " is-on" : "") }); }))))]);
        var modes = h("section", { class: "d-sc-column", "aria-label": "모드" },
          h("div", { class: "d-sc-heading" }, h("span", { class: "d-sc-title" }, "모드"), h("span", { class: "d-sc-note" }, "세션에 기억됨")),
          swRow("화이트보드 전용", draft ? "화이트보드로만 응답" : "1.5초 길게 눌러 전환", "whiteboardOnly", c.whiteboardOnly),
          swRow("사전 라우터", "사용자 메시지 사전 분류", "userMessagePreRouter", c.userMessagePreRouter, { cls: "d-sc-pre-router" }));
        var shared = S.slots.filter(function (x) { return x.visibility === "default-shared"; }).length;
        var grantedN = s.granted_slots.filter(function (id) { var x = slotById(id); return x && x.visibility === "explicit-grant"; }).length;
        var rights = h("section", { class: "d-sc-column", "aria-label": "권한" },
          h("div", { class: "d-sc-heading" }, h("span", { class: "d-sc-title" }, "권한", h("span", { class: "d-sc-total" }, String(keys.length))), h("span", { class: "d-sc-note" }, "초기화")),
          swRow("대시보드 제어", "대시보드 UI 조작", "dashboardControl", c.dashboardControl),
          swRow("대화 기록", "다른 세션 대화 읽기", "convHistory", c.convHistory),
          swRow("외부 채팅", "", "extChat", false, { role: "button", indicator: "d-sc-disclosure", onclick: function () { toast({ title: "목업 범위 밖", line: "외부 채팅 플러그인 하위 목록 (기존 d-sc-sub 이음새)", kind: "info", ms: 2400 }); } }),
          swRow("컴퓨터 사용", "데스크톱 화면 제어", "computerUse", c.computerUse),
          swRow("curl 접근", c.curlAccess ? "ws/curl · 공유 " + shared + " · 허용 " + grantedN + " 슬롯" : "외부 HTTP 요청 · 관리형 인증 주입 (꺼짐: 모든 슬롯 사용 불가)", "curlAccess", c.curlAccess),
          c.curlAccess ? curlSub(s) : null,
          draft ? null : swRow("고용", "새 세션 요청 허용", "hiring", c.hiring));
        add(root, [h("div", { class: "d-sc-columns" }, modes, rights)]);
        add(root, [h("div", { class: "d-sc-notice", role: "status", "aria-live": "polite" }, draft ? "초안 설정은 세션을 시작할 때 적용됩니다." : "")]);
        add(root, [h("div", { class: "d-sc-footer" }, h("span", null, "모드는 세션에 기억됩니다"), h("span", null, "권한은 세션마다 따로 부여됩니다"))]);
        panelHost.appendChild(root);
      });
    }
    function renderSamples() {
      samples.textContent = "";
      SAMPLES.forEach(function (u) {
        add(samples, [h("button", { class: "d-ha-sample" + (S.sim.last && S.sim.last.url === u ? " cur" : ""), type: "button", title: u, onclick: function () {
          S.sim.url = u; S.sim.slot = ""; urlIn.value = u; fillSlotSelect(); runSim();
        } }, u.replace(/^https?:\/\//, "").replace(/\/$/, "") || u)]);
      });
    }
    function renderResult() {
      var s = sess(scSessionId());
      simCtx.textContent = "세션: " + (s ? s.label : "") + (S.sc.mode === "draft" ? " (초안)" : " (라이브)") + " · dry-run · 네트워크 호출 없음";
      simResult.textContent = "";
      var r = S.sim.result;
      if (!r) { add(simResult, [h("div", { class: "d-ha-sim-empty" }, "샘플 URL을 눌러 이 세션에서 ws/curl이 자격 증명을 주입할지, fail-closed할지 확인하세요.")]); return; }
      var pill = { inject: ["ok", "주입"], fail: ["fail", "fail-closed"], ambiguous: ["fail", "모호 · fail-closed"], blocked: ["fail", "차단"], plain: ["ghost", "인증 없음"], error: ["fail", "오류"] }[r.decision] || ["ghost", r.decision];
      var kv = h("div", { class: "kv" });
      if (r.request_line) add(kv, [h("span", null, "요청 (로그 표기)"), h("code", null, r.request_line)]);
      if (r.injection) add(kv, [h("span", null, "주입"), h("code", null, r.injection)]);
      if (r.slot) add(kv, [h("span", null, "슬롯"), h("code", null, r.slot + (r.alias ? " (별칭 " + r.alias + ")" : "") + " · " + r.visibility)]);
      if (r.redirect) add(kv, [h("span", null, "리다이렉트"), h("span", null, r.redirect)]);
      add(kv, [h("span", null, "결과 코드"), h("code", null, r.code)]);
      var args = { url: S.sim.last.url };
      if (S.sim.last.slot) args.slot = S.sim.last.slot;
      add(simResult, [h("div", { class: "d-ha-result", "data-d": r.decision, role: "status" },
        h("div", { class: "t" }, h("span", { class: "pill " + pill[0] }, pill[1]), r.title),
        h("div", { class: "d" }, r.detail),
        kv,
        r.decision === "ambiguous" && r.candidates ? h("div", { class: "retry" }, r.candidates.map(function (c) {
          return h("button", { class: "btn sm", type: "button", onclick: function () { S.sim.slot = c; fillSlotSelect(); slotSel.value = c; runSim(); } }, 'slot: "' + c + '"로 재시도');
        })) : null,
        h("pre", null, "ws/curl 호출 인자\n" + JSON.stringify(args, null, 2)))]);
    }
    return {
      el: el,
      update: function () { renderHarness(); renderPanel(); renderSamples(); fillSlotSelect(); renderResult(); },
      renderResult: function () { renderSamples(); renderResult(); }
    };
  }
  function runSim() {
    var url = S.sim.url.trim();
    if (!url) return;
    S.sim.last = { url: url, slot: S.sim.slot };
    return api.simulateCurl({ session_id: scSessionId(), url: url, slot: S.sim.slot || undefined }).then(function (r) {
      S.sim.result = r.ok ? r.data : { decision: "error", code: r.error.code, title: "오류", detail: r.error.message };
      surf.session.renderResult();
    });
  }
  var rerunT = 0;
  function rerunSim() {
    if (!S.sim.last) return;
    clearTimeout(rerunT);
    rerunT = setTimeout(function () { S.sim.url = S.sim.last.url; S.sim.slot = S.sim.last.slot; runSim(); }, 60);
  }

  // ================================================== ② Modal launcher view
  function buildLauncher() {
    var el = h("section", { class: "card d-ha-launch" });
    function item(title, sub, onclick, disabled) {
      return h("button", { class: "d-ha-launch-item", type: "button", disabled: !!disabled, onclick: onclick }, h("b", null, title), h("span", null, sub));
    }
    function update() {
      el.textContent = "";
      add(el, [h("h2", null, "② 시크릿 등록 · OAuth 로그인 모달 — 진입 경로"),
        h("p", null, "같은 모달이 사용자 직접 진입(설정 · Forge)과 리드 제안 카드에서 공유됩니다. 대상 배너는 데몬이 보관한 요청/슬롯에서만 그려지며 에이전트가 위조할 수 없습니다.")]);
      add(el, [h("div", { class: "d-ha-launch-sec" }, h("div", { class: "lbl" }, "사용자 직접 진입 (설정 · Forge)"),
        h("div", { class: "d-ha-launch-grid" },
          item("+ 새 인증 슬롯 (빈 양식)", "6가지 인증 방식 전환 · 대상/슬롯/별칭 직접 입력", function () { openModal({ mode: "user-new", entry: "settings" }); }),
          item("GitHub 로그인 (Device Flow)", "Forge 패널 · 설정 공유 진입점 · PAT 대체 탭 포함", function () { openModal({ mode: "user-new", entry: "forge", preset: { method: "oauth", provider: "github" } }); }),
          item("GitLab 자체 호스팅 로그인 (PKCE)", "git.internal.example → /api/v4 매핑 · PAT 대체", function () { openModal({ mode: "user-new", entry: "forge", preset: { method: "oauth", provider: "gitlab", host: "git.internal.example" } }); }),
          S.slots.filter(function (s) { return !s.provider_ref; }).slice(0, 3).map(function (s) {
            return item("기존 슬롯 편집 · " + s.slot, s.domain + " · 저장된 시크릿은 ••••••••로만 표시", function () { openModal({ mode: "user-edit", slot_id: s.id, entry: "settings" }); });
          })))]);
      add(el, [h("div", { class: "d-ha-launch-sec" }, h("div", { class: "lbl" }, "리드 제안 (③ 요청 카드에서 진입)"),
        h("div", { class: "d-ha-launch-grid" }, S.requests.map(function (r) {
          var done = r.status !== "pending";
          return item((r.kind === "mutation" ? "⚠ 변경 요청 · " : "새 슬롯 · ") + r.proposal.slot + " (" + r.requester.label + ")", done ? "이미 처리됨 (" + (r.status === "saved" ? "등록 완료" : "취소됨") + ") — 상태 초기화 또는 새 요청 추가" : r.proposal.target_url, function () { openModal({ mode: "lead", request_id: r.id }); }, done);
        })))]);
      add(el, [h("div", { class: "d-ha-launch-sec" }, h("div", { class: "lbl" }, "대상 URL 검증 프리셋 · (7586)=a"),
        h("div", { class: "d-ha-launch-grid" },
          [["http://127.0.0.1:8088/api/v2", "루프백 http → 평문 경고 + opt-in 체크 필요"],
           ["http://192.168.1.50/", "사설망(RFC1918) http → 평문 경고 + opt-in"],
           ["http://api.external.com/", "공개 도메인 http → 차단 (https 필수)"],
           ["http://127.0.0.1:41900/", "데몬 자체 루프백 포트 → 항상 차단"],
           ["https://api.example.com/v1", "https → 정상"]].map(function (p) {
            return item(p[0], p[1], function () { openModal({ mode: "user-new", entry: "settings", preset: { url: p[0] } }); });
          })))]);
    }
    return { el: el, update: update };
  }

  // ======================================================== ② The modal itself
  var M = null;
  function openModal(o) {
    if (M) closeModal();
    var mode = o.mode;
    return api.openRegistration({ mode: mode, request_id: o.request_id, slot_id: o.slot_id }).then(function (r) {
      if (!r.ok) { toast({ title: "모달을 열 수 없음", line: r.error.message, kind: "fail" }); return; }
      var ctx = r.data;
      M = newModalState(o, ctx);
      buildModal();
    });
  }
  function methodKeyOf(slot) {
    if (slot.auth_method === "oauth2_device" || slot.auth_method === "oauth2_pkce" || slot.forge) return "oauth";
    if (slot.auth_method === "oauth2_client_credentials") return "cc";
    return slot.auth_method;
  }
  function newModalState(o, ctx) {
    var m = {
      entry: o.entry || "lead", nonce: ctx.nonce, request: ctx.request || null, existing: ctx.existing || null,
      url: "", slot: "", alias: "", method: "bearer",
      headerName: "X-Api-Key", headerPrefix: "", username: "", param: "api_key",
      tokenEndpoint: "", clientId: "", scopesText: "",
      oauth: { provider: "github", tab: "browser", host: "github.com", scopes: { repo: true, "read:org": true }, clientId: "", flow: null, grant: null, busy: false },
      visibility: "explicit-grant", httpOptin: false, grantSession: false,
      replaceSecret: true, rotate: !!o.rotate,
      mut: { ack: false, choice: "new", ackReuse: false },
      busy: false, error: "", secretEls: {}, timer: 0, tick: 0
    };
    if (m.request) {
      var p = m.request.proposal;
      m.mode = m.request.kind === "mutation" ? "lead-mutation" : "lead-new";
      m.url = p.target_url; m.slot = p.slot; m.alias = p.alias || "";
      fillFromSlotLike(m, { auth_method: p.auth_method, injection: p.injection, git_host: p.git_host });
      m.visibility = p.visibility || "explicit-grant";
      m.proposedMethod = m.method;
      m.replaceSecret = true;
    } else if (o.mode === "user-edit" && m.existing) {
      var ex = m.existing;
      m.mode = "user-edit";
      m.url = ex.target_url; m.slot = ex.slot; m.alias = ex.alias || "";
      fillFromSlotLike(m, ex);
      m.visibility = ex.visibility;
      m.httpOptin = !!ex.http_plaintext_optin;
      m.replaceSecret = false;
    } else {
      m.mode = "user-new";
      var pr = o.preset || {};
      if (pr.url) m.url = pr.url;
      if (pr.method === "oauth") {
        m.method = "oauth";
        m.oauth.provider = pr.provider || "github";
        m.oauth.host = pr.host || (m.oauth.provider === "github" ? "github.com" : "gitlab.com");
        m.oauth.scopes = m.oauth.provider === "github" ? { repo: true, "read:org": true } : { api: true, read_user: true };
        m.slot = m.oauth.provider === "github" ? "personal" : "gitlab";
      }
    }
    return m;
  }
  function fillFromSlotLike(m, s) {
    m.method = methodKeyOf(s);
    var inj = s.injection || {};
    if (s.auth_method === "header") { m.headerName = inj.name || "X-Api-Key"; m.headerPrefix = inj.prefix || ""; }
    if (s.auth_method === "basic") m.username = inj.username || "";
    if (s.auth_method === "query") m.param = inj.name || "api_key";
    if (s.client) { m.tokenEndpoint = s.client.token_endpoint; m.clientId = s.client.client_id; m.scopesText = (s.client.scopes || []).join(" "); }
    if (m.method === "oauth") {
      var gl = s.auth_method === "oauth2_pkce" || s.forge === "gitlab" || (s.oauth && s.oauth.provider === "gitlab");
      m.oauth.provider = gl ? "gitlab" : "github";
      m.oauth.host = s.git_host || (gl ? "gitlab.com" : "github.com");
      m.oauth.tab = s.forge ? "pat" : "browser";
      m.oauth.scopes = {};
      ((s.oauth && s.oauth.scopes) || (gl ? ["api", "read_user"] : ["repo", "read:org"])).forEach(function (x) { m.oauth.scopes[x] = true; });
    }
  }
  function isLead() { return M.mode === "lead-new" || M.mode === "lead-mutation"; }
  function needsNewSecret() {
    if (M.method === "oauth" && M.oauth.tab === "browser") return false;
    if (M.mode === "user-new" || M.mode === "lead-new") return true;
    if (M.mode === "lead-mutation") return M.mut.choice === "new";
    return M.replaceSecret;
  }
  function profile() {
    var out = { slot: M.slot.trim(), alias: M.alias.trim(), visibility: M.visibility, target_url: M.url.trim() };
    switch (M.method) {
      case "bearer": out.auth_method = "bearer"; out.injection = { kind: "header", name: "Authorization", prefix: "Bearer " }; break;
      case "header": out.auth_method = "header"; out.injection = { kind: "header", name: M.headerName.trim(), prefix: M.headerPrefix }; break;
      case "basic": out.auth_method = "basic"; out.injection = { kind: "basic", username: M.username.trim() }; break;
      case "query": out.auth_method = "query"; out.injection = { kind: "query", name: M.param.trim() }; break;
      case "cc":
        out.auth_method = "oauth2_client_credentials"; out.injection = { kind: "header", name: "Authorization", prefix: "Bearer " };
        out.client = { token_endpoint: M.tokenEndpoint.trim(), client_id: M.clientId.trim(), scopes: M.scopesText.split(/[\s,]+/).filter(Boolean) };
        break;
      case "oauth":
        var map = R.mapGitHost(M.oauth.provider, M.oauth.host);
        out.git_host = map ? map.git_host : "";
        if (!isLead() && map) out.target_url = map.api_url;
        if (M.oauth.tab === "browser") {
          out.auth_method = M.oauth.provider === "github" ? "oauth2_device" : "oauth2_pkce";
          out.injection = { kind: "header", name: "Authorization", prefix: "Bearer " };
          if (M.oauth.grant) out.oauth_grant_id = M.oauth.grant.grant_id;
        } else if (M.oauth.provider === "github") {
          out.auth_method = "bearer"; out.forge = "github"; out.injection = { kind: "header", name: "Authorization", prefix: "Bearer " };
        } else {
          out.auth_method = "header"; out.forge = "gitlab"; out.injection = { kind: "header", name: "PRIVATE-TOKEN", prefix: "" };
        }
        break;
    }
    if (M.mode === "lead-mutation" || M.mode === "lead-new") { if (M.request.proposal.git_host && !out.git_host) out.git_host = M.request.proposal.git_host; }
    return out;
  }
  function editChanged(p) {
    if (M.mode !== "user-edit" || !M.existing) return false;
    var ex = M.existing, t = R.targetFromUrl(p.target_url);
    return !t || R.formatTarget(t) !== ex.target_url || p.auth_method !== ex.auth_method || JSON.stringify(p.injection) !== JSON.stringify(ex.injection);
  }
  function blockers(p, cls) {
    var b = [];
    if (!cls.ok) b.push(cls.message);
    else if (cls.code === "http_private" && !M.httpOptin) b.push("내부망 http:// 평문 전송 확인 체크가 필요합니다.");
    if (!/^[a-z0-9][a-z0-9-]{0,31}$/.test(p.slot)) b.push("슬롯 이름은 소문자·숫자·하이픈 1–32자입니다.");
    if (M.mode === "user-new" && cls.ok) {
      var t = R.targetFromUrl(p.target_url);
      if (S.slots.some(function (s) { return s.target.host === t.host && (s.target.port || null) === (t.port || null) && s.slot === p.slot; })) b.push("이 도메인에 '" + p.slot + "' 슬롯이 이미 있습니다 — 기존 슬롯의 편집을 사용하세요.");
    }
    if (p.alias && !/^[a-z0-9][a-z0-9-]{0,31}$/.test(p.alias)) b.push("별칭은 소문자·숫자·하이픈만 사용할 수 있습니다.");
    if (M.method === "header" && !/^[A-Za-z0-9-]{1,64}$/.test(p.injection.name)) b.push("헤더 이름이 올바르지 않습니다.");
    if (M.method === "header" && /^(host|content-length|cookie|transfer-encoding)$/i.test(p.injection.name)) b.push("'" + p.injection.name + "' 헤더에는 주입할 수 없습니다.");
    if (M.method === "basic" && !p.injection.username) b.push("Basic 사용자 이름을 입력하세요.");
    if (M.method === "query" && !/^[A-Za-z0-9_.-]{1,64}$/.test(p.injection.name)) b.push("쿼리 파라미터 이름을 입력하세요.");
    if (M.method === "cc") {
      var tc = R.classifyTarget(p.client.token_endpoint);
      if (!p.client.token_endpoint) b.push("토큰 엔드포인트를 입력하세요.");
      else if (!tc.ok || tc.code !== "https") b.push("토큰 엔드포인트는 https://여야 합니다.");
      if (!p.client.client_id) b.push("클라이언트 ID를 입력하세요.");
    }
    if (M.method === "oauth") {
      if (!R.mapGitHost(M.oauth.provider, M.oauth.host)) b.push("Git 호스트를 입력하세요.");
      if (M.oauth.tab === "browser" && !M.oauth.grant && !(M.mode === "user-edit" && M.existing && M.existing.oauth && M.existing.auth_method === p.auth_method)) b.push("브라우저 로그인을 완료하거나 PAT 탭을 사용하세요.");
    }
    if (needsNewSecret()) {
      var need = { bearer: ["secret"], header: ["secret"], basic: ["password"], query: ["secret"], cc: ["client_secret"], oauth: ["token"] }[M.method] || [];
      need.forEach(function (k) { var el = M.secretEls[k]; if (!el || !el.value) b.push(k === "password" ? "비밀번호를 입력하세요." : k === "client_secret" ? "클라이언트 시크릿을 입력하세요." : k === "token" ? "개인 액세스 토큰(PAT)을 입력하세요." : "시크릿을 입력하세요."); });
    }
    if (M.mode === "lead-mutation") {
      if (!M.mut.ack) b.push("빨간색 변경 내용을 확인하고 재확인 체크를 해야 합니다.");
      else if (M.mut.choice === "keep" && !M.mut.ackReuse) b.push("기존 시크릿을 새 대상으로 보내는 데 별도로 동의해야 합니다.");
    }
    return b;
  }

  function buildModal() {
    var root = $("#modal-root");
    var scrim = h("div", { class: "d-ha-scrim" });
    var modal = h("div", { class: "d-ha-modal", role: "dialog", "aria-modal": "true", "aria-labelledby": "d-ha-m-title", "data-ws-dom-exclude": "1", tabIndex: -1 });
    var title = M.mode === "user-new" ? (M.method === "oauth" ? "GitHub / GitLab 로그인 · 인증 슬롯 추가" : "새 인증 슬롯") : M.mode === "user-edit" ? (M.rotate ? (M.existing.oauth ? "재인증" : "시크릿 교체") + " · " + M.existing.slot : "인증 슬롯 편집 · " + M.existing.slot)
      : M.mode === "lead-new" ? "리드 요청 · 시크릿 등록" : "기존 슬롯 변경 요청 검토";
    var src = isLead() ? h("span", { class: "dc-caller-badge" }, hb(M.request.requester.harness), "리드 " + M.request.requester.label + " 제안")
      : h("span", { class: "pill ghost" }, M.entry === "forge" ? "Forge 패널 · 사용자 직접" : "설정 · 사용자 직접");
    add(modal, [h("div", { class: "d-ha-m-hd" }, h("h3", { id: "d-ha-m-title" }, title), src, h("span", { class: "sp" }),
      h("button", { class: "d-hire-x", type: "button", "aria-label": "닫기 (요청은 대기 상태 유지)", title: isLead() ? "닫기 — 요청은 대기 상태로 남습니다" : "닫기", onclick: function () { closeModal(); } }, "×"))]);
    var body = h("div", { class: "d-ha-m-body" });
    M.els = {};
    M.els.err = h("div", { class: "d-ha-err", role: "alert", hidden: true });
    add(body, [M.els.err]);

    // Red diff (mutation)
    if (M.mode === "lead-mutation") {
      M.els.diffTbl = h("div", { class: "d-ha-diff-tbl", role: "table", "aria-label": "기존 대 제안 비교" });
      var ack = h("input", { type: "checkbox", data: { fk: "mut-ack" }, onchange: function () { M.mut.ack = ack.checked; refresh(); } });
      var rNew = h("input", { type: "radio", name: "mut-secret", checked: true, onchange: function () { M.mut.choice = "new"; rebuildFields(); refresh(); } });
      var rKeep = h("input", { type: "radio", name: "mut-secret", onchange: function () { M.mut.choice = "keep"; rebuildFields(); refresh(); } });
      var reuse = h("input", { type: "checkbox", onchange: function () { M.mut.ackReuse = reuse.checked; refresh(); } });
      M.els.mutInputs = { ack: ack, rNew: rNew, rKeep: rKeep, reuse: reuse };
      M.els.keepLbl = h("span", null);
      M.els.reuseLbl = h("span", null);
      M.els.reuseWrap = h("label", { class: "chk", style: "margin-left:23px" }, reuse, M.els.reuseLbl);
      M.els.mutSub = h("div", { class: "sub" },
        h("label", { class: "chk" }, rNew, h("span", null, h("b", null, "새 시크릿 다시 입력 (권장)"), " — 기존 자격 증명은 폐기되고 아래에 입력한 값만 새 대상에 사용됩니다.")),
        h("label", { class: "chk" }, rKeep, M.els.keepLbl),
        M.els.reuseWrap);
      var ex = M.existing;
      add(body, [h("section", { class: "d-ha-diff", "aria-label": "기존 슬롯 변경 경고" },
        h("div", { class: "d-ha-diff-hd" }, icon("warn"), h("div", null,
          h("b", null, "기존 슬롯을 바꾸려는 요청입니다 — 자격 증명이 다른 곳으로 전송될 수 있습니다"),
          h("p", null, "리드 ", h("b", null, M.request.requester.label), "이(가) ", h("code", null, (ex ? ex.domain : "?") + " · " + (ex ? ex.slot : "?")), " 슬롯의 대상과 주입 위치 변경을 제안했습니다. 에이전트는 기존 시크릿을 읽거나 지울 수 없지만, 승인하면 이후 이 슬롯의 자격 증명은 아래 빨간색 대상으로 전송됩니다. 의도한 변경이 아니면 거절하세요."))),
        M.els.diffTbl,
        h("div", { class: "d-ha-diff-confirm" },
          h("label", { class: "chk" }, ack, h("span", null, "빨간색 변경 내용을 직접 확인했으며, 이 슬롯의 대상·주입 위치 변경을 승인합니다.")),
          M.els.mutSub))]);
    }

    // Unforgeable target banner
    M.els.lock = h("section", { class: "d-ha-lock", "data-ws-dom-exclude": "1", "aria-label": "잠긴 대상 및 주입 위치" });
    add(body, [M.els.lock]);

    // Target inputs (user modes) or reason (lead modes)
    if (isLead()) {
      add(body, [h("p", { class: "dc-reason-box" }, h("span", { class: "q" }, "리드가 밝힌 이유 (검증되지 않은 에이전트 텍스트)"), M.request.reason),
        h("div", { class: "hint" }, "리드가 제안한 대상·슬롯은 위 배너에 고정되어 수정할 수 없습니다. 다른 대상이 필요하면 거절한 뒤 설정에서 직접 추가하세요.")]);
    } else {
      var urlIn = h("input", { class: "inp mono", value: M.url, placeholder: "https://api.example.com/v1", "aria-label": "대상 URL", spellcheck: false, data: { fk: "m-url" },
        oninput: function () { M.url = urlIn.value; refresh(); } });
      M.els.url = urlIn;
      var slotIn = h("input", { class: "inp mono", value: M.slot, placeholder: "default", "aria-label": "슬롯 이름", readOnly: M.mode === "user-edit", spellcheck: false, oninput: function () { M.slot = slotIn.value; refresh(); } });
      var aliasIn = h("input", { class: "inp mono", value: M.alias, placeholder: "예: github", "aria-label": "별칭", spellcheck: false, oninput: function () { M.alias = aliasIn.value; refresh(); } });
      M.els.urlHint = h("span", { class: "opt" });
      add(body, [h("section", { class: "d-ha-sec" },
        h("div", { class: "d-ha-sec-hd" }, h("span", { class: "lbl" }, "대상 범위"), h("span", { class: "hint" }, "정확한 scheme · 호스트 · 포트 · 경로 접두사에만 주입")),
        h("div", { class: "d-ha-field" }, h("label", null, "대상 URL (경로 접두사까지)", M.els.urlHint), urlIn),
        M.mode === "user-new" ? h("div", { class: "d-ha-presets", "aria-label": "검증 프리셋" },
          ["https://api.example.com/v1", "http://127.0.0.1:8088/api/v2", "http://192.168.1.50/", "http://api.external.com/", "http://127.0.0.1:41900/"].map(function (u) {
            return h("button", { type: "button", onclick: function () { M.url = u; urlIn.value = u; if (M.method === "oauth") { M.method = "bearer"; rebuildMethods(); rebuildFields(); } refresh(); } }, u);
          })) : null,
        h("div", { class: "d-ha-grid2" },
          h("div", { class: "d-ha-field" }, h("label", null, "슬롯 이름", M.mode === "user-edit" ? h("span", { class: "opt" }, "변경 불가") : null), slotIn),
          h("div", { class: "d-ha-field" }, h("label", null, "별칭 ", h("span", { class: "opt" }, "(선택 · ws/curl slot 인자로도 사용)")), aliasIn)))]);
    }
    M.els.targetMsg = h("div", { class: "d-ha-note fail", hidden: true });
    add(body, [M.els.targetMsg]);

    // http opt-in
    var optIn = h("input", { type: "checkbox", checked: M.httpOptin, data: { fk: "m-optin" }, onchange: function () { M.httpOptin = optIn.checked; refresh(); } });
    M.els.optinText = h("p", null);
    M.els.optin = h("div", { class: "d-ha-optin", hidden: true, role: "group", "aria-label": "내부망 http 평문 허용" },
      h("div", { class: "hd" }, icon("warn"), "내부망 http:// 평문 전송 — 슬롯별 예외"),
      M.els.optinText,
      h("label", { class: "chk" }, optIn, h("span", null, h("b", null, "평문 전송 위험을 이해했으며 이 슬롯에만 http://를 허용합니다."), " 공개 도메인에는 이 예외가 적용되지 않습니다.")));
    add(body, [M.els.optin]);

    // Methods
    M.els.methods = h("div", { class: "d-ha-methods", role: "radiogroup", "aria-label": "인증 방식" });
    M.els.methodHint = h("span", { class: "hint" });
    add(body, [h("section", { class: "d-ha-sec" }, h("div", { class: "d-ha-sec-hd" }, h("span", { class: "lbl" }, "인증 방식"), h("span", { class: "sp" }), M.els.methodHint), M.els.methods)]);
    M.els.fields = h("div", { class: "d-ha-fields" });
    add(body, [M.els.fields]);

    // Visibility
    M.els.vis = h("div", { class: "d-ha-vis", role: "radiogroup", "aria-label": "공개 범위" });
    M.els.visHint = h("div", { class: "hint", hidden: true });
    var visSec = h("section", { class: "d-ha-sec" }, h("div", { class: "d-ha-sec-hd" }, h("span", { class: "lbl" }, "공개 범위 (7265)=a"), h("span", { class: "hint" }, "세션별 노출 단계")), M.els.vis, M.els.visHint);
    if (M.mode === "lead-new") {
      var gIn = h("input", { type: "checkbox", onchange: function () { M.grantSession = gIn.checked; refresh(); } });
      M.els.grantWrap = h("label", { class: "chk" }, gIn, h("span", null, "저장 후 요청한 세션 ", h("b", null, M.request.requester.label), "에 이 슬롯을 바로 허용 ", h("span", { class: "hint" }, "(체크하지 않으면 ④ 세션 제어에서 직접 선택)")));
      add(visSec, [M.els.grantWrap]);
    }
    add(body, [visSec]);
    add(modal, [body]);

    // Footer
    M.els.why = h("span", { class: "why", "aria-live": "polite" });
    M.els.save = h("button", { class: "btn pri", type: "button", data: { fk: "m-save" }, onclick: onSave });
    var ft = h("div", { class: "d-ha-m-ft" }, M.els.why);
    if (isLead()) {
      add(ft, [h("button", { class: "btn " + (M.mode === "lead-mutation" ? "pri" : "danger"), type: "button", onclick: function () {
        var req = M.request;
        closeModal();
        rejectRequest(req);
      } }, M.mode === "lead-mutation" ? "요청 거절 (권장)" : "요청 거절")]);
      add(ft, [h("button", { class: "btn ghost", type: "button", title: "요청은 대기 상태로 남습니다", onclick: function () { closeModal(); } }, "나중에")]);
      if (M.mode === "lead-mutation") M.els.save.className = "btn danger";
    } else {
      add(ft, [h("button", { class: "btn ghost", type: "button", onclick: function () { closeModal(); } }, "취소")]);
    }
    add(ft, [M.els.save]);
    add(modal, [ft, h("div", { class: "d-ha-foot-trust", style: "padding:0 16px 10px" }, icon("shield"),
      "시크릿은 이 창에서 데몬 암호화 저장소로만 전달됩니다 — LLM 컨텍스트·도구 출력·로그·메일박스에는 메타데이터만 남습니다.")]);

    scrim.appendChild(modal);
    scrim.addEventListener("keydown", function (e) { if (e.key === "Escape") { e.preventDefault(); closeModal(); } });
    root.appendChild(scrim);
    M.els.scrim = scrim; M.els.modal = modal;
    rebuildMethods(); rebuildFields(); refresh();
    var first = M.mode === "lead-mutation" ? null : modal.querySelector(".d-ha-fields input:not([readonly])");
    (first || modal).focus();
    if (M.rotate) { var sb = modal.querySelector("[data-fk='m-replace']"); if (sb) sb.click(); }
  }
  function closeModal() {
    if (!M) return;
    clearInterval(M.timer);
    for (var k in M.secretEls) if (M.secretEls[k]) M.secretEls[k].value = "";
    if (M.els && M.els.scrim) M.els.scrim.remove();
    M = null;
  }
  function rebuildMethods() {
    var box = M.els.methods;
    box.textContent = "";
    METHODS.forEach(function (m) {
      var dis = m.key === "oauth" && isLead();
      add(box, [h("button", { class: "d-ha-method", type: "button", role: "radio", "aria-checked": String(M.method === m.key), disabled: dis,
        title: dis ? "리드 요청의 대상은 잠겨 있어 대화형 로그인은 설정·Forge 직접 진입에서만 사용할 수 있습니다" : "", data: { fk: "m-meth-" + m.key },
        onclick: function () { M.method = m.key; keepFocus(function () { rebuildMethods(); }); rebuildFields(); refresh(); } },
        h("b", null, m.label, isLead() && M.proposedMethod === m.key ? h("span", { class: "req" }, " · 요청값") : null), h("span", null, m.sub))]);
    });
  }
  function secretInput(key, label, placeholder) {
    var wrap = h("div", { class: "d-ha-field" });
    var showMasked = !needsNewSecret() && (M.mode === "user-edit" || M.mode === "lead-mutation");
    if (showMasked) {
      M.secretEls[key] = null;
      add(wrap, [h("span", { class: "flbl" }, label, h("span", { class: "opt" }, M.mode === "lead-mutation" ? "기존 값 재사용" : "저장됨 · 다시 표시하지 않음")),
        h("div", { class: "d-ha-masked" }, h("code", null, "••••••••"),
          M.mode === "user-edit" ? h("button", { class: "btn sm", type: "button", data: { fk: "m-replace" }, onclick: function () { M.replaceSecret = true; rebuildFields(); refresh(); var n = M.secretEls[key]; if (n) n.focus(); } }, icon("key"), "새 시크릿으로 교체") : null)]);
      return wrap;
    }
    var inp = h("input", { class: "inp mono", type: "password", placeholder: placeholder || "", autocomplete: "new-password", spellcheck: false, "aria-label": label, data: { fk: "m-sec-" + key, wsSecret: "1" },
      oninput: function () { refresh(); } });
    M.secretEls[key] = inp;
    var eye = h("button", { class: "ibtn", type: "button", title: "입력값 보기 (이 화면에서만)", "aria-label": "입력값 보기", "aria-pressed": "false",
      onclick: function () { var on = inp.type === "password"; inp.type = on ? "text" : "password"; eye.setAttribute("aria-pressed", String(on)); } }, icon("eye"));
    add(wrap, [h("label", null, label, M.mode === "user-edit" ? h("span", { class: "opt" }, "기존 값 대체") : null), h("div", { class: "d-ha-secret" }, inp, eye)]);
    return wrap;
  }
  function textField(label, value, onInput, o) {
    o = o || {};
    var inp = h("input", { class: "inp" + (o.mono ? " mono" : ""), value: value, placeholder: o.placeholder || "", spellcheck: false, "aria-label": label, readOnly: !!o.readOnly, data: { fk: o.fk || "" },
      oninput: function () { onInput(inp.value); refresh(); } });
    return h("div", { class: "d-ha-field" }, h("label", null, label, o.opt ? h("span", { class: "opt" }, o.opt) : null, o.reqDiff ? h("span", { class: "req-diff" }, o.reqDiff) : null), inp);
  }
  function note(kind, iconName, kids) { return h("div", { class: "d-ha-note " + (kind || "") }, icon(iconName || "info"), h("div", null, kids)); }
  function rebuildFields() {
    var f = M.els.fields;
    var prevSecrets = {};
    for (var k in M.secretEls) if (M.secretEls[k]) prevSecrets[k] = M.secretEls[k].value;
    M.secretEls = {};
    f.textContent = "";
    var lead = isLead();
    switch (M.method) {
      case "bearer":
        add(f, [secretInput("secret", "토큰", "Bearer 뒤에 붙을 토큰")]);
        break;
      case "header":
        add(f, [h("div", { class: "d-ha-grid2" },
          textField("헤더 이름", M.headerName, function (v) { M.headerName = v; }, { mono: true, placeholder: "X-Api-Key", fk: "m-hn" }),
          textField("접두사", M.headerPrefix, function (v) { M.headerPrefix = v; }, { mono: true, placeholder: "예: Token ", opt: "(선택)", fk: "m-hp" })),
          secretInput("secret", "시크릿", "헤더 값")]);
        break;
      case "basic":
        add(f, [h("div", { class: "d-ha-grid2" },
          textField("사용자 이름", M.username, function (v) { M.username = v; }, { mono: true, placeholder: "svc-account", fk: "m-user" }),
          secretInput("password", "비밀번호 / API 토큰", "")),
          note("", "info", ["사용자 이름은 메타데이터로 저장·표시되며 ", h("b", null, "비밀번호만 암호화"), "됩니다. 주입: ", h("code", null, "Authorization: Basic ‹base64›")])]);
        break;
      case "query":
        add(f, [textField("쿼리 파라미터 이름", M.param, function (v) { M.param = v; }, { mono: true, placeholder: "api_key", fk: "m-param" }),
          secretInput("secret", "시크릿", "쿼리 파라미터 값"),
          M.els.queryNote = note("warn", "shield", [])]);
        break;
      case "cc":
        add(f, [textField("토큰 엔드포인트", M.tokenEndpoint, function (v) { M.tokenEndpoint = v; }, { mono: true, placeholder: "https://auth.example.com/oauth2/token", fk: "m-te" }),
          h("div", { class: "d-ha-grid2" },
            textField("클라이언트 ID", M.clientId, function (v) { M.clientId = v; }, { mono: true, placeholder: "client-id", fk: "m-cid" }),
            secretInput("client_secret", "클라이언트 시크릿", "")),
          textField("범위 (scopes)", M.scopesText, function (v) { M.scopesText = v; }, { mono: true, placeholder: "read write", opt: "(선택 · 공백 구분)", fk: "m-scopes" }),
          note("", "info", ["액세스 토큰은 ", h("b", null, "데몬 메모리에만 캐시"), "됩니다 (슬롯당 1개 · 전체 최대 64개 · 만료 60초 전 single-flight 자동 갱신). 클라이언트 시크릿과 발급 토큰은 디스크 평문·LLM 컨텍스트·로그에 남지 않습니다."])]);
        break;
      case "oauth":
        buildOauthFields(f);
        break;
    }
    if (lead && M.method !== M.proposedMethod) {
      add(f, [note("warn", "info", ["리드가 요청한 방식(", h("b", null, METHODS.filter(function (m) { return m.key === M.proposedMethod; })[0].label), ")과 다르게 저장합니다. 리드에게는 실제 저장된 auth_method만 통지됩니다."])]);
    }
    for (var k2 in prevSecrets) if (M.secretEls[k2] && prevSecrets[k2]) M.secretEls[k2].value = prevSecrets[k2];
  }
  function buildOauthFields(f) {
    var o = M.oauth;
    var prov = h("div", { class: "seg", role: "radiogroup", "aria-label": "제공자" }, [["github", "GitHub · Device Flow"], ["gitlab", "GitLab · PKCE"]].map(function (p) {
      return h("button", { type: "button", role: "radio", "aria-checked": String(o.provider === p[0]), disabled: M.mode === "user-edit", data: { fk: "m-prov-" + p[0] },
        onclick: function () { stopFlow(); o.provider = p[0]; o.host = p[0] === "github" ? "github.com" : "gitlab.com"; o.scopes = p[0] === "github" ? { repo: true, "read:org": true } : { api: true, read_user: true }; o.grant = null;
          if (M.mode === "user-new" && (M.slot === "personal" || M.slot === "gitlab" || !M.slot)) { M.slot = p[0] === "github" ? "personal" : "gitlab"; var si = M.els.modal.querySelector("[aria-label='슬롯 이름']"); if (si) si.value = M.slot; }
          keepFocus(rebuildFields); refresh(); } }, p[1]);
    }));
    var tabs = h("div", { class: "seg", role: "tablist", "aria-label": "로그인 방식" }, [["browser", "브라우저 로그인"], ["pat", "PAT 직접 입력"]].map(function (t) {
      return h("button", { type: "button", role: "tab", "aria-selected": String(o.tab === t[0]), data: { fk: "m-tab-" + t[0] }, onclick: function () { o.tab = t[0]; keepFocus(rebuildFields); refresh(); } }, t[1]);
    }));
    add(f, [h("div", { class: "d-ha-sec-hd" }, prov, h("span", { class: "sp" }), tabs)]);
    var map = R.mapGitHost(o.provider, o.host);
    var hostIn = h("input", { class: "inp mono", value: o.host, placeholder: o.provider === "github" ? "github.com 또는 GHE 호스트" : "gitlab.com 또는 자체 호스팅", "aria-label": "Git 호스트", spellcheck: false, readOnly: M.mode === "user-edit", data: { fk: "m-ghost" },
      oninput: function () { o.host = hostIn.value; o.grant = null; stopFlow(); var m2 = R.mapGitHost(o.provider, o.host); mapLine.textContent = ""; add(mapLine, mapKids(m2)); refresh(); } });
    function mapKids(m2) {
      return m2 ? ["git_host ", h("code", null, m2.git_host), " → API 대상 ", h("code", null, m2.api_url), h("span", { class: "pill ghost" }, m2.kind)] : ["Git 호스트를 입력하면 API 대상이 자동 매핑됩니다."];
    }
    var mapLine = h("div", { class: "d-ha-map" }, mapKids(map));
    add(f, [h("div", { class: "d-ha-field" }, h("label", null, "Git 호스트 ", h("span", { class: "opt" }, o.provider === "github" ? "(github.com · GHE → /api/v3)" : "(gitlab.com · 자체 호스팅 → /api/v4)")), hostIn), mapLine]);
    if (o.tab === "pat") {
      add(f, [secretInput("token", "개인 액세스 토큰 (PAT)", o.provider === "github" ? "ghp_… 또는 github_pat_…" : "glpat-…"),
        note("", "shield", ["주입: ", h("code", null, o.provider === "github" ? "Authorization: Bearer ••••" : "PRIVATE-TOKEN: ••••"), ". wsredact가 ", h("code", null, "ghp_ · gho_ · github_pat_ · PRIVATE-TOKEN"), " 패턴을 모든 출력에서 가립니다. ", h("b", null, "~/.config/gh 같은 CLI 자격 증명은 자동으로 읽지 않습니다"), " (fs_denied)."])]);
      return;
    }
    if (o.provider === "gitlab") {
      add(f, [textField("애플리케이션 ID (client_id · 비밀 아님)", o.clientId, function (v) { o.clientId = v; }, { mono: true, placeholder: "GitLab → 설정 → 애플리케이션", fk: "m-glcid" })]);
    }
    var scopeBox = h("div", { class: "d-ha-scopes" }, SCOPES[o.provider].map(function (sc) {
      return h("button", { class: "d-ha-scope", type: "button", "aria-pressed": String(!!o.scopes[sc]), disabled: !!o.flow || !!o.grant, data: { fk: "m-sc-" + sc },
        onclick: function () { o.scopes[sc] = !o.scopes[sc]; keepFocus(rebuildFields); } }, sc);
    }));
    add(f, [h("div", { class: "d-ha-field" }, h("span", { class: "flbl" }, "요청 범위 (scopes)"), scopeBox)]);
    var flowBox = h("div", null);
    add(f, [flowBox]);
    if (o.grant) {
      add(flowBox, [h("div", { class: "d-ha-connected", role: "status" }, icon("check"), h("b", null, o.grant.account + " 승인 완료"), h("span", null, "범위 " + o.grant.scopes.join(", ")),
        h("span", { class: "hint" }, "토큰은 데몬에만 보관 — 브라우저·LLM은 grant_id만 받습니다 · 저장 시 refresh 토큰 암호화"),
        h("button", { class: "btn sm ghost", type: "button", onclick: function () { o.grant = null; rebuildFields(); refresh(); } }, "다시 로그인"))]);
    } else if (o.flow) {
      var cd = h("span", { class: "num" }, mmss(o.flow.expires_at - Date.now()));
      M.els.cd = cd;
      if (o.flow.kind === "device") {
        add(flowBox, [h("div", { class: "d-ha-flow" },
          h("div", { class: "d-ha-code" }, h("span", { class: "uc", "aria-label": "사용자 코드" }, o.flow.user_code),
            h("button", { class: "btn sm", type: "button", onclick: function () { copyText(o.flow.user_code); } }, icon("copy"), "코드 복사"),
            h("span", { class: "hint" }, h("b", null, o.flow.verification_uri), " 에서 코드를 입력하고 승인하세요")),
          h("div", { class: "st" }, h("span", { class: "spin", "aria-hidden": "true" }), h("b", null, "승인 대기 중"), "·", cd, "남음 · 5초 간격 폴링"),
          h("div", { class: "sim" }, h("button", { class: "btn sm", type: "button", onclick: function () { api.debug.approveFlow(o.flow.id); pollFlow(); } }, "(모의) 브라우저에서 승인 완료"),
            h("button", { class: "btn sm ghost", type: "button", onclick: function () { stopFlow(); rebuildFields(); refresh(); } }, "취소"),
            h("span", { class: "hint" }, "목업 전용 버튼 — 실제로는 사용자가 브라우저에서 승인")))]);
      } else {
        add(flowBox, [h("div", { class: "d-ha-flow" },
          h("div", { class: "st" }, h("span", { class: "spin", "aria-hidden": "true" }), h("b", null, o.flow.authorize_host + " 로그인 대기"), "· PKCE ", h("code", null, o.flow.code_challenge_method), " · 콜백 ", h("code", null, o.flow.callback.replace(/^http:\/\//, "")), "·", cd, "남음"),
          h("div", { class: "hint" }, "새 브라우저 탭에서 GitLab 승인 화면이 열렸습니다. code_verifier는 데몬에만 있습니다."),
          h("div", { class: "sim" }, h("button", { class: "btn sm", type: "button", onclick: function () { api.debug.approveFlow(o.flow.id); pollFlow(); } }, "(모의) 브라우저 인증 완료"),
            h("button", { class: "btn sm ghost", type: "button", onclick: function () { stopFlow(); rebuildFields(); refresh(); } }, "취소"),
            h("span", { class: "hint" }, "목업 전용 버튼")))]);
      }
    } else {
      var existingOk = M.mode === "user-edit" && M.existing && M.existing.oauth;
      if (existingOk) add(flowBox, [h("div", { class: "d-ha-connected" }, icon("check"), h("b", null, "현재 연결: " + M.existing.oauth.account), h("span", null, "범위 " + M.existing.oauth.scopes.join(", ") + " · 액세스 토큰 " + remain(M.existing.oauth.expires_at) + " 남음"))]);
      add(flowBox, [h("button", { class: "btn " + (existingOk ? "" : "pri"), type: "button", disabled: o.busy, data: { fk: "m-start" }, onclick: startFlow },
        o.busy ? h("span", { class: "spin" }) : icon("login"), existingOk ? "다시 로그인 (재인증)" : o.provider === "github" ? "기기 코드 받기" : "브라우저에서 로그인")]);
      if (o.error) add(flowBox, [h("div", { class: "d-ha-err", style: "margin-top:6px" }, o.error)]);
    }
  }
  function copyText(s) {
    try { if (navigator.clipboard) navigator.clipboard.writeText(s).catch(function () { /* sandbox */ }); } catch (e) { /* sandbox */ }
    toast({ title: "코드 복사됨", line: s, kind: "info", ms: 1800 });
  }
  function startFlow() {
    var o = M.oauth, scopes = Object.keys(o.scopes).filter(function (k) { return o.scopes[k]; });
    o.busy = true; o.error = ""; rebuildFields();
    var p = o.provider === "github" ? api.startDeviceFlow({ git_host: o.host, scopes: scopes }) : api.startPkceFlow({ git_host: o.host, client_id: o.clientId.trim(), scopes: scopes });
    var mine = M;
    p.then(function (r) {
      if (M !== mine) return;
      o.busy = false;
      if (!r.ok) { o.error = r.error.message; rebuildFields(); return; }
      var d = r.data;
      o.flow = { id: d.flow_id, kind: o.provider === "github" ? "device" : "pkce", user_code: d.user_code, verification_uri: d.verification_uri, authorize_host: d.authorize_host, code_challenge_method: d.code_challenge_method, callback: d.callback, expires_at: Date.now() + (d.expires_in || 600) * 1000 };
      M.tick = 0;
      clearInterval(M.timer);
      M.timer = setInterval(function () {
        if (!M || !M.oauth.flow) return;
        if (M.els.cd) M.els.cd.textContent = mmss(M.oauth.flow.expires_at - Date.now());
        if (++M.tick % 5 === 0) pollFlow();
      }, 1000);
      keepFocus(rebuildFields); refresh();
    });
  }
  function pollFlow() {
    if (!M || !M.oauth.flow) return;
    var mine = M, id = M.oauth.flow.id;
    api.pollFlow(id).then(function (r) {
      if (M !== mine || !M.oauth.flow || M.oauth.flow.id !== id) return;
      if (r.ok && r.data.state === "authorized") {
        M.oauth.grant = { grant_id: r.data.grant_id, account: r.data.account, scopes: r.data.scopes };
        stopFlow(); rebuildFields(); refresh();
        toast({ title: "OAuth 승인 완료", line: r.data.account + " · " + r.data.git_host + " — 토큰은 데몬에만 보관", kind: "ok", ms: 3000 });
      }
    });
  }
  function stopFlow() { if (!M) return; clearInterval(M.timer); M.oauth.flow = null; M.els.cd = null; }

  function refresh() {
    if (!M) return;
    var p = profile();
    var cls = R.classifyTarget(p.target_url);
    // edit: changing target or injection forces secret re-entry
    var changed = editChanged(p);
    if (changed && !M.replaceSecret && !(M.method === "oauth" && M.oauth.tab === "browser")) { M.replaceSecret = true; M.forced = true; rebuildFields(); }
    // lock banner
    var lock = M.els.lock;
    lock.className = "d-ha-lock" + (M.mode === "lead-mutation" ? " is-danger" : "") + (!cls.ok && p.target_url ? " is-blocked" : "");
    lock.textContent = "";
    var schCls = !cls.ok ? "bad" : "";
    add(lock, [h("div", { class: "d-ha-lock-hd" },
      h("span", { class: "ttl" }, icon("lock"), M.mode === "lead-mutation" ? "변경 제안 대상 · 위조 불가" : isLead() ? "잠긴 대상 · 위조 불가" : "저장될 대상 미리보기"),
      h("span", { class: "sp" }),
      h("span", { class: "d-ha-trust", title: "isTrusted 사람 클릭 + 일회용 nonce " + M.nonce + " · 이 모달은 data-ws-dom-exclude로 에이전트 DOM 스냅샷에서 제외" }, icon("shield"), "사람 클릭 직접 저장 · LLM 컨텍스트 밖 · nonce " + M.nonce.slice(0, 6) + "…")),
      h("div", { class: "d-ha-lock-url" }, urlParts(p.target_url, schCls))]);
    var kv = h("div", { class: "d-ha-lock-kv" },
      h("span", null, "슬롯 · 별칭"), h("span", null, h("code", null, p.slot || "—"), p.alias ? [" · ", h("code", null, p.alias)] : h("span", { class: "hint" }, " · 별칭 없음")),
      h("span", null, "주입 위치"), h("code", { class: "inj" }, p.auth_method ? R.injectionText(p, false) : "—"));
    if (p.git_host) add(kv, [h("span", null, "git_host"), h("span", null, h("code", null, p.git_host), " → ", h("code", null, (R.targetFromUrl(p.target_url) ? R.domainOf(R.targetFromUrl(p.target_url)) : "?")))]);
    add(kv, [h("span", null, "공개 범위"), h("span", null, M.visibility === "default-shared" ? "기본 공유 — curl_access 세션 전체 자동 사용" : "명시 허용 — 세션 제어에서 고른 세션만")]);
    if (isLead()) add(kv, [h("span", null, "요청자"), h("span", null, "최상위 리드 ", h("b", null, M.request.requester.label), " · " + ago(M.request.created_at))]);
    add(lock, [kv]);
    var guards = h("div", { class: "d-ha-guards" },
      h("span", { class: "pill ghost" }, "리다이렉트(3xx) 자동 추적 안 함"),
      h("span", { class: "pill ghost" }, "정확한 호스트·경로만 주입"),
      h("span", { class: "pill ghost" }, "호출자 인증 헤더 충돌 시 거부"),
      h("span", { class: "pill ghost" }, "데몬 포트 :" + api.DAEMON_PORT + " 차단"));
    if (cls.code === "http_private") add(guards, [h("span", { class: "pill warn" }, icon("warn"), "내부망 HTTP 평문" + (M.httpOptin ? " · 허용됨" : " · 확인 필요"))]);
    if (p.auth_method === "query") add(guards, [h("span", { class: "pill pri" }, "URL 자동 마스킹")]);
    add(lock, [guards]);

    // target message
    var tm = M.els.targetMsg;
    tm.hidden = cls.ok || !p.target_url;
    if (!tm.hidden) {
      tm.textContent = "";
      add(tm, [icon(cls.code === "daemon_port" ? "lock" : "warn"), h("div", null, h("b", null, cls.code === "daemon_port" ? "하드 차단 · " : cls.code === "https_required" ? "https 필수 · " : "대상 오류 · "), cls.message)]);
    }
    if (M.els.url) {
      M.els.url.classList.toggle("bad", !cls.ok && !!M.url);
      M.els.url.classList.toggle("warn", cls.code === "http_private");
      M.els.url.readOnly = M.method === "oauth";
      M.els.urlHint.textContent = M.method === "oauth" ? "· Git 호스트에서 자동 매핑" : "";
      if (M.method === "oauth" && M.els.url.value !== p.target_url) M.els.url.value = p.target_url;
      if (M.method !== "oauth") M.url = M.els.url.value;
    }
    // opt-in
    M.els.optin.hidden = cls.code !== "http_private";
    if (cls.code === "http_private") {
      M.els.optinText.textContent = "";
      add(M.els.optinText, [h("code", null, R.domainOf(R.targetFromUrl(p.target_url))), cls.loopback ? " 은(는) 루프백 주소" : " 은(는) 사설망(RFC1918) 주소", "라서 슬롯별 http:// 예외를 둘 수 있습니다. 시크릿이 ", h("b", null, "암호화 없이"), " 전송되어 같은 네트워크의 누구나 가로챌 수 있습니다. 가능하면 https를 사용하세요."]);
    }
    // method hint & query note
    M.els.methodHint.textContent = isLead() ? "리드 요청값이 기본 선택됨 · 사용자가 바꿀 수 있음" : M.mode === "user-edit" && M.forced ? "대상/주입 위치가 바뀌어 시크릿 재입력 필요" : "";
    if (M.method === "query" && M.els.queryNote && M.els.queryNote.isConnected) {
      var qn = M.els.queryNote.lastChild;
      qn.textContent = "";
      var base = (p.target_url || "https://api.example.com/").replace(/\/$/, "") + "/…";
      add(qn, [h("b", null, "URL 자동 마스킹 (필수)"), " — 로그·오류·감사 기록과 도구 출력에서 ", h("code", null, base + "?" + (p.injection.name || "api_key") + "=••••"), "로 표시됩니다. 쿼리 값은 상대 서버 접근 로그에 남을 수 있으니 헤더 방식을 지원하는 API라면 헤더를 권장합니다."]);
    }
    // visibility
    var vis = M.els.vis;
    keepFocus(function () {
      vis.textContent = "";
      [["default-shared", "기본 공유", "curl_access가 켜진 모든 세션에서 자동 사용 — OpenRouter 같은 저위험 키"], ["explicit-grant", "명시 허용 (권장)", "④ 세션 제어에서 이 슬롯을 고른 세션만 사용 — GitHub · Jira · 사내 운영"]].forEach(function (v) {
        add(vis, [h("button", { type: "button", role: "radio", "aria-checked": String(M.visibility === v[0]), data: { fk: "m-vis-" + v[0] }, onclick: function () { M.visibility = v[0]; refresh(); } },
          h("b", null, v[1], h("code", { class: "hint" }, v[0])), h("span", null, v[2]))]);
      });
    });
    M.els.visHint.hidden = !(M.visibility === "default-shared" && isLead());
    M.els.visHint.textContent = "⚠ 리드 요청 슬롯을 기본 공유로 바꾸면 curl_access가 켜진 모든 세션(다른 리드 포함)이 이 자격 증명을 사용하게 됩니다.";
    if (M.els.grantWrap) M.els.grantWrap.hidden = M.visibility !== "explicit-grant";

    // mutation diff
    if (M.mode === "lead-mutation") renderDiff(p);

    // save state
    var b = blockers(p, cls);
    var save = M.els.save;
    save.disabled = M.busy || b.length > 0;
    save.textContent = "";
    add(save, [M.busy ? h("span", { class: "spin" }) : null,
      M.busy ? "저장 중…" : M.mode === "lead-mutation" ? "변경 승인 후 저장" : M.mode === "user-edit" ? "변경 저장" : isLead() ? "암호화 저장소에 등록" : "저장"]);
    M.els.why.className = "why " + (b.length ? "bad" : "ok");
    M.els.why.textContent = b.length ? "저장 불가 · " + b[0] + (b.length > 1 ? " (외 " + (b.length - 1) + "건)" : "") : isLead() ? "저장하면 리드에게는 status · domain · slot · auth_method만 통지됩니다." : "저장하면 시크릿은 암호화 저장소로 바로 전달됩니다.";
    var err = M.els.err;
    err.hidden = !M.error;
    err.textContent = M.error || "";
  }
  function renderDiff(p) {
    var ex = M.existing, tbl = M.els.diffTbl;
    tbl.textContent = "";
    if (!ex) { add(tbl, [h("div", { style: "grid-column:1/-1" }, "기존 슬롯을 찾을 수 없습니다.")]); return; }
    var nt = R.targetFromUrl(p.target_url) || {};
    var keepAllowed = p.auth_method === ex.auth_method;
    var rows = [
      ["스킴·호스트", ex.target.scheme + "://" + ex.domain, nt.host ? nt.scheme + "://" + R.domainOf(nt) : "?"],
      ["경로 접두사", ex.target.path_prefix, nt.path_prefix || "?"],
      ["인증 방식", METHOD_LABEL[ex.auth_method], METHOD_LABEL[p.auth_method]],
      ["주입 위치", R.injectionText(ex, false), R.injectionText(p, false)],
      ["슬롯", ex.slot, p.slot],
      ["시크릿", ex.oauth ? "GitHub OAuth 토큰 (" + ex.oauth.account + ")" : "저장된 시크릿 ••••", M.mut.choice === "keep" && keepAllowed ? "기존 시크릿 재사용 ⚠" : "새 시크릿 재입력"]
    ];
    add(tbl, [h("div", { class: "h", role: "columnheader" }, "필드"), h("div", { class: "h", role: "columnheader" }, "현재 (기존 슬롯)"), h("div", { class: "h", role: "columnheader" }, "리드 제안")]);
    rows.forEach(function (r) {
      var diff = r[1] !== r[2];
      add(tbl, [h("div", { class: "f" }, r[0]), h("div", { class: diff ? "chg-old" : "same" }, h("code", null, r[1])), h("div", { class: diff ? "chg-new" : "same" }, h("code", null, r[2]))]);
    });
    var mi = M.els.mutInputs;
    if (!keepAllowed && M.mut.choice === "keep") { M.mut.choice = "new"; mi.rNew.checked = true; rebuildFields(); }
    mi.rNew.disabled = mi.rKeep.disabled = !M.mut.ack;
    mi.rKeep.disabled = !M.mut.ack || !keepAllowed;
    M.els.mutSub.style.opacity = M.mut.ack ? "1" : ".5";
    M.els.keepLbl.textContent = "";
    add(M.els.keepLbl, [h("b", null, "기존 시크릿을 새 대상에 재사용"), keepAllowed ? " — 고위험: 저장된 자격 증명이 새 호스트로 전송됩니다." : " — 인증 방식이 바뀌어 사용할 수 없습니다 (" + METHOD_LABEL[ex.auth_method] + " → " + METHOD_LABEL[p.auth_method] + ")."]);
    M.els.reuseWrap.hidden = !(M.mut.choice === "keep" && keepAllowed);
    M.els.reuseLbl.textContent = "";
    add(M.els.reuseLbl, ["기존 ", h("b", null, ex.domain + " · " + ex.slot), " 자격 증명을 ", h("b", { style: "color:var(--wb-fail)" }, nt.host ? R.domainOf(nt) : "?"), "(으)로 보내는 데 동의합니다."]);
  }
  function onSave(e) {
    if (!M || M.busy) return;
    if (!e.isTrusted) {
      M.error = "합성 클릭 거부 — 사람의 직접 클릭(event.isTrusted)만 저장할 수 있습니다. 에이전트 DOM 조작으로는 저장되지 않습니다.";
      refresh();
      toast({ title: "isTrusted 검사로 저장 거부", line: "element.click() 같은 합성 이벤트는 무시됩니다.", kind: "fail", ms: 4000 });
      return;
    }
    var p = profile();
    var secret = null;
    for (var k in M.secretEls) { var el = M.secretEls[k]; if (el && el.value) { secret = secret || {}; secret[k] = el.value; } }
    var body = {
      nonce: M.nonce, trusted_click: true,
      request_id: M.request ? M.request.id : undefined,
      slot_id: M.mode === "user-edit" ? M.existing.id : undefined,
      profile: {
        target_url: p.target_url, slot: p.slot, alias: p.alias, auth_method: p.auth_method, injection: p.injection, visibility: p.visibility,
        git_host: p.git_host || undefined, forge: p.forge, client: p.client, oauth_grant_id: p.oauth_grant_id,
        http_plaintext_optin: R.classifyTarget(p.target_url).code === "http_private" ? M.httpOptin : undefined
      },
      secret: secret,
      replace_secret: needsNewSecret() && M.mode !== "user-new" && M.mode !== "lead-new",
      keep_secret: M.mode === "lead-mutation" ? M.mut.choice === "keep" : M.mode === "user-edit" ? !needsNewSecret() : undefined,
      confirm_mutation: M.mode === "lead-mutation" ? M.mut.ack : undefined,
      confirm_secret_reuse: M.mode === "lead-mutation" ? M.mut.ackReuse : undefined,
      grant_session_id: M.grantSession && M.request ? M.request.requester.session_id : undefined
    };
    secret = null;
    M.busy = true; M.error = ""; refresh();
    var mine = M;
    api.saveSlot(body).then(function (r) {
      if (M !== mine) return;
      M.busy = false;
      if (!r.ok) { M.error = "저장 실패 (" + r.error.code + ") · " + r.error.message; refresh(); return; }
      var d = r.data, req = M.request;
      S.set.flash = d.slot.id;
      setTimeout(function () { if (S.set.flash === d.slot.id) S.set.flash = null; }, 2200);
      closeModal();
      toast({ title: req ? "등록 완료 · 리드 " + req.requester.label + "에게 통지" : "인증 슬롯 저장됨", line: d.slot.domain + " · " + d.slot.slot + " · " + (METHOD_LABEL[d.slot.auth_method] || d.slot.auth_method) + (req ? " — 메일박스에는 메타데이터만 (시크릿 0바이트)" : ""), kind: "ok" });
      if (req) S.openMbx[req.id] = true;
    });
  }

  // ============================================================ shell, rail
  var surf = {};
  function renderRail() {
    var rail = $("#d-rail");
    rail.textContent = "";
    var pend = pendingReqs();
    add(rail, [h("div", { class: "rhd" }, "세션")]);
    S.sessions.filter(function (s) { return !s.draft; }).forEach(function (s) {
      var n = pend.filter(function (r) { return r.requester.session_id === s.id; }).length;
      add(rail, [h("button", { class: "rs" + (S.sc.mode === "live" && S.sc.session === s.id ? " cur" : ""), type: "button", onclick: function () {
        S.sc.mode = "live"; S.sc.session = s.id;
        surf.session.update(); rerunSim();
        if (S.view !== "all" && S.view !== "session") setView("session"); else renderRail();
      } }, hb(s.harness), h("span", { class: "nm" }, s.label), h("span", { class: "lead-mark", title: "최상위 리드" }, "리드"),
        n ? h("span", { class: "chip d-hire-chip", title: "대기 중인 시크릿 등록 요청" }, "🔑 " + n) : null)]);
    });
    add(rail, [h("div", { class: "rhd", style: "margin-top:10px" }, "이동")]);
    [["requests", "시크릿 요청"], ["settings", "설정 · HTTP 인증 저장소"]].forEach(function (v) {
      add(rail, [h("button", { class: "rnav" + (S.view === v[0] ? " cur" : ""), type: "button", onclick: function () { setView(v[0]); } }, v[1])]);
    });
  }
  function renderBadge() {
    var n = pendingReqs().length, b = $("#d-req-badge");
    b.hidden = !n;
    b.textContent = "🔑 시크릿 요청 " + n;
    b.title = "대기 중인 시크릿 등록 요청 " + n + "건";
  }
  function tagged(n, label, el) { return h("section", null, h("div", { class: "surface-tag" }, h("b", null, n), label), el); }
  function setView(v) {
    S.view = v;
    Array.prototype.forEach.call(document.querySelectorAll(".wbx-tab"), function (t) { t.setAttribute("aria-selected", String(t.dataset.view === v)); });
    var root = $("#d-stage-in");
    root.textContent = "";
    var crumb = { all: "전체 표면", settings: "설정 · HTTP 인증 저장소", modal: "시크릿 등록 모달 진입점", requests: "시크릿 등록 요청", session: "세션 제어" }[v];
    $("#d-crumb").textContent = "devenv · " + crumb;
    if (v === "all") {
      add(root, [tagged("①", "설정 · HTTP 인증 저장소", surf.settings.el),
        h("div", { class: "stage-grid-all" }, tagged("③", "비동기 시크릿 등록 요청 카드", surf.feed.el), tagged("④", "세션 제어 · 슬롯 허용", surf.session.el))]);
    } else if (v === "settings") add(root, [tagged("①", "설정 · HTTP 인증 저장소", surf.settings.el)]);
    else if (v === "modal") add(root, [tagged("②", "시크릿 등록 · OAuth 로그인 모달", surf.launcher.el)]);
    else if (v === "requests") add(root, [h("div", { style: "max-width:760px;width:100%" }, tagged("③", "비동기 시크릿 등록 요청 카드", surf.feed.el))]);
    else if (v === "session") add(root, [tagged("④", "세션 제어 · curl_access 슬롯 허용", surf.session.el)]);
    $("#d-stage").scrollTop = 0;
    renderRail();
  }
  function updateAll() {
    surf.settings.update(); surf.feed.update(); surf.session.update(); surf.launcher.update();
    renderRail(); renderBadge();
  }

  // ============================================================== workbench
  function wireWorkbench() {
    Array.prototype.forEach.call(document.querySelectorAll(".wbx-tab"), function (t) { t.addEventListener("click", function () { setView(t.dataset.view); }); });
    $("#d-req-badge").addEventListener("click", function () { setView("requests"); });
    $("#d-open-settings").addEventListener("click", function () { setView("settings"); });
    $("#wbx-add-req").addEventListener("click", function () {
      api.simulateLeadRequest().then(function (r) {
        if (!r.ok) return toast({ title: "모의 요청 실패", line: r.error.message, kind: "fail" });
        S.arrived[r.data.request_id] = true;
        loadRequests().then(function () {
          var req = S.requests.filter(function (x) { return x.id === r.data.request_id; })[0];
          updateAll();
          if (req) toast({ title: "리드 " + req.requester.label + "의 " + (req.kind === "mutation" ? "기존 슬롯 변경 요청" : "시크릿 등록 요청"), line: req.proposal.target_url + " · " + req.proposal.slot + " — MCP 호출은 즉시 {status: \"pending\"} 반환", action: { label: "검토", fn: function () { openModal({ mode: "lead", request_id: req.id }); } } });
        });
      });
    });
    var menuBtn = $("#wbx-scn"), menu = $("#wbx-scn-menu");
    function menuOpen(on) { menu.hidden = !on; menuBtn.setAttribute("aria-expanded", String(on)); }
    menuBtn.addEventListener("click", function (e) { e.stopPropagation(); menuOpen(menu.hidden); });
    document.addEventListener("click", function (e) { if (!menu.hidden && !menu.contains(e.target)) menuOpen(false); });
    document.addEventListener("keydown", function (e) { if (e.key === "Escape" && !menu.hidden) menuOpen(false); });
    menu.addEventListener("click", function (e) {
      var b = e.target.closest("button[data-scn]");
      if (!b) return;
      menuOpen(false);
      var s = b.dataset.scn;
      if (s === "child") api.simulateChildWorkerRequest().then(function (r) {
        toast({ title: "하위 워커 요청 거부됨 (" + r.error.code + ")", line: r.error.message + " — 카드·모달·메일 없음", kind: "fail" });
      });
      else if (s === "fail") { api.debug.failNextWrite(); toast({ title: "다음 저장 실패 주입됨", line: "모달에서 저장하면 store_unavailable 오류 상태를 볼 수 있습니다.", kind: "info", ms: 3500 }); }
      else if (s === "reset") { closeModal(); S.openMbx = {}; S.sim.result = null; S.sim.last = null; api.debug.reset(); toast({ title: "상태 초기화", kind: "info", ms: 2000 }); }
      else if (s === "synthetic") {
        var go = function () {
          if (!M) return;
          var btn = M.els.save, was = btn.disabled;
          btn.disabled = false;           // an agent with DOM access could flip this…
          btn.click();                    // …but element.click() yields isTrusted === false
          if (M) { btn.disabled = was; refresh(); }
        };
        if (M) go();
        else {
          var pend = pendingReqs()[0];
          openModal(pend ? { mode: "lead", request_id: pend.id } : { mode: "user-new", entry: "settings" }).then(function () { setTimeout(go, 350); });
        }
      }
    });
    var logBtn = $("#wbx-log-btn"), log = $("#wbx-log");
    var logEntries = [];
    function logOpen(on) { log.hidden = !on; logBtn.setAttribute("aria-pressed", String(on)); renderLog(); }
    logBtn.addEventListener("click", function () { logOpen(log.hidden); });
    $("#wbx-log-close").addEventListener("click", function () { logOpen(false); });
    api.subscribeLog(function (entries) { logEntries = entries; renderLog(); });
    function renderLog() {
      if (log.hidden) return;
      var list = $("#wbx-log-list");
      list.textContent = "";
      logEntries.slice(0, 40).forEach(function (en) {
        add(list, [h("div", { class: "wbx-log-row" },
          h("span", { class: "m" }, en.method), h("span", { class: "s" + (typeof en.status === "number" && en.status >= 400 ? " e" : "") }, String(en.status)), h("span", { class: "p" }, en.path + (en.error ? "  → " + en.error : "")),
          en.body ? h("span", { class: "b" }, JSON.stringify(en.body)) : null)]);
      });
    }
    var themeBtn = $("#wbx-theme");
    themeBtn.addEventListener("click", function () {
      var light = document.documentElement.dataset.theme !== "light";
      document.documentElement.dataset.theme = light ? "light" : "dark";
      themeBtn.setAttribute("aria-pressed", String(light));
      themeBtn.textContent = light ? "다크 테마" : "라이트 테마";
    });
  }

  // ================================================================== boot
  surf.settings = buildSettings();
  surf.feed = buildFeed();
  surf.session = buildSession();
  surf.launcher = buildLauncher();
  wireWorkbench();

  var pendingLoads = {};
  api.subscribe(function (ev) {
    pendingLoads[ev.type] = true;
    clearTimeout(pendingLoads.t);
    pendingLoads.t = setTimeout(function () {
      var jobs = [];
      if (pendingLoads.slots) jobs.push(loadSlots());
      if (pendingLoads.requests) jobs.push(loadRequests());
      if (pendingLoads.sessions || pendingLoads.slots) jobs.push(loadSessions());
      pendingLoads = {};
      Promise.all(jobs).then(function () { updateAll(); rerunSim(); });
    }, 30);
  });
  Promise.all([loadSlots(), loadRequests(), loadSessions()]).then(function () {
    setView("all");
    updateAll();
  });
  setInterval(function () { if (!M) { surf.feed.update(); } }, 30000);
})();
