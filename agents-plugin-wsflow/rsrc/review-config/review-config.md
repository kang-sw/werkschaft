---
kind: print
---

# Review Config

Write `ai-docs/_review.local.md` before the first branch review of a project that has none.

1. Ask the user, in one response, for the required **Remote** setup and any optional sections they want to customize now (omit unneeded optional sections; built-in defaults apply when omitted).
2. Write `ai-docs/_review.local.md` from the template below and confirm it before the review continues.

## Template

```markdown
# Review: <project>

## Remote
<how to list and fetch MR/PR branches>

## Branch Naming                       ← optional
<prefix or regex pattern, e.g. feature/, fix/, TICKET-[0-9]+>

## Review Phases                       ← optional (defaults in review-handler: intent / alignment / risk)
### intent
<custom intent rule>
### alignment
<custom alignment rule>
### risk
<custom risk rule>

## Landing Lens                        ← optional (range always runs it; uses the built-in default when omitted; branch never runs it)
<custom range landing-lens rule>

## Checklist                           ← optional
- [ ] <gate item>

## Blocked Paths                       ← optional
- <path pattern>

## Comment Method                      ← optional
<glab mr note / GitLab Web UI / none>

## Merge Approval Method               ← optional
<local merge → push / push → web approve → merge>

## Notification Method                 ← optional
<post-merge contributor notification method>

## Contributor Workflow                ← optional; default: mixed
mixed

## Checkpoint Nudge
<!-- optional; keep the heading text exact with no trailing annotation -->
merges: 10
lines: 30000
exclude: <repo-relative Git pathspec>
```

Watermark precedence: `review.watermark_merges` / `review.watermark_lines` config wins over file lines, then built-in defaults (`10` / `30000`); `exclude:` is file-only; `review.watermark_mode` is config-only (`nudge` default — hands off an immediate sweep without refusing merges; `require` refuses merges; `off` disables). Legacy mode: `staleness: <commit count>` applies only when neither metric threshold is configured.

Rule precedence: `review.rules.*` config governs review scope, lens, Sage, and sweep routing; `ai-docs/_review.local.md` retains project-local `Blocked Paths`, `Checklist`, `Landing Lens`, `Review Phases`, and `exclude:` pathspecs.
