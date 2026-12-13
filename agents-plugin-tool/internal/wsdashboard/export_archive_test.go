package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// RunArchiveHostedClosureTest bridges the private move engine to the real runner
// in the external test package, avoiding a production dependency cycle.
func RunArchiveHostedClosureTest(t *testing.T, runtime func(string, *wsmeta.Store) SessionArchiveRuntime, abort bool) {
	t.Helper()
	a, _ := archiveMigrationFixture(t, 1000)
	a.rt = runtime(a.dir, a.meta)
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		reg := Registration{ReplyID: id, Hosted: true, HostStopped: true, RegisteredAt: "2026-12-01T00:00:00Z"}
		raw, _ := json.Marshal(reg)
		shadowOK(t, os.MkdirAll(SessionDir(a.dir, id), 0700))
		shadowOK(t, os.WriteFile(filepath.Join(SessionDir(a.dir, id), registrationFileName), raw, 0600))
		a.idx.mu.Lock()
		entry := &indexEntry{}
		a.idx.sessions[id] = entry
		a.idx.setSessionLocked(entry, Session{Registration: reg, Hidden: id == "a"})
		a.idx.sortedRows = nil
		a.idx.mu.Unlock()
	}
	facts, err := a.collectArchiveFacts(ctx, []string{"a", "b"}, false)
	shadowOK(t, err)
	groups := buildArchiveGroups(facts, a.now())
	if len(groups) == 0 {
		t.Fatalf("groups=%+v", groups)
	}
	for _, group := range groups {
		err = a.archiveGroup(ctx, group)
		if err != nil {
			break
		}
	}
	if abort {
		if !errors.Is(err, ErrArchiveBusy) {
			t.Fatalf("expected live abort, got %v", err)
		}
	} else {
		shadowOK(t, err)
	}
	for _, id := range []string{"a", "b"} {
		if archiveExists(SessionDir(a.dir, id)) != abort {
			t.Fatalf("%s hot=%v abort=%v", id, archiveExists(SessionDir(a.dir, id)), abort)
		}
		if abort && !a.rt.ArchiveFacts([]string{id})[id].Known {
			t.Fatalf("%s not adopted after rollback", id)
		}
	}
}
