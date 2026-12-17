---
title: "원격 잠금 보호 프로세스 와일드카드 매칭 및 기능 협상 게이트 지원"
related:
  261209-feat-ws-exec-locked-wave2d-windows-remote-tunnel-links-and-guard: existing guard_processes implementation, FeatureGuard gating, and remote guard surfaces extended here
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 56471cb34a0f9ece
sage-review-design-reviewed: 56471cb34a0f9ece
completed: 2026-12-18
---

# Remote Lock Guard Process Wildcard Matching and Capability-Negotiation Gate

## Background

Remote guard profiles currently accept literal process image names in `guard_processes`. Matching is case-insensitive with trimming, basename extraction, and trailing `.exe` stripping (`agents-plugin-tool/cmd/ws-mcp/lock_remote_guard.go:48-68`). `ValidateGuardProcesses` accepts metacharacters literally today (`agents-plugin-tool/internal/wslockremote/profile.go:672-689`), so upgrading must neither reject nor reinterpret existing entries such as `*`, `[`, or `inspect*`.

Operators need an explicit wildcard opt-in for process families such as `inspect*`, `tgv-*.exe`, and `app-?`. Implement this as an additive `guard_process_globs` list, preserving `guard_processes` unchanged. A new controller must refuse opted-in wildcard requests against workers without the additive capability, before sending start or permitting guarded mutation.

## Decisions

- `(3758)=a` — Preserve patch-compatible T0 additive capability negotiation; no `ProtocolVersion` bump or T3 boundary blocking old controllers. Reconciled by owner `(5686)=a`: this requires preserving literal legacy data and using explicit wildcard opt-in, not reinterpreting existing fields.
  - Rejected: T3 minor boundary or deferring wildcard support entirely.
- `(3759)=a` — Support standard Go `path.Match` syntax (`*`, `?`, `[...]`), case-insensitive and trailing-`.exe` normalization. Following `(5686)=a`, glob validation applies only to the opt-in list; legacy `guard_processes` remains literal.
  - Rejected: a `*`-only subset.
- `(5671)=a` — Reject malformed and universal catch-all patterns at config save/read, start, and pre-flight for the new opt-in glob list only. This scope is corrected by owner `(5686)=a`; previously valid legacy literal `*`, `**`, `*.exe`, or `[` in `guard_processes` remain accepted and retain exact matching.
  - Rejected: allowing universal catch-all opt-in patterns.
- `(5672)=ok` — Add `FeatureGuardWildcards = "guard_wildcards"`, advertised on every supported worker OS. Following `(5686)=a` and `(5690)`, require it for a nonempty `guard_process_globs` list, in addition to `FeatureGuard`; never classify legacy literals as wildcard requests using `ContainsAny`. Gate before sending start. Literal-only requests keep requiring only `FeatureGuard`.
  - Rejected: another token spelling, or metacharacter-based opt-in that changes existing literal requests.
- `(5673)=ok` — For opted-in globs, reject path separators, normalize case and trailing `.exe` on patterns and process names, and use `path.Match`. Reject malformed syntax at save/read/start/pre-flight and propagate runtime errors through existing caller error paths per `(5685)=a`.
  - Owner correction `(5686)=a` supersedes the earlier no-migration reinterpretation of stored literals: `guard_processes` always retains its existing validator and exact normalized equality, including literal metacharacters. No existing profile is migrated or rewritten.
  - Document Linux's 15-character `comm` fallback limitation when `/proc/<pid>/exe` is unreadable (`lock_remote_guard_unix.go:34-56`).
  - Rejected: silently interpreting existing literals as globs or rejecting previously valid literal values.
- `(5674)=ok` — Update existing settings help (`config_registry.go:628-635`), all 11 locale descriptions in `internal/wsi18n/supplemental/exec_lock_profiles.json`, shipped `agents-plugin-wsflow/rsrc/exec-locked-setup.md` and regenerated `rsrc/manifest.json` hash, and `ai-docs/manuals/ws-mcp.md` together. Describe both literal and opt-in glob lists.
  - The `exec.lock_profiles` setting key remains unchanged; its nested Profile and wire/prune structs gain an optional list. Adapter manifests and dashboard setting keys do not gain a setting.
  - Rejected: repository-only documentation leaving shipped/help translations stale.
