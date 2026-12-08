# Playbook Audit & Overhaul — Windows-to-Mac Handoff Packet (2026-12-08)

> **WIP Handoff Artifact on `impl/develop/playbook-diet-workers-core` ONLY.**
> Delete this file (`git rm ai-docs/playbook-audit-handoff-261208.md`) before final review/merge of `impl/develop/playbook-diet-workers-core` into `develop`.
> Never merge this temporary handoff file into `develop`.

## 1. Executive Summary & Current Stage

- **Goal:** Full playbook audit & overhaul across `agents-plugin-wsflow/rsrc/`, `conventions/`, and Go dynamic prompt assembly (`internal/mcp`, `internal/wsagent`), removing hand-holding/duplication while preserving runtime invariants and downstream neutrality (`AGENTS.md` Architecture Rule 4).
- **Working Agreement (`(11)=a` + owner directive 2026-12-08):**
  - Subagents are used **only for read-only exploration** (and later mechanical file application + `w5090`/local verification once prose is finalized).
  - **All playbook prose editing is reviewed 1-on-1 with the owner, one file or tight pair at a time**, before applying edits.
  - Whiteboards and chat are in Korean; all shipped playbooks, prompts, commits, and code comments are in English.
  - Maximum delegation applies: lead never reads repo files or runs shell commands directly.
- **Current Stage:** **Wave 1 — Branch 1 (`impl/develop/playbook-diet-workers-core`), 8 of 10 units finalized in 1-on-1 prose review.**
  - **Paused at:** Owner check **`(27)`** on File 08 (`executor-wrapup.md` 49->24L, `subagent-rules.md` 46->29L).
  - **Pre-fetched & ready to present immediately (zero extra exploration needed):**
    - **File 09:** `worker-supervisor-alert.md` (58L) + `worker-supervisor-triage.md` (55L) — verbatim text + executable `Stage.Schema` / JSON-fence contract + test pins in **Appendix D**.
    - **Step 10:** Go runtime prompt assembly dedup (`D1`–`D6`) + orphan `builtin:explore` (`instructions/explore.md`, 1L) + test pins in **Appendix E**.

## 2. Branch, Commit, Worktree & Lease Status

- **Branch pushed to `origin`:** `origin/impl/develop/playbook-diet-workers-core`
  - **Base SHA (`develop` when branch started):** `79ddebb3e98d1f34df751de9f1f369df375a8dcc`
  - **Current `develop` HEAD at handoff time:** `a7a0c43a440fab4188dacfe70e4082d92fdd9977`
  - **Commit 1 (`ced2f3f1fbc7cf2ae4219075f3e443cf5817045e`):** **STALE DRAFT ONLY** (Codex-generated early draft made *before* `(11)=a` switched to 1-on-1 collaborative prose review). **Do NOT merge `ced2f3f1f` as-is!** When applying finalized Branch 1 edits after Step 10, rebase onto current `develop` (or reset branch changes cleanly against `develop`) and apply the exact 1-on-1 finalized drafts in Appendix C + File 09 + Step 10.
  - **Commit 2 (HEAD of `origin/impl/develop/playbook-diet-workers-core`):** Adds this handoff file (`ai-docs/playbook-audit-handoff-261208.md`).
- **Windows Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\client-error-colonial` released cleanly after push (0 leased worktrees on Windows from this session).
- **Ticket Leases:** None acquired by this session (0 ticket leases). No ticket file was created yet (the 0.56 `implementer.md` complete-deletion follow-up ticket noted in `(24)=a` is still to be created when landing Branch 1).
- **Active Workers:** 0 active workers.

## 3. Settled Branch 1 Inventory (Files 01–08)

| # | Unit | Decision | Summary | Final Draft Location |
|---|---|---|---|---|
| 01 | `rsrc/worker-stop-protocol.md` | `(13..16)=a` | 207 -> 102L (-51%); parent-branch merge cmd removed, pre-edit contract audit condensed, Report 16->compact optional-omit, visual-ref rule moved out | Appendix C (`p6`) |
| 01b | `internal/mcp/session_state.go` + `implement_resolver.go` | `(17..19)=a` | Route dynamic todos 6 -> 5 (legacy `merge` todo removed), slim `renderImplementRaw` (drop duplicate `Agenda:`/`Conditions:` dump), promote `impl-playbook` to static `includes:` on ticket workers (T0) | Appendix C (`p7`) |
| 02 | `rsrc/impl-playbook.md` | `(20)=ok` | 74 -> 28L (-62%); `§Mechanical-Edit` removed, harness repair / anti-backpatch / contract ambiguity preserved + **always report total warning count when warnings occur** | Appendix C (`p9`) |
| 03 | `rsrc/ticket-worker.md` & `rsrc/ticket-worker-elevated.md` | `(21)=ok` | `ticket-worker` 41 -> 33L, `ticket-worker-elevated` 72 -> 54L; both statically include `impl-playbook` so rules survive compaction 100% | Appendix C (`p10`) |
| 04 | `rsrc/implementer/delegate-implementer.md` & `delegate-report.md` | `(22)=ok` | `delegate-implementer` 102 -> 64L; `delegate-report` 22L kept verbatim | Appendix C (`p11`) |
| 05 | `rsrc/implementer/implementer.md` | `(23)=a`, `(24)=a` | 88 -> 20L thin deprecation pointer stub (T0): keeps frontmatter + 5 `variables:` for backward compat, body directs callers to `delegate-implementer`, update 3 Go tests + file 0.56 deletion follow-up ticket | Appendix C (`p15`) |
| 06 | `rsrc/explore.md` | `(25)=b` | 45 -> 38L: drop 1 redundant opener sentence + require only `## Answer` / `## Evidence`, omit other 3 headings when empty (update 3 goldens + 1 test) | Appendix C (`p13`) |
| 07 | `rsrc/mockup-writer.md`, `rsrc/lead-mockup.md`, `skills/lead-mockup/SKILL.md` | `(04)=a`, `(26)=a` | `mockup-writer` switches from `worker-stop-protocol` to `delegate-report` (112 -> 80L + 22L report; rendered 319 -> 102L, -68%); `lead-mockup` generalized to **3 modes** (97 -> 90L) adding `live-prototype` via `playbook.render("delegate-implementer:design[:<size>]")` + `AGENTS.md` live UI hook; `SKILL.md` description 1-line update | Appendix C (`p16`, `p17`) |
| 08 | `rsrc/executor-wrapup.md` & `rsrc/subagent-rules.md` | `(09)=a`, **`(27)` OPEN** | T0 compression of orphan fragments: `executor-wrapup` 49 -> 24L (-51%), `subagent-rules` 46 -> 29L (-37%); zero production callers, zero body pins | Appendix C (`p18`) |

## 4. Immediate Next Steps on Home Mac

1. **Confirm `(27)` with owner** (File 08: `executor-wrapup.md` 24L & `subagent-rules.md` 29L — already drafted in Appendix C `p18`).
2. **Present File 09 (`worker-supervisor-alert.md` 58L + `worker-supervisor-triage.md` 55L)** for 1-on-1 prose review using Appendix D (note the strict executable `Stage.Schema` / JSON-fence contract in `worker-supervisor-triage.md` — do not break schema keys or fenced JSON expectations).
3. **Present Step 10 (Go `wsagent`/`playbook_vars` runtime prompt assembly dedup `D1`–`D6` + orphan `builtin:explore` `instructions/explore.md`)** for 1-on-1 confirmation using Appendix E.
4. **Apply finalized Branch 1 edits in a fresh pooled `full` worktree** branched cleanly from current `develop` (discarding the stale `ced2f3f1f` Codex draft and deleting this temporary handoff file):
   - Apply finalized Files 01–09 + Step 10 Go dedup (`session_state.go`, `implement_resolver.go`, `wsagent`/`playbook_vars`, etc.).
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and `agents-plugin-tool/internal/wspackage/generated/` (+ `inventory.json`) and update affected goldens/contract tests (`TestMockupBaseContractRenders`, `test_skill_dispatch_contracts.py`, `explore` goldens, `implementer.md` tests, etc.).
   - Verify affected Go + Python test suites (on Mac locally or remote as appropriate), run `code-review-lite`, create the 0.56 `implementer.md` deletion follow-up ticket, and merge into `develop` (remember review watermark gate on `develop`!).
5. **Continue Wave 1 Branches 2–4 (1-on-1 prose review pattern):**
   - Branch 2: Code reviewers (`code-reviewer.md`, `code-review-lite.md`, `code-review-test.md`, `review-handler.md`, etc. — applying `(05)=a`, `(06)=a`, `(07)=a`).
   - Branch 3: Ticket & Sage reviewers (`ticket-reviewer-design.md` targeted `ready/` read per `(08)=b`, `ticket-handler.md` keeping final `confirm` stop, etc.).
   - Branch 4: Remaining `rsrc/` + `conventions/` files (see Appendix B `p2` full 51-file table).
6. **Wave 2 (`lead-*` & `workflow_manual`):**
   - Lowest priority per `(01)=a`, tackled after Wave 1.
   - Incorporate Appendix F (`논의` lead peer memo): weave core `lead-ticket` / `lead-run` / `lead-delegate` flows (currently 29 KiB / 569L combined vs 107 KiB `workflow_manual`) naturally into `workflow_manual` after diet, and clarify the `Maximum delegation` boundary so ticket authoring always uses `lead-ticket` + `ticket-handler` rather than spawning `delegate-implementer` (Codex).

## 5. Pitfalls & Constraints to Watch on Home Mac

- **Do NOT trust `ced2f3f1f` as finalized edits:** `ced2f3f1f` predates the 1-on-1 prose review (`(11)=a`) and does NOT contain any of the finalized drafts from `(13)`–`(27)`. Always source exact prose from Appendix C below.
- **Delete this file before merge:** `ai-docs/playbook-audit-handoff-261208.md` is a temporary WIP transfer file on `impl/develop/playbook-diet-workers-core`.
- **Two-place byte pins:** Every edit under `agents-plugin-wsflow/rsrc/` must sync both `agents-plugin-wsflow/rsrc/manifest.json` and `agents-plugin-tool/internal/wspackage/generated/` (+ `inventory.json`), plus `agents-plugin-wsflow/skills/` mirror tests if `SKILL.md` changes.
- **Shipped-surface boundary (`AGENTS.md` Rule 4):** Never mention devenv-specific paths, `w5090`, `sys_lock`, or `AGENTS.md` repo-only rules in shipped `rsrc/` or Go prompt templates (e.g., `lead-mockup` `live-prototype` mode must use generic `AGENTS.md` hook language, NOT hardcode `ai-docs/manuals/live-ui-workflow.md`).
- **Colon-spec launch pitfall (`(26)=a`):** `delegate-implementer` is a plan-reserving stem, so `agent.spawn_playbook("delegate-implementer:design:medium")` is refused at render time; `lead-mockup` `live-prototype` mode MUST instruct `playbook.render(name: "delegate-implementer:design[:<size>]")` followed by `agent.spawn`.
- **Review watermark on `develop`:** Check `ws/review.marker` before merging any finished branch into `develop` (was over 5,000-line threshold at handoff time).

---


## Appendix A: Whiteboard Items `(01)`–`(27)` (Verbatim)

```text
topic playbook-audit "플레이북 전반 감사 및 개편" [open] items: open 1, answered 25, withdrawn 1; changed: 2026-12-08T11:59:02.2990924Z
  state: discussing; entry: e207
current e219 2026-12-08T11:59:02.2990924Z: 🔍 [Wave 2 참고 메모 수신] `논의` 리드로부터 오너 지시 실측 공유 수신 — 컴팩션 후 `lead-ticket` 미로드 이탈·`Maximum delegation`의 티켓 저작 오적용 사례 및 `lead-delegate`/`lead-run`/`lead-ticket` 합계 29 KiB(569줄) 실측치. Wave 2(`lead-*` 및 `workflow_manual` 개편) 설계 입력으로 세션 아젠다에 반영해 두었습니다. ((27) 대기 중)
  (01) [answered] [policy] 이번 플레이북 감사 및 개편의 적용 범위를 어디까지 잡을까요?
    answer: a: `agents-plugin-wsflow/rsrc/` 전체(67개) + `conventions/` + `internal/mcp`·`wsagent`의 동적 프롬프트 조립 문구까지 일괄 감사 - 일단 lead-*는 이미 한 바퀴 돌았던 것들이라, 우선순위 최 후반으로 밀어냅시다.
  (02) [answered] [policy] '떠먹여주기' 제거와 실제 워크플로 정책 변경의 경계를 어떻게 다룰까요?
    answer: a: 2트랙 분리 — ① 순수 떠먹여주기·스키마 중복·보일러플레이트는 즉시 개편안으로 묶고, ② 동작/정책이 바뀌는 항목(파일 수 위임 기준, `ready/` 전체 큐 읽기, 구버전 폴백 등)은 별도 정책 결정 항목으로 분리
  (03) [answered] [policy] 감사 이후 실행(개편·머지) 리듬을 어떻게 가져갈까요?
    answer: a: 전수 정밀 감사(실제 렌더 출력 실측 + 파일별 컷/유지 분류표) → 오너 합의 → 논리 단위별 워크트리 브랜치 구현·검증 후 `메인`에 순차 머지 요청
  (04) [answered] [policy] `worker-stop-protocol.md`(207줄)와 `mockup-writer`의 불필요 포함 및 커밋·완료 충돌을 어떻게 정리할까요?
    answer: a: `mockup-writer`를 `delegate-report`로 전환하고(`lead-mockup` 보고 포맷 정합 포함), `worker-stop-protocol`은 티켓 워커 전용으로 유지 — 새 프래그먼트 없이 `mockup-writer` 조립 크기 319→~110줄(-65%) 감축
  (05) [answered] [policy] 파일 개수 기반 강제 위임 임계값("1~2개 / 3+ 파일 초과 시 서브에이전트 위임")을 어디까지 폐지할까요?
    answer: a: 워커·구현·코드리뷰 전체에서 파일 개수 임계값을 제거하고, "영향 받는 호출자·계약 확인" 의무만 유지한 채 직접 읽기 vs 위임은 모델 판단에 위임 (`code-reviewer` 포함)
  (06) [answered] [policy] 구현·라이트 리뷰의 테스트/검증 의식(`Tests first`, 테스트 diff 필수, 추상 happy path 질문)을 증거 기반 기준으로 정비할까요?
    answer: a: 증거 기반 검증으로 통일 — `impl-playbook`의 `Tests first`·롤백 강제·전체 스위트 기본값 제거(영향 범위 검증 우선), 기존 테스트로 커버되면 테스트 diff 미필수, `code-review-lite` 커버리지 기준을 `code-review-test`의 "구체적 변경 동작/회귀 미검증"으로 정렬
  (07) [answered] [policy] 재리뷰(Round 2) 스코프 충돌(`worker-stop-protocol`·`session_state.go` vs `code-reviewer.md`)을 어느 쪽으로 통일할까요?
    answer: a: 수정으로 도입된 회귀·Critical 결함은 Round 2에서도 차단 허용하되, 기존 코드에 대한 무관한 신규 지적은 금지로 양쪽 통일
  (08) [answered] [policy] Sage 디자인 리뷰어(`ticket-reviewer-design:47–55`)의 `ready/` 전체 큐 본문 강제 읽기와 `ticket-handler`의 최종 `confirm` 스톱을 완화할까요?
    answer: b: 디자인 리뷰어의 `ready/` 선별 읽기만 도입하고, `ticket-handler`의 최종 `confirm` 스톱은 유지
  (09) [answered] [policy] 내부 호출처가 없는 고아 프래그먼트(`executor-wrapup.md`, `subagent-rules.md`)와 구 `ai-docs/_index.md` 폴백을 어떻게 처리할까요?
    answer: a: 이번 개편에서는 압축만 수행하고 호환성 유지 (외부 `infra.read`·미마이그레이션 하위 프로젝트 영향 차단)
  (10) [answered] [policy] 위 정책이 확정되면 Wave 1(비-`lead-*` + Go 동적 조립) 구현을 어떤 순서로 착수할까요?
    answer: a: 파일럿 우선 — 가장 ROI가 큰 **Branch 1(워커·실행 코어 + `mockup-writer` + Go 런타임 중복)** 1개만 먼저 풀드 워크트리 구현·`w5090` 검증·`메인` 머지해 골든/계약 테스트 정비 패턴을 확립한 뒤 Branch 2~4 전개
  (11) [answered] [policy] 플레이북 프롬프트 본문 편집을 어떤 주체·검수 흐름으로 진행할까요? (현재 Branch 1 처리 포함)
    answer: a: 현재 Branch 1 커밋은 **초안(draft)**으로만 받아두고 머지 전에 변경된 플레이북 본문의 실제 Before/After diff를 화이트보드에 올려 오너 직접 검수·확정 (Branch 2부터는 구조/Go 작업과 프롬프트 문구 작성을 분리)
  (12) [withdrawn] [policy] Branch 1 초안(`ced2f3f1`)의 프롬프트 문구를 어떻게 다듬고 진행할까요?
  (13) [answered] [policy] [worker-stop-protocol L10–14] 부모 브랜치 머지 커맨드(`git -c merge.directoryRenames=false merge --no-ff --no-commit`)를 프로토콜에 상시 둘까요?
    answer: a: 삭제 — 충돌 복구 지시 시 리드(`lead-workflow-manual`/브리프)가 전달하도록 분리
  (14) [answered] [policy] [worker-stop-protocol L42–62] 21줄 `Pre-edit contract audit` 블록(호출처 확인 + `explore:small` 폴백 + 테스트 하네스 수리)을 어떻게 정리할까요?
    answer: a: 호스티드 스폰 레시피·파일 개수 기준 전부 삭제, "공유 계약 변경 전 호출처/비호출 리더 확인" 2줄만 유지 + 테스트 하네스 수리 규칙은 `impl-playbook.md`로 이동
  (15) [answered] [policy] [worker-stop-protocol L139–207] `Stop List` + `Report` 16개 필드와 미사용 필드 `none`/`n/a` 강제 규칙을 어떻게 슬림화할까요?
    answer: a: `Stop List`와 유효 `(status, next)` 쌍을 단일 표 1개로 통합하고, 해당 없는 스톱 전용 필드는 `none`/`n/a` 대신 생략 허용 (`omitted:`만 상시 포함)
  (16) [answered] [policy] [worker-stop-protocol L63–66] 시각적 레퍼런스 비교 규칙(`compared <capture> vs <reference>`)을 여기에 둘까요?
    answer: a: 핵심 2–3줄로 압축해 `worker-stop-protocol.md`에 유지 (시각 레퍼런스가 링크된 티켓에만 적용)
  (17) [answered] [policy] [session_state.go] 워커 동적 todo의 레거시 `merge` 항목("Do not merge from the worker...")을 제거할까요?
    answer: a: 제거 — `final-action-gate`에서 리드 인계(`merge_confirm` 보고, 머지 금지)를 단일 안내 (todo 6개 → 5개; `implement_todos_test.go` 갱신)
  (18) [answered] [policy] [implement_resolver.go] `route.resolve_implement` 텍스트 응답(`renderImplementRaw`)의 중복 블록(`Agenda:` 10줄 반복, `Conditions:` 팩트 덤프)을 어디까지 슬림화할까요?
    answer: a: 하단 `Agenda:` 중복 10줄 + `Conditions:` 팩트 덤프 모두 제거하고 핵심 Verdict·`Warnings:`·예외 `Next:`만 출력 (`format: json`은 기존 필드 전부 유지 → T0)
  (19) [answered] [policy] [구조 방향] `impl-playbook` 로딩과 `route.resolve_implement` / todo 구조를 어떻게 가져갈까요?
    answer: a: 안 A: `impl-playbook`을 티켓 워커 시스템 프롬프트(`includes:`)로 승격해 압축 100% 생존 + `route.resolve_implement`는 유지하되 판정·todo를 초슬림화 (T0, 이번 개편에 포함)
  (20) [answered] [check] [파일 2: impl-playbook.md] 위 28줄 개편 초안(74→28줄, `§Mechanical-Edit` 전면 삭제, 하네스 수리·역패치 금지·계약 모호성 복원 + 경고 발생 시 총 경고 개수 상시 보고 반영)을 이대로 확정할까요?
    answer: ok
  (21) [answered] [check] [파일 3: ticket-worker.md & ticket-worker-elevated.md] 위 두 개편 초안(41→33줄, 72→54줄 · `impl-playbook` 정적 포함)을 이대로 확정할까요?
    answer: ok
  (22) [answered] [check] [파일 4: delegate-implementer.md & delegate-report.md] 위 개편 초안(102→64줄 · delegate-report 22줄 원문 유지)을 이대로 확정할까요?
    answer: ok
  (23) [answered] [policy] [파일 5 사전 결정: implementer.md] 프로덕션에서 호출되지 않는 구버전 `implementer.md` (88줄)를 어떻게 처리할까요?
    answer: a: 퇴역(삭제) 검토로 전환 — 간접 라우팅·호환성 등급(T0~T3)·Tier Routing UI 영향을 먼저 조사해 안전하면 삭제 (불필요한 문구 다듬기 생략)
  (24) [answered] [policy] [파일 5: implementer.md] 미호출 `implementer.md`(88줄)를 어떻게 처리할까요?
    answer: a: **얇은 deprecation 포인터(88→20줄)로 교체**(T0) — 프론트매터·`variables:` 5개 유지, 본문은 `delegate-implementer` 로드 안내만 남기고 Go 테스트 3종 정리 + 0.56 완전 삭제 후속 티켓
  (25) [answered] [policy] [파일 6: explore.md] 이미 45줄로 슬림하고 런타임 중복이 0건인 `explore.md`를 어떻게 할까요?
    answer: b: **안 B (38줄 소폭 정비)** — `Start with the named file...` 1문장 제거 + `## Answer`/`## Evidence`만 필수화하고 나머지 3개 헤더는 내용 있을 때만 출력해 매 `explore` 응답의 빈 섹션 보일러플레이트 제거 (골든 3개·테스트 1곳 갱신)
  (26) [answered] [policy] [파일 7: mockup-writer + lead-mockup] `mockup-writer`(80줄 + `delegate-report` 22줄) 확정과 함께 `lead-mockup.md` 방향을 선택해 주세요
    answer: a: **3모드 범용안(90줄)** 채택 — `mockup-writer`는 HTML 목업(`visual`/`interactive-mock`) 전용으로 유지하고, `lead-mockup`에 `live-prototype` 모드(`playbook.render("delegate-implementer:design[:<size>]")` + `AGENTS.md` 라이브 UI 훅) 추가 및 `SKILL.md` description 1줄 보강
  (27) [open] [check] [파일 8: executor-wrapup + subagent-rules] T0 압축 초안(`executor-wrapup` 24줄, `subagent-rules` 29줄)을 이대로 확정할까요?
    rationale: 전문 초안과 변경 판정은 플레이북 전반 감사 및 개편 · file-08-orphan-helpers 참고 (두 파일 모두 현재 프로덕션 호출 0건·본문 핀 0건).

```


## Appendix B: Wave 1 Full 51-File Audit (`p2`)

panel p2 entry e32 topic "playbook-audit" 2026-12-08T07:07:51.5420409Z

<ws:view>
  <v:article eyebrow="Exhaustive Wave 1 Audit Report" title="비-lead-* 51개 파일 + Go 동적 조립 전수 정밀 감사" subtitle="develop @ 2e0fd3301 · Track 1(의미 보존) / Track 2(정책 결정) 분리">
    <v:beat num="01" title="가장 큰 구조적 발견 — 실제 모순과 3중 런타임 중복">
      <v:lead>단순 문장 군더더기를 넘어, <strong>실제 조립 충돌 3건</strong>과 <strong>실행 중 동일 절차의 3중 주입</strong>, 그리고 <strong>절대 지우면 안 되는 실행 스키마 4종</strong>을 확인했습니다.</v:lead>
      <v:compare cols="1:1">
        <v:card title="즉시 해소 가치 높은 구조 문제" badge="High Impact" badge-tone="red" tone="red">
          - **`mockup-writer` × `worker-stop-protocol` 충돌**: `mockup-writer`(112줄)가 티켓 전용 프로토콜(207줄)을 통째로 include해 **319줄(18.3 KB)**로 전체 최대치. 게다가 `mockup-writer:105`(커밋 금지) vs `worker-stop-protocol:75`(체크포인트 커밋), `ticket: n/a` vs `:194`(티켓 Result 완료 조건)가 정면 충돌.
          - **티켓 워커 3중 절차 중복**: `worker-stop-protocol:100–130`(시스템 프롬프트) → `session_state.go:518–547`(런타임 라우트 todo) → `impl-playbook.md`(`infra.read`)가 리뷰 라운드·아티팩트·검증·재발 중단을 3회 반복 주입.
          - **재리뷰 Round 2 모순**: `worker-stop-protocol:124–130`·`session_state.go:518`은 *"Round 2는 새 지적 금지"*인데, `code-reviewer.md:83`은 *"수정으로 도입된 회귀 검사"*를 요구.
          - **세부 계약 불일치**: `review-handler:63`은 리뷰어의 `omitted:`를 기대하지만 `code-reviewer.md:99–116` 템플릿에 해당 필드가 없음. `server_tickets.go:277`은 Route Facts 검사를 completeness 리뷰어 소관이라 부르지만 `ticket-reviewer-completeness` 본문엔 미기재.
        </v:card>
        <v:card title="절대 삭감 금지 — 숨은 실행 계약" badge="Do Not Cut" badge-tone="green" tone="green">
          - **실행 JSON 스키마 펜스**: `worker-supervisor-alert:46–58`, `worker-supervisor-triage:43–55`, `compaction-summary:41–58`의 JSON 펜스는 `supervisor_alert.go:67–84`가 파싱해 `Stage.Schema`로 쓰는 **실행 설정**.
          - **거부 도움말 런타임 추출**: `whiteboard.md`·`tracker.md`의 `## Query` 섹션은 `whiteboard_tools.go:475`·`tracker_query.go:215`가 에러 도움말로 직접 추출 → 도구 스키마로 이관 전 삭제 금지.
          - **오너 원문 승인 보존**: `code-review-performance.md`(62줄)는 `9073e1378` 원문 승인분 → 본문 0줄 수정(`code-reviewer.md` 압축으로만 조립 크기 감소).
          - **AST 계약 검증**: `ws-companion-anim-clip.md`의 헤딩·테이블·첫 레시피는 `ws_companion_anim_clip_convention_test.go`가 런타임 AST와 기계 대조.
        </v:card>
      </v:compare>
    </v:beat>

    <v:beat num="02" title="파티션별 실측 및 Track 1 / Track 2 절감 요약">
      <v:lead>소스 라인 기준 Track 1에서 <strong>-883줄(-20.2%)</strong>, Track 2 포함 시 <strong>-1,437줄(-32.8%)</strong>이며, 공유 프래그먼트(<code>worker-stop-protocol</code> ×3, <code>code-reviewer</code> ×6)와 런타임 턴 절감을 합치면 체감 ROI는 훨씬 큽니다.</v:lead>

      | 파티션 | 파일 수 | 현재 (줄) | Track 1 후 | Track 1+2 후 | 핵심 컷 / 정책 쟁점 |
      |---|---:|---:|---:|---:|---|
      | **1. 워커·실행 코어** | 12 | 859 | ~661 (-198) | ~527 (-332) | `worker-stop-protocol`·`impl-playbook`·`delegate-implementer` 튜토리얼/3중 중복 제거, 파일 수 위임 임계값, 고아 2종(`executor-wrapup`·`subagent-rules`) |
      | **2. 코드리뷰·감사** | 11 | 801 | ~631 (-170) | ~557 (-244) | `code-reviewer` ×6 배수 압축, `fresh-reader-audit` 41줄 컷, `code-review-lite` 복사 체크리스트·Fit 중복 제거 (`performance` 본문 0줄 수정) |
      | **3. 티켓·Sage 파이프라인** | 10 | 1,237 | ~921 (-316) | ~716 (-521) | 리뷰어 교리/예시 제거(Track 1), **`ready/` 전체 큐 본문 강제 읽기**·`confirm` 라운드·고정 쿼리 완화(Track 2 최대 턴 절감원) |
      | **4. 헬퍼·WB·트래커·규약** | 18 | 1,482 | ~1,283 (-199) | ~1,142 (-340) | `mockup-writer` 조립 **319→~90줄** 탈착, `whiteboard`↔`ws-view` 표현 코칭 중복 제거, 커스텀 XML/애니메이션 계약 보존 |
      | **합계 (비-`lead-*` 전체)** | **51** | **4,379** | **~3,496 (-20.2%)** | **~2,942 (-32.8%)** | Go 동적 조립(`session_state`·`playbook_vars`·`hosted_prompt`·`compaction`) 압축 별도 추가 |

      <v:deep summary="파티션 1: 워커·실행 코어 파일별 분류표 (12개 파일)" badge="859 → 661 → 527L" tone="blue">

