# Plan: Companion Persona Prompt Mechanical Rotation & No-Truncation Delivery (`13=c`)

## Context & Settled Owner Decision (`13=c`)

Owner dogfooding feedback + confirmed design (`13=c`):
- **Core invariant:** Persona-related soul / voice prompts must **NEVER** be truncated when delivered to the session.
- **Single authority in system prompt (`<<<CHARACTERISTIC_SHEET>>>`):**
  1. **Remove per-turn `<ws-ambient>` `tone reminder` injection** (`Companion voice:` line) completely so the system prompt's full `<<<CHARACTERISTIC_SHEET>>>` is the sole authority (saving per-turn tokens and eliminating truncation/conflict).
  2. **Mechanical session rotation (`forceRotate`, 0 LLM summarization turns) on persona/character-sheet change** so a running Brain session immediately (or at turn idle boundary) swaps its system prompt (`instructions.md` / Pi `LeadSpec.Manual`) via `startLead()` -> `refreshCompanionPrompt()` while preserving recent conversation ring + session state (`<ws-restore cause="compaction">` + `<compaction-checkpoint>`).
  3. **Remove persona/soul truncation** across Puppeteer/ambient director (`FormatAmbientPersonaFromSheet`, currently 1200-rune cap) and launch/override sheet delivery (`formatCompanionLaunchSheet` / `companion_soul_prompt.go` soul/persona delivery), keeping structural safety escaping (`<`/`>` / fence safety) intact without silently cutting persona text with `…`.

Compatibility tier: **T0 transparent** (internal runtime prompt construction & session rotation only; no config keys, MCP schemas, SSE shapes, or on-disk storage formats change).

Read `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/shipped-surface-boundary.md` before editing.

## Required Implementation Scope

### 1. Remove per-turn `<ws-ambient>` `tone reminder` injection
- Files:
  - `agents-plugin-tool/internal/wsagent/ambient.go` (`conv.appendAmbient`, around lines 101–107)
  - `agents-plugin-tool/internal/wsagent/companion_prompt_source.go` (`companionToneReminder`, `CompanionPromptSource` interface)
  - `agents-plugin-tool/cmd/ws-mcp/companion_brain_persona.go` (`BrainToneReminder`)
  - `agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go` (`BuildCompanionBrainToneReminder`, `CompanionBrainToneReminder`)
- Stop appending `Companion voice:` in `conv.appendAmbient` so per-turn `<ws-ambient>` carries no truncated/redundant tone reminder.
- Check all references to `companionToneReminder`, `BrainToneReminder`, `BuildCompanionBrainToneReminder`, and `CompanionBrainToneReminder` across the repo:
  - Remove dead wiring cleanly (or check if any other caller/test relies on it; update/replace obsolete tests with tests asserting per-turn `<ws-ambient>` does NOT inject `Companion voice:` and that system prompt `<<<CHARACTERISTIC_SHEET>>>` is the single authority).
  - Keep changes in `companion_brain_prompt.go` surgical (note: another branch touches line 46 of `companion_brain_prompt.go` for VRM/Puppeteer mode neutrality — avoid gratuitous churn near line 46).

### 2. Mechanical rotation (`forceRotate`, 0 LLM summarization turns) on persona/character-sheet change
- Files:
  - `agents-plugin-tool/internal/wsagent/compaction.go` & `runner_operations.go` (check exact `compactRequest`, `compactIdle`, `rotateExternalSession`, `werk` loop handling)
  - `agents-plugin-tool/internal/wsdashboard/daemon.go` (or wherever `SetCompanionLiveChanged` / hooks live), `companion_memory_routes.go` (`handleCompanionSoulPost`, `handleCompanionMemoryPendingApprove`), and any other route mutating `persona.md` / `persona-preset` / `companion_pack` / `workflow.lang`
  - `agents-plugin-tool/cmd/ws-mcp/companion_runtime.go` & `cmd/ws-mcp/dashboard.go`
- **Add a clean `wsagent.Runner` method** (e.g. `Runner.RotateCompanionForPromptRefresh(wsKey string) error` or `RefreshAndRotateCompanionPrompt(wsKey string) error`):
  1. Refresh `Record.CompanionSystemPrompt` via `RefreshCompanionPrompt(wsKey)` unconditionally (so if `c.proc == nil`, the next turn launches via `startLead()` with the new `<<<CHARACTERISTIC_SHEET>>>` and returns `nil` — NO error when asleep/not launched yet!).
  2. When `c.proc != nil` (live Brain process exists):
     - Queue a **mechanical external rotation** (`forceRotate: true`, `stage1: false`, `lead: nil` -> `emptyWorkerSummary()`, `resume: false`):
       - **Zero LLM summarization turns!** Never trigger `stage1CompactionPrompt()` and never run native `/compact` (which keeps the old `instructions.md` in the same process).
       - Must retire `c.proc`, clear `SessionID`/`SessionFile`, and respawn via `startLead()` -> `refreshCompanionPrompt()` so the new `<<<CHARACTERISTIC_SHEET>>>` is written to `instructions.md` / Pi `LeadSpec.Manual`.
       - Because `resume: false`, an idle Brain must NOT autonomously emit a chat turn just because the user changed presets in Settings; the rotated session simply awaits the next user message with `<ws-restore cause="compaction">` + `<compaction-checkpoint>` + new `<<<CHARACTERISTIC_SHEET>>>` ready!
       - If a turn is currently running (`c.turn == true`), queue via `compactPending` so mechanical rotation executes cleanly at the turn's idle boundary (still `resume: false`).
       - Handle rapid repeated persona switches cleanly (e.g. user clicks 3 presets in a row in Settings): coalesce/overwrite pending prompt refresh cleanly without erroring or stacking redundant rotations.
       - Check `werk` backend (`LeadCompactionWSOnly: true` / `werk_loop.go`): ensure if a Brain runs on `werk`, prompt refresh + mechanical rotation (without `compactModelProse` LLM call, or updating system prompt cleanly) works without crashing or firing an extra LLM call.
       - Check `codex`, `claude`, `agy`, `pi` catalogs in `wsagent` to be 100% sure `rotateExternalSession` + `startLead` writes the refreshed `CompanionSystemPrompt` on every harness!
