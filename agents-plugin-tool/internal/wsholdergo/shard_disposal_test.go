package wsholdergo

import (
	"context"
	"io"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestShardDisposalOldPeerFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		features   []string
	}{
		{name: "old-shard", kind: "shard"},
		{name: "core-no-tenants", kind: "core", features: []string{FeatureShardSessionStop}},
		{name: "core-no-disposal", kind: "core", features: []string{FeatureMultiTenantShards}},
		{name: "pty", kind: "pty", features: []string{FeatureMultiTenantShards, FeatureShardSessionStop}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// No transport exists: a fallback to legacy Stop or any wire call fails.
			c := &Client{endpoint: Endpoint{Kind: tc.kind}, features: tc.features}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			assertWireErrorCode(t, c.StopShardSession(ctx, tenantTestID(tenantTestBoot, 1)+":1", 1), "unsupported_feature", true)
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

type disposalPendingStarter struct {
	*fakeShardStarter
	release chan struct{}
}

func (s *disposalPendingStarter) Start(ctx context.Context, spec SpawnSpec) (Process, error) {
	<-s.release
	return s.fakeShardStarter.Start(ctx, spec)
}

func TestShardDisposalCoreBoundaries(t *testing.T) {
	plain := testClient(t, testService(t, Options{Starter: newFakeShardStarter(4100)}))
	if plain.Supports(FeatureMultiTenantShards) || plain.Supports(FeatureShardSessionStop) {
		t.Fatal("native-only Core advertised tenant features")
	}
	starter := &disposalPendingStarter{newFakeShardStarter(4101), make(chan struct{})}
	f := newTenantTestFixture(t, func(o *Options) {
		o.ShardAdapters = func(string, string, io.Writer) (ShardStarter, error) { return starter, nil }
	})
	release := sync.OnceFunc(func() { close(starter.release) })
	t.Cleanup(release)
	if !f.c.Supports(FeatureMultiTenantShards) || !f.c.Supports(FeatureShardSessionStop) {
		t.Fatal("adapter-enabled Core missing tenant disposal capability")
	}
	ctx := testContext(t)
	native, err := f.c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := tenantTestSpawn(t, f.c, native)
	t.Cleanup(func() { f.s.opts.Starter.(*fakeShardStarter).finishAll(ExitStatus{}) })
	for _, id := range []string{native, "1", tenantTestID(tenantTestBoot, 1) + ":01"} {
		assertWireErrorCode(t, f.c.StopShardSession(ctx, id, n.AttachmentEpoch), "unsupported_operation", true)
		// A caller bypassing the client checks still cannot reach native Stop.
		err = f.c.call(ctx, request{Op: "stop", ChildID: id, AttachmentEpoch: n.AttachmentEpoch, ShardSession: true}, nil, true)
		assertWireErrorCode(t, err, "unsupported_operation", true)
	}
	tenantTestStatus(t, f.c, native, "running")
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	spec := fakeSpec(t, id)
	spec.Kind = "worker"
	spawned := make(chan error, 1)
	go func() { _, err := f.c.Spawn(ctx, spec); spawned <- err }()
	pending := tenantTestStatus(t, f.c, id, "pending")
	assertWireErrorCode(t, f.c.StopShardSession(ctx, id, pending.AttachmentEpoch), "unsupported_operation", true)
	tenantTestStatus(t, f.c, id, "pending")
	release()
	if err := <-spawned; err != nil {
		t.Fatal(err)
	}
	defer starter.finishAll(ExitStatus{})
	st := tenantTestStatus(t, f.c, id, "running")
	assertWireErrorCode(t, f.c.StopShardSession(ctx, id, st.AttachmentEpoch+1), "detached", true)
	assertWireErrorCode(t, f.c.StopShardSession(ctx, id, st.AttachmentEpoch), "unsupported_operation", true)
	tenantTestStatus(t, f.c, id, "running")
}