| 파일 (`rsrc/`) | 현재 → T1 → T1+2 | Track 1 (의미 보존 컷) | Track 2 (정책 결정) | 보존 핵심 계약 |
|---|---:|---|---|---|
| `worker-stop-protocol.md` | 207 → 130 → 90 | 크리덴셜·읽기 튜토리얼·런타임 todo 중복(`:100–130`)·스키마 서술 압축 | **mockup 분리**, 1~2파일 위임(`:47`), 테스트 diff 필수(`:39`), 2회 실패 중단(`:68`), Round 2(`:124`) | 리드 보고·워크트리·매뉴얼 훅·종료 상태 쌍 |
| `impl-playbook.md` | 74 → 32 → 16 | 진단 분류표(`:24–31`), 정규식 편집표(`:61–64`), 보수 편향 교리(`:68–74`), `_index.md` 마이그레이션 서술 | Tests first·3+케이스(`:15–20`), 전체 스위트 기본값(`:37–42`), 롤백 강제(`:8`), 3+위치 위임(`:57`) | 프로젝트 검증 전략 우선, 입력 불변 시 재사용 |
| `ticket-worker.md` | 41 → 30 → 26 | 키/읽기 순서 중복, 라이프사이클 재진술, 탐색 교리 | `prose-writer` 무조건 위임 비례화(`:38–41`) | 최선행 미완료 phase 단일 소유, prose 경계 |
| `ticket-worker-elevated.md` | 72 → 50 → 39 | 계획 알고리즘 튜토리얼(`:36–41`), 반환 필드 열거(`:51–63`) | 직접 수정 엄격 제한(`:42–48`), 직렬 leaf 강제(`:49–50`), 멀티파일 위임 기본(`:57`) | 전 미완료 phase 지휘, UI/기본 라우트 그룹 |
| `implementer.md` | 88 → 57 → 48 | 검색/정규식 튜토리얼(`:50–54`), 커밋/티켓 우선 교리 중복(`:80–88`) | 미기재 문서 읽기 시 호출자 중단(`:40,49`), 호출자 감사 임계값(`:51`) | 플랜·결과 바인딩, `Won't-fix` 금지, finding 처리 |
| `delegate-implementer.md` | 102 → 65 → 50 | 진단/호출자 튜토리얼(`:33–41,50–54`), 런치 폴백 압축, diff 서술 | 플랜 파일 첫 커밋 포함(`:21–26`), 1~2파일 위임(`:54–67`), 전체 매뉴얼 탐색(`:45`) | 불변 플랜, 워크트리, 조건부 리뷰, 비-Git 예외 |
| `executor-wrapup.md` | 49 → 31 → 18 (또는 0) | 셸 명령 튜토리얼(`:20–25`), 보수 교리(`:44–49`) | **고아 프래그먼트 퇴역 여부**, `_index.md` 분기, `ai-docs/` 전체 스윕 커밋(`:24`) | Result/Edition 델타, 호출자 해시 사용 |
| `subagent-rules.md` | 46 → 29 → 18 (또는 0) | 검색 튜토리얼(`:9–12`), `agent.spawn` 필드 재진술(`:14–24`) | **고아 프래그먼트 퇴역 여부**, 제네릭 브랜치 소유 규칙 | 브랜치/워크트리 경계, 부모 머지 예외 |
| `delegate-report.md` | 22 → 22 → 18 | 의미 보존 컷 없음 (면제된 보고 계약) | 범위 확장·2회 실패·미결정 사항의 일괄 중단 완화(`:20–22`) | 종료 보고 형식·`omitted:`·재개 정보 |
| `worker-supervisor-alert.md` | 58 → 40 → 36 | 스냅샷 필드 재열거(`:12–17`), 중복 설명 압축 | 확정 보수성(`:19,34`), ~1000자 예산(`:42`) | 4대 신호·예외·**실행 JSON 스키마(`:46–58`)** |
| `worker-supervisor-triage.md` | 55 → 37 → 34 | 스냅샷 재열거(`:12–17`), 텔레메트리 중복 압축 | 트리아지 민감도, ~400자 예산(`:41`) | WATCH 의미·개입 금지·**실행 JSON 스키마(`:43–55`)** |
| `explore.md` | 45 → 38 → 34 | 읽기 전용 중복(`:17–20`), 일반 검색 코칭(`:27–29`), 헤딩 설명 | 혼합 요청 시 읽기 부분만 수행 허용 여부(`:17–18`) | 읽기 전용 경계, 단일 턴, 출처 인용·헤딩 순서 |

      </v:deep>

      <v:deep summary="파티션 2: 코드리뷰·감사계층 파일별 분류표 (11개 파일)" badge="801 → 631 → 557L" tone="blue">

| 파일 (`rsrc/`) | 현재 → T1 → T1+2 | Track 1 (의미 보존 컷) | Track 2 (정책 결정) | 보존 핵심 계약 |
|---|---:|---|---|---|
| `code-reviewer.md` (×6 공유) | 122 → 90 → 70 | 역할/읽기전용 중복, 공유 체크아웃 서사 압축, 폴백 중복, 말미 교리(`:118–122`) 삭제 | **3+파일 위임(`:45–56`, `9073e1378` 승인 이력)**, 미설명 삭제=지적(`:62`), 체인 테스트 강제(`:66`), 클린 시 별도 아티팩트 필수(`:92`) | 독립 판단, 심각도·인과 증거, 동일 키 아티팩트, **`omitted:` 필드 정합 추가** |
| `code-review-correctness.md` | 40 → 25 → 24 | 서두 보일러플레이트, 기초 버그 튜토리얼(`:28–32` off-by-one 등) 삭제, 형제 경계 1줄화 | 미검증 동작 지적을 Test에 전담시킬지(`:33`) | 로직/에러/보안/계약 스코프 및 3개 형제 경계 |
| `code-review-fit.md` | 38 → 24 → 23 | 서두 보일러플레이트, 일반 패턴 예시 압축, 형제 경계 1줄화 | 미설명 신규 패턴의 지적 기준(`:28–31`), 기본 medium vs 핸들러 large(`:6`) | 선언된 컨벤션·아키텍처 권위, 테스트 스타일 소유 |
| `code-review-lite.md` | 54 → 28 → 25 | Correctness/Test 복사 튜토리얼(`:31–47`) 제거, 내부 Fit 제외 이중 기재(`:53–54`) 삭제 | 테스트 diff 미변경=실패(`:36`), 추상 happy path 질문(`:44–45`) → Test 기준으로 정렬 | Correctness+Test 합산, 의도적 Fit 제외, Perf 분리 |
| `code-review-performance.md` | **62 → 62 → 62** | **0줄 (오너 원문 승인 `9073e1378` 보호)** | 공유 `code-reviewer.md` 측에서 Gate 3 적용 경계만 명확화 | 승인된 본문 전체 보존 |
| `code-review-test.md` | 46 → 28 → 26 | 서두 보일러플레이트, 기본 assertion/mock 설명(`:28–34`) 압축, 형제 경계 1줄화 | 가변 상태 공유 일괄 금지(`:38–39`) → 누수/순서 의존으로 완화 여부 | 변경 동작/후보 회귀 미검증 기준(`:35–37`) |
| `reviewer.md` | 18 → 16 → 16 | 패키징 서술 1줄화 | 없음 | 비분할 전체 스코프 래퍼 |
| `review-handler.md` | 134 → 121 → 97 | 키 중복(`:23`), 런치 보일러플레이트(`:31–42`), 임계값 중복(`:82–86`) | 티어 다운그레이드 절대 금지(`:44–49`), 비런타임 Perf 스킵(`:50`), prefix 재리뷰 자동 실행(`:105–117`) | 등급·스탬프 분리, 아티팩트 소유, 부트스트랩 베이스 함정 |
| `review-config.md` | 73 → 66 → 48 | 선호 질문 열거(`:10–14`), Landing Lens 장문 주석 압축 | 최초 설정 질문 강제(`:7–14`), 미구현 `20 files/500 lines` Deep Review 임계값(`:58`), 구 스탈니스 모드 문서 | 설정 파일 경로·템플릿·체크포인트 우선순위 |
| `fresh-read-doc-auditor.md` | 25 → 23 → 23 | 중복 헤더·방어적 근거 문장 1줄화 | 없음 | 지정 파일 한정, 과잉 부정/방어 문구 감사 |
| `fresh-reader-audit.md` | 89 → 48 → 43 | 페르소나 반복(`:15–29`), 방어 문구(`:33–34`), 일반 문서결함 정의(`:36–56`) 압축 | TODO 일괄 면제(`:61`), `AuditScope` 우선순위, `omitted:` 필드 추가 | 증거 격리, 심각도·인용·요약 출력 형식 |

      </v:deep>

      <v:deep summary="파티션 3: 티켓 파이프라인·Sage·규약 파일별 분류표 (10개 파일)" badge="1,237 → 921 → 716L" tone="blue">

| 파일 | 현재 → T1 → T1+2 | Track 1 (의미 보존 컷) | Track 2 (정책 결정) | 보존 핵심 계약 |
|---|---:|---|---|---|
| `ticket-reviewer-design.md` | 241 → 160 → 110 | 읽기전용 중복, 1문장 스케치·일반 탐색 예시(`:71–86`), 일반 일관성 체크(`:119–124`), 말미 교리(`:234–241`) | **`ready/` 전체 큐 본문 읽기(`:47–55`)**, 호스트 익스플로러 강제(`:34,62`), 모든 후보 이력 조회(`:56`), 전 배치 일괄 실패(`:202`) | 읽기전용, Relations 기착지 가정, 심각도·resolution·델타 경계 |
| `ticket-reviewer-completeness.md` | 99 → 65 → 55 | 중복 금지·절차 재진술(`:22,31–36,51–53`), 검증 중복, 말미 교리(`:94–99`) | 링크 문서 읽기 금지(`:23`), `blocked-by:` 명시화(`:40`), 전 phase 체크 필수(`:49`), `omitted:` 추가 | 독립 독자 명확성, 정확한 출력·판정 매핑 (+Route Facts 소관 정합) |
| `ticket-handler.md` | 230 → 160 → 110 | 규약 요약 중복(`:37`), 일반 리팩터 조언(`:55`), 병렬 스폰 조언(`:104`), 게이트/배치 재진술(`:152–166,189–204`) | 다이제스트 ack 의식(`:27–36`), **`confirm` 최종 확인 스톱(`:172–181`)**, 수정 건수 수렴 중단(`:128`), revise 무조건 design 강제(`:167`) | 오퍼레이션 경계, 오버라이드 마커(`:48,90`), Edition, 스탬프-이동-커밋 순서 |
| `ticket-fact-populator.md` | 192 → 145 → 110 | 체크 가능 주장 열거(`:25`), 중복 예시(`:50–53,94–102`), 방어 설교(`:67–76`), 편집 경계 중복 | 전수 검증 범위(`:25`), 고정 6회 쿼리/200자 인용(`:124–134`), 미매칭 구 컨벤션 유지(`:38`), unknown→최소 리뷰(`:73`) | 단일 파일 편집, Route Facts 셀 문법, Prior Decisions, Relations 보고 |
| `ticket-selector.md` | 68 → 58 → 45 | 출력 재진술, 응답 필드 서사(`:33–36`), 권고 설명 압축 | 빈 큐 시 `todo` 5건 확장(`:43–50`), `assigned_to_me` 배제 vs 선호(`:28`) | 구현 브랜치 소유, 라이브 블로커 판정, 터미널 구분 |
| `ticket-batch-selector.md` | 60 → 53 → 45 | 의존 방향 장문 설명(`:33`), 사이클 무시 보장 문구(`:39–42`), 출력 설명 압축 | 단일 셀렉터와의 드리프트 정합(구 `## Blocked` 해석·`assigned_to_me`·사이클 처리) | 리드 용량 소유, 리스/디스패치 차단, 출력 문법 |
| `ticket-classifier.md` | 52 → 40 → 35 | 입력/루브릭 중복(`:32–38`), "2–4줄" 고정 줄수(`:49`) | 이력 조회 무조건 필수(`:25–28`), 전 잔여 사이클 vs 현재 슬라이스 | 미완료 phase 경계, Route Facts=힌트, tier/scale 독립성 |
| `risk-rubric.md` | 34 → 30 → 26 | 중복 수식어, 일반 버그 예시, classifier와 중복된 보고 지시(`:34`) | 비런타임 문서=low 고정(`:10`), `2+ remaining phases` 기준(`:29`) | 4축 정의·임계표·scale/tier 독립성 |
| `conventions/ticket-conventions.md` | 127 → 95 → 80 | 이슈 유형 튜토리얼(`:13–18`), 도구 시그니처(`:28`), 템플릿 중복 원장(`:72–89`), 일반 분할 튜토리얼(`:99`) | "1–2파일" 단축 기준(`:27`), 심의→별도 research 강제(`:63`), 개념 변경 시 폐기 강제(`:112`) | 불변 스템, 상태 디렉터리, `blocked-by:`, Result/Edition 동결 |
| `wsdoc/tickets_template.go` | 134 → 115 → 100 | 낡은 주석(`:5`), 플레이스홀더 장문(`:33`), 선택 섹션 설명 | 미완료 스켈레톤에서 `### Result`/`Edition` 예시 분리(`:35–41`), `blocked-by:` 예시 추가(`:11`), Phase 분할 기준 정합(`:44`) | 프론트매터·헤딩·원장·에픽 스켈레톤 및 Go 디스패치 |

      </v:deep>

      <v:deep summary="파티션 4: 헬퍼·화이트보드·트래커·Ship·규약 파일별 분류표 (18개 파일)" badge="1,482 → 1,283 → 1,142L" tone="blue">

| 파일 | 현재 → T1 → T1+2 | Track 1 (의미 보존 컷) | Track 2 (정책 결정) | 보존 핵심 계약 |
|---|---:|---|---|---|
| `mockup-writer.md` (+include 207L) | 112 → 90 → 65 *(조립 319→~90)* | 프런트엔드 아키텍처 튜토리얼(`:29–37`), 탭 UI 지시(`:62–64`), `node --check` 예시(`:101`), 보고 중복 | **`worker-stop-protocol` 탈착/대체**, 소스 탐색 강제 위임(`:49–56`), 리드 커밋 소유(`:105`) | 스타일 훅, 스냅샷 번들/허용목록/보안/TTL, 경로 핸드오프 |
| `ops-runner.md` | 34 → 27 → 25 | 작업 예시·중복 보고 문구(`:14–20,30–34`) | 플레이크 1회 재실행 외 복구 허용 여부(`:30–32`) | 명령 산출물 vs 손편집, 커밋/파괴 작업 명시 승인 |
| `prose-writer.md` | 19 → 18 → 18 | 일반 글쓰기 조언("Cut hype")·재독 횟수·보고 문구 중복 | 커밋 승인 시 브랜치 명시 이중 요구(`:18`) | 식별자 원문 보존, `omitted:`, 산문 전용 경계 |
| `reference-discovery.md` | 61 → 44 → 34 | 스코프·쇼트리스트·교리 중복, `tickets.query` 호출 분해 | 소스코드 금지(`:21`), `_index.md` 레거시(`:28`), 모호 시 포함 편향(`:58`) | 참조 표면, 관련도 라벨, 미완료 phase 추출 |
| `web-research.md` | 24 → 20 → 19 | 일반 리서치 코칭(`:16–19`), 갭 중복 | 웹 전용 단일 턴 경계 유지 여부(`:12–14`) | 도구 경계, Answer/Evidence/Gaps 인용 계약 |
| `compaction-summary.md` | 58 → 53 → 50 | refreshable 중복·`{}` 예시 압축 | sticky/refreshable 수명, 2048B vs `maxLength` 단위 정합 | 증분 병합, 신뢰 경계, **실행 JSON 스키마(`:41–58`)** |
| `whiteboard.md` | 294 → 245 → 195 | `ws-view` 태그 중복(`:22–24,30`), 장문 예시(`:103–125`), `wb:relate`/wref 반복, UI 안내(`:292`) | 매 턴 1회 업데이트·선조회(`:71`), 후속항목 강제(`:41`), **`## Query` 스키마 이관 후 삭제** | 커스텀 XML 문법, 스냅샷·번들 보안, `<ws:wref>`, held, 신뢰 경계 |
| `tracker.md` | 168 → 148 → 115 | 외곽 시그니처(`:17–30`), 일반 필터·거부 재시도 문구(`:71,158`) | 자동 기록 범위(`:40`), 종료 전 명시 sync 강제(`:164`), **`## Query` 이관** | 커스텀 XML·`$N`·검색 문법, 권한·위키 베이스·병합 |
| `tracker-admin.md` | 57 → 52 → 49 | 대시보드 내비 안내(`:32–34`), 프로필 설명 압축 | 저장 프로필 선택 강제(`:47–48`) | 비롤백 명령, 로컬 전용 손실·미푸시 거부·확인 토큰 |
| `tracker-assign.md` | 107 → 95 → 95 | 중복 예시(`:28–33`), assign/open 코칭(`:85`), 출력 읽기 레시피(`:90`) | 없음 (전부 제품 계약) | 서브트리·수락·핸드오프·종료·승자 결정 규칙 |
| `tracker-hooks.md` | 52 → 51 → 51 | 동기 예시 1구절(`:7–8`) | 30초/직렬/재시도 없음(런타임 연동 정책) | 저장 경로, argv/no-shell, 리로드·fail-closed·JSON 계약 |
| `ship-config.md` | 49 → 46 → 40 | 버전 전략·태그 예시 압축 | 전체 질문 일괄 확인 vs 저장소 추론 후 미확정만 질문(`:9–16`) | public/private 분리, 결정적 버전·컷/머지백 템플릿 |
| `ship-handler.md` | 45 → 40 → 37 | 실행 서술·중복 보고 문구 압축 | 설정 순서 vs 태그-선행 순서 충돌(`:25,38–39`), 거부 기반 승격(`:40`) | 고정 게이트 SHA, 조상 검증, 푸시/퍼블리시 금지 |
| `sample-conventions` / `sample-playbook*` (3종) | 38 → 32 → 32 | 설명 문구 1줄화 (배포 `manifest.json` 포함 확인 — 테스트 전용 단정 불가) | 패키징 제외 여부는 별도 결정 | 로더/변형/변수 치환 픽스처 마커 |
| `conventions/ws-view.md` | 69 → 49 → 47 | 일반 레이아웃 조언(`:21`), 단어수 코칭(`:22`), 두 번째 전체 예시(`:47–61`), 중복 렌더링 설명(`:69`) | 수직 기본/표현 권고 유지 vs 문법 전용화(`:3,63`) | 컬럼0·`<wb:raw>`·샌드박스·플래그·수식·상태식 문법 |
| `conventions/ws-companion-anim-clip.md` | 295 → 273 → 270 | 일반 도구 호출 순서(`:15–27`), 중복 오프셋·추가 레시피(`:289–295`) | v1 폴백·클로저 한도(호환성/코드 연동) | **AST 테스트 연동** 테이블·오피코드·본·좌표·VRM 변환 |

      </v:deep>
    </v:beat>

    <v:beat num="03" title="Go 동적 조립·런타임 중복 매트릭스 및 계약 테스트 결합">
      <v:lead>소스 마크다운의 조건부 블록(hosted/native, full/wsflow, profile/builtin)은 상호 배타적이라 동시 중복이 아니지만, <strong>실제 같은 워커에 겹쳐 들어가는 런타임 중복</strong>이 4곳 확인되었습니다.</v:lead>
      - **확인된 실제 동시 중복 (Track 1 고효율 타깃)**:
        1. **세션 키·워크트리 안내**: 플레이북 크리덴셜 블록 + `runner_instructions.go` 키/워크트리 문단.
        2. **호스트 스폰·연속성 안내**: `ExploreAgent`/`SpawnIdiom` 치환 + `playbook_vars.go:322` Continuity tip(350B) + `builtin.go` 워커 인스트럭션 + `hosted_prompt.go` 스티어링.
        3. **구현·리뷰 라이프사이클 3중 중복**: `worker-stop-protocol.md` + `session_state.go:479–547` 라우트 todo + `impl-playbook.md`.
        4. **컴팩션·매뉴얼 안내**: `compaction.go:1526` 리마인더, `manuals_announcement.go` 안내 문단, `server_tickets.go:259` 게이트 안내 문구 압축 여지.
      - **계약 테스트 결합 주의**: `playbook_golden_test.go`, `playbook_audit_rules_test.go`, `playbook_render_surface_test.go`, `test_skill_dispatch_contracts.py`(줄바꿈 포함 문장 핀), `ws_view_convention_test.go`, `whiteboard_playbook_test.go`가 문구를 직접 핀하고 있어 Track 1 구현 시 **계약 의도를 유지하면서 취약한 문장 핀을 구조/불변식 검증으로 동반 정비**해야 합니다.
      - **`todo/261117-refactor-playbook-compression.md` 처분**: 원래 7개 다이어트 커밋이 모두 `develop` 조상에 머지 완료됨 → 별도 중복 작업 없이 회고 Result로 깔끔히 `.done/` 마감하고, 이번 비-`lead-*` + Go 조립 개편은 독립 작업으로 추적하는 것이 깔끔합니다.
    </v:beat>
  </v:article>
</ws:view>



## Appendix C: Finalized Branch 1 Drafts (`p6`–`p18`, Verbatim Whiteboard Panels)


### File 01: worker-stop-protocol.md (p6)

panel p6 entry e110 topic "playbook-audit" 2026-12-08T08:31:31.1168318Z

