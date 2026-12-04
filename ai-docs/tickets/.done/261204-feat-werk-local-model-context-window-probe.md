---
title: "Werk 로컬 LLM 모델 컨텍스트 창 best-effort 자동 프로브·캐시 및 콜드 스타트 조회"
related:
  261122-feat-ws-builtin-agent-harness: origin of the werk loop and its cached-catalog context-window lookup
  261122-feat-ws-provider-auth-layer: origin of the named vLLM/Ollama local endpoints
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 34474ec82c7ff7f8
sage-review-completeness-reviewed: 34474ec82c7ff7f8
completed: 2026-12-04
---

# Werk local LLM model context-window best-effort probe, cache, and cold-start lookup

## Background

A werk session on a user-configured local endpoint (`local/<name>`, kind
`vllm` or `ollama`) has no provider-scoped context-window metadata. Unless
its model ID collides with a cached OpenRouter ID, the usage line carries
`Window: 0`, so the dashboard context ring/HUD shows no percent and
window-relative compaction thresholds never resolve
(`agents-plugin-tool/internal/wsagent/werk_models.go#L229-L240`).

Current behavior:

- `WerkBackend.providerContextWindow(provider, model)`
  (`agents-plugin-tool/internal/wsagent/werk_models.go:229-240`) reads
  `b.openAIWindows` when `provider == "openai"` and `b.modelWindows`
  (OpenRouter) otherwise. No cache holds local windows, so a `local/<name>`
  lookup reads the OpenRouter map and returns `0` when the ID is absent,
  or the OpenRouter window when the ID collides
  (`agents-plugin-tool/internal/wsagent/werk_models.go#L229-L240`).
- `listLocalModels` (`werk_models.go:87-133`) unmarshals only `data[].id`
  from `GET <BaseURL>/models`; window fields that vLLM (`max_model_len`) and
  other OpenAI-compatible servers report there are discarded.
- The OpenAI cache fills through `Choices()`; OpenRouter also has a direct
  catalog caller in legacy Pi tier migration
  (`agents-plugin-tool/internal/wsagent/retired_pi_tiers.go#L100-L113`).
  The picker catalog path is `Choices()`
  (`werk_models.go:40-67`), which runs when the dashboard support/picker
  surface lists models (`internal/wsagent/support.go:490`, `:792`). A lead
  resumed after a daemon restart before any picker listing starts cold.
- `startLoop` (`internal/wsagent/werk_loop.go:81-97`) binds
  `spec.modelContextWindow` to `b.providerContextWindow(spec.Provider, model)`
  (`werk_loop.go:89`), handed to `werk.Config.ContextWindow`
  (`werk_loop.go:278`). The werk agent calls it synchronously after every
  successful model response with the request's current model
  (`internal/werk/agent.go:905-907`), so a mid-session model change
  (`CmdSet`, `internal/werk/agent.go:598-601`) is looked up by its new model
  ID on the next response.
- `Agent.report` writes `Window: resp.window` into the `LineUsage` line
  (`internal/werk/agent.go:819-825`); the mapper turns `Window > 0` into
  `wslive.UsageContext{Window, Percent}` (`internal/wsagent/werk_mapper.go:232-237`),
  and the runner feeds `ev.Context.Window` to `conv.usageCompaction(window)`
  (`internal/wsagent/runner_conv_state.go:533`), which returns nil for
  `window <= 0` (`internal/wsagent/compaction.go:742-745`).

So once the lookup returns a positive window for `(local provider, model)`,
the existing path already delivers it to the live usage event, the dashboard,
and compaction; the missing piece is producing and caching that value.

## Decisions

