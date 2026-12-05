package wsdashboard

import (
	"net/http"
	"path/filepath"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsinsights"
)

// InsightsSpan describes actual source coverage, in Unix milliseconds. Null
// endpoints mean there are no observations. UntilMs is exclusive; Partial says
// the source starts after the requested horizon. Counts are bucket-granular.
type InsightsSpan struct {
	SinceMs *int64 `json:"since_ms"`
	UntilMs *int64 `json:"until_ms"`
	Partial bool   `json:"partial"`
}

// InsightsMetrics exposes ring-derived counts (Counters' JSON fields), split
// session starts, failure fractions in [0,1], and approximate latency in ms.
// P50/P95 are null without durations; OutputTPS and InterruptRatio are null
// until a durable producer exists. LeadP50/P95 exclude worker turns. Span is
// the actual span of ring buckets. Latency's raw bins are also available.
type InsightsMetrics struct {
	wsinsights.Counters
	LeadSessions          int64        `json:"lead_sessions"`
	WorkerSessions        int64        `json:"worker_sessions"`
	ToolFailureRate       *float64     `json:"tool_failure_rate"`
	P50Ms                 *float64     `json:"p50_ms"`
	P95Ms                 *float64     `json:"p95_ms"`
	LeadP50Ms             *float64     `json:"lead_p50_ms"`
	LeadP95Ms             *float64     `json:"lead_p95_ms"`
	OutputTPS             *float64     `json:"output_tps"`
	InterruptRatio        *float64     `json:"interrupt_ratio"`
	CompactionsPerSession *float64     `json:"compactions_per_session"`
	Span                  InsightsSpan `json:"span"`
}

// InsightsWorkspace is a selector entry and section A breakdown row. Key is
// the collapsed root (empty only for unattributed historical rings); Label
// disambiguates equal basenames and Path is the full tooltip path. Metrics
// obey the selected range and role. LastActivityMs is the latest bucket hour,
// not a precise event timestamp. Project contains refresh status and cards.
type InsightsWorkspace struct {
	Key            string          `json:"key"`
	Label          string          `json:"label"`
	Path           string          `json:"path"`
	Metrics        InsightsMetrics `json:"metrics"`
	LastActivityMs *int64          `json:"last_activity_ms"`
	Project        InsightsProject `json:"project"`
}

// InsightsDay is one local calendar date (YYYY-MM-DD). Inputs, Turns,
// and Compactions are additive chart series; zero means observed
// coverage with no such events. Git's daily series is in Project.Git.Daily.
type InsightsDay struct {
	Day         string `json:"day"`
	Inputs      int64  `json:"inputs"`
	Turns       int64  `json:"turns"`
	Compactions int64  `json:"compactions"`
}

// InsightsHarness is section B's row and bar-chart input. Usage is independent
// of role; Daily is exactly 14 local dates ending today, filtered to the
// selected horizon. Metrics.OutputTPS remains null without a durable producer.
type InsightsHarness struct {
	Harness string          `json:"harness"`
	Metrics InsightsMetrics `json:"metrics"`
	Usage   InsightsUsage   `json:"usage"`
	Daily   []InsightsDay   `json:"daily"`
}

// InsightsTool describes a canonical tool across all roles (the durable tool
// table has no role dimension). UnattributedFailures discloses incomplete
// legacy attribution. Name="" is the Other/unknown row, not an invented tool.
type InsightsTool struct {
	Name                 string   `json:"name"`
	Calls                int64    `json:"calls"`
	Failed               int64    `json:"failed"`
	UnattributedFailures int64    `json:"unattributed_failures"`
	FailureRate          *float64 `json:"failure_rate"`
}

// InsightsVerdicts keeps reviewer runs and ledger sweeps separate while
// exposing a total. Ledger is null when no workspace has a readable ledger.
type InsightsVerdicts struct {
	Reviewer InsightsVerdictCounts  `json:"reviewer"`
	Ledger   *InsightsVerdictCounts `json:"ledger"`
	Total    InsightsVerdictCounts  `json:"total"`
}

// InsightsVerdictCounts contains official verdict counts only. Exec failures
// never enter these fields.
type InsightsVerdictCounts struct {
	Pass     int64 `json:"pass"`
	NeedsFix int64 `json:"needs_fix"`
	Block    int64 `json:"block"`
}

// InsightsFriction is a deterministic chip. Kind identifies a ring counter or
// keyword; Keyword is populated only for FTS signals. Count=null means the
// conversation index was unavailable. Keyword counts include every matching retained user entry and obey
// range/workspace/role; Capped is false for the aggregate FTS source.
type InsightsFriction struct {
	Kind    string `json:"kind"`
	Keyword string `json:"keyword"`
	Count   *int64 `json:"count"`
	Capped  bool   `json:"capped"`
}

