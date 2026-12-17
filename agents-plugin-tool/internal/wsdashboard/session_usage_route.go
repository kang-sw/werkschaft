package wsdashboard

import (
	"context"
	"net/http"
	"sort"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
)

type sessionUsageRolling struct {
	StartMs        int64                    `json:"startMs"`
	EndMs          int64                    `json:"endMs"`
	Totals         tokenMatrixTotals        `json:"totals"`
	Models         []tokenMatrixModelTotals `json:"models"`
	ActiveSessions int                      `json:"activeSessions"`
}
type sessionUsageHarness struct {
	Harness   string                         `json:"harness"`
	TotalsAll tokenMatrixTotals              `json:"totalsAll"`
	ModelsAll []tokenMatrixModelTotals       `json:"modelsAll"`
	Rolling   map[string]sessionUsageRolling `json:"rolling"`
}
type sessionUsageMatrix struct {
	SchemaVersion         int                            `json:"schemaVersion"`
	Scope                 string                         `json:"scope"`
	Pricing               wspricing.Metadata             `json:"pricing"`
	ActiveSessionsAll     int                            `json:"activeSessionsAll"`
	ActiveSessionsRolling map[string]int                 `json:"activeSessionsRolling"`
	HourlyStart           int64                          `json:"hourlyStart"`
	HourlyCount           int                            `json:"hourlyCount,omitempty"`
	Hourly                []tokenMatrixHourlyRow         `json:"hourly"`
	Harnesses             map[string]sessionUsageHarness `json:"harnesses"`
}
type sessionUsageSelf struct {
	Cumulative tokenMatrixTotals `json:"cumulative"`
	Rolling5h  tokenMatrixTotals `json:"rolling5h"`
}
type sessionUsagePayload struct {
	SchemaVersion   int                `json:"schemaVersion"`
	Scope           string             `json:"scope"`
	RootReplyID     string             `json:"rootReplyId"`
	DescendantCount int                `json:"descendantCount"`
	Self            sessionUsageSelf   `json:"self"`
	TreeMatrix      sessionUsageMatrix `json:"treeMatrix"`
}

var sessionUsageWindows = [...]struct {
	key   string
	hours int64
}{
	{"5h", 5}, {"24h", 24}, {"7d", 7 * 24},
}

