package wslockremote

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
)

// Sftp sends <=16 changed regular files totalling <=8 MiB individually.
// Initial/ephemeral syncs and larger deltas use a single streamed tar on disk
// (type-5 temporary blob). Manifests live only in bounded operation memory;
// each entry/hash is a separate <=MaxFramePayload record on an Opener channel.
const sftpSmallFiles = 16
const sftpSmallBytes = 8 << 20

type sftpFallbackError struct{ error }

func (e *sftpFallbackError) Unwrap() error { return e.error }

type stagedFallbackError struct{ error }

func (e *stagedFallbackError) Unwrap() error { return e.error }

type countingWriter struct {
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

func formatSftpDiagError(detail, sftpProg, sshProg, diag string) error {
	if sshProg == "" {
		sshProg = "ssh"
	}
	if diag != "" {
		return fmt.Errorf("%s (sftp=%q ssh=%q; output: %s)", detail, sftpProg, sshProg, diag)
	}
	return fmt.Errorf("%s (sftp=%q ssh=%q)", detail, sftpProg, sshProg)
}

type sftpClientResolver struct {
	goos     string
	lookPath func(name string, env []string) (string, error)
	isFile   func(path string) bool
	getenv   func(key string) string
}

var defaultSftpClients = sftpClientResolver{
	goos:     runtime.GOOS,
	lookPath: wsexec.LookPath,
	isFile: func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && !info.IsDir()
	},
	getenv: os.Getenv,
}

type scannedSyncDir struct {
	dir       string
	source    string
	info      os.FileInfo
	entries   []entry
	excludes  []string
	scanStart time.Time
}

type sftpSyncDriver struct {
	clients *sftpClientResolver
}

func (sftpSyncDriver) Name() string { return SyncDriverSftp }

func (d sftpSyncDriver) resolver() sftpClientResolver {
	if d.clients != nil {
		return *d.clients
	}
	return defaultSftpClients
}

func (r sftpClientResolver) resolve(env []string, sftpProgram, sshProgram string, dirs ...string) (string, string, error) {
	if len(dirs) > 0 {
		env = syncClientEnv(env, dirs[0])
		sftpProgram = syncClientProgram(sftpProgram, dirs[0])
		sshProgram = syncClientProgram(sshProgram, dirs[0])
	}
	goos := r.goos
	if goos == "" {
		goos = runtime.GOOS
	}
	lookPath := r.lookPath
	if lookPath == nil {
		lookPath = wsexec.LookPath
	}
	isFile := r.isFile
	if isFile == nil {
		isFile = defaultSftpClients.isFile
	}
	getenv := r.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	defaultSftp := isDefaultSftpProgram(goos, sftpProgram)
	defaultSSH := isDefaultSSHProgram(goos, sshProgram)
	if goos == "windows" && defaultSftp && defaultSSH {
		if root := envLookup(env, getenv, "SystemRoot", "WINDIR"); root != "" {
			nativeDir := strings.TrimRight(root, `\/`) + `\System32\OpenSSH`
			nativeSftp := nativeDir + `\sftp.exe`
			nativeSSH := nativeDir + `\ssh.exe`
			if isFile(nativeSftp) && isFile(nativeSSH) {
				return nativeSftp, nativeSSH, nil
			}
		}
	}
	if defaultSftp {
		program, err := lookPath("sftp", env)
		if err != nil {
			return "", "", fmt.Errorf("sftp sync requires the OpenSSH sftp client on PATH: %w", err)
		}
		return program, sshProgram, nil
	}
	if strings.ContainsAny(sftpProgram, `\/`) {
		return sftpProgram, sshProgram, nil
	}
	program, err := lookPath(sftpProgram, env)
	if err != nil {
		return "", "", fmt.Errorf("sftp sync requires custom sftp client %q on PATH: %w", sftpProgram, err)
	}
	return program, sshProgram, nil
}