- `(5685)=a` — Preserve watcher notice-and-continue on transient process-lister or runtime glob errors, terminating only on an actual configured match (`lock_remote_guard.go:167-182`). Keep strict invalid-glob save/read/start/pre-flight rejection for the opt-in list, as scoped by owner `(5686)=a`. Propagate matcher errors to the existing caller error paths instead of reporting a successful check.
  - Rejected: `b` — terminating a running payload on watcher lister/glob errors.
- `(5686)=a` — Owner confirmed explicit wildcard opt-in preserving 100% literal matching and directional read/write/reopen compatibility for existing `guard_processes` entries. Reconciles `(5671)`, `(5673)`, and `(5685)` above, including the opt-in gate refinement to `(5672)`.
  - Rejected: `b` — retain rejection/reinterpretation of legacy entries and attempt a tier-label or recovery-only justification.
- `(5687)` (technical, auto-confirmed) — In the new glob list, reject normalized patterns composed solely of `*` and `?`, containing at least one star and at most one question mark. These match every nonempty normalized process name. This includes all-star patterns, `?*`, `*?`, and repeated-star equivalents. `[*]` matches a literal star and remains allowed.
  - This executable nonempty-name predicate over an example-only blacklist preserves the stated safety invariant and Go character-class semantics. Rejected: rejecting only the listed examples or classifying `[*]` as universal.
- `(5688)` (announced, auto-confirmed) — Mixed-release hello claims apply to explicitly configured compatible `remote_bin_path` binaries. Preserve existing managed-worker release/platform checks and cache-miss behavior (`lock_remote_controller.go:543-549`).
  - Rejected: connection compatibility inferred solely from `ProtocolVersion == 1`.
- `(5689)` (technical, auto-confirmed; reconciled by owner `(5686)=a`) — Reuse existing guard runtime/self-exclusion and start/control test harnesses. Retain exact equality at `lock_remote_guard.go:62` for literals, retire its role as the only matching path by adding the opt-in glob path, preserve configured-order matching and snapshot self-exclusion at lines 239/257, and propagate glob errors through direct and snapshot callers.
  - Existing harnesses over duplicate scaffolding — preserves real caller coverage. Rejected: matcher-only tests disconnected from runtime/snapshot callers.
