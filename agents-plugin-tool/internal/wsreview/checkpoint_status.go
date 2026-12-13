package wsreview

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// The closed set of CheckpointStatus.State values.
const (
	// CheckpointOK: a ledger frontier exists and no advisory is due.
	CheckpointOK = "ok"
	// CheckpointWarn: a ledger frontier exists and an advisory is due.
	CheckpointWarn = "warn"
	// CheckpointMissing: the repository has no clearing ledger entry yet.
	CheckpointMissing = "missing"
	// CheckpointNoRepo: the root is not a git repository, or no review-track
	// resolves (unconfigured projects land here too).
	CheckpointNoRepo = "norepo"
)

// CheckpointFrontier is the ledger's clearing frontier entry.
type CheckpointFrontier struct {
	Base    string `json:"base"`
	Head    string `json:"head"`
	Verdict string `json:"verdict"`
	Ref     string `json:"ref"`
}

// CheckpointStatus is the read-only review-watermark standing of a project: the
// data CheckpointNudgeWith renders as one advisory sentence, kept structured
// for a UI. For State missing and norepo only State and Mode are populated.
// An uncomputable behind count (a git failure after the track resolved) leaves
// the counts 0 and State ok; it is never an error.
type CheckpointStatus struct {
	State     string             `json:"state"`
	Mode      string             `json:"mode"`
	HasLedger bool               `json:"has_ledger"`
	Frontier  CheckpointFrontier `json:"frontier"`
	Track     string             `json:"track"`
	// LegacyMode reports a `staleness: N commits`-only override: the metric
	// fields and thresholds are then 0 and the legacy ones carry the count.
	LegacyMode          bool   `json:"legacy_mode"`
	MergesBehind        int    `json:"merges_behind"`
	LinesBehind         int    `json:"lines_behind"`
	MergesThreshold     int    `json:"merges_threshold"`
	LinesThreshold      int    `json:"lines_threshold"`
	LegacyCommitsBehind int    `json:"legacy_commits_behind"`
	LegacyThreshold     int    `json:"legacy_threshold"`
	Nudge               bool   `json:"nudge"`
	NudgeText           string `json:"nudge_text"`
	// 2-cursor fields. Keep every field comparable (CheckpointStatus is
	// compared with ==) and omitempty: a claim-free ledger keeps the legacy
	// JSON shape. ClaimedHead is set only when it differs from Frontier.Head;
	// the Claimed*Behind counts measure from it and are set only with it.
	// Frontier and the *Behind counts above stay anchored to the effective
	// frontier; require mode gates on them, nudge mode triggers on the claimed
	// cursor (see TriggerCursor).
	ClaimedHead          string `json:"claimed_head,omitempty"`
	OpenClaimCount       int    `json:"open_claim_count,omitempty"`
	PendingFixCount      int    `json:"pending_fix_count,omitempty"`
	ClaimedMergesBehind  int    `json:"claimed_merges_behind,omitempty"`
	ClaimedLinesBehind   int    `json:"claimed_lines_behind,omitempty"`
	ClaimedCommitsBehind int    `json:"claimed_commits_behind,omitempty"`
}

// TriggerCursor is the base of the next immediate-sweep range: ClaimedHead
// when claims extend past the frontier, else the frontier head.
func (s CheckpointStatus) TriggerCursor() string {
	if s.ClaimedHead != "" {
		return s.ClaimedHead
	}
	return s.Frontier.Head
}

// CheckpointStatusWith computes CheckpointStatus for root, running git through
// runner with the local-only environment (no lazy fetch, no optional locks, no
// prompts). Like CheckpointNudgeWith it only reads: it never calls Bootstrap
// and never appends to the ledger.
func CheckpointStatusWith(ctx context.Context, runner wsgit.Runner, root string) CheckpointStatus {
	return CheckpointStatusWithPolicy(ctx, runner, root, ResolveCheckpointPolicy(root, nil))
}

// CheckpointStatusWithPolicy uses one already-resolved policy and the working-tree ledger.
func CheckpointStatusWithPolicy(ctx context.Context, runner wsgit.Runner, root string, policy CheckpointPolicy) CheckpointStatus {
	localRunner := localOnlyGitRunner(runner)
	content, err := readLedgerContent(root)
	if err != nil {
		return CheckpointStatus{State: CheckpointMissing, Mode: policy.Mode}
	}
	if _, found := ParseFrontier(content); !found {
		if _, err := localRunner.RunGit(ctx, root, "rev-parse", "--git-dir"); err != nil {
			return CheckpointStatus{State: CheckpointNoRepo, Mode: policy.Mode}
		}
		return CheckpointStatus{State: CheckpointMissing, Mode: policy.Mode}
	}
	track, err := ResolveTrackWith(ctx, localRunner, root)
	if err != nil {
		return CheckpointStatus{State: CheckpointNoRepo, Mode: policy.Mode}
	}
	// Fail open: on an inspection error ResolveLedgerState returns the conservative
	// in-order prefix view before the first claim or fix witness.
	state, _ := ResolveLedgerState(ctx, localRunner, root, content, track)
	if !state.Found {
		return CheckpointStatus{State: CheckpointMissing, Mode: policy.Mode}
	}
	return CheckpointStatusAtState(ctx, localRunner, root, state, track, track, policy)
}

