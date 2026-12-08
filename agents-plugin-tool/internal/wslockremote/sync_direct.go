package wslockremote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"strings"
	"time"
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
	if p.LocalRsync == "" {
		return &rsyncFallbackError{fmt.Errorf("local rsync unavailable; install rsync or select sftp")}
	}
	if p.RemoteWorkdir == "" || !strings.HasPrefix(p.RemoteWorkdir, "/") {
		return fmt.Errorf("direct rsync requires an absolute Unix worker work_dir")
	}
	if err := validateExcludes(p.Excludes); err != nil {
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
	// Check every source before starting any mutating process.
	for _, dir := range p.Dirs {
		if _, err := ValidateSyncRoot(dir); err != nil {
			return err
		}
		source, info, err := syncRootInfo(root, dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("sync path %q must be a directory", dir)
		}
		if _, err := scanTree(ctx, source, p.Excludes, true, policy); err != nil {
			return err
		}
	}
	filters, err := rsyncExcludes(p.Excludes)
	if err != nil {
		return err
	}
	ssh := p.SSHProgram
	if ssh == "" {
		ssh = "ssh"
	}
	for _, dir := range p.Dirs {
		// Ensures receiver parents and rejects stale escaping receiver links.
		// Only metadata crosses this channel; file bytes use the direct SSH.
		protect, err := prepareDirectRsync(ctx, p, dir, policy)
		if err != nil {
			return err
		}
		args := []string{"-a", "--delete", "--timeout=" + fmt.Sprint(max(1, int((transferBudget(p)+time.Second-1)/time.Second))), "-e", rsyncShell(ssh, append(sshOptions(p.Profile), "--"))}
		if policy == SymlinkSkip {
			args = append(args, "--no-links")
		} else {
			args = append(args, "--links")
		}
		for _, filter := range append(append(reservedSyncExcludes(), filters...), protect...) {
			args = append(args, "--exclude="+filter)
		}
		// -s protects the remote operand (spaces, quotes, shell metacharacters).
		args = append(args, "-s", "--", "./"+dir+"/", p.Profile.Host+":"+path.Join(p.RemoteWorkdir, dir)+"/")
		cmd := exec.CommandContext(ctx, p.LocalRsync, args...)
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

func prepareDirectRsync(ctx context.Context, p SyncPlan, dir, policy string) (protect []string, err error) {
	ch, err := p.Transport.Open(ctx, "rsync_prepare", nil, dir)
	if err != nil {
		return nil, err
	}
	defer abortOnCancel(ctx, ch)()
	defer func() {
		if err != nil {
			ch.Reset(err.Error())
		}
	}()
	if err = writeMessage(ch, syncMessage{Excludes: p.Excludes}); err != nil {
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
		if m.Entry == nil || m.Entry.Type != "link" {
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

func serveRsyncPrepare(ctx context.Context, ch *Channel, root string, excludes []string, policy string) error {
	m, err := readMessage(ch)
	if err != nil {
		return err
	}
	if err := validateExcludes(m.Excludes); err != nil {
		return err
	}
	excludes = append(append([]string{}, excludes...), m.Excludes...)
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
