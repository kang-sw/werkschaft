package wsdashboard

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsinsights"
)

// InsightsTickets contains current status-directory entry counts. Done is the
// current archive size; RecentDone counts unique paths first added to .done
// during the selected review-track window, not the archive size.
type InsightsTickets struct {
	Idea       int64 `json:"idea"`
	Todo       int64 `json:"todo"`
	Ready      int64 `json:"ready"`
	Done       int64 `json:"done"`
	Dropped    int64 `json:"dropped"`
	RecentDone int64 `json:"recent_done"`
}

// InsightsGit is review-track throughput, never the currently checked out
// feature branch. ResetBackouts counts reflog reset operations on that branch
// whose old tip is not an ancestor of the new tip. Daily is a UTC date series.
type InsightsGit struct {
	Commits       int64            `json:"commits"`
	Reverts       int64            `json:"reverts"`
	Hotfixes      int64            `json:"hotfixes"`
	ResetBackouts *int64           `json:"reset_backouts"`
	Daily         []InsightsGitDay `json:"daily"`
}

// InsightsGitDay is a UTC date plus the commit count for git throughput charts.
type InsightsGitDay struct {
	Day     string `json:"day"`
	Commits int64  `json:"commits"`
}

// InsightsProject is a workspace's cached project cards, or their machine-wide
// sum. AsOfMs is the last successful refresh (the oldest contributor for sums).
// Stale is true before refresh or after missing/unreadable roots; last values
// remain visible. Track identifies the resolved review branch (empty on sums).
// Tickets/Git are null for plain, bare, submodule or unavailable repositories;
// Ledger is null without a durable ledger at that branch. Span bounds the git
// window actually queried. Sources counts valid project contributors so the
// UI can disclose partial machine-wide coverage. RoleScope="all": project
// files/git/ledger cannot be attributed to lead/worker roles.
type InsightsProject struct {
	AsOfMs    *int64                 `json:"as_of_ms"`
	Stale     bool                   `json:"stale"`
	Track     string                 `json:"track"`
	RoleScope string                 `json:"role_scope"`
	Sources   int                    `json:"sources"`
	Tickets   *InsightsTickets       `json:"tickets"`
	Git       *InsightsGit           `json:"git"`
	Ledger    *InsightsVerdictCounts `json:"ledger"`
	Span      InsightsSpan           `json:"span"`
}

type insightsProjectEvent struct {
	at             int64
	revert, hotfix bool
	done           []string
}
type insightsLedgerEvent struct {
	at      int64
	verdict string
}
type insightsProjectState struct {
	asOf         int64
	stale        bool
	track        string
	tickets      *InsightsTickets
	events       []insightsProjectEvent
	resets       []int64
	reflog       bool
	ledger       []insightsLedgerEvent
	hasLedger    bool
	since, until int64
}
type insightsKeywordHit struct {
	at              int64
	count           int64
	workspace, role string
}
type insightsKeyword struct {
	word   string
	hits   []insightsKeywordHit
	capped bool
}

type insightsProjects struct {
	location          *time.Location
	timezone          string
	mu                sync.RWMutex
	aliases           map[string]string
	states            map[string]insightsProjectState
	keywords          []insightsKeyword
	keywordsAvailable bool
	daily             InsightsDailyUsageSource
	requested         time.Time
	running           bool
	wake              chan struct{}
	done              chan struct{}
}

func newInsightsProjects() *insightsProjects {
	return &insightsProjects{location: time.Local, timezone: time.Local.String(), aliases: map[string]string{}, states: map[string]insightsProjectState{}, wake: make(chan struct{}, 1), done: make(chan struct{})}
}