// readLedgerContent reads the working-tree ledger; a missing file is "".
func readLedgerContent(root string) (string, error) {
	raw, err := os.ReadFile(LedgerPath(root))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read review ledger %s: %w", LedgerPath(root), err)
	}
	return string(raw), nil
}

// CheckpointStatusAtCommit reads one committed ledger blob at tip using only
// local objects. Missing/unreadable ledgers fail open, just like the working
// tree inspection, and no uncommitted stamp can clear this status.
func CheckpointStatusAtCommit(ctx context.Context, runner wsgit.Runner, root, track, tip string, policy CheckpointPolicy) CheckpointStatus {
	localRunner := localOnlyGitRunner(runner)
	if !checkpointObjectsLocal(ctx, localRunner, root, tip) {
		return CheckpointStatus{State: CheckpointMissing, Mode: policy.Mode}
	}
	raw, err := localRunner.RunGit(ctx, root, "show", tip+":"+path.Join("ai-docs", ledgerFileName))
	if err != nil {
		return CheckpointStatus{State: CheckpointMissing, Mode: policy.Mode}
	}
	// Fail open: on an inspection error ResolveLedgerState returns the conservative
	// in-order prefix view before the first claim or fix witness.
	state, _ := ResolveLedgerState(ctx, localRunner, root, string(raw), tip)
	if !state.Found {
		return CheckpointStatus{State: CheckpointMissing, Mode: policy.Mode}
	}
	return CheckpointStatusAtState(ctx, localRunner, root, state, track, tip, policy)
}

// CheckpointStatusAtState evaluates a resolved 2-cursor ledger state against a
// pinned tip: Frontier and the legacy *Behind counts measure from
// state.EffectiveFrontier, the trigger counts from state.ClaimedHead.
// state.Found must be true.
//
// Require mode decides Due/State/Nudge on the frontier counts, so claims never
// bypass the merge gate; off and nudge modes decide on the trigger cursor
// counts (the Claimed*Behind counts when ClaimedHead is set). A state whose
// ClaimedHead is the frontier head spends no Git beyond the frontier counts.
func CheckpointStatusAtState(ctx context.Context, runner wsgit.Runner, root string, state LedgerState, track, tip string, policy CheckpointPolicy) CheckpointStatus {
	localRunner := localOnlyGitRunner(runner)
	cfg := policy.config
	entry := state.EffectiveFrontier
	st := CheckpointStatus{
		State:           CheckpointOK,
		Mode:            policy.Mode,
		HasLedger:       true,
		Frontier:        CheckpointFrontier{Base: entry.Base, Head: entry.Head, Verdict: entry.Verdict, Ref: entry.Ref},
		Track:           track,
		OpenClaimCount:  len(state.OpenClaims),
		PendingFixCount: len(state.PendingFixHeads),
	}
	if cfg.legacyOnly {
		st.LegacyMode = true
		st.LegacyThreshold = min(cfg.legacyCommits, SizeThresholdCommits)
	} else {
		st.MergesThreshold, st.LinesThreshold = cfg.merges, cfg.lines
	}

	frontier := measureCheckpointRange(ctx, localRunner, root, cfg, entry.Head, tip)
	if frontier.ok {
		st.LegacyCommitsBehind, st.MergesBehind, st.LinesBehind = frontier.commits, frontier.merges, frontier.lines
	}
	cursor, deciding := entry.Head, frontier
	if claimed := state.ClaimedHead; claimed != "" && claimed != entry.Head && !sameCommitLocal(ctx, localRunner, root, claimed, entry.Head) {
		st.ClaimedHead = claimed
		trigger := measureCheckpointRange(ctx, localRunner, root, cfg, claimed, tip)
		if trigger.ok {
			st.ClaimedCommitsBehind, st.ClaimedMergesBehind, st.ClaimedLinesBehind = trigger.commits, trigger.merges, trigger.lines
		}
		if policy.Mode != WatermarkRequire {
			cursor, deciding = claimed, trigger
		}
	}
	if !deciding.ok {
		return st
	}
	past := ""
	if cursor != entry.Head {
		past = " past claimed head " + cursor
	}

	if cfg.legacyOnly {
		if deciding.commits >= st.LegacyThreshold {
			st.nudged(fmt.Sprintf(
				"review watermark is %d %s behind %s%s (threshold: %d %s); consider running a sweep (lead-review range: %s..%s).",
				deciding.commits, pluralize(deciding.commits, "commit", "commits"), track, past,
				st.LegacyThreshold, pluralize(st.LegacyThreshold, "commit", "commits"),
				cursor, track,
			))
		}
		return st
	}
	if deciding.merges >= cfg.merges || deciding.lines >= cfg.lines {
		st.nudged(fmt.Sprintf(
			"review watermark is %d %s, %d net %s behind %s%s (thresholds: %d %s / %d %s); consider running a sweep (lead-review range: %s..%s).",
			deciding.merges, pluralize(deciding.merges, "merge", "merges"),
			deciding.lines, pluralize(deciding.lines, "line", "lines"),
			track, past,
			cfg.merges, pluralize(cfg.merges, "merge", "merges"),
			cfg.lines, pluralize(cfg.lines, "line", "lines"),
			cursor, track,
		))
	}
	return st
}

