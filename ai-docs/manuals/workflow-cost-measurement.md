---
summary: Read-only before/after workflow-cost measurement from git history and tickets
---

# Workflow Cost Measurement

Measures workflow run cost from history already left behind: ticket tree, commit messages, phase `### Result` sections. Run once before and once after a workflow change at two pre-chosen commits; compare indicator by indicator. Output = figures with stated limits; no score, no threshold.

- Before-commit = immediately preceding the change. After-commit = once the intended number of tickets closed under the new workflow. Record both choices + reasons. If the after-window mostly overlaps the before-window, procedure step 6 partition is the honest reading; whole-window figures are damped.

## Rules

- **Read-only.** No branch created, ticket moved, history rewritten, tracked file changed. Only write: scratch tree under `mktemp -d` (setup), deleted at run end.
- **Pinned to a commit, never a branch.** Branch = moving ref. All commands read `$COMMIT` (immutable hash fixed before the run); ticket tree materialized from the same hash. Record the branch the commit sat on; never read history through it.
- **One window shape for both halves** (same selector, size, exclusions). Differing shape = not comparable; record and do not compare.
- **Record the run** (see `## Record`): commit hash, branch, date, window definition, commit convention, exact commands as run, every indicator value or `unavailable`, ambiguities in this manual.
- **Missing convention = `unavailable`, never a proxy** (no `## AI Context` in commits, no phases in tickets, etc.). Empty output is not zero; each indicator states its unavailable condition. Where zero and absent convention print the same integer, answer the convention question first (indicator 6 makes it an explicit input).
- **Indicators, not a score.** Never combine. Small sample; window confounded by model changes and topic mix.
- **Record commit convention in force** (who commits: lead / per-phase delegate / one worker per ticket; granularity). Indicators 1, 2, 3, 6 count commits, so a convention change moves them without any abort/re-work change; a cross-convention comparison reports that first.

## Window

Default: **20 most recently closed actionable tickets** at the measured commit.

- closed = present under `ai-docs/tickets/.done/`
- actionable = stem category (2nd dash field of `YYMMDD-<category>-<name>`) not in `epic`, `workset`, `research`, `idea`, `design`
- recency = frontmatter `completed:` date, ties by stem
- Change size only when both halves change together.

Size verdicts (run states which it hit; the block below prints it):

| Verdict | Condition | Handling |
|---|---|---|
| zero stems | selector matched nothing (no `.done/`, no actionable stem, no `completed:`) | whole run `unavailable (no closed actionable ticket window)`; no indicator reported; project out of scope, never written up as a result |
| below floor | `N < FLOOR` (default 5) | run + record all indicators, mark `below floor (<n> of <FLOOR>)`; skip indicator-by-indicator comparison; place records side by side as anecdote |
| short | `FLOOR <= N < SIZE` | record all, say so; both halves must use same `SIZE` |
| full | `N == SIZE` | normal |

### Shell setup

Run from repo root. Working tree is never read; checkout need not be at the measured commit/branch.

- `COMMIT` = measured hash, from the environment. Retroactive run (usual for the 2nd half, or any before-run reconstructed after landing) exports the hash its counterpart recorded. Only a tip run may let the block resolve it; that resolution fixes it, so record it at once (the other half needs it). `AT_TIP` derived; indicator 6 reads it.
- `BRANCH` = record field + input to indicator 6's branch listing only; pick the branch the project's work lands on (use the tracked branch from the agent-context file if declared).
- `TICKETS` = materialized ticket tree; `SIZE`; `FLOOR`; `first_impl` = shared implementation-commit selector for indicators 3 and 6 (defined once to prevent drift).

