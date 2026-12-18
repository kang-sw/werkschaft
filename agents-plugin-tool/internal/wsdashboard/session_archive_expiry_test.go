package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type expiryTestRuntime struct {
	mu               sync.Mutex
	facts            map[string]ArchiveRuntimeFacts
	children         map[string][]string
	expiredIDs       []string
	expireErr        map[string]error
	canForget        map[string]bool
	forgotIDs        []string
	records          map[string]AgentRecordSnapshot
	supportIDs       []string
	supportUnknown   bool
	meta             *wsmeta.Store
	childGCGen       uint64
	childPrepareHook func()
	childCommitHook  func()
	plannedGroups    [][]string
}

func newExpiryTestRuntime() *expiryTestRuntime {
	return &expiryTestRuntime{
		facts:     map[string]ArchiveRuntimeFacts{},
		children:  map[string][]string{},
		expireErr: map[string]error{},
		canForget: map[string]bool{},
		records:   map[string]AgentRecordSnapshot{},
	}
}

func (r *expiryTestRuntime) Handler() http.Handler { return http.NotFoundHandler() }
func (r *expiryTestRuntime) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	http.NotFound(w, req)
}
func (r *expiryTestRuntime) Start(func(string, string)) {}
func (r *expiryTestRuntime) InboxChanged(string)        {}
func (r *expiryTestRuntime) Close()                     {}
func (r *expiryTestRuntime) ArchiveDetach(string) error { return nil }
func (r *expiryTestRuntime) AdoptArchived(string) error { return nil }
func (r *expiryTestRuntime) ArchiveSupportIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.supportIDs...)
}

func (r *expiryTestRuntime) ArchiveSupportMembership(ids []string) (map[string]bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.supportUnknown {
		return nil, false
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		for _, owned := range r.supportIDs {
			if id == owned {
				out[id] = true
				break
			}
		}
	}
	return out, true
}

// childOnlyClosedLocked mirrors the real runner's rejection of lead IDs: only
// closed/retired non-lead children with a closed common record are valid group
// members. A lead is detached by the archive owner, not the runner planner.
func (r *expiryTestRuntime) childOnlyClosedLocked(ids []string) bool {
	if len(ids) == 0 {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !ValidReplyID(id) || seen[id] {
			return false
		}
		seen[id] = true
		f, ok := r.facts[id]
		if !ok || !f.Known || f.Lead || (!f.Closed && !f.Retired) {
			return false
		}
		rec, ok := r.records[id]
		if !ok || rec.Lead || rec.Parent == nil || rec.Parent.ReplyID == "" || (rec.ClosedAt == "" && rec.HandedOffAt == "") {
			return false
		}
	}
	return true
}

// PrepareChildGCGroup models the runner's one-use generation-bound group proof.
// It rejects lead IDs so the archive must pass only child IDs to the planner.
func (r *expiryTestRuntime) PrepareChildGCGroup(ctx context.Context, ids []string) ChildGCCommit {
	if ctx == nil || ctx.Err() != nil {
		return nil
	}
	r.mu.Lock()
	r.plannedGroups = append(r.plannedGroups, append([]string(nil), ids...))
	gen := r.childGCGen
	valid := r.childOnlyClosedLocked(ids)
	prepareHook := r.childPrepareHook
	r.mu.Unlock()
	if !valid {
		return nil
	}
	if prepareHook != nil {
		prepareHook()
	}
	used := false
	return func(detach func() bool) func() {
		r.mu.Lock()
		if used {
			r.mu.Unlock()
			return nil
		}
		used = true
		valid := ctx.Err() == nil && r.childGCGen == gen && r.childOnlyClosedLocked(ids)
		commitHook := r.childCommitHook
		r.mu.Unlock()
		if !valid {
			return nil
		}
		if commitHook != nil {
			commitHook()
		}
		r.mu.Lock()
		valid = ctx.Err() == nil && r.childGCGen == gen && r.childOnlyClosedLocked(ids)
		r.mu.Unlock()
		if !valid || detach == nil || !detach() {
			return nil
		}
		r.mu.Lock()
		if r.childGCGen != gen || ctx.Err() != nil {
			r.mu.Unlock()
			return nil
		}
		for _, id := range ids {
			rec, ok := r.records[id]
			if ok && rec.Parent != nil {
				pid := rec.Parent.ReplyID
				kids := r.children[pid]
				kept := kids[:0]
				for _, k := range kids {
					if k != id {
						kept = append(kept, k)
					}
				}
				if len(kept) == 0 {
					delete(r.children, pid)
				} else {
					r.children[pid] = kept
				}
			}
			delete(r.facts, id)
			delete(r.records, id)
		}
		finishIDs := append([]string(nil), ids...)
		meta := r.meta
		r.mu.Unlock()
		return func() {
			if meta == nil {
				return
			}
			for _, id := range finishIDs {
				_ = meta.DeleteSession(context.Background(), id)
			}
		}
	}
}

func (r *expiryTestRuntime) AgentRecord(id string) (AgentRecordSnapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.records[id]
	return rec, ok
}

func (r *expiryTestRuntime) ArchiveFacts(ids []string) map[string]ArchiveRuntimeFacts {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]ArchiveRuntimeFacts, len(ids))
	for _, id := range ids {
		if f, ok := r.facts[id]; ok {
			out[id] = f
		}
	}
	return out
}

func (r *expiryTestRuntime) ArchiveRelatedIDs(ids []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		for _, child := range r.children[id] {
			if !seen[child] {
				seen[child] = true
				out = append(out, child)
			}
		}
	}
	return out
}

func (r *expiryTestRuntime) ExpireArchived(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.expireErr[id]; err != nil {
		return err
	}
	r.expiredIDs = append(r.expiredIDs, id)
	delete(r.facts, id)
	delete(r.records, id)
	return nil
}

func (r *expiryTestRuntime) CanForgetClosed(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if allow, ok := r.canForget[id]; ok {
		return allow
	}
	return true
}

func (r *expiryTestRuntime) ForgetClosed(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if allow, ok := r.canForget[id]; ok && !allow {
		return false
	}
	r.forgotIDs = append(r.forgotIDs, id)
	if rec, ok := r.records[id]; ok && rec.Parent != nil {
		pid := rec.Parent.ReplyID
		kids := r.children[pid]
		kept := kids[:0]
		for _, k := range kids {
			if k != id {
				kept = append(kept, k)
			}
		}
		if len(kept) == 0 {
			delete(r.children, pid)
		} else {
			r.children[pid] = kept
		}
	}
	delete(r.facts, id)
	delete(r.records, id)
	return true
}

func (r *expiryTestRuntime) hasExpiredArchived(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, got := range r.expiredIDs {
		if got == id {
			return true
		}
	}
	return false
}

func (r *expiryTestRuntime) hasForgotClosed(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, got := range r.forgotIDs {
		if got == id {
			return true
		}
	}
	return false
}

func (r *expiryTestRuntime) hasKnownFact(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.facts[id]
	return ok && f.Known
}

func (r *expiryTestRuntime) hasRecordSnapshot(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.records[id]
	return ok
}

func (r *expiryTestRuntime) plannedContains(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, group := range r.plannedGroups {
		for _, got := range group {
			if got == id {
				return true
			}
		}
	}
	return false
}

type expiryFixture struct {
	t      *testing.T
	dir    string
	meta   *wsmeta.Store
	idx    *Index
	daemon *Daemon
	arch   *sessionArchive
	rt     *expiryTestRuntime
	mu     sync.Mutex
	clock  time.Time
}

func newExpiryFixture(t *testing.T, base time.Time, retention time.Duration) *expiryFixture {
	t.Helper()
	dir := t.TempDir()
	meta, snap := openTestMetaStore(t, dir)
	rt := newExpiryTestRuntime()
	f := &expiryFixture{
		t:     t,
		dir:   dir,
		meta:  meta,
		rt:    rt,
		clock: base,
	}
	nowFn := func() time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.clock
	}
	rt.meta = meta
	idx := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Log: io.Discard, SessionIndex: meta, Now: nowFn})
	idx.listenRegistrations()
	t.Cleanup(idx.Close)
	layout := openRailLayoutStoreFromMeta(dir, meta, snap)
	d := &Daemon{
		dir:               dir,
		meta:              meta,
		index:             idx,
		layout:            layout,
		agents:            rt,
		archiveRuntime:    rt,
		support:           rt,
		registryRetention: retention,
		harnesses:         HarnessTraitSet{"claude": {}, "codex": {}},
		log:               io.Discard,
		labels:            map[string]string{},
		ackChecks:         map[string]ackCheckRecord{},
		hiring:            map[string]HiringMetadata{},
		stop:              make(chan struct{}),
	}
	d.childGC.absent = func(_ context.Context, ids []string) map[string]bool {
		out := make(map[string]bool, len(ids))
		for _, id := range ids {
			out[id] = true
		}
		return out
	}
	a := newSessionArchive(d)
	a.now = nowFn
	d.archive = a
	f.idx = idx
	f.daemon = d
	f.arch = a
	return f
}

func (f *expiryFixture) setNow(t time.Time) {
	f.mu.Lock()
	f.clock = t
	f.mu.Unlock()
}

func (f *expiryFixture) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.clock
}

func (f *expiryFixture) seedHot(reg Registration, class string, basis time.Time) {
	f.t.Helper()
	ctx := context.Background()
	if reg.Project == "" {
		reg.Project = filepath.Join(f.dir, "proj")
	}
	if reg.Harness == "" {
		reg.Harness = "claude"
	}
	shadowOK(f.t, WriteRegistration(f.dir, reg))
	f.idx.RefreshSession(reg.ReplyID)
	f.idx.Settle()
	row := wsmeta.CatalogRow{
		ReplyID:       reg.ReplyID,
		Location:      wsmeta.ArchiveHot,
		Tier:          2,
		ExpiryClass:   class,
		ExpiryBasisAt: basis.UnixMilli(),
		UpdatedAt:     f.now().UnixMilli(),
	}
	shadowOK(f.t, f.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{row}, nil))
	f.arch.setHotExpiry([]wsmeta.CatalogRow{row})
}

