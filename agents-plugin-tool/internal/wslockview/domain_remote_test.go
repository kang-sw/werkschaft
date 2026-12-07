package wslockview

import (
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
)

func TestRemoteDomainEmptyRequiresCleanupAcknowledgment(t *testing.T) {
	p, _ := fixture(t)
	const domain = "remote-domain"
	p.Track(domain, execjob.LockMeta{Profile: "builder", Lane: "build"})
	if empty, err := p.DomainEmptyProfile("builder", "build", domain); empty || err == nil {
		t.Fatal("local absence certified remote empty")
	}
	for _, ack := range []bool{false, true} {
		raw, err := json.Marshal(map[string]any{"state": "released", "cleanup_acknowledged": ack})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Wake(WakeMeta{Domain: domain, Lane: "build", Profile: "builder", Event: "released", Remote: raw}); err != nil {
			t.Fatal(err)
		}
		p.Untrack(domain)
		if empty, err := p.DomainEmptyProfile("builder", "build", domain); empty != ack || (err == nil) != ack {
			t.Fatalf("ack=%v empty=%v err=%v", ack, empty, err)
		}
	}
	if empty, err := p.DomainEmptyProfile("other", "build", domain); empty || err == nil {
		t.Fatal("proof accepted for another profile")
	}
	if empty, err := p.DomainEmptyProfile("builder", "other", domain); empty || err == nil {
		t.Fatal("proof accepted for another lane")
	}
}
