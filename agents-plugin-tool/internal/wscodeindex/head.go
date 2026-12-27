package wscodeindex

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// The warm HEAD fast path. One cold git rev-parse caches a worktree's static
// metadata (object format, top level, common dir, git dir, index path) in
// its snapshot; later refreshes resolve HEAD in process from the files ref
// backend with a few lstat calls and read a ref file only when its stamp
// changed or was racy. Any layout this reader does not fully understand
// falls back to rev-parse for that refresh and records a reason on the
// manager, so a permanently degraded worktree is visible rather than silent.
const (
	// packedRefsMaxBytes bounds the packed-refs file read in process; a
	// larger file falls back to git rev-parse.
	packedRefsMaxBytes = 8 << 20
	// headFileMaxBytes bounds HEAD and loose ref files, which hold one
	// object id or one symbolic ref line.
	headFileMaxBytes = 4 << 10
	// staticRevalidateInterval spaces the git rev-parse runs that confirm the
	// cached static metadata and re-check the in-process resolver against git.
	staticRevalidateInterval = 5 * time.Minute
)

// Fallback reasons are the bounded, static keys of Manager.FallbackCounts.
// The head.* keys count refreshes whose HEAD was resolved by git rev-parse
// although an in-process resolution was attempted. The watch.* keys count
// roots that fell back from a subtree watcher to git status and the
// snapshotTTL (see watch.go); a manager without a watcher (every OS but
// Windows) never counts them.
const (
	fallbackHeadReftable       = "head.reftable"        // reftable ref storage
	fallbackHeadLayout         = "head.layout"          // static metadata the reader cannot use
	fallbackHeadMissing        = "head.missing"         // the worktree HEAD file is gone
	fallbackHeadRefTarget      = "head.ref_target"      // HEAD names a ref outside refs/heads/ or an invalid name
	fallbackHeadSymref         = "head.symref_chain"    // the branch ref is itself symbolic
	fallbackHeadMalformed      = "head.malformed"       // unexpected content or object id
	fallbackHeadStat           = "head.stat_error"      // a stat or read error other than not-exist
	fallbackHeadNotRegular     = "head.not_regular"     // a symlink or other non-regular file
	fallbackHeadPackedOversize = "head.packed_oversize" // packed-refs above packedRefsMaxBytes
	fallbackHeadRace           = "head.race"            // a ref file changed while it was read
	fallbackHeadMismatch       = "head.mismatch"        // the in-process result disagreed with rev-parse

	fallbackWatchCap         = "watch.cap"         // maxManagerWatchers handles were already reserved
	fallbackWatchUnsupported = "watch.unsupported" // the root cannot be watched (path kind, or the store lies inside it)
	fallbackWatchFailure     = "watch.failure"     // arming or reading the watcher failed
	fallbackWatchOverflow    = "watch.overflow"    // notifications were lost
)

// fallbackReasons is the closed key set recordFallback accepts.
var fallbackReasons = map[string]bool{
	fallbackHeadReftable: true, fallbackHeadLayout: true, fallbackHeadMissing: true,
	fallbackHeadRefTarget: true, fallbackHeadSymref: true, fallbackHeadMalformed: true,
	fallbackHeadStat: true, fallbackHeadNotRegular: true, fallbackHeadPackedOversize: true,
	fallbackHeadRace: true, fallbackHeadMismatch: true,
	fallbackWatchCap: true, fallbackWatchUnsupported: true, fallbackWatchFailure: true, fallbackWatchOverflow: true,
}

// fallbackOther replaces a reason outside fallbackReasons, keeping the key
// set bounded.
const fallbackOther = "other"

// headError is an in-process HEAD resolution that must fall back to git.
type headError struct{ reason string }

func (e *headError) Error() string { return "wscodeindex: in-process HEAD unsupported: " + e.reason }

func headFail(reason string) error { return &headError{reason: reason} }

// fallbackReason maps a resolution error to its counter key.
func fallbackReason(err error) string {
	var he *headError
	if errors.As(err, &he) {
		return he.reason
	}
	return fallbackHeadStat
}

// headStamps remember the ref files one HEAD resolution read. valid is set
// only when the in-process resolution agreed with git (cold) or came from
// valid stamps (warm). ref is "" for a detached HEAD. loose is the stamp of
// commonDir/<ref> (absent when the branch is packed or unborn); packed is
// consulted only while loose is absent. racy means a stamp was too close to
// its read to prove a later same-size rewrite would change it, so the next
// resolution reads the files again.
type headStamps struct {
	valid               bool
	ref                 string
	head, loose, packed fileStamp
	racy                bool
}

