package wsledger

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func randomID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// initClone settles the clone id: the fixed one, else the one kept in Dir,
// else a new random one written there.
func (l *Ledger) initClone() error {
	id := l.opts.CloneID
	l.cloneFile = id == ""
	if id == "" {
		path := filepath.Join(l.opts.Dir, "clone-id")
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			id = strings.TrimSpace(string(data))
			if !ValidID(id) {
				return fmt.Errorf("ledger: %s holds an invalid clone id", path)
			}
		case errors.Is(err, os.ErrNotExist):
			id = randomID()
			if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
				return err
			}
		default:
			return err
		}
	}
	l.clone = id
	l.stream = streamKey(l.member, id)
	// One journal per stream, so a store directory reused under another
	// member id or after MoveToFreshClone never mixes streams.
	l.journal = newJournal(filepath.Join(l.opts.Dir, "journal."+l.stream+".jsonl"))
	l.journalAt = "" // the new journal is unread: the next refresh reads it
	return nil
}

func (l *Ledger) ownRef() string { return memberRef(l.member, l.clone) }

func (l *Ledger) ownTip() string {
	if st := l.refs[l.ownRef()]; st != nil {
		return st.tip
	}
	return ""
}

func (l *Ledger) now() time.Time { return l.opts.Clock.Now().UTC() }

func (l *Ledger) writeGenesis(ctx context.Context) error {
	roles := Roles{
		Version: 1,
		Admins:  []string{l.member},
		Members: []RoleMember{{ID: l.member, Name: l.opts.Name, Keys: []string{l.pubKey}, Leads: json.RawMessage("[]")}},
	}
	data, err := json.MarshalIndent(roles, "", "  ")
	if err != nil {
		return err
	}
	blob, err := l.git.hashObject(ctx, "blob", append(data, '\n'))
	if err != nil {
		return err
	}
	tree, err := l.git.writeTree(ctx, []treeEntry{{mode: "100644", name: rolesFile, oid: blob}})
	if err != nil {
		return err
	}
	msg, _ := json.Marshal(map[string]any{"genesis": 1, "ts": l.now()})
	oid, err := l.git.commitTree(ctx, tree, "", msg, l.member, l.keyPath)
	if err != nil {
		return err
	}
	if err := l.git.updateRef(ctx, genesisRef, oid, ""); err != nil {
		if refs, lerr := l.git.listRefs(ctx, genesisRef); lerr == nil && refs[genesisRef] != "" {
			return ErrStoreExists
		}
		return err
	}
	return nil
}

// joinLocked writes this clone's member.join and the claim ref, claim
// first, unless the identity state already holds this key for the member.
// The creator writes both although genesis holds its key, so every member
// id, the creator's included, has a claim ref; its join is a valid no-op.
func (l *Ledger) joinLocked(ctx context.Context, creator bool) error {
	if !creator && l.view.holdsKey(l.member, l.fp) {
		return nil
	}
	for _, n := range l.view.streams[l.stream] {
		if n.typ() == TypeMemberJoin {
			return nil // joined before; Pending reports the outcome
		}
	}
	if len(l.journal.pending(l.committedMax)) > 0 {
		return errors.New("ledger: cannot join with pending writes")
	}
	tip := l.ownTip()
	if tip != "" {
		// A claim commit must be the first commit of its stream.
		return errors.New("ledger: this clone already has commits but no membership; join from a fresh store directory")
	}
	payload, _ := json.Marshal(JoinPayload{Member: l.member, Name: l.opts.Name, Key: l.pubKey})
	ev := journalEvent{Seq: max(l.journal.maxSeq(), l.committedMax) + 1, TS: l.now(), Type: TypeMemberJoin, Payload: payload}
	oid, err := l.writeEventCommit(ctx, tip, l.seenNow(), ev.TS, []journalEvent{ev})
	if err != nil {
		return err
	}
	if err := l.git.updateRef(ctx, claimRef(l.member), oid, ""); err != nil {
		refs, lerr := l.git.listRefs(ctx, claimRef(l.member))
		if lerr != nil {
			return lerr
		}
		switch cur := refs[claimRef(l.member)]; {
		case cur == "":
			return err
		case cur != oid:
			return ErrIDTaken
		}
	}
	if err := l.git.updateRef(ctx, l.ownRef(), oid, tip); err != nil {
		return err
	}
	ts := ev.TS
	if err := l.journal.write(journalRec{K: "ev", Seq: ev.Seq, TS: &ts, Type: ev.Type, Payload: ev.Payload}); err != nil {
		return err
	}
	return l.refresh(ctx)
}

