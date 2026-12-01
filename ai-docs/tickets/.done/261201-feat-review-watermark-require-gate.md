---
title: "리뷰 워터마크 require 모드: 리뷰 트랙 git.merge 사전 차단 및 정책 설정 노브"
sage-review-design: completed
sage-review-completeness: completed
related:
  260824-epic-review-watermark-model: supersedes-advisory-only-rule
  260824-feat-review-watermark-ledger: supersedes-advisory-only-rule
sage-review-design-reviewed: af5627ba6400dfcc
sage-review-completeness-reviewed: af5627ba6400dfcc
completed: 2026-12-01
---

# Review watermark require mode: pre-merge gate on the review track and policy knobs

## Background

Per-implementation review now defaults to `lite`, so the periodic review sweep
over the review track is the real safety net. The review watermark only
advises: `wsreview.CheckpointNudgeWith` emits an advisory ("consider
running a sweep"): a `review-watermark:` line in `route.*` mode entry,
`route.resolve_implement`, and `tickets.close`
(`mcp/session_state.go:1159,1225`,
`mcp/server_dispatch_tickets_playbook.go:211`), and the same text unprefixed
at the top of the workflow manual (`mcp/workflow_manual.go:696,766` through
`injectBootstrapStalenessWarning`, `mcp/bootstrap_alarm.go:147-152`). Nothing
stops a lead from merging past it. Merge and line debt on the review track therefore grows
silently until the release gate meets an unreviewable range.

This ticket adds a review watermark policy (`off | nudge | require`, default
`require`). In `require` mode `ws/git.merge` into the review track refuses,
before any mutation, while the watermark is over its threshold, and the
prompt nudges become mandatory review instructions. A dedicated, pinned,
owner-approved one-time override keeps review-fix and hotfix merges from
deadlocking. The thresholds move into the layered config and the dashboard
Settings UI, with `ai-docs/_review.local.md` kept as a fallback.

## Decisions

- (1940) Policy knob and gate. A review watermark policy mode `off | nudge |
  require`, default `require`.
  - `require`: `ws/git.merge` whose target equals the review track runs a
    pre-mutation watermark check and refuses with a `must_resolve` diagnostic
    when the watermark is over threshold (`merges >= merges threshold` OR
    `lines >= lines threshold`). The prompt nudges escalate to mandatory
    review instructions.
  - `nudge`: today's behavior: advisory text only, no gate.
  - `off`: no watermark advisory in the prompt surfaces and no gate.
  - Never gated: `agent.spawn`, `worktree.acquire`, `tickets.acquire`,
    `tickets.move`, `tickets.close`. The review sweep and the review-fix
    recovery path need them.
  - Supersedes, by the owner's explicit decision: the advisory-only rule of
    `260824-feat-review-watermark-ledger` and
    `260824-epic-review-watermark-model` ("advisory sweeps never block; the
    release gate is the only hard gate"). Reason: per-impl review became
    `lite`, so ignored nudges are no longer safe. `nudge` keeps the old
    advisory-only behavior for a project that wants it, and the release gate
    stays unchanged as the final backstop.
- (1941) Config promotion with a file fallback. The mode and both thresholds
  become layered config keys with dashboard Settings rows and translations
  (`ai-docs/manuals/config-settings-ui.md`). `ai-docs/_review.local.md`
  `## Checkpoint Nudge` (`wsreview/config.go:70-150`) stays a fallback, so an
  existing project keeps its thresholds with no edit.
  - Placement correction (handler, from source): the user named
    `config-manifest.json` and its wsflow mirror. Those files are the Claude
    adapter manifests: `validateManifestKey` requires every key to carry the
    manifest's namespace (`mcp/config_manifest.go:235-238`), and the shipped
    namespace there is `claude.`. A core, harness-independent key belongs in
    the built-in registry, as `git.merge`'s own size knobs do
    (`mcp/git_merge_size.go:14-73`, `wsconfig/scope.go:238-250`). These keys
    therefore live in the built-in registry and in neither
    `config-manifest.json`. Built-in keys have one default for both packages,
    so wsflow also defaults to `require`.
  - Keys: `review.watermark_mode` (enum `off|nudge|require`, default
    `require`), `review.watermark_merges` (integer, minimum 1, default 10),
    and `review.watermark_lines` (integer, minimum 1, default 5000). All have
    default scope `project`. The threshold defaults reuse the existing
    `wsreview` constants (`wsreview/config.go:15-20`) so they have one source.
  - `"review."` joins `reservedConfigPrefixes` (`mcp/config_manifest.go:44-49`)
    as `"git."` did, so an adapter manifest cannot claim the family.
  - Threshold precedence, per threshold: a value set in any config file scope
    (resolved scope not `builtin`, `wsconfig/scope.go:30-31,400-403`) wins.
    Otherwise the file's `merges:` / `lines:` line applies, otherwise the
    built-in default. A config-set threshold counts as a valid metric line for
    the legacy rule (`wsreview/config.go:146-149`), so it selects metric mode.
    `staleness:`-only projects with no config thresholds keep legacy mode, and
    `exclude:` stays file-only. The mode has no file fallback.
- (1942) Dedicated one-time override on `ws/git.merge`:
  - New optional arguments: `watermark_override` (boolean, default false)
    and `reason` (string). The override reuses the existing
    `expected_source_oid` / `expected_target_oid` pins. `reason` follows the
    `dangerously_override_lease_status` + `reason` pairing on
    `tickets.acquire` / `tickets.move` / `tickets.close`.
  - Strictly separate from `release_target_override`: neither acknowledges
    the other's policy. A merge into `main` that is also the review track
    needs both.
  - Valid only with a non-empty trimmed `reason` and both OIDs equal to the
    inspected tips. It reuses the pin checks at `git_merge.go:275-286`,
    widened to fire for either override. A failure adds a `must_resolve`
    diagnostic: `watermark_reason_required`, `expected_oids_required`,
    `source_changed`, or `target_changed`.
  - A valid override lets the merge proceed and adds an `advisory`
    diagnostic `review_watermark_override` that records the reason and the
    counts. It also appends one `## AI Context` bullet to the merge commit
    message: `review watermark override: <reason> (<merges> merges, <lines>
    net lines behind <track>)`. Technical: a durable audit trail in history
    over ephemeral tool output alone.
  - It never writes the review ledger. Owner approval is a prompt-level
    obligation (Phase 2) because the tool cannot verify it.
  - A valid override while the gate does not fire (a sweep landed in the
    meantime, or the mode or target does not gate) adds an advisory
    `watermark_override_unused` and the merge proceeds. Rejected: refusing it
    like `override_scope` (`git_merge.go:162-164`). The release-target scope
    is a static fact of the target name, but the watermark state can change
    between the refusal and the retry, and refusing would force another round
    trip for no safety gain.
  - An invalid override (blank `reason`, missing or moved OIDs) is refused
    whether or not the gate would fire, matching `release_target_override`'s
    strictness: a malformed bypass request is wrong in itself. Rejected:
    ignoring an invalid override when the gate does not fire, which would
    let a malformed call succeed or fail depending on watermark state.
- (1943) No bankruptcy multiplier. Hardcode no `2x` / `3x` rule. The refusal
  diagnostic and the require-mode nudge state the concrete accumulated
  `merges` and `net lines` counts (or the legacy commit count), the
  thresholds, the frontier head, and the track. They tell the lead to judge
  from those counts and the diff's size and context whether to propose a
  fresh-start debt reset to the user. The text also says the reset marks the
  range accepted unreviewed, and that the release gate treats it so.
  - Debt reset = `ws/review.stamp(base: <frontier head>, head: <track tip>,
    verdict: "bootstrap", ref: "debt-reset")`, only on the user's approval.
    It reuses the existing token and adds none.
  - Already supported, verified: `Append` accepts `bootstrap` with any
    whitespace-free ref (`wsreview/ledger.go:198-208`), and `review.stamp`
    passes the arguments straight through
    (`mcp/server_dispatch_tickets_playbook.go:261-274`). Only the
    `review.stamp` schema descriptions change
    (`mcp/server_schemas_tickets.go:63-71`, whose `ref` text says "Routed
    ticket stem"), to document `bootstrap` + `debt-reset`.
  - Honesty: `bootstrap` is documented as the "review-skipped, not
    reviewed" token (`wsreview/ledger.go:19-25,259-271`). A debt reset
    therefore never fakes `pass`.
  - `lead-ship` is unchanged. Its release gate already treats a bootstrap as
    explicit, user-approved acceptance of unreviewed history
    (`agents-plugin/rsrc/lead-ship/lead-ship.md:50-52,72-75`). The disclosure
    in the reset proposal (above) is what makes that acceptance informed.
    Rejected: a ship-side debt-reset banner. It would add a second surface
    for a fact the user already approved.
- (1947) Gate predicate (handler, technical). The gate and the nudge share
  one predicate: the computed checkpoint status is `warn`
  (`wsreview/checkpoint_status.go:104-142`). The track is resolved exactly as
  the nudge and dashboard resolve it (`wsreview.ResolveTrackWith`: the
  `### Review Policy` `review-track`, else the git-default heuristic,
  `wsreview/track.go:27-57`). Consequences:
  - Legacy `staleness:`-only projects gate on their legacy commit count.
    Rejected: metric-mode-only gating, which would leave such a project on
    a silent nudge under `require`.
  - The gate fails open. No clearing ledger entry (`missing`), no
    repository or track (`norepo`), or an uncomputable count (status stays
    `ok`, `checkpoint_status.go:95-129`) means no gate. Rejected:
    fail-closed, which would block every merge on an inspection failure
    with only the override as a remedy. A missing ledger has no counts, so
    the (1940) predicate cannot fire.
  - Rejected: gating only an explicit `### Review Policy` declaration. The
    nudge would then measure a track the gate never protects. A project with
    no ledger is never gated, so the fallback track only matters once a
    project has adopted the ledger on it.
  - Ledger source: the gate reads the ledger committed at the target track
    tip, pinned to the inspected target OID
    (`<result.TargetOID>:ai-docs/.review-ledger.md`, one local git blob
    read, parsed by `ParseFrontier`; never a bare branch name, which git
    could resolve to another ref, `git_merge.go:166-168`), not the session root's working tree. The
    gate protects the track's reviewed state, and the root may sit on an
    `impl/*` branch forked before the latest sweep stamp: `git.merge` with
    an empty `branch` merges the current HEAD (`git_merge.go:96-101`), and
    `wsreview.Frontier(root)` reads the checkout (`git_merge.go:298`,
    `wsreview/ledger.go:157`). Consequence: a sweep or debt-reset stamp
    clears the gate only once it is committed on the track. The refusal
    resolution, the require-mode nudge, and the Phase 2 routes say "stamp,
    commit the ledger on the track, then retry". A track tip without the
    ledger file reads as `missing` (fail open). Rejected: the working-tree
    copy, which gives false refusals from an occupied root and lets an
    uncommitted stamp clear the gate.
  - The nudge call sites and the dashboard keep today's working-tree ledger
    source. They describe the session root's own state, and on a root that
    sits on the track they agree with the gate once the stamp is committed.
    Only the predicate, the policy, and the track are shared.
- (1948) Structured refusal (handler, technical). When the
  `review_watermark` diagnostic is present, `git.merge` returns the full
  result: `status: policy_blocked`, `source_oid`, `target_oid`, every
  diagnostic, and a nil tool error, as release targets already do
  (`git_merge.go:135-141`). Today a non-release refusal returns only
  `Diagnostics[0].Reason` as error text (`git_merge.go:140`,
  `mcp/server_util.go:98-111`). That would hide the OIDs the override must
  pin and the structured diagnostic (1940) requires. The same structured
  shape applies to any refusal of a call that sets `watermark_override`
  (its validation diagnostics included), so the caller sees the tips to
  re-pin. Other non-release refusals keep their current shape.
- (1949) Dashboard consistency (handler, technical). The dashboard
  `review-ledger` route (`wsdashboard/reviewledger.go:22-30`) reports the
  same effective thresholds and mode as the gate. `CheckpointStatus` gains
  an additive `mode` field. Otherwise the git page
  (`dashboard-gitpage.js:227-229`) shows thresholds the gate does not use.
  - One resolver: `wsreview` owns the policy parse and the (1941)
    precedence, taking the project root plus a config lookup that returns
    each key's value and whether a non-builtin scope set it. `mcp` (gate
    and nudges, through the session resolver) and `wsdashboard` (through the
    daemon's config resolver) both call it. `wsreview` imports only `wsgit`
    today and `wsconfig` does not import `wsreview`, so the lookup can use
    the `wsconfig` item constants with no cycle. Rejected: duplicating the
    precedence in the dashboard.
  - A `git.merge` call without `session_key` resolves no layered config
    (`server_dispatch_git_worktree.go:153-164`). It uses mode `require`,
    then the file thresholds, then the built-in ones, so leaving the key out
    cannot bypass the gate.
- Settings placement (handler, technical): the three rows go under `section:
  "workflow"`, not `"compaction"` where the `git.merge_size_*` rows sit
  (`dashboard-settings-catalog.json:44-48`). The mode is a workflow policy
  that a user would look for beside the other workflow keys.
- Compatibility tier: **T0 transparent** on every touched surface
  (`ai-docs/manuals/release-compatibility.md`):
  - Config keys: values are stored in `Config.Overrides
    map[string]string` (`wsconfig/config.go:40`). An older binary decodes
    the whole map, ignores keys it does not resolve, and keeps unknown
    members on its own writes (`wsconfig/preserve.go:11-46`). It never gates
    or nudges differently because of them. The new binary reads files the
    old one wrote unchanged. Reserving `review.` affects manifest validation
    in the new binary only, and no shipped manifest uses that namespace.
  - `git.merge` arguments: `watermark_override` and `reason` are optional
    and declared, so legacy calls pass the name precheck unchanged
    (`mcp/tool_arguments.go:79-85`). A new caller sending them to an older
    server is refused at the name precheck before any handler write
    (`release-compatibility.md:93-97`). That server has no gate, so the
    caller's plain retry succeeds. The new refusal leaves tool, arguments,
    schema, and stored data unchanged and comes before any write. That is
    the permission-policy shape `release-compatibility.md:88` grades T0.
  - Review ledger: no new token. Every reader since `bootstrap` and refs
    existed parses `<base>..<head>: bootstrap -> debt-reset`
    (`entryLineRE`, `wsreview/ledger.go:77`). `ParseFrontier` advances the
    frontier on `bootstrap` (`wsreview/ledger.go:143-149`), so an older
    binary resumes its nudge from the reset head. No line is skipped or
    rewritten (`Append` is O_APPEND-only, `wsreview/ledger.go:224-236`).
  - `CheckpointStatus.mode` is an additive JSON field. The page script that
    reads it ships embedded in the same daemon binary.

## Constraints

- Read each Implementation Conventions manual below before editing its
  paths. Notes:
  - The refusal, nudge, schema, and playbook text ship downstream
    (`shipped-surface-boundary.md`): name no devenv ticket, commit, file, or
    branch. `develop` appears only as an example.
  - Performance (`performance.md`): the gate adds the checkpoint's
    local-only git reads to a `git.merge` into the review track in `require`
    mode only. It adds no persisted state, and `_review.local.md` is read
    once per such merge.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin/rsrc/, agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- The gate is pre-mutation. It runs with the other inspections, before the
  first `if len(result.Diagnostics) > 0` return (`git_merge.go:327-329`),
  never after the switch or merge.
- Never gate or slow `agent.spawn`, `worktree.acquire`, `tickets.acquire`,
  `tickets.move`, `tickets.close`, `review.stamp`, or `review.marker`.
- Never write the review ledger from `git.merge`, an override, or a nudge.
- Sequencing: `261130-refactor-drop-ws-plugin-unify-wsflow` removes the
  two-tree wsflow mirror, and `261116-feat-orchestration-profile-foundation`
  may split `lead-workflow-manual.md` into include files. If either lands
  first, follow the then-current `wsflow-mirroring.md` and edit the single
  canonical source, and place the Phase 2 bullets where that text now
  lives. No behavior conflict.
- Out of scope: the release gate in `lead-ship`, the per-impl review
  allocation, `exclude:` promotion to config, and any new ledger verdict
  token.

## Prior Decisions

- 260824-feat-review-watermark-ledger (2026-08-24, Decisions): "Advisory only — never blocks. Sweep aggressiveness scales to unreviewed-range size/staleness ... the release gate (④) is the hard backstop." — bearing: superseded by (1940), owner decision
- 260824-epic-review-watermark-model (2026-08-24, Cross-Child Decisions): "Advisory sweeps never block; the release gate is the only hard gate ... Ignored advisory nudges are safe because the release gate ... is the backstop" — bearing: superseded by (1940), owner decision
- 260824-feat-review-watermark-ledger-sweep-lazy-checkpoint (2026-08-30, b7815be4): "workflow_manual.go's two call sites inject the raw advisory directly ... the other three call sites prefix 'review-watermark: ' — an intentional per-site formatting split" — bearing: constrains
- 260830-review-watermark-checkpoint-nudge (2026-08-30, 900c8c5f): "Modeled the checkpoint nudge's silent-when-quiet, per-state advisory prose directly on the existing Bootstrap Staleness Warning / Doc Coverage Warning precedent" — bearing: constrains
- 260824-feat-review-release-gate-policy (2026-08-24, Decisions): "workflow_manual discovery: when the review-track branch is unset, workflow_manual surfaces a non-blocking 'configure this first' nudge at most once per session" — bearing: constrains
- 261113-feat-ws-git-merge-large-source-file-warning (2026-11-13, c55b2e28): "built-in keys declared like the worktree nudge knobs (declaredConfigKey, builtinConfigDefaults, resolveConfigEntryForKey, tuning catalog ...); no manifest, launcher, or protocol change." — bearing: supports
- 261008-bug-ws-git-merge-switches-worker-occupied-root (2026-11-15, 01f87868): "Non-release dispatch collapses structured diagnostics to error text, so recovery guidance is included in the refusal reason." — bearing: constrains
- 261128-feat-ws-dashboard-gallery-git-page (2026-11-28, b3754439): "review-ledger JSON keys are state, has_ledger, frontier{base,head,verdict,ref}, track, legacy_mode, merges_behind, lines_behind, merges_threshold, lines_threshold, ... nudge, nudge_text" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsreview/config.go, wsreview/checkpoint_status.go, mcp/git_merge.go, mcp/server_dispatch_git_worktree.go, mcp/server_schemas_workspace.go, mcp/server_schemas_tickets.go, wsconfig/scope.go, wsdashboard/reviewledger.go, dashboard-settings-catalog.json, wsi18n/tables/*.json, lead-run.md, lead-workflow-manual.md, review-config.md |
| scope.surface | cross-module | git.merge tool arguments watermark_override and reason, review.watermark_* config keys, CheckpointStatus.mode JSON field, wsreview policy input |
| scope.new_public_symbol | yes | exported wsreview policy type and CheckpointStatus.Mode field; wsconfig Item constants for the three review keys |
| scope.new_type_contract | yes | wsreview policy input threaded into checkpointStatusFound; implMergeAcknowledgement gains watermark fields (mcp/git_merge.go:17-21) |
| scope.test_surface | existing | wsreview/checkpoint_test.go, checkpoint_status_test.go, config_test.go; mcp/git_merge_test.go, review_watermark_checkpoint_test.go; wsrsrc and wspackage drift tests |
| complexity.reuse_points | confirmed | git_merge_size.go key pattern, ResolveTrackWith, checkpointStatusFound, release_target_override pin checks at git_merge.go:275-286, wsreview.Append bootstrap |
| complexity.side_effect_risk | moderate | new refusal in a lead-only merge path before any mutation; fail-open design and unchanged non-review-track merges limit blast radius |
| risk.correctness | moderate | gate predicate shared with nudge, legacy mode and per-threshold config-vs-file precedence, and pin reuse each carry edge cases |
| risk.fit | moderate | reverses the recorded advisory-only watermark decision (see Prior Decisions) and splits the non-release refusal shape for one diagnostic |
| risk.test | moderate | many surfaces (config, gate, override, nudge text per call site, dashboard, i18n tables in 11 locales, rsrc mirror) need new tests |
| risk.security_or_contract | moderate | adds a policy-override argument pair on a lead-only tool and changes a refusal contract; the override is pinned to OIDs and audited in the commit message but owner approval is prompt-level only |

## Phases

### Phase 1: Policy config, git.merge gate, override, and nudge escalation

Runtime work in `agents-plugin-tool/`.

1. Config keys per (1941): declare the three keys beside the
   `git_merge_size.go` pattern, with item constants and project default scope
   in `wsconfig/scope.go`. Add them to every built-in registration list that
   lists `gitMergeSizeKeys` (search `gitMergeSizeKeys...`: config entry
   lookup, settings rules, `config.list` tuning knobs). Reserve `review.`. Add
   catalog rows (`section: "workflow"`, `control: "choice"` for the mode,
   `control: "number"` for the thresholds; the catalog's field is `control`,
   `wsdashboard/assets/dashboard-settings-catalog.json:4`) and label and
   description strings in every locale table under `internal/wsi18n/tables/`.
2. Policy resolution in `wsreview`: one resolver per (1949) (mode plus each
   threshold, and whether a non-builtin config scope set it) merged with
   `_review.local.md` per the (1941) precedence. The mcp layer calls it with
   the caller's session resolver, or built-in defaults when the call has no
   `session_key`. The checkpoint status/nudge
   computation takes the merged policy. `off` yields no nudge text, `nudge`
   keeps today's text verbatim, and `require` yields the mandatory text
   ((1943) content: counts, thresholds, range, debt-reset judgment and
   disclosure, and that `git.merge` into the track is refused until a
   stamp committed on the track advances the frontier). Every current nudge call site uses it:
   `workflow_manual.go` (fresh and continue paths), `session_state.go`
   (`route.*` mode entry, `route.resolve_implement`), and
   `server_dispatch_tickets_playbook.go` (`tickets.close`).
3. Gate in `mergeImplBranch` per (1940)/(1947): the frontier comes from the
   ledger blob at the target track tip ((1947) ledger source), with the
   counts and predicate from the shared checkpoint computation. Diagnostic
   code `review_watermark`, classification `must_resolve`. The reason states
   the counts and thresholds (or the legacy count), the frontier head, the
   track, and the sweep range. The resolution names three routes: sweep,
   commit the stamp on the track, and retry; a user-approved debt reset per
   (1943), committed on the track, then retry; or the (1942) override on the
   user's explicit approval. Return the structured result per (1948).
4. Override per (1942): schema properties in `server_schemas_workspace.go`
   (and the `git.merge` description), dispatch parsing in
   `server_dispatch_git_worktree.go`, acknowledgement fields, validation,
   the advisory diagnostics, and the commit-message bullet.
5. `review.stamp` schema descriptions per (1943).
6. Dashboard `review-ledger` route per (1949).

Verification:
- `go -C agents-plugin-tool test ./internal/wsreview ./internal/mcp
  ./internal/wsdashboard ./internal/wsi18n ./internal/wspackage`, covering:
  - Policy precedence: a config-set threshold beats the file line, the file
    line beats the builtin, a config threshold leaves legacy-only mode,
    `staleness:`-only with no config stays legacy.
  - Nudge text per mode at each call site's helper.
  - The gate fires at exactly the threshold for merges and for lines, and
    not one below. No gate in `off` / `nudge`, for a non-track target, or
    with a missing ledger.
  - Ledger source: the root checked out on an `impl/*` branch whose ledger
    copy predates a sweep stamp committed on the track merges without a
    refusal. An uncommitted stamp in the working tree does not clear the
    gate. A track tip without the ledger file does not gate.
  - A `git.merge` without `session_key` gates under the `require` default.
  - The structured refusal carries `source_oid`, `target_oid`, and the
    diagnostic with a nil tool error, and HEAD and both refs are unchanged.
  - Override: a missing or blank `reason`, missing OIDs, and moved tips
    are each refused with the structured shape, including when the gate
    would not fire (mode `nudge`, a non-track target). A valid override merges, carries the advisory and the
    commit bullet, and leaves the ledger file byte-identical. An unused
    override merges with `watermark_override_unused`.
    `release_target_override` alone does not pass the watermark gate, and
    `watermark_override` alone does not pass the release-target gate.
  - `tickets.close` (or `tickets.move`) succeeds while the watermark is over
    threshold in `require` mode.
  - `review.stamp` with `bootstrap` + `debt-reset` round-trips through
    `ParseFrontier`.
  - Dashboard `review-ledger` route (1949): with config-set thresholds and
    each mode, the JSON reports the same `merges_threshold`,
    `lines_threshold`, and `mode` the gate uses.
  - Settings catalog and registry drift tests (`-run 'Settings|Manifest'`).
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.

### Result (5006a3947) - 2026-12-01

- Landed the project-scoped policy keys, Settings rows and all 11 locale
  translations (`e50d8e90d`), shared config/file threshold resolution,
  committed-target watermark inspection, structured refusal, strict pinned
  overrides and audit bullets, effective-policy nudges, and dashboard status
  (`4e852288e`). The gate shares the checkpoint predicate and never writes
  the ledger. `off` and `nudge` skip gate inspection; require-track inspection
  reads the fallback once and the pinned ledger blob once, then uses the
  existing local-only merge-base/log/diff metrics. No new persisted store;
  settings use the existing Type 5 config files.
- Lead-approved contract-reality adjustment to (1949):
  `mcp/server_sessions.go:310-325` and
  `TestKeylessRootAwareCallRequiresSessionKey` require a session key for
  root-aware tools. Retained unconditional keyless MCP authentication
  rejection. Tests separately cover nil `PolicyLookup` defaulting to require
  inside `mergeImplBranch`, and structured watermark refusal with a valid
  lead session (`8a960d149`). No authentication policy was weakened.
- Compressed the additive `git.merge` schema to meet the existing 1450-byte
  model-visible budget, preserving the approval/pin contract (`5006a3947`).
- All Go verification ran on w5090. Focused watermark/checkpoint/settings/
  manifest/schema/golden tests passed; focused `-short -race` passed for
  `wsreview`, `mcp`, and `wsdashboard`. In the full lite run the six ticket
  packages passed: `mcp` 176.580s, `wsdashboard` 54.255s, `wsreview` 2.161s,
  `wsi18n` 6.407s, `wspackage` 0.023s, and `wsrsrc` 0.822s, with four exact
  baseline tests excluded as detailed below. The unfiltered named-package
  run was not clean. Package asset generation/check passed. Stdio/CLI smoke
  passed using a temporary Git fixture because remote sync omits `.git`;
  the fixture was removed. Local diff, JSON, LF, and attribution checks passed.
- Independent lite review of `b5c871f6c..8a960d149` was clean with no findings.
  The later schema wording/fixture correction received its affected checks;
  lite requires no second review pass. No in-scope findings remain.

Verification limits outside this ticket:

- The named-package run exposed unchanged baseline failures in
  `TestClaudeSpawnIdiomRendersAtEverySite` and
  `TestSpawnIdiomSitesListIsComplete` (the explore template no longer
  declares SpawnIdiom), `TestPersonaPresetsHaveReplyBubbleTraits`
  (8597/8399-byte prompts exceed 8192), and
  `TestCSSClassesDoNotCollideAcrossModules` (`.bot-btn`, `.btn`, `.gear`,
  `.rfoot`, `.shell-bottom`). Their test and relevant input paths are
  unchanged from `b5c871f6c`. The subsequent `ci-test-shard.sh lite all`
  excluded only these four test names, using anchored `-skip` alternatives.
- That broader run still failed in untouched `wsagent` tests:
  `TestAgentRenderedPlaybookPromptReachesChildAndKeepsCaps`
  (undeclared ExploreAgent), `TestAgyStallCutoffWorkerUsesItsOwnLog`
  (timeout), `TestCompactCutSpawnedWorkerSettlement/descendant_resume`
  (result mismatch), and `TestCommonCodeHasNoHarnessNameBranch`
  (unchanged `wsdashboard/plan_usage_token_matrix.go`), plus untouched
  `wswhiteboard.TestCodeBlocksScriptReachesEveryPageAndFrame` (shared form
  script order). These baseline/environment failures were reported to the
  lead; no unrelated fixes or further broad reruns were made. The broad
  suite is not claimed as passing.

### Phase 2: Lead playbook and documentation text

Depends on Phase 1 (it cites the landed diagnostic code and argument names).

- `agents-plugin/rsrc/lead-run/lead-run.md`, at the `done` + `next: merge`
  step: a `review_watermark` refusal is not retried blindly. Run
  `lead-review` over the reported range, or propose the debt reset the
  refusal describes; commit the resulting ledger stamp on the track, then
  retry. `watermark_override` only on the user's
  explicit approval for this merge, passing their reason and the refusal's
  OIDs.
- `agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md`, at the
  branch-integration bullet: in `require` mode a merge into the review track
  is refused over the watermark threshold. The watermark advisory is then an
  instruction, not advice, and the same three routes apply. At the
  parallel-mode wave-landing bullet: the gate counts the track tip before
  each merge, so a clean `merge_plan` wave can be refused partway once an
  earlier landing reaches the threshold; stop the wave and take a route
  rather than re-planning around the refusal.
- `agents-plugin/rsrc/review-config/review-config.md`: its template does not
  document `## Checkpoint Nudge` today, though `wsreview` parses it
  (`wsreview/config.go:70-150`). Add it as an optional template section
  (`merges:`, `lines:`, `staleness:` legacy, and `exclude:` lines), with a
  one-line note that the `review.watermark_*` config keys win per (1941)
  and that `exclude:` is file-only. Technical (handler): document the
  fallback where the file is authored, over leaving the fallback
  undocumented.
- Regenerate the rsrc manifest and the byte-identical wsflow rsrc mirror per
  `ai-docs/manuals/wsflow-mirroring.md`.

Verification:
- `go -C agents-plugin-tool test ./internal/wsrsrc ./internal/mcp` (rsrc
  manifest, wsflow mirror, and playbook render drift).
- `python3 -m unittest discover agents-plugin-wsflow/tests`.
- Re-read the changed text as a lead in a project that has never heard of
  devenv (`shipped-surface-boundary.md`).

### Result (5006a3947) - 2026-12-01

- Updated the three canonical lead-run, workflow-manual, and review-config
  documents (`78be08231`) with the three recovery routes, committed-track
  stamp requirement, one-merge approval/pin contract, wave stop, and optional
  file fallback including legacy staleness and file-only exclusions.
- Regenerated both resource manifests and the three byte-identical wsflow
  mirrors (`4e852288e`), then the six Claude/Codex/Pi lead-run and workflow
  wording goldens (`5006a3947`). Other fetched goldens were unchanged; the
  temporary fetch directories were removed.
- Verification on w5090: manifest and wsflow mirror regeneration tests
  passed; full `wsrsrc` passed; affected MCP render/golden checks passed;
  `python3 -m unittest discover agents-plugin-wsflow/tests` passed 22 tests
  with two skips; package asset generation/check passed. The MCP full-lite
  evidence and baseline exclusions are recorded in Phase 1 above.
- Re-read the changed text against the downstream shipped-surface boundary.
  Independent fresh-read prose audit found no issue in the new text; its
  four suggestions concerned unchanged baseline style and were left outside
  this feature's scope, preserving authority and stop conditions.
