package wsledger

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"time"
)

// refresh re-reads the journal and every local ledger ref, parses what
// moved, checks new signatures, and rebuilds the view. What did not move
// since the last refresh is not read again (stamp.go).
func (l *Ledger) refresh(ctx context.Context) error {
	var err error
	ctx, err = registrationStage(ctx, "history_verify")
	if err != nil {
		return err
	}
	now := time.Now()
	refsAt, journalAt := "", fileStamp(l.journal.path, now)
	if ctx.Value(refSnapshotKey{}) == nil {
		refsAt = refsStamp(l.git.dir, now)
	}
	if refsAt != "" && journalAt != "" && refsAt == l.refsAt && journalAt == l.journalAt {
		// Nothing a refresh reads moved since the last one, so the state
		// is what that one left.
		return nil
	}
	l.refsAt, l.journalAt = "", ""
	if err := l.journal.reload(); err != nil {
		return err
	}
	refs, err := l.listRefsAt(ctx, refsAt, refPrefix)
	if err != nil {
		return err
	}
	gOID, ok := refs[genesisRef]
	if !ok {
		return ErrNoStore
	}
	if l.genesis == nil || l.genesis.oid != gOID {
		g, err := loadGenesis(ctx, l.git, gOID)
		if err != nil {
			return err
		}
		l.genesis = g
		l.bindVeto()
	}
	if err := l.refreshHistory(ctx, refs); err != nil {
		return err
	}
	if err := l.loadAttachRefs(ctx, refsAt); err != nil {
		return err
	}
	ctx, err = registrationStage(ctx, "sig_verify")
	if err != nil {
		return err
	}
	if err := l.checkSignatures(ctx); err != nil {
		return fmt.Errorf("ledger: read signatures: %w", err)
	}
	l.committedMax = l.ownSeqThrough("")
	l.rebuild()
	l.evalAttach()
	l.refsAt, l.journalAt = refsAt, journalAt
	return nil
}

// ownSeqThrough is the highest seq of this clone's ref that is inside
// causality, counted the way the envelope pass of verification counts it
// (well-formed commit, own stream, good signature, continuous seq), through
// the commit stop ("" = the tip). A writer's next seq follows it, so an
// event broken on its ref never drags the next valid one into a gap.
func (l *Ledger) ownSeqThrough(stop string) int {
	st := l.refs[l.ownRef()]
	if st == nil {
		return 0
	}
	expected := 1
	for _, c := range st.commits {
		info := l.sigCache[c.OID]
		if c.Bad == "" && c.Stream == st.owner && info.state == sigGood && info.fp != "" {
			for _, ln := range c.Lines {
				if ln.Bad == "" && ln.Seq == expected {
					expected++
				}
			}
		}
		if c.OID == stop {
			break
		}
	}
	return expected - 1
}

// checkSignatures verifies, through git, every commit not yet in the cache.
// Results are a pure function of the commit, so the cache never goes stale.
func (l *Ledger) checkSignatures(ctx context.Context) error {
	var oids []string
	want := map[string]bool{}
	need := func(c *commitRec) {
		if _, ok := l.sigCache[c.OID]; !ok && !want[c.OID] && oidRe.MatchString(c.OID) {
			want[c.OID] = true
			oids = append(oids, c.OID)
		}
	}
	list := l.refCommitList()
	for _, r := range list {
		for _, c := range r.Commits {
			need(c)
		}
	}
	for _, c := range l.claims {
		need(c)
	}
	for _, oid := range l.attachCommitOIDs() {
		need(&commitRec{OID: oid})
	}
	if len(oids) == 0 {
		return nil
	}
	allowed := allowedSigners(l.genesis.roles, list, l.claims)
	digest := canonicalSignersDigest(allowed)
	path := filepath.Join(l.opts.Dir, sigCacheFile)
	if l.sigDisk == nil || l.sigDiskDigest != digest {
		l.sigDisk, l.sigDiskStale = loadSigCache(path, digest)
		l.sigDiskDigest = digest
	}
	misses := oids[:0]
	for _, oid := range oids {
		if info, ok := l.sigDisk[oid]; ok {
			l.sigCache[oid] = info
		} else {
			misses = append(misses, oid)
		}
	}
	if len(misses) == 0 {
		return nil
	}
	res, err := l.git.verifySigs(ctx, misses, allowed)
	if err != nil {
		return err
	}
	newEntries := map[string]sigInfo{}
	for oid, info := range res {
		l.sigCache[oid] = info
		if persistableSig(info) {
			newEntries[oid] = info
			l.sigDisk[oid] = info
		}
	}
	if len(newEntries) > 0 {
		// This cache is best effort: a failed write never fails refresh.
		if l.sigDiskStale > 0 && l.sigDiskStale > len(l.sigDisk) {
			if compactSigCache(path, digest, l.sigDisk) == nil {
				l.sigDiskStale = 0
			}
		} else {
			_ = appendSigCache(path, digest, newEntries)
		}
	}
	return nil
}

