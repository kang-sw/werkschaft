package wsmeta

import (
	"context"
	"encoding/json"
	"fmt"
)

// Snapshot is every imported or live bundled store, read once at daemon
// startup: owners serve their reads from memory afterwards (performance.md
// Rule 1). Raw JSON fields keep every member the documents carried.
type Snapshot struct {
	MiniAssistants     map[string]MiniAssistantRecord
	SessionIndex       map[string]SessionIndexEntry
	SessionIndexSeeded bool
	Records            map[string]AgentRecord
	Permissions        map[string]Permission
	Labels             map[string]string
	AckChecks          map[string]json.RawMessage
	Hiring             map[string]Hiring
	Support            Support
	PiProbes           map[PiProbeKey]PiProbe
	RailLayout         *RailLayout // nil when no layout was imported
	LatestUsage        map[string]LatestUsage
	UsageHistory       map[string]UsageHistory
	// OpenRouterQuotaSlots is populated only by LoadForDashboard: per-slot
	// OpenRouter quota counts and oldest/newest indexed columns, with no
	// sample bodies. Load leaves it nil.
	OpenRouterQuotaSlots []OpenRouterQuotaSlotMeta
	Memos                map[string]MemoDoc
	TrackerHooks         map[TrackerHookKey]TrackerHookState
	// WerkEfforts holds learned support: absent is unknown; nil or empty is unsupported.
	WerkEfforts              map[WerkEffortKey][]string
	WerkModelUsage           map[WerkModelUsageKey]WerkModelUsage
	WerkModelUsageBuckets    map[WerkModelUsageBucketKey]WerkModelUsageBucket
	HarnessTokenUsageBuckets map[HarnessTokenUsageKey]HarnessTokenUsageBucket
	HarnessTokenUsageDaily   map[HarnessTokenUsageDailyKey]HarnessTokenUsageDaily
	WerkModelUsageDaily      map[WerkModelUsageDailyKey]WerkModelUsageDaily
	UsageProjectWorkspaces   map[string]UsageProjectWorkspace
	OpenRouterBalanceBuckets map[int64]OpenRouterBalanceBucket
	// OpenRouterKeyBalances holds identity-scoped balance history keyed by
	// canonical lowercase SHA-256 fingerprint and then 3-hour bucket start.
	// The legacy singleton OpenRouterBalanceBuckets stays shared-key only.
	OpenRouterKeyBalances map[string]map[int64]OpenRouterBalanceBucket
	// OpenRouterUsage holds preaggregated admitted ledger subsets for provider
	// openrouter across pi-rpc and werk, including cost-absent and explicit-zero
	// events. BucketStart 0 rows are lifetime aggregates (including carry rows);
	// positive 3-hour buckets are non-carry detail within Werk retention.
	OpenRouterUsage []HarnessTokenUsageBucket
	// BootstrapDismissals maps a canonical repo key to the epoch-millisecond
	// time the owner dismissed the bootstrap prompt for it.
	BootstrapDismissals map[string]int64
	// BootstrapStaleDismissals maps (repoKey, shippedVersion) to the
	// epoch-millisecond time the owner dismissed stale-version prompts for
	// that shipped template version in that repo.
	BootstrapStaleDismissals map[BootstrapStaleDismissalKey]int64
	// GlobalMemos holds machine-global dashboard memos in display order.
	GlobalMemos []GlobalMemo
	// GlobalMemosMigrated reports whether the 1-time idempotent migration from
	// per-workspace memos into global_memos has already recorded completion.
	GlobalMemosMigrated bool
	// GlobalPanels holds machine-global pinned gallery panels in display order.
	GlobalPanels []GlobalPanelRow
	// GlobalLaunchPresets holds machine-global saved launcher presets in display order.
	GlobalLaunchPresets []GlobalLaunchPresetRow
	// ImportIssues lists legacy paths whose import status was invalid or future
	// (keyed by dashboard-relative slash path, e.g. "plan-usage-history.json"),
	// so owners keep schema/error protection without re-reading legacy files.
	ImportIssues map[string]CaptureIssue
}