// writeEventCommit appends events to the dated event file of parent's tree
// and writes one signed commit carrying the header.
func (l *Ledger) writeEventCommit(ctx context.Context, parent string, seen map[string]int, ts time.Time, events []journalEvent) (string, error) {
	if seen == nil {
		seen = map[string]int{}
	}
	hdr, err := json.Marshal(commitHeader{Stream: l.stream, Seen: seen, TS: ts.UTC()})
	if err != nil {
		return "", err
	}
	path := dayPath(ts)
	var content []byte
	base := ""
	if parent != "" {
		old, _, err := l.git.readBlob(ctx, parent+":"+path)
		if err != nil {
			return "", err
		}
		content = old
		if base, err = l.git.treeOf(ctx, parent); err != nil {
			return "", err
		}
	}
	for _, e := range events {
		line, err := encodeLine(e)
		if err != nil {
			return "", err
		}
		content = append(append(content, line...), '\n')
	}
	blob, err := l.git.hashObject(ctx, "blob", content)
	if err != nil {
		return "", err
	}
	tree, err := l.git.putPath(ctx, base, strings.Split(path, "/"), blob)
	if err != nil {
		return "", err
	}
	return l.git.commitTree(ctx, tree, parent, hdr, l.member, l.keyPath)
}

func copySeen(s map[string]int) map[string]int {
	out := make(map[string]int, len(s))
	for k, v := range s {
		out[k] = v
	}
	return out
}