func envLookup(env []string, getenv func(string) string, keys ...string) string {
	for _, want := range keys {
		var found string
		for _, kv := range env {
			k, v, ok := strings.Cut(kv, "=")
			if ok && strings.EqualFold(k, want) && v != "" {
				found = v
			}
		}
		if found != "" {
			return found
		}
	}
	if env != nil {
		return ""
	}
	for _, want := range keys {
		if v := getenv(want); v != "" {
			return v
		}
	}
	return ""
}

func isDefaultSftpProgram(goos, sftpProgram string) bool {
	if sftpProgram == "" || strings.EqualFold(sftpProgram, "sftp") {
		return true
	}
	return goos == "windows" && strings.EqualFold(sftpProgram, "sftp.exe")
}

func isDefaultSSHProgram(goos, sshProgram string) bool {
	if sshProgram == "" || strings.EqualFold(sshProgram, "ssh") {
		return true
	}
	return goos == "windows" && strings.EqualFold(sshProgram, "ssh.exe")
}

func (d sftpSyncDriver) Push(ctx context.Context, p SyncPlan) error {
	guardFrom(ctx).observable()
	if err := validateExcludes(p.Excludes); err != nil {
		return err
	}
	linkRoots, err := p.linkRoots()
	if err != nil {
		return err
	}
	root, err := canonicalRoot(p.LocalRoot)
	if err != nil {
		return err
	}
	policy, err := symlinkPolicy([]string{p.SymlinkPolicy})
	if err != nil {
		return err
	}
	if len(p.Dirs) == 0 {
		return nil
	}
	ctx, cancel := syncContext(ctx, p)
	defer cancel()
	planned := make([]scannedSyncDir, 0, len(p.Dirs))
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
		now := p.now
		if now == nil {
			now = time.Now
		}
		scanStart := now()
		source, entries, err := scanSyncSource(ctx, source, dir, info, effExcludes, policy)
		if err != nil {
			return err
		}
		planned = append(planned, scannedSyncDir{dir: dir, source: source, info: info, entries: entries, excludes: effExcludes, scanStart: scanStart})
	}
	program, sshProgram, err := d.resolver().resolve(p.Env, p.SftpProgram, p.SSHProgram, p.LocalRoot)
	if err != nil {
		return &sftpFallbackError{err}
	}
	p.SSHProgram = sshProgram
	for i, item := range planned {
		if err := pushSftp(ctx, p, program, item.source, item.dir, item.entries, item.excludes, item.info, policy, item.scanStart); err != nil {
			if i > 0 {
				var fb *sftpFallbackError
				if errors.As(err, &fb) {
					return fmt.Errorf("sftp sync %q: %w", item.dir, fb.error)
				}
			}
			return fmt.Errorf("sftp sync %q: %w", item.dir, err)
		}
	}
	return nil
}

// Sftp accepts SSH's -o/-i options; -p becomes -P, -l user becomes -o User=
// (sftp -l means bandwidth), and -T (no tty) is SSH-only. -S honors the
// controller's chosen SSH executable, including fakes.
func sftpArgs(p SyncPlan) []string {
	args := []string{"-b", "-"}
	options := sshOptions(p.Profile)
	for i := 0; i < len(options); i++ {
		if options[i] == "-T" {
			continue
		}
		if options[i] == "-l" {
			i++
			args = append(args, "-o", "User="+options[i])
			continue
		}
		option := options[i]
		if option == "-p" {
			option = "-P"
		}
		args = append(args, option)
	}
	if p.SSHProgram != "" {
		args = append(args, "-S", p.SSHProgram)
	}
	return append(args, "--", p.Profile.Host)
}

// SFTPUploadFile uploads localPath to remotePath using OpenSSH sftp batch mode,
// normalizing Windows drive-letter remote targets to /X:/... while leaving
// POSIX targets untouched.
func SFTPUploadFile(ctx context.Context, p SyncPlan, localPath, remotePath string) error {
	if localPath == "" {
		return fmt.Errorf("sftp upload local path must not be empty")
	}
	if remotePath == "" {
		return fmt.Errorf("sftp upload remote path must not be empty")
	}
	program, sshProgram, err := (sftpSyncDriver{}).resolver().resolve(p.Env, p.SftpProgram, p.SSHProgram, p.LocalRoot)
	if err != nil {
		return err
	}
	p.SSHProgram = sshProgram
	ctx, cancel := syncContext(ctx, p)
	defer cancel()
	if _, err := sftpPut(ctx, p, program, localPath, remotePath); err != nil {
		return formatSftpDiagError(err.Error(), program, p.SSHProgram, "")
	}
	return nil
}

