---
title: "원격 메일 첨부(ws:attach) 세션 스크래치패드 outbox/ 허용 및 거부 오류 안내 개선 (#453)"
related:
  261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers: "predecessor (.done); introduced ws:attach sender roots and wsattach.Resolve"
  261210-feat-session-shared-scratchpad-dir: "predecessor (.done); introduced the session scratchpad layout and WriteRoot reach"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f1aeaf2956d0061f
sage-review-completeness-reviewed: f1aeaf2956d0061f
completed: 2026-12-25
---

# Allow Session Scratchpad `outbox/` for Remote Mail Attachments (`ws:attach`) and Improve Rejection Error (#453)

## Background

When an agent attaches a render, screenshot, or artifact stored in its session scratchpad (`~/.cache/ws@.../scratch/<rootReplyID>/...`) to a remote mail via `<ws:attach path="..."/>`, sender-side validation rejects the file as `outside the allowed folders` (dogfood `#453`). Because local mail sends do not resolve `<ws:attach>`, the failure hits only remote/room/mesh sends and forces workarounds that copy artifacts into untracked worktree folders (risking worktree pollution or accidental loss during cleanup).

Code inspection established the exact boundary:

- `internal/mcp/mailbox_tools.go:244-252` dispatches remote sends through `s.sendRemoteAttachments` (`internal/mcp/mailbox_attachments.go:9-26`), which builds `AttachSendRequest.Roots` from five directories (`entry.root`, session inbox, `layout.ReviewDir`, `layout.ReportDir`, `layout.PromptDir`). All three remote attachment callers (`wsremote/attachment_send.go:68`, `room_attachments.go:149`, `transfer_request.go:64`) consume `req.Roots` and pass it to `wsattach.Resolve` (`internal/wsattach/resolve.go:43-121`).
- `wsattach.Resolve` already enforces strict security guards across every allowed root: `.git` rejection, credential/sensitive-path deny list (`wssensitive.HomeRelative()`, cache `dashboard/` and `auth/`, `wscred` paths, credential env vars), `EvalSymlinks` ancestor containment via `os.SameFile`, regular-file + single-hard-link check, size cap, and TOCTOU re-`EvalSymlinks`.
- The real trade-off is therefore not credential exposure, but whether general scratchpad internals (spilled `do-out/` dumps, `pprof` profiles, `agents/` child handoffs) should be remotely attachable.
- Separately, the current `attachment_rejected` error (`wsattach/descriptor.go:136-144`) states only `"outside the allowed folders"` without telling the sender which folder categories are allowed (while `wsattach/resolve_test.go:36` enforces that `Detail` must remain path-free and never contain `filepath.Dir(path)`).
- Scratch write reach (grounded fact): `wsfs.ScratchBinding.WriteRoot` (`internal/wsfs/file_intent.go:126-129`) lets hosted `read-only` children write only their own `agents/<reply-id>/` folder, so only the lead and `workdir-write`/`full` children can stage files into `<SessionDir>/outbox/` through `ws/fs.write`/`ws/fs.edit`.

On WB topic `remote-attach-scratchpad-boundary` (panel `p372`), the Owner confirmed `(7537)=a`: allow ONLY a dedicated opt-in `outbox/` subfolder inside the session scratchpad alongside the baseline UX improvement listing allowed root categories in rejection errors.

## Decisions

- `(7537)` **[policy, owner-confirmed: `'7536,7537=a'` on WB `remote-attach-scratchpad-boundary`, panel `p372`]** Allow ONLY the session scratchpad's dedicated opt-in `outbox/` subfolder (`<SessionDir>/outbox`, i.e., `<cacheRoot>/scratch/<rootReplyID>/outbox/`) as an allowed sender-side root for remote `<ws:attach>` attachments, paired with an improved rejection error naming the allowed folder categories.
  - `Rejected:` Option b (exposing the entire session scratchpad root — widens remote attachment reach to spilled tool outputs in `do-out/`, `pprof` profiles, and child handoffs) and Option c (status quo without `outbox/` — forces recurring temporary copies into untracked worktree folders).
