---
title: "pi-rpc 동적 OpenRouter thinkingLevelMap 주입, 턴 실패 effort 자동 폴백 및 미지원 레벨 디스크 캐싱"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 3e1a95ea788986f4
sage-review-completeness-reviewed: 3e1a95ea788986f4
completed: 2026-12-19
---

# pi-rpc Dynamic OpenRouter thinkingLevelMap Injection, Turn-Failure Effort Fallback, and Disk Cache

## Background

`pi` 1.5.2's embedded model catalog (`agents-plugin-tool/internal/wspiruntime/sdk/pi-mux-host.mjs.gz`) maps `thinkingLevelMap` per model ID and only permits `xhigh`/`max` when explicitly present in that map (`@earendil-works/pi-ai/dist/models.js`: `getSupportedThinkingLevels` / `clampThinkingLevel`). Newly released OpenRouter models that are not yet in `pi`'s bundled catalog — such as `openrouter/meta/muse-ember-1.1` (while `meta/muse-ember` is bundled with `minimal..max`) — are injected dynamically via `ws-mcp`'s private metadata contract (`internal/wsagent/pirpc_metadata.go` ↔ `scripts/pi-sdk-poc/model-metadata.mjs`), which currently omits `thinkingLevelMap`. As a result, `pi` silently clamps both `xhigh` and `max` down to `high`.

Because OpenRouter's `/api/v1/models` `supported_parameters` is consumed as a string list indicating reasoning support (`reasoning` or `include_reasoning`), rather than per-model effort granularity (`agents-plugin-tool/internal/wsagent/openrouter_catalog.go#L196-L196`, `#L235-L242`), synthesizing a `thinkingLevelMap` for dynamically discovered OpenRouter reasoning models without runtime fallback can cause HTTP `400` turn failures on providers that reject `xhigh`/`max`. This ticket adds:
1. Optional `thinkingLevelMap` propagation over the embedded Go↔`pi-mux-host` metadata contract (bundled base-model inheritance first, default `minimal..xhigh` for new OpenRouter reasoning families).
2. Provider-agnostic HTTP `400` unsupported-effort detection and transparent step-down retry via the existing `ws_restore_checkpoint` seam.
3. A persistent SQLite learned-effort cache (`pi_model_efforts`, 7-day TTL) mirroring Werk's `werk_model_efforts` + `werkEffortCache` design so unsupported efforts are avoided proactively across turns and daemon restarts without permanent negative-cache lock-in.

## Decisions

- **Compatibility tier: T0** (`ai-docs/manuals/release-compatibility.md`):
  - `pi-mux-host.mjs.gz` is `//go:embed`-ed in `ws-mcp` (`internal/wspiruntime/sdk.go:23-24`) and extracted by content hash (`sdk.go:39-54,155-160`), so Go and the embedded host always run as a matched pair; `thinkingLevelMap` is `omitempty` on the private per-process stdin/echo DTO (`pirpc_process.go:98-110`, `pirpc_model_selection.go:74-95`) and touches no persisted config or MCP hello surface.
  - `pi_model_efforts` is an additive SQLite table in `metadata.sqlite` (same T0 precedent as `wsmeta/werk_efforts.go:16-17`); older binaries ignore the unknown table.
  - Existing or new `pi` session files recording `thinkingLevel: "xhigh"|"max"` remain readable on older binaries (clamped/displayed gracefully, at worst T1, never T3/T4).
