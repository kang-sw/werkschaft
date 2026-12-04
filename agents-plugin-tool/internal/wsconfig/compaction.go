package wsconfig

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	ItemCompactionIdleNudgeTokens                = "compaction.idle_nudge_tokens"
	DefaultCompactionIdleNudgeTokens             = 100000
	ItemCompactionIdleNudgeSeconds               = "compaction.idle_nudge_seconds"
	DefaultCompactionIdleNudgeSeconds            = 1500
	MaxCompactionIdleNudgeSeconds          int64 = math.MaxInt64 / int64(time.Second)
	ItemCompactionNativeFallbackPercent          = "compaction.native_fallback_percent"
	DefaultCompactionNativeFallbackPercent       = 120
	// ItemCompactionLeadMode selects whether hosted leads use native or ws-managed compaction.
	ItemCompactionLeadMode = "compaction.lead_mode"
	// ItemCompactionWorkerMode is the worker counterpart: native or ws-managed
	// compaction for hosted non-lead workers.
	ItemCompactionWorkerMode = "compaction.worker_mode"
	// ItemCompactionSummaryMode chooses self-summary or the pooled summary role.
	ItemCompactionSummaryMode = "compaction.summary_mode"
	CompactionSummarySelf     = "self"
	CompactionSummaryPooled   = "pooled"
	CompactionModeNative      = "native"
	CompactionModeWS          = "ws"
)

// CompactionDefaults are shared by every hosted harness and both readers.
var CompactionDefaults = map[string]string{
	ItemCompactionIdleNudgeTokens:       "100000",
	ItemCompactionIdleNudgeSeconds:      "1500",
	ItemCompactionNativeFallbackPercent: strconv.Itoa(DefaultCompactionNativeFallbackPercent),
	ItemCompactionSummaryMode:           CompactionSummaryPooled,
	ItemCompactionLeadMode:              CompactionModeWS,
	ItemCompactionWorkerMode:            CompactionModeWS,
	"compaction.lead_advisory":          "70%|200k",
	"compaction.lead_hard":              "80%|300k",
	"compaction.worker_advisory":        "70%|200k",
	"compaction.worker_hard":            "80%|500k",
}

// ParseNativeFallbackPercent parses the native fallback threshold as a percent of hard.
func ParseNativeFallbackPercent(value string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < 100 {
		return 0, fmt.Errorf("native fallback percent must be a base-10 integer >= 100; got %q", value)
	}
	return n, nil
}

// ThresholdPattern is the existing percent/token/whichever-first grammar.
const ThresholdPattern = `(?:100|[1-9][0-9]?)%?|(?:[0-9]*[1-9][0-9]*(?:\.[0-9]+)?|0+\.[0-9]*[1-9][0-9]*)[km]|(?:100|[1-9][0-9]?)%?\|(?:[0-9]*[1-9][0-9]*(?:\.[0-9]+)?|0+\.[0-9]*[1-9][0-9]*)[km]|(?:[0-9]*[1-9][0-9]*(?:\.[0-9]+)?|0+\.[0-9]*[1-9][0-9]*)[km]\|(?:100|[1-9][0-9]?)%?`

var thresholdRE = regexp.MustCompile("^(?:" + ThresholdPattern + ")$")

// Threshold holds a percent, a token count, or one of each.
type Threshold struct{ Percent, Tokens float64 }

func ParseThreshold(value string) (Threshold, error) {
	var out Threshold
	if !thresholdRE.MatchString(value) {
		return out, fmt.Errorf("expected a percent (1-100), token count (150k, 1.5m), or one of each joined by |")
	}
	for _, part := range strings.Split(value, "|") {
		scale := float64(0)
		switch part[len(part)-1] {
		case 'k':
			scale = 1000
		case 'm':
			scale = 1000000
		}
		if scale > 0 {
			n, _ := strconv.ParseFloat(part[:len(part)-1], 64)
			out.Tokens = n * scale
			if math.IsInf(out.Tokens, 0) {
				return Threshold{}, fmt.Errorf("token count is too large")
			}
		} else {
			out.Percent, _ = strconv.ParseFloat(strings.TrimSuffix(part, "%"), 64)
		}
	}
	return out, nil
}

// Point is the first threshold inside window; counts beyond it never fire.
//
// An unknown window (<= 0) is +Inf even for a token count: a token term is
// checked against the window (a count past it never fires), and that check
// cannot run without one. A fallback on the bare count could fire a hard
// compaction against a window that turns out smaller than the count. Every
// hosted harness reports its window with its usage: Claude from each init's
// get_context_usage and every result, Codex and agy with each usage push.
// So a zero window is only a brief gap, and the observation after it
// decides.
func (t Threshold) Point(window float64) float64 {
	point := math.Inf(1)
	if t.Percent > 0 && window > 0 {
		point = window * t.Percent / 100
	}
	if t.Tokens > 0 && window > 0 && t.Tokens <= window {
		point = math.Min(point, t.Tokens)
	}
	return point
}

// Compaction resolves layer-major, unlike the older bucket-major knobs.
// legacy is the descriptor's matching lead key, empty for workers. Builtin
// legacy defaults are deliberately not migration reads.
func (r *Resolver) Compaction(sessionKey, key, harness, legacy string) (ResolvedValue, string, error) {
	def, ok := CompactionDefaults[key]
	if !ok {
		return ResolvedValue{}, "", fmt.Errorf("unknown compaction key %q", key)
	}
	keys := []string{}
	if harness != "" && harness != "*" && harness != "all" {
		keys = append(keys, key+"."+harness)
	}
	keys = append(keys, key)
	if legacy != "" {
		keys = append(keys, legacy)
	}
	if r.sessionR != nil && sessionKey != "" {
		for _, k := range keys {
			if v, ok := r.sessionR.GetOverride(sessionKey, k); ok && v != "" {
				return ResolvedValue{Value: v, Scope: ScopeSession}, k, nil
			}
		}
	}
	project, err := Load(r.opts)
	if err != nil {
		return ResolvedValue{}, "", err
	}
	repo, err := loadRepoConfig(r.opts)
	if err != nil {
		return ResolvedValue{}, "", err
	}
	global, err := loadGlobalConfig(r.opts)
	if err != nil {
		return ResolvedValue{}, "", err
	}
	for _, layer := range []struct {
		scope  Scope
		values map[string]string
	}{{ScopeProject, project.Overrides}, {ScopeRepo, repo.Overrides}, {ScopeGlobal, global.Overrides}} {
		for _, k := range keys {
			if v, ok := layer.values[k]; ok && v != "" {
				return ResolvedValue{Value: v, Scope: layer.scope}, k, nil
			}
		}
	}
	return ResolvedValue{Value: def, Scope: ScopeBuiltin}, key, nil
}

// ParseIdleNudgeTokens parses the context threshold; zero disables idle nudges.
func ParseIdleNudgeTokens(value string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("idle nudge tokens must be a base-10 integer >= 0; got %q", value)
	}
	return n, nil
}

// ParseIdleNudgeSeconds parses the positive idle duration in seconds, bounded
// so time.Duration(n) * time.Second never overflows signed int64 nanoseconds.
func ParseIdleNudgeSeconds(value string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || n < 1 || n > MaxCompactionIdleNudgeSeconds {
		return 0, fmt.Errorf("idle nudge seconds must be a base-10 integer from 1 to %d; got %q", MaxCompactionIdleNudgeSeconds, value)
	}
	return n, nil
}