func (f *expiryFixture) seedArchived(reg Registration, hidden bool, bucket, class string, basis time.Time) {
	f.t.Helper()
	ctx := context.Background()
	if reg.Project == "" {
		reg.Project = filepath.Join(f.dir, "proj")
	}
	if reg.Harness == "" {
		reg.Harness = "claude"
	}
	path := ArchivedSessionDir(f.dir, bucket, reg.ReplyID)
	shadowOK(f.t, os.MkdirAll(path, 0o755))
	raw, err := json.Marshal(reg)
	shadowOK(f.t, err)
	shadowOK(f.t, os.WriteFile(filepath.Join(path, registrationFileName), raw, 0o600))
	sess := Session{Registration: reg, Hidden: hidden}
	rowJSON, err := json.Marshal(sess)
	shadowOK(f.t, err)
	row := wsmeta.CatalogRow{
		ReplyID:         reg.ReplyID,
		Location:        wsmeta.ArchiveArchived,
		BucketDate:      bucket,
		ArchiveActivity: basis.UnixMilli(),
		DateSource:      "test",
		Tier:            2,
		ExpiryClass:     class,
		ExpiryBasisAt:   basis.UnixMilli(),
		RowJSON:         rowJSON,
		UpdatedAt:       f.now().UnixMilli(),
	}
	shadowOK(f.t, f.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{row}, nil))
}

func (f *expiryFixture) putSQLiteRecord(id, project string, rec map[string]any) {
	f.t.Helper()
	raw, err := json.Marshal(rec)
	shadowOK(f.t, err)
	shadowOK(f.t, f.meta.PutRecord(context.Background(), id, project, raw))
}

func TestArchiveExpiryClassesHotAndArchiveBoundary(t *testing.T) {
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		retention time.Duration
	}{
		{"default180d", RegistryRetention},
		{"custom30d", 30 * 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExpiryFixture(t, base, tc.retention)
			ctx := context.Background()
			proj := filepath.Join(f.dir, "ws")
			bucket := "20260601"
			endedStr := base.Format(time.RFC3339)

			// 1. ended_cli (hot & archive)
			f.seedHot(Registration{ReplyID: "clihot001", Project: proj, EndedAt: endedStr}, "ended_cli", base)
			f.seedArchived(Registration{ReplyID: "cliarc001", Project: proj, EndedAt: endedStr}, false, bucket, "ended_cli", base)

			// 2. retired_lead (hot & archive)
			f.rt.facts["leadhot01"] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: true, Retired: true, EndedAt: base}
			f.rt.records["leadhot01"] = AgentRecordSnapshot{ReplyID: "leadhot01", Lead: true, Backend: "claude", ClosedAt: endedStr}
			f.putSQLiteRecord("leadhot01", proj, map[string]any{"reply_id": "leadhot01", "lead": true, "backend": "claude", "closed_at": endedStr})
			shadowOK(f.t, f.daemon.setSessionLabel("leadhot01", "Retired Hot"))
			f.seedHot(Registration{ReplyID: "leadhot01", Project: proj, Hosted: true, EndedAt: endedStr}, "retired_lead", base)

			// Archived retired_lead is detached from runner RAM; SQLite holds its durable record.
			f.putSQLiteRecord("leadarc01", proj, map[string]any{"reply_id": "leadarc01", "lead": true, "backend": "claude", "closed_at": endedStr})
			f.seedArchived(Registration{ReplyID: "leadarc01", Project: proj, Hosted: true, EndedAt: endedStr}, false, bucket, "retired_lead", base)

			// 3. closed_subagent (hot & archive)
			f.rt.facts["subhot001"] = ArchiveRuntimeFacts{Known: true, Parent: "openlead1", Closed: true, Retired: true, EndedAt: base}
			f.rt.records["subhot001"] = AgentRecordSnapshot{ReplyID: "subhot001", Backend: "claude", ClosedAt: endedStr, Parent: &AgentRecordParent{Kind: "lead", ReplyID: "openlead1"}}
			f.putSQLiteRecord("subhot001", proj, map[string]any{"reply_id": "subhot001", "backend": "claude", "closed_at": endedStr, "parent": map[string]any{"kind": "lead", "reply_id": "openlead1"}})
			f.seedHot(Registration{ReplyID: "subhot001", Project: proj, Agent: true, EndedAt: endedStr}, "closed_subagent", base)

			f.putSQLiteRecord("subarc001", proj, map[string]any{"reply_id": "subarc001", "backend": "claude", "closed_at": endedStr, "parent": map[string]any{"kind": "lead", "reply_id": "openlead1"}})
			f.seedArchived(Registration{ReplyID: "subarc001", Project: proj, Agent: true, EndedAt: endedStr}, false, bucket, "closed_subagent", base)

			allIDs := []string{"clihot001", "cliarc001", "leadhot01", "leadarc01", "subhot001", "subarc001"}

			// 1ms before basis + retention: nothing expires.
			f.setNow(base.Add(tc.retention).Add(-time.Millisecond))
			del, err := f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if del != 0 {
				t.Fatalf("before boundary deleted=%d, want 0", del)
			}
			for _, id := range []string{"clihot001", "leadhot01", "subhot001"} {
				if !archiveExists(SessionDir(f.dir, id)) {
					t.Fatalf("hot %s removed before boundary", id)
				}
			}
			for _, id := range []string{"cliarc001", "leadarc01", "subarc001"} {
				if !archiveExists(ArchivedSessionDir(f.dir, bucket, id)) {
					t.Fatalf("archive %s removed before boundary", id)
				}
			}

			// Exactly at basis + retention: the four non-child classes expire.
			// Closed subagents require the strict cutoff (all supplied clocks
			// must precede now-retention), so children wait one millisecond.
			f.setNow(base.Add(tc.retention))
			del, err = f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if del != 4 {
				t.Fatalf("at boundary deleted=%d, want 4 non-child sessions", del)
			}
			for _, id := range []string{"clihot001", "leadhot01"} {
				if archiveExists(SessionDir(f.dir, id)) {
					t.Fatalf("hot %s survived past boundary", id)
				}
				if _, ok := f.idx.PeekSession(id); ok {
					t.Fatalf("hot %s still present in Index", id)
				}
			}
			for _, id := range []string{"cliarc001", "leadarc01"} {
				if archiveExists(ArchivedSessionDir(f.dir, bucket, id)) {
					t.Fatalf("archive %s survived past boundary", id)
				}
			}
			for _, id := range []string{"subhot001", "subarc001"} {
				if !archiveExists(SessionDir(f.dir, id)) && id == "subhot001" {
					t.Fatalf("hot child %s expired at strict cutoff boundary", id)
				}
				if !archiveExists(ArchivedSessionDir(f.dir, bucket, id)) && id == "subarc001" {
					t.Fatalf("archived child %s expired at strict cutoff boundary", id)
				}
			}
			rows, err := f.meta.CatalogGet(ctx, allIDs)
			shadowOK(t, err)
			if len(rows) != 2 || rows["subhot001"].ReplyID == "" || rows["subarc001"].ReplyID == "" {
				t.Fatalf("child catalog rows at boundary = %+v, want both children", rows)
			}
			if !f.rt.hasForgotClosed("leadhot01") {
				t.Fatalf("lead owner cleanup not invoked for retired hot lead: %v", f.rt.forgotIDs)
			}
			if !f.rt.hasExpiredArchived("leadarc01") {
				t.Fatalf("ExpireArchived not invoked for archived retired lead: %v", f.rt.expiredIDs)
			}
			if f.daemon.sessionLabel("leadhot01") != "" {
				t.Fatal("hot lead label survived expiry")
			}

			// One millisecond past the strict cutoff, the two children expire.
			f.setNow(base.Add(tc.retention).Add(time.Millisecond))
			del, err = f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if del != 2 {
				t.Fatalf("past strict cutoff deleted=%d, want 2 closed subagents", del)
			}
			for _, id := range []string{"clihot001", "leadhot01", "subhot001"} {
				if archiveExists(SessionDir(f.dir, id)) {
					t.Fatalf("hot %s survived past strict cutoff", id)
				}
				if _, ok := f.idx.PeekSession(id); ok {
					t.Fatalf("hot %s still present in Index", id)
				}
			}
			for _, id := range []string{"cliarc001", "leadarc01", "subarc001"} {
				if archiveExists(ArchivedSessionDir(f.dir, bucket, id)) {
					t.Fatalf("archive %s survived past strict cutoff", id)
				}
			}
			for _, id := range allIDs {
				if archiveExists(f.arch.expiringDir(id)) {
					t.Fatalf("trash dir for %s remained", id)
				}
			}
			rows, err = f.meta.CatalogGet(ctx, allIDs)
			shadowOK(t, err)
			if len(rows) != 0 {
				t.Fatalf("catalog rows survived expiry: %+v", rows)
			}
			marks, err := f.meta.ExpiryMarks(ctx, 64)
			shadowOK(t, err)
			if len(marks) != 0 {
				t.Fatalf("expiry marks survived ExpireCommit: %+v", marks)
			}
			if !f.rt.hasExpiredArchived("subarc001") {
				t.Fatalf("ExpireArchived not invoked for archived child: %v", f.rt.expiredIDs)
			}
			if f.rt.hasKnownFact("subhot001") || f.rt.hasRecordSnapshot("subhot001") {
				t.Fatal("hot child runtime proof survived successful planner cleanup")
			}
			if _, found, err := f.meta.Record(ctx, "subhot001"); err != nil || found {
				t.Fatalf("SQLite record for hot child survived: found=%v err=%v", found, err)
			}
			for _, id := range []string{"leadhot01", "leadarc01", "subhot001", "subarc001"} {
				if _, found, err := f.meta.Record(ctx, id); err != nil || found {
					t.Fatalf("SQLite record for %s survived: found=%v err=%v", id, found, err)
				}
			}
		})
	}
}

