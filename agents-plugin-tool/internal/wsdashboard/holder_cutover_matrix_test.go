package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type cutoverMatrixRole struct {
	name    string
	kind    string
	harness string
	argv    []string
	session string
	kinds   []string
}

// TestHolderCutoverMatrixOriginalOwnerDurableRecovery covers the T3 recovery
// matrix for PTY, default-Core AGY and opt-in standalone v1 shard holders. A
// busy holder work item or an unacknowledged durable exit keeps the old 0.56
// cutover refused with the old floor and original owner unchanged; the
// original owner then completes normal durable exit-before-Ack consumption and
// the 0.56 cutover succeeds without resurrecting a standalone shard.
func TestHolderCutoverMatrixOriginalOwnerDurableRecovery(t *testing.T) {
	roles := []cutoverMatrixRole{
		{
			name:    "pty",
			kind:    "pty",
			harness: "terminal",
			session: `{"kind":"terminal"}`,
			kinds:   []string{"reserved", "live", "unacked"},
		},
		{
			name:    "agy-default-core",
			kind:    "core",
			harness: "agy",
			argv:    []string{"agy", "acp"},
			session: `{"kind":"lead","backend":"agy","reply_id":"agy-lead","cwd":"/work"}`,
			kinds:   []string{"reserved", "live", "unacked"},
		},
		{
			name:    "agy-opt-in-standalone-v1-shard",
			kind:    "shard",
			harness: "agy",
			argv:    []string{"agy", "acp"},
			session: `{"kind":"worker","backend":"agy","reply_id":"agy-shard-worker","cwd":"/work"}`,
			kinds:   []string{"live", "unacked"},
		},
	}
	for _, role := range roles {
		// The unconsented healthy-predecessor handoff this matrix used to
		// race no longer exists: a live predecessor now short-circuits as
		// holders-active before any drain or census. The equivalent
		// locked-boundary evidence uses an unreachable predecessor (the
		// spawn path, so no one is drained) and creates the racing holder
		// work inside the successor's locked recheck, immediately before
		// the real production preflight runs.
		for _, racing := range role.kinds {
			t.Run(role.name+"/"+racing, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeTestMinorFloor(t, dir, "0.55\n")
				sentinel := cutoverWriteOldSentinel(t, dir)
				fixture := startCutoverRoleFixture(t, dir, role.kind, role.harness, role.argv, role.session)
				if fixture.record.ProtocolVersion != core.ProtocolVersion || core.ProtocolVersion != 1 {
					t.Fatalf("holder protocol = %d (want v1)", fixture.record.ProtocolVersion)
				}
				if got := fixture.svc.Endpoint().ProtocolVersion; got != 1 {
					t.Fatalf("holder endpoint protocol = %d, want v1", got)
				}
				var shardRecordBefore []byte
				if role.kind == "shard" {
					var readErr error
					shardRecordBefore, readErr = os.ReadFile(fixture.recordPath)
					if readErr != nil {
						t.Fatal(readErr)
					}
					var stored core.Record
					if err := json.Unmarshal(shardRecordBefore, &stored); err != nil {
						t.Fatal(err)
					}
					if stored.Kind != "shard" || stored.ProtocolVersion != 1 {
						t.Fatalf("standalone shard record = %+v, want v1 kind shard", stored)
					}
				}
				var shutdownCalled atomic.Bool
				srv, ep := cutoverUnhealthyServer(t, dir, &shutdownCalled)
				defer srv.Close()
				before := cutoverOldTreeSnapshot(t, dir)

				home := t.TempDir()
				var racingID string
				var successor *cutoverSuccessorRun
				spawn := func([]string) error {
					successor = launchCutoverSuccessorLockedTrigger(dir, home, "0.56.0-dev", func() {
						racingID = fixture.startRacing(racing)
					})
					return nil
				}
				opts := ensureOpts(dir, "0.56.0-dev", spawn)
				opts.HTTP = srv.Client()
				opts.StartWait = time.Millisecond
				opts.SuccessorProgress = zeroSuccessorProgress
				opts.PollInterval = time.Hour
				opts.PrepareSuccessor = func([]string) (func(bool) error, error) {
					t.Error("PrepareSuccessor called on the unreachable-predecessor spawn path")
					return nil, errors.New("prepare must not run")
				}
				outcome, err := Ensure(context.Background(), opts)
				if outcome != OutcomeUnavailable || err == nil ||
					!strings.Contains(err.Error(), "restart the original owner") ||
					!strings.Contains(err.Error(), "normal durable consumption") {
					t.Fatalf("Ensure = (%s, %v), want original-owner recovery guidance", outcome, err)
				}
				if shutdownCalled.Load() {
					t.Fatal("unreachable predecessor was drained on the unconsented path")
				}
				if successor == nil {
					t.Fatal("successor was not started after handoff")
				}
				startErr := waitCutoverSuccessor(t, successor)
				if successor.d != nil {
					successor.d.Close()
					waitDone(t, successor.d)
				}
				if startErr == nil {
					t.Fatal("locked recheck admitted racing holder work")
				}
				wantState := map[string]string{
					"reserved": "still holds a reservation",
					"live":     "is still running",
					"unacked":  "has an unacknowledged exit",
				}[racing]
				for _, want := range []string{
					"holder cutover recheck under " + lockFileName,
					"restart the original owner",
					wantState,
				} {
					if !strings.Contains(startErr.Error(), want) {
						t.Fatalf("locked recheck error = %v, want %q", startErr, want)
					}
				}
				if got := readTestMinorFloor(t, dir); got != "0.55\n" {
					t.Fatalf("floor after locked recheck refusal = %q, want 0.55\\n", got)
				}
				// Nothing was drained, so the predecessor endpoint file and
				// the rest of the old tree must be byte-identical.
				if after := cutoverOldTreeSnapshot(t, dir); !cutoverSameTree(before, after) {
					t.Fatalf("locked recheck refusal changed old data:\nbefore %v\nafter  %v", before, after)
				}
				if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("locked recheck refusal opened metadata store: %v", statErr)
				}
				if gotEp, epErr := ReadEndpoint(dir); epErr != nil || gotEp.Token != ep.Token || gotEp.Version != ep.Version {
					t.Fatalf("endpoint after locked recheck refusal = (%+v, %v), want unchanged predecessor endpoint %+v", gotEp, epErr, ep)
				}
				if raw, readErr := os.ReadFile(sentinel); readErr != nil || string(raw) != "retained old transcript\n" {
					t.Fatalf("old sentinel changed: %q (%v)", raw, readErr)
				}
				assertCutoverOldOwnerRacing(t, fixture, racingID, racing)

				// The original owner completes normal durable exit-before-Ack
				// consumption; no synthetic exit or acknowledgement was supplied.
				fixture.consumeRacing(racing, racingID)
				wantExits := int32(1)
				if role.kind == "pty" {
					wantExits = 0
				}
				if got := fixture.exits.Load(); got != wantExits {
					t.Fatalf("durable exit callbacks = %d, want %d", got, wantExits)
				}
				if role.kind == "shard" {
					fixture.mu.Lock()
					ownerErr := fixture.ownerErr
					fixture.mu.Unlock()
					if ownerErr != nil {
						t.Fatalf("standalone shard old-owner durable exit/Ack failed: %v", ownerErr)
					}
				} else {
					wstestutil.Wait(t, "old owner retires consumed racing child "+racingID, func() (bool, string) {
						listing := fixture.hub.Snapshot()
						for _, holder := range listing.Holders {
							if holder.ID == racingID {
								return false, fmt.Sprintf("%+v", listing)
							}
						}
						return true, "retired"
					})
				}

				// Simulate the predecessor being gone; retry the 0.56 cutover.
				srv.Close()
				if err := os.Remove(filepath.Join(dir, endpointFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				var retry *cutoverSuccessorRun
				retryOpts := ensureOpts(dir, "0.56.0-dev", func([]string) error {
					retry = launchCutoverSuccessor(dir, t.TempDir(), "0.56.0-dev")
					return nil
				})
				retryOpts.HTTP = srv.Client()
				retryOpts.StartWait = positiveEnsureBudget()
				retryOpts.PollInterval = 10 * time.Millisecond
				outcome, err = Ensure(context.Background(), retryOpts)
				if err != nil || outcome != OutcomeStarted {
					t.Fatalf("retry Ensure = (%s, %v), want started", outcome, err)
				}
				if retry == nil {
					t.Fatal("retry did not start successor")
				}
				if err := waitCutoverSuccessor(t, retry); err != nil || retry.d == nil {
					t.Fatalf("retry StartDaemon = (%v, %v), want running daemon", retry.d, err)
				}
				if got := readTestMinorFloor(t, dir); got != "0.56\n" {
					t.Fatalf("floor after cutover = %q, want 0.56\\n", got)
				}
				if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); statErr != nil {
					t.Fatalf("metadata store missing after cutover: %v", statErr)
				}
				if ep, readErr := ReadEndpoint(dir); readErr != nil || ep.Version != "0.56.0-dev" {
					t.Fatalf("published endpoint = (%+v, %v), want 0.56.0-dev", ep, readErr)
				}
				if raw, readErr := os.ReadFile(sentinel); readErr != nil || string(raw) != "retained old transcript\n" {
					t.Fatalf("old sentinel changed after cutover: %q (%v)", raw, readErr)
				}
				if role.kind == "shard" {
					assertNoStandaloneShardResurrection(t, fixture, dir, shardRecordBefore)
				}
				retry.d.Close()
				waitDone(t, retry.d)
			})
		}
	}
}