// CaptureIssue records a legacy document that failed import as invalid or
// newer-schema; its original bytes stay in legacy_captures for offline recovery.
type CaptureIssue struct {
	Store  string
	Status string
	Detail string
}

// AgentRecord is one assembled conversation record.
type AgentRecord struct {
	ReplyID    string
	SessionGen string
	// JSON is the snapshot with its deltas applied and holder_seq advanced
	// to the cursor of the record's own holder.
	JSON          json.RawMessage
	HolderCursors map[string]uint64
	Deltas        int
}

// Permission is one explicit selection. State "invalid" is an existing but
// unusable selection (fail closed), distinct from absence (no entry).
type Permission struct {
	State        string
	Level        string
	DelegatedSet bool
	Delegated    bool
	Body         json.RawMessage
	Error        string
}

// Hiring is one session's imported hiring metadata (the original flags).
type Hiring struct {
	Enabled   bool
	Hired     bool
	RequestID string
	Body      json.RawMessage
}

// Support is the last support selection and the store mappings.
type Support struct {
	Last   json.RawMessage
	Stores map[string]string
	Extra  json.RawMessage
}

// PiProbeKey keys one probe observation.
type PiProbeKey struct{ Fingerprint, Kind string }

// PiProbe is one probe observation record.
type PiProbe struct {
	ObservedAt string
	Body       json.RawMessage
}

// RailLayout is the rail layout: document order and extras, and each
// workspace's complete layout object.
type RailLayout struct {
	WorkspaceOrder []string
	Workspaces     map[string]json.RawMessage
	Extra          json.RawMessage
}

// LatestUsage is one latest-usage source in its stored order.
type LatestUsage struct {
	Extra   json.RawMessage
	Entries []UsageEntry
}

// UsageEntry is one keyed latest-usage projection.
type UsageEntry struct {
	Key  string
	Body json.RawMessage
}

// UsageHistory is one history's samples in stored order.
type UsageHistory struct {
	Extra   json.RawMessage
	Samples []UsageSample
}

// UsageSample is one retained usage sample.
type UsageSample struct {
	Seq                          int64
	Harness, Group, Kind, Source string
	ResetsAt, AsOf               int64
	Percent                      float64
	Body                         json.RawMessage
}

// MemoDoc is one workspace's memo document.
type MemoDoc struct {
	Workspace     string
	SchemaVersion int
	Extra         json.RawMessage
	Items         []Memo
}

// Memo is one memo item in order.
type Memo struct {
	Position int
	ID       string
	Body     json.RawMessage
}

// GlobalMemo is one machine-global dashboard memo item in display order.
type GlobalMemo struct {
	Position        int
	ID              string
	SourceWorkspace string
	Body            json.RawMessage
}

// GlobalPanelRow is one machine-global pinned gallery panel in display order.
type GlobalPanelRow struct {
	Position        int
	PanelID         string
	Kind            string
	SourceWorkspace string
	Body            json.RawMessage
}

// GlobalLaunchPresetRow is one machine-global saved launcher preset in display order.
type GlobalLaunchPresetRow struct {
	Position int
	PresetID string
	Kind     string
	Body     json.RawMessage
}

// BootstrapStaleDismissalKey keys a version-scoped stale-bootstrap dismissal
// by canonical repo key and the shipped template version dismissed for it.
type BootstrapStaleDismissalKey struct {
	RepoKey        string
	ShippedVersion int
}

// TrackerHookKey keys hook progress by store and registration nonce.
type TrackerHookKey struct{ StoreID, Nonce string }

// TrackerHookState is one store registration's hook progress.
type TrackerHookState struct {
	Cursor    json.RawMessage
	Extra     json.RawMessage
	Processed map[string]json.RawMessage
	Due       map[string]json.RawMessage
}

// Load reads the whole store once. It refuses before the import marker
// committed (there is no request-path fallback to legacy files).
func (s *Store) Load(ctx context.Context) (*Snapshot, error) {
	return s.load(ctx, false)
}