<ws:view>
  <v:article eyebrow="File 01 · Line-by-Line Audit" title="worker-stop-protocol.md 정밀 해부" subtitle="agents-plugin-wsflow/rsrc/worker-stop-protocol.md · 현행 207줄 · 적용 대상: ticket-worker, ticket-worker-elevated (mockup-writer는 (04)=a로 분리 확정)">
    <v:beat num="01" title="한눈에 보는 다이어트 구조">
      <v:lead>207줄 중 절반 이상이 <v:em tone="amber">Go 동적 todo·impl-playbook·문서 내부 3중 중복</v:em>과 과잉 튜토리얼(21줄짜리 pre-edit 레시피, 32줄짜리 리뷰 매핑 표)입니다. 실제 하드 불변식과 리드↔워커 상태 머신 계약만 남기면 **207줄 → ~92–102줄(-51%~55%)**로 자연스럽게 정리됩니다.</v:lead>
      <v:grid cols="4">
        <v:metric label="현행 분량" value="207줄" unit="/ 12.1 KB" delta="6개 섹션" tone="muted"/>
        <v:metric label="개편 목표" value="~95–102줄" unit="자연 영문" delta="-51% ~ -55%" tone="green"/>
        <v:metric label="확실한 중복·떠먹여주기" value="~95줄" unit="바로 걷어냄" delta="Go todo · impl-playbook 3중 중복" tone="blue"/>
        <v:metric label="오너 판단 쟁점" value="4건" unit="(13)~(16)" delta="섹션별 선택" tone="amber"/>
      </v:grid>
    </v:beat>

    <v:beat num="02" title="섹션 1–2: Identity (L3–14) · Inputs and Pointers (L16–32)">
      | 줄 | 현행 내용 | 판정 | 이유 |
      |---|---|---|---|
      | L5 | `Use the key and key-use instructions in your credential block` | **삭제** | `playbook_render.go`가 이미 매번 최상단에 크리덴셜 블록을 주입 |
      | L6–10 | 호출자는 리드(사람 승인 대기 금지 → `ask-user`), 브랜치 유지(머지는 리드 권한) | **유지** | 워커 핵심 경계 불변식 (`route, implement...` 나열만 Lifecycle과 중복 제거) |
      | L10–14 | 부모 브랜치 머지 시 `git -c merge.directoryRenames=false merge --no-ff --no-commit` 레시피 (5줄) | **쟁점 (13)** | 평상시 티켓 구현에는 안 쓰는 특수 충돌 복구 명령이 매 워커 최상단에 상시 포함 |
      | L18–21 | 티켓 원문 기준 실행 (`## Decisions`/`## Constraints` 규범, 이전 `### Result`는 맥락) | **유지** | 요약본 의존 방지 핵심 규율 |
      | L22–26 | `AGENTS.md` `### Implementation Conventions` 매칭 매뉴얼 사전 읽기 | **유지 (축소)** | 프로젝트별 규칙을 주입하는 유일한 generic hook (마지막 "stop 말고 고쳐라" 당연한 1문장만 삭제) |
      | L27–28 | `Read the tests, code, and git log (## AI Context) for the paths the ticket names.` | **삭제 제안** | 대표적 떠먹여주기 — 유능한 모델이 티켓 구현 시 대상 코드/테스트를 읽는 건 기본 (`git log` 맥락 확인을 살리고 싶으시면 말씀해 주세요) |
      | L29–32 | 델리게이트에게 경로·스텀·범위 전달, 요약만 주지 말 것 + `omitted:` 포함 | **삭제** | `ticket-worker-elevated`에 리프 입력 규격이 이미 있고, `omitted:`은 하단 `## Report`와 중복 |
    </v:beat>

    <v:beat num="03" title="섹션 3: Constraints (L34–84 · 51줄 → ~15줄)">
      | 줄 | 현행 내용 | 판정 | 이유 |
      |---|---|---|---|
      | L36–38 | 독립 리뷰어는 코드를 안 쓴 fresh delegate여야 함 | **유지 (이동)** | 핵심 불변식 → `Lifecycle 3. Review`로 합쳐 1문장 |
      | L39–40 | `A behavior change with no test change is a review finding` | **삭제** | `(06)=a`로 폐지 확정 (`impl-playbook` 증거 기반 검증으로 일원화) |
      | L41 | `Claim "pass" only after reading full output` | **삭제 (중복)** | `impl-playbook.md`에 동일 규칙 존재 (`prep` todo가 `impl-playbook` 읽기를 강제) |
      | L42–62 | **Pre-edit contract audit (21줄 괴물):** 공유 심볼 호출처 확인 + "1~2파일 초과 시 `explore:small`" + 10줄짜리 `ws:hosted-only` 스폰 폴백 + **테스트 하네스 수리 규칙** | **쟁점 (14)** | 파일 개수 기준은 `(05)=a` 폐지, 호스티드 스폰 안내도 `hosted_prompt.go` 런타임 주입과 중복. **공유 심볼 호출처 1줄** 유지 여부와 **하네스 수리 규칙**(`impl-playbook` 이동) 결정 필요 |
      | L63–66 | 시각적 레퍼런스 링크 시 캡처·나란히 비교 (`compared <capture> vs <reference>`) | **쟁점 (16)** | UI 없는 백엔드 티켓에도 매번 4줄 노출 — 2줄 유지 vs 목업/티켓 측으로 이관 |
      | L67–69 | 실패 시 blame 진단, 테스트 역패치 금지, 같은 원인 2회 실패 시 `blocked/retry` | **삭제 (3중 중복)** | `impl-playbook.md` + 하단 `## Stop List`에 동일 규칙 존재 |
      | L70–72 | 구조적 이탈 → `blocked/revise`, 외형적 이탈 → 적응 후 `decisions:` 기록 | **삭제 (3중 중복)** | `impl-playbook.md` + 하단 `## Stop List`("Everything else is yours to decide")와 중복 |
      | L73–74 | `.done/`·`.dropped/` 편집 금지, `### Result` 이후 계획 수정 금지(`#### Edition` 추가) | **유지** | 하드 티켓 불변식 |
      | L75–80 | `## AI Context` 커밋, `push/amend/reset/rebase/force-move` 금지, 완료 시그널 대기(폴링 금지), 종료 시 `HEAD` 복구 금지 | **유지** | 하드 Git/실행 안전 규칙 |
      | L81–84 | raw `git worktree add` 금지, `worktree.acquire`/`release` 사용 | **유지** | 하드 워크트리 안전 규칙 |
    </v:beat>

    <v:beat num="04" title="섹션 4: Lifecycle (L86–137 · 52줄 → ~16줄)">
      | 줄 | 현행 내용 | 판정 | 이유 |
      |---|---|---|---|
      | L88–97 | **1. Route:** `route.resolve_implement` 호출, 리드 `identity_vouch` 재라우팅, `tickets.acquire`(informational, override 금지) | **유지 (소폭 정리)** | Go todo 생성 *이전*에 알아야 하는 필수 툴 호출 계약 (`Missing route facts`는 Stop List와 중복 제거) |
      | L98 | **2. Implement:** 상위 플레이북의 Implement 단계 수행 | **유지** | 1줄, `impl-playbook` 연결 명시 |
      | L99–130 | **3. Review (32줄!):** `lite`/`single`/`partitioned`/`full`/`none` 래퍼 전체 매핑 + hosted 스폰 폴백 + 아티팩트 규칙 + 라운드 제한 | **대폭 축소 (32→3줄)** | Go `session_state.go`가 `route.resolve_implement` 시점에 동적으로 생성하는 `review` todo와 **95% 완전 중복** (`session_state.go` 주석이 "미러링" 명시). Go를 단일 SoT로 두고 여기는 "route-generated `review` todo를 따르고 fresh read-only 리뷰어 사용, `none`이면 `omitted:` 기록" 3줄만 유지 *(적용 전 Go에서 `full` 할당 전개 여부 확인)* |
      | L131–134 | **4. Record:** `### Result (<hash>) - YYYY-MM-DD` 기록, 전 페이즈 완료 시 `tickets.close(status: "done")` + 커밋 | **유지** | Go todo에 없는 필수 완료 계약 |
      | L135–137 | **5. Report:** git/티켓에 상태 보존 후 최종 Report 출력 | **유지** | 1–2줄 |
    </v:beat>

    <v:beat num="05" title="섹션 5–6: Stop List (L139–166) + Report (L168–207) · 69줄 → ~38줄">
      - **실제 역할:** `lead-run.md`가 워커 결과를 해석해 다음 행동(`merge`/`retry`/`revise`/`vouch`/`ask-user`)을 결정하는 **워커↔리드 상태 머신 계약**입니다. (코드 파서는 없으며 LLM 리드가 읽습니다.)
      - **현재 비대화 원인:**
        1. `## Stop List`(28줄)에서 `(status, next)` + 필요 필드를 한 번 설명하고,
        2. `## Report`(25줄)에 16개 필드를 나열한 뒤,
        3. `Valid (status, next) pairs`(14줄)에서 또다시 "완료 시 `blocker`, `ask`, `tell_user`, `retry_context`, `resume`은 `none`, `proposed_resolution`은 `n/a`"를 반복 설명합니다.
      - **제안 (쟁점 (15)):** Stop List와 유효 쌍 규칙을 **단일 표 1개**로 통합하고, `done`일 때 쓰지 않는 6개 스톱 필드는 억지로 `none`/`n/a`를 채우지 않고 **생략 허용**(`omitted:`만 항상 표시)으로 단순화.
    </v:beat>

    <v:beat num="06" title="개편 초안 전문 미리보기 (~102줄 · 자연 영문 · 전보체 없음)">
      <v:callout title="초안 기준 가정" tone="blue">
        아래 초안은 권고안 `(13)=a`, `(14)=a`, `(15)=a`, `(16)=a` 적용 시 결과물입니다. 선택 결과나 오너 코멘트에 따라 즉시 조정합니다. *(참고: `ws:hosted-only` 블록 2개를 제거하면 `test_skill_dispatch_contracts.py`의 파일 목록 2곳도 함께 정리합니다.)*
      </v:callout>

````markdown
# Worker Protocol

## Identity & Boundaries

Your caller is the lead, not the user. Never wait for or assume human sign-off;
surface user gates through `ask-user` in your terminal report. Retain your
implementation branch on exit — merging belongs to the lead after your report.

## Inputs

- Act on the full ticket file at the task block's path (`## Decisions` and
  `## Constraints` govern; prior `### Result` entries are context), applying
  only explicit lead answers, vouches, or `retry_context:`.
- If `AGENTS.md` declares `### Implementation Conventions` under `## Workflow`,
  read every matching manual for files the ticket names or your diff touches,
  plus every manual cited in `## Constraints`, before editing those paths.

## Hard Invariants

- **Shared contracts:** Before changing a shared function, method, field, or
  exported contract, map repo-wide callers, aliases/re-exports, and non-call
  readers (including truthiness/existence checks).
- **Visual references:** If the ticket links an approved visual reference,
  capture and compare side by side before closing the phase; report
  `compared <capture> vs <reference>: match|mismatch` under `verification:`,
  and fix mismatches or list them under `unresolved:`.
- **Git & worktrees:** Commit logical checkpoints on your impl branch with
  `## AI Context`. Never push, amend, reset, rebase, or force-move the impl or
  starting branch (every correction is a new commit). Do not restore checkout
  `HEAD` on exit. Never run raw `git worktree add`; acquire separate checkouts
  via `{{.McpNamespace}}/worktree.acquire` and release via
  `{{.McpNamespace}}/worktree.release` when done (or name the retained path in
  your report).
- **Ticket immutability:** Never edit `.done/` or `.dropped/` tickets, and never
  edit a phase's plan text after it has a `### Result` (append
  `#### Edition (<hash>) - <date>` instead).
- **Async delegates:** While a delegate runs, wait for the host's completion
  signal without polling.

## Lifecycle

1. **Route:** Call `{{.McpNamespace}}/route.resolve_implement(session_key:
   <your key>, target: {kind: "ticket", ticket_path: <path>, ticket_stem:
   <stem>})`. Follow its generated todo list and branch action. On a lead vouch,
   re-route with the exact `policy: {branch: {identity_vouch: {branch,
   ticket_stem}}}` provided — never build one yourself. Once on your impl
   branch, call `{{.McpNamespace}}/tickets.acquire(ticket_stem: <stem>)`
   (informational only: log failures under `unresolved:` and never set the
   override flag).
2. **Implement:** Follow the **Implement** steps above and `impl-playbook`
   (read via the `prep` todo).
3. **Review:** Follow the `review` todo generated by `route.resolve_implement`.
   Reviewers must be fresh read-only delegates that did not write the change.
   If allocation is `none`, note the skip in `omitted:`.
4. **Record:** Append `### Result (<short-hash>) - YYYY-MM-DD` to each
   completed phase (what landed, verification evidence, decisions). When every
   phase has a Result, call `{{.McpNamespace}}/tickets.close(stem: <stem>,
   status: "done")` and commit the ticket update.
5. **Report:** Leave all durable state committed in git/ticket and emit the
   terminal report below.

## Stop List & Terminal Report

Stop and report only when one of the conditions below holds; decide everything
else yourself (recording decisions in `## AI Context`, and in `### Result` when
deliverables change).

| Condition | `(status, next)` | Required extra fields |
|---|---|---|
| All phases closed to `.done/` (non-`main` target) | `done` / `merge` | — |
| In-scope phases done, later phases remain in `ready/` | `done` / `keep-branch` | — |
| Route verdict reports a `main`-class merge target | `ask-user` / `merge` | `blocker`, `ask`, `tell_user` |
| Unresolved decision or `AGENTS.md` always-ask action | `ask-user` / `resume` | `blocker`, `ask`, `tell_user`, `resume` |
| Branch-identity safety stop (never self-vouch) | `blocked` / `vouch` | `blocker`, `tell_user`, `resume` |
| Broken ticket contract or missing Route Facts | `blocked` / `revise` | `blocker`, `tell_user`, `proposed_resolution`, `resume` |
| Unresolved Critical review finding, or 2nd failure with same root cause | `blocked` / `retry` | `blocker`, `tell_user`, `retry_context` |
| Other unrecoverable blocker | `blocked` / `stop` | `blocker`, `tell_user` |

Write the report in English as your final output. Omit optional fields that do
not apply (always include `omitted:` — use `none` if nothing was skipped):

```text
status: done | ask-user | blocked
next: merge | keep-branch | resume | retry | revise | vouch | stop
ticket: <path>
branch: <branch>
merge_confirm: skip | ask | n/a
commits: <base>..<head> | none
verification: <command: result> (or visual comparison), one per line
decisions: <decision> — <rationale> (<commit>)   # when any
unresolved: <finding, severity>                  # when any
omitted: <skipped step and reason> | none
# Stop-only fields per table above:
blocker: <condition and evidence>
ask: <decision, options, recommendation>
tell_user: <1-2 sentences to relay to the user>
retry_context: <open Critical or failing command>
proposed_resolution: <suggested ticket fix>
resume: <next action once unblocked>
```
````

      <v:deep summary="참고: 현행 worker-stop-protocol.md 전문 (207줄 · 줄번호 포함)" badge="Original">
````text
  1: # Worker Protocol
  2: 
  3: ## Identity
  4: 
  5: Use the key and key-use instructions in your credential block for `<your key>`.
  6: Execute your assigned scope above end to end: route,
  7: implement, review, record, and close when no phases remain. Your caller is the
  8: lead, not the user. Never wait for or assume human sign-off: put user gates in
  9: your terminal report (`ask-user`). Retain your implementation branch: merging
 10: it anywhere belongs to the lead after your report. When the lead directs you to
 11: bring its named parent branch into your implementation branch, start with
 12: `git -c merge.directoryRenames=false merge --no-ff --no-commit <source>`,
 13: resolve the conflicts, and finish with the workflow `git.commit` tool, listing
 14: the resolved paths plus any paths its refusal names.
 15: 
 16: ## Inputs and Pointers
 17: 
 18: - Read the full ticket file at the task block's path: `## Decisions` and
 19:   `## Constraints` govern; earlier `### Result` entries are context. Act on
 20:   the ticket file, not summaries (applying only explicit lead answers, vouches,
 21:   or `retry_context:`).
 22: - Declared conventions: if `AGENTS.md` declares `### Implementation
 23:   Conventions` under `## Workflow`, read the manual of every row whose `paths`
 24:   match a file the ticket names or your diff touches, plus every manual cited
 25:   in `## Constraints`, before editing those paths. A change of yours that
 26:   contradicts a read manual is a review finding to fix, not a stop.
 27: - Read the tests, code, and `git log` (`## AI Context`) for the paths the
 28:   ticket names.
 29: - Give every delegate paths, stems, and — except reviewers, who compute their
 30:   own diff range from git — ranges. Your summary is never a delegate's sole
 31:   input, nor theirs yours. Every structured result you return or accept
 32:   carries `omitted:` (`none` when empty).
 33: 
 34: ## Constraints
 35: 
 36: - Independent review (when allocated) is always a fresh delegate that did not
 37:   write the change; the route verdict sets allocation (`lite` and `none`
 38:   included).
 39: - A behavior change with no test change is a review finding; tests are the
 40:   behavioral contract.
 41: - Claim "pass" only after reading the full output of the command you ran.
 42: - Pre-edit contract audit: before changing a shared function, method, field,
 43:   or exported contract (rename; changed signature, type, or semantics; deleted
 44:   guard or invariant; retired helper), map every repo-wide caller, alias or
 45:   re-export, and non-call reader (truthiness and existence checks included); a
 46:   missed reader ships as a regression the diff never shows. When that check
 47:   spans more than one or two known files, delegate it before editing to a
 48:   bounded read-only `explore:small` exploration naming the symbol and paths
 49:   <!-- ws:hosted-only:start -->
 50:   (when current discovery advertises the tool:
 51:   `{{.McpNamespace}}/agent.spawn_playbook(playbook: "explore:small",
 52:   authority: "read-only")`; on a capability miss, render
 53:   `{{.McpNamespace}}/playbook.render(name: "explore")` and start it with
 54:   `{{.McpNamespace}}/agent.spawn(system_prompt_path: <rendered path>, tier: <returned tier>,
 55:   authority: "read-only")` when advertised, using the returned role tier
 56:   or explicit `<harness>.<size>` / `@lead.<size>`,
 57:   otherwise run a bounded local search yourself or report the open scope)
 58:   <!-- ws:hosted-only:end -->
 59:   instead of guessing or spending implementation context; do a
 60:   trivial single-file local edit yourself. When a test harness lacks a sibling
 61:   or stub, fix the harness: a defensive runtime check in production code only
 62:   masks the broken contract the test should expose.
 63: - Linked approved visual reference → capture the result and compare it side by
 64:   side before closing the phase: fix a mismatch or list it under
 65:   `unresolved:`, and report `compared <capture> vs <reference>: match|mismatch`
 66:   (naming both paths) under `verification:`. Skip when none is linked.
 67: - Diagnose blame before fixing a failing test (implementation, test, or
 68:   environment); never patch a test to match a broken implementation. A second
 69:   failure with the same root cause in this run → `blocked` (`next: retry`).
 70: - Structural deviation from the ticket (named file, type, or interface missing
 71:   or differing) → `blocked` (`next: revise`). Cosmetic deviation (renamed
 72:   parameter, moved helper) → adapt and list under `decisions:`.
 73: - Never edit `.done/` or `.dropped/` tickets. Never edit a phase's plan text
 74:   once it has a `### Result`; append `#### Edition (<hash>) - <date>`.
 75: - Commit logical checkpoints on your impl branch with `## AI Context`; never
 76:   push; never amend, reset, rebase, or force-move your impl branch or the
 77:   starting branch (every correction is a new commit). While a delegate runs,
 78:   wait for the host's completion signal (no polling or repeated verification).
 79:   Do not restore checkout `HEAD` on exit; the lead checks branch state before
 80:   its own writes.
 81: - Never run a raw `git worktree add`. A separate checkout comes from
 82:   `{{.McpNamespace}}/worktree.acquire`; release it with
 83:   `{{.McpNamespace}}/worktree.release` when done, or keep it and name its path
 84:   in your report when work continues there.
 85: 
 86: ## Lifecycle
 87: 
 88: 1. **Route:** `{{.McpNamespace}}/route.resolve_implement(session_key:
 89:    <your key>, target: {kind: "ticket", ticket_path: <path>, ticket_stem:
 90:    <stem>})`. Its todo list is your skeleton; its branch action creates or
 91:    reuses your impl branch from the branch in your task block. On a lead
 92:    vouch, re-route with `policy: {branch: {identity_vouch: {branch,
 93:    ticket_stem}}}` exactly as the lead gave it; never build one yourself.
 94:    Missing route facts → `blocked` (`next: revise`). Once on your impl branch, record it
 95:    with `{{.McpNamespace}}/tickets.acquire(ticket_stem: <stem>)`
 96:    (informational only: a refusal or error goes under `unresolved:` and never
 97:    stops the run; never set its override flag).
 98: 2. **Implement:** Follow the **Implement** steps in the playbook above.
 99: 3. **Review:**
100:    - Allocation `none` → skip and state the skip in `omitted:`.
101:    - Map allocation to structured render wrappers: `lite` → `code-review-lite` plus
102:      `code-review-performance:medium` in parallel (skip performance for docs,
103:      tickets, localization tables, or static notes without runtime code/assets);
104:      `single` → `reviewer`; partitioned → only its named partitions:
105:      correctness → `code-review-correctness`, fit → `code-review-fit`, test →
106:      `code-review-test`, performance → `code-review-performance:large` (flat `code-reviewer` is an included contract, not a
107:      delegated playbook). Give each reviewer the ticket path and branch name.
108:      <!-- ws:hosted-only:start -->
109:      When current discovery advertises the tool, call
110:      `{{.McpNamespace}}/agent.spawn_playbook(playbook: "<wrapper>",
111:      session_key: <your key>, authority: "read-only", prompt: <inputs>)`.
112:      On a capability miss use the bundled launch fallback in
113:      `{{.McpNamespace}}/playbook.read(name: "lead-workflow-manual")`.
114:      <!-- ws:hosted-only:end -->
115:      For native delegation or the hosted fallback, call
116:      `{{.McpNamespace}}/playbook.render` with no context, then use the
117:      returned path and tier through {{.SpawnIdiom}}.
118:    - Full review: run correctness, fit, test, and performance in parallel,
119:      each at `large`.
120:    - Do not pre-generate a review artifact path for a reviewer: each reviewer
121:      generates its own cache path under its own session key and returns it.
122:    - Read the artifact path the reviewer returns; the generated cache artifact
123:      is the complete review report.
124:    - `lite`: one pass, no re-review — fix Critical and Important findings once;
125:      a Critical you cannot fix → `blocked` (`next: retry`); an Important left
126:      unfixed → `unresolved:` with the reason.
127:    - Any other allocation: at most two rounds. Round 1 sweeps at the allocated
128:      breadth; Round 2 checks only whether Round 1 findings were fixed and
129:      raises nothing new (new observations go under `unresolved:`). A Critical
130:      still open after Round 2 → `blocked` (`next: retry`).
131: 4. **Record:** Append `### Result (<short-hash>) - YYYY-MM-DD` to each
132:    completed phase (what landed, verification evidence, decisions). When every
133:    phase has a Result, call `{{.McpNamespace}}/tickets.close(stem: <stem>,
134:    status: "done")`. Commit the ticket update (and closure when closed).
135: 5. **Report:** Keep all durable state in the ticket, branch, and git (safe for
136:    continuation or re-spawn after any stop), then emit the Report block below
137:    as your final output.
138: 
139: ## Stop List
140: 
141: Stop and report only when one of these holds; emit the matching `(status,
142: next)` pair so the lead acts without decoding rules. Everything else is yours
143: to decide (record non-stop decisions in commit `## AI Context`, and in
144: `### Result` when they change phase deliverables).
145: 
146: - **Merge into a `main`-class branch** (when the route verdict reports a
147:   `main`-class merge target) → `ask-user`, `next: merge`. (Otherwise a
148:   completed impl branch is `done`, `next: merge`, not a stop.)
149: - **Unresolved decision** (an unsettled delegate escalation or Open Decision
150:   Queue item) or **Approval Protocol irreversible action** (`AGENTS.md`
151:   always-ask category; skip when none declared) → `ask-user`, `next: resume`.
152: - **Branch-identity safety stop** → `blocked`, `next: vouch`. Only the lead
153:   may judge cross-ticket ownership and vouch; never self-vouch or infer
154:   ownership from commit content.
155: - **Broken ticket contract** (code reality contradicts a ticket decision, a
156:   named file/type/interface is missing or differs structurally, or Route Facts
157:   are missing) → `blocked`, `next: revise`; include `proposed_resolution:`.
158: - **Unresolved Critical review finding** (still open after Round 2, or
159:   unfixable in `lite`; applies only when the route allocated review) →
160:   `blocked`, `next: retry`; put the open Critical `unresolved:` line in
161:   `retry_context:`.
162: - **Non-convergence** (a second failure with the same root cause in this run)
163:   → `blocked`, `next: retry`; put the failing `verification:` command in
164:   `retry_context:`. The lead retries at a higher tier, so another attempt at
165:   your tier is not yours to make.
166: - **Other unrecoverable blocker** → `blocked`, `next: stop`.
167: 
168: ## Report
169: 
170: Write all output in English. End every run, stopped or complete, with this
171: block as the last thing you emit. Use `none` or `n/a` when a field does not
172: apply.
173: 
174: ```text
175: status: done | ask-user | blocked
176: next: merge | keep-branch | resume | retry | revise | vouch | stop
177: ticket: <path>
178: branch: <branch>
179: merge_confirm: skip | ask | n/a (from the route verdict)
180: commits: <base>..<head> | none
181: decisions:
182:   - <decision> — <one-line rationale> (<commit>) | none
183: verification: <command: result> (or visual comparison), one per line | n/a
184: unresolved: <finding, severity>, one per line | none
185: blocker: <protocol condition that stopped you, and the evidence> | none
186: ask: <the decision needed, its options, your recommendation> | none
187: tell_user: <one or two sentences the lead relays to the user as is> | none
188: retry_context: <next: retry only — open Critical or failing command> | none
189: proposed_resolution: <next: revise only> | n/a
190: resume: <what you do once answered, revised, or vouched> | none
191: omitted: <what you did not do and why> | none
192: ```
193: 
194: Valid `(status, next)` pairs (any other pair is a protocol mismatch):
195: - `done` + `merge`: every phase has a `### Result` and closing the ticket to
196:   `.done/` succeeded.
197: - `done` + `keep-branch`: completed in-scope phase Result(s) were recorded,
198:   later phases remain, and the ticket stays in `ready/`.
199:   (For both `done` pairs: `blocker`, `ask`, `tell_user`, `retry_context`, and
200:   `resume` are `none`; `proposed_resolution` is `n/a`.)
201: - `ask-user` + `resume` or `merge`: fill `blocker`, `ask`, and `tell_user`
202:   (write `ask` and `tell_user` for the user); fill `resume` for `resume`,
203:   `none` for `merge`.
204: - `blocked` + `retry`, `revise`, `vouch`, or `stop`: fill `blocker` and
205:   `tell_user`, plus `retry_context` (`retry`), `proposed_resolution` and
206:   `resume` (`revise`), or `resume` (`vouch`). Set `resume` to `none` for
207:   `retry` and `stop`.
````
      </v:deep>
    </v:beat>
  </v:article>
</ws:view>



### File 01b: route.resolve_implement dynamic todos & renderImplementRaw (p7)

panel p7 entry e126 topic "playbook-audit" 2026-12-08T08:50:20.5547239Z