// refreshProbe carries one manager's seams into a refresh. Nil fields are
// skipped; a bare refresh (tests) runs without them.
type refreshProbe struct {
	spawn    func(sub string)
	fallback func(reason string)
	// phases receives the refresh's phase timings once, as it returns.
	phases func(RefreshPhaseStats)
}

func (p refreshProbe) record(reason string) {
	if p.fallback != nil {
		p.fallback(reason)
	}
}

// worktreeState is the warm key a refresh observes before git status: git's
// worktree metadata, the index stamp, and the HEAD stamps plus the time the
// static metadata was last confirmed by rev-parse.
type worktreeState struct {
	info     gitWorktreeInfo
	index    fileStamp
	heads    headStamps
	staticAt time.Time
}

// observeWorktree resolves HEAD in process from previous's cached metadata
// while that metadata is younger than staticRevalidateInterval, and
// otherwise (or on any unsupported layout) runs git rev-parse, then captures
// fresh HEAD stamps that agree with it.
func observeWorktree(ctx context.Context, g *codeGit, previous *snapshot, root string, now time.Time, probe refreshProbe) (worktreeState, error) {
	recorded := false // one fallback count per observation, warm or cold
	if previous != nil && previous.root == root && previous.heads.valid &&
		!now.Before(previous.staticAt) && now.Sub(previous.staticAt) < staticRevalidateInterval {
		st, err := previous.observeWarm()
		if err == nil {
			return st, nil
		}
		probe.record(fallbackReason(err))
		recorded = true
	}
	info, err := g.worktreeInfo(ctx)
	if err != nil {
		return worktreeState{}, err
	}
	st := worktreeState{info: info, staticAt: now}
	heads, index, err := captureHead(info)
	if err != nil {
		if !recorded {
			probe.record(fallbackReason(err))
		}
		st.index = statStamp(info.indexPath)
		return st, nil
	}
	st.heads, st.index = heads, index
	return st, nil
}

// observeWarm resolves HEAD and stamps the index from s's cached metadata.
func (s *snapshot) observeWarm() (worktreeState, error) {
	head, heads, err := resolveHead(s.gitDir, s.commonDir, s.objectFormat, s.heads, s.head)
	if err != nil {
		return worktreeState{}, err
	}
	index, err := strictStamp(s.indexPath, wsstate.Stat)
	if err != nil {
		return worktreeState{}, err
	}
	info := gitWorktreeInfo{
		objectFormat: s.objectFormat, toplevel: s.toplevel, commonDir: s.commonDir,
		gitDir: s.gitDir, indexPath: s.indexPath, head: head,
	}
	return worktreeState{info: info, index: index, heads: heads, staticAt: s.staticAt}, nil
}

// captureHead resolves HEAD in process right after rev-parse and keeps the
// stamps only when both agree, so a resolver gap or a concurrent ref update
// never seeds a warm key. A reftable directory makes the layout unsupported
// even when HEAD looks like a files-backend ref.
func captureHead(info gitWorktreeInfo) (headStamps, fileStamp, error) {
	if !filepath.IsAbs(info.gitDir) || !filepath.IsAbs(info.commonDir) || !filepath.IsAbs(info.indexPath) {
		return headStamps{}, fileStamp{}, headFail(fallbackHeadLayout)
	}
	if _, err := wsstate.Lstat(filepath.Join(info.commonDir, "reftable")); err == nil {
		return headStamps{}, fileStamp{}, headFail(fallbackHeadReftable)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return headStamps{}, fileStamp{}, headFail(fallbackHeadStat)
	}
	head, heads, err := resolveHead(info.gitDir, info.commonDir, info.objectFormat, headStamps{}, "")
	if err != nil {
		return headStamps{}, fileStamp{}, err
	}
	if head != info.head {
		return headStamps{}, fileStamp{}, headFail(fallbackHeadMismatch)
	}
	index, err := strictStamp(info.indexPath, wsstate.Stat)
	if err != nil {
		return headStamps{}, fileStamp{}, err
	}
	return heads, index, nil
}