// InsightsOverview is the version-1 browser contract. Every collection is
// non-null. Null metrics render as "—", never zero. Timezone is the daemon's
// local zone; hours and dates are folded in that zone without loading zone
// files on requests. SinceMs/UntilMs bound UTC bucket starts. Sync is global,
// not narrowed by filters. CoverageFacts are stable localization identifiers,
// not UI prose. HarnessAttribution and ToolRoleScope disclose approximations.
// Projects is the selected workspaces' sum; Workspaces always lists every
// known root so filtering never loses selector entries. Usage is role-agnostic
// and states its own workspace/account scope. RefreshPending never delays JSON.
type InsightsOverview struct {
	Version            int                 `json:"version"`
	Range              string              `json:"range"`
	Role               string              `json:"role"`
	Workspace          string              `json:"workspace"`
	SinceMs            int64               `json:"since_ms"`
	UntilMs            int64               `json:"until_ms"`
	Timezone           string              `json:"timezone"`
	Sync               InsightsSync        `json:"sync"`
	CoverageFacts      []string            `json:"coverage_facts"`
	HarnessAttribution string              `json:"harness_attribution"`
	ToolRoleScope      string              `json:"tool_role_scope"`
	Metrics            InsightsMetrics     `json:"metrics"`
	Usage              InsightsUsage       `json:"usage"`
	Workspaces         []InsightsWorkspace `json:"workspaces"`
	Harnesses          []InsightsHarness   `json:"harnesses"`
	Hours              [24]int64           `json:"hours"`
	Days               []InsightsDay       `json:"days"`
	Tools              []InsightsTool      `json:"tools"`
	FailureHotspots    []InsightsTool      `json:"failure_hotspots"`
	Projects           InsightsProject     `json:"projects"`
	Verdicts           InsightsVerdicts    `json:"verdicts"`
	Friction           []InsightsFriction  `json:"friction"`
	RefreshPending     bool                `json:"refresh_pending"`
}

func insightsPtr[T any](v T) *T { return &v }

func insightsRatio(n, d int64) *float64 {
	if d == 0 {
		return nil
	}
	return insightsPtr(float64(n) / float64(d))
}

func insightsSpan(since, until, requested int64) InsightsSpan {
	if until == 0 {
		return InsightsSpan{}
	}
	return InsightsSpan{insightsPtr(since), insightsPtr(until), since > requested}
}

func insightsMetrics(buckets []wsinsights.Bucket, since int64) InsightsMetrics {
	var m InsightsMetrics
	var lead [wsinsights.LatencyBinCount]int64
	var first, last int64
	for _, b := range buckets {
		m.Add(b.Counters)
		if b.Role == "worker" {
			m.WorkerSessions += b.Sessions
		} else {
			m.LeadSessions += b.Sessions
			for i, n := range b.Latency {
				lead[i] += n
			}
		}
		if last == 0 || b.BucketStart < first {
			first = b.BucketStart
		}
		last = max(last, b.BucketStart+wsinsights.HourMs)
	}
	m.Span = insightsSpan(first, last, since)
	m.ToolFailureRate = insightsRatio(m.ToolFailures, m.ToolCalls)
	m.CompactionsPerSession = insightsRatio(m.Compactions, m.Sessions)
	if v, ok := wsinsights.Percentile(m.Latency, .5); ok {
		m.P50Ms = &v
	}
	if v, ok := wsinsights.Percentile(m.Latency, .95); ok {
		m.P95Ms = &v
	}
	if v, ok := wsinsights.Percentile(lead, .5); ok {
		m.LeadP50Ms = &v
	}
	if v, ok := wsinsights.Percentile(lead, .95); ok {
		m.LeadP95Ms = &v
	}
	return m
}

func insightsDays(buckets []wsinsights.Bucket, loc *time.Location) []InsightsDay {
	days := map[string]InsightsDay{}
	for _, b := range buckets {
		key := time.UnixMilli(b.BucketStart).In(loc).Format("2006-01-02")
		v := days[key]
		v.Day = key
		v.Inputs += b.Inputs
		v.Turns += b.Turns
		v.Compactions += b.Compactions
		days[key] = v
	}
	out := make([]InsightsDay, 0, len(days))
	for _, v := range days {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day < out[j].Day })
	return out
}