// resolve runs only during ingest/startup/refresh. cached never falls back to
// railRepoRoot because its cold path stats/reads .git.
func (p *insightsProjects) resolve(root string) string {
	if root == "" {
		return ""
	}
	root = filepath.Clean(root)
	p.mu.RLock()
	key, ok := p.aliases[root]
	p.mu.RUnlock()
	if ok {
		return key
	}
	insightsFileOperation("workspace-resolve")
	key = railRepoRoot(Registration{Project: root})
	if key == "" {
		key = root
	}
	p.mu.Lock()
	p.aliases[root] = key
	p.aliases[key] = key
	p.mu.Unlock()
	return key
}
func (p *insightsProjects) cached(root string) string {
	if root == "" {
		return ""
	}
	root = filepath.Clean(root)
	p.mu.RLock()
	key, ok := p.aliases[root]
	p.mu.RUnlock()
	if ok {
		return key
	}
	return root
}
func (p *insightsProjects) snapshot() map[string]insightsProjectState {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make(map[string]insightsProjectState, len(p.states))
	// Published states and their slices are immutable after installation.
	for k, v := range p.states {
		out[k] = v
	}
	return out
}

func insightsProjectView(s insightsProjectState, since, until int64) InsightsProject {
	out := InsightsProject{Stale: s.stale || s.asOf == 0, Track: s.track, RoleScope: "all"}
	if s.asOf > 0 {
		out.AsOfMs = insightsPtr(s.asOf)
	}
	if s.track == "" {
		return out
	}
	out.Sources = 1
	if s.tickets != nil {
		tickets := *s.tickets
		out.Tickets = &tickets
	}
	out.Git = &InsightsGit{Daily: []InsightsGitDay{}}
	if s.reflog {
		n := int64(0)
		for _, at := range s.resets {
			if at >= since && at < until {
				n++
			}
		}
		out.Git.ResetBackouts = &n
	}
	days := map[string]int64{}
	done := map[string]bool{}
	for _, ev := range s.events {
		if ev.at < since || ev.at >= until {
			continue
		}
		out.Git.Commits++
		if ev.revert {
			out.Git.Reverts++
		}
		if ev.hotfix {
			out.Git.Hotfixes++
		}
		days[time.UnixMilli(ev.at).UTC().Format("2006-01-02")]++
		for _, path := range ev.done {
			done[path] = true
		}
	}
	if out.Tickets != nil {
		out.Tickets.RecentDone = int64(len(done))
	}
	for day, n := range days {
		out.Git.Daily = append(out.Git.Daily, InsightsGitDay{day, n})
	}
	sort.Slice(out.Git.Daily, func(i, j int) bool { return out.Git.Daily[i].Day < out.Git.Daily[j].Day })
	if s.hasLedger {
		out.Ledger = &InsightsVerdictCounts{}
		for _, ev := range s.ledger {
			if ev.at < since || ev.at >= until {
				continue
			}
			switch ev.verdict {
			case "pass":
				out.Ledger.Pass++
			case "concern":
				out.Ledger.NeedsFix++
			case "block":
				out.Ledger.Block++
			}
		}
	}
	out.Span = insightsSpan(max(s.since, since), min(s.until, until), since)
	return out
}

func insightsSumProjects(rows []InsightsProject) InsightsProject {
	out := InsightsProject{RoleScope: "all"}
	dayCounts := map[string]int64{}
	for _, v := range rows {
		out.Stale = out.Stale || v.Stale
		if v.AsOfMs != nil && (out.AsOfMs == nil || *v.AsOfMs < *out.AsOfMs) {
			out.AsOfMs = insightsPtr(*v.AsOfMs)
		}
		out.Sources += v.Sources
		if v.Tickets != nil {
			if out.Tickets == nil {
				out.Tickets = &InsightsTickets{}
			}
			a, b := out.Tickets, v.Tickets
			a.Idea += b.Idea
			a.Todo += b.Todo
			a.Ready += b.Ready
			a.Done += b.Done
			a.Dropped += b.Dropped
			a.RecentDone += b.RecentDone
		}
		if v.Git != nil {
			if out.Git == nil {
				out.Git = &InsightsGit{Daily: []InsightsGitDay{}}
			}
			out.Git.Commits += v.Git.Commits
			out.Git.Reverts += v.Git.Reverts
			out.Git.Hotfixes += v.Git.Hotfixes
			if v.Git.ResetBackouts != nil {
				if out.Git.ResetBackouts == nil {
					out.Git.ResetBackouts = insightsPtr(int64(0))
				}
				*out.Git.ResetBackouts += *v.Git.ResetBackouts
			}
			for _, day := range v.Git.Daily {
				dayCounts[day.Day] += day.Commits
			}
		}
		if v.Ledger != nil {
			if out.Ledger == nil {
				out.Ledger = &InsightsVerdictCounts{}
			}
			out.Ledger.Pass += v.Ledger.Pass
			out.Ledger.NeedsFix += v.Ledger.NeedsFix
			out.Ledger.Block += v.Ledger.Block
		}
		if v.Span.SinceMs != nil && (out.Span.SinceMs == nil || *v.Span.SinceMs < *out.Span.SinceMs) {
			out.Span.SinceMs = insightsPtr(*v.Span.SinceMs)
		}
		if v.Span.UntilMs != nil && (out.Span.UntilMs == nil || *v.Span.UntilMs > *out.Span.UntilMs) {
			out.Span.UntilMs = insightsPtr(*v.Span.UntilMs)
		}
		out.Span.Partial = out.Span.Partial || v.Span.Partial
	}
	if out.Git != nil {
		for day, n := range dayCounts {
			out.Git.Daily = append(out.Git.Daily, InsightsGitDay{day, n})
		}
		sort.Slice(out.Git.Daily, func(i, j int) bool { return out.Git.Daily[i].Day < out.Git.Daily[j].Day })
	}
	return out
}

