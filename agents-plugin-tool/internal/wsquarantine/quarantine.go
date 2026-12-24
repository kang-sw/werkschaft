// Package wsquarantine preserves corrupt or orphaned state artifacts intact
// in a timestamped, owner-only quarantine batch below the state directory.
//
// A Batch is lazy: constructing it touches no filesystem path. The batch
// directory (<stateDir>/quarantine/<timestamp>-<reason>-<pid>-<n>/) is
// created only by the first artifact that is actually quarantined, so a
// clean run leaves no quarantine directory behind. Every preserved artifact
// is recorded as one JSON line in audit.jsonl inside the batch (appended and
// synced per entry), and content is never deleted or rewritten while being
// preserved: files and directories move by rename (same state tree, so the
// same volume), file backups are byte-exact copies verified by SHA-256
// before the caller may replace the original, groups move as one
// coordinated set with rollback on partial failure, and SQLite rows are
// stored as their raw payload bytes (base64-framed, each with its own
// SHA-256) so a later reader can reconstruct them byte for byte.
//
// This package performs no process operations. Callers gate destructive
// steps (moves, retirements, replacements) on their own proofs — for the
// dashboard cutover that is an OS zero-survivor verification under the
// singleton lock. Stdlib only, so any internal package may use it.
package wsquarantine

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DirName is the owner-only directory below the state directory holding all
// quarantine batches. Older binaries never read it, which keeps these
// artifacts transparent (T0) across versions.
const DirName = "quarantine"

// AuditFileName is the append-only audit log inside every batch.
const AuditFileName = "audit.jsonl"

// Artifact kinds recorded in Entry.Kind.
const (
	KindFile       = "file"
	KindDirectory  = "directory"
	KindSymlink    = "symlink"
	KindBackup     = "backup"
	KindGroup      = "group"
	KindSQLiteRows = "sqlite-rows"
)

// Verify modes recorded in Entry.VerifyMode.
const (
	VerifyRename      = "rename"
	VerifyRenameGroup = "rename-group"
	VerifyCopySHA256  = "copy-sha256"
	// VerifyHardlink records a backup verified by os.Link + os.SameFile:
	// the backup name and the source name share one inode, so the backup
	// is byte-identical to the source at link time without ever reading
	// (or moving) the source. Used for unreadable regular files whose
	// bytes cannot be copy-verified.
	VerifyHardlink   = "hardlink-samefile"
	VerifyRawPayload = "raw-payload-sha256"
)

var (
	// ErrOutsideStateDir rejects sources that are not strictly below the
	// batch's state directory.
	ErrOutsideStateDir = errors.New("quarantine source is outside the state directory")
	// ErrAlreadyQuarantined rejects sources already inside a quarantine
	// batch.
	ErrAlreadyQuarantined = errors.New("quarantine source is already inside a quarantine batch")
	// ErrUnsafeName rejects artifact, group, or table names that could
	// escape their destination directory.
	ErrUnsafeName = errors.New("unsafe quarantine artifact name")
	// ErrUnsupportedArtifact rejects non-file, non-directory, non-symlink
	// sources (devices, sockets, fifos).
	ErrUnsupportedArtifact = errors.New("unsupported quarantine artifact type")
	// ErrClosed rejects mutations after Close.
	ErrClosed = errors.New("quarantine batch is closed")
	// ErrUnsafePath rejects symlink or non-directory paths that would
	// escape the quarantine root or a batch subdirectory (the classic
	// chmod/embed follow-the-symlink escape included).
	ErrUnsafePath = errors.New("unsafe quarantine path")
)

// Member describes one moved artifact inside a group entry.
type Member struct {
	Source string `json:"source"`
	Dest   string `json:"dest"`
	Kind   string `json:"kind"`
	Size   int64  `json:"size"`
}

// Entry is one audit.jsonl record and the return value of every preserving
// operation. Dest is slash-separated and relative to the batch directory.
// Meta is caller-owned evidence (for example the reconstructed minor floor
// for a floor backup); keys and values are recorded verbatim.
type Entry struct {
	Kind       string            `json:"kind"`
	Name       string            `json:"name,omitempty"`
	Source     string            `json:"source,omitempty"`
	Dest       string            `json:"dest,omitempty"`
	SHA256     string            `json:"sha256,omitempty"`
	Size       int64             `json:"size,omitempty"`
	Verified   bool              `json:"verified"`
	VerifyMode string            `json:"verify_mode,omitempty"`
	Time       string            `json:"time"`
	Meta       map[string]string `json:"meta,omitempty"`
	Members    []Member          `json:"members,omitempty"`
	Table      string            `json:"table,omitempty"`
	Rows       int               `json:"rows,omitempty"`
	FileSHA256 string            `json:"file_sha256,omitempty"`
}