- **Dynamic `thinkingLevelMap` injection & synthesis (`(6115)=a`)**:
  - Extend `piModelMetadata` (`internal/wsagent/pirpc_metadata.go`) and `scripts/pi-sdk-poc/model-metadata.mjs` (`fields`, `validate()`, `register()`) with optional `thinkingLevelMap` (`map[string]*string`, `omitempty`). Keep the provisional-entry restriction: `source == "provisional"` must still forbid `thinkingLevelMap` alongside `reasoning`/`cost` (`pirpc_metadata.go:83-87`).
  - For dynamically discovered OpenRouter reasoning models (`openrouter_catalog.go` + host `model-metadata.mjs`):
    1. **Bundled base-model inheritance first**: when `pi`'s bundled catalog (`originals` for the provider) contains a base model matching the version-stripped model ID (e.g. `meta/muse-ember-1.1` → `meta/muse-ember`, stripping trailing version suffix such as `-\d+(\.\d+)*`), inherit that base model's `thinkingLevelMap` verbatim (preserving `max` and `off` semantics from upstream).
    2. **Fallback default map for new reasoning families without a bundled base**: emit `{"minimal":"minimal","low":"low","medium":"medium","high":"high","xhigh":"xhigh"}` so newly released OpenRouter reasoning models can use OpenRouter's standard `reasoning.effort` range up to `xhigh`.
  - Keep `compat.thinkingFormat` untouched (already resolved by `pi-ai` / provider settings).
  - **Rejected**:
    - *Bumping `PinnedVersion` (`@earendil-works/pi-coding-agent`) as the primary fix*: heavy fail-closed splice re-audit and bundle churn, and still lags upstream catalog inclusion for new models.
    - *Unconditionally injecting `max` for all unknown OpenRouter reasoning models*: higher 400 failure rate on upstream providers capped at `xhigh`.
    - *Base-model inheritance only (leaving unknown families capped at `high`)*: blocks `xhigh` on every newly introduced reasoning family.
- **HTTP 400 status signal & strict effort-rejection classification (`(6115)` addendum, `(6117)=a`)**:
  - Extend `internal/wspiruntime/pirpc_bridge.mjs` (`after_provider_response` / fetch wrapper, `:77-111`) to emit status-only `provider_response` observations sufficient to establish the terminal response status of the failed request/message, including `400`, later `401`/`403`/`5xx`, and existing `429`/`529` (still never forwarding raw response bodies through the bridge).
  - Port Werk's effort-rejection classifier (`internal/werk/effort.go:75-116`) for `pi-rpc`, requiring BOTH an authoritative terminal HTTP `400` attributed to the failed request/message AND explicit field/rejection text in `errorMessage`:
    - Positive signals: field token (`reasoning_effort`, `reasoning.effort`, `thinking_config`) paired with a rejection indicator (`unsupported`, `not supported`, `does not support`, `invalid`, `expects`, `must be`, `should be`, `one of`, `allowed`, `permitted`), OR full phrases (`does not support reasoning`, `reasoning is not supported`, `unsupported parameter` + `reasoning`, `does not support thinking`).
    - Explicit exclusions: `429`/`529`, `5xx`, `401`/`403` auth errors (remain on account-slot rotation), context-window overflow errors (even when `reasoning.effort` is mentioned nearby, cf. `werk/effort_test.go:89`), and tool-call or generic `400` errors without effort/reasoning field tokens.
- **Provider-agnostic turn-failure effort fallback with checkpoint rollback (`(6115)` addendum, `(6117)=a`)**:
  - Use the full `pi` effort scale: `off < minimal < low < medium < high < xhigh < max`.
  - When a `pi-rpc` turn ends with a classified unsupported-effort `400` and no tool calls or partial side effects occurred during that turn:
    1. Restore the pre-prompt checkpoint via the existing `ws_restore_checkpoint` seam (`scripts/pi-sdk-poc/session-checkpoint.mjs:58-83`, `internal/wsagent/pirpc_degeneration_process.go:135-152`) so the failed `stopReason="error"` assistant message is removed from session context before retry.
    2. Record the learned constraint in `pi_model_efforts` (in-memory immediately + async SQLite persistence).
    3. Pick the fallback level:
       - If the error exposes a parseable supported list (`expects|supported|allowed|must be one of|one of|permitted`), jump directly to the nearest supported level on the scale (ties favor lower; empty list / reasoning unsupported → `off`) and retry **once**.
       - If no supported list is parseable, record the requested level (and any levels above it) as unsupported and step down one level at a time (`max → xhigh → high → medium → low → minimal → off`), capped at **at most 3 fallback retries per turn**.
    4. Call `SetEffort(fallback)` and transparently re-send the prompt. If fallback retries are exhausted, checkpoint restoration is ineligible (e.g. tool calls already ran), or the requested level is already `off`, surface the original `TurnError`.