- `(7920)` **[technical, auto-confirmed]** **Single sender-side root injection point:** Add the optional `outbox/` root inside `internal/mcp/mailbox_attachments.go` when constructing `AttachSendRequest.Roots`, resolving the session's scratchpad binding via `s.fileWrites.Scratch` with the same nil-check pattern used in `internal/mcp/do_spill.go:24-32`. `Scratch` is a value-typed `wsfs.ScratchBinding` whose zero value means no scratchpad (`internal/wsfs/file_intent.go:73-76`), so the guards are `s.fileWrites == nil` and `s.fileWrites.Scratch.SessionDir() == ""`. When `s.fileWrites == nil` or `SessionDir() == ""` (disabled bindings such as Rig Studio or web-research-only sessions, `wsagent/scratch_root.go:78-102`, `wsfs/file_intent.go:97-111`), omit the `outbox/` root silently. Adding the root at `mailbox_attachments.go` uniformly covers all three `AttachSendRequest.Roots` consumers (`wsremote/attachment_send.go`, `room_attachments.go`, `transfer_request.go`) while leaving local sends untouched (no local `<ws:attach>` resolver exists).
- `(7921)` **[technical, auto-confirmed]** **Session-tree `outbox/` path (`<SessionDir>/outbox`):** Use `filepath.Join(binding.SessionDir(), "outbox")` (`<cacheRoot>/scratch/<rootReplyID>/outbox/`), matching `p372`'s `~/.cache/ws@.../scratch/<lead>/outbox/` contract so a lead and its subagents share one opt-in staging folder for remote-bound artifacts while keeping scratchpad root files, `do-out/`, and `agents/` outside `Roots`. Do NOT lazily create `outbox/` during `mailbox.send`; if `outbox/` does not exist yet, omit it cleanly (or let `Resolve` skip missing roots without granting authority).
  - `Rejected:` Per-agent `agents/<replyID>/outbox/` — breaks lead-to-remote attachment of renders/stills staged by child subagents and diverges from `p372`.
- `(7922)` **[technical, auto-confirmed]** **Mandatory symlink-root boundary guard on `outbox/`:** Because `wsattach.Resolve` resolves each configured root via `EvalSymlinks` (`wsattach/resolve.go:70-82`), a symlink placed at `<SessionDir>/outbox -> /external/dir` would otherwise promote an external directory into an allowed attachment root. Before appending `outboxDir` to `Roots`, validate `outboxDir` via `wsfs.CheckScratchBoundary(binding.CacheRoot, outboxDir)` (`wsfs/scratch_boundary.go:19`, matching `mcp/do_spill.go:47`) AND ensure a symlinked `outbox` directory itself (including one pointing to a sibling such as `do-out/` or another session's scratchpad inside `CacheRoot`) is rejected rather than admitted as a root (e.g., verify `Lstat(outboxDir)` is a real directory — not a symlink; see `(7943)` for the settled check shape). All existing `wsattach.Resolve` checks (`..` traversal, symlinks inside `outbox/` targeting siblings/other sessions/secrets, `.git`, hard links, size cap, TOCTOU) remain strictly enforced.
  - `Rejected:` Appending `filepath.Join(sessionDir, "outbox")` to `Roots` without verifying `outbox` itself is neither a symlink nor escaping `<SessionDir>` / `CacheRoot` — would allow a symlinked `outbox` directory to bypass scratch containment.
- `(7923)` **[technical, auto-confirmed]** **Path-free, label-only rejection error UX:** Extend `wsattach`'s outside-roots rejection detail (`wsattach/descriptor.go:136-144` and `wsattach/resolve.go`) to name the allowed folder categories by human-readable label ONLY (zero absolute host paths in `Detail`, preserving `wsattach/resolve_test.go:36`'s invariant that `Detail` never contains `filepath.Dir(path)`), while preserving the exact `"outside the allowed folders"` prefix/substring so existing tests (`wsattach/resolve_test.go:36,56-57,102`, `wsremote/attachment_send_test.go:169,177`) remain compatible — e.g. (wording and label source settled by `(7940)`):
  `"outside the allowed folders (worktree, session inbox, review/report/prompt artifact folders, scratch outbox/)"`
  Update `agents-plugin-tool/internal/wsremote/attachments.md:137-143` (allowed roots list and documented rejection wording) to match.
  - `Rejected:` Emitting absolute root paths in `Detail` (violates path-free test and leaks host filesystem paths) or replacing `"outside the allowed folders"` with a different string (breaks substring assertions and caller recognition).
