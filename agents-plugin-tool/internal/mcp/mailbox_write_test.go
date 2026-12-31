package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type mailboxWriteTest struct {
	s     *Server
	store wsmailbox.Store
	key   string
	entry sessionEntry
	id    string
}

func newMailboxWriteTest(t *testing.T, named bool) *mailboxWriteTest {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	env := parallelMailboxEnv(t)
	if named {
		initGit(t, root)
		env = append(env, "WS_MAILBOX=alice@worktree")
	}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	persistent, err := wsmailbox.OpenPersistent(s.mailboxPaths())
	if err != nil {
		s.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.Close()
		if err := persistent.Close(); err != nil {
			t.Error(err)
		}
	})
	f := &mailboxWriteTest{s: s, store: s.mailboxPaths().Store(), key: "mailbox-write-test", entry: sessionEntry{root: root}}
	if named {
		f.key = mailboxLogin(t, s, 1, root)
		f.entry, _ = s.sessions.lookup(f.key)
	}
	f.id = s.mailboxReplyID(f.key)
	return f
}

func (f *mailboxWriteTest) update(t *testing.T, edit func(*wsmailbox.Tx) error) {
	t.Helper()
	if err := f.store.Update("write-test", edit); err != nil {
		t.Fatal(err)
	}
}

func (f *mailboxWriteTest) reply(t *testing.T) wsmailbox.ReplyStore {
	t.Helper()
	r, err := f.store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type mailboxWriteHold struct{ enqueued, removed int }

func (h *mailboxWriteHold) Enqueued()         { h.enqueued++ }
func (h *mailboxWriteHold) Removed()          { h.removed++ }
func (h *mailboxWriteHold) Held() bool        { return true }
func (h *mailboxWriteHold) HoldGroup() string { return "" }

type mailboxWriteClaimHook func(string, []wsmailbox.Envelope) error

func (h mailboxWriteClaimHook) Claimed(id string, mail []wsmailbox.Envelope) error {
	return h(id, mail)
}

func TestMailboxWriteQueueOnlyClaims(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second)
	setMailboxClock(t, at)
	f := newMailboxWriteTest(t, true)
	path, err := f.s.mailboxPaths().ForScope(wsmailbox.ScopeWorktree, f.entry.root)
	if err != nil {
		t.Fatal(err)
	}
	stamp := at.Format(time.RFC3339)
	named := wsmailbox.Envelope{Content: "named system", SentAt: stamp}
	prefix := wsmailbox.Envelope{Content: "recovered prefix", SentAt: stamp}
	held := wsmailbox.Envelope{Content: "held system", SentAt: stamp}
	wrapped, err := json.Marshal(prefix)
	if err != nil {
		t.Fatal(err)
	}
	hold := &mailboxWriteHold{}
	f.update(t, func(tx *wsmailbox.Tx) error {
		r := tx.Reply()
		r.Entries[f.id] = wsmailbox.ReplyEntry{LastSeen: stamp, Hidden: true,
			Contacts: map[string]wsmailbox.Contact{"id:old": {LastExchange: stamp}}}
		// These are legacy recovery envelopes, not addressable mail.
		r.Queues["_ws_migration_prefix:"+f.id] = []wsmailbox.Envelope{{Content: string(wrapped), UndeliveredNotified: true}}
		r.Queues["_ws_migration_admission:"+f.id] = []wsmailbox.Envelope{{Content: "orphan witness", UndeliveredNotified: true}}
		n, err := tx.Named(path)
		if err != nil {
			return err
		}
		p := n.Presence["alice"]
		p.LastSeen = at.Add(-time.Hour).Format(time.RFC3339)
		n.Presence["alice"] = p
		if err := tx.Enqueue(path, "alice", named, nil); err != nil {
			return err
		}
		return tx.Enqueue(path, "alice", held, hold)
	})
	before := f.reply(t).Entries
	var hooked []wsmailbox.Envelope
	f.s.remoteClaims = mailboxWriteClaimHook(func(id string, mail []wsmailbox.Envelope) error {
		// A read here also verifies that the hook runs after Store.Update unlocks.
		if _, err := f.store.LoadReply(); err != nil {
			return err
		}
		if id != f.id {
			return fmt.Errorf("claim hook id = %q", id)
		}
		hooked = append(hooked, mail...)
		return nil
	})
	var historyNames []string
	for _, tc := range []struct {
		automatic bool
		want      []wsmailbox.Envelope
	}{
		{true, []wsmailbox.Envelope{named, prefix}},
		{true, nil}, // Only held mail remains: a real empty automatic claim.
		{false, []wsmailbox.Envelope{held}},
		{false, nil},
	} {
		mail, history, keys, err := f.s.claimMail(f.key, f.entry, tc.automatic)
		if err != nil || !slices.Equal(mail, tc.want) || len(history) != len(mail) || len(keys) != len(mail) {
			t.Fatalf("claim automatic=%v: mail=%+v history=%+v keys=%v err=%v", tc.automatic, mail, history, keys, err)
		}
		for i, h := range history {
			if h.Direction != mailboxHistoryRecv || h.Body != mail[i].Content || h.Counterparty != mailboxSender(mail[i]) {
				t.Fatalf("history[%d] = %+v for %+v", i, h, mail[i])
			}
		}
		historyNames = append(historyNames, keys...)
	}
	if hold.enqueued != 1 || hold.removed != 1 || !slices.Equal(hooked, []wsmailbox.Envelope{held}) {
		t.Fatalf("hold=%+v explicit claim hook=%+v", hold, hooked)
	}
	after := f.reply(t)
	if !reflect.DeepEqual(after.Entries, before) || len(after.Queues) != 0 {
		t.Fatalf("queue-only claim changed entries or retained recovery queues: %+v", after)
	}
	n, err := f.store.Load(path)
	if err != nil || len(n.Queues) != 0 || n.Presence["alice"].LastSeen != stamp {
		t.Fatalf("named queues/presence: %+v, %v", n, err)
	}
	saved, err := f.store.History(f.key)
	if err != nil || len(saved) != len(historyNames) {
		t.Fatalf("saved history=%+v, %v", saved, err)
	}
	for _, h := range saved {
		when, ok := wsmailbox.HistoryTime(h.Name)
		index := slices.Index(historyNames, h.Name)
		if index < 0 || !ok || !when.Equal(at.Add(time.Duration(index)*time.Nanosecond)) {
			t.Fatalf("history stamp/name = %+v", h)
		}
	}
}

