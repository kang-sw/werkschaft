package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSquadWorkspaceRoutesRegroupWarmProjection(t *testing.T) {
	for _, route := range []string{workspaceAddRoute, workspaceDropRoute, workspaceAdmissionRoute} {
		t.Run(route, func(t *testing.T) {
			d := workspaceDropDaemon(t)
			base := t.TempDir()
			a, b := mkDir(t, filepath.Join(base, "a")), mkDir(t, filepath.Join(base, "b"))
			sd, now := squadFixture(t)
			d.index = sd.index
			d.snapshots = &SnapshotCache{}
			d.railMsgs = newRailMessages()
			d.workspaces.changed = d.squadDirty
			for i, path := range []string{a, b} {
				id := []string{"first", "second"}[i]
				s := squadSession(id, path, "/bare", now.Add(time.Duration(i)*time.Second))
				s.GitCommonDir = filepath.Join(base, "bare-common")
				squadPut(d, s)
			}
			// An ended parent supplies an admission candidate without joining the election.
			s := squadSession("ended", base, "/bare", *now)
			s.GitCommonDir = filepath.Join(base, "bare-common")
			s.EndedAt = now.Format(time.RFC3339Nano)
			squadPut(d, s)
			pages := pageReader{dir: d.dir, index: d.index, snapshots: d.snapshots, now: func() time.Time { return *now }}
			check := func(merged bool) {
				t.Helper()
				for i, id := range []string{"first", "second"} {
					wantPath, wantLeader := []string{a, b}[i], id
					if merged {
						wantPath, wantLeader = base, "first"
					}
					v, ok := d.SquadFor(id)
					if !ok || v.LeaderID != wantLeader || v.WorktreeKey != admissionPathKey(wantPath) {
						t.Fatalf("ambient %s: %+v, %v", id, v, ok)
					}
				}
				view := d.railOrderedView(pages)
				leaders := 0
				for _, ws := range view.Workspaces {
					for _, row := range ws.Sessions {
						if row.SquadLeader {
							leaders++
						}
					}
				}
				want := 2
				if merged {
					want = 1
				}
				if leaders != want {
					t.Fatalf("rail leaders %d want %d: %+v", leaders, want, view)
				}
				if _, err := renderRailRegion(view, "en"); err != nil {
					t.Fatal(err)
				}
			}
			check(false) // Warm both projections before the first HTTP mutation.
			calls := 0
			d.SetSquadChanged(func() {
				if !d.workspaces.mu.TryLock() {
					t.Fatal("workspace hook under lock")
				}
				d.workspaces.mu.Unlock()
				calls++
				// Exercise a reentrant consumer after the commit.
				d.SquadFor("second")
			})
			mux := http.NewServeMux()
			d.workspaceRoutes(mux)
			post := func(route string, body any, status int) {
				t.Helper()
				raw, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				r := httptest.NewRequest("POST", "http://drop.test"+route, strings.NewReader(string(raw)))
				r.Header.Set("Origin", "http://drop.test")
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				if w.Code != status {
					t.Fatalf("%s: %d %s", route, w.Code, w.Body.String())
				}
			}
			body := any(map[string]string{"path": base})
			if route == workspaceDropRoute {
				body = map[string]any{"paths": []string{base}}
			}
			if route == workspaceAdmissionRoute {
				body = map[string]any{"selections": []map[string]string{{"path": base, "action": "approve"}}}
			}
			post(route, body, 200)
			if calls != 1 {
				t.Fatalf("commit notifications %d", calls)
			}
			check(true)
			snap := d.squad.snap.Load()
			if route != workspaceAdmissionRoute {
				post(route, body, 200)
			} else {
				post(route, body, 409)
			}
			if calls != 1 || d.squad.snap.Load() != snap || d.squad.dirty.Load() {
				t.Fatal("noop/stale mutation invalidated")
			}
			post(workspaceForgetRoute, map[string]string{"path": base}, 204)
			if calls != 2 {
				t.Fatalf("forget notifications %d", calls)
			}
			check(false)
			snap = d.squad.snap.Load()
			post(workspaceForgetRoute, map[string]string{"path": base}, 404)
			// The drop commits the workspace write, then fails admission and rolls
			// back; consumers must never observe that intermediate grouping.
			if err := os.WriteFile(d.wsAdmission.file, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			post(workspaceDropRoute, map[string]any{"paths": []string{base}}, 500)
			if calls != 2 || d.squad.snap.Load() != snap || d.squad.dirty.Load() {
				t.Fatal("rolled-back batch invalidated")
			}
			// Malformed store refuses writes; the warmed projection remains valid.
			if err := os.WriteFile(d.workspaces.file, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			post(workspaceAddRoute, map[string]string{"path": base}, 500)
			post(workspaceForgetRoute, map[string]string{"path": a}, 500)
			if calls != 2 || d.squad.snap.Load() != snap || d.squad.dirty.Load() {
				t.Fatal("failed/noop mutation invalidated")
			}
		})
	}
}
