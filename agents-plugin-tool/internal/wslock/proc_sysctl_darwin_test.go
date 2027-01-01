//go:build darwin

package wslock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

func TestDarwinProcSysctlLengthsAndErrors(t *testing.T) {
	const size = uintptr(unix.SizeofKinfoProc)
	for _, tc := range []struct {
		name        string
		probe, read uintptr
		probeErr    error
		readErr     error
		wantCount   int
		wantErr     bool
	}{
		{name: "empty"},
		{name: "misaligned probe", probe: size + 1, wantErr: true},
		{name: "probe error", probe: size, probeErr: unix.EIO, wantErr: true},
		{name: "probe ENOMEM is returned", probeErr: unix.ENOMEM, wantErr: true},
		{name: "partial read error", probe: 2 * size, read: size, readErr: unix.EPERM, wantErr: true},
		{name: "misaligned read", probe: 2 * size, read: size + 1, wantErr: true},
		{name: "read exceeds probe", probe: size, read: 2 * size, wantErr: true},
		{name: "empty read", probe: 2 * size},
		{name: "shrink with spare capacity", probe: 2 * size, read: size, wantCount: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			pool := newDarwinProcPool(func(buf []unix.KinfoProc, n *uintptr) error {
				if buf == nil {
					if *n != 0 {
						t.Fatalf("probe oldlen=%d, want zero", *n)
					}
					*n = tc.probe
					return tc.probeErr
				}
				reads++
				if *n != tc.probe || len(buf) != int(tc.probe/size) {
					t.Fatalf("read oldlen=%d len=%d, want fresh probe %d", *n, len(buf), tc.probe)
				}
				for i := range buf {
					buf[i] = fakeDarwinProc(20+i, 2)
				}
				*n = tc.read
				return tc.readErr
			})
			lease := pool.acquire()
			func() {
				defer lease.release()
				// Old contents extend beyond both the new probe and returned view.
				lease.buf = make([]unix.KinfoProc, 4)
				for i := range lease.buf {
					lease.buf[i] = fakeDarwinProc(90+i, 9)
				}
				got, err := lease.snapshot()
				if (err != nil) != tc.wantErr {
					t.Fatalf("snapshot err=%v, wantErr=%v", err, tc.wantErr)
				}
				if tc.wantErr {
					if got != nil {
						t.Fatalf("error exposed stale/partial records: %v", got)
					}
					want := tc.probeErr
					if want == nil {
						want = tc.readErr
					}
					if want != nil && !errors.Is(err, want) {
						t.Fatalf("err=%v, want %v", err, want)
					}
				} else if len(got) != tc.wantCount || cap(got) != tc.wantCount {
					t.Fatalf("view len/cap=%d/%d, want %d", len(got), cap(got), tc.wantCount)
				}
				if tc.probe == 0 && got != nil {
					t.Fatal("zero probe must return nil")
				}
				if tc.wantCount > 0 && got[0].Proc.P_pid != 20 {
					t.Fatalf("stale record: %v", got[0])
				}
				wantReads := 1
				if tc.probeErr != nil || tc.probe == 0 || tc.probe%size != 0 {
					wantReads = 0
				}
				if reads != wantReads {
					t.Fatalf("reads=%d, want %d", reads, wantReads)
				}
			}()
			requireDarwinProcCleared(t, lease)
		})
	}
}

func requireDarwinProcCleared(t *testing.T, lease *darwinProcLease) {
	t.Helper()
	if lease.n != 0 {
		t.Fatalf("released oldlen=%d", lease.n)
	}
	for i, kp := range lease.buf[:cap(lease.buf)] {
		if !reflect.DeepEqual(kp, unix.KinfoProc{}) {
			t.Fatalf("released record %d retains data", i)
		}
	}
}