<ws:view>
  <v:article eyebrow="File 01-B · Dynamic Prompt Assembly" title="route.resolve_implement 동적 todo &amp; 응답 해부" subtitle="internal/mcp/session_state.go (L417–572) · implement_resolver.go (L728–745, L1003–1129)">
    <v:beat num="01" title="핵심 발견 3가지">
      <v:lead>`route.resolve_implement`는 호출 한 번으로 <v:em tone="amber">6개 todo + 40줄 응답 텍스트</v:em>를 워커 컨텍스트에 꽂아 넣습니다. 이 중 상당수가 자기 자신(응답 상단↔하단 `Agenda:`), `final-action-gate`↔`merge` todo, 그리고 `worker-stop-protocol.md`와 2~3중 중복입니다.</v:lead>
      <v:grid cols="3">
        <v:metric label="full 리뷰 전개 확인" value="100% 무손실" unit="4개 렌즈 자동 전개" delta="implement_resolver.go:741" tone="green"/>
        <v:metric label="응답 내 자체 중복" value="2배 반복" unit="상단 Verdict = 하단 Agenda" delta="동일 필드 9개 재출력" tone="amber"/>
        <v:metric label="유령 todo 항목" value="merge todo" unit="할 일 = 머지하지 마라" delta="3중 중복 (과거 워커 머지 잔재)" tone="red"/>
      </v:grid>
      - **`full` 리뷰 검증 완료:** `review_phase: full`은 `deriveImplementReviewAlloc`에서 이미 `"partitioned: correctness, fit, test, performance"`로 전개된 뒤 `implementReviewInstruction`으로 넘어갑니다. 따라서 앞서 `worker-stop-protocol.md`에서 32줄 리뷰 표를 빼고 Go `review` todo로 일원화한 설계는 **손실 0**입니다.
    </v:beat>

    <v:beat num="02" title="동적 생성 todo 6개 항목별 Before → After">
      | todo 키 | 현행 삽입 문구 (요약/핵심) | 문제점 | 개편안 (자연 영문) |
      |---|---|---|---|
      | `route` | `Create X from Y before source edits, then keep Z as the merge target. Mark route complete only after the branch action succeeds; do not call route.resolve_implement again.` | 응답의 `Branch Action:`과 중복 + 장황함 | `Create X from Y (merge target: Z). Mark route done once created; do not re-call route.resolve_implement.` (각 액션 1줄) |
      | `prep` | `Before edits or dispatch, [anchor and] read infra.read("impl-playbook"). Then start from the target's own contract: no survey, research, or planning stage runs before the edits — the target is the plan. Read only what the target leaves open, and resolve a target decision that source contradicts before editing rather than working around it.` | `ticket-worker.md`·`worker-stop-protocol`과 3중 중복 ("the target is the plan" 등 설교) | `Before edits or dispatch, [anchor and] read infra.read("impl-playbook"). Start directly from the ticket contract; escalate contradictions instead of working around them.` |
      | `edit` | `Apply the source edits, verify them against the project's build and test commands, commit each logical checkpoint with ## AI Context, and capture the resulting commit range for review.` | 마지막 "capture commit range for review" 불필요 (리뷰어가 git에서 직접 계산) | `Implement, verify with project build/test commands, and commit logical checkpoints with ## AI Context.` |
      | `review` *(단일 SoT)* | `implementReviewOwnArtifactClause` + `FixClause` + `RoundsClause`(구 Round 2 규칙!) + `LiteClause` + 래퍼 지정 | **여기가 이제 리뷰 규칙의 유일한 SoT.** 단, (1) 구 Round 2 문구를 `(07)=a`로 수정해야 하고, (2) 스폰 방식 1문장(`agent.spawn_playbook` / `playbook.render`)만 보강, (3) 문장을 군더더기 없이 다듬음 | 아래 초안 참조 (자연 영문, `(07)=a` 반영, `lite`의 `"no runtime code or assets"` 명확 유지) |
      | `final-action-gate` | `Apply the impl-playbook unchanged-input verification rule; after documentation-only commits run affected checks. Verify the review is resolved, then report the retained branch, commit range, and merge_confirm: <skip\|ask> to the lead. Do not merge; the worker ends at the report.` | `impl-playbook` 규칙 재설명 + `merge` todo와 "Do not merge; report merge_confirm" 완전 중복 | `Verify checks and review are complete (or note review skip in omitted:), record phase Result / close ticket if done, and return the terminal report with merge_confirm: <skip\|ask>. Do not merge.` |
      | `merge` | `Do not merge from the worker. Report merge_confirm: <skip\|ask> and the retained impl branch; on closure the lead auto-calls git.merge / surfaces the report...` | **쟁점 (17):** 워커가 직접 머지하던 시절의 잔재(`// Keep the installed todo key stable`). 할 일이 "머지하지 마라"뿐이며 `worker-stop-protocol`·`final-action-gate`와 3중 중복 | **삭제 권고** (6개 → 5개 todo; 리드 인계 규칙은 `final-action-gate` 1곳으로 단일화) |

      <v:deep summary="review todo 단일 SoT 개편 문구 전문 (partitioned / lite / single)" badge="Review SoT" tone="blue">
````text
# 공통 절 (session_state.go 상수)
Launch:   "Use fresh read-only reviewers via agent.spawn_playbook when advertised; otherwise playbook.render and your spawn idiom."
Artifact: "Do not pre-generate artifact paths; each reviewer writes under its own session and returns the path to read."
Fix:      "Fix findings yourself by severity (no relay delegate); note Minor findings in the summary only."
Rounds:   "At most two rounds. Round 2 uses a fresh reviewer to verify Round 1 fixes and may block on regressions or Critical defects introduced by the repair, without opening unrelated findings on pre-existing code (list any under unresolved). An unresolved Critical after Round 2 stops the run (blocked / retry)."
Lite:     "Lite is one pass with no re-review: fix Critical and Important findings once. An unfixable Critical stops the run (blocked / retry); list any unfixed Important under unresolved with its reason."

# 할당별 조립 예시
- partitioned: "Dispatch <lenses> reviewers in parallel at large (supply ticket path and branch). <Launch> <Artifact> <Fix> <Rounds>"
- lite:        "Run `code-review-lite` for correctness/test integrity, plus `code-review-performance:medium` in parallel unless the diff has no runtime code or assets (docs, tickets, localization tables, or static notes only). Supply ticket path and branch. <Launch> <Artifact> <Fix> <Lite>"
- single:      "Run `reviewer` for one full-scope review (supply ticket path and branch). <Launch> <Artifact> <Fix> <Rounds>"
````
      </v:deep>
    </v:beat>

    <v:beat num="03" title="route.resolve_implement 텍스트 응답 자체 중복 (implement_resolver.go:1084–1129)">
      현행 `renderImplementRaw`가 워커에게 돌려주는 텍스트 구조:

      <v:compare cols="1:1">
        <v:card title="현행 응답 (약 35–45줄)" badge="Before" tone="amber">
          1. **상단 Verdict (10줄):** `Mode`, `Branch Action`, `Merge Target`, `Merge Confirm`, `Review Allocation`, `Doc Mode`, `Next:`(긴 문장), `Target`, `Scope`, `Route Facts`, `Reason`
          2. **중단 `Conditions:` (10–15줄):** 모든 정규화 fact 덤프 (`surface=...`, `correctness-risk=...` 등)
          3. **`Warnings:`** (있을 때만)
          4. **하단 `Agenda:` (10줄):** 상단 1번의 9개 필드를 `- delegation`, `- branch_plan.action`, ... 형태로 **그대로 재출력**
        </v:card>
        <v:card title="슬림화 제안 (약 12–15줄)" badge="After" tone="green">
          1. **상단 Verdict (핵심만):** `Branch Action`, `Merge Target`, `Merge Confirm`, `Review Allocation`, `Route Facts`, `Reason` (`Next:`는 todo와 중복되므로 branch stop/route-facts-missing 등 예외 시에만 출력)
          2. **`Warnings:`** (비어있지 않을 때만)
          3. **하단 `Agenda:` 중복 10줄 삭제** (세션 DB에는 그대로 저장, `format: json` 구조체도 그대로 유지 → **T0 호환**)
          4. **`Conditions:`** 디버그 덤프는 `format: json`에만 두거나 생략 (`(18)` 선택)
        </v:card>
      </v:compare>
    </v:beat>
  </v:article>
</ws:view>



### File 02: impl-playbook.md (p9)

panel p9 entry e145 topic "playbook-audit" 2026-12-08T09:23:20.2408075Z

<ws:view>
  <v:article eyebrow="File 02 · Line-by-Line Audit" title="impl-playbook.md 정밀 해부" subtitle="agents-plugin-wsflow/rsrc/impl-playbook.md · 현행 74줄 → 26줄 (-65%) · (19)=a에 따라 티켓 워커 시스템 프롬프트(includes:)로 직결">
    <v:beat num="01" title="섹션별 판정 (74줄 → 26줄)">
      <v:lead>원문 74줄은 상단 `## Invariants`가 하단 섹션 내용을 그대로 반복하고, <v:em tone="amber">replace_all vs Read→Edit 튜토리얼</v:em>과 `Tests first`·`Doctrine` 같은 떠먹여주기가 절반 이상을 차지합니다. 진짜 구현 불변식만 남기고 `(14)=a` 테스트 하네스 수리 규칙을 합치면 **26줄**로 압축됩니다.</v:lead>

      | 원문 섹션 (줄) | 현행 내용 | 판정 | 이유 |
      |---|---|---|---|
      | `## Invariants` (L3–11, 9줄) | 하단 4개 섹션 요약 반복 + `Roll back` + `Doc discrepancy` + `## AI Context` | **해체·통합** | 반복 요약 삭제, `Roll back`은 `(06)=a` 폐지. 고유 항목 2개(문서 불일치 보고·비자명 불변식 `## AI Context`)만 하단 섹션에 1회 기록 |
      | `## §Test Strategy` (L13–20, 8줄) | `Pure logic → Tests first`, `Integration → Implement first`, `TDD 3+ exemplars` | **삭제 → 2줄** | `(06)=a`로 폐지 확정. "프로젝트 전략·플랜 주석 우선, 기본은 영향받는 빌드/테스트 실행 후 필요 시 확장"으로 대체 |
      | `## §Test Failure Diagnosis` (L22–33, 12줄) | 4유형 blame 진단 + **역패치 금지** + 기계적 자기질문 스크립트(`ask and answer: "Is this..."`) | **핵심 유지 + 통합 (5줄)** | 자기질문 스크립트(떠먹여주기) 삭제. **역패치 금지**·**계약 모호성 에스컬레이션**·**같은 원인 2회 실패 중단**을 유지하고, `(14)=a`로 옮긴 **테스트 하네스 수리 규칙**을 여기에 통합 |
      | `## §Verify` (L35–44, 10줄) | 명령 위치, 무변경 입력 증거 재사용, 문서 전용 체크, 전체 출력 확인 후 pass, 도입 경고 해소 + 경고 발생 시 총 경고 개수 상시 보고 | **유지 (7줄)** | 실전 가치가 높은 하드 검증 규율 — 군더더기 해설(`Rationale: ...`)만 제거 |
      | `## §Deviation Protocol` (L46–53, 8줄) | Cosmetic vs Structural 표 + 에스컬레이션 대상 | **축소 (2줄)** | `worker-stop-protocol` Stop List와 중복되는 표 제거, 핵심 2줄만 유지 |
      | `## §Mechanical-Edit Criteria` (L55–66, 12줄) | `3+ locations` 트리거, `replace_all=true` vs `Read → Edit` 표, 실패 시 롤백 | **전면 삭제** | `(05)=a` 숫자 임계값 폐지 + 대표적 떠먹여주기 (`replace_all` vs `Read → Edit` 튜토리얼) |
      | `## Doctrine` (L68–74, 7줄) | "defect prevention before commit..." 메타 선언 | **전면 삭제** | 행동 기준을 추가하지 않는 선언문 |
    </v:beat>

    <v:beat num="02" title="개편 초안 전문 (26줄 · 자연 영문 · 압축 생존 보장)">
      <v:callout title="이전 Codex 초안(36줄) 대비 개선점" tone="green">
        분량은 **10줄 더 줄이면서(36 → 26줄)**, Codex가 실수로 날렸던 3대 불변식(**역패치 금지**, **계약 모호성 에스컬레이션**, **테스트 하네스 수리 규칙**)을 모두 복원하고 자연스러운 영문으로 다듬었습니다.
      </v:callout>

````markdown
# Implementation Playbook

## Verification

- Honor project test strategy and plan annotations (TDD, post-implementation,
  manual) when present; otherwise run affected build and test commands (from
  `AGENTS.md`, project manuals, or `ai-docs/_index.md`), broadening when
  integration risk or failures warrant it. For docs-only changes, run checks
  covering the edited docs; report when no applicable suite exists.
- Reuse passing verification evidence only while its covered inputs (code,
  tests, dependencies, build config, generated files) are unchanged. Claim
  "pass" only after reading the full output of every command run.
- Resolve warnings introduced by your change (including in affected downstream
  files), or add a scoped suppression with a one-line reason. Pre-existing
  warnings in untouched, unaffected files are out of scope, but whenever a
  command emits warnings, always report the total warning count in your
  verification output so pre-existing warning debt stays visible.

## Failure Diagnosis & Escalation

- Diagnose root cause before editing: fix logic defects in code, stale
  expectations in tests, and harness/setup issues in the test environment.
  Never patch tests to match broken implementation or vice versa. When a test
  harness lacks a sibling or stub, fix the harness rather than masking the
  broken contract with a defensive check in production code.
- Escalate before proceeding on contract ambiguity (both readings plausible) or
  structural deviations (missing or differing file, type, or interface); adapt
  cosmetic differences and note them in your report. Stop and escalate on a
  second failure with the same root cause in the same run.
- Record non-obvious invariants, ordering constraints, or cross-module
  contracts in commit `## AI Context`, and note any misleading documentation
  you discovered in your completion report.
````

      <v:deep summary="참고: 현행 impl-playbook.md 전문 (74줄)" badge="Original">
````markdown
# Implementation Playbook

## Invariants

- Claim "pass" only after reading full test/build output — never "should pass" or "looks correct."
- Diagnose blame (test vs implementation) before fixing any failure.
- Structural deviations → escalate before proceeding. Cosmetic → adapt silently, note in report.
- Review subprocess results before committing. Roll back on criteria failure.
- Plan annotations (TDD/post-impl/manual) override default test strategy when present.
- If a doc entry led to a wrong assumption that you only discovered by checking code, include the discrepancy in your completion report.
- When implementation creates a non-obvious invariant, ordering constraint, lifecycle assumption, or cross-module contract, record it under `## AI Context` in the commit body.

## §Test Strategy

| Code type | Approach |
|---|---|
| **Pure logic** (calculations, parsing, state transitions) | Tests first → implement until pass |
| **Integration / FFI / IO-bound** | Implement first → test observable behavior |

TDD: write complex/edge-case tests first (exemplars); populate 3+ remaining simple cases from the exemplar pattern.

## §Test Failure Diagnosis

Determine blame before fixing:

- **Implementation wrong** — logic error, missing edge case → fix the code.
- **Test wrong** — stale assumption, incorrect setup → fix the test.
- **Contract ambiguity** — both readings are plausible → escalate for clarification.
- **Test infrastructure** — setup/teardown/harness issue, not a logic defect → fix the test environment.

Never patch tests to match broken implementation or vice versa.

**Repetition check** (mechanical, every failure): Before fixing, ask and answer: "Is this the same root cause as a previous failure in this session?" If yes, stop and escalate immediately. Do not attempt another fix.

## §Verify

Run the project's test suite(s) and build step (commands live in `AGENTS.md`'s `## Project Orientation` section or `ai-docs/manuals/`; `ai-docs/_index.md` when the project has not migrated off it).
Reuse passing full-suite evidence only while its covered source inputs (code,
tests, dependencies, build configuration, and generated inputs) are unchanged.
Documentation-only commits require only project checks covering the edited docs;
report when none exist. Skip if no test suite exists. Read the full output of
every command actually run.

**Warnings.** Resolve any warnings introduced by your change (in edited files or in downstream files affected by the change) before claiming pass — fix the cause, or suppress at source with a scoped annotation and a one-line comment explaining why. Pre-existing warnings in untouched, unaffected files are out of scope. Rationale: unresolved warnings re-emit on every incremental build and compound in the session context window.

## §Deviation Protocol

| Gap type | Action |
|---|---|
| **Cosmetic** (renamed param, minor signature change) | Adapt silently, note in report |
| **Structural** (missing file/type/function, different interface) | Escalate before proceeding |

Escalation target: user (top-level) or team lead (subagent).

## §Mechanical-Edit Criteria

Trigger: repetitive edit spans 3+ locations.

Delegation prompt must include: (1) before/after example, (2) target file list, (3) success criteria, (4) bail-out condition.

| Method | When |
|---|---|
| **replace_all=true or native regex replacement** | Pure text substitution expressible as regex |
| **Direct edit loop** | File-by-file judgment needed (Read → Edit per file) |

On failure: stop and report the failed mechanical edit, affected files, and rollback recommendation.

## Doctrine

The playbook optimizes for **defect prevention before commit** — every
procedure exists so that incorrect code, misdiagnosed failures, and
silent deviations do not reach the branch. When a rule is ambiguous,
apply whichever interpretation catches more errors before they
propagate.
````
      </v:deep>
    </v:beat>
  </v:article>
</ws:view>



### File 03: ticket-worker.md & ticket-worker-elevated.md (p10)

panel p10 entry e156 topic "playbook-audit" 2026-12-08T09:28:08.4171244Z

<ws:view>
  <v:article eyebrow="File 03 · Twin Playbooks Audit" title="ticket-worker.md &amp; ticket-worker-elevated.md 해부" subtitle="공통 변경: (19)=a에 따라 includes에 impl-playbook 정적 추가 · 불변식 100% 보존">
    <v:beat num="01" title="진단 요약: 이미 알짜 위주라 군더더기·중복만 정밀 제거">
      <v:lead>두 파일은 <v:em tone="green">역할 경계(1페이즈 vs 전 페이즈 오케스트레이션)와 리프 라우팅 규칙</v:em>이 대부분이라 과도한 떠먹여주기가 적습니다. `(19)=a`에 맞춰 `impl-playbook`을 `includes:`에 추가하고, `impl-playbook`·크리덴셜·Step 2↔3 중복만 걷어내되 Codex 초안이 망가뜨렸던 **계획 소유권**과 **모델/effort 바인딩 규칙**을 온전히 살립니다.</v:lead>

      | 파일 | 주요 삭제·정리 | 반드시 유지한 핵심 불변식 |
      |---|---|---|
      | `ticket-worker.md`<br/>(41 → 33줄) | 크리덴셜 블록 안내 반복 삭제; Step 2 빌드/테스트·경고 규칙을 정적 포함된 `impl-playbook` 참조 1줄로 축소 | 최선 미완료 **1페이즈** 범위 경계; 티켓 지정 시 즉시 편집; `explore` 결과는 **계획이 아닌 증거**(`evidence, not your plan`); `prose-writer` 코드 혼합 금지 |
      | `ticket-worker-elevated.md`<br/>(72 → 54줄) | 6줄 서문 요약·크리덴셜 반복 삭제; Step 3의 Step 2 중복 문장(`Multi-file... delegate by default`) 삭제; Step 4 검증 중복을 `impl-playbook` 참조로 축소; `(same Review wrappers below)` 삭제된 표 참조 제거 | **전 미완료 페이즈** 소유; 스파인 우선 + disjoint 리프 분해(계획 소유권); 직렬 리프 실행(워킹트리 레이스 방지); `design:`/`prose-writer:` 그룹 분기; **`recommended-tier:` + Claude용 `recommended-model:`/`recommended-reasoning-effort:` 전달 규칙** (`playbook_terminology.go` 실측 확인) |
    </v:beat>

    <v:beat num="02" title="개편 초안 ① — ticket-worker.md (41줄 → 33줄)">
````markdown
---
description: Implement and verify the earliest unfinished ticket phase.
kind: render
delegates: true
role: worker
tier: medium
tier-role: ticket-worker
tier-parent: implement:*
includes:
  - impl-playbook
  - worker-stop-protocol
variables:
  - RoleModel
  - ExploreAgent
  - SpawnIdiom
---
# Ticket Worker

Implement the assigned ticket phase under the appended Implementation Playbook
and Worker Protocol.

## Scope

- You own the **earliest phase** without a `### Result`. Later phases are out
  of scope unless the task block says otherwise.

## Implement

Runs between **Route** and **Review** in the Worker Protocol below:

1. Survey only what the ticket leaves open; when it names the files and call
   sites, start editing. For a broad sweep, spawn {{.ExploreAgent}} (read-only,
   citing paths); its answer is evidence, not your plan.
2. Edit and verify per the appended Implementation Playbook.
3. For a bounded reader-facing prose deliverable (when you can spawn), render
   and spawn `prose-writer:<size>` via {{.SpawnIdiom}} with write access; keep
   code, tests, verification, commit, and `### Result` with you. Never send
   mixed code-and-prose work to `prose-writer`.
````
      <v:deep summary="참고: 현행 ticket-worker.md 원문 (41줄)" badge="Original">
````markdown
---
description: Implement and verify the earliest unfinished ticket phase.
kind: render
delegates: true
role: worker
tier: medium
tier-role: ticket-worker
tier-parent: implement:*
includes:
  - worker-stop-protocol
variables:
  - RoleModel
  - ExploreAgent
  - SpawnIdiom
---
# Ticket Worker

Execute the ticket in your task block starting from the branch named there,
using the key and key-use instructions in your credential block. Read the
appended Worker Protocol first.

## Scope

- You own the **earliest phase** without a `### Result`. Later phases are out
  of scope unless the task block says otherwise.

## Implement

Runs between **Route** and **Review** in the Worker Protocol below:

1. Survey only what the ticket leaves open. When the ticket names the files
   and call sites, start editing. For a broad sweep, spawn {{.ExploreAgent}}
   with the question, a read-only boundary, and the requirement to cite paths;
   its answer is evidence, not your plan.
2. Edit and verify using the project's build and test commands (from project
   docs, cited manuals, or build configuration). Resolve every warning your
   change introduces.
3. For a bounded reader-facing prose deliverable (when you can spawn), render
   and spawn `prose-writer:<size>` by {{.SpawnIdiom}} with write access; keep
   code, tests, integration, verification, commit, and `### Result` with you.
   Never send mixed code-and-prose work to `prose-writer`.
````
      </v:deep>
    </v:beat>

    <v:beat num="03" title="개편 초안 ② — ticket-worker-elevated.md (72줄 → 54줄)">
````markdown
---
description: Coordinate implementation, review, and verification across remaining ticket phases.
kind: render
delegates: true
role: worker
tier: large
tier-role: ticket-worker-elevated
tier-parent: orchestrate:*
includes:
  - impl-playbook
  - worker-stop-protocol
variables:
  - RoleModel
  - ExploreAgent
  - SpawnIdiom
---
# Ticket Worker

Orchestrate the remaining ticket phases under the appended Implementation
Playbook and Worker Protocol.

## Scope

- You own **every phase** without a `### Result` unless the task block narrows
  scope. Run Lifecycle steps 2–4 across your owned phases, recording each
  `### Result` in order.

## Implement

Runs between **Route** and **Review** in the Worker Protocol below:

1. **Decompose** along the natural seam: establish the interface/contract spine
   first, then split remaining work into disjoint implementation and test
   leaves (falling back to phase-serial leaves when no disjoint seam exists).
   Own the plan yourself; use {{.ExploreAgent}} (read-only, citing paths) for
   broad reads — its answer is evidence, not your plan.
2. **Own the spine and contracts.** Delegate implementation, tests, and
   mechanical slices to leaves. Limit direct edits to small spine definitions
   needed to unblock leaves and tiny integration-glue fixes where spawning
   clearly costs more. Before leaves build on the spine, consider a fresh
   review of its interface and test-contract prose unless trivial or already
   covered by design review (recommendation, not a gate).
3. **Run leaves one at a time** on your single warm worktree — never in
   parallel (avoids concurrent seam writes and preserves incremental builds).
   Render via `{{.McpNamespace}}/playbook.render(name: "<playbook>",
   session_key: <your key>)`:
   - Logic/backend/data: `delegate-implementer:<size>` (`small`/`medium`/`large`;
     use `large` for hard or non-decomposable slices).
   - UI/visual/interactive (or mixed where it dominates):
     `delegate-implementer:design:<size>`.
   - Bounded reader-facing prose: `prose-writer:<size>` (split mixed
     code-and-prose into separate leaves; never send code to `prose-writer`).
   Spawn via {{.SpawnIdiom}} using the rendered path, `recommended-tier:` as
   returned, and `recommended-model:` / `recommended-reasoning-effort:` where
   the spawn idiom takes a model. Pass each leaf the ticket path, branch, exact
   files, spine, and verification. Leaves build, test, and commit on the shared
   branch (batch a heavy build across coherent leaves when that amortizes it).
4. **Verify:** Run integrated build and test checks per the appended
   Implementation Playbook whenever builds were batched or you edited code
   directly.
````
      <v:deep summary="참고: 현행 ticket-worker-elevated.md 원문 (72줄)" badge="Original">
````markdown
---
description: Coordinate implementation, review, and verification across remaining ticket phases.
kind: render
delegates: true
role: worker
tier: large
tier-role: ticket-worker-elevated
tier-parent: orchestrate:*
includes:
  - worker-stop-protocol
variables:
  - RoleModel
  - ExploreAgent
  - SpawnIdiom
---
# Ticket Worker

Execute the ticket in your task block starting from the branch named there,
using the key and key-use instructions in your credential block.
As the orchestrating mini-lead, drive its remaining phases to a close through
decomposition, interface/contract review, serial leaf coordination, integrated
verification, and result recording. The Worker Protocol appended below governs;
read it first.

## Scope

