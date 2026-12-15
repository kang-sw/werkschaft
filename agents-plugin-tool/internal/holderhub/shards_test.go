package holderhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestShardReusePrimaryPerSlotAndIsolation(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })
	sink := newShardRecorderSink()
	h.AddSink(sink)

	keyA1 := wsholder.ShardKey{Harness: "agy", Slot: "slot-a", Profile: "default", CredGen: 1}
	keyB1 := wsholder.ShardKey{Harness: "agy", Slot: "slot-b", Profile: "default", CredGen: 1}
	keyAProf2 := wsholder.ShardKey{Harness: "agy", Slot: "slot-a", Profile: "alt", CredGen: 1}

	idA1, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"a1"}`)}, keyA1)
	if err != nil {
		t.Fatal(err)
	}
	idA2, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"a2"}`)}, keyA1)
	if err != nil {
		t.Fatal(err)
	}
	idB1, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"b1"}`)}, keyB1)
	if err != nil {
		t.Fatal(err)
	}
	idAP2, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"ap2"}`)}, keyAProf2)
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{idA1, idA2, idB1, idAP2} {
		if !IsShardID(id) || !isGoID(id) || !wsholder.ValidID(id) {
			t.Fatalf("invalid shard child id %q", id)
		}
	}

	// Verify 1 primary per (Harness, Slot, Profile, CredGen) and isolation across slots/profiles.
	h.mu.Lock()
	genA1 := h.entries[idA1].generation
	genA2 := h.entries[idA2].generation
	genB1 := h.entries[idB1].generation
	genAP2 := h.entries[idAP2].generation
	genCount := len(h.generations)
	h.mu.Unlock()
	if genA1 != genA2 {
		t.Fatalf("same ShardKey did not reuse primary shard: %s vs %s", genA1.record.ID, genA2.record.ID)
	}
	if genA1 == genB1 || genA1 == genAP2 || genB1 == genAP2 {
		t.Fatalf("distinct slots/profiles shared shard: A=%s B=%s AProf2=%s", genA1.record.ID, genB1.record.ID, genAP2.record.ID)
	}
	if genCount != 3 {
		t.Fatalf("generation count=%d, want 3", genCount)
	}

	// Spawn real acpshard virtual children over the fake ACP child binary.
	cwdA1 := wstestutil.CanonicalTempDir(t)
	cwdA2 := wstestutil.CanonicalTempDir(t)
	cwdB1 := wstestutil.CanonicalTempDir(t)
	cwdAP2 := wstestutil.CanonicalTempDir(t)

	stA1, err := h.Spawn(idA1, shardACPSpawnSpec(t, cwdA1))
	if err != nil {
		t.Fatal(err)
	}
	stA2, err := h.Spawn(idA2, shardACPSpawnSpec(t, cwdA2))
	if err != nil {
		t.Fatal(err)
	}
	stB1, err := h.Spawn(idB1, shardACPSpawnSpec(t, cwdB1))
	if err != nil {
		t.Fatal(err)
	}
	stAP2, err := h.Spawn(idAP2, shardACPSpawnSpec(t, cwdAP2))
	if err != nil {
		t.Fatal(err)
	}

	// Slot A's two virtual children share ONE acpshard OS host PID, distinct from Slot B and Profile 2.
	if stA1.PID <= 0 || stA1.PID != stA2.PID {
		t.Fatalf("reused primary shard virtual children did not share ACP host PID: %d vs %d", stA1.PID, stA2.PID)
	}
	if stB1.PID <= 0 || stB1.PID == stA1.PID || stAP2.PID <= 0 || stAP2.PID == stA1.PID || stB1.PID == stAP2.PID {
		t.Fatalf("isolated shards collided on host PID: A=%d B=%d AProf2=%d", stA1.PID, stB1.PID, stAP2.PID)
	}

	// Drive ACP initialize -> session/new -> session/prompt on both Slot A sessions
	// and confirm multiplexed responses route cleanly to each virtual child.
	for idx, item := range []struct {
		id  string
		cwd string
		tag string
	}{
		{idA1, cwdA1, "turn-a1"},
		{idA2, cwdA2, "turn-a2"},
	} {
		sendJSONRPC(t, h, item.id, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1}})
		wstestutil.Wait(t, "acp initialize "+item.tag, func() (bool, string) {
			out := sink.output(item.id)
			return strings.Contains(out, `"protocolVersion":1`), out
		})
		sendJSONRPC(t, h, item.id, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": map[string]any{"cwd": item.cwd}})
		wantSess := fmt.Sprintf(`"sessionId":"sess-%d"`, idx+1)
		wstestutil.Wait(t, "acp session/new "+item.tag, func() (bool, string) {
			out := sink.output(item.id)
			return strings.Contains(out, wantSess), out
		})
		sendJSONRPC(t, h, item.id, map[string]any{
			"jsonrpc": "2.0",
			"id":      3,
			"method":  "session/prompt",
			"params":  map[string]any{"sessionId": fmt.Sprintf("sess-%d", idx+1), "prompt": item.tag},
		})
		wantChunk := fmt.Sprintf("pid:%d:sess-%d:%s", stA1.PID, idx+1, item.tag)
		wstestutil.Wait(t, "acp prompt output "+item.tag, func() (bool, string) {
			out := sink.output(item.id)
			return strings.Contains(out, wantChunk), out
		})
	}
	if strings.Contains(sink.output(idA1), "turn-a2") || strings.Contains(sink.output(idA2), "turn-a1") {
		t.Fatalf("cross-session output leakage: A1=%q A2=%q", sink.output(idA1), sink.output(idA2))
	}

	// Verify T0 discovery directory isolation: holders-go/ contains only shards/.
	holdersDir := filepath.Join(root, "holders-go")
	topEntries, err := os.ReadDir(holdersDir)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(topEntries, func(i, j int) bool { return topEntries[i].Name() < topEntries[j].Name() })
	if len(topEntries) != 1 || !topEntries[0].IsDir() || topEntries[0].Name() != "shards" {
		t.Fatalf("unexpected holders-go root entries: %+v", topEntries)
	}
	shardFiles, err := os.ReadDir(filepath.Join(holdersDir, "shards"))
	if err != nil {
		t.Fatal(err)
	}
	var jsonCount int
	for _, f := range shardFiles {
		if strings.HasSuffix(f.Name(), ".json") {
			jsonCount++
		}
	}
	if jsonCount != 3 {
		t.Fatalf("shard discovery json count=%d, want 3", jsonCount)
	}

	// Verify SharedProcessPIDs deduplicates shard holder PIDs and virtual child host PIDs.
	pids := h.SharedProcessPIDs()
	wantSet := map[int]bool{
		genA1.record.PID:  true,
		genB1.record.PID:  true,
		genAP2.record.PID: true,
		stA1.PID:          true,
		stB1.PID:          true,
		stAP2.PID:         true,
	}
	if len(pids) != len(wantSet) {
		t.Fatalf("SharedProcessPIDs=%v (len=%d), want %d unique PIDs (%v)", pids, len(pids), len(wantSet), wantSet)
	}
	for _, pid := range pids {
		if !wantSet[pid] {
			t.Fatalf("unexpected PID %d in SharedProcessPIDs=%v", pid, pids)
		}
	}

	// Stopping children and releasing shards removes them from SharedProcessPIDs on retirement.
	for _, id := range []string{idA1, idA2, idB1, idAP2} {
		if err := h.Stop(id); err != nil {
			t.Fatalf("stop %s: %v", id, err)
		}
	}
	res, release := h.StopAllFenced()
	release()
	if len(res.Remaining) != 0 {
		t.Fatalf("StopAllFenced remaining=%+v", res.Remaining)
	}
	if got := h.SharedProcessPIDs(); len(got) != 0 {
		t.Fatalf("SharedProcessPIDs after StopAll=%v, want empty", got)
	}
}

