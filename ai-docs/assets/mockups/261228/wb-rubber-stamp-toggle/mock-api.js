/**
 * mock-api.js
 * Decoupled mock backend & delivery-time commit adapter for the whiteboard
 * Rubber-Stamp (자율 승인) toggle interactive mockup.
 *
 * Models the Owner-settled contract ((9943)+(9956)=a + #p1113):
 *   1. Clicking the header toggle stages a draft action locally (NO DB write,
 *      NO agent turn wake).
 *   2. Toggling again or removing the capsule before Send is a pure no-op.
 *   3. Stamp-only sends (empty text) are valid.
 *   4. Idle send commits atomically right before turn start.
 *      Busy send places message + staged action in the Held Outbox (DB stays
 *      unchanged). Cancelling Held restores the capsule with zero DB rollback.
 *      Draining Held at the next turn start commits DB + badge atomically.
 *
 * Pure ES6 module-free IIFE exposing window.MockStampAPI with zero DOM refs.
 */
(function (global) {
  "use strict";

  var INITIAL_TOPICS = [
    {
      id: "topic-scenery",
      title: "고정 패널 시너리 팝업 시 검정 화면 버그",
      state: "discuss",
      stateLabel: "논의",
      eta: "18분",
      updatedAt: "방금",
      recap: "GPU 컴포지팅 레이어 분리 원인은 확인됨. 팝업 backdrop-filter 폴백 적용 여부 결정 대기.",
      rubberStamp: false,
      asks: [
        {
          id: "9961",
          kind: "policy",
          title: "팝업 배경 처리 방식을 어느 쪽으로 고정할까요?",
          options: [
            { key: "a", text: "반투명 단색 폴백 (저사양 GPU 안전)" },
            { key: "b", text: "blur 유지 + WebGL 감지 시 폴백" }
          ],
          rec: "a"
        },
        {
          id: "9962",
          kind: "technical",
          title: "리사이즈 중 backdrop 캐시 무효화 가드를 추가합니다.",
          detail: "회귀 테스트 2건 통과 확인 후 자율 승인 시 자동 진행 대상."
        }
      ]
    },
    {
      id: "topic-cache",
      title: "원격 빌드 캐시 정리 주기 자동화",
      state: "impl",
      stateLabel: "구현",
      eta: "12분",
      updatedAt: "3분 전",
      recap: "7일 초과 미사용 오브젝트 자동 정리 스크립트 작성 완료. 드라이런 로그 검증 중.",
      rubberStamp: true,
      asks: [
        {
          id: "9968",
          kind: "announced",
          title: "디스크 사용률 85% 임계치 도달 시 사전 알림 없이 정리 실행",
          detail: "현재 자율 승인 활성 상태라 다음 턴에서 즉시 확정될 수 있습니다."
        }
      ]
    }
  ];

  function clone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  function nowTime() {
    var d = new Date();
    var p = function (n) { return String(n).padStart(2, "0"); };
    return p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
  }

  var state = null;
  var listeners = [];
  var seq = { msg: 1, held: 1, log: 1 };

  function initState() {
    seq = { msg: 1, held: 1, log: 1 };
    state = {
      agentBusy: false,
      topics: clone(INITIAL_TOPICS),
      // Staged client-side draft buffer (NOT persisted to DB!)
      stagedActions: [],
      // Staged board answer chips: { id, answer, topicId }
      stagedAnswers: [],
      // Held / queued outbox messages (DB unchanged until drained!)
      heldOutbox: [],
      // Delivered conversation history
      delivered: [],
      // Exact delivery-time state transition audit log
      logs: [
        {
          seq: seq.log++,
          at: nowTime(),
          kind: "init",
          topicId: null,
          summary: "초기 DB 로드 완료 — topic-scenery: OFF, topic-cache: ON"
        }
      ]
    };
  }

  function emit() {
    var snap = getSnapshot();
    listeners.forEach(function (fn) {
      try { fn(snap); } catch (err) { /* ignore subscriber error */ }
    });
  }

  function findTopic(topicId) {
    for (var i = 0; i < state.topics.length; i++) {
      if (state.topics[i].id === topicId) return state.topics[i];
    }
    return null;
  }

  function pushLog(kind, topicId, summary, detail) {
    state.logs.unshift({
      seq: seq.log++,
      at: nowTime(),
      kind: kind,
      topicId: topicId || null,
      summary: summary,
      detail: detail || ""
    });
    if (state.logs.length > 40) state.logs.length = 40;
  }

  function getSnapshot() {
    return clone({
      agentBusy: state.agentBusy,
      topics: state.topics,
      stagedActions: state.stagedActions,
      stagedAnswers: state.stagedAnswers,
      heldOutbox: state.heldOutbox,
      delivered: state.delivered,
      logs: state.logs
    });
  }

  function hasHeldActionFor(topicId) {
    for (var i = 0; i < state.heldOutbox.length; i++) {
      var acts = state.heldOutbox[i].stagedActions || [];
      for (var j = 0; j < acts.length; j++) {
        if (acts[j].topicId === topicId) return acts[j];
      }
    }
    return null;
  }

  function getTopicVisualState(topicId) {
    var topic = findTopic(topicId);
    if (!topic) return "off";
    var staged = state.stagedActions.find(function (a) { return a.topicId === topicId; });
    if (staged) {
      return staged.targetValue ? "staged-on" : "staged-off";
    }
    var held = hasHeldActionFor(topicId);
    if (held) {
      return held.targetValue ? "held-on" : "held-off";
    }
    return topic.rubberStamp ? "committed-on" : "off";
  }

  /**
   * Toggle header button: strictly stages or unstages a draft action in composer.
   * Never mutates topic.rubberStamp (DB).
   */
  function toggleStageRubberStamp(topicId) {
    var topic = findTopic(topicId);
    if (!topic) return { ok: false, error: "not_found", message: "토픽을 찾을 수 없습니다." };

    var idx = state.stagedActions.findIndex(function (a) { return a.topicId === topicId; });
    if (idx >= 0) {
      var removed = state.stagedActions.splice(idx, 1)[0];
      pushLog(
        "unstaged",
        topicId,
        "스테이징 해제 (no-op) — DB 변경 없음",
        "[" + topic.title + "] " + (removed.targetValue ? "ON" : "OFF") + " 요청 취소됨 (DB=" + (topic.rubberStamp ? "ON" : "OFF") + ")"
      );
      emit();
      return { ok: true, result: "unstaged", dbValue: topic.rubberStamp };
    }

    var held = hasHeldActionFor(topicId);
    if (held) {
      pushLog(
        "blocked",
        topicId,
        "보류 큐에 이미 전환 요청이 대기 중입니다",
        "보류 취소로 복원하거나 전달 확정을 먼저 실행하세요."
      );
      emit();
      return { ok: false, error: "already_held", message: "보류 큐에 이미 대기 중인 전환 요청이 있습니다." };
    }

    var targetValue = !topic.rubberStamp;
    var action = {
      kind: "rubber-stamp",
      topicId: topicId,
      topicTitle: topic.title,
      prevValue: topic.rubberStamp,
      targetValue: targetValue,
      stagedAt: nowTime()
    };
    state.stagedActions.push(action);
    pushLog(
      "staged",
      topicId,
      (targetValue ? "활성화(ON)" : "수동 복귀(OFF)") + " 캡슐 스테이징 — DB 미변경",
      "[" + topic.title + "] 전송 전까지 DB=" + (topic.rubberStamp ? "ON" : "OFF") + " 유지"
    );
    emit();
    return { ok: true, result: "staged", action: clone(action), dbValue: topic.rubberStamp };
  }

  function unstageAction(topicId) {
    var idx = state.stagedActions.findIndex(function (a) { return a.topicId === topicId; });
    if (idx < 0) return { ok: false, error: "not_staged" };
    var removed = state.stagedActions.splice(idx, 1)[0];
    var topic = findTopic(topicId);
    pushLog(
      "unstaged",
      topicId,
      "캡슐 × 삭제 (no-op) — DB 변경 없음",
      "[" + removed.topicTitle + "] " + (removed.targetValue ? "ON" : "OFF") + " 예약 해제 (DB=" + (topic && topic.rubberStamp ? "ON" : "OFF") + ")"
    );
    emit();
    return { ok: true, removed: clone(removed) };
  }

  function toggleStageAnswer(topicId, askId, answer) {
    var idx = state.stagedAnswers.findIndex(function (c) { return c.id === askId; });
    if (idx >= 0) {
      if (state.stagedAnswers[idx].answer === answer) {
        state.stagedAnswers.splice(idx, 1);
      } else {
        state.stagedAnswers[idx].answer = answer;
      }
    } else {
      state.stagedAnswers.push({ id: askId, answer: answer, topicId: topicId });
    }
    emit();
    return { ok: true };
  }

  function removeStageAnswer(askId) {
    var idx = state.stagedAnswers.findIndex(function (c) { return c.id === askId; });
    if (idx >= 0) state.stagedAnswers.splice(idx, 1);
    emit();
    return { ok: true };
  }

  function setAgentBusy(busy) {
    state.agentBusy = !!busy;
    pushLog(
      "mode",
      null,
      state.agentBusy
        ? "에이전트 모드 전환 → 작업 중 (전송 시 보류 큐 대기)"
        : "에이전트 모드 전환 → 유휴 (전송 시 즉시 전달·확정)"
    );
    emit();
    return { ok: true, agentBusy: state.agentBusy };
  }

  function commitActionsAtomically(actions, via) {
    var committed = [];
    actions.forEach(function (act) {
      var topic = findTopic(act.topicId);
      if (!topic) return;
      var before = topic.rubberStamp;
      topic.rubberStamp = !!act.targetValue;
      topic.updatedAt = "방금";
      committed.push({
        topicId: topic.id,
        topicTitle: topic.title,
        before: before,
        after: topic.rubberStamp
      });
      pushLog(
        "committed",
        topic.id,
        "DB 원자적 확정 (" + via + "): " + (before ? "ON" : "OFF") + " → " + (topic.rubberStamp ? "ON" : "OFF"),
        "[" + topic.title + "] 턴 시작 직전 커밋 완료"
      );
    });
    return committed;
  }

  /**
   * Mirrors real POST /api/send contract.
   * Empty text IS valid when stagedActions or stagedAnswers is non-empty.
   */
  function sendMessage(rawText) {
    var text = typeof rawText === "string" ? rawText.trim() : "";
    var actions = clone(state.stagedActions);
    var answers = clone(state.stagedAnswers);

    if (!text && !actions.length && !answers.length) {
      return { ok: false, error: "empty_payload", message: "메시지 또는 대기 중인 캡슐이 없습니다." };
    }

    // Drain composer staging buffer
    state.stagedActions = [];
    state.stagedAnswers = [];

    if (!state.agentBusy) {
      // Idle path: commit right before turn start
      var committed = commitActionsAtomically(actions, "유휴 즉시 전달");
      var msg = {
        id: "m-" + seq.msg++,
        sentAt: nowTime(),
        text: text,
        answers: answers,
        stagedActions: actions,
        committed: committed,
        via: "idle"
      };
      state.delivered.push(msg);
      if (!actions.length) {
        pushLog("delivered", null, "메시지 즉시 전달 완료", text || "답변 칩 전송");
      }
      emit();
      return { ok: true, status: "delivered", message: clone(msg), committed: committed };
    }

    // Busy path: enqueue into Held Outbox (DB stays untouched!)
    var held = {
      id: "h-" + seq.held++,
      queuedAt: nowTime(),
      text: text,
      answers: answers,
      stagedActions: actions
    };
    state.heldOutbox.push(held);
    if (actions.length) {
      actions.forEach(function (act) {
        var topic = findTopic(act.topicId);
        pushLog(
          "held",
          act.topicId,
          "보류 큐 대기 (DB 미변경 · 현재 DB=" + (topic && topic.rubberStamp ? "ON" : "OFF") + ")",
          "[" + act.topicTitle + "] " + (act.targetValue ? "ON" : "OFF") + " 요청이 " + held.id + "에 적재됨"
        );
      });
    } else {
      pushLog("held", null, "보류 큐 적재 (" + held.id + ")", text || "답변 칩만 보류");
    }
    emit();
    return { ok: true, status: "held", held: clone(held) };
  }

  /**
   * Cancel a Held Outbox item and restore its text, answers, and staged actions
   * cleanly back into the composer with zero DB rollback.
   */
  function cancelHeld(heldId) {
    var idx = state.heldOutbox.findIndex(function (h) { return h.id === heldId; });
    if (idx < 0) return { ok: false, error: "not_found" };
    var item = state.heldOutbox.splice(idx, 1)[0];

    // Restore staged actions (avoid duplicate topic keys)
    item.stagedActions.forEach(function (act) {
      var exists = state.stagedActions.some(function (a) { return a.topicId === act.topicId; });
      if (!exists) state.stagedActions.push(act);
    });
    // Restore answers
    item.answers.forEach(function (ans) {
      var exists = state.stagedAnswers.some(function (a) { return a.id === ans.id; });
      if (!exists) state.stagedAnswers.push(ans);
    });

    pushLog(
      "restored",
      item.stagedActions[0] ? item.stagedActions[0].topicId : null,
      "보류 취소 → 컴포저로 복원 (DB 롤백 0건)",
      item.id + " 취소 완료 · 스테이징 캡슐 " + item.stagedActions.length + "건 복원"
    );
    emit();
    return { ok: true, restored: clone(item) };
  }

  /**
   * Simulates the agent draining the oldest held message to open its next turn,
   * flipping DB rubberStamp + badge atomically at delivery time.
   */
  function drainHeldTurn(heldId) {
    var idx = heldId
      ? state.heldOutbox.findIndex(function (h) { return h.id === heldId; })
      : 0;
    if (idx < 0 || idx >= state.heldOutbox.length) {
      return { ok: false, error: "no_held" };
    }
    var item = state.heldOutbox.splice(idx, 1)[0];
    var committed = commitActionsAtomically(item.stagedActions, "보류 큐 드레인");
    var msg = {
      id: "m-" + seq.msg++,
      sentAt: nowTime(),
      text: item.text,
      answers: item.answers,
      stagedActions: item.stagedActions,
      committed: committed,
      via: "drained",
      fromHeldId: item.id
    };
    state.delivered.push(msg);
    if (!item.stagedActions.length) {
      pushLog("delivered", null, "보류 메시지 전달 확정 (" + item.id + ")", item.text || "답변 칩 전달");
    }
    emit();
    return { ok: true, status: "delivered", message: clone(msg), committed: committed };
  }

  function reset() {
    initState();
    emit();
    return getSnapshot();
  }

  function subscribe(fn) {
    if (typeof fn !== "function") return function () {};
    listeners.push(fn);
    return function () {
      listeners = listeners.filter(function (x) { return x !== fn; });
    };
  }

  initState();

  global.MockStampAPI = {
    getSnapshot: getSnapshot,
    getTopicVisualState: getTopicVisualState,
    toggleStageRubberStamp: toggleStageRubberStamp,
    unstageAction: unstageAction,
    toggleStageAnswer: toggleStageAnswer,
    removeStageAnswer: removeStageAnswer,
    setAgentBusy: setAgentBusy,
    sendMessage: sendMessage,
    cancelHeld: cancelHeld,
    drainHeldTurn: drainHeldTurn,
    reset: reset,
    subscribe: subscribe
  };
})(window);
