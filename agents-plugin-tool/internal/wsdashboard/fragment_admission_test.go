package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const demandTree = "?regions=tree"

// Keep the real page readers, publication cache, and registration listener,
// with its scheduled rereads held, and without periodic refreshes or
// background hydration competing for the same IDs.
func demandFixture(t *testing.T, ids ...string) *pageFixture {
	t.Helper()
	home := wstestutil.CanonicalTempDir(t)
	sandboxHome(t, home)
	for _, key := range []string{"LOCALAPPDATA", "APPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "WS_CACHE_HOME", "TMPDIR", "TEMP", "TMP", "WS_SHARD_LOG_DIR"} {
		t.Setenv(key, home)
	}
	x := pendingFragmentIndex(t, ids...)
	pages, stats := newPageFake(), &streamStats{}
	x.opts.Source = pages
	d := &Daemon{dir: x.opts.Dir, index: x, source: pages, log: io.Discard, stats: stats, broker: newBroker(stats),
		snapshots: &SnapshotCache{}, entries: newEntryCache(), harnesses: testHarnessTraits()}
	d.cache = newPageCache(d.broker, stats)
	d.cache.wait = func(time.Duration) {}
	d.broker.after = func(time.Duration, func()) {}
	d.tierBadges.close()
	d.hudTiers.close()
	f := &pageFixture{dir: d.dir, d: d, src: pages}
	for _, id := range ids {
		setDemandPage(t, f, id, id)
	}
	return f
}

func setDemandPage(t *testing.T, f *pageFixture, id, marker string) {
	t.Helper()
	f.src.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "board-"+marker)})
	snap := liveSnap(testNow, wslive.Lead{}, wslive.Agent{ID: "worker", Label: "tree-" + marker, Status: wslive.StatusRunning})
	snap.ReplyID, snap.InProcessLive = id, true
	f.d.snapshots.SetLive(f.dir, id, *snap)
}

func holdDemandPage(t *testing.T, d *Daemon, id string) (*sharedPage, pageSource) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/s/"+id+"/fragment", nil)
	lang, _ := requestLang(req)
	src := d.sessionPageSource(id, lang, requestTheme(req))
	p := d.cache.acquire(src.key)
	t.Cleanup(func() { d.cache.release(src.key, p) })
	return p, src
}

type demandViewer struct {
	id, query     string
	w             *httptest.ResponseRecorder
	cancel        context.CancelFunc
	waiting, done chan struct{}
}

func startDemandViewer(t *testing.T, d *Daemon, id, query string) *demandViewer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	v := &demandViewer{id: id, query: query, cancel: cancel, w: httptest.NewRecorder(), waiting: make(chan struct{}), done: make(chan struct{})}
	// Done is first sampled by the select in awaitFragment or waitRenderFlight.
	waiter := &fragmentWaiter{Context: ctx, waiting: sync.OnceFunc(func() { close(v.waiting) })}
	req := httptest.NewRequest(http.MethodGet, "/s/"+id+"/fragment"+query, nil).WithContext(waiter)
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "joined fragment "+id+query, v.done)
	})
	go func() {
		defer close(v.done)
		d.handleSessionFragment(v.w, req, id)
	}()
	return v
}

func (v *demandViewer) result(t *testing.T, status int) fragmentAnswer {
	t.Helper()
	wstestutil.WaitSignal(t, "response for "+v.id+v.query, v.done)
	w := v.w
	if w.Code != status {
		t.Fatalf("%s%s got %d, want %d: %.240s", v.id, v.query, w.Code, status, w.Body.String())
	}
	if status == http.StatusServiceUnavailable && (w.Body.String() != "session temporarily unavailable\n" || w.Header().Get("ETag") != "") {
		t.Fatalf("unexpected 503 for %s%s: %q", v.id, v.query, w.Body)
	}
	var a fragmentAnswer
	if status == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.V != fragmentVersion {
			t.Fatalf("invalid fragment %s%s v%d: %v", v.id, v.query, a.V, err)
		}
	}
	return a
}