func TestShardOverflowOnLiveCap(t *testing.T) {
	t.Setenv(shardFixtureLiveLimitEnv, "2")
	t.Setenv(shardFixtureModeEnv, "native")
	root := wstestutil.CanonicalTempDir(t)
	h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })
	sink := newShardRecorderSink()
	h.AddSink(sink)

	key := wsholder.ShardKey{Harness: "agy", Slot: "overflow-slot", Profile: "default", CredGen: 1}
	c1, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","n":1}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","n":2}`)}, key)
	if err != nil {
		t.Fatal(err)
	}

	// Fill shard 1 to its LiveEntries=2 cap.
	if _, err := h.Spawn(c1, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(c2, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "c1 ready", func() (bool, string) { return strings.Contains(sink.output(c1), "pipe-ready"), sink.output(c1) })
	wstestutil.Wait(t, "c2 ready", func() (bool, string) { return strings.Contains(sink.output(c2), "pipe-ready"), sink.output(c2) })

	// 3rd launch hits pre-admission capacity refusal on S1 and transparently spawns overflow S2.
	c3, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","n":3}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(c3, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "c3 ready", func() (bool, string) { return strings.Contains(sink.output(c3), "pipe-ready"), sink.output(c3) })

	h.mu.Lock()
	g1 := h.entries[c1].generation
	g2 := h.entries[c2].generation
	g3 := h.entries[c3].generation
	b := h.shards[key]
	instCount := 0
	if b != nil {
		instCount = len(b.instances)
	}
	h.mu.Unlock()
	if g1 != g2 || g3 == g1 || instCount != 2 {
		t.Fatalf("unexpected overflow placement: g1=%s g2=%s g3=%s instCount=%d", g1.record.ID, g2.record.ID, g3.record.ID, instCount)
	}

	// Active children on full S1 remain healthy while overflow S2 runs.
	if err := h.Input(c1, []byte("still-alive\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "c1 output on full shard", func() (bool, string) {
		return strings.Contains(sink.output(c1), "pipe-reply:still-alive"), sink.output(c1)
	})

	// Finishing c1 frees capacity on S1 and lets future exits retire cleanly.
	if err := h.Input(c1, []byte("exit\n"), false); err != nil {
		t.Fatal(err)
	}
	waitShardEntryRetired(t, h, c1)
}

func TestShardLifetimeReplacement(t *testing.T) {
	t.Setenv(shardFixtureLifetimeLimitEnv, "2")
	t.Setenv(shardFixtureModeEnv, "native")
	root := wstestutil.CanonicalTempDir(t)
	ops := newShardOpCounter()
	h := newObservedShardHub(t, root, func(o *core.EnsureOptions) { o.Observe = ops.observe })
	sink := newShardRecorderSink()
	h.AddSink(sink)

	key := wsholder.ShardKey{Harness: "agy", Slot: "lifetime-slot", Profile: "default", CredGen: 1}
	c1, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","n":1}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(c1, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	c2, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","n":2}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(c2, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}

	// After Spawn(c2), S1 reached LifetimeEntries=2 and transitioned to draining.
	// Next LaunchShard must replace S1 with S2 without killing c1/c2.
	c3, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","n":3}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(c3, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}

	h.mu.Lock()
	g1 := h.entries[c1].generation
	g2 := h.entries[c2].generation
	g3 := h.entries[c3].generation
	s1Owned := h.shardByID[g1.record.ID] != nil
	s2Owned := h.shardByID[g3.record.ID] != nil
	h.mu.Unlock()
	if g1 != g2 || g3 == g1 || s1Owned || !s2Owned {
		t.Fatalf("lifetime replacement state: g1=%s g2=%s g3=%s s1Owned=%v s2Owned=%v", g1.record.ID, g2.record.ID, g3.record.ID, s1Owned, s2Owned)
	}

	// Active children on lifetime-drained S1 stay operational and retire S1 when exited.
	if err := h.Input(c1, []byte("from-s1\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "c1 output during lifetime drain", func() (bool, string) {
		return strings.Contains(sink.output(c1), "pipe-reply:from-s1"), sink.output(c1)
	})
	checkIsolation := observeShardIsolation(t, h, root, ops)
	if err := h.Input(c1, []byte("exit\n"), false); err != nil {
		t.Fatal(err)
	}
	if err := h.Input(c2, []byte("exit\n"), false); err != nil {
		t.Fatal(err)
	}
	waitShardEntryRetired(t, h, c1)
	waitShardEntryRetired(t, h, c2)
	waitShardGenerationRetired(t, h, g1.record.ID)
	checkIsolation()
}

func TestShardCredentialDrainAndStaleRefusal(t *testing.T) {
	t.Setenv(shardFixtureModeEnv, "native")
	root := wstestutil.CanonicalTempDir(t)
	h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })
	sink := newShardRecorderSink()
	h.AddSink(sink)

	keyA1 := wsholder.ShardKey{Harness: "agy", Slot: "slot-a", Profile: "p1", CredGen: 1}
	keyA1P2 := wsholder.ShardKey{Harness: "agy", Slot: "slot-a", Profile: "p2", CredGen: 1}
	keyB1 := wsholder.ShardKey{Harness: "agy", Slot: "slot-b", Profile: "p1", CredGen: 1}
	keyA2 := wsholder.ShardKey{Harness: "agy", Slot: "slot-a", Profile: "p1", CredGen: 2}

	cA1, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"a1"}`)}, keyA1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(cA1, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	cA1P2, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"a1p2"}`)}, keyA1P2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(cA1P2, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	cB1, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"b1"}`)}, keyB1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(cB1, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}

	h.mu.Lock()
	genA1 := h.entries[cA1].generation
	genA1P2 := h.entries[cA1P2].generation
	genB1 := h.entries[cB1].generation
	h.mu.Unlock()

	// Raise slot-a watermark to credGen=2; stale launches must lift to credGen=2 while active children survive.
	h.DrainShards("agy", "slot-a", 2)

	if h.ownsShard(genA1.record.ID) || h.ownsShard(genA1P2.record.ID) || !h.ownsShard(genB1.record.ID) {
		t.Fatalf("unexpected shard ownership after DrainShards: a1=%v a1p2=%v b1=%v", h.ownsShard(genA1.record.ID), h.ownsShard(genA1P2.record.ID), h.ownsShard(genB1.record.ID))
	}

	// Active children on drained slot-a shards keep communicating until exit.
	if err := h.Input(cA1, []byte("after-cred-drain\n"), false); err != nil {
		t.Fatal(err)
	}
	if err := h.Input(cA1P2, []byte("after-cred-drain-p2\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "drained credGen=1 output", func() (bool, string) {
		return strings.Contains(sink.output(cA1), "pipe-reply:after-cred-drain"), sink.output(cA1)
	})
	wstestutil.Wait(t, "drained credGen=1 p2 output", func() (bool, string) {
		return strings.Contains(sink.output(cA1P2), "pipe-reply:after-cred-drain-p2"), sink.output(cA1P2)
	})

	// Stale keyA1 (CredGen=1) lifts to floor=2 and opens a fresh credGen=2 shard, never reusing genA1.
	cAStale, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","stale":1}`)}, keyA1)
	if err != nil {
		t.Fatalf("stale credGen=1 launch got %v, want lifted credGen=2 launch", err)
	}
	if _, err := h.Spawn(cAStale, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	if err := h.Input(cAStale, []byte("lifted-stale\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "lifted stale-key child output", func() (bool, string) {
		return strings.Contains(sink.output(cAStale), "pipe-reply:lifted-stale"), sink.output(cAStale)
	})

	// Explicit credGen=2 reuses the lifted primary shard; slot-b credGen=1 continues reusing its primary.
	cA2, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"a2"}`)}, keyA2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(cA2, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	cB1Second, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"b1-2"}`)}, keyB1)
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	genAStale := h.entries[cAStale].generation
	genA2 := h.entries[cA2].generation
	genB1Second := h.entries[cB1Second].generation
	instAStale := h.shardByID[genAStale.record.ID]
	var staleKeyGen uint64
	if instAStale != nil {
		staleKeyGen = instAStale.key.CredGen
	}
	h.mu.Unlock()
	if genAStale == genA1 || genAStale == genA1P2 || genAStale == genB1 || staleKeyGen != 2 {
		t.Fatalf("stale launch placement: genAStale=%s genA1=%s genA1P2=%s genB1=%s credGen=%d", genAStale.record.ID, genA1.record.ID, genA1P2.record.ID, genB1.record.ID, staleKeyGen)
	}
	if genA2 != genAStale || genB1Second != genB1 {
		t.Fatalf("genA2=%s genAStale=%s genB1=%s genB1Second=%s", genA2.record.ID, genAStale.record.ID, genB1.record.ID, genB1Second.record.ID)
	}

	// credGen=0 force-drains all remaining shards for slot-a without killing active children or dropping floor below 2.
	h.DrainShards("agy", "slot-a", 0)
	if h.ownsShard(genA2.record.ID) || !h.ownsShard(genB1.record.ID) {
		t.Fatalf("force DrainShards(0) ownership: a2=%v b1=%v", h.ownsShard(genA2.record.ID), h.ownsShard(genB1.record.ID))
	}
	if err := h.Input(cA2, []byte("after-force-drain\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "force-drained cA2 output", func() (bool, string) {
		return strings.Contains(sink.output(cA2), "pipe-reply:after-force-drain"), sink.output(cA2)
	})

	cAStaleAfterForce, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","stale":2}`)}, keyA1)
	if err != nil {
		t.Fatalf("stale key launch after force DrainShards(0) got %v, want lifted credGen=2 launch", err)
	}
	cA2Next, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"a2-next"}`)}, keyA2)
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	genAStaleAfterForce := h.entries[cAStaleAfterForce].generation
	genA2Next := h.entries[cA2Next].generation
	instAfterForce := h.shardByID[genAStaleAfterForce.record.ID]
	var afterForceGen uint64
	if instAfterForce != nil {
		afterForceGen = instAfterForce.key.CredGen
	}
	h.mu.Unlock()
	if genAStaleAfterForce == genA2 || genAStaleAfterForce == genA1 || afterForceGen != 2 {
		t.Fatalf("post-force-drain stale launch: gen=%s genA2=%s genA1=%s credGen=%d, want fresh credGen=2", genAStaleAfterForce.record.ID, genA2.record.ID, genA1.record.ID, afterForceGen)
	}
	if genA2Next != genAStaleAfterForce {
		t.Fatalf("credGen=2 launch=%s did not reuse floor-lifted shard=%s", genA2Next.record.ID, genAStaleAfterForce.record.ID)
	}

	// Lower credGen DrainShards must not lower shardFloor below 2 or drain the credGen=2 shard.
	h.DrainShards("agy", "slot-a", 1)
	if !h.ownsShard(genAStaleAfterForce.record.ID) {
		t.Fatal("lower credGen DrainShards(1) drained credGen=2 shard or lowered floor")
	}
	h.mu.Lock()
	floorAfterLower := h.shardFloor[shardSlotKey{harness: "agy", slot: "slot-a"}]
	h.mu.Unlock()
	if floorAfterLower != 2 {
		t.Fatalf("shardFloor after DrainShards(1)=%d, want 2", floorAfterLower)
	}
}

type reserveReplyStallGate struct {
	once        sync.Once
	entered     chan struct{}
	releaseCh   chan struct{}
	releaseOnce sync.Once
}

func newReserveReplyStallGate() *reserveReplyStallGate {
	return &reserveReplyStallGate{
		entered:   make(chan struct{}),
		releaseCh: make(chan struct{}),
	}
}

func (g *reserveReplyStallGate) release() {
	g.releaseOnce.Do(func() { close(g.releaseCh) })
}

func (g *reserveReplyStallGate) configure(o *core.Options) {
	o.Hooks.WrapConn = func(c net.Conn) net.Conn {
		return &reserveReplyStallConn{
			Conn:   c,
			gate:   g,
			closed: make(chan struct{}),
		}
	}
}

type reserveReplyStallConn struct {
	net.Conn
	gate      *reserveReplyStallGate
	closed    chan struct{}
	closeOnce sync.Once
}

func (c *reserveReplyStallConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func (c *reserveReplyStallConn) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte(`"child_id"`)) {
		stalledHere := false
		c.gate.once.Do(func() {
			stalledHere = true
			close(c.gate.entered)
		})
		if stalledHere {
			select {
			case <-c.gate.releaseCh:
			case <-c.closed:
			}
		}
	}
	return c.Conn.Write(b)
}

type reserveDropConn struct {
	net.Conn
	calls     *atomic.Int32
	once      sync.Once
	entered   chan struct{}
	releaseCh chan struct{}
	raw       []byte
	out       []byte
}

func (c *reserveDropConn) Read(b []byte) (int, error) {
	for len(c.out) == 0 {
		if idx := bytes.IndexByte(c.raw, '\n'); idx >= 0 {
			line := append([]byte(nil), c.raw[:idx+1]...)
			c.raw = c.raw[idx+1:]
			var req struct {
				Op string `json:"op"`
			}
			if json.Unmarshal(bytes.TrimSpace(line), &req) == nil && req.Op == "reserve" {
				c.calls.Add(1)
				c.once.Do(func() { close(c.entered) })
				<-c.releaseCh
				_ = c.Conn.Close()
				return 0, net.ErrClosed
			}
			c.out = append(c.out, line...)
			break
		}
		tmp := make([]byte, max(len(b), 1024))
		n, err := c.Conn.Read(tmp)
		if n > 0 {
			c.raw = append(c.raw, tmp[:n]...)
			continue
		}
		if len(c.raw) > 0 {
			c.out = append(c.out, c.raw...)
			c.raw = nil
			break
		}
		return 0, err
	}
	n := copy(b, c.out)
	c.out = c.out[n:]
	return n, nil
}

func TestShardCredentialDrainOverlapAndBounds(t *testing.T) {
	t.Run("DrainDuringPrepareLaunchBarrierReselectsAtFloor", func(t *testing.T) {
		t.Setenv(shardFixtureModeEnv, "native")
		root := wstestutil.CanonicalTempDir(t)
		exe := shardExecutableIdentity(t)

		stallEntered := make(chan struct{})
		stallRelease := make(chan struct{})
		var releaseOnce sync.Once
		releaseStall := func() { releaseOnce.Do(func() { close(stallRelease) }) }
		var stallOnce sync.Once

		h := newObservedShardHub(t, root, func(o *core.EnsureOptions) {
			o.PrepareLaunch = func(ctx context.Context) (core.ExecutableIdentity, func(), error) {
				stalledHere := false
				stallOnce.Do(func() {
					stalledHere = true
					close(stallEntered)
				})
				if stalledHere {
					select {
					case <-stallRelease:
					case <-ctx.Done():
						return core.ExecutableIdentity{}, nil, ctx.Err()
					}
				}
				return exe, func() {}, nil
			}
		})
		sink := newShardRecorderSink()
		h.AddSink(sink)

		var launchAStarted, launchBStarted atomic.Bool
		doneA := make(chan struct{})
		doneB := make(chan struct{})
		t.Cleanup(func() {
			releaseStall()
			h.Close()
			if launchAStarted.Load() {
				<-doneA
			}
			if launchBStarted.Load() {
				<-doneB
			}
		})

		keyGen1 := wsholder.ShardKey{Harness: "agy", Slot: "overlap-start", Profile: "default", CredGen: 1}
		launchADone := make(chan shardLaunchResult, 1)
		launchAStarted.Store(true)
		go func() {
			defer close(doneA)
			id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","n":1}`)}, keyGen1)
			launchADone <- shardLaunchResult{id: id, err: err}
		}()

		awaitShardSignalOrEarlyResult(t, "stalled PrepareLaunch on gen1", stallEntered, launchADone)

		// DrainShards advances floor to 2 while launch A is blocked in PrepareLaunch.
		h.DrainShards("agy", "overlap-start", 2)

		// A concurrent stale-key launch immediately proceeds at floor=2 without waiting on A.
		launchBDone := make(chan shardLaunchResult, 1)
		launchBStarted.Store(true)
		go func() {
			defer close(doneB)
			id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","n":2}`)}, keyGen1)
			launchBDone <- shardLaunchResult{id: id, err: err}
		}()
		resB := awaitShardLaunchResult(t, "concurrent stale-key launch at floor=2", launchBDone)
		if resB.err != nil {
			t.Fatalf("concurrent launch B failed: %v", resB.err)
		}

		releaseStall()
		resA := awaitShardLaunchResult(t, "stalled launch A after barrier release", launchADone)
		if resA.err != nil {
			t.Fatalf("stalled launch A failed after DrainShards race: %v", resA.err)
		}

		h.mu.Lock()
		genA := h.entries[resA.id].generation
		genB := h.entries[resB.id].generation
		instB := h.shardByID[genB.record.ID]
		var bCredGen uint64
		if instB != nil {
			bCredGen = instB.key.CredGen
		}
		slotCount := len(h.shardSlots[shardSlotKey{harness: "agy", slot: "overlap-start"}])
		h.mu.Unlock()
		if genA != genB || bCredGen != 2 || slotCount != 1 {
			t.Fatalf("unexpected overlap placement: genA=%s genB=%s credGen=%d slotCount=%d", genA.record.ID, genB.record.ID, bCredGen, slotCount)
		}

		if _, err := h.Spawn(resA.id, shardPipeSpawnSpec(t, root)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Spawn(resB.id, shardPipeSpawnSpec(t, root)); err != nil {
			t.Fatal(err)
		}
		if err := h.Input(resA.id, []byte("overlap-a\n"), false); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "overlap-a output", func() (bool, string) {
			return strings.Contains(sink.output(resA.id), "pipe-reply:overlap-a"), sink.output(resA.id)
		})
		res, release := h.StopAllFenced()
		release()
		if len(res.Remaining) != 0 {
			t.Fatalf("StopAllFenced remaining=%+v", res.Remaining)
		}
	})

	t.Run("DrainDuringReserveReplyAbortsObsoleteAndReselects", func(t *testing.T) {
		t.Setenv(shardFixtureModeEnv, "native")
		root := wstestutil.CanonicalTempDir(t)
		h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })

		h.mu.Lock()
		boot := h.ensureShardBootLocked()
		h.mu.Unlock()
		key1 := wsholder.ShardKey{Harness: "agy", Slot: "overlap-reserve", Profile: "default", CredGen: 1}
		gen1ID := fmt.Sprintf("%s%016x", boot, 1)

		gate := newReserveReplyStallGate()
		s1 := seedInProcessShard(t, h, root, key1, gen1ID, 8500, gate.configure)

		var launchStarted, drainStarted atomic.Bool
		launchExited := make(chan struct{})
		drainDone := make(chan struct{})
		t.Cleanup(func() {
			gate.release()
			h.Close()
			if launchStarted.Load() {
				<-launchExited
			}
			if drainStarted.Load() {
				<-drainDone
			}
		})

		launchDone := make(chan shardLaunchResult, 1)
		launchStarted.Store(true)
		go func() {
			defer close(launchExited)
			id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","reserve_race":1}`)}, key1)
			launchDone <- shardLaunchResult{id: id, err: err}
		}()

		awaitShardSignalOrEarlyResult(t, "reserve reply stalled on gen1", gate.entered, launchDone)

		drainStarted.Store(true)
		go func() {
			defer close(drainDone)
			h.DrainShards("agy", "overlap-reserve", 2)
		}()
		wstestutil.Wait(t, "DrainShards raised floor to 2 and unowned gen1", func() (bool, string) {
			h.mu.Lock()
			floor := h.shardFloor[shardSlotKey{harness: "agy", slot: "overlap-reserve"}]
			owned := h.shardByID[gen1ID] != nil
			h.mu.Unlock()
			return floor == 2 && !owned, fmt.Sprintf("floor=%d owned=%v", floor, owned)
		})

		gate.release()
		wstestutil.WaitSignal(t, "DrainShards finished", drainDone)
		res := awaitShardLaunchResult(t, "LaunchShard reselected at floor=2", launchDone)
		if res.err != nil {
			t.Fatalf("LaunchShard after reserve race failed: %v", res.err)
		}

		h.mu.Lock()
		gen2 := h.entries[res.id].generation
		entryCount := len(h.entries)
		inst2 := h.shardByID[gen2.record.ID]
		var credGen2 uint64
		if inst2 != nil {
			credGen2 = inst2.key.CredGen
		}
		h.mu.Unlock()
		if gen2.record.ID == gen1ID || credGen2 != 2 || entryCount != 1 {
			t.Fatalf("obsolete reservation was not abandoned/reselected: gen=%s gen1=%s credGen=%d entries=%d", gen2.record.ID, gen1ID, credGen2, entryCount)
		}
		if st := s1.svc.State(); st != "draining" && st != "closed" {
			t.Fatalf("obsolete gen1 shard state=%s, want draining or closed", st)
		}
		wstestutil.WaitSignal(t, "obsolete gen1 shard retired", s1.ended)
		if _, err := h.Spawn(res.id, shardPipeSpawnSpec(t, root)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("DrainDoesNotRetryUncertainReserve", func(t *testing.T) {
		root := wstestutil.CanonicalTempDir(t)
		h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })

		h.mu.Lock()
		boot := h.ensureShardBootLocked()
		h.mu.Unlock()
		key1 := wsholder.ShardKey{Harness: "agy", Slot: "uncertain-reserve", Profile: "default", CredGen: 1}
		gen1ID := fmt.Sprintf("%s%016x", boot, 1)

		var reserveCalls atomic.Int32
		entered := make(chan struct{})
		releaseCh := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseCh) }) }

		seedInProcessShard(t, h, root, key1, gen1ID, 8600, func(o *core.Options) {
			o.Hooks.WrapConn = func(c net.Conn) net.Conn {
				return &reserveDropConn{
					Conn:      c,
					calls:     &reserveCalls,
					entered:   entered,
					releaseCh: releaseCh,
				}
			}
		})

		var launchStarted, drainStarted atomic.Bool
		launchExited := make(chan struct{})
		drainDone := make(chan struct{})
		t.Cleanup(func() {
			release()
			h.Close()
			if launchStarted.Load() {
				<-launchExited
			}
			if drainStarted.Load() {
				<-drainDone
			}
		})

		launchDone := make(chan shardLaunchResult, 1)
		launchStarted.Store(true)
		go func() {
			defer close(launchExited)
			id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","uncertain":1}`)}, key1)
			launchDone <- shardLaunchResult{id: id, err: err}
		}()

		awaitShardSignalOrEarlyResult(t, "uncertain reserve entered", entered, launchDone)

		drainStarted.Store(true)
		go func() {
			defer close(drainDone)
			h.DrainShards("agy", "uncertain-reserve", 2)
		}()
		wstestutil.Wait(t, "DrainShards raised floor before uncertain reserve error", func() (bool, string) {
			h.mu.Lock()
			floor := h.shardFloor[shardSlotKey{harness: "agy", slot: "uncertain-reserve"}]
			h.mu.Unlock()
			return floor == 2, fmt.Sprintf("floor=%d", floor)
		})

		release()
		wstestutil.WaitSignal(t, "DrainShards completed", drainDone)
		res := awaitShardLaunchResult(t, "uncertain reserve returned without retry", launchDone)
		var wire *core.Error
		if !errors.As(res.err, &wire) || !wire.Uncertain {
			t.Fatalf("uncertain reserve err=%v, want core.Error with Uncertain=true", res.err)
		}
		if got := reserveCalls.Load(); got != 1 {
			t.Fatalf("reserveCalls=%d, want 1 (must not retry uncertain Reserve)", got)
		}
	})

	t.Run("GenerationAdvanceResetsPerGenBudgetAndChurnStaysBounded", func(t *testing.T) {
		t.Setenv(shardFixtureModeEnv, "native")
		root := wstestutil.CanonicalTempDir(t)
		exe := shardExecutableIdentity(t)

		var calls atomic.Int32
		var h *Hub
		h = newObservedShardHub(t, root, func(o *core.EnsureOptions) {
			o.PrepareLaunch = func(ctx context.Context) (core.ExecutableIdentity, func(), error) {
				switch calls.Add(1) {
				case 1:
					// Exhaust 1st gen1 fresh attempt via force drain (floor unchanged).
					h.DrainShards("agy", "budget-reset", 0)
				case 2:
					// Exhaust 2nd gen1 fresh attempt while lifting floor to 2.
					h.DrainShards("agy", "budget-reset", 2)
				}
				return exe, func() {}, nil
			}
		})

		keyReset := wsholder.ShardKey{Harness: "agy", Slot: "budget-reset", Profile: "default", CredGen: 1}
		id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","reset":1}`)}, keyReset)
		if err != nil {
			t.Fatalf("LaunchShard after gen1 exhaustion + floor advance got %v, want gen2 success", err)
		}
		if got := calls.Load(); got != 3 {
			t.Fatalf("PrepareLaunch calls=%d, want 3 (2 gen1 + 1 gen2)", got)
		}
		h.mu.Lock()
		inst := h.shardByID[h.entries[id].generation.record.ID]
		var gotGen uint64
		if inst != nil {
			gotGen = inst.key.CredGen
		}
		h.mu.Unlock()
		if gotGen != 2 {
			t.Fatalf("selected shard CredGen=%d, want 2", gotGen)
		}

		// Continuous sign-in churn on a dedicated slot and cache root must terminate within maxTotalFreshShardAttempts.
		churnRoot := wstestutil.CanonicalTempDir(t)
		var churnCalls atomic.Int32
		var hChurn *Hub
		hChurn = newObservedShardHub(t, churnRoot, func(o *core.EnsureOptions) {
			o.PrepareLaunch = func(ctx context.Context) (core.ExecutableIdentity, func(), error) {
				n := churnCalls.Add(1)
				hChurn.DrainShards("agy", "churn-slot", uint64(n+1))
				return exe, func() {}, nil
			}
		})
		keyChurn := wsholder.ShardKey{Harness: "agy", Slot: "churn-slot", Profile: "default", CredGen: 1}
		if _, err := hChurn.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","churn":1}`)}, keyChurn); err == nil {
			t.Fatal("LaunchShard under unbounded sign-in churn succeeded unexpectedly")
		}
		if got := churnCalls.Load(); got != maxTotalFreshShardAttempts {
			t.Fatalf("churn PrepareLaunch calls=%d, want %d", got, maxTotalFreshShardAttempts)
		}
		wstestutil.Wait(t, "drained gen1 shards retired before StopAll", func() (bool, string) {
			h.Scan()
			h.mu.Lock()
			n := len(h.generations)
			h.mu.Unlock()
			return n == 1, fmt.Sprintf("generations=%d", n)
		})
		res, release := h.StopAllFenced()
		release()
		if len(res.Remaining) != 0 {
			t.Fatalf("StopAllFenced remaining=%+v", res.Remaining)
		}
		wstestutil.Wait(t, "churned shards retired before StopAll", func() (bool, string) {
			hChurn.Scan()
			hChurn.mu.Lock()
			n := len(hChurn.generations)
			hChurn.mu.Unlock()
			return n == 0, fmt.Sprintf("generations=%d", n)
		})
		resChurn, releaseChurn := hChurn.StopAllFenced()
		releaseChurn()
		if len(resChurn.Remaining) != 0 {
			t.Fatalf("churn StopAllFenced remaining=%+v", resChurn.Remaining)
		}
	})
}

