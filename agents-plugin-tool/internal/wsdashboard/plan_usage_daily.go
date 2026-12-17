package wsdashboard

import (
	"context"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Daily usage is type 4 queried history: SQLite is recovery storage; the
// dashboard serves copies of these startup-hydrated maps without I/O.
type planUsageStoreOptions struct {
	retention func() time.Duration
	workspace func(string) string
	now       func() time.Time
}

func normalizeUsageProjectRoot(root string) string {
	if root == "" {
		return ""
	}
	root = filepath.Clean(root)
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
	}
	return root
}

func (s *planUsageStore) dailyRetentionCutoffMs(now time.Time) int64 {
	retention := RegistryRetention
	if s.effectiveRetention != nil {
		if r := s.effectiveRetention(); r > 0 {
			retention = r
		}
	}
	if retention < 180*24*time.Hour {
		retention = 180 * 24 * time.Hour
	}
	return wsmeta.FloorUTCDayStart(now.Add(-retention).UnixMilli())
}

func ceilUsageDay(ms int64) int64 {
	day := wsmeta.FloorUTCDayStart(ms)
	if day < ms {
		day += wsmeta.UsageDayMs
	}
	return day
}

func harnessDailyFromBucket(b wsmeta.HarnessTokenUsageBucket, root string) wsmeta.HarnessTokenUsageDaily {
	return wsmeta.HarnessTokenUsageDaily{
		Attribution: b.Attribution,
		DayStart:    wsmeta.FloorUTCDayStart(b.BucketStart), Harness: b.Harness, AccountKey: b.AccountKey, Model: b.Model, ProjectRoot: root,
		InputTokens: b.InputTokens, OutputTokens: b.OutputTokens, CacheReadTokens: b.CacheReadTokens, CacheWriteTokens: b.CacheWriteTokens, Turns: b.Turns, UpdatedAt: b.UpdatedAt,
	}
}

func werkDailyFromBucket(b wsmeta.WerkModelUsageBucket, root string) wsmeta.WerkModelUsageDaily {
	return wsmeta.WerkModelUsageDaily{
		DayStart: wsmeta.FloorUTCDayStart(b.BucketStart), Provider: b.Provider, AccountKey: b.AccountKey, Model: b.Model, ProjectRoot: root,
		Requests: b.Requests, InputTokens: b.InputTokens, OutputTokens: b.OutputTokens, CachedTokens: b.CachedTokens, CacheWriteTokens: b.CacheWriteTokens, ReasoningTokens: b.ReasoningTokens, CostUSD: b.CostUSD, UpdatedAt: b.UpdatedAt,
	}
}

func foldHarnessDaily(dst *wsmeta.HarnessTokenUsageDaily, add wsmeta.HarnessTokenUsageDaily) {
	if dst.Harness == "" {
		*dst = add
		return
	}
	dst.InputTokens += add.InputTokens
	dst.OutputTokens += add.OutputTokens
	dst.CacheReadTokens += add.CacheReadTokens
	dst.CacheWriteTokens += add.CacheWriteTokens
	dst.Turns += add.Turns
	dst.Attribution.Add(add.Attribution)
	if add.UpdatedAt > dst.UpdatedAt {
		dst.UpdatedAt = add.UpdatedAt
	}
}

func addHarnessDaily(rows map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily, add wsmeta.HarnessTokenUsageDaily) {
	cur := rows[add.Key()]
	foldHarnessDaily(&cur, add)
	rows[add.Key()] = cur
}

func foldWerkDaily(dst *wsmeta.WerkModelUsageDaily, add wsmeta.WerkModelUsageDaily) {
	if dst.Provider == "" {
		*dst = add
		return
	}
	dst.Requests += add.Requests
	dst.InputTokens += add.InputTokens
	dst.OutputTokens += add.OutputTokens
	dst.CachedTokens += add.CachedTokens
	dst.CacheWriteTokens += add.CacheWriteTokens
	dst.ReasoningTokens += add.ReasoningTokens
	dst.CostUSD += add.CostUSD
	if add.UpdatedAt > dst.UpdatedAt {
		dst.UpdatedAt = add.UpdatedAt
	}
}

func addWerkDaily(rows map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily, add wsmeta.WerkModelUsageDaily) {
	cur := rows[add.Key()]
	foldWerkDaily(&cur, add)
	rows[add.Key()] = cur
}

func (s *planUsageStore) loadUsageDailyFromMetaLocked(snap *wsmeta.Snapshot) {
	s.harnessDaily = map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily{}
	s.werkDaily = map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily{}
	s.usageWorkspaces = map[string]wsmeta.UsageProjectWorkspace{}
	if snap == nil {
		return
	}
	for k, v := range snap.HarnessTokenUsageDaily {
		s.harnessDaily[k] = v
	}
	for k, v := range snap.WerkModelUsageDaily {
		s.werkDaily[k] = v
	}
	for k, v := range snap.UsageProjectWorkspaces {
		s.usageWorkspaces[k] = v
	}
}

