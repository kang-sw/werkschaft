package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCoreShardPressureResumesHubDeliveryBeforeDurableAck(t *testing.T) {
	var f *coreShardFixture
	f = newCoreShardFixture(t, func(o *core.Options) {
		// A status with a 12 KiB session fits alone, but concurrent retained
		// replies exceed this physical budget before the tenant's 1 MiB cap.
		o.Limits.ConnectionBytes = 96 << 10
		o.Starter = core.StartFunc(func(ctx context.Context, spec core.SpawnSpec) (core.Process, error) {
			return (&coreShardStarter{fixture: f}).Start(ctx, spec)
		})
	})
	sink := newShardRecorderSink()
	f.h.AddSink(sink)
	session := json.RawMessage(`{"kind":"worker","padding":"` + strings.Repeat("s", 12<<10) + `"}`)
	id, err := f.h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{Session: session, RingBytes: 4096},
		wsholder.ShardKey{Harness: "agy"})
	if err != nil {
		t.Fatal(err)
	}
	target := coreShardSpawn(t, f, f.h, id)
	siblingID := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "codex"})
	sibling := coreShardSpawn(t, f, f.h, siblingID)
	nativeID := reserve(t, f.h, f.g, "worker")
	native := coreShardSpawn(t, f, f.h, nativeID)
	e := entryOf(f.h, id)
	f.h.mu.Lock()
	owner, epoch := e.attachedClient, e.ownedEpoch
	shared := owner != nil && epoch != 0 && f.h.entries[siblingID].attachedClient == owner &&
		f.h.entries[nativeID].attachedClient == owner
	f.h.mu.Unlock()
	if !shared {
		t.Fatal("target, sibling and native Core must already share the authenticated Hub connection")
	}
	auths, attaches := f.wire.count("auth"), f.wire.count("attach")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	type durableResult struct {
		Descriptor wsholder.Descriptor
		Exit       wsholder.Exit
		Output     string
	}
	store := filepath.Join(f.root, "pressure-exit.json")
	const output = "target after capacity release\n"
	var persisted, ackProof atomic.Int32
	f.h.opts.OnExit = func(d wsholder.Descriptor, exit wsholder.Exit) error {
		// The callback must observe actual ordered consumer delivery before
		// persisting. It never holds an exit, fakes Ack or suppresses expiry.
		if d.ID != id || d.StartedAt == 0 || exit.ExitCode == nil || *exit.ExitCode != 7 ||
			exit.StoppedAt == "" || sink.output(id) != output || coreShardExitCount(sink, id) != 1 ||
			f.wire.count("ack") != 0 {
			return errors.New("output/exit delivery and durability must precede the first real Ack")
		}
		b, err := json.Marshal(durableResult{d, exit, sink.output(id)})
		if err == nil {
			err = os.WriteFile(store, b, 0600)
		}
		if err == nil {
			persisted.Add(1)
		}
		return err
	}

	entered, release := make(chan struct{}), make(chan struct{})
	var gated atomic.Bool
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	// This is the existing server-side Hooks.WrapConn observer. Stop one real
	// status write, allowing concurrent real status snapshots to fill the
	// physical queue. No transport counters or subscriptions are fabricated.
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "status" {
			var rep struct {
				OK     bool        `json:"ok"`
				Result core.Status `json:"result"`
			}
			if err := json.Unmarshal(b, &rep); err != nil {
				return nil, err
			}
			if rep.OK && rep.Result.ChildID == e.raw && gated.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
		}
		if op == "ack" {
			b, err := os.ReadFile(store)
			var saved durableResult
			if err != nil || json.Unmarshal(b, &saved) != nil || saved.Descriptor.ID != id ||
				saved.Output != output || saved.Exit.ExitCode == nil || *saved.Exit.ExitCode != 7 ||
				persisted.Load() != 1 || coreShardExitCount(sink, id) != 1 {
				return nil, errors.New("real Ack reached Core before a reopenable durable output/exit")
			}
			ackProof.Add(1)
		}
		return b, nil
	})
	// Release before fixture teardown and join every caller even on failure.
	// Cancelling the callers also bounds failure cleanup without a raw timer.
	const calls = 24
	results := make(chan error, calls)
	var callers sync.WaitGroup
	t.Cleanup(func() {
		unblock()
		cancel()
		done := make(chan struct{})
		go func() { callers.Wait(); close(done) }()
		wstestutil.WaitSignal(t, "pressure callers joined", done)
		f.wire.setReply(nil)
	})
	statuses := f.wire.count("status")
	call := func() {
		callers.Add(1)
		go func() {
			defer callers.Done()
			st, err := owner.Status(ctx, e.raw)
			if err == nil && (st.ChildID != e.raw || st.State != "running" || st.AttachmentEpoch != epoch) {
				err = fmt.Errorf("queued status changed ownership: %+v", st)
			}
			results <- err
		}()
	}
	call()
	wstestutil.WaitSignal(t, "first real status holds the server writer", entered)
	for i := 1; i < calls; i++ {
		call()
	}
	wstestutil.Wait(t, "concurrent target statuses reached the held connection", func() (bool, string) {
		n := f.wire.count("status") - statuses
		return n == calls, fmt.Sprintf("requests=%d/%d", n, calls)
	})
	// A held shared writer does not stop Core dispatch or sibling execution.
	// These real children are the traffic under test, not retirement pins.
	for _, live := range []string{siblingID, nativeID} {
		st, err := f.c.Status(ctx, entryOf(f.h, live).raw)
		if err != nil || st.State != "running" || st.Acked {
			t.Fatalf("Core/sibling stopped under pressure: %+v %v", st, err)
		}
	}
	for _, p := range []*process{sibling, native} {
		if _, err := p.write.Write([]byte("during pressure\n")); err != nil {
			t.Fatal(err)
		}
	}
	unblock()
	unknown, success, refused := 0, 0, 0
	for i := 0; i < calls; i++ {
		select {
		case err := <-results:
			var wire *core.Error
			switch {
			case err == nil:
				success++
			case errors.As(err, &wire) && wire.Code == "outcome_unknown" && wire.Uncertain && !wire.PreAdmission:
				unknown++
			case errors.As(err, &wire) && wire.Code == "capacity" && wire.PreAdmission && !wire.Uncertain:
				refused++
			default:
				t.Fatalf("unexpected status result under pressure: %v", err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if success == 0 || unknown == 0 {
		t.Fatalf("pressure was not exercised: successful=%d capacity-rejected replies=%d", success, unknown)
	}
	t.Logf("real physical pressure: %d successful statuses, %d uncertain reply refusals, %d pre-admission capacity refusals", success, unknown, refused)
	for _, live := range []string{siblingID, nativeID} {
		wstestutil.Wait(t, "shared connection delivered sibling/Core output", func() (bool, string) {
			got := sink.output(live)
			return got == "during pressure\n", got
		})
		st, err := owner.Status(ctx, entryOf(f.h, live).raw)
		if err != nil || st.State != "running" {
			t.Fatalf("shared connection did not recover sibling/Core RPC: %+v %v", st, err)
		}
	}
	// All pressure calls have settled. Legacy suspension returned these same
	// uncertain replies but silently removed the subscription. Fresh output
	// must now reach the already attached Hub without Attach, Replay or Scan.
	if _, err := target.write.Write([]byte(output)); err != nil {
		t.Fatal(err)
	}
	target.finish()
	wstestutil.WaitSignal(t, "pressured tenant delivered exit and completed durable Ack", e.workerDone)
	b, err := os.ReadFile(store)
	var saved durableResult
	if err != nil || json.Unmarshal(b, &saved) != nil || saved.Descriptor.ID != id ||
		saved.Output != output || saved.Exit.ExitCode == nil || *saved.Exit.ExitCode != 7 ||
		saved.Exit.StoppedAt == "" {
		t.Fatalf("durable result cannot reopen: %s %v", b, err)
	}
	st, err := owner.Status(ctx, e.raw)
	if err != nil || !st.Acked || st.AttachmentEpoch != epoch {
		t.Fatalf("real Ack/ownership after pressure: %+v %v", st, err)
	}
	f.h.mu.Lock()
	stable := f.g.clients[harnessRole] == owner && e.attachedClient == owner &&
		e.ownedEpoch == epoch && !e.needsReattach && e.shardDurable && e.status.Acked && f.h.entries[id] == nil
	f.h.mu.Unlock()
	if !stable || f.wire.count("auth") != auths || f.wire.count("attach") != attaches ||
		f.wire.count("replay") != 0 || f.wire.count("ack") != 1 || ackProof.Load() != 1 ||
		persisted.Load() != 1 || coreShardExitCount(sink, id) != 1 ||
		f.wire.count("shutdown") != 0 || f.s.State() != "accepting" {
		t.Fatalf("pressure changed ownership/delivery: stable=%v auth=%d/%d attach=%d/%d Ack=%d proof=%d durable=%d exits=%d",
			stable, f.wire.count("auth"), auths, f.wire.count("attach"), attaches,
			f.wire.count("ack"), ackProof.Load(), persisted.Load(), coreShardExitCount(sink, id))
	}
	select {
	case <-owner.Done():
		t.Fatal("pressure closed the original Hub connection")
	default:
	}
}