func insightsSparkline(buckets []wsinsights.Bucket, now time.Time, loc *time.Location) []InsightsDay {
	indexed := map[string]InsightsDay{}
	for _, v := range insightsDays(buckets, loc) {
		indexed[v.Day] = v
	}
	out := make([]InsightsDay, 0, 14)
	for i := 13; i >= 0; i-- {
		key := now.In(loc).AddDate(0, 0, -i).Format("2006-01-02")
		v := indexed[key]
		v.Day = key
		out = append(out, v)
	}
	return out
}

// insightsOverview performs only in-memory copies/folds. Refresh scheduling
// belongs to the HTTP handler and writes only a nonblocking channel.
func (d *Daemon) insightsOverview(rangeKey, role, workspace string, now time.Time) InsightsOverview {
	until := wsinsights.FloorHour(now.UnixMilli()) + wsinsights.HourMs
	since := wsinsights.PruneBefore(now, d.sessionRetention())
	switch rangeKey {
	case "7d":
		since = until - 7*wsinsights.DayMs
	case "30d":
		since = until - 30*wsinsights.DayMs
	}
	o := InsightsOverview{Version: 1, Range: rangeKey, Role: role, Workspace: workspace, SinceMs: since, UntilMs: until, Timezone: "UTC",
		CoverageFacts:      []string{"daemon_user_cache_only", "separate_os_user_wsl_cache", "registered_workspaces_only", "retained_ring_backfill", "bucket_granularity", "usage_role_agnostic"},
		HarnessAttribution: "backend_at_ingest", ToolRoleScope: "all",
		Workspaces: []InsightsWorkspace{}, Harnesses: []InsightsHarness{}, Days: []InsightsDay{}, Tools: []InsightsTool{}, FailureHotspots: []InsightsTool{}, Friction: []InsightsFriction{},
	}
	o.Sync = d.InsightsSync()
	o.Usage = InsightsUsage{Scope: "account-wide", Estimate: true, ByWorkspace: []InsightsUsageWorkspace{}}
	if d.insights == nil {
		return o
	}
	h := d.insights
	loc := h.projects.location
	o.Timezone = h.projects.timezone
	snapshot := h.projects.snapshot()
	all := h.aggregate.Buckets(wsinsights.Filter{})
	known := map[string]bool{}
	for _, b := range all {
		known[h.projects.cached(b.Workspace)] = true
	}
	if d.index != nil {
		for _, s := range d.index.Sessions() {
			if s.Project != "" {
				known[h.projects.cached(s.Project)] = true
			}
		}
	}
	for k := range snapshot {
		known[k] = true
	}
	// All filtering happens after identity lookup in RAM; old persisted keys
	// and usage roots may still be worktrees and need the same cached alias.
	selected := []wsinsights.Bucket{}
	byWorkspace := map[string][]wsinsights.Bucket{}
	byHarness := map[string][]wsinsights.Bucket{}
	for _, b := range all {
		b.Workspace = h.projects.cached(b.Workspace)
		if b.BucketStart < since || b.BucketStart >= until || (role != "all" && b.Role != role) {
			continue
		}
		byWorkspace[b.Workspace] = append(byWorkspace[b.Workspace], b)
		if workspace != "" && b.Workspace != workspace {
			continue
		}
		selected = append(selected, b)
		byHarness[b.Harness] = append(byHarness[b.Harness], b)
	}
	o.Metrics = insightsMetrics(selected, since)
	o.Hours = wsinsights.LocalHours(selected, loc)
	o.Days = insightsDays(selected, loc)
	usages := d.insightsUsage(since, until, workspace)
	o.Usage = usages.total
	harnessSet := map[string]bool{}
	for k := range byHarness {
		harnessSet[k] = true
	}
	for k := range usages.harnesses {
		harnessSet[k] = true
	}
	for k := range harnessSet {
		if _, ok := usages.harnesses[k]; !ok {
			usages.harnesses[k] = InsightsUsage{Scope: o.Usage.Scope, Estimate: true, Pricing: o.Usage.Pricing, ByWorkspace: []InsightsUsageWorkspace{}}
		}
		o.Harnesses = append(o.Harnesses, InsightsHarness{Harness: k, Metrics: insightsMetrics(byHarness[k], since), Usage: usages.harnesses[k], Daily: insightsSparkline(byHarness[k], now, loc)})
	}
	sort.Slice(o.Harnesses, func(i, j int) bool { return o.Harnesses[i].Harness < o.Harnesses[j].Harness })
	labels := insightsLabels(known)
	selectedProjects := []InsightsProject{}
	for k := range known {
		m := insightsMetrics(byWorkspace[k], since)
		p := insightsProjectView(snapshot[k], since, until)
		row := InsightsWorkspace{Key: k, Path: k, Label: labels[k], Metrics: m, Project: p}
		if m.Span.UntilMs != nil {
			row.LastActivityMs = insightsPtr(*m.Span.UntilMs - wsinsights.HourMs)
		}
		o.Workspaces = append(o.Workspaces, row)
		if workspace == "" || workspace == k {
			selectedProjects = append(selectedProjects, p)
		}
	}
	sort.Slice(o.Workspaces, func(i, j int) bool { return o.Workspaces[i].Key < o.Workspaces[j].Key })
	o.Projects = insightsSumProjects(selectedProjects)
	o.Verdicts.Reviewer = InsightsVerdictCounts{Pass: o.Metrics.ReviewPass, NeedsFix: o.Metrics.ReviewNeedsFix}
	o.Verdicts.Ledger = o.Projects.Ledger
	o.Verdicts.Total = o.Verdicts.Reviewer
	if v := o.Verdicts.Ledger; v != nil {
		o.Verdicts.Total.Pass += v.Pass
		o.Verdicts.Total.NeedsFix += v.NeedsFix
		o.Verdicts.Total.Block += v.Block
	}
	tools := map[string]InsightsTool{}
	for _, b := range h.aggregate.Tools(wsinsights.Filter{SinceMs: wsinsights.FloorDay(since), UntilMs: until}) {
		if workspace != "" && h.projects.cached(b.Workspace) != workspace {
			continue
		}
		v := tools[b.Name]
		v.Name = b.Name
		v.Calls += b.Calls
		v.Failed += b.Failed
		v.UnattributedFailures += b.UnattributedFailures
		tools[b.Name] = v
	}
	for _, v := range tools {
		v.FailureRate = insightsRatio(v.Failed, v.Calls)
		o.Tools = append(o.Tools, v)
		if v.Failed > 0 || v.UnattributedFailures > 0 {
			o.FailureHotspots = append(o.FailureHotspots, v)
		}
	}
	sort.Slice(o.Tools, func(i, j int) bool {
		if o.Tools[i].Calls != o.Tools[j].Calls {
			return o.Tools[i].Calls > o.Tools[j].Calls
		}
		return o.Tools[i].Name < o.Tools[j].Name
	})
	sort.Slice(o.FailureHotspots, func(i, j int) bool {
		a, b := o.FailureHotspots[i], o.FailureHotspots[j]
		if a.Failed != b.Failed {
			return a.Failed > b.Failed
		}
		return a.Name < b.Name
	})
	for _, v := range []struct {
		k string
		n int64
	}{{"turn_failures", o.Metrics.TurnFailures}, {"tool_failures", o.Metrics.ToolFailures}, {"compaction_failures", o.Metrics.CompactionFailures}, {"needs_fix", o.Verdicts.Total.NeedsFix}, {"block", o.Verdicts.Total.Block}, {"long_turns", o.Metrics.LongTurns}} {
		o.Friction = append(o.Friction, InsightsFriction{Kind: v.k, Count: insightsPtr(v.n)})
	}
	o.Friction = append(o.Friction, h.projects.frictionView(since, until, role, workspace)...)
	return o
}

