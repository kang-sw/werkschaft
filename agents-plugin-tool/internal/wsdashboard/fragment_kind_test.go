package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Override only the page read; registration hydration still uses pageFake.
type fragmentKindSource struct {
	*pageFake
	read func(Registration, PageContent, bool, error) (PageContent, bool, error)
}

func (s *fragmentKindSource) ReadPage(reg Registration) (PageContent, bool, error) {
	p, ok, err := s.pageFake.ReadPage(reg)
	return s.read(reg, p, ok, err)
}

type fragmentKindHost struct {
	AgentHost
	meta func(string) (AgentSessionMeta, bool)
}

func (h *fragmentKindHost) SessionMeta(id string) (AgentSessionMeta, bool) {
	return h.meta(id)
}

func fragmentKindRequest(d *Daemon, id, query string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	d.handleSessionFragment(w, httptest.NewRequest(http.MethodGet, "/s/"+url.PathEscape(id)+"/fragment"+query, nil), id)
	return w
}

func fragmentKindAnswer(t *testing.T, w *httptest.ResponseRecorder) fragmentAnswer {
	t.Helper()
	var a fragmentAnswer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.Kind == "" || a.V != fragmentVersion {
		t.Fatalf("full fragment = %d: %.300s", w.Code, w.Body.String())
	}
	return a
}

func fragmentKindConflict(t *testing.T, w *httptest.ResponseRecorder, want string) {
	t.Helper()
	var body map[string]string
	if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body) != 1 || body["kind"] != want {
		t.Fatalf("conflict = %d %s, want only kind %q", w.Code, w.Body.String(), want)
	}
	if w.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("conflict headers = %v", w.Header())
	}
}

func fragmentKindNoRender(t *testing.T, f *pageFixture, id string, reads int, renders int64) {
	t.Helper()
	if gotReads, gotRenders := f.src.readCount(id), f.d.stats.SessionRenders.Load(); gotReads != reads || gotRenders != renders {
		t.Fatalf("ReadPage/SessionRenders = %d/%d, want %d/%d", gotReads, gotRenders, reads, renders)
	}
}

func TestFragmentKindColdMismatchAndDeferredReadFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		found  bool
		err    error
		status int
	}{
		{"present", true, nil, http.StatusOK},
		{"absent_only_in_ReadPage", false, nil, http.StatusNotFound},
		{"error_only_in_ReadPage", false, errors.New("page store unavailable"), http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id = "target"
			f := demandFixture(t, id, "reference")
			want := fragmentKindAnswer(t, fragmentKindRequest(f.d, "reference", "")).Kind
			f.d.source = &fragmentKindSource{pageFake: f.src, read: func(_ Registration, p PageContent, _ bool, _ error) (PageContent, bool, error) {
				return p, tc.found, tc.err
			}}
			p, _ := holdDemandPage(t, f.d, id)
			renders := f.d.stats.SessionRenders.Load()
			fragmentKindConflict(t, fragmentKindRequest(f.d, id, "?kind=wrong"), want)
			fragmentKindNoRender(t, f, id, 0, renders)
			if p.rendered || p.generation.Load() != 0 || f.d.index.hydrationPending(id) {
				t.Fatal("metadata preflight published a page or skipped pending hydration")
			}
			// The browser follows a 409 by loading the full frame. ReadPage-only
			// absence/errors deliberately become visible at this boundary.
			w := httptest.NewRecorder()
			f.d.handleSessionPage(w, httptest.NewRequest(http.MethodGet, "/s/"+id+"?frame=1", nil), id)
			if w.Code != tc.status || f.src.readCount(id) != 1 {
				t.Fatalf("frame reload = %d, reads=%d; want %d/1: %.240s", w.Code, f.src.readCount(id), tc.status, w.Body.String())
			}
			if tc.err != nil && w.Body.String() != "session temporarily unavailable\n" {
				t.Fatalf("frame reload hid ReadPage error: %s", w.Body.String())
			}
		})
	}
}