func (l *Ledger) applySig(c *commitRec) {
	if info, ok := l.sigCache[c.OID]; ok {
		c.Sig, c.FP = info.state, info.fp
	}
}

// rebuild recomputes the view from the parsed refs plus the open batch, and
// stamps a new generation on every event that is new or changed.
func (l *Ledger) rebuild() {
	in := &verifyInput{
		Roles:      l.genesis.roles,
		GenesisRaw: l.genesis.raw,
		Claims:     map[string]*commitRec{},
		Veto:       l.veto,
	}
	for m, c := range l.claims {
		l.applySig(c)
		in.Claims[m] = c
	}
	in.Refs = l.refCommitList()
	for _, r := range in.Refs {
		for _, c := range r.Commits {
			l.applySig(c)
		}
	}
	l.pendingCommit = nil
	if pend := l.journal.pending(l.committedMax); len(pend) > 0 {
		pc := &commitRec{Stream: l.stream, Seen: copySeen(l.journal.batchSeen), TS: pend[len(pend)-1].TS, Sig: sigGood, FP: l.fp, Pending: true}
		for _, e := range pend {
			pc.Lines = append(pc.Lines, lineRec{Seq: e.Seq, TS: e.TS, Type: e.Type, Origin: e.Origin, Payload: e.Payload})
		}
		l.pendingCommit = pc
		placed := false
		for i := range in.Refs {
			if in.Refs[i].Owner == l.stream {
				in.Refs[i].Commits = append(append([]*commitRec(nil), in.Refs[i].Commits...), pc)
				placed = true
			}
		}
		if !placed {
			in.Refs = append(in.Refs, refCommits{Owner: l.stream, Commits: []*commitRec{pc}})
			sort.Slice(in.Refs, func(i, j int) bool { return in.Refs[i].Owner < in.Refs[j].Owner })
		}
	}
	l.view = buildView(in)

	// An event can leave the view: a ref reset to a non-descendant, or the
	// old stream MoveToFreshClone retires. A cursor cannot report a removal,
	// so a caller that upserts by id would keep it; a new epoch makes the
	// next Events a full re-read.
	dropped := false
	for id := range l.marks {
		if l.view.byID[id] == nil {
			delete(l.marks, id)
			dropped = true
		}
	}
	if dropped {
		l.epoch = randomID()
	}

	next := l.gen + 1
	changed := false
	for _, n := range l.view.nodes {
		m, ok := l.marks[n.id]
		if ok && m.verdict == n.verdict && m.reason == n.reason && m.pending == n.commit.Pending {
			continue
		}
		if !ok && n.stream != l.stream {
			l.received++
		}
		l.marks[n.id] = mark{verdict: n.verdict, reason: n.reason, pending: n.commit.Pending, gen: next}
		changed = true
	}
	if changed {
		l.gen = next
	}
}