func TestArchiveExpiryPermanenceAndConcurrentRevival(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	now := old.Add(400 * 24 * time.Hour)
	f := newExpiryFixture(t, now, RegistryRetention)
	ctx := context.Background()
	proj := filepath.Join(f.dir, "ws")
	bucket := "20250101"
	oldStr := old.Format(time.RFC3339)

	// Whiteboard directory must never be touched.
	wbFile := filepath.Join(f.dir, "whiteboards", "wb001", "board.json")
	shadowOK(t, os.MkdirAll(filepath.Dir(wbFile), 0o755))
	shadowOK(t, os.WriteFile(wbFile, []byte(`{"id":"wb001"}`), 0o600))

	// 1. Active hosted lead (even with a poisoned catalog expiry row).
	f.rt.facts["leadactive"] = ArchiveRuntimeFacts{Known: true, Lead: true, Resident: true}
	f.rt.records["leadactive"] = AgentRecordSnapshot{ReplyID: "leadactive", Lead: true, Backend: "claude"}
	f.seedHot(Registration{ReplyID: "leadactive", Project: proj, Hosted: true, HeartbeatAt: now.Format(time.RFC3339)}, "retired_lead", old)

	// 2. Asleep / parked hosted lead.
	f.rt.facts["leadasleep"] = ArchiveRuntimeFacts{Known: true, Lead: true, Parked: true}
	f.rt.records["leadasleep"] = AgentRecordSnapshot{ReplyID: "leadasleep", Lead: true, Backend: "claude"}
	f.seedHot(Registration{ReplyID: "leadasleep", Project: proj, Hosted: true, RegisteredAt: oldStr}, "retired_lead", old)

	// 3. Stopped hosted lead (not retired).
	f.rt.facts["leadstop01"] = ArchiveRuntimeFacts{Known: true, Lead: true}
	f.rt.records["leadstop01"] = AgentRecordSnapshot{ReplyID: "leadstop01", Lead: true, Backend: "claude"}
	f.seedHot(Registration{ReplyID: "leadstop01", Project: proj, Hosted: true, HostStopped: true, RegisteredAt: oldStr}, "retired_lead", old)

	// 4. Archived non-retired lead (even if registration.json had a stale EndedAt).
	f.putSQLiteRecord("leadarch01", proj, map[string]any{"reply_id": "leadarch01", "lead": true, "backend": "claude"})
	f.seedArchived(Registration{ReplyID: "leadarch01", Project: proj, Hosted: true, EndedAt: oldStr}, true, bucket, "retired_lead", old)

	// 5. Retained Pi history (retired in both hot and archive).
	f.rt.facts["pihot00001"] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: true, Retired: true, EndedAt: old}
	f.rt.records["pihot00001"] = AgentRecordSnapshot{ReplyID: "pihot00001", Lead: true, Backend: "pi", ClosedAt: oldStr}
	f.seedHot(Registration{ReplyID: "pihot00001", Project: proj, Harness: "pi", Hosted: true, EndedAt: oldStr}, "retired_lead", old)

	f.putSQLiteRecord("piarc00001", proj, map[string]any{"reply_id": "piarc00001", "lead": true, "backend": "pi", "closed_at": oldStr})
	f.seedArchived(Registration{ReplyID: "piarc00001", Project: proj, Harness: "pi", Hosted: true, EndedAt: oldStr}, false, bucket, "retired_lead", old)

	// 6. Companion and support sessions.
	f.rt.facts["comp000001"] = ArchiveRuntimeFacts{Known: true, Lead: true, CompanionRole: "companion", Closed: true, Retired: true, EndedAt: old}
	f.rt.records["comp000001"] = AgentRecordSnapshot{ReplyID: "comp000001", Lead: true, CompanionRole: "companion", Backend: "claude", ClosedAt: oldStr}
	f.seedHot(Registration{ReplyID: "comp000001", Project: proj, Hosted: true, EndedAt: oldStr}, "retired_lead", old)

	f.rt.supportIDs = []string{"supp000001"}
	f.seedHot(Registration{ReplyID: "supp000001", Project: proj, EndedAt: oldStr}, "ended_cli", old)

	// 7. Uncertain records: hosted without runtime, agent without runtime, corrupt JSON, conflict.
	f.seedHot(Registration{ReplyID: "unchost001", Project: proj, Hosted: true, EndedAt: oldStr}, "retired_lead", old)
	f.seedHot(Registration{ReplyID: "uncagnt001", Project: proj, Agent: true, EndedAt: oldStr}, "closed_subagent", old)
	f.seedHot(Registration{ReplyID: "unccorr001", Project: proj, EndedAt: oldStr}, "ended_cli", old)
	shadowOK(t, os.WriteFile(RegistrationPath(f.dir, "unccorr001"), []byte("{not-json"), 0o600))
	f.seedHot(Registration{ReplyID: "conflct001", Project: proj, EndedAt: oldStr}, "ended_cli", old)
	shadowOK(t, f.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{
		ReplyID: "conflct001", Location: wsmeta.ArchiveConflict, BucketDate: bucket, ExpiryClass: "ended_cli", ExpiryBasisAt: old.UnixMilli(),
	}}, nil))

	// 8. Concurrent revival guards:
	// (a) Registration refreshed to live on disk between scan and lock.
	f.seedHot(Registration{ReplyID: "revlive001", Project: proj, EndedAt: oldStr}, "ended_cli", old)
	shadowOK(t, WriteRegistration(f.dir, Registration{ReplyID: "revlive001", Project: proj, HeartbeatAt: now.Format(time.RFC3339)}))

	// (b) Promoted within 24h cooldown.
	f.seedHot(Registration{ReplyID: "revprom001", Project: proj, EndedAt: oldStr}, "ended_cli", old)
	shadowOK(t, f.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{
		ReplyID: "revprom001", Location: wsmeta.ArchiveHot, ExpiryClass: "ended_cli", ExpiryBasisAt: old.UnixMilli(), PromotedAt: now.Add(-time.Hour).UnixMilli(),
	}}, nil))

	// (c) Recent admission cooldown.
	f.seedHot(Registration{ReplyID: "revadm0001", Project: proj, EndedAt: oldStr}, "ended_cli", old)
	f.arch.admissions.Store("revadm0001", now)

	// (d) Registration lock currently held by another writer.
	f.seedHot(Registration{ReplyID: "revlock001", Project: proj, EndedAt: oldStr}, "ended_cli", old)
	unlockReg, locked, err := TryLockRegistration(f.dir, "revlock001")
	shadowOK(t, err)
	if !locked {
		t.Fatal("failed to acquire test registration lock")
	}
	defer unlockReg()

	// (e) Archive row that also has a hot copy present.
	f.seedArchived(Registration{ReplyID: "archhot001", Project: proj, EndedAt: oldStr}, false, bucket, "ended_cli", old)
	shadowOK(t, WriteRegistration(f.dir, Registration{ReplyID: "archhot001", Project: proj, EndedAt: oldStr}))

	for pass := 0; pass < 2; pass++ {
		del, err := f.arch.expiryPass(ctx)
		shadowOK(t, err)
		if del != 0 {
			t.Fatalf("pass %d deleted=%d, want 0", pass, del)
		}
	}

	hotSurvivors := []string{
		"leadactive", "leadasleep", "leadstop01", "pihot00001", "comp000001", "supp000001",
		"unchost001", "uncagnt001", "unccorr001", "conflct001",
		"revlive001", "revprom001", "revadm0001", "revlock001", "archhot001",
	}
	for _, id := range hotSurvivors {
		if !archiveExists(SessionDir(f.dir, id)) {
			t.Fatalf("hot survivor %s was deleted", id)
		}
	}
	for _, id := range []string{"leadarch01", "piarc00001", "archhot001"} {
		if !archiveExists(ArchivedSessionDir(f.dir, bucket, id)) {
			t.Fatalf("archive survivor %s was deleted", id)
		}
	}
	if _, err := os.Stat(wbFile); err != nil {
		t.Fatalf("whiteboard file touched: %v", err)
	}
}

func TestArchiveExpiryBudgets7515CadenceSingleFlightAndNoIndexSessions(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	now := old.Add(RegistryRetention + 24*time.Hour)
	f := newExpiryFixture(t, now, RegistryRetention)
	ctx := context.Background()
	proj := filepath.Join(f.dir, "ws")
	bucket := "20250101"

	const total = 7515
	// Create real backing dirs for the oldest 40 archived CLI candidates so the
	// first two passes can exercise full delete budgets without writing 7,515 dirs.
	const realDirs = 40
	rows := make([]wsmeta.CatalogRow, 0, total)
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("bulk%05d", i)
		basis := old.Add(time.Duration(i) * time.Second)
		reg := Registration{ReplyID: id, Project: proj, Harness: "claude", EndedAt: basis.Format(time.RFC3339)}
		raw, _ := json.Marshal(Session{Registration: reg})
		if i < realDirs {
			p := ArchivedSessionDir(f.dir, bucket, id)
			shadowOK(t, os.MkdirAll(p, 0o755))
			regRaw, _ := json.Marshal(reg)
			shadowOK(t, os.WriteFile(filepath.Join(p, registrationFileName), regRaw, 0o600))
		}
		rows = append(rows, wsmeta.CatalogRow{
			ReplyID:         id,
			Location:        wsmeta.ArchiveArchived,
			BucketDate:      bucket,
			ArchiveActivity: basis.UnixMilli(),
			DateSource:      "test",
			Tier:            2,
			ExpiryClass:     "ended_cli",
			ExpiryBasisAt:   basis.UnixMilli(),
			RowJSON:         raw,
			UpdatedAt:       now.UnixMilli(),
		})
	}
	// Batch insert in chunks of 500.
	for start := 0; start < len(rows); start += 500 {
		end := min(start+500, len(rows))
		shadowOK(t, f.meta.CatalogPutBatch(ctx, rows[start:end], nil))
	}

	f.idx.sessionsCalls.Store(0)
	del, err := f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del != archiveExpiryDelBudget {
		t.Fatalf("pass 1 deleted=%d, want %d", del, archiveExpiryDelBudget)
	}
	if read := f.arch.expiryCandidatesRead.Load(); read <= 0 || read > archiveExpiryScanBudget {
		t.Fatalf("pass 1 candidatesRead=%d, want 1..%d", read, archiveExpiryScanBudget)
	}
	if facts := f.arch.expiryFactsCollected.Load(); facts <= 0 || facts > archiveExpiryScanBudget {
		t.Fatalf("pass 1 factsCollected=%d, want 1..%d", facts, archiveExpiryScanBudget)
	}
	if calls := f.idx.sessionsCalls.Load(); calls != 0 {
		t.Fatalf("Index.Sessions() called %d times during expiryPass, want 0", calls)
	}

	// Single-flight: block inside rename on pass 2 and prove a concurrent
	// expiryPass returns (0, nil) immediately without overlapping.
	entered := make(chan struct{})
	release := make(chan struct{})
	var blockOnce sync.Once
	origRename := f.arch.rename
	f.arch.rename = func(src, dst string) error {
		blockOnce.Do(func() {
			close(entered)
			<-release
		})
		return origRename(src, dst)
	}
	pass2Done := make(chan int, 1)
	go func() {
		n, err := f.arch.expiryPass(ctx)
		if err != nil {
			t.Errorf("pass 2 err: %v", err)
		}
		pass2Done <- n
	}()
	wstestutil.WaitSignal(t, "pass 2 entered rename", entered)
	overlapDel, err := f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if overlapDel != 0 {
		t.Fatalf("overlapping expiryPass deleted=%d, want 0", overlapDel)
	}
	close(release)
	if got := waitIntSignal(t, "pass 2 completion", pass2Done); got != archiveExpiryDelBudget {
		t.Fatalf("pass 2 deleted=%d, want %d", got, archiveExpiryDelBudget)
	}
	f.arch.rename = origRename
	if calls := f.idx.sessionsCalls.Load(); calls != 0 {
		t.Fatalf("Index.Sessions() called %d times after pass 2, want 0", calls)
	}

	// 10-minute cadence enforcement in runExpiryLoop with injectable clock & timer.
	loopCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	f.arch.expiryReady = make(chan struct{})
	close(f.arch.expiryReady)
	var timerMu sync.Mutex
	var armedDurations []time.Duration
	var timerChans []chan time.Time
	timerAdded := make(chan struct{}, 16)
	f.arch.expiryAfter = func(d time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		timerMu.Lock()
		armedDurations = append(armedDurations, d)
		timerChans = append(timerChans, ch)
		timerMu.Unlock()
		select {
		case timerAdded <- struct{}{}:
		default:
		}
		return ch
	}
	passDone := make(chan int, 8)
	f.arch.expiryPassDone = func(deleted int, _ error) {
		passDone <- deleted
	}
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		f.arch.runExpiryLoop(loopCtx)
	}()

	// Wait for initial periodic timer arm, then send first nudge -> runs immediately.
	wstestutil.WaitSignal(t, "initial periodic timer armed", timerAdded)
	f.arch.nudgeExpiry()
	if got := waitIntSignal(t, "loop pass 1", passDone); got != realDirs-2*archiveExpiryDelBudget {
		t.Fatalf("loop pass 1 deleted=%d, want %d", got, realDirs-2*archiveExpiryDelBudget)
	}
	// Drain periodic re-arm notification.
	wstestutil.WaitSignal(t, "periodic re-arm after pass 1", timerAdded)

	// Advance clock by only 2 minutes (< 10m) and nudge -> must NOT run pass,
	// must arm a throttled timer for the remaining 8 minutes.
	f.setNow(now.Add(2 * time.Minute))
	f.arch.nudgeExpiry()
	wstestutil.WaitSignal(t, "throttled timer armed for 8m", timerAdded)
	timerMu.Lock()
	lastDur := armedDurations[len(armedDurations)-1]
	throttledCh := timerChans[len(timerChans)-1]
	timerMu.Unlock()
	if lastDur != 8*time.Minute {
		t.Fatalf("throttled timer duration = %v, want 8m", lastDur)
	}
	select {
	case n := <-passDone:
		t.Fatalf("pass ran early during 10m cooldown (deleted=%d)", n)
	default:
	}

	// Advance clock to full 10 minutes and fire the throttled timer -> pass 2 runs.
	f.setNow(now.Add(10 * time.Minute))
	throttledCh <- f.now()
	waitIntSignal(t, "loop pass 2 after 10m", passDone)

	cancel()
	wstestutil.WaitSignal(t, "runExpiryLoop exit", loopDone)
}

