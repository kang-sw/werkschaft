package wsmailbox

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func sweepTestPaths(t *testing.T) Paths {
	t.Helper()
	return Paths{Config: wsconfig.Options{ConfigHome: filepath.Join(t.TempDir(), "config")}, State: wsstate.Options{CacheHome: filepath.Join(t.TempDir(), "cache")}}
}

func TestSweepUndelivered(t *testing.T) {
	for _, scope := range []string{"reply", "machine", "worktree", "clone"} {
		for _, senderKind := range []string{"reply", "named", "machine"} {
			t.Run(scope+"/"+senderKind, func(t *testing.T) {
				p := sweepTestPaths(t)
				reply, _ := p.ReplyRegistry()
				machine, _ := p.Machine()
				source, recipient := reply, "id:recipient"
				switch scope {
				case "machine":
					source, recipient = machine, "recipient@machine"
				case "worktree":
					source, recipient = filepath.Join(p.State.CacheHome, "proj", "deadbeef", "mailbox.json"), "recipient@worktree"
				case "clone":
					source, recipient = filepath.Join(p.State.CacheHome, "proj", "deadbeef", "shared", "mailbox.json"), "recipient@clone"
				}
				sender, destination, destName := "id:sender", reply, "sender"
				if senderKind == "machine" || (senderKind == "named" && scope == "reply") {
					sender, destination = "sender@machine", machine
				} else if senderKind == "named" {
					sender, destination = "sender@"+scope, source
				}
				sent := time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)
				msg := Envelope{Content: "first line\nsecond line", SentAt: sent.Format(time.RFC3339)}
				if senderKind == "reply" {
					msg.ReplyTo = sender
				} else {
					msg.From = sender
				}
				writeSweepQueue(t, p, source, source == reply, "recipient", []Envelope{msg, {Content: "system", SentAt: msg.SentAt}})
				for _, age := range []time.Duration{2 * time.Minute, 3 * time.Minute, 20 * time.Minute} {
					posted, err := p.SweepUndelivered(sent.Add(age), 3*time.Minute)
					want := 0
					if age == 3*time.Minute {
						want = 1
					}
					if err != nil || posted != want {
						t.Fatalf("age %v: posted %d, err %v", age, posted, err)
					}
				}
				queue := readSweepQueue(t, p, source, source == reply, "recipient")
				if len(queue) != 2 || !queue[0].UndeliveredNotified || queue[1].UndeliveredNotified {
					t.Fatalf("original mail changed or system mail marked: %+v", queue)
				}
				notices := readSweepQueue(t, p, destination, destination == reply, destName)
				if len(notices) != 1 || notices[0].From != "" || notices[0].ReplyTo != "" || notices[0].Label != SystemLabel {
					t.Fatalf("notices: %+v", notices)
				}
				text := notices[0].Content
				for _, part := range []string{recipient, msg.SentAt, "first line", "may still be read", "may have exited"} {
					if !strings.Contains(text, part) {
						t.Fatalf("notice missing %q: %s", part, text)
					}
				}
				if strings.Contains(text, "second line") {
					t.Fatalf("notice contains more than first line: %s", text)
				}
				// A late claim removes the original without a follow-up notice.
				writeSweepQueue(t, p, source, source == reply, "recipient", nil)
				if posted, err := p.SweepUndelivered(sent.Add(time.Hour), 3*time.Minute); err != nil || posted != 0 {
					t.Fatalf("late read: %d, %v", posted, err)
				}
			})
		}
	}
}

