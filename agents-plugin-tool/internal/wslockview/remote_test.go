package wslockview

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
)

func TestRemoteProjectionWakeLifecycle(t *testing.T) {
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	domain := uuid.NewString()
	p.Track(domain, execjob.LockMeta{ExecID: "exec_remote", Owner: "lead", Lane: "heavy", Profile: "build"})
	if state, pos := p.Status("heavy", domain); state != "queued" || pos != 0 {
		t.Fatalf("%s %d", state, pos)
	}
	for _, state := range []string{"queued", "syncing", "running", "fetching"} {
		remote, _ := json.Marshal(map[string]any{"state": state, "position": 3, "holder": map[string]any{"pid": 17}, "lanes": map[string]any{"heavy": map[string]any{"attempts": []any{map[string]any{"id": domain}}}}})
		wake := WakeMeta{Domain: domain, Lane: "heavy", Profile: "build", Event: state, Remote: remote, Notice: "target notice"}
		if err = p.Wake(wake); err != nil {
			t.Fatal(err)
		}
		rev := p.Revision()
		if err = p.Wake(wake); err != nil || p.Revision() != rev {
			t.Fatal("unchanged wake advanced revision", err)
		}
		snapshot, err := p.State()
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Lanes) != 0 || len(snapshot.Remote) != 1 {
			t.Fatalf("%+v", snapshot)
		}
		group := snapshot.Remote[0]
		a := group.Attempts[0]
		if group.Profile != "build" || len(group.Lanes) == 0 || a.ExecID != "exec_remote" || a.Owner != "lead" || a.State != state || a.Position != 3 || len(a.Holder) == 0 {
			t.Fatalf("%+v %+v", group, a)
		}
		if s, pos := p.Status("heavy", domain); s != state || pos != 3 {
			t.Fatalf("%s %d", s, pos)
		}
		snapshot.Remote[0].Lanes[0] = 'x'
		snapshot.Remote[0].Attempts[0].Holder[0] = 'x'
		next, _ := p.State()
		if !json.Valid(next.Remote[0].Lanes) || !json.Valid(next.Remote[0].Attempts[0].Holder) {
			t.Fatal("caller mutated cache")
		}
	}
	if n, k, q := p.Counts(); n != 0 || k != 0 || q != 0 {
		t.Fatal(n, k, q)
	}
	if p.Notice(domain) != "target notice" {
		t.Fatal("notice lost")
	}
	before := p.Revision()
	p.Untrack(domain)
	after, _ := p.State()
	if len(after.Remote) != 0 || after.Revision != before+1 {
		t.Fatalf("%+v", after)
	}
	if state, _ := p.Status("heavy", domain); state != "" {
		t.Fatal(state)
	}
	// Foreign wake details do not create remote-profile admission or visibility.
	_ = p.Wake(WakeMeta{Domain: uuid.NewString(), Lane: "heavy", Profile: "foreign", Remote: json.RawMessage("{}")})
	after, _ = p.State()
	if len(after.Remote) != 0 {
		t.Fatal(after)
	}
}