func sftpPut(ctx context.Context, p SyncPlan, program, source, target string) (string, error) {
	src, err := sftpQuote(source)
	if err != nil {
		return "", err
	}
	dst, err := sftpQuoteRemote(target)
	if err != nil {
		return "", err
	}
	transfer, cancel := context.WithTimeout(ctx, transferBudget(p))
	defer cancel()
	cmd := wsexec.HideWindow(exec.CommandContext(transfer, program, sftpArgs(p)...))
	cmd.Env = p.Env
	cmd.Dir = p.LocalRoot
	// A terminated client can leave SSH holding the diagnostic pipes. Bound
	// that drain too, so cancellation cannot turn into an unbounded Wait.
	cmd.WaitDelay = time.Second
	cmd.Stdin = strings.NewReader("put " + src + " " + dst + "\n")
	var output diagnosticBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	diag := output.String()
	if transfer.Err() != nil {
		if diag != "" {
			return diag, fmt.Errorf("sftp transport transfer timeout/cancel: %w: %s", transfer.Err(), diag)
		}
		return diag, fmt.Errorf("sftp transport transfer timeout/cancel: %w", transfer.Err())
	}
	if err != nil {
		return diag, fmt.Errorf("sftp transport: %w: %s", err, diag)
	}
	return diag, nil
}