- **Disk cache `pi_model_efforts` with 7-day TTL (`(6116)=a`, `(6117)=a`)**:
  - Add additive `wsmeta` table `pi_model_efforts` in `metadata.sqlite` keyed by `(provider, endpoint, model)` — expose the active model's resolved `baseUrl`/`endpoint` from `rpc-session.mjs` to Go so the same model ID served from different endpoints does not share cache rows.
  - Store `supported_efforts_json` (when an explicit supported set was learned), `unsupported_efforts_json` (when individual rejected levels were learned without an explicit list), and `updated_at` timestamp.
  - Follow `ai-docs/manuals/performance.md` Type 2 and `internal/wsagent/werk_effort_cache.go:16-109`: load at startup on the held `wsmeta.Store` handle, read exclusively from an in-memory map on hot paths (zero file I/O per turn), and persist via an async drain goroutine.
  - **7-day TTL**: entries with `now - updated_at > 7*24h` expire on read so later explicit requests for higher efforts re-probe once and self-heal if an upstream provider enables `xhigh`/`max`.
  - **Pre-turn normalization & picker alignment**: before sending a turn on `pi-rpc`, normalize the requested effort against live (non-expired) learned constraints for `(provider, endpoint, model)` so known-unsupported levels clamp proactively without triggering a `400` round-trip; also apply learned constraints when computing per-model effort choices where model context is known.
  - **Rejected**:
    - *30-day TTL*: unnecessarily slow self-healing after upstream provider upgrades.
    - *Permanent cache without TTL (as in `werk_model_efforts`)*: risks permanently hiding `xhigh`/`max` after a temporary provider quirk or later rollout.

- **Host inheritance representation (technical, auto-confirmed from fact-population gap; acknowledged by lead)**: Apply inherited `thinkingLevelMap` to the registered model only; preserve the validated input DTO as `this.injected` and echo it unchanged as `wsMetadata`. The registered model and `get_available_thinking_levels` remain authoritative for runtime capability. This preserves existing provenance/deep-equality behavior while honoring inherited-map precedence. Rejected: rewriting the echoed DTO with host-derived inheritance, which unnecessarily changes provenance semantics.
- **Endpoint-aware effort projections (technical, auto-confirmed from fact-population gap; acknowledged by lead)**: Filter active-session available thinking levels using the selected model's resolved `(provider, endpoint, model)`; overlay per-model `ModelChoice.Efforts` on fresh copies returned by `PiRPCBackend.Choices` after merging bundled and dynamic choices. Carry endpoint identity privately from the host's model projection/probe, preserving the SDK-only raw inventory and existing public model-choice shape. Existing picker consumers receive the per-model projection through their existing choice paths. Where the effective endpoint cannot be resolved unambiguously, retain unfiltered choices; pre-turn normalization uses the actual active endpoint. Rejected: provider/model-only lookup or applying one endpoint's constraints globally, which would mix distinct endpoints. Verify downstream consumers before implementation and report any endpoint-context gap requiring wider scope.

- **Bounded learned-cache working set ((6121)=a, Owner confirmed)**: Cap resident entries and coalesced pending writes at 1024 keys and 4 MiB of accounted key/payload bytes each. Startup loads only the newest non-expired rows within both caps. LRU resident eviction preserves durable rows; evicted entries become unknown until relearned or restart. Oldest pending advisory-cache updates may be discarded with diagnostics under saturation. Use indexed asynchronous expiry cleanup in bounded batches, incremental byte/count accounting and eviction order, and deterministic capacity/pressure tests. This advisory performance cache practically never saturates at these limits while keeping hot-path file I/O at zero and memory bounded per performance.md Rules 1 and 9. Rejected: preserving every learned constraint through asynchronous cold hydration and durable write backpressure, which adds complexity and delayed availability.

- **Authoritative terminal HTTP status ((6122), technical, auto-confirmed autonomous design-review correction)**: Classify unsupported effort only when the terminal failure's request/message has authoritative HTTP 400 status. Observe response status without bodies for correlation, including later non-400 failures; clear attribution between attempts and exclude compaction/replay events. Missing or ambiguous attribution must not retry or teach the cache. Rejected: a turn-wide 400 boolean, which can mistake earlier retries for a terminal auth/server failure and bypass account rotation or poison learned capabilities.