func TestSweepUndeliveredSkipsRemotePeers(t *testing.T) {
	for _, scope := range []string{"reply", "machine", "worktree", "clone"} {
		for _, field := range []string{"from", "reply_to"} {
			t.Run(scope+"/"+field, func(t *testing.T) {
				p := sweepTestPaths(t)
				sweep, err := NewUndeliveredSweep(p)
				if err != nil {
					t.Fatal(err)
				}
				cache, err := wsstate.CacheRoot(p.State)
				if err != nil {
					t.Fatal(err)
				}
				reply, _ := p.ReplyRegistry()
				source := reply
				switch scope {
				case "machine":
					source, _ = p.Machine()
				case "worktree":
					source = filepath.Join(cache, "proj", "deadbeef", "mailbox.json")
				case "clone":
					source = filepath.Join(cache, "proj", "deadbeef", "shared", "mailbox.json")
				}
				sent := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
				remote := Envelope{Content: "unread remote mail", SentAt: sent.Format(time.RFC3339)}
				if field == "from" {
					remote.From = "id:remote-abcdefgh"
				} else {
					remote.ReplyTo = "id:remote-abcdefgh"
				}
				local := Envelope{ReplyTo: "id:sender", Content: "unread local mail", SentAt: remote.SentAt}
				writeSweepQueue(t, p, source, source == reply, "recipient", []Envelope{remote, local})
				target, ok := sweep.Target(source)
				if !ok {
					t.Fatal("source outside sweep")
				}
				for i, want := range []int{1, 0} {
					posted, next, err := sweep.Sweep(target, sent.Add(time.Duration(i+1)*time.Hour), 3*time.Minute)
					if err != nil || posted != want || !next.IsZero() {
						t.Fatalf("sweep %d: posted=%d next=%v err=%v", i, posted, next, err)
					}
				}
				queue := readSweepQueue(t, p, source, source == reply, "recipient")
				if len(queue) != 2 || queue[0] != remote || !queue[1].UndeliveredNotified {
					t.Fatalf("remote changed or local unmarked: %+v", queue)
				}
				notices := readSweepQueue(t, p, reply, true, "sender")
				if len(notices) != 1 || !strings.Contains(notices[0].Content, local.Content) {
					t.Fatalf("local notice: %+v", notices)
				}
				if notices := readSweepQueue(t, p, reply, true, "remote-abcdefgh"); len(notices) != 0 {
					t.Fatalf("remote local notices: %+v", notices)
				}
				if posted, err := p.SweepUndelivered(sent.Add(3*time.Hour), 3*time.Minute); err != nil || posted != 0 {
					t.Fatalf("full sweep retry: posted=%d err=%v", posted, err)
				}
			})
		}
	}
}

func TestSweepClaimBeforeThreshold(t *testing.T) {
	p := sweepTestPaths(t)
	reply, _ := p.ReplyRegistry()
	sent := time.Now().UTC()
	writeSweepQueue(t, p, reply, true, "recipient", []Envelope{{ReplyTo: "id:sender", Content: "read me", SentAt: sent.Format(time.RFC3339)}})
	if posted, err := p.SweepUndelivered(sent.Add(time.Minute), 3*time.Minute); err != nil || posted != 0 {
		t.Fatalf("early sweep: %d, %v", posted, err)
	}
	// A claim's durable unread signal is deletion from the locked queue.
	if err := p.Store().WithReplyLock(func(s *ReplyStore) error { delete(s.Queues, "recipient"); return nil }); err != nil {
		t.Fatal(err)
	}
	if posted, err := p.SweepUndelivered(sent.Add(5*time.Minute), 3*time.Minute); err != nil || posted != 0 {
		t.Fatalf("claimed mail: %d, %v", posted, err)
	}
	if queue := readSweepQueue(t, p, reply, true, "sender"); len(queue) != 0 {
		t.Fatalf("unexpected notice: %+v", queue)
	}
}

func TestSweepSelfMailAtQueueLimit(t *testing.T) {
	p := sweepTestPaths(t)
	reply, _ := p.ReplyRegistry()
	sent := time.Now().UTC().Add(-time.Hour)
	queue := make([]Envelope, MaxQueueLen)
	for i := range queue {
		queue[i] = Envelope{Content: "system", SentAt: sent.Format(time.RFC3339)}
	}
	queue[0].From = "id:self"
	writeSweepQueue(t, p, reply, true, "self", queue)
	if posted, err := p.SweepUndelivered(time.Now(), 3*time.Minute); err != nil || posted != 1 {
		t.Fatalf("self mail: %d, %v", posted, err)
	}
	if posted, err := p.SweepUndelivered(time.Now(), 3*time.Minute); err != nil || posted != 0 {
		t.Fatalf("self mail again: %d, %v", posted, err)
	}
}

