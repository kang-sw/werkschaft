package wsdashboard

import (
	"net/http"
	"testing"

	"github.com/kang-sw/devenv/internal/wsusercmd"
)

// TestUserCommandInteractivePathsTouchNoStore pins the performance contract of
// the user commands: the list read, the session page, the stream's revision
// event, the click's acknowledgement and a short click's whole run make no
// store operation and no composer file operation; a registration, a
// replacement and a removal commit once each, and an unchanged registration
// commits nothing.
func TestUserCommandInteractivePathsTouchNoStore(t *testing.T) {
	f := startUserCommandFixture(t)
	reg := f.users.reg
	c := f.register(t, "build", "make")
	var log fileOpLog
	ops := reg.Ops()
	log.start()
	for range 20 {
		f.list(t)
		if res := composerGet(f.d, "/s/livesession"); res.Code != 200 {
			t.Fatalf("page: %d", res.Code)
		}
	}
	events := openSSE(t, f.base+"/s/livesession/events")
	if got, _ := collect(events); len(got) == 0 {
		t.Fatal("no stream event")
	}
	if res := f.run("build", c.Revision, "perf-click-0001", false); res.Code != http.StatusAccepted {
		t.Fatalf("click: %d %s", res.Code, res.Body)
	}
	waitCard(t, f.d, "perf-click-0001", "done")
	if fileOps := log.stop(); len(fileOps) != 0 {
		t.Fatalf("interactive paths made composer file operations: %v", fileOps)
	}
	if got := reg.Ops() - ops; got != 0 {
		t.Fatalf("interactive paths made %d store operations", got)
	}
	// Writes: one commit per changed command, nothing for an unchanged one.
	ops = reg.Ops()
	in := wsusercmd.Input{ID: "deploy", Label: "Deploy", Line: "make deploy"}
	for step, want := range []int64{1, 0, 1, 1} {
		switch step {
		case 0, 1:
			_, _, _ = reg.Set("livesession", f.users.root, in)
		case 2:
			in.Line = "make deploy-all"
			_, _, _ = reg.Set("livesession", f.users.root, in)
		case 3:
			_ = reg.Remove("livesession", f.users.root, "deploy")
		}
		if got := reg.Ops() - ops; got != want {
			t.Fatalf("write step %d made %d store operations, want %d", step, got, want)
		}
		ops = reg.Ops()
	}
}
