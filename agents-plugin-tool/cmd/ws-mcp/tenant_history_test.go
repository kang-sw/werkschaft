package main

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These expectations are independent of manifest.cases and the producer. The
// two pinned baselines deliberately have different reply IDs and workload sets.
// Exit evidence ends a process, never the conversation. No holder is started.
type tenantHistoryCase struct {
	name, backend, holderID string
	seq                     uint64
	lead                    bool
	exitCode, exitSignal    *int
}

func tenantHistoryCases() []tenantHistoryCase {
	number := func(n int) *int { return &n }
	return []tenantHistoryCase{
		{"corelead", "pi", "gc-102030405060708090a0b0c0d0e0f001-1", 11, true, number(0), nil},
		{"coreworker", "claude", "gc-102030405060708090a0b0c0d0e0f001-2", 21, false, number(7), nil},
		{"ptyterminal", "terminal", "gp-102030405060708090a0b0c0d0e0f002-1", 31, true, nil, number(15)},
		{"agydisabled", "agy", "gc-102030405060708090a0b0c0d0e0f001-3", 41, true, number(0), nil},
		{"agyenabled", "agy", "gs-102030405060708090a0b0c0d0e0f003-1", 51, true, number(9), nil},
		{"unresolved", "agy", "gs-102030405060708090a0b0c0d0e0f003-2", 61, false, nil, nil},
		{"codexenabled", "codex", "gs-102030405060708090a0b0c0d0e0f004-1", 71, true, number(3), nil},
		{"framedenabled", "pi", "gs-102030405060708090a0b0c0d0e0f005-1", 81, true, number(0), nil},
	}
}

type tenantHistorySettledCase struct {
	replyID string
	c       tenantHistoryCase
	ordinal int
}

func tenantHistorySettledCases(baseline tenantHistoryBaseline) []tenantHistorySettledCase {
	cases := tenantHistoryCases()
	out := make([]tenantHistorySettledCase, 0, len(baseline.replyIDs))
	for i, replyID := range baseline.replyIDs {
		if cases[i].name == "unresolved" {
			continue
		}
		out = append(out, tenantHistorySettledCase{replyID: replyID, c: cases[i], ordinal: i + 1})
	}
	return out
}

func TestTenantHistoryFrozenFixtures(t *testing.T) {
	cases := tenantHistoryCases()
	for _, baseline := range tenantHistoryBaselines {
		t.Run(baseline.name, func(t *testing.T) {
			fixture := readTenantHistoryFixture(t, baseline)
			for i, replyID := range baseline.replyIDs {
				c := cases[i]
				t.Run(c.name, func(t *testing.T) {
					root := extractTenantHistory(t, baseline, fixture)
					indexRoot := t.TempDir()
					ctx, cancel := wstestutil.WaitContext(t)
					defer cancel()
					var initial map[string]wsmeta.AgentRecord
					for pass := 0; pass < 2; pass++ {
						func() {
							store, err := wsmeta.Open(root, wsmeta.Options{CheckpointIdle: -1})
							tenantHistoryCheck(t, err)
							defer func() { tenantHistoryCheck(t, store.Close()) }()
							all, err := store.Records(ctx)
							tenantHistoryCheck(t, err)
							if pass == 0 {
								initial = all
							} else {
								tenantHistoryJSONEqual(t, all, initial)
							}
							if len(all) != len(baseline.replyIDs) {
								t.Fatalf("records = %d, want %d", len(all), len(baseline.replyIDs))
							}
							for j, id := range baseline.replyIDs {
								tenantHistoryRecord(t, ctx, store, baseline.name, id, cases[j], j+1)
							}
							session := wsdashboard.SessionDir(root, replyID)
							tenantHistorySnapshotAndExit(t, root, baseline.name, replyID, c)
							records := tenantHistoryTranscript(t, session, baseline.name, c, i+1)
							tenantHistoryConsume(t, ctx, indexRoot, session, replyID, records, pass)
							// Recheck logical source records after consumption. A history read
							// must not manufacture a new association or settle unresolved work.
							after, err := store.Records(ctx)
							tenantHistoryCheck(t, err)
							tenantHistoryJSONEqual(t, after, initial)
						}()
						verifyTenantHistoryFiles(t, root, fixture)
					}
				})
			}
		})
	}
}