func TestDarwinProcSysctlENOMEMReprobes(t *testing.T) {
	for _, finalErr := range []error{nil, unix.EIO} {
		t.Run(fmt.Sprint(finalErr), func(t *testing.T) {
			const retries = 32
			probes, reads := 0, 0
			pool := newDarwinProcPool(func(buf []unix.KinfoProc, n *uintptr) error {
				if buf == nil {
					probes++
					*n = uintptr(probes * unix.SizeofKinfoProc)
					return nil
				}
				reads++
				if probes != reads || *n != uintptr(probes*unix.SizeofKinfoProc) || len(buf) != probes {
					t.Fatalf("probe/read=%d/%d oldlen=%d len=%d", probes, reads, *n, len(buf))
				}
				buf[0] = fakeDarwinProc(100+reads, int32(reads))
				if reads <= retries {
					*n = uintptr((probes + 1) * unix.SizeofKinfoProc)
					return unix.ENOMEM
				}
				*n = unix.SizeofKinfoProc
				return finalErr
			})
			lease := pool.acquire()
			defer lease.release()
			got, err := lease.snapshot()
			if !errors.Is(err, finalErr) || probes != retries+1 || reads != probes {
				t.Fatalf("err=%v probes=%d reads=%d", err, probes, reads)
			}
			if finalErr != nil {
				if got != nil {
					t.Fatal("error exposed partial retry data")
				}
			} else if len(got) != 1 || cap(got) != 1 || got[0].Proc.P_pid != 100+retries+1 {
				t.Fatalf("retry result=%v", got)
			}
		})
	}
}

func TestDarwinProcSysctlReuseAndRetention(t *testing.T) {
	pid := 20
	pool := newDarwinProcPool(func(buf []unix.KinfoProc, n *uintptr) error {
		*n = unix.SizeofKinfoProc
		if buf != nil {
			buf[0] = fakeDarwinProc(pid, int32(pid))
		}
		return nil
	})
	var address *unix.KinfoProc
	for i := 0; i < 64; i++ {
		func() {
			lease := pool.acquire()
			defer lease.release()
			got, err := lease.snapshot()
			if err != nil || len(got) != 1 || got[0].Proc.P_pid != int32(pid) {
				t.Fatalf("capture=%v err=%v", got, err)
			}
			if address != nil && address != &got[0] {
				t.Fatal("sequential capture did not reuse backing storage")
			}
			address = &got[0]
			pid++
		}()
	}

	leases := make([]*darwinProcLease, darwinProcIdleSlots+3)
	for i := range leases {
		leases[i] = pool.acquire()
		leases[i].buf = make([]unix.KinfoProc, darwinProcBufferMaxBytes/unix.SizeofKinfoProc)
	}
	for _, lease := range leases {
		lease.release()
	}
	if len(pool.idle) != darwinProcIdleSlots {
		t.Fatalf("idle slots=%d", len(pool.idle))
	}
	bytes := 0
	for range darwinProcIdleSlots {
		lease := pool.acquire()
		bytes += cap(lease.buf) * unix.SizeofKinfoProc
		requireDarwinProcCleared(t, lease)
	}
	if bytes > darwinProcIdleSlots*darwinProcBufferMaxBytes {
		t.Fatalf("retained bytes=%d", bytes)
	}
	oversized := pool.acquire()
	oversized.buf = make([]unix.KinfoProc, darwinProcBufferMaxBytes/unix.SizeofKinfoProc+1)
	oversized.buf = oversized.buf[:1]
	oversized.release()
	reused := pool.acquire()
	defer reused.release()
	if reused != oversized || reused.buf != nil {
		t.Fatal("oversized backing capacity was retained")
	}
}

