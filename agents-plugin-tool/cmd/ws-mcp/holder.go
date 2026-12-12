package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/kang-sw/devenv/internal/wsholdergo"
)

type holderArguments struct {
	kind, cacheDir   string
	idle, unconsumed time.Duration
}

func parseHolder(args []string, stderr io.Writer) (holderArguments, int, error) {
	usage := func() {
		fmt.Fprintln(stderr, "Usage: ws-mcp holder serve --kind=core|pty --cache-dir=<absolute-path> [--idle-grace=10m] [--unconsumed-grace=24h]\nCore and PTY are independent multiplexed holders.")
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
	kind := fs.String("kind", "", "required holder kind: core or pty")
	cache := fs.String("cache-dir", "", "required absolute cache root")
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
	if *kind != "core" && *kind != "pty" {
		return holderArguments{}, 2, errors.New("--kind is required and must be core or pty")
	}
	if *cache == "" || !filepath.IsAbs(*cache) {
		return holderArguments{}, 2, errors.New("--cache-dir is required and must be a nonempty absolute path")
	}
	if *idle <= 0 || *unconsumed <= 0 {
		return holderArguments{}, 2, errors.New("holder grace durations must be positive")
	}
	explicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "unconsumed-grace" {
			explicit = true
		}
	})
	if explicit && *unconsumed < *idle {
		return holderArguments{}, 2, errors.New("--unconsumed-grace must be at least --idle-grace")
	}
	if !explicit {
		*unconsumed = max(*unconsumed, *idle)
	}
	return holderArguments{*kind, *cache, *idle, *unconsumed}, 0, nil
}
func holderMain(args []string, stderr io.Writer) int {
	o, code, err := parseHolder(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return code
	}
	if err != nil {
		fmt.Fprintf(stderr, "ws-mcp holder: %v\n", err)
		return code
	}
	bootstrap := wsholdergo.BootstrapFromEnvironment()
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
	if o.kind == "core" {
		locks := newHolderLockStarter()
		starter, executable = locks, locks.identity
	}
	err = wsholdergo.ServeHolder(ctx, wsholdergo.ServeOptions{Executable: executable, Starter: starter, Kind: o.kind, CacheDir: o.cacheDir, IdleGrace: o.idle, UnconsumedGrace: o.unconsumed, Bootstrap: bootstrap, RestartSafe: &restartSafe})
	if err != nil {
		fmt.Fprintf(stderr, "ws-mcp holder: %v\n", err)
		return 1
	}
	return 0
}