```sh
BRANCH=develop                 # record only; never read history through it
                               # retroactive: COMMIT=<recorded hash> in env; tip: leave unset, record resolved hash
COMMIT=${COMMIT:-$(git rev-parse --verify "$BRANCH^{commit}")}
AT_TIP=no
[ "$COMMIT" = "$(git rev-parse --verify --quiet "$BRANCH^{commit}")" ] && AT_TIP=yes
SIZE=20
FLOOR=5

TREE=$(mktemp -d); git archive "$COMMIT" ai-docs/tickets | tar -x -C "$TREE"
TICKETS=$TREE/ai-docs/tickets
FPCHAIN=$TREE/first-parent-chain; git rev-list --first-parent "$COMMIT" > "$FPCHAIN"
# teardown (after Procedure) removes $TREE; it is the run's last command

completed_date() { awk '/^---$/{c++; next} c==1 && /^completed:/{sub(/^completed:/,""); gsub(/[^0-9-]/,""); print; exit}' "$1"; }
epoch() {   # $1 = bare YYYY-MM-DD; prints seconds or nothing. Shape test first: BSD date accepts junk otherwise.
  case "$1" in
    [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]) ;;
    *) return 0;;
  esac
  date -d "$1" +%s 2>/dev/null || date -j -f '%Y-%m-%d' "$1" +%s 2>/dev/null || true
}
fp_pos() {   # $1 = commit; prints its position on $COMMIT's first-parent chain
  h=$(git rev-parse --verify --quiet "$1^{commit}") || return 0
  i=$(awk -v h="$h" '$0==h{print NR; exit}' "$FPCHAIN")
  if [ -z "$i" ]; then
    i=$(git rev-list --ancestry-path "$h..$COMMIT" \
        | awk 'NR==FNR{c[$0]=NR; next} ($0 in c) && c[$0]>m {m=c[$0]} END{if(m) print m}' "$FPCHAIN" -)
  fi
  printf '%s' "$i"
}
count_marker() {   # $1 = ERE; rest = files. Counts matching lines outside fenced blocks.
  pat=$1; shift
  if [ "$#" -eq 0 ]; then printf 'unavailable (no ticket files at the measured commit)\n'; return 0; fi
  awk -v pat="$pat" '
    FNR==1              { fence=0 }
    /^[ \t]*(```|~~~)/  { fence=!fence; next }
    !fence && $0 ~ pat  { n++ }
    END                 { print n+0 }' "$@"
}
first_impl() {   # $1 = stem; prints first implementation commit, or nothing
  git log "$COMMIT" --reverse --format='%h %s' --grep="$1" | awk -v stem="$1" '
    { s = substr($0, index($0, " ") + 1) }
    s !~ /^(feat|fix|refactor|perf|test|build|ci|style|revert)[(:!]/ { next }
    { scope = ""
      if (match(s, /^[a-z]+\([^)]*\)/)) {
        scope = substr(s, RSTART, RLENGTH); sub(/^[a-z]+\(/, "", scope); sub(/\)$/, "", scope)
      }
      if (scope ~ /^[0-9][0-9][0-9][0-9][0-9][0-9]/) {
        if (substr(stem, 1, length(scope)) != scope) next
        if (length(scope) < length(stem) && substr(stem, length(scope) + 1, 1) != "-") next
      }
      print $1; exit }'
}
window() {
  for f in "$TICKETS"/.done/*.md; do
    [ -e "$f" ] || continue
    stem=$(basename "$f" .md)
    cat=$(printf '%s' "$stem" | cut -d- -f2)
    case "$cat" in epic|workset|research|idea|design) continue;; esac
    d=$(completed_date "$f")
    if [ -z "$d" ]; then echo "skipped (no completed:): $stem" >&2; continue; fi
    printf '%s %s\n' "$d" "$stem"
  done | sort | tail -"$SIZE" | awk '{print $2}'
}
```

`fp_pos`: `git rev-list --count --first-parent A..B` yields fork distance (merge topology), not ticket distance, when `A` sits in a merged side branch. `fp_pos` maps a commit to a position on `$COMMIT`'s first-parent chain (own position, else the oldest chain commit having it as ancestor = integration point). Positions run oldest-largest; subtraction normally positive; negative (`.done/` addition integrated *before* the first stem-naming commit) → report `inverted`, exclude from distribution.

`$TICKETS` is a filesystem path for reading ticket files only. Git pathspecs stay repo-relative (`ai-docs/tickets/...`); never substitute `$TICKETS` into `git log -- <path>` (matches nothing → wrong `unavailable`).

`window` prints stems oldest first; names on stderr each closed actionable ticket skipped for lacking `completed:`. Capture once; block prints the size verdict:

```sh
STEMS=$(window)
SKIPPED=$(window 2>&1 >/dev/null | grep -c skipped)
N=$(printf '%s\n' "$STEMS" | grep -c .)
if   [ "$N" -eq 0 ];       then echo "window: unavailable (no closed actionable ticket window)"
elif [ "$N" -lt "$FLOOR" ]; then echo "window: below floor ($N of $FLOOR)"
elif [ "$N" -lt "$SIZE" ];  then echo "window: short ($N of $SIZE; all closures recorded)"
else                             echo "window: full ($N)"
fi
echo "skipped (no completed:): $SKIPPED"
if [ "$SKIPPED" -gt "$SIZE" ]; then
  echo "window unrepresentative (skipped $SKIPPED > SIZE $SIZE)"
fi
```

Skip count = second axis independent of size: a skipped ticket pulls an older one in, silently widening the span; if halves skip different numbers the windows span different periods. Above `SIZE`, the window comes from a minority of closures; compare the halves over the calendar period they share. Record size verdict, skip count, stems.

## Indicators

Each states command, unit, unavailable condition, and what movement does not license. Indicators 1-5 loop over `$STEMS` (captured once, procedure step 2). Indicator 6 counts over the whole tree at the measured commit; compared only as before/after difference.

Distribution per indicator:

| # | Emits | Report |
|---|---|---|
| 1 | two values/stem | two distributions (calendar days; first-parent gap): min, median, max + per-ticket values, separately; never mean alone, never mixed |
| 2 | per-type count row/stem | rows + window totals per type; no distribution |
| 3 | pair/stem | per-ticket pairs + window pair (corrective total of post-implementation total) + counts of `unavailable` and `n/a` rows; never a percentage |
| 4 | lines printed + lines judged actual stop | distribution over judged number; printed number beside it |
| 5 | window-wide bullet counts | no distribution |
| 6 | whole-tree counts | no distribution |

### 1. Ticket latency

Calendar gap creation (stem `YYMMDD`) → `completed:`; and first-parent gap along the measured line between first commit referencing the stem and the commit adding the ticket under `.done/`.

```sh
for stem in $STEMS; do
  f=$TICKETS/.done/$stem.md
  created=$(printf '%s' "$stem" | sed -E 's/^([0-9]{2})([0-9]{2})([0-9]{2}).*/20\1-\2-\3/')
  done_on=$(completed_date "$f")
  a=$(epoch "$done_on"); b=$(epoch "$created")
  days=$([ -n "$a" ] && [ -n "$b" ] && echo $(( (a - b) / 86400 )) || echo unavailable)
  first=$(git log "$COMMIT" --reverse --format=%h --grep="$stem" | head -1)
  close=$(git log "$COMMIT" --format=%h --diff-filter=A -- "ai-docs/tickets/.done/$stem.md" | tail -1)
  pf=$(fp_pos "$first"); pc=$(fp_pos "$close")
  if   [ -z "$pf" ] || [ -z "$pc" ]; then gap=unavailable
  elif [ "$pf" -lt "$pc" ];          then gap=inverted
  else                                    gap=$(( pf - pc ))
  fi
  printf '%s days=%s commits=%s\n' "$stem" "$days" "$gap"
done
```

- Unit: days; first-parent commits along the measured line.
- Unavailable: `days=unavailable` when either date unparseable (`completed:` must be bare `YYYY-MM-DD`); `commits=unavailable` when no commit names the stem, ticket addition unreachable from `$COMMIT`, or an endpoint has no position on the first-parent chain; `commits=inverted` when close integrated before the first stem-naming commit. `inverted` and `unavailable` rows are excluded from the gap distribution and counted separately.
- Limits: weeks in `idea/` inflate days without workflow cost; read days with the commit gap, neither as effort. Gap is first-parent distance; indicators 2, 3, 6 count every reachable stem-matching commit — different quantities, never compare. `first` is bare `--grep=<stem>` (indicator 2's selection limit): a commit for a *different* ticket naming this stem (`## Ticket Updates`, prose) can be selected, starting the row too early. A positive gap is not this ticket's cost: the line carries other tickets' commits in the interval.

### 2. Commits per ticket, by type

Unprefixed subjects are normalized: `Merge ...` → `merge`, anything else → `other`.

```sh
for stem in $STEMS; do
  row=$(git log "$COMMIT" --format=%s --grep="$stem" | awk '
      /^[a-z]+(\([^)]*\))?!?:/ { sub(/[(!:].*/, ""); print; next }
      /^[Mm]erge /               { print "merge"; next }
                                 { print "other" }' \
    | sort | uniq -c | awk '{printf "%s=%s ", $2, $1}')
  if [ -z "$row" ]; then
    printf '%s unavailable (no commit names the stem)\n' "$stem"
  else
    printf '%s %s\n' "$stem" "$row"
  fi
done
```

- Row shape: `<stem> docs=6 fix=1 merge=2`. Unit: commits per conventional-commit type, plus `other`.
- Unavailable: stem named by no commit → `unavailable (no commit names the stem)`; project with no type prefixes at all → whole indicator unavailable (not one `other` column).
- Limits: count says nothing about size. `--grep=<stem>` matches any commit naming the stem, including other tickets' commits listing it under `## Ticket Updates`. Window total = sum of rows, so a commit naming two stems counts twice; report distinct-commit count beside it (indicator 5's command prints it).