// requestInsightsRefresh never resolves roots or waits. Requests while open
// refresh at most once per five minutes; there is no hidden-page timer.
func (d *Daemon) requestInsightsRefresh(now time.Time) bool {
	if d.insights == nil {
		return false
	}
	p := d.insights.projects
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running {
		return true
	}
	if !p.requested.IsZero() && now.Sub(p.requested) < 5*time.Minute {
		return false
	}
	p.requested = now
	p.running = true
	select {
	case p.wake <- struct{}{}:
	default:
	}
	return true
}

func (d *Daemon) insightsProjectsLoop(h *insightsHost) {
	defer close(h.projects.done)
	for {
		select {
		case <-h.stop:
			return
		case <-h.projects.wake:
			ctx, cancel := context.WithCancel(context.Background())
			joined := make(chan struct{})
			go func() {
				select {
				case <-h.stop:
					cancel()
				case <-joined:
				}
			}()
			d.refreshInsightsProjects(ctx, time.Now())
			close(joined)
			cancel()
			h.projects.mu.Lock()
			h.projects.running = false
			h.projects.mu.Unlock()
		}
	}
}

func (d *Daemon) refreshInsightsProjects(ctx context.Context, now time.Time) {
	p := d.insights.projects
	known := map[string]bool{}
	for _, b := range d.insights.aggregate.Buckets(wsinsights.Filter{}) {
		if b.Workspace != "" {
			known[p.resolve(b.Workspace)] = true
		}
	}
	if d.index != nil {
		for _, s := range d.index.Sessions() {
			if s.Project != "" {
				known[p.resolve(s.Project)] = true
			}
		}
	}
	p.mu.RLock()
	source := p.daily
	p.mu.RUnlock()
	if source != nil {
		snapshot := source.InsightsDailyUsage()
		for _, row := range snapshot.Rows {
			root := row.ProjectRoot
			if root == "" {
				continue
			}
			if mapped := snapshot.ProjectWorkspaces[root]; mapped != "" {
				root = mapped
			}
			known[p.resolve(root)] = true
		}
	}
	tasks := make(chan string)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for root := range tasks {
				if ctx.Err() != nil {
					return
				}
				state, err := d.readInsightsProject(ctx, root, now)
				p.mu.Lock()
				if err != nil {
					state = p.states[root]
					state.stale = true
				}
				p.states[root] = state
				p.mu.Unlock()
			}
		}()
	}
	for root := range known {
		select {
		case tasks <- root:
		case <-ctx.Done():
		}
	}
	close(tasks)
	wg.Wait()
	if ctx.Err() == nil {
		d.refreshInsightsFriction(ctx, now)
	}
}

