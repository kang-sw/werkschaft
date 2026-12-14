// Claude worker automatic compaction from compaction.worker_hard.

package wsagent

import (
	"math"
	"strconv"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Claude Code's own automatic compaction, read from the 2.1.332 binary and
// checked against a live stream-json probe (2026-11-26):
//
//	window  = min(model window, CLAUDE_CODE_AUTO_COMPACT_WINDOW); the
//	          variable beats settings, and a value under 100000 counts as
//	          100000
//	reserve = min(model max output tokens, 20000)
//	trigger = window - reserve - 13000, or with
//	          CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=q (0 < q <= 100)
//	          min(floor((window-reserve)*q/100), window-reserve-13000)
//
// get_context_usage answers rawMaxTokens = window (autocompactSource "env"
// when the variable set it), the figure the mapper reports as the context
// window (claudeMapper.contextUsage). Its autoCompactThreshold is always
// window-reserve-13000: the probe's q=30 compacted at 62k tokens in a 100k
// window while the answer still read 67000, so that field ignores q and
// the trigger honours it. The result's modelUsage contextWindow stays the
// model's own window.
const (
	claudeAutoCompactWindowEnv = "CLAUDE_CODE_AUTO_COMPACT_WINDOW"
	claudeAutoCompactPctEnv    = "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"
	// claudeAutoCompactWindowFloor is the smallest window the variable sets.
	claudeAutoCompactWindowFloor = 100_000
	// claudeAutoCompactReserve is the output reserve q compensates for:
	// min(model max output tokens, 20000), assumed at its 20000 cap.
	claudeAutoCompactReserve = 20_000
	// claudeAutoCompactMaxWindow is the largest model window assumed for a
	// percent-only hard point, which sets no CLAUDE_CODE_AUTO_COMPACT_WINDOW.
	claudeAutoCompactMaxWindow = 1_000_000
)

// claudeAutoCompactEnv maps a Claude worker's compaction.worker_advisory and
// compaction.worker_hard to the variables above as a native backstop if a long
// tool loop ignores mid-turn compaction nudges. A zero hard threshold (off or
// unreadable) sets nothing. The model's window is unknown at launch, so
// both values must hold for every model window n:
//
//  1. The daemon's thresholds resolve as without them. The daemon
//     evaluates Threshold.Point against the window the harness reports,
//     w = min(n, W), and not against n. W is the window set, or n when
//     none is. Setting W to the hard point's token cap would shrink twice:
//     "80%|200k" resolves to min(80% of 200k, 200k) = 160k against w = 200k,
//     where the user meant min(80% of 1M, 200k) = 200k. So W only covers
//     the token terms (claudeAutoCompactWindow). For n >= W every term
//     resolves to the same point against w as against n, or both resolve
//     at or past the hard point, where only the hard compaction counts;
//     for n < W, w = n.
//
//  2. Claude's trigger is at or below the hard point, and as far above the
//     advisory as that ceiling allows. W is pinned by invariant 1, so q is
//     the only lever valid for every window. With reserve r = 20000 the
//     trigger is at most (w-r)*q/100, so q is the reserve-compensated
//     maximum
//
//     q = floor(min(T*100/(W-r), P*Wmax/(Wmax-r)))
//
//     for hard token count T and percent P, dropping whichever term is
//     absent. The token term binds on the largest window w = W; the percent
//     term (P*w/(w-r) falls as w grows) binds on the largest window Wmax,
//     which is W when a window is set and otherwise 1M
//     (claudeAutoCompactMaxWindow). q is emitted only under 100: a
//     tokens-only hard point with W = T computes above it and keeps
//     Claude's default trigger w-r-13000, already under T.
//
// The assumptions are reserve = 20k and a model window <= 1M. A larger
// window ("80%" on 2M triggers at about 1.604M against hard 1.6M) or a
// smaller output reserve lands the trigger slightly above the hard point,
// still well under the 120% forced cut. When the hard ceiling and advisory
// headroom conflict, the ceiling wins: some pairs cannot clear the advisory
// on a 200k window, e.g. percent-only "75%"/"80%" (q = 81, trigger 145.8k
// against advisory 150k), and launch cannot fix that without knowing n.
//
// For worker_advisory "50%|160k" and worker_hard "80%|200k" the result is
// W = 320000 and q = 66. On a 1M model the meter reads tokens/320k with the
// advisory at 160k and the hard point at 200k, both as configured, and
// Claude compacts at 198k. On a 200k model, w = 200k: advisory 100k, hard
// 160k, Claude at 118.8k. The cost of not knowing n at launch is that a
// model smaller than W compacts early, never late. Percentage-only strings
// ("75%", "80%") set only q = 81 and rawMaxTokens stays the model's
// window; the builtin defaults ("70%|200k", "80%|500k") resolve to
// W = 625000 and q = 82, so a 200k model compacts at 147.6k against the
// 140k advisory. Changing either key takes effect from the worker's next
// process start.
func claudeAutoCompactEnv(advisory, hard wsconfig.Threshold) map[string]string {
	if hard.Percent <= 0 && hard.Tokens <= 0 {
		return nil
	}
	window := claudeAutoCompactWindow(advisory, hard)
	maxWindow := float64(claudeAutoCompactMaxWindow)
	if window > 0 {
		maxWindow = window
	}
	pct := math.Inf(1)
	if hard.Percent > 0 {
		pct = hard.Percent * maxWindow / (maxWindow - claudeAutoCompactReserve)
	}
	if window > 0 {
		pct = math.Min(pct, hard.Tokens*100/(window-claudeAutoCompactReserve))
	}
	pct = math.Max(1, math.Floor(pct))
	set := map[string]string{}
	if window > 0 {
		set[claudeAutoCompactWindowEnv] = strconv.FormatInt(int64(window), 10)
	}
	if pct < 100 {
		set[claudeAutoCompactPctEnv] = strconv.FormatInt(int64(pct), 10)
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// claudeAutoCompactWindow is the window W claudeAutoCompactEnv sets, or 0
// for none. The hard point needs W >= its token count T, and W >= T/P for
// a combined "P%|T": any larger window then resolves it to T, as the
// model's own window does. The advisory needs, with T' the smaller of its
// token count and T: W >= its token count when that is under T, and W >=
// T'/P' for its percent P'. Its point then resolves exactly, or at or past
// the hard point on both windows.
func claudeAutoCompactWindow(advisory, hard wsconfig.Threshold) float64 {
	if hard.Tokens <= 0 {
		return 0
	}
	need := hard.Tokens
	if hard.Percent > 0 {
		need = math.Ceil(hard.Tokens * 100 / hard.Percent)
	}
	target := hard.Tokens
	if advisory.Tokens > 0 && advisory.Tokens < target {
		target = advisory.Tokens
		need = math.Max(need, math.Ceil(advisory.Tokens))
	}
	if advisory.Percent > 0 {
		need = math.Max(need, math.Ceil(target*100/advisory.Percent))
	}
	return math.Max(need, claudeAutoCompactWindowFloor)
}