func cutoverRawChildID(t *testing.T, f *cutoverHolderFixture, mappingID string) string {
	t.Helper()
	children := f.children()
	for _, st := range children {
		if cutoverMappedID(f.kind, st.ChildID) == mappingID {
			return st.ChildID
		}
	}
	t.Fatalf("child %s missing from holder inventory: %+v", mappingID, children)
	return ""
}

func assertCutoverOldOwnerRacing(t *testing.T, f *cutoverHolderFixture, id, racing string) {
	t.Helper()
	wantState := map[string]string{"reserved": "reserved", "live": "running", "unacked": "exited"}[racing]
	if f.kind == "shard" {
		f.mu.Lock()
		raw, ownerID, epoch, ownerErr := f.ownerRaw, f.ownerID, f.ownerEpoch, f.ownerErr
		f.mu.Unlock()
		if ownerID != id || raw == "" || epoch == 0 || f.client.Err() != nil || ownerErr != nil {
			t.Fatalf("old owner lost standalone shard %s during refusal: id=%q raw=%q epoch=%d clientErr=%v ownerErr=%v",
				id, ownerID, raw, epoch, f.client.Err(), ownerErr)
		}
	} else {
		listing := f.hub.Snapshot()
		var holder *wsholder.Info
		for i := range listing.Holders {
			if listing.Holders[i].ID == id {
				holder = &listing.Holders[i]
				break
			}
		}
		if holder == nil {
			t.Fatalf("old owner no longer tracks %s during refusal: %+v", id, listing)
		}
		if holder.Protocol != 1 {
			t.Fatalf("old owner holder protocol = %d, want v1", holder.Protocol)
		}
		if holder.Child == nil || holder.Child.State != wantState {
			t.Fatalf("old owner child during refusal = %+v, want state %s", holder.Child, wantState)
		}
	}
	raw := cutoverRawChildID(t, f, id)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	st, err := f.client.Status(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if st.Acked {
		t.Fatalf("refusal synthesized an Ack for %s: %+v", id, st)
	}
	if st.State != wantState {
		t.Fatalf("old owner child state during refusal = %s, want %s: %+v", st.State, wantState, st)
	}
	if f.kind == "shard" {
		f.mu.Lock()
		epoch := f.ownerEpoch
		f.mu.Unlock()
		if st.AttachmentEpoch != epoch {
			t.Fatalf("standalone shard attachment epoch during refusal = %d, want %d", st.AttachmentEpoch, epoch)
		}
	}
	switch racing {
	case "reserved":
		if st.State != "reserved" || st.Exit != nil {
			t.Fatalf("reserved child changed during refusal: %+v", st)
		}
	case "live":
		if st.State != "running" || st.Exit != nil {
			t.Fatalf("live child changed during refusal: %+v", st)
		}
	case "unacked":
		if st.State != "exited" || st.Exit == nil {
			t.Fatalf("unacked child changed during refusal: %+v", st)
		}
	}
	if got := f.exits.Load(); got != 0 {
		t.Fatalf("refusal wrote %d durable exit callback(s), want 0", got)
	}
	if entries, readErr := os.ReadDir(filepath.Join(f.dir, "durable-exits")); readErr == nil && len(entries) != 0 {
		t.Fatalf("refusal wrote durable exits: %v", entries)
	}
}

func assertNoStandaloneShardResurrection(t *testing.T, f *cutoverHolderFixture, dir string, recordBefore []byte) {
	t.Helper()
	recordAfter, err := os.ReadFile(f.recordPath)
	if err != nil || !bytes.Equal(recordAfter, recordBefore) {
		t.Fatalf("standalone shard record changed after cutover: %q (%v)", recordAfter, err)
	}
	records := 0
	entries, err := os.ReadDir(filepath.Join(dir, "holders-go", "shards"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			records++
		}
	}
	if records != 1 {
		t.Fatalf("standalone shard records after cutover = %d, want 1", records)
	}
	if got := f.svc.State(); got != "accepting" {
		t.Fatalf("standalone shard holder state = %s, want accepting", got)
	}
	if ep := f.svc.Endpoint(); ep.ID != f.record.ID || ep.ProtocolVersion != 1 {
		t.Fatalf("standalone shard identity changed: %+v", ep)
	}
	// A production 0.56 Hub (Core-required shards) must not discover, adopt or
	// resurrect the old standalone shard namespace during its startup scan.
	prod := holderhub.New(holderhub.Options{
		Legacy:            wsholder.New(wsholder.Options{Dir: t.TempDir()}),
		Core:              f.manager,
		RequireCoreShards: true,
		OnExit:            f.onExit,
	})
	prod.Scan()
	listing := prod.Snapshot()
	if len(listing.Holders) != 0 || listing.Incomplete {
		prod.Close()
		t.Fatalf("production 0.56 scan resurrected standalone shard inventory: %+v", listing)
	}
	prod.Close()
	if again, err := os.ReadFile(f.recordPath); err != nil || !bytes.Equal(again, recordBefore) {
		t.Fatalf("production 0.56 scan changed standalone shard record: %q (%v)", again, err)
	}
}