func TestMailboxWriteClaimExpiresNewlyEmptyCaller(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second)
	setMailboxClock(t, at)
	f := newMailboxWriteTest(t, false)
	stamp := at.Format(time.RFC3339)
	f.update(t, func(tx *wsmailbox.Tx) error {
		r := tx.Reply()
		r.Entries[f.id] = wsmailbox.ReplyEntry{LastSeen: at.Add(-wsmailbox.ReplyRetention - time.Hour).Format(time.RFC3339),
			Hidden: true, Contacts: map[string]wsmailbox.Contact{"id:old": {LastExchange: stamp}}}
		r.Entries["peer"] = wsmailbox.ReplyEntry{LastSeen: stamp, Harness: "pi", Cwd: "/peer"}
		return tx.Enqueue("", f.id, wsmailbox.Envelope{From: "id:peer", Content: "contact", SentAt: stamp}, nil)
	})
	// The caller is protected by its queue; the only expiry candidate is
	// fresh. Thus the committed global bound lies in the future at claim time.
	if err := f.store.ReapReply(at); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.reply(t).Entries[f.id]; !ok {
		t.Fatal("queued caller expired before the claim")
	}
	mail, _, _, err := f.s.claimMail(f.key, f.entry, false)
	if err != nil || len(mail) != 1 {
		t.Fatalf("claim=%+v, %v", mail, err)
	}
	r := f.reply(t)
	want := wsmailbox.ReplyEntry{LastSeen: stamp, Harness: f.s.currentHarness(), Cwd: f.entry.root,
		Contacts: map[string]wsmailbox.Contact{"id:peer": {LastExchange: stamp, Harness: "pi", Cwd: "/peer"}}}
	if !reflect.DeepEqual(r.Entries[f.id], want) || len(r.Queues) != 0 {
		t.Fatalf("recreated caller = %+v, want %+v; queues=%v", r.Entries[f.id], want, r.Queues)
	}
}