// resolveHead returns HEAD's object id ("" while unborn) from the files ref
// backend. With valid, non-racy prev stamps it first compares lstat stamps
// in resolution order (HEAD, the loose ref, then packed-refs only while the
// loose ref is absent) and returns prevHead when all match. Otherwise it
// reads HEAD, then the loose ref, then packed-refs, and re-checks that the
// loose ref is still absent after a packed read.
func resolveHead(gitDir, commonDir, format string, prev headStamps, prevHead string) (string, headStamps, error) {
	headPath := filepath.Join(gitDir, "HEAD")
	if prev.valid && !prev.racy {
		same, err := sameStamps(headPath, commonDir, prev)
		if err != nil {
			return "", headStamps{}, err
		}
		if same {
			return prevHead, prev, nil
		}
	}

	start := time.Now().UnixNano()
	out := headStamps{valid: true}
	data, stamp, err := readRefFile(headPath, headFileMaxBytes, fallbackHeadMalformed)
	if err != nil {
		return "", headStamps{}, err
	}
	if !stamp.exists {
		return "", headStamps{}, headFail(fallbackHeadMissing)
	}
	out.head = stamp
	line, ok := strings.CutSuffix(string(data), "\n")
	if !ok || strings.ContainsAny(line, "\n\r") {
		return "", headStamps{}, headFail(fallbackHeadMalformed)
	}
	target, symbolic := strings.CutPrefix(line, "ref: ")
	if !symbolic {
		if !validOID(line, format) {
			return "", headStamps{}, headFail(fallbackHeadMalformed)
		}
		out.racy = racyStamp(out.head, start)
		return line, out, nil
	}
	if target == "refs/heads/.invalid" {
		return "", headStamps{}, headFail(fallbackHeadReftable)
	}
	if !validBranchRef(target) {
		return "", headStamps{}, headFail(fallbackHeadRefTarget)
	}
	out.ref = target
	loosePath := filepath.Join(commonDir, filepath.FromSlash(target))

	data, out.loose, err = readRefFile(loosePath, headFileMaxBytes, fallbackHeadMalformed)
	if err != nil {
		return "", headStamps{}, err
	}
	if out.loose.exists {
		oid, err := parseLooseRef(data, format)
		if err != nil {
			return "", headStamps{}, err
		}
		out.racy = racyStamp(out.head, start) || racyStamp(out.loose, start)
		return oid, out, nil
	}

	data, out.packed, err = readRefFile(filepath.Join(commonDir, "packed-refs"), packedRefsMaxBytes, fallbackHeadPackedOversize)
	if err != nil {
		return "", headStamps{}, err
	}
	oid := ""
	if out.packed.exists {
		if oid, err = findPackedRef(data, target, format); err != nil {
			return "", headStamps{}, err
		}
	}
	// git writes packed-refs before deleting the loose copy, and a new
	// commit writes a loose ref: a loose ref appearing during the packed
	// read is a concurrent update, never a missing branch.
	again, err := strictStamp(loosePath, wsstate.Lstat)
	if err != nil {
		return "", headStamps{}, err
	}
	if again.exists {
		return "", headStamps{}, headFail(fallbackHeadRace)
	}
	out.racy = racyStamp(out.head, start) || racyStamp(out.packed, start)
	return oid, out, nil
}

// sameStamps compares the current lstat stamps with prev in resolution
// order and stops at the first file that decides the ref.
func sameStamps(headPath, commonDir string, prev headStamps) (bool, error) {
	st, err := strictStamp(headPath, wsstate.Lstat)
	if err != nil || st != prev.head {
		return false, err
	}
	if prev.ref == "" {
		return true, nil
	}
	loosePath := filepath.Join(commonDir, filepath.FromSlash(prev.ref))
	if !prev.loose.exists {
		return packedStampUnchanged(loosePath, commonDir, prev)
	}
	st, err = strictStamp(loosePath, wsstate.Lstat)
	return st == prev.loose, err
}

// packedStampUnchanged is the extra check for a ref that was packed or
// unborn when read (loose absent): packed-refs still carries prev's stamp,
// and the loose path is still absent afterwards, so a loose ref created
// while packed-refs was stamped is never mistaken for an unchanged ref.
// Including HEAD and index this costs four path stats on a stable hit.
func packedStampUnchanged(loosePath, commonDir string, prev headStamps) (bool, error) {
	st, err := strictStamp(filepath.Join(commonDir, "packed-refs"), wsstate.Lstat)
	if err != nil || st != prev.packed {
		return false, err
	}
	again, err := strictStamp(loosePath, wsstate.Lstat)
	if err != nil || again.exists {
		return false, err
	}
	return true, nil
}

