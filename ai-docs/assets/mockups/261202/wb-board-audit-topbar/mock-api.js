(function (global) {
  "use strict";

  // Mock adapter mirroring the expected whiteboard audit API contracts.
  // Production code can swap this adapter for live fetch('/s/:rid/board-audit*') calls.
  var FINDINGS_FULL = [
    {
      id: "f-2012",
      kind: "settled-open-item",
      topic: "electron-unified-titlebar",
      itemRef: "(2012)",
      evidenceRef: "e10339",
      title: "미결 항목 (2012)이 이미 해결된 상태예요",
      detail: "로그 e10339 및 후속 커밋에서 macOS·Windows 타이틀바 높이 통일(36px)이 이미 확정·반영되었습니다.",
      suggestion: "제안: (2012) 항목을 resolved 상태로 정리"
    },
    {
      id: "f-close-topic",
      kind: "awaiting-close",
      topic: "wb-scroll-anchor-stabilization",
      itemRef: null,
      evidenceRef: "e10318",
      title: "완료된 토픽이 종료 대기 중이에요",
      detail: "열린 질문과 체크리스트가 모두 종결되었고, 최종 보고(e10318) 이후 후속 변경이 없습니다.",
      suggestion: "제안: 토픽을 종료(closed) 상태로 마감"
    }
  ];

  var FINDINGS_TOPIC = [
    {
      id: "f-2012-topic",
      kind: "settled-open-item",
      topic: "electron-unified-titlebar",
      itemRef: "(2012)",
      evidenceRef: "e10339",
      title: "미결 항목 (2012)이 이미 해결된 상태예요",
      detail: "토픽 내 로그 e10339에서 타이틀바 통합 사양(36px) 합의가 완료되었으나 열린 질문 칩이 남아 있습니다.",
      suggestion: "제안: (2012) 항목을 resolved로 반영해 달라고 리드에게 요청됨"
    }
  ];

  function cloneFindings(list) {
    return list.map(function (item) {
      return Object.assign({}, item);
    });
  }

  function startAudit(params) {
    var req = params || {};
    var scope = req.topic ? "topic" : "board";
    var outcome = req.simulatedOutcome || "proposals";
    var runId = "audit-" + Date.now().toString(36);

    return Promise.resolve({
      ok: true,
      runId: runId,
      scope: scope,
      topic: req.topic || null,
      startedAt: Date.now(),
      durationMs: typeof req.durationMs === "number" ? req.durationMs : 4000,
      expectedOutcome: outcome
    });
  }

  function getAuditResult(runInfo) {
    var info = runInfo || {};
    var outcome = info.expectedOutcome || "proposals";
    var scope = info.scope || "board";
    var topic = info.topic || null;

    if (outcome === "error") {
      return Promise.resolve({
        ok: false,
        runId: info.runId || "audit-err",
        scope: scope,
        topic: topic,
        errorCode: "AUDIT_TIMEOUT",
        errorMessage: "리드 점검 응답 지연 · 다시 시도"
      });
    }

    if (outcome === "clean") {
      return Promise.resolve({
        ok: true,
        runId: info.runId || "audit-clean",
        scope: scope,
        topic: topic,
        status: "clean",
        findings: [],
        forwardedToLead: false,
        checkedAt: Date.now()
      });
    }

    var findings = scope === "topic" ? cloneFindings(FINDINGS_TOPIC) : cloneFindings(FINDINGS_FULL);
    return Promise.resolve({
      ok: true,
      runId: info.runId || "audit-prop",
      scope: scope,
      topic: topic,
      status: "proposals",
      findings: findings,
      proposalCount: findings.length,
      forwardedToLead: true,
      leadInboxLabel: "리드에게 메일 전달됨",
      checkedAt: Date.now()
    });
  }

  function getPresetSnapshot(presetKey, scopeTopic) {
    if (presetKey === "proposals") {
      var list = scopeTopic ? cloneFindings(FINDINGS_TOPIC) : cloneFindings(FINDINGS_FULL);
      return {
        status: "proposals",
        scope: scopeTopic ? "topic" : "board",
        topic: scopeTopic || null,
        findings: list,
        proposalCount: list.length,
        forwardedToLead: true,
        leadInboxLabel: "리드에게 메일 전달됨"
      };
    }
    if (presetKey === "clean") {
      return {
        status: "clean",
        scope: scopeTopic ? "topic" : "board",
        topic: scopeTopic || null,
        findings: [],
        proposalCount: 0,
        forwardedToLead: false
      };
    }
    if (presetKey === "error") {
      return {
        status: "error",
        scope: scopeTopic ? "topic" : "board",
        topic: scopeTopic || null,
        errorMessage: "점검 실패 · 재시도"
      };
    }
    return { status: presetKey, findings: [] };
  }

  global.WsBoardAuditMockApi = {
    startAudit: startAudit,
    getAuditResult: getAuditResult,
    getPresetSnapshot: getPresetSnapshot
  };
})(window);