func TestFragmentKindMatchingAndUnguardedReads(t *testing.T) {
	for _, guarded := range []bool{false, true} {
		name := "unguarded"
		if guarded {
			name = "matching"
		}
		t.Run(name, func(t *testing.T) {
			const id = "target"
			f := demandFixture(t, id, "reference")
			var beforePage atomic.Int32
			f.d.agents = &fragmentKindHost{AgentHost: &stubWhiteboardAgentHost{}, meta: func(rid string) (AgentSessionMeta, bool) {
				if rid == id && f.src.readCount(id) == 0 {
					beforePage.Add(1)
				}
				return AgentSessionMeta{Hosted: true}, true
			}}
			want := fragmentKindAnswer(t, fragmentKindRequest(f.d, "reference", "")).Kind
			query := ""
			if guarded {
				query = "?kind=" + want
			}
			renders := f.d.stats.SessionRenders.Load()
			a := fragmentKindAnswer(t, fragmentKindRequest(f.d, id, query))
			if a.Kind != want || a.Boot.RID != id || !strings.Contains(a.Regions[regionBoard].HTML, "board-"+id) || f.src.readCount(id) != 1 || f.d.stats.SessionRenders.Load() != renders+1 {
				t.Fatal("full path did not render the requested session exactly once")
			}
			if got := beforePage.Load(); (guarded && got == 0) || (!guarded && got != 0) {
				t.Fatalf("metadata reads before ReadPage = %d, guarded=%v", got, guarded)
			}
		})
	}
}

func TestFragmentKindFrontDoorPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"invalid_id", http.StatusNotFound},
		{"unknown", http.StatusNotFound},
		{"pending_absent", http.StatusNotFound},
		{"pending_error", http.StatusServiceUnavailable},
		{"read_error", http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id = "target"
			f := demandFixture(t, id)
			requestID := id
			switch tc.name {
			case "invalid_id":
				requestID = "bad id"
			case "unknown":
				requestID = "unknown"
			case "read_error":
				// The loaded index retains failures even for not-yet-indexed IDs.
				requestID = "unindexed"
				f.d.index.retry(requestID)
				if f.d.index.readError(requestID) == nil {
					t.Fatal("fixture failed to retain a source read error")
				}
			default:
				f.d.index.opts.Source = stubSource(func(Registration) (SessionData, bool, error) {
					if tc.name == "pending_absent" {
						return SessionData{}, false, nil
					}
					return SessionData{}, false, errors.New("registration store unavailable")
				})
			}
			w := fragmentKindRequest(f.d, requestID, "?kind=wrong")
			if w.Code != tc.status {
				t.Fatalf("front door = %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			fragmentKindNoRender(t, f, id, 0, 0)
		})
	}
	t.Run("access", func(t *testing.T) {
		f := demandFixture(t, "target")
		w := serve(f.d, viewer{peer: "127.0.0.1:55000", host: "localhost:29417"}, http.MethodGet, "/s/target/fragment?kind=wrong", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated guard = %d: %s", w.Code, w.Body.String())
		}
		fragmentKindNoRender(t, f, "target", 0, 0)
		if !f.d.index.hydrationPending("target") {
			t.Fatal("unauthenticated request entered admission")
		}
	})
}

func TestFragmentKindInvalidLiveAssets(t *testing.T) {
	f := demandFixture(t, "target")
	// Break the copied tree before its first publication, so no last-good
	// build can hide the invalid asset behind the recovery policy.
	root, dash := copyLiveTree(t)
	shadowOK(t, os.WriteFile(dash("dashboard.tmpl"), []byte("{{if}}"), 0o644))
	src, err := wsdevassets.Open(root)
	shadowOK(t, err)
	wsdevassets.Swap(src)
	t.Cleanup(func() { wsdevassets.Revert() })
	w := serve(f.d, viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}, http.MethodGet, "/s/target/fragment?kind=wrong", "")
	if w.Code != http.StatusInternalServerError || wsdevassets.Current().BuildError() == nil {
		t.Fatalf("invalid live assets = %d: %.300s", w.Code, w.Body.String())
	}
	fragmentKindNoRender(t, f, "target", 0, 0)
}

func TestFragmentKindTreeIgnoresGuard(t *testing.T) {
	f := demandFixture(t, "target")
	w := fragmentKindRequest(f.d, "target", "?regions=tree&kind=wrong")
	var a fragmentAnswer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.V != fragmentVersion || a.Kind != "" || len(a.Regions) != 1 || !strings.Contains(a.Regions[regionTree].HTML, "tree-target") || a.Regions[regionTree].H == "" {
		t.Fatalf("tree diversion = %d: %.300s", w.Code, w.Body.String())
	}
	if f.src.readCount("target") != 1 || f.d.stats.SessionRenders.Load() != 1 {
		t.Fatal("tree did not retain its full-read behavior")
	}
}

