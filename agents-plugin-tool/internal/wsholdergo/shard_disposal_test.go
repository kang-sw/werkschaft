package wsholdergo

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestShardDisposalOldPeerFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		features   []string
	}{
		{name: "old-shard", kind: "shard"},
		{name: "core", kind: "core", features: []string{FeatureShardSessionStop}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// No transport exists: a fallback to legacy Stop or any wire call fails.
			c := &Client{endpoint: Endpoint{Kind: tc.kind}, features: tc.features}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			assertWireErrorCode(t, c.StopShardSession(ctx, "child", 1), "unsupported_feature", true)
		})
	}
}

func TestShardDisposalUnsupportedProcessPreservesLegacyStopT0(t *testing.T) {
	starter := newFakeShardStarter(4100)
	ep := endpoint()
	ep.Kind = "shard"
	s := testService(t, Options{Endpoint: ep, Starter: starter})
	t.Cleanup(func() { starter.finishAll(ExitStatus{}) })
	c := testClient(t, s)
	ctx := testContext(t)
	if !c.Supports(FeatureShardSessionStop) {
		t.Fatal("missing opt-in feature")
	}
	id, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := c.Spawn(ctx, shardSpec(t, id))
	if err != nil {
		t.Fatal(err)
	}
	// This existing shard fixture deliberately lacks the optional stopper.
	assertWireErrorCode(t, c.StopShardSession(ctx, id, st.AttachmentEpoch), "unsupported_operation", true)
	if st, err = c.Status(ctx, id); err != nil || st.State != "running" {
		t.Fatalf("unsupported stop changed child: %+v %v", st, err)
	}
	if err = c.Stop(ctx, id, st.AttachmentEpoch); err != nil {
		t.Fatal(err)
	}
	if st, err = c.Status(ctx, id); err != nil || st.State != "exited" {
		t.Fatalf("legacy stop changed: %+v %v", st, err)
	}
}
