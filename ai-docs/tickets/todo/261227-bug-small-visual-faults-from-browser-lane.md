---
title: "작은 화면 결함 3건: 숨긴 탭의 컴패니언, 읽은 메일 이름 대비, 티켓 맵의 옛 단축키 표시"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed two of these; its allow-list needs this stem until the fix lands
  261206-feat-command-search-and-mini-assistant-chat: moved the slash key from the ticket map to the global command popup
---

# Three small visual faults found by the browser lane

## Background

From a read-only diagnosis (`ai-docs/ref/261227-browser-red-diagnosis-shard0.md`). Paths are
under `agents-plugin-tool/internal/wsdashboard/`.

1. **Companion after a hidden tab.** When the user hides the tab while the companion roams
   outside its dock and then comes back, it is still outside until the timed roam ends.
   `b7c059d6f6` removed the call that ended the roam on hide and gives no reason. The
   contract is in `261128-feat-ws-companion-visual-polish-and-metafiction-overlay`.
   `TestCompanionVrmPhase3MotionBrowser` fails for this reason.
2. **Sender name of a read, selected mail row.** In the light theme its contrast is 4.41 and
   the limit is 4.5. `TestExtChatDockingBrowser` fails for this reason
   (`testdata/ext-chat-docking.browser.cjs:773`, `assets/ext-chat-drawer-mail.css:184,193`).
3. **Slash hint in the ticket map.** The map still shows `/` in its search field and on a key
   badge (`assets/dashboard-ticketmap-ui.js:61,141`), but `5fe702084a` gave that key to the
   global command popup.

## Decisions

- (8632) Companion: end the roam again when the document becomes hidden, and keep its speech,
  because `66cc86c1d7` deliberately keeps speech while hidden.
  Rejected: a change of the test, because the written contract still asks for this.
- (8633) Mail: use the existing readable ink for the sender name in selected rows.
  Rejected: a weaker selection colour, because it would change every selected row.
- (8634) Ticket map: remove the two hints.
  Rejected: giving the key back to the map, because the popup owns it by an earlier Owner
  decision.

## Constraints

- No new colour value; use an existing token.
- `TestTicketMapDockBrowser` is adapted in
  `261227-chore-browser-test-stale-expectations-and-fixtures`, not here.

## Phases

### Phase 1: Repair the three faults

Verification:

- `TestCompanionVrmPhase3MotionBrowser` and `TestExtChatDockingBrowser` pass. If the first one
  still fails later at the 0x0 laptop hit test, the Result says whether that has the same
  cause.
- The ticket map shows no `/` hint, and the key still opens the command popup there.
