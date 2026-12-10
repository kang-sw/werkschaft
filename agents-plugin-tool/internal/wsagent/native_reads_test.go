package wsagent

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestNativeReadLaunchFactMatchesRemovalAndSurvivesRejoin(t *testing.T) {
	t.Parallel()
	for _, cutover := range []bool{false, true} {
		for _, level := range []PermissionLevel{PermissionReadOnly, PermissionWorkdirWrite} {
			for _, lead := range []bool{false, true} {
				spec := StartSpec{PermissionLevel: level, ExecCutover: cutover}
				if lead {
					spec.Lead = &LeadSpec{}
				}
				want := slices.Contains(pirpcArgs(spec, ""), "-nbt")
				r := NewRunner(Options{Backends: BuiltinBackendRegistrations()})
				t.Cleanup(r.Close)
				r.SetEndpoint("http://127.0.0.1:1")
				c := &conv{r: r, rec: Record{ReplyID: "reads", Backend: BackendPiRPC}}
				session := r.attachMCP("reads", "", nil, t.TempDir(), 0, BackendPiRPC)
				got := c.nativeReadsRemovedForStart(spec)
				if got != want {
					t.Fatalf("lead=%v cutover=%v level=%s launch fact=%v -nbt=%v", lead, cutover, level, got, want)
				}
				session.Started(nil, 1)
				hello, _, ok := r.ResolveMCPToken(session.Token)
				if !ok || hello.NativeReadsRemoved != want {
					t.Fatalf("trusted hello fact=%v want %v (ok=%v)", hello.NativeReadsRemoved, want, ok)
				}
				c.rec.HolderID = "holder"
				c.rec.NativeReadsRemovedHolder = cutoverHolder(got, "holder")
				raw, err := json.Marshal(c.rec)
				if err != nil {
					t.Fatal(err)
				}
				var restored Record
				if err := json.Unmarshal(raw, &restored); err != nil {
					t.Fatal(err)
				}
				c.rec = restored
				// Rejoin with the opposite live selection still uses the saved launch.
				spec.PermissionLevel = PermissionReadOnly
				if want {
					spec.PermissionLevel = PermissionWorkdirWrite
				}
				spec.Holder = &holderChild{id: "holder"}
				session = r.attachMCP("reads", session.Token, nil, t.TempDir(), 1, BackendPiRPC)
				if c.nativeReadsRemovedForStart(spec) != want {
					t.Fatal("rejoin derived discovery from live permission")
				}
				session.Started(nil, 1)
				hello, _, ok = r.ResolveMCPToken(session.Token)
				if !ok || hello.NativeReadsRemoved != want {
					t.Fatal("rejoin lost trusted launch fact")
				}
				c.rec.HolderID = "new-holder"
				if c.nativeReadsRemovedForStart(spec) {
					t.Fatal("stale fact applied to a different holder")
				}
			}
		}
	}
}

func TestNativeReadLaunchFactUsesLifecycleDeclaration(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{Backends: map[string]BackendRegistration{
		"declared": {Lifecycle: LifecyclePolicy{ReadOnlyRemovesNativeReads: true}},
		"ordinary": {},
	}})
	t.Cleanup(r.Close)
	for backend, want := range map[string]bool{"declared": true, "ordinary": false} {
		c := &conv{r: r, rec: Record{Backend: backend}}
		if got := c.nativeReadsRemovedForStart(StartSpec{PermissionLevel: PermissionReadOnly}); got != want {
			t.Fatalf("%s launch fact=%v want %v", backend, got, want)
		}
	}
}

func TestNativeReadLaunchFactAbsentAndUntrusted(t *testing.T) {
	t.Parallel()
	var rec Record
	if err := json.Unmarshal([]byte(`{"holder_id":"existing"}`), &rec); err != nil {
		t.Fatal(err)
	}
	if nativeReadsRemovedForRecord(rec) {
		t.Fatal("old record without launch fact enabled direct reads")
	}
	var hello wsdashboard.ProxyHello
	if err := json.Unmarshal([]byte(`{"NativeReadsRemoved":true,"native_reads_removed":true}`), &hello); err != nil {
		t.Fatal(err)
	}
	if hello.NativeReadsRemoved {
		t.Fatal("wire hello supplied trusted launch fact")
	}
}