func (v *demandViewer) live(t *testing.T, marker string) fragmentRegion {
	t.Helper()
	a := v.result(t, http.StatusOK)
	tree := a.Regions[regionTree]
	if v.query == demandTree {
		if len(a.Regions) != 1 || tree.H == "" || !strings.Contains(tree.HTML, "tree-"+marker) {
			t.Fatalf("%s tree missing %q: %.320s", v.id, marker, tree.HTML)
		}
	} else if a.Boot.RID != v.id || !strings.Contains(a.Regions[regionBoard].HTML, "board-"+marker) || tree.H == "" {
		t.Fatalf("%s got rid=%q tree=%q, expected board-%s", v.id, a.Boot.RID, tree.H, marker)
	}
	return tree
}

func TestSessionFragmentDemandShared(t *testing.T) {
	const slow, warm, other = "slow", "warm", "other"
	f := demandFixture(t, slow, warm, other)
	d, x := f.d, f.d.index
	p, _ := holdDemandPage(t, d, slow)
	shadowOK(t, x.hydratePending(warm))
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	x.opts.Source = stubSource(func(reg Registration) (SessionData, bool, error) {
		data, ok, err := f.src.ReadSession(reg)
		if reg.ReplyID == slow && f.src.readCounts()[slow] == 1 {
			close(entered)
			<-release
		}
		return data, ok, err
	})
	join := func(query string) *demandViewer {
		t.Helper()
		v := startDemandViewer(t, d, slow, query)
		wstestutil.WaitSignal(t, "slow viewer waiting "+query, v.waiting)
		return v
	}
	full := join("")
	wstestutil.WaitSignal(t, "slow source entered", entered)
	tree := join(demandTree)
	for _, query := range []string{"", demandTree} {
		v := join(query)
		v.cancel()
		v.result(t, http.StatusServiceUnavailable)
	}
	if !p.mu.TryLock() {
		t.Fatal("pending hydration held the page lock")
	}
	reserved := p.flight != nil
	p.mu.Unlock()
	if reserved || p.generation.Load() != 0 || f.src.readCount(slow) != 0 {
		t.Fatal("slow viewer reserved or rendered the page before admission")
	}
	checkReads := func() {
		t.Helper()
		if got := f.src.readCounts(); !maps.Equal(got, map[string]int{warm: 1, slow: 1}) || f.src.readCount(other) != 0 || !x.hydrationPending(other) {
			t.Fatalf("store reads %v, want only the warm prime and one slow hydration", got)
		}
	}
	warmTree := startDemandViewer(t, d, warm, demandTree).live(t, warm)
	if startDemandViewer(t, d, warm, "").live(t, warm).H != warmTree.H {
		t.Fatal("warm switch and tree disagree")
	}
	checkReads()
	unblock()
	if full.live(t, slow).H != tree.live(t, slow).H || x.hydrationPending(slow) {
		t.Fatal("slow viewers did not share the hydrated session")
	}
	checkReads()
}

func TestSessionFragmentDemandTreePublication(t *testing.T) {
	const id = "arriving"
	f := demandFixture(t, id)
	d, x := f.d, f.d.index
	p, _ := holdDemandPage(t, d, id)
	// The row is ready, but the producer has not signalled its waiters.
	applied, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	x.opts.OnChange = func(string) {
		close(applied)
		<-release
	}
	v := startDemandViewer(t, d, id, demandTree)
	wstestutil.WaitSignal(t, "tree joined demand", v.waiting)
	wstestutil.WaitSignal(t, "row applied", applied)
	// A switch can now publish without reserving a second demand.
	startDemandViewer(t, d, id, "").live(t, id)
	p.mu.Lock()
	before := p.r
	p.mu.Unlock()
	if !before.ok || before.row != x.fragmentRow(id) {
		t.Fatalf("switch publication failed: %v", before.err)
	}
	unblock()
	tree := v.live(t, id)
	if tree.HTML != string(before.regions[regionTree].HTML) || p.generation.Load() != 1 || f.src.readCount(id) != 1 {
		t.Fatal("tree missed a publication made during admission")
	}
}