func TestShardBootDrainSurvivingChildAndFromSeqReplay(t *testing.T) {
	t.Setenv(shardFixtureModeEnv, "native")
	root := wstestutil.CanonicalTempDir(t)
	h1 := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })
	sink1 := newShardRecorderSink()
	h1.AddSink(sink1)

	key := wsholder.ShardKey{Harness: "agy", Slot: "boot-slot", Profile: "default", CredGen: 1}
	id, err := h1.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","boot":1}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h1.Spawn(id, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "pipe-ready addr", func() (bool, string) {
		return strings.Contains(sink1.output(id), "pipe-ready:"), sink1.output(id)
	})
	if err := h1.Input(id, []byte("before-restart\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "before-restart delivered", func() (bool, string) {
		return strings.Contains(sink1.output(id), "pipe-reply:before-restart"), sink1.output(id)
	})

	var ctrlAddr string
	for _, line := range strings.Split(sink1.output(id), "\n") {
		if strings.HasPrefix(line, "pipe-ready:") {
			ctrlAddr = strings.TrimPrefix(line, "pipe-ready:")
			break
		}
	}
	if ctrlAddr == "" {
		t.Fatalf("missing pipe-ready control address in %q", sink1.output(id))
	}

	var lastSeq uint64
	for _, ev := range sink1.outputEvents(id) {
		if ev.Seq > lastSeq {
			lastSeq = ev.Seq
		}
	}
	if lastSeq == 0 {
		t.Fatal("expected positive sequence number before daemon restart")
	}

	h1.mu.Lock()
	g1 := h1.entries[id].generation
	ep := g1.clients[harnessRole].Endpoint()
	h1.mu.Unlock()

	// Closing h1 detaches without stopping the shard or its virtual child.
	h1.Close()

	// Verify via direct core.Dial that the detached shard stayed alive, and trigger
	// output on the surviving child while no hub is attached.
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	probe, err := core.Dial(ctx, ep)
	if err != nil {
		t.Fatalf("Dial after h1.Close: %v", err)
	}
	inv, err := probe.List(ctx, core.ListOptions{})
	probe.Close()
	if err != nil || inv.State != "accepting" || len(inv.Children) != 1 || inv.Children[0].State != "running" {
		t.Fatalf("detached shard inventory=%+v err=%v", inv, err)
	}

	ctrlConn, err := net.Dial("tcp4", ctrlAddr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintln(ctrlConn, "while-detached")
	ctrlConn.Close()

	// Start daemon h2 (different shardBoot) and Scan: foreign-boot shard must be
	// drained without killing the surviving child, and FromSeq replay must deliver
	// only records after lastSeq.
	var exitCalls atomic.Int32
	h2 := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error {
		exitCalls.Add(1)
		return nil
	})
	sink2 := newShardRecorderSink()
	h2.AddSink(sink2)
	h2.Scan()
	wstestutil.Wait(t, "while-detached replayed on h2 Scan", func() (bool, string) {
		return strings.Contains(sink2.output(id), "ctrl:while-detached"), sink2.output(id)
	})

	// Verify explicit FromSeq replay after lastSeq omits pre-cursor records.
	replaySink := newShardRecorderSink()
	h2.AddSink(replaySink)
	if err := h2.ReplayFrom(id, lastSeq+1); err != nil {
		t.Fatalf("ReplayFrom after restart: %v", err)
	}
	wstestutil.Wait(t, "while-detached replayed from seq", func() (bool, string) {
		return strings.Contains(replaySink.output(id), "ctrl:while-detached"), replaySink.output(id)
	})
	for _, ev := range replaySink.outputEvents(id) {
		if ev.Seq <= lastSeq {
			t.Fatalf("FromSeq replay delivered pre-cursor seq=%d <= lastSeq=%d (%q)", ev.Seq, lastSeq, ev.Data)
		}
	}

	// Verify foreign-boot shard was transitioned to draining by h2's Scan.
	probe2, err := core.Dial(ctx, ep)
	if err != nil {
		t.Fatalf("Dial after h2.Scan: %v", err)
	}
	inv2, err := probe2.List(ctx, core.ListOptions{})
	probe2.Close()
	if err != nil || inv2.State != "draining" {
		t.Fatalf("foreign-boot shard state after h2.Scan=%+v err=%v, want draining", inv2, err)
	}
	if h2.ownsShard(g1.record.ID) {
		t.Fatal("h2 claimed ownership of foreign-boot shard")
	}

	// New LaunchShard on h2 must allocate a new same-boot shard, not reuse g1.
	newID, err := h2.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","boot":2}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	h2.mu.Lock()
	g2 := h2.entries[newID].generation
	h2.mu.Unlock()
	if g2.record.ID == g1.record.ID {
		t.Fatalf("h2 reused foreign-boot shard %s", g1.record.ID)
	}

	// Surviving child on drained g1 remains interactive, exits cleanly, and retires g1.
	if err := h2.Input(id, []byte("after-restart\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "after-restart output", func() (bool, string) {
		return strings.Contains(sink2.output(id), "pipe-reply:after-restart"), sink2.output(id)
	})
	if err := h2.Input(id, []byte("exit\n"), false); err != nil {
		t.Fatal(err)
	}
	waitShardEntryRetired(t, h2, id)
	waitShardGenerationRetired(t, h2, g1.record.ID)
	if exitCalls.Load() != 1 {
		t.Fatalf("OnExit calls=%d, want 1", exitCalls.Load())
	}
}