### 3. Corrective share

Among a ticket's commits after its first implementation commit, the share that are corrective. Rule applied verbatim by `first_impl` (setup) and the `awk`/`grep` below.

- **First implementation commit** = earliest stem-matching commit whose type ∈ `feat fix refactor perf test build ci style revert` *and* whose scope, when it looks like a ticket stem, belongs to this ticket. Workflow-administration types (`docs`, `chore`, `plan`, `ticket`, `merge`, any non-product type) are never it (e.g. `chore(<stem>): promote ... to ready`; `chore(<other-stem>)` merely listing this stem under `## Ticket Updates`).
- **"Belongs"** = prefix test on a stem boundary, not a date comparison: scope `<stem>` matches that stem; scope of only `YYMMDD` matches every ticket created that day; scope naming a *different* full stem with the same date does not match. Date-only scope is a real convention and cannot be rejected; residual ambiguity: on a day that created several tickets a date-scoped commit is credited to each; the run states how many rows were affected.
- **Corrective** = later commit whose **subject line** (never body) is typed `fix` or `revert`. That is the whole automatic rule. Relay/re-review repairs are counted by hand: command prints every post-implementation subject, measurer marks repairs, run records how many were marked and on what reading.
- Why narrow: commits reproduce the ticket's own words, so free-text `relay`/`review round` matching flags a `...-review-relay` ticket against all its own commits; stripping stem words causes silent false negatives. Only typed `fix`/`revert` is machine-safe; the rest is a read.