// CheckpointStatusAt evaluates a known frontier against a pinned tip. Track is
// its display name; all Git counts use tip so branch movement cannot change
// an inspection. It never reads or writes the ledger.
func CheckpointStatusAt(ctx context.Context, runner wsgit.Runner, root string, entry Entry, track, tip string, policy CheckpointPolicy) CheckpointStatus {
	return CheckpointStatusAtState(ctx, runner, root, LedgerState{EffectiveFrontier: entry, Found: true, ClaimedHead: entry.Head}, track, tip, policy)
}

// checkpointRange is one cursor's behind measurement; ok is false when it is
// uncomputable (missing objects, no merge base, or a Git failure).
type checkpointRange struct {
	commits, merges, lines int
	ok                     bool
}

// measureCheckpointRange counts from merge-base(cursor, tip) to tip: all
// commits in legacy mode, else eligible first-parent merges and net lines.
func measureCheckpointRange(ctx context.Context, runner wsgit.Runner, root string, cfg checkpointConfig, cursor, tip string) checkpointRange {
	if !checkpointObjectsLocal(ctx, runner, root, cursor, tip) {
		return checkpointRange{}
	}
	mb, err := wsgit.Client{Runner: runner}.MergeBase(ctx, root, cursor, tip)
	if err != nil {
		return checkpointRange{}
	}
	base := strings.TrimSpace(mb.MergeBase)
	if base == "" {
		return checkpointRange{}
	}
	if cfg.legacyOnly {
		count, ok := commitsAheadFromBase(ctx, runner, root, base, tip)
		return checkpointRange{commits: count, ok: ok}
	}
	pathspecs := reviewPathspecs(cfg.excludes)
	merges, err := eligibleFirstParentMerges(ctx, runner, root, base, tip, pathspecs)
	if err != nil {
		return checkpointRange{}
	}
	lines, err := netChangedLines(ctx, runner, root, base, tip, pathspecs)
	if err != nil {
		return checkpointRange{}
	}
	return checkpointRange{merges: merges, lines: lines, ok: true}
}

// sameCommitLocal reports whether two written SHAs name the same local commit;
// unresolvable objects compare unequal.
func sameCommitLocal(ctx context.Context, runner wsgit.Runner, root, a, b string) bool {
	if a == b {
		return true
	}
	if fullLowerSHARE.MatchString(a) && fullLowerSHARE.MatchString(b) {
		return false
	}
	ra, err := ResolveCommitLocal(ctx, runner, root, a)
	if err != nil {
		return false
	}
	rb, err := ResolveCommitLocal(ctx, runner, root, b)
	return err == nil && ra == rb
}

func (s *CheckpointStatus) nudged(text string) {
	s.State = CheckpointWarn
	if s.Mode == WatermarkOff {
		return
	}
	if s.Mode == WatermarkNudge {
		text = strings.Replace(text, "consider running a sweep", "run an immediate range sweep, stamping claimed over it first", 1)
	}
	if s.Mode == WatermarkRequire {
		text = strings.Replace(text, "consider running a sweep", "git.merge into the review track is refused; run a sweep", 1)
		text += " Commit the ledger stamp on the track, then retry. Judge from these counts and the diff's size and context whether to propose a user-approved fresh-start debt reset: review.stamp(base: " + s.Frontier.Head + ", head: <track tip>, verdict: \"bootstrap\", ref: \"debt-reset\"). A reset accepts this range unreviewed, including at the release gate; commit that stamp on the track before retrying."
	}
	s.Nudge, s.NudgeText = true, text
}