func TestShardStopAllCleanupAndImmediateRepeat(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })
	key := wsholder.ShardKey{Harness: "agy", Slot: "stopall-slot", Profile: "default", CredGen: 1}
	id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","stop":1}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(id, shardACPSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}

	res1, release1 := h.StopAllFenced()
	if len(res1.Remaining) != 0 || len(res1.Stopped) != 1 || res1.Stopped[0] != id {
		release1()
		t.Fatalf("first StopAllFenced=%+v", res1)
	}
	if _, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","fenced":1}`)}, key); !errors.Is(err, wsholder.ErrStopping) {
		release1()
		t.Fatalf("LaunchShard while fenced got %v, want ErrStopping", err)
	}
	release1()

	// Immediately repeated StopAllFenced must be an empty clean no-op.
	res2, release2 := h.StopAllFenced()
	release2()
	if len(res2.Stopped) != 0 || len(res2.Remaining) != 0 {
		t.Fatalf("repeated StopAllFenced=%+v, want empty Stopped and Remaining", res2)
	}

	h.mu.Lock()
	gens, entries := len(h.generations), len(h.entries)
	h.mu.Unlock()
	if gens != 0 || entries != 0 {
		t.Fatalf("leftover generations=%d entries=%d after StopAll", gens, entries)
	}
}