- `(5690)` (technical, auto-confirmed under owner's concrete-mechanism authorization) — Add optional `GuardProcessGlobs []string` to Profile and Control/start using `json:"guard_process_globs,omitempty"`, and to detached-prune arguments using the existing PascalCase payload convention (`json:"GuardProcessGlobs,omitempty"`). Leave `GuardProcesses` entirely literal. Match literals first using the existing configured order, then globs in their configured order, returning the original configured display entry. Keep the combined literal+glob count at most 128 and existing per-entry bounds; reject null/wrong-type new fields consistently.
  - Separate additive list over a mode flag or encoded sentinel — coexists with legacy literal metacharacters without ambiguous conversion, preserves old starts without the new field, and makes opt-in unambiguous even for a non-metachar glob. Rejected: a global mode flag reinterpreting the literal list, sentinel encodings in previously valid literal strings, and config rewrites.
  - Gate on a nonempty new list (not metacharacter presence), require both guard feature tokens, and propagate the list through every guard path. Empty/absent new lists preserve legacy behavior.

- `(5691)` (announced, auto-confirmed from autonomous design finding) — Document that an old strict writer rejects the entire submitted `exec.lock_profiles` map if any profile contains `guard_process_globs`, including edits targeting another profile in that map (`profile.go:193-245`; `config_registry.go:635`). Unrelated setting-key writes preserve the opaque string.
  - Whole-value refusal disclosure over a per-profile-only description — validation returns on any invalid profile before registry normalization succeeds; the narrower description would mislead operators.

## Compatibility Proof

Compatibility tier: **T0 for the additive opt-in and every existing literal read/write/start path**. This is a planned contract to verify against the implementation, not a claim that current code already supports the new field.

- **Old controller/profile -> new worker:** Profile `guard_processes` exists at `profile.go:50`; today both lenient reads and strict writes reach `Profile.validate` / `ValidateGuardProcesses` (`profile.go:188-245,376,672-689`), and start validation reaches the same literal validator (`start.go:147`). Keep these literal acceptance rules unchanged, including `*`, `[`, and `inspect*`. Old start frames omit the new field, so the worker uses exact normalized equality (`lock_remote_guard.go:48-68`). No new feature is required for legacy literals, and no existing data becomes unreadable or reinterpreted.
- **New controller -> old worker:** With the new list absent/empty, preserve existing `FeatureGuard` gating (`lock_remote_wave2d.go:31-34`). With nonempty globs, require both guard tokens through `requireRemoteFeature` (`lock_remote_hold.go:274-279`) after hello checks and before start (`lock_remote_controller.go:543-588`). Refuse the new-only feature with the existing `upgrade remote_bin_path` remediation; never send wildcard guards to an incapable worker. `ControlHello.Features` is additive and tested by named-token membership (`control.go:14-17,85`); `ProtocolVersion` remains 1 (`frame.go:18`).
- **New profile -> old controller:** Old lenient decoding ignores the unknown optional glob list (`profile.go:188-245`) while leaving its literal list unchanged. Such a controller does not enforce the newly opted-in globs; document that local controllers as well as remote workers must be upgraded to use the new feature. This is an unavailable additive feature, not a guarantee of wildcard protection on an old controller. No existing literal guard is disabled or reinterpreted.
- **Stored values / old writer / reopen:** Registry normalization returns the original opaque JSON string after validation (`internal/mcp/config_registry.go:628-635`). Config storage is a per-key string map (`internal/wsconfig/config.go:41-58`); target-key read-modify-write preserves other values (`config.go:839-876`; `resolver.go:356-390`), and checks run only for the target key (`set_check.go:20-36`). The settings store retains that string through unrelated old-format settings writes; the frozen old-decoder round-trip test demonstrates preservation/reopen (`internal/wsconfig/lock_profiles_test.go:19-59`). Add the new field to that fixture and verify that reopening with the new reader restores its identical list without migration. Existing legacy profile values remain accepted by both old and new strict writers. An old strict writer rejects the *new-only* nested field if asked to resubmit an `exec.lock_profiles` map containing any new-feature profile, even when the requested edit targets another profile in the same map (`profile.go:191-192,231-235`); do not claim support for creating/editing new-feature values on old binaries. Such refusal must leave retained bytes unchanged; unrelated old writes preserve the opaque value. Verify both boundaries and successful new reopen; do not strip the new field to placate an old writer.
- **Managed binaries:** The existing release/platform check when `remote_bin_path` is unset is preserved, including cache-miss handling (`lock_remote_controller.go:543-549`). Mixed-release hello tests use explicit compatible binaries.
- **T1/T2:** No display degradation or overwrite/recovery mechanism is required; old readers ignore an additive list and retained JSON stays intact. **T3/T4:** Introduce no connection/schema boundary, deny no previously accepted literal operation, and make no previously readable profile unreadable. New-only field editing and capability use require upgraded binaries; this is not a downgrade of legacy compatibility. No protocol bump, schema version bump, or migration is authorized.
- Documentation/i18n/resource hashes add no persistent runtime data; downstream text remains host-neutral.

## Constraints

- The only compatibility boundary is the per-feature T0 additive capability gate in `(3758)=a`: no `ProtocolVersion` bump (`frame.go:18`), no T3 minor-version refusal of old local controllers, and no removal of existing explicit process-list behavior.
- Preserve existing guard semantics and surfaces: pre-flight block exit `75` with `guard_blocked`, in-flight termination exit `76` with `guard_terminated`, link-free `guard_override_file` bypass, all remote modes (`run`, `probe`, `hold`), in-flight watcher, and detached `lock-remote-prune` guard checks (`lock_remote_guard.go:124-260`; `lock_remote_worker.go:144-166,293-304,385-393`; `lock_remote_hold.go:45`; `lock_remote_probe_worker.go:95,230`; `lock_remote_prune.go:227-236`; `lock_remote_prune_worker.go:55,83,109`).
- Apply `ai-docs/manuals/release-compatibility.md` (T0 directional verdicts above; cite source lines for any additional verdict), `ai-docs/manuals/shipped-surface-boundary.md` (shipped text neutrality), `ai-docs/manuals/wsflow-mirroring.md` (resource manifest regeneration/verification commands), `ai-docs/manuals/config-settings-ui.md` (settings description/i18n drift checks), `ai-docs/manuals/ws-mcp.md` (manual documentation), and `ai-docs/manuals/testing.md` (unified `wstestutil` waits; no new raw `time.Sleep`/`time.After`/per-test timeout literals; pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
- Preserve `(5685)=a` watcher notice-and-continue error handling; do not turn transient lister/glob errors into running-job termination.
- Keep the guard matching path free of new file I/O or unbounded work; do not widen `maxGuardProcs = 128` (`profile.go:403`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

## Prior Decisions

- 261209-feat-ws-exec-locked-wave2d-windows-remote-tunnel-links-and-guard (2026-12-09, commit 4b3d342cd2da): "Preserved strict T0 compatibility per (3097)=a, (3098), and (3101): lenient ParseProfiles read, strict ValidateProfilesJSON write rejecting unknown fields and nulls" — bearing: supports
- 261209-feat-ws-exec-locked-wave2d-windows-remote-tunnel-links-and-guard (2026-12-09, commit 827715273c61): "Isolated new runtime modules in dedicated lock_remote_links*, lock_remote_guard*, and lock_remote_wave2d* files to minimize merge overlap with concurrent remote telemetry backend work." — bearing: supports
- 261209-feat-exec-lock-resource-telemetry-backend (2026-12-09, commit d79bda0cdcd7): "Leave control.go and the worker hello Features line untouched because a sibling host owns their feature edits." — bearing: supports. Historical coordination only: that sibling work is completed, so it is not a present ban on additive control/hello edits
- eff9031889fa (2026-12-11, commit): "Gate remote fallback on the lane_fallback start feature so a newer worker preserves ad-hoc lanes for older controllers." — bearing: supports
- 4206b3dc211e (2026-12-10, commit): "Reuse registry value descriptions in the tuning catalog to prevent independent help text from drifting; point agents to the bundled setup reference for detailed configuration." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Profile, start/control, controller, worker, guard runtime/snapshot/prune, settings help/i18n, and shipped setup resource |
| scope.surface | public-interface | additive guard_process_globs profile/start/prune field and guard_wildcards token |
| scope.new_public_symbol | yes | Profile/Control.GuardProcessGlobs and FeatureGuardWildcards |
| scope.new_type_contract | yes | optional JSON list added to Profile, Control, and prune args; zero-value literal behavior unchanged |
| scope.test_surface | existing | profile_test.go, start_test.go, control_test.go; lock_remote_guard_test.go, lock_remote_guard_runtime_test.go, lock_remote_guard_self_test.go, lock_remote_guard_self_windows_test.go, lock_remote_wave2d_test.go, lock_remote_controller_protocol_test.go; wsconfig/lock_profiles_test.go |
| complexity.reuse_points | confirmed | normalizeGuardProcessName, path.Match validation pattern, requireRemoteFeature, checkWave2dRemoteFeatures, existing runtime/self-exclusion harnesses |
| complexity.side_effect_risk | high | guard mistakes can block remote entry, terminate jobs, or permit guarded pruning |
| risk.correctness | high | literal/glob separation and field propagation must hold across all guard modes |
| risk.fit | moderate | additive field/token pattern fits existing protocol, but spans public and shipped surfaces |
| risk.test | high | mixed-version read/write/reopen plus runtime, snapshot, and pruning coverage required |
| risk.security_or_contract | high | legacy data must remain readable; missing token must prevent new-feature mutation |

## Phases

### Phase 1: Explicit opt-in wildcard guards with literal-preserving T0 negotiation

Implement the reconciled decisions above together. No implementation phase has a Result.

#### Goals

1. **Profile and start contracts**
   - Add optional `GuardProcessGlobs []string` / `guard_process_globs,omitempty` to `internal/wslockremote/profile.go` and `control.go`; add `GuardProcessGlobs` to the detached-prune argument/options structs using the existing PascalCase payload JSON convention. Add the new key to profile null rejection; enforce array-of-strings typing and reject null consistently with existing profile fields.
   - Keep `ValidateGuardProcesses` and existing `guard_processes` acceptance/literal matching unchanged; legacy metacharacters must never trigger glob validation or capability classification.
   - Validate only the new list with `path.Match` after case/trailing-`.exe` normalization. Preserve trimming/UTF-8/control/separator/256-byte bounds. Enforce the combined literal+glob count <=128. Reject malformed and normalized universal patterns per `(5687)` at strict config save, lenient read, start and pre-flight. Examples: reject `*`, `**`, `*.exe`, `?*`, `*?`; allow `inspect*`, `tgv-*.exe`, `app-?`, classes and literal-star class `[*]`.
2. **Matching and propagation**
   - Preserve exact normalized equality for `guard_processes`. Add a separate opt-in glob matching path, literals first then configured-order globs, returning the original entry for display. Retire equality's role as the only matcher, not its literal semantics.
   - Propagate the new field through controller profile-to-start construction and every remote guard consumer: run, probe, hold, watcher, in-flight process-snapshot/self-exclusion, and detached prune. General `RemoteSnapshot`/`RemoteFence` controls remain outside guard enforcement as today (`lock_remote_inspect.go:18-32`; `lock_remote_worker.go:133-136,150-165,473-504`); these controls are distinct from `checkGuardSnapshot`. Audit all `GuardProcesses` references rather than assuming only the main controller starts workers.
   - Preserve snapshot pre/post self-PID exclusion at `lock_remote_guard.go:239,257`; both snapshot matcher calls and the direct lister path must propagate glob errors.
   - Preserve existing pre-flight refusal, exit 75/`guard_blocked`, matched-process in-flight exit 76/`guard_terminated`, link-free override bypass, and detached-prune skip-without-mutation semantics. Keep watcher error notices and continued polling per `(5685)=a`; only a later actual process match terminates the job.
3. **Negotiation and prune safety**
   - Advertise `FeatureGuardWildcards = "guard_wildcards"` on windows/linux/darwin. Nonempty new lists require both `FeatureGuard` and `FeatureGuardWildcards`, even when every opted-in pattern contains no metacharacters. Literal-only requests, including literals containing `*?[` characters, require only existing `FeatureGuard`.
   - Check after the unchanged hello/version/release/platform logic and before start or guarded mutation. Missing token produces existing upgrade-remote-worker remediation. No `ProtocolVersion` change.
   - Detached-prune argv must carry the new list through payload encoding, decoding, options and guard checks (`lock_remote_prune_worker.go:49-84,108-120`; `lock_remote_prune.go:227-236`). It is launched via `os.Executable()` by the same worker binary (`lock_remote_prune_worker.go:49-63`), not a separately negotiated peer. The controller gate refuses old workers before start and therefore before deferred prune (`lock_remote_worker.go:185-188`). Do not invent a second prune handshake. Test that a matched opt-in guard skips the sweep without changing workspace or prune markers.
4. **Settings and shipped descriptions**
   - Update `internal/mcp/config_registry.go`, all 11 locale descriptions in `internal/wsi18n/supplemental/exec_lock_profiles.json`, `agents-plugin-wsflow/rsrc/exec-locked-setup.md`, its generated `rsrc/manifest.json` hash, and `ai-docs/manuals/ws-mcp.md` together.
   - Explain literal vs opt-in lists with coexistence examples, normalization/catch-all rules, upgrade requirements for both local and remote binaries, old strict-writer whole-map refusal whenever any profile contains the new field (even edits to another profile), opaque-value preservation, and Linux `comm` fallback limits. Never describe automatic reinterpretation of existing entries.
   - Follow resource mirroring/generation and the settings catalog contract; change only the existing setting's nested value contract/help, without adding a separate top-level setting.
5. **Tests and verification**
   - Extend existing `internal/wslockremote/profile_test.go`, `start_test.go`, and `control_test.go` for new optional-field typing/null/bounds, glob syntax/catch-all validation, and legacy profiles containing literal `*`, `[`, `inspect*` still accepted at save/read/start.
   - Extend `cmd/ws-mcp/lock_remote_guard_test.go`, `lock_remote_guard_runtime_test.go`, `lock_remote_guard_self_test.go`, and `lock_remote_guard_self_windows_test.go`: literal equality unchanged; opted-in scoped patterns/case/`.exe` matching; literal-first and within-list order/display; direct and snapshot error propagation; self-exclusion; override; run/probe/hold/prune/snapshot guard behavior; injected watcher lister/glob errors emit notices and continue until a later actual match.
   - Extend `lock_remote_wave2d_test.go` and `lock_remote_controller_protocol_test.go`: absent/empty glob lists use only old tokens (including metacharacter literals), nonempty lists require both tokens and fail before start if missing, all OS feature advertisements, explicit mixed-version binary hello conditions, unchanged protocol 1. Test full new-field propagation, old-worker refusal before deferred prune, same-binary prune payload forwarding, and guard-triggered prune skip without mutation.
   - Extend `internal/wsconfig/lock_profiles_test.go` and relevant MCP config tests with frozen old-reader/writer fixtures: old literal profiles still read/write/start identically; old lenient reads ignore the new list and preserve literals; unrelated old settings writes preserve the complete opaque profile JSON; old strict re-save of a map containing new-only fields refuses without modifying retained bytes (also when editing a different profile in that map); new reopen restores identical globs. No T2 reconstruction or migration is needed.
   - Use unified `wstestutil` waits/signals and injected clocks/listers; no new sleeps/raw timers/per-test timeout literals or new baseline rows.
   - Run targeted checks; do not run unfiltered race suites:
     - `go -C agents-plugin-tool test -count=1 ./internal/wslockremote -run 'Profile|Guard|Start|Control'`
     - `go -C agents-plugin-tool test -count=1 ./cmd/ws-mcp -run 'Guard|Wave2d|LockRemoteControllerProtocol|LockRemoteSyncV2GateBeforeStart|Prune'`
     - `go -C agents-plugin-tool test -count=1 ./internal/wsconfig -run 'LockProfiles'`
     - `go -C agents-plugin-tool test -count=1 ./internal/mcp -run 'LockProfiles|Settings|Manifest|Registry'`
     - `go -C agents-plugin-tool test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
     - `python3 -m unittest discover agents-plugin-wsflow/tests`

### Result (30071746b579) - 2026-12-18

- Added opt-in `guard_process_globs` to remote lock profiles, start controls
  and detached prune. The matcher checks literal `guard_processes` first,
  then case-insensitive globs in configured order, and reports the original
  entry. Both lists share the 128-entry limit. Only globs undergo pattern
  and catch-all validation after trailing `.exe` normalization.
- Kept T0 compatibility and protocol 1. Nonempty glob lists require both
  `guard_processes` and `guard_wildcards` before start or guarded mutation.
  Legacy metacharacters stay literal. Mixed-version fixtures verify old
  strict writers refuse a whole map containing the new field, unrelated
  writes preserve it, and new readers recover the original lists.
- Covered run, probe, hold, watcher, snapshot and same-binary detached
  prune. Watcher errors produce notices and polling continues until a
  match. A guarded prune leaves the workspace and markers unchanged.
  Updated settings help, all 11 locales, the setup resource and its
  generated hash, and the MCP manual.
- All five planned Go filters passed (including subtests, 453 in
  wslockremote, 307 in cmd/ws-mcp, 2 in wsconfig, 100 in mcp and 4 in
  wstestutil including both static guards). Focused watcher race checks
  (9), wsi18n (2) and wspackage (1) passed. No Go skips or warnings.
  Cross-compiled the cmd/ws-mcp tests for Windows and Linux amd64 on
  macOS. Heavy checks used the lead-approved local locked fallback
  because the w5090 profile was unavailable.
- Package asset generation check, all locale checks, shipped-surface
  checks (11) and `git diff --check` passed. The wsflow Python suite ran
  256 tests with 5 expected platform or opt-in skips, 0 failures and
  0 warnings.
- Lead R1 `pre_review: full` CLEAR across `df8d53ab7495..30071746b579`
  (`127cbca1-01-findings.md`). All four lenses covered the 29 changed
  files with 0 Critical and 0 Important findings. The lead deferred three
  Minor items, G01 (settings copy scope, `config_registry.go:642`),
  G02 (Windows-only PID exclusion qualification, `ws-mcp.md:3283`)
  and G03 (shared case table, `lock_remote_guard_runtime_test.go:99`).