func pushSftp(ctx context.Context, p SyncPlan, program, root, dir string, entries []entry, excludes []string, info os.FileInfo, policy string, scanStart time.Time) (err error) {
	ch, err := p.Transport.Open(ctx, "sftp_push", nil, syncOpenPath(dir, info))
	if err != nil {
		return err
	}
	defer ch.abortSync(ctx)()
	aborted := false
	defer func() {
		if err != nil && !aborted {
			ch.Reset(err.Error())
		}
	}()
	abortBeforeApply := func() bool {
		if ctx.Err() != nil {
			return false
		}
		if writeErr := writeMessage(ch, syncMessage{Abort: true}); writeErr != nil {
			return false
		}
		if closeErr := ch.CloseWrite(); closeErr != nil {
			return false
		}
		ack, readErr := readMessage(ch)
		if readErr != nil || !ack.Abort {
			return false
		}
		if _, copyErr := io.Copy(io.Discard, ch); copyErr != nil {
			return false
		}
		aborted = true
		return true
	}
	rootEntry := syncHeader(dir, info)
	requested := HasFeature(p.Hello.Features, FeatureSyncLazyHash)
	if err := writeMessage(ch, syncMessage{Entry: &rootEntry, Excludes: p.Excludes, LazyHash: requested}); err != nil {
		return err
	}
	header, err := readMessage(ch)
	if err != nil {
		return err
	}
	if header.Stage == "" {
		return fmt.Errorf("worker omitted sftp staging directory")
	}
	stopProgress := ch.trackSync(ctx)
	defer stopProgress()
	remote := make(map[string]syncMessage)
	for {
		m, err := readMessage(ch)
		if err != nil {
			return err
		}
		if m.Done {
			break
		}
		if m.Entry == nil {
			return fmt.Errorf("missing remote manifest entry")
		}
		if excludedWireEntry(*m.Entry, excludes) {
			continue
		}
		if err := validateEntry(*m.Entry); err != nil {
			return err
		}
		if _, exists := remote[m.Entry.Path]; exists || len(remote) >= maxManifestEntries {
			return fmt.Errorf("duplicate or oversized remote manifest")
		}
		remote[m.Entry.Path] = m
	}
	// Only regular files get a wire-side bump. Keep entries as scanned so the
	// source re-stat checks still reject changes to the unadjusted local state.
	bumped := make(map[string]bool)
	wireEntries := make([]entry, len(entries))
	var candidates []entry
	for i, e := range entries {
		racy := e.Type == "file" && e.Mtime >= scanStart.Unix()-2
		if racy {
			bumped[e.Path] = true
			e.Mtime++
		}
		wireEntries[i] = e
		if old, ok := remote[e.Path]; ok && e.Type == "file" && old.Entry.Type == "file" &&
			e.Size == old.Entry.Size && (racy || e.Mtime != old.Entry.Mtime) {
			candidates = append(candidates, *old.Entry)
		}
	}
	if requested && header.LazyHash {
		if err := requestSftpHashes(ch, candidates, remote); err != nil {
			return err
		}
	}
	var needed []entry
	metadata := make(map[string]bool)
	hashes := make(map[string]string)
	count, size := 0, int64(0)
	for _, e := range wireEntries {
		if err := writeMessage(ch, syncMessage{Entry: &e}); err != nil {
			return err
		}
		old, exists := remote[e.Path]
		if exists && old.Entry.Type == e.Type {
			switch e.Type {
			case "file":
				if e.Size == old.Entry.Size && !bumped[e.Path] && e.Mtime == old.Entry.Mtime {
					if e.Mode == old.Entry.Mode {
						continue
					}
					metadata[e.Path] = true
				} else if e.Size == old.Entry.Size {
					hash, err := fileHash(ctx, root, e.Path)
					if err != nil {
						return err
					}
					if hash == old.SHA256 {
						if e.Mode == old.Entry.Mode && e.Mtime == old.Entry.Mtime {
							continue
						}
						metadata[e.Path] = true
					} else {
						hashes[e.Path] = hash
					}
				}
			case "link":
				if e.Link == old.Entry.Link {
					continue
				}
			}
		}
		needed = append(needed, e)
		if e.Type == "file" && !metadata[e.Path] {
			count++
			size += e.Size
		}
	}
	if err := writeMessage(ch, syncMessage{Done: true}); err != nil {
		return err
	}
	packed := len(remote) == 0 || p.SyncMode == SyncModeEphemeral || count > sftpSmallFiles || size > sftpSmallBytes
	for _, e := range needed {
		hash := ""
		if metadata[e.Path] {
			hash = "metadata"
		} else if !packed && e.Type == "file" {
			hash = hashes[e.Path]
			if hash == "" {
				var err error
				hash, err = fileHash(ctx, root, e.Path)
				if err != nil {
					return err
				}
			}
		}
		if err := writeMessage(ch, syncMessage{Entry: &e, SHA256: hash}); err != nil {
			return err
		}
	}
	if err := writeMessage(ch, syncMessage{Done: true, Archive: packed}); err != nil {
		return err
	}
	stopProgress()
	finishBatch := guardFrom(ctx).sftpBatch(packed && len(needed) > 0 || count > 0)
	defer finishBatch()
	var sftpDiag diagnosticBuffer
	archiveHash := ""
	var archiveSize int64
	if packed && len(needed) > 0 {
		f, err := os.CreateTemp("", "ws-sync-*.tar")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		h := sha256.New()
		var cw countingWriter
		writeErr := writeTarBumped(ctx, io.MultiWriter(f, h, &cw), root, needed, metadata, bumped, policy)
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
		archiveHash = hex.EncodeToString(h.Sum(nil))
		archiveSize = cw.n
		remoteTarget, err := sftpJoinRemote(header.Stage, "changes.tar")
		if err != nil {
			return err
		}
		diag, err := sftpPut(ctx, p, program, f.Name(), remoteTarget)
		sftpDiag.appendLine(diag)
		if err != nil {
			detailed := formatSftpDiagError(err.Error(), program, p.SSHProgram, "")
			if abortBeforeApply() {
				return &sftpFallbackError{detailed}
			}
			return detailed
		}
	} else {
		for i, e := range needed {
			if e.Type != "file" || metadata[e.Path] {
				continue
			}
			file, info, err := safeInfo(root, e.Path)
			if err != nil {
				return err
			}
			actual, err := describe(root, e.Path, info)
			if err != nil {
				return err
			}
			if bumped[e.Path] {
				actual.Mtime++
			}
			if actual != e {
				return fmt.Errorf("source changed during sync: %q", e.Path)
			}
			remoteTarget, err := sftpJoinRemote(header.Stage, strconv.Itoa(i))
			if err != nil {
				return err
			}
			diag, err := sftpPut(ctx, p, program, file, remoteTarget)
			sftpDiag.appendLine(diag)
			if err != nil {
				detailed := formatSftpDiagError(err.Error(), program, p.SSHProgram, "")
				if abortBeforeApply() {
					return &sftpFallbackError{detailed}
				}
				return detailed
			}
		}
	}
	finishBatch()
	// This is the apply signal: no content is sent over the worker mux.
	if err := writeMessage(ch, syncMessage{Done: true, SHA256: archiveHash, Size: archiveSize}); err != nil {
		return err
	}
	if err := ch.CloseWrite(); err != nil {
		return err
	}
	ack, err := readMessage(ch)
	if err != nil {
		if diag := sftpDiag.String(); diag != "" || program != "" {
			return formatSftpDiagError(err.Error(), program, p.SSHProgram, diag)
		}
		return err
	}
	if !ack.Done {
		detail := ack.Error
		if detail == "" {
			detail = "missing sftp apply acknowledgement"
		}
		err := formatSftpDiagError(detail, program, p.SSHProgram, sftpDiag.String())
		if ack.Fallback {
			_, _ = io.Copy(io.Discard, ch)
			aborted = true
			return &sftpFallbackError{err}
		}
		return err
	}
	_, err = io.Copy(io.Discard, ch)
	return err
}