func TestArchiveExpiryHeadOfLineUncertainAndPartial(t *testing.T) {
	t.Run("UncertainHead", func(t *testing.T) {
		old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		now := old.Add(RegistryRetention + 24*time.Hour)
		f := newExpiryFixture(t, now, RegistryRetention)
		ctx := context.Background()
		proj := filepath.Join(f.dir, "ws")
		const uncertainCount = 70
		const eligibleCount = 20

		// 70 uncertain hosted rows (unknown runtime) at the oldest timestamps.
		for i := 0; i < uncertainCount; i++ {
			id := fmt.Sprintf("headunc%03d", i)
			basis := old.Add(time.Duration(i) * time.Second)
			f.seedHot(Registration{ReplyID: id, Project: proj, Hosted: true, EndedAt: basis.Format(time.RFC3339)}, "retired_lead", basis)
		}
		// 20 eligible ended_cli rows behind them.
		for i := 0; i < eligibleCount; i++ {
			id := fmt.Sprintf("tailelg%03d", i)
			basis := old.Add(time.Duration(uncertainCount+i) * time.Second)
			f.seedHot(Registration{ReplyID: id, Project: proj, EndedAt: basis.Format(time.RFC3339)}, "ended_cli", basis)
		}

		// Pass 1: scans first 64 uncertain rows, deletes 0, advances cursor past them.
		del1, err := f.arch.expiryPass(ctx)
		shadowOK(t, err)
		if del1 != 0 || f.arch.expiryCursor == nil {
			t.Fatalf("pass 1 del=%d cursor=%+v, want del=0 and non-nil cursor", del1, f.arch.expiryCursor)
		}
		// Pass 2: scans remaining 6 uncertain + eligible rows, deletes 16 (cap).
		del2, err := f.arch.expiryPass(ctx)
		shadowOK(t, err)
		if del2 != archiveExpiryDelBudget {
			t.Fatalf("pass 2 del=%d, want %d", del2, archiveExpiryDelBudget)
		}
		// Pass 3: deletes remaining 4 eligible rows and wraps cursor to nil.
		del3, err := f.arch.expiryPass(ctx)
		shadowOK(t, err)
		if del3 != eligibleCount-archiveExpiryDelBudget {
			t.Fatalf("pass 3 del=%d, want %d", del3, eligibleCount-archiveExpiryDelBudget)
		}
		if f.arch.expiryCursor != nil {
			t.Fatalf("cursor did not wrap to nil after end of range: %+v", f.arch.expiryCursor)
		}
		for i := 0; i < eligibleCount; i++ {
			id := fmt.Sprintf("tailelg%03d", i)
			if archiveExists(SessionDir(f.dir, id)) {
				t.Fatalf("eligible tail row %s did not expire", id)
			}
		}
		for i := 0; i < uncertainCount; i++ {
			id := fmt.Sprintf("headunc%03d", i)
			if !archiveExists(SessionDir(f.dir, id)) {
				t.Fatalf("uncertain head row %s was wrongly deleted", id)
			}
		}
	})

	t.Run("PartialMarksHead", func(t *testing.T) {
		old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		now := old.Add(RegistryRetention + 24*time.Hour)
		f := newExpiryFixture(t, now, RegistryRetention)
		ctx := context.Background()
		proj := filepath.Join(f.dir, "ws")
		const stuckCount = 70

		// 70 stuck partial marks at the head of both ExpiryMarks and CatalogExpiryCandidates.
		for i := 0; i < stuckCount; i++ {
			id := fmt.Sprintf("stuckp%03d", i)
			basis := old.Add(time.Duration(i) * time.Second)
			trash := f.arch.expiringDir(id)
			shadowOK(t, os.MkdirAll(trash, 0o755))
			shadowOK(t, f.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{
				ReplyID: id, Location: wsmeta.ArchiveHot, ExpiryClass: "ended_cli", ExpiryBasisAt: basis.UnixMilli(),
			}}, nil))
			shadowOK(t, f.meta.MarkExpiry(ctx, wsmeta.ExpiryMark{
				ReplyID: id, State: wsmeta.ExpiryPartial, Location: string(wsmeta.ArchiveHot),
				Trash:     filepath.ToSlash(filepath.Join(sessionsExpiringDirName, id)),
				CreatedAt: old.UnixMilli(), UpdatedAt: old.UnixMilli() + int64(i),
			}))
		}
		// 1 recoverable partial mark behind all 70 stuck marks.
		recID := "recpart001"
		shadowOK(t, os.MkdirAll(f.arch.expiringDir(recID), 0o755))
		shadowOK(t, f.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{
			ReplyID: recID, Location: wsmeta.ArchiveHot, ExpiryClass: "ended_cli", ExpiryBasisAt: old.Add(time.Hour).UnixMilli(),
		}}, nil))
		shadowOK(t, f.meta.MarkExpiry(ctx, wsmeta.ExpiryMark{
			ReplyID: recID, State: wsmeta.ExpiryPartial, Location: string(wsmeta.ArchiveHot),
			Trash:     filepath.ToSlash(filepath.Join(sessionsExpiringDirName, recID)),
			CreatedAt: old.UnixMilli(), UpdatedAt: old.UnixMilli() + stuckCount + 10,
		}))

		// 5 eligible catalog candidates behind the 70 stuck rows.
		for i := 0; i < 5; i++ {
			id := fmt.Sprintf("elgbeh%03d", i)
			basis := old.Add(2*time.Hour + time.Duration(i)*time.Second)
			f.seedHot(Registration{ReplyID: id, Project: proj, EndedAt: basis.Format(time.RFC3339)}, "ended_cli", basis)
		}

		f.arch.expiryRemove = func(path string) error {
			if strings.HasPrefix(filepath.Base(path), "stuckp") {
				return errors.New("simulated AV lock")
			}
			return os.RemoveAll(path)
		}

		// Pass 1 rotates 64 stuck marks and advances candidate cursor past 64 stuck catalog rows.
		_, err := f.arch.expiryPass(ctx)
		shadowOK(t, err)
		// Pass 2 reaches recpart001 in ExpiryMarks (rotated ahead!) AND reaches all 5 elgbeh rows behind the remaining 6 stuck catalog rows.
		del2, err := f.arch.expiryPass(ctx)
		shadowOK(t, err)
		if del2 != 6 {
			t.Fatalf("pass 2 deleted=%d, want 6 (1 recoverable partial + 5 eligible behind head)", del2)
		}
		if archiveExists(f.arch.expiringDir(recID)) {
			t.Fatal("recoverable partial mark behind >64 stuck marks was starved")
		}
		for i := 0; i < 5; i++ {
			id := fmt.Sprintf("elgbeh%03d", i)
			if archiveExists(SessionDir(f.dir, id)) {
				t.Fatalf("eligible candidate %s behind >64 stuck marks was starved", id)
			}
		}
	})
}

