package wsmailbox

import (
	"fmt"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Idle-churn baselines for the 261223 daemon mailbox/spawn/index ticket.
// The fixture is deliberately the pre-change surface (Store.LoadReply,
// Tx.Enqueue queue-only staging, diffQueues, state.reapReply) so the same
// benchmarks measure the narrow-accessor follow-up without editing them;
// later tests reuse idleChurnReplyFixture for the new bounded reads.
//
// Fixture shape: 2,000 reply entries. Every entry carries 4 contacts,
// except the target entry (idle1000) which carries the MaxContacts bound
// (20). Only the target has a queued envelope (1); no entry is expired
// relative to the fixture clock (all LastSeen are 1h old, far inside the
// 30-day ReplyRetention), so reapReply is the no-expiry path.

const (
	idleChurnEntries      = 2000
	idleChurnContactsEach = 4
	idleChurnTargetEntry  = "idle1000"
	idleChurnProbeFrom    = "id:idle0001"
	idleChurnProbeContent = "idle churn probe"
	idleChurnProbeSentAt  = "2026-12-23T10:00:00Z"
)

var idleChurnNow = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

// buildIdleChurnReplyStore returns a fresh registry with the shape above.
func buildIdleChurnReplyStore(now time.Time) ReplyStore {
	entries := make(map[string]ReplyEntry, idleChurnEntries)
	for i := range idleChurnEntries {
		id := fmt.Sprintf("idle%04d", i)
		contactCount := idleChurnContactsEach
		if id == idleChurnTargetEntry {
			contactCount = MaxContacts
		}
		contacts := make(map[string]Contact, contactCount)
		for j := range contactCount {
			contacts[fmt.Sprintf("id:peer%04d-%d", i, j)] = Contact{
				LastExchange: now.Add(-time.Duration(j+1) * time.Hour).Format(time.RFC3339),
				Harness:      "pi",
				Cwd:          "/work/project/agents-plugin-tool/internal/wsmailbox",
			}
		}
		entries[id] = ReplyEntry{
			LastSeen: now.Add(-time.Hour).Format(time.RFC3339),
			Harness:  "pi",
			Cwd:      "/work/project/agents-plugin-tool/internal/wsmailbox",
			Contacts: contacts,
		}
	}
	queues := map[string][]Envelope{
		idleChurnTargetEntry: {{From: idleChurnProbeFrom, Content: "queued before baseline", SentAt: idleChurnProbeSentAt}},
	}
	return ReplyStore{SchemaVersion: schemaVersion, Entries: entries, Queues: queues}
}

// idleChurnReplyFixture is a persistent in-memory store preloaded with
// the fixture registry. The ring only exists so the real Store paths run;
// benchmarks never commit to it (queue staging and delta benchmarks work
// on transaction/message values in memory).
type idleChurnReplyFixture struct {
	store      Store
	persistent *Persistent
	instance   *instance
	target     string
	now        time.Time
	reply      ReplyStore
	env        Envelope
}

func newIdleChurnReplyFixture(tb testing.TB) *idleChurnReplyFixture {
	tb.Helper()
	paths := Paths{
		Config: wsconfig.Options{ConfigHome: tb.TempDir()},
		State:  wsstate.Options{CacheHome: tb.TempDir()},
	}
	pers, err := OpenPersistent(paths)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = pers.Close() })

	reply := buildIdleChurnReplyStore(idleChurnNow)
	in := pers.in
	in.mu.Lock()
	in.st.Reply = reply
	in.mu.Unlock()

	return &idleChurnReplyFixture{
		store:      paths.Store(),
		persistent: pers,
		instance:   in,
		target:     idleChurnTargetEntry,
		now:        idleChurnNow,
		reply:      reply,
		env: Envelope{
			From:    idleChurnProbeFrom,
			Content: idleChurnProbeContent,
			SentAt:  idleChurnProbeSentAt,
		},
	}
}