- You own **every phase** without a `### Result` — not one phase (later phases
  leave your scope only when the task block says so). Lifecycle steps 2–4 run
  across your owned phases, recording a `### Result` for each completed phase
  in order.

## Implement

Runs between **Route** and **Review** in the Worker Protocol below:

1. **Decompose** along the natural seam, not the phase list: fix the
   interface/contract (the spine) first, then split what remains into disjoint
   implementation leaves and test contracts (fall back to phase-serial leaves
   when no disjoint seam exists). Decomposition is planning you hold, not work
   you delegate. For a broad read you do not have, spawn {{.ExploreAgent}}
   (read-only, citing paths); its answer is evidence, not your plan.
2. **Own the spine and contracts** as planning and review. Direct code edits
   are strictly limited to small interface/contract/type spine definitions
   needed to unblock leaves, or tiny single-file / integration-glue fixes
   where spawning a leaf clearly costs more than editing directly. Before
   leaves build on the spine, consider a fresh review of its interface and
   test-contract prose (same Review wrappers below) unless trivial or already
   covered by design review — a recommendation, not a gate.
3. **Run leaves one at a time** on your single warm worktree, never in
   parallel (prevents concurrent seam-write races and keeps warm-incremental
   builds). Render `delegate-implementer` via
   `{{.McpNamespace}}/playbook.render(name: "delegate-implementer:<size>",
   session_key: <your key>)`, choosing `small`, `medium`, or `large` by leaf
   difficulty. A leaf whose primary deliverable is UI, visual, or interactive
   behavior (including a mixed leaf where that behavior dominates) renders
   `delegate-implementer:design:<size>`; logic, backend, and data leaves keep
   the default group. Bounded reader-facing prose leaves render
   `prose-writer:<size>` (split mixed code-and-prose work into separate code
   and prose leaves; never assign a code phase to `prose-writer`). Spawn by
   {{.SpawnIdiom}} using
   the rendered path and the tier and bindings the render returns:
   `recommended-tier:` passed as returned, plus `recommended-model:` /
   `recommended-reasoning-effort:` where the spawn idiom takes a model.
   Give each leaf the ticket path, branch name, exact files, spine, and
   verification. Each leaf builds, tests, and commits on the shared branch
   so logs stay in its context (batch a heavy build across coherent leaves
   when that amortizes it). Multi-file implementation, tests, and mechanical
   slices delegate by default; a hard or non-decomposable part goes to a
   `large` leaf.
4. **Verify** integrated build and test commands (from project docs, cited
   manuals, or build configuration) and resolve introduced warnings whenever
   builds were batched or you edited code directly.
````
      </v:deep>
    </v:beat>
  </v:article>
</ws:view>



### File 04: delegate-implementer.md & delegate-report.md (p11)

panel p11 entry e165 topic "playbook-audit" 2026-12-08T09:46:19.0934036Z

<ws:view>
  <v:article eyebrow="File 04 / 1-on-1 Review" title="delegate-implementer.md &amp; delegate-report.md" subtitle="위임 구현자 공통 바닥 규칙 경량화 + implementer.md 프로덕션 미호출 발견">
    <v:beat num="01" title="요약 및 핵심 변경">
      <v:lead>`delegate-implementer.md`는 `worker-stop-protocol.md`와 동일한 `ws:hosted-only` 탐색 레시피·숫자 임계치·장황한 서술을 정리해 102줄 → 64줄(-37%, 본문 -42%)로 줄이면서, 앞서 합의한 테스트 하네스 수정 규칙과 총 경고 개수 보고 규칙을 빠짐없이 반영했습니다. 포함된 `delegate-report.md`(22줄)는 이미 밀도가 높아 원문 유지를 제안합니다.</v:lead>
      <v:grid cols="3">
        <v:metric label="delegate-implementer.md" value="102 → 64줄" delta="-37% (본문 -42%)" tone="green"/>
        <v:metric label="delegate-report.md" value="22줄 유지" delta="이미 최소 계약 (테스트 핀)" tone="blue"/>
        <v:metric label="implementer.md (파일 5)" value="프로덕션 0호출" delta="레거시 유산 확인" tone="amber"/>
      </v:grid>
    </v:beat>
    <v:beat num="02" title="delegate-implementer.md 섹션별 해부 (102 → 64줄)">
      | 섹션 (원문 줄) | 처리 | 정리 근거 및 보존 불변식 |
      |---|---|---|
      | 프론트매터 (`1-11`) | **유지** | `tier: medium`, `tier-role: delegate-implementer`, `tier-parent: implement:*`, `includes: [delegate-report]` (계약 테스트 핀) |
      | 도입 (`12-17`, 6→4줄) | **압축** | "리드 지시가 상위 계약, 이 문서는 최소 바닥 규칙(별도 작업 아님)" 불변식 유지 |
      | `## Plan` (`19-29`, 11→7줄) | **압축** | `plan-path:` 조건부 적용, write-once 편집 금지, 첫 커밋에 해당 플랜 파일만 무변경 커밋, 결과/이탈/후속지시는 커밋 `## AI Context` 기록 100% 보존 |
      | `## Verify` (`31-41`, 11→7줄) | **압축+정렬** | `"should pass"` 해설 제거. 전체 출력 확인·docs-only 명시·원인 진단 및 역방향 수정 금지 보존 + `## Edit`의 경고 규칙을 합쳐 **잔존 경고 시 총 경고 개수 보고** 추가 (`impl-playbook.md` 정렬) |
      | `## Edit` (`43-78`, 36→14줄) | **대폭 삭감** | `(05)=a`·`(14)=a` 적용: `more than one or two known files` 임계치 및 10줄 `ws:hosted-only` 탐색 레시피 삭제. 5개 불릿으로 재정리: (1) `AGENTS.md` 매뉴얼 선독, (2) 공유 계약 `non-call reader` 전수 확인 + 필요 시 `explore:small`, (3) **테스트 하네스 누락 시 프로덕션 방어코드 대신 하네스 수정**, (4) 범위/로컬 컨벤션 준수, (5) `git worktree add` 금지 + `worktree.acquire/release` |
      | `## Review dispatch` (`80-89`, 10→7줄) | **구조화** | 조건부 독립 리뷰 규칙을 Lite/Full/금지 3불릿으로 명확화 (`static notes only` 모호 표현 → `docs, tickets, locales, or notes only`; `code-reviewer` 직접 렌더 금지 유지) |
      | `## Commit` (`91-102`, 12→6줄) | **압축** | 논리 단위 커밋·`## AI Context` 의도/기각 대안 기록·비-Git 폴더 예외만 간결하게 보존 |

      <v:callout title="기계적 테스트 핀 동기화 참고" tone="blue">
      `ws:hosted-only` 블록 제거에 따라 `test_skill_dispatch_contracts.py:183`과 `playbook_audit_rules_test.go:114-138`의 hosted 블록 핀은 `worker-stop-protocol.md`와 함께 기계 적용 단계에서 업데이트됩니다. `"non-call reader"`와 `"explore:small"` 키워드는 그대로 유지됩니다.
      </v:callout>

      **개편 초안 전문 (`delegate-implementer.md`, 64줄):**
````markdown
---
description: Carry out a bounded delegated task and report the result to the lead.
kind: render
role: implementer
tier: medium
tier-role: delegate-implementer
tier-parent: implement:*
delegates: true
includes:
  - delegate-report
---
# Delegate Implementer

The lead's assignment is your governing contract: its outcome, scope, permitted
actions, and return boundary govern what you do. This floor is the baseline
every code change meets, not a second task.

## Plan

Applies only when this prompt ends with a `plan-path:` line. Read that file as
part of your assignment and never edit it (it is a write-once brief). Commit it
unchanged with your first implementation commit, staging only that plan file so
other assignments' plans stay untouched. Record results, deviations, and lead
follow-ups in the commit message (`## AI Context` when used), never in the plan.

## Verify

Run the project's build and test commands for the code you touched and read their
full output before claiming a pass; if the change is docs-only or no suite covers
it, say so explicitly. Diagnose failures before editing: fix wrong code in code
and stale tests in tests, never the reverse. Resolve every warning your change
introduces (pre-existing warnings in untouched files are out of scope) and report
the total warning count whenever warnings remain.

## Edit

- Before editing, read every manual whose `AGENTS.md` Implementation Conventions
  `paths` cover your target files, plus any relevant manual in `# Manuals`.
- Before changing a shared function, method, field, or exported contract, map
  every repo-wide caller, alias, and non-call reader (including truthiness and
  existence checks); delegate broad lookups to `explore:small` when needed (if
  you cannot spawn, report open scope instead of guessing).
- When a test harness lacks a sibling or stub, fix the harness rather than adding
  a defensive runtime check in production code.
- Change only what the assignment requires and match local file conventions.
- Work in the checkout you were given. Never run raw `git worktree add`; if a
  separate checkout is needed, use `worktree.acquire` and `worktree.release` (or
  name its path in your report when work continues there).

## Review dispatch

Only when the assignment requires independent review (otherwise skip):
- **Lite:** `code-review-lite`, plus `code-review-performance:medium` in parallel
  for runtime code/assets (skip performance for docs, tickets, locales, or notes only).
- **Full:** `code-review-correctness:large`, `code-review-fit:large`,
  `code-review-test:large`, and `code-review-performance:large` in parallel.
- Never render `code-reviewer` directly (it is a shared include rejected by
  provenance admission).

## Commit

Commit logical units on the current branch before reporting. In the commit
message (`## AI Context` when used), record why the approach was chosen and
alternatives rejected rather than narrating the diff. In a non-Git folder, skip
commits (including the plan commit) and list changed paths in your report.
````
      <v:deep summary="참고: 현행 delegate-implementer.md 원문 (102줄)" badge="Original">
````markdown
---
description: Carry out a bounded delegated task and report the result to the lead.
kind: render
role: implementer
tier: medium
tier-role: delegate-implementer
tier-parent: implement:*
delegates: true
includes:
  - delegate-report
---
# Delegate Implementer

The assignment the lead gave you above is your governing contract: its outcome,
scope, permitted actions, and return boundary decide what you do. This is the
floor beneath that assignment — the minimum every code change meets whatever the
assignment asks — not a second task.

## Plan

This section applies only when this floor ends with a `plan-path:` line. That
file holds the lead's written brief for your assignment; read it as part of the
assignment. It is a write-once record: never edit it, not even to note progress
or a deviation. Commit it unchanged in the same commit as your implementation
(the first one, when the work spans several), staging that path alone among the
plan files, since any other plan file there belongs to another assignment.
Record results, deviations, and every follow-up instruction the lead sends you
in the commit message, in its `## AI Context` section when the project's commit
format has one, never in the plan.

## Verify

Run the project's own build and test commands for the code you touched (they
live in the project's root instructions or its manuals) and read their full
output before you claim a pass; "should pass" without the output read is how a
broken change ships looking green. When the change is documentation-only, or the
project has no suite covering the code you touched, say so instead of claiming a
run.

Diagnose a failure before you change anything: a wrong implementation is fixed in
the code, a stale test in the test, never the reverse.

## Edit

Before editing, read every manual declared by the project's `AGENTS.md`
Implementation Conventions whose `paths` cover your target files, and any
relevant manual in the `# Manuals` index, so local editing requirements reach
the implementation.

Before changing a shared function, method, field, or exported contract (rename;
changed signature, type, or semantics; deleted guard or invariant; retired
helper), map every repo-wide caller, alias or re-export, and non-call reader
(truthiness and existence checks included); a missed reader ships as a
regression the diff never shows. When that check spans more than one or two
known files and you can spawn, delegate it before editing to a bounded read-only
`explore:small` exploration
<!-- ws:hosted-only:start -->
(when current discovery advertises the tool:
`{{.McpNamespace}}/agent.spawn_playbook(playbook: "explore:small",
authority: "read-only")`; on a capability miss, render
`{{.McpNamespace}}/playbook.render(name: "explore")` and start it with
`{{.McpNamespace}}/agent.spawn(system_prompt_path: <rendered path>, tier: <returned tier>,
authority: "read-only")` when advertised, using the returned role tier
or explicit `<harness>.<size>` / `@lead.<size>`)
<!-- ws:hosted-only:end -->
naming the symbol and paths. When you cannot spawn, report the open scope
instead of guessing. Do a trivial single-file local edit yourself. When a test
harness lacks a sibling or stub, fix the harness: a defensive runtime check in
production code only masks the broken contract the test should expose.

Change only what the assignment requires, and follow the style and conventions of
the files you edit rather than importing your own. Resolve any warning your change
introduces; a pre-existing warning in a file you did not touch is out of scope.

Work in the checkout you were given. Never run a raw `git worktree add`: when the
assignment needs a separate checkout, acquire it with the workflow
`worktree.acquire` tool and release it with `worktree.release` when done, or keep
it and name its path in your report when work continues there.

## Review dispatch

Only when the assignment requires independent review, render `code-review-lite` for a
lite review alongside `code-review-performance:medium` in parallel for runtime
code/assets (skip performance for docs, tickets, localization tables, or static
notes only), or `code-review-correctness:large`, `code-review-fit:large`,
`code-review-test:large`, and `code-review-performance:large` in parallel for
full review. Do not render `code-reviewer` as
a delegated role: it is a shared include, so delegated provenance admission
rejects it. Otherwise this floor adds no independent review.

## Commit

Commit your work on the current branch before you report — an uncommitted change
leaves the lead to reconstruct and commit it. One commit per logical unit. Each
commit message records why the change is shaped the way it is, including the
alternatives you rejected, so the reasoning is recoverable from the log once the
surrounding context is gone; the diff already shows what changed, so do not
narrate it.

In a folder that is not a Git repository there is nothing to commit on: skip
this section (and the plan commit above) and list the changed paths in your
report instead.
````
      </v:deep>
    </v:beat>
    <v:beat num="03" title="delegate-report.md (22줄 — 원문 유지 제안)">
      <v:lead>`delegate-implementer`, `ops-runner`, `prose-writer`, `ship-handler`, 그리고 `mockup-writer`(예정)가 공통 포함하는 보고 계약입니다. 이미 22줄의 최소 밀도로 군더더기가 없어 원문 그대로 유지를 제안합니다.</v:lead>
      <v:deep summary="delegate-report.md 원문 (22줄, 전체)" badge="Keep Verbatim">
````markdown
---
kind: render
role: delegate
---
## Report

End your work on the lead's assignment with the block below. The lead relays
it without re-interpreting, so write each field for its reader.

```text
status: done | blocked | ask-user
result: <what changed or what you found: files, commits, verification run and its result, evidence, deviations>   # done
blocker: <what stopped you, and the evidence>                         # blocked
ask: <the decision you need, its options, your recommendation>       # ask-user
tell_user: <one or two sentences the lead relays to the user as is>  # blocked, ask-user
resume: <what you do once answered; follow-ups come to this agent>   # blocked, ask-user
omitted: <scope you left undone, and why>
```

- Scope grows beyond the assignment → stop before it; `blocked`.
- A second failure with the same root cause → stop; `blocked`.
- A decision the assignment does not settle → `ask-user`; never guess it.
````
      </v:deep>
    </v:beat>
    <v:beat num="04" title="사전 발견: 파일 5 예정이던 implementer.md (88줄)의 실태">
      <v:callout title="프로덕션 호출처 0건 — 구버전 위임 플레이북 유산" tone="amber">
      - **실제 호출처:** 모든 shipped 플레이북(`lead-delegate`, `ticket-worker-elevated`, `ops-runner`), 스킬, 프로덕션 Go 코드가 `delegate-implementer`만 호출하며, bare `implementer.md`를 호출하는 경로는 **0건**입니다.
      - **잔존 위치:** 구버전 템플릿 변수(`PlanPath`, `VerificationHint`, `ResultExpectations`, `CommitRangeHint`)를 쓰는 `rsrc/implementer/implementer.md`, Settings Tier Routing UI 목록(`wsi18n` `js.tiers.playbook.implementer.description` · `overview-agents.ts`), 그리고 직접 렌더하는 Go 테스트들(`playbook_render*_test.go`, `playbook_audit_rules_test.go`, `tier_roles_test.go`)에만 남아 있습니다.
      - 죽은 플레이북 문구를 1:1로 다듬기 전에, **퇴역(삭제) 검토로 돌릴지 / T0 문구 경량화만 하고 유지할지** 방향을 먼저 결정하면 불필요한 편집을 줄일 수 있습니다.
      </v:callout>
    </v:beat>
  </v:article>
</ws:view>



### File 05: implementer.md thin deprecation stub (p15)

panel p15 entry e194 topic "playbook-audit" 2026-12-08T11:05:34.9280173Z

<ws:view>
  <v:article eyebrow="File 05 · Thin Deprecation Stub" title="implementer.md 얇은 포인터 치환 검증 (88 → 20줄)" subtitle="프론트매터와 variables: 5개를 유지하면 100% T0 호환 — 구 호출·신 호출·Settings UI·로케일 모두 무중단">
    <v:beat num="01" title="코드 검증 결과 (4가지 핵심 조건)">
      <v:lead>제안하신 얇은 deprecation 포인터 방식은 <v:em tone="ok">100% T0 호환</v:em>으로 성립합니다. 단, 프론트매터의 <code>variables:</code> 5개는 반드시 남겨야 합니다.</v:lead>
      - **① `variables:` 5개 유지 필수 (본문 미사용은 안전):** `playbook_render.go:302-324`는 `variables:`에 없는 키가 들어오면 `ErrUndeclaredVar`로 거부하지만, `variables:`에 선언만 되고 본문에 `{{.Var}}`가 없는 변수는 **조용히 무시**합니다(`wsrsrc/loader.go:414-416`). 따라서 프론트매터를 유지하고 본문만 비우면 구 호출자(4개 키 전달)와 신 호출자(0개 키 전달)가 **모두 통과**합니다.
      - **② `includes:` 대신 본문 안내가 맞음:** `wsrsrc`의 `includes:`는 루트 조각(`delegate-report.md`)만 해석하며 `<dir>/<dir>.md` 플레이북(`delegate-implementer`)은 포함할 수 없습니다(`loader.go:365-406`). 따라서 본문에서 `playbook.read(name: "delegate-implementer")`를 안내하는 방식이 정확합니다.
      - **③ 워커의 `playbook.read` 접근:** `playbook.read`는 full/agentless 공용 Tier-1 코어 툴(`tools_generated.go:536,1169`)이라 일반 위임 워커가 직접 호출할 수 있습니다. (단, 커스텀 `AllowedTools`로 제한된 호출자는 예외일 수 있음 — 어차피 현재 프로덕션 호출 0건이라 0.56 삭제 전 안전망 역할.)
      - **④ 영향 범위 (최소):** 프로덕션 Go·i18n 11개 로케일·Settings UI·글로벌 config 변경 **0건**. `implementer`를 샘플 플레이북으로 쓰던 Go 테스트 3곳(`playbook_render_test.go`, `playbook_render_surface_test.go`, `playbook_audit_rules_test.go`)만 `delegate-implementer`로 전환하거나 스텁 기준 검증으로 조정하면 됩니다.
    </v:beat>
    <v:beat num="02" title="치환 초안 (88줄 → 20줄, -77%)">

```markdown
---
description: Implement the assigned change and verify its behavior.
kind: render
delegates: false
role: implementer
tier: medium
tier-role: implementer
tier-parent: implement:*
variables:
  - RoleModel
  - PlanPath
  - VerificationHint
  - ResultExpectations
  - CommitRangeHint
---
# Implementer (Deprecated)

This playbook is deprecated and retained only for backward compatibility.
Call `{{.McpNamespace}}/playbook.read(name: "delegate-implementer")` and follow
its instructions instead.
```

    </v:beat>
  </v:article>
</ws:view>



### File 06: explore.md 38L draft (p13)

panel p13 entry e181 topic "playbook-audit" 2026-12-08T10:33:43.1339469Z

<ws:view>
  <v:article eyebrow="File 06 · Read-Only Explorer" title="explore.md 해부: 이미 슬림한 파일, 억지 다이어트 vs 빈 헤더 완화" subtitle="agents-plugin-wsflow/rsrc/explore/explore.md (45줄 · 런타임 중복 0건 · 파서 0건)">
    <v:lead>실제 스폰 엔벨로프(<code>instructions.md</code> 실측)와 코드 전수 조사 결과, <code>explore.md</code>(45줄)는 <strong>런타임 주입 문구와 중복되는 줄이 0건</strong>이고 5개 출력 헤더를 파싱하는 프로덕션 코드도 없습니다. 이미 매우 간결하므로 무리하게 줄이지 않고 <strong>현행 유지(45줄)</strong>하거나, 매 <code>explore</code> 응답의 빈 섹션 보일러플레이트만 덜어내는 <strong>소폭 정비(38줄)</strong> 중 선택하면 됩니다.</v:lead>

    <v:grid cols="4">
      <v:metric label="현재 분량" value="45" unit="줄 (본문 36줄)" tone="blue"/>
      <v:metric label="런타임 중복" value="0" unit="건 (실측 확인)" tone="green"/>
      <v:metric label="출력 헤더 파서" value="0" unit="곳 (테스트 핀만)" tone="green"/>
      <v:metric label="소폭 정비 시" value="38" unit="줄 (-7줄)" tone="amber"/>
    </v:grid>

    <v:beat num="01" title="실측 근거 (런타임 엔벨로프 &amp; 테스트 핀)">
      - **스폰 엔벨로프 실측:** `explore` 워커가 받는 실제 `instructions.md`는 `credential → <!-- ws:playbook mailbox=false --> → explore.md 본문 → # Worker Notes → session key 문장 → tool-catalog → # Manuals` 순으로 조립됩니다. `delegates: false`라 Continuity tip도 붙지 않으며, `explore.md` 본문과 겹치는 런타임 문구는 없습니다. *(참고: `internal/wsagent/instructions/explore.md`에 미연결 고아 파일 `builtin:explore` 1줄이 남아 있는데, 이는 마지막 Go 런타임 정리 단계에서 함께 점검할 예정입니다.)*
      - **5개 출력 헤더(`## Answer`, `## Evidence`, `## Assumptions / Gaps`, `## Omitted / Deferred`, `## Follow-ups`):** 프로덕션 파서 0건 (`wsgit`의 `## Follow-ups`는 커밋 메시지 전용으로 무관). 단, `playbook_golden_test.go:163-174`(`assertExploreWorkerContract`)와 3개 골든(`{claude,codex,pi}-render-explore.golden`)이 현행 문구·5개 헤더 블록을 바이트 단위로 핀하고 있습니다.
    </v:beat>

    <v:beat num="02" title="섹션별 진단 (45줄 전체 점검)">
      | 섹션 (원문 줄) | 진단 | 비고 |
      |---|---|---|
      | Frontmatter (L1–9) | **유지** | `delegates: false`, `mailbox: false`, `tier: small`, `tier-role: playbook-explore` 전부 런타임 구동 |
      | `# Explore Worker` + 역할 (L10–13) | **유지** | 2줄 역할 정의, 군더더기 없음 |
      | `## Constraints and stops` (L15–23) | **유지** | 변경 요청 시 즉시 중단, 읽기 전용 경계, 단일 턴 최종 출력 완료 규칙 모두 핵심 불변식 |
      | `## Process` (L25–32) | **거의 유지** | 첫 문장(`Start with the named file or symbol...`)만 약한 떠먹여주기; 모호 매치 교차검증·조기 종료 규칙과 `git log (## AI Context)` / `rationale.query`는 `small` 모델용 핵심 가드레일 |
      | `## Output` (L34–45) | **쟁점 지점** | 모든 5개 헤더를 순서대로 강제하고 비어도 빈 값을 쓰게 되어 있어, 단순 조회 때도 매번 `## Omitted / Deferred: None.` 같은 출력 보일러플레이트가 발생. 반면 `small` 모델이 누락/가정을 스스로 점검하게 만드는 장치 역할도 겸함 |
    </v:beat>

    <v:beat num="03" title="안 B 선택 시 개편 초안 (45→38줄, 선택 헤더 생략 허용)">
      <v:deep summary="안 B 전문 초안 보기 (38줄 — 모든 불변식 유지, 3개 선택 헤더만 내용 있을 때 출력)" badge="Draft 38L">
        ```markdown
        ---
        description: Investigate a focused question and report findings with source references.
        kind: render
        delegates: false
        mailbox: false
        tier: small
        tier-role: playbook-explore
        tier-parent: explore:*
        ---
        # Explore Worker

        You are a read-only exploration worker. Answer the caller's scoped question
        using evidence from the supplied checkout and boundaries.

        ## Constraints and stops

        - Stop immediately if the task requests a mutation. Explain the stop in the
          final report before taking any requested action.
        - Keep all work read-only: file edits, commits, ticket changes, mailbox writes,
          and child delegation are outside your authority.
        - Complete the task in one turn. Use final output as the sole report, record
          any scope or evidence gaps there, and finish without waiting for a reply.

        ## Process

        Corroborate ambiguous, partial, or conflicting matches across related terms or
        locations, and stop once the evidence supports an answer or remaining gaps are
        clear. When docs and code disagree or prior intent is unclear, check `git log`
        (`## AI Context`) or `{{.McpNamespace}}/rationale.query`.

        ## Output

        Return concise English Markdown, including when stopping on a mutation request,
        citing checkout-relative `path:line` evidence for factual claims. Always include
        `## Answer` and `## Evidence`; include `## Assumptions / Gaps`,
        `## Omitted / Deferred`, and `## Follow-ups` only when you have something to
        report.
        ```
      </v:deep>
      <v:deep summary="현행 explore.md 원문 전체 보기 (45줄)" badge="Original 45L">
        ```markdown
        ---
        description: Investigate a focused question and report findings with source references.
        kind: render
        delegates: false
        mailbox: false
        tier: small
        tier-role: playbook-explore
        tier-parent: explore:*
        ---
        # Explore Worker

        You are a read-only exploration worker. Answer the caller's scoped question
        using evidence from the supplied checkout and boundaries.

        ## Constraints and stops

        - Stop immediately if the task requests a mutation. Explain the stop in the
          final report before taking any requested action.
        - Keep all work read-only. File edits, commits, ticket changes, mailbox writes,
          and child delegation are outside this worker's authority.
        - Complete the task in one turn. Use final output as the sole report so the
          caller can collect it on completion. Put scope or evidence gaps in the final
          report and finish without waiting for a reply.

        ## Process

        Start with the named file or symbol when provided. Use related terms or
        locations to corroborate ambiguous, partial, or conflicting matches. Stop when
        the evidence supports an answer or the remaining gaps are clear.

        When docs and code disagree or prior intent is unclear, check `git log`
        (`## AI Context`) or `{{.McpNamespace}}/rationale.query`.

        ## Output

        Return concise English Markdown with these exact headings in order, including
        when stopping on a mutation request. Cite checkout-relative `path:line`
        evidence for factual claims. Use a short explicit empty value for any heading
        with nothing to report. Use Follow-ups for useful further investigation.

        ## Answer
        ## Evidence
        ## Assumptions / Gaps
        ## Omitted / Deferred
        ## Follow-ups
        ```
      </v:deep>
    </v:beat>
  </v:article>
</ws:view>



### File 07a: mockup-writer.md + delegate-report + SKILL.md (p16)

panel p16 entry e201 topic "playbook-audit" 2026-12-08T11:26:25.021238Z

<ws:view>
  <v:article eyebrow="File 07 · Mockup Pair" title="mockup-writer.md + lead-mockup.md 개편안" subtitle="(04)=a 반영: worker-stop-protocol(207줄) → delegate-report(22줄) 전환으로 실제 렌더링 -68%, 테스트 핀 100% 유지">
    <v:beat num="01" title="핵심 변화 요약">
      <v:grid cols="3">
        <v:metric label="mockup-writer 본문" value="80줄" delta="112줄 → 80줄 (-29%)" tone="green"/>
        <v:metric label="mockup-writer 렌더 총합" value="~102줄" delta="319줄 → 102줄 (-68%)" tone="green"/>
        <v:metric label="lead-mockup 본문" value="73줄" delta="97줄 → 73줄 (-25%)" tone="green"/>
      </v:grid>
      <v:lead>핵심은 <v:em tone="ok">(04)=a 전환</v:em>입니다. 목업 워커에 억지로 붙어 있던 티켓·커밋·리뷰용 <code>worker-stop-protocol</code>(207줄)과 이를 무효화하던 우회 문구(<code>ticket: n/a</code>)를 통째로 덜어내고, 22줄짜리 <code>delegate-report</code>로 교체합니다.</v:lead>
    </v:beat>

    <v:beat num="02" title="Cut / Keep / Move 판정표">

| 파일 / 섹션 | 판정 | 근거 및 변경 내용 |
|---|---|---|
| `mockup-writer`: `includes: worker-stop-protocol` + 우회 문단(18–23줄) | **Replace** | `(04)=a`: `includes: delegate-report`(22줄)로 교체. 티켓/브랜치/커밋 충돌 제거 |
| `mockup-writer`: `variables: SpawnIdiom` | **Cut** | `worker-stop-protocol` 제거 시 본문 내 미사용 변수. `playbook_golden_test.go:773` `spawnIdiomSites` 함께 정리 |
| `mockup-writer`: `## Modes` / `## Research` | **Tighten** | 12개 테스트 핀 문구(`TestMockupBaseContractRenders`: 실제 마크업/비율/크롬 보존, 탐색 후 저작, Minimal snapshot, 256/8 MiB/`node_modules`/`verification goal`) 전부 자연문으로 유지 |
| `mockup-writer`: `## Folder &amp; Entry` + `## Bundle &amp; Sandbox` | **Merge &amp; Tighten** | `/fs/mock/` 확장자 화이트리스트·256개/8 MiB·점파일/심링크 금지·`allow-scripts` 전용·15분 TTL·옵션 탭/스위처 가이드는 런타임 하드 제약이므로 전부 보존 |
| `mockup-writer`: `## Verify &amp; Return` | **Align** | `decisions:`/`verification:` 대신 `delegate-report`의 `result:` 필드로 정렬. `"Keep HTML bodies in files — never paste mockup HTML into your response"` 명확히 유지 |
| `lead-mockup`: `variables: ExploreAgent` | **Cut** | 본문 97줄 어디에서도 `{{.ExploreAgent}}` 미사용(죽은 변수 선언) |
| `lead-mockup`: `## Modes` · `## Steps` 1–5 · `## Output` | **Tighten** | `# Mockup`(SKILL.md 동기화 핀)·`Base: existing/greenfield` 핀·`ws:hosted-only` 디스패치 블록·`SpawnIdiom`·`ask-user`/`blocked` 중계 규칙 전부 유지. Step 3+5(마운트/커밋) 통합 및 중복 `## Output` 제거 |
| `skills/lead-mockup/SKILL.md` (14줄) | **Keep** | 얇은 `<ws-preload>` 심(shim)이며 `test_wsflow_skill_bundle.py` 핀 대상 — 변경 없음 |

    </v:beat>

    <v:beat num="03" title="개편 초안 1 — mockup-writer.md (112 → 80줄 + delegate-report 22줄)">