func (d *Daemon) readInsightsProject(ctx context.Context, root string, now time.Time) (insightsProjectState, error) {
	s := insightsProjectState{asOf: now.UnixMilli(), since: wsinsights.PruneBefore(now, d.sessionRetention()), until: now.UnixMilli()}
	insightsFileOperation("project-stat")
	info, err := os.Stat(root)
	if err != nil {
		return s, err
	}
	if !info.IsDir() {
		return s, os.ErrInvalid
	}
	// Bare and submodule roots are plain folders under the rail's rule.
	if railRepoRoot(Registration{Project: root}) == "" {
		return s, nil
	}
	// A readable directory is required, even when every ticket folder is absent.
	insightsFileOperation("project-readdir")
	if _, err = os.ReadDir(root); err != nil {
		return s, err
	}
	tickets := &InsightsTickets{}
	hasTicketSource := false
	for _, item := range []struct {
		dir string
		n   *int64
	}{{"idea", &tickets.Idea}, {"todo", &tickets.Todo}, {"ready", &tickets.Ready}, {".done", &tickets.Done}, {".dropped", &tickets.Dropped}} {
		insightsFileOperation("tickets-readdir")
		entries, e := os.ReadDir(filepath.Join(root, filepath.FromSlash(wsdoc.TicketsDir), item.dir))
		if e != nil && !os.IsNotExist(e) {
			return s, e
		}
		if e == nil {
			hasTicketSource = true
		}
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
				*item.n++
			}
		}
	}
	if hasTicketSource {
		s.tickets = tickets
	}
	return readInsightsGit(ctx, root, s)
}

// Fixed search vocabulary is data, not UI prose. Refresh searches all supported
// locales so changing the browser locale never incurs interactive FTS I/O.
var insightsFrictionWords = map[string][]string{
	"en": {"failure", "regression"}, "ko": {"실패", "회귀"}, "ja": {"失敗", "回帰"},
	"zh-Hans": {"失败", "回归"}, "zh-Hant": {"失敗", "回歸"}, "de": {"Fehler", "Regression"},
	"es": {"fallo", "regresión"}, "fr": {"échec", "régression"}, "pt-BR": {"falha", "regressão"},
	"ru": {"ошибка", "регрессия"}, "it": {"errore", "regressione"},
}

func (d *Daemon) refreshInsightsFriction(ctx context.Context, now time.Time) {
	p := d.insights.projects
	if d.convIdx == nil {
		p.mu.Lock()
		p.keywordsAvailable = false
		p.mu.Unlock()
		return
	}
	unique := map[string]bool{}
	for _, words := range insightsFrictionWords {
		for _, word := range words {
			unique[word] = true
		}
	}
	words := make([]string, 0, len(unique))
	for word := range unique {
		words = append(words, word)
	}
	sort.Strings(words)
	keywords := make([]insightsKeyword, 0, len(words))
	for _, word := range words {
		insightsFileOperation("friction-fts")
		hits, err := d.convIdx.UserKeywordCounts(ctx, word, wsinsights.PruneBefore(now, d.sessionRetention()), now.UnixMilli())
		if err != nil {
			p.mu.Lock()
			p.keywordsAvailable = false
			p.mu.Unlock()
			return
		}
		entry := insightsKeyword{word: word}
		for _, hit := range hits {
			role := "lead"
			if d.index != nil {
				if session, ok := d.index.PeekSession(hit.SessionID); ok && session.Agent {
					role = "worker"
				}
			}
			if rec, ok := d.agentRecord(hit.SessionID); ok {
				if rec.Lead {
					role = "lead"
				} else if rec.Parent != nil {
					role = "worker"
				}
			}
			entry.hits = append(entry.hits, insightsKeywordHit{at: hit.HourStart, count: hit.Count, workspace: p.resolve(hit.Workspace), role: role})
		}
		keywords = append(keywords, entry)
	}
	p.mu.Lock()
	p.keywords = keywords
	p.keywordsAvailable = true
	p.mu.Unlock()
}
func (p *insightsProjects) frictionView(since, until int64, role, workspace string) []InsightsFriction {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := []InsightsFriction{}
	if !p.keywordsAvailable {
		return []InsightsFriction{{Kind: "keyword"}}
	}
	for _, entry := range p.keywords {
		n := int64(0)
		for _, hit := range entry.hits {
			if hit.at >= since && hit.at < until && (role == "all" || role == hit.role) && (workspace == "" || workspace == hit.workspace) {
				n += hit.count
			}
		}
		out = append(out, InsightsFriction{Kind: "keyword", Keyword: entry.word, Count: &n, Capped: entry.capped})
	}
	return out
}