// The normal dashboard HTTP middleware applies the same host/auth policy as
// sibling session JSON routes. This click-driven handler may load cold history.
func (d *Daemon) handleSessionUsage(w http.ResponseWriter, r *http.Request, id string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	respond := func(status int, v any) {
		if r.Method == http.MethodHead {
			w.WriteHeader(status)
			return
		}
		writeJSON(w, status, v)
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		respond(http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if !ValidReplyID(id) {
		respond(http.StatusNotFound, map[string]string{"error": "unknown session"})
		return
	}
	regs, err := ReadRegistrations(d.dir)
	if err != nil {
		respond(http.StatusInternalServerError, map[string]string{"error": "session registry unavailable"})
		return
	}
	s := d.planUsage
	if s == nil {
		s = &planUsageStore{}
	}
	rows, walked, known, err := s.sessionUsageRows(r.Context(), id, regs)
	if err != nil {
		respond(http.StatusInternalServerError, map[string]string{"error": "session telemetry unavailable"})
		return
	}
	if !known {
		respond(http.StatusNotFound, map[string]string{"error": "unknown session"})
		return
	}
	respond(http.StatusOK, buildSessionUsagePayload(id, rows, len(walked)-1, s.nowTime().UnixMilli(), s.pricingCatalog()))
}

func walkSessionUsage(id string, regs []Registration, rows []wsmeta.SessionTokenUsageTurn) map[string]bool {
	children := map[string][]string{}
	for _, reg := range regs {
		children[reg.ParentReplyID] = append(children[reg.ParentReplyID], reg.ReplyID)
	}
	for _, t := range rows {
		children[t.ParentID] = append(children[t.ParentID], t.ReplyID)
	}
	walked := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, child := range children[parent] {
			if child != "" && !walked[child] {
				walked[child] = true
				queue = append(queue, child)
			}
		}
	}
	return walked
}

// sessionUsageRows holds the flush barrier across ledger reads and the pending
// snapshot. A row is therefore on exactly one side of the union, even on retry.
func (s *planUsageStore) sessionUsageRows(ctx context.Context, id string, regs []Registration) ([]wsmeta.SessionTokenUsageTurn, map[string]bool, bool, error) {
	s.usageFlushMu.Lock()
	defer s.usageFlushMu.Unlock()
	known := false
	for _, reg := range regs {
		if reg.ReplyID == id || reg.ParentReplyID == id {
			known = true
		}
	}
	s.mu.Lock()
	if _, ok := s.sessionUsage.entries[id]; ok {
		known = true
	}
	pending := make([]wsmeta.SessionTokenUsageTurn, 0, len(s.sessionPending))
	for _, t := range s.sessionPending {
		pending = append(pending, t)
	}
	if s.meta == nil {
		pending = s.memorySessionUsageRowsLocked()
	}
	s.mu.Unlock()

	// Walk both sources at every level. A ledger-only parent can have neither
	// its own row nor a registration, and its root can be outside this subtree.
	children := map[string][]string{}
	for _, reg := range regs {
		children[reg.ParentReplyID] = append(children[reg.ParentReplyID], reg.ReplyID)
	}
	for _, t := range pending {
		children[t.ParentID] = append(children[t.ParentID], t.ReplyID)
	}
	walked := map[string]bool{id: true}
	frontier := []string{id}
	for len(frontier) > 0 {
		var candidates []string
		if s.meta != nil {
			persisted, err := s.meta.LoadSessionTokenUsageChildren(ctx, frontier)
			if err != nil {
				return nil, nil, false, err
			}
			if len(persisted) > 0 {
				known = true
			}
			candidates = append(candidates, persisted...)
		}
		for _, parent := range frontier {
			candidates = append(candidates, children[parent]...)
		}
		frontier = nil
		for _, child := range candidates {
			if child != "" && !walked[child] {
				walked[child] = true
				frontier = append(frontier, child)
			}
		}
	}

	var rows []wsmeta.SessionTokenUsageTurn
	if s.meta != nil {
		// Chunk identities to stay below SQLite's bound-parameter limit.
		var ids []string
		for reply := range walked {
			ids = append(ids, reply)
		}
		for start := 0; start < len(ids); start += 256 {
			batch, err := s.meta.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: ids[start:min(start+256, len(ids))]})
			if err != nil {
				return nil, nil, false, err
			}
			rows = append(rows, batch...)
		}
	}

	seen := map[string]bool{}
	combined := make([]wsmeta.SessionTokenUsageTurn, 0, len(rows)+len(pending))
	for _, group := range [][]wsmeta.SessionTokenUsageTurn{rows, pending} {
		for _, t := range group {
			if !seen[t.EventID] {
				seen[t.EventID] = true
				combined = append(combined, t)
			}
		}
	}
	walked = walkSessionUsage(id, regs, combined)
	rows = nil
	for _, t := range combined {
		if walked[t.ReplyID] {
			rows = append(rows, t)
		}
		if t.ReplyID == id || t.ParentID == id || t.RootReplyID == id {
			known = true
		}
	}
	// Stable ordering also makes floating point pricing deterministic across reads.
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].TsMs != rows[j].TsMs {
			return rows[i].TsMs < rows[j].TsMs
		}
		return rows[i].EventID < rows[j].EventID
	})
	return rows, walked, known, nil
}

// Memory-only stores retain bounded recent rows in their cache. Older tokens
// survive as synthetic carry rows, matching the durable ledger's all-time view.
func (s *planUsageStore) memorySessionUsageRowsLocked() []wsmeta.SessionTokenUsageTurn {
	var out []wsmeta.SessionTokenUsageTurn
	for id, e := range s.sessionUsage.entries {
		e.prune(s.nowTime().UnixMilli(), true)
		remaining := map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}
		for k, b := range e.totals {
			remaining[k] = b
		}
		for _, t := range e.rows {
			out = append(out, t)
			b := sessionTurnBucket(t)
			k := b.Key()
			k.BucketStart = 0
			cur := remaining[k]
			cur.InputTokens -= b.InputTokens
			cur.OutputTokens -= b.OutputTokens
			cur.CacheReadTokens -= b.CacheReadTokens
			cur.CacheWriteTokens -= b.CacheWriteTokens
			cur.Turns -= b.Turns
			cur.Attribution = subCostAttribution(cur.Attribution, b.Attribution)
			remaining[k] = cur
		}
		for k, b := range remaining {
			if b.InputTokens == 0 && b.OutputTokens == 0 && b.CacheReadTokens == 0 && b.CacheWriteTokens == 0 && b.Turns == 0 && costAttributionEmpty(b.Attribution) {
				continue
			}
			t := e.identity
			t.EventID = wsmeta.SessionTokenUsageCarryEventID(id, k.Harness, k.AccountKey, k.Model)
			t.Attribution = b.Attribution
			t.Harness = k.Harness
			t.AccountKey = k.AccountKey
			t.Model = k.Model
			t.InputTokens = b.InputTokens
			t.OutputTokens = b.OutputTokens
			t.CacheReadTokens = b.CacheReadTokens
			t.CacheWriteTokens = b.CacheWriteTokens
			t.Turns = b.Turns
			out = append(out, t)
		}
	}
	return out
}