- **Wire the change trigger from `wsdashboard` -> `cmd/ws-mcp`:**
  - Add `Daemon.SetCompanionPersonaChanged(fn func())` (matching `SetCompanionLiveChanged` pattern in `cmd/ws-mcp/dashboard.go`).
  - Invoke it after successful persistence in:
    - `handleCompanionSoulPost` (`companion_memory_routes.go`) when persona preset or `persona.md` changes.
    - `handleCompanionMemoryPendingApprove` when `target == "persona.md"` is approved.
    - Check if changing `companion_pack` or `workflow.lang` (which changes `voice_by_lang` inside `<<<CHARACTERISTIC_SHEET>>>`!) via settings/config routes also mutates the rendered Brain sheet; if cleanly reachable from `Daemon` (e.g., `config_routes.go` or companion pack switch), invoke the callback only when the rendered sheet/fingerprint actually changed (compare against last known fingerprint or check `RefreshCompanionPrompt` diff so unrelated config edits never rotate Brain!).
  - **Fingerprint guard (important!):** Only rotate when `RefreshCompanionPrompt` actually changes the prompt head / fingerprint (no-op if identical!), so redundant POSTs or unrelated saves never churn the Brain process.

### 3. Remove truncation on persona/soul prompt delivery
- Files:
  - `agents-plugin-tool/internal/wsdashboard/companion_characteristic_sheet.go`
  - `agents-plugin-tool/internal/wsdashboard/companion_soul_prompt.go`
  - Related tests (`companion_brain_prompt_test.go`, `companion_characteristic_sheet_test.go`, `companion_soul_prompt_test.go`, `companion_persona_test.go`)
- Inspect every truncation call on persona/soul prompt delivery:
  - `FormatAmbientPersonaFromSheet` (`companion_characteristic_sheet.go:14,466-500`): remove the `1200`-rune `companionTrimRunes` truncation so Puppeteer/ambient director gets the full persona text without cutting off `Voice`/`voice_by_lang`/`Notes`.
  - `formatCompanionLaunchSheet` (`companion_characteristic_sheet.go:21,437-443`): remove the `companionTrimUTF8Bytes(..., CompanionLaunchSheetBudgetBytes)` truncation so launch `<<<CHARACTERISTIC_SHEET>>>` (and Body override sheet) NEVER silently truncates custom or preset persona text with `…`! Keep built-in preset compactness tests (`TestPersonaPresetSheetsFitBudget`) verifying that built-in presets remain compact (`<= 8192` bytes) while adding tests verifying that long custom persona text is NOT truncated during prompt assembly.
  - Check `companion_soul_prompt.go` (`CompanionSoulBudgetRunes` / `formatOverrideSoulBody` / `BuildCompanionBodyLaunchPrompt`): ensure persona/soul text delivered to Companion sessions is never truncated with `…` (preserve fence/tag sanitization and profile/memory separation as appropriate; document any intentionally bounded non-persona fields like `soul_id` or memory snippets).

## Verification & Constraints

- **No local routine `go test` on Windows** (AhnLab V3). Run all Go tests and `go vet` on remote `w5090`:
  ```bash
  bash D:/sys_lock.sh remote w5090 run persona-rot 15 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/ascend-exhaust-enactment' -- 'export PATH=$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test -race ./internal/wsdashboard ./internal/wsagent ./cmd/ws-mcp && go vet ./internal/wsdashboard ./internal/wsagent ./cmd/ws-mcp'
  ```
  (If full `-race` on all 3 packages is slow, run targeted `-race` on companion/compaction/ambient/soul/prompt tests + full non-race `go test ./internal/wsdashboard ./internal/wsagent ./cmd/ws-mcp` + `go vet`.)
- Add thorough Go tests covering:
  1. Per-turn `<ws-ambient>` for `companion-work` Brain does NOT contain `Companion voice:`.
  2. Persona/sheet change while Brain is idle (`c.proc != nil, !c.turn`): triggers mechanical `rotateExternalSession` (0 LLM turns, `resume == false`, no native `/compact` bypass, new `instructions.md` / `CompanionSystemPrompt` written via `startLead`).
  3. Persona/sheet change while Brain is mid-turn (`c.proc != nil, c.turn`): queues rotation for turn idle boundary (`resume == false`).
  4. Persona/sheet change while Brain is asleep/not started (`c.proc == nil`): updates `Record.CompanionSystemPrompt` and returns `nil` without error.
  5. Fingerprint no-op guard: saving unchanged persona does NOT rotate Brain.
  6. No truncation on long persona/voice/sheet inputs in `formatCompanionLaunchSheet`, `FormatAmbientPersonaFromSheet`, and `BuildCompanionBrainSystemPrompt` (including multi-KB `Voice` + `voice_by_lang` + `SpeechQuirks` + `Notes`).
- Commit cleanly on `impl/develop/companion-persona-rotate-no-truncation` (do NOT merge into `develop`), ensure clean working tree, and return the `delegate-report` block.