```sh
for stem in $STEMS; do
  first=$(first_impl "$stem")
  if [ -z "$first" ]; then printf '%s unavailable (no implementation commit)\n' "$stem"; continue; fi
  printf '%s anchor=%s %s\n' "$stem" "$first" "$(git log -1 --format=%s "$first")"
  total=$(git log --format='%h' --grep="$stem" "$first..$COMMIT" | grep -c .)
  if [ "$total" -eq 0 ]; then printf '  n/a (no post-implementation commits)\n'; continue; fi
  corrective=$(git log --format='%s' --grep="$stem" "$first..$COMMIT" \
    | grep -c -E '^(fix[(:!]|[Rr]evert[(:! ])')
  printf '  corrective=%s of %s\n' "$corrective" "$total"
  git log --format='    %h %s' --grep="$stem" "$first..$COMMIT"
done
```

Mandatory reads (part of the indicator): for every stem, judge whether the printed `anchor=` commit is plausibly the first implementation; read the indented subject list and mark repairs the typed rule missed.

- Unit: corrective commits out of post-implementation commits, as that pair, not a percentage.
- Unavailable: `unavailable (no implementation commit)` when every stem-naming commit is a workflow-administration type or scoped to a different ticket. `n/a (no post-implementation commits)` when the implementation commit is the last stem-naming commit; `n/a` rows have no pair, are excluded from the window pair, and their count is reported.
- Limits: a `fix` is also how a bug ticket lands; read against ticket category. Few-ticket window = anecdote. Implementation commits not naming the stem (stem only in the merge) pile up `unavailable` rows; report the count: a rise between halves is a convention change, not re-work.
- **Wrong-anchor risk.** If the real first implementation commit does not name the stem, the selector may anchor on a *later* product-typed commit: (a) a later phase's implementation (denominator shrinks to the tail); (b) a repair `fix` (excluded from its own count → zero repairs). Both understate the ticket; only the printed `anchor=` line exposes it. An anchor describing a late phase on a multi-phase ticket, or typed `fix`/`revert` (stronger), is an `unavailable` row in disguise. The `unavailable` count is the visible proxy for convention-hidden implementation commits; wrong-anchor rows are the invisible remainder.

