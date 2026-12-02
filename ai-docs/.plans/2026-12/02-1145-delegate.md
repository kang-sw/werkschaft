# Plan: Unify Whiteboard References Under `<wb:relate>` & Separate `<wb:unrelate>` (T0)

## Context & Owner Decisions
- Owner decisions `(2001)=a`, `(2002)=a`, plus explicit directive `[wb-relate-unified-refs]^그러면 unrelate를 따로 두는 걸로 합시다.` (2026-12-02):
  1. **Unify topic-level references under `<wb:relate .../>` and add a separate `<wb:unrelate .../>` tag** for removing relations, instead of relying on `action="remove"` as the primary documented syntax.
  2. **Supported mutually-exclusive targets (exactly ONE target attribute per tag):**
     - **Agent:** `<wb:relate agent="id:<reply-id>" role?="..."/>` and `<wb:unrelate agent="id:<reply-id>"/>`
     - **Ticket:** `<wb:relate ticket="<stem>"/>` and `<wb:unrelate ticket="<stem>"/>` (adds/removes one ticket in `TopicDoc.Tickets`, safer than `<wb:topic tickets="..."/>` full overwrite)
     - **Related topic (`(2001)=a`):** `<wb:relate topic="<stem>" role?="..."/>` and `<wb:unrelate topic="<stem>"/>` — strictly for **non-blocking related/reference topic links**, keeping `<wb:state value="waiting" on="topic:..."/>` strictly for **blocking waiting dependencies**.
  3. **Strict T0 Compatibility:**
     - **Backward compatibility for `<wb:relate action="add|remove">`:** Keep `action="add|remove"` silently accepted on `<wb:relate>` (e.g., via `HiddenAttrs` or retained attribute handling so existing callers/tests/playbooks using `<wb:relate agent="..." action="remove"/>` never break; reject `action` on `<wb:unrelate>` or reject conflicting combinations cleanly). Document `<wb:relate>` (add) and `<wb:unrelate>` (remove) as the canonical surface in `whiteboard.md`.
     - **Backward compatibility for `<wb:topic tickets="...">`:** Keep `tickets` silently accepted on `<wb:topic>` via `wsxmlcmd.Group` hidden extras (`HiddenExtras`, mirroring `wb:close`'s `HiddenAttrs` pattern) so legacy callers keep working while error hints and `whiteboard.md` hide it as deprecated.
     - **On-disk / wire T0 transparency:**
       - `ticket` mutations update `TopicDoc.Tickets` directly (100% transparent to older binaries, `BoardDB`, `query.go`, `view.go`, `topictickets`).
       - `topic` relation storage uses additive `Entry` / `TopicDoc` fields that older binaries ignore/preserve via `Entry.unknown` (`entries.go:59`) — verify exact read/write preservation in tests so T0 holds without data loss!
  4. **Single-batch new topic creation:** Ensure a new `<wb:topic name="...">` containing only `<wb:relate .../>` (ticket, topic, or agent) touches/retains the topic (`store.go:771`, `topics.go:104-107`) rather than dropping it as empty.

## Required Manuals
Read before editing matching paths:
- `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first text in `whiteboard.md`)
- `ai-docs/manuals/skill-authoring.md` (before editing `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`)
- `ai-docs/manuals/wsflow-mirroring.md` (manifest hash/size sync & contract checks)
- `ai-docs/manuals/release-compatibility.md` (T0 verification)
- `ai-docs/manuals/dashboard-style.md` (for rendering related-topic chips/badges on the whiteboard UI)
- `ai-docs/manuals/performance.md` (RAM-first index/state, delta appends, zero extra file reads)
- `ai-docs/manuals/testing.md` (routine Go tests run ONLY remotely on `w5090`)

## Scope & Files to Inspect and Update
1. **`agents-plugin-tool/internal/wsxmlcmd/`:**
   - Add `HiddenExtras` (or equivalent hidden-attr support) on `Group` so deprecated `tickets` on `wb:topic` is silently accepted without appearing in unknown-attribute hints.
   - Verify `HiddenAttrs` support on `wb:relate` for legacy `action`.
2. **`agents-plugin-tool/internal/wswhiteboard/`:**
   - `commands.go`: declare `unrelate` (`Scoped: true`, `Empty`, `Attrs: []string{"agent", "ticket", "topic"}`) and extend `relate` (`Attrs: []string{"agent", "ticket", "topic", "role"}`, `HiddenAttrs: []string{"action"}`).
   - Implement unified `applyRelate` / `applyUnrelate` validation:
     - Require **exactly one** nonempty target attribute among `agent`, `ticket`, `topic`.
     - Validate `agent` (existing descendant-agent rules), `ticket` (valid non-empty stem, trim/no whitespace), `topic` (valid topic stem; reject self-link `target == current topic` with a clear error; decide cleanly how referencing an existing vs not-yet-created topic behaves — prefer matching `waiting_on` or validating stem format cleanly and resolving label when target topic exists).
     - `role` allowed on `agent` and `topic` on `<wb:relate>` (reject `role` on `ticket` or `<wb:unrelate>` if invalid, or document clearly).
     - Deduplicate idempotent adds and no-op/cleanly handle removing a non-existent relation.
   - Update `store.go` / `topics.go` / `entries.go` / `db.go` / `query.go` / `view.go` / `page.tmpl` (and whiteboard CSS/JS if needed):
     - Store topic-to-topic relations cleanly in append-only entries + in-memory `TopicDoc` / `BoardDB` projection (T0-safe additive JSON fields, zero extra file touches).
     - Expose related topics in `whiteboard.query` output (when present) and render them on the whiteboard topic card/header as clickable `<ws:wref>`-style chips/links distinct from blocking `topicdeps` (`waiting on`).
     - Update `touchCommand` / topic creation logic so `<wb:relate>` keeps a newly created topic alive in a single batch.
3. **Playbook & Manifest (`agents-plugin-wsflow/`):**
   - Update `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`:
     - Remove `tickets?` from the `wb:topic` command table/prose.
     - Document `<wb:relate agent="..." role?="..."/>`, `<wb:relate ticket="<stem>"/>`, `<wb:relate topic="<stem>" role?="..."/>`, and `<wb:unrelate agent|ticket|topic="..."/>` concisely (keep token budget tight!).
     - Clearly distinguish `<wb:relate topic="..."/>` (non-blocking related topic) from `<wb:state value="waiting" on="topic:..."/>` (blocking dependency).
   - Update `agents-plugin-wsflow/rsrc/manifest.json` (recompute SHA256/size for `whiteboard.md` so `wsflow` contract tests & `scripts/generate-package-assets.py --check` pass).
4. **Tests:**
   - Unit tests in `internal/wsxmlcmd` (`HiddenExtras` on `Group`) and `internal/wswhiteboard` (all 3 targets for `wb:relate` & `wb:unrelate`, legacy `wb:relate action="add|remove"`, legacy `wb:topic tickets="..."`, mutual-exclusion errors, self-topic rejection, new-topic-with-relate-only, persistence/replay roundtrip, T0 unknown-field preservation, query & view rendering separating related topics from blocking `waiting on`).

## Verification
- Remote verification on `w5090` (NEVER run `go test` / `go build` locally on Windows):
  - Recipe: `bash D:/sys_lock.sh remote w5090 run <who> 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\client-error-colonial' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; ...'`
  - Regenerate gitignored `wspackage` embedded assets (`python3 scripts/generate-package-assets.py` + `--check`).
  - Run `go test -short ./internal/wsxmlcmd/... ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/mcp/...` and `go build ./cmd/ws-mcp`.
  - Run `agents-plugin-wsflow` Python contract test suite (`python3 -m unittest discover -s agents-plugin-wsflow/tests`).
  - Launch remote commands asynchronously and wait for completion notices — NEVER poll `exec.tail` or `sys_lock status` in a loop.
- Commit all changed files + this unchanged plan file via `ws/git.commit` on `impl/develop/wb-relate-unified-refs` (NO `Co-Authored-By` trailer). Keep worktree clean and retained; do NOT release or merge.