func TestShardBoundedPoolIndicesAndLRUEviction(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })
	h.mu.Lock()
	boot := h.ensureShardBootLocked()
	h.mu.Unlock()

	type seeded struct {
		key wsholder.ShardKey
		id  string
		s   *inProcessShard
	}
	items := make([]seeded, maxShardBuckets)
	// Seed items[0] (touch candidate), then items[1] with an active child, then
	// items[2..127] so items[0] starts at the LRU tail and items[1] sits right ahead of it.
	key0 := wsholder.ShardKey{Harness: "agy", Slot: "lru-000", Profile: "default", CredGen: 1}
	id0 := fmt.Sprintf("%s%016x", boot, 1)
	items[0] = seeded{key: key0, id: id0, s: seedInProcessShard(t, h, root, key0, id0, 6000)}

	key1 := wsholder.ShardKey{Harness: "agy", Slot: "lru-001", Profile: "default", CredGen: 1}
	id1 := fmt.Sprintf("%s%016x", boot, 2)
	items[1] = seeded{key: key1, id: id1, s: seedInProcessShard(t, h, root, key1, id1, 6001)}
	cTail, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","lru":1}`)}, items[1].key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(cTail, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}

	for i := 2; i < maxShardBuckets; i++ {
		key := wsholder.ShardKey{Harness: "agy", Slot: fmt.Sprintf("lru-%03d", i), Profile: "default", CredGen: 1}
		instID := fmt.Sprintf("%s%016x", boot, i+1)
		s := seedInProcessShard(t, h, root, key, instID, 6000+i)
		items[i] = seeded{key: key, id: instID, s: s}
	}

	// Touch items[0] via LaunchShard so it moves to the LRU head, making items[1] (with active cTail)
	// the exact LRU tail.
	if _, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","lru":"touch0"}`)}, items[0].key); err != nil {
		t.Fatal(err)
	}

	// Inserting the 129th bucket must evict items[1] (now the tail), keep items[0],
	// and bound len(h.shards) <= maxShardBuckets.
	key129 := wsholder.ShardKey{Harness: "agy", Slot: "lru-128", Profile: "default", CredGen: 1}
	id129 := fmt.Sprintf("%s%016x", boot, maxShardBuckets+1)
	s129 := startInProcessShard(t, root, id129, 7000)
	mgr129, err := h.opts.Core.ShardManager(id129)
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	b129 := &shardBucket{key: key129}
	h.shards[key129] = b129
	h.touchShardBucketLocked(b129)
	h.evictShardBucketTailLocked()
	h.indexShardInstanceLocked(b129, &shardInstance{key: key129, instanceID: id129, manager: mgr129})
	shardsLen := len(h.shards)
	byIDLen := len(h.shardByID)
	slotsLen := len(h.shardSlots)
	h.mu.Unlock()
	_ = s129

	if shardsLen != maxShardBuckets || byIDLen != maxShardBuckets || slotsLen != maxShardBuckets {
		t.Fatalf("unbounded shard indices after eviction: shards=%d byID=%d slots=%d", shardsLen, byIDLen, slotsLen)
	}
	if h.ownsShard(items[1].id) {
		t.Fatalf("LRU tail %s remained owned after eviction", items[1].id)
	}
	if !h.ownsShard(items[0].id) {
		t.Fatalf("touched bucket %s was wrongly evicted", items[0].id)
	}

	// Next Scan census sees !ownsShard(items[1]) and gracefully drains it while cTail keeps running.
	h.Scan()
	if items[1].s.svc.State() != "draining" {
		t.Fatalf("evicted tail state=%s after Scan, want draining", items[1].s.svc.State())
	}
	st, err := h.Status(cTail)
	if err != nil || st.Child.State != "running" {
		t.Fatalf("active child on evicted shard disrupted: st=%+v err=%v", st, err)
	}

	// Dead and drained cohorts must leave shard indices at zero once drained/exited.
	items[1].s.starter.finishAll()
	waitShardEntryRetired(t, h, cTail)
	for i := 0; i < maxShardBuckets; i++ {
		if i == 1 {
			continue
		}
		h.DrainShards(items[i].key.Harness, items[i].key.Slot, 0)
	}
	h.DrainShards(key129.Harness, key129.Slot, 0)

	// Also verify dead-cohort removal on shard_exited refusal: seed one shard, stop its service,
	// and LaunchShard so it is pruned on shard_exited.
	deadKey := wsholder.ShardKey{Harness: "agy", Slot: "dead-cohort", Profile: "default", CredGen: 1}
	deadID := fmt.Sprintf("%s%016x", boot, maxShardBuckets+2)
	deadS := seedInProcessShard(t, h, root, deadKey, deadID, 7500)
	// First LaunchShard adopts deadS, then cancel deadS so next LaunchShard hits shard_exited/dead removal
	// and falls back to spawning a fresh shard; then drain that too.
	deadC, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","dead":1}`)}, deadKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(deadC, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	deadS.starter.finishAll()
	waitShardEntryRetired(t, h, deadC)
	deadS.cancel()
	wstestutil.WaitSignal(t, "dead cohort stopped", deadS.ended)

	// Drain deadKey before checking index emptiness.
	h.DrainShards(deadKey.Harness, deadKey.Slot, 0)
	h.mu.Lock()
	finalShards, finalSlots, finalByID := len(h.shards), len(h.shardSlots), len(h.shardByID)
	h.mu.Unlock()
	if finalShards != 0 || finalSlots != 0 || finalByID != 0 {
		t.Fatalf("indices not bounded to zero after drain/dead cleanup: shards=%d slots=%d byID=%d", finalShards, finalSlots, finalByID)
	}
}