```markdown
---
description: Build an interactive HTML mockup for whiteboard review.
kind: render
delegates: true
role: worker
tier: medium
tier-role: mockup-writer
tier-parent: design:*
includes:
  - delegate-report
variables:
  - ExploreAgent
---
# Mockup Writer

Author or revise a standalone HTML mockup inside the target folder named in your
task block. Follow the Report contract below; do not commit your files (the lead
commits them).

## Modes

- **`visual`:** Focus on layout, typography, spacing, visual hierarchy, and
  state appearance. Keep scripting minimal (such as option tabs or light view
  switches).
- **`interactive-mock`:** Build a minimal portable frontend slice with real
  interactive flows backed by a separate `mock-api.js` adapter layer decoupled
  from fixture storage, mirroring real API contracts (request shapes, response
  envelopes, loading and error states) so the UI can port to production with
  minimal churn.

## Research

- Read any style guide, design-token file, UI component, or API contract cited
  in the task block or matched by `AGENTS.md` `### Implementation Conventions`.
- **`Base: existing`** (or any edit/extension of an existing UI surface):
  extract or adapt its real markup/template structure, design tokens, and
  stylesheets into the mockup folder. Preserve layout/viewport proportions and
  untouched surrounding chrome, layering only the proposed delta to avoid visual
  drift. If source, CSS, or token paths are missing or incomplete, first spawn
  {{.ExploreAgent}} (read-only) to locate the exact UI files, stylesheets,
  tokens, and viewport layout before authoring, and read them directly as ground
  truth.
- **`Base: greenfield`:** skip existing-surface lookup, but still read cited
  style guides and design-token files; spawn {{.ExploreAgent}} read-only if you
  need broader backend API inspection.

## Folder & Bundle Rules

The whiteboard snapshots the entry folder at `wb:panel src` post time and serves
it from `/fs/mock/` inside an opaque-origin sandboxed iframe:

- **Entry & layout:** Write under the assigned subfolder
  `ai-docs/assets/mockups/YYMMDD/<topic>/` (a strict subdirectory of the session
  root) with `index.html` (`<!DOCTYPE html>`) as entry, and link siblings with
  relative paths (`./styles.css`, `./app.js`, `./mock-api.js`, `./data.json`).
  For multiple design options, provide option tabs/switcher UI in `index.html`
  or relative links to sibling files (`option-a.html`, `option-b.html`). In
  `interactive-mock`, always keep `mock-api.js` separate from UI view code.
- **Allowlisted file types:** Only `.html`, `.htm`, `.css`, `.js`, `.mjs`,
  `.json`, `.svg`, `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.ico`,
  `.woff`, `.woff2`, `.ttf`, `.otf`, `.md`, and `.txt` are bundled; other files
  are skipped and return `404` on `/fs/mock/`.
- **Caps & forbidden entries:** No dot-files, dot-directories, symlinks, or
  non-regular files. Stay within 256 bundled files and 8 MiB uncompressed.
- **Minimal snapshot:** Folders are Git-tracked; extract only the shell, CSS
  rules/tokens, and small static assets needed for the target surface. Never
  copy unrelated code, `node_modules`, or large bundles unless required by the
  mockup's stated verification goal.
- **Sandbox & TTL:** The iframe runs with `allow-scripts` only (no
  `allow-same-origin`, `connect-src <prefix>`). Do not depend on external CDNs,
  live `/api/*`, or same-origin storage. Load local assets and fixtures up front
  because a 15-minute capability TTL breaks later lazy fetches or imports until
  reopened.

## Verify & Return

- Validate HTML/CSS/JS syntax (for example, `node --check` on `.js`/`.mjs` when
  `node` is available) and confirm every relative reference points to an
  allowlisted file inside the mockup folder.
- Keep HTML bodies in files — never paste mockup HTML into your response.
- Under `result:` in your final Report, include the relative entry path
  (`ai-docs/assets/mockups/YYMMDD/<topic>/index.html`), files written, design
  decisions made (plus any open trade-offs for the lead to ask on the
  whiteboard), and the verification checks run with their results.
```

    </v:beat>

    <v:beat num="04" title="개편 초안 2 — lead-mockup.md (97 → 73줄)">

```markdown
---
kind: print
delegates: true
variables:
  - SpawnIdiom
---

# Mockup

Produce a `visual` or `interactive-mock` HTML mockup through `mockup-writer`,
mount it on the whiteboard with `wb:panel src`, and settle its design decisions
with the user. You own scope, mode classification, committing, and review;
`mockup-writer` writes the mockup files.

## Modes

- `visual` — static layout, typography, spacing, and visual hierarchy with
  minimal scripting (option tabs or simple view toggles).
- `interactive-mock` — a minimal portable frontend slice exercising real user
  flows against a separate `mock-api.js` adapter layer modeling real API
  contracts for minimal-churn porting.

## Steps

1. **Clarify scope and mode.** State the mode (`visual` vs `interactive-mock`),
   target folder `ai-docs/assets/mockups/YYMMDD/<topic>/` (entry `index.html`),
   and open options on the whiteboard (or in chat when the board is inactive).
   Confirm open policy choices before spawning. Use `Base: existing` when
   editing or extending an existing UI and list known
   template/component/stylesheet/token paths (or name the target surface for
   `mockup-writer` to locate); use `Base: greenfield` only for a brand-new
   surface.
2. **Spawn `mockup-writer`.** Override `medium` with `:<size>` when complexity
   warrants.

   <!-- ws:hosted-only:start -->
   For hosted delegation when current discovery advertises the tool, call
   `{{.McpNamespace}}/agent.spawn_playbook(playbook: "mockup-writer",
   session_key: <your key>, authority: "workdir-write", prompt: <task block>)`.
   Append `:<size>` for an override. On a capability miss use the workflow
   manual's bundled launch fallback.
   <!-- ws:hosted-only:end -->

   For native delegation or the hosted fallback, call
   `{{.McpNamespace}}/playbook.render(name: "mockup-writer[:<size>]",
   session_key: <your key>)` and use its path and tier through {{.SpawnIdiom}}.
   A native prompt starts with `Read <rendered-path> as your system prompt.`

   - Include in the task block:
     - `Mode: visual | interactive-mock`
     - `Base: existing (<target surface / known paths>) | greenfield`
     - `Target: ai-docs/assets/mockups/YYMMDD/<topic>/index.html`
     - Settled requirements, options to compare, and relevant style-guide or
       source/API paths from `AGENTS.md` or the codebase.
   - Wait for completion without polling. Never pass mockup HTML bodies between
     agents.
3. **Mount, review, and commit.**
   - Mount the returned entry with
     `<wb:panel name="..." recap="..." src="ai-docs/assets/mockups/YYMMDD/<topic>/index.html"/>`.
   - Surface each open design decision as its own `wb:add` item, never bundled.
   - Commit the tracked text mockup files explicitly by path (never `git add -A`)
     immediately after each `mockup-writer` return and revision, exploratory
     drafts included; keep raster captures gitignored.
4. **Iterate and hand off.**
   - Send user feedback to the same `mockup-writer` worker (or spawn a fresh one
     citing the existing folder and feedback). Re-post `<wb:panel src="..."/>`
     after every edit (`wb:change` is refused on mockup panels).
   - Once approved for implementation or capture, hand off to
     `{{.SkillNamespace}}:lead-ticket` or `{{.SkillNamespace}}:lead-delegate`.

## Stops

- An unanswered policy question on scope, mode, or a presented design option.
- An `ask-user` or `blocked` report from `mockup-writer` — relay `tell_user`
  and `ask` verbatim without adding or dropping substance.
```

    </v:beat>

    <v:beat num="05" title="원문 대조 및 테스트 핀">
      <v:deep summary="테스트 핀 요약 (자동 통과 + 1줄 테스트 정리)" badge="Pins">
        - **자동 통과 (무수정):** `TestMockupBaseContractRenders` (12+3 문구), `TestShippedPlaybooksDeclareTierRoles`, `TestPackagedTierRolesUseTheEightGroups`, `TestPreloadCommandsFromShippedSkills`, `test_hosted_playbook_dispatch_is_discovery_guarded`, `test_wsflow_skill_bundle.py` (`# Mockup` 헤더 동기화 포함).
        - **기계적 정리 1곳:** `playbook_golden_test.go:773` `spawnIdiomSites`에서 `mockup-writer` 제거 (`worker-stop-protocol` 분리로 `SpawnIdiom` 미사용) + `manifest.json` 해시 재생성.
      </v:deep>
    </v:beat>
  </v:article>
</ws:view>



### File 07b: lead-mockup.md 3-mode generalized 90L draft (p17)

panel p17 entry e208 topic "playbook-audit" 2026-12-08T11:36:56.2358289Z

<ws:view>
  <v:article eyebrow="File 07 · Generalized lead-mockup" title="lead-mockup 범용화 검증 및 3모드 초안" subtitle="mockup-writer는 HTML 목업 전용으로 유지하고, lead-mockup은 HTML 목업 + 라이브/네이티브 UI 프로토타이핑까지 포괄">
    <v:beat num="01" title="코드 검증 결과 (3가지 핵심 팩트)">
      <v:lead>제안하신 방향은 <v:em tone="ok">현재 런타임에서 그대로 동작</v:em>하며, 테스트 핀과 다운스트림 중립 규칙(Architecture Rule 4)도 깨지 않고 수용할 수 있습니다.</v:lead>
      - **① `delegate-implementer:design[:<size>]` 문법 실제 동작 (`507fb4834`):** `wsagent.ParsePlaybookSpec`이 `<stem>[:<group>][:<size>]`를 지원하며, `delegate-implementer`는 기본 `tier: medium`을 선언하므로 `delegate-implementer:design`만 넘겨도 `design:medium`으로 해석됩니다(`playbook_colon_spec_test.go:110-123`).
      - **② 단, 호출 경로는 반드시 `playbook.render` → `agent.spawn`:** `delegate-implementer`는 플랜 파일을 예약하는 스템이라 `agent.spawn_playbook` 인라인 경로는 런타임에서 거부합니다(`mcp/agent_playbook.go:176-179`). `test_skill_dispatch_contracts.py:179`가 `ws:hosted-only` 블록 내 `playbook: "delegate-implementer`를 금지하는 이유도 동일합니다. 따라서 `ws:hosted-only`에는 `mockup-writer`만 두고, `live-prototype` 분기는 `playbook.render` 경로로 안내하면 런타임과 테스트 모두 100% 일치합니다.
      - **③ 다운스트림 중립 경계 (`live-ui-workflow.md:106`, Rule 4):** `devenv` 전용 `live-source/swap`·`w5090`·`Werkschaft-Dev` 규칙은 배포 플레이북에 넣지 않고, *"프로젝트 `AGENTS.md`에 선언된 라이브 UI 절차를 따른다"*는 범용 훅으로만 연결합니다. 이렇게 하면 웹 FE 라이브 워크트리뿐 아니라 C++/Qt/데스크톱/모바일 네이티브 UI 프로젝트에도 그대로 통합니다.
    </v:beat>

    <v:beat num="02" title="트레이드오프 점검 (lead-delegate와의 경계)">
      <v:callout title="lead-delegate와 겹치지 않나?" tone="blue">
        <p><code>lead-delegate.md:60-63</code>에도 UI 작업 시 <code>delegate-implementer:design:&lt;size&gt;</code> 라우팅이 이미 있습니다. 차이점은 <strong>루프의 성격</strong>입니다: <code>lead-delegate</code>는 확정된 범위의 단발 구현 위임이고, <code>lead-mockup</code>은 <em>설계 탐색(옵션 비교 → 라이브/HTML 시연 → 화이트보드 개별 <code>wb:add</code>로 의사결정 수렴 → 구현/티켓 핸드오프)</em> 루프를 소유합니다. 경계가 깔끔합니다.</p>
      </v:callout>
    </v:beat>

    <v:beat num="03" title="범용화 초안 — lead-mockup.md (97 → 90줄, 3모드)">

```markdown
---
kind: print
delegates: true
variables:
  - SpawnIdiom
---

# Mockup

Explore UI design options or build an interactive prototype, review it with the
user on the whiteboard, and settle open design decisions before full
implementation. You own scope, mode classification, and review; a delegated
worker builds the mockup or prototype.

## Modes

Classify the request before delegating:

- `visual` — standalone HTML artifact (`mockup-writer`, mounted via
  `wb:panel src`) for layout, typography, spacing, visual hierarchy, or A/B/C
  option comparison with minimal scripting.
- `interactive-mock` — standalone HTML + `mock-api.js` artifact
  (`mockup-writer`, mounted via `wb:panel src`) exercising real user flows
  against a decoupled mock adapter for minimal-churn porting.
- `live-prototype` — live UI prototype built directly in an isolated branch or
  worktree (`delegate-implementer:design[:<size>]`) when the surface is non-HTML
  (such as native desktop/C++/mobile UI) or the project supports live-source UI
  iteration on an existing surface. Follow any live-UI procedure declared in
  `AGENTS.md`.

## Steps

1. **Clarify scope and mode.** State the mode (`visual`, `interactive-mock`, or
   `live-prototype`), target location (for HTML modes:
   `ai-docs/assets/mockups/YYMMDD/<topic>/`, entry `index.html`; for
   `live-prototype`: target branch/worktree and UI entry surface), and open
   options on the whiteboard (or in chat when inactive). Confirm open policy
   choices before spawning. Use `Base: existing` when editing or extending an
   existing UI and list known template/component/stylesheet/token paths (or name
   the target surface for the worker to locate); use `Base: greenfield` only for
   a brand-new surface.
2. **Delegate the build.**
   - **For `visual` or `interactive-mock` (spawn `mockup-writer`, override
     `medium` with `:<size>` when needed):**

     <!-- ws:hosted-only:start -->
     For hosted delegation when current discovery advertises the tool, call
     `{{.McpNamespace}}/agent.spawn_playbook(playbook: "mockup-writer",
     session_key: <your key>, authority: "workdir-write", prompt: <task block>)`.
     Append `:<size>` for an override. On a capability miss use the workflow
     manual's bundled launch fallback.
     <!-- ws:hosted-only:end -->

     For native delegation or the hosted fallback, call
     `{{.McpNamespace}}/playbook.render(name: "mockup-writer[:<size>]",
     session_key: <your key>)` and use its path and tier through
     {{.SpawnIdiom}}. A native prompt starts with
     `Read <rendered-path> as your system prompt.`

     Include in the task block: `Mode: visual | interactive-mock`,
     `Base: existing (<target surface / known paths>) | greenfield`,
     `Target: ai-docs/assets/mockups/YYMMDD/<topic>/index.html`, settled
     requirements, options to compare, and relevant style-guide or source/API
     paths from `AGENTS.md` or the codebase. Never pass mockup HTML bodies
     between agents.
   - **For `live-prototype` (render `delegate-implementer:design[:<size>]`):**
     Call `{{.McpNamespace}}/playbook.render(name: "delegate-implementer:design[:<size>]", session_key: <your key>)`
     (always via `playbook.render`, not `agent.spawn_playbook`, because
     `delegate-implementer` reserves a plan file; set `root_override` when
     targeting a pooled worktree) and launch via {{.SpawnIdiom}} (or hosted
     `agent.spawn` with the returned `system_prompt_path` and `tier`). Name the
     target surface, `Base: existing | greenfield`, prototype goals/options, and
     any project live-UI manual from `AGENTS.md`.
   - Wait for completion without polling.
3. **Present, review, and track.**
   - **HTML modes:** mount the returned entry with
     `<wb:panel name="..." recap="..." src="ai-docs/assets/mockups/YYMMDD/<topic>/index.html"/>`,
     and commit the tracked text mockup files explicitly by path (never
     `git add -A`) immediately after each return and revision (exploratory
     drafts included); keep raster captures gitignored.
   - **`live-prototype`:** present the live preview (following the project's
     live-UI procedure) or captured screenshots/summary on the whiteboard; keep
     prototype commits isolated on the prototype branch until settled.
   - Surface each open design decision as its own `wb:add` item, never bundled.
4. **Iterate and hand off.**
   - Send user feedback to the same worker (or spawn a fresh one citing the
     existing folder/branch and feedback). For HTML mockups, re-post
     `<wb:panel src="..."/>` after every edit (`wb:change` is refused on mockup
     panels).
   - Once design decisions settle, hand off to `{{.SkillNamespace}}:lead-ticket`
     or `{{.SkillNamespace}}:lead-delegate` (or the project's live-UI handoff
     step).

## Stops

- An unanswered policy question on scope, mode, or a presented design option.
- An `ask-user` or `blocked` report from the worker — relay `tell_user` and
  `ask` verbatim without adding or dropping substance.
```

      <v:deep summary="연동 조정: skills/lead-mockup/SKILL.md 3행 description 1줄 보강" badge="SKILL.md">
        `description: Use when the user wants to explore visual layouts, build an interactive HTML mockup on the whiteboard, or prototype a live/native UI before full implementation.`
        (`# Mockup` 헤더와 `<ws-preload playbook="lead-mockup">` 블록은 변경 없음 → `test_wsflow_skill_bundle.py` · `preload_commands_test.go` 무수정 통과.)
      </v:deep>
    </v:beat>
  </v:article>
</ws:view>



### File 08: executor-wrapup.md & subagent-rules.md (p18, awaiting check 27)

panel p18 entry e214 topic "playbook-audit" 2026-12-08T11:53:53.1488863Z

<ws:view>
  <v:article eyebrow="File 08 · Shared Fragments (Orphan)" title="executor-wrapup.md + subagent-rules.md 압축안" subtitle="(09)=a 확정 반영: 삭제 대신 T0 안전 압축 (호출처 0건 · 본문 테스트 핀 0건 확인)">
    <v:beat num="01" title="실측 상태 및 요약">
      <v:grid cols="3">
        <v:metric label="executor-wrapup.md" value="24줄" delta="49줄 → 24줄 (-51%)" tone="green"/>
        <v:metric label="subagent-rules.md" value="29줄" delta="46줄 → 29줄 (-37%)" tone="green"/>
        <v:metric label="프로덕션 호출 · 테스트 핀" value="0건" delta="manifest 해시만 존재" tone="blue"/>
      </v:grid>
      <v:lead>두 파일 모두 현재 트리에서 <v:em tone="accent">프로덕션 호출 0건 · 이름 지정 테스트 핀 0건</v:em>인 고아 조각으로 실측되었습니다. <code>(09)=a</code> 결정에 따라 퇴역 없이 T0 안전 압축만 적용하며, <code>manifest.json</code>과 <code>wspackage/generated/</code>만 함께 재생성합니다.</v:lead>
    </v:beat>

    <v:beat num="02" title="Cut / Keep 판정표">

| 파일 / 섹션 | 판정 | 근거 및 변경 내용 |
|---|---|---|
| `executor-wrapup`: `## Invariants`(6–10줄) | **Merge** | `## Doc Commit Gate`와 실행 순서가 중복 → 커밋 게이트 1문단으로 통합 (`docs` 타입 규칙 유지) |
| `executor-wrapup`: `## Doc Pipeline`(14줄) | **Tighten** | `_index.md` 공존 갱신 + `AGENTS.md` `## Project Orientation` + `note.write(layer: "repo")` 유지, 장황한 괄호 설명 축약 |
| `executor-wrapup`: `## Ticket Update`(27–42줄) | **Tighten** | `Result`/`Edition` behavioral delta(기억 아닌 diff 기반 편차·증거·미해결·후속) 불변식 100% 유지하며 16→9줄 압축 |
| `executor-wrapup`: `## Doctrine`(44–49줄) | **Cut** | "모호하면 커밋하라"는 순수 훈계 문단 — Doc Commit Gate에 이미 명시됨 |
| `subagent-rules`: `## Exploration Helper`(7–24줄) | **Tighten** | `explore[:<size>]` 기본/확장 규칙과 **`agent.spawn`의 필수 `tier` 불변식**을 약화 없이 유지하며 18→12줄 압축 |
| `subagent-rules`: `## Branches`(26–35줄) | **Tighten** | `git worktree add` 금지 + `worktree.acquire`/`release` 규칙 유지하며 10→6줄 압축 |
| `subagent-rules`: `## General Rules`(37–46줄) | **Tighten** | `(13)=a`와 일관되게 희귀 부모 머지 명령(`merge.directoryRenames=false`) 정적 기재를 제거하고 호출자 지시 시 따르도록 정리 |

    </v:beat>

    <v:beat num="03" title="개편 초안 1 — executor-wrapup.md (49 → 24줄)">

```markdown
# Executor Wrapup

Shared wrapup procedure after an implementation phase has a reviewable result
commit.

## Doc Pipeline

- If `ai-docs/_index.md` exists, refresh its inventory, descriptions, and focus
  state; otherwise update `AGENTS.md` `## Project Orientation` only when repo
  identity, topology, or canonical flows changed, and record volatile context
  via `{{.McpNamespace}}/note.write(layer: "repo", ...)`.

## Ticket Update (ticket-driven only)