func TestSweepKeepsSuccessfulNoticeWhenAnotherDestinationFails(t *testing.T) {
	now := time.Now().UTC()
	stamp := now.Add(-time.Hour).Format(time.RFC3339)
	queues := map[string][]Envelope{"recipient": {
		{ReplyTo: "id:available", SentAt: stamp},
		{ReplyTo: "id:unavailable", SentAt: stamp},
	}}
	posted, failures := 0, 0
	sweep := func() error {
		return sweepQueues(queues, now, 3*time.Minute, func(name string) string { return name }, func(sender Address, _ string) error {
			if sender.ReplyID == "unavailable" {
				return errors.New("destination unavailable")
			}
			posted++
			return nil
		}, func(error) { failures++ })
	}
	if err := sweep(); err != nil {
		t.Fatal(err)
	}
	if err := sweep(); err != nil {
		t.Fatal(err)
	}
	if posted != 1 || failures != 2 || !queues["recipient"][0].UndeliveredNotified || queues["recipient"][1].UndeliveredNotified {
		t.Fatalf("posted %d, failures %d, queues %+v", posted, failures, queues)
	}
}

func writeSweepQueue(t *testing.T, p Paths, path string, reply bool, name string, queue []Envelope) {
	t.Helper()
	var err error
	if reply {
		err = p.Store().WithReplyLock(func(s *ReplyStore) error { s.Queues[name] = queue; return nil })
	} else {
		err = p.Store().WithLock(path, func(s *StoreFile) error { s.Queues[name] = queue; return nil })
	}
	if err != nil {
		t.Fatal(err)
	}
}

func readSweepQueue(t *testing.T, p Paths, path string, reply bool, name string) []Envelope {
	t.Helper()
	if reply {
		s, err := p.Store().LoadReply()
		if err != nil {
			t.Fatal(err)
		}
		return s.Queues[name]
	}
	s, err := p.Store().Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return s.Queues[name]
}

type sweepHold struct {
	held     bool
	released time.Time
}

func (h *sweepHold) Enqueued()             {}
func (h *sweepHold) Removed()              {}
func (h *sweepHold) Held() bool            { return h.held }
func (h *sweepHold) HoldGroup() string     { return "sweep" }
func (h *sweepHold) ReleasedAt() time.Time { return h.released }

func TestSweepUndeliveredCollectionReleaseAge(t *testing.T) {
	p := sweepTestPaths(t)
	if _, err := OpenPersistent(p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ClosePersistent() })
	sent := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h := &sweepHold{held: true}
	if err := p.Store().Update("test", func(tx *Tx) error {
		return tx.Enqueue("", "recipient", Envelope{From: "id:sender", Content: "held", SentAt: sent.Format(time.RFC3339)}, h)
	}); err != nil {
		t.Fatal(err)
	}
	sweep, err := NewUndeliveredSweep(p)
	if err != nil {
		t.Fatal(err)
	}
	target := QueueStore{Path: sweep.reply}
	now := sent.Add(time.Hour)
	n, next, err := sweep.Sweep(target, now, 3*time.Minute)
	if err != nil || n != 0 || next.IsZero() {
		t.Fatalf("held sweep=%d %v %v", n, next, err)
	}
	if q := readSweepQueue(t, p, sweep.reply, true, "recipient"); q[0].UndeliveredNotified {
		t.Fatal("held mail marked")
	}
	if q := readSweepQueue(t, p, sweep.reply, true, "sender"); len(q) != 0 {
		t.Fatal("held mail bounced")
	}
	h.held = false
	h.released = now
	for _, age := range []time.Duration{0, 2 * time.Minute, 3 * time.Minute} {
		n, next, err = sweep.Sweep(target, now.Add(age), 3*time.Minute)
		want := 0
		if age == 3*time.Minute {
			want = 1
		}
		if err != nil || n != want {
			t.Fatalf("released age %v: %d %v", age, n, err)
		}
		if age == 0 && !next.Equal(now.Add(3*time.Minute)) {
			t.Fatalf("release deadline=%v", next)
		}
	}
}