func TestMailboxWritePublicationClockAndPeerFilters(t *testing.T) {
	// Old records are fresh to the system/store clock but expired to the
	// publication clock, so using storeNow for publication gives wrong results.
	system := time.Now().UTC().Truncate(time.Second)
	at := system.Add(2 * wsmailbox.ReplyRetention)
	setMailboxClock(t, at)
	f := newMailboxWriteTest(t, false)
	stamp := at.Format(time.RFC3339)
	f.update(t, func(tx *wsmailbox.Tx) error {
		r := tx.Reply()
		for _, id := range []string{f.id, "expired"} {
			r.Entries[id] = wsmailbox.ReplyEntry{LastSeen: system.Format(time.RFC3339), Hidden: true,
				Harness: "stale", Contacts: map[string]wsmailbox.Contact{"id:old": {}}}
		}
		r.Entries["valid"] = wsmailbox.ReplyEntry{LastSeen: stamp, Harness: "pi", Cwd: "/valid"}
		r.Entries["hidden"] = wsmailbox.ReplyEntry{LastSeen: stamp, Hidden: true}
		return nil
	})
	if err := f.store.ReapReply(system); err != nil {
		t.Fatal(err)
	}
	_, err := f.s.publishReplyID(f.key, f.entry.root, "alice@worktree",
		mailboxContact{}, mailboxContact{Address: "id:" + f.id}, mailboxContact{Address: "alice@worktree"},
		mailboxContact{Address: "id:hidden"}, mailboxContact{Address: "id:expired"},
		mailboxContact{Address: "id:valid", Harness: "wrong", Cwd: "/wrong"})
	if err != nil {
		t.Fatal(err)
	}
	r := f.reply(t)
	want := wsmailbox.ReplyEntry{LastSeen: stamp, Harness: f.s.currentHarness(), Cwd: f.entry.root,
		Contacts: map[string]wsmailbox.Contact{
			"id:expired": {LastExchange: stamp},
			"id:valid":   {LastExchange: stamp, Harness: "pi", Cwd: "/valid"},
		}}
	if !reflect.DeepEqual(r.Entries[f.id], want) {
		t.Fatalf("published entry = %+v, want %+v", r.Entries[f.id], want)
	}
	if _, ok := r.Entries["expired"]; ok {
		t.Fatal("expired peer retained")
	}
}

func TestMailboxWritePeerExpiryUsesStagedQueueAndPublicationClock(t *testing.T) {
	system := time.Now().UTC().Truncate(time.Second)
	at := system.Add(2 * wsmailbox.ReplyRetention)
	setMailboxClock(t, at)
	f := newMailboxWriteTest(t, false)
	f.update(t, func(tx *wsmailbox.Tx) error {
		r := tx.Reply()
		r.Entries[f.id] = wsmailbox.ReplyEntry{LastSeen: at.Format(time.RFC3339)}
		r.Entries["peer"] = wsmailbox.ReplyEntry{LastSeen: system.Format(time.RFC3339), Hidden: true, Harness: "stale", Cwd: "/stale"}
		return tx.Enqueue("", "peer", wsmailbox.Envelope{Content: "protect old peer"}, nil)
	})
	if err := f.store.ReapReply(at); err != nil {
		t.Fatal(err)
	}
	// A fresh caller gives the global pass a future bound. Only ReplyPeer's
	// direct check can see that the staged claim makes the old peer expire.
	f.update(t, func(tx *wsmailbox.Tx) error {
		mail, err := tx.ClaimQueue("", "peer", false)
		if err != nil || len(mail) != 1 {
			return fmt.Errorf("peer claim=%+v, %v", mail, err)
		}
		f.s.publishReplyEntry(tx, f.key, f.entry.root, "", false, mailboxContact{Address: "id:peer"})
		return nil
	})
	r := f.reply(t)
	want := wsmailbox.Contact{LastExchange: at.Format(time.RFC3339)}
	if got, ok := r.Entries[f.id].Contacts["id:peer"]; !ok || got != want {
		t.Fatalf("expired peer contact=%+v, present=%v, want %+v", got, ok, want)
	}
	if _, ok := r.Entries["peer"]; ok || len(r.Queues) != 0 {
		t.Fatalf("expired peer/queue retained: %+v", r)
	}
}