func TestArchiveExpiryRenameFailureRemoveAllPartialAndRestartResume(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	now := old.Add(RegistryRetention + 24*time.Hour)
	f := newExpiryFixture(t, now, RegistryRetention)
	ctx := context.Background()
	proj := filepath.Join(f.dir, "ws")
	bucket := "20250101"
	oldStr := old.Format(time.RFC3339)

	// 1. Rename failure leaves session untouched and clears pending mark.
	f.seedHot(Registration{ReplyID: "renfail01", Project: proj, EndedAt: oldStr}, "ended_cli", old)
	f.arch.rename = func(src, dst string) error {
		return errors.New("injected rename failure")
	}
	del, err := f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del != 0 {
		t.Fatalf("rename failure deleted=%d, want 0", del)
	}
	if !archiveExists(SessionDir(f.dir, "renfail01")) {
		t.Fatal("session dir missing after rename failure")
	}
	if _, err := ReadRegistrationFresh(f.dir, "renfail01"); err != nil {
		t.Fatalf("registration unreadable after rename failure: %v", err)
	}
	marked, err := f.meta.ExpiryMarked(ctx, []string{"renfail01"})
	shadowOK(t, err)
	if len(marked) != 0 {
		t.Fatalf("pending mark not cleared after rename failure: %+v", marked)
	}
	// Restore rename and verify next pass expires it cleanly.
	f.arch.rename = os.Rename
	del, err = f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del != 1 || archiveExists(SessionDir(f.dir, "renfail01")) {
		t.Fatalf("retry after rename recovery failed: del=%d", del)
	}

	// 2. RemoveAll failure leaves ExpiryPartial mark, never revived by Resolve/Promote/repair/reconcile, retried first next pass.
	f.seedHot(Registration{ReplyID: "parthot01", Project: proj, EndedAt: oldStr}, "ended_cli", old)
	f.seedArchived(Registration{ReplyID: "partarc01", Project: proj, EndedAt: oldStr}, false, bucket, "ended_cli", old)
	f.arch.expiryRemove = func(string) error { return errors.New("injected RemoveAll failure") }
	del, err = f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del != 0 {
		t.Fatalf("RemoveAll failure reported deleted=%d, want 0", del)
	}
	marked, err = f.meta.ExpiryMarked(ctx, []string{"parthot01", "partarc01"})
	shadowOK(t, err)
	for _, id := range []string{"parthot01", "partarc01"} {
		m, ok := marked[id]
		if !ok || m.State != wsmeta.ExpiryPartial {
			t.Fatalf("%s mark = %+v (ok=%v), want partial", id, m, ok)
		}
		if !archiveExists(f.arch.expiringDir(id)) {
			t.Fatalf("%s missing from sessions-expiring/", id)
		}
		if _, _, found := f.arch.Resolve(id); found {
			t.Fatalf("Resolve(%s) returned found for expiry-marked session", id)
		}
		if _, found := f.arch.ResolveCopy(id); found {
			t.Fatalf("ResolveCopy(%s) returned found for expiry-marked session", id)
		}
	}
	if promoted, err := f.arch.Promote(ctx, "partarc01"); promoted || !errors.Is(err, ErrArchiveMissing) {
		t.Fatalf("Promote(partarc01) = (%v, %v), want (false, ErrArchiveMissing)", promoted, err)
	}
	// Run repairStep and reconcile: neither may revive or mark missing.
	shadowOK(t, f.meta.RequestArchiveRepair(ctx))
	shadowOK(t, f.arch.repairStep(ctx))
	shadowOK(t, f.arch.reconcile(ctx, nil))
	rows, err := f.meta.CatalogGet(ctx, []string{"parthot01", "partarc01"})
	shadowOK(t, err)
	for _, id := range []string{"parthot01", "partarc01"} {
		if rows[id].Location == wsmeta.ArchiveMissing {
			t.Fatalf("expiry-marked %s was wrongly marked ArchiveMissing", id)
		}
	}

	// Clear RemoveAll fault and record removal order to prove partial marks retry FIRST before new candidates.
	var removeOrder []string
	f.arch.expiryRemove = func(path string) error {
		removeOrder = append(removeOrder, filepath.Base(path))
		return os.RemoveAll(path)
	}
	f.seedHot(Registration{ReplyID: "newcand01", Project: proj, EndedAt: oldStr}, "ended_cli", old)
	del, err = f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del != 3 {
		t.Fatalf("recovery pass deleted=%d, want 3", del)
	}
	if len(removeOrder) != 3 || removeOrder[2] != "newcand01" {
		t.Fatalf("partial marks were not retried before new candidates: order=%v", removeOrder)
	}
	rows, err = f.meta.CatalogGet(ctx, []string{"parthot01", "partarc01", "newcand01"})
	shadowOK(t, err)
	if len(rows) != 0 {
		t.Fatalf("catalog rows remained after partial recovery: %+v", rows)
	}

	// 3. Cancellation mid-pass & daemon restart resume from durable journal.
	f.seedHot(Registration{ReplyID: "cancel001", Project: proj, EndedAt: oldStr}, "ended_cli", old)
	f.seedHot(Registration{ReplyID: "cancel002", Project: proj, EndedAt: oldStr}, "ended_cli", old.Add(time.Second))
	passCtx, cancelPass := context.WithCancel(ctx)
	f.arch.expiryRemove = func(path string) error {
		cancelPass()
		return errors.New("canceled mid-remove")
	}
	_, _ = f.arch.expiryPass(passCtx)
	marked, err = f.meta.ExpiryMarked(ctx, []string{"cancel001"})
	shadowOK(t, err)
	if len(marked) != 1 || !archiveExists(f.arch.expiringDir("cancel001")) {
		t.Fatalf("cancel001 journal state lost on mid-pass cancel: marked=%+v", marked)
	}

	// Simulate daemon restart with a fresh sessionArchive over the same store.
	idx2 := NewIndex(IndexOptions{Dir: f.dir, Source: newFakeSource(), Log: io.Discard, SessionIndex: f.meta, Now: f.now})
	t.Cleanup(idx2.Close)
	d2 := &Daemon{
		dir:               f.dir,
		meta:              f.meta,
		index:             idx2,
		layout:            openRailLayoutStoreFromMeta(f.dir, f.meta, nil),
		agents:            f.rt,
		archiveRuntime:    f.rt,
		registryRetention: RegistryRetention,
		log:               io.Discard,
		labels:            map[string]string{},
		ackChecks:         map[string]ackCheckRecord{},
		hiring:            map[string]HiringMetadata{},
		stop:              make(chan struct{}),
	}
	restarted := newSessionArchive(d2)
	restarted.now = f.now
	// Mark migration + backfill complete so startup proceeds straight to journal resume.
	shadowOK(t, f.meta.CatalogPutBatch(ctx, nil, &wsmeta.ArchiveMigration{Classified: true, Complete: true}))
	shadowOK(t, f.meta.CatalogPutHot(ctx, nil, nil, nil, &wsmeta.HotBackfill{Version: archiveBackfillVersion, Complete: true}))
	resumed := make(chan int, 4)
	restarted.expiryPassDone = func(deleted int, _ error) {
		resumed <- deleted
	}
	runCtx, stopRestarted := context.WithCancel(ctx)
	shadowOK(t, restarted.start(runCtx))
	defer func() {
		stopRestarted()
		if restarted.workerDone != nil {
			<-restarted.workerDone
		}
	}()

	got := waitIntSignal(t, "restarted daemon resumed expiry journal", resumed)
	if got < 1 {
		t.Fatalf("restarted journal resume deleted=%d, want >= 1", got)
	}
	if archiveExists(f.arch.expiringDir("cancel001")) {
		t.Fatal("cancel001 trash dir survived restart resume")
	}
	if rem, err := f.meta.ExpiryMarked(ctx, []string{"cancel001"}); err != nil || len(rem) != 0 {
		t.Fatalf("cancel001 mark survived restart resume: %+v err=%v", rem, err)
	}
}

func TestArchiveExpiryGroupConsistency(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	now := old.Add(RegistryRetention + 24*time.Hour)
	f := newExpiryFixture(t, now, RegistryRetention)
	ctx := context.Background()
	proj := filepath.Join(f.dir, "ws")
	oldStr := old.Format(time.RFC3339)

	// Group A: retired lead (older basis so lead is scanned first) + closed child,
	// both past retention -> both expire together as one consistent group.
	f.rt.facts["galead001"] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: true, Retired: true, EndedAt: old}
	f.rt.records["galead001"] = AgentRecordSnapshot{ReplyID: "galead001", Lead: true, Backend: "claude", ClosedAt: oldStr}
	f.rt.facts["gachld001"] = ArchiveRuntimeFacts{Known: true, Parent: "galead001", Closed: true, Retired: true, EndedAt: old.Add(time.Minute)}
	f.rt.records["gachld001"] = AgentRecordSnapshot{ReplyID: "gachld001", Backend: "claude", ClosedAt: old.Add(time.Minute).Format(time.RFC3339), Parent: &AgentRecordParent{Kind: "lead", ReplyID: "galead001"}}
	f.rt.children["galead001"] = []string{"gachld001"}
	f.putSQLiteRecord("galead001", proj, map[string]any{"reply_id": "galead001", "lead": true, "backend": "claude", "closed_at": oldStr})
	f.putSQLiteRecord("gachld001", proj, map[string]any{"reply_id": "gachld001", "backend": "claude", "closed_at": old.Add(time.Minute).Format(time.RFC3339), "parent": map[string]any{"kind": "lead", "reply_id": "galead001"}})
	f.seedHot(Registration{ReplyID: "galead001", Project: proj, Hosted: true, EndedAt: oldStr}, "retired_lead", old)
	f.seedHot(Registration{ReplyID: "gachld001", Project: proj, Agent: true, EndedAt: old.Add(time.Minute).Format(time.RFC3339)}, "closed_subagent", old.Add(time.Minute))

	// Group B: retired lead past retention + live child -> whole group skipped.
	f.rt.facts["gblead001"] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: true, Retired: true, EndedAt: old}
	f.rt.records["gblead001"] = AgentRecordSnapshot{ReplyID: "gblead001", Lead: true, Backend: "claude", ClosedAt: oldStr}
	f.rt.facts["gbchld001"] = ArchiveRuntimeFacts{Known: true, Parent: "gblead001", Resident: true}
	f.rt.records["gbchld001"] = AgentRecordSnapshot{ReplyID: "gbchld001", Backend: "claude", ClosedAt: oldStr, Parent: &AgentRecordParent{Kind: "lead", ReplyID: "gblead001"}}
	f.rt.children["gblead001"] = []string{"gbchld001"}
	f.putSQLiteRecord("gblead001", proj, map[string]any{"reply_id": "gblead001", "lead": true, "backend": "claude", "closed_at": oldStr})
	f.putSQLiteRecord("gbchld001", proj, map[string]any{"reply_id": "gbchld001", "backend": "claude", "closed_at": oldStr, "parent": map[string]any{"kind": "lead", "reply_id": "gblead001"}})
	f.seedHot(Registration{ReplyID: "gblead001", Project: proj, Hosted: true, EndedAt: oldStr}, "retired_lead", old)
	f.seedHot(Registration{ReplyID: "gbchld001", Project: proj, Agent: true, HeartbeatAt: now.Format(time.RFC3339)}, "", now)

	// Group C: active parent lead + closed subagent past retention -> child expires, parent survives.
	f.rt.facts["gclead001"] = ArchiveRuntimeFacts{Known: true, Lead: true, Resident: true}
	f.rt.records["gclead001"] = AgentRecordSnapshot{ReplyID: "gclead001", Lead: true, Backend: "claude"}
	f.rt.facts["gcchld001"] = ArchiveRuntimeFacts{Known: true, Parent: "gclead001", Closed: true, Retired: true, EndedAt: old}
	f.rt.records["gcchld001"] = AgentRecordSnapshot{ReplyID: "gcchld001", Backend: "claude", ClosedAt: oldStr, Parent: &AgentRecordParent{Kind: "lead", ReplyID: "gclead001"}}
	f.rt.children["gclead001"] = []string{"gcchld001"}
	// Even if a runtime returns parent as a relation, child expiry must not pull in or abort on parentLink.
	f.rt.children["gcchld001"] = []string{"gclead001"}
	f.putSQLiteRecord("gclead001", proj, map[string]any{"reply_id": "gclead001", "lead": true, "backend": "claude"})
	f.putSQLiteRecord("gcchld001", proj, map[string]any{"reply_id": "gcchld001", "backend": "claude", "closed_at": oldStr, "parent": map[string]any{"kind": "lead", "reply_id": "gclead001"}})
	f.seedHot(Registration{ReplyID: "gclead001", Project: proj, Hosted: true, HeartbeatAt: now.Format(time.RFC3339)}, "", now)
	f.seedHot(Registration{ReplyID: "gcchld001", Project: proj, Agent: true, EndedAt: oldStr}, "closed_subagent", old)

	del, err := f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del != 3 {
		t.Fatalf("group pass deleted=%d, want 3 (galead001 + gachld001 + gcchld001)", del)
	}
	for _, gone := range []string{"galead001", "gachld001", "gcchld001"} {
		if archiveExists(SessionDir(f.dir, gone)) {
			t.Fatalf("%s should have expired", gone)
		}
	}
	for _, kept := range []string{"gblead001", "gbchld001", "gclead001"} {
		if !archiveExists(SessionDir(f.dir, kept)) {
			t.Fatalf("%s should have survived", kept)
		}
	}
	// Planner sees child IDs only; the archive owner still forgets the hot lead.
	for _, lead := range []string{"galead001", "gblead001", "gclead001"} {
		if f.rt.plannedContains(lead) {
			t.Fatalf("child GC planner received lead ID %s", lead)
		}
	}
	if !f.rt.hasForgotClosed("galead001") {
		t.Fatalf("closed lead owner cleanup missing: %v", f.rt.forgotIDs)
	}
	if f.rt.hasKnownFact("galead001") || f.rt.hasRecordSnapshot("galead001") {
		t.Fatal("forgotten lead retained runtime state")
	}
	if f.rt.hasKnownFact("gachld001") || f.rt.hasKnownFact("gcchld001") {
		t.Fatal("expired child retained runtime facts after planner cleanup")
	}
	if f.rt.hasForgotClosed("gclead001") || !f.rt.hasKnownFact("gclead001") {
		t.Fatal("live parent lead lost or was cleaned by child expiry")
	}
	catalog, err := f.meta.CatalogGet(ctx, []string{"galead001", "gachld001", "gblead001", "gbchld001", "gclead001", "gcchld001"})
	shadowOK(t, err)
	for _, gone := range []string{"galead001", "gachld001", "gcchld001"} {
		if _, ok := catalog[gone]; ok {
			t.Fatalf("expired %s lost catalog release", gone)
		}
		if _, found, err := f.meta.Record(ctx, gone); err != nil || found {
			t.Fatalf("expired %s retained SQLite record: found=%v err=%v", gone, found, err)
		}
	}
	for _, kept := range []string{"gblead001", "gbchld001", "gclead001"} {
		if _, ok := catalog[kept]; !ok {
			t.Fatalf("surviving %s lost catalog proof", kept)
		}
	}
}

