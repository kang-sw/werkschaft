package wsdashboard

import (
	"encoding/json"
	"math"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

type overviewAgentsResponse struct {
	Owner      string                         `json:"owner"`
	CanControl bool                           `json:"canControl"`
	Topics     map[string]overviewTopicAgents `json:"topics"`
}
type overviewTopicAgents struct {
	Active []overviewAgentItem `json:"active"`
	Ended  []overviewAgentItem `json:"ended"`
}
type overviewAgentChild struct {
	ReplyID     string             `json:"replyId"`
	Label       string             `json:"label"`
	Role        string             `json:"role,omitempty"`
	Status      string             `json:"status"`
	Phase       string             `json:"phase,omitempty"`
	Tool        string             `json:"tool,omitempty"`
	StartedAtMs int64              `json:"startedAtMs,omitempty"`
	Usage       *agentUsageSummary `json:"usage,omitempty"`
	Href        string             `json:"href"`
}
type overviewAgentGit struct {
	Repo     string `json:"repo,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Worktree string `json:"worktree,omitempty"`
	Dirty    *int   `json:"dirty,omitempty"`
	Ahead    *int   `json:"ahead,omitempty"`
	Behind   *int   `json:"behind,omitempty"`
}
type overviewAgentItem struct {
	Usage              *agentUsageSummary   `json:"usage,omitempty"`
	ReplyID            string               `json:"replyId"`
	Label              string               `json:"label"`
	Role               string               `json:"role,omitempty"`
	Harness            string               `json:"harness,omitempty"`
	Model              string               `json:"model,omitempty"`
	Effort             string               `json:"effort,omitempty"`
	Tier               string               `json:"tier,omitempty"`
	Status             string               `json:"status"`
	Phase              string               `json:"phase,omitempty"`
	Tool               string               `json:"tool,omitempty"`
	Activity           string               `json:"activity,omitempty"`
	ActivityKind       string               `json:"activityKind,omitempty"`
	StartedAtMs        int64                `json:"startedAtMs,omitempty"`
	TurnStartedAtMs    int64                `json:"turnStartedAtMs,omitempty"`
	EndedAtMs          int64                `json:"endedAtMs,omitempty"`
	LastActiveAtMs     int64                `json:"lastActiveAtMs,omitempty"`
	ActiveMs           int64                `json:"activeMs,omitempty"`
	ContextPct         *int                 `json:"contextPct,omitempty"`
	ContextUsed        int64                `json:"contextUsed,omitempty"`
	ContextMax         int64                `json:"contextMax,omitempty"`
	Compactions        int                  `json:"compactions,omitempty"`
	CompactionWarnings int                  `json:"compactionWarnings,omitempty"`
	LastCompactOrigin  string               `json:"lastCompactOrigin,omitempty"`
	Cwd                string               `json:"cwd,omitempty"`
	Git                *overviewAgentGit    `json:"git,omitempty"`
	RSSBytes           uint64               `json:"rssBytes,omitempty"`
	UnreadMail         int                  `json:"unreadMail,omitempty"`
	BgJobs             int                  `json:"bgJobs,omitempty"`
	Children           []overviewAgentChild `json:"children,omitempty"`
	Href               string               `json:"href"`

	// ActivityStartedAtMs starts the open segment excluded from ActiveMs.
	ActivityStartedAtMs int64 `json:"activityStartedAtMs,omitempty"`
}

// handleOverviewAgents reads only resident board, record, index and telemetry
// caches. In particular a nil SnapshotCache must never use lastKnown's disk
// fallback, and a missing git/RSS sample must never start a producer. An
// explicit GET ?selected=<replyID> triggers a bounded warm for that single
// projected agent only; passive listing remains cache-only.
func (d *Daemon) handleOverviewAgents(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !ValidReplyID(replyID) || d.index == nil {
		http.NotFound(w, r)
		return
	}
	owner, ok := d.index.Session(replyID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	selectedID := ""
	if r.Method == http.MethodGet {
		if cand := strings.TrimSpace(r.URL.Query().Get("selected")); ValidReplyID(cand) {
			selectedID = cand
		}
	}
	out := overviewAgentsResponse{Owner: replyID, CanControl: localViewer(r), Topics: map[string]overviewTopicAgents{}}
	links := boardTopicAgents(d.source, replyID)
	if len(links) > 0 {
		p := overviewProjection{d: d, local: localViewer(r), ownerRoot: owner.Project, selectedID: selectedID, rows: map[string]wslive.Agent{}, records: map[string]AgentRecordSnapshot{}, snaps: map[string]*wslive.Snapshot{}, projects: map[string]string{}}
		if host, ok := d.agents.(AgentMetadataHost); ok {
			p.host = host
		}
		// The index enumerates resident identities only; metadata supplies parent
		// edges for children that have not reached their parent's snapshot yet.
		for id, project := range d.index.sessionIdentities() {
			p.projects[id] = project
		}
		p.addRows(p.snapshot(replyID))
		ids := map[string]bool{}
		for _, topic := range links {
			for _, link := range topic {
				if ValidReplyID(link.ReplyID) {
					ids[link.ReplyID] = true
				}
			}
		}
		ordered := make([]string, 0, len(ids))
		for id := range ids {
			ordered = append(ordered, id)
		}
		sort.Strings(ordered)
		for _, id := range ordered {
			p.addRows(p.snapshot(id))
		}
		for id := range p.projects {
			p.record(id)
		}
		for topic, agents := range links {
			group := overviewTopicAgents{Active: []overviewAgentItem{}, Ended: []overviewAgentItem{}}
			for _, link := range agents {
				if !ValidReplyID(link.ReplyID) {
					continue
				}
				item, active := p.item(link.ReplyID)
				item.Role = link.Role
				if active {
					item.Children = p.children(link.ReplyID)
					group.Active = append(group.Active, item)
				} else {
					group.Ended = append(group.Ended, item)
				}
			}
			sort.Slice(group.Active, func(i, j int) bool { return overviewActiveLess(group.Active[i], group.Active[j]) })
			sort.Slice(group.Ended, func(i, j int) bool {
				a, b := group.Ended[i], group.Ended[j]
				if a.EndedAtMs != b.EndedAtMs {
					return a.EndedAtMs > b.EndedAtMs
				}
				if a.LastActiveAtMs != b.LastActiveAtMs {
					return a.LastActiveAtMs > b.LastActiveAtMs
				}
				return a.ReplyID < b.ReplyID
			})
			out.Topics[topic] = group
		}
	}
	raw, _ := json.Marshal(out)
	if r.Method == http.MethodHead {
		w = overviewHeadWriter{w}
	}
	serveRevalidatedJSON(w, r, raw)
}

type overviewHeadWriter struct{ http.ResponseWriter }

func (w overviewHeadWriter) Write(raw []byte) (int, error) { return len(raw), nil }

type overviewProjection struct {
	d          *Daemon
	host       AgentMetadataHost
	local      bool
	ownerRoot  string
	selectedID string
	rows       map[string]wslive.Agent
	records    map[string]AgentRecordSnapshot
	snaps      map[string]*wslive.Snapshot
	projects   map[string]string
}

func (p *overviewProjection) snapshot(id string) *wslive.Snapshot {
	if snap, ok := p.snaps[id]; ok {
		return snap
	}
	var snap *wslive.Snapshot
	if p.d.snapshots != nil {
		snap = p.d.snapshots.lastKnown(p.d.dir, id)
	}
	p.snaps[id] = snap
	return snap
}

// Retained name check: pi: is the retained live-row ID and parent-ID prefix
// written by earlier daemons; resolve it alongside the current reply ID.
func overviewRowID(a wslive.Agent) string {
	if a.ReplyID != "" {
		return a.ReplyID
	}
	id, _ := strings.CutPrefix(a.ID, "pi:")
	if id != a.ID {
		return id
	}
	return ""
}

// Retained name check: pi: is the retained live-row ID and parent-ID prefix
// written by earlier daemons; resolve it alongside the current reply ID.
func (p *overviewProjection) addRows(snap *wslive.Snapshot) {
	if snap == nil {
		return
	}
	for _, a := range snap.Agents {
		// Either identity matches, even when a retained row has both fields.
		ids := []string{a.ReplyID}
		if id, ok := strings.CutPrefix(a.ID, "pi:"); ok {
			ids = append(ids, id)
		}
		for _, id := range ids {
			if ValidReplyID(id) {
				if _, exists := p.rows[id]; !exists {
					p.rows[id] = a
				}
			}
		}
	}
}
func (p *overviewProjection) record(id string) (AgentRecordSnapshot, bool) {
	if rec, ok := p.records[id]; ok {
		return rec, true
	}
	if p.host != nil {
		if rec, ok := p.host.AgentRecord(id); ok {
			p.records[id] = rec
			return rec, true
		}
	}
	return AgentRecordSnapshot{}, false
}

func overviewMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
func overviewStamp(s string) int64 { t, _ := time.Parse(time.RFC3339Nano, s); return overviewMillis(t) }
func overviewPhase(phase string) string {
	switch phase {
	case "tool", "thinking", "replying", "permission", "compacting", "holding", "idle":
		return phase
	}
	return ""
}
func overviewTool(a wslive.Activity) string {
	if a.Permission != nil {
		return a.Permission.ToolName
	}
	for i := len(a.Batches) - 1; i >= 0; i-- {
		b := a.Batches[i]
		if b.Running != nil {
			return b.Running.ToolName
		}
		if b.Generating != nil && b.Generating.ToolName != "" {
			return b.Generating.ToolName
		}
	}
	return ""
}

func (p *overviewProjection) item(id string) (overviewAgentItem, bool) {
	rec, hasRec := p.record(id)
	row, hasRow := p.rows[id]
	snap := p.snapshot(id)
	heldWorker := hasRec && HeldAgentWorker(rec.Lead, rec.HolderID, rec.HandedOffAt)
	handedOff := hasRec && !heldWorker && (rec.HandedOffAt != "" || rec.Status == "handed_off")
	closed := hasRec && (rec.ClosedAt != "" || handedOff || rec.Status == "closed")
	failed := (hasRec && rec.Status == "failed") || (hasRow && row.Status == "failed")
	running := (hasRec && rec.Status == "running") || (hasRow && row.Status == "running")
	holding := (hasRec && rec.Holding) || (hasRow && row.Holding)
	ownTurn := (hasRec && rec.Status == "running") || (hasRow && row.TurnStartedAt > 0)
	alive := !closed && !failed && ((hasRec && (rec.Alive || rec.Holding)) || (hasRow && (row.Alive || row.Holding)))
	active := !closed && !failed && (running || alive || row.Compacting)
	item := overviewAgentItem{ReplyID: id, Label: rec.Label, Harness: rec.Backend, Model: rec.Model, Effort: rec.Effort, Tier: rec.Tier,
		StartedAtMs: overviewMillis(rec.CreatedAt), LastActiveAtMs: overviewMillis(rec.LastActiveAt), ActiveMs: rec.ActiveMs,
		UnreadMail: rec.UnreadMail, Href: "/s/" + id}
	activityStartedAt := rec.ActivityStartedAt
	if !hasRec || (rec.ActiveMs == 0 && rec.ActivityStartedAt == 0 && hasRow) {
		item.ActiveMs, activityStartedAt = row.ActiveMs, row.ActivityStartedAt
	}
	if item.Label == "" {
		item.Label = row.Label
	}
	if item.Label == "" {
		item.Label = id
	}
	if item.Harness == "" {
		item.Harness = row.Harness
	}
	if item.Model == "" {
		item.Model = row.Model
	}
	if item.Effort == "" {
		item.Effort = row.Effort
	}
	if item.StartedAtMs == 0 {
		item.StartedAtMs = row.StartedAt
	}
	item.TurnStartedAtMs, item.EndedAtMs = row.TurnStartedAt, row.EndedAt
	activity := row.Activity
	if snap != nil {
		if overviewPhase(activity.Phase) == "" {
			activity = snap.Lead.Activity
		}
		if snap.Lead.TurnStartedAt != 0 {
			item.TurnStartedAtMs = snap.Lead.TurnStartedAt
		}
		if snap.Host != nil {
			item.BgJobs = snap.Host.BackgroundTasks + snap.Host.BgExecCount
		}
	}
	item.BgJobs = max(item.BgJobs, row.BackgroundTasks)
	item.Compactions, item.LastCompactOrigin = row.Compactions, row.CompactOrigin
	item.CompactionWarnings = row.CompactionWarnings
	item.ContextUsed, item.ContextMax = row.ContextTokens, row.ContextWindow
	if snap != nil && snap.Usage != nil && snap.Usage.Context != nil {
		ctx := snap.Usage.Context
		if ctx.Tokens != nil {
			item.ContextUsed = *ctx.Tokens
		}
		if ctx.Window > 0 {
			item.ContextMax = ctx.Window
		}
		if ctx.Percent != nil {
			n := int(math.Round(*ctx.Percent))
			item.ContextPct = &n
		}
	}
	if item.ContextPct == nil && item.ContextMax > 0 {
		n := int(math.Round(float64(item.ContextUsed) * 100 / float64(item.ContextMax)))
		item.ContextPct = &n
	}
	if active {
		item.Status = "idle"
		if running && (ownTurn || !holding) {
			item.Status = "running"
		} else if holding {
			item.Status = "holding"
		}
		item.Phase = overviewPhase(activity.Phase)
		if row.Compacting {
			item.Phase = "compacting"
		}
		if item.Status == "holding" && !row.Compacting {
			item.Phase = "holding"
		}
		if item.Phase == "" {
			if running {
				item.Phase = "thinking"
			} else {
				item.Phase = "idle"
			}
		}
		item.Tool, item.Activity, item.ActivityKind = overviewTool(activity), activity.Caption, item.Phase
		item.EndedAtMs = 0
	} else {
		switch {
		case failed:
			item.Status = "failed"
		case handedOff:
			item.Status = "handed_off"
		case rec.ClosedAt != "" || rec.Status == "closed":
			item.Status = "closed"
		default:
			item.Status = "done"
		}
		if handedOff {
			if at := overviewStamp(rec.HandedOffAt); at != 0 {
				item.EndedAtMs = at
			}
		}
		if at := overviewStamp(rec.ClosedAt); at != 0 {
			item.EndedAtMs = at
		}
	}
	clockStatus := wslive.StatusDone
	if running {
		clockStatus = wslive.StatusRunning
	}
	bgTasks := 0
	if hasRow {
		bgTasks = row.BackgroundTasks
	}
	if active && activityStartedAt > 0 && tickerEligible(clockStatus, hasRow && retiredPiRow(row),
		(hasRec && rec.Alive) || (hasRow && row.Alive), holding, bgTasks, activityStartedAt) {
		item.ActivityStartedAtMs = activityStartedAt
	}
	workDir := rec.Cwd
	if workDir == "" {
		workDir = rec.Root
	}
	if workDir == "" {
		workDir = p.projects[id]
	}
	item.Cwd = workDir
	item.Git = p.git(workDir, snap)
	if p.local && p.d.holders != nil {
		holder := rec.HolderID
		if holder == "" {
			holder = id
		}
		item.RSSBytes = p.d.holderTrace.cachedRSS(holder)
	}
	if p.selectedID != "" && id == p.selectedID {
		item.Usage = p.d.planUsage.agentUsage(id, 0)
	} else {
		item.Usage = p.d.planUsage.cachedAgentUsage(id, 0)
	}
	return item, active
}

func (p *overviewProjection) git(workDir string, snap *wslive.Snapshot) *overviewAgentGit {
	var repo *wslive.Repo
	if snap != nil {
		repo = snap.Repo
	}
	knownCounts := repo != nil && repo.Branch != ""
	if repo == nil && p.d.git != nil && workDir != "" {
		if b := p.d.git.cachedBadge(workDir); b != nil && b.State == gitOK {
			r := b.Repo
			repo = &r
			knownCounts = true
		}
	}
	if repo == nil && workDir == "" {
		return nil
	}
	g := &overviewAgentGit{}
	if workDir != "" {
		g.Repo = filepath.Base(workDir)
		if p.ownerRoot != "" && filepath.Clean(workDir) != filepath.Clean(p.ownerRoot) {
			g.Worktree = filepath.Base(workDir)
		}
	}
	if repo != nil {
		if repo.Folder != "" {
			g.Repo = repo.Folder
		}
		g.Branch = repo.Branch
		if knownCounts {
			dirty, ahead, behind := repo.Modified+repo.Staged+repo.Untracked, repo.Ahead, repo.Behind
			g.Dirty, g.Ahead, g.Behind = &dirty, &ahead, &behind
		}
	}
	return g
}

// Retained name check: pi: is the retained live-row ID and parent-ID prefix
// written by earlier daemons; resolve it alongside the current reply ID.
func (p *overviewProjection) children(parent string) []overviewAgentChild {
	ids := map[string]bool{}
	if snap := p.snapshot(parent); snap != nil {
		for _, a := range snap.Agents {
			if a.ParentID == "" || a.ParentID == parent || a.ParentID == "pi:"+parent {
				ids[overviewRowID(a)] = true
			}
		}
	}
	for id, a := range p.rows {
		if a.ParentID == parent || a.ParentID == "pi:"+parent {
			ids[id] = true
		}
	}
	for id, rec := range p.records {
		if rec.Parent != nil && rec.Parent.ReplyID == parent {
			ids[id] = true
		}
	}
	var out []overviewAgentChild
	for id := range ids {
		if id == parent || !ValidReplyID(id) {
			continue
		}
		item, active := p.item(id)
		if !active {
			continue
		}
		out = append(out, overviewAgentChild{ReplyID: id, Label: item.Label, Status: item.Status, Phase: item.Phase, Tool: item.Tool, StartedAtMs: item.StartedAtMs, Usage: item.Usage, Href: item.Href})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Status == "running") != (b.Status == "running") {
			return a.Status == "running"
		}
		return a.ReplyID < b.ReplyID
	})
	return out
}
func overviewActiveLess(a, b overviewAgentItem) bool {
	rank := func(a overviewAgentItem) int {
		if a.Status == "running" {
			return 0
		}
		if a.Status == "holding" {
			return 1
		}
		return 2
	}
	if rank(a) != rank(b) {
		return rank(a) < rank(b)
	}
	if a.LastActiveAtMs != b.LastActiveAtMs {
		return a.LastActiveAtMs > b.LastActiveAtMs
	}
	if a.StartedAtMs != b.StartedAtMs {
		return a.StartedAtMs > b.StartedAtMs
	}
	return a.ReplyID < b.ReplyID
}