func tenantHistoryRecord(t *testing.T, ctx context.Context, store *wsmeta.Store, baseline, id string, c tenantHistoryCase, ordinal int) {
	t.Helper()
	saved, ok, err := store.Record(ctx, id)
	tenantHistoryCheck(t, err)
	if !ok || saved.SessionGen != "fixture-session-generation" {
		t.Fatalf("record %s missing or generation changed: ok=%t generation=%q", id, ok, saved.SessionGen)
	}
	var rec wsagent.Record
	tenantHistoryCheck(t, json.Unmarshal(saved.JSON, &rec))
	marker := "fixture-nonsecret-" + baseline + "-" + c.name
	sessionID := fmt.Sprintf("05511000-0000-4000-8000-%012d", ordinal)
	if rec.SchemaVersion != 1 || rec.ReplyID != id || rec.Backend != c.backend ||
		rec.SessionID != sessionID || rec.Root != "/fixture/project" || rec.Cwd != "/fixture/project" ||
		rec.Profile != "fixture" || rec.Label != c.name || !rec.Listed || rec.CreatedAt != "2026-12-01T12:00:00Z" ||
		rec.HolderID != c.holderID || rec.HolderSeq != c.seq || rec.MCPHolder != c.holderID ||
		rec.Lead != c.lead || rec.TurnOpen != (c.name == "unresolved") || rec.ClosedAt != "" ||
		rec.WSKey != marker || rec.Capability != marker || rec.MCPToken != marker {
		t.Fatalf("record %s changed historical identity, position, credentials or conversation state: %+v", id, rec)
	}
	// Assert the exact serialized members as well as the typed reader. In
	// particular, absent closed_at/session_gen must not become inferred values.
	want := map[string]any{
		"schema_version": 1, "reply_id": id, "backend": c.backend,
		"backend_session_id": sessionID, "root": "/fixture/project", "cwd": "/fixture/project",
		"profile": "fixture", "label": c.name, "listed": true, "created_at": "2026-12-01T12:00:00Z",
		"holder_id": c.holderID, "holder_seq": c.seq, "mcp_holder_id": c.holderID,
		"ws_session_key": marker, "capability_secret": marker, "mcp_token_secret": marker,
		"fixture_future_member": map[string]any{"marker": "retain-" + baseline + "-" + c.name, "ordinal": ordinal},
	}
	if c.lead {
		want["lead"] = true
	}
	if c.name == "unresolved" {
		want["turn_open"] = true
	}
	var raw map[string]json.RawMessage
	tenantHistoryCheck(t, json.Unmarshal(saved.JSON, &raw))
	tenantHistoryJSONEqual(t, raw, want)
	// Exercise the current unknown-member-preserving encoder in memory without
	// writing the frozen source record back through a current schema.
	tenantHistoryJSONEqual(t, rec, want)
}

func tenantHistorySnapshotAndExit(t *testing.T, root, baseline, id string, c tenantHistoryCase) {
	t.Helper()
	session := wsdashboard.SessionDir(root, id)
	snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(session))
	tenantHistoryCheck(t, err)
	caption, phase := baseline+"/"+c.name+": retained reply β", "idle"
	if c.name == "unresolved" {
		caption, phase = "unresolved: no durable exit", "thinking"
	}
	if snap.ReplyID != id || snap.Adapter != c.backend || snap.HolderID != c.holderID ||
		snap.HolderSeq == nil || *snap.HolderSeq != c.seq || snap.UpdatedAt != 1796126400000 ||
		snap.Lead.Phase != phase || snap.Lead.Caption != caption {
		t.Fatalf("snapshot changed identity, replay coverage or completion evidence: %+v", snap)
	}
	// These are historical State.Snapshot.ForDisk projections with explicit
	// holder coverage, not recordings of a live runner snapshot flush.
	reg, err := wsdashboard.ReadRegistration(root, id)
	tenantHistoryCheck(t, err)
	fresh, err := wsdashboard.ReadRegistrationFresh(root, id)
	tenantHistoryCheck(t, err)
	if !reflect.DeepEqual(reg, fresh) {
		t.Fatalf("registration point/fresh readers disagree: %+v / %+v", reg, fresh)
	}
	stoppedAt, reason := "2026-12-01T12:01:00Z", "exit"
	if c.exitSignal != nil {
		reason = "signal"
	}
	if c.name == "unresolved" {
		stoppedAt, reason = "", ""
	}
	if reg.ReplyID != id || reg.Project != "/fixture/project" || reg.Harness != c.backend ||
		reg.Hosted != c.lead || reg.Agent != !c.lead || reg.HostStopped != (stoppedAt != "") ||
		reg.HostStoppedAt != stoppedAt || reg.HostExitReason != reason ||
		!reflect.DeepEqual(reg.HostExitCode, c.exitCode) || !reflect.DeepEqual(reg.HostExitSignal, c.exitSignal) ||
		reg.RegisteredAt != "2026-12-01T12:00:00Z" || reg.HeartbeatAt != "2026-12-01T12:00:00Z" {
		t.Fatalf("durable process exit changed or was inferred: %+v", reg)
	}
}