func TestArchiveExpiryArchivedDeepDescendants(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	now := old.Add(RegistryRetention + 24*time.Hour)
	f := newExpiryFixture(t, now, RegistryRetention)
	ctx := context.Background()
	proj := filepath.Join(f.dir, "ws")
	bucket := "20250101"
	oldStr := old.Format(time.RFC3339)

	// 1. Archived retired lead -> archived closed child -> live hot grandchild.
	// Lead and child are detached from runner RAM (durable SQLite records only),
	// while ArchiveRelatedIDs still exposes the parent->child->grandchild chain.
	f.putSQLiteRecord("arclead01", proj, map[string]any{"reply_id": "arclead01", "lead": true, "backend": "claude", "closed_at": oldStr})
	f.seedArchived(Registration{ReplyID: "arclead01", Project: proj, Hosted: true, EndedAt: oldStr}, false, bucket, "retired_lead", old)
	f.putSQLiteRecord("arcchld01", proj, map[string]any{"reply_id": "arcchld01", "backend": "claude", "closed_at": oldStr, "parent": map[string]any{"kind": "lead", "reply_id": "arclead01"}})
	f.seedArchived(Registration{ReplyID: "arcchld01", Project: proj, Agent: true, EndedAt: oldStr}, false, bucket, "closed_subagent", old.Add(time.Minute))

	f.rt.facts["arcgrnd01"] = ArchiveRuntimeFacts{Known: true, Parent: "arcchld01", Resident: true}
	f.rt.records["arcgrnd01"] = AgentRecordSnapshot{ReplyID: "arcgrnd01", Backend: "claude", Parent: &AgentRecordParent{Kind: "subagent", ReplyID: "arcchld01"}}
	f.seedHot(Registration{ReplyID: "arcgrnd01", Project: proj, Agent: true, HeartbeatAt: now.Format(time.RFC3339)}, "", now)
	f.rt.children["arclead01"] = []string{"arcchld01"}
	f.rt.children["arcchld01"] = []string{"arcgrnd01"}

	// 2. Open lead with an archived closed subagent that still has a live child.
	f.rt.facts["openp0001"] = ArchiveRuntimeFacts{Known: true, Lead: true, Resident: true}
	f.rt.records["openp0001"] = AgentRecordSnapshot{ReplyID: "openp0001", Lead: true, Backend: "claude"}
	f.seedHot(Registration{ReplyID: "openp0001", Project: proj, Hosted: true, HeartbeatAt: now.Format(time.RFC3339)}, "", now)

	f.putSQLiteRecord("arcsub001", proj, map[string]any{"reply_id": "arcsub001", "backend": "claude", "closed_at": oldStr, "parent": map[string]any{"kind": "lead", "reply_id": "openp0001"}})
	f.seedArchived(Registration{ReplyID: "arcsub001", Project: proj, Agent: true, EndedAt: oldStr}, false, bucket, "closed_subagent", old)
	f.rt.facts["sublive01"] = ArchiveRuntimeFacts{Known: true, Parent: "arcsub001", Resident: true}
	f.rt.records["sublive01"] = AgentRecordSnapshot{ReplyID: "sublive01", Backend: "claude", Parent: &AgentRecordParent{Kind: "subagent", ReplyID: "arcsub001"}}
	f.seedHot(Registration{ReplyID: "sublive01", Project: proj, Agent: true, HeartbeatAt: now.Format(time.RFC3339)}, "", now)
	// Include open parent in relations to prove closed subagent skips parentLink while still discovering its own live child.
	f.rt.children["arcsub001"] = []string{"openp0001", "sublive01"}

	// 3. Control: archived closed subagent under open parent with an expired closed child -> both expire, open parent untouched.
	f.putSQLiteRecord("arcsub002", proj, map[string]any{"reply_id": "arcsub002", "backend": "claude", "closed_at": oldStr, "parent": map[string]any{"kind": "lead", "reply_id": "openp0001"}})
	f.seedArchived(Registration{ReplyID: "arcsub002", Project: proj, Agent: true, EndedAt: oldStr}, false, bucket, "closed_subagent", old)
	f.putSQLiteRecord("arcchld02", proj, map[string]any{"reply_id": "arcchld02", "backend": "claude", "closed_at": oldStr, "parent": map[string]any{"kind": "subagent", "reply_id": "arcsub002"}})
	f.seedArchived(Registration{ReplyID: "arcchld02", Project: proj, Agent: true, EndedAt: oldStr}, false, bucket, "closed_subagent", old.Add(time.Minute))
	f.rt.children["arcsub002"] = []string{"openp0001", "arcchld02"}

	del, err := f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del != 2 {
		t.Fatalf("deleted=%d, want 2 (arcsub002 + arcchld02)", del)
	}
	for _, keptArch := range []string{"arclead01", "arcchld01", "arcsub001"} {
		if !archiveExists(ArchivedSessionDir(f.dir, bucket, keptArch)) {
			t.Fatalf("archived %s should have survived due to live descendant", keptArch)
		}
	}
	for _, keptHot := range []string{"arcgrnd01", "openp0001", "sublive01"} {
		if !archiveExists(SessionDir(f.dir, keptHot)) {
			t.Fatalf("hot %s should have survived", keptHot)
		}
	}
	for _, gone := range []string{"arcsub002", "arcchld02"} {
		if archiveExists(ArchivedSessionDir(f.dir, bucket, gone)) {
			t.Fatalf("archived %s should have expired", gone)
		}
		if !f.rt.hasExpiredArchived(gone) {
			t.Fatalf("archived child %s was not released through owner cleanup", gone)
		}
		if _, found, err := f.meta.Record(ctx, gone); err != nil || found {
			t.Fatalf("expired archived %s retained SQLite record: found=%v err=%v", gone, found, err)
		}
	}
	for _, kept := range []string{"arclead01", "arcchld01", "arcsub001"} {
		if f.rt.hasExpiredArchived(kept) {
			t.Fatalf("surviving archived %s was expired", kept)
		}
	}
}

