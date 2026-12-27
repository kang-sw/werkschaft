package wsrationale

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// Commit is one immutable commit as the uncached pathless scan reads it:
// `git log --date=short --diff-merges=first-parent --name-only`. Every field
// is a pure function of the commit OID (given a fixed shallow boundary), so a
// cache may key it by Hash and share it across worktrees. Derived rationale
// (AI Context / Ticket Updates blocks, stems) is never part of it: queryScan
// derives those at read time with the running binary's parser.
type Commit struct {
	Hash string
	// ParentCount is the number of git parent OIDs (%P), including zero for roots.
	ParentCount int
	// Date is the author date in the author's zone, YYYY-MM-DD (%ad with
	// --date=short), exactly as the uncached scan records it.
	Date string
	// CommitterUnix is the committer timestamp in seconds since the epoch; git's
	// --since-as-filter compares it against the since boundary.
	CommitterUnix int64
	// CommitterTZ is the committer zone offset, for example "+0900".
	CommitterTZ string
	Subject     string
	Body        string
	// Paths is the first-parent changed path list in git's output order.
	Paths []string
}

// CommitQuery describes the pathless scan a CommitSource reproduces.
type CommitQuery struct {
	// Since is the YYYY-MM-DD bound the uncached scan received (before its
	// seven-day cushion); empty means full history.
	Since string
	// SinceUnix is the committer-timestamp boundary git applies for Since
	// (see SinceFilterUnix): a commit is selected when CommitterUnix >=
	// SinceUnix. Zero when Since is empty.
	SinceUnix int64
}

// CommitSet describes a pathless scan in rev-list order.
type CommitSet struct {
	Commits []Commit
	// TruncatedAt is the history window size before since filtering.
	// Zero means the source covered the entire history of HEAD.
	TruncatedAt int
}

// CommitSource supplies pathless history, optionally filtered by since.
// For literal pathspecs queryScan selects OIDs separately with Git.
type CommitSource interface {
	// Commits selects from root's HEAD in rev-list order. A source limited
	// to a recent window must report TruncatedAt even for filtered scans.
	// ok=false with a nil error means the source cannot serve now
	// (for example an incomplete cache). Any error or ok=false makes queryScan
	// answer through the bounded git scan instead, so a source failure never
	// fails the query. Implementations honor ctx and never wait on background
	// work.
	Commits(ctx context.Context, root string, q CommitQuery) (set CommitSet, ok bool, err error)
}

// oidCommitSource is an optional package-internal extension implemented by
// wsrationalecache's CommitSource so literal-pathspec queries load only the
// Git-selected OIDs from SQLite rather than materializing full HEAD history.
type oidCommitSource interface {
	CommitsByOIDs(ctx context.Context, root string, oids []string) (commits []Commit, ok bool, err error)
}

// CommitLogArgs returns git log arguments (without revisions or pathspecs)
// whose output ParseCommitLog reads into Commit values. Per-commit fields and
// path lists match the uncached scan's (--date=short,
// --diff-merges=first-parent, --name-only).
func CommitLogArgs() []string {
	return []string{
		"--date=short",
		"--diff-merges=first-parent",
		"--name-only",
		"--pretty=format:" + recSep + "%H" + fieldSep + "%P" + fieldSep + "%ad" + fieldSep + "%ct" + fieldSep + "%cI" + fieldSep + "%s" + fieldSep + "%b" + bodyEnd,
	}
}