func tenantHistoryTranscript(t *testing.T, session, baseline string, c tenantHistoryCase, ordinal int) []wslive.RingRecord {
	t.Helper()
	ring := wslive.RingDir(session)
	records, err := wslive.ReadRing(ring)
	tenantHistoryCheck(t, err)
	if len(records) != 2 {
		t.Fatalf("transcript has %d entries, want exactly user and reply", len(records))
	}
	for i, kind := range []string{"user", "reply"} {
		name := fmt.Sprintf("20261201T1200%02d.000000000Z-%08x.json", i, ordinal*16+i)
		text := baseline + "/" + c.name + ": user payload α"
		if i == 1 {
			text = baseline + "/" + c.name + ": retained reply β"
		}
		rec := records[i]
		if rec.Name != name || rec.Kind != kind || rec.Text != text || rec.At.UnixMilli() != 1796126400000+int64(i)*1000 {
			t.Fatalf("transcript entry %d changed order/name/payload/time: %+v", i, rec)
		}
	}
	// Exercise the current exclusive paging cursor, including the empty page
	// after the oldest entry, rather than inferring uniqueness from file counts.
	page, err := wslive.ReadRingPage(ring, "", 1)
	tenantHistoryCheck(t, err)
	if len(page.Records) != 1 || page.Records[0].Name != records[1].Name || page.Before != records[1].Name || page.End {
		t.Fatalf("newest page changed replay position: %+v", page)
	}
	page, err = wslive.ReadRingPage(ring, page.Before, 1)
	tenantHistoryCheck(t, err)
	if len(page.Records) != 1 || page.Records[0].Name != records[0].Name || page.Before != records[0].Name || !page.End {
		t.Fatalf("older page skipped/repeated history: %+v", page)
	}
	page, err = wslive.ReadRingPage(ring, page.Before, 1)
	tenantHistoryCheck(t, err)
	if len(page.Records) != 0 || page.Before != "" || !page.End {
		t.Fatalf("past oldest cursor delivered duplicate history: %+v", page)
	}
	return records
}

func tenantHistoryConsume(t *testing.T, ctx context.Context, indexRoot, session, id string, want []wslive.RingRecord, pass int) {
	t.Helper()
	// This is the real retained-history ingestion used by
	// wsdashboard.reconcileConvSession/transcriptRingIndexed. Keep its derived
	// index separate from the frozen dashboard root, and reopen it too.
	index, err := wsconvidx.Open(indexRoot, wsconvidx.Options{CheckpointIdle: -1})
	tenantHistoryCheck(t, err)
	defer func() { tenantHistoryCheck(t, index.Close()) }()
	if pass > 0 {
		tenantHistoryIndexed(t, ctx, index, id, want)
	}
	for attempt := 0; attempt < 2; attempt++ {
		recs, err := wslive.ReadRingRecordsForReconcile(wslive.RingDir(session))
		tenantHistoryCheck(t, err)
		if !reflect.DeepEqual(recs, want) {
			t.Fatalf("production reconcile reader differs from raw transcript: %+v", recs)
		}
		tenantHistoryCheck(t, index.ReconcileSession(ctx, id, "/fixture/project", recs))
		tenantHistoryIndexed(t, ctx, index, id, want)
	}
}

func tenantHistoryIndexed(t *testing.T, ctx context.Context, index *wsconvidx.Store, id string, want []wslive.RingRecord) {
	t.Helper()
	indexed, highWater, err := index.SessionIndexed(ctx, id)
	tenantHistoryCheck(t, err)
	if !indexed || highWater != want[1].Name {
		t.Fatalf("history index lost replay position: indexed=%t highWater=%q", indexed, highWater)
	}
	page, err := index.History(ctx, wsconvidx.HistoryParams{SessionID: id})
	tenantHistoryCheck(t, err)
	if page.HasMore || len(page.Items) != 2 {
		t.Fatalf("history consumption dropped/duplicated entries: %+v", page)
	}
	for i, rec := range want {
		item := page.Items[i]
		if item.EntryID != rec.Name || item.Kind != rec.Kind || item.TS != rec.At.UnixMilli() || item.Preview != rec.Text || item.Bytes != len(rec.Text) {
			t.Fatalf("consumed history %d renumbered/changed: %+v", i, item)
		}
		body, err := index.ReadEntry(ctx, id, rec.Name, 0, 0)
		tenantHistoryCheck(t, err)
		if body.HasMore || body.Entry.Text != rec.Text || body.Entry.EntryID != rec.Name {
			t.Fatalf("history body changed: %+v", body)
		}
	}
	for _, cursor := range []string{want[0].Name, want[1].Name} {
		tail, err := index.History(ctx, wsconvidx.HistoryParams{SessionID: id, After: cursor})
		tenantHistoryCheck(t, err)
		expected := 0
		if cursor == want[0].Name {
			expected = 1
		}
		if tail.HasMore || len(tail.Items) != expected || (expected == 1 && tail.Items[0].EntryID != want[1].Name) {
			t.Fatalf("history cursor repeated/skipped delivery after %s: %+v", cursor, tail)
		}
	}
	stats, err := index.SessionStats(ctx, nil)
	tenantHistoryCheck(t, err)
	if len(stats) != 1 || stats[id].EntryCount != 2 || stats[id].Workspace != "/fixture/project" || stats[id].HighWater != want[1].Name {
		t.Fatalf("history consumption manufactured entries or session association: %+v", stats)
	}
}

func tenantHistoryCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func tenantHistoryJSONEqual(t *testing.T, got, want any) {
	t.Helper()
	normalize := func(v any) any {
		raw, err := json.Marshal(v)
		tenantHistoryCheck(t, err)
		var value any
		tenantHistoryCheck(t, json.Unmarshal(raw, &value))
		return value
	}
	if !reflect.DeepEqual(normalize(got), normalize(want)) {
		t.Fatalf("logical JSON changed:\ngot:  %+v\nwant: %+v", normalize(got), normalize(want))
	}
}