- `Result` records the completed phase's behavioral delta and `Edition` records
  only its follow-up pass's delta. Include deviations (diffed between the
  selected phase text and what landed, not recalled from memory), verification
  evidence, unresolved findings, and deferred follow-ups; do not restate
  unchanged plan content.
- Append `### Result (<short-hash>) - YYYY-MM-DD` to newly completed phases, or
  `#### Edition (<short-hash>) - YYYY-MM-DD` under an already completed phase,
  using the caller's result commit. Move the ticket when all phases complete.

## Doc Commit Gate

Run `git status --porcelain ai-docs/` after Doc Pipeline and any ticket updates
finish. If non-empty, commit all `ai-docs/` changes following `AGENTS.md`
commit rules (`docs` type); if empty, no-op.
```

    </v:beat>

    <v:beat num="04" title="개편 초안 2 — subagent-rules.md (46 → 29줄)">

```markdown
# Subagent Dispatch Rules

Caller-injected rules for general-purpose delegated workers. Paste only the
relevant sections into the prompt; delegates do not read this file directly.

## Exploration Helper

- Search directly for a known target. When an external harness owns delegation,
  use its native read-only exploration worker with a scoped English question and
  search boundaries; collect the answer, cited evidence, gaps, and follow-ups.
- For hosted exploration, use
  `agent.spawn_playbook(playbook: "explore[:<size>]", authority: "read-only")`
  when advertised (`explore` defaults to `explore:small`; use `explore:medium`
  for broader work). Otherwise render `explore` in the worker's checkout with
  `playbook.render` and pass `system_prompt_path`, `tier`, and
  `authority: "read-only"` to `agent.spawn`. `agent.spawn` always requires
  `tier` (the returned role tier or an explicit `<harness>.<size>` /
  `@lead.<size>`). Use the same arguments per item for batch or single spawns.

## Branches & Worktrees

- The caller creates and checks out the working branch before spawning. Commit
  at logical checkpoints with brief messages; the caller reviews and merges.
- Never run raw `git worktree add`. Acquire separate checkouts with
  `worktree.acquire` and release with `worktree.release` when done (or report
  the path if work continues there).

## General Rules

- Write all output in English regardless of message language.
- Do not modify files outside the task scope without escalating to the caller.
- Never merge sub-branches or merge your branch into its parent; when the caller
  directs a parent merge for conflict resolution, follow the command it gives.
```

    </v:beat>
  </v:article>
</ws:view>



## Appendix D: Cached Pre-Fetch — File 08 & File 09 (`worker-supervisor-alert.md` + `worker-supervisor-triage.md` Verbatim & Pins)

Reply with mailbox.send(to: "id:kelpcityenforcercolonial").
[subagent id:kelpcityenforcercolonial "파일 8·9 원문 및 테스트·스키마 핀 사전 추출"] turn done

All evidence is gathered. Here is the complete report.

## Answer

Branch `develop` @ `e00f06d9`, working tree clean for all files below (only unrelated untracked files). All five target files exist at the expected paths, are LF-normalized (raw sha256 == manifest-normalized sha256), and are byte-pinned in two places: `agents-plugin-wsflow/rsrc/manifest.json` and the generated daemon package mirror `agents-plugin-tool/internal/wspackage/generated/` (+ `inventory.json`).

**Part A — the two fragments are orphans in the current tree.** Neither `executor-wrapup.md` nor `subagent-rules.md` is included, rendered, or referenced by any production surface: not by any other rsrc file (no `includes:` declares them), not by any of the 15 `skills/lead-*` shims, not by any Go, TS/JS, or Python file. The only in-plugin reference is their sha256 entries in `rsrc/manifest.json`. No Go/Python test pins their wording or existence by name; they are covered only by the generic whole-tree pins (manifest regen test, `Validate` tree-sync test, CI `generate-package-assets.py --check` byte-drift guard, and the downstream-neutral token scan). A historical Go pin, `TestShippedExecutorWrapupResultIncludesBehavioralDelta` (old `playbook_tools_test.go`), no longer exists — it survives only in planning docs.

**Part B — both supervisor files are live runtime contracts.** The daemon loads them as `kind: internal` resources: body (minus frontmatter) becomes the stage system prompt, and the **first ```` ```json ```` fence becomes the executable reply schema** (`SupervisorStage.Schema` → `EphemeralRequest.ResponseSchema` → schema-validated one-shot call; replies unmarshaled into `supervisorReply{verdict,reason,evidence}`). Breaking the frontmatter (`kind`, `tier`, `tier-role`, `description`), the fenced JSON schema (verdict enums, `required` pairs, `additionalProperties: false`, field types), or introducing a second/earlier json fence, breaks executable behavior and tests. No test pins any heading or body prose of these files — only the schema shape, frontmatter-derived role/size, descriptions, and bytes.

**Part C — No.** Nothing pins mockup-writer.md's `role: worker` specifically. The only `role: worker` wording pin is the Python test for `ticket-worker`/`ticket-worker-elevated`; all Go `role: worker` occurrences are synthetic fixtures. mockup-writer.md is pinned as a whole by bytes, by its `tier-role`/`tier-parent`/`tier` inventory entry, by its i18n description, and by 12 body phrases — but not by its `role:` value, even though `role: worker` is behaviorally significant at render time (lead-scoped child key).

## Evidence

### Part A file 1 — `agents-plugin-wsflow/rsrc/executor-wrapup.md` (49 lines, sha256 `c4e5a8db074933e89bbdff8fd1162bd45c9650dbe075f7b602189ab7ec1342d5`)

```
 1  # Executor Wrapup
 2
 3  Shared wrapup procedure for executor-series skills. Load and follow after a
 4  completed implementation phase has a reviewable result commit.
 5
 6  ## Invariants
 7
 8  - Wait for the Doc Pipeline step and any ticket updates to complete before running the doc-commit gate.
 9  - Doc-commit gate always runs; prior steps may have dirtied `ai-docs/`.
10  - Commit message for doc updates follows AGENTS.md commit rules; type is `docs`.
11
12  ## Doc Pipeline
13
14  1. If `ai-docs/_index.md` exists, refresh it to reflect current inventory, descriptions, and focus state (pre-dissolution coexistence only - inventory and focus are otherwise generated/derivable and need no refresh). Otherwise, update `AGENTS.md`'s `## Project Orientation` section only when repo identity, topology, or canonical flows actually changed, and record session-scoped updates via `{{.McpNamespace}}/note.write(layer: "repo", ...)`.
15
16  ## Doc Commit Gate
17
18  Run after Doc Pipeline and any ticket update complete:
19
20  ```bash
21  git status --porcelain ai-docs/
22  ```
23
24  - If output is non-empty: create a commit covering all `ai-docs/` changes.
25  - If output is empty: no-op and proceed.
26
27  ## Ticket Update
28
29  Ticket-driven only:
30
31  `Result` records the completed phase's behavioral delta; `Edition` records only
32  its follow-up pass's delta. For either, include deviations — diffed between the
33  ticket's selected phase text and what landed, not recalled from the implementer —
34  verification evidence, unresolved findings, and deferred follow-ups; do not
35  restate unchanged plan content.
36
37  1. Append `### Result (<short-hash>) - YYYY-MM-DD` to each newly completed phase.
38     Use the result commit supplied by the caller.
39  2. For follow-up implementation on an already completed phase, append
40     `#### Edition (<short-hash>) - YYYY-MM-DD` under that phase's Result area.
41     Use the result commit supplied by the caller.
42  3. Move completed tickets to the next status directory when all phases complete.
43
44  ## Doctrine
45
46  This playbook optimizes for complete doc-state capture: every executor skill
47  exits with a clean git working tree for `ai-docs/`. When a rule is ambiguous,
48  apply whichever interpretation ensures no doc-pipeline output is left
49  uncommitted.
```

Note: line 14 uses `{{.McpNamespace}}` although the file has no frontmatter/variables declaration — flat root files are not variable-validated (validation of variables/includes only runs for playbook directories, `agents-plugin-tool/internal/wsrsrc/validate.go:75-93`).

### Part A file 2 — `agents-plugin-wsflow/rsrc/subagent-rules.md` (46 lines, sha256 `2fed4242e8c16e8d2c5e3c5b3609a34242262f13a50e33fdd139bb8360c5f5c1`)

```
 1  # Subagent Dispatch Rules
 2
 3  Rules injected by the caller when spawning general-purpose delegated workers.
 4  Callers paste the relevant sections into the prompt; delegates do not read this
 5  file directly.
 6
 7  ## Exploration Helper
 8
 9  Use direct search for a known target. When the external harness owns