func TestSessionFragmentDemandFailure(t *testing.T) {
	for _, query := range []string{"", demandTree} {
		t.Run("fragment"+query, func(t *testing.T) {
			const id = "retry"
			f := demandFixture(t, id)
			d, x := f.d, f.d.index
			p, _ := holdDemandPage(t, d, id)
			x.opts.Source = stubSource(func(reg Registration) (SessionData, bool, error) {
				data, ok, err := f.src.ReadSession(reg)
				if f.src.readCounts()[id] == 1 {
					return SessionData{}, false, errors.New("store read failed")
				}
				return data, ok, err
			})
			startDemandViewer(t, d, id, query).result(t, http.StatusServiceUnavailable)
			if p.flight != nil || p.rendered || f.src.readCount(id) != 0 || x.readError(id) == nil || !x.hydrationPending(id) {
				t.Fatal("failed hydration rendered, stranded a flight or lost retry state")
			}
			startDemandViewer(t, d, id, query).live(t, id)
			if x.readError(id) != nil || x.hydrationPending(id) || f.src.readCounts()[id] != 2 || p.generation.Load() != 1 {
				t.Fatal("retry failed to publish after one new source read")
			}
		})
	}
}

func TestSessionFragmentDemandLastGood(t *testing.T) {
	const id = "retained"
	f := demandFixture(t, id)
	d, x := f.d, f.d.index
	p, _ := holdDemandPage(t, d, id)
	startDemandViewer(t, d, id, "").live(t, id)
	before, gen := p.r, p.generation.Load()
	if before.row != x.fragmentRow(id) || before.row.entry == nil {
		t.Fatal("prime did not capture the registration")
	}
	// Requiring evidence again does not by itself replace the registration.
	x.mu.Lock()
	x.sessions[id].pendingHydration = true
	x.mu.Unlock()
	x.opts.Source = stubSource(func(reg Registration) (SessionData, bool, error) {
		f.src.ReadSession(reg)
		return SessionData{}, false, errors.New("store unavailable")
	})
	checkTree := func() {
		t.Helper()
		got := startDemandViewer(t, d, id, demandTree).live(t, id)
		want := before.regions[regionTree]
		if got.H != want.Hash || got.HTML != string(want.HTML) {
			t.Fatal("lost last good tree")
		}
	}
	checkTree()
	if f.src.readCounts()[id] != 1 || f.src.readCount(id) != 1 {
		t.Fatal("eligible tree hit entered admission or reread the page")
	}
	d.broker.wake(id)
	startDemandViewer(t, d, id, "").result(t, http.StatusServiceUnavailable)
	if p.r.view != before.view || p.r.err != nil || p.generation.Load() != gen {
		t.Fatal("failed switch changed the publication")
	}
	checkTree()
	if f.src.readCounts()[id] != 3 {
		t.Fatal("switch and invalidated tree did not each attempt admission")
	}
	register(t, d.dir, id, before.row.project, testNow)
	startDemandViewer(t, d, id, demandTree).result(t, http.StatusServiceUnavailable)
	if f.src.readCounts()[id] != 4 || f.src.readCount(id) != 1 {
		t.Fatal("replacement reused prior evidence or rendered incomplete state")
	}
}

func TestSessionFragmentDemandReplaceDuringRender(t *testing.T) {
	for _, query := range []string{"", demandTree} {
		t.Run("fragment"+query, func(t *testing.T) {
			const id = "rendering"
			f := demandFixture(t, id)
			d, x := f.d, f.d.index
			p, _ := holdDemandPage(t, d, id)
			src := &fragmentFlightSource{pageFake: f.src, entered: make(chan struct{}), release: make(chan struct{})}
			d.source = src
			src.armed.Store(true)
			unblock := sync.OnceFunc(func() { close(src.release) })
			defer unblock()
			v := startDemandViewer(t, d, id, query)
			wstestutil.WaitSignal(t, "render entered page read", src.entered)
			old := x.fragmentRow(id)
			register(t, d.dir, id, old.project, testNow)
			setDemandPage(t, f, id, "replacement")
			unblock()
			v.live(t, "replacement")
			if p.r.row == old || p.r.row != x.fragmentRow(id) || p.generation.Load() != 1 || f.src.readCount(id) != 2 {
				t.Fatalf("stale render was published or not retried: generation=%d reads=%d", p.generation.Load(), f.src.readCount(id))
			}
		})
	}
}