func TestDarwinProcSysctlWrapperCleanup(t *testing.T) {
	for _, wrapper := range []string{"cache", "proof"} {
		for _, stage := range []string{"probe", "read", "getsid"} {
			if wrapper == "cache" && stage == "getsid" {
				continue
			}
			for _, panics := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/panic=%v", wrapper, stage, panics), func(t *testing.T) {
					failing := true
					fail := func() error {
						if panics {
							panic("capture failed")
						}
						return unix.EIO
					}
					pool := newDarwinProcPool(func(buf []unix.KinfoProc, n *uintptr) error {
						*n = 2 * unix.SizeofKinfoProc
						if buf == nil {
							if failing && stage == "probe" {
								return fail()
							}
							return nil
						}
						for i := range buf {
							buf[i] = fakeDarwinProc(20+i, 1)
						}
						if failing && stage == "read" {
							return fail()
						}
						return nil
					})
					seed := pool.acquire()
					seed.buf = make([]unix.KinfoProc, 4)
					seed.release()
					clock := newDarwinFakeClock()
					cache := &darwinSnapshotCache{pool: pool, now: clock.Now, ttl: time.Second}
					d := &darwinDomain{identity: Identity{PID: 10, Start: fakeTreeStart(1)}}
					run := func() error {
						if wrapper == "cache" {
							_, err := cache.get(time.Time{})
							return err
						}
						_, err := d.scanWindowFrom(context.Background(), &unixProofWindow{}, pool, func(int) (int, error) {
							if failing && stage == "getsid" {
								return 0, fail()
							}
							return 99, nil
						})
						return err
					}
					var recovered any
					var err error
					func() {
						defer func() { recovered = recover() }()
						err = run()
					}()
					if panics {
						if recovered != "capture failed" {
							t.Fatalf("panic=%v", recovered)
						}
					} else if !errors.Is(err, unix.EIO) {
						t.Fatalf("err=%v, want EIO", err)
					}
					if len(pool.idle) != 1 || cache.inflight != nil || cache.current != nil {
						t.Fatal("failed wrapper retained its lease or published a result")
					}
					reused := pool.acquire()
					requireDarwinProcCleared(t, reused)
					if reused != seed {
						t.Fatal("wrapper did not return its original lease")
					}
					reused.release()
					failing = false
					if err := run(); err != nil {
						t.Fatalf("retry after cleanup: %v", err)
					}
				})
			}
		}
	}
}