func TestFragmentKindMetadataMatchesFullPath(t *testing.T) {
	for _, name := range []string{"fresh_adapter", "stale_adapter", "ring", "lead_model_only", "retained_agent_model_only", "tree_agent_model_only", "nil_model_history", "session_meta", "child_meta", "companion_meta", "record_host", "disk_record", "card_bound_child"} {
		t.Run(name, func(t *testing.T) {
			const id = "target"
			f := demandFixture(t, id)
			wantMode := modeBoard
			snap := &wslive.Snapshot{SchemaVersion: 1, ReplyID: id}
			switch name {
			case "fresh_adapter":
				snap = liveSnap(testNow, wslive.Lead{})
				snap.InProcessLive = true
				wantMode = modeLive
			case "stale_adapter":
				snap = liveSnap(testNow, wslive.Lead{})
				snap.UpdatedAt = 1
			case "ring":
				shadowOK(t, wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, id)), []wslive.RingEntry{{Kind: wslive.RingReply, Text: "saved reply"}}))
				wantMode = modeHistory
			case "lead_model_only":
				snap.Lead.Observed = &wslive.ObservedModel{}
				wantMode = modeHistory
			case "retained_agent_model_only":
				snap.ObservedAgents = map[string]*wslive.ObservedModel{"ended": {}}
				wantMode = modeHistory
			case "tree_agent_model_only":
				snap.Agents = []wslive.Agent{{ID: "worker", Observed: &wslive.ObservedModel{}}}
				wantMode = modeHistory
			case "nil_model_history":
				snap.ObservedAgents = map[string]*wslive.ObservedModel{"ended": nil}
				snap.Agents = []wslive.Agent{{ID: "worker"}}
			case "session_meta", "child_meta", "companion_meta":
				f.d.agents = &stubWhiteboardAgentHost{meta: map[string]AgentSessionMeta{id: {Hosted: true, IsChild: name == "child_meta", IsCompanion: name == "companion_meta"}}}
			case "record_host", "disk_record":
				s, ok := f.d.index.Session(id)
				if !ok {
					t.Fatal("missing fixture registration")
				}
				reg := s.Registration
				reg.Agent = true
				writeTestReg(t, f.dir, reg)
				if name == "record_host" {
					f.d.agents = &stubRecordOnlyAgentHost{records: map[string]AgentRecordSnapshot{id: {Lead: true}}}
				} else {
					shadowOK(t, os.WriteFile(filepath.Join(SessionDir(f.dir, id), AgentRecordFileName), []byte(`{"lead":true}`), 0o600))
				}
			case "card_bound_child":
				f.d.cardBound = func(rid string) bool { return rid == id }
				f.d.agents = &stubWhiteboardAgentHost{meta: map[string]AgentSessionMeta{id: {Hosted: true}}}
			}
			f.d.snapshots.SetLive(f.dir, id, *snap)
			full := fragmentKindAnswer(t, fragmentKindRequest(f.d, id, ""))
			if full.Boot.Mode != wantMode {
				t.Fatalf("full mode = %q, want %q", full.Boot.Mode, wantMode)
			}
			reads, renders := f.src.readCount(id), f.d.stats.SessionRenders.Load()
			fragmentKindConflict(t, fragmentKindRequest(f.d, id, "?kind=wrong"), full.Kind)
			fragmentKindNoRender(t, f, id, reads, renders)
			matched := fragmentKindAnswer(t, fragmentKindRequest(f.d, id, "?kind="+full.Kind))
			if matched.Kind != full.Kind || matched.Boot.Mode != full.Boot.Mode {
				t.Fatal("matching metadata changed the full fragment capability projection")
			}
		})
	}
}

func TestFragmentKindDriftDuringReadPage(t *testing.T) {
	const id = "target"
	f := demandFixture(t, id)
	host := &stubWhiteboardAgentHost{meta: map[string]AgentSessionMeta{id: {Hosted: true}}}
	f.d.agents = host
	before := fragmentKindAnswer(t, fragmentKindRequest(f.d, id, "")).Kind
	f.d.source = &fragmentKindSource{pageFake: f.src, read: func(_ Registration, p PageContent, ok bool, err error) (PageContent, bool, error) {
		host.mu.Lock()
		host.meta[id] = AgentSessionMeta{Hosted: true, IsChild: true}
		host.mu.Unlock()
		return p, ok, err
	}}
	reads := f.src.readCount(id)
	w := fragmentKindRequest(f.d, id, "?kind="+before)
	if f.src.readCount(id) != reads+1 {
		t.Fatal("matching preflight failed to reach the metadata mutation in ReadPage")
	}
	after := fragmentKindAnswer(t, fragmentKindRequest(f.d, id, "")).Kind
	if after == before {
		t.Fatal("fixture mutation did not change frame kind")
	}
	fragmentKindConflict(t, w, after)
}

