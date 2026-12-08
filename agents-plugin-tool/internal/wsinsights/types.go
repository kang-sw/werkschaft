// Package wsinsights reduces structured conversation rings into aggregate-only
// history. It has no dashboard, filesystem, database, or model dependency.
package wsinsights

import "time"

const (
	HourMs int64 = 60 * 60 * 1000
	DayMs  int64 = 24 * HourMs
	// LatencyBinCount covers [0,1), [1,2), ... [2^21,2^22) ms.
	// The final bin also includes longer durations (reported at its upper bound).
	LatencyBinCount = 23
)

// Session describes attribution at ingest time. Workspace is an already
// collapsed, cleaned key supplied by the host; changing Harness affects only
// subsequent records, not historical buckets.
type Session struct {
	ID, Workspace, Harness, Role string
	IsChild                      bool
}

type Key struct {
	BucketStart int64  `json:"bucket_start"`
	Workspace   string `json:"workspace"`
	Harness     string `json:"harness"`
	Role        string `json:"role"`
}

// Counters are additive, including Latency. Inputs is the sum of the three
// disjoint input categories; voice takes precedence over structured answers.
// ToolFailures is exact; per-tool attribution is partial when old summaries
// omit individual failures (see ToolBucket.UnattributedFailures).
type Counters struct {
	Sessions           int64                  `json:"sessions"`
	Inputs             int64                  `json:"inputs"`
	DirectInputs       int64                  `json:"direct_inputs"`
	AnswerInputs       int64                  `json:"answer_inputs"`
	VoiceInputs        int64                  `json:"voice_inputs"`
	ToolCalls          int64                  `json:"tool_calls"`
	ToolFailures       int64                  `json:"tool_failures"`
	OtherToolCalls     int64                  `json:"other_tool_calls"`
	Turns              int64                  `json:"turns"`
	LongTurns          int64                  `json:"long_turns"`
	TurnFailures       int64                  `json:"turn_failures"`
	Compactions        int64                  `json:"compactions"`
	CompactionFailures int64                  `json:"compaction_failures"`
	ExecWakes          int64                  `json:"exec_wakes"`
	ExecFailures       int64                  `json:"exec_failures"`
	ExecUnclassified   int64                  `json:"exec_unclassified"`
	ReviewPass         int64                  `json:"review_pass"`
	ReviewNeedsFix     int64                  `json:"review_needs_fix"`
	Latency            [LatencyBinCount]int64 `json:"latency"`
}

func (c *Counters) Add(v Counters) {
	c.Sessions += v.Sessions
	c.Inputs += v.Inputs
	c.DirectInputs += v.DirectInputs
	c.AnswerInputs += v.AnswerInputs
	c.VoiceInputs += v.VoiceInputs
	c.ToolCalls += v.ToolCalls
	c.ToolFailures += v.ToolFailures
	c.OtherToolCalls += v.OtherToolCalls
	c.Turns += v.Turns
	c.LongTurns += v.LongTurns
	c.TurnFailures += v.TurnFailures
	c.Compactions += v.Compactions
	c.CompactionFailures += v.CompactionFailures
	c.ExecWakes += v.ExecWakes
	c.ExecFailures += v.ExecFailures
	c.ExecUnclassified += v.ExecUnclassified
	c.ReviewPass += v.ReviewPass
	c.ReviewNeedsFix += v.ReviewNeedsFix
	for i, n := range v.Latency {
		c.Latency[i] += n
	}
}

type Bucket struct {
	Key
	Counters
}

type ToolKey struct {
	DayStart  int64  `json:"day_start"`
	Workspace string `json:"workspace"`
	Harness   string `json:"harness"`
	Name      string `json:"name"`
}

// An empty Name denotes overflow/unknown tool attribution. Failed counts only
// durably attributed failures. UnattributedFailures on the empty-name row
// preserves failures whose tool name was not retained, without guessing.
type ToolBucket struct {
	ToolKey
	Calls                int64 `json:"calls"`
	Failed               int64 `json:"failed"`
	UnattributedFailures int64 `json:"unattributed_failures"`
}

