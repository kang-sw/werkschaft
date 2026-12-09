package mcp

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type registrationOnlySource struct{}

func (registrationOnlySource) ReadSession(wsdashboard.Registration) (wsdashboard.SessionData, bool, error) {
	return wsdashboard.SessionData{}, true, nil
}

func registrationLookupIndex(t *testing.T, dir string) *wsdashboard.Index {
	t.Helper()
	x := wsdashboard.NewIndex(wsdashboard.IndexOptions{Dir: dir, Source: registrationOnlySource{}})
	t.Cleanup(x.Close)
	x.Refresh()
	x.Settle() // Registration-only measurements exclude cold store hydration.
	return x
}

func registrationSiteIO(before, after map[string]int64, file, op string) int64 {
	var n int64
	for site, count := range after {
		if strings.HasPrefix(site, "file_io_site:") && strings.Contains(site, file) &&
			(op == "" || strings.HasSuffix(site, ":"+op)) {
			n += count - before[site]
		}
	}
	return n
}

func TestWhiteboardRegistrationInitialReadersUseIndex(t *testing.T) {
	f := newNudgeFixture(t)
	f.n.ShareSessionRecords(NewSessionRecordCaches())
	var targets []nudgeTarget
	for i := 0; i < 8; i++ {
		target := nudgeTarget{key: fmt.Sprintf("indexed-nudge-%d", i), root: f.target.root}
		row := f.row
		row.ReplyID = wsmailbox.ReplyID(target.key)
		if err := wsdashboard.WriteRegistration(f.n.dir, row); err != nil {
			t.Fatal(err)
		}
		nudgeWriteJSON(t, f.n.dirs().partPath(target.key, partKey), f.record)
		if _, ok := f.n.initialIdentity(target); !ok {
			t.Fatal("identity warmup failed")
		}
		targets = append(targets, target)
	}
	x := registrationLookupIndex(t, f.n.dir)
	f.n.SetRegistrationLookup(x.Registration)
	for _, caller := range []string{"preflight", "initial-gate"} {
		before := wsstate.FileIOCounters()
		for _, target := range targets {
			if caller == "preflight" {
				if !f.n.registrationEligible(target) {
					t.Fatal("indexed target failed preflight")
				}
			} else {
				_ = f.n.deliveryGate(target) // Only construct the pre-lock gate.
			}
		}
		after := wsstate.FileIOCounters()
		if n := registrationSiteIO(before, after, "", ""); n != 0 {
			t.Fatalf("%s all-site I/O=%d", caller, n)
		}
		if n := registrationSiteIO(before, after, "registry.go", "stat") + registrationSiteIO(before, after, "registry.go", "read_file"); n != 0 {
			t.Fatalf("%s registry I/O=%d", caller, n)
		}
	}
	gate := f.n.deliveryGate(targets[0])
	if err := os.Remove(wsdashboard.RegistrationPath(f.n.dir, wsmailbox.ReplyID(targets[0].key))); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	if gate() {
		t.Fatal("final eligibility trusted stale index registration")
	}
	if n := registrationSiteIO(before, wsstate.FileIOCounters(), "registry.go", "stat"); n != 1 {
		t.Fatalf("final eligibility fresh registration stats=%d", n)
	}
	row := f.row
	row.ReplyID = wsmailbox.ReplyID("unindexed-nudge")
	if err := wsdashboard.WriteRegistration(f.n.dir, row); err != nil {
		t.Fatal(err)
	}
	before = wsstate.FileIOCounters()
	if _, err := f.n.initialRegistration(row.ReplyID); err != nil {
		t.Fatal(err)
	}
	after := wsstate.FileIOCounters()
	if registrationSiteIO(before, after, "", "stat") != 1 || registrationSiteIO(before, after, "", "read_file") != 1 {
		t.Fatal("unindexed nudge did not take one file fallback")
	}
}

func TestDashboardRegistrationTouchProbeUsesInjectedIndex(t *testing.T) {
	dir := dashboardSessionEnv(t)
	t.Setenv(envConfigManifests, claudeManifestPath+";"+dashboardPackages[0].dashboard)
	root, key := t.TempDir(), "indexed-touch-probe"
	reg := wsdashboard.Registration{SchemaVersion: 1, ReplyID: wsmailbox.ReplyID(key), Project: root, Hosted: true}
	if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	x := registrationLookupIndex(t, dir)
	for _, indexed := range []bool{true, false} {
		name := "standalone"
		opts := ServerOptions{Root: root}
		if indexed {
			name = "daemon"
			opts.RegistrationLookup = func(gotDir, id string) (wsdashboard.Registration, bool) {
				if gotDir != dir {
					t.Fatalf("wrong registry root: %s", gotDir)
				}
				return x.Registration(id)
			}
		}
		t.Run(name, func(t *testing.T) {
			s := NewServerWithOptions(opts)
			registerDashboardServerCleanup(t, s)
			if !s.dashboardDeclared() {
				t.Fatal("fixture did not declare dashboard")
			}
			now := time.Now()
			s.dashboard.now = func() time.Time { return now }
			s.dashboard.dir = func() (string, error) { return dir, nil }
			// Resolve settings before the measured call. This leaves the Hosted
			// probe in the real proxied-terminal touch path as the only cold read.
			s.dashboard.sessions = map[string]*dashboardSession{key: {replyID: reg.ReplyID, project: root, enabled: true, checkedAt: now}}
			if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
				t.Fatal(err)
			}
			before := wsstate.FileIOCounters()
			s.dashboardTouch(key, root, false)
			after := wsstate.FileIOCounters()
			if !s.dashboard.sessions[key].daemonRow {
				t.Fatal("touch did not preserve daemon-owned row")
			}
			want := int64(1)
			if indexed {
				want = 0
			}
			if n := registrationSiteIO(before, after, "", "stat"); n != want {
				t.Fatalf("all-site stats=%d want=%d", n, want)
			}
			if n := registrationSiteIO(before, after, "", "read_file"); n != want {
				t.Fatalf("all-site reads=%d want=%d", n, want)
			}
			if n := registrationSiteIO(before, after, "registry.go", "stat"); n != want {
				t.Fatalf("registry stats=%d want=%d", n, want)
			}
		})
	}
}