func TestDarwinProcSysctlIndexOwnsCopies(t *testing.T) {
	clock := newDarwinFakeClock()
	reads := 0
	zombie := fakeTreeProc(30, 10, 3)
	zombie.Proc.P_stat = darwinSZOMB
	table := []unix.KinfoProc{fakeTreeProc(10, 1, 1), fakeTreeProc(20, 10, 2), zombie}
	var cache *darwinSnapshotCache
	pool := newDarwinProcPool(func(buf []unix.KinfoProc, n *uintptr) error {
		if !cache.mu.TryLock() {
			return errors.New("cache mutex held during sysctl")
		}
		cache.mu.Unlock()
		*n = uintptr(len(table) * unix.SizeofKinfoProc)
		if buf != nil {
			reads++
			copy(buf, table)
		}
		return nil
	})
	cache = &darwinSnapshotCache{pool: pool, now: clock.Now, ttl: time.Second}
	first, err := cache.get(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	again, err := cache.get(time.Time{})
	if err != nil || again != first || reads != 1 {
		t.Fatalf("cached get err=%v reads=%d", err, reads)
	}
	table = []unix.KinfoProc{fakeTreeProc(40, 1, 4), fakeTreeProc(50, 40, 5), fakeTreeProc(60, 50, 6)}
	clock.Advance(time.Second)
	second, err := cache.get(clock.Now())
	if err != nil || second == first || reads != 2 {
		t.Fatalf("refresh err=%v reads=%d", err, reads)
	}
	if !reflect.DeepEqual(first.live, map[int]uint64{10: fakeTreeStart(1), 20: fakeTreeStart(2)}) ||
		!reflect.DeepEqual(first.zombies, map[int]uint64{30: fakeTreeStart(3)}) ||
		!reflect.DeepEqual(first.children, map[int][]int{1: {10}, 10: {20}}) {
		t.Fatalf("published index changed after reuse: %+v", first)
	}
	if start, _, ok := second.lookup(50); !ok || start != fakeTreeStart(5) {
		t.Fatalf("new index missed fresh data: %+v", second)
	}
}

func TestDarwinProcSysctlProofFreshOverwrite(t *testing.T) {
	d := &darwinDomain{identity: Identity{PID: 10, Start: fakeTreeStart(1)}}
	probes, reads := 0, 0
	var first *unix.KinfoProc
	var s1 []unix.KinfoProc
	calls := []int{}
	pool := newDarwinProcPool(func(buf []unix.KinfoProc, n *uintptr) error {
		if !d.mu.TryLock() {
			return errors.New("domain mutex held during sysctl")
		}
		d.mu.Unlock()
		*n = 2 * unix.SizeofKinfoProc
		if buf == nil {
			probes++
			return nil
		}
		reads++
		if reads%2 == 1 {
			buf[0], buf[1] = fakeDarwinProc(20, 1), fakeDarwinProc(30, 2)
			first, s1 = &buf[0], buf
		} else {
			if &buf[0] != first || !reflect.DeepEqual(calls[len(calls)-2:], []int{20, 30}) {
				return errors.New("S2 did not reuse scratch after S1 getsid pass")
			}
			buf[0], buf[1] = fakeDarwinProc(20, 1), fakeDarwinProc(40, 3)
		}
		return nil
	})
	getsid := func(pid int) (int, error) {
		calls = append(calls, pid)
		if pid == 20 || pid == 30 {
			if s1[0].Proc.P_pid != 20 || s1[1].Proc.P_pid != 30 {
				return 0, errors.New("S1 overwritten during getsid")
			}
		}
		return 99, nil
	}
	for i := 0; i < 2; i++ {
		// Force getsid on both windows; a proof must still capture S1 and S2.
		d.nonmembers = nil
		members, err := d.scanWindowFrom(context.Background(), &unixProofWindow{}, pool, getsid)
		if err != nil || len(members) != 0 {
			t.Fatalf("proof members=%v err=%v", members, err)
		}
		if !reflect.DeepEqual(d.nonmembers, map[int]uint64{20: fakeTreeStart(1)}) {
			t.Fatalf("S1 identities corrupted by S2 overwrite: %v", d.nonmembers)
		}
	}
	if probes != 4 || reads != 4 || !reflect.DeepEqual(calls, []int{20, 30, 40, 20, 30, 40}) {
		t.Fatalf("probes=%d reads=%d getsid=%v", probes, reads, calls)
	}
}

func TestDarwinProcSysctlDerivedMapsOwnCopies(t *testing.T) {
	table := []unix.KinfoProc{fakeDarwinProc(20, 1), fakeDarwinProc(30, 2)}
	pool := newDarwinProcPool(func(buf []unix.KinfoProc, n *uintptr) error {
		*n = uintptr(len(table) * unix.SizeofKinfoProc)
		copy(buf, table)
		return nil
	})
	lease := pool.acquire()
	defer lease.release()
	s1, err := lease.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	members, starts, checked, foreign, vanished, err := scanDarwinSnapshot(s1, 10, 0, nil, os.Getuid(), os.Geteuid(), nil, func(pid int) (int, error) {
		if pid == 20 {
			return 10, nil
		}
		return 99, nil
	})
	if err != nil || vanished || len(foreign) != 0 {
		t.Fatalf("derivation err=%v vanished=%v foreign=%v", err, vanished, foreign)
	}
	table[0], table[1] = fakeDarwinProc(40, 3), fakeDarwinProc(50, 4)
	s2, err := lease.snapshot()
	if err != nil || &s1[0] != &s2[0] {
		t.Fatalf("overwrite err=%v", err)
	}
	if len(members) != 1 || members[0].pid != 20 || members[0].start != fakeTreeStart(1) ||
		!reflect.DeepEqual(starts, map[int]uint64{20: fakeTreeStart(1), 30: fakeTreeStart(2)}) ||
		!reflect.DeepEqual(checked, map[int]uint64{30: fakeTreeStart(2)}) {
		t.Fatalf("derived data changed: members=%v starts=%v checked=%v", members, starts, checked)
	}
}

func TestDarwinProcSysctlExhaustedPoolDuringConsumer(t *testing.T) {
	pool := newDarwinProcPool(func(buf []unix.KinfoProc, n *uintptr) error {
		*n = unix.SizeofKinfoProc
		if buf != nil {
			buf[0] = fakeDarwinProc(20, 1)
		}
		return nil
	})
	// Fill the idle list before reserving every retained lease.
	seeds := []*darwinProcLease{pool.acquire(), pool.acquire()}
	for _, lease := range seeds {
		lease.buf = make([]unix.KinfoProc, 1)
		lease.release()
	}
	reserved := pool.acquire()
	defer reserved.release()
	entered, gate, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var release sync.Once
	unblock := func() { release.Do(func() { close(gate) }) }
	var scanErr error
	d := &darwinDomain{identity: Identity{PID: 10, Start: fakeTreeStart(1)}}
	go func() {
		defer close(done)
		_, scanErr = d.scanWindowFrom(context.Background(), &unixProofWindow{}, pool, func(int) (int, error) {
			close(entered)
			<-gate
			return 10, nil
		})
	}()
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "consumer exits", done)
	})
	wstestutil.WaitSignal(t, "consumer holds the other retained lease", entered)
	if len(pool.idle) != 0 {
		t.Fatal("fixture did not exhaust retained leases")
	}
	extraDone := make(chan struct{})
	var extraErr error
	go func() {
		defer close(extraDone)
		lease := pool.acquire()
		defer lease.release()
		got, err := lease.snapshot()
		extraErr = err
		if err == nil {
			if &got[0] == &seeds[0].buf[0] || &got[0] == &seeds[1].buf[0] {
				extraErr = errors.New("concurrent active leases alias")
			}
			got[0] = fakeDarwinProc(99, 9)
		}
	}()
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "overflow capture exits", extraDone)
	})
	wstestutil.WaitSignal(t, "overflow capture finishes while consumer is blocked", extraDone)
	if extraErr != nil {
		t.Fatal(extraErr)
	}
	// The consumer is still gated, so its raw S1 must remain intact.
	active := seeds[1]
	if reserved == active {
		active = seeds[0]
	}
	if active.buf[0].Proc.P_pid != 20 {
		t.Fatal("overflow capture corrupted active S1")
	}
	unblock()
	wstestutil.WaitSignal(t, "proof consumer finishes", done)
	if scanErr != nil {
		t.Fatal(scanErr)
	}
}