func equalSeen(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// seenNow is the seen a commit written now records: for every other clone
// stream, the last seq of its prefix that is resolved (not waiting), so
// this clone's own events never wait on its own view.
func (l *Ledger) seenNow() map[string]int {
	out := map[string]int{}
	for s, h := range l.view.heads {
		if s != l.stream {
			out[s] = h
		}
	}
	return out
}

// batchSignable reports whether the open batch would verify if closed now:
// this clone's key is a live key of its member in the batch's causal past.
func (l *Ledger) batchSignable() bool {
	if l.pendingCommit == nil {
		return true
	}
	r, ok := l.view.commitRes[l.pendingCommit]
	return !ok || r.verdict == Valid
}

// closeBatch closes the open batch into one signed commit on this clone's
// own ref. When this clone's key is not live in the batch's causal past the
// batch stays open; once the current identity state holds the key, the
// batch takes the current seen first, so its commit verifies.
func (l *Ledger) closeBatch(ctx context.Context) (bool, error) {
	pend := l.journal.pending(l.committedMax)
	if len(pend) == 0 {
		return false, nil
	}
	if !l.batchSignable() {
		now := l.seenNow()
		if !l.view.holdsKey(l.member, l.fp) || equalSeen(now, l.journal.batchSeen) {
			return false, nil
		}
		if err := l.journal.write(journalRec{K: "open", Seen: now}); err != nil {
			return false, err
		}
		l.rebuild()
		if !l.batchSignable() {
			return false, nil
		}
	}
	if pend[0].Seq != l.committedMax+1 {
		return false, errJournalGap
	}
	// The attachment commit first, so the event commit never precedes the
	// blobs it names, locally or (one atomic push) on the remote.
	if err := l.commitAttachments(ctx, pend); err != nil {
		return false, err
	}
	tip := l.ownTip()
	oid, err := l.writeEventCommit(ctx, tip, l.journal.batchSeen, l.now(), pend)
	if err != nil {
		return false, err
	}
	if err := l.git.updateRef(ctx, l.ownRef(), oid, tip); err != nil {
		return false, err
	}
	return true, l.refresh(ctx)
}

// receiveClose closes the open batch when what this clone has received
// moved past the batch's seen, so every commit's seen stays exact.
func (l *Ledger) receiveClose(ctx context.Context) (bool, error) {
	if l.pendingCommit == nil || equalSeen(l.seenNow(), l.journal.batchSeen) {
		return false, nil
	}
	return l.closeBatch(ctx)
}

// checkNewEvents validates the shape of events the domain appends.
func checkNewEvents(events []NewEvent) error {
	for i, e := range events {
		if e.Type == "" {
			return fmt.Errorf("ledger: event %d: type required", i)
		}
		if e.Type == TypeMemberJoin {
			return fmt.Errorf("ledger: event %d: %s is written by Join", i, TypeMemberJoin)
		}
		if len(e.Payload) > 0 && !json.Valid(e.Payload) {
			return fmt.Errorf("ledger: event %d: payload is not valid JSON", i)
		}
	}
	return nil
}

// Append writes events durably to this clone's journal.
func (l *Ledger) Append(ctx context.Context, events []NewEvent) ([]EventID, error) {
	if err := checkNewEvents(events); err != nil {
		return nil, err
	}
	var ids []EventID
	err := l.withLock(ctx, func() error {
		if err := l.refresh(ctx); err != nil {
			return err
		}
		if _, err := l.receiveClose(ctx); err != nil {
			return err
		}
		var err error
		if ids, err = l.appendLocked(events, nil, nil); err != nil {
			return err
		}
		if l.hasRemote(ctx) {
			return l.extendDeadline(l.now())
		}
		return nil
	})
	return ids, err
}

// appendLocked journals events; att, when set, is recorded with the first
// of them (the batch commits as one, so the attachment commit covers all).
func (l *Ledger) appendLocked(events []NewEvent, of []int, att map[string]string) ([]EventID, error) {
	now := l.now()
	items := make([]journalEvent, len(events))
	for i, e := range events {
		items[i] = journalEvent{TS: now, Type: e.Type, Origin: e.Origin, Payload: e.Payload}
		if of != nil {
			items[i].Of = of[i]
		}
	}
	if len(att) > 0 && len(items) > 0 {
		items[0].Att = att
	}
	return l.appendEvents(items)
}

// appendEvents journals events under fresh seqs, keeping each one's ts,
// type, origin, payload, and re-issue mark.
func (l *Ledger) appendEvents(events []journalEvent) ([]EventID, error) {
	if len(events) == 0 {
		return nil, nil
	}
	var recs []journalRec
	if len(l.journal.pending(l.committedMax)) == 0 {
		recs = append(recs, journalRec{K: "open", Seen: l.seenNow()})
	}
	seq := max(l.journal.maxSeq(), l.committedMax)
	ids := make([]EventID, 0, len(events))
	for _, e := range events {
		seq++
		payload := e.Payload
		if len(payload) == 0 {
			payload = json.RawMessage("{}")
		}
		ts := e.TS
		recs = append(recs, journalRec{K: "ev", Seq: seq, TS: &ts, Type: e.Type, Origin: e.Origin, Payload: payload, Of: e.Of, Att: e.Att})
		ids = append(ids, EventID{Member: l.member, Clone: l.clone, Seq: seq})
	}
	if err := l.journal.write(recs...); err != nil {
		return nil, err
	}
	l.rebuild()
	return ids, nil
}

// reissue re-appends this clone's own events that a revocation of its old
// key cut, once the identity state holds the current key. Only events this
// clone's journal recorded are re-issued, never events found on its ref.
func (l *Ledger) reissue() (int, error) {
	if !l.view.holdsKey(l.member, l.fp) {
		return 0, nil
	}
	var events []NewEvent
	var of []int
	for _, n := range l.view.streams[l.stream] {
		if n.verdict != Ignored || n.typ() == TypeMemberJoin || l.journal.reissued[n.id.Seq] {
			continue
		}
		je, ok := l.journal.event(n.id.Seq)
		if !ok || je.Type != n.line.Type {
			continue
		}
		events = append(events, NewEvent{Type: je.Type, Origin: je.Origin, Payload: je.Payload})
		of = append(of, n.id.Seq)
	}
	if len(events) == 0 {
		return 0, nil
	}
	if _, err := l.appendLocked(events, of, nil); err != nil {
		return 0, err
	}
	return len(events), nil
}

// Sync is the apply path: close the open batch, push this clone's ref
// (fast-forward only), fetch, verify, and re-issue cut events. A failed
// sync leaves pending writes in place for the next attempt.
//
// It holds the network lock throughout and the store lock only for its
// local steps: a push sends the commits the step before it chose, and
// whatever any process appended or closed meanwhile is read again by the
// step that applies the fetch.
func (l *Ledger) Sync(ctx context.Context) (SyncReport, error) {
	var rep SyncReport
	err := l.withNet(ctx, func() error {
		step := l.stepper(ctx, &rep)
		defer l.noteUnpublishedStep(ctx, step)
		remote := false
		if err := step(func(ctx context.Context) error {
			if err := l.refresh(ctx); err != nil {
				return err
			}
			remote = l.hasRemote(ctx)
			closed, err := l.closeBatch(ctx)
			rep.Closed = closed
			if err != nil || remote {
				return err
			}
			// No remote: nothing is fetched, so the re-issue runs here.
			n, err := l.reissue()
			if err != nil {
				return err
			}
			rep.Reissued = n
			if n > 0 {
				closed, err = l.closeBatch(ctx)
				rep.Closed = rep.Closed || closed
			}
			return err
		}); err != nil || !remote {
			return err
		}
		for round := 1; ; round++ {
			pushed, err := l.pushAll(ctx, step)
			if err != nil {
				return err
			}
			rep.Pushed = rep.Pushed || pushed
			// A wiki the remote refuses does not stop the ledger's own
			// fetch; it is reported (noteUnpublished) until a push lands.
			if _, err := l.pushLocalWikis(ctx, step); err != nil {
				return err
			}
			again := false
			if err := l.fetchRemote(ctx, step, func(ctx context.Context) error {
				if err := l.refresh(ctx); err != nil {
					return err
				}
				if round == 1 {
					n, err := l.reissue()
					if err != nil {
						return err
					}
					rep.Reissued = n
					if n > 0 {
						// A second round publishes the re-issued events.
						again = true
						closed, err := l.closeBatch(ctx)
						rep.Closed = rep.Closed || closed
						return err
					}
				}
				if l.pendingLocked().Count == 0 {
					return l.clearDeadline()
				}
				return nil
			}); err != nil || !again {
				return err
			}
		}
	})
	l.finishReport(&rep)
	return rep, err
}

// Fetch receives without pushing: fetch, verify, and close the open batch
// into a local commit when new events arrived. With no remote it verifies
// local refs. Like Sync, it holds the store lock only for its local steps.
func (l *Ledger) Fetch(ctx context.Context) (SyncReport, error) {
	return l.FetchWithTimeout(ctx, time.Minute, time.Minute)
}

// FetchWithTimeout gives network and local work independent budgets, both
// bounded by the caller's cancellation and deadline.
func (l *Ledger) FetchWithTimeout(parent context.Context, networkBudget, localBudget time.Duration) (SyncReport, error) {
	parent = context.WithValue(parent, phaseBudgetKey{}, budgets{networkBudget, localBudget})
	var rep SyncReport
	err := l.withNet(parent, func() error {
		remote := false
		local := func(stage string, f *fetched) error {
			ctx, cancel := context.WithTimeout(parent, localBudget)
			defer cancel()
			started := time.Now()
			err := l.gated(func() error {
				return l.withLock(ctx, func() error {
					defer func() { rep.Received += l.received }()
					var err error
					ctx, err = l.refSnapshot(ctx)
					if err != nil {
						return err
					}
					if f != nil {
						if err := l.absorbFetched(ctx, *f); err != nil {
							return err
						}
					}
					if err := l.refresh(ctx); err != nil {
						return err
					}
					remote = l.hasRemote(ctx)
					if f != nil || !remote {
						closed, err := l.receiveClose(ctx)
						rep.Closed = rep.Closed || closed
						if err != nil {
							return err
						}
					}
					l.noteUnpublished(ctx)
					return nil
				})
			})
			return stageError(stage, started, localBudget, err)
		}
		if err := local("fetch/prepare", nil); err != nil || !remote {
			return err
		}
		ctx, cancel := context.WithTimeout(parent, networkBudget)
		started := time.Now()
		f, err := l.fetchNetwork(ctx)
		cancel()
		if err != nil {
			return stageError("fetch/network", started, networkBudget, err)
		}
		return local("fetch/absorb", &f)
	})
	l.finishReport(&rep)
	return rep, err
}

// noteUnpublishedStep runs noteUnpublished as the last step of a Fetch or
// Sync, whatever the call's outcome. A step that cannot run (the gate
// refuses, ctx is over) leaves the warnings as they were.
func (l *Ledger) noteUnpublishedStep(ctx context.Context, step stepFn) {
	_ = step(func(ctx context.Context) error {
		l.noteUnpublished(ctx)
		return nil
	})
}

// Reload is Fetch without the network: it re-reads the store directory,
// which other processes sharing it move (another writer's Append or Sync on
// this clone's journal and ref, a Fetch that took remote refs), and closes
// the open batch into a local commit when new events arrived. An open
// Ledger reads only its own last refresh, so a long-lived reader calls
// Reload before reading what another process may have changed. It never
// waits for a fetch or push in flight: it sees the directory as the last
// completed step of one left it.
func (l *Ledger) Reload(ctx context.Context) (SyncReport, error) {
	var rep SyncReport
	err := l.withLock(ctx, func() error {
		defer func() { rep.Received = l.received }()
		if err := l.refresh(ctx); err != nil {
			return err
		}
		if l.hasRemote(ctx) {
			// Another process may have pushed this clone's ref; the refresh
			// just took the refs stamp, under the same lock.
			if err := l.loadKnownOwn(ctx, l.refsAt); err != nil {
				return err
			}
		}
		closed, err := l.receiveClose(ctx)
		rep.Closed = closed
		return err
	})
	l.finishReport(&rep)
	return rep, err
}

// finishReport fills what a report reads from the ledger once its call is
// over; Received is counted by the call's own steps.
func (l *Ledger) finishReport(rep *SyncReport) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rep.Warnings = append(append(append(rep.Warnings, l.remoteWarns...), l.badRefs...), l.attachWarns...)
	rep.Warnings = append(append(append(rep.Warnings, l.wikiWarns...), l.wikiPushWarns...), l.pendingWarns...)
	l.pendingWarns = nil
	rep.Pending = l.pendingLocked()
}