// reconcileUsageDaily uses only the startup snapshot. Partial boundary days
// cannot prove a shortfall because the source prune has already removed hours.
func (s *planUsageStore) reconcileUsageDaily(snap *wsmeta.Snapshot) error {
	if snap == nil || s.meta == nil {
		return nil
	}
	now := s.nowTime().UnixMilli()
	hcut := ceilUsageDay(harnessTokenRetentionCutoffMs(now))
	wcut := ceilUsageDay(werkRetentionCutoffMs(now))
	hs := map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily{}
	ws := map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily{}
	hd := map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily{}
	wd := map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily{}
	for _, b := range snap.HarnessTokenUsageBuckets {
		d := harnessDailyFromBucket(b, "")
		if d.DayStart >= hcut {
			addHarnessDaily(hs, d)
		}
	}
	for _, b := range snap.WerkModelUsageBuckets {
		d := werkDailyFromBucket(b, "")
		if d.DayStart >= wcut {
			addWerkDaily(ws, d)
		}
	}
	for _, d := range s.harnessDaily {
		d.ProjectRoot = ""
		addHarnessDaily(hd, d)
	}
	for _, d := range s.werkDaily {
		d.ProjectRoot = ""
		addWerkDaily(wd, d)
	}
	var harness []wsmeta.HarnessTokenUsageDaily
	var werk []wsmeta.WerkModelUsageDaily
	shortfall := func(source, daily int64) int64 {
		if source > daily {
			return source - daily
		}
		return 0
	}
	for k, source := range hs {
		d := hd[k]
		source.InputTokens = shortfall(source.InputTokens, d.InputTokens)
		source.OutputTokens = shortfall(source.OutputTokens, d.OutputTokens)
		source.CacheReadTokens = shortfall(source.CacheReadTokens, d.CacheReadTokens)
		source.CacheWriteTokens = shortfall(source.CacheWriteTokens, d.CacheWriteTokens)
		source.Turns = shortfall(source.Turns, d.Turns)
		source.Attribution = subCostAttribution(source.Attribution, d.Attribution)
		if source.InputTokens > 0 || source.OutputTokens > 0 || source.CacheReadTokens > 0 || source.CacheWriteTokens > 0 || source.Turns > 0 || !costAttributionEmpty(source.Attribution) {
			harness = append(harness, source)
		}
	}
	for k, source := range ws {
		d := wd[k]
		source.Requests = shortfall(source.Requests, d.Requests)
		source.InputTokens = shortfall(source.InputTokens, d.InputTokens)
		source.OutputTokens = shortfall(source.OutputTokens, d.OutputTokens)
		source.CachedTokens = shortfall(source.CachedTokens, d.CachedTokens)
		source.CacheWriteTokens = shortfall(source.CacheWriteTokens, d.CacheWriteTokens)
		source.ReasoningTokens = shortfall(source.ReasoningTokens, d.ReasoningTokens)
		if source.CostUSD-d.CostUSD > 1e-9 {
			source.CostUSD -= d.CostUSD
		} else {
			source.CostUSD = 0
		}
		if source.Requests > 0 || source.InputTokens > 0 || source.OutputTokens > 0 || source.CachedTokens > 0 || source.CacheWriteTokens > 0 || source.ReasoningTokens > 0 || source.CostUSD > 0 {
			werk = append(werk, source)
		}
	}
	if len(harness) == 0 && len(werk) == 0 {
		return nil
	}
	if err := s.meta.ReconcileUsageDaily(context.Background(), harness, werk); err != nil {
		return err
	}
	for _, d := range harness {
		addHarnessDaily(s.harnessDaily, d)
	}
	for _, d := range werk {
		addWerkDaily(s.werkDaily, d)
	}
	return nil
}

// usageWorkspaceBatchLocked retries unresolved roots on every contributing flush.
// Resolved rows are immutable, matching the SQLite upsert rule.
func (s *planUsageStore) usageWorkspaceBatchLocked(roots map[string]bool, at int64) []wsmeta.UsageProjectWorkspace {
	var rows []wsmeta.UsageProjectWorkspace
	for root := range roots {
		if root == "" || s.usageWorkspaces[root].Workspace != "" {
			continue
		}
		workspace := ""
		if s.resolveUsageWorkspace != nil {
			workspace = normalizeUsageProjectRoot(s.resolveUsageWorkspace(root))
		}
		rows = append(rows, wsmeta.UsageProjectWorkspace{ProjectRoot: root, Workspace: workspace, UpdatedAt: at})
	}
	return rows
}