func TestShardCensusRetryForRemovedSameBootID(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })
	h.mu.Lock()
	boot := h.ensureShardBootLocked()
	h.mu.Unlock()

	key := wsholder.ShardKey{Harness: "agy", Slot: "census-retry", Profile: "default", CredGen: 1}
	id := fmt.Sprintf("%s%016x", boot, 1)
	gate := &drainGateWrap{}
	s := seedInProcessShard(t, h, root, key, id, 8100, gate.configure)

	// Adopt and run an active virtual child so the shard remains live when removed from pool.
	childID, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","retry":1}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(childID, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}

	// Force the first Drain RPC to fail, then remove the same-boot shard from the pool via DrainShards.
	gate.failOnce.Store(true)
	h.DrainShards(key.Harness, key.Slot, 2)
	if h.ownsShard(id) {
		t.Fatal("removed same-boot shard still reported owned")
	}
	if s.svc.State() != "accepting" {
		t.Fatalf("state=%s after failed Drain, want accepting", s.svc.State())
	}

	// Fail Drain once more on the first Scan census so we prove Scan marks Incomplete and retains drainOnly.
	gate.failOnce.Store(true)
	h.Scan()
	if !h.Snapshot().Incomplete {
		t.Fatal("failed Drain during Scan did not mark snapshot Incomplete")
	}
	if s.svc.State() != "accepting" {
		t.Fatalf("state=%s after failed Scan Drain, want accepting", s.svc.State())
	}

	// Second Scan census must retry Drain for the removed same-boot ID and succeed.
	h.Scan()
	if s.svc.State() != "draining" {
		t.Fatalf("state=%s after census retry, want draining", s.svc.State())
	}
	if h.Snapshot().Incomplete {
		t.Fatal("census retry did not clear Incomplete")
	}
	s.starter.finishAll()
	waitShardEntryRetired(t, h, childID)
	waitShardGenerationRetired(t, h, id)
}

func TestShardOwnershipConcurrencyNoDeadlock(t *testing.T) {
	t.Setenv(shardFixtureModeEnv, "native")
	root := wstestutil.CanonicalTempDir(t)
	h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })

	// Seed an initial shard so concurrent readers/writers exercise live ownership immediately.
	key0 := wsholder.ShardKey{Harness: "agy", Slot: "conc-0", Profile: "default", CredGen: 1}
	id0, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","conc":0}`)}, key0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(id0, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	gen0 := h.entries[id0].generation.record.ID
	h.mu.Unlock()

	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := wsholder.ShardKey{Harness: "agy", Slot: fmt.Sprintf("conc-%d", w%2), Profile: "default", CredGen: uint64(1 + w%2)}
			for iter := 0; iter < 5; iter++ {
				_ = h.ownsShard(gen0)
				_ = h.SharedProcessPIDs()
				_ = h.Snapshot()
				if id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","conc":1}`)}, key); err == nil {
					_, _ = h.Spawn(id, shardPipeSpawnSpec(t, root))
				}
				if iter%2 == 1 {
					h.DrainShards("agy", key.Slot, 0)
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 4; i++ {
			h.Scan()
		}
	}()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	wstestutil.WaitSignal(t, "concurrent shard ownership operations finished without deadlock", done)

	res, release := h.StopAllFenced()
	release()
	if len(res.Remaining) != 0 {
		t.Fatalf("StopAll after concurrent shard ops remaining=%+v", res.Remaining)
	}
}

func TestShardExitReachesSinkWhenTransportClosesBeforeAck(t *testing.T) {
	t.Run("CrashOrDrainClosesTransportBeforeAckOnScan", func(t *testing.T) {
		root := wstestutil.CanonicalTempDir(t)
		var durableCalls atomic.Int32
		h := newRealShardHub(t, root, func(d wsholder.Descriptor, e wsholder.Exit) error {
			durableCalls.Add(1)
			return nil
		})
		sink := newShardRecorderSink()
		h.AddSink(sink)

		h.mu.Lock()
		boot := h.ensureShardBootLocked()
		h.mu.Unlock()
		key := wsholder.ShardKey{Harness: "agy", Slot: "crash-ack", Profile: "default", CredGen: 1}
		genID := fmt.Sprintf("%s%016x", boot, 1)
		s := seedInProcessShard(t, h, root, key, genID, 8200)

		id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","crash":1}`)}, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}}); err != nil {
			t.Fatal(err)
		}
		p := <-s.starter.ch

		// Gate the sink on "gate-frame" so exit stays queued while transport closes and disk unlinks.
		gateEntered := make(chan struct{})
		gateRelease := make(chan struct{})
		var gateOnce sync.Once
		sink.setGate(func(_ string, ev wsholder.Event) {
			if ev.Event == "output" && strings.Contains(string(ev.Data), "gate-frame") {
				gateOnce.Do(func() { close(gateEntered); <-gateRelease })
			}
		})
		if _, err := p.write.Write([]byte("gate-frame\n")); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "sink gated on gate-frame", gateEntered)

		// Crash/drain: finish virtual child (queues exit into e.queue), close service transport,
		// and unlink discovery record BEFORE Ack.
		s.starter.triggerDrain()
		p.finish()
		h.mu.Lock()
		e := h.entries[id]
		h.mu.Unlock()
		wstestutil.Wait(t, "exit queued behind gated sink", func() (bool, string) {
			return len(e.queue) > 0, fmt.Sprintf("queue len=%d", len(e.queue))
		})

		s.cancel()
		wstestutil.WaitSignal(t, "crashed shard closed transport", s.ended)
		s.removeRecord()

		// Scan sees disk record absent and calls retireEntryLocked(e) WITHOUT clearing g.clients.
		h.Scan()
		close(gateRelease)

		waitShardEntryRetired(t, h, id)
		wstestutil.WaitSignal(t, "delivery worker joined", e.workerDone)
		ev, ok := sink.hasExit(id)
		if !ok || ev.ExitCode == nil || *ev.ExitCode != 0 {
			t.Fatalf("exit did not reach sink when transport closed before Ack: ok=%v ev=%+v", ok, ev)
		}
		if durableCalls.Load() != 1 {
			t.Fatalf("OnExit calls=%d, want 1", durableCalls.Load())
		}
		res, release := h.StopAllFenced()
		release()
		if len(res.Stopped) != 0 || len(res.Remaining) != 0 {
			t.Fatalf("immediate StopAll after retired crash=%+v, want empty", res)
		}
	})

	// Regression check for retireGeneration (operations.go:581) clearing g.clients before
	// deliver() drains queued exit frames on e.done, causing deliverOne (events.go:657) to drop exit.
	t.Run("StopAllRetireGenerationWithPendingExitInQueue", func(t *testing.T) {
		root := wstestutil.CanonicalTempDir(t)
		var durableCalls atomic.Int32
		h := newRealShardHub(t, root, func(d wsholder.Descriptor, e wsholder.Exit) error {
			durableCalls.Add(1)
			return nil
		})
		sink := newShardRecorderSink()
		h.AddSink(sink)

		h.mu.Lock()
		boot := h.ensureShardBootLocked()
		h.mu.Unlock()
		key := wsholder.ShardKey{Harness: "agy", Slot: "retire-gen-exit", Profile: "default", CredGen: 1}
		genID := fmt.Sprintf("%s%016x", boot, 2)

		var hookList atomic.Bool
		var s *inProcessShard
		listEntered := make(chan struct{})
		var listOnce sync.Once
		s = seedInProcessShard(t, h, root, key, genID, 8300, func(o *core.Options) {
			o.Hooks.WrapConn = func(c net.Conn) net.Conn {
				return &stopAllListCrashConn{
					Conn:    c,
					armed:   &hookList,
					onReply: func() { listOnce.Do(func() { close(listEntered) }) },
				}
			}
		})

		id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","retire_race":1}`)}, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}}); err != nil {
			t.Fatal(err)
		}
		p := <-s.starter.ch

		// Gate delivery on "before-exit" so the queued exit remains in e.queue when StopAllFenced retires g.
		gateEntered := make(chan struct{})
		gateRelease := make(chan struct{})
		var gateOnce sync.Once
		sink.setGate(func(_ string, ev wsholder.Event) {
			if ev.Event == "output" && strings.Contains(string(ev.Data), "before-exit") {
				gateOnce.Do(func() { close(gateEntered); <-gateRelease })
			}
		})
		if _, err := p.write.Write([]byte("before-exit\n")); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "sink gated on before-exit", gateEntered)

		// Finish child so exit enters e.queue behind before-exit, while shard stays alive
		// ("accepting") on disk until StopAllFenced's pre-stop Scan census observes it.
		p.finish()
		h.mu.Lock()
		e := h.entries[id]
		h.mu.Unlock()
		wstestutil.Wait(t, "exit queued behind before-exit", func() (bool, string) {
			return len(e.queue) > 0, fmt.Sprintf("queue len=%d", len(e.queue))
		})

		// Arm WrapConn so StopAllFenced's pre-stop Scan census observes the generation, and immediately
		// thereafter shut down/unlink the shard so stopReclaiming sees dead transport + retired-on-disk,
		// triggering retireGeneration(id, g, client) at operations.go:468 while e still has queued exit.
		hookList.Store(true)
		stopDone := make(chan wsholder.StopAllResult, 1)
		go func() {
			res, release := h.StopAllFenced()
			release()
			stopDone <- res
		}()
		wstestutil.WaitSignal(t, "StopAllFenced Scan List observed shard", listEntered)
		s.cancel()
		wstestutil.WaitSignal(t, "shard service stopped before Ack", s.ended)
		s.removeRecord()

		stopCtx, stopCancel := wstestutil.WaitContext(t)
		var res1 wsholder.StopAllResult
		select {
		case res1 = <-stopDone:
			stopCancel()
		case <-stopCtx.Done():
			t.Fatal("timed out waiting for StopAllFenced")
		}
		close(gateRelease)
		wstestutil.WaitSignal(t, "delivery worker joined", e.workerDone)

		// Verify immediate repeated StopAllFenced is empty.
		res2, release2 := h.StopAllFenced()
		release2()
		if len(res2.Stopped) != 0 || len(res2.Remaining) != 0 {
			t.Fatalf("repeated StopAllFenced=%+v, want empty", res2)
		}
		_ = res1

		// Defect check: retireGeneration (operations.go:581) zeroes g.clients before deliver() drains
		// e.queue on <-e.done, so deliverOne (events.go:657) sees e.clientLocked() == nil != d.client
		// and drops the queued exit before it reaches the sink or OnExit.
		if _, ok := sink.hasExit(id); !ok {
			t.Fatalf("pending exit dropped by retireGeneration clearing g.clients before deliver drained e.queue (durableCalls=%d)", durableCalls.Load())
		}
		if durableCalls.Load() != 1 {
			t.Fatalf("OnExit calls=%d, want 1", durableCalls.Load())
		}
	})
}