// Pending reports this clone's own writes not yet pushed.
func (l *Ledger) Pending() PendingReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pendingLocked()
}

func (l *Ledger) pendingLocked() PendingReport {
	var rep PendingReport
	if l.view == nil {
		return rep
	}
	pend := l.journal.pending(l.committedMax)
	rep.Uncommitted = len(pend)
	if l.remote == "" {
		rep.Count = len(pend)
		if len(pend) > 0 {
			rep.Oldest = pend[0].TS
		}
	} else {
		// Unpushed: every own event above what the remote is known to hold.
		known := l.knownOwnMaxSeq()
		for _, n := range l.view.streams[l.stream] {
			if n.id.Seq > known {
				rep.Count++
				if rep.Oldest.IsZero() || n.line.TS.Before(rep.Oldest) {
					rep.Oldest = n.line.TS
				}
			}
		}
		rep.ForeignAdvance = l.foreign
		if rep.Count > 0 {
			rep.PushDue = l.readPushState().Deadline
		}
	}
	rep.KeyNotRegistered = !l.view.holdsKey(l.member, l.fp)
	if c := l.claims[l.member]; c != nil {
		for _, n := range l.view.streams[l.stream] {
			if n.typ() == TypeMemberJoin && n.idp != nil && !claimMatches(c, n) && n.verdict == Flagged {
				rep.IDTaken = true
			}
		}
	}
	return rep
}

// Events returns the events new since after plus every event whose verdict
// changed since it, in display order.
func (l *Ledger) Events(after Cursor) ([]Event, Cursor) {
	l.mu.Lock()
	defer l.mu.Unlock()
	all := after.Epoch != l.epoch
	var out []Event
	for _, n := range l.view.nodes {
		if all || (n.state != stBroken && n.id.Seq > after.Watermark[n.stream]) || l.marks[n.id].gen > after.Gen {
			out = append(out, n.event())
		}
	}
	cur := Cursor{Watermark: map[string]int{}, Gen: l.gen, Epoch: l.epoch}
	for s, list := range l.view.streams {
		cur.Watermark[s] = len(list)
	}
	return out, cur
}

// Concurrent reports whether neither event is in the other's causal past.
func (l *Ledger) Concurrent(a, b EventID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	na, nb := l.view.byID[a], l.view.byID[b]
	if na == nil || nb == nil || na == nb || na.state != stResolved || nb.state != stResolved {
		return false
	}
	return !hb(na, nb) && !hb(nb, na)
}

// Identity returns the identity state folded from genesis and every valid
// identity event.
func (l *Ledger) Identity() IdentityState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.view.identity(l.genesis.raw)
}