// LoadForDashboard is Load for the daemon startup snapshot: identical in
// every store except usage_samples, where the "openrouter" quota history
// bodies are skipped (the dashboard lazily queries one slot at a time) and
// OpenRouterQuotaSlots carries only per-slot count/oldest/newest columns.
// All other histories, including their bodies, load exactly as in Load.
func (s *Store) LoadForDashboard(ctx context.Context) (*Snapshot, error) {
	return s.load(ctx, true)
}

func (s *Store) load(ctx context.Context, dashboard bool) (*Snapshot, error) {
	snap := &Snapshot{
		MiniAssistants: map[string]MiniAssistantRecord{},
		Records:        map[string]AgentRecord{}, Permissions: map[string]Permission{}, Labels: map[string]string{},
		AckChecks: map[string]json.RawMessage{}, Hiring: map[string]Hiring{}, Support: Support{Stores: map[string]string{}},
		PiProbes: map[PiProbeKey]PiProbe{}, LatestUsage: map[string]LatestUsage{}, UsageHistory: map[string]UsageHistory{},
		Memos: map[string]MemoDoc{}, TrackerHooks: map[TrackerHookKey]TrackerHookState{},
		WerkEfforts:              map[WerkEffortKey][]string{},
		WerkModelUsage:           map[WerkModelUsageKey]WerkModelUsage{},
		WerkModelUsageBuckets:    map[WerkModelUsageBucketKey]WerkModelUsageBucket{},
		HarnessTokenUsageBuckets: map[HarnessTokenUsageKey]HarnessTokenUsageBucket{},
		HarnessTokenUsageDaily:   map[HarnessTokenUsageDailyKey]HarnessTokenUsageDaily{},
		WerkModelUsageDaily:      map[WerkModelUsageDailyKey]WerkModelUsageDaily{},
		UsageProjectWorkspaces:   map[string]UsageProjectWorkspace{},
		OpenRouterBalanceBuckets: map[int64]OpenRouterBalanceBucket{},
		OpenRouterKeyBalances:    map[string]map[int64]OpenRouterBalanceBucket{},
		BootstrapDismissals:      map[string]int64{},
		BootstrapStaleDismissals: map[BootstrapStaleDismissalKey]int64{},
		ImportIssues:             map[string]CaptureIssue{},
	}
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		return loadSnapshot(ctx, q, snap, dashboard)
	})
	if err != nil {
		return nil, err
	}
	return snap, nil
}

