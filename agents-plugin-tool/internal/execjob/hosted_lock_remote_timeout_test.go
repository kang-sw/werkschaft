package execjob

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslock"
)

func TestHostedRemoteProfileTimeoutAndFetchResult(t *testing.T) {
	t.Setenv(wsconfig.EnvConfigHome, t.TempDir())
	path, err := wsconfig.GlobalPath(wsconfig.Options{})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"schema_version": 1, "overrides": map[string]string{"exec.lock_profiles": `{"builder":{"host":"host","remote_root":"/build","default_timeout_sec":3}}`}})
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		sec  int
		set  bool
		want int
	}{
		{"omitted", 0, false, 3},
		{"legacy-nonzero", 5, false, 5},
		{"explicit-zero", 0, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			v := launchOutcomeJob(t, fx, &LockSpec{Lane: "build", Profile: "builder", Project: "project", TimeoutSec: tc.sec, TimeoutSet: tc.set, Fetch: []string{"logs"}})
			want := tc.want
			if v.LockTimeoutSec != want {
				t.Fatalf("view=%+v", v)
			}
			argv := fx.holders.spawnOf(v.HolderID).Argv
			found := false
			for i, arg := range argv {
				if arg == "--timeout-sec" && i+1 < len(argv) && argv[i+1] == fmt.Sprint(want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("argv=%q", argv)
			}
			fx.h.mu.Lock()
			fx.h.jobs[v.ID].row.LockNotice = "stored notice"
			fx.h.mu.Unlock()
			status := wslock.FetchStatus{State: wslock.FetchFailed, Fetched: []string{}, Missing: []string{}, Error: "transport broke"}
			fx.holders.out(v.HolderID, "stderr", wslock.FormatResult(v.LockDomain, wslock.OutcomeTimeout, 124, &status))
			fx.holders.exit(v.HolderID, 124)
			got, err := fx.h.Get("lead", v.ID)
			if err != nil || got.LockTimeoutSec != want || got.LockOutcome != wslock.OutcomeTimeout || got.LockNotice != "stored notice" || !reflect.DeepEqual(got.FetchStatus, &status) {
				t.Fatalf("view=%+v err=%v", got, err)
			}
		})
	}
}