- **(2198)=a — best-effort automatic probing, no config schema change.**
  The backend discovers the window itself at model/session initialization
  and on a cache miss by querying the endpoint's model list and native
  metadata endpoints; no user-entered window exists. Owner, verbatim: `네
  그러면 best-effort로 모델 초기화? 하여간에 적당한 시점에 이것저것 param으로
  찔러보는 방식으로 해요.`
  `wsconfig.WerkEndpoint` (`internal/wsconfig/werk_endpoints.go:28-31`, fields
  `base_url` and `kind`) and its strict parser (`ParseWerkEndpoints`,
  `werk_endpoints.go:33-62`, `dec.DisallowUnknownFields()` at `:39`) stay
  untouched, so the change is compatibility tier T0 (in-process behavior only;
  no MCP tool, `/mcp` hello, config manifest field, shared store, or tracker
  event changes — `ai-docs/manuals/release-compatibility.md`).
  Rejected: (b) a manual `context_window` config fallback now — it needs a
  sibling T0 key or a T3 change to `WerkEndpoint`'s `DisallowUnknownFields()`
  parser (an older daemon would reject the new field); deferred unless a
  probe-opaque proxy actually needs it. (c) Deferring the fix.
- **Separate provider-scoped local cache.** A new `localWindows` cache on
  `WerkBackend`, keyed by `(provider ID, BaseURL, model ID)`, holds local
  windows; `providerContextWindow` consults it when
  `wsconfig.IsLocalWerkProvider(provider)` and never falls through to the
  OpenRouter map for a local provider. Keying on `BaseURL` makes an endpoint
  URL edit (which bumps `LocalRevision`, `internal/wscred/local_endpoints.go:35-46`)
  miss old entries naturally.
  Rejected: storing local windows in `modelWindows` — `openRouterChoices`
  replaces that map wholesale (`werk_models.go:215-221`), and a local model ID
  can collide with an OpenRouter slug.
- **Lookup is memory-only; probing is asynchronous and single-flight.**
  `providerContextWindow` runs on the werk loop's response path
  (`agent.go:905-907`), so it reads the cache and, on a miss or a stale entry,
  starts at most one background probe for that key and returns the current
  value (0 on a cold miss). `startLoop` additionally kicks the probe for
  `(spec.Provider, spec.Model)` before the first turn, so a probe that
  finishes before the first response completes is already visible to it;
  otherwise the first response reports 0 and a later one carries the value.
  A model changed mid-session is covered by the same miss-triggered probe on
  its next response.
  Rejected: probing synchronously in `startLoop` or inside the lookup — a
  slow or hung endpoint would delay session start or a turn; owner decision
  (2198) asks for best-effort discovery, and the lead's brief for this
  ticket requires that a probe failure never fails session start or delays
  a turn.
- **Probe lifetime and test observability.** A miss-triggered probe runs on
  its own detached context (`providerContextWindow` takes no context and
  `WerkBackend` is a value type, `internal/wsagent/werk.go:25`), bounded only
  by `werkLocalProbeTimeout`; it is not tied to daemon shutdown, since the
  timeout already bounds it. The cache exposes an unexported completion
  signal (hook or channel per probe round) so tests wait on probe completion
  instead of sleeping (`ai-docs/manuals/testing.md`).
- **Kind and BaseURL come from the in-memory provider catalog.** The
  endpoint `kind` is `wscred.Provider.Dialect` (`internal/wscred/local_endpoints.go:48-51`);
  the lookup reads it and `BaseURL` without I/O from `b.localProviders()`
  (an in-memory clone, `local_endpoints.go:87-92`). A probe whose token
  request fails (for example `ErrNotPermitted` after a `BaseURL` edit, which
  `providerToken` passes through) is a silent miss under the failure rule
  below.
