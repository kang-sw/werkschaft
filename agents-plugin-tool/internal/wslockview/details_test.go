package wslockview

import (
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
)

func TestCallReasonProjectionPreservesHostedIntentAndNotice(t *testing.T) {
	p, f := fixture(t)
	f.attempts = []wslock.Attempt{
		{ID: "holder", Phase: "held", Liveness: wslock.Alive},
		{ID: "waiter", Phase: "waiting", Liveness: wslock.Alive, Position: 1},
	}
	for _, id := range []string{"holder", "waiter"} {
		p.Track(id, execjob.LockMeta{Lane: "build", CallReason: id + " intent", Notice: "profile notice"})
		// Older controller wakes do not carry caller intent.
		if err := p.Wake(WakeMeta{Domain: id, Lane: "build", Notice: "controller notice"}); err != nil {
			t.Fatal(err)
		}
	}
	state, err := p.CachedState()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []Attempt{state.Lanes[0].Holders[0], state.Lanes[0].Waiters[0]} {
		if a.CallReason != a.Domain+" intent" || a.Notice != "profile notice" {
			t.Fatalf("metadata lost=%+v", a)
		}
	}
	p.Track("remote", execjob.LockMeta{Profile: "builder", Lane: "build", CallReason: "remote intent", Notice: "remote notice"})
	if err := p.Wake(WakeMeta{Domain: "remote", Lane: "build", Profile: "builder", Event: "queued", Notice: "remote notice"}); err != nil {
		t.Fatal(err)
	}
	state, err = p.CachedState()
	if err != nil {
		t.Fatal(err)
	}
	if a := state.Remote[0].Attempts[0]; a.CallReason != "remote intent" || a.Notice != "remote notice" {
		t.Fatalf("remote metadata lost=%+v", a)
	}
	listings, io := p.CountFileIO()
	for i := 0; i < 10; i++ {
		cached, err := p.CachedState()
		if err != nil || cached.Remote[0].Attempts[0].CallReason != "remote intent" {
			t.Fatal("cached intent lost")
		}
	}
	if after, ops := p.CountFileIO(); after != listings || ops != io {
		t.Fatalf("cached reads touched files: listings %d->%d, ops %+v->%+v", listings, after, io, ops)
	}
}
