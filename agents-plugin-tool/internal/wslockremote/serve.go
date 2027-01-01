package wslockremote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
)

type Workspace struct {
	Root            string
	Excludes        []string
	SymlinkPolicy   string
	RemoteLinkRoots []string
}

// ServeOpen handles legacy mux transfers and out-of-band sync metadata. The caller must
// dispatch it off the control router, after acquiring workspace ownership.
// This handler owns opened, reset, and the successful response half-close.
// Cancellation resets this channel. A sync guard can also break a frozen
// transport if the reset itself cannot drain.
func (w Workspace) ServeOpen(ctx context.Context, ch *Channel, req Control) error {
	return w.serveOpen(ctx, ch, req, nil)
}

// ServeOpenWithResult handles the same transfers as ServeOpen. fetched is true
// only after a tar_pull archive and its response half-close succeed without a
// reset or cancellation. A typed missing reply returns false and nil.
func (w Workspace) ServeOpenWithResult(ctx context.Context, ch *Channel, req Control) (fetched bool, err error) {
	err = w.serveOpen(ctx, ch, req, &fetched)
	return
}

func (w Workspace) serveOpen(ctx context.Context, ch *Channel, req Control, fetched *bool) (err error) {
	defer func() {
		if err != nil {
			ch.Reset(err.Error())
		} else {
			err = ch.CloseWrite()
		}
		if fetched != nil && *fetched {
			// CloseWrite does not reject a reset channel, so success needs
			// the channel's reset state as well as the close result.
			ch.mu.Lock()
			*fetched = err == nil && ctx.Err() == nil && ch.reset == nil
			ch.mu.Unlock()
		}
	}()
	if req.Kind == "tar_pull" {
		defer abortOnCancel(ctx, ch)()
	} else {
		defer ch.abortSync(ctx)()
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if req.Type != ControlOpen || req.Channel != ch.id {
		return fmt.Errorf("invalid open envelope")
	}
	if err := validateExcludes(w.Excludes); err != nil {
		return err
	}
	root, err := canonicalRoot(w.Root)
	if err != nil {
		return err
	}
	policy, err := symlinkPolicy([]string{w.SymlinkPolicy})
	if err != nil {
		return err
	}
	validate := ValidateSyncRoot
	if req.Kind == "tar_pull" {
		validate = ValidateRelPath
	}
	rel, err := validate(req.Path)
	if err != nil {
		return err
	}
	var fetchFilters FetchFilters
	var workerExcludes []string
	if req.Kind == "tar_pull" {
		if len(req.Excludes) > 0 || len(req.Includes) > 0 {
			fetchFilters = FetchFilters{Includes: req.Includes, Excludes: req.Excludes}
			if err := fetchFilters.Validate(); err != nil {
				return err
			}
		}
	} else {
		if len(req.Excludes) > 0 || len(req.Includes) > 0 {
			return fmt.Errorf("%s does not support open excludes or includes", req.Kind)
		}
		linkExcludes, err := RemoteLinkExcludesForSync(w.RemoteLinkRoots, rel)
		if err != nil {
			return err
		}
		workerExcludes = combineExcludes(w.Excludes, linkExcludes)
	}
	var server RsyncServerArgs
	switch req.Kind {
	case "rsync":
		server, err = ValidateRsyncServerArgv(req.Argv)
		if err != nil {
			return err
		}
		if server.Sender {
			return fmt.Errorf("rsync pull is disabled; fetch uses validated tar_pull")
		}
		p, err := ValidateSyncRoot(server.Path)
		if err != nil {
			return err
		}
		if p != rel {
			return fmt.Errorf("rsync path disagrees with open path")
		}
		if LookRsync() == "" {
			return fmt.Errorf("remote rsync is unavailable")
		}
	case "tar_push", "tar_pull", "sftp_push", "rsync_prepare":
		if len(req.Argv) != 0 {
			return fmt.Errorf("unexpected argv for %s", req.Kind)
		}
	default:
		return fmt.Errorf("unsupported transfer kind %q", req.Kind)
	}
	guardFrom(ctx).open(req.Kind)
	var target string
	if req.Kind == "tar_pull" {
		target, _, err = safeInfo(root, rel)
		if errors.Is(err, os.ErrNotExist) {
			// A typed opened reply distinguishes absence from a reset/transport fault.
			return ch.conn.SendControl(Control{Type: ControlOpened, Channel: ch.id, Error: "missing"})
		}
		if err != nil {
			return err
		}
	} else {
		if rel == "." {
			target = root
		} else {
			target, err = ensureDir(root, rel)
		}
		if err != nil {
			return err
		}
	}
	if req.Kind == "rsync" {
		if policy != SymlinkPreserve {
			return fmt.Errorf("non-preserve symlink_policy requires tar push")
		}
		// A stale receiver link must not redirect rsync's writes. No parent
		// below Root, or escaping link in the destination tree, is trusted.
		if _, err := scanTree(ctx, target, workerExcludes, true); err != nil {
			return err
		}
	}
	reply := Control{Type: ControlOpened, Channel: ch.id}
	var fetchEntries []entry
	codec, tier := "", TierOff
	if req.Kind == "tar_pull" {
		fetchEntries, err = scanTarPullEntries(ctx, root, rel, fetchFilters)
		if err != nil {
			return err
		}
		if req.Codec == CodecZstd {
			tier = TierForLevel(req.CodecLevel)
			if tier == TierOff {
				tier = TierFastest
			}
			content, pre := classifyContent(fetchEntries, nil)
			codec = chooseCodec(tier, content, pre)
			reply.Codec = codec
			if codec == CodecZstd {
				reply.CodecLevel = tier.Level()
			}
		} else if req.Codec != "" {
			codec = CodecNone
			reply.Codec = CodecNone
		}
		if w := clampBulkWindow(req.BulkWindow); w > 0 {
			ch.raiseSendWindow(w)
			reply.BulkWindow = w
		}
	}
	if err := ch.conn.SendControl(reply); err != nil {
		return err
	}
	switch req.Kind {
	case "rsync":
		defer ch.trackSync(ctx)()
		return serveRsync(ctx, ch, root, rel, server, workerExcludes)
	case "tar_push":
		return serveTarPush(ctx, ch, target, workerExcludes, rel, policy)
	case "sftp_push":
		return serveSftpPush(ctx, ch, root, target, rel, workerExcludes, policy)
	case "rsync_prepare":
		return serveRsyncPrepare(ctx, ch, target, rel, workerExcludes, policy)
	case "tar_pull":
		err = serveTarPull(ctx, ch, root, fetchEntries, codec, tier, req.WantStats)
		if fetched != nil {
			*fetched = err == nil
		}
		return err
	}
	return nil
}

func serveRsync(ctx context.Context, ch *Channel, root, rel string, args RsyncServerArgs, excludes []string) error {
	filters, err := rsyncExcludes(excludes)
	if err != nil {
		return err
	}
	argv := append([]string{"--server"}, args.Options...)
	for _, p := range append(reservedSyncExcludes(), filters...) {
		argv = append(argv, "--exclude="+p)
	}
	// Rewrite even a validated path; the client never chooses an absolute
	// server destination. ./ also disambiguates leading '-' path segments.
	argv = append(argv, ".", "./"+rel+"/")
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, LookRsync(), argv...))
	cmd.Dir = root
	cmd.WaitDelay = time.Second
	var stderr diagnosticBuffer
	cmd.Stdout = ch
	cmd.Stderr = &stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		return err
	}
	copied := make(chan error, 1)
	go func() { _, err := io.Copy(input, ch); _ = input.Close(); copied <- err }()
	err = cmd.Wait()
	if err != nil {
		ch.Reset(fmt.Sprintf("rsync server: %v: %s", err, stderr.String()))
	}
	if err == nil {
		_ = ch.CloseWrite()
	}
	copyErr := <-copied
	if err != nil {
		return fmt.Errorf("rsync server: %w: %s", err, stderr.String())
	}
	return copyErr
}

// stderr is diagnostic only; a noisy child must not grow controller memory.
type diagnosticBuffer struct{ b []byte }

const maxDiagnosticBytes = 64 << 10

func (b *diagnosticBuffer) Write(p []byte) (int, error) {
	n := len(p)
	space := maxDiagnosticBytes - len(b.b)
	if space > 0 {
		b.b = append(b.b, p[:min(space, len(p))]...)
	}
	return n, nil
}
func (b *diagnosticBuffer) appendLine(s string) {
	if s == "" {
		return
	}
	if len(b.b) > 0 {
		_, _ = b.Write([]byte{'\n'})
	}
	_, _ = b.Write([]byte(s))
}
func (b *diagnosticBuffer) String() string { return strings.TrimSpace(string(b.b)) }