- **Google structured-status observation ((6123), technical, auto-confirmed autonomous design-review correction)**: Add a related host/Google-adapter seam to preserve terminal structured HTTP status before the adapter emits only errorMessage, then feed it into (6122) attribution. The pinned adapter rejects custom fetch and omits onResponse, so existing bridge filters cannot cover Google. A narrowly scoped fail-closed related build splice is permitted if necessary; PinnedVersion remains unchanged and unrelated splices stay untouched. Keep bodies private and fail closed on ambiguous status. Rejected: treating numeric message prefixes as authoritative, because adapter error formatting can return free-form text without structured status. Verify with host-level Google failure fixtures, not only classifier tests.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Required manuals:
  - `ai-docs/manuals/release-compatibility.md` (T0 verification for additive `wsmeta` table and embedded host DTO).
  - `ai-docs/manuals/performance.md` (Type 2 SQLite on held handle, memory-only hot-path reads, async drain writes, bounded cache).
  - `ai-docs/manuals/testing.md` (unified `wstestutil.Wait*` criteria, fake clock for TTL tests, no raw `time.Sleep`/`time.After`/non-browser `context.WithTimeout`; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass).
  - `ai-docs/manuals/shipped-surface-boundary.md` (keep tracked docs/tests host-neutral).
- `pirpc_model_selection.go:74-95` enforces `DisallowUnknownFields` on echoed `wsMetadata`: Go DTO (`pirpc_metadata.go`), host validator (`scripts/pi-sdk-poc/model-metadata.mjs`), and rebuilt `internal/wspiruntime/sdk/pi-mux-host.mjs.gz` + `scripts/pi-sdk-poc/manifest.json` (`node scripts/pi-sdk-poc/build.mjs --refresh`) MUST land together in one atomic change.
- Do NOT bump `PinnedVersion` (`1.5.2`) in `internal/wspiruntime/manager.go:17` or modify unrelated SDK splices in `scripts/pi-sdk-poc/build.mjs`.
- Never cache transient `429`/`529`/`5xx`, `401`/`403` auth, context-overflow, or tool-call `400` errors as unsupported efforts.

- Verified echo coupling: `agents-plugin-tool/scripts/pi-sdk-poc/model-metadata.mjs#L118-L130` rejects unknown DTO keys and caps JSON at 4096 bytes; `#L150-L166` registers the model but retains the input DTO as `this.injected`; `#L178-L182` echoes that DTO as `wsMetadata`. `agents-plugin-tool/internal/wsagent/pirpc_model_selection.go#L74-L95` rejects unknown fields, invalid DTOs, mismatched IDs, oversized metadata, or incomplete rates; it does not compare the echoed map with the originally sent map. `agents-plugin-tool/scripts/pi-sdk-poc/verify-models.mjs#L183-L194` currently asserts DTO deep equality and absence of `thinkingLevelMap` on the registered model. Host-derived inheritance therefore requires coordinated registration, echo-validation, and verification changes; the representation is settled in the host inheritance representation decision.

## Prior Art

- `agents-plugin-tool/internal/werk/effort.go` & `effort_test.go` — HTTP 400 effort-rejection detection, supported-list parser, and nearest-effort fallback selector.
- `agents-plugin-tool/internal/werk/agent.go:1021-1044` — bounded fallback retry seam.
- `agents-plugin-tool/internal/wsmeta/werk_efforts.go` & `agents-plugin-tool/internal/wsagent/werk_effort_cache.go` — additive `wsmeta` SQLite table + in-memory map + async drain cache pattern.
- `agents-plugin-tool/internal/wsagent/pirpc_degeneration_process.go:127-152` & `agents-plugin-tool/scripts/pi-sdk-poc/session-checkpoint.mjs:58-83` — pre-prompt checkpoint capture and `ws_restore_checkpoint` rollback.

## Prior Decisions

