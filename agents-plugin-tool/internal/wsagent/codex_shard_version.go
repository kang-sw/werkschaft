package wsagent

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const codexShardMinimum = "0.177.1"

// The resolver can unwrap a Windows npm shim to either an executable
// or an interpreter plus script. Include the original shim in the stamp
// but run only the resolved argv, exactly as the holder will.
func codexShardIdentity(argv []string, selected string) (string, bool) {
	return cliBinaryIdentity(argv, selected)
}

func codexVersionCacheFor(spec StartSpec) *shardVersionCache {
	if spec.Holder != nil && spec.Holder.shardVersions != nil {
		return spec.Holder.shardVersions
	}
	if spec.shardVersions != nil {
		return spec.shardVersions
	}
	return &directCodexVersions
}

func codexVersionLogFor(spec StartSpec) io.Writer {
	if spec.Holder != nil && spec.Holder.shardLog != nil {
		return spec.Holder.shardLog
	}
	return spec.shardLog
}

func logCodexStaticHeaderFallback(log io.Writer, argv []string, reason string) {
	if log == nil {
		return
	}
	// Probe output is untrusted and may contain secrets.
	fmt.Fprintf(log, "codex static http_headers/multiplexer: %q needs codex-cli >= %s (%s), falling back to dedicated env bearer\n", argv, codexShardMinimum, reason)
}

func (c *shardVersionCache) supportsCodexShard(ctx context.Context, argv, env []string, dir, identity string, valid bool, log io.Writer) (bool, error) {
	return c.supportsCodexStaticHeaders(ctx, argv, env, dir, identity, valid, log)
}

func (c *shardVersionCache) supportsCodexStaticHeaders(ctx context.Context, argv, env []string, dir, identity string, valid bool, log io.Writer) (bool, error) {
	return c.supportsVersion(ctx, "codex:"+identity, argv, env, dir, valid, codexShardVersionOK, func(reason string) {
		logCodexStaticHeaderFallback(log, argv, reason)
	})
}

func codexShardVersionOK(out string) bool {
	fields := strings.Fields(out)
	if len(fields) == 2 && (fields[0] == "codex-cli" || fields[0] == "codex") {
		fields = fields[1:]
	}
	return len(fields) == 1 && wsdashboard.CompareVersions(fields[0], codexShardMinimum) >= 0
}

func probeCodexShardVersion(ctx context.Context, argv, env []string, dir string) string {
	return probeCLIVersion(ctx, argv, env, dir)
}