func TestDarwinProcSysctlAllocations(t *testing.T) {
	table := make([]unix.KinfoProc, 64)
	pool := newDarwinProcPool(func(buf []unix.KinfoProc, n *uintptr) error {
		*n = uintptr(len(table) * unix.SizeofKinfoProc)
		copy(buf, table)
		return nil
	})
	capture := func(fresh bool) {
		lease := pool.acquire()
		defer lease.release()
		if fresh {
			lease.buf = nil
		}
		if got, err := lease.snapshot(); err != nil || len(got) != len(table) {
			panic("allocation fixture capture failed")
		}
	}
	fresh := testing.AllocsPerRun(100, func() { capture(true) })
	warm := testing.AllocsPerRun(100, func() { capture(false) })
	t.Logf("same-sized capture allocations: fresh=%g warm=%g", fresh, warm)
	if warm >= fresh {
		t.Fatalf("reuse did not reduce allocations: fresh=%g warm=%g", fresh, warm)
	}
}

func TestDarwinProcSysctlLiveGCParity(t *testing.T) {
	request, started, completed := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-request:
				select {
				case started <- struct{}{}:
				case <-stop:
					return
				}
				runtime.GC()
				select {
				case completed <- struct{}{}:
				case <-stop:
					return
				}
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		wstestutil.WaitSignal(t, "collector exits", done)
	})
	pool := newDarwinProcPool(func(buf []unix.KinfoProc, n *uintptr) error {
		runtime.GC()
		return darwinProcSysctl(buf, n)
	})
	lease := pool.acquire()
	defer lease.release()
	for i := 0; i < 4; i++ {
		request <- struct{}{}
		wstestutil.WaitSignal(t, "concurrent collector begins", started)
		procs, err := lease.snapshot()
		if err != nil {
			t.Fatal(err)
		}
		own := buildDarwinProcIndex(time.Time{}, procs)
		upstream, err := unix.SysctlKinfoProcSlice("kern.proc.all")
		if err != nil {
			t.Fatal(err)
		}
		other := buildDarwinProcIndex(time.Time{}, upstream)
		for _, pid := range []int{os.Getpid(), os.Getppid()} {
			start, zombie, ok := own.lookup(pid)
			want, wantZombie, present := other.lookup(pid)
			if !ok || !present || start == 0 || start != want || zombie != wantZombie {
				t.Fatalf("pid=%d native=(%d,%v,%v) upstream=(%d,%v,%v)", pid, start, zombie, ok, want, wantZombie, present)
			}
		}
		for _, table := range [][]unix.KinfoProc{procs, upstream} {
			for _, kp := range table {
				if int(kp.Proc.P_pid) == os.Getpid() && int(kp.Eproc.Ppid) != os.Getppid() {
					t.Fatalf("own PPID=%d, want %d", kp.Eproc.Ppid, os.Getppid())
				}
			}
		}
		wstestutil.WaitSignal(t, "concurrent collector completes", completed)
	}
}
