package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestDashboardDrainingBoardRetainsIndexAndCaches(t *testing.T) {
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")
	f := newWhiteboardFixture(t)
	caches, src := bindDashboardSourceFixture(t, f)
	f.update(t, `<wb:topic name="Plan"><wb:body>intact committed content</wb:body></wb:topic>`)
	now := time.Now().UTC()
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root, HeartbeatAt: now.Format(time.RFC3339)}
	dir := t.TempDir()
	if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	page, ok, err := src.ReadPage(reg)
	if err != nil || !ok || !page.HasBoard {
		t.Fatalf("initial page: %v %v", ok, err)
	}
	// Keep the registration live while testing owner recovery.
	idx := wsdashboard.NewIndex(wsdashboard.IndexOptions{Dir: dir, Source: src, Now: func() time.Time { return now }})
	idx.Refresh()
	good, ok := idx.Session(reg.ReplyID)
	if !ok || !good.Live || good.Lifecycle != wsdashboard.SessionActiveOn {
		t.Fatalf("initial live session missing: %+v %v", good, ok)
	}
	before := src.prints[reg.ReplyID]
	boards := len(src.boards.entries)

	// A draining owner is a transient read failure. It must not evict
	// the last valid index entry or cached render.
	if err := f.s.sessions.boards.Close(); err != nil {
		t.Fatal(err)
	}
	idx.Refresh()
	if got, ok := idx.Session(reg.ReplyID); !ok || got != good {
		t.Fatalf("draining owner removed/changed index: %+v %v", got, ok)
	}
	if _, ok, err := src.ReadPage(reg); ok || !errors.Is(err, errWhiteboardDraining) {
		t.Fatalf("draining owner not transient: found=%v err=%v", ok, err)
	}
	if src.prints[reg.ReplyID] != before || len(src.boards.entries) != boards {
		t.Fatal("transient cleared valid source caches")
	}

	f.s = newTestBoardOwner(t, f.root, "test")
	f.s.sessions.records = caches
	f.s.sessions.boards.ShareSessionRecords(caches)
	src.store.boards = f.s.sessions.boards
	beforeIO := wsstate.FileIOCounters()
	idx.Refresh()
	got, ok := idx.Session(reg.ReplyID)
	if !ok || !got.Live {
		t.Fatalf("recovery lost session: %+v %v", got, ok)
	}
	if recovered, ok, err := src.ReadPage(reg); !ok || err != nil || recovered.Seq != page.Seq || pageBoardHTML(recovered) != pageBoardHTML(page) {
		t.Fatalf("recovery lost page content: found=%v err=%v", ok, err)
	}
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("recovery touched legacy session files: delta=%d", delta)
	}

	// A readable identity mismatch in sessions.db removes the session.
	if err := f.s.sessions.mutateRecordParts(f.key, partKey, partKey, func(r *sessionRecord) error {
		r.Root = t.TempDir()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	idx.Refresh()
	if _, ok := idx.Session(reg.ReplyID); ok {
		t.Fatal("identity mismatch retained stale session")
	}
}

func TestDashboardTransientRecordClassification(t *testing.T) {
	t.Run("bound_store_failures_and_absence", func(t *testing.T) {
		for _, kind := range []string{"malformed-key", "malformed-part", "future-record", "bound-closed", "absent"} {
			t.Run(kind, func(t *testing.T) {
				t.Setenv("WS_MCP_NO_DASHBOARD", "1")
				f := newWhiteboardFixture(t)
				caches, src := bindDashboardSourceFixture(t, f)
				reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}

				switch kind {
				case "malformed-key":
					sessionTestExec(t, f.s.sessions, f.key, `UPDATE sessions SET identity = ? WHERE key = ?`, []byte("{"), f.key)
				case "malformed-part":
					sessionTestExec(t, f.s.sessions, f.key, `UPDATE sessions SET todos = ? WHERE key = ?`, []byte("{"), f.key)
				case "future-record":
					future := fmt.Sprintf(`{"schema_version":%d,"root":%q,"scope":%q}`, sessionRecordSchemaVersion+1, f.root, string(roleLead))
					sessionTestExec(t, f.s.sessions, f.key, `UPDATE sessions SET identity = ? WHERE key = ?`, []byte(future), f.key)
				case "bound-closed":
					if err := caches.Close(); err != nil {
						t.Fatal(err)
					}
				case "absent":
					sessionTestDelete(t, f.s.sessions, f.key)
				}

				beforeIO := wsstate.FileIOCounters()
				_, found, readErr := src.ReadSession(reg)
				_, pageFound, pageErr := src.ReadPage(reg)
				if delta := legacySessionIODelta(beforeIO); delta != 0 {
					t.Fatalf("%s touched legacy session files: delta=%d", kind, delta)
				}

				if kind == "absent" {
					if found || readErr != nil || pageFound || pageErr != nil {
						t.Fatalf("absence: %v %v / %v %v", found, readErr, pageFound, pageErr)
					}
					return
				}
				if found || readErr == nil || pageFound || pageErr == nil {
					t.Fatalf("transient collapsed into absence: %v %v / %v %v", found, readErr, pageFound, pageErr)
				}
				switch kind {
				case "malformed-key":
					var syntax *json.SyntaxError
					if !errors.As(readErr, &syntax) || !errors.As(pageErr, &syntax) {
						t.Fatalf("decode cause was erased: %v / %v", readErr, pageErr)
					}
					if !errors.Is(readErr, errSessionUnreadable) || !errors.Is(pageErr, errSessionUnreadable) {
						t.Fatalf("unreadable sentinel erased: %v / %v", readErr, pageErr)
					}
				case "malformed-part":
					var syntax *json.SyntaxError
					if !errors.As(readErr, &syntax) || !errors.As(pageErr, &syntax) {
						t.Fatalf("part decode cause was erased: %v / %v", readErr, pageErr)
					}
					if errors.Is(readErr, errSessionNotFound) || errors.Is(pageErr, errSessionNotFound) {
						t.Fatalf("part decode matched errSessionNotFound: %v / %v", readErr, pageErr)
					}
				case "future-record":
					if !isFutureSessionRecordVersionError(readErr) || !isFutureSessionRecordVersionError(pageErr) {
						t.Fatalf("future record version erased: %v / %v", readErr, pageErr)
					}
				case "bound-closed":
					if !errors.Is(readErr, errSessionDBClosed) || !errors.Is(pageErr, errSessionDBClosed) {
						t.Fatalf("closed DB cause erased: %v / %v", readErr, pageErr)
					}
				}
			})
		}
	})

	t.Run("unbound_db_open_and_schema_failures", func(t *testing.T) {
		for _, kind := range []string{"corrupt-db", "newer-schema-db"} {
			t.Run(kind, func(t *testing.T) {
				t.Setenv("WS_MCP_NO_DASHBOARD", "1")
				f := newWhiteboardFixture(t)
				src := dashboardPageSource(t, nil, f.s.sessions.boards)
				reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}

				switch kind {
				case "corrupt-db":
					dbPath := filepath.Join(os.Getenv("WS_CACHE_HOME"), sessionDBName)
					for _, sidecar := range []string{"", "-wal", "-shm"} {
						if err := os.Remove(dbPath + sidecar); err != nil && !os.IsNotExist(err) {
							t.Fatal(err)
						}
					}
					if err := os.WriteFile(dbPath, []byte("not-a-sqlite-db"), 0o600); err != nil {
						t.Fatal(err)
					}
				case "newer-schema-db":
					sessionTestExec(t, f.s.sessions, f.key, `UPDATE session_meta SET value = ? WHERE key = ?`, strconv.Itoa(sessionDBSchemaVersion+1), sessionMetaSchemaVersion)
				}

				beforeIO := wsstate.FileIOCounters()
				_, found, readErr := src.ReadSession(reg)
				_, pageFound, pageErr := src.ReadPage(reg)
				if delta := legacySessionIODelta(beforeIO); delta != 0 {
					t.Fatalf("%s touched legacy session files: delta=%d", kind, delta)
				}
				if found || readErr == nil || pageFound || pageErr == nil {
					t.Fatalf("%s collapsed into absence: %v %v / %v %v", kind, found, readErr, pageFound, pageErr)
				}
				if kind == "newer-schema-db" && (!errors.Is(readErr, errSessionDBNewerSchema) || !errors.Is(pageErr, errSessionDBNewerSchema)) {
					t.Fatalf("newer DB schema cause erased: %v / %v", readErr, pageErr)
				}
			})
		}
	})

	t.Run("index_retains_snapshot_on_transient_db_failure_and_evicts_when_gone", func(t *testing.T) {
		t.Setenv("WS_MCP_NO_DASHBOARD", "1")
		f := newWhiteboardFixture(t)
		_, src := bindDashboardSourceFixture(t, f)
		f.update(t, `<wb:topic name="Plan"><wb:body>retained content</wb:body></wb:topic>`)

		now := time.Now().UTC()
		reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root, HeartbeatAt: now.Format(time.RFC3339)}
		dir, err := src.stateDir()
		if err != nil {
			t.Fatal(err)
		}
		if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		snapDir := wsdashboard.SessionDir(dir, reg.ReplyID)
		if err := os.MkdirAll(snapDir, 0o700); err != nil {
			t.Fatal(err)
		}
		snapBytes, err := json.Marshal(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: now.UnixMilli()})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(wslive.SnapshotPath(snapDir), snapBytes, 0o600); err != nil {
			t.Fatal(err)
		}

		if _, ok, err := src.ReadPage(reg); err != nil || !ok {
			t.Fatalf("initial ReadPage = (%v, %v)", ok, err)
		}
		idx := wsdashboard.NewIndex(wsdashboard.IndexOptions{Dir: dir, Source: src, Now: func() time.Time { return now }})
		idx.Refresh()
		good, ok := idx.Session(reg.ReplyID)
		if !ok || !good.Live || !good.HasBoard || good.SnapshotUpdatedAt.IsZero() {
			t.Fatalf("initial indexed session = %+v (ok=%v)", good, ok)
		}
		beforePrint := src.prints[reg.ReplyID]
		beforeBoards := len(src.boards.entries)

		// Corrupt identity in sessions.db: index retains the last valid session, snapshot timestamp, and cached render.
		sessionTestExec(t, f.s.sessions, f.key, `UPDATE sessions SET identity = ? WHERE key = ?`, []byte("{"), f.key)
		idx.Refresh()
		if got, ok := idx.Session(reg.ReplyID); !ok || got != good {
			t.Fatalf("transient DB failure dropped or altered index/snapshot: got=%+v ok=%v want=%+v", got, ok, good)
		}
		if src.prints[reg.ReplyID] != beforePrint || len(src.boards.entries) != beforeBoards {
			t.Fatal("transient DB failure cleared source caches")
		}

		// True absence in sessions.db removes the session from the index.
		sessionTestDelete(t, f.s.sessions, f.key)
		idx.Refresh()
		if _, ok := idx.Session(reg.ReplyID); ok {
			t.Fatal("absent session remained in index after DELETE")
		}
	})
}
