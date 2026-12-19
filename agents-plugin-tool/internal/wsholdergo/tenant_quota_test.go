package wsholdergo

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type tenantQuotaInput struct {
	raw              *fakeInput
	entered, release chan struct{}
	once             sync.Once
}

func (w *tenantQuotaInput) Write(b []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	<-w.release
	return w.raw.Write(b)
}
func (w *tenantQuotaInput) Close() error { return w.raw.Close() }

type tenantQuotaProcess struct {
	*fakeShardProcess
	input *tenantQuotaInput
}

func (p *tenantQuotaProcess) Stdin() io.WriteCloser { return p.input }

type tenantQuotaStarter struct {
	*fakeShardStarter
	release chan struct{}
	entered chan struct{}
}

func (s *tenantQuotaStarter) Start(ctx context.Context, spec SpawnSpec) (Process, error) {
	raw, err := s.fakeShardStarter.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	p := raw.(*fakeShardProcess)
	return &tenantQuotaProcess{p, &tenantQuotaInput{raw: &p.in, entered: s.entered, release: s.release}}, nil
}

func TestTenantQuotaIndependentStdinAndOutputSaturation(t *testing.T) {
	release := make(chan struct{})
	// Each blocked process signals its own input entry.
	starter := &tenantQuotaStarter{fakeShardStarter: newFakeShardStarter(os.Getpid()), release: release}
	var releaseOnce sync.Once
	f := newTenantTestFixture(t, func(o *Options) {
		build := o.ShardAdapters
		o.ShardAdapters = func(name, dir string, diagnostics io.Writer) (ShardStarter, error) {
			if name == "agy" {
				return starter, nil
			}
			return build(name, dir, diagnostics)
		}
	})
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	collect(t, f.c) // Drain normal output events while exercising the real rings.
	var target []Status
	for n := uint64(1); n <= 3; n++ {
		o := tenantTestLaunch(n, ShardKey{Harness: "agy"})
		o.RingBytes = 16 << 20
		id, err := f.c.ShardLaunch(testContext(t), o)
		if err != nil {
			t.Fatal(err)
		}
		// Start snapshots the per-process gate before any input can arrive.
		starter.entered = make(chan struct{})
		st := tenantTestSpawn(t, f.c, id)
		target = append(target, st)
		if n <= 2 {
			if accepted, err := f.c.Stdin(testContext(t), id, st.AttachmentEpoch, bytes.Repeat([]byte("i"), 256<<10), false); err != nil || accepted != 256<<10 {
				t.Fatalf("stdin accepted=%d err=%v", accepted, err)
			}
			wstestutil.WaitSignal(t, "tenant process stdin blocked", starter.entered)
		}
	}
	owner := tenantTestOwner(t, f.s, target[0].ChildID)
	for _, st := range []Status{target[0], target[2]} {
		accepted, err := f.c.Stdin(testContext(t), st.ChildID, st.AttachmentEpoch, []byte("!"), false)
		code(t, err, "capacity")
		if accepted != 0 {
			t.Fatal("stdin overflow acknowledged bytes")
		}
	}
	owner.mu.Lock()
	if owner.stdinBytes != 512<<10 || owner.nonExecStdin != 512<<10 || owner.execStdin != 0 ||
		owner.children[target[0].ChildID].inputBytes != 256<<10 {
		t.Errorf("stdin=%d worker=%d exec=%d child=%d", owner.stdinBytes, owner.nonExecStdin, owner.execStdin, owner.children[target[0].ChildID].inputBytes)
	}
	owner.mu.Unlock()

	sibling := f.launch(t, 4, ShardKey{Harness: "codex"})
	siblingStatus := tenantTestSpawn(t, f.c, sibling)
	core, err := f.c.Reserve(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	coreStatus := tenantTestSpawn(t, f.c, core)
	tenantQueueProgress(t, f.c, siblingStatus, f.factory.at(0).processAt(0).fakeProcess)
	tenantQueueProgress(t, f.c, coreStatus, f.s.opts.Starter.(*fakeShardStarter).processAt(0).fakeProcess)

	// Two 16 MiB rings exceed the real aggregate 16 MiB tenant cap. Feed
	// stdout through the process readers so totals, eviction and queues all run.
	block := append(bytes.Repeat([]byte("o"), (64<<10)-1), '\n')
	for i, count := range []int{128, 144} {
		for n := 0; n < count; n++ {
			if _, err := starter.processAt(i).outWriter.Write(block); err != nil {
				t.Fatal(err)
			}
		}
		want := uint64(count * len(block))
		wstestutil.Wait(t, "saturated output read", func() (bool, string) {
			st, err := f.c.Status(testContext(t), target[i].ChildID)
			return err == nil && st.Totals.Stdout == want, fmt.Sprintf("total=%d want=%d err=%v", st.Totals.Stdout, want, err)
		})
	}
	siblingOwner := tenantTestOwner(t, f.s, sibling)
	wstestutil.Wait(t, "sibling and Core stdin charges drained", func() (bool, string) {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		return siblingOwner.stdinBytes == 0 && f.s.stdinBytes == 0,
			fmt.Sprintf("sibling=%d Core=%d", siblingOwner.stdinBytes, f.s.stdinBytes)
	})
	owner.mu.Lock()
	retained := owner.outputBytes
	first := owner.children[target[0].ChildID].ring.first()
	siblingOutput := siblingOwner.outputBytes
	coreOutput := f.s.outputBytes
	if retained > 16<<20 || retained < (16<<20)-(128<<10) || first <= 1 ||
		siblingOutput == 0 || coreOutput == 0 || owner.stdinBytes != 512<<10 ||
		siblingOwner.stdinBytes != 0 || f.s.stdinBytes != 0 {
		t.Errorf("tenant output=%d first=%d sibling=%d Core=%d stdin=%d/%d/%d",
			retained, first, siblingOutput, coreOutput, owner.stdinBytes, siblingOwner.stdinBytes, f.s.stdinBytes)
	}
	owner.mu.Unlock()
	tenantQueueProgress(t, f.c, siblingStatus, f.factory.at(0).processAt(0).fakeProcess)
	tenantQueueProgress(t, f.c, coreStatus, f.s.opts.Starter.(*fakeShardStarter).processAt(0).fakeProcess)
	tenantQueuePTYProgress(t)
	releaseOnce.Do(func() { close(release) })
	wstestutil.Wait(t, "tenant stdin charge released after write", func() (bool, string) {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		return owner.stdinBytes == 0 && owner.nonExecStdin == 0, fmt.Sprint(owner.stdinBytes)
	})
	for i := 0; i < 2; i++ {
		p := starter.processAt(i)
		p.in.mu.Lock()
		n := len(p.in.data)
		p.in.mu.Unlock()
		if n != 256<<10 {
			t.Fatalf("process %d delivered %d input bytes", i, n)
		}
	}
}

func TestTenantQuotaLifetime64RetiresWithoutFixtureHold(t *testing.T) {
	f := newTenantTestFixture(t)
	var first *Service
	for n := uint64(1); n <= 64; n++ {
		id := f.launch(t, n, ShardKey{Harness: "agy"})
		owner := tenantTestOwner(t, f.s, id)
		if first == nil {
			first = owner
		}
		if owner != first {
			t.Fatalf("replaced tenant before allocation %d", n)
		}
		f.clock.Advance(20 * time.Second)
	}
	wstestutil.WaitSignal(t, "64th reservation expiry retires tenant", first.Done())
	first.mu.Lock()
	allocation := first.allocation
	first.mu.Unlock()
	if allocation != 64 {
		t.Fatalf("lifetime allocation=%d", allocation)
	}
	id := f.launch(t, 65, ShardKey{Harness: "agy"})
	if tenantTestOwner(t, f.s, id) == first || tenantTestPrefix(id) != tenantTestID(tenantTestBoot, 65) {
		t.Fatal("lifetime replacement reused the retired identity")
	}
	if f.s.State() != "accepting" {
		t.Fatal("tenant exhaustion retired Core")
	}
}
