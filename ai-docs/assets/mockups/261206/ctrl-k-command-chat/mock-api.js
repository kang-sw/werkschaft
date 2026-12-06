/* Mock adapter. Mirrors the intended production contract:
 *   quick(q)            -> {ok, items[]}            ~ /search/quick (topics > panels > open asks)
 *   search(prefix, q)   -> Promise<{ok, groups[]}>  ~ whiteboard / tickets / sessions / ConvSearch / /fs/find / /audit/search
 *   ask(prompt, opts)   -> Promise<{ok, stream, tools, refs, view, digest}>   read-only per-lead mini-assistant
 *   sendDigest(digest)  -> Promise<{ok, to, locked:"lead-only"}> mail locked to id:<Parent.ReplyID>
 *   history()/pushHistory(m), getHarness()/setHarness(h), miniSrc()
 * UI code must only use window.CqApi. */
(function () {
  var F = window.CQ_FIXTURES;
  var sleep = function (ms) { return new Promise(function (r) { setTimeout(r, ms); }); };
  var hist = JSON.parse(JSON.stringify(F.history));
  var pinned = null; // null = follow current lead
  try { pinned = localStorage.getItem("cq.harness") || null; } catch (e) { /* opaque origin */ }

  function norm(s) { return String(s || "").toLowerCase().trim(); }
  function hit(item, q) {
    if (!q) return true;
    var hay = norm([item.title, item.sub, item.id, item.text, item.file, item.p, item.label, item.desc].join(" "));
    return q.split(/\s+/).every(function (t) { return hay.indexOf(t) >= 0; });
  }
  function mk(group, list, q, map) {
    return { label: group, items: list.filter(function (i) { return hit(i, q); }).map(map) };
  }
  function pv(title, sub) { return title + "\n" + (sub || ""); }

  function quick(raw) {
    var q = norm(raw), out = [];
    function add(list, kind, label) {
      list.forEach(function (i) {
        if (hit(i, q) && out.length < 4) out.push({ kind: kind, kindLabel: label, id: i.id, title: i.title, status: i.status, tone: i.tone, sub: i.sub });
      });
    }
    add(F.topics, "topic", "토픽"); add(F.panels, "panel", "패널"); add(F.tickets, "ticket", "티켓");
    add(F.asks.filter(function (a) { return a.status === "open"; }), "ask", "열린 ask");
    return { ok: true, items: out };
  }

  function search(prefix, raw) {
    var q = norm(raw), groups;
    switch (prefix) {
      case "?":
        groups = [{ label: "접두어 치트시트 (VS Code Quick Open 8종)", items: F.prefixes.filter(function (x) { return hit(x, q); }).map(function (x) {
          return { kind: "prefix", id: x.p, icon: x.p, title: x.label, sub: x.desc, preview: x.label + "\n" + x.desc + "\n\nEnter → '" + x.p + "' 모드로 전환합니다." };
        }) }];
        break;
      case ">":
        groups = [mk("커맨드 · 액션 · 설정", F.commands, q, function (c) { return { kind: "cmd", id: c.id, icon: c.icon, title: c.title, sub: c.sub, keys: c.keys, preview: pv(c.title, c.sub) }; })];
        break;
      case "@":
        groups = [
          mk("토픽", F.topics, q, function (t) { return { kind: "topic", id: t.id, icon: "▤", title: t.title, sub: t.sub, status: t.status, tone: t.tone, preview: pv(t.title, t.sub) }; }),
          mk("패널", F.panels, q, function (t) { return { kind: "panel", id: t.id, icon: "▦", title: t.title, sub: t.sub, status: t.status, tone: t.tone, preview: pv(t.title, t.sub) }; }),
          mk("항목 (entry)", F.entries, q, function (e) { return { kind: "entry", id: e.id, icon: "e", title: e.id + " · " + e.title, sub: e.sub, preview: pv(e.id, e.title + "\n" + e.sub) }; })
        ];
        break;
      case ":":
        groups = [
          mk("티켓", F.tickets, q, function (t) { return { kind: "ticket", id: t.id, icon: "T", title: t.id + " · " + t.title, sub: t.sub, status: t.status, tone: t.tone, preview: pv(t.id + " " + t.title, t.sub + "\nstatus: " + t.status) }; }),
          mk("Ask (nn)", F.asks, q.replace(/[()]/g, ""), function (a) { return { kind: "ask", id: a.id, icon: "?", title: "(" + a.id + ") " + a.title, sub: a.sub, status: a.status, tone: a.tone, preview: pv("ask (" + a.id + ")", a.title) }; })
        ];
        break;
      case "#":
        groups = [
          mk("리드 세션", F.sessions.filter(function (s) { return s.kind === "lead"; }), q, function (s) { return { kind: "session", id: s.id, icon: "#", title: s.title, sub: s.sub, status: s.status, tone: s.tone, preview: s.detail }; }),
          mk("서브에이전트", F.sessions.filter(function (s) { return s.kind === "sub"; }), q, function (s) { return { kind: "session", id: s.id, icon: "#", title: s.title, sub: s.sub, status: s.status, tone: s.tone, preview: s.detail }; })
        ];
        break;
      case "/":
        groups = [
          mk("워크스페이스 파일", F.files, q, function (f) { return { kind: "file", id: f.id, icon: "▭", title: f.title, sub: f.sub, hl: q, preview: f.body }; }),
          mk("심볼 · 본문", F.symbols, q, function (c) { return { kind: "line", id: c.id, icon: "ƒ", title: c.text, sub: c.file + ":" + c.line, hl: q, preview: c.ctx.map(function (l, i) { return (c.line + i) + "  " + l; }).join("\n") }; })
        ];
        break;
      case "\"":
        groups = [{ label: "대화 기록 · 세션 간 FTS (ConvSearch)", items: F.conv.filter(function (c) { return hit(c, q); }).map(function (c) {
          return { kind: "conv", id: c.id, icon: "”", title: c.text, sub: c.session + " · " + c.when + " · " + c.ref, hl: q, preview: c.session + " · " + c.when + "\n\n" + c.text + "\n\n→ " + c.ref };
        }) }];
        break;
      case "!":
        groups = [{ label: "감사 · 트래커 로그 · exec", items: F.audit.filter(function (a) { return hit(a, q); }).map(function (a) {
          return { kind: a.kind, id: a.id, icon: a.kind === "tracker" ? "◆" : a.kind === "exec" ? "▶" : "◇", title: a.title, sub: a.sub, hl: q, preview: a.detail };
        }) }];
        break;
      default: groups = [];
    }
    groups = groups.filter(function (g) { return g.items.length; });
    return sleep(prefix === "\"" ? 160 : 60).then(function () { return { ok: true, groups: groups }; });
  }

  var ANSWERS = [
    [/rig|리그|기즈모/, "Rig Studio 토픽을 읽기 전용으로 확인했습니다. Wave 1은 `661cfa735`로 머지됐고, 열린 항목은 Clip V2 sentinel 기본값(2541)입니다.", [["topic", "rig-studio-wave1"], ["entry", "e7657"], ["ask", "(2541)"]],
      [{ name: "ws/whiteboard.query", arg: "topic=rig-studio-wave1", ms: 220 }, { name: "ws/tickets.query", arg: "query=rig studio", ms: 310 }], true],
    [/스카이|배경|scenery/, "스카이박스 팩은 장식 기능이라 T1 상한이 적용됩니다(T-2518). 메타데이터 필드만 확정되면 patch로 진행 가능합니다.", [["topic", "skybox-scenery"], ["ticket", "T-2518"]],
      [{ name: "ws/whiteboard.query", arg: "topic=skybox-scenery", ms: 190 }], false],
    [/ctrl|모달|검색/, "Ctrl+K 재설계는 Option A+(2547=c)로 확정됐습니다: WsCompactComposer 입력, ucmd 행, compact 세션 iframe을 그대로 재사용하고 새 UI 변형은 0개입니다.", [["topic", "ctrl-k-rework"], ["ask", "(2547)"], ["ticket", "T-2561"]],
      [{ name: "ws/whiteboard.query", arg: "topic=ctrl-k-rework", ms: 180 }, { name: "ws/tickets.query", arg: "stem=ctrl-k", ms: 260 }], false]
  ];

  function ask(prompt, opts) {
    var p = norm(prompt);
    if (p === "에러테스트") return sleep(500).then(function () { return { ok: false, error: { code: "agent_timeout", message: "미니 어시스턴트가 응답하지 않습니다. 다시 시도해 주세요." } }; });
    var text = "화이트보드와 리드 히스토리를 읽기 전용으로 확인했습니다. \"" + prompt + "\"와 직접 일치하는 결정은 없지만 관련 토픽은 아래 참조에 있습니다.";
    var refs = [["topic", "ctrl-k-rework"]], tools = [{ name: "ws/whiteboard.query", arg: "q=" + String(prompt).slice(0, 18), ms: 200 }], view = false;
    for (var i = 0; i < ANSWERS.length; i++) if (ANSWERS[i][0].test(p)) { text = ANSWERS[i][1]; refs = ANSWERS[i][2]; tools = ANSWERS[i][3]; view = ANSWERS[i][4]; break; }
    var wantMail = /메일/.test(p);
    if (wantMail) tools = tools.concat([{ name: "ws/mailbox.send", arg: "to=" + F.lead.parentReplyId, ms: 130 }]);
    var h = (opts && opts.harness) || (pinned ? pinned : F.lead.harness);
    var digest = { sent: false, to: F.lead.parentReplyId, subject: "[확인 요청] " + String(prompt).slice(0, 28), body: text.replace(/`/g, ""), auto: wantMail };
    return sleep(450).then(function () {
      return { ok: true, harness: h, tier: F.lead.tier, refs: refs, tools: tools, digest: digest, view: view ? { title: "Rig Studio Wave 1 · 상태 요약", rows: [["머지", "661cfa735"], ["열린 ask", "(2541)"], ["다음", "Wave 2 mockup"]] } : null,
        stream: function (onChunk, signal) {
          var words = text.split(/(\s+)/), i = 0;
          return new Promise(function (res) {
            (function tick() {
              if (signal && signal.aborted) return res({ aborted: true });
              if (i >= words.length) return res({ aborted: false });
              onChunk(words[i++]); setTimeout(tick, 22);
            })();
          });
        } };
    });
  }

  /* The recipient is NEVER caller-supplied: always the lead's own Parent.ReplyID. */
  function sendDigest(d) {
    return sleep(500).then(function () { return { ok: true, to: F.lead.parentReplyId, locked: "lead-only", subject: d.subject }; });
  }

  window.CqApi = {
    lead: F.lead, harnesses: F.harnesses, prefixes: F.prefixes,
    quick: quick, search: search, ask: ask, sendDigest: sendDigest,
    miniSrc: function () { return "/s/" + F.lead.miniRid + "?compact=1&hide_composer=1"; },
    history: function () { return hist.slice(); },
    pushHistory: function (m) { hist.push(m); },
    getHarness: function () { return pinned; },
    setHarness: function (h) { pinned = h; try { if (h) localStorage.setItem("cq.harness", h); else localStorage.removeItem("cq.harness"); } catch (e) { /* ignore */ } }
  };
})();
