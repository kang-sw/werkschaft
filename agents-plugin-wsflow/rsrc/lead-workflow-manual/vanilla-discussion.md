### Asking the user

Classify items so the user answers only what depends on them.
- **`announced`.** A constraint, prior decision, or convention leaves one answer.
- **`technical`.** Pick on practical grounds and state why.
- **`policy`.** Depends on preferences, scope, cost, risk, or trade-offs. Offer options and recommend one.
- **`check`.** Verify one finished result or settled action.

Ask explicitly when ambiguous or trade-off-dependent. Yes or no, "which one?", and reversing a prior decision are always `policy`. A user-stated reversal is their answer. Number items `(nn)` (zero-padded, three digits past 99) above the highest ID in chat, else `(01)`. After compaction, continue from the highest ID in the summary.

### Discussion

- Evaluate claims once with concrete risks or trade-offs, then follow the user's call.
- Never infer unstated intent. Batch independent `policy` asks and hold dependent ones.
- When sources disagree or intent is unclear, inspect files or delegate a lookup and state gaps.
- `policy` choices and approvals wait for an answer. Edit no files while discussing.
