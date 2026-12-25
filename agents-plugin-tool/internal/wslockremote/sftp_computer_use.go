package wslockremote

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsexec"
)

// SFTPCallDirParent is the login-home-relative parent of every remote
// computer-use per-call directory. OpenSSH ssh and sftp both start in the
// login home on POSIX and Windows hosts, so no remote OS probe is needed.
const SFTPCallDirParent = ".ws-computer-use"

const (
	// sftpCaptureLimit mirrors the local capture image cap.
	sftpCaptureLimit = 10 << 20
	// sftpCaptureCount mirrors the local "last 4 PNGs" selection.
	sftpCaptureCount = 4
	// sftpListingLimit bounds one remote `ls -ln` listing held in memory.
	sftpListingLimit = 256 << 10
	// sftpSweepLimit bounds stale directories removed by one sweep.
	sftpSweepLimit = 32
	// sftpDiagExcerpt bounds the stderr excerpt carried by an error.
	sftpDiagExcerpt = 512
)

// <utc unix seconds, decimal without leading zeros>-<32 lowercase hex digits>.
var sftpCallIDPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,18})-[0-9a-f]{32}$`)

// Remote capture names that may appear in a batch line: no quoting, glob,
// option, separator, whitespace, or control characters can reach sftp.
var sftpCaptureNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

// NewSFTPCallDir returns a fresh remote per-call directory
// `.ws-computer-use/<utc unix seconds>-<32 lowercase hex>` for now.
func NewSFTPCallDir(now time.Time) (string, error) {
	sec := now.UTC().Unix()
	if sec < 0 {
		return "", fmt.Errorf("sftp call dir time must not precede the unix epoch")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", fmt.Errorf("sftp call dir id: %w", err)
	}
	return SFTPCallDirParent + "/" + strconv.FormatInt(sec, 10) + "-" + hex.EncodeToString(id[:]), nil
}

// parseSFTPCallID validates one generated call id and returns its creation
// time in unix seconds.
func parseSFTPCallID(id string) (int64, bool) {
	m := sftpCallIDPattern.FindStringSubmatch(id)
	if m == nil {
		return 0, false
	}
	sec, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, false
	}
	return sec, true
}

// validateSFTPCallDir accepts exactly `.ws-computer-use/<call id>` and
// returns the normalized remote path used in batch lines.
func validateSFTPCallDir(dir string) (string, error) {
	parent, id, ok := strings.Cut(dir, "/")
	if !ok || parent != SFTPCallDirParent {
		return "", fmt.Errorf("sftp call dir must be %s/<unix seconds>-<32 hex>", SFTPCallDirParent)
	}
	if _, ok := parseSFTPCallID(id); !ok {
		return "", fmt.Errorf("sftp call dir must be %s/<unix seconds>-<32 hex>", SFTPCallDirParent)
	}
	return NormalizeSFTPRemotePath(dir)
}

// sftpBatchFunc runs one OpenSSH `sftp -b -` batch. stdout receives the
// batch's standard output (nil discards it).
type sftpBatchFunc func(ctx context.Context, batch string, stdout io.Writer) error

// SFTPCreateCallDir ensures the `.ws-computer-use` parent exists and creates
// dir as a fresh child (an existing child fails). dir must match
// `.ws-computer-use/<utc unix seconds>-<32 lowercase hex>` (see NewSFTPCallDir).
func SFTPCreateCallDir(ctx context.Context, p SyncPlan, dir string) error {
	return sftpCreateCallDir(ctx, dir, sftpBatchRunner(p))
}

func sftpCreateCallDir(ctx context.Context, dir string, run sftpBatchFunc) error {
	dir, err := validateSFTPCallDir(dir)
	if err != nil {
		return err
	}
	parent, err := sftpQuoteRemote(SFTPCallDirParent)
	if err != nil {
		return err
	}
	child, err := sftpQuoteRemote(dir)
	if err != nil {
		return err
	}
	// `-` suppresses batch abort: the parent may already exist, and chmod is
	// best-effort on Windows servers. The child mkdir must succeed.
	batch := "-mkdir " + parent + "\n" +
		"mkdir " + child + "\n" +
		"-chmod 700 " + child + "\n"
	if err := run(ctx, batch, nil); err != nil {
		return fmt.Errorf("sftp create remote call dir %s: %w", dir, err)
	}
	return nil
}

// SFTPDownloadCaptures fetches up to the last 4 (by name) regular `.png`
// captures (case-insensitive extension) of at most 10 MiB each from the remote
// call dir into the existing absolute localDir as remote-<n>.png, preserving
// name order. Remote names only reach the batch after a strict safe-name check
// and never reach local paths. No PNG is not an error. The caller still
// validates content (image/png sniffing) before use.
func SFTPDownloadCaptures(ctx context.Context, p SyncPlan, dir, localDir string) error {
	return sftpDownloadCaptures(ctx, dir, localDir, sftpBatchRunner(p))
}

func sftpDownloadCaptures(ctx context.Context, dir, localDir string, run sftpBatchFunc) error {
	dir, err := validateSFTPCallDir(dir)
	if err != nil {
		return err
	}
	if err := validateSFTPLocalDir(localDir); err != nil {
		return err
	}
	quotedDir, err := sftpQuoteRemote(dir)
	if err != nil {
		return err
	}
	listing := &sftpListingBuffer{limit: sftpListingLimit}
	if err := run(ctx, "ls -ln "+quotedDir+"\n", listing); err != nil {
		return fmt.Errorf("sftp list remote captures %s: %w", dir, err)
	}
	if listing.overflow {
		return fmt.Errorf("sftp list remote captures %s: listing exceeds %d bytes", dir, sftpListingLimit)
	}
	picks := selectSFTPCaptures(parseSFTPListing(listing.String()))
	if len(picks) == 0 {
		return nil
	}
	locals := make([]string, len(picks))
	for i := range picks {
		locals[i] = filepath.Join(localDir, "remote-"+strconv.Itoa(i)+".png")
		if _, err := os.Lstat(locals[i]); err == nil {
			return fmt.Errorf("sftp capture target already exists in local capture dir")
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("sftp capture target: %w", err)
		}
	}
	batch, err := sftpCaptureGetBatch(dir, picks, locals)
	if err != nil {
		return err
	}
	if err := run(ctx, batch, nil); err != nil {
		removeSFTPLocals(locals)
		return fmt.Errorf("sftp download remote captures %s: %w", dir, err)
	}
	// The listing size check precedes transfer; re-check the landed file so a
	// capture rewritten between list and get cannot exceed the cap.
	for _, local := range locals {
		info, err := os.Lstat(local)
		if err != nil || !info.Mode().IsRegular() || info.Size() > sftpCaptureLimit {
			_ = os.Remove(local)
		}
	}
	return nil
}

func validateSFTPLocalDir(localDir string) error {
	if localDir == "" || !filepath.IsAbs(localDir) {
		return fmt.Errorf("sftp capture local dir must be an absolute path")
	}
	info, err := os.Lstat(localDir)
	if err != nil {
		return fmt.Errorf("sftp capture local dir: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("sftp capture local dir must be a directory")
	}
	return nil
}

func sftpCaptureGetBatch(dir string, names, locals []string) (string, error) {
	var b strings.Builder
	for i, name := range names {
		if !sftpCaptureNamePattern.MatchString(name) {
			return "", fmt.Errorf("sftp capture name rejected")
		}
		remote, err := sftpJoinRemote(dir, name)
		if err != nil {
			return "", err
		}
		src, err := sftpQuoteRemote(remote)
		if err != nil {
			return "", err
		}
		dst, err := sftpQuote(locals[i])
		if err != nil {
			return "", err
		}
		b.WriteString("get " + src + " " + dst + "\n")
	}
	return b.String(), nil
}

func removeSFTPLocals(locals []string) {
	for _, local := range locals {
		_ = os.Remove(local)
	}
}

type sftpListEntry struct {
	kind byte // first strmode character: '-' regular, 'd' dir, 'l' symlink
	size int64
	name string // last path segment
}

// parseSFTPListing parses OpenSSH `ls -ln` lines produced client-side by
// ls_file: `<mode> <links> <uid> <gid> <size> <mon> <day> <time|year> <name>`
// (the date is empty when the client cannot format it). Batch echo lines,
// diagnostics, and names containing whitespace do not parse and are skipped.
func parseSFTPListing(out string) []sftpListEntry {
	var entries []sftpListEntry
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 9 && len(fields) != 6 {
			continue
		}
		mode := fields[0]
		if len(mode) < 10 || !strings.ContainsRune("-dlcbps", rune(mode[0])) {
			continue
		}
		size, err := strconv.ParseInt(fields[4], 10, 64)
		if err != nil || size < 0 {
			continue
		}
		name := fields[len(fields)-1]
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
		if name == "" {
			continue
		}
		entries = append(entries, sftpListEntry{kind: mode[0], size: size, name: name})
	}
	return entries
}

// selectSFTPCaptures mirrors the local capture selection: regular files with a
// case-insensitive .png extension, sorted by name, last 4, then the size cap.
func selectSFTPCaptures(entries []sftpListEntry) []string {
	var names []string
	sizes := map[string]int64{}
	for _, e := range entries {
		if e.kind != '-' || !strings.EqualFold(path.Ext(e.name), ".png") || !sftpCaptureNamePattern.MatchString(e.name) {
			continue
		}
		if _, dup := sizes[e.name]; dup {
			continue
		}
		sizes[e.name] = e.size
		names = append(names, e.name)
	}
	sort.Strings(names)
	if len(names) > sftpCaptureCount {
		names = names[len(names)-sftpCaptureCount:]
	}
	picks := names[:0]
	for _, name := range names {
		if sizes[name] <= sftpCaptureLimit {
			picks = append(picks, name)
		}
	}
	return picks
}

// SFTPRemoveCallDir removes the non-hidden direct children of dir and then dir
// itself. Child removal uses sftp rm (unlink, never following a symlink);
// subdirectories are not descended, so a non-empty dir fails the final rmdir.
func SFTPRemoveCallDir(ctx context.Context, p SyncPlan, dir string) error {
	return sftpRemoveCallDir(ctx, dir, sftpBatchRunner(p))
}

func sftpRemoveCallDir(ctx context.Context, dir string, run sftpBatchFunc) error {
	dir, err := validateSFTPCallDir(dir)
	if err != nil {
		return err
	}
	batch, err := sftpRemoveBatch(dir, false)
	if err != nil {
		return err
	}
	if err := run(ctx, batch, nil); err != nil {
		return fmt.Errorf("sftp remove remote call dir %s: %w", dir, err)
	}
	return nil
}

// sftpRemoveBatch emits `-rm <dir>/*` and `rmdir <dir>`. The validated dir
// contains only [.0-9a-z/-], so it is emitted bare; the trailing `*` must stay
// unquoted for sftp's remote glob.
func sftpRemoveBatch(dir string, tolerant bool) (string, error) {
	for _, r := range dir {
		if !(r == '.' || r == '/' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z') {
			return "", fmt.Errorf("sftp call dir contains an unexpected character")
		}
	}
	rmdir := "rmdir "
	if tolerant {
		rmdir = "-rmdir "
	}
	return "-rm " + dir + "/*\n" + rmdir + dir + "\n", nil
}

// SFTPSweepCallDirs best-effort removes up to 32 stale per-call directories
// under `.ws-computer-use` whose generated name encodes a creation time before
// before. Only entries listed as real directories with a valid generated name
// are touched; symlinks and foreign names are skipped. A missing parent is not
// an error; per-directory removal failures are left for a later sweep, and only
// listing or transport failures are returned.
func SFTPSweepCallDirs(ctx context.Context, p SyncPlan, before time.Time) error {
	return sftpSweepCallDirs(ctx, before, sftpBatchRunner(p))
}

func sftpSweepCallDirs(ctx context.Context, before time.Time, run sftpBatchFunc) error {
	if before.IsZero() {
		return fmt.Errorf("sftp sweep threshold must not be zero")
	}
	cutoff := before.Unix()
	parent, err := sftpQuoteRemote(SFTPCallDirParent)
	if err != nil {
		return err
	}
	listing := &sftpListingBuffer{limit: sftpListingLimit}
	if err := run(ctx, "-ls -ln "+parent+"\n", listing); err != nil {
		return fmt.Errorf("sftp list remote call dirs: %w", err)
	}
	// An overflowing listing still yields its complete lines, so a crowded
	// parent keeps making bounded progress.
	type stale struct {
		sec int64
		id  string
	}
	var stales []stale
	seen := map[string]bool{}
	for _, e := range parseSFTPListing(listing.String()) {
		if e.kind != 'd' || seen[e.name] {
			continue
		}
		sec, ok := parseSFTPCallID(e.name)
		if !ok || sec >= cutoff {
			continue
		}
		seen[e.name] = true
		stales = append(stales, stale{sec, e.name})
	}
	if len(stales) == 0 {
		return nil
	}
	sort.Slice(stales, func(i, j int) bool {
		if stales[i].sec != stales[j].sec {
			return stales[i].sec < stales[j].sec
		}
		return stales[i].id < stales[j].id
	})
	if len(stales) > sftpSweepLimit {
		stales = stales[:sftpSweepLimit]
	}
	var b strings.Builder
	for _, s := range stales {
		dir, err := validateSFTPCallDir(SFTPCallDirParent + "/" + s.id)
		if err != nil {
			return err
		}
		lines, err := sftpRemoveBatch(dir, true)
		if err != nil {
			return err
		}
		b.WriteString(lines)
	}
	if err := run(ctx, b.String(), nil); err != nil {
		return fmt.Errorf("sftp sweep remote call dirs: %w", err)
	}
	return nil
}

// sftpListingBuffer keeps at most limit bytes and records overflow; a partial
// final line is dropped by String so parsing only sees complete lines.
type sftpListingBuffer struct {
	b        []byte
	limit    int
	overflow bool
}

func (l *sftpListingBuffer) Write(p []byte) (int, error) {
	space := l.limit - len(l.b)
	if len(p) > space {
		l.overflow = true
		if space > 0 {
			l.b = append(l.b, p[:space]...)
		}
		return len(p), nil
	}
	l.b = append(l.b, p...)
	return len(p), nil
}

func (l *sftpListingBuffer) String() string {
	s := string(l.b)
	if l.overflow {
		if i := strings.LastIndexByte(s, '\n'); i >= 0 {
			return s[:i+1]
		}
		return ""
	}
	return s
}

// sftpBatchRunner runs batches with the resolved OpenSSH sftp client over the
// profile's SSH options. Deadlines come from ctx and p.Deadline. Errors carry
// the exit status and a bounded, redacted stderr excerpt, never argv or env.
func sftpBatchRunner(p SyncPlan) sftpBatchFunc {
	return func(ctx context.Context, batch string, stdout io.Writer) error {
		program, sshProgram, err := (sftpSyncDriver{}).resolver().resolve(p.Env, p.SftpProgram, p.SSHProgram, p.LocalRoot)
		if err != nil {
			return fmt.Errorf("OpenSSH sftp client unavailable")
		}
		p.SSHProgram = sshProgram
		ctx, cancel := syncContext(ctx, p)
		defer cancel()
		cmd := wsexec.HideWindow(exec.CommandContext(ctx, program, sftpArgs(p)...))
		cmd.Env = p.Env
		cmd.Dir = p.LocalRoot
		// A killed client can leave SSH holding the pipes; bound that drain.
		cmd.WaitDelay = time.Second
		cmd.Stdin = strings.NewReader(batch)
		if stdout == nil {
			stdout = io.Discard
		}
		var diag diagnosticBuffer
		cmd.Stdout, cmd.Stderr = stdout, &diag
		err = cmd.Run()
		excerpt := sftpDiagnosticExcerpt(diag.String(), p.Profile)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("sftp transport timeout/cancel: %w%s", ctxErr, excerpt)
		}
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return fmt.Errorf("sftp transport: %w%s", exitErr, excerpt)
			}
			return fmt.Errorf("sftp transport: client failed to run%s", excerpt)
		}
		return nil
	}
}

// sftpDiagnosticExcerpt keeps the tail of stderr, strips control characters,
// and redacts the profile's identity file and login user.
func sftpDiagnosticExcerpt(diag string, prof Profile) string {
	if diag == "" {
		return ""
	}
	var secrets []string
	if id := prof.IdentityFile; id != "" {
		secrets = append(secrets, id, filepath.ToSlash(id), strings.ReplaceAll(id, `/`, `\`))
		if base := filepath.Base(filepath.ToSlash(id)); len(base) >= 3 {
			secrets = append(secrets, base)
		}
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	for _, s := range secrets {
		diag = strings.ReplaceAll(diag, s, "<identity>")
	}
	if len(prof.User) >= 2 {
		diag = strings.ReplaceAll(diag, prof.User, "<user>")
	}
	diag = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, diag)
	diag = strings.TrimSpace(diag)
	if len(diag) > sftpDiagExcerpt {
		diag = diag[len(diag)-sftpDiagExcerpt:]
		for len(diag) > 0 && !utf8.RuneStart(diag[0]) {
			diag = diag[1:]
		}
		diag = "..." + diag
	}
	if diag == "" {
		return ""
	}
	return ": " + diag
}
