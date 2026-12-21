package holderhub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func holderPreflightTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		desc := info.Mode().String() + " " + fmt.Sprint(info.Size())
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			desc += " -> " + target
		case info.Mode().IsRegular():
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			desc += " " + hex.EncodeToString(sum[:])
		}
		out[filepath.ToSlash(rel)] = desc
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func holderPreflightRequireError(t *testing.T, err error, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want containing %q", contains)
	}
	if contains != "" && !strings.Contains(err.Error(), contains) {
		t.Fatalf("error = %v, want containing %q", err, contains)
	}
}

func holderPreflightSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symbolic links unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

type holderPreflightService struct {
	svc        *core.Service
	record     core.Record
	recordPath string
	mu         sync.Mutex
	procs      []*process
}

func (h *holderPreflightService) finishAll() {
	h.mu.Lock()
	procs := append([]*process(nil), h.procs...)
	h.mu.Unlock()
	for _, p := range procs {
		p.finish()
	}
}

func startHolderPreflightService(t *testing.T, root, idDigit, hashDigit, kind string, configure ...func(*core.Options)) *holderPreflightService {
	t.Helper()
	h := &holderPreflightService{}
	ready, ended := make(chan struct{}), make(chan struct{})
	endpoint := core.Endpoint{
		ID: strings.Repeat(idDigit, 32), Kind: kind, ProtocolVersion: 1,
		BinaryHash: strings.Repeat(hashDigit, 64), Token: strings.Repeat("a", 64),
	}
	opts := core.Options{
		Endpoint: endpoint,
		Starter: core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
			p := newProcess()
			h.mu.Lock()
			h.procs = append(h.procs, p)
			h.mu.Unlock()
			if kind == "pty" {
				return &ptyProcess{process: p}, nil
			}
			return p, nil
		}),
		Hooks: core.Hooks{
			Ready:   func(context.Context, core.Endpoint) error { close(ready); return nil },
			Cleanup: func(context.Context, core.Endpoint) error { return os.Remove(h.recordPath) },
		},
	}
	for _, change := range configure {
		change(&opts)
	}
	svc, err := core.NewService(opts)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(ended); _ = svc.Serve(ctx, listener) }()
	wstestutil.WaitSignal(t, kind+" holder ready", ready)
	t.Cleanup(func() {
		h.finishAll()
		cancel()
		wstestutil.WaitSignal(t, kind+" holder joined", ended)
	})
	_, portText, _ := net.SplitHostPort(svc.Endpoint().Address)
	port, _ := strconv.Atoi(portText)
	unsafe := false
	record := core.Record{
		Schema: 1, ID: endpoint.ID, PID: 9999, Port: port, Token: endpoint.Token,
		Kind: kind, ProtocolVersion: 1, BinaryHash: endpoint.BinaryHash,
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &unsafe,
	}
	dir := filepath.Join(root, "holders-go")
	if kind == "pty" {
		dir = filepath.Join(dir, "pty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	h.record = record
	h.recordPath = filepath.Join(dir, record.Generation()+".json")
	if err := os.WriteFile(h.recordPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	return h
}

func holderPreflightDial(t *testing.T, svc *core.Service) *core.Client {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	c, err := core.Dial(ctx, svc.Endpoint(), core.ClientOptions{OnEvent: func(core.Event) {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func holderPreflightSpawn(t *testing.T, c *core.Client, kind string) string {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	raw, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	specKind, mode := "worker", "pipe"
	if kind == "pty" {
		specKind, mode = "terminal", "pty"
	}
	if _, err := c.Spawn(ctx, core.SpawnSpec{
		ChildID: raw, Kind: specKind, Mode: mode, Argv: []string{"fixture"},
		Cwd: os.TempDir(), Env: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	return raw
}

func holderPreflightWaitStatus(t *testing.T, c *core.Client, id, state string, acked bool) core.Status {
	t.Helper()
	var status core.Status
	wstestutil.Wait(t, "holder child "+state, func() (bool, string) {
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		var err error
		status, err = c.Status(ctx, id)
		return err == nil && status.State == state && status.Acked == acked, fmt.Sprintf("%+v %v", status, err)
	})
	return status
}

func holderPreflightTenantLaunch(t *testing.T, f *coreShardFixture, key wsholder.ShardKey, candidate string) string {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	raw, err := f.c.ShardLaunch(ctx, core.ShardLaunchOptions{
		ShardKey:            core.ShardKey{Harness: key.Harness, Slot: key.Slot, Profile: key.Profile, CredGen: key.CredGen},
		CandidateInstanceID: candidate,
		Session:             json.RawMessage(`{"fixture":true}`), RingBytes: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func holderPreflightTenantSpawn(t *testing.T, f *coreShardFixture, raw string) *process {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if _, err := f.c.Spawn(ctx, core.SpawnSpec{
		ChildID: raw, Kind: "worker", Mode: "pipe", Argv: []string{"fixture"},
		Cwd: f.root, Env: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.processes) == 0 {
		t.Fatal("tenant spawn did not create a fixture process")
	}
	return f.processes[len(f.processes)-1]
}

func TestPreflightGoHoldersArgumentsAndEmptyNamespaces(t *testing.T) {
	state := t.TempDir()
	before := holderPreflightTree(t, state)
	if err := PreflightGoHolders(nil, state); err != nil {
		t.Fatalf("empty state: %v", err)
	}
	if err := PreflightGoHolders(context.Background(), ""); err == nil {
		t.Fatal("empty dir accepted")
	}
	if err := PreflightGoHolderNamespace(context.Background(), "relative/cache", "core"); err == nil {
		t.Fatal("relative cache dir accepted")
	}
	if err := PreflightGoHolderNamespace(context.Background(), state, "bogus"); err == nil {
		t.Fatal("unsupported kind accepted")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := PreflightGoHolders(canceled, state); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled preflight = %v", err)
	}
	if after := holderPreflightTree(t, state); !reflect.DeepEqual(before, after) {
		t.Fatalf("empty preflight changed tree:\nbefore %v\nafter  %v", before, after)
	}

	// Empty namespaces plus allowed lock files pass unchanged.
	coreDir := filepath.Join(state, "holders-go")
	if err := os.MkdirAll(filepath.Join(coreDir, "pty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(coreDir, "shards"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".start.lock", ".owner.lock"} {
		if err := os.WriteFile(filepath.Join(coreDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before = holderPreflightTree(t, state)
	if err := PreflightGoHolders(context.Background(), state); err != nil {
		t.Fatalf("empty namespaces with locks: %v", err)
	}
	if after := holderPreflightTree(t, state); !reflect.DeepEqual(before, after) {
		t.Fatalf("empty namespace preflight changed tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestPreflightGoHoldersCurrentAndLegacyDiscovery(t *testing.T) {
	state := t.TempDir()
	live := filepath.Join(state, "live")
	startRecordedHolder(t, live, "1", "2", "core")
	startRecordedHolder(t, live, "3", "4", "pty")
	startInProcessShard(t, live, strings.Repeat("5", 32), 8100)
	startRecordedHolder(t, state, "6", "7", "core")
	startRecordedHolder(t, state, "8", "9", "pty")
	startInProcessShard(t, state, strings.Repeat("a", 32), 8200)

	before := holderPreflightTree(t, state)
	if err := PreflightGoHolders(context.Background(), state); err != nil {
		t.Fatalf("current and legacy discovery: %v", err)
	}
	if after := holderPreflightTree(t, state); !reflect.DeepEqual(before, after) {
		t.Fatalf("discovery preflight changed tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestPreflightGoHoldersChildLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind string
		root func(state string) string
	}{
		{"core-live", "core", func(state string) string { return filepath.Join(state, "live") }},
		{"pty-live", "pty", func(state string) string { return filepath.Join(state, "live") }},
		{"core-legacy", "core", func(state string) string { return state }},
		{"shard-legacy", "shard", func(state string) string { return state }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			root := tc.root(state)
			var svc *core.Service
			var finish func()
			if tc.kind == "shard" {
				shard := startInProcessShard(t, root, strings.Repeat("b", 32), 8300)
				svc = shard.svc
				finish = shard.starter.finishAll
			} else {
				holder := startHolderPreflightService(t, root, "c", "d", tc.kind)
				svc = holder.svc
				finish = holder.finishAll
			}
			client := holderPreflightDial(t, svc)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()

			raw, err := client.Reserve(ctx)
			if err != nil {
				t.Fatal(err)
			}
			before := holderPreflightTree(t, state)
			err = PreflightGoHolders(context.Background(), state)
			holderPreflightRequireError(t, err, "still holds a reservation")
			if svc.State() != "accepting" {
				t.Fatalf("reserved preflight changed service state: %s", svc.State())
			}
			holderPreflightWaitStatus(t, client, raw, "reserved", false)
			if after := holderPreflightTree(t, state); !reflect.DeepEqual(before, after) {
				t.Fatalf("reserved failure changed tree:\nbefore %v\nafter  %v", before, after)
			}

			specKind, mode := "worker", "pipe"
			if tc.kind == "pty" {
				specKind, mode = "terminal", "pty"
			}
			if _, err := client.Spawn(ctx, core.SpawnSpec{
				ChildID: raw, Kind: specKind, Mode: mode, Argv: []string{"fixture"},
				Cwd: os.TempDir(), Env: []string{},
			}); err != nil {
				t.Fatal(err)
			}
			holderPreflightWaitStatus(t, client, raw, "running", false)
			before = holderPreflightTree(t, state)
			err = PreflightGoHolders(context.Background(), state)
			holderPreflightRequireError(t, err, "is still running")
			if svc.State() != "accepting" {
				t.Fatalf("running preflight changed service state: %s", svc.State())
			}
			holderPreflightWaitStatus(t, client, raw, "running", false)
			if after := holderPreflightTree(t, state); !reflect.DeepEqual(before, after) {
				t.Fatalf("running failure changed tree:\nbefore %v\nafter  %v", before, after)
			}

			finish()
			holderPreflightWaitStatus(t, client, raw, "exited", false)
			before = holderPreflightTree(t, state)
			err = PreflightGoHolders(context.Background(), state)
			holderPreflightRequireError(t, err, "unacknowledged exit")
			if svc.State() != "accepting" {
				t.Fatalf("unacked preflight changed service state: %s", svc.State())
			}
			holderPreflightWaitStatus(t, client, raw, "exited", false)
			if after := holderPreflightTree(t, state); !reflect.DeepEqual(before, after) {
				t.Fatalf("unacked failure changed tree:\nbefore %v\nafter  %v", before, after)
			}

			if err := client.Ack(ctx, raw); err != nil {
				t.Fatal(err)
			}
			holderPreflightWaitStatus(t, client, raw, "exited", true)
			before = holderPreflightTree(t, state)
			if err := PreflightGoHolders(context.Background(), state); err != nil {
				t.Fatalf("acked exit preflight: %v", err)
			}
			if after := holderPreflightTree(t, state); !reflect.DeepEqual(before, after) {
				t.Fatalf("acked preflight changed tree:\nbefore %v\nafter  %v", before, after)
			}
		})
	}
}

func TestPreflightGoHoldersTenantCoreAndNoForcedDrain(t *testing.T) {
	f := newCoreShardFixture(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	before := holderPreflightTree(t, f.root)
	if err := PreflightGoHolders(ctx, f.root); err != nil {
		t.Fatalf("tenant-capable core with no tenants: %v", err)
	}
	if after := holderPreflightTree(t, f.root); !reflect.DeepEqual(before, after) {
		t.Fatalf("empty tenant preflight changed tree:\nbefore %v\nafter  %v", before, after)
	}

	raw := holderPreflightTenantLaunch(t, f, wsholder.ShardKey{Harness: "agy"}, "aaaabbbbccccdddd0000000000000001")
	drains, acks, shutdowns := f.wire.count("shard_drain"), f.wire.count("ack"), f.wire.count("shutdown")
	err := PreflightGoHolders(ctx, f.root)
	holderPreflightRequireError(t, err, "still holds a reservation")
	if f.s.State() != "accepting" {
		t.Fatalf("reserved tenant preflight changed state: %s", f.s.State())
	}
	if f.wire.count("shard_drain") != drains || f.wire.count("ack") != acks || f.wire.count("shutdown") != shutdowns {
		t.Fatalf("reserved preflight mutated holder: drains=%d acks=%d shutdown=%d",
			f.wire.count("shard_drain")-drains, f.wire.count("ack")-acks, f.wire.count("shutdown")-shutdowns)
	}
	if after := holderPreflightTree(t, f.root); !reflect.DeepEqual(before, after) {
		t.Fatalf("reserved tenant failure changed tree:\nbefore %v\nafter  %v", before, after)
	}

	p := holderPreflightTenantSpawn(t, f, raw)
	holderPreflightWaitStatus(t, f.c, raw, "running", false)
	drains, acks, shutdowns = f.wire.count("shard_drain"), f.wire.count("ack"), f.wire.count("shutdown")
	err = PreflightGoHolders(ctx, f.root)
	holderPreflightRequireError(t, err, "is still running")
	if f.s.State() != "accepting" {
		t.Fatalf("running tenant preflight changed state: %s", f.s.State())
	}
	if f.wire.count("shard_drain") != drains || f.wire.count("ack") != acks || f.wire.count("shutdown") != shutdowns {
		t.Fatalf("running preflight mutated holder: drains=%d acks=%d shutdown=%d",
			f.wire.count("shard_drain")-drains, f.wire.count("ack")-acks, f.wire.count("shutdown")-shutdowns)
	}

	p.finish()
	holderPreflightWaitStatus(t, f.c, raw, "exited", false)
	drains, acks, shutdowns = f.wire.count("shard_drain"), f.wire.count("ack"), f.wire.count("shutdown")
	err = PreflightGoHolders(ctx, f.root)
	holderPreflightRequireError(t, err, "unacknowledged exit")
	if f.s.State() != "accepting" {
		t.Fatalf("unacked tenant preflight changed state: %s", f.s.State())
	}
	if f.wire.count("shard_drain") != drains || f.wire.count("ack") != acks || f.wire.count("shutdown") != shutdowns {
		t.Fatalf("unacked preflight mutated holder: drains=%d acks=%d shutdown=%d",
			f.wire.count("shard_drain")-drains, f.wire.count("ack")-acks, f.wire.count("shutdown")-shutdowns)
	}
	holderPreflightWaitStatus(t, f.c, raw, "exited", false)

	if err := f.c.Ack(ctx, raw); err != nil {
		t.Fatal(err)
	}
	holderPreflightWaitStatus(t, f.c, raw, "exited", true)
	drains, acks, shutdowns = f.wire.count("shard_drain"), f.wire.count("ack"), f.wire.count("shutdown")
	before = holderPreflightTree(t, f.root)
	if err := PreflightGoHolders(ctx, f.root); err != nil {
		t.Fatalf("acked tenant preflight: %v", err)
	}
	if f.wire.count("shard_drain") != drains || f.wire.count("ack") != acks || f.wire.count("shutdown") != shutdowns {
		t.Fatalf("acked preflight mutated holder: drains=%d acks=%d shutdown=%d",
			f.wire.count("shard_drain")-drains, f.wire.count("ack")-acks, f.wire.count("shutdown")-shutdowns)
	}
	if f.s.State() != "accepting" {
		t.Fatalf("acked preflight changed state: %s", f.s.State())
	}
	if after := holderPreflightTree(t, f.root); !reflect.DeepEqual(before, after) {
		t.Fatalf("acked tenant preflight changed tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestPreflightGoHoldersLongPagesAndInventoryFailures(t *testing.T) {
	t.Run("long-pages", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "d", "e", "core")
		client := holderPreflightDial(t, holder.svc)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		const count = 130
		ids := make([]string, 0, count)
		for i := 0; i < count; i++ {
			ids = append(ids, holderPreflightSpawn(t, client, "core"))
		}
		holder.finishAll()
		wstestutil.Wait(t, "all fixture children exited", func() (bool, string) {
			for _, id := range ids {
				st, err := client.Status(ctx, id)
				if err != nil || st.State != "exited" || st.Acked {
					return false, fmt.Sprintf("%s: %+v %v", id, st, err)
				}
			}
			return true, "exited"
		})
		for _, id := range ids {
			if err := client.Ack(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
		before := holderPreflightTree(t, state)
		if err := PreflightGoHolders(context.Background(), state); err != nil {
			t.Fatalf("long page inventory: %v", err)
		}
		if after := holderPreflightTree(t, state); !reflect.DeepEqual(before, after) {
			t.Fatalf("long page preflight changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})

	t.Run("inventory-failures", func(t *testing.T) {
		f := newCoreShardFixture(t)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		mutate := func(op string, fn func(map[string]any)) {
			f.wire.setReply(func(got string, b []byte) ([]byte, error) {
				if got != op {
					return b, nil
				}
				var m map[string]any
				if err := json.Unmarshal(b, &m); err != nil {
					return nil, err
				}
				fn(m)
				out, err := json.Marshal(m)
				if err != nil {
					return nil, err
				}
				return append(out, '\n'), nil
			})
		}

		mutate("list", func(m map[string]any) {
			result, _ := m["result"].(map[string]any)
			result["next"] = "bogus"
		})
		err := PreflightGoHolders(ctx, f.root)
		holderPreflightRequireError(t, err, "inventory")
		f.wire.setReply(nil)

		f.wire.setReply(func(op string, b []byte) ([]byte, error) {
			if op == "shard_inventory" {
				return nil, errors.New("injected inventory failure")
			}
			return b, nil
		})
		err = PreflightGoHolders(ctx, f.root)
		holderPreflightRequireError(t, err, "inventory")
		f.wire.setReply(nil)

		f.wire.setReply(func(op string, b []byte) ([]byte, error) {
			if op == "auth" {
				return nil, errors.New("injected authentication failure")
			}
			return b, nil
		})
		err = PreflightGoHolders(ctx, f.root)
		holderPreflightRequireError(t, err, "holder record")
		f.wire.setReply(nil)

		mutate("list", func(m map[string]any) {
			m["result"] = "not-an-inventory"
		})
		err = PreflightGoHolders(ctx, f.root)
		if err == nil {
			t.Fatal("malformed inventory reply accepted")
		}
		f.wire.setReply(nil)
	})
}

func TestPreflightGoHoldersUnsafeAndUnreadable(t *testing.T) {
	t.Run("namespace-symlink", func(t *testing.T) {
		state := t.TempDir()
		if err := os.MkdirAll(filepath.Join(state, "holders-go"), 0o700); err != nil {
			t.Fatal(err)
		}
		holderPreflightSymlink(t, t.TempDir(), filepath.Join(state, "holders-go", "pty"))
		err := PreflightGoHolders(context.Background(), state)
		holderPreflightRequireError(t, err, "symbolic link")
	})
	t.Run("holders-go-symlink", func(t *testing.T) {
		state := t.TempDir()
		holderPreflightSymlink(t, t.TempDir(), filepath.Join(state, "holders-go"))
		err := PreflightGoHolders(context.Background(), state)
		holderPreflightRequireError(t, err, "symbolic link")
	})
	t.Run("entry-symlink", func(t *testing.T) {
		state := t.TempDir()
		dir := filepath.Join(state, "holders-go")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "record.json")
		if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		holderPreflightSymlink(t, target, filepath.Join(dir, "link.json"))
		err := PreflightGoHolders(context.Background(), state)
		holderPreflightRequireError(t, err, "symbolic link")
	})
	t.Run("unexpected-file", func(t *testing.T) {
		state := t.TempDir()
		dir := filepath.Join(state, "holders-go")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := PreflightGoHolders(context.Background(), state)
		holderPreflightRequireError(t, err, "unexpected entry")
	})
	t.Run("unexpected-directory", func(t *testing.T) {
		state := t.TempDir()
		dir := filepath.Join(state, "holders-go")
		if err := os.MkdirAll(filepath.Join(dir, "unexpected"), 0o700); err != nil {
			t.Fatal(err)
		}
		err := PreflightGoHolders(context.Background(), state)
		holderPreflightRequireError(t, err, "unexpected directory")
	})
	t.Run("malformed-record", func(t *testing.T) {
		state := t.TempDir()
		dir := filepath.Join(state, "holders-go")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{bad"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := holderPreflightTree(t, state)
		err := PreflightGoHolders(context.Background(), state)
		holderPreflightRequireError(t, err, "holder record")
		if after := holderPreflightTree(t, state); !reflect.DeepEqual(before, after) {
			t.Fatalf("malformed failure changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("kind-outside-namespace", func(t *testing.T) {
		state := t.TempDir()
		dir := filepath.Join(state, "holders-go")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		unsafe := false
		rec := core.Record{
			Schema: 1, ID: strings.Repeat("1", 32), PID: 9999, Port: 1,
			Token: strings.Repeat("a", 64), Kind: "pty", ProtocolVersion: 1,
			BinaryHash: strings.Repeat("2", 64),
			StartedAt:  time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &unsafe,
		}
		raw, _ := json.Marshal(rec)
		if err := os.WriteFile(filepath.Join(dir, rec.Generation()+".json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		err := PreflightGoHolders(context.Background(), state)
		holderPreflightRequireError(t, err, "holder record")
	})
	t.Run("failed-auth", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "f", "e", "core")
		bad := holder.record
		bad.Token = strings.Repeat("b", 64)
		raw, _ := json.Marshal(bad)
		if err := os.WriteFile(holder.recordPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		before := holderPreflightTree(t, state)
		err := PreflightGoHolders(context.Background(), state)
		holderPreflightRequireError(t, err, "holder record")
		if after := holderPreflightTree(t, state); !reflect.DeepEqual(before, after) {
			t.Fatalf("auth failure changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("closed-port", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "a", "b", "core")
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		_, portText, _ := net.SplitHostPort(listener.Addr().String())
		port, _ := strconv.Atoi(portText)
		_ = listener.Close()
		bad := holder.record
		bad.Port = port
		raw, _ := json.Marshal(bad)
		if err := os.WriteFile(holder.recordPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		err = PreflightGoHolders(context.Background(), state)
		holderPreflightRequireError(t, err, "holder record")
	})
}

func TestPreflightGoHoldersAGYOptInIsolatedConfig(t *testing.T) {
	for _, tc := range []struct {
		name     string
		agy      bool
		codex    bool
		wantBusy bool
	}{
		{"both-false", false, false, false},
		{"agy-true-codex-false", true, false, true},
		{"agy-false-codex-true", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := wsconfig.Options{
				ConfigHome:  t.TempDir(),
				CacheHome:   t.TempDir(),
				RepoRoot:    t.TempDir(),
				ProjectRoot: t.TempDir(),
			}
			defaults := map[string]string{
				wsconfig.ItemAgyACPMultiplexer:         "false",
				wsconfig.ItemCodexAppServerMultiplexer: "false",
			}
			resolver := wsconfig.NewResolver(opts, defaults, nil, nil)
			agyValue, codexValue := "false", "false"
			if tc.agy {
				agyValue = "true"
			}
			if tc.codex {
				codexValue = "true"
			}
			if err := resolver.Set(wsconfig.ItemAgyACPMultiplexer, agyValue, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			if err := resolver.Set(wsconfig.ItemCodexAppServerMultiplexer, codexValue, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			fresh := wsconfig.NewResolver(opts, defaults, nil, nil)
			gotAgy, _, err := fresh.GetBool("", wsconfig.ItemAgyACPMultiplexer)
			if err != nil || gotAgy != tc.agy {
				t.Fatalf("isolated agy flag = %v, %v; want %v", gotAgy, err, tc.agy)
			}
			gotCodex, _, err := fresh.GetBool("", wsconfig.ItemCodexAppServerMultiplexer)
			if err != nil || gotCodex != tc.codex {
				t.Fatalf("isolated codex flag = %v, %v; want %v", gotCodex, err, tc.codex)
			}

			f := newCoreShardFixture(t)
			startRecordedHolder(t, f.root, "7", "8", "pty")
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			if !tc.agy {
				before := holderPreflightTree(t, f.root)
				if err := PreflightGoHolders(ctx, f.root); err != nil {
					t.Fatalf("AGY opt-out preflight: %v", err)
				}
				if after := holderPreflightTree(t, f.root); !reflect.DeepEqual(before, after) {
					t.Fatalf("AGY opt-out preflight changed tree:\nbefore %v\nafter  %v", before, after)
				}
			} else {
				raw := holderPreflightTenantLaunch(t, f, wsholder.ShardKey{Harness: "agy"}, "aaaabbbbccccdddd0000000000000002")
				p := holderPreflightTenantSpawn(t, f, raw)
				holderPreflightWaitStatus(t, f.c, raw, "running", false)
				err := PreflightGoHolders(ctx, f.root)
				holderPreflightRequireError(t, err, "is still running")
				p.finish()
				holderPreflightWaitStatus(t, f.c, raw, "exited", false)
				if err := f.c.Ack(ctx, raw); err != nil {
					t.Fatal(err)
				}
				holderPreflightWaitStatus(t, f.c, raw, "exited", true)
				before := holderPreflightTree(t, f.root)
				if err := PreflightGoHolders(ctx, f.root); err != nil {
					t.Fatalf("AGY opt-in quiescent preflight: %v", err)
				}
				if after := holderPreflightTree(t, f.root); !reflect.DeepEqual(before, after) {
					t.Fatalf("AGY opt-in preflight changed tree:\nbefore %v\nafter  %v", before, after)
				}
			}
			// The isolated flags remain exactly as configured.
			after := wsconfig.NewResolver(opts, defaults, nil, nil)
			afterAgy, _, err := after.GetBool("", wsconfig.ItemAgyACPMultiplexer)
			if err != nil || afterAgy != tc.agy {
				t.Fatalf("preflight changed isolated agy flag: %v %v", afterAgy, err)
			}
			afterCodex, _, err := after.GetBool("", wsconfig.ItemCodexAppServerMultiplexer)
			if err != nil || afterCodex != tc.codex {
				t.Fatalf("preflight changed isolated codex flag: %v %v", afterCodex, err)
			}
		})
	}
}

func lstatCountDelta(before, after map[string]int64) int64 {
	var delta int64
	for site, value := range after {
		if strings.HasSuffix(site, ":lstat") {
			delta += value - before[site]
		}
	}
	return delta
}

// Stale inert coordination locks must not cost an lstat per namespace
// scan: the census reads their names and directory-entry types only.
// The only lstats allowed are the three optional-directory probes.
func TestPreflightHolderNamespaceSkipsInertLockStats(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, "holders-go")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const locks = 60
	for i := 0; i < locks; i++ {
		for _, suffix := range []string{".owner.lock", ".start.lock"} {
			name := filepath.Join(dir, fmt.Sprintf("core-v1-%03d%s", i, suffix))
			if err := os.WriteFile(name, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	before := wsstate.FileIOCounters()
	if err := PreflightGoHolderNamespace(ctx, state, "core"); err != nil {
		t.Fatalf("preflight over inert locks: %v", err)
	}
	if delta := lstatCountDelta(before, wsstate.FileIOCounters()); delta > 3 {
		t.Fatalf("lstat delta = %d for %d inert lock files, want at most the 3 directory probes", delta, 2*locks)
	}
}