func TestMailboxWriteSendPublishClaimParity(t *testing.T) {
	for _, op := range []string{"send", "publish", "claim"} {
		t.Run(op, func(t *testing.T) {
			at := time.Now().UTC().Truncate(time.Second)
			setMailboxClock(t, at)
			f := newMailboxWriteTest(t, false)
			stamp := at.Format(time.RFC3339)
			prior := wsmailbox.Contact{LastExchange: at.Add(-time.Hour).Format(time.RFC3339)}
			f.update(t, func(tx *wsmailbox.Tx) error {
				r := tx.Reply()
				r.Entries[f.id] = wsmailbox.ReplyEntry{LastSeen: stamp, Hidden: true,
					Harness: "retained", Contacts: map[string]wsmailbox.Contact{"id:prior": prior}}
				r.Entries["peer"] = wsmailbox.ReplyEntry{LastSeen: stamp, Harness: "pi", Cwd: "/peer"}
				if op == "claim" {
					return tx.Enqueue("", f.id, wsmailbox.Envelope{ReplyTo: "id:peer", Content: "body", SentAt: stamp}, nil)
				}
				return nil
			})
			before := f.reply(t).Entries["peer"]
			switch op {
			case "send":
				d, err := f.s.deliverMailboxCopy(f.key, f.entry, mailboxSendIdentity{},
					wsmailbox.Address{Kind: wsmailbox.AddressReplyID, ReplyID: "peer"}, "body", stamp)
				if err != nil || d.targetReplyID != "peer" || len(d.historyNames) != 1 {
					t.Fatalf("send=%+v, %v", d, err)
				}
			case "publish":
				if _, err := f.s.publishReplyID(f.key, f.entry.root, "", mailboxContact{Address: "id:peer"}); err != nil {
					t.Fatal(err)
				}
			case "claim":
				mail, _, _, err := f.s.claimMail(f.key, f.entry, false)
				if err != nil || len(mail) != 1 || mail[0].Content != "body" {
					t.Fatalf("claim=%+v, %v", mail, err)
				}
			}
			r := f.reply(t)
			harness := f.s.currentHarness()
			if harness == "" {
				harness = "retained"
			}
			want := wsmailbox.ReplyEntry{LastSeen: stamp, Hidden: true, Harness: harness, Cwd: f.entry.root,
				Contacts: map[string]wsmailbox.Contact{"id:prior": prior, "id:peer": {LastExchange: stamp, Harness: "pi", Cwd: "/peer"}}}
			if !reflect.DeepEqual(r.Entries[f.id], want) || !reflect.DeepEqual(r.Entries["peer"], before) {
				t.Fatalf("%s caller=%+v, want %+v; peer=%+v", op, r.Entries[f.id], want, r.Entries["peer"])
			}
			if op == "send" {
				wantMail := wsmailbox.Envelope{ReplyTo: "id:" + f.id, Content: "body", SentAt: stamp}
				if !slices.Equal(r.Queues["peer"], []wsmailbox.Envelope{wantMail}) {
					t.Fatalf("sent mail = %+v, want %+v", r.Queues, wantMail)
				}
			} else if len(r.Queues) != 0 {
				t.Fatalf("%s retained queues: %+v", op, r.Queues)
			}
		})
	}
}