- `(7924)` **[technical, auto-confirmed]** **Tool description & shipped-surface alignment:** Check the generator source for `mailbox.send`'s description (`internal/mcp/tools_generated.go` and `testdata/tools_golden.json`) and `doc_return_shape_test.go`. If updating `mailbox.send` description to mention scratchpad `outbox/` fits cleanly within existing description/golden guards, keep the wording strictly project-neutral (`ai-docs/manuals/shipped-surface-boundary.md`) and regenerate `tools_generated.go` + `testdata/tools_golden.json`; otherwise rely on the improved self-recoverable rejection error message without breaking tool-description limits. Settled by `(7944)`: the guards fit, so the description is updated.
- `(7925)` **[announced, auto-confirmed]** Compatibility tier is **T0** (`ai-docs/manuals/release-compatibility.md`): sender-only widening of `AttachSendRequest.Roots` plus label-only refusal text under the existing `attachment_rejected` code. Wire `Descriptor` format and receiver staging (`wsremote/attach_stage.go:226`) are unchanged; an older sender simply rejects `outbox/` paths pre-upload with `attachment_rejected` and zero data loss; no `release-compatibility.md` scenario row needed (Row 93 remains unallocated).
- `(7940)` **[technical, auto-confirmed]** **Static label list inside `wsattach`:** Keep `Resolve(path string, roots []string)` and `AttachSendRequest` unchanged and emit the category list from one unexported `wsattach` constant used by every outside-roots rejection site (`resolve.go:47,57,84,110`). The wording names the outbox as an existing `outbox/` folder in the session scratchpad and tells the sender to use an absolute path for files outside the worktree (relative paths join onto `roots[0]`, `resolve.go:52-54`), e.g. `"outside the allowed folders (worktree, session inbox, review/report/prompt artifact folders, or an existing outbox/ folder in the session scratchpad; use an absolute path outside the worktree)"`. `attachments.md` records that the list is static, names the categories the MCP layer may pass, and notes that sessions without a scratchpad binding see the outbox label but still fail closed.
  - `Rejected:` Caller-passed labels (new `AttachSendRequest`/`Resolve` field) — adds a type contract across all three `wsremote` callers for a message-only gain; unbound sessions retrying an outbox path get the same fail-closed rejection.
- `(7941)` **[technical, auto-confirmed]** **Residual outbox swap race is documented, not re-checked:** A swap of `<SessionDir>/outbox` to a symlink between the MCP pre-check and `Resolve`'s root `EvalSymlinks` (`resolve.go:75`) is not re-verified after `Resolve` (post-open re-resolution at `resolve.go:108-110` covers the file path only). Record this residual risk in `attachments.md` and in a short code comment at the root-construction site; the deny list, `.git`, single-link, and size checks still apply, and any writer able to swap `outbox` can already copy readable files into it.
  - `Rejected:` A post-`Resolve` `CheckScratchBoundary` re-check — needs a new hook in all three `wsremote` callers or a new `Resolve` contract for no reach reduction beyond what an `outbox/` writer already has.