// BenchmarkIdleReplyLoadFull is the pre-change baseline: Store.LoadReply
// deep-clones the whole 2,000-entry registry (every Contacts map included).
func BenchmarkIdleReplyLoadFull(b *testing.B) {
	fx := newIdleChurnReplyFixture(b)
	var sink ReplyStore
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out, err := fx.store.LoadReply()
		if err != nil {
			b.Fatal(err)
		}
		sink = out
	}
	if len(sink.Entries) != idleChurnEntries {
		b.Fatalf("LoadReply entries = %d, want %d", len(sink.Entries), idleChurnEntries)
	}
}

// BenchmarkIdleReplyLoadEntry is the bounded successor measured on the
// same 2,000-entry fixture: one entry clone plus its queue length.
func BenchmarkIdleReplyLoadEntry(b *testing.B) {
	fx := newIdleChurnReplyFixture(b)
	var sink ReplyEntry
	var sinkLen int
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out, queueLen, err := fx.store.LoadReplyEntry(fx.target)
		if err != nil {
			b.Fatal(err)
		}
		sink, sinkLen = out, queueLen
	}
	if len(sink.Contacts) != MaxContacts || sinkLen != 1 {
		b.Fatalf("LoadReplyEntry contacts/queueLen = %d/%d, want %d/1", len(sink.Contacts), sinkLen, MaxContacts)
	}
}

// BenchmarkIdleReplyLoadEntryWithPeers is the peer-bounded successor on
// the same fixture: the target's MaxContacts id: contacts, each checked
// against the registry without cloning unrelated entries.
func BenchmarkIdleReplyLoadEntryWithPeers(b *testing.B) {
	fx := newIdleChurnReplyFixture(b)
	var sink ReplyEntry
	var sinkPeers map[string]ContactsPeerReply
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out, peers, err := fx.store.LoadReplyEntryWithPeers(fx.target)
		if err != nil {
			b.Fatal(err)
		}
		sink, sinkPeers = out, peers
	}
	if len(sink.Contacts) != MaxContacts || len(sinkPeers) != MaxContacts {
		b.Fatalf("LoadReplyEntryWithPeers contacts/peers = %d/%d, want %d", len(sink.Contacts), len(sinkPeers), MaxContacts)
	}
}

// BenchmarkIdleReplyTxQueueOnlyStage stages one reply-queue enqueue on a
// fresh transaction and discards it: no ring append, no commit. Pre-change
// this clones the full registry via Tx.queue -> Tx.Reply.
func BenchmarkIdleReplyTxQueueOnlyStage(b *testing.B) {
	fx := newIdleChurnReplyFixture(b)
	var sink *Tx
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tx := &Tx{in: fx.instance}
		if err := tx.Enqueue("", fx.target, fx.env, nil); err != nil {
			b.Fatal(err)
		}
		sink = tx
	}
	if sink == nil {
		b.Fatal("no transaction staged")
	}
}

// BenchmarkIdleReplyQueueDelta computes the queues-only delta for one
// appended envelope against the fixture's single queued entry, in memory.
func BenchmarkIdleReplyQueueDelta(b *testing.B) {
	fx := newIdleChurnReplyFixture(b)
	before := fx.reply.Queues
	after := copyQueues(before)
	after[fx.target] = append(after[fx.target], fx.env)
	var sink map[string]queueDelta
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sink = diffQueues(before, after)
	}
	if d, ok := sink[fx.target]; !ok || d.Drop != 0 || len(d.Add) != 1 {
		b.Fatalf("queue delta for %s = %+v (present %v), want one appended envelope", fx.target, d, ok)
	}
}

// BenchmarkIdleReplyReapNoExpiry is state.reapReply with no entry expired:
// pre-change it still clones the entire registry before discovering that.
func BenchmarkIdleReplyReapNoExpiry(b *testing.B) {
	st := state{Reply: buildIdleChurnReplyStore(idleChurnNow)}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		st.reapReply(idleChurnNow)
	}
	if len(st.Reply.Entries) != idleChurnEntries {
		b.Fatalf("entries after no-expiry reap = %d, want %d", len(st.Reply.Entries), idleChurnEntries)
	}
}