// strictStamp stamps p with stat (wsstate.Stat or wsstate.Lstat). Only a not-exist
// error means absent; any other error, and with Lstat any non-regular file,
// falls back.
func strictStamp(p string, stat func(string) (os.FileInfo, error)) (fileStamp, error) {
	fi, err := stat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fileStamp{}, nil
		}
		return fileStamp{}, headFail(fallbackHeadStat)
	}
	if !fi.Mode().IsRegular() {
		return fileStamp{}, headFail(fallbackHeadNotRegular)
	}
	return fileStamp{modNs: fi.ModTime().UnixNano(), size: fi.Size(), exists: true}, nil
}

// readRefFile reads a regular, non-symlink file of at most limit bytes; a
// larger one falls back with the oversize reason. An absent file returns a
// zero stamp and no error. The stamp is the open
// file's, and it must equal the path's lstat stamp, so a file replaced
// between the two is reported as a race instead of being trusted.
func readRefFile(p string, limit int64, oversize string) ([]byte, fileStamp, error) {
	before, err := strictStamp(p, wsstate.Lstat)
	if err != nil || !before.exists {
		return nil, fileStamp{}, err
	}
	if before.size > limit {
		return nil, fileStamp{}, headFail(oversize)
	}
	f, err := wsstate.Open(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fileStamp{}, headFail(fallbackHeadRace)
		}
		return nil, fileStamp{}, headFail(fallbackHeadStat)
	}
	defer f.Close()
	wsstate.CountFileIO("stat")
	fi, err := f.Stat()
	if err != nil {
		return nil, fileStamp{}, headFail(fallbackHeadStat)
	}
	opened := fileStamp{modNs: fi.ModTime().UnixNano(), size: fi.Size(), exists: true}
	if !fi.Mode().IsRegular() || opened != before {
		return nil, fileStamp{}, headFail(fallbackHeadRace)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fileStamp{}, headFail(fallbackHeadStat)
	}
	if int64(len(data)) != opened.size {
		return nil, fileStamp{}, headFail(fallbackHeadRace)
	}
	return data, opened, nil
}

// racyStamp reports a present stamp modified within racyWindow of the
// wall-clock start of its read.
func racyStamp(st fileStamp, startNs int64) bool {
	return st.exists && st.modNs >= startNs-int64(racyWindow)
}

// parseLooseRef accepts exactly one object id and a newline.
func parseLooseRef(data []byte, format string) (string, error) {
	line, ok := bytes.CutSuffix(data, []byte("\n"))
	if bytes.HasPrefix(data, []byte("ref:")) {
		return "", headFail(fallbackHeadSymref)
	}
	if !ok || !validOID(string(line), format) {
		return "", headFail(fallbackHeadMalformed)
	}
	return string(line), nil
}

// findPackedRef returns ref's object id from a packed-refs file, or "" when
// it is not listed. Every line is validated: an optional "# pack-refs" header
// first, "<oid> <name>" records, and "^<oid>" peeled lines. Anything else, a
// missing final newline, or a duplicate record falls back.
func findPackedRef(data []byte, ref, format string) (string, error) {
	if len(data) > 0 && data[len(data)-1] != '\n' {
		return "", headFail(fallbackHeadMalformed)
	}
	oid := ""
	for i, rest := 0, data; len(rest) > 0; i++ {
		var line []byte
		line, rest, _ = bytes.Cut(rest, []byte("\n"))
		if i == 0 && bytes.HasPrefix(line, []byte("# pack-refs with:")) {
			continue
		}
		if peeled, ok := bytes.CutPrefix(line, []byte("^")); ok {
			if !validOID(string(peeled), format) {
				return "", headFail(fallbackHeadMalformed)
			}
			continue
		}
		id, name, ok := bytes.Cut(line, []byte(" "))
		if !ok || !validOID(string(id), format) || len(name) == 0 {
			return "", headFail(fallbackHeadMalformed)
		}
		if string(name) == ref {
			if oid != "" {
				return "", headFail(fallbackHeadMalformed)
			}
			oid = string(id)
		}
	}
	return oid, nil
}

// validBranchRef accepts refs/heads/<name> where name passes git's
// check-ref-format rules, plus the characters no Windows file name may hold,
// so the name maps to exactly one path under the common dir.
func validBranchRef(ref string) bool {
	name, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok || name == "" || len(ref) > 1024 || name == "@" ||
		strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.HasSuffix(name, ".") {
		return false
	}
	for _, comp := range strings.Split(name, "/") {
		if comp == "" || comp[0] == '.' || strings.HasSuffix(comp, ".lock") {
			return false
		}
	}
	for i := 0; i < len(name); i++ {
		if c := name[i]; c < 0x20 || c == 0x7f || strings.IndexByte(" ~^:?*[\\\"<>|", c) >= 0 {
			return false
		}
	}
	return true
}
