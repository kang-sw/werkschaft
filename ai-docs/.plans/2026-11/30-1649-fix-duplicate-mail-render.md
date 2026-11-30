# Plan: Fix duplicate received mail body rendering in dashboard chat UI

- Branch: `impl/develop/fix-duplicate-mail-render` (base `7f3fb7a42` on `develop`)
- Decision: Owner `(23)=a` — render only `<div class="mbody">{{.MailBody}}</div>` once in expanded received-mail cards (`turnmailitem` and `peermailentry`), removing the duplicated `<pre class="wake-body mail-delivery">{{.MailDeliveryText}}</pre>` dump and eliminating unmatched `.PeerLead` body duplication.

## Scope & Exact Changes
1. **`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`** (`turnmailitem` around line 456 and `peermailentry` around line 458):
   - Render `<div class="row-details"><div class="mbody">{{.MailBody}}</div></div>` without the duplicate `<pre class="wake-body mail-delivery">{{.MailDeliveryText}}</pre>` sibling.
   - Check if any other branch in `dashboard.tmpl` renders `.MailDeliveryText` or `.mail-delivery`; simplify cleanly so `.PeerLead`, `.MatchedMailWake`, and `.HasBody` do not duplicate mail bodies.
2. **`agents-plugin-tool/internal/wsdashboard/conversation_mail_wake.go`** (`MailDeliveryText` around lines 294–299):
   - Check all callers of `MailDeliveryText()` across the repo (tests & Go code).
   - If unused in templates/production, remove `MailDeliveryText()` (or if kept for tests/API, ensure unmatched `.PeerLead` never returns duplicate `e.Body`, and keep `MailBytes()` at `:306` intact using `max(e.BodyBytes, len(e.Body), len(e.Text))` so byte/token badges remain unchanged).
3. **`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.css`** (around line 242):
   - Remove the now-dead `.row-details .mbody + .mail-delivery` rule (and any other unused `.mail-delivery` selectors — verify via grep first).
4. **Tests (`agents-plugin-tool/internal/wsdashboard/conversation_mail_wake_test.go` and any other affected tests):**
   - Update existing assertions (e.g., `:95`, `:155` `TestConversationMailWakeReplyIDHeader`) and add explicit regression tests verifying that:
     - An expanded matched mail-wake card (`MatchedMailWake() == true`) renders `.MailBody` **exactly once** and does NOT render `<pre class="wake-body mail-delivery">` or duplicate the mail body via `[ws mailbox]` envelope text.
     - An expanded unmatched `.PeerLead` card also renders the mail body **exactly once** (no duplicate `.mbody` + `.mail-delivery`).
     - `[ws note: ...]` stripping via `.MailBody` and `MailBytes()` behavior remain intact.

## Verification
- **Never run `go test` locally** (Windows AhnLab V3 rule). Run Go verification remotely on `w5090`:
  ```bash
  bash D:/sys_lock.sh remote w5090 run fix-dup-mail 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go vet ./internal/wsdashboard/... && go test -count=1 -v ./internal/wsdashboard -run "TestConversationMailWake|TestMail|TestPeerMail|TestConversation"'
  ```
- Also check if any `testdata/*.test.cjs` or `*.test.js` in `agents-plugin-tool/internal/wsdashboard` reference `.mail-delivery` or `MailDeliveryText`, and run affected Node tests locally if applicable.
- Commit on `impl/develop/fix-duplicate-mail-render` via `ws/git.commit` (do NOT merge; report commit hash and verification output to lead).
