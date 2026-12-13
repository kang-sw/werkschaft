package wslockremote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
)

type directRsyncDriver struct{}

func (directRsyncDriver) Name() string { return SyncDriverRsync }

type rsyncFallbackError struct{ error }

func (e *rsyncFallbackError) Unwrap() error { return e.error }

// Rsync transport exits: 5 (protocol startup), 10 (socket), 11 (file I/O),
// 12 (protocol stream), 30 (data timeout), 35 (connect timeout), 255 (SSH).
// A process start failure cannot have mutated the receiver. Other exits,
// particularly 23/24 partial transfers, fail closed instead of falling back.
func classifyRsync(err error, started bool) error {
	if !started {
		return &rsyncFallbackError{err}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		switch exit.ExitCode() {
		case 5, 10, 11, 12, 30, 35, 255:
			return &rsyncFallbackError{err}
		}
	}
	return err
}

func transferBudget(p SyncPlan) time.Duration {
	if p.StallTimeout > 0 {
		return p.StallTimeout
	}
	return p.Profile.Keepalive()
}

func syncContext(ctx context.Context, p SyncPlan) (context.Context, context.CancelFunc) {
	if !p.Deadline.IsZero() {
		return context.WithDeadline(ctx, p.Deadline)
	}
	return context.WithCancel(ctx)
}

// rsync parses -e itself, even on Windows/MSYS/Cygwin. Its double-quote
// tokenizer uses doubled quotes, not cmd.exe quoting or shell backslashes.
// Forward slashes preserve a Windows executable/identity path in that parser.
func rsyncShell(program string, args []string) string {
	words := append([]string{program}, args...)
	for i, word := range words {
		if len(word) > 2 && word[1] == ':' {
			word = strings.ReplaceAll(word, "\\", "/")
		}
		words[i] = `"` + strings.ReplaceAll(word, `"`, `""`) + `"`
	}
	return strings.Join(words, " ")
}

func sshOptions(p Profile) []string {
	args := p.SSHArgs()
	return args[:len(args)-2] // -- host; rsync and sftp append the destination
}

func (directRsyncDriver) Push(ctx context.Context, p SyncPlan) error {
	if p.RemoteWorkdir == "" || !strings.HasPrefix(p.RemoteWorkdir, "/") {
		return fmt.Errorf("direct rsync requires an absolute Unix worker work_dir")
	}
	if err := validateExcludes(p.Excludes); err != nil {
		return err
	}
	linkRoots, err := p.linkRoots()
	if err != nil {
		return err
	}
	policy, err := symlinkPolicy([]string{p.SymlinkPolicy})
	if err != nil {
		return err
	}
	root, err := canonicalRoot(p.LocalRoot)
	if err != nil {
		return err
	}
	ctx, cancel := syncContext(ctx, p)
	defer cancel()
	planned := make([]scannedSyncDir, 0, len(p.Dirs))
	// Check every source before starting any mutating process.
	for _, dir := range p.Dirs {
		dir, err := ValidateSyncRoot(dir)
		if err != nil {
			return err
		}
		linkExcludes, err := RemoteLinkExcludesForSync(linkRoots, dir)
		if err != nil {
			return err
		}
		effExcludes := combineExcludes(p.Excludes, linkExcludes)
		source, info, err := syncRootInfo(root, dir)
		if err != nil {
			return err
		}
		if err := validateSyncSource(info, dir, effExcludes); err != nil {
			return err
		}
		if err := requireSyncFile(p, dir, info); err != nil {
			return err
		}
		if _, _, err := scanSyncSource(ctx, source, dir, info, effExcludes, policy); err != nil {
			return err
		}
		if _, err := rsyncExcludes(effExcludes); err != nil {
			return err
		}
		planned = append(planned, scannedSyncDir{dir: dir, info: info, excludes: effExcludes})
	}
	if p.LocalRsync == "" {
		return &rsyncFallbackError{fmt.Errorf("local rsync unavailable; install rsync or select sftp")}
	}
	ssh := p.SSHProgram
	if ssh == "" {
		ssh = "ssh"
	}
	for _, item := range planned {
		dir := item.dir
		filters, err := rsyncExcludes(item.excludes)
		if err != nil {
			return err
		}
		// Ensures receiver parents and rejects stale escaping receiver links.
		// Only metadata crosses this channel; file bytes use the direct SSH.
		protect, err := prepareDirectRsync(ctx, p, dir, policy, item.info)
		if err != nil {
			return err
		}
		args := []string{"-a"}
		if item.info.IsDir() {
			args = append(args, "--delete")
		}
		args = append(args, "--timeout="+fmt.Sprint(max(1, int((transferBudget(p)+time.Second-1)/time.Second))), "-e", rsyncShell(ssh, append(sshOptions(p.Profile), "--")))
		if policy == SymlinkSkip {
			args = append(args, "--no-links")
		} else {
			args = append(args, "--links")
		}
		for _, filter := range append(append(reservedSyncExcludes(), filters...), protect...) {
			args = append(args, "--exclude="+filter)
		}
		// -s protects the remote operand (spaces, quotes, shell metacharacters).
		sourceArg, destDir := "./"+dir+"/", dir
		if item.info.Mode().IsRegular() {
			sourceArg, destDir = "./"+dir, path.Dir(dir)
		}
		args = append(args, "-s", "--", sourceArg, p.Profile.Host+":"+path.Join(p.RemoteWorkdir, destDir)+"/")
		cmd := wsexec.HideWindow(exec.CommandContext(ctx, p.LocalRsync, args...))
		cmd.Env = p.Env
		cmd.WaitDelay = time.Second
		cmd.Dir = root
		var output diagnosticBuffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Start(); err != nil {
			return classifyRsync(fmt.Errorf("direct rsync start: %w", err), false)
		}
		if err := cmd.Wait(); err != nil {
			return classifyRsync(fmt.Errorf("direct rsync: %w: %s", err, output.String()), true)
		}
	}
	return nil
}

