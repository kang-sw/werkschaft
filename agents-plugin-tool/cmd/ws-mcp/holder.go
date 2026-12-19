package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kang-sw/devenv/internal/acpshard"
	"github.com/kang-sw/devenv/internal/codexshard"
	"github.com/kang-sw/devenv/internal/pishard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wsholdergo"
)

type shardAdapterFactory func(wsholdergo.Starter, string, io.Writer) wsholdergo.ShardStarter

var shardAdapterFactories = map[string]shardAdapterFactory{
	"agy":                         acpshard.New,
	wsholdergo.ShardAdapterFramed: pishard.New,
	"codex": func(native wsholdergo.Starter, neutralDir string, diagnostics io.Writer) wsholdergo.ShardStarter {
		return codexshard.New(native, neutralDir, diagnostics, version)
	},
}

// coreShardAdapterFactory only constructs tenant-local adapters. Directory setup
// is lazy and shared by this registry, outside ordinary Core startup and Spawn.
func coreShardAdapterFactory() wsholdergo.ShardAdapterFactory {
	var once sync.Once
	var dirErr error
	return func(adapter, neutralDir string, diagnostics io.Writer) (wsholdergo.ShardStarter, error) {
		factory := shardAdapterFactories[adapter]
		if factory == nil {
			return nil, fmt.Errorf("unknown shard adapter %q", adapter)
		}
		once.Do(func() { dirErr = os.MkdirAll(neutralDir, 0o700) })
		if dirErr != nil {
			return nil, dirErr
		}
		return factory(wsholdergo.NativeStarter(), neutralDir, diagnostics), nil
	}
}

type holderArguments struct {
	kind, cacheDir, instanceID string
	shardAdapter               string
	idle, unconsumed           time.Duration
}

func validLowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	b, err := hex.DecodeString(s)
	return err == nil && hex.EncodeToString(b) == s
}

func parseHolder(args []string, stderr io.Writer) (holderArguments, int, error) {
	usage := func() {
		adapters := strings.Join(slices.Sorted(maps.Keys(shardAdapterFactories)), "|")
		fmt.Fprintf(stderr, "Usage: ws-mcp holder serve --kind=core|pty|shard --cache-dir=<absolute-path> [--instance-id=<32-hex>] [--shard-adapter=%s] [--idle-grace=10m] [--unconsumed-grace=24h]\nCore, PTY, and shard are independent multiplexed holders.\n", adapters)
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		usage()
		return holderArguments{}, 0, flag.ErrHelp
	}
	if len(args) == 0 || args[0] != "serve" {
		usage()
		return holderArguments{}, 2, errors.New("expected holder serve")
	}
	fs := flag.NewFlagSet("holder serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = usage
	kind := fs.String("kind", "", "required holder kind: core, pty, or shard")
	cache := fs.String("cache-dir", "", "required absolute cache root")
	adapter := fs.String("shard-adapter", "agy", "shard adapter")
	instanceID := fs.String("instance-id", "", "required 32-lowercase-hex holder ID for shard only")
	idle := fs.Duration("idle-grace", wsholdergo.DefaultIdleGrace, "positive empty-holder idle grace")
	unconsumed := fs.Duration("unconsumed-grace", wsholdergo.DefaultUnconsumedGrace, "positive unconsumed-result retention, at least idle grace")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return holderArguments{}, 0, err
		}
		return holderArguments{}, 2, err
	}
	if fs.NArg() != 0 {
		return holderArguments{}, 2, errors.New("unexpected holder positional arguments")
	}
	if *kind != "core" && *kind != "pty" && *kind != "shard" {
		return holderArguments{}, 2, errors.New("--kind is required and must be core, pty, or shard")
	}
	explicit := false
	instanceSet := false
	adapterSet := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "unconsumed-grace":
			explicit = true
		case "shard-adapter":
			adapterSet = true
		case "instance-id":
			instanceSet = true
		}
	})
	if adapterSet && *kind != "shard" {
		return holderArguments{}, 2, errors.New("--shard-adapter is only supported for shard")
	}
	if *kind == "shard" && shardAdapterFactories[*adapter] == nil {
		return holderArguments{}, 2, fmt.Errorf("unknown --shard-adapter %q", *adapter)
	}
	if *kind == "shard" {
		if !validLowerHex(*instanceID, 32) {
			return holderArguments{}, 2, errors.New("--instance-id is required for shard and must be 32 lowercase hex")
		}
	} else if instanceSet || *instanceID != "" {
		return holderArguments{}, 2, errors.New("--instance-id is only supported for shard")
	}
	if *cache == "" || !filepath.IsAbs(*cache) {
		return holderArguments{}, 2, errors.New("--cache-dir is required and must be a nonempty absolute path")
	}
	if *idle <= 0 || *unconsumed <= 0 {
		return holderArguments{}, 2, errors.New("holder grace durations must be positive")
	}
	if explicit && *unconsumed < *idle {
		return holderArguments{}, 2, errors.New("--unconsumed-grace must be at least --idle-grace")
	}
	if !explicit {
		*unconsumed = max(*unconsumed, *idle)
	}
	return holderArguments{shardAdapter: *adapter, kind: *kind, cacheDir: *cache, instanceID: *instanceID, idle: *idle, unconsumed: *unconsumed}, 0, nil
}
func holderMain(args []string, stderr io.Writer) int {
	bootstrap := wsholdergo.BootstrapFromEnvironment()
	if err := wsholdergo.VerifyBootstrapIdentity(bootstrap); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	o, code, err := parseHolder(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return code
	}
	if err != nil {
		fmt.Fprintf(stderr, "ws-mcp holder: %v\n", err)
		return code
	}
	wsholdergo.ScrubServiceEnvironment()
	restartSafe, err := wsholdergo.PrepareServiceProcess()
	if err != nil {
		fmt.Fprintf(stderr, "ws-mcp holder: startup ownership: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var starter wsholdergo.Starter
	var executable wsholdergo.ExecutableIdentity
	var shardAdapters wsholdergo.ShardAdapterFactory
	switch o.kind {
	case "core":
		locks := verifiedHolderLockStarter()
		starter, executable = locks, locks.identity
		shardAdapters = coreShardAdapterFactory()
	case "shard":
		starter = shardAdapterFactories[o.shardAdapter](wsholdergo.NativeStarter(), filepath.Join(o.cacheDir, "holders-go", "shards"), stderr)
	}
	err = wsholdergo.ServeHolder(ctx, wsholdergo.ServeOptions{ShardAdapters: shardAdapters, ShardDiagnostics: stderr, Executable: executable, InstanceID: o.instanceID, Starter: starter, Kind: o.kind, CacheDir: o.cacheDir, IdleGrace: o.idle, UnconsumedGrace: o.unconsumed, Bootstrap: bootstrap, RestartSafe: &restartSafe})
	if err != nil {
		fmt.Fprintf(stderr, "ws-mcp holder: %v\n", err)
		return 1
	}
	return 0
}

// Seed the in-holder controller matcher before any canonical-path replacement.
// The legacy constructor hashes the pathname; a bound launch already has the
// image's verified hash and file identity and must never re-prove those later.
func verifiedHolderLockStarter() *holderLockStarter {
	path, sum := wsexecidentity.Current()
	if sum == "" {
		return newHolderLockStarter()
	}
	s := &holderLockStarter{native: wsholdergo.NativeStarter(), identity: wsholdergo.ExecutableIdentity{Path: path, Hash: sum}, own: wsexecidentity.Info()}
	bytes, _ := hex.DecodeString(sum)
	copy(s.hash[:], bytes)
	s.dir, _ = os.Getwd()
	return s
}
