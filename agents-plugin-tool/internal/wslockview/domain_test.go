package wslockview

import (
	"context"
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

func TestFenceDomainAbsentAndUnknown(t *testing.T) {
	p, observer := fixture(t)
	defer p.Close()
	if empty, err := p.FenceDomain(context.Background(), "build", "absent"); !empty || err != nil {
		t.Fatalf("absent=%t %v", empty, err)
	}
	observer.attempts = []wslock.Attempt{{ID: "unknown", Phase: "held", Liveness: wslock.Unknown}}
	if empty, err := p.FenceDomain(context.Background(), "build", "unknown"); empty || err == nil {
		t.Fatalf("unknown=%t %v", empty, err)
	}
}