### 4. Escalations recorded in `### Result`

Phase Results recording a stop that reached lead or user. Vocabulary (case-insensitive): `escalat`, `asked the user`, `user decision`, `stopped for`, `blocked on`, `awaiting approval`. A level-4 subsection inside a Result (e.g. `#### Edition (<short-hash>)`) is part of that Result; any level-1..3 heading ends it.

```sh
for stem in $STEMS; do
  f=$TICKETS/.done/$stem.md
  if ! grep -q '^### Result' "$f"; then
    printf '%s unavailable (no phase Result)\n' "$stem"; continue
  fi
  m=$(awk '/^### Result/{f=1; next} /^(#|##|###) /{f=0} f' "$f" \
    | grep -i -E 'escalat|asked the user|user decision|stopped for|blocked on|awaiting approval')
  printf '%s escalation_lines=%s\n' "$stem" "$(printf '%s' "$m" | grep -c .)"
  if [ -n "$m" ]; then printf '%s\n' "$m" | sed 's/^/    /'; fi
done
```

- Matched lines are printed, not just counted. Report per stem `escalation_lines` as printed AND the number judged to record an actual stop; the judged number is the indicator.
- Unit: matching lines after reading. Unavailable: no `### Result` section → `unavailable`, never `0`; a project with no phases → unavailable for the whole window.
- Limits: lower bound (unwritten stops invisible) and upper bound (a ticket whose *deliverable* is escalation behaviour writes the vocabulary all over its Result with no stop; no automatic mitigation). A fall in the judged number does not license "fewer stops happened" — equally consistent with stops no longer written down; hence report the printed number beside it.

### 5. Judgment items in `## AI Context`

Bullets in the window's commit bodies recording a choice among workable alternatives, vs bullets restating what changed. Judgment item = names an alternative not taken, or a constraint that forced the choice; a bullet that only narrates the diff is not. Run records bullets read and bullets classified judgment; quotes up to two borderline cases with classification (or states there were none).

```sh
commits=$(for stem in $STEMS; do git log "$COMMIT" --format=%H --grep="$stem"; done | sort -u | grep -c .)
bullets=$(for stem in $STEMS; do
  git log "$COMMIT" --format='@@commit@@%h%n%b' --grep="$stem" \
    | awk '
        function flush() { if (b != "") print h": "b; b="" }
        /^@@commit@@/    { flush(); h=substr($0,11); f=0; next }
        /^## AI Context/ { flush(); f=1; next }
        /^#/             { flush(); f=0; next }
        f && /^- /       { flush(); b=$0; next }
        f && /^[ \t]*$/  { flush(); next }
        f && b != ""     { sub(/^[ \t]+/, ""); b = b " " $0 }
        END              { flush() }'
done | awk '!seen[$0]++')
echo "distinct commits in the window: $commits"
if [ "$commits" -eq 0 ]; then echo "unavailable (no commit in the window names a stem)"
elif [ -z "$bullets" ]; then echo "unavailable (no ## AI Context in the window's commits)"
else printf '%s\n' "$bullets"
fi
```

Load-bearing details:
- `@@commit@@` boundary prefix (plain `@@` would split on quoted diff hunks `@@ -1,4 +1,4 @@`).
- `awk '!seen[$0]++'` dedups preserving order (stem by stem in window order; within a stem newest commit first = `git log` order, not reversed). `sort -u` would scramble a commit's argument.
- Continuation branch rejoins hard-wrapped bullets (else classification runs on half a sentence) and folds indented sub-bullets into the parent: unit = top-level bullet.

- Unit: bullets, classified by hand. Unavailable (distinguished by printed commit count): `unavailable (no commit in the window names a stem)` vs `unavailable (no ## AI Context in the window's commits)`. Empty output ≠ zero judgment items.
- Limits: classification is the measurer's; runs by different people are comparable only if both quote borderline cases, and a movement between halves classified by different readers licenses nothing; the run states who classified. A rise is equally consistent with better recording and with more churn to justify; not a measure of decision quality.