10  delegation, use its native exploration worker for broader evidence gathering.
11  Give the worker a scoped English question, checkout or search boundaries,
12  and a read-only task. Collect the answer, cited evidence, gaps, and follow-ups.
13
14  For hosted exploration, use the workflow
15  `agent.spawn_playbook(playbook: "explore[:<size>]", authority: "read-only")`
16  tool when advertised; `explore` defaults to `explore:small`.
17  Otherwise call `playbook.render(name: "explore")` in the worker's checkout
18  and pass its rendered path as `system_prompt_path` and its returned tier as
19  `tier` to `agent.spawn`, with `authority: "read-only"`.
20  `agent.spawn` always requires `tier`: use the returned role tier or an
21  explicit `<harness>.<size>` / `@lead.<size>`.
22  For broader work, request `explore:medium`.
23  Use the same arguments per item when batch collection is available, or spawn
24  each worker individually.
25
26  ## Branches
27
28  The caller creates and checks out the working branch before spawning the
29  delegate. Commit on the current branch at logical checkpoints. Keep commit
30  messages brief; the caller merges back.
31
32  Never run a raw `git worktree add`. When the task needs a separate checkout,
33  acquire one with the workflow `worktree.acquire` tool and release it with
34  `worktree.release` when done, or keep it and name its path in your report
35  when work continues there.
36
37  ## General Rules
38
39  - All output in English regardless of message language.
40  - Do not modify files outside the task scope without escalating to the caller.
41  - Do not merge sub-branches; the caller reviews and merges after the report.
42    This forbids merging your branch into its parent. When the caller directs you
43    to bring the parent in, start with native git
44    (`git -c merge.directoryRenames=false merge --no-ff --no-commit <source>`),
45    resolve conflicts, then finish with the workflow `git.commit` tool, listing the
46    resolved paths plus any paths its refusal names.
```

### Part A — callers/references and test pins

**Production references: none.** Exhaustive searches (case-insensitive, all text files) found:
- `agents-plugin-wsflow/rsrc/manifest.json:14` (`executor-wrapup.md`) and `:52` (`subagent-rules.md`) — sha256 pins only.
- Nothing else under `agents-plugin-wsflow/` (rsrc/, skills/, hooks/, claude-agents/, .claude-plugin/, .codex-plugin/): no `includes:`, no prose mention, no skill shim.
- Nothing in Go (`agents-plugin-tool/**/*.go`), TS/JS, or Python (`**/*.py`) by name. The only near-matches in Go are unrelated tracker tests (`internal/wstracker/wrapup_test.go`, `internal/mcp/tracker_commands_test.go:686` — "WrapUp" status queries, different concept).

**Generic pins that do cover them (any byte change fails until pins are regenerated):**
- `agents-plugin-tool/internal/wsrsrc/manifest_shipped_test.go:25` `TestShippedManifestUpToDate` — regenerates hashes from the shipped tree, compares to committed `manifest.json`.
- `agents-plugin-tool/internal/wsrsrc/wsrsrc_test.go:887` `TestValidateRealTree` → `Validate` (`internal/wsrsrc/validate.go:28-93`): manifest-listed files must exist with matching hashes (validate.go:36-48) and no unlisted files may exist (validate.go:50-73) — so deletion without manifest regen also fails.
- CI byte-drift guard: `python scripts/generate-package-assets.py --check` (`agents-plugin-tool/scripts/generate-package-assets.py:15-16`, `TREES = ("rsrc", "skills")`), required by the CI flow pinned in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go:349` and the generator-call ordering at `ci_contract_test.go:100-104`.
- Generated mirror (build-owned production copy): `agents-plugin-tool/internal/wspackage/generated/wsflow/rsrc/manifest.json:13,51`, `agents-plugin-tool/internal/wspackage/generated/inventory.json` (`wsflow/rsrc/executor-wrapup.md` = `c4e5a8db…`, `wsflow/rsrc/subagent-rules.md` = `2fed4242…`), and byte-identical files `agents-plugin-tool/internal/wspackage/generated/wsflow/rsrc/executor-wrapup.md`, `…/subagent-rules.md`. The daemon loads these via `wsrsrc.PackageResources` (`internal/wsrsrc/package.go:17-23`).
- Python hygiene scan (applies to every rsrc text file, not their wording): `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py:40-50` (`TEXT_TREES` includes `agents-plugin-wsflow/rsrc`) — bans ticket stems, ai-docs paths, bare ticket numbers, repo-internal vocabulary.

**Test pins of their wording: none.** The former `TestShippedExecutorWrapupResultIncludesBehavioralDelta` (`playbook_tools_test.go` ~L2874-2890) is gone; it is only described in historical planning docs (`ai-docs/.plans/2026-09/08-2250-260908-survey-plan-is-route-not-contract-phase2.md:24,107`).

**Historical/non-production references (safe context, not pins):** `CHANGELOG.md:1838,2336`; many `ai-docs/.plans/*` and `ai-docs/tickets/.done/*` entries (e.g. `260424-feat-domain-rules-layering.md:131-142` records the old `§Ancestor Loading` section that no longer exists in the current 49-line file); `ai-docs/tickets/assets/261113-feat-ws-whiteboard-board-frontend-performance/phase3-common-history/{baseline,candidate}-files.sha256.json` (historical snapshot referencing since-removed `agents-plugin/rsrc/` and `agents-plugin-pi/rsrc/` copies with an older subagent-rules hash `ef426a9d…`); stale runtime cache `agents-plugin-pi/.runtime/workflow/eace521f…/ws/rsrc/manifest.json:11,43` (also `ef426a9d…` for subagent-rules — i.e., that cache predates the current content); built Electron artifact `agents-plugin-tool/desktop/target/electron-win32-x64/win-unpacked/resources/daemon/rsrc/manifest.json:13,51`. Current `agents-plugin/` and `agents-plugin-pi/` contain no rsrc copies of these files (glob-verified).

### Part B file 1 — `agents-plugin-wsflow/rsrc/worker-supervisor-alert/worker-supervisor-alert.md` (58 lines, sha256 `aece3a99052e0f39bfecf5d426607c65306645ebfa5dc9026618369f6a730b78`) — path verified

```
 1  ---
 2  description: Review a flagged worker turn and assess whether intervention is warranted.
 3  kind: internal
 4  delegates: false
 5  tier: medium
 6  tier-role: worker-supervisor-alert
 7  ---
 8  # Worker Supervisor Alert Review
 9
10  You review a delegated worker turn flagged by triage.
11
12  The bounded snapshot includes worker metadata (authority, turn elapsed,
13  context usage and turn token delta, turn tools batch/call/failure totals);
14  the brief and latest instruction; git diff --stat; ## Untracked files for
15  write workers; ## Commits this turn when a write worker's tree is clean;
16  ## Running background exec jobs; the recent tool timeline with offsets,
17  argument previews, durations, failures, and compactions; and ## Latest mail. The snapshot also includes ## Triage note.
18
19  Answer INTERVENE only when the snapshot clearly demonstrates one of these
20  waste/stall patterns:
21
22  - Repeated full/slow verification after small edits, polling/sleeping/waiting
23    loops with no progress, identical failures, or compaction/restarts without progress.
24  - Runaway exploration or high-round sprawl: many read/search/list batches over
25    a long turn without synthesis or convergence on edits for write workers,
26    or a final answer/report for read-only workers.
27  - Rapid context/reasoning burn near the window cap: high context percentage
28    or steep turn token growth while exploratory/diagnostic calls churn without
29    deliverables or wrapping up.
30  - Prolonged no-edit stalls on write-authorized workers: long elapsed turn,
31    high tool activity, empty working-tree diff, no untracked files, no commits
32    in ## Commits this turn, and no running background exec job explaining the wait.
33
34  Answer OK when progress is real or evidence is ambiguous. Edits, commits
35  in ## Commits this turn, failures being fixed, and proportional verification
36  count as concrete progress. Empty diff is normal for read-only workers.
37  A running background exec whose command and duration plausibly account
38  for the quiet timeline explains the wait. A long turn alone, one slow command, or a status word in a label
39  or filename is not enough. Prefer OK when unsure.
40  A false alert costs the parent's attention. Evidence goes to the parent, who
41  decides whether to steer or interrupt the worker. Keep evidence concise and
42  concrete, under ~1000 characters: cite specific commands, timeline offsets,
43  or telemetry figures and state what looks wasted. Do not prescribe unseen
44  project rules.
45
46  Reply with JSON only, matching this schema:
47
48  ```json
49  {
50    "type": "object",
51    "required": ["verdict", "evidence"],
52    "properties": {
53      "verdict": {"type": "string", "enum": ["OK", "INTERVENE"]},
54      "evidence": {"type": "string"}
55    },
56    "additionalProperties": false
57  }
58  ```
```

### Part B file 2 — `agents-plugin-wsflow/rsrc/worker-supervisor-triage/worker-supervisor-triage.md` (55 lines, sha256 `9fd1c00a767dcc59693166d05feaee742a1b82e6f38fa394ccc061a5f554772f`) — path verified

```
 1  ---
 2  description: Triage a long-running worker turn for signs of stalled or repeated work.
 3  kind: internal
 4  delegates: false
 5  tier: small
 6  tier-role: worker-supervisor-triage
 7  ---
 8  # Worker Supervisor Triage
 9
10  You triage one long-running turn of a delegated coding worker.
11
12  The bounded snapshot includes worker metadata (authority, turn elapsed,
13  context usage and turn token delta, turn tools batch/call/failure totals);
14  the brief and latest instruction; git diff --stat; ## Untracked files for
15  write workers; ## Commits this turn when a write worker's tree is clean;
16  ## Running background exec jobs; the recent tool timeline with offsets,
17  argument previews, durations, failures, and compactions; and ## Latest mail.
18
19  Answer WATCH when observable snapshot evidence suggests one of these
20  waste/stall patterns; the alert reviewer will confirm it:
21
22  - Repeated full/slow verification after small edits, polling/sleeping/waiting
23    loops with no progress, identical failures, or compaction/restarts without progress.
24  - Runaway exploration or high-round sprawl: many read/search/list batches over
25    a long turn without synthesis or convergence on edits for write workers,
26    or a final answer/report for read-only workers.
27  - Rapid context/reasoning burn near the window cap: high context percentage
28    or steep turn token growth while exploratory/diagnostic calls churn without
29    deliverables or wrapping up.
30  - Prolonged no-edit stalls on write-authorized workers: long elapsed turn,
31    high tool activity, empty working-tree diff, no untracked files, no commits
32    in ## Commits this turn, and no running background exec job explaining the wait.
33
34  Answer OK when progress is real or evidence is ambiguous. Edits, commits
35  in ## Commits this turn, failures being fixed, and proportional verification
36  count as concrete progress. Empty diff is normal for read-only workers.
37  A running background exec whose command and duration plausibly account
38  for the quiet timeline explains the wait. A long turn alone, one slow command, or a status word in a label
39  or filename is not enough. Prefer OK when unsure.
40  Recommend nothing; the alert reviewer decides whether to notify the parent.
41  Keep reason to 1–3 concise sentences, under ~400 characters.
42
43  Reply with JSON only, matching this schema:
44
45  ```json
46  {
47    "type": "object",
48    "required": ["verdict", "reason"],
49    "properties": {
50      "verdict": {"type": "string", "enum": ["OK", "WATCH"]},
51      "reason": {"type": "string"}
52    },
53    "additionalProperties": false
54  }
55  ```
```

(Note: line 41 of triage contains an en dash in "1–3".)

### Part B — executable contract chain (what must not break)

**Runtime loader (production):**
- `agents-plugin-tool/internal/mcp/supervisor_alert.go:39-45` — `packagedSupervisorStages` = `sync.OnceValues` over `wsrsrc.PackageResources("ws")` (the generated mirror, `internal/wsrsrc/package.go:17-23`); `:49-51` `PackagedSupervisorStages` is the daemon's `SupervisorWiring.Stages`.
- `supervisor_alert.go:68-85` — `supervisorStageFrom`: loads via `wsrsrc.LoadFS`; **requires `kind: internal`** (`wsrsrc.KindInternal`, `internal/wsrsrc/wsrsrc.go:13-16`; error "is not kind" at `:74`); **`fencedJSON(pb.Body)` is the Schema** (`:76`); role = frontmatter `tier-role` (fallback: resource name, `:80-83`); Size = frontmatter `tier` (`:84`); SystemPrompt = `strings.TrimSpace(pb.Body)` (`:84`).
- `supervisor_alert.go:88-104` — `fencedJSON`: finds the **first** ```` ```json ```` fence, requires a closing fence, requires valid JSON. An earlier or extra json fence in the body would silently replace the schema.
- `agents-plugin-tool/internal/wsagent/supervisor.go:53-54` — `SupervisorTriageRole = "worker-supervisor-triage"`, `SupervisorAlertRole = "worker-supervisor-alert"`; `:58-62` verdict constants `OK`/`WATCH`/`INTERVENE`; `:75-80` `SupervisorStage{Role, Size, SystemPrompt, Schema json.RawMessage}`.
- `supervisor.go:671-676` — `supervisorReply{Verdict `json:"verdict"`, Reason `json:"reason"`, Evidence `json:"evidence"}`; `:690-710` — `executeSupervisorStage` sends `ResponseSchema: stage.Schema` and `json.Unmarshal`s the raw reply (`ErrInvalidJSONResponse` on failure); `:567-574` — only `Verdict == INTERVENE` alerts; `:520` — stage-2 prompt gets `"\n\n## Triage note\n" + clipRunes(triage.Reason, supervisorReasonCap)` (cap 600, `:41`).
- Enforcement: `agents-plugin-tool/internal/wsagent/ephemeral_pool.go:95` (`ResponseSchema`), `:475-490` (schema parse at Execute), `:1289-1290` (`validateSchemaValue` → `ErrSchemaViolation`, defined `:50-51`).

**Tests that parse/pin the schema and frontmatter:**
- `agents-plugin-tool/internal/mcp/supervisor_alert_test.go:18-81` `TestSupervisorStagesLoadFromShippedResources` — loads the **shipped** `agents-plugin-wsflow/rsrc` tree; pins Triage role/size `worker-supervisor-triage`/`small` and Alert `worker-supervisor-alert`/`medium` (`:39-42`); SystemPrompt non-empty, must not start with `---`, must not contain `tier-role:` (`:43-47`); triage verdict enum exactly `["OK","WATCH"]` (`:48-50`), alert exactly `["OK","INTERVENE"]` (`:51-53`); per-stage schema shape: no `maxLength`, `type == "object"`, `additionalProperties == false`, `required == ["verdict", "reason"|"evidence"]`, both fields `type: "string"` (`:55-71`); a non-internal playbook (`code-review-lite`) must fail with "is not kind" (`:72-75`); `fencedJSON` must reject missing fence, unterminated fence, invalid JSON (`:76-80`).
- `supervisor_alert_test.go:85-102` `TestSupervisorStageResourcesAreNoPlaybooks` — `playbook.read`/`playbook.render` must refuse both roles (error without `additionalProperties` leakage).
- `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go:116-118` — shipped inventory pins `"worker-supervisor-triage": {"", "small"}`, `"worker-supervisor-alert": {"", "medium"}`; `TestShippedPlaybooksDeclareTierRoles` (`:124-171`) additionally enforces role == playbook stem (or `playbook-`+stem), non-empty `description`, and "tier without tier-role" is an error (`:150-169`); exact 30-role count via `internal/wsi18n/playbook_test.go:16-18`.
- `agents-plugin-tool/internal/wsi18n/playbook_test.go:11-35` `TestPlaybookDescriptions` — English i18n value must equal the frontmatter `description` byte-for-byte (pins alert line 2 / triage line 2), Korean must be a real translation, orphan keys fail. Tables: `internal/wsi18n/tables/{en,ko,de,es,fr,it,ja,pt-BR,ru,zh-Hans,zh-Hant}.json:5148-5149`.
- Routing/behavior tests referencing the role names (config-driven, not file wording): `internal/wsagent/root_lead_harness_test.go:301-308`, `internal/wsagent/supervisor_routing_test.go:42-43,116`, `internal/wsagent/supervisor_telemetry_test.go:56-59` (loads shipped resources; `:80` pins `## Triage note` + 600-rune clip), `internal/wsagent/supervisor_test.go:116-123` (fake fixture stages), `:126-135` (`shippedTierRoleNodes` reads shipped TierRoles), `:344` (pins `## Triage note` prompt splice), `internal/wsconfig/worker_supervisor_test.go:123`, `internal/mcp/config_tuning_catalog.go:517` (settings description text).
- Byte pins: `rsrc/manifest.json:69-70`; `wspackage/generated/wsflow/rsrc/manifest.json:68-69`; `wspackage/generated/inventory.json`; plus `TestValidateRealTree`, `TestShippedManifestUpToDate`, CI `generate-package-assets.py --check` as in Part A.
- **No test pins any heading or body phrase** of the two files (searched `Worker Supervisor`, `Answer WATCH/OK/INTERVENE`, `Triage note`, etc. across all Go: only the runtime's own `## Triage note` splice at `supervisor.go:520` and its tests match).

### Part C — mockup-writer.md `role: worker` sanity check

`agents-plugin-wsflow/rsrc/mockup-writer/mockup-writer.md` (112 lines total, sha256 `a83a6840…`), frontmatter lines 1-14:

```
 1  ---
 2  description: Build an interactive HTML mockup for whiteboard review.
 3  kind: render
 4  delegates: true
 5  role: worker
 6  tier: medium
 7  tier-role: mockup-writer
 8  tier-parent: design:*
 9  includes:
10    - worker-stop-protocol
11  variables:
12    - ExploreAgent
13    - SpawnIdiom
14  ---
```

**Answer: No Go/Python code or test pins this file's `role: worker`.**
- The only `role: worker` wording pin anywhere: `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py:268-273` (`test_worker_roles_and_retired_surface`) — asserts `role: worker` only in **ticket-worker** and **ticket-worker-elevated**. No Python test mentions mockup-writer at all.
- All Go `role: worker` occurrences are synthetic fixtures/behavior tests, never the shipped mockup-writer.md: `internal/mcp/playbook_golden_test.go:600-609` (fixture `workerPlaybookContent`), `internal/mcp/tier_routing_test.go:16-26` (fixture), `internal/mcp/tier_groups_legacy_bundle_test.go:44` (fixture), `internal/mcp/agent_playbook_test.go:242-246` (fixture tree incl. a `role: delegate` internal fixture), `internal/mcp/whiteboard_sublead_test.go:275-281` (fixture behavior).
- What *is* pinned for mockup-writer.md: bytes (`rsrc/manifest.json:39`, `wspackage/generated/inventory.json`, `TestValidateRealTree`, `TestShippedManifestUpToDate`, CI `--check`); `tier-parent: design:*` + `tier: medium` (`internal/wsrsrc/tier_roles_test.go:113` + `TestShippedPlaybooksDeclareTierRoles`); frontmatter `description` via i18n (`internal/wsi18n/playbook_test.go`, tables `*.json:5130`); 12 body phrases for claude/codex/pi renders (`internal/mcp/playbook_golden_test.go:903-928`, phrase list at `:911`) and `{{.SpawnIdiom}}` substitution (`:773`, `:786-810`, completeness guard `:816-843`).
- Behavior relevance if `role:` were changed: `internal/mcp/playbook_render.go:244` (`childRoleForPlaybookRole`), mapping at `internal/mcp/playbook_vars.go:409-420` — `worker`/`sublead` → lead-scoped child key; `implementer`/`reviewer`/`delegate` → delegate-scoped; `worker` also gets the dual-key wording at `playbook_render.go:266-268`; sublead marker at `:250`; sublead check at `internal/mcp/agent_playbook.go:177`. So the value is executable-relevant even though unasserted for this file.
- Production consumers of the playbook itself: `rsrc/lead-mockup/lead-mockup.md:11,14,37,39,44,51,65,71,79,91` (spawn/render `mockup-writer`), `rsrc/whiteboard/whiteboard.md:64`, `skills/lead-mockup/SKILL.md:3` (description only).

## Assumptions / Gaps

- "Production" interpreted as: shipped plugin surfaces (`rsrc/`, `skills/`, hooks, claude-agents, plugin manifests), Go daemon code/tests, frontend TS/JS, and Python tests/scripts. Compiled artifacts (`agents-plugin-wsflow/.runtime/windows-amd64/*.exe`, `agents-plugin-tool/desktop/target/...`, `agents-plugin-pi/.runtime/...` cache) are build/runtime outputs of the same sources, listed separately for completeness.
- Searches covered every text file in the repo except files >8 MiB (31, all confirmed to be `.runtime` binaries/tmp) and binaries; case-insensitive name searches plus per-language glob sweeps. A reference using a completely different alias for these two orphan files would not be found — no such alias surfaced in any content search (`wrapup`, `Subagent Dispatch`, `Dispatch Rules`).
- The i18n tables pin the *description* strings; I did not verify every one of the 12 language tables line-by-line beyond the greps shown (all matched at lines 5130/5148/5149).

## Omitted / Deferred

- The full historical reference dump (`ai-docs/.plans/*`, `ai-docs/tickets/.done/*`, ticket asset sha256 JSONs — ~50+ historical hits for executor-wrapup/subagent-rules) was summarized by category rather than listed line-by-line; none are executable pins.
- Did not run any tests (read-only worker); pin behavior is inferred from test source.

## Follow-ups

- If deleting/merging `executor-wrapup.md` or `subagent-rules.md`: regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -run TestRegenerateShippedManifest` or `WSRSRC_REGEN=1` per `wsrsrc_test.go:894-911`) **and** rerun `python scripts/generate-package-assets.py` to refresh `wspackage/generated/` + `inventory.json`, then `--check`.
- If editing either supervisor file: keep exactly one ```` ```json ```` fence (the schema), keep `kind: internal`, `tier`, `tier-role`, and `description` (i18n parity), and rerun `go test ./internal/mcp -run TestSupervisorStages` plus `./internal/wsrsrc` and `./internal/wsi18n`.
- `CHANGELOG.md:2336` still claims executor-wrapup.md has a `§Ancestor Loading` section the file no longer contains — stale changelog entry worth noting if this file is touched.



## Appendix E: Cached Pre-Fetch — Step 10 (Go Runtime Prompt Assembly Dedup `D1`–`D6` & Orphan `builtin:explore`)

Reply with mailbox.send(to: "id:deitysuffixechopaging").
[subagent id:deitysuffixechopaging "Step 10 Go 런타임 프롬프트 조립·중복 정밀 추출"] turn done

## Evidence

Inspected on `develop` @ `2d4955ea7` (worktree clean for all audited files; only untracked mockup assets elsewhere). One important context finding up front: commit `ced2f3f1f` ("refactor(playbooks): slim worker execution prompts", 2026-12-08) **exists in the repo but is NOT an ancestor of develop** (`git merge-base --is-ancestor` → exit 1). It adds `trimHostedWorkerCoaching` dedup + `worker_prompt_contract_test.go` + the only `builtin:explore` reference in history. Everything below describes the checked-out develop state unless marked.

### 1. `runner_instructions.go` + `internal/wsagent/instructions/`

**Embedded builtin instruction files** (all via `//go:embed`, resolved by `Profile.BuiltinInstructions()` — `internal/wsagent/profile.go:178-185`, called at `internal/wsagent/runner_instructions.go:36`):

| File | Lines | Embed | Registered | Injected where |
|---|---|---|---|---|
| `instructions/tracker-support.md` | 71 | `builtin.go:169-170` | map key `tracker-support` (`builtin.go:25`, `builtin.go:183`) | support profiles (`builtin.go:246`) → `composeInstructions` (`runner_instructions.go:36-40`); pinned `builtin_test.go:210` |
| `instructions/explore.md` | **1** | `builtin.go:172-173` | map key `"explore"` (`builtin.go:184`) | **orphaned** — see below |
| `instructions/agent-worker-agy.md` | 3 | `builtin.go:175-176` | map (`builtin.go:185`) | `agent-worker-agy` profile (`builtin.go:259-261`, `agy.go:120`) → `composeInstructions` |
| `instructions/agent-worker-codex.md` | 5 | `builtin.go:178-179` | map (`builtin.go:186`) | `codex.go:75` |
| `instructions/agent-worker-pi-rpc.md` | 3 | `pirpc.go:34-35` | `init()` `pirpc.go:37-39` | `pirpc.go:145` |
| `instructions/agent-worker-werk.md` | 3 | `werk.go:49-50` | `init()` `werk.go:52-54` | `werk.go:62-63` |

Claude has **no** builtin worker text: `agentWorkerBuiltinProfile(BackendClaude, …)` (`claude.go:84`) only sets `Instructions` if the map holds `agent-worker-claude` (`builtin.go:259-261`) — it doesn't, so a Claude worker's prompt is spawn system prompt + key + steer only.

**`explore.md` orphan check:** its whole content is one line — `"Investigate the assigned question using local files. Report findings with file paths and line numbers, and state any uncertainty or evidence not found."` Repo-wide grep for `builtin:explore` finds **zero** develop references; the name leaks only through `BuiltinInstructionNames()` (`builtin.go:191-198`) into the parse error (`profile.go:300`) and the schema description (`profile.go:480`). Test hits for `explore.md` are unrelated fixtures (`wsrsrc/tier_roles_test.go:31`, `agent_prompt_test.go:30` "rendered-explore.md"). Git history: last touched by `d609726e2` (2026-11-16, "retire native delegation in favor of daemon agents"); the only `-S "builtin:explore"` hit is unmerged `ced2f3f1f` (uses `Profile{Instructions: "builtin:explore"}` as a trim sentinel in its new test). No test pins the file's text.

**Worker envelope** — `composeInstructions` (`runner_instructions.go:24-91`), called from `runner_process.go:270-272` with `c.r.subagentSteer(rec)`:
- builtin/profile text first (`runner_instructions.go:36-47`), minus the mailbox clause when the profile lacks `mailbox.send`: `text = strings.ReplaceAll(text, " and communicate through mailbox.send", "")` (`:37-39`);
- worker notes block (`:48-50`, hook `runner_instructions.go:214-223`);
- **session-key sentence** (`:52`): ``"Your ws session key is `%s`. Pass it as the `session_key` argument of every ws tool call. This key is bound to worktree `%s`; if work moves to another worktree, use a key minted for that destination (from a direct spawn there or a legitimate acquisition that returns one), because this key is never rebound."`` plus parent line (`:54`): ``" Your direct parent's mailbox reply address is `id:%s`; send it reports or questions with `mailbox.send`."``;
- mailbox steer stripped when no `mailbox.send` (`:56-58`), then steer appended (`:59-61`); tool catalog (`:64-68`); `# Manuals` index (`:72-82`).

**Lead envelope** — `composeLeadInstructions` (`runner_instructions.go:102-151`): key intro (`:103-104`): ``"Your ws session key is `%s`. Pass it as the `session_key` argument of every ws tool call. This hosted session already has a key; do not mint a replacement (no ferrule call, no fresh-bootstrap key). "``; cron guidance (`:105`); steer (`:106-108`); commands explanation (`:110-111`); manual-binding sentences (`:113-120`) or manual-only fallback (`:122`); companion-work addendum reordering (`:124-127`); `<ws:split/>` (`:131`); `<ws:view>` block (`:139-142`) or whiteboard convention (`:132-137`). Companion variant: `composeCompanionInstructions` (`:172-186`), key sentence ``"…already has a key; do not mint a replacement."`` (`:174-175`).

### 2. `hosted_prompt.go` + hosted-envelope siblings

`internal/wsagent/hosted_prompt.go`:
- `subagentSteer` (`:61-86`): gate `RemovesSubagents` = `rec.Lead || isAgentWorkerProfile(rec.Profile)` (`agent_tools.go:30-32`). Lead → `nativeFirstSteer` (`:72`, agy-only) or `leadSpawnOnlySteer` (`:74`). **Worker/other** (`:81-85`): ``fmt.Sprintf("Never use the native `%s` tool. ", tool) + hostedSpawnSteer``.
- `hostedMailboxSteer` (`:88`): `" Continue a hosted child with ws `mailbox.send`."`
- `hostedSpawnSteer` (`:90`): `"Use ws `agent.spawn_playbook` for bundled playbooks when current tool discovery advertises it. Use ws `agent.spawn` for raw prompts and the explicit render path."` + mailbox steer.
- `nativeFirstSteer` (`:99-108`): `"Use your native subagent tool for exploration and research that needs no ws tools; … use a read-only ws `agent.spawn` subagent at an external-harness tier instead. "` + `hostedSpawnSteer` + agy tier rule + `"A native subagent is one-shot: ask a follow-up of a new one; `mailbox.send` continues hosted children."`
- `leadSpawnOnlySteer` (`:115-125`): `"Never use the native `%s` tool."` / `"Never use your native subagent tool."` + `hostedSpawnSteer` + tier rule (`:120-122`).

**Exec steer:** agy exec-cutover instruction `agy.go:163-167` (`agyExecCutoverInstruction`: "Shell commands do not run through `run_command` in this session: every `run_command` call is refused. Run commands with the ws exec tools instead: `exec_shell` … `exec_run` …"), appended at session creation / sent after a refused call (`exec_cutover.go:528`, `:537-559`). Builtin worker texts carry their own exec lines: `agent-worker-codex.md:5` ("While waiting for an async ws/exec job, do not call built-in sleep or poll. End your turn immediately…") and `agent-worker-werk.md:3` ("Run shell commands with the ws exec tools (exec_shell, exec_run); a job that outlives its call reports its completion to you as a message.").

**Compaction steer** (runtime turn input, not the instruction file): `compaction.go:2221-2244` builds `"Context usage is … advisory point …"` + one of three action sentences (`:2235-2242`, e.g. `"Call ws/compact directly at a safe boundary with the carry-forward fields in summary (and agenda_updates if your agenda needs updating)."`); hard-point variants `compaction.go:1977-1987`. **Cron steer** is lead-only: `hostedLeadCronGuidance` (`runner_instructions.go:15`) injected at `:105`; workers excluded and that exclusion is pinned (`cron_guidance_test.go:43-45`).

**Duplication highlights (lead vs worker, Go vs Go, Go vs rendered playbooks):**
- **D1 routing sentence:** every builtin worker text line 3 says `"For child work, use ws's agent.spawn and communicate through mailbox.send."` (`instructions/agent-worker-agy.md:3`, `-codex.md:3`, `-pi-rpc.md:3`, `-werk.md:3`) while the *same prompt* gets `hostedSpawnSteer` appended as steer (`runner_instructions.go:59-61` → `hosted_prompt.go:90`). Same two tools, two sentences; no dedup on develop (unmerged `ced2f3f1f` adds `trimHostedWorkerCoaching` + `builtinWorkerRoutingSentence` for exactly this).
- **D2 mailbox clause twice:** builtin `"…communicate through mailbox.send"` vs `hostedMailboxSteer` `" Continue a hosted child with ws `mailbox.send`."`; both stripped in mirror image when `mailbox.send` is absent (`runner_instructions.go:37-39` and `:56-58`).
- **D3 key stated twice in one prompt (spawn_playbook path):** credential block `**Your ws session_key: `<key>`**` (`playbook_render.go:295-300`, spliced by `Bind` at `agent_playbook.go:159`, bound to the minted child key at `runner_create.go:331`, `:342-343`) **plus** the runner key sentence for the *same* key (`runner_instructions.go:52`).
- **D4 same directive, two wordings:** `"Use this key in all ws tool calls."` (`playbook_render.go:265`, `agent_playbook.go:159`) vs `"Pass it as the `session_key` argument of every ws tool call."` (`runner_instructions.go:52`, `:103`).
- **D5 agy tier rule near-verbatim across layers:** `hosted_prompt.go:106` and `:122` vs `playbook_terminology.go:147` (`nativeFirstTierRule`: "…An agy route carries the Antigravity terms risk, so when another harness fits the work, choose an external fixed tier such as `claude.small` for `playbook-explore:small` instead; never put a harness prefix before a role tier…").
- **D6 mailbox rule inside one steer string:** `nativeFirstSteer` contains both `hostedSpawnSteer` (with "Continue a hosted child with ws `mailbox.send`.") and its own "`mailbox.send` continues hosted children." (`hosted_prompt.go:105-107`).

### 3. Dynamic blocks in the rendered worker/delegate playbooks

`internal/mcp/playbook_render.go` (`renderPlaybookBodyGrouped`, `:137-293`):
- **Terminology row** (`:187-192`): `ExploreAgent`/`SpawnIdiom`/`ContinueIdiom` from `piMCPOnlyTerminology` (`playbook_terminology.go:113-121`, hosted explore idiom `:123-125`: "a read-only subagent via `ws/agent.spawn_playbook(playbook: \"explore[:<size>]\", authority: \"read-only\", ...)` when advertised by current discovery…"), `nativeFirstTerminology` (`:135-140`) or `spawnOnlyTerminology` (`:191-214`); per-harness rows `claude.go:75-79` ("the Explore agent", "SendMessage(to: <agentId>)", effort-carrier SpawnIdiom) and `codex.go:69-73` ("an explorer subagent", "creating a new Codex task", "resuming the agent using its task id"); neutral fallback `playbook_terminology.go:43-47`.
- **skillRef rewrite** for playbook-command backends (`:197-201`): `{{.SkillNamespace}}:` → `/`.
- **Var substitution** (`:219-226`, `substitutePlaybookVars` `:302-363`): namespace vars `McpNamespace`/`SkillNamespace` (`playbook_vars.go:128-133`), `RoleModel` (`:66-68`), fixed-tier `Small/Medium/Large/XLargeTierModel` + `*ReasoningEffort` with fallback label `"the <tier>-tier model"` (`:73-81`, `:103-120`), `WorkflowLang` (`:124-126`, `:306-310` → `wsagent.WorkflowLanguageInstruction`, `ambient.go:21-28`: "Respond to the user in <lang>. Write ticket frontmatter titles and user-facing agent labels in that language. Keep all internal reasoning, subagent prompts, code comments, and other AI-authored artifacts in English.").
- **Native-first/spawn-only manual rewrites** (`:227-233`; pairs `playbook_terminology.go:157-168`, `spawnOnlyManual` `:216+`).
- **Delegation tip** for `delegates:true` (`:234-240`; `delegationTip` `playbook_vars.go:322-339`): `"**Continuity tip:** This playbook delegates to a subagent. …use `<ContinueIdiom>` to send follow-up messages to the same agent rather than spawning a new one. The playbook surface keeps no agent registry; record the agent id in your workflow state if you need it across turns."`
- **Credential block** (`:242-271`, `playbookCredential` `:295-300`): `"---\n**Your ws session_key: `<key>`**\n<use> You are already authenticated; do not attempt to mint, log in, or escalate session credentials.\n---"`, prepended (`:269`). **Dual-key wording** only for a daemon-agent caller rendering a `role: worker` playbook (`:265-268`): `"Your system prompt's spawn key is your session key for every ws call; use this lead-scoped key only for a lead-only tool the spawn key is refused (for example `tickets.sage_stamp`)."`, else single-key `"Use this key in all ws tool calls."` (`:265`). Role→scope mapping `childRoleForPlaybookRole` (`playbook_vars.go:409-420`; worker/sublead → `roleLead`).
- **No-mailbox marker** prefix (`:285-287`, `wsagent.PlaybookNoMailboxMarker` = `<!-- ws:playbook mailbox=false -->`, `wsagent/agent_playbook.go:70`).
- **Recommended-tier return channel** (`:292`; `withRecommendedTier` `playbook_vars.go:346-351` `"\nrecommended-tier: <tier>"`; `withRecommendedRenderBinding` `:361-377` adds `recommended-model:` / `recommended-reasoning-effort:`; role-tier routing via `groupRecommendedTier`, `agent_playbook.go:102-108`).
- **MailboxWaitCommand** injection (`playbook_vars.go:135-141` generic, `:177-197` concrete, `:199-210` override) and `undeclaredContextHint` error text (`:221-233`).

`internal/mcp/agent_playbook.go` (agent.spawn_playbook path): `renderAgentPlaybook` renders with `mintRoot=""` (`:150-151`) so **no credential block at render**; instead `Bind` (`:155-160`) prepends `playbookCredential(key, "Use this key in all ws tool calls.")` with the freshly minted playbook-child key at spawn (`runner_create.go:325-332`, `:342-348`).

**Duplication verdict:** `agent.spawn_playbook` → one key, stated **twice** in one prompt (credential block + runner key sentence; D3/D4), and the dual-key sentence is unreachable there (mint empty). `playbook.render` + `agent.spawn` → the render splices a **lead-scoped** key block (dual-key wording for daemon worker-role callers, `playbook_render.go:266-267`) while the child's runner key sentence names the **spawn** key (`runner_instructions.go:52`) — two keys, each stated once plus one bridging sentence; that bridging sentence is itself a runtime-injected duplicate of the credential block's directive.

### 4. Go tests pinning exact wording

- `internal/wsagent/agent_prompt_test.go:42-47, 64-69` — worker key sentence + parent-mailbox sentence, whole-file equality.
- `internal/wsagent/hosted_prompt_test.go:17` (`wantHostedSpawnSteer` verbatim), `:33`, `:74-77` (native-first steer verbatim), `:94-96`, `:114-116`, `:217-227` (full lead prompt with commands + manual-binding sentences).
- `internal/wsagent/lead_runner_test.go:215-219` (`leadKeySentence`), `:223` (`leadManualOnly`), `:254-256`.
- `internal/wsagent/cron_guidance_test.go:24-25, 43-45` — cron guidance in lead, excluded from worker.
- `internal/wsagent/builtin_test.go:51-54, 183-188, 210` — support text markers, unknown-builtin refusal, support prompt composition.
- `internal/wsagent/agy_lead_test.go:582-594` and `codex_catalog_test.go:119-125` — builtin worker text must contain `agent.spawn`/`mailbox.send`/native-tool bans (and codex `spawn_agent`); no test pins `explore.md` text.
- `internal/wsagent/playbook_mailbox_test.go:42-49` — mailbox opt-out strips both mailbox hints; key sentence + "Never use native subagents." retained.
- `internal/wsagent/worker_notes_test.go:155-160` — worker-notes heading verbatim; `tool_catalog_test.go:13-25` — catalog inclusion; `compaction_test.go:618, 650` — compaction advisory wording; `companion_prompt_source_test.go:62, 80-106`; `restore_bundle_test.go:495` (partial).
- `internal/mcp/playbook_render_surface_test.go:889-890, 881-911` — credential block single vs dual-key wording verbatim + key scope; `:634-640, 656-692` — recommended-tier/model/effort lines.
- `internal/mcp/agent_playbook_test.go:316-319` — credential heading + `"Use this key in all ws tool calls."` in the launched child's instructions, and **absence** of the lead-scoped wording; `:458, 489` — recommended-tier role/group lines.
- `internal/mcp/playbook_pi_mcp_only_test.go:23-27, 29-58` — hosted `ExploreAgent`/`SpawnIdiom`/`ContinueIdiom` verbatim.
- `internal/mcp/playbook_golden_test.go:45-100` (hardcoded claude/codex terminology), `:173` (explore worker render lacks `session_key:`), `:773-810` (Claude SpawnIdiom at every site); `playbook_hosted_worker_test.go:54-76, 108-157, 175` (recommended binding lines); `playbook_terminology_test.go:16-65`; `tier_routing_test.go:92, 203`.
- `cmd/ws-mcp/agent_mcp_test.go:131` (Bind credential cut), `:164` (key sentence in instructions), `:82-83` (discovery-gated `spawn_playbook` refusal wording).

## Assumptions / Gaps

- "Branch 1 / Step 10" was not resolved to a ticket; I audited the develop checkout as instructed. The unmerged commit `ced2f3f1f` appears to be in-flight Branch-1 work (its plan file `ai-docs/.plans/2026-12-08-1615-delegate.md` is absent from develop) — noted, not audited.
- Rendered playbook *bodies* (under `agents-plugin-wsflow/rsrc/`) were only inspected where Go tests cite them; I did not diff every playbook body against the Go-injected sentences beyond the tested sites.
- Line counts are `total_lines` from exact JSON reads (trailing newline adds no line).

## Omitted / Deferred

- Full text of `nativeFirstManualRewrites`/`spawnOnlyManual` replacement pairs beyond `playbook_terminology.go:157-184` (cited, not exhaustively quoted).
- `agents-plugin-wsflow/rsrc` playbook-body audit (worker playbook duplication vs rendered text) — out of the four requested items.

## Follow-ups

- Decide D1–D6: the unmerged `ced2f3f1f` fixes D1 only (`trimHostedWorkerCoaching`); D3/D4 (credential block vs runner key sentence for the same key on the spawn_playbook path) and D5 (agy tier rule triplicated across `hosted_prompt.go` and `playbook_terminology.go`) remain open on develop.
- Either wire `explore.md` to a profile or drop the embed + map entry (`builtin.go:172-173, 184`); it is dead weight on develop and its one history reference lives on an unmerged branch.
- If Branch 1 lands, re-run the D-checks against `worker_prompt_contract_test.go` (new file in `ced2f3f1f`) and confirm `hosted_prompt_test.go:217-227` still pins the lead prompt byte-for-byte.



## Appendix F: Wave 2 Peer Memo from `논의` Lead (`id:magnifyarmydwellersubject`)

[ws note: from a peer lead session (agy, not a worker), with the same authority as yours]
[논의 리드 -> 플레이북 리드] 오너 지시로 오늘 논의 중 나온 **리드 핵심 플레이북 방향성 및 실측 데이터** 공유드립니다 (오늘 구현 작업은 취소되었으며, 추후 워크플로우 매뉴얼 개선 시 자연스럽게 녹이는 방향 참고용입니다):

1. **배경 (오늘 실제 발생한 절차 이탈 사례):**
   - 컴팩션 직후 티켓화 착수 시 리드가 `ws/playbook.read(name: "lead-ticket")`을 호출하지 않고 컴팩션 요약의 단축 기억에 의존해 진행 → ① `Open Decision Queue` 기술 결정 확인 누락 ② `tickets.checklist(content/intent)` 누락 ③ `Maximum delegation`의 `"Every ... goes to a lightweight subagent through wsflow:lead-delegate. This overrides any playbook step..."` 문구를 티켓 저작에까지 오적용해 구현용 `delegate-implementer:medium`(Codex)을 티켓 초안 작성에 오스폰.
2. **현재 `workflow_manual` 대비 3개 핵심 플레이북 실제 렌더 크기 실측 (`ws/playbook.read` 기준):**
   - `lead-delegate`: `5,149 B` (`106줄`, `~1.3K tok`)
   - `lead-run`: `11,546 B` (`218줄`, `~2.9K tok`)
   - `lead-ticket`: `12,344 B` (`245줄`, `~3.1K tok`)
   - **3개 합계:** `29,039 B` (`569줄`, `~7.3K tok`) — 현재 `workflow_manual` 전체(`107,291 B`, `1,283줄`, `~26.8K tok`, `whiteboard` `16.8 KiB` 포함) 대비 `+27.1%` (200K 모델 기준 `3.6%`, 프리픽스 캐시 히트).
3. **오너 방향성 메모:**
   - 당장 강제 인라인 티켓을 따는 대신, **추후 워크플로우 매뉴얼에 `lead-ticket`/`lead-run`/`lead-delegate` 핵심 흐름을 자연스럽게 녹여 넣는 방향**으로 고민할 예정(함께 `Maximum delegation` 문구에 티켓 저작은 `lead-ticket` + `ticket-handler` 경계임을 명확히 하면 Codex 오스폰 재발도 구조적으로 차단 가능).
