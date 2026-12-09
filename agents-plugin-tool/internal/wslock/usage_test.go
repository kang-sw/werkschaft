package wslock

import (
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestReadUsageCachedPeersAndOrder(t *testing.T) {
	l := &Lock{peers: map[string]*peer{
		"z-fake":    {domain: &fakeDomain{}},
		"a-missing": {},
	}}
	before := l.CountFileIO()
	for i := 0; i < 10; i++ {
		got := ReadUsage([]*Lock{nil, l, {}})
		missing := UsageNoHandle
		if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
			missing = UsageUnsupported
		}
		want := []UsageReading{
			{Attempt: "a-missing", Unavailable: missing},
			{Attempt: "z-fake", Unavailable: UsageUnsupported},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	if after := l.CountFileIO(); after != before {
		t.Fatalf("usage touched lock files: before=%+v after=%+v", before, after)
	}
	if got := ReadUsage(nil); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestReadUsageConcurrentDiscard(t *testing.T) {
	l := &Lock{peers: make(map[string]*peer)}
	for i := 0; i < 100; i++ {
		id := fmt.Sprint(i)
		l.peers[id] = &peer{domain: &fakeDomain{}}
	}
	start, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		<-start
		for i := 0; i < 100; i++ {
			l.discardPeer(fmt.Sprint(i))
		}
	}()
	close(start)
	for i := 0; i < 100; i++ {
		for _, r := range ReadUsage([]*Lock{l}) {
			if r.Unavailable != UsageUnsupported {
				t.Errorf("unexpected fake reading: %+v", r)
			}
		}
	}
	wstestutil.WaitSignal(t, "peer discard joined", done)
	if got := ReadUsage([]*Lock{l}); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestUsageJobRules(t *testing.T) {
	for _, tc := range []struct {
		flags uint32
		want  bool
	}{{0, false}, {0x2000, false}, {0x800, true}, {0x1000, true}, {0x1800, true}} {
		if got := jobUsageBreakaway(tc.flags); got != tc.want {
			t.Errorf("flags %#x: got %v want %v", tc.flags, got, tc.want)
		}
	}
	for _, tc := range []struct {
		err  error
		want string
	}{{nil, UsageNoHandle}, {syscall.Errno(5), UsageAccessDenied},
		{fmt.Errorf("open: %w", syscall.Errno(5)), UsageAccessDenied},
		{syscall.Errno(6), UsageNoHandle}} {
		if got := jobUsageReason(tc.err); got != tc.want {
			t.Errorf("error %v: got %q want %q", tc.err, got, tc.want)
		}
	}
	for _, tc := range []struct {
		current, assigned, width, want int
	}{{64, 0, 8, 128}, {64, 300, 8, 301}, {64, 300, 4, 302}, {1, 0, 4, 2}} {
		if got := jobPIDBufferWords(tc.current, tc.assigned, tc.width); got != tc.want {
			t.Errorf("buffer %+v: got %d", tc, got)
		}
	}
}

// Keep synchronization checks in this package independent of native domains.
func TestReadUsageParallelCalls(t *testing.T) {
	l := &Lock{peers: map[string]*peer{"fake": {domain: &fakeDomain{}}}}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				ReadUsage([]*Lock{l})
			}
		}()
	}
	wg.Wait()
}

func TestReadUsageOfFiltersCachedPeers(t *testing.T) {
	l := &Lock{peers: map[string]*peer{"own": {domain: &fakeDomain{}}, "other": {domain: &fakeDomain{}}, "missing": {}}}
	before := l.CountFileIO()
	for _, id := range []string{"own", "missing", "absent", ""} {
		got := ReadUsageOf([]*Lock{nil, l, {}}, id)
		want := 1
		if id == "absent" || id == "" {
			want = 0
		}
		if len(got) != want || want > 0 && got[0].Attempt != id {
			t.Fatalf("filter %q returned %+v", id, got)
		}
	}
	if len(ReadUsage([]*Lock{l})) != 3 {
		t.Fatal("all-attempt API was filtered")
	}
	if after := l.CountFileIO(); after != before {
		t.Fatal("filter touched lock files", before, after)
	}
}