func insightsLabels(known map[string]bool) map[string]string {
	counts := map[string]int{}
	out := map[string]string{}
	for k := range known {
		counts[filepath.Base(k)]++
	}
	for k := range known {
		label := filepath.Base(k)
		if counts[label] > 1 {
			label = filepath.Base(filepath.Dir(k)) + string(filepath.Separator) + label
		}
		// One parent segment can still collide; retain the full path in that case.
		out[k] = label
	}
	seen := map[string]int{}
	for _, v := range out {
		seen[v]++
	}
	for k, v := range out {
		if seen[v] > 1 {
			out[k] = k
		}
	}
	return out
}

func (d *Daemon) handleInsightsOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	rangeKey := q.Get("range")
	if rangeKey == "" {
		rangeKey = "7d"
	}
	role := q.Get("role")
	if role == "" {
		role = "all"
	}
	if (rangeKey != "7d" && rangeKey != "30d" && rangeKey != "all") || (role != "all" && role != "lead" && role != "worker") {
		http.Error(w, "invalid range or role", http.StatusBadRequest)
		return
	}
	now := time.Now()
	pending := d.requestInsightsRefresh(now)
	o := d.insightsOverview(rangeKey, role, q.Get("workspace"), now)
	o.RefreshPending = pending
	w.Header().Set("Cache-Control", "no-store")
	writeGitJSON(w, o)
}
