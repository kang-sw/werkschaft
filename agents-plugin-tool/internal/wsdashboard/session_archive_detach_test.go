package wsdashboard

import (
	"context"
	"errors"
	"testing"
	"time"
)

type archiveDetachRuntime struct {
	archiveRuntimeFake
	held     bool
	calls    int
	detached map[string]bool
}

func (r *archiveDetachRuntime) ArchiveFacts(ids []string) map[string]ArchiveRuntimeFacts {
	facts := map[string]ArchiveRuntimeFacts{}
	for _, id := range ids {
		if r.detached[id] {
			continue
		}
		facts[id] = ArchiveRuntimeFacts{Known: true, Closed: true, CronUnverified: true}
	}
	return facts
}
func (r *archiveDetachRuntime) ArchiveDetach(id string) error {
	r.calls++
	if r.held {
		return ErrArchiveBusy
	}
	if r.detached == nil {
		r.detached = map[string]bool{}
	}
	r.detached[id] = true
	return nil
}

func TestArchiveUnverifiedDetachBackoff(t *testing.T) {
	a, g := archiveFixture(t)
	runtime := &archiveDetachRuntime{held: true}
	a.rt = runtime
	// Use the normal recheck. Unknown inbox state alone must not pin the group.
	if err := a.archiveGroup(context.Background(), g); !errors.Is(err, ErrArchiveBusy) {
		t.Fatal(err)
	}
	if runtime.calls != 1 {
		t.Fatalf("detach calls=%d", runtime.calls)
	}
	for _, member := range g.Members {
		if !archiveExists(SessionDir(a.dir, member.ID)) {
			t.Fatal("held group moved")
		}
	}
	runtime.held = false
	if err := a.archiveGroup(context.Background(), g); !errors.Is(err, ErrArchiveBusy) {
		t.Fatal(err)
	}
	if runtime.calls != 1 {
		t.Fatal("backoff repeated detach")
	}
	now := a.now()
	a.now = func() time.Time { return now.Add(time.Hour) }
	if err := a.archiveGroup(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	if runtime.calls != 4 {
		t.Fatalf("detach calls=%d", runtime.calls)
	}
	for _, member := range g.Members {
		if !archiveExists(ArchivedSessionDir(a.dir, member.Bucket, member.ID)) {
			t.Fatal("verified group not moved")
		}
	}
}

func TestArchiveDetachBackoffClearedByNotification(t *testing.T) {
	a, g := archiveFixture(t)
	runtime := &archiveDetachRuntime{held: true}
	a.rt = runtime
	if err := a.archiveGroup(context.Background(), g); !errors.Is(err, ErrArchiveBusy) {
		t.Fatal(err)
	}
	for _, member := range g.Members {
		a.notifyArchive(member.ID)
	}
	runtime.held = false
	if err := a.archiveGroup(context.Background(), g); err != nil {
		t.Fatal(err)
	}
}
