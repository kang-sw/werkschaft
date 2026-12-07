# Brief: Sync `261203-research-gotto-hando-computer-use` with Landed Implementation

## Outcome
Sync `ai-docs/tickets/idea/261203-research-gotto-hando-computer-use.md` so it accurately reflects the landed daemon-native Computer Use implementation (`261206-feat-gotto-hando-computer-use-mcp-and-session-toggle`, `.done/`, merge `3d720ba5e`) and removes/corrects the stale Werkschaft-managed bridge supervision wording (around line 146) that was superseded by `(2590)=a` (no daemon-owned long-lived process), while linking `ai-docs/manuals/gotto-hando-windows.md` for the remaining Windows corporate SmartScreen/AhnLab acceptance item.

## Input Paths
- Target to edit: `ai-docs/tickets/idea/261203-research-gotto-hando-computer-use.md`
- Ground truth (read-only):
  - `ai-docs/tickets/.done/261206-feat-gotto-hando-computer-use-mcp-and-session-toggle.md`
  - `ai-docs/manuals/gotto-hando-windows.md`

## Permitted Actions
1. Read all three input files to verify exact decision IDs (`(2578)=a`, `(2581)=a`, `(2590)=a`), commit/merge SHAs (`f4a8290a1`, `3d720ba5e`), and exact wording at the stale bridge-supervision lines.
2. Edit ONLY `ai-docs/tickets/idea/261203-research-gotto-hando-computer-use.md`:
   - Reconcile the stale bridge-supervision wording (around line 146) with `(2590)=a` (daemon-native `wscomputeruse` invocation, no daemon-owned long-lived bridge process).
   - Add/sync a concise completion cross-reference linking `261206-feat-gotto-hando-computer-use-mcp-and-session-toggle` (`.done/`, merge `3d720ba5e`) and `ai-docs/manuals/gotto-hando-windows.md` (remaining Windows corporate SmartScreen/AhnLab acceptance).
   - Keep historical research content intact; keep frontmatter `title:` untouched; keep body text in English.
   - Do NOT move, close, or rename the ticket file (`(91)=b` keeps it synced in `idea/`).
3. Run `ws/tickets.verify(paths: ["ai-docs/tickets/idea/261203-research-gotto-hando-computer-use.md"])` and confirm PASS.
4. Commit on branch `impl/develop/docs-gotto-hando-idea-sync` using `ws/git.commit` with `## AI Context`. Do NOT include any `Co-Authored-By` trailer or implementer marking.

## Constraints
- Work strictly inside worktree `D:\Workspace\Repos\.ws-worktrees\devenv\licking-promoter-copied` on branch `impl/develop/docs-gotto-hando-idea-sync`.
- Do NOT edit any file other than `ai-docs/tickets/idea/261203-research-gotto-hando-computer-use.md`.
- Do NOT switch branches, merge into `develop`, or push to any remote.

## Return Boundary
Return the `delegate-report` block once `ws/tickets.verify` passes and the commit lands on `impl/develop/docs-gotto-hando-idea-sync`, citing the commit hash, edited lines summary, and verification output.