// RawRow is one preserved SQLite row: Key identifies the row for the caller
// (primary key rendering, rowid, or any stable label) and Payload is the
// row's raw bytes exactly as read. Payloads are stored unmodified.
type RawRow struct {
	Key     string
	Payload []byte
}

type rowLine struct {
	Table         string `json:"table"`
	Key           string `json:"key"`
	PayloadB64    string `json:"payload_b64"`
	PayloadSHA256 string `json:"payload_sha256"`
}

// Batch preserves artifacts under one lazy timestamped directory. The zero
// value is not usable; construct with NewBatch. A Batch is safe for
// concurrent use, although cutover callers are expected to hold their own
// outer lock.
type Batch struct {
	stateDir string
	reason   string
	now      func() time.Time

	mu         sync.Mutex
	dir        string
	closed     bool
	entries    []Entry
	rowHashers map[string]hash.Hash
}

// NewBatch scopes a lazy quarantine batch to stateDir. now may be nil (the
// real clock); tests inject a fixed clock for deterministic directory and
// audit timestamps. reason is slugified into the batch directory name.
func NewBatch(stateDir, reason string, now func() time.Time) *Batch {
	if now == nil {
		now = time.Now
	}
	return &Batch{
		stateDir:   stateDir,
		reason:     reason,
		now:        now,
		rowHashers: make(map[string]hash.Hash),
	}
}

// Dir returns the batch directory, or "" while nothing has been quarantined
// yet (the lazy guarantee: no directory exists until the first artifact).
func (b *Batch) Dir() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dir
}

// Entries returns a copy of the preserved-artifact entries recorded so far.
func (b *Batch) Entries() []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Entry(nil), b.entries...)
}

// Close marks the batch immutable. Audit entries are already appended and
// synced per operation, so Close has nothing to flush; it only prevents
// later mutations from being recorded against a batch a caller may already
// have reported as evidence.
func (b *Batch) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	return nil
}