- `(7942)` **[technical, auto-confirmed]** **Daemon-side diagnostic for a refused outbox:** When `outbox` exists but fails `CheckScratchBoundary` or the `Lstat` real-directory check, write one daemon-side log line (host paths allowed in the daemon log only) and omit the root; the agent-facing `Detail` stays path-free and unchanged.
- `(7943)` **[technical, auto-confirmed]** **Outbox check shape:** Admit `outboxDir` only when `os.Lstat(outboxDir)` reports an ordinary directory (no symlink, irregular, or reparse bits) AND `wsfs.CheckScratchBoundary(binding.CacheRoot, outboxDir)` passes. That `Lstat` walk below the canonical `CacheRoot` (`wsfs/scratch_boundary.go:23-45`) already proves `outbox` is lexically inside `<SessionDir>` with no linked component, so no separate `EvalSymlinks` realpath comparison against `<SessionDir>` is added (it is redundant and can falsely fail on aliased temp roots such as macOS `/var` → `/private/var`).
- `(7944)` **[technical, auto-confirmed]** **Update the `mailbox.send` description:** Extend the attachment sentence in `internal/mcp/toolsot/09_mailbox.d.ts:5` with one project-neutral clause naming the allowed sources including an `outbox/` folder in the session scratchpad, update `mailboxSendAttachmentDoc` (`doc_return_shape_test.go:36`) to the exact new suffix, and regenerate `tools_generated.go` (`go generate ./internal/mcp`) and `testdata/tools_golden.json`; no description byte cap exists in `internal/mcp` tests.
  - `Rejected:` Relying only on the rejection error — agents would discover `outbox/` only after a failed send.
- `(7926)` **[technical, auto-confirmed]** Verify during grounding/implementation that `"outbox"` does not collide with any reserved scratchpad directory segment (`wsstate/scratch.go`, `wsstate/paths.go`, `mcp/do_spill.go`) and that existing scratchpad idle-TTL GC (`wsstate/gc_scratch.go`, `ScratchIdleTTL` 7d) reclaims stale `outbox/` contents automatically as part of `<SessionDir>` cleanup.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/) — any updated error text or tool description must be downstream-neutral.
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/) — MCP tool/golden regeneration workflow if `mailbox.send` description changes.
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/) — strict T0; wire `Descriptor` and receiver `wsremote/attach_stage.go` untouched.
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/) — minimal `Lstat`/boundary check only on the remote attachment send path; never create directories or walk the scratchpad unnecessarily.
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/) — unified wait criteria `wstestutil.Wait*`, OS/CI parity guards; avoid POSIX-only permission assertions without a Windows guard.
- **Out of scope:**
  - Allowing arbitrary files directly under `<SessionDir>/` root, `do-out/`, or `agents/`.
  - Adding a local `<ws:attach>` resolver.
  - Changing the remote attachment wire protocol, `Descriptor`, or receiver staging (`wsremote/attach_stage.go`).
  - Auto-creating `outbox/` during `mailbox.send` or changing scratchpad TTL policy.

## Prior Art

- `internal/mcp/do_spill.go:17-50` and `internal/wsfs/scratch_boundary.go:19`: `s.fileWrites.Scratch` nil-check and `CheckScratchBoundary` confinement pattern.
- `internal/wsattach/resolve.go:43-189`: `os.SameFile` ancestor containment, deny list, hard-link, and TOCTOU verification.
- `internal/wsremote/attachments.md:137-143`: documented sender-side allowed roots and rejection error wording.
- `internal/wsfs/scratch_boundary.go:23-45`: `CheckScratchBoundary` walks the lexical path below `CacheRoot` with `os.Lstat` and errors on any existing component that is a symlink, reparse point, irregular file, or non-directory, without resolving links; missing trailing components return `nil`. A symlinked `<SessionDir>/outbox` therefore fails this check whatever its target (outside `CacheRoot` or a sibling inside it), while a missing `outbox/` passes it.
- `internal/mcp/do_spill_test.go:40`: existing `wsfs.ScratchBinding{CacheRoot, RootReplyID, ReplyID}` test fixture pattern.

## Prior Decisions

