package wsrationale

import (
	"bufio"
	"context"
	"io"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// scanTimeout bounds an individual rationale scan when the caller does not
// already enforce a tighter deadline.
var scanTimeout = 20 * time.Second

// scanCap bounds Git scans, including OID selection for cached pathspecs.
// Pathless cache hits use the source's own history window.
var scanCap = 20000

// commitSections are the two commit-body blocks whose bullets and paragraphs
// carry recorded rationale.
var commitSections = []struct {
	heading string
	prefix  string
}{
	{"## AI Context", "## "},
	{"## Ticket Updates", "## "},
}

// sentinel field/record separators, mirroring wsgit's use of control bytes that
// never appear in commit metadata. bodyEnd separates the formatted header+body
// from the --name-only path list that git appends after it.
const (
	recSep   = "\x1e"
	fieldSep = "\x1f"
	bodyEnd  = "\x1d"
)

func logFormat() string {
	return "--pretty=format:" + recSep + "%H" + fieldSep + "%P" + fieldSep + "%ad" + fieldSep + "%ct" + fieldSep + "%s" + fieldSep + "%b" + bodyEnd
}

// countParentOIDs converts git's %P parent list (space-separated OIDs,
// empty for a root commit) into a parent count.
func countParentOIDs(parents string) int {
	return len(strings.Fields(parents))
}

type rawCommit struct {
	hash          string
	date          string
	committerUnix int64
	parentCount   int
	subject       string
	body          string
	paths         []string
}

// scanCommits runs a bounded `git log` (optionally a pickaxe `-S` scan) and
// parses the sentinel stream into raw commits, newest first. truncated is true
// when history exceeds the scan cap.
func scanCommits(ctx context.Context, runner wsgit.Runner, root, pickaxe, since string, pathspecs []string) (commits []rawCommit, truncated bool, err error) {
	args, err := scanLogArgs([]string{"log", "--date=short", "--diff-merges=first-parent", "--name-only", logFormat()}, pickaxe, since, pathspecs)
	if err != nil {
		return nil, false, err
	}
	return runCommitStream(ctx, runner, root, scanCap, args...)
}

// scanCommitsQuery is scanCommits for the queryScan path: selection uses the
// one CommitQuery boundary's exact unix timestamp (never a date string git
// would re-resolve against a later wall clock) and the caller's cap snapshot.
func scanCommitsQuery(ctx context.Context, runner wsgit.Runner, root string, q CommitQuery, pathspecs []string, capN int) (commits []rawCommit, truncated bool, err error) {
	args, err := scanLogArgsQuery([]string{"log", "--date=short", "--diff-merges=first-parent", "--name-only", logFormat()}, "", q, pathspecs, capN)
	if err != nil {
		return nil, false, err
	}
	return runCommitStream(ctx, runner, root, capN, args...)
}

// scanLogArgs keeps selection identical for full payloads and OIDs alone.
func scanLogArgs(args []string, pickaxe, since string, pathspecs []string) ([]string, error) {
	sinceArg := ""
	if since != "" {
		date, parseErr := time.Parse("2006-01-02", since)
		if parseErr != nil {
			return nil, parseErr
		}
		sinceArg = "--since-as-filter=" + date.AddDate(0, 0, -7).Format("2006-01-02")
	}
	return scanLogArgsWith(args, pickaxe, sinceArg, pathspecs, scanCap)
}

// scanLogArgsQuery builds scan args from a CommitQuery boundary: git receives
// the exact unix timestamp as --since-as-filter=@<unix> +0000 (one raw-date
// argument; a bare "@<unix>" is re-resolved by approxidate, returning now
// for small values), so Git selection, a CommitSource's SinceUnix filtering,
// and the corpus-cache key all share the one boundary computed for this
// query. A negative boundary predates Git's unsigned timestamps, so the
// filter is omitted and every commit qualifies.
func scanLogArgsQuery(args []string, pickaxe string, q CommitQuery, pathspecs []string, capN int) ([]string, error) {
	sinceArg := ""
	if q.Since != "" && q.SinceUnix >= 0 {
		sinceArg = "--since-as-filter=@" + strconv.FormatInt(q.SinceUnix, 10) + " +0000"
	}
	return scanLogArgsWith(args, pickaxe, sinceArg, pathspecs, capN)
}

// scanLogArgsWith assembles the bounded log arguments. Both normal and
// pickaxe scans use the same seven-day cushion: git filters committer
// timestamps, while records expose author-local dates. This covers timezone
// offsets and minor date skew, not arbitrarily backdated commits.
// since-as-filter keeps walking past old intermediaries on non-monotonic
// history. Keep exact inclusive author-date filtering in assemble. Do not
// infer scan completeness from the oldest author date: git dates need not
// be monotonic.
func scanLogArgsWith(args []string, pickaxe, sinceArg string, pathspecs []string, capN int) ([]string, error) {
	args = append(args, "-n", strconv.Itoa(capN+1))
	if sinceArg != "" {
		args = append(args, sinceArg)
	}
	if pickaxe != "" {
		args = append(args, "-S"+pickaxe)
	}
	if len(pathspecs) > 0 {
		// Retain merges and all changed paths for record output and exclusion.
		args = append(args, "--full-history", "--full-diff", "--")
		args = append(args, pathspecs...)
	}
	return args, nil
}

// runCommitStream executes a sentinel-formatted git log command, streaming
// records incrementally when runner implements wsgit.StreamRunner and falling
// back to RunGit otherwise.
func runCommitStream(ctx context.Context, runner wsgit.Runner, root string, cap int, args ...string) ([]rawCommit, bool, error) {
	if sr, ok := runner.(wsgit.StreamRunner); ok {
		var commits []rawCommit
		var truncated bool
		err := sr.StreamGit(ctx, root, func(rd io.Reader) error {
			var parseErr error
			commits, truncated, parseErr = parseCommitStreamReader(rd, cap)
			return parseErr
		}, args...)
		if err != nil {
			return nil, false, err
		}
		return commits, truncated, nil
	}
	out, err := runner.RunGit(ctx, root, args...)
	if err != nil {
		return nil, false, err
	}
	commits := parseCommitStream(out)
	var truncated bool
	if cap > 0 && len(commits) > cap {
		commits = commits[:cap]
		truncated = true
	}
	return commits, truncated, nil
}

// parseCommitStreamReader parses a sentinel-delimited `git log --name-only`
// stream incrementally, stopping early with wsgit.ErrStopStream once more than
// cap valid commits are seen.
func parseCommitStreamReader(rd io.Reader, cap int) (commits []rawCommit, truncated bool, err error) {
	br := bufio.NewReaderSize(rd, 64<<10)
	for {
		raw, readErr := br.ReadBytes('\x1e')
		if readErr != nil && readErr != io.EOF {
			return nil, false, readErr
		}
		if len(raw) > 0 {
			if raw[len(raw)-1] == '\x1e' {
				raw = raw[:len(raw)-1]
			}
			if c, ok := parseCommitChunk(string(raw)); ok {
				if cap > 0 && len(commits) >= cap {
					return commits, true, wsgit.ErrStopStream
				}
				commits = append(commits, c)
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	return commits, false, nil
}

// parseCommitStream parses a sentinel-delimited `git log --name-only` stream.
func parseCommitStream(out []byte) []rawCommit {
	text := string(out)
	chunks := strings.Split(text, recSep)
	commits := make([]rawCommit, 0, len(chunks))
	for _, chunk := range chunks {
		if c, ok := parseCommitChunk(chunk); ok {
			commits = append(commits, c)
		}
	}
	return commits
}

// parseCommitChunk parses one sentinel-delimited commit record chunk.
func parseCommitChunk(chunk string) (rawCommit, bool) {
	if strings.TrimSpace(chunk) == "" {
		return rawCommit{}, false
	}
	header, rest, hasBodyEnd := strings.Cut(chunk, bodyEnd)
	fields := strings.SplitN(header, fieldSep, 6)
	if len(fields) < 6 {
		return rawCommit{}, false
	}
	c := rawCommit{
		hash:        strings.TrimSpace(fields[0]),
		parentCount: countParentOIDs(fields[1]),
		date:        strings.TrimSpace(fields[2]),
		subject:     strings.TrimSpace(fields[4]),
		body:        fields[5],
	}
	c.committerUnix, _ = strconv.ParseInt(strings.TrimSpace(fields[3]), 10, 64)
	if c.hash == "" {
		return rawCommit{}, false
	}
	if hasBodyEnd {
		for _, line := range strings.Split(rest, "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				c.paths = append(c.paths, line)
			}
		}
	}
	return c, true
}

// commitRecords turns one raw commit into its rationale records. The commit's
// stems (every ticket stem its whole body mentions) attach to each record in
// canonical priority order (see prioritizeStems).
func commitRecords(c rawCommit) []Record {
	b := newRecordBuilder()
	b.addCommit(c)
	return b.records()
}

// addCommit appends one commit's records and notes its paths for the tickets
// that it mentions. Everything retained in the records is detached from c.
func (b *recordBuilder) addCommit(c rawCommit) {
	body := stripTrailerBlock(c.body)
	donates := len(c.paths) > 0 && len(c.paths) <= highFanoutPaths
	hasSection := false
	for _, sec := range commitSections {
		hasSection = hasSection || strings.Contains(body, sec.heading)
	}
	if !donates && !hasSection {
		return
	}
	stems := extractStems(body)
	if donates {
		for _, stem := range stems {
			b.donors[stem] = append(b.donors[stem], c.paths)
		}
		// Trailers are no rationale, but a stem in them still links the paths.
		for _, stem := range extractStems(c.body[len(body):]) {
			if !slices.Contains(stems, stem) {
				b.donors[stem] = append(b.donors[stem], c.paths)
			}
		}
	}
	if !hasSection {
		return
	}

	b.lines.reset(body)
	var rec Record
	emit := func(text string) {
		if rec.Kind == "" { // the commit's first record
			rec = Record{
				Kind:          "commit",
				Hash:          strings.Clone(c.hash),
				ParentCount:   c.parentCount,
				Date:          b.strings.intern(sourceDate(c.date)),
				committerUnix: c.committerUnix,
				Subject:       strings.Clone(c.subject),
				Paths:         b.detach(c.paths),
			}
			if rec.Date == "" {
				rec.committerUnix = 0
			}
			if len(stems) > 1 {
				touched := map[string]bool{}
				for _, p := range c.paths {
					if stem := ticketDocStem(p); stem != "" {
						touched[stem] = true
					}
				}
				stems = prioritizeParsedStems(stems, &b.lines, touched)
			}
			rec.Stems = b.detach(stems)
		}
		rec.Text = text
		b.out.add(rec)
	}
	for _, sec := range commitSections {
		b.lines.eachSection(exactOrPrefixHeading(sec.heading), headingPrefixLevel(sec.prefix), func(_ string, lines []string) {
			b.split.each(lines, emit)
		})
	}
}

func ticketDocStem(p string) string {
	p = filepath.ToSlash(p)
	if strings.HasPrefix(p, "ai-docs/tickets/") && strings.HasSuffix(p, ".md") {
		return strings.TrimSuffix(path.Base(p), ".md")
	}
	return ""
}

// prioritizeStems orders a commit's stems for canonical primary-thread choice:
// stems whose ticket document the commit touches (a path under
// ai-docs/tickets/ named <stem>.md, the allPathsOwnTicketDoc test), then stems
// in first-mention order inside `## Ticket Updates`, then the remaining
// first-mention order. Touched-ticket-first keeps a related stem cited early
// in `## AI Context` from capturing the record.
func prioritizeStems(stems []string, body string, touched map[string]bool) []string {
	var lines parsedLines
	lines.reset(body)
	return prioritizeParsedStems(stems, &lines, touched)
}

func prioritizeParsedStems(stems []string, body *parsedLines, touched map[string]bool) []string {
	mentioned := make(map[string]bool, len(stems))
	for _, stem := range stems {
		mentioned[stem] = true
	}
	placed := make(map[string]bool, len(stems))
	out := make([]string, 0, len(stems))
	place := func(stem string) {
		if mentioned[stem] && !placed[stem] {
			placed[stem] = true
			out = append(out, stem)
		}
	}
	for _, stem := range stems {
		if touched[stem] {
			place(stem)
		}
	}
	if len(out) < len(stems) {
		body.eachSection(exactOrPrefixHeading("## Ticket Updates"), 2, func(_ string, lines []string) {
			for _, line := range lines { // a stem never spans lines
				for _, stem := range extractStems(line) {
					place(stem)
				}
			}
		})
	}
	for _, stem := range stems {
		place(stem)
	}
	return out
}