// AddFile moves one regular file, directory, or symlink at src into the
// batch intact by rename. The destination is never an existing path:
// collisions gain a numeric suffix instead of overwriting a preserved
// artifact. If the audit append fails, the move is rolled back.
func (b *Batch) AddFile(src string, meta map[string]string) (Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkOpenLocked(); err != nil {
		return Entry{}, err
	}
	abs, err := b.validateSourceLocked(src)
	if err != nil {
		return Entry{}, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return Entry{}, fmt.Errorf("quarantine %s: %w", src, err)
	}
	kind, err := artifactKind(info)
	if err != nil {
		return Entry{}, err
	}
	if err := b.ensureDirLocked(); err != nil {
		return Entry{}, err
	}
	dest, rel, err := b.uniqueDestLocked("artifacts", info.Name())
	if err != nil {
		return Entry{}, err
	}
	// Re-check the destination immediately before moving: a preserved
	// artifact must never be overwritten by a later move into the same
	// slot. Regular files move by hardlink + unlink, which fails rather
	// than overwriting if the destination appeared in the meantime (and
	// leaves the source name in place until the backup name exists);
	// directories and symlinks (always moved as themselves) rename onto
	// the verified-absent destination.
	if _, err := os.Lstat(dest); err == nil {
		return Entry{}, fmt.Errorf("quarantine %s: destination %s already exists: %w", src, rel, ErrUnsafePath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Entry{}, fmt.Errorf("quarantine %s: %w", src, err)
	}
	if kind == KindFile {
		if err := os.Link(abs, dest); err != nil {
			return Entry{}, fmt.Errorf("quarantine %s: %w", src, err)
		}
		if err := os.Remove(abs); err != nil {
			_ = os.Remove(dest)
			return Entry{}, fmt.Errorf("quarantine %s: %w", src, err)
		}
	} else if err := os.Rename(abs, dest); err != nil {
		return Entry{}, fmt.Errorf("quarantine %s: %w", src, err)
	}
	syncDirBestEffort(filepath.Dir(dest))
	syncDirBestEffort(filepath.Dir(abs))
	entry := Entry{
		Kind: kind, Name: info.Name(), Source: abs, Dest: rel,
		Size: info.Size(), Verified: true, VerifyMode: VerifyRename,
		Time: b.now().UTC().Format(time.RFC3339Nano), Meta: copyMeta(meta),
	}
	if err := b.appendAuditLocked(entry); err != nil {
		_ = os.Rename(dest, abs)
		return Entry{}, fmt.Errorf("quarantine %s: audit: %w", src, err)
	}
	b.entries = append(b.entries, entry)
	return entry, nil
}

// BackupFile copies the regular file at src to backups/<name> inside the
// batch, verifying SHA-256 of the source stream against a fresh re-read of
// the copy. The source is left untouched and the copy is removed on any
// failure, so a verified backup exists before the caller atomically
// replaces the original. Symlinks are refused (a copy would silently follow
// them); move symlinks with AddFile instead. Files that cannot be read at
// all (the unreadable-floor case) also fail here so callers can fall back to
// the rename preservation in AddFile, which needs no read permission.
func (b *Batch) BackupFile(src, name string, meta map[string]string) (Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkOpenLocked(); err != nil {
		return Entry{}, err
	}
	if err := validateName(name); err != nil {
		return Entry{}, err
	}
	abs, err := b.validateSourceLocked(src)
	if err != nil {
		return Entry{}, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return Entry{}, fmt.Errorf("backup %s: %w", src, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Entry{}, fmt.Errorf("backup %s: %w: not a regular file", src, ErrUnsupportedArtifact)
	}
	// Pin the source identity before copying: a source replaced or
	// resized mid-copy would otherwise produce a "verified" copy of a
	// mixture that never existed at the source path.
	srcStat, err := os.Stat(abs)
	if err != nil {
		return Entry{}, fmt.Errorf("backup %s: %w", src, err)
	}
	if err := b.ensureDirLocked(); err != nil {
		return Entry{}, err
	}
	dest, rel, err := b.uniqueDestLocked("backups", name)
	if err != nil {
		return Entry{}, err
	}
	sum, err := copyVerified(abs, dest)
	if err != nil {
		return Entry{}, fmt.Errorf("backup %s: %w", src, err)
	}
	postStat, err := os.Stat(abs)
	if err != nil {
		_ = os.Remove(dest)
		return Entry{}, fmt.Errorf("backup %s: %w", src, err)
	}
	if !os.SameFile(srcStat, postStat) || postStat.Size() != srcStat.Size() || !postStat.ModTime().Equal(srcStat.ModTime()) {
		_ = os.Remove(dest)
		return Entry{}, fmt.Errorf("backup %s: %w: source changed during backup", src, ErrUnsafePath)
	}
	syncDirBestEffort(filepath.Dir(dest))
	entry := Entry{
		Kind: KindBackup, Name: name, Source: abs, Dest: rel,
		SHA256: sum, Size: srcStat.Size(), Verified: true, VerifyMode: VerifyCopySHA256,
		Time: b.now().UTC().Format(time.RFC3339Nano), Meta: copyMeta(meta),
	}
	if err := b.appendAuditLocked(entry); err != nil {
		_ = os.Remove(dest)
		return Entry{}, fmt.Errorf("backup %s: audit: %w", src, err)
	}
	b.entries = append(b.entries, entry)
	return entry, nil
}

// HardlinkFile preserves a regular file at src as a hardlink
// (backups/<name>) inside the batch, verified by os.SameFile between the
// source and the new backup name. The source is never read and never
// moved: its path, inode, contents, and permissions stay exactly as they
// were, which is the only safe preservation for an unreadable regular
// file that a caller must keep in place until an atomic replacement.
// Symlinks are refused (a hardlink to a link is platform-defined);
// move those with AddFile instead. The entry records no SHA256 (the
// bytes were deliberately not read); Verified means SameFile identity,
// recorded as VerifyHardlink so audit readers can tell the modes apart.
func (b *Batch) HardlinkFile(src, name string, meta map[string]string) (Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkOpenLocked(); err != nil {
		return Entry{}, err
	}
	if err := validateName(name); err != nil {
		return Entry{}, err
	}
	abs, err := b.validateSourceLocked(src)
	if err != nil {
		return Entry{}, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return Entry{}, fmt.Errorf("hardlink backup %s: %w", src, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Entry{}, fmt.Errorf("hardlink backup %s: %w: not a regular file", src, ErrUnsupportedArtifact)
	}
	if err := b.ensureDirLocked(); err != nil {
		return Entry{}, err
	}
	dest, rel, err := b.uniqueDestLocked("backups", name)
	if err != nil {
		return Entry{}, err
	}
	if err := os.Link(abs, dest); err != nil {
		return Entry{}, fmt.Errorf("hardlink backup %s: %w", src, err)
	}
	destInfo, err := os.Lstat(dest)
	if err != nil || !os.SameFile(info, destInfo) || !destInfo.Mode().IsRegular() {
		_ = os.Remove(dest)
		if err != nil {
			return Entry{}, fmt.Errorf("hardlink backup %s: %w", src, err)
		}
		return Entry{}, fmt.Errorf("hardlink backup %s: %w: backup is not the source file", src, ErrUnsafePath)
	}
	// The inode already holds the source bytes durably; only the new
	// directory entry needs a sync for the link itself to survive.
	syncDirBestEffort(filepath.Dir(dest))
	entry := Entry{
		Kind: KindBackup, Name: name, Source: abs, Dest: rel,
		Size: info.Size(), Verified: true, VerifyMode: VerifyHardlink,
		Time: b.now().UTC().Format(time.RFC3339Nano), Meta: copyMeta(meta),
	}
	if err := b.appendAuditLocked(entry); err != nil {
		_ = os.Remove(dest)
		return Entry{}, fmt.Errorf("hardlink backup %s: audit: %w", src, err)
	}
	b.entries = append(b.entries, entry)
	return entry, nil
}

// AddGroup moves a coordinated set of artifacts (for example a SQLite
// database together with its -wal/-shm sidecars) into groups/<name>/ as one
// unit. Every source is validated before the first move; on any failure the
// already-moved members are renamed back in reverse order and the group
// directory is removed when empty. Members keep their base names and must
// be unique within the group.
func (b *Batch) AddGroup(name string, srcs []string, meta map[string]string) (Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkOpenLocked(); err != nil {
		return Entry{}, err
	}
	if err := validateName(name); err != nil {
		return Entry{}, err
	}
	if len(srcs) == 0 {
		return Entry{}, errors.New("quarantine group: no sources")
	}
	type pending struct {
		abs  string
		info os.FileInfo
		kind string
	}
	var items []pending
	seen := make(map[string]struct{})
	var total int64
	for _, src := range srcs {
		abs, err := b.validateSourceLocked(src)
		if err != nil {
			return Entry{}, err
		}
		info, err := os.Lstat(abs)
		if err != nil {
			return Entry{}, fmt.Errorf("quarantine group %s: %s: %w", name, src, err)
		}
		kind, err := artifactKind(info)
		if err != nil {
			return Entry{}, err
		}
		if _, dup := seen[info.Name()]; dup {
			return Entry{}, fmt.Errorf("quarantine group %s: duplicate member name %q: %w", name, info.Name(), ErrUnsafeName)
		}
		seen[info.Name()] = struct{}{}
		items = append(items, pending{abs: abs, info: info, kind: kind})
		total += info.Size()
	}
	if err := b.ensureDirLocked(); err != nil {
		return Entry{}, err
	}
	// Allocate a fresh group directory. A prior group under the same
	// name (an earlier AddGroup in this batch) is never reused or
	// overwritten: the group gains a numeric suffix instead, exactly
	// like single-artifact destinations.
	groupsDir, err := b.ensureSubdirLocked("groups")
	if err != nil {
		return Entry{}, err
	}
	var groupDir, groupRel string
	for i := 1; i <= 1000; i++ {
		cand := name
		if i > 1 {
			cand = fmt.Sprintf("%s.%d", name, i)
		}
		candidate := filepath.Join(groupsDir, cand)
		err := os.Mkdir(candidate, 0o700)
		if err == nil {
			groupDir, groupRel = candidate, "groups/"+cand
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return Entry{}, fmt.Errorf("quarantine group %s: %w", name, err)
		}
	}
	if groupDir == "" {
		return Entry{}, fmt.Errorf("quarantine group %s: could not allocate a unique group directory", name)
	}
	rollback := func(moved []Member) {
		for i := len(moved) - 1; i >= 0; i-- {
			_ = os.Rename(filepath.Join(b.dir, filepath.FromSlash(moved[i].Dest)), moved[i].Source)
		}
		_ = os.Remove(groupDir) // succeeds only when rollback emptied it
	}
	var members []Member
	for _, it := range items {
		dest := filepath.Join(groupDir, it.info.Name())
		if err := os.Rename(it.abs, dest); err != nil {
			rollback(members)
			return Entry{}, fmt.Errorf("quarantine group %s: %s: %w", name, it.abs, err)
		}
		members = append(members, Member{
			Source: it.abs,
			Dest:   groupRel + "/" + it.info.Name(),
			Kind:   it.kind,
			Size:   it.info.Size(),
		})
	}
	syncDirBestEffort(groupDir)
	entry := Entry{
		Kind: KindGroup, Name: name, Dest: groupRel,
		Size: total, Verified: true, VerifyMode: VerifyRenameGroup,
		Time: b.now().UTC().Format(time.RFC3339Nano), Meta: copyMeta(meta),
		Members: members,
	}
	if err := b.appendAuditLocked(entry); err != nil {
		rollback(members)
		return Entry{}, fmt.Errorf("quarantine group %s: audit: %w", name, err)
	}
	b.entries = append(b.entries, entry)
	return entry, nil
}

// AddRawRows appends raw SQLite row payloads to rows/<table>.jsonl inside
// the batch, one framed JSON line per row. Payload bytes are stored
// unmodified (base64 framing only) with a per-row SHA-256, and the entry
// carries the running SHA-256 of the rows file so later verification can
// detect any change. Callers must preserve rows before transactionally
// retiring their effective database entries. An empty rows slice records
// nothing and does not create the batch directory.
func (b *Batch) AddRawRows(table string, rows []RawRow, meta map[string]string) (Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkOpenLocked(); err != nil {
		return Entry{}, err
	}
	if err := validateName(table); err != nil {
		return Entry{}, err
	}
	if len(rows) == 0 {
		return Entry{Kind: KindSQLiteRows, Table: table, Rows: 0, Verified: true, VerifyMode: VerifyRawPayload}, nil
	}
	if err := b.ensureDirLocked(); err != nil {
		return Entry{}, err
	}
	rowsDir, err := b.ensureSubdirLocked("rows")
	if err != nil {
		return Entry{}, err
	}
	path := filepath.Join(rowsDir, table+".jsonl")
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return Entry{}, fmt.Errorf("quarantine rows %s: %w: rows file is not a regular file", table, ErrUnsafePath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Entry{}, fmt.Errorf("quarantine rows %s: %w", table, err)
	}
	var prevSize int64
	if st, err := os.Stat(path); err == nil {
		prevSize = st.Size()
	} else if !errors.Is(err, os.ErrNotExist) {
		return Entry{}, fmt.Errorf("quarantine rows %s: %w", table, err)
	}
	hasher := b.tableHasherLocked(table, path)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return Entry{}, fmt.Errorf("quarantine rows %s: %w", table, err)
	}
	fail := func(err error) (Entry, error) {
		_ = file.Close()
		_ = file.Truncate(prevSize)
		b.rehashTableLocked(table, path)
		return Entry{}, fmt.Errorf("quarantine rows %s: %w", table, err)
	}
	for _, row := range rows {
		payloadSum := sha256.Sum256(row.Payload)
		raw, err := json.Marshal(rowLine{
			Table: table, Key: row.Key,
			PayloadB64:    base64.StdEncoding.EncodeToString(row.Payload),
			PayloadSHA256: hex.EncodeToString(payloadSum[:]),
		})
		if err != nil {
			return fail(err)
		}
		line := append(raw, '\n')
		if _, err := file.Write(line); err != nil {
			return fail(err)
		}
		_, _ = hasher.Write(line)
	}
	if err := file.Sync(); err != nil {
		return fail(err)
	}
	if err := file.Close(); err != nil {
		_ = os.Truncate(path, prevSize)
		b.rehashTableLocked(table, path)
		return Entry{}, fmt.Errorf("quarantine rows %s: %w", table, err)
	}
	entry := Entry{
		Kind: KindSQLiteRows, Table: table, Dest: "rows/" + table + ".jsonl",
		Rows: len(rows), Verified: true, VerifyMode: VerifyRawPayload,
		FileSHA256: hex.EncodeToString(hasher.Sum(nil)),
		Time:       b.now().UTC().Format(time.RFC3339Nano), Meta: copyMeta(meta),
	}
	if err := b.appendAuditLocked(entry); err != nil {
		_ = os.Truncate(path, prevSize)
		b.rehashTableLocked(table, path)
		return Entry{}, fmt.Errorf("quarantine rows %s: audit: %w", table, err)
	}
	b.entries = append(b.entries, entry)
	return entry, nil
}

func (b *Batch) checkOpenLocked() error {
	if b.closed {
		return ErrClosed
	}
	if b.stateDir == "" {
		return errors.New("quarantine batch: empty state directory")
	}
	return nil
}

func (b *Batch) ensureDirLocked() error {
	if b.dir != "" {
		return nil
	}
	// Resolve the state directory first so every path below it is
	// anchored at its real location: a symlinked ancestor of the state
	// directory itself (the usual temp-dir case) stays legal, while a
	// symlink planted at the quarantine root is refused outright.
	root := filepath.Join(b.stateDir, DirName)
	if resolved, err := filepath.EvalSymlinks(b.stateDir); err == nil {
		root = filepath.Join(resolved, DirName)
	}
	if info, err := os.Lstat(root); err == nil {
		// Never chmod (or create batches through) a symlinked root:
		// chmod follows the link and would tighten — or worse, bless —
		// a directory outside the state tree.
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("quarantine root %s: %w: not a directory", root, ErrUnsafePath)
		}
		_ = os.Chmod(root, 0o700) // best-effort tightening of a pre-existing real directory
	} else if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return fmt.Errorf("quarantine: %w", err)
		}
		info, err := os.Lstat(root)
		if err != nil {
			return fmt.Errorf("quarantine: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("quarantine root %s: %w: not a directory", root, ErrUnsafePath)
		}
	} else {
		return fmt.Errorf("quarantine: %w", err)
	}
	ts := b.now().UTC().Format("20060102T150405.000000000")
	for i := 0; i < 1000; i++ {
		name := fmt.Sprintf("%s-%s-%d-%d", ts, slugify(b.reason), os.Getpid(), i)
		candidate := filepath.Join(root, name)
		err := os.Mkdir(candidate, 0o700)
		if err == nil {
			b.dir = candidate
			syncDirBestEffort(root)
			return nil
		}
		if !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("quarantine: %w", err)
		}
	}
	return errors.New("quarantine: could not allocate a unique batch directory")
}

