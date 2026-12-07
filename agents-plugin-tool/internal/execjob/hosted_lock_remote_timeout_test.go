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
	for _, sec := range []int{0, 5} {
		t.Run(fmt.Sprint(sec), func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			v := launchOutcomeJob(t, fx, &LockSpec{Lane: "build", Profile: "builder", Project: "project", TimeoutSec: sec, Fetch: []string{"logs"}})
			want := 3
			if sec > 0 {
				want = sec
			}
			if v.LockTimeoutSec != want {
				t.Fatalf("view=%+v", v)
			}
			argv := fx.holders.spawnOf(v.HolderID).Argv
			found := false
			for i, arg := range argv {
				if arg == "--timeout" && i+1 < len(argv) && argv[i+1] == fmt.Sprintf("%ds", want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("argv=%q", argv)
			}
			status := wslock.FetchStatus{State: wslock.FetchFailed, Fetched: []string{}, Missing: []string{}, Error: "transport broke"}
			fx.holders.out(v.HolderID, "stderr", wslock.FormatResult(v.LockDomain, wslock.OutcomeTimeout, 124, &status))
			fx.holders.exit(v.HolderID, 124)
			got, err := fx.h.Get("lead", v.ID)
			if err != nil || got.LockTimeoutSec != want || got.LockOutcome != wslock.OutcomeTimeout || got.LockNotice != status.Error || !reflect.DeepEqual(got.FetchStatus, &status) {
				t.Fatalf("view=%+v err=%v", got, err)
			}
		})
	}
}