- ccde7e77f231 (2026-12-17, commit): "The embedded host owns the actual selection." — bearing: constrains
- 7598351a9d4b (2026-12-18, commit): "Compatibility: T0 (raw Pi cache remains SDK-only, strict tools filter for Pi, Werk permissive, 5-min Settings TTL, localized composer refresh across all 11 locales)." — bearing: constrains
- c1ec4045bf3d (2026-12-04, commit): "Land runtime unsupported reasoning_effort HTTP 400 fallback + single retry + memory-first/wsmeta learned capability cache + per-model Settings/lead/spawn UI effort filtering per owner (2241)=a." — bearing: supports
- 6061e7a38211 (2026-12-18, commit): "Compatibility tier T0 (additive schema-v1 SQLite tables & optional JSON rail fields; base/head downgrade/reopen carry-fold preserved)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wsagent, wsmeta, wspiruntime, and scripts/pi-sdk-poc files. |
| scope.surface | cross-module | Private Go/host metadata and response events, wsmeta persistence, and effort selection cross package boundaries. |
| scope.new_public_symbol | unknown | Phase 1 specifies piEffortCache and private DTO fields but does not name the wsmeta exported API. |
| scope.new_type_contract | yes | Optional thinkingLevelMap DTO map and endpoint projection; new pi_model_efforts row shape. |
| scope.test_surface | existing | scripts/pi-sdk-poc/verify-models.mjs#L183-L194 must change; Phase 1 also requests Go tests without naming their files. |
| complexity.reuse_points | confirmed | pirpc_degeneration_process.go#L135-L152 restore; werk_effort_cache.go#L16-L109,#L184-L201 cache; werk/effort.go selector and classifier. |
| complexity.side_effect_risk | high | Transparent retries restore session branches and change live effort while asynchronously persisting learned constraints. |
| risk.correctness | high | Misclassification or stale turn status could replay a turn or poison capability constraints; checkpoint eligibility must exclude side effects. |
| risk.fit | moderate | Confirmed synthesis policy must fit strict host/Go provenance validation and endpoint-aware picker contexts. |
| risk.test | high | Verification spans minified embedded SDK rebuild, status attribution, checkpoint rollback, SQLite reload, and deterministic TTL expiry. |
| risk.security_or_contract | moderate | Strict private DTO and provenance checks must remain paired with host output; additive schema and session readability underpin confirmed T0. |

## Phases

### Phase 1: Dynamic thinkingLevelMap injection, HTTP 400 effort fallback, and 7-day TTL SQLite cache

Implement end-to-end support in one cohesive phase (the embedded host bundle rebuild couples the Go metadata/bridge changes with `scripts/pi-sdk-poc/`):

1. **Private metadata contract & dynamic `thinkingLevelMap` synthesis**:
   - Add optional `ThinkingLevelMap map[string]*string` (`json:"thinkingLevelMap,omitempty"`) to `piModelMetadata` in `agents-plugin-tool/internal/wsagent/pirpc_metadata.go`, validate allowed level keys (`off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`) and values (non-empty valid level string or `null`), reject `ThinkingLevelMap` on `source == "provisional"`, and clone it in `resolveOpenRouterModel`.
   - Update `agents-plugin-tool/scripts/pi-sdk-poc/model-metadata.mjs` (`fields`, `validate()`, `register()`) to accept and attach `thinkingLevelMap` when registering injected models, AND implement bundled base-model `thinkingLevelMap` lookup (`originals` version-suffix strip, e.g. `meta/muse-ember-1.1` → `meta/muse-ember`) taking precedence over synthesized defaults.
   - Update `agents-plugin-tool/internal/wsagent/openrouter_catalog.go` so discovered reasoning models (`choice.Thinking == true`) attach the default `minimal..xhigh` `thinkingLevelMap` (overridden on the registered model by bundled base inheritance when present on the host; preserve the original validated DTO in echoed `wsMetadata` per the host inheritance representation decision).
   - Expose the active model's `baseUrl`/`endpoint` in `scripts/pi-sdk-poc/rpc-session.mjs` (so Go keys the learned cache by `(provider, endpoint, model)` accurately).