// ensureSubdirLocked returns b.dir/name as a real directory, creating
// it when absent and refusing a pre-existing symlink or non-directory.
// Batch directories are created fresh by ensureDirLocked, so a
// symlinked subdir can only appear by racing this process — refusing
// it keeps every later create/rename inside the batch.
func (b *Batch) ensureSubdirLocked(name string) (string, error) {
	path := filepath.Join(b.dir, name)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("quarantine subdir %s: %w: not a directory", path, ErrUnsafePath)
		}
		return path, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("quarantine: %w", err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			if info, lerr := os.Lstat(path); lerr == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
				return path, nil
			}
		}
		return "", fmt.Errorf("quarantine: %w", err)
	}
	return path, nil
}

func (b *Batch) validateSourceLocked(src string) (string, error) {
	abs, err := filepath.Abs(src)
	if err != nil {
		return "", fmt.Errorf("quarantine %s: %w", src, err)
	}
	stateAbs, err := filepath.Abs(b.stateDir)
	if err != nil {
		return "", fmt.Errorf("quarantine %s: %w", src, err)
	}
	// Resolve both anchors first (the state directory and the
	// source's parent chain) and decide containment on the resolved
	// paths: lexical containment alone is fooled by a symlinked
	// ancestor redirecting the operation outside the tree, and it
	// wrongly rejects this package's own resolved batch paths (for
	// example /private/var/... for a /var/... state directory) as
	// outside when they are inside. The source itself is
	// deliberately not resolved: a final-component symlink is
	// moved/copied as a link by callers that accept it, and refused
	// by those that do not.
	resolvedState, err := filepath.EvalSymlinks(stateAbs)
	if err != nil {
		return "", fmt.Errorf("quarantine %s: %w", src, err)
	}
	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", fmt.Errorf("quarantine %s: %w", src, err)
	}
	resolved := filepath.Join(resolvedParent, filepath.Base(abs))
	rel, err := filepath.Rel(resolvedState, resolved)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("quarantine %s: %w", src, ErrOutsideStateDir)
	}
	if strings.EqualFold(firstSegment(rel), DirName) {
		return "", fmt.Errorf("quarantine %s: %w", src, ErrAlreadyQuarantined)
	}
	return abs, nil
}