func readSftpEntries(ch io.Reader, root string, excludes []string, policy string, fileBase ...string) ([]syncMessage, syncMessage, error) {
	var out []syncMessage
	seen := make(map[string]bool)
	for {
		m, err := readMessage(ch)
		if err != nil {
			return nil, m, err
		}
		if m.Done {
			return out, m, nil
		}
		if m.Entry == nil {
			return nil, m, fmt.Errorf("missing sftp manifest entry")
		}
		e := *m.Entry
		if len(fileBase) > 0 {
			if err := validateSyncFileEntry(fileBase[0], e); err != nil {
				return nil, m, err
			}
		}
		if _, err := ValidateRelPath(e.Path); err != nil {
			return nil, m, err
		}
		if excludedArchiveEntry(root, e, excludes) {
			continue
		}
		if err := validateEntry(e); err != nil {
			return nil, m, err
		}
		if seen[e.Path] || len(out) >= maxManifestEntries {
			return nil, m, fmt.Errorf("duplicate or oversized manifest at %q", e.Path)
		}
		if e.Type == "link" && policy != SymlinkPreserve {
			return nil, m, fmt.Errorf("sftp manifest violates symlink_policy %s", policy)
		}
		seen[e.Path] = true
		out = append(out, m)
	}
}

func serveSftpPush(ctx context.Context, ch *Channel, workspace, root, dir string, excludes []string, policy string) error {
	header, err := readMessage(ch)
	if err != nil {
		return err
	}
	base, err := syncFileBase(header.Entry, dir)
	if err != nil {
		return err
	}
	rootEntry := *header.Entry
	if err := validateExcludes(header.Excludes); err != nil {
		return err
	}
	excludes = combineExcludes(excludes, header.Excludes)
	remote, err := scanSyncTarget(ctx, root, base, excludes, policy)
	if err != nil {
		return err
	}
	staging, err := ensureDir(workspace, ".ws-staging")
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(staging, "sync-")
	if err != nil {
		return err
	}
	defer func() {
		if stage != "" {
			_ = os.RemoveAll(stage)
		}
	}() // worker-owned nonce; never follows an uploaded link
	remoteStage, err := NormalizeSFTPRemotePath(stage)
	if err != nil {
		return err
	}
	if err := writeMessage(ch, syncMessage{Stage: remoteStage, LazyHash: header.LazyHash}); err != nil {
		return err
	}
	stopProgress := ch.trackSync(ctx)
	defer stopProgress()
	for _, e := range remote {
		hash := ""
		if e.Type == "file" && !header.LazyHash {
			hash, err = fileHash(ctx, root, e.Path)
			if err != nil {
				return err
			}
		}
		if err := writeMessage(ch, syncMessage{Entry: &e, SHA256: hash}); err != nil {
			return err
		}
	}
	if err := writeMessage(ch, syncMessage{Done: true}); err != nil {
		return err
	}
	if header.LazyHash {
		if err := serveSftpHashes(ctx, ch, root, remote); err != nil {
			return err
		}
	}
	desired, _, err := readSftpEntries(ch, root, excludes, policy, base)
	if err != nil {
		return err
	}
	if base != "" && len(desired) != 1 {
		return fmt.Errorf("single-file manifest must contain exactly %q", base)
	}
	needed, end, err := readSftpEntries(ch, root, excludes, policy, base)
	if err != nil {
		return err
	}
	local := make(map[string]entry, len(desired))
	for _, m := range desired {
		local[m.Entry.Path] = *m.Entry
	}
	stopProgress()
	upload := end.Archive && len(needed) > 0
	expected := make(map[string]entry, len(needed))
	for _, m := range needed {
		e := *m.Entry
		if want, ok := local[e.Path]; !ok || want != e {
			return fmt.Errorf("delta disagrees with manifest at %q", e.Path)
		}
		expected[e.Path] = e
		if e.Type == "file" && m.SHA256 != "metadata" {
			upload = true
		}
	}
	finishBatch := guardFrom(ctx).sftpBatch(upload)
	apply, err := readMessage(ch)
	finishBatch()
	if err != nil {
		return err
	}
	if apply.Abort {
		if err := os.RemoveAll(stage); err != nil {
			return err
		}
		stage = ""
		return writeMessage(ch, syncMessage{Abort: true})
	}
	if !apply.Done {
		return fmt.Errorf("missing sftp apply signal")
	}
	if len(needed) > 0 {
		var verifyErr error
		var archive string
		if end.Archive {
			var info os.FileInfo
			archive, info, verifyErr = safeInfo(stage, "changes.tar")
			if verifyErr != nil {
				if os.IsNotExist(verifyErr) {
					verifyErr = &stagedFallbackError{fmt.Errorf(
						"staged archive missing: local size=%d sha256=%s remote=missing",
						apply.Size, apply.SHA256,
					)}
				}
			} else if !info.Mode().IsRegular() {
				verifyErr = fmt.Errorf("staged archive is not a regular file")
			} else {
				verifyErr = verifyStagedArchive(ctx, root, archive, apply.Size, apply.SHA256, expected, excludes, policy)
			}
		} else {
			verifyErr = verifyStagedFiles(ctx, root, stage, needed, policy)
		}
		if verifyErr != nil {
			var fb *stagedFallbackError
			if errors.As(verifyErr, &fb) {
				if err := os.RemoveAll(stage); err != nil {
					return err
				}
				stage = ""
				return writeMessage(ch, syncMessage{Done: false, Fallback: true, Error: fb.Error()})
			}
			return verifyErr
		}
		if end.Archive {
			f, err := os.Open(archive)
			if err != nil {
				return err
			}
			err = applyTar(ctx, root, f, "", expected, excludes, policy)
			_ = f.Close()
			if err != nil {
				return err
			}
		} else if err := applySftpFiles(ctx, root, stage, needed, expected, excludes, policy); err != nil {
			return err
		}
	}
	if base == "" {
		// Deepest first, skipping descendants replaced by non-directories. Protected
		// children keep their parent directory alive through removeEntry.
		sort.Slice(remote, func(i, j int) bool { return len(remote[i].Path) > len(remote[j].Path) })
		for _, e := range remote {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, ok := local[e.Path]; ok {
				continue
			}
			replaced := false
			for parent := path.Dir(e.Path); parent != "."; parent = path.Dir(parent) {
				if item, ok := local[parent]; ok && item.Type != "dir" {
					replaced = true
					break
				}
			}
			if !replaced {
				if err := removeEntry(root, e.Path, excludes, policy); err != nil {
					return err
				}
			}
		}
		for i := len(desired) - 1; i >= 0; i-- {
			if err := ctx.Err(); err != nil {
				return err
			}
			e := *desired[i].Entry
			if e.Type == "dir" {
				target, err := checkedPath(root, e.Path, false)
				if err != nil {
					return err
				}
				if err := setMetadata(target, e.Mode, e.Mtime); err != nil {
					return err
				}
			}
		}
		if err := setMetadata(root, rootEntry.Mode, rootEntry.Mtime); err != nil {
			return err
		}
	}
	// Cleanup precedes acknowledgement so a successful sync observes no nonce.
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	stage = ""
	return writeMessage(ch, syncMessage{Done: true})
}