- 261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers (2026-12-07, Decisions): "restricts allowed paths by default to the sending session's worktree plus its session inbox, artifacts, and tracked mockups directories" — bearing: constrains
- 84a1d7eaa7 (2026-12-08, commit): "Authorize only path.generate's worktree artifact folders, not their parent (which also holds session and agent metadata)." — bearing: supports
- 793941af20 (2026-12-08, commit): "keep wsattach independent of wsremote/wsdashboard and reuse wsblob limits and strict key codecs." — bearing: constrains
- 31fa3de270 (2026-12-08, commit): "Containment now caches each resolved directory root identity once per Resolve and compares target ancestors with os.SameFile" — bearing: supports
- 3cc0f0f87f (2026-12-08, commit): "Retained the existing protected location detail because TestResolveSymlinksAndHardlinks and the sensitive-child regressions already pin it" — bearing: supports
- c84d34b3c3 (2026-12-08, commit): "Regenerated internal/mcp/tools_generated.go through go generate ./internal/mcp (server_schemas.go directive)" — bearing: constrains
- 261210-feat-session-shared-scratchpad-dir (2026-12-10, Decisions): "Hosted read-only children may read anywhere in <cacheRoot>/scratch/<root-reply-id>/ and write only inside their own isolated subfolder" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/mcp/mailbox_attachments.go, internal/wsattach/resolve.go or descriptor.go, internal/wsremote/attachments.md, internal/mcp/toolsot/09_mailbox.d.ts plus generated tools_generated.go and testdata/tools_golden.json, tests in mcp, wsattach, wsremote |
| scope.surface | cross-module | mcp sender roots feed wsattach.Resolve through wsremote callers attachment_send.go:68, room_attachments.go:149, transfer_request.go:64 |
| scope.new_public_symbol | no | (7940) uses an unexported wsattach label constant; Resolve(path string, roots []string) at resolve.go:43 keeps its signature |
| scope.new_type_contract | no | wire Descriptor unchanged per (7925); AttachSendRequest at wsremote/attachment_context.go:35-38 unchanged per (7940) |
| scope.test_surface | existing | mcp/mailbox_attachments_test.go:24-90 TestMailboxAttachmentHookRootsAndReceipt asserts exact 5-root DeepEqual at 67-68; wsattach/resolve_test.go:36,56-57,102; wsremote/attachment_send_test.go:158-219; mcp/doc_return_shape_test.go:36,89-96,164-171 |
| complexity.reuse_points | confirmed | wsfs.CheckScratchBoundary scratch_boundary.go:19; ScratchBinding.SessionDir file_intent.go:102-111; doSpiller guard do_spill.go:24-32; fixture do_spill_test.go:40 |
| complexity.side_effect_risk | moderate | widens remote attachment roots for every remote, room and mesh send and changes rejection detail text pinned by existing tests |
| risk.correctness | moderate | symlinked or late-swapped outbox root handling; Resolve re-resolves roots via EvalSymlinks at resolve.go:75 independently of any pre-check, and post-open re-resolution at resolve.go:108-110 covers the file path only; residual race documented per (7941) |
| risk.fit | moderate | prior decision 793941af20 keeps wsattach independent of wsremote and wsdashboard while category labels describe mcp-layer roots |
| risk.test | moderate | symlink and hard-link negative cases need OS/CI parity guards per testing.md; exact-roots DeepEqual test must change |
| risk.security_or_contract | high | expands the remote file-exfiltration boundary to a scratchpad subfolder; rejection detail must stay path-free per resolve_test.go:36 |

## Phases

### Phase 1: Add Guarded Scratchpad `outbox/` Attachment Root and Label-Only Rejection Error