func TestArchiveExpiryReconcileFailureRotatesPartialMark(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	now := old.Add(RegistryRetention + 24*time.Hour)
	f := newExpiryFixture(t, now, RegistryRetention)
	ctx := context.Background()
	bucket := "20250101"

	// Seed 65 partial marks at the same UpdatedAt (frozen clock), where the head
	// 64 ("busyp000".."busyp063") fail in ExpireArchived (reconcileExpiredOwner)
	// and the 65th ("zzzzrec01") sorts behind them by reply_id.
	const busyCount = 64
	for i := 0; i < busyCount; i++ {
		id := fmt.Sprintf("busyp%03d", i)
		shadowOK(t, os.MkdirAll(f.arch.expiringDir(id), 0o755))
		f.rt.expireErr[id] = ErrArchiveBusy
		f.rt.facts[id] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: true, Retired: true, EndedAt: old}
		shadowOK(t, f.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{
			ReplyID: id, Location: wsmeta.ArchiveArchived, BucketDate: bucket, ExpiryClass: "retired_lead", ExpiryBasisAt: old.Add(time.Duration(i) * time.Second).UnixMilli(),
		}}, nil))
		shadowOK(t, f.meta.MarkExpiry(ctx, wsmeta.ExpiryMark{
			ReplyID:   id,
			State:     wsmeta.ExpiryPartial,
			Location:  string(wsmeta.ArchiveArchived),
			Trash:     filepath.ToSlash(filepath.Join(sessionsExpiringDirName, id)),
			CreatedAt: old.UnixMilli(),
			UpdatedAt: now.UnixMilli(),
		}))
	}
	recID := "zzzzrec01"
	shadowOK(t, os.MkdirAll(f.arch.expiringDir(recID), 0o755))
	f.rt.facts[recID] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: true, Retired: true, EndedAt: old}
	shadowOK(t, f.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{
		ReplyID: recID, Location: wsmeta.ArchiveArchived, BucketDate: bucket, ExpiryClass: "retired_lead", ExpiryBasisAt: old.Add(time.Hour).UnixMilli(),
	}}, nil))
	shadowOK(t, f.meta.MarkExpiry(ctx, wsmeta.ExpiryMark{
		ReplyID:   recID,
		State:     wsmeta.ExpiryPartial,
		Location:  string(wsmeta.ArchiveArchived),
		Trash:     filepath.ToSlash(filepath.Join(sessionsExpiringDirName, recID)),
		CreatedAt: old.UnixMilli(),
		UpdatedAt: now.UnixMilli(),
	}))

	// Pass 1 (frozen clock!): 64 busy marks fail in reconcileExpiredOwner and
	// rotate to updated_at = mark.UpdatedAt+1 (> zzzzrec01.UpdatedAt).
	del1, err := f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del1 != 0 {
		t.Fatalf("pass 1 deleted=%d, want 0", del1)
	}
	marks, err := f.meta.ExpiryMarked(ctx, []string{"busyp000"})
	shadowOK(t, err)
	if m := marks["busyp000"]; m.State != wsmeta.ExpiryPartial || m.UpdatedAt <= now.UnixMilli() {
		t.Fatalf("busyp000 mark not rotated: %+v", m)
	}

	// Pass 2: zzzzrec01 is now at the head of ExpiryMarks and expires cleanly!
	del2, err := f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del2 != 1 {
		t.Fatalf("pass 2 deleted=%d, want 1", del2)
	}
	if archiveExists(f.arch.expiringDir(recID)) {
		t.Fatal("recoverable partial mark behind busy reconcile marks was starved")
	}
}

func TestArchiveExpiryPostMigrationEndedCLIUnderHotTarget(t *testing.T) {
	t0 := time.Date(2026, 1, 10, 8, 0, 0, 0, time.UTC)
	f := newExpiryFixture(t, t0, RegistryRetention)
	ctx := context.Background()
	proj := t.TempDir()

	// Mark migration and backfill complete with hot count well under 500.
	shadowOK(t, f.meta.CatalogPutBatch(ctx, nil, &wsmeta.ArchiveMigration{Classified: true, Complete: true}))
	shadowOK(t, f.meta.CatalogPutHot(ctx, nil, nil, nil, &wsmeta.HotBackfill{Version: archiveBackfillVersion, Complete: true}))
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("livecli%02d", i)
		shadowOK(t, WriteRegistration(f.dir, Registration{ReplyID: id, Project: proj, HeartbeatAt: t0.Format(time.RFC3339)}))
		f.idx.RefreshSession(id)
	}
	f.idx.Settle()

	// Register a brand-new standalone CLI after migration and end it.
	const id = "postmig01"
	shadowOK(t, WriteRegistration(f.dir, Registration{ReplyID: id, Project: proj, RegisteredAt: t0.Add(-time.Hour).Format(time.RFC3339), EndedAt: t0.Format(time.RFC3339)}))
	f.idx.RefreshSession(id)
	f.idx.Settle()
	f.arch.notifyArchive(id)
	_, _, err := f.arch.upkeepStep(ctx)
	shadowOK(t, err)

	rows, err := f.meta.CatalogGet(ctx, []string{id})
	shadowOK(t, err)
	if r := rows[id]; r.Location != wsmeta.ArchiveHot || r.ExpiryClass != "ended_cli" || r.ExpiryBasisAt != t0.UnixMilli() {
		t.Fatalf("post-migration ended CLI catalog row = %+v", r)
	}

	// Not before retention.
	f.setNow(t0.Add(RegistryRetention).Add(-time.Millisecond))
	del, err := f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del != 0 || !archiveExists(SessionDir(f.dir, id)) {
		t.Fatalf("expired too early: del=%d", del)
	}
	// Expires on schedule at basis + retention.
	f.setNow(t0.Add(RegistryRetention))
	del, err = f.arch.expiryPass(ctx)
	shadowOK(t, err)
	if del != 1 || archiveExists(SessionDir(f.dir, id)) {
		t.Fatalf("did not expire on schedule: del=%d", del)
	}
}

func TestArchiveExpiryPruneDelegationEnabledVsDisabled(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	now := old.Add(RegistryRetention + 24*time.Hour)
	oldStr := old.Format(time.RFC3339)

	t.Run("ArchiveEnabledNudgesWithoutReadDir", func(t *testing.T) {
		f := newExpiryFixture(t, now, RegistryRetention)
		// Write an expired session directory on disk WITHOUT running expiryLoop.
		// If pruneRegistrationsInMeta called pruneRegistrationsWith (ReadDir sessions/),
		// it would synchronously delete this directory and return 1.
		shadowOK(t, WriteRegistration(f.dir, Registration{ReplyID: "unlisted1", Project: t.TempDir(), EndedAt: oldStr}))

		if n, handled := f.daemon.PruneRegistrationsFor(f.dir, now, RegistryRetention); !handled || n != 0 {
			t.Fatalf("PruneRegistrationsFor = (%d, %v), want (0, true)", n, handled)
		}
		select {
		case <-f.arch.expiryWake:
		default:
			t.Fatal("PruneRegistrationsFor did not send expiry nudge")
		}
		if !archiveExists(SessionDir(f.dir, "unlisted1")) {
			t.Fatal("archive-enabled pruneRegistrationsInMeta synchronously deleted sessions/ entry")
		}

		// Hourly pruneSessionsTick nudges without blocking even when wake is already full.
		if n := f.daemon.pruneSessionsTick(now); n != 0 {
			t.Fatalf("pruneSessionsTick = %d, want 0", n)
		}
		if n := f.daemon.pruneSessionsTick(now); n != 0 {
			t.Fatalf("second non-blocking pruneSessionsTick = %d, want 0", n)
		}
		select {
		case <-f.arch.expiryWake:
		default:
			t.Fatal("pruneSessionsTick did not send expiry nudge")
		}

		// POST /meta/prune also nudges and returns pruned=0.
		f.daemon.endpoint = Endpoint{Token: "tok"}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+MetaPrunePath, strings.NewReader(`{}`))
		req.RemoteAddr = "127.0.0.1:44444"
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		f.daemon.handleMetaPrune(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("handleMetaPrune status = %d body=%s", rec.Code, rec.Body.String())
		}
		var body struct {
			Pruned int `json:"pruned"`
		}
		shadowOK(t, json.Unmarshal(rec.Body.Bytes(), &body))
		if body.Pruned != 0 {
			t.Fatalf("handleMetaPrune pruned=%d, want 0", body.Pruned)
		}
		select {
		case <-f.arch.expiryWake:
		default:
			t.Fatal("handleMetaPrune did not send expiry nudge")
		}
		if !archiveExists(SessionDir(f.dir, "unlisted1")) {
			t.Fatal("handleMetaPrune synchronously deleted sessions/ entry")
		}
	})

	t.Run("ArchiveDisabledKeepsLegacyPrune", func(t *testing.T) {
		dir := t.TempDir()
		shadowOK(t, WriteRegistration(dir, Registration{ReplyID: "legacy001", Project: t.TempDir(), EndedAt: oldStr}))
		d := &Daemon{dir: dir, registryRetention: RegistryRetention, log: io.Discard}
		if n := d.pruneRegistrationsInMeta(now, RegistryRetention); n != 1 {
			t.Fatalf("archive-disabled pruneRegistrationsInMeta = %d, want 1", n)
		}
		if archiveExists(SessionDir(dir, "legacy001")) {
			t.Fatal("archive-disabled prune did not remove expired session")
		}
	})
}

func TestArchiveExpiryRailCountdownParity(t *testing.T) {
	basis := time.Date(2026, 3, 15, 10, 20, 30, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		retention time.Duration
	}{
		{"default180d", RegistryRetention},
		{"custom45d", 45 * 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExpiryFixture(t, basis.Add(24*time.Hour), tc.retention)
			ctx := context.Background()
			proj := t.TempDir()
			basisStr := basis.Format(time.RFC3339)

			// 1. Hot retired lead with normal LastSeen == basis.
			f.rt.facts["parity001"] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: true, Retired: true, EndedAt: basis}
			f.rt.records["parity001"] = AgentRecordSnapshot{ReplyID: "parity001", Lead: true, Backend: "claude", ClosedAt: basisStr}
			shadowOK(t, WriteRegistration(f.dir, Registration{
				ReplyID: "parity001", Project: proj, Harness: "claude", Hosted: true,
				RegisteredAt: basis.Add(-time.Hour).Format(time.RFC3339), EndedAt: basisStr,
			}))

			// 2. Hot ended standalone CLI whose registration lacks timestamps so
			// archiveExpiry falls back to directory mtime; railRow must read its
			// ExpiryBasisAt from the archive RAM hotExpiry cache (not reg.LastSeen()).
			shadowOK(t, WriteRegistration(f.dir, Registration{
				ReplyID: "parity002", Project: proj, Harness: "claude",
			}))
			shadowOK(t, os.Chtimes(SessionDir(f.dir, "parity002"), basis, basis))
			f.idx.RefreshSession("parity001")
			f.idx.RefreshSession("parity002")
			f.idx.Settle()

			// Run hot upkeep to populate catalog ExpiryBasisAt AND RAM hotExpiry cache.
			_, err := f.arch.upkeepIDs(ctx, []string{"parity001", "parity002"}, nil)
			shadowOK(t, err)

			// Build hot rail inputs via railBaseView using O(1) RAM hotExpiryBasis.
			f.daemon.snapshots = &SnapshotCache{}
			f.daemon.entryFiles = newEntryFiles()
			f.daemon.railMsgs = newRailMessages()
			f.daemon.harnesses = testHarnessTraits()
			pr := f.daemon.pages()
			pr.now = f.now
			view := f.daemon.railBaseView(pr)
			found := map[string]RailRow{}
			for i := range view.Workspaces {
				for _, r := range view.Workspaces[i].Ended {
					found[r.ReplyID] = r
				}
			}
			wantDeleteAt := basis.Add(tc.retention).UnixMilli()
			for _, id := range []string{"parity001", "parity002"} {
				row, ok := found[id]
				if !ok {
					t.Fatalf("%s not found in Ended rail section: %+v", id, view.Workspaces)
				}
				if row.DeleteAt != wantDeleteAt {
					t.Fatalf("%s rail DeleteAt=%d, want %d", id, row.DeleteAt, wantDeleteAt)
				}
			}

			// Exact parity check: 1ms before DeleteAt neither expires; at DeleteAt both expire!
			deleteInstant := time.UnixMilli(found["parity001"].DeleteAt)
			f.setNow(deleteInstant.Add(-time.Millisecond))
			del, err := f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if del != 0 {
				t.Fatalf("deleted=%d at DeleteAt-1ms, want 0", del)
			}
			f.setNow(deleteInstant)
			del, err = f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if del != 2 {
				t.Fatalf("deleted=%d at exact DeleteAt, want 2", del)
			}
			if archiveExists(SessionDir(f.dir, "parity001")) || archiveExists(SessionDir(f.dir, "parity002")) {
				t.Fatal("sessions survived past exact rail DeleteAt instant")
			}
		})
	}
}