2. **HTTP 400 status bridge signal & strict classifier**:
   - Extend `agents-plugin-tool/internal/wspiruntime/pirpc_bridge.mjs` (`:77-111`) to forward status-only response observations sufficient to correlate terminal status to the failed request/message (including `400`, `401`/`403`, and `5xx`; keeping bodies unforwarded). Replace the proposed per-turn `400` flag with authoritative terminal attribution in `pirpc_mapper.go`, reset attribution between fallback attempts, and exclude compaction/replay evidence. Only existing `429`/`529` events produce rate-limit notices. If attribution is unavailable or ambiguous, do not retry or learn.
   - Add a related host/Google-adapter observation seam that preserves terminal structured HTTP status before adapter error handling reduces it to errorMessage, and routes that status through the same authoritative request/message attribution. The pinned Google adapter rejects custom fetch and does not invoke onResponse, so extending the existing bridge alone is insufficient. Use a narrowly scoped fail-closed build splice if needed, keeping PinnedVersion unchanged and auditing the related splice with the bundle rebuild. Preserve response-body privacy; numeric prefixes or free-form message text alone are not authoritative HTTP status.
   - Add a `pi-rpc` effort-rejection classifier and fallback selector (`off < minimal < low < medium < high < xhigh < max`) in `agents-plugin-tool/internal/wsagent/` porting `internal/werk/effort.go` plus `thinking_config` and `max` support, gated on authoritative terminal HTTP `400` for the failed request/message + explicit field/rejection tokens with strict exclusions for `429`/`529`, `5xx`, `401`/`403`, context overflow, and generic/tool-call `400`s.

3. **Persistent `pi_model_efforts` SQLite cache (7-day TTL) & pre-turn normalization**:
   - Add `agents-plugin-tool/internal/wsmeta/pi_efforts.go` defining additive table `pi_model_efforts(provider, endpoint, model, supported_efforts_json, unsupported_efforts_json, updated_at)` in `metadata.sqlite` (`wsmeta/store.go`), tolerating corrupt rows on load.
   - Add `piEffortCache` in `agents-plugin-tool/internal/wsagent/` mirroring `werkEffortCache` (startup load, memory-only reads, async drain writes, injectable clock for deterministic TTL testing, 7-day TTL expiry on read; direct bounded startup queries, independent resident/pending-write caps and asynchronous expiry cleanup per (6121); drain retained writes before closing the held store).
   - Wire `piEffortCache` into `pi-rpc` pre-turn effort normalization (clamp requested effort before sending if a non-expired cache entry proves it unsupported) and into endpoint-aware per-model effort filtering on the surfaces in the endpoint-aware effort projections decision, preserving raw SDK inventory and using fresh projection copies. Carry the same private endpoint identity through selection, learning, normalization, and picker overlays. Preserve the saved requested effort independently of live SetEffort changes and derive live effort from that request before each subsequent turn so expiry can re-probe higher levels.

4. **Checkpoint-backed transparent turn-failure fallback**:
   - Capture pre-prompt checkpoint on `pi-rpc` turns when effort fallback is eligible (non-`off` effort) and, on a classified unsupported-effort `400` turn failure with no tool calls, restore via `ws_restore_checkpoint`, record the learned constraint into `piEffortCache`, call `SetEffort(fallback)`, and transparently re-send the prompt (1 direct retry when supported list parsed; up to 3 step-down retries when no list is parsed; surface original `TurnError` if exhausted or ineligible).

   - Intercept eligible failed attempts in the runner before endTurn/account recovery publishes failure or admits queued input. Retain the original TurnError and an independent fallback retry budget. Veto retry after any tool activity or externally emitted text/thinking, since checkpoint restoration cannot retract output. Recheck cancellation, process ownership, and prompt revision around Restore → SetEffort → resend; stale/cancelled attempts must not resend. Keep fallback attempts within the same logical turn.