1. **Sender-side `outbox/` root wiring (`internal/mcp/mailbox_attachments.go`):**
   - Inspect `s.fileWrites.Scratch` (skipping cleanly when nil, disabled, or `SessionDir() == ""`).
   - Compute `outboxDir := filepath.Join(sessionDir, "outbox")`.
   - Validate per `(7943)` that `outboxDir` exists as an ordinary non-symlink directory (`os.Lstat`) and passes `wsfs.CheckScratchBoundary(binding.CacheRoot, outboxDir)` (blocking symlinked `outbox` directories pointing either outside `CacheRoot` OR to sibling/other-session scratchpad directories such as `do-out/`, `agents/`, or `scratch/<other>/`). Never auto-create `outbox/` during send. On an existing-but-refused `outbox`, emit the `(7942)` daemon-side log line and omit the root.
   - Add the `(7941)` residual-swap-race comment at the root-construction site.
   - Append the validated `outboxDir` to `AttachSendRequest.Roots` (covering remote, room, and mesh attachment paths uniformly).
   - Confirm no reserved-segment collision in `wsstate/scratch.go` / `wsstate/paths.go` / `wsstate/gc_scratch.go`. Grounded 2026-12-25: the only reserved scratchpad segments are `scratch` and `agents` (`wsstate/scratch.go:23-28`); repository `outbox` matches in `internal/wsremote` are SQLite outbox tables/types, not scratchpad paths; `GCScratch` (`wsstate/gc_scratch.go:58-111`) removes the whole `<cacheRoot>/scratch/<root-reply-id>` entry after `ScratchIdleTTL` (7d, `wsstate/scratch.go:31`) and inspects only `agents/` for liveness, so `outbox/` is reclaimed with its session.
   - Keep `entry.root` as `Roots[0]`: `Resolve` joins relative `<ws:attach>` paths onto `roots[0]` (`wsattach/resolve.go:52-54`), so the `outbox/` root is appended, not prepended.
2. **Label-only rejection error UX (`internal/wsattach/`, `internal/wsremote/attachments.md`):**
   - Grounded sites: `Resolve(path string, roots []string)` (`wsattach/resolve.go:43`) emits `"outside the allowed folders"` at `resolve.go:47`, `:57`, `:84`, and `:110` (post-open re-resolution) through `rejected(name, reason)` (`wsattach/descriptor.go:142-144`); `Resolve` currently receives no root labels.
   - Update the outside-roots rejection detail (`wsattach/descriptor.go` / `wsattach/resolve.go`) per `(7940)`: one unexported static label constant used at all four sites, preserving the `"outside the allowed folders"` prefix while naming allowed root categories by label only (zero absolute host paths in `Detail`).
   - Update `agents-plugin-tool/internal/wsremote/attachments.md:137-143` (roots list including the scratchpad `outbox/`, the static label list per `(7940)`, the `(7941)` residual swap race, and documented error text; line 140 currently names `*wsremote.Error`, while the type is `wsattach.Error` at `wsattach/descriptor.go:136-139`).
   - Update the `mailbox.send` tool description per `(7944)` (project-neutral per `shipped-surface-boundary.md`) and regenerate. Grounded: the description source is `internal/mcp/toolsot/09_mailbox.d.ts:5`, generated by `//go:generate go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go` (`internal/mcp/server_schemas.go:8`) into `tools_generated.go:469` and pinned by `internal/mcp/testdata/tools_golden.json:3442` (`tool_golden_test.go:13`); `doc_return_shape_test.go:36` pins the exact attachment suffix `mailboxSendAttachmentDoc` and strips it at `:89-96` and `:164-171`, so changing that sentence requires updating the constant too; no description byte-length cap was found in `internal/mcp` tests.

#### Verification

- **Positive cases (`internal/mcp/mailbox_attachments_test.go` and/or `internal/wsremote/attachment_send_test.go`):**
  - `TestMailboxAttachmentHookRootsAndReceipt` (`internal/mcp/mailbox_attachments_test.go:24-90`, exact 5-root `reflect.DeepEqual` at `:67-68`) is updated to cover the bound-scratchpad case (6 roots with a real `outbox/`) and the unbound/missing-outbox case (unchanged 5 roots).
  - Regular file inside `<SessionDir>/outbox/` (including nested subdir `<SessionDir>/outbox/renders/still.png`) resolves and attaches cleanly on remote send.
  - Session with nil or disabled `ScratchBinding` (e.g., Rig Studio / web-research-only) continues working for existing 5 roots with no panic and rejects scratch paths cleanly.
  - Missing `<SessionDir>/outbox/` is NOT auto-created on send and rejects cleanly.
