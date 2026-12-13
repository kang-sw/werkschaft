package wsdashboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestArchiveWriterAdmissionSchedule(t *testing.T) {
	for _, admissionFirst := range []bool{true, false} {
		name := "archive-first"
		if admissionFirst {
			name = "admission-first"
		}
		t.Run(name, func(t *testing.T) {
			a, g := archiveFixture(t)
			g.Members = g.Members[:1]
			ctx := context.Background()
			if admissionFirst {
				promoted, err := a.Promote(ctx, "a")
				if err != nil || promoted {
					t.Fatalf("hot admission: %v %v", promoted, err)
				}
				if err := a.archiveGroup(ctx, g); !errors.Is(err, ErrArchiveBusy) {
					t.Fatalf("admitted session archived: %v", err)
				}
			} else {
				entered, release := make(chan struct{}), make(chan struct{})
				archiveDone, writerDone := make(chan struct{}), make(chan struct{})
				var archiveErr, writerErr error
				writerStarted := false
				a.rename = func(src, dst string) error {
					if src == SessionDir(a.dir, "a") {
						close(entered)
						<-release
					}
					return os.Rename(src, dst)
				}
				// Always release and join before fixture cleanup, including failed waits.
				defer func() {
					select {
					case <-release:
					default:
						close(release)
					}
					<-archiveDone
					if writerStarted {
						<-writerDone
					}
				}()
				go func() { defer close(archiveDone); archiveErr = a.archiveGroup(ctx, g) }()
				wstestutil.WaitSignal(t, "archive reached rename under serialization", entered)
				writerStarted = true
				go func() { defer close(writerDone); _, writerErr = a.Promote(ctx, "a") }()
				close(release)
				wstestutil.WaitSignal(t, "archive completed", archiveDone)
				wstestutil.WaitSignal(t, "writer admitted after promotion", writerDone)
				if archiveErr != nil || writerErr != nil {
					t.Fatalf("archive=%v writer=%v", archiveErr, writerErr)
				}
			}
			// This is the writer's first filesystem mutation, after daemon admission.
			unlock, err := LockRegistration(a.dir, "a")
			if err != nil {
				t.Fatal(err)
			}
			err = os.WriteFile(filepath.Join(SessionDir(a.dir, "a"), "writer"), []byte("resumed"), 0600)
			unlock()
			if err != nil {
				t.Fatal(err)
			}
			assertArchiveBytes(t, SessionDir(a.dir, "a"), "a")
			if archiveExists(ArchivedSessionDir(a.dir, g.Members[0].Bucket, "a")) {
				t.Fatal("split archive remains beside admitted hot copy")
			}
			if !a.recentAdmission("a") {
				t.Fatal("admission cooldown missing")
			}
		})
	}
}

func TestArchiveHotAdmissionCooldown(t *testing.T) {
	a, g := archiveFixture(t)
	ctx := context.Background()
	if _, err := a.Promote(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	facts, err := a.collectArchiveFacts(ctx, []string{"a"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if groups := buildArchiveGroups(facts, a.now()); len(groups) != 0 {
		t.Fatal("ladder admitted recently attached hot ID")
	}
	if err := a.recheckGroup(ctx, archiveGroup{Members: g.Members[:1]}, nil); !errors.Is(err, ErrArchiveBusy) {
		t.Fatalf("final recheck=%v", err)
	}
	now := a.now().Add(archiveAdmissionCooldown)
	a.now = func() time.Time { return now }
	a.pruneAdmissions()
	if _, ok := a.admissions.Load("a"); ok {
		t.Fatal("expired admission retained")
	}
	facts, err = a.collectArchiveFacts(ctx, []string{"a"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(buildArchiveGroups(facts, a.now())) != 1 {
		t.Fatal("expired cooldown still excludes ended row")
	}
}

// A 200 location=missing reply permits writer creation, so it must protect an
// old hot copy that reappeared since the missing catalog observation as well.
func TestArchiveMissingAdmissionCooldown(t *testing.T) {
	a, g := archiveFixture(t)
	ctx := context.Background()
	shadowOK(t, a.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{ReplyID: "a", Location: wsmeta.ArchiveMissing}}, nil))
	_, err := a.Promote(ctx, "a")
	if !errors.Is(err, ErrArchiveMissing) {
		t.Fatalf("missing admission=%v", err)
	}
	if !a.recentAdmission("a") {
		t.Fatal("missing/create admission lacks cooldown")
	}
	if err := a.archiveGroup(ctx, archiveGroup{ID: g.ID, Members: g.Members[:1]}); !errors.Is(err, ErrArchiveBusy) {
		t.Fatalf("missing admission allowed racing archive: %v", err)
	}
}
