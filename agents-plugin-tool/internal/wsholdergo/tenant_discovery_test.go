package wsholdergo

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTenantSinglePhysicalCoreDiscovery(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	controlR, controlW := io.Pipe()
	readyR, readyW := io.Pipe()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	factory := &tenantTestFactory{}
	clock := newClock()
	ended := make(chan struct{})
	var serveErr error
	var client *Client
	t.Cleanup(func() {
		if client != nil {
			// Only unspawned reservations were created. A boot-scoped drain
			// invalidates them without consuming any completed result.
			if err := client.ShardDrain(testContext(t), ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy"}); err != nil {
				t.Error(err)
			}
			zero := int64(0)
			if _, err := client.Shutdown(testContext(t), ShutdownOptions{GraceMS: &zero}); err != nil {
				t.Error(err)
			}
			client.Close()
		}
		cancel()
		controlW.Close()
		readyR.Close()
		wstestutil.WaitSignal(t, "physical Core fixture joined", ended)
		if serveErr != nil && !errors.Is(serveErr, context.Canceled) {
			t.Error(serveErr)
		}
	})
	go func() {
		serveErr = ServeHolder(ctx, ServeOptions{Kind: "core", CacheDir: root,
			Executable: ExecutableIdentity{Path: exe, Hash: strings.Repeat("a", 64)},
			Clock:      clock, Starter: newFakeShardStarter(os.Getpid()), ShardAdapters: factory.build,
			ShardDiagnostics: io.Discard, Bootstrap: &Bootstrap{Control: controlR, Ready: readyW}})
		readyW.Close()
		close(ended)
	}()
	var record Record
	if err := decodeTestBootstrap(t, readyR, &record); err != nil {
		t.Fatal(err)
	}
	client, err = Attach(testContext(t), record)
	if err != nil {
		t.Fatal(err)
	}
	for n := uint64(1); n <= 24; n++ {
		_, err := client.ShardLaunch(testContext(t), tenantTestLaunch(n, ShardKey{Harness: "agy", Profile: tenantTestID(tenantTestBoot, n)}))
		if err != nil {
			t.Fatal(err)
		}
	}
	inv, err := client.ShardInventory(testContext(t), ShardInventoryOptions{})
	if err != nil || len(inv.Tenants) != 24 {
		t.Fatalf("membership=%d %v", len(inv.Tenants), err)
	}
	records, err := Discover(testContext(t), DiscoveryOptions{CacheDir: root})
	if err != nil || len(records) != 1 {
		t.Fatalf("physical discovery=%+v %v", records, err)
	}
	if records[0].Record.ID != record.ID || record.Kind != "core" || record.PID != os.Getpid() || record.ProtocolVersion != 1 {
		t.Fatalf("record=%+v", record)
	}
	dir, err := discoveryDirForKind(root, holderCore)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	jsonCount := 0
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			jsonCount++
		}
	}
	if jsonCount != 1 {
		t.Fatalf("Core records=%d", jsonCount)
	}
	shardDir, err := discoveryDirForKind(root, holderShard)
	if err != nil {
		t.Fatal(err)
	}
	shards, err := os.ReadDir(shardDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(shards) != 0 {
		t.Fatalf("logical tenants published standalone artifacts: %v", shards)
	}
	factory.mu.Lock()
	defer factory.mu.Unlock()
	for _, dir := range factory.dirs {
		if dir != filepath.Join(root, "holders-go", "shards") {
			t.Fatalf("neutral factory directory=%q", dir)
		}
	}
}