### 6. Aborted-run indicators

Whole tree at the measured commit, not per window ticket. Reads four project conventions: `## Blocked` note heading in ticket files; `[dropped]` phase marker; `merge(goal)` merge subjects; `goal/*` branch namespace for multi-ticket runs. An unused convention records `unavailable`, not zero.

Zero and absent convention print the same integer, so answer first: check each convention against the project's ticket conventions and export the four flags. No defaults (unset prints `unavailable` — truthful for an unchecked run); `yes` makes a printed zero real. Record the four answers and where you checked.

```sh
USES_BLOCKED=${USES_BLOCKED:-}              # tickets carry a `## Blocked` note heading
USES_DROPPED_PHASE=${USES_DROPPED_PHASE:-}  # tickets mark a dropped phase `[dropped]`
USES_GOAL_MERGE=${USES_GOAL_MERGE:-}        # run merges are typed `merge(goal)`
USES_GOAL_BRANCH=${USES_GOAL_BRANCH:-}      # multi-ticket work runs on `goal/*` branches

# Every ticket file in every status dir. Filter is mandatory: unmatched glob stays a literal word
# in POSIX sh and a nonexistent filename is fatal to awk. Built inline (function positionals don't reach caller).
set --
for f in "$TICKETS"/*/*.md "$TICKETS"/.done/*.md "$TICKETS"/.dropped/*.md; do
  if [ -f "$f" ]; then set -- "$@" "$f"; fi
done

if [ "$USES_BLOCKED" = yes ]; then
  echo "blocked notes: $(count_marker '^## Blocked([ (]|$)' "$@")"
else echo "blocked notes: unavailable (convention not used)"; fi
if [ "$USES_DROPPED_PHASE" = yes ]; then
  echo "dropped phases: $(count_marker '^#+ .*[[]dropped[]]' "$@")"
else echo "dropped phases: unavailable (convention not used)"; fi

n=0; for f in "$TICKETS"/.dropped/*.md; do
  [ -e "$f" ] || continue
  stem=$(basename "$f" .md)
  h=$(first_impl "$stem")
  [ -n "$h" ] || continue
  n=$((n+1)); printf '  %s <- %s %s\n' "$stem" "$h" "$(git log -1 --format=%s "$h")"
done; echo "dropped with implementation commits: $n (read the rows above)"

if [ "$USES_GOAL_MERGE" = yes ]; then
  landed=$(git log "$COMMIT" --first-parent --merges --format=%s | grep -c '^merge(goal)')
  reachable=$(git log "$COMMIT" --merges --format=%s | grep -c '^merge(goal)')
  echo "goal runs landed on the measured line: $landed"
  echo "other merge(goal) merges reachable: $((reachable - landed))"
else echo "goal merges: unavailable (convention not used)"; fi
if [ "$USES_GOAL_BRANCH" != yes ]; then
  echo "goal branches not merged: unavailable (convention not used)"
elif [ "$AT_TIP" != yes ]; then
  echo "goal branches not merged: unavailable (live ref set, run is retroactive)"
else
  echo "goal branches not merged into $COMMIT: $(git branch --list --no-merged "$COMMIT" 'goal/*' | grep -c .)"
  git branch --list --no-merged "$COMMIT" 'goal/*'
fi
```

Counting details:
- `set --` filter covers every status dir (visible dirs + `.done/` + `.dropped/`, which `*/` misses); a project that dropped nothing has no `.dropped/`.
- `count_marker` counts *lines* (two `## Blocked` rounds = two aborts, one file) and skips fenced blocks (a ticket documenting the convention in a fenced template or backticked `[dropped]` would self-match). Heading patterns are anchored (unanchored `[dropped]` matches every prose mention, including this kind of manual). `## Blocked` accepts bare and dated headings.
- Unbalanced fence in a ticket suppresses all matches below it in *that* file only (`FNR==1` re-zeroes); count becomes a lower bound. For exact counts, check fence parity per file first and report.

