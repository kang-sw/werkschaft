package wsmailbox

import (
	"errors"
	"slices"
	"testing"
)

func checkMigrationClaim(t *testing.T, store Store, path, name string, automatic bool, want string) {
	t.Helper()
	var mail []Envelope
	if err := store.Update("claim", func(tx *Tx) error {
		var err error
		mail, err = tx.ClaimQueue(path, name, automatic)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if contents(mail) != want || want == "" && len(mail) != 0 {
		t.Fatalf("claim %s automatic=%t: got %+v, want %q", name, automatic, mail, want)
	}
}

func TestMigrationPreBeginOwnership(t *testing.T) {
	for _, mode := range []string{"rollback", "crash"} {
		t.Run(mode, func(t *testing.T) {
			f := newMemFixture(t)
			p := f.open()
			store := f.paths.Store()
			src, dst := ReplyID("owner"), "recipient"
			op := src + ":" + dst
			hold := &testQueueHold{held: true}
			if err := store.Update("seed", func(tx *Tx) error {
				named, err := tx.Named(f.named)
				if err != nil {
					return err
				}
				named.Presence["owned"] = Presence{Name: "owned", Owner: "owner"}
				if err := tx.Enqueue(f.named, "owned", Envelope{Content: "named"}, nil); err != nil {
					return err
				}
				if err := tx.Enqueue("", src, Envelope{Content: "source"}, hold); err != nil {
					return err
				}
				return tx.Enqueue("", dst, Envelope{Content: "destination"}, nil)
			}); err != nil {
				t.Fatal(err)
			}
			if err := store.ReserveMoveMail(op, src, dst, 1); err != nil {
				t.Fatal(err)
			}
			for _, auto := range []bool{false, true} {
				checkMigrationClaim(t, store, "", src, auto, "")
				checkMigrationClaim(t, store, f.named, "owned", auto, "")
				checkMigrationClaim(t, store, "", dst, auto, "")
			}
			if err := store.Update("late", func(tx *Tx) error {
				return tx.Enqueue("", src, Envelope{Content: "late"}, nil)
			}); err != nil {
				t.Fatal(err)
			}
			if mode == "rollback" {
				if err := store.ReleaseMoveMail(op, dst); err != nil {
					t.Fatal(err)
				}
				if rs, err := store.LoadReply(); err != nil || len(rs.Queues) != 2 || len(rs.Queues[src]) != 2 || len(rs.Queues[dst]) != 1 {
					t.Fatalf("abort left private mail: %v, err %v", rs.Queues, err)
				}
				checkMigrationClaim(t, store, "", src, true, "late")
				if hold.queued != 1 || hold.removed != 0 {
					t.Fatalf("lost original hold: %+v", hold)
				}
				checkMigrationClaim(t, store, "", src, false, "source")
				if hold.removed != 1 {
					t.Fatal("explicit claim did not remove the original hold")
				}
			} else {
				f.kill(p)
				f.open()
				// With no redirect or retry, startup installs no fence.
				checkMigrationClaim(t, store, "", src, true, "source,late")
			}
			checkMigrationClaim(t, store, "", dst, false, "destination")
			checkMigrationClaim(t, store, f.named, "owned", true, "named")
			if rs, err := store.LoadReply(); err != nil || len(rs.Queues) != 0 {
				t.Fatalf("claim left private mail: %+v, err %v", rs.Queues, err)
			}
		})
	}
}

func TestMigrationLastRecipientFence(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	dst := ReplyID("recipient")
	op := "src:" + dst
	second := "other:" + dst
	held := &testQueueHold{held: true}
	if err := store.Update("seed", func(tx *Tx) error {
		named, err := tx.Named(f.named)
		if err != nil {
			return err
		}
		named.Presence["name"] = Presence{Name: "name", Owner: "recipient"}
		named.Presence["foreign"] = Presence{Name: "foreign", Owner: "outsider"}
		if err := tx.Enqueue(f.named, "name", Envelope{Content: "owned"}, nil); err != nil {
			return err
		}
		if err := tx.Enqueue(f.named, "foreign", Envelope{Content: "untouched"}, nil); err != nil {
			return err
		}
		return tx.Enqueue("", dst, Envelope{Content: "held"}, held)
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{op, second, second} {
		if err := store.FenceMoveMail(id, dst); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ReserveMoveMail(op, "src", dst, 1); err != nil {
		t.Fatal(err)
	}
	checkMigrationClaim(t, store, f.named, "foreign", false, "untouched")
	if moved, err := store.TransferMigrationMail(op, "src", dst, []Envelope{{Content: "first"}}); err != nil || !moved {
		t.Fatalf("first transfer moved=%v err=%v", moved, err)
	}
	if err := store.ClearMigrationReceipt(op); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := store.ReleaseMoveMail(op, dst); err != nil {
			t.Fatal(err)
		}
		for _, auto := range []bool{true, false} {
			checkMigrationClaim(t, store, "", dst, auto, "")
			checkMigrationClaim(t, store, f.named, "name", auto, "")
		}
	}
	if err := store.ReleaseMoveMail(second, dst); err != nil {
		t.Fatal(err)
	}
	checkMigrationClaim(t, store, f.named, "name", true, "owned")
	checkMigrationClaim(t, store, "", dst, true, "first")
	if held.queued != 1 || held.removed != 0 {
		t.Fatalf("destination hold shifted during publication: %+v", held)
	}
	checkMigrationClaim(t, store, "", dst, false, "held")
	if held.removed != 1 {
		t.Fatalf("destination hold after explicit claim: %+v", held)
	}
}

func TestMigrationReservationChargesCommitOnly(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	const op = "src:dst"
	if err := store.ReserveMoveMail(op, "src", "dst", 199); err != nil {
		t.Fatal(err)
	}
	hold := &testQueueHold{held: true}
	err := store.Update("race", func(tx *Tx) error {
		if err := tx.Enqueue("", "src", Envelope{Content: "abort"}, hold); err != nil {
			return err
		}
		return tx.Enqueue("", "dst", Envelope{Content: "overflow"}, nil)
	})
	if !errors.Is(err, ErrMoveMailCapacity) || hold.queued != 0 || hold.removed != 0 {
		t.Fatalf("overbooked transaction err=%v hold=%+v", err, hold)
	}
	if err := store.Update("last-slot", func(tx *Tx) error {
		return tx.Enqueue("", "dst", Envelope{Content: "last"}, hold)
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReleaseMoveMail(op, "dst"); err != nil {
		t.Fatal(err)
	}
	checkMigrationClaim(t, store, "", "src", false, "")
	checkMigrationClaim(t, store, "", "dst", true, "")
	checkMigrationClaim(t, store, "", "dst", false, "last")
	if hold.queued != 1 || hold.removed != 1 {
		t.Fatalf("hold callbacks after commit: %+v", hold)
	}
}

// A newly owned inbox can change the source count without an Enqueue
// against either fenced identity. Both sweep boundaries must recount it.
func TestMigrationSweepsRecheckNamedOwner(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	src := ReplyID("owner")
	op := src + ":dst"
	f.send("name", "foreign")
	owner := func(key string) {
		t.Helper()
		if err := store.WithLock(f.named, func(named *StoreFile) error {
			named.Presence["name"] = Presence{Name: "name", Owner: key}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	owner("other")
	claims := make([]Envelope, 200)
	for i := range claims {
		claims[i].Content = "same"
	}
	if err := store.ReserveMoveMail(op, src, "dst", len(claims)); err != nil {
		t.Fatal(err)
	}
	for sweep := 1; sweep <= 2; sweep++ {
		owner("owner")
		before, err := store.Revisions()
		if err != nil {
			t.Fatal(err)
		}
		if moved, err := store.TransferMigrationMail(op, src, "dst", claims); moved || !errors.Is(err, ErrMoveMailCapacity) {
			t.Fatalf("sweep %d moved=%t err=%v", sweep, moved, err)
		}
		if after, err := store.Revisions(); err != nil || after.State != before.State {
			t.Fatalf("failed sweep %d changed state %v -> %v err=%v", sweep, before, after, err)
		}
		checkMigrationClaim(t, store, f.named, "name", false, "")
		owner("other")
		if _, err := store.TransferMigrationMail(op, src, "dst", claims); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ClearMigrationReceipt(op); err != nil {
		t.Fatal(err)
	}
	if err := store.ReleaseMoveMail(op, "dst"); err != nil {
		t.Fatal(err)
	}
	checkMigrationClaim(t, store, f.named, "name", false, "foreign")
	if got, err := store.ReplyQueue("dst"); err != nil || !slices.Equal(got, claims) {
		t.Fatalf("got %d claims after retry, err=%v", len(got), err)
	}
}