func TestFragmentKindPreflightReplacementAndCancellation(t *testing.T) {
	for _, cancelRequest := range []bool{false, true} {
		name := "replacement"
		if cancelRequest {
			name = "cancellation"
		}
		t.Run(name, func(t *testing.T) {
			const id = "target"
			f := demandFixture(t, id)
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			var calls atomic.Int32
			f.d.agents = &fragmentKindHost{AgentHost: &stubWhiteboardAgentHost{}, meta: func(string) (AgentSessionMeta, bool) {
				if calls.Add(1) == 1 {
					close(entered)
					<-release
				}
				return AgentSessionMeta{}, true
			}}
			v := startDemandViewer(t, f.d, id, "?kind=wrong")
			wstestutil.WaitSignal(t, "kind preflight entered metadata", entered)
			if cancelRequest {
				v.cancel()
			} else {
				s, ok := f.d.index.Session(id)
				if !ok {
					t.Fatal("missing admitted session")
				}
				reg := s.Registration
				reg.Hosted = true
				writeTestReg(t, f.dir, reg)
			}
			unblock()
			status := http.StatusConflict
			if cancelRequest {
				status = http.StatusServiceUnavailable
			}
			v.result(t, status)
			fragmentKindNoRender(t, f, id, 0, 0)
			if !cancelRequest {
				if calls.Load() < 2 {
					t.Fatal("replacement did not retry metadata")
				}
				full := fragmentKindAnswer(t, fragmentKindRequest(f.d, id, ""))
				fragmentKindConflict(t, v.w, full.Kind)
			}
		})
	}
}

func TestFragmentKindArchiveCopy(t *testing.T) {
	const id, bucket = "archived", "20261211"
	f := demandFixture(t)
	d := f.d
	d.meta, _ = openTestMetaStore(t, d.dir)
	d.archive = newSessionArchive(d)
	cold := ArchivedSessionDir(d.dir, bucket, id)
	shadowOK(t, os.MkdirAll(cold, 0o700))
	s := Session{Registration: Registration{ReplyID: id, Project: t.TempDir(), Hosted: true, EndedAt: stampFor(testNow)}, Hidden: true, Lifecycle: SessionArchived}
	raw, err := json.Marshal(s)
	shadowOK(t, err)
	shadowOK(t, d.meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{{ReplyID: id, Location: wsmeta.ArchiveArchived, BucketDate: bucket, RowJSON: raw}}, nil))
	shadowOK(t, wslive.AppendRing(wslive.RingDir(cold), []wslive.RingEntry{{Kind: wslive.RingReply, Text: "archived reply"}}))
	f.src.setPage(id, PageContent{})
	full := fragmentKindAnswer(t, fragmentKindRequest(d, id, "?copy=archive"))
	if full.Boot.Mode != modeHistory || !strings.Contains(full.Regions[regionEntries].HTML, "archived reply") {
		t.Fatal("archive fixture did not render retained history")
	}
	register(t, d.dir, id, s.Project, testNow)
	setDemandPage(t, f, id, "hot")
	d.index.RefreshSession(id)
	d.index.mu.Lock()
	d.index.sessions[id].pendingHydration = true
	d.index.mu.Unlock()
	if !d.index.hydrationPending(id) {
		t.Fatal("recreated hot registration was not pending before archive access")
	}
	reads, renders := f.src.readCount(id), d.stats.SessionRenders.Load()
	fragmentKindConflict(t, fragmentKindRequest(d, id, "?copy=archive&kind=wrong"), full.Kind)
	fragmentKindNoRender(t, f, id, reads, renders)
	matched := fragmentKindAnswer(t, fragmentKindRequest(d, id, "?copy=archive&kind="+full.Kind))
	if matched.Kind != full.Kind || matched.Boot.Mode != modeHistory || !strings.Contains(matched.Regions[regionEntries].HTML, "archived reply") {
		t.Fatalf("archive guard changed retained copy: kind=%q want=%q mode=%q", matched.Kind, full.Kind, matched.Boot.Mode)
	}
	if !d.index.hydrationPending(id) {
		t.Fatal("archive guard hydrated the pending hot registration")
	}
	if f.src.readCount(id) != reads+1 || f.src.readCounts()[id] != 1 || wslive.RingPinned(wslive.RingDir(cold)) {
		t.Fatal("archive preflight used the hot page or retained a ring lease")
	}
}