func (s *planUsageStore) applyUsageWorkspacesLocked(rows []wsmeta.UsageProjectWorkspace) {
	if s.usageWorkspaces == nil {
		s.usageWorkspaces = map[string]wsmeta.UsageProjectWorkspace{}
	}
	for _, row := range rows {
		cur, ok := s.usageWorkspaces[row.ProjectRoot]
		if !ok {
			s.usageWorkspaces[row.ProjectRoot] = row
		} else if cur.Workspace == "" && row.Workspace != "" {
			if cur.UpdatedAt > row.UpdatedAt {
				row.UpdatedAt = cur.UpdatedAt
			}
			s.usageWorkspaces[row.ProjectRoot] = row
		}
	}
}

func (s *planUsageStore) pruneUsageWorkspacesLocked() {
	referenced := map[string]bool{}
	for k := range s.harnessDaily {
		referenced[k.ProjectRoot] = true
	}
	for k := range s.werkDaily {
		referenced[k.ProjectRoot] = true
	}
	for root := range s.usageWorkspaces {
		if !referenced[root] {
			delete(s.usageWorkspaces, root)
		}
	}
}

// HarnessTokenUsageDaily returns copies of daily rows at or after sinceMs.
func (s *planUsageStore) HarnessTokenUsageDaily(sinceMs int64) []wsmeta.HarnessTokenUsageDaily {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]wsmeta.HarnessTokenUsageDaily, 0, len(s.harnessDaily))
	for _, row := range s.harnessDaily {
		if row.DayStart >= sinceMs {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.DayStart != b.DayStart {
			return a.DayStart < b.DayStart
		}
		if a.Harness != b.Harness {
			return a.Harness < b.Harness
		}
		if a.AccountKey != b.AccountKey {
			return a.AccountKey < b.AccountKey
		}
		if a.Model != b.Model {
			return a.Model < b.Model
		}
		return a.ProjectRoot < b.ProjectRoot
	})
	return rows
}

// WerkModelUsageDaily returns copies of daily rows at or after sinceMs.
func (s *planUsageStore) WerkModelUsageDaily(sinceMs int64) []wsmeta.WerkModelUsageDaily {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]wsmeta.WerkModelUsageDaily, 0, len(s.werkDaily))
	for _, row := range s.werkDaily {
		if row.DayStart >= sinceMs {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.DayStart != b.DayStart {
			return a.DayStart < b.DayStart
		}
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		if a.AccountKey != b.AccountKey {
			return a.AccountKey < b.AccountKey
		}
		if a.Model != b.Model {
			return a.Model < b.Model
		}
		return a.ProjectRoot < b.ProjectRoot
	})
	return rows
}

// UsageProjectWorkspaces returns retained mappings, including unresolved rows.
func (s *planUsageStore) UsageProjectWorkspaces() []wsmeta.UsageProjectWorkspace {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]wsmeta.UsageProjectWorkspace, 0, len(s.usageWorkspaces))
	for _, row := range s.usageWorkspaces {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ProjectRoot < rows[j].ProjectRoot })
	return rows
}

// usageProjectWorkspace inspects only registration and rail memory. In
// particular it never calls railFallbackRoot, whose cold path reads .git.
func (d *Daemon) usageProjectWorkspace(projectRoot string) string {
	projectRoot = normalizeUsageProjectRoot(projectRoot)
	if projectRoot == "" {
		return ""
	}
	paths := []string{projectRoot}
	if d.index != nil {
		d.index.mu.Lock()
		for _, entry := range d.index.sessions {
			reg := entry.session.Registration
			if normalizeUsageProjectRoot(reg.Project) != projectRoot {
				continue
			}
			common := filepath.Clean(reg.GitCommonDir)
			if reg.GitCommonDir != "" && filepath.Base(common) == ".git" {
				d.index.mu.Unlock()
				return normalizeUsageProjectRoot(filepath.Dir(common))
			}
			paths = append(paths, reg.Project)
		}
		d.index.mu.Unlock()
	}
	// Original registration spellings may differ from the normalized key.
	for _, path := range paths {
		if cached, ok := railFallbacks.Load(path); ok {
			if root, _ := cached.(string); root != "" {
				return normalizeUsageProjectRoot(root)
			}
		}
	}
	repos := map[string]railRepo{}
	if d.rail != nil {
		d.rail.mu.Lock()
		for root, repo := range d.rail.repos {
			repos[root] = repo
		}
		d.rail.mu.Unlock()
	}
	root, _, _ := peerRepositoryWorkspace(Registration{Project: projectRoot}, repos)
	return normalizeUsageProjectRoot(root)
}
