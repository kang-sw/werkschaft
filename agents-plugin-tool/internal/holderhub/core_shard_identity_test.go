package holderhub

import (
	"context"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestShardHostIdentitySharesPhysicalTupleAndTracksReplacement(t *testing.T) {
	var f *coreShardFixture
	f = newCoreShardFixture(t, func(o *core.Options) {
		o.Starter = core.StartFunc(func(ctx context.Context, spec core.SpawnSpec) (core.Process, error) {
			return (&coreShardStarter{fixture: f}).Start(ctx, spec)
		})
	})
	key := wsholder.ShardKey{Harness: "agy", Slot: "account", Profile: "profile"}
	ids := []string{coreShardLaunch(t, f.h, key), coreShardLaunch(t, f.h, key)}
	procs := []*process{coreShardSpawn(t, f, f.h, ids[0]), coreShardSpawn(t, f, f.h, ids[1])}

	type identity struct {
		coreGenID string
		tenantID  string
		pid       int
		ok        bool
	}
	identityOf := func(id string) identity {
		gen, tenant, pid, ok := f.h.ShardHostIdentity(id)
		return identity{coreGenID: gen, tenantID: tenant, pid: pid, ok: ok}
	}
	mustIdentity := func(id string) identity {
		t.Helper()
		got := identityOf(id)
		if !got.ok {
			t.Fatalf("ShardHostIdentity(%s) refused a running coreShard entry", id)
		}
		return got
	}

	first, second := mustIdentity(ids[0]), mustIdentity(ids[1])
	if first != second {
		t.Fatalf("same-tenant siblings disagree on physical tuple: %+v vs %+v", first, second)
	}
	if first.coreGenID != f.g.record.ID || first.pid != 4321 || first.tenantID == "" {
		t.Fatalf("tuple=%+v want generation %s and fake adapter PID 4321", first, f.g.record.ID)
	}
	// The reader is promoted to CoreShardHost through the embedded *Hub.
	if gen, tenant, pid, ok := f.h.CoreShardHost().ShardHostIdentity(ids[0]); !ok || gen != first.coreGenID || tenant != first.tenantID || pid != first.pid {
		t.Fatalf("promoted CoreShardHost identity=(%s,%s,%d,%v) want %+v", gen, tenant, pid, ok, first)
	}
	f.h.mu.Lock()
	raws := []string{f.h.entries[ids[0]].raw, f.h.entries[ids[1]].raw}
	f.h.mu.Unlock()
	for i, raw := range raws {
		if !allocatedChild(first.tenantID, raw) || !strings.HasPrefix(raw, first.tenantID+":") {
			t.Fatalf("sibling %d raw=%s is not allocated from tenant incarnation %s", i, raw, first.tenantID)
		}
	}
	if raws[0] == raws[1] {
		t.Fatalf("siblings share raw child ID %s", raws[0])
	}

	// Missing and reserved (launched but never spawned) identities refuse.
	for _, id := range []string{"", "gs-00000000000000000000000000000000"} {
		if got := identityOf(id); got.ok {
			t.Fatalf("ShardHostIdentity(%q)=%+v want refusal", id, got)
		}
	}
	reserved := coreShardLaunch(t, f.h, key)
	if got := identityOf(reserved); got.ok {
		t.Fatalf("reserved ShardHostIdentity=%+v want refusal", got)
	}

	// A running ordinary (non-shard) child refuses even with a live PID:
	// its raw ID is allocated from the generation, not a tenant incarnation.
	ordinary := reserve(t, f.h, f.g, "worker")
	coreShardSpawn(t, f, f.h, ordinary)
	if got := identityOf(ordinary); got.ok {
		t.Fatalf("ordinary ShardHostIdentity=%+v want refusal", got)
	}

	// Credential drain plus replacement launch mints a new tenant
	// incarnation on the same generation/PID, so the tuple changes.
	f.h.CoreShardHost().DrainShards(key.Harness, key.Slot, 7)
	replacement := coreShardLaunch(t, f.h, key)
	coreShardSpawn(t, f, f.h, replacement)
	replaced := mustIdentity(replacement)
	if replaced.coreGenID != first.coreGenID || replaced.pid != first.pid {
		t.Fatalf("replacement tuple=%+v want same generation/PID as %+v", replaced, first)
	}
	if replaced.tenantID == first.tenantID {
		t.Fatalf("replacement kept drained tenant incarnation %s", first.tenantID)
	}
	f.h.mu.Lock()
	replacementRaw := f.h.entries[replacement].raw
	f.h.mu.Unlock()
	if !allocatedChild(replaced.tenantID, replacementRaw) || strings.HasPrefix(replacementRaw, first.tenantID+":") {
		t.Fatalf("replacement raw=%s not allocated from replacement tenant %s", replacementRaw, replaced.tenantID)
	}

	// An exited sibling refuses, while its still-running sibling proves.
	procs[0].finish()
	wstestutil.Wait(t, "exited shard identity refused", func() (bool, string) {
		if identityOf(ids[0]).ok {
			return false, "identity still proven after exit"
		}
		return true, "exited"
	})
	if got := mustIdentity(ids[1]); got.tenantID != first.tenantID {
		t.Fatalf("surviving sibling tuple=%+v want tenant %s", got, first.tenantID)
	}
}