- **Security & confinement negative cases:**
  - File directly in `<SessionDir>/` root, `<SessionDir>/do-out/`, or `<SessionDir>/agents/` is rejected with `attachment_rejected`.
  - `..` traversal from `<SessionDir>/outbox/../do-out/x` is rejected.
  - Symlink inside `outbox/` targeting sibling (`do-out/`), another session's scratchpad (`scratch/<other>/outbox/`), or external sensitive file is rejected.
  - **Symlinked `outbox` directory itself** (`<SessionDir>/outbox -> /outside/dir`, `<SessionDir>/outbox -> <SessionDir>/do-out`, and `<SessionDir>/outbox -> <cacheRoot>/scratch/<other>/outbox`) is rejected and NEVER added to `Roots`.
  - Hard link and `.git` inside `outbox/` remain rejected.
- **Error UX & compatibility tests (`internal/wsattach/resolve_test.go`, `internal/wsremote/attachment_send_test.go`):**
  - Rejection `Detail` contains `"outside the allowed folders"`, names the allowed root categories including `outbox/`, and NEVER contains `filepath.Dir(path)` or absolute host root paths.
  - An existing symlinked or non-directory `outbox` produces the `(7942)` daemon-side log line while the agent-facing `Detail` stays path-free.
  - `doc_return_shape_test.go` passes with the updated `mailboxSendAttachmentDoc`, and `tool_golden_test.go` passes with the regenerated golden.
  - Existing attach/transfer/golden tests (`internal/wsattach`, `internal/wsremote`, `internal/mcp` targeted tests + `doc_return_shape_test.go` if description updated) pass, along with `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.

### Result (05f98a00e1) - 2026-12-25

- Implemented (7537)=a in `822d1ffd45`. Tagged remote sends can use an existing shared `<SessionDir>/outbox/` as their sixth root. The worktree remains first. Missing or disabled bindings and missing directories are silent. Refused directories produce one daemon diagnostic. No send creates an outbox.
- All four outside-root rejections now list candidate folders and advise an absolute path outside the worktree. The tool description, generated catalog, golden, suffix pin and containment guide agree. This is T0 against `v0.56.2`. The descriptor, staging, resolver signature and sensitive-path checks are unchanged.
- `wsstate/scratch.go` reserves no conflicting name. `GCScratch` removes the whole session tree after the existing seven-day idle period, including any outbox. The guide records the residual directory-swap interval (7941). The existing dashboard deny list can still reject inbox files under that cache (#519).
- `10cea203f4` keeps the five-root receipt test and adds a dedicated table for bound, unbound, missing and unsafe roots. The real sender tests exercise nested uploads, traversal, sibling and foreign scratch data, protected targets, links and path-free refusals. A temporary removal of the boundary check failed the linked-ancestor case. The check was restored before the test commit.
- Local verification passed both static guards, focused attachment tests, vet for `wsattach` and `wsremote`, and 24 focused MCP tests under `-short -race` including mesh, schema and generation checks. Linux `-short` passed 97 top-level tests across `wsattach`, `wsremote` and `wsstate`. The two case-sensitivity tests ran on complementary filesystems. The Windows junction subtest skipped on Linux. No test warnings. Two SSH transport warnings occurred across the cancelled queue entry and its replacement. `git diff --check` and the exact documented refusal check passed.
- Full review of `cdb516b296..05f98a00e1` recorded clean receipts for correctness, fit, tests and performance. No Critical or Important findings. The minor suggestions left for follow-up were a clearer absolute-path sentence, the existing inbox caveat (#519), a folder-name constant, test helper and case-field cleanup, a prose line wrap, an extra tool-response path assertion and a Windows junction fixture. To clarify `10cea203f4`, relative escape exercises the same containment branch as an outside file. Review verified the shared reason at the absolute-path conversion and post-open failure sites by inspection.