- Unit: counts. Unavailable: any line whose convention is unused per the flags.
- Limits: counts are cumulative over the whole tree and grow with project age; compare after − before only, stating the difference covers all work between the two commits, not just the window's tickets.
- The two goal lines count different populations; never divide. `merge(goal)` is written both when a run lands and when a running goal branch absorbs an update; the split uses topology (landed = on the measured commit's first-parent chain). Lower bound: a re-parented landing merge, or a landing on another line later merged in, falls in the second count. Read the second as "merge traffic around goal branches", not abandoned runs. Neither is a completion rate: `git branch --list` reads the live local ref set, not the refs at the measured commit; `--no-merged "$COMMIT"` pins only merged-ness. Tip run records the listing as observed; retroactive run records `unavailable (live ref set, run is retroactive)`. An unmerged branch may be in flight, not abandoned; the printed listing lets the run say which.
- Dropped-ticket loop uses `first_impl` because bare `--grep` counts a stem listed under another ticket's `## Ticket Updates` and counts an administrative `chore(tickets): drop ...` sweep once per ticket. Residual false selections: a `fix`/`feat`/`refactor` implementing something else while naming this stem (follow-up, forward-dependency, reason for dropping), and `feat(ticket): <stem> — ...` that only creates the ticket. Expect >50% of rows to be these; the loop prints each stem with its selected subject. Report both numbers — rows printed and rows judged real (gap is a commit-convention property, not noise). A dropped ticket with real implementation commits is the strongest abort signal here; never report it unread.

## Procedure

1. Fix the measured commit (retroactive: export counterpart's recorded hash; tip: leave `COMMIT` unset, setup resolves). Record resolved hash, branch, run date, derived `AT_TIP`, commit convention in force. Nothing afterward reads a branch name as a revision.
2. Run shell setup, then the window block. Record size verdict (`unavailable` / `below floor` / `short` / `full`), skip count, `window unrepresentative` flag, stem list. `unavailable` ends the run.
3. Answer indicator 6's four convention questions, export the flags, record answers and where checked.
4. Run indicators 1-5 over `$STEMS`; record per-ticket values, each indicator's distribution, or `unavailable`/`n/a` with reason. Run indicator 6 once; record counts + printed branch listing. Do the mandated reads: indicator 3 anchors and post-implementation subjects, indicator 4 matched lines, indicator 5 classification, indicator 6 dropped-ticket rows.
5. Record every place output deviated from the shape described here, and every judgment call in indicators 3-6. Then run teardown.
6. After-run: place the before-run's record beside it. Partition the after-window by stem: new partition = after-stems minus before-stems, `comm -13 before-stems after-stems` with both files `sort`ed first (`window` emits date order; `comm` needs lexical order). Report indicators 1-5 for the new partition on its own and for the whole window (shared tickets ran under the old workflow; shared windows damp movement). Compare per indicator, stating whether window shapes match and whether commit convention changed. `below floor` half: not compared this way; `unavailable` half: not compared at all.

Teardown (step 5's last action; the run's last command):

```sh
rm -rf "$TREE"
```

## Record

One record per run, written wherever the project keeps durable records of completed work (a ticket phase's `### Result`, a project note, or a file beside this manual). Sections:

- **Run header** — commit hash, branch, date, tip or retroactive, commit convention in force, why this commit was chosen as before/after.
- **Commands as run** — setup variable values (`BRANCH`, `COMMIT`, `SIZE`, `FLOOR`, the four indicator-6 flags) and every departure from the commands here, quoted.
- **Window** — stems oldest first; skipped count; size verdict printed; whether `window unrepresentative` tripped.
- **Indicators 1–6** — per-ticket rows, each indicator's distribution, counts of `unavailable` and `n/a` rows with reasons; for mandated-read indicators, both printed and judged numbers.
- **Judgments** — who classified indicator 5 and under what protocol; indicator 3 anchor verdicts + number of rows selected via a date-only scope shared by same-day tickets; indicator 4 judged stops; indicator 6 real-vs-printed dropped rows.
- **Ambiguities** — every unclear place in this manual and how the run resolved it.

Complete run = window stem list recorded verbatim + every indicator has a value or stated reason + every mandated read has a recorded judgment. Printed-only numbers without judged numbers = incomplete, not fast (printed numbers are input to the reads, not the result). Step 6 compares two such records.

## What This Does Not Measure

Wall-clock time, token cost, number of lead turns, the commit convention itself, result quality. Fewer corrective commits may mean slower/worse; more escalations may mean more caught. Figures are evidence about the shape of the work, not a verdict.