func prepareDirectRsync(ctx context.Context, p SyncPlan, dir, policy string, info os.FileInfo) (protect []string, err error) {
	ch, err := p.Transport.Open(ctx, "rsync_prepare", nil, syncOpenPath(dir, info))
	if err != nil {
		return nil, err
	}
	defer abortOnCancel(ctx, ch)()
	defer func() {
		if err != nil {
			ch.Reset(err.Error())
		}
	}()
	header := syncMessage{Excludes: p.Excludes}
	if info.Mode().IsRegular() {
		header.Entry = &entry{Path: dir, Type: "file"}
	}
	if err = writeMessage(ch, header); err != nil {
		return nil, err
	}
	_ = ch.CloseWrite()
	protectBytes := 0
	for {
		m, e := readMessage(ch)
		if e != nil {
			return nil, e
		}
		if m.Done {
			break
		}
		if info.Mode().IsRegular() || m.Entry == nil || m.Entry.Type != "link" {
			return nil, fmt.Errorf("invalid rsync preparation entry")
		}
		if _, e := ValidateRelPath(m.Entry.Path); e != nil {
			return nil, e
		}
		if policy == SymlinkSkip {
			// Escape rsync filter metacharacters permitted in actual filenames.
			protect = append(protect, "/"+strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]").Replace(m.Entry.Path))
			protectBytes += len(protect[len(protect)-1]) + len("--exclude=") + 1
		}
		if len(protect) > 1024 || protectBytes > 24<<10 {
			return nil, fmt.Errorf("too many receiver links for direct rsync; select sftp")
		}
	}
	_, err = io.Copy(io.Discard, ch)
	return protect, err
}

func serveRsyncPrepare(ctx context.Context, ch *Channel, root, dir string, excludes []string, policy string) error {
	m, err := readMessage(ch)
	if err != nil {
		return err
	}
	if err := validateExcludes(m.Excludes); err != nil {
		return err
	}
	excludes = combineExcludes(excludes, m.Excludes)
	if m.Entry != nil {
		base, err := syncFileBase(m.Entry, dir)
		if err != nil {
			return err
		}
		if base == "" {
			return fmt.Errorf("invalid rsync file preparation header")
		}
		if excluded(base, false, excludes) {
			return fmt.Errorf("sync file %q is excluded", base)
		}
		_, info, err := safeInfo(root, base)
		if os.IsNotExist(err) {
			return writeMessage(ch, syncMessage{Done: true})
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			if _, err := replaceTarget(root, base, false, excludes, policy); err != nil {
				return err
			}
		}
		return writeMessage(ch, syncMessage{Done: true})
	}
	scanPolicy := policy
	if policy == SymlinkSkip {
		scanPolicy = SymlinkPreserve // report links as protected receiver operands
	}
	entries, err := scanTree(ctx, root, excludes, policy != SymlinkSkip, scanPolicy)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Type == "link" {
			if err := writeMessage(ch, syncMessage{Entry: &e}); err != nil {
				return err
			}
		}
	}
	return writeMessage(ch, syncMessage{Done: true})
}