func buildSessionUsagePayload(id string, rows []wsmeta.SessionTokenUsageTurn, descendants int, now int64, catalog wspricing.Catalog) sessionUsagePayload {
	out := sessionUsagePayload{SchemaVersion: 1, Scope: "session_tree", RootReplyID: id, DescendantCount: descendants}
	end := wsmeta.FloorHarnessBucketStart(now) + wsmeta.HarnessUsageBucketMs
	out.TreeMatrix = sessionUsageMatrix{SchemaVersion: 1, Scope: "session_tree", Pricing: catalog.Metadata(),
		HourlyStart: end - tokenMatrixHourlyCount*wsmeta.HarnessUsageBucketMs, HourlyCount: tokenMatrixHourlyCount,
		Hourly: []tokenMatrixHourlyRow{}, Harnesses: map[string]sessionUsageHarness{}, ActiveSessionsRolling: map[string]int{}}
	selfAll, selfRolling := newTokenMatrixModelAgg(catalog), newTokenMatrixModelAgg(catalog)
	byHarness := map[string][]wsmeta.SessionTokenUsageTurn{}
	allSessions := map[string]bool{}
	windowSessions := map[string]map[string]bool{}
	for _, w := range sessionUsageWindows {
		windowSessions[w.key] = map[string]bool{}
	}
	hourly := map[int64]*tokenMatrixTotals{}
	for _, t := range rows {
		b := sessionTurnBucket(t)
		byHarness[b.Harness] = append(byHarness[b.Harness], t)
		allSessions[t.ReplyID] = true
		if t.ReplyID == id {
			selfAll.add(b)
			if !t.IsCarry() && t.TsMs > now-sessionUsage5hMs && t.TsMs <= now {
				selfRolling.add(b)
			}
		}
		if t.IsCarry() || t.TsMs > now {
			continue
		}
		for _, w := range sessionUsageWindows {
			if t.TsMs > now-w.hours*wsmeta.HarnessUsageBucketMs {
				windowSessions[w.key][t.ReplyID] = true
			}
		}
		if b.BucketStart >= out.TreeMatrix.HourlyStart && b.BucketStart < end {
			offset := (b.BucketStart - out.TreeMatrix.HourlyStart) / wsmeta.HarnessUsageBucketMs
			if hourly[offset] == nil {
				hourly[offset] = &tokenMatrixTotals{}
			}
			hourly[offset].add(b)
		}
	}
	out.Self = sessionUsageSelf{selfAll.totals(), selfRolling.totals()}
	out.TreeMatrix.ActiveSessionsAll = len(allSessions)
	for key, set := range windowSessions {
		out.TreeMatrix.ActiveSessionsRolling[key] = len(set)
	}
	for h, turns := range byHarness {
		all := newTokenMatrixModelAgg(catalog)
		hv := sessionUsageHarness{Harness: h, Rolling: map[string]sessionUsageRolling{}}
		for _, t := range turns {
			all.add(sessionTurnBucket(t))
		}
		hv.TotalsAll = all.totals()
		hv.ModelsAll = all.sortedModels()
		for _, w := range sessionUsageWindows {
			agg := newTokenMatrixModelAgg(catalog)
			sessions := map[string]bool{}
			start := now - w.hours*wsmeta.HarnessUsageBucketMs
			for _, t := range turns {
				if !t.IsCarry() && t.TsMs > start && t.TsMs <= now {
					agg.add(sessionTurnBucket(t))
					sessions[t.ReplyID] = true
				}
			}
			hv.Rolling[w.key] = sessionUsageRolling{start, now, agg.totals(), agg.sortedModels(), len(sessions)}
		}
		out.TreeMatrix.Harnesses[h] = hv
	}
	var offsets []int64
	for offset := range hourly {
		offsets = append(offsets, offset)
	}
	sort.Slice(offsets, func(i, j int) bool { return offsets[i] < offsets[j] })
	for _, offset := range offsets {
		t := hourly[offset]
		if *t != (tokenMatrixTotals{}) {
			out.TreeMatrix.Hourly = append(out.TreeMatrix.Hourly, tokenMatrixHourlyRow{offset, t.Input, t.Output, t.CacheRead, t.CacheWrite, t.Turns})
		}
	}
	return out
}
