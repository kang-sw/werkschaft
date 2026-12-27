package wsrationale

import "context"

// testAssemble runs assemble on a background context for in-memory fixtures,
// where cancellation cannot occur; any error is a test-harness bug.
func testAssemble(records []Record, opts Options, since, until string) Result {
	res, err := assemble(context.Background(), records, opts, since, until)
	if err != nil {
		panic(err)
	}
	return res
}

// testBuildRecords runs buildRecords on a background context for in-memory
// fixtures; any error is a test-harness bug.
func testBuildRecords(commits []rawCommit, tickets []rawTicket) []Record {
	records, err := buildRecords(context.Background(), commits, tickets)
	if err != nil {
		panic(err)
	}
	return records
}

// lookup is lookupOrInflight for tests that only care about the entry.
func (c *CorpusCache) lookup(key corpusCacheKey) *corpusCacheEntry {
	entry, _ := c.lookupOrInflight(key)
	return entry
}

// buildCorpus reads in's tickets and builds its corpus, as a query that must
// build does, but without a build slot. If in has no ticketRoot, the tickets are
// those held in memory.
func buildCorpus(ctx context.Context, in corpusInputs, needStats, retain bool) (*corpusCacheEntry, error) {
	if in.ticketRoot != "" {
		tickets, err := in.readTickets(ctx)
		if err != nil {
			return nil, err
		}
		return buildCorpusParsed(ctx, in, tickets, needStats, retain)
	}
	p := newTicketBatcher(in.pathspecPrefixes, pathMatchedCommitStems(in.commits, in.pathspecPrefixes))
	for _, t := range in.tickets {
		if err := p.add(ticketStatusDir(t.status), t.status, t.stem+".md", t.stem, []byte(t.body)); err != nil {
			return nil, err
		}
	}
	return buildCorpusParsed(ctx, in, p.finish(), needStats, retain)
}

func ticketStatusDir(status string) string {
	for _, sd := range ticketStatusDirs {
		if sd.status == status {
			return sd.dir
		}
	}
	return status
}

// digestLiveTickets is digestTicketFiles over tickets held in memory.
func digestLiveTickets(ctx context.Context, files []liveTicketFile) (ticketDigestSummary, error) {
	if err := ctx.Err(); err != nil {
		return ticketDigestSummary{}, err
	}
	d := newDigestWriter(ticketDigestDomain)
	var totalBytes int64
	for _, f := range files {
		writeTicketDigestRecord(d, ticketStatusDir(f.status), f.status, f.stem+".md", f.stem, []byte(f.body))
		totalBytes += int64(len(f.body))
	}
	return ticketDigestSummary{
		digest:     finishTicketDigest(d, len(files), totalBytes),
		count:      len(files),
		totalBytes: totalBytes,
	}, nil
}
