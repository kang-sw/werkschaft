package wsremote

import (
	"context"
	"testing"
)

func TestAccountLeaveRejoinAfterRestart(t *testing.T) {
	ctx := context.Background()
	relay := accountTestRelay(t, "", nil)
	a := accountTestManager(t, testBridgeStore(t), nil)
	b := accountTestManager(t, testBridgeStore(t), nil)
	if err := a.Bootstrap(ctx, relay.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	yes := true
	for round := 0; round < 2; round++ {
		if err := b.Enroll(ctx, relay.URL, "B"); err != nil {
			t.Fatal(err)
		}
		if round == 1 {
			b.opts.Store = reopenAccountFixStore(t, b.opts.Store)
			b = accountTestManager(t, b.opts.Store, nil)
		}
		accountTestApprove(t, a, b, &yes)
		if err := b.PollActivation(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Leave(ctx, false); err != nil {
			t.Fatal(err)
		}
		var rows int
		if err := b.opts.Store.conn.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM bridge_account_roster").Scan(&rows); err != nil || rows != 0 {
			t.Fatalf("rows=%d err=%v", rows, err)
		}
	}
	if err := b.Enroll(ctx, relay.URL, "B"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Leave(ctx, false); err != nil {
		t.Fatal(err)
	}
	if b.Status().State != "none" || b.opts.Store.ServeConfig().PendingHostToken != "" {
		t.Fatal("enrollment not cancelled")
	}
}