// firstSegment returns the first path segment of a slash- or
// separator-delimited relative path, for quarantine-root comparison.
func firstSegment(rel string) string {
	if i := strings.IndexByte(rel, filepath.Separator); i >= 0 {
		return rel[:i]
	}
	return rel
}

func (b *Batch) uniqueDestLocked(subdir, name string) (string, string, error) {
	dir, err := b.ensureSubdirLocked(subdir)
	if err != nil {
		return "", "", err
	}
	candidate := name
	for i := 2; ; i++ {
		dest := filepath.Join(dir, candidate)
		if _, err := os.Lstat(dest); errors.Is(err, os.ErrNotExist) {
			return dest, subdir + "/" + candidate, nil
		} else if err != nil {
			return "", "", fmt.Errorf("quarantine: %w", err)
		}
		candidate = fmt.Sprintf("%s.%d", name, i)
	}
}

func (b *Batch) appendAuditLocked(entry Entry) error {
	path := filepath.Join(b.dir, AuditFileName)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("quarantine audit: %w: audit file is not a regular file", ErrUnsafePath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(append(raw, '\n')); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func (b *Batch) tableHasherLocked(table, path string) hash.Hash {
	if h, ok := b.rowHashers[table]; ok {
		return h
	}
	h := sha256.New()
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		// Same batch, file truncated back by a rollback path: rebuild from
		// the surviving bytes so the running hash stays exact.
		b.rehashIntoLocked(h, path)
	}
	b.rowHashers[table] = h
	return h
}

func (b *Batch) rehashTableLocked(table, path string) {
	h := sha256.New()
	b.rehashIntoLocked(h, path)
	b.rowHashers[table] = h
}

func (b *Batch) rehashIntoLocked(h hash.Hash, path string) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = io.Copy(h, file)
}