// Use the archive validator for individual uploads too, via a streaming pipe.
// Staged numeric names never become destination paths; the manifest owns those.
func applySftpFiles(ctx context.Context, root, stage string, needed []syncMessage, expected map[string]entry, excludes []string, policy string) error {
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := stagedTar(ctx, w, stage, needed)
		_ = w.CloseWithError(err)
		done <- err
	}()
	err := applyTar(ctx, root, r, "", expected, excludes, policy)
	_ = r.CloseWithError(err)
	writeErr := <-done
	if err != nil {
		return err
	}
	return writeErr
}

func stagedTar(ctx context.Context, dst io.Writer, stage string, needed []syncMessage) error {
	tw := tar.NewWriter(dst)
	for i, m := range needed {
		e := *m.Entry
		h := &tar.Header{Name: e.Path, Mode: int64(e.Mode), ModTime: time.Unix(e.Mtime, 0), Size: e.Size, Format: tar.FormatPAX}
		switch e.Type {
		case "dir":
			h.Typeflag = tar.TypeDir
		case "link":
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.Link
		case "file":
			h.Typeflag = tar.TypeReg
			if m.SHA256 == "metadata" {
				h.Size = 0
				h.PAXRecords = map[string]string{metadataKey: "1"}
			}
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if e.Type == "file" && m.SHA256 != "metadata" {
			file, info, err := safeInfo(stage, strconv.Itoa(i))
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || info.Size() != e.Size {
				return fmt.Errorf("invalid staged file %q", e.Path)
			}
			f, err := os.Open(file)
			if err != nil {
				return err
			}
			_, err = io.CopyN(tw, contextReader{ctx, f}, e.Size)
			_ = f.Close()
			if err != nil {
				return err
			}
		}
	}
	return tw.Close()
}

func verifyStagedArchive(ctx context.Context, root, archive string, expectedSize int64, expectedSHA256 string, expected map[string]entry, excludes []string, policy string) error {
	f, err := os.Open(archive)
	if err != nil {
		return &stagedFallbackError{fmt.Errorf("open staged archive: %w", err)}
	}
	defer f.Close()
	h := sha256.New()
	remoteSize, err := io.Copy(h, contextReader{ctx, f})
	if err != nil {
		return &stagedFallbackError{fmt.Errorf("read staged archive: %w", err)}
	}
	remoteHash := hex.EncodeToString(h.Sum(nil))
	if (expectedSize > 0 && remoteSize != expectedSize) || (expectedSHA256 != "" && remoteHash != expectedSHA256) {
		return &stagedFallbackError{fmt.Errorf(
			"staged archive integrity mismatch: local size=%d sha256=%s remote size=%d sha256=%s",
			expectedSize, expectedSHA256, remoteSize, remoteHash,
		)}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := verifyTar(ctx, root, f, "", expected, excludes, policy); err != nil {
		return &stagedFallbackError{fmt.Errorf(
			"staged archive validation failed (local size=%d sha256=%s remote size=%d sha256=%s): %w",
			expectedSize, expectedSHA256, remoteSize, remoteHash, err,
		)}
	}
	return nil
}

func verifyStagedFiles(ctx context.Context, root, stage string, needed []syncMessage, policy string) error {
	plannedDirs := make(map[string]bool)
	for i, m := range needed {
		e := *m.Entry
		switch e.Type {
		case "dir":
			plannedDirs[e.Path] = true
		case "link":
			if policy == SymlinkError {
				return fmt.Errorf("symlink %q forbidden by symlink_policy error", e.Path)
			}
			if policy == SymlinkPreserve {
				if err := checkLink(root, e.Path, e.Link); err != nil {
					return err
				}
			}
		case "file":
			if m.SHA256 == "metadata" {
				_, info, err := safeInfo(root, e.Path)
				if err != nil {
					return err
				}
				if !info.Mode().IsRegular() || info.Size() != e.Size {
					return fmt.Errorf("metadata target changed: %q", e.Path)
				}
				continue
			}
			if targetPath, targetInfo, err := checkArchiveParentsDryRun(root, e.Path, plannedDirs); err != nil {
				return err
			} else if targetInfo != nil && IsReparsePoint(targetPath, targetInfo) {
				if policy == SymlinkSkip {
					return fmt.Errorf("cannot replace protected link %q", e.Path)
				}
				if policy == SymlinkError {
					return fmt.Errorf("symlink %q forbidden by symlink_policy error", e.Path)
				}
			}
			name := strconv.Itoa(i)
			_, info, err := safeInfo(stage, name)
			if err != nil {
				if os.IsNotExist(err) {
					return &stagedFallbackError{fmt.Errorf(
						"staged file %q missing: local size=%d sha256=%s remote=missing",
						e.Path, e.Size, m.SHA256,
					)}
				}
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("invalid staged file %q", e.Path)
			}
			hash, err := fileHash(ctx, stage, name)
			if err != nil {
				return err
			}
			if info.Size() != e.Size || (m.SHA256 != "" && hash != m.SHA256) {
				return &stagedFallbackError{fmt.Errorf(
					"staged file %q integrity mismatch: local size=%d sha256=%s remote size=%d sha256=%s",
					e.Path, e.Size, m.SHA256, info.Size(), hash,
				)}
			}
		}
	}
	return nil
}

// Drain the request batch before sending responses: both peers share bounded
// channel credit, so interleaving replies with unread requests can deadlock.
func serveSftpHashes(ctx context.Context, ch io.ReadWriter, root string, remote []entry) error {
	manifest := make(map[string]entry, len(remote))
	for _, e := range remote {
		manifest[e.Path] = e
	}
	var requests []entry
	seen := make(map[string]bool)
	for {
		m, err := readMessage(ch)
		if err != nil {
			return err
		}
		if m.Done {
			break
		}
		if m.Entry == nil {
			return fmt.Errorf("missing sftp hash request entry")
		}
		e := *m.Entry
		old, ok := manifest[e.Path]
		if !ok || old.Type != "file" || old != e || seen[e.Path] || len(requests) >= maxManifestEntries {
			return fmt.Errorf("invalid sftp hash request at %q", e.Path)
		}
		seen[e.Path] = true
		requests = append(requests, e)
	}
	for _, e := range requests {
		hash, err := fileHash(ctx, root, e.Path)
		if err != nil {
			return err
		}
		if err := writeMessage(ch, syncMessage{Entry: &e, SHA256: hash}); err != nil {
			return err
		}
	}
	return writeMessage(ch, syncMessage{Done: true})
}

func requestSftpHashes(ch io.ReadWriter, candidates []entry, remote map[string]syncMessage) error {
	for _, e := range candidates {
		if err := writeMessage(ch, syncMessage{Entry: &e}); err != nil {
			return err
		}
	}
	if err := writeMessage(ch, syncMessage{Done: true}); err != nil {
		return err
	}
	for _, e := range candidates {
		m, err := readMessage(ch)
		if err != nil {
			return err
		}
		if m.Done || m.Entry == nil || m.Entry.Path != e.Path || m.SHA256 == "" {
			return fmt.Errorf("unexpected sftp hash response for %q", e.Path)
		}
		old := remote[e.Path]
		old.SHA256 = m.SHA256
		remote[e.Path] = old
	}
	end, err := readMessage(ch)
	if err != nil {
		return err
	}
	if !end.Done {
		return fmt.Errorf("missing sftp hash response terminator")
	}
	return nil
}