// each runs query and calls scan per row.
func each(ctx context.Context, q querier, query string, scan func(row interface{ Scan(...any) error }) error) error {
	rows, err := q.QueryContext(driverCtx(ctx), query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

type scanner = interface{ Scan(...any) error }

func loadSnapshot(ctx context.Context, q querier, snap *Snapshot, dashboard bool) error {
	if err := loadMiniAssistants(ctx, q, snap); err != nil {
		return err
	}
	if err := loadUsageDailySnapshot(ctx, q, snap); err != nil {
		return err
	}
	if err := loadOpenRouterUsageSnapshot(ctx, q, snap); err != nil {
		return err
	}
	if err := loadHarnessTokenUsageSnapshot(ctx, q, snap); err != nil {
		return err
	}
	if err := loadWerkEfforts(ctx, q, snap); err != nil {
		return err
	}
	if err := loadSessionIndex(ctx, q, snap); err != nil {
		return err
	}
	records, err := loadRecordsWhere(ctx, q, activeArchiveFilter)
	if err != nil {
		return err
	}
	snap.Records = records
	steps := []struct {
		query string
		scan  func(scanner) error
	}{
		{`SELECT reply_id, state, level, delegated_set, delegated, body_json, error FROM permissions`, func(r scanner) error {
			var id string
			var p Permission
			var body []byte
			if err := r.Scan(&id, &p.State, &p.Level, &p.DelegatedSet, &p.Delegated, &body, &p.Error); err != nil {
				return err
			}
			p.Body = body
			snap.Permissions[id] = p
			return nil
		}},
		{`SELECT reply_id, label FROM labels`, func(r scanner) error {
			var id, label string
			if err := r.Scan(&id, &label); err != nil {
				return err
			}
			snap.Labels[id] = label
			return nil
		}},
		{`SELECT reply_id, body_json FROM ack_checks`, func(r scanner) error {
			var id string
			var body []byte
			if err := r.Scan(&id, &body); err != nil {
				return err
			}
			snap.AckChecks[id] = body
			return nil
		}},
		{`SELECT reply_id, enabled, hired, request_id, body_json FROM hiring`, func(r scanner) error {
			var id string
			var h Hiring
			var body []byte
			if err := r.Scan(&id, &h.Enabled, &h.Hired, &h.RequestID, &body); err != nil {
				return err
			}
			h.Body = body
			snap.Hiring[id] = h
			return nil
		}},
		{`SELECT last_json, extra_json FROM support_state`, func(r scanner) error {
			var last, extra []byte
			if err := r.Scan(&last, &extra); err != nil {
				return err
			}
			snap.Support.Last, snap.Support.Extra = last, extra
			return nil
		}},
		{`SELECT store, conversation FROM support_mappings`, func(r scanner) error {
			var store, conv string
			if err := r.Scan(&store, &conv); err != nil {
				return err
			}
			snap.Support.Stores[store] = conv
			return nil
		}},
		{`SELECT fingerprint, kind, observed_at, body_json FROM pi_probes`, func(r scanner) error {
			var k PiProbeKey
			var p PiProbe
			var body []byte
			if err := r.Scan(&k.Fingerprint, &k.Kind, &p.ObservedAt, &body); err != nil {
				return err
			}
			p.Body = body
			snap.PiProbes[k] = p
			return nil
		}},
		{`SELECT workspace_order_json, extra_json FROM rail_layout`, func(r scanner) error {
			var order, extra []byte
			if err := r.Scan(&order, &extra); err != nil {
				return err
			}
			l := &RailLayout{Workspaces: map[string]json.RawMessage{}, Extra: extra}
			if err := json.Unmarshal(order, &l.WorkspaceOrder); err != nil {
				return fmt.Errorf("rail layout order: %w", err)
			}
			snap.RailLayout = l
			return nil
		}},
		{`SELECT workspace, body_json FROM rail_layout_workspaces`, func(r scanner) error {
			var ws string
			var body []byte
			if err := r.Scan(&ws, &body); err != nil {
				return err
			}
			if snap.RailLayout != nil {
				snap.RailLayout.Workspaces[ws] = body
			}
			return nil
		}},
		{`SELECT source, extra_json FROM usage_latest_docs`, func(r scanner) error {
			var source string
			var extra []byte
			if err := r.Scan(&source, &extra); err != nil {
				return err
			}
			snap.LatestUsage[source] = LatestUsage{Extra: extra}
			return nil
		}},
		{`SELECT source, entry_key, body_json FROM usage_latest ORDER BY source, position`, func(r scanner) error {
			var source string
			var e UsageEntry
			var body []byte
			if err := r.Scan(&source, &e.Key, &body); err != nil {
				return err
			}
			e.Body = body
			u := snap.LatestUsage[source]
			u.Entries = append(u.Entries, e)
			snap.LatestUsage[source] = u
			return nil
		}},
		{`SELECT history, extra_json FROM usage_history_docs`, func(r scanner) error {
			var h string
			var extra []byte
			if err := r.Scan(&h, &extra); err != nil {
				return err
			}
			snap.UsageHistory[h] = UsageHistory{Extra: extra, Samples: []UsageSample{}}
			return nil
		}},
		{usageSamplesQuery(dashboard), func(r scanner) error {
			var h string
			var v UsageSample
			var body []byte
			if err := r.Scan(&h, &v.Seq, &v.Harness, &v.Group, &v.Kind, &v.Source, &v.ResetsAt, &v.AsOf, &v.Percent, &body); err != nil {
				return err
			}
			v.Body = body
			u := snap.UsageHistory[h]
			u.Samples = append(u.Samples, v)
			snap.UsageHistory[h] = u
			return nil
		}},
		{`SELECT workspace_hash, workspace, schema_version, extra_json FROM memo_docs`, func(r scanner) error {
			var hash string
			var d MemoDoc
			var extra []byte
			if err := r.Scan(&hash, &d.Workspace, &d.SchemaVersion, &extra); err != nil {
				return err
			}
			d.Extra, d.Items = extra, []Memo{}
			snap.Memos[hash] = d
			return nil
		}},
		{`SELECT workspace_hash, position, memo_id, body_json FROM memos ORDER BY workspace_hash, position`, func(r scanner) error {
			var hash string
			var m Memo
			var body []byte
			if err := r.Scan(&hash, &m.Position, &m.ID, &body); err != nil {
				return err
			}
			m.Body = body
			d := snap.Memos[hash]
			d.Items = append(d.Items, m)
			snap.Memos[hash] = d
			return nil
		}},
		{`SELECT store_id, nonce, cursor_json, extra_json FROM tracker_hook_state`, func(r scanner) error {
			var k TrackerHookKey
			var cursor, extra []byte
			if err := r.Scan(&k.StoreID, &k.Nonce, &cursor, &extra); err != nil {
				return err
			}
			snap.TrackerHooks[k] = TrackerHookState{Cursor: cursor, Extra: extra, Processed: map[string]json.RawMessage{}, Due: map[string]json.RawMessage{}}
			return nil
		}},
		{`SELECT store_id, nonce, event_id, body_json FROM tracker_hook_processed`, func(r scanner) error {
			var k TrackerHookKey
			var id string
			var body []byte
			if err := r.Scan(&k.StoreID, &k.Nonce, &id, &body); err != nil {
				return err
			}
			snap.TrackerHooks[k].Processed[id] = body
			return nil
		}},
		{`SELECT store_id, nonce, item_id, at_json FROM tracker_hook_due`, func(r scanner) error {
			var k TrackerHookKey
			var id string
			var at []byte
			if err := r.Scan(&k.StoreID, &k.Nonce, &id, &at); err != nil {
				return err
			}
			snap.TrackerHooks[k].Due[id] = at
			return nil
		}},
		{`SELECT path, store, import_status, import_detail FROM legacy_captures WHERE import_status IN ('invalid', 'future')`, func(r scanner) error {
			var p string
			var issue CaptureIssue
			if err := r.Scan(&p, &issue.Store, &issue.Status, &issue.Detail); err != nil {
				return err
			}
			snap.ImportIssues[p] = issue
			return nil
		}},
		{`SELECT provider, account_key, model, requests, input_tokens, output_tokens, cached_tokens, cache_write_tokens, reasoning_tokens, cost_usd, updated_at FROM werk_model_usage`, func(r scanner) error {
			var u WerkModelUsage
			if err := r.Scan(
				&u.Provider, &u.AccountKey, &u.Model,
				&u.Requests, &u.InputTokens, &u.OutputTokens,
				&u.CachedTokens, &u.CacheWriteTokens, &u.ReasoningTokens,
				&u.CostUSD, &u.UpdatedAt,
			); err != nil {
				return err
			}
			snap.WerkModelUsage[u.Key()] = u
			return nil
		}},
		{`SELECT bucket_start, provider, account_key, model, requests, input_tokens, output_tokens, cached_tokens, cache_write_tokens, reasoning_tokens, cost_usd, updated_at FROM werk_model_usage_buckets`, func(r scanner) error {
			var b WerkModelUsageBucket
			if err := r.Scan(
				&b.BucketStart, &b.Provider, &b.AccountKey, &b.Model,
				&b.Requests, &b.InputTokens, &b.OutputTokens,
				&b.CachedTokens, &b.CacheWriteTokens, &b.ReasoningTokens,
				&b.CostUSD, &b.UpdatedAt,
			); err != nil {
				return err
			}
			snap.WerkModelUsageBuckets[b.Key()] = b
			return nil
		}},
		{`SELECT bucket_start, balance_usd, total_credits, total_usage, topup_usd, updated_at FROM openrouter_balance_buckets`, func(r scanner) error {
			var b OpenRouterBalanceBucket
			if err := r.Scan(
				&b.BucketStart, &b.BalanceUSD, &b.TotalCredits, &b.TotalUsage, &b.TopupUSD, &b.UpdatedAt,
			); err != nil {
				return err
			}
			snap.OpenRouterBalanceBuckets[b.BucketStart] = b
			return nil
		}},
		{`SELECT fingerprint, bucket_start, balance_usd, total_credits, total_usage, topup_usd, updated_at FROM openrouter_key_balance_buckets ORDER BY fingerprint, bucket_start`, func(r scanner) error {
			var fingerprint string
			var b OpenRouterBalanceBucket
			if err := r.Scan(
				&fingerprint, &b.BucketStart, &b.BalanceUSD, &b.TotalCredits, &b.TotalUsage, &b.TopupUSD, &b.UpdatedAt,
			); err != nil {
				return err
			}
			fingerprint = normalizeOpenRouterFingerprint(fingerprint)
			if fingerprint == "" {
				return nil
			}
			buckets := snap.OpenRouterKeyBalances[fingerprint]
			if buckets == nil {
				buckets = map[int64]OpenRouterBalanceBucket{}
				snap.OpenRouterKeyBalances[fingerprint] = buckets
			}
			buckets[b.BucketStart] = b
			return nil
		}},
		{`SELECT repo_key, dismissed_at FROM bootstrap_prompt_dismissals`, func(r scanner) error {
			var key string
			var at int64
			if err := r.Scan(&key, &at); err != nil {
				return err
			}
			snap.BootstrapDismissals[key] = at
			return nil
		}},
		{`SELECT repo_key, shipped_version, dismissed_at FROM bootstrap_stale_dismissals`, func(r scanner) error {
			var k BootstrapStaleDismissalKey
			var at int64
			if err := r.Scan(&k.RepoKey, &k.ShippedVersion, &at); err != nil {
				return err
			}
			snap.BootstrapStaleDismissals[k] = at
			return nil
		}},
		{`SELECT position, memo_id, source_workspace, body_json FROM global_memos ORDER BY position`, func(r scanner) error {
			var gm GlobalMemo
			var body []byte
			if err := r.Scan(&gm.Position, &gm.ID, &gm.SourceWorkspace, &body); err != nil {
				return err
			}
			gm.Body = body
			snap.GlobalMemos = append(snap.GlobalMemos, gm)
			return nil
		}},
		{`SELECT 1 FROM global_memo_migration WHERE id = 1`, func(r scanner) error {
			var one int
			if err := r.Scan(&one); err != nil {
				return err
			}
			snap.GlobalMemosMigrated = one == 1
			return nil
		}},
		{`SELECT position, panel_id, kind, source_workspace, body_json FROM global_panels ORDER BY position`, func(r scanner) error {
			var row GlobalPanelRow
			var body []byte
			if err := r.Scan(&row.Position, &row.PanelID, &row.Kind, &row.SourceWorkspace, &body); err != nil {
				return err
			}
			row.Body = body
			snap.GlobalPanels = append(snap.GlobalPanels, row)
			return nil
		}},
		{`SELECT position, preset_id, kind, body_json FROM global_launch_presets ORDER BY position`, func(r scanner) error {
			var row GlobalLaunchPresetRow
			var body []byte
			if err := r.Scan(&row.Position, &row.PresetID, &row.Kind, &body); err != nil {
				return err
			}
			row.Body = body
			snap.GlobalLaunchPresets = append(snap.GlobalLaunchPresets, row)
			return nil
		}},
	}
	for _, step := range steps {
		if err := each(ctx, q, step.query, step.scan); err != nil {
			return err
		}
	}
	if dashboard {
		if err := loadOpenRouterQuotaSlotMeta(ctx, q, &snap.OpenRouterQuotaSlots); err != nil {
			return err
		}
	}
	return nil
}

// usageSamplesQuery is the wholesale usage_samples read. Dashboard startup
// skips only the openrouter quota bodies; the usage_history_docs step still
// creates the (then empty) openrouter entry.
func usageSamplesQuery(dashboard bool) string {
	if dashboard {
		return `SELECT history, seq, harness, grp, kind, source, resets_at, as_of, percent, body_json FROM usage_samples WHERE history <> '` + UsageHistoryOpenRouter + `' ORDER BY history, seq`
	}
	return `SELECT history, seq, harness, grp, kind, source, resets_at, as_of, percent, body_json FROM usage_samples ORDER BY history, seq`
}