func artifactKind(info os.FileInfo) (string, error) {
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		return KindSymlink, nil
	case info.IsDir():
		return KindDirectory, nil
	case info.Mode().IsRegular():
		return KindFile, nil
	default:
		return "", fmt.Errorf("%w: %s", ErrUnsupportedArtifact, info.Name())
	}
}

func copyVerified(src, dest string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	srcHash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, srcHash), in); err != nil {
		_ = out.Close()
		_ = os.Remove(dest)
		return "", err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(dest)
		return "", err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dest)
		return "", err
	}
	sum := hex.EncodeToString(srcHash.Sum(nil))
	// Independent re-read of the copy: a torn or short write must not be
	// reported as a verified backup.
	recheck, err := os.Open(dest)
	if err != nil {
		_ = os.Remove(dest)
		return "", err
	}
	defer recheck.Close()
	destHash := sha256.New()
	if _, err := io.Copy(destHash, recheck); err != nil {
		_ = os.Remove(dest)
		return "", err
	}
	if hex.EncodeToString(destHash.Sum(nil)) != sum {
		_ = os.Remove(dest)
		return "", errors.New("backup verification failed: copy hash differs from source hash")
	}
	return sum, nil
}

func validateName(name string) error {
	if name == "" || name == "." || name == ".." ||
		strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, '\x00') ||
		filepath.IsAbs(name) {
		return fmt.Errorf("%w: %q", ErrUnsafeName, name)
	}
	return nil
}

func slugify(reason string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(reason) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 40 {
		slug = strings.Trim(slug[:40], "-")
	}
	if slug == "" {
		slug = "cutover"
	}
	return slug
}

func copyMeta(meta map[string]string) map[string]string {
	if len(meta) == 0 {
		return nil
	}
	out := make(map[string]string, len(meta))
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys) // deterministic construction; JSON marshal sorts keys anyway
	for _, k := range keys {
		out[k] = meta[k]
	}
	return out
}

func syncDirBestEffort(path string) {
	dir, err := os.Open(path)
	if err != nil {
		return
	}
	_ = dir.Sync() // unsupported on some platforms/filesystems; best effort only
	_ = dir.Close()
}