5. **Bundle rebuild & verification**:
   - Update `scripts/pi-sdk-poc/verify-models.mjs` (replacing the `thinkingLevelMap === undefined` assertion with explicit inheritance, default map, and invalid-DTO tests) and run `node scripts/pi-sdk-poc/build.mjs --refresh`, `verify.mjs`, and `verify-models.mjs`, committing updated `internal/wspiruntime/sdk/*.gz` and `scripts/pi-sdk-poc/manifest.json` audit hashes together.
   - Add Go unit and integration tests covering:
     - `thinkingLevelMap` DTO validation, cloning, provisional rejection, and `pirpc_model_selection.go` echo parity, including inherited registered-model maps with unchanged echoed input DTOs.
     - Base-model inheritance (`meta/muse-ember-1.1` → `meta/muse-ember` retaining `max`) vs new OpenRouter reasoning model (`minimal..xhigh`) vs non-reasoning model (no map).
     - Classifier positive cases (OpenRouter/OpenAI `reasoning.effort`/`reasoning_effort`, Anthropic `thinking`, Google `thinking_config`, with and without supported list) and negative exclusions (`429`/`529`, `5xx`, `401`/`403`, context overflow mentioning `reasoning.effort`, tool-call `400`, missing/ambiguous HTTP status); mixed-status sequences (earlier `400` followed by terminal `401`/`403`/`5xx` must not learn or retry, reverse sequences use only the terminal attributed failure), attempt resets, and compaction/replay isolation. Add a host-level Google failure fixture proving the structured terminal status reaches attribution, enables eligible 400 fallback/learning, and excludes non-400 or ambiguous failures; classifier-only unit tests do not satisfy Google integration coverage.
     - Turn-failure fallback: explicit supported-list 1-shot jump, step-down without list capped at 3 retries, `ws_restore_checkpoint` rollback leaving clean session context, no retry when tool calls or emitted text/thinking occurred, no intermediate terminal failure or queued-input admission, cancellation/ownership/prompt-revision changes across Restore → SetEffort → resend, original-error preservation and independent fallback budgets.
     - `pi_model_efforts` SQLite round-trip across reload, `(provider, endpoint, model)` isolation, pre-turn clamping avoiding repeat `400`s, and 7-day TTL expiry re-probing via fake clock; bounded startup/resident/pending state, deterministic LRU eviction, expiry cleanup, and pending-write pressure behavior per (6121); endpoint-isolated picker projections and unfiltered behavior for unresolved endpoints; saved requested effort survives fallback and returns after TTL expiry on the next turn; retained writes drain before store closure.
   - Run targeted Go tests across `./internal/wsmeta/...`, `./internal/wsagent/...`, `./internal/wspiruntime/...`, `./internal/mcp/...` plus `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`, verifying all pass.

### Result (ebd0e195d2) - 2026-12-19

- Dynamic OpenRouter reasoning models inherit the version-stripped bundled base's thinking map or default through `xhigh`. The registered model owns the inherited map and the strict private echo preserves the input DTO. The embedded SDK remains pinned to 1.5.2. The build checks both Google adapter splice sites and the manifest pins the rebuilt bundle.
- Only a terminal assistant error with an attributed HTTP 400, a matching resolved endpoint and explicit rejection evidence can trigger fallback. The runner and silent router restore the latest verified checkpoint, learn the limit, change the live effort and resend the same prompt. An explicit list permits one jump. Otherwise the runner steps down at most three times. Tool activity, output, stale ownership or cancellation veto replay. A cancelled resend keeps successor input queued until abort and settlement are accounted for. A failed abort or uncertain stream retires that process.
- T0 storage adds `pi_model_efforts` to schema 1. `wsmeta.PiEffortKey` and `PiEfforts` keep the provider, endpoint and model together through bounded load, upsert and expiry. The memory-only read path rechecks a seven-day TTL, preserving the requested effort for re-probe. Resident and pending sets each cap at 1024 entries and 4 MiB. Shutdown drains retained writes before closing the held store.
- Settings, lead/spawn, new-session, support, composer and companion consume per-model projections. Cached choices refresh from raw inventory. Missing or conflicting endpoints retain raw levels and no endpoint is added to public JSON. Per lead direction, generic ephemeral pool turns share pre-turn normalization only.
- Verification passed with `go vet ./internal/wsagent`, `git diff --check` and a targeted `go test -race -count=1 -timeout 40m` across `./internal/wsmeta/...`, `./internal/wsagent/...`, `./internal/wspiruntime/...`, `./internal/mcp/...` and `./internal/wstestutil` including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` (358 top-level tests, zero skips or warnings). The browser-tagged Google process tests exercised a loopback provider with 400 fallback and auth, server, generic and network negatives. Controlled runner fixtures verified actual interception, fresh checkpoints, queued input, cancellation, replacement and TTL re-probe.
- `node scripts/pi-sdk-poc/build.mjs --refresh`, `verify-models.mjs` and `verify.mjs` passed. The verifier exercised the model fixtures on pooled Node 24.22.2 and Electron 45.3.2. The Vertex splice was build-checked. Only Google Generative AI received direct HTTP fixture coverage.
- Full four-lens review covered `00d9907d5e..5bd8d00637` and the cancellation repair `5bd8d00637..ebd0e195d2`. Round 2 confirmed the delayed abort issue was resolved and recorded clean receipts. No Critical or Important findings remain.