// ParseCommitLog streams records produced by CommitLogArgs to fn. An error
// from fn (including wsgit.ErrStopStream) stops parsing and is returned.
func ParseCommitLog(rd io.Reader, fn func(Commit) error) error {
	br := bufio.NewReaderSize(rd, 64<<10)
	for {
		raw, readErr := br.ReadBytes('\x1e')
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
		if len(raw) > 0 {
			if raw[len(raw)-1] == '\x1e' {
				raw = raw[:len(raw)-1]
			}
			if c, ok := parseCommitLogChunk(string(raw)); ok {
				if err := fn(c); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
	}
}

func parseCommitLogChunk(chunk string) (Commit, bool) {
	if strings.TrimSpace(chunk) == "" {
		return Commit{}, false
	}
	header, rest, hasBodyEnd := strings.Cut(chunk, bodyEnd)
	fields := strings.SplitN(header, fieldSep, 7)
	if len(fields) < 7 {
		return Commit{}, false
	}
	c := Commit{
		Hash:        strings.TrimSpace(fields[0]),
		ParentCount: countParentOIDs(fields[1]),
		Date:        strings.TrimSpace(fields[2]),
		Subject:     strings.TrimSpace(fields[5]),
		Body:        fields[6],
	}
	if c.Hash == "" {
		return Commit{}, false
	}
	c.CommitterUnix, _ = strconv.ParseInt(strings.TrimSpace(fields[3]), 10, 64)
	c.CommitterTZ = isoZoneOffset(strings.TrimSpace(fields[4]))
	if hasBodyEnd {
		for _, line := range strings.Split(rest, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				c.Paths = append(c.Paths, line)
			}
		}
	}
	return c, true
}

// isoZoneOffset converts a strict ISO 8601 suffix ("+09:00" or "Z") to git's
// "+0900" form.
func isoZoneOffset(iso string) string {
	if strings.HasSuffix(iso, "Z") {
		return "+0000"
	}
	if len(iso) < 6 {
		return ""
	}
	tz := iso[len(iso)-6:]
	if (tz[0] != '+' && tz[0] != '-') || tz[3] != ':' {
		return ""
	}
	return tz[:3] + tz[4:]
}

// SinceFilterUnix returns the committer-timestamp boundary git applies to
// the uncached scan's cushion argument (`--since-as-filter` of since minus
// 7 days; queryScan passes the resolved boundary back to git as
// --since-as-filter=@<unix> so selection never re-resolves a date string);
// git selects a commit when its committer timestamp is >= the boundary.
// Git reads that bare date through approxidate, which starts from
// localtime(now), keeps now's time of day, and converts with mktime under
// now's tm_isdst, so the result is the cushion date at now's wall-clock
// time and now's UTC offset (not the date's own DST offset). now's location
// stands in for git's local zone; callers pass time.Now(). since must be
// YYYY-MM-DD.
func SinceFilterUnix(since string, now time.Time) (int64, error) {
	date, err := time.Parse("2006-01-02", since)
	if err != nil {
		return 0, err
	}
	cushion := date.AddDate(0, 0, -7)
	_, offset := now.Zone()
	zone := time.FixedZone("", offset)
	return time.Date(cushion.Year(), cushion.Month(), cushion.Day(), now.Hour(), now.Minute(), now.Second(), 0, zone).Unix(), nil
}

// commitQueryForScan resolves the one effective boundary for a queryScan:
// the CommitQuery handed to a CommitSource, the @<unix> argument handed to
// Git OID selection and the Git fallback, and the corpus-cache key all
// derive from this single value, computed once per query.
func commitQueryForScan(scanSince string) (CommitQuery, error) {
	if scanSince == "" {
		return CommitQuery{}, nil
	}
	boundary, err := SinceFilterUnix(scanSince, time.Now())
	if err != nil {
		return CommitQuery{}, err
	}
	return CommitQuery{Since: scanSince, SinceUnix: boundary}, nil
}

// sourceCommits returns a zero window on every miss so only the fallback
// scan can report truncation in that case.
func sourceCommits(ctx context.Context, src CommitSource, runner wsgit.Runner, root, since string, pathspecs []string) ([]rawCommit, int, bool) {
	q, err := commitQueryForScan(since)
	if err != nil {
		return nil, 0, false
	}
	return sourceCommitsQuery(ctx, src, runner, root, q, pathspecs, scanCap)
}

// sourceCommitsQuery is sourceCommits with the caller's already-resolved
// CommitQuery boundary and scan-cap snapshot.
func sourceCommitsQuery(ctx context.Context, src CommitSource, runner wsgit.Runner, root string, q CommitQuery, pathspecs []string, capN int) ([]rawCommit, int, bool) {
	if len(pathspecs) > 0 {
		if oidSrc, ok := src.(oidCommitSource); ok {
			return oidSourceCommits(ctx, oidSrc, runner, root, q, pathspecs, capN)
		}
	}
	set, ok, err := src.Commits(ctx, root, q)
	if err != nil || !ok {
		return nil, 0, false
	}
	if len(pathspecs) > 0 {
		// Even a window with no matches can hide older matching commits.
		if set.TruncatedAt != 0 || ctx.Err() != nil {
			return nil, 0, false
		}
		return selectPathCommitsQuery(ctx, runner, root, q, pathspecs, set.Commits, capN)
	}
	out := make([]rawCommit, len(set.Commits))
	for i, c := range set.Commits {
		if i%ctxCheckStride == 0 && ctx.Err() != nil {
			return nil, 0, false
		}
		out[i] = c.raw()
	}
	return out, set.TruncatedAt, true
}

// oidSourceCommits selects OIDs with Git first, like selectPathCommitsQuery,
// and then reads only those commits from src.
func oidSourceCommits(ctx context.Context, src oidCommitSource, runner wsgit.Runner, root string, q CommitQuery, pathspecs []string, capN int) ([]rawCommit, int, bool) {
	fields, ok := selectPathOIDs(ctx, runner, root, q, pathspecs, capN)
	if !ok {
		return nil, 0, false
	}
	if len(fields) == 0 {
		return nil, 0, true
	}
	oids := make([]string, len(fields))
	for i, oid := range fields {
		oids[i] = string(oid)
	}
	commits, ok, err := src.CommitsByOIDs(ctx, root, oids)
	if err != nil || !ok || len(commits) != len(oids) {
		return nil, 0, false
	}
	out := make([]rawCommit, len(commits))
	for i := range commits {
		if i%ctxCheckStride == 0 && ctx.Err() != nil {
			return nil, 0, false
		}
		if commits[i].Hash != oids[i] || commits[i].Date == "" {
			return nil, 0, false
		}
		out[i] = commits[i].raw()
	}
	if len(out) > capN {
		return out[:capN], capN, true
	}
	return out, 0, true
}

func (c Commit) raw() rawCommit {
	return rawCommit{hash: c.Hash, date: c.Date, committerUnix: c.CommitterUnix, parentCount: c.ParentCount, subject: c.Subject, body: c.Body, paths: c.Paths}
}

// Git can select a merge because of a secondary parent even when the
// cached first-parent diff omits the path. Keep Git's order and count the
// extra OID before any final glob filtering.
func selectPathCommits(ctx context.Context, runner wsgit.Runner, root, since string, pathspecs []string, commits []Commit) ([]rawCommit, int, bool) {
	q, err := commitQueryForScan(since)
	if err != nil {
		return nil, 0, false
	}
	return selectPathCommitsQuery(ctx, runner, root, q, pathspecs, commits, scanCap)
}

// selectPathOIDs lists the commits Git selects for pathspecs, newest first: at
// most capN+1 fixed-width OIDs, even for large commit bodies.
func selectPathOIDs(ctx context.Context, runner wsgit.Runner, root string, q CommitQuery, pathspecs []string, capN int) ([][]byte, bool) {
	args, err := scanLogArgsQuery([]string{"log", "--no-patch", "--format=%H"}, "", q, pathspecs, capN)
	if err != nil {
		return nil, false
	}
	data, err := runner.RunGit(ctx, root, args...)
	if err != nil || ctx.Err() != nil {
		return nil, false
	}
	oids := bytes.Fields(data)
	return oids, len(oids) <= capN+1
}

// selectPathCommitsQuery is selectPathCommits with the caller's resolved
// boundary and cap snapshot; Git OID selection uses the same @<unix>
// boundary as every other queryScan acquisition.
func selectPathCommitsQuery(ctx context.Context, runner wsgit.Runner, root string, q CommitQuery, pathspecs []string, commits []Commit, capN int) ([]rawCommit, int, bool) {
	oids, ok := selectPathOIDs(ctx, runner, root, q, pathspecs, capN)
	if !ok {
		return nil, 0, false
	}
	if len(oids) == 0 {
		return nil, 0, true
	}
	positions := make(map[string]int, len(oids))
	for i, oid := range oids {
		positions[string(oid)] = i
	}
	out := make([]rawCommit, len(oids))
	matched := 0
	for i := range commits {
		if i%ctxCheckStride == 0 && ctx.Err() != nil {
			return nil, 0, false
		}
		c := &commits[i]
		if pos, ok := positions[c.Hash]; ok {
			if out[pos].hash != "" || c.Date == "" {
				return nil, 0, false
			}
			out[pos] = c.raw()
			matched++
		}
	}
	if matched != len(oids) {
		// HEAD may have moved since the source read. Never serve a partial join.
		return nil, 0, false
	}
	if len(out) > capN {
		return out[:capN], capN, true
	}
	return out, 0, true
}
