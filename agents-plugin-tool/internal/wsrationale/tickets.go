package wsrationale

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unsafe"
)

// ticketStatusDirs enumerates every status directory a recorded decision may
// live under, including the archive statuses. The status field drops the dot.
var ticketStatusDirs = []struct {
	dir    string
	status string
}{
	{"idea", "idea"},
	{"todo", "todo"},
	{"ready", "ready"},
	{"wip", "wip"},
	{".done", "done"},
	{".dropped", "dropped"},
}

// ticketSections are the level-2 rationale sections, addressed by exact heading.
var ticketSections = []struct {
	heading string
	prefix  string
}{
	{"## Decisions", "## "},
	{"## Cross-Child Decisions", "## "},
	{"## Rejected Alternatives", "## "},
	{"## Open Questions", "## "},
	{"## Resolution", "## "},
	{"### Confirmed Decisions", "### "},
}

// isResultHeading matches a per-phase Result heading, such as
// `### Result (<hash>) - <date>`: the word Result, whatever follows it.
func isResultHeading(trimmed string) bool {
	rest, ok := strings.CutPrefix(trimmed, "### Result")
	return ok && (rest == "" || !(isASCIIAlnum(rest[0]) || rest[0] == '_'))
}

// dateInTextRE finds an ISO date inside a heading line.
var dateInTextRE = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)

// An embedded @ alone is common in filenames such as icon@2x.png.
var packageVersionRE = regexp.MustCompile(`[^/]@[~^v]?\d+(\.\d+)*(-[0-9A-Za-z.-]+)?(/|$)`)

type rawTicket struct {
	stem   string
	status string
	title  string
	body   string
	paths  []string
}

const ticketScanCtxStride = 64

// liveTicketFile is one ticket file exactly as read from disk: the listing
// entry (stem, status directory) plus the current bytes. Corpus builds stream
// the files instead (see walkTicketFiles). This form serves uncached scans and
// in-memory fixtures.
type liveTicketFile struct {
	stem   string
	status string
	body   string
}

