//go:build windows

package wslock

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func taskDomainOf(t *testing.T, d Domain) TaskDomain {
	t.Helper()
	id := d.Identity()
	got := TaskDomains([]*Lock{{peers: map[string]*peer{id.Domain: {identity: id, domain: d}}}})
	if len(got) != 1 || got[0].Attempt != id.Domain || got[0].Identity != id {
		t.Fatalf("task domains = %+v, want one for %+v", got, id)
	}
	return got[0]
}

func TestTaskDomainsWindowsJobMembers(t *testing.T) {
	s := startSupervisor(t)
	id := s.domain.Identity()
	opened, err := openDomain(id)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()

	for name, d := range map[string]Domain{"owner": s.domain, "peer": opened} {
		if got := taskDomainOf(t, d); got.Degraded || got.Members[id.PID] != id.Start {
			t.Fatalf("%s live domain = %+v", name, got)
		}
	}

	// Neither a live process outside the job nor a missing pid is a member.
	job, err := openNamedJob(id.Domain)
	if err != nil {
		t.Fatal(err)
	}
	for _, pid := range []uint32{uint32(os.Getpid()), 0xfffffffc} {
		if start, err := jobMemberStart(job, pid); start != 0 || err != nil {
			t.Errorf("pid %d: start=%d err=%v", pid, start, err)
		}
	}
	if err := windows.CloseHandle(job); err != nil {
		t.Fatal(err)
	}

	if err := s.domain.Fence(testContext(t)); err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]Domain{"owner": s.domain, "peer": opened} {
		if got := taskDomainOf(t, d); got.Degraded || got.Members == nil || len(got.Members) != 0 {
			t.Fatalf("%s fenced domain = %+v", name, got)
		}
	}

	// The job can only disappear if no membership query leaked its handle.
	if err := s.domain.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "named job released", func() (bool, string) {
		h, err := openNamedJob(id.Domain)
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return errors.Is(err, windows.ERROR_FILE_NOT_FOUND), fmt.Sprint(err)
	})
	if got := taskDomainOf(t, opened); !got.Degraded || got.Members == nil || len(got.Members) != 0 {
		t.Fatalf("peer of a released job = %+v", got)
	}
}

func TestTaskMembersWindowsBreakaway(t *testing.T) {
	for _, breakaway := range []bool{false, true} {
		job, _, err := createNamedJobWithOptions(uuid.NewString(), StartDomainOptions{JobBreakaway: breakaway})
		if err != nil {
			t.Fatal(err)
		}
		d := &windowsDomain{job: job}
		members, degraded := d.taskMembers()
		if err := d.Close(); err != nil {
			t.Error(err)
		}
		if members == nil || len(members) != 0 || degraded != breakaway {
			t.Errorf("breakaway=%t: members=%#v degraded=%t", breakaway, members, degraded)
		}
	}
}

func TestTaskMembersWindowsUnavailable(t *testing.T) {
	gone := peerJobOpenErr(windows.ERROR_FILE_NOT_FOUND)
	for _, tc := range []struct {
		name   string
		domain *windowsDomain
		empty  bool
	}{
		{"closed", &windowsDomain{closed: true}, false},
		{"closed after proof", &windowsDomain{closed: true, emptyProven: true}, true},
		{"closed peer", &windowsDomain{peer: true, closed: true, procDead: true, openJob: gone}, false},
		{"denied", &windowsDomain{peer: true, openJob: peerJobOpenErr(windows.ERROR_ACCESS_DENIED)}, false},
		{"job gone", &windowsDomain{peer: true, openJob: gone}, false},
		{"job gone and supervisor dead", &windowsDomain{peer: true, procDead: true, openJob: gone}, true},
	} {
		members, degraded := tc.domain.taskMembers()
		if !degraded || (members != nil) != tc.empty || len(members) != 0 {
			t.Errorf("%s: members=%#v degraded=%t", tc.name, members, degraded)
		}
	}
}
