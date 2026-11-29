package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsruntimeupdate"
)

// runtimeFetchMain is the process entry for "ws-mcp runtime fetch". It runs
// in this process (no daemon) so a desktop shell can stage a runtime update
// before any daemon is running; an interrupt cancels and cleans up.
func runtimeFetchMain(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return runtimeFetchCommand(ctx, args, os.Stdout, os.Stderr, os.Getenv)
}

func runtimeFetchCommand(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs := flag.NewFlagSet("runtime fetch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	channel := fs.String("channel", "stable", "update channel: stable or canary")
	into := fs.String("into", "", "directory that holds staged runtimes (required)")
	manifestURL := fs.String("manifest-url", "", "runtime manifest URL (default: the channel's release feed)")
	pubkey := fs.String("pubkey", "", "base64 minisign public key (default: the built-in key; $"+wsruntimeupdate.PubkeyEnv+" only when none is built in)")
	shellAPI := fs.Int("shell-api", 1, "shell API version the caller provides")
	current := fs.String("current-version", "", "installed runtime version; a feed version not newer by SemVer precedence reports up-to-date")
	protocol := fs.String("mcp-protocol", mcp.ProtocolVersion, "MCP protocol the runtime must speak")
	platform := fs.String("platform", wsruntimeupdate.DefaultPlatform(), "platform key <os>-<arch>")
	asJSON := fs.Bool("json", false, "print exactly one JSON result line")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: ws-mcp runtime fetch --into <dir> [--channel stable|canary] [--manifest-url <url>] [--pubkey <b64>]")
		fmt.Fprintln(stderr, "       [--shell-api <n>] [--current-version <semver>] [--mcp-protocol <s>] [--platform <os-arch>] [--json]")
		fmt.Fprintln(stderr, "Downloads the signed runtime manifest, verifies it, and stages a newer compatible")
		fmt.Fprintln(stderr, "runtime package as <into>/<version>-<sha16>. Exit 0 unless the status is error.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "ws-mcp runtime fetch: unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return 2
	}
	key, notice := wsruntimeupdate.ResolvePubkey(*pubkey, getenv)
	if notice != "" {
		fmt.Fprintf(stderr, "ws-mcp runtime fetch: %s\n", notice)
	}
	res := wsruntimeupdate.Fetch(ctx, wsruntimeupdate.Options{
		Channel:        *channel,
		Into:           *into,
		ManifestURL:    *manifestURL,
		Pubkey:         key,
		ShellAPI:       *shellAPI,
		CurrentVersion: *current,
		MCPProtocol:    *protocol,
		Platform:       *platform,
	})
	return writeRuntimeFetchResult(res, *asJSON, stdout, stderr)
}

func writeRuntimeFetchResult(res wsruntimeupdate.Result, asJSON bool, stdout, stderr io.Writer) int {
	if res.Reason != "" {
		fmt.Fprintf(stderr, "ws-mcp runtime fetch: %s: %s\n", res.Status, res.Reason)
	}
	code := 0
	if res.Status == wsruntimeupdate.StatusError {
		code = 1
		if !asJSON {
			fmt.Fprintf(stderr, "ws-mcp runtime fetch: %s\n", res.Error)
		}
	}
	if asJSON {
		line, err := json.Marshal(res)
		if err != nil {
			fmt.Fprintf(stderr, "ws-mcp runtime fetch: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(line))
		return code
	}
	switch res.Status {
	case wsruntimeupdate.StatusInstalled, wsruntimeupdate.StatusPresent, wsruntimeupdate.StatusQuarantined:
		fmt.Fprintf(stdout, "%s %s %s\n", res.Status, res.Version, res.Dir)
	case wsruntimeupdate.StatusUpToDate, wsruntimeupdate.StatusIncompatible:
		fmt.Fprintf(stdout, "%s %s\n", res.Status, res.Version)
	}
	return code
}
