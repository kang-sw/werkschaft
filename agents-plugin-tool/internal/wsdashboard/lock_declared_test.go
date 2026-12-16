package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
	"reflect"
	"testing"
)

func TestLockConfiguredDeclaredParity(t *testing.T) {
	for _, profile := range []wslock.Profile{{}, {Lanes: map[string]wslock.LaneProfile{"static": {MaxConcurrent: 3}, "burst": {MaxConcurrent: 2, Elastic: &wslock.ElasticProfile{MaxSlots: 6}}}}} {
		d := &Daemon{}
		d.localLockLanes.profilePath = func() (string, error) { return "fixture", nil }
		d.localLockLanes.loadProfile = func(string) (wslock.Profile, string) { return profile, "" }
		want := map[string]int{"default": 1}
		bases := map[string]int{}
		if profile.Lanes != nil {
			want["static"] = 3
			want["burst"] = 6
			bases["burst"] = 2
		}
		if got := d.configuredLocalLanes(); !reflect.DeepEqual(got, want) || !reflect.DeepEqual(d.localLockLanes.bases, bases) {
			t.Fatalf("%v %v", got, d.localLockLanes.bases)
		}
	}
}

func TestLockProfilesPruneDeclaredOnAttachAndReload(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	d := &Daemon{}
	identityProfiles(d, map[string]string{"builder": "fixture-generation"})
	d.SetLockService(wakeLockService{p: p})
	if err := p.Wake(wslockview.WakeMeta{ProfileFingerprint: "fixture-generation", Domain: "job", Lane: "default", Profile: "builder", Event: "released", Remote: []byte(`{"declared_lanes":{"default":{"capacity":2}}}`)}); err != nil {
		t.Fatal(err)
	}
	s, _ := p.State()
	if len(s.Remote) != 1 {
		t.Fatal(s)
	}
	d.SetLockProfiles(nil)
	s, _ = p.State()
	if len(s.Remote) != 0 {
		t.Fatal(s)
	}
}