type stopAllListCrashConn struct {
	net.Conn
	armed   *atomic.Bool
	onReply func()
	pending []byte
}

func (c *stopAllListCrashConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if n > 0 && c.armed.Load() {
		c.pending = append(c.pending, b[:n]...)
		for {
			idx := bytes.IndexByte(c.pending, '\n')
			if idx < 0 {
				break
			}
			line := c.pending[:idx]
			c.pending = c.pending[idx+1:]
			var resp struct {
				Result struct {
					Children json.RawMessage `json:"children"`
				} `json:"result"`
			}
			if json.Unmarshal(line, &resp) == nil && len(resp.Result.Children) > 0 {
				c.onReply()
			}
		}
	}
	return n, err
}

type shardOpCounter struct {
	mu     sync.Mutex
	counts map[core.FileOperation]int
}

func newShardOpCounter() *shardOpCounter {
	return &shardOpCounter{counts: map[core.FileOperation]int{}}
}

func (c *shardOpCounter) observe(op core.FileOperation) {
	c.mu.Lock()
	c.counts[op]++
	c.mu.Unlock()
}

func (c *shardOpCounter) snapshot() map[core.FileOperation]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[core.FileOperation]int, len(c.counts))
	for k, v := range c.counts {
		out[k] = v
	}
	return out
}

func shardOpDelta(before, after map[core.FileOperation]int) map[core.FileOperation]int {
	delta := map[core.FileOperation]int{}
	for k, v := range after {
		if d := v - before[k]; d != 0 {
			delta[k] = d
		}
	}
	return delta
}

func newObservedShardHub(t *testing.T, root string, configure func(*core.EnsureOptions)) *Hub {
	t.Helper()
	opts := core.EnsureOptions{
		CacheDir:   root,
		Executable: shardExecutableIdentity(t),
	}
	if configure != nil {
		configure(&opts)
	}
	mgr, err := core.NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	h := New(Options{
		Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(root, "holders")}),
		Core:   mgr,
		OnExit: func(wsholder.Descriptor, wsholder.Exit) error { return nil },
	})
	wstestutil.CloseBeforeTempDir(t, func() error {
		h.Close()
		return nil
	})
	return h
}

type shardLaunchResult struct {
	id  string
	err error
}

func awaitShardSignalOrEarlyResult(t *testing.T, what string, signal <-chan struct{}, early <-chan shardLaunchResult) {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case <-signal:
	case res := <-early:
		t.Fatalf("%s returned before reaching barrier: id=%q err=%v", what, res.id, res.err)
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", what)
	}
}

func awaitShardLaunchResult(t *testing.T, what string, ch <-chan shardLaunchResult) shardLaunchResult {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case res := <-ch:
		return res
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", what)
		return shardLaunchResult{}
	}
}

type listStallGate struct {
	once        sync.Once
	entered     chan struct{}
	releaseCh   chan struct{}
	releaseOnce sync.Once
}

func newListStallGate() *listStallGate {
	return &listStallGate{
		entered:   make(chan struct{}),
		releaseCh: make(chan struct{}),
	}
}

func (g *listStallGate) release() {
	g.releaseOnce.Do(func() { close(g.releaseCh) })
}

func (g *listStallGate) configure(o *core.Options) {
	o.Hooks.WrapConn = func(c net.Conn) net.Conn {
		return &stallListConn{
			Conn:   c,
			gate:   g,
			closed: make(chan struct{}),
		}
	}
}

type stallListConn struct {
	net.Conn
	gate      *listStallGate
	raw       []byte
	out       []byte
	closed    chan struct{}
	closeOnce sync.Once
}

