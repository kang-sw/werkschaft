package wslock

import (
	"errors"
	"reflect"
	"runtime"
	"testing"
)

type taskFixtureDomain struct {
	fakeDomain
	lock     *Lock
	unlocked bool
	members  map[int]uint64
	degraded bool
}

func (d *taskFixtureDomain) taskMembers() (map[int]uint64, bool) {
	if d.unlocked = d.lock.peersMu.TryLock(); d.unlocked {
		d.lock.peersMu.Unlock()
	}
	return d.members, d.degraded
}

func TestTaskDomainsReadCachedPeersOnly(t *testing.T) {
	id := func(pid int) Identity { return Identity{PID: pid, Start: uint64(pid) * 10} }
	l := &Lock{}
	full := &taskFixtureDomain{lock: l, members: map[int]uint64{1: 10, 2: 20}}
	empty := &taskFixtureDomain{lock: l, members: map[int]uint64{}, degraded: true}
	l.peers = map[string]*peer{
		"f-no-start": {identity: Identity{PID: 6}, domain: &fakeDomain{}},
		"e-no-pid":   {identity: Identity{Start: 5}, domain: &fakeDomain{}},
		"d-no-hook":  {identity: id(4)},
		"c-identity": {identity: id(3), domain: &fakeDomain{}},
		"b-empty":    {identity: id(2), domain: empty},
		"a-full":     {identity: id(1), domain: full},
	}
	before := l.CountFileIO()
	got := TaskDomains([]*Lock{nil, l, {}})
	want := []TaskDomain{
		{Attempt: "a-full", Identity: id(1), Members: map[int]uint64{1: 10, 2: 20}},
		{Attempt: "b-empty", Identity: id(2), Members: map[int]uint64{}, Degraded: true},
		// A Unix session needs only the identity. Windows needs the job.
		{Attempt: "c-identity", Identity: id(3), Degraded: runtime.GOOS == "windows"},
		{Attempt: "d-no-hook", Identity: id(4), Degraded: true},
		{Attempt: "e-no-pid", Identity: Identity{Start: 5}, Degraded: true},
		{Attempt: "f-no-start", Identity: Identity{PID: 6}, Degraded: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if !full.unlocked || !empty.unlocked {
		t.Fatal("the peer lock was held across a membership query")
	}
	if after := l.CountFileIO(); after != before {
		t.Fatalf("task domains touched lock files: before=%+v after=%+v", before, after)
	}
	if got := TaskDomains(nil); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestTaskVerifiedMembers(t *testing.T) {
	denied := errors.New("denied")
	verify := func(pid uint32) (uint64, error) {
		switch pid {
		case 8: // exited or reused
			return 0, nil
		case 9:
			return 0, denied
		}
		return uint64(pid) * 10, nil
	}
	for _, tc := range []struct {
		name     string
		pids     []uint32
		want     map[int]uint64
		complete bool
	}{
		{"empty", nil, map[int]uint64{}, true},
		{"members", []uint32{1, 2}, map[int]uint64{1: 10, 2: 20}, true},
		{"reused", []uint32{1, 8}, map[int]uint64{1: 10}, true},
		{"all gone", []uint32{8}, map[int]uint64{}, true},
		{"partial", []uint32{1, 9}, map[int]uint64{1: 10}, false},
		{"unknown", []uint32{8, 9}, nil, false},
	} {
		got, complete := verifiedMembers(tc.pids, verify)
		if !reflect.DeepEqual(got, tc.want) || complete != tc.complete {
			t.Errorf("%s: got %#v complete=%t", tc.name, got, complete)
		}
	}
}