func TestSessionFragmentDemandArchive(t *testing.T) {
	const id, bucket = "archived", "20261211"
	f := demandFixture(t)
	d, x := f.d, f.d.index
	d.meta, _ = openTestMetaStore(t, d.dir)
	d.archive = newSessionArchive(d)
	p, _ := holdDemandPage(t, d, id)
	project := t.TempDir()
	cold := ArchivedSessionDir(d.dir, bucket, id)
	shadowOK(t, os.MkdirAll(cold, 0700))
	s := Session{Registration: Registration{ReplyID: id, Project: project, Hosted: true, EndedAt: stampFor(testNow)}, Hidden: true, Lifecycle: SessionArchived}
	raw, err := json.Marshal(s)
	shadowOK(t, err)
	shadowOK(t, d.meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{{ReplyID: id, Location: wsmeta.ArchiveArchived, BucketDate: bucket, RowJSON: raw}}, nil))
	shadowOK(t, wslive.AppendRing(wslive.RingDir(cold), []wslive.RingEntry{{Kind: wslive.RingReply, Text: "archived transcript"}}))
	f.src.setPage(id, PageContent{})
	archive := func(query, treeQuery string) {
		t.Helper()
		a := startDemandViewer(t, d, id, query).result(t, http.StatusOK)
		if a.Boot.RID != id || a.Boot.Mode != modeHistory || !strings.Contains(a.Regions[regionEntries].HTML, "archived transcript") {
			t.Fatal("archive returned the wrong session copy")
		}
		// History has no live agents region.
		startDemandViewer(t, d, id, treeQuery).result(t, http.StatusNotFound)
	}
	archive("", demandTree)
	if p.rendered || p.generation.Load() != 0 || len(f.src.readCounts()) != 0 || archiveExists(SessionDir(d.dir, id)) {
		t.Fatal("cold access used hot storage or published a page")
	}
	// Simulate an old writer recreating the live ID next to a retained copy.
	register(t, d.dir, id, project, testNow)
	setDemandPage(t, f, id, "hot")
	x.RefreshSession(id)
	startDemandViewer(t, d, id, "").live(t, "hot")
	before, gen, reads := p.r.view, p.generation.Load(), f.src.readCounts()
	// Explicit copies must bypass hot admission even if the live row needs work.
	x.mu.Lock()
	x.sessions[id].pendingHydration = true
	x.mu.Unlock()
	archive("?copy=archive", demandTree+"&copy=archive")
	startDemandViewer(t, d, id, demandTree).live(t, "hot")
	if !x.hydrationPending(id) || p.r.view != before || p.generation.Load() != gen || !maps.Equal(f.src.readCounts(), reads) || wslive.RingPinned(wslive.RingDir(cold)) {
		t.Fatal("explicit archive copy disturbed the live page or retained a ring lease")
	}
}

func TestSessionFragmentDemandHeldTree(t *testing.T) {
	const id = "held"
	for _, mode := range []string{"removed", "removed_during_flight", "replaced_during_flight"} {
		t.Run(mode, func(t *testing.T) {
			f := demandFixture(t, id)
			d, x := f.d, f.d.index
			p, src := holdDemandPage(t, d, id)
			shadowOK(t, x.hydratePending(id))
			old := x.fragmentRow(id)
			var v *demandViewer
			if mode != "removed" {
				// Let the stream finish its read but hold it inside its flight
				// until the tree has joined and the registration has changed.
				render := src.render
				src.render = func(prev *liveRender) pageRender {
					r := render(prev)
					v = startDemandViewer(t, d, id, demandTree)
					wstestutil.WaitSignal(t, "tree joined stream flight", v.waiting)
					if mode == "replaced_during_flight" {
						register(t, d.dir, id, old.project, testNow)
						setDemandPage(t, f, id, "replacement")
					} else {
						shadowOK(t, RemoveRegistration(d.dir, id))
					}
					// The prior generation is stale even on the cohort fast path.
					d.broker.wake(id)
					return r
				}
			}
			prior, _ := d.cache.get(p, src, false)
			if prior.row != old || !strings.Contains(string(prior.regions[regionTree].HTML), "tree-"+id) {
				t.Fatalf("stream did not publish the original row: %v", prior.err)
			}
			if mode == "removed" {
				// The registration listener removes membership synchronously.
				// Its scheduled reread has not delivered a broker wake yet.
				shadowOK(t, RemoveRegistration(d.dir, id))
				v = startDemandViewer(t, d, id, demandTree)
			}
			if mode == "replaced_during_flight" {
				v.live(t, "replacement")
			} else {
				v.result(t, http.StatusNotFound)
			}
		})
	}
}
