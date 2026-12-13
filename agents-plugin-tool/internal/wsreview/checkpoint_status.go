package wsreview

import (
	"context"
	"fmt"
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
	entry, found, err := Frontier(root)
	if err != nil {
		return CheckpointStatus{State: CheckpointMissing, Mode: policy.Mode}
	}
	if !found {
		if _, err := localRunner.RunGit(ctx, root, "rev-parse", "--git-dir"); err != nil {
			return CheckpointStatus{State: CheckpointNoRepo, Mode: policy.Mode}
		}
		return CheckpointStatus{State: CheckpointMissing, Mode: policy.Mode}
	}
	track, err := ResolveTrackWith(ctx, localRunner, root)
	if err != nil {
		return CheckpointStatus{State: CheckpointNoRepo, Mode: policy.Mode}
	}
	return CheckpointStatusAt(ctx, localRunner, root, entry, track, track, policy)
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
	entry, found := ParseFrontier(string(raw))
	if !found {
		return CheckpointStatus{State: CheckpointMissing, Mode: policy.Mode}
	}
	return CheckpointStatusAt(ctx, localRunner, root, entry, track, tip, policy)
}

// CheckpointStatusAtState evaluates a resolved 2-cursor ledger state against a
// pinned tip: Frontier and the legacy *Behind counts measure from
// state.EffectiveFrontier, the trigger counts from state.ClaimedHead.
// state.Found must be true.
func CheckpointStatusAtState(ctx context.Context, runner wsgit.Runner, root string, state LedgerState, track, tip string, policy CheckpointPolicy) CheckpointStatus {
	// Spine placeholder: frontier-only evaluation until the cursor split lands.
	return CheckpointStatusAt(ctx, runner, root, state.EffectiveFrontier, track, tip, policy)
}

// CheckpointStatusAt evaluates a known frontier against a pinned tip. Track is
// its display name; all Git counts use tip so branch movement cannot change
// an inspection. It never reads or writes the ledger.
func CheckpointStatusAt(ctx context.Context, runner wsgit.Runner, root string, entry Entry, track, tip string, policy CheckpointPolicy) CheckpointStatus {
	localRunner := localOnlyGitRunner(runner)
	cfg := policy.config
	st := CheckpointStatus{
		State:     CheckpointOK,
		Mode:      policy.Mode,
		HasLedger: true,
		Frontier:  CheckpointFrontier{Base: entry.Base, Head: entry.Head, Verdict: entry.Verdict, Ref: entry.Ref},
		Track:     track,
	}
	if cfg.legacyOnly {
		st.LegacyMode = true
		st.LegacyThreshold = min(cfg.legacyCommits, SizeThresholdCommits)
	} else {
		st.MergesThreshold, st.LinesThreshold = cfg.merges, cfg.lines
	}

	if !checkpointObjectsLocal(ctx, localRunner, root, entry.Head, tip) {
		return st
	}

	mb, err := wsgit.Client{Runner: localRunner}.MergeBase(ctx, root, entry.Head, tip)
	if err != nil {
		return st
	}
	base := strings.TrimSpace(mb.MergeBase)
	if base == "" {
		return st
	}

	if cfg.legacyOnly {
		count, ok := commitsAheadFromBase(ctx, localRunner, root, base, tip)
		if !ok {
			return st
		}
		st.LegacyCommitsBehind = count
		if count >= st.LegacyThreshold {
			st.nudged(fmt.Sprintf(
				"review watermark is %d %s behind %s (threshold: %d %s); consider running a sweep (lead-review range: %s..%s).",
				count, pluralize(count, "commit", "commits"), track,
				st.LegacyThreshold, pluralize(st.LegacyThreshold, "commit", "commits"),
				entry.Head, track,
			))
		}
		return st
	}

	pathspecs := reviewPathspecs(cfg.excludes)
	merges, err := eligibleFirstParentMerges(ctx, localRunner, root, base, tip, pathspecs)
	if err != nil {
		return st
	}
	lines, err := netChangedLines(ctx, localRunner, root, base, tip, pathspecs)
	if err != nil {
		return st
	}
	st.MergesBehind, st.LinesBehind = merges, lines
	if merges >= cfg.merges || lines >= cfg.lines {
		st.nudged(fmt.Sprintf(
			"review watermark is %d %s, %d net %s behind %s (thresholds: %d %s / %d %s); consider running a sweep (lead-review range: %s..%s).",
			merges, pluralize(merges, "merge", "merges"),
			lines, pluralize(lines, "line", "lines"),
			track,
			cfg.merges, pluralize(cfg.merges, "merge", "merges"),
			cfg.lines, pluralize(cfg.lines, "line", "lines"),
			entry.Head, track,
		))
	}
	return st
}

func (s *CheckpointStatus) nudged(text string) {
	s.State = CheckpointWarn
	if s.Mode == WatermarkOff {
		return
	}
	if s.Mode == WatermarkNudge {
		text = strings.Replace(text, "consider running a sweep", "run an immediate range sweep unless one is already in flight on this track", 1)
	}
	if s.Mode == WatermarkRequire {
		text = strings.Replace(text, "consider running a sweep", "git.merge into the review track is refused; run a sweep", 1)
		text += " Commit the ledger stamp on the track, then retry. Judge from these counts and the diff's size and context whether to propose a user-approved fresh-start debt reset: review.stamp(base: " + s.Frontier.Head + ", head: <track tip>, verdict: \"bootstrap\", ref: \"debt-reset\"). A reset accepts this range unreviewed, including at the release gate; commit that stamp on the track before retrying."
	}
	s.Nudge, s.NudgeText = true, text
}