// Cursor is Type 2 mutable recovery state, committed atomically with Type 4
// bucket deltas. LastReply holds only a verdict classification, never prose.
// RingTurn closes the preceding replies: only their LAST reply can contribute
// a verdict. Keeping its key/classification until that boundary makes split
// deltas and restart equivalent to a single backfill. An unterminated turn has
// no final verdict yet. NoticeFailure prevents duplicate failure signals in a
// turn from counting twice, and is cleared at its boundary.
type Cursor struct {
	SessionID     string `json:"session_id"`
	Name          string `json:"name"`
	Entries       int64  `json:"entries"`
	LastAt        int64  `json:"last_at"`
	LastReply     string `json:"last_reply"`
	ReplyKey      Key    `json:"reply_key"`
	NoticeFailure bool   `json:"notice_failure"`
}

// RingWatermark is Type 2 recovery state for a fully consumed closed ring.
type RingWatermark struct {
	SessionID     string
	Fingerprint   string
	CursorName    string
	CursorEntries int64
	UpdatedAt     int64
}

type State struct {
	Watermarks []RingWatermark
	Buckets    []Bucket
	Tools      []ToolBucket
	Cursors    []Cursor
}

// Batch is a pending delta, not a full history rewrite. Flush serializes
// delivery; acknowledge it only after a successful transaction.
type Batch struct {
	State
	PruneBefore       int64
	DeletedWatermarks []string
}

func (b Batch) Empty() bool {
	return len(b.Buckets) == 0 && len(b.Tools) == 0 && len(b.Cursors) == 0 && len(b.Watermarks) == 0 && len(b.DeletedWatermarks) == 0 && b.PruneBefore == 0
}

// Filter ranges are inclusive SinceMs / exclusive UntilMs, compared with UTC
// bucket starts (hour granularity for buckets, day granularity for tools).
// Empty Workspaces and Role mean all. Tool counters have no role dimension.
type Filter struct {
	SinceMs, UntilMs int64
	Workspaces       map[string]bool
	Role             string
}

type Sync struct {
	LastSyncMs      int64 `json:"last_sync_ms"`
	Entries         int64 `json:"entries"`
	SessionsCovered int   `json:"sessions_covered"`
}

func FloorHour(ms int64) int64 { return time.UnixMilli(ms).UTC().Truncate(time.Hour).UnixMilli() }
func FloorDay(ms int64) int64  { return time.UnixMilli(ms).UTC().Truncate(24 * time.Hour).UnixMilli() }

// PruneBefore uses one UTC day horizon for insights and usage rollups.
func PruneBefore(now time.Time, retention time.Duration) int64 {
	return FloorDay(now.Add(-max(retention, 180*24*time.Hour)).UnixMilli())
}

func LatencyBin(ms int64) int {
	i := 0
	for ms >= 1 && i < LatencyBinCount-1 {
		i++
		ms >>= 1
	}
	return i
}

// Percentile returns a linearly interpolated millisecond estimate inside the
// fixed log-scale bin. ok=false means no measured durations, not zero latency.
func Percentile(bins [LatencyBinCount]int64, p float64) (ms float64, ok bool) {
	var total int64
	for _, n := range bins {
		total += n
	}
	if total == 0 {
		return 0, false
	}
	p = max(0, min(1, p))
	target := max(p*float64(total), 0.000001)
	var before int64
	for i, n := range bins {
		if n > 0 && float64(before+n) >= target {
			lo, hi := float64(0), float64(1)
			if i > 0 {
				lo = float64(int64(1) << (i - 1))
				hi = lo * 2
			}
			return lo + (hi-lo)*(target-float64(before))/float64(n), true
		}
		before += n
	}
	return 0, false
}

// LocalHours folds UTC hourly input buckets into the caller's timezone,
// including repeated local hours during DST. No filesystem access occurs.
func LocalHours(buckets []Bucket, loc *time.Location) [24]int64 {
	if loc == nil {
		loc = time.UTC
	}
	var hours [24]int64
	for _, b := range buckets {
		hours[time.UnixMilli(b.BucketStart).In(loc).Hour()] += b.Inputs
	}
	return hours
}
