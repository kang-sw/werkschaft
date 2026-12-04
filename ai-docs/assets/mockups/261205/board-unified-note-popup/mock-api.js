(function (global) {
  "use strict";

  function deepClone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  function createInitialState() {
    return {
      session: {
        id: "board-unified-input",
        title: "보드 입력 통합 및 음성 입력 UX 정리",
        stage: "의논",
        updatedClock: "06:51"
      },
      conversation: [
        {
          id: "msg-1",
          role: "lead",
          author: "Lead",
          clock: "06:49",
          text: "화이트보드의 주제 메모, 질문 메모, 체크 거절 사유, 텍스트 멘션 코멘트를 단일 BoardPopupComposer로 통합하는 시안입니다. 우측 보드에서 각 트리거를 눌러 동작과 닫기/삭제 버튼 옵션(A/B/C)을 비교해 보세요."
        },
        {
          id: "msg-2",
          role: "user",
          author: "Owner",
          clock: "06:50",
          text: "인라인 textarea 확장은 카드 레이아웃이 흔들리니 전부 팝업으로 통일하고, 입력창 좌상단에 딤 처리된 원형 마이크 버튼을 자연스럽게 녹여 봅시다."
        }
      ],
      board: {
        topicKey: "board-unified-input",
        topicLabel: "보드 입력 통합 및 음성 입력 UX 정리",
        recap: "인라인 .note 확장 제거 · 단일 BoardPopupComposer + 원형 마이크 임베드 + 닫기/삭제 분리",
        panelTitle: "설계 요약 패널 · unified-popup-spec.md",
        panelAnchorId: "e402",
        panelParagraphs: [
          {
            id: "p1",
            text: "모든 보드 보조 입력(주제 메모, 정책 질문 메모, 체크 거절 사유, 본문 드래그 멘션 코멘트)은 카드 내부에 인라인 textarea를 펼치지 않고 하나의 BoardPopupComposer 팝업 클래스를 재사용합니다."
          },
          {
            id: "p2",
            text: "입력 웰 좌상단 1행 텍스트 흐름 안에 20px 원형 마이크 버튼을 배치하고 text-indent로 첫 줄만 들여쓰기하면, 두 번째 줄부터는 마이크 아래로 자연스럽게 줄바꿈되며 Backspace로 버튼이 지워지지 않습니다."
          },
          {
            id: "p3",
            text: "작성 중 보드 배경을 잘못 클릭해도 팝업이 닫히지 않도록 바깥 클릭을 무시하고, 임시저장이 남은 항목에는 톤다운된 미리보기 알약을 남겨 클릭 한 번으로 이어서 편집할 수 있게 합니다."
          }
        ],
        defaultSimQuote: "두 번째 줄부터는 마이크 아래로 자연스럽게 줄바꿈되며 Backspace로 버튼이 지워지지 않습니다.",
        policy: {
          id: "2350",
          title: "보드 팝업 닫기(임시저장 유지) vs 삭제(내용 비우기) 기본 버튼 레이아웃",
          rationale: "팝업을 접어도 작성 중이던 초안이 사라지지 않아야 하며, 내용 삭제와 단순 접기가 시각적으로 혼동되지 않아야 합니다.",
          selectedOption: "B",
          options: [
            {
              letter: "A",
              recommended: false,
              text: "작은 × (닫기·초안 유지) + 휴지통 (삭제) 아이콘을 나란히 배치"
            },
            {
              letter: "B",
              recommended: true,
              text: "접기 셰브론(∨) + 휴지통을 배치해 '접어두고 초안 유지' 의미를 직관화"
            },
            {
              letter: "C",
              recommended: false,
              text: "빈 상태엔 × 단독 표시, 텍스트 입력/음성 인식 즉시 휴지통 페이드인"
            }
          ]
        },
        check: {
          id: "2351",
          title: "기존 인라인 textarea.note 제거 후 단일 팝업 앵커링·초안 보존 검증",
          rationale: "OK 체크, 거절(×) 사유 입력, 연필 메모 및 드래그 멘션 간 전환 시 기존 초안이 손실 없이 알약으로 보존되어야 합니다.",
          status: "open" // "open" | "ok" | "no"
        }
      },
      drafts: {
        "topic:board-unified-input": {
          targetKey: "topic:board-unified-input",
          kind: "topic-note",
          topic: "board-unified-input",
          badge: "주제 메모",
          title: "보드 입력 통합 및 음성 입력 UX 정리",
          text: "모바일 폭에서도 팝업이 뷰포트 좌우 여백 8px 안쪽에 고정되도록 클램핑 유지해 주세요.",
          quote: "",
          staged: false,
          updatedAt: Date.now() - 45000
        }
      }
    };
  }

  const STT_SCRIPTS = {
    "topic-note": [
      "전체 보드에서 ",
      "인라인 메모 확장을 없애고 ",
      "단일 팝업으로 통일하면 ",
      "카드 높이가 흔들리지 않아 ",
      "시선 이동이 훨씬 안정적입니다."
    ],
    "item-note": [
      "옵션 B의 접기 셰브론이 ",
      "초안 유지 의미를 가장 명확하게 전달하지만, ",
      "내용이 없을 때는 옵션 C처럼 ",
      "휴지통을 숨기는 절충안도 좋습니다."
    ],
    "check-note": [
      "다크 모드와 라이트 모드 모두에서 ",
      "원형 마이크와 첫 줄 한글 중앙 정렬이 ",
      "어긋나지 않는지 확인했습니다."
    ],
    "check-reject": [
      "팝업 바깥 여백을 클릭했을 때 ",
      "작성 중인 초안이 닫히지 않고 ",
      "무시 토스트만 뜨도록 보완이 필요합니다."
    ],
    "mention": [
      "이 문장 기준으로는 ",
      "text-indent와 scroll-inner 구조 덕분에 ",
      "긴 메모를 스크롤해도 마이크가 1행과 함께 올라갑니다."
    ]
  };

  class MockBoardApiAdapter {
    constructor() {
      this._state = createInitialState();
    }

    async fetchSessionState() {
      return {
        ok: true,
        data: deepClone(this._state)
      };
    }

    async resetSessionState() {
      this._state = createInitialState();
      return {
        ok: true,
        data: deepClone(this._state)
      };
    }

    getDraft(targetKey) {
      const d = this._state.drafts[targetKey];
      return d ? deepClone(d) : null;
    }

    getAllDrafts() {
      return Object.keys(this._state.drafts).map((k) => deepClone(this._state.drafts[k]));
    }

    async saveDraft(payload) {
      if (!payload || !payload.targetKey) {
        return { ok: false, error: "invalid_target_key" };
      }
      const trimmed = String(payload.text || "").trim();
      const hasQuote = Boolean(String(payload.quote || "").trim());
      // Keep non-empty text drafts; for check-reject or mention without text when merely folded, drop empty unless explicitly staged with text.
      if (!trimmed && !(payload.kind === "mention" && payload.staged && hasQuote)) {
        delete this._state.drafts[payload.targetKey];
        return {
          ok: true,
          deleted: true,
          targetKey: payload.targetKey,
          draft: null,
          updatedAt: Date.now()
        };
      }
      const entry = {
        targetKey: payload.targetKey,
        kind: payload.kind,
        topic: payload.topic || this._state.board.topicKey,
        itemId: payload.itemId || "",
        badge: payload.badge || "",
        title: payload.title || "",
        quote: payload.quote || "",
        text: String(payload.text || ""),
        staged: Boolean(payload.staged),
        updatedAt: Date.now()
      };
      this._state.drafts[payload.targetKey] = entry;
      return {
        ok: true,
        deleted: false,
        targetKey: entry.targetKey,
        draft: deepClone(entry),
        updatedAt: entry.updatedAt
      };
    }

    async deleteDraft(targetKey) {
      const existed = Boolean(this._state.drafts[targetKey]);
      delete this._state.drafts[targetKey];
      return {
        ok: true,
        existed,
        targetKey,
        updatedAt: Date.now()
      };
    }

    async setPolicyOption(letter) {
      const cur = this._state.board.policy.selectedOption;
      const next = cur === letter ? "" : letter;
      this._state.board.policy.selectedOption = next;
      return {
        ok: true,
        itemId: this._state.board.policy.id,
        selectedOption: next
      };
    }

    async setCheckStatus(status) {
      const allowed = ["open", "ok", "no"];
      const next = allowed.indexOf(status) >= 0 ? status : "open";
      this._state.board.check.status = next;
      return {
        ok: true,
        itemId: this._state.board.check.id,
        status: next
      };
    }

    async submitTurn(composerText) {
      const drafts = this.getAllDrafts();
      const policy = this._state.board.policy;
      const check = this._state.board.check;
      const parts = [];

      if (policy.selectedOption) {
        parts.push(`(${policy.id}) ${policy.selectedOption}`);
      }
      if (check.status === "ok") {
        parts.push(`(${check.id}) ok`);
      } else if (check.status === "no") {
        const rejDraft = drafts.find((d) => d.kind === "check-reject");
        parts.push(`(${check.id}) no${rejDraft && rejDraft.text.trim() ? `: ${rejDraft.text.trim()}` : ""}`);
      }

      drafts.forEach((d) => {
        if (d.kind === "check-reject") return;
        const label = d.kind === "topic-note"
          ? `[주제 메모]`
          : d.kind === "mention"
            ? `[멘션 "${d.quote.slice(0, 22)}${d.quote.length > 22 ? "…" : ""}"]`
            : `(${d.itemId}) 메모`;
        if (d.text.trim()) {
          parts.push(`${label} ${d.text.trim()}`);
        } else if (d.kind === "mention") {
          parts.push(label);
        }
      });

      const body = String(composerText || "").trim();
      if (body) parts.push(body);

      if (!parts.length) {
        return { ok: false, error: "nothing_to_send" };
      }

      const now = new Date();
      const clock = String(now.getHours()).padStart(2, "0") + ":" + String(now.getMinutes()).padStart(2, "0");
      const msg = {
        id: "msg-" + Date.now(),
        role: "user",
        author: "Owner",
        clock,
        text: parts.join("\n")
      };
      this._state.conversation.push(msg);

      // Clear staged drafts and reset transient answers after send
      this._state.drafts = {};
      return {
        ok: true,
        message: deepClone(msg),
        clearedCount: drafts.length
      };
    }

    createMockVoiceStream(opts) {
      const kind = (opts && opts.kind) || "item-note";
      const chunks = (STT_SCRIPTS[kind] || STT_SCRIPTS["item-note"]).slice();
      let idx = 0;
      let timer = null;
      let stopped = false;
      let accumulated = "";

      function tick() {
        if (stopped) return;
        if (idx >= chunks.length) {
          stopped = true;
          if (opts && typeof opts.onComplete === "function") {
            opts.onComplete(accumulated);
          }
          return;
        }
        accumulated += chunks[idx++];
        if (opts && typeof opts.onPartial === "function") {
          opts.onPartial(accumulated);
        }
        timer = global.setTimeout(tick, 420);
      }

      timer = global.setTimeout(tick, 280);

      return {
        stop: function () {
          if (stopped) return accumulated;
          stopped = true;
          if (timer) global.clearTimeout(timer);
          if (opts && typeof opts.onComplete === "function") {
            opts.onComplete(accumulated);
          }
          return accumulated;
        },
        cancel: function () {
          if (stopped) return;
          stopped = true;
          if (timer) global.clearTimeout(timer);
          if (opts && typeof opts.onCancel === "function") {
            opts.onCancel();
          }
        }
      };
    }
  }

  global.MockBoardApi = new MockBoardApiAdapter();
})(window);
