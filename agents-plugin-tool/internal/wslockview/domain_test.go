package wslockview

import (
	"github.com/kang-sw/devenv/internal/wslock"
	"testing"
)

func TestDomainEmptyRetainsUnknownRecords(t *testing.T) {
	p, observer := fixture(t)
	if empty, err := p.DomainEmpty("build", "absent"); !empty || err != nil {
		t.Fatalf("absent=%t %v", empty, err)
	}
	observer.attempts = []wslock.Attempt{{ID: "unknown", Phase: "held", Liveness: wslock.Unknown}}
	if empty, err := p.DomainEmpty("build", "unknown"); empty || err == nil {
		t.Fatalf("unknown=%t %v", empty, err)
	}
	if len(observer.reaped) != 0 {
		t.Fatal("emptiness probe attempted fencing")
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if empty, err := p.DomainEmpty("build", "unknown"); empty || err == nil {
		t.Fatalf("closed=%t %v", empty, err)
	}
}