func TestMailboxWriteQueueOnlyAllocationScaling(t *testing.T) {
	setMailboxClock(t, time.Now().UTC().Truncate(time.Second))
	for _, senderless := range []bool{false, true} {
		t.Run(fmt.Sprintf("senderless=%v", senderless), func(t *testing.T) {
			var allocs []float64
			want := 0
			if senderless {
				want = 1
			}
			for _, n := range []int{0, 256} {
				f := newMailboxWriteTest(t, false)
				f.update(t, func(tx *wsmailbox.Tx) error {
					for i := range n {
						tx.Reply().Entries[fmt.Sprint(i)] = wsmailbox.ReplyEntry{LastSeen: mailboxNowString(),
							Contacts: map[string]wsmailbox.Contact{"id:one": {}, "id:two": {}}}
					}
					return nil
				})
				allocs = append(allocs, testing.AllocsPerRun(5, func() {
					if senderless {
						f.update(t, func(tx *wsmailbox.Tx) error {
							return tx.Enqueue("", f.id, wsmailbox.Envelope{Content: "system", SentAt: mailboxNowString()}, nil)
						})
					}
					mail, _, _, err := f.s.claimMail(f.key, f.entry, false)
					if err != nil || len(mail) != want {
						t.Fatalf("claim=%+v, %v", mail, err)
					}
				}))
			}
			// A deep clone adds at least one allocation per unrelated Contacts
			// map. Leave ample fixed overhead headroom without timing a host.
			if allocs[1] > allocs[0]+64 {
				t.Fatalf("unrelated registry entries scale allocations: N=0 %.0f, N=256 %.0f", allocs[0], allocs[1])
			}
		})
	}
}

func TestMailboxWriteConcurrentClaimSendPublish(t *testing.T) {
	setMailboxClock(t, time.Now().UTC().Truncate(time.Second))
	f := newMailboxWriteTest(t, false)
	wantContacts := map[string]bool{}
	for round := range 4 {
		incoming, outgoing, published := fmt.Sprintf("incoming%d", round), fmt.Sprintf("outgoing%d", round), fmt.Sprintf("published%d", round)
		for _, id := range []string{incoming, outgoing, published} {
			wantContacts["id:"+id] = true
		}
		hold := &mailboxWriteHold{}
		f.update(t, func(tx *wsmailbox.Tx) error {
			for i := range 2 {
				var h wsmailbox.QueueHold
				if i == 0 {
					h = hold
				}
				if err := tx.Enqueue("", f.id, wsmailbox.Envelope{From: "id:" + incoming,
					Content: fmt.Sprintf("%d/%d", round, i), SentAt: mailboxNowString()}, h); err != nil {
					return err
				}
			}
			return nil
		})
		start := make(chan struct{})
		var ready, done sync.WaitGroup
		ready.Add(4)
		done.Add(4)
		var claims [2][]wsmailbox.Envelope
		var errs [4]error
		for i := range 4 {
			go func() {
				defer done.Done()
				ready.Done()
				<-start
				switch i {
				case 0, 1:
					claims[i], _, _, errs[i] = f.s.claimMail(f.key, f.entry, i == 0)
				case 2:
					_, errs[i] = f.s.deliverMailboxCopy(f.key, f.entry, mailboxSendIdentity{},
						wsmailbox.Address{Kind: wsmailbox.AddressReplyID, ReplyID: outgoing}, "sent", mailboxNowString())
				case 3:
					_, errs[i] = f.s.publishReplyID(f.key, f.entry.root, "", mailboxContact{Address: "id:" + published})
				}
			}()
		}
		ready.Wait()
		close(start)
		done.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		got := map[string]int{}
		for _, batch := range claims {
			for _, mail := range batch {
				got[mail.Content]++
			}
		}
		if len(got) != 2 || got[fmt.Sprintf("%d/0", round)] != 1 || got[fmt.Sprintf("%d/1", round)] != 1 || hold.removed != 1 {
			t.Fatalf("round %d claims=%v hold=%+v", round, got, hold)
		}
	}
	r := f.reply(t)
	if len(r.Entries[f.id].Contacts) != len(wantContacts) || len(r.Queues[f.id]) != 0 {
		t.Fatalf("lost contacts or unclaimed mail: %+v", r)
	}
	for address := range wantContacts {
		if _, ok := r.Entries[f.id].Contacts[address]; !ok {
			t.Errorf("lost concurrent contact %s", address)
		}
	}
	for round := range 4 {
		if q := r.Queues[fmt.Sprintf("outgoing%d", round)]; len(q) != 1 || q[0].Content != "sent" {
			t.Errorf("round %d sent queue = %+v", round, q)
		}
	}
	history, err := f.store.History(f.key)
	if err != nil || len(history) != 12 { // Two received and one sent per round.
		t.Fatalf("concurrent history length=%d, %v", len(history), err)
	}
}