func TestArchiveExpiryQuarantineInvalidatesRegistrationFallback(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	now := old.Add(RegistryRetention + 24*time.Hour)
	oldStr := old.Format(time.RFC3339)

	t.Run("quarantine_and_marked_archived_or_conflict", func(t *testing.T) {
		f := newExpiryFixture(t, now, RegistryRetention)
		ctx := context.Background()
		proj := filepath.Join(f.dir, "ws")
		bucket := "20250101"

		// Age sessions/ so registrationFallback caches negative DirStamp alongside ArchiveArchived RowJSON.
		sessionsRoot := filepath.Join(f.dir, sessionsDirName)
		shadowOK(t, os.MkdirAll(sessionsRoot, 0o755))
		shadowOK(t, os.Chtimes(sessionsRoot, fallbackAgedTime, fallbackAgedTime))

		const archID = "exparcfb1"
		archReg := Registration{
			SchemaVersion: registrationSchemaVersion,
			ReplyID:       archID,
			Project:       proj,
			Harness:       "claude",
			RegisteredAt:  oldStr,
			EndedAt:       oldStr,
		}
		f.seedArchived(archReg, false, bucket, "ended_cli", old)

		// Warm the fallback cache for both insights (rowJSON) and regular lookups (negative stamp).
		got, err := f.daemon.registrationFallback(archID, true)
		if err != nil || !got.equal(archReg) {
			t.Fatalf("warm registrationFallback(true) = (%+v, %v), want %+v", got, err, archReg)
		}
		if _, err := f.daemon.registrationFallback(archID, false); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("warm registrationFallback(false) err = %v, want os.ErrNotExist", err)
		}
		key := registrationFallbackKey{dir: filepath.Clean(f.dir), id: archID}
		if entry, _, ok := registrationFallbacks.get(key, f.arch); !ok || entry.location != wsmeta.ArchiveArchived || entry.negative.Identity == "" {
			t.Fatalf("pre-quarantine cache = (%+v, cached=%v), want ArchiveArchived with negative stamp", entry, ok)
		}

		// Quarantine via expiryPass while holding ExpiryPartial via removeTrash failure
		// so the catalog row stays in session_archive_catalog.
		f.arch.expiryRemove = func(string) error { return errors.New("injected removeTrash failure") }
		del, err := f.arch.expiryPass(ctx)
		shadowOK(t, err)
		if del != 0 {
			t.Fatalf("removeTrash failure deleted=%d, want 0", del)
		}
		if !archiveExists(f.arch.expiringDir(archID)) {
			t.Fatalf("%s missing from sessions-expiring/", archID)
		}
		marks, err := f.meta.ExpiryMarked(ctx, []string{archID})
		shadowOK(t, err)
		if m, ok := marks[archID]; !ok || m.State != wsmeta.ExpiryPartial {
			t.Fatalf("%s expiry mark = (%+v, ok=%v), want ExpiryPartial", archID, m, ok)
		}
		if rows, err := f.meta.CatalogGet(ctx, []string{archID}); err != nil || rows[archID].Location != wsmeta.ArchiveArchived {
			t.Fatalf("partial-state catalog row = (%+v, %v), want ArchiveArchived", rows, err)
		}

		// Pre-quarantine cached entry must be evicted immediately on quarantine.
		if _, _, ok := registrationFallbacks.get(key, f.arch); ok {
			t.Fatal("quarantine left pre-existing entry in registrationFallbacks")
		}

		// Uncached reads against the marked archived row must return os.ErrNotExist and never store.
		for _, insights := range []bool{true, false} {
			if got, err := f.daemon.registrationFallback(archID, insights); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("quarantined registrationFallback(insights=%v) = (%+v, %v), want os.ErrNotExist", insights, got, err)
			}
			if _, _, ok := registrationFallbacks.get(key, f.arch); ok {
				t.Fatalf("uncached read of expiry-marked session (insights=%v) populated registrationFallbacks", insights)
			}
		}

		// ArchiveConflict rows with an expiry mark must also return os.ErrNotExist without caching.
		const conflictID = "expconf01"
		conflictReg := Registration{
			SchemaVersion: registrationSchemaVersion,
			ReplyID:       conflictID,
			Project:       proj,
			Harness:       "codex",
			RegisteredAt:  oldStr,
			EndedAt:       oldStr,
		}
		conflictRowJSON, err := json.Marshal(Session{Registration: conflictReg, Hidden: true})
		shadowOK(t, err)
		shadowOK(t, f.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{
			ReplyID:         conflictID,
			Location:        wsmeta.ArchiveConflict,
			BucketDate:      bucket,
			ArchiveActivity: old.UnixMilli(),
			DateSource:      "test",
			RowJSON:         conflictRowJSON,
			UpdatedAt:       now.UnixMilli(),
		}}, nil))
		shadowOK(t, f.meta.MarkExpiry(ctx, wsmeta.ExpiryMark{
			ReplyID:   conflictID,
			State:     wsmeta.ExpiryPending,
			Location:  string(wsmeta.ArchiveConflict),
			Trash:     filepath.ToSlash(filepath.Join(sessionsExpiringDirName, conflictID)),
			CreatedAt: now.UnixMilli(),
			UpdatedAt: now.UnixMilli(),
		}))
		conflictKey := registrationFallbackKey{dir: filepath.Clean(f.dir), id: conflictID}
		for _, insights := range []bool{true, false} {
			if got, err := f.daemon.registrationFallback(conflictID, insights); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("marked ArchiveConflict registrationFallback(insights=%v) = (%+v, %v), want os.ErrNotExist", insights, got, err)
			}
			if _, _, ok := registrationFallbacks.get(conflictKey, f.arch); ok {
				t.Fatalf("marked ArchiveConflict (insights=%v) populated registrationFallbacks", insights)
			}
		}
	})

	t.Run("rollback_quarantine_clears_marks_and_invalidates", func(t *testing.T) {
		f := newExpiryFixture(t, now, RegistryRetention)
		ctx := context.Background()
		proj := filepath.Join(f.dir, "ws")
		bucket := "20250101"

		const leadID = "rblead001"
		const chldID = "rbzchld01"
		leadReg := Registration{SchemaVersion: registrationSchemaVersion, ReplyID: leadID, Project: proj, Harness: "claude", Hosted: true, RegisteredAt: oldStr, EndedAt: oldStr}
		chldReg := Registration{SchemaVersion: registrationSchemaVersion, ReplyID: chldID, Project: proj, Harness: "claude", Agent: true, RegisteredAt: oldStr, EndedAt: oldStr}
		f.putSQLiteRecord(leadID, proj, map[string]any{"reply_id": leadID, "lead": true, "backend": "claude", "closed_at": oldStr})
		f.seedArchived(leadReg, false, bucket, "retired_lead", old)
		f.putSQLiteRecord(chldID, proj, map[string]any{"reply_id": chldID, "backend": "claude", "closed_at": oldStr, "parent": map[string]any{"kind": "lead", "reply_id": leadID}})
		f.seedArchived(chldReg, false, bucket, "closed_subagent", old.Add(time.Minute))
		f.rt.children[leadID] = []string{chldID}

		if got, err := f.daemon.registrationFallback(leadID, true); err != nil || !got.equal(leadReg) {
			t.Fatalf("warm group lead fallback = (%+v, %v), want %+v", got, err, leadReg)
		}
		if got, err := f.daemon.registrationFallback(chldID, true); err != nil || !got.equal(chldReg) {
			t.Fatalf("warm group child fallback = (%+v, %v), want %+v", got, err, chldReg)
		}
		leadKey := registrationFallbackKey{dir: filepath.Clean(f.dir), id: leadID}
		chldKey := registrationFallbackKey{dir: filepath.Clean(f.dir), id: chldID}
		if _, _, ok := registrationFallbacks.get(leadKey, f.arch); !ok {
			t.Fatal("expected group lead in registrationFallbacks before rollback test")
		}
		if _, _, ok := registrationFallbacks.get(chldKey, f.arch); !ok {
			t.Fatal("expected group child in registrationFallbacks before rollback test")
		}

		f.arch.rename = func(src, dst string) error {
			if filepath.Base(src) == chldID && filepath.Base(filepath.Dir(dst)) == sessionsExpiringDirName {
				return errors.New("injected second-member rename failure")
			}
			return os.Rename(src, dst)
		}
		del, err := f.arch.expiryPass(ctx)
		shadowOK(t, err)
		if del != 0 {
			t.Fatalf("rolled-back group deleted=%d, want 0", del)
		}
		if _, _, ok := registrationFallbacks.get(leadKey, f.arch); ok {
			t.Fatal("rollbackQuarantine did not invalidate group lead cache")
		}
		if _, _, ok := registrationFallbacks.get(chldKey, f.arch); ok {
			t.Fatal("failed rename cleanup did not invalidate group child cache")
		}
		if rem, err := f.meta.ExpiryMarked(ctx, []string{leadID, chldID}); err != nil || len(rem) != 0 {
			t.Fatalf("expiry marks survived rollback: %+v err=%v", rem, err)
		}
		if !archiveExists(ArchivedSessionDir(f.dir, bucket, leadID)) || !archiveExists(ArchivedSessionDir(f.dir, bucket, chldID)) {
			t.Fatal("rolled-back archived dirs were not restored")
		}
		if got, err := f.daemon.registrationFallback(leadID, true); err != nil || !got.equal(leadReg) {
			t.Fatalf("post-rollback lead registrationFallback = (%+v, %v), want %+v", got, err, leadReg)
		}
		if got, err := f.daemon.registrationFallback(chldID, true); err != nil || !got.equal(chldReg) {
			t.Fatalf("post-rollback child registrationFallback = (%+v, %v), want %+v", got, err, chldReg)
		}
	})
}

func waitIntSignal(t *testing.T, what string, ch <-chan int) int {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case v := <-ch:
		return v
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", what)
		return 0
	}
}

var _ atomic.Int64