- **Probe chain per kind, authoritative before provisional.** One probe round
  shares one bounded context (`werkLocalProbeTimeout`, a few seconds, below
  `werkModelsTimeout`) and stops at the first authoritative positive value:
  - `ollama`: `GET <root>/api/ps` (the loaded model's runtime
    `context_length`) → `POST <root>/api/show` with `{"model": <id>}` (the
    `parameters` text's `num_ctx`) → `GET <BaseURL>/models` item fields →
    `GET <root>/props`.
  - `vllm` (also how llama.cpp and other OpenAI-compatible servers are
    configured, since `kind` admits only `vllm`/`ollama`,
    `werk_endpoints.go:50-52`): `GET <BaseURL>/models` item fields →
    `GET <root>/props` (`default_generation_settings.n_ctx`) →
    `GET <root>/api/ps` → `POST <root>/api/show`.
  - `/models` item fields, first positive wins in this order:
    `max_model_len`, `context_length`, `context_window`,
    `max_context_length`, `loaded_context_length`.
  - Provisional (training maximum, may exceed the runtime window):
    Ollama `/api/show` `model_info["<arch>.context_length"]` (a flat dotted
    key; architecture from `model_info["general.architecture"]`;
    [Ollama API](https://github.com/ollama/ollama/blob/main/docs/api.md#show-model-information)) and llama.cpp
    `/models` `meta.n_ctx_train`. Used only when no authoritative value
    answers, and cached with the short provisional retry so a later probe
    (after the first turn has loaded the model, making `/api/ps` answer)
    replaces it.
  - `<root>` is `BaseURL` with a trailing `/v1` removed (`BaseURL` is already
    stored without a trailing slash, `werk_endpoints.go:58`).
  Rejected: trusting the training-maximum fields as final — Ollama and
  llama.cpp can run with a smaller runtime context (llama.cpp currently
  defaults `--ctx-size` to 0, meaning loaded from the model;
  [server documentation](https://github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md)), so an overstated
  window would place compaction thresholds past the server's truncation point.
- **Bounded re-probe (no per-turn spam).** Cache entries carry their resolve
  time and state: authoritative (revalidated in the background after
  `werkLocalProbeTTL`, about ten minutes, keeping the old value meanwhile),
  provisional (retry after about one minute), negative (no value; retry after
  `werkLocalProbeTTL`). Concurrent lookups for one key share one in-flight
  probe. Repeated turns on an opaque proxy therefore make no HTTP request
  until the negative entry ages out.
  Rejected: re-probing on every miss — each turn on a probe-opaque proxy
  would issue up to four failing requests.
- **`listLocalModels` publishes what it already fetched.** It decodes the
  same window fields per item and writes authoritative entries into
  `localWindows` for that provider, so a picker listing also warms the cache
  at no extra request.
- **(2201) Source rank decides competing publications (technical).** Each
  cache entry records the rank of its source in that kind's probe chain
  (position in the chain above; provisional below every authoritative
  source). A picker publication or a probe result replaces an existing entry
  only when its rank is at least as high, or the existing entry is past its
  TTL. So for `ollama` a `/models` field published by the picker never
  overrides a fresher `/api/ps` runtime value, and for `vllm` the `/models`
  value stays first. Rejected: last-writer-wins — the picker's periodic
  listing would flip an Ollama window between runtime and catalog values.
- **(2202) Provisional values are published and drive the window
  (technical).** A provisional value is returned by the lookup (display and
  compaction) until an authoritative one replaces it. Rejected: withholding
  it (returning 0) — with window 0 every window-relative compaction point is
  `+Inf` (`internal/wsconfig/compaction.go:100-109`), so an overstated
  window is never less safe for compaction than no window, while it gives
  the display a ratio; and the provisional retry replaces it once the
  runtime source answers.
- **(2203) Generic `/models` fields and Ollama `num_ctx` count as
  authoritative (technical).** `max_model_len` (vLLM), `context_length`,
  `context_window`, `max_context_length`, `loaded_context_length`, and an
  Ollama `parameters` `num_ctx` describe the serving limit on the servers
  known to emit them (an Ollama Modelfile `num_ctx` applies at load unless a
  request overrides options, and werk's Responses requests send none).
  Rejected: treating them as provisional — vLLM's `/models` is its only
  window source, so it would never settle. Uncertainty: a proxy may emit
  `context_length` with training-maximum meaning; that case is best-effort.
- **(2204) `/props` binds to the requested model only when unambiguous
  (technical).** llama.cpp `/props` describes the server's loaded model, not
  a named one. Its `n_ctx` is accepted when `/props` names the requested ID
  (`model_alias`, or the file name in `model_path`) or the endpoint's
  `/models` lists exactly one model; otherwise it is a miss. `/api/ps` and
  `/api/show` results are already bound by model name. Rejected: accepting
  `/props` unconditionally — behind a multi-model proxy it would attribute
  one model's window to another.
- **Probe transport matches `listLocalModels`.** Probes reuse the provider's
  bearer token through `providerToken(ctx, provider, false)` (a local
  endpoint without a stored key sends none, `werk_loop.go:145-147`), disable
  redirects as `listLocalModels` does (`werk_models.go:104-105`) so the token
  is never forwarded, and bound each body read with `io.LimitReader`. Every
  probe URL is derived from the provider's own `BaseURL` (same scheme, host,
  and port; only the path changes), so the token never leaves the configured
  origin.
  Failures (network error, non-200, unreadable JSON, non-positive value) are
  silent misses: no error reaches the session, the picker, or the log at
  error level.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Compatibility: T0 (see Decisions). No change to `wsconfig.WerkEndpoint`,
  any MCP tool or argument, persisted stores, or tracker events
  (`ai-docs/manuals/release-compatibility.md`).
- Performance (`ai-docs/manuals/performance.md`): the lookup on the response
  path does no I/O; the cache is in memory only (no disk persistence); probes
  are bounded by a timeout and by the single-flight and TTL rules above.
- Scope: local providers only. OpenAI and OpenRouter share the same
  `startLoop` path (`werk_loop.go:89`) and the same cold-start gap (their
  OpenAI cache fills through `Choices()`, while OpenRouter also has the
  legacy migration caller at
  `agents-plugin-tool/internal/wsagent/retired_pi_tiers.go#L100-L113`), but warming hosted catalogs at
  session start is out of scope here; their lookup behavior must not change.
- No LM Studio- or proxy-specific endpoint (for example `/api/v0/models`) is
  added; only the generic `/models` fields above cover such servers.
- The provider registry, `Choices()` result shape, and the picker's
  `ModelChoice` contract stay as they are.

## Prior Decisions

- 3e911512 (2026-11-24, commit): "Keep the provider separate from the model slug so the in-process credential source and catalog agree." — bearing: constrains
- e81c6398 (2026-11-24, commit): "Derive current child and exec pointers from the runner, and read the same model context cache populated by the existing picker." — bearing: supports
- 261122-feat-ws-builtin-agent-harness (2026-11-24, Result): "The picker shows each provider's catalog and the usage bar uses the selected provider's context window when the catalog supplies it." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/werk.go, werk_models.go, werk_loop.go and existing tests |
| scope.surface | internal | Backend cache and loop wiring; ModelChoice and werk.Config.ContextWindow contracts retained |
| scope.new_public_symbol | no | No exported symbol proposed |
| scope.new_type_contract | yes | New localWindows entry states and provider/BaseURL/model key in Phase 1 |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/werk_compaction_test.go#L180; werk_local_models_test.go#L16 |
| complexity.reuse_points | confirmed | Read listLocalModels transport, providerToken, registration, mapper and usageCompaction |
| complexity.side_effect_risk | moderate | Background authenticated HTTP probes and shared cache require cancellation and single-flight control |
| risk.correctness | high | Runtime versus training limits and competing cache publications affect compaction thresholds |
| risk.fit | moderate | Kind-based probing covers native roots and proxies while preserving hosted catalogs |
| risk.test | high | Cold-start, model-change and concurrent probe ordering require deterministic integration fixtures |
| risk.security_or_contract | moderate | Bearer reuse across derived native URLs requires redirect refusal and endpoint identity checks |

## Phases

### Phase 1: Local window cache, probes, and cold-start wiring

Implement in `agents-plugin-tool/internal/wsagent`:

- Add the `localWindows` cache (pointer state on `WerkBackend`, created in
  `registration()` next to `modelWindows`/`openAIWindows`, nil-safe for a
  zero-value backend used by tests) with the entry states, TTLs, and
  single-flight described in Decisions.
- Route `providerContextWindow` for local providers to that cache; trigger the
  background probe on a miss or stale entry. OpenRouter and OpenAI lookups
  keep their current results.
- Extend `listLocalModels` to decode the window fields and publish
  authoritative entries.
- Add the per-kind probe chain with root derivation, bounded timeout, token,
  redirect, and body-size rules.
- In `startLoop`, kick the probe for `(spec.Provider, spec.Model)` when the
  provider is local, without waiting for it.

Verification (deterministic `httptest.NewServer` fixtures, no real network,
event-driven waits instead of sleeps per `ai-docs/manuals/testing.md`):

- `/models` extraction: vLLM `max_model_len`, generic `context_length`,
  precedence across several fields, non-positive and missing values ignored.
- Ollama: `/api/ps` runtime value wins over `/api/show`; `num_ctx` from
  `/api/show` `parameters` when `/api/ps` lacks the model; `model_info`
  fallback is provisional and is replaced once `/api/ps` answers.
- llama.cpp-style `/props` `default_generation_settings.n_ctx` when `/models`
  carries no window; root derivation strips `/v1`. `/props` is ignored when
  `/models` lists several models and `/props` does not name the requested
  one.
- Source rank: a picker `Choices()` listing that publishes a `/models` value
  for an `ollama` provider does not replace a current `/api/ps` value.
- Opaque proxy (every probe 404 or non-JSON): lookup returns 0, the session
  starts and turns complete, and further lookups within the TTL issue zero
  additional HTTP requests (count requests on the fixture); concurrent
  lookups produce one probe round.
- Cold start without `Choices()`: a werk session on a local provider reports
  `LineUsage.Window > 0` (or the mapped `wslive.UsageContext.Window`) once the
  probe resolves, and the compaction band uses it (extend the pattern of
  `TestWerkCompactionUsesCachedModelWindow`,
  `internal/wsagent/werk_compaction_test.go:180`).
- Mid-session model change resolves the new model's window on a later
  response.
- Existing OpenRouter/OpenAI window tests and
  `TestWerkLocalPickerListsModelsPerEndpointAndRefreshes`
  (`internal/wsagent/werk_local_models_test.go:16`) still pass.
- Run on w5090 per the clone's verification policy (no local `go test`):
  `D:/sys_lock.sh remote w5090 parallel-run <who> <min> --sync '<wt>' --
  'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd
  agents-plugin-tool && go test ./internal/wsagent/... ./internal/werk/...'`,
  targeted `-run` while iterating, one broader `-race` pass as the final gate,
  plus `go vet` and `GOOS=windows go vet` for the touched packages.

### Result (5c7628838) - 2026-12-04

Implemented Phase 1 in commit `5c7628838207a99b562433cdfc1cc27b7d618a3b`
on `impl/develop/saucy-strep-pushy`:

- Added pointer-owned, in-memory `localWindows` state shared by backend value
  copies and initialized by registration. Provider/BaseURL/model keys keep
  endpoint edits and hosted catalogs separate; unregistered backends remain
  nil-safe.
- Local lookup reserves a single background probe on missing or stale state,
  returns the current value immediately, and uses ten-minute authoritative
  and negative TTLs plus a one-minute provisional TTL. Publications respect
  the per-kind source rank, including overlapping picker and probe results.
- Model listing warms authoritative windows from its existing response.
  Optional malformed, fractional, overflowing, or non-positive metadata is
  ignored without breaking the picker listing.
- Implemented the specified Ollama/vLLM chains, model-bound native results,
  provisional training maxima, path-prefix-preserving root derivation,
  endpoint-bound bearer acquisition, redirect refusal, bounded body reads,
  and one detached four-second context per round.
- The real `startLoop` starts discovery before a turn. Deterministic session
  fixtures cover ready and blocked cold probes without `Choices()`, usage
  ratios and compaction bands, opaque-proxy turns, and later responses after
  a model change. Other fixtures cover field precedence, model ambiguity,
  source rank, TTL boundaries, provisional replacement, single-flight,
  cancellation, transport limits, endpoint edits, and hosted isolation.

Decisions and compatibility:

- T0 remains unchanged: all new state is private, process-local memory;
  no config, MCP, store, tracker, or model-choice contract changed. The lookup
  adds no file operations; HTTP and credential acquisition run only in the
  background round. Negative-cache fixtures assert zero additional HTTP
  requests across 100 subsequent lookups; session fixtures complete turns
  while discovery is deliberately blocked.
- Named helper files `werk_local_window_cache.go` and
  `werk_local_window_cache_test.go` to avoid Go's Windows-only
  `_windows.go` suffix. The first Linux compile caught that filename mistake;
  renaming fixed it, and subsequent focused runs passed.

Verification (all Go commands ran on w5090, under
`bash D:/sys_lock.sh remote w5090 parallel-run` with this worktree's
`--sync` inside the slot; no local Go tests):

- `go test -short -count=1 -run "TestWerk(LocalWindow|LocalPicker|CompactionUsesCachedModelWindow)|TestWerkModels|TestWerkOpenAI" ./internal/wsagent`:
  PASS, 0.367s, after the final code/test edits.
- `go test -race -count=1 ./internal/wsagent/... ./internal/werk/...`:
  `werk` PASS, 7.554s; `wsagent` FAILED, 409.714s, with only
  `TestCommonCodeHasNoHarnessNameBranch` (four provider literals in
  untouched `wsdashboard/account_slot_signin.go`) and
  `TestPiRPCSharedRuntimeBinderAndLeadPermissionRestart`
  (`pirpc_test.go:892`, holder `h2` retained but `Process=false` after
  reattach). No data-race report. The vet commands originally chained after
  this failed test run did not execute.
- Lead follow-up, mailbox `id:eaterybotanicalsnifffreeness`,
  2026-12-04 07:27:13Z: confirmed the harness-name scan is a pre-existing
  `develop` baseline and the Pi RPC failure is unrelated; explicitly
  authorized closure after separate native/Windows vet and bounded
  changed-feature race coverage pass. All three failure paths are unchanged
  from base `2f274a04c44eda4f44ca578f567901154a263bb3`; no unrelated fixes or
  test exclusions were committed.
- `go vet ./internal/wsagent/... ./internal/werk/...`: PASS.
- `GOOS=windows go vet ./internal/wsagent/... ./internal/werk/...`: PASS.
- `go test -race -count=1 -run "Werk|ParseWerk" ./internal/wsagent/...`:
  PASS, 13.787s.
- `go test -short -count=1 -run "^TestTestwaitRatchet$" ./internal/wstestutil`:
  PASS, 1.199s.
- Independent `code-review-lite`, reviewer
  `id:curtlyuntrainedbroughtmagnolia`, independently computed range
  `2f274a04c..5c7628838`: CLEAN, no correctness or test-integrity findings.
  Complete cache artifact: `review-paths/80121870-01-findings.md`.
- `git diff --check`: PASS.

Unresolved outside this phase: the two broader-suite failures above remain
untouched and were accepted by the lead for this ticket's closure.

omitted: Real external-server smoke testing (the ticket requires deterministic
HTTP fixtures); local Go execution (Windows V3 policy); fit review (not
allocated); isolated Pi RPC retry (unrelated and unnecessary per lead).