func (c *stallListConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func (c *stallListConn) Read(b []byte) (int, error) {
	for len(c.out) == 0 {
		if idx := bytes.IndexByte(c.raw, '\n'); idx >= 0 {
			line := append([]byte(nil), c.raw[:idx+1]...)
			c.raw = c.raw[idx+1:]
			var req struct {
				Op string `json:"op"`
			}
			if json.Unmarshal(bytes.TrimSpace(line), &req) == nil && req.Op == "list" {
				stalledHere := false
				c.gate.once.Do(func() {
					stalledHere = true
					close(c.gate.entered)
				})
				if stalledHere {
					select {
					case <-c.gate.releaseCh:
					case <-c.closed:
					}
				}
			}
			c.out = append(c.out, line...)
			break
		}
		tmp := make([]byte, max(len(b), 1024))
		n, err := c.Conn.Read(tmp)
		if n > 0 {
			c.raw = append(c.raw, tmp[:n]...)
			continue
		}
		if len(c.raw) > 0 {
			c.out = append(c.out, c.raw...)
			c.raw = nil
			break
		}
		return 0, err
	}
	n := copy(b, c.out)
	c.out = c.out[n:]
	return n, nil
}

func TestShardIndependentSlotStartWhileInstanceStalled(t *testing.T) {
	t.Run("ColdStartViaPrepareLaunch", func(t *testing.T) {
		root := wstestutil.CanonicalTempDir(t)
		exe := shardExecutableIdentity(t)
		obs := newShardOpCounter()

		stallEntered := make(chan struct{})
		stallRelease := make(chan struct{})
		var releaseOnce sync.Once
		releaseStall := func() { releaseOnce.Do(func() { close(stallRelease) }) }
		var stallOnce sync.Once

		h := newObservedShardHub(t, root, func(o *core.EnsureOptions) {
			o.Observe = obs.observe
			o.PrepareLaunch = func(ctx context.Context) (core.ExecutableIdentity, func(), error) {
				stalledHere := false
				stallOnce.Do(func() {
					stalledHere = true
					close(stallEntered)
				})
				if stalledHere {
					select {
					case <-stallRelease:
					case <-ctx.Done():
						return core.ExecutableIdentity{}, nil, ctx.Err()
					}
				}
				return exe, func() {}, nil
			}
		})
		sink := newShardRecorderSink()
		h.AddSink(sink)

		var launchAStarted, launchBStarted atomic.Bool
		doneA := make(chan struct{})
		doneB := make(chan struct{})
		t.Cleanup(func() {
			releaseStall()
			h.Close()
			if launchAStarted.Load() {
				<-doneA
			}
			if launchBStarted.Load() {
				<-doneB
			}
		})

		keyA := wsholder.ShardKey{Harness: "agy", Slot: "slot-stalled", Profile: "default", CredGen: 1}
		keyB := wsholder.ShardKey{Harness: "agy", Slot: "slot-independent", Profile: "default", CredGen: 1}

		launchADone := make(chan shardLaunchResult, 1)
		launchAStarted.Store(true)
		go func() {
			defer close(doneA)
			id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"a1"}`)}, keyA)
			launchADone <- shardLaunchResult{id: id, err: err}
		}()

		awaitShardSignalOrEarlyResult(t, "slot A stalled at PrepareLaunch", stallEntered, launchADone)

		// Unrelated slot B must cold-start, ensure, spawn, and warm-reuse without waiting for slot A
		// and without performing extraneous directory scans or process-table queries.
		beforeColdB := obs.snapshot()
		launchBDone := make(chan shardLaunchResult, 1)
		launchBStarted.Store(true)
		go func() {
			defer close(doneB)
			id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"b1"}`)}, keyB)
			launchBDone <- shardLaunchResult{id: id, err: err}
		}()
		resB := awaitShardLaunchResult(t, "unrelated slot B cold LaunchShard", launchBDone)
		if resB.err != nil {
			t.Fatalf("unrelated slot B LaunchShard failed while slot A stalled: %v", resB.err)
		}
		if !IsShardID(resB.id) {
			t.Fatalf("unexpected slot B child id %q", resB.id)
		}
		coldDeltaB := shardOpDelta(beforeColdB, obs.snapshot())
		if got := coldDeltaB[core.FileOperation{Category: "state", Operation: "read_dir"}]; got != 0 {
			t.Fatalf("slot B cold Ensure scanned shard directory: read_dir=%d delta=%+v", got, coldDeltaB)
		}
		if got := coldDeltaB[core.FileOperation{Category: "identity", Operation: "query_process"}]; got != 0 {
			t.Fatalf("slot B cold Ensure queried sibling processes: query_process=%d delta=%+v", got, coldDeltaB)
		}
		if got := coldDeltaB[core.FileOperation{Category: "process", Operation: "start_service"}]; got != 1 {
			t.Fatalf("slot B cold Ensure start_service=%d, want 1 (delta=%+v)", got, coldDeltaB)
		}

		cwdB := wstestutil.CanonicalTempDir(t)
		stB, err := h.Spawn(resB.id, shardACPSpawnSpec(t, cwdB))
		if err != nil {
			t.Fatalf("slot B Spawn failed while slot A stalled: %v", err)
		}
		sendJSONRPC(t, h, resB.id, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1}})
		wstestutil.Wait(t, "slot B acp initialize", func() (bool, string) {
			out := sink.output(resB.id)
			return strings.Contains(out, `"protocolVersion":1`), out
		})
		sendJSONRPC(t, h, resB.id, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": map[string]any{"cwd": cwdB}})
		wstestutil.Wait(t, "slot B acp session/new", func() (bool, string) {
			out := sink.output(resB.id)
			return strings.Contains(out, `"sessionId":"sess-1"`), out
		})
		sendJSONRPC(t, h, resB.id, map[string]any{
			"jsonrpc": "2.0",
			"id":      3,
			"method":  "session/prompt",
			"params":  map[string]any{"sessionId": "sess-1", "prompt": "while-a-stalled"},
		})
		wantChunkB := fmt.Sprintf("pid:%d:sess-1:while-a-stalled", stB.PID)
		wstestutil.Wait(t, "slot B acp prompt while slot A stalled", func() (bool, string) {
			out := sink.output(resB.id)
			return strings.Contains(out, wantChunkB), out
		})

		// Warm reuse on slot B while slot A remains stalled performs zero holder file operations.
		beforeWarmB := obs.snapshot()
		idB2, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"b2"}`)}, keyB)
		if err != nil {
			t.Fatalf("slot B warm LaunchShard failed while slot A stalled: %v", err)
		}
		if warmDeltaB := shardOpDelta(beforeWarmB, obs.snapshot()); len(warmDeltaB) != 0 {
			t.Fatalf("slot B warm LaunchShard performed unexpected file ops: %+v", warmDeltaB)
		}

		select {
		case earlyA := <-launchADone:
			t.Fatalf("slot A completed before stall barrier release: %+v", earlyA)
		default:
		}

		releaseStall()
		resA := awaitShardLaunchResult(t, "slot A LaunchShard after barrier release", launchADone)
		if resA.err != nil {
			t.Fatalf("slot A LaunchShard after release failed: %v", resA.err)
		}
		if !IsShardID(resA.id) {
			t.Fatalf("unexpected slot A child id %q", resA.id)
		}

		h.mu.Lock()
		genA := h.entries[resA.id].generation
		genB := h.entries[resB.id].generation
		genB2 := h.entries[idB2].generation
		h.mu.Unlock()
		if genB != genB2 || genA == genB {
			t.Fatalf("unexpected generations: genA=%s genB=%s genB2=%s", genA.record.ID, genB.record.ID, genB2.record.ID)
		}

		cwdA := wstestutil.CanonicalTempDir(t)
		stA, err := h.Spawn(resA.id, shardACPSpawnSpec(t, cwdA))
		if err != nil {
			t.Fatalf("slot A Spawn failed: %v", err)
		}
		if stA.PID <= 0 || stA.PID == stB.PID {
			t.Fatalf("slot A and slot B collided on host PID: A=%d B=%d", stA.PID, stB.PID)
		}
		for _, id := range []string{resA.id, resB.id} {
			if err := h.Stop(id); err != nil {
				t.Fatalf("stop %s: %v", id, err)
			}
		}
		res, release := h.StopAllFenced()
		release()
		if len(res.Remaining) != 0 {
			t.Fatalf("StopAllFenced remaining=%+v", res.Remaining)
		}
	})

	t.Run("SeededInstanceEnsureStalledViaConn", func(t *testing.T) {
		root := wstestutil.CanonicalTempDir(t)
		obs := newShardOpCounter()
		h := newObservedShardHub(t, root, func(o *core.EnsureOptions) {
			o.Observe = obs.observe
		})
		sink := newShardRecorderSink()
		h.AddSink(sink)

		h.mu.Lock()
		boot := h.ensureShardBootLocked()
		h.mu.Unlock()
		keyA := wsholder.ShardKey{Harness: "agy", Slot: "seeded-stalled", Profile: "default", CredGen: 1}
		keyB := wsholder.ShardKey{Harness: "agy", Slot: "seeded-independent", Profile: "default", CredGen: 1}
		genIDA := fmt.Sprintf("%s%016x", boot, 1)

		gate := newListStallGate()
		_ = seedInProcessShard(t, h, root, keyA, genIDA, 8400, gate.configure)

		var launchAStarted, launchBStarted atomic.Bool
		doneA := make(chan struct{})
		doneB := make(chan struct{})
		t.Cleanup(func() {
			gate.release()
			h.Close()
			if launchAStarted.Load() {
				<-doneA
			}
			if launchBStarted.Load() {
				<-doneB
			}
		})

		launchADone := make(chan shardLaunchResult, 1)
		launchAStarted.Store(true)
		go func() {
			defer close(doneA)
			id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"sa1"}`)}, keyA)
			launchADone <- shardLaunchResult{id: id, err: err}
		}()

		awaitShardSignalOrEarlyResult(t, "seeded slot A stalled on checkAccepting List", gate.entered, launchADone)

		beforeB := obs.snapshot()
		launchBDone := make(chan shardLaunchResult, 1)
		launchBStarted.Store(true)
		go func() {
			defer close(doneB)
			id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker","slot":"sb1"}`)}, keyB)
			launchBDone <- shardLaunchResult{id: id, err: err}
		}()
		resB := awaitShardLaunchResult(t, "unrelated slot B LaunchShard while seeded slot A stalled", launchBDone)
		if resB.err != nil {
			t.Fatalf("unrelated slot B LaunchShard failed while seeded slot A stalled: %v", resB.err)
		}
		if !IsShardID(resB.id) {
			t.Fatalf("unexpected slot B child id %q", resB.id)
		}
		deltaB := shardOpDelta(beforeB, obs.snapshot())
		if got := deltaB[core.FileOperation{Category: "state", Operation: "read_dir"}]; got != 0 {
			t.Fatalf("slot B Ensure scanned shard directory: read_dir=%d delta=%+v", got, deltaB)
		}
		if got := deltaB[core.FileOperation{Category: "identity", Operation: "query_process"}]; got != 0 {
			t.Fatalf("slot B Ensure queried sibling processes: query_process=%d delta=%+v", got, deltaB)
		}
		if got := deltaB[core.FileOperation{Category: "process", Operation: "start_service"}]; got != 1 {
			t.Fatalf("slot B Ensure start_service=%d, want 1 (delta=%+v)", got, deltaB)
		}

		cwdB := wstestutil.CanonicalTempDir(t)
		if _, err := h.Spawn(resB.id, shardACPSpawnSpec(t, cwdB)); err != nil {
			t.Fatalf("slot B Spawn failed while seeded slot A stalled: %v", err)
		}
		sendJSONRPC(t, h, resB.id, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1}})
		wstestutil.Wait(t, "slot B acp initialize while seeded slot A stalled", func() (bool, string) {
			out := sink.output(resB.id)
			return strings.Contains(out, `"protocolVersion":1`), out
		})

		select {
		case earlyA := <-launchADone:
			t.Fatalf("seeded slot A completed before List stall release: %+v", earlyA)
		default:
		}

		gate.release()
		resA := awaitShardLaunchResult(t, "seeded slot A LaunchShard after barrier release", launchADone)
		if resA.err != nil {
			t.Fatalf("seeded slot A LaunchShard failed after release: %v", resA.err)
		}
		if !IsShardID(resA.id) {
			t.Fatalf("unexpected seeded slot A child id %q", resA.id)
		}
		if _, err := h.Spawn(resA.id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}}); err != nil {
			t.Fatalf("seeded slot A Spawn failed: %v", err)
		}
		res, release := h.StopAllFenced()
		release()
		if len(res.Remaining) != 0 {
			t.Fatalf("StopAllFenced remaining=%+v", res.Remaining)
		}
	})
}
