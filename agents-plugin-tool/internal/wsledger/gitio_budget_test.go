package wsledger

import (
	"context"
	"testing"
	"time"
)

type deadlineProbe struct {
	deadline    time.Time
	hasDeadline bool
}

func (r *deadlineProbe) RunGit(ctx context.Context, _ string, _ ...string) ([]byte, error) {
	r.deadline, r.hasDeadline = ctx.Deadline()
	return nil, nil
}

func TestGitCommandPhaseBudgetOptIn(t *testing.T) {
	callerDeadline := time.Now().Add(3 * time.Minute)
	parent, cancel := context.WithDeadline(context.Background(), callerDeadline)
	defer cancel()
	for _, command := range []string{"fetch", "push", "config"} {
		t.Run(command, func(t *testing.T) {
			for _, phased := range []bool{false, true} {
				probe := &deadlineProbe{}
				g := &gitRepo{runner: probe}
				ctx := parent
				budget := 20 * time.Second
				if command == "config" {
					budget = 40 * time.Second
				}
				if phased {
					ctx = context.WithValue(ctx, phaseBudgetKey{}, budgets{20 * time.Second, 40 * time.Second})
				}
				before := time.Now()
				if _, err := g.run(ctx, command); err != nil {
					t.Fatal(err)
				}
				after := time.Now()
				if !probe.hasDeadline {
					t.Fatal("runner missing deadline")
				}
				if !phased {
					if !probe.deadline.Equal(callerDeadline) {
						t.Fatalf("unbudgeted deadline = %v, want %v", probe.deadline, callerDeadline)
					}
				} else if probe.deadline.Before(before.Add(budget)) || probe.deadline.After(after.Add(budget)) {
					t.Fatalf("phase deadline %v outside configured budget %v", probe.deadline, budget)
				}
			}
		})
	}
	probe := &deadlineProbe{}
	if _, err := (&gitRepo{runner: probe}).run(context.Background(), "fetch"); err != nil {
		t.Fatal(err)
	}
	if probe.hasDeadline {
		t.Fatal("unbudgeted background call acquired a deadline")
	}
}