// readTicketFiles returns each ticket's stem, status, and exact bytes, in the
// order and with the ctx checkpoints of walkTicketFiles. A missing board
// directory yields no files rather than an error.
func readTicketFiles(ctx context.Context, root string) ([]liveTicketFile, error) {
	var files []liveTicketFile
	err := walkTicketFiles(ctx, root, func(_, status, _, stem string, raw []byte) error {
		files = append(files, liveTicketFile{stem: stem, status: status, body: string(raw)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// parseLiveTickets turns live-read ticket files into rawTickets, extracting
// the title and body paths from the already-read bytes.
func parseLiveTickets(files []liveTicketFile) []rawTicket {
	tickets, _ := parseLiveTicketsCtx(context.Background(), files)
	return tickets
}

// parseLiveTicketsCtx is parseLiveTickets with cancellation checkpoints at
// the ticket-scan stride, so a canceled query stops instead of parsing the
// whole board.
func parseLiveTicketsCtx(ctx context.Context, files []liveTicketFile) ([]rawTicket, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var tickets []rawTicket
	for i, f := range files {
		if i%ticketScanCtxStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		tickets = append(tickets, rawTicket{
			stem:   f.stem,
			status: f.status,
			title:  ticketTitle(f.body),
			body:   f.body,
			paths:  ticketBodyPaths(f.body),
		})
	}
	return tickets, nil
}

// scanTickets walks every status directory under ai-docs/tickets and returns
// one rawTicket per file. A missing board directory yields no tickets rather
// than an error: a repository may simply have no tickets.
func scanTickets(ctx context.Context, root string) ([]rawTicket, error) {
	files, err := readTicketFiles(ctx, root)
	if err != nil {
		return nil, err
	}
	return parseLiveTicketsCtx(ctx, files)
}

// ticketTitle reads the frontmatter `title:` scalar, falling back to the empty
// string. A minimal parser suffices: only the top-level title scalar is needed.
func ticketTitle(body string) string {
	if !strings.HasPrefix(body, "---") {
		return ""
	}
	_, rest, more := strings.Cut(body, "\n")
	for more {
		var line string
		line, rest, more = strings.Cut(rest, "\n")
		if strings.TrimSpace(line) == "---" {
			break
		}
		if title, ok := strings.CutPrefix(line, "title:"); ok {
			return unquote(strings.TrimSpace(title))
		}
	}
	return ""
}

func unquote(v string) string {
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}

// ticketBodyPaths extracts the backticked tokens that look like file paths
// (contain `/` and end in a file extension), plus `path#L` references, with the
// `#L...` suffix stripped to the bare path for glob matching. Order preserved,
// deduped.
func ticketBodyPaths(body string) []string {
	return appendTicketBodyPaths(nil, body, map[string]bool{})
}

// appendTicketBodyPaths is ticketBodyPaths appending to dst. seen is an empty
// scratch set. Paths added to either one alias body.
func appendTicketBodyPaths(dst []string, body string, seen map[string]bool) []string {
	for {
		// A token is one or more characters between two backticks, so of
		// several backticks in a row the last one opens it.
		open := strings.IndexByte(body, '`')
		if open < 0 {
			return dst
		}
		body = body[open+1:]
		end := strings.IndexByte(body, '`')
		if end < 0 {
			return dst
		}
		if end == 0 {
			continue
		}
		p := strings.TrimSpace(body[:end])
		body = body[end+1:]
		p, _, _ = strings.Cut(p, "#L")
		if validTicketBodyPath(p) && !seen[p] {
			seen[p] = true
			dst = append(dst, p)
		}
	}
}

// hasFileExtension reports whether p ends in a dot and ASCII letters or
// digits, not all digits as in `track/0.56`.
func hasFileExtension(p string) bool {
	i := len(p)
	for i > 0 && isASCIIAlnum(p[i-1]) {
		i--
	}
	return i > 0 && i < len(p) && p[i-1] == '.' && !allDigits(p[i:])
}

// validTicketBodyPath rejects unambiguous non-path tokens (shell commands,
// flags, URLs, placeholders, glob/shell metacharacters, npm @version suffixes,
// and numeric-only version extensions) while keeping repo-relative paths and
// framework route segments like app/[id]/page.tsx or app/@modal/page.tsx.
func validTicketBodyPath(p string) bool {
	if !hasFileExtension(p) || !strings.Contains(p, "/") {
		return false
	}
	if strings.HasPrefix(p, "-") || strings.HasPrefix(p, "~") {
		return false
	}
	if strings.Contains(p, "://") {
		return false
	}
	if strings.IndexFunc(p, unicode.IsSpace) >= 0 {
		return false
	}
	if strings.ContainsAny(p, "<>=;|&'\"*?{}") {
		return false
	}
	return strings.IndexByte(p, '@') < 0 || !packageVersionRE.MatchString(p)
}

// stemDate converts a stem's leading YYMMDD to 20YY-MM-DD.
func stemDate(stem string) string {
	if len(stem) < 6 {
		return ""
	}
	d := stem[:6]
	return sourceDate("20" + d[0:2] + "-" + d[2:4] + "-" + d[4:6])
}

// addTicket appends one ticket's records, with the paths of the commits already
// added that mention the ticket. Nothing retained aliases t.
func (b *recordBuilder) addTicket(t rawTicket) {
	records := b.parseTicket(t)
	if len(records) == 0 {
		return
	}
	paths := b.ticketPaths(records[0].Stem, records[0].Paths)
	for _, rec := range records {
		rec.Paths = paths
		b.out.add(rec)
	}
}

// parseTicket returns one ticket's records, one per bullet or paragraph across
// every recognized section, in a slice valid until the next call. They carry
// the title as Subject, so that the ranking document is uniform with commits,
// and share t's own paths. Everything retained from t is detached, so t may
// alias a buffer that is reused afterwards.
func (b *recordBuilder) parseTicket(t rawTicket) []Record {
	b.ticketRecs = b.ticketRecs[:0]
	var rec Record
	emit := func(heading string, lines []string) {
		section, date := "", ""
		b.split.each(lines, func(text string) {
			if rec.Kind == "" { // the ticket's first record
				rec = Record{
					Kind:    "ticket",
					Stem:    b.strings.intern(t.stem),
					Status:  b.strings.intern(t.status),
					Subject: strings.Clone(t.title),
					Paths:   b.detach(t.paths),
				}
				rec.Stems = []string{rec.Stem}
			}
			if section == "" {
				section = b.strings.intern(strings.TrimSpace(strings.TrimLeft(heading, "#")))
				if date = dateInTextRE.FindString(heading); date != "" {
					date = sourceDate(date)
				} else {
					date = stemDate(t.stem)
				}
				date = b.strings.intern(date)
			}
			rec.Section, rec.Date, rec.Text = section, date, text
			b.ticketRecs = append(b.ticketRecs, rec)
		})
	}

	b.lines.reset(t.body)
	for _, s := range ticketSections {
		b.lines.eachSection(exactOrPrefixHeading(s.heading), headingPrefixLevel(s.prefix), emit)
	}
	// Every per-phase `### Result (<hash>) - <date>` heading is its own section.
	b.lines.eachSection(isResultHeading, 3, emit)
	return b.ticketRecs
}

// parsedTicket is one ticket reduced to its records. It owns all its strings.
type parsedTicket struct {
	stem    string
	paths   []string // the paths in the body, without those donated by commits
	records []Record
}

// parsedTicketBatch is what a corpus build needs of the live tickets, so that
// they can be read before the build slot is taken. digest covers every ticket
// file, in exactly the bytes behind tickets.
type parsedTicketBatch struct {
	digest   corpusDigest
	interner *stringInterner // owns the small strings of tickets
	tickets  []parsedTicket  // the selected tickets that have records
	records  int             // over all tickets
}

// ticketBatcher digests and parses tickets one at a time into a batch.
type ticketBatcher struct {
	prefixes   []string
	donorStems map[string]bool

	batch      parsedTicketBatch
	builder    *recordBuilder // only its parse scratch and interner are used
	digest     *digestWriter
	count      int
	totalBytes int64
}

func newTicketBatcher(prefixes []string, donorStems map[string]bool) *ticketBatcher {
	return &ticketBatcher{
		prefixes:   prefixes,
		donorStems: donorStems,
		builder:    newRecordBuilder(),
		digest:     newDigestWriter(ticketDigestDomain),
	}
}

// add takes one ticket file. raw may be reused after the call.
func (p *ticketBatcher) add(statusDir, status, name, stem string, raw []byte) error {
	writeTicketDigestRecord(p.digest, statusDir, status, name, stem, raw)
	p.count++
	p.totalBytes += int64(len(raw))

	// This view spares a copy of every ticket. It is sound because nothing
	// below keeps a reference to it.
	body := unsafe.String(unsafe.SliceData(raw), len(raw))
	b := p.builder
	b.paths = appendTicketBodyPaths(b.paths[:0], body, b.pathSet)
	clear(b.pathSet)
	paths := b.paths
	if len(paths) == 0 {
		paths = nil
	}
	if len(p.prefixes) > 0 && !p.donorStems[stem] && !anyPathUnder(p.prefixes, paths) {
		return nil
	}
	records := b.parseTicket(rawTicket{stem: stem, status: status, title: ticketTitle(body), body: body, paths: paths})
	if len(records) > 0 {
		p.batch.tickets = append(p.batch.tickets, parsedTicket{stem: records[0].Stem, paths: records[0].Paths, records: slices.Clone(records)})
		p.batch.records += len(records)
	}
	return nil
}

func (p *ticketBatcher) finish() *parsedTicketBatch {
	batch := p.batch // apart from the scratch, which must not stay reachable
	batch.interner = p.builder.strings
	batch.digest = finishTicketDigest(p.digest, p.count, p.totalBytes)
	return &batch
}

// readParsedTickets reads every live ticket file under root once, digests all of
// them and parses those that a query limited to prefixes can select: tickets
// with a matching body path and those in donorStems, see pathMatchedCommitStems.
// No prefixes means no limit. It returns no batch on a read error or once ctx
// has ended.
func readParsedTickets(ctx context.Context, root string, prefixes []string, donorStems map[string]bool) (*parsedTicketBatch, error) {
	p := newTicketBatcher(prefixes, donorStems)
	if err := walkTicketFiles(ctx, root, p.add); err != nil {
		return nil, err
	}
	return p.finish(), nil
}
