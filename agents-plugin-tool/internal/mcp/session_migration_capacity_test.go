package mcp

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func assertMoveClaim(t *testing.T, store wsmailbox.Store, path, name string, automatic bool, want ...string) {
	t.Helper()
	var got []string
	if err := store.Update("claim", func(tx *wsmailbox.Tx) error {
		queue, err := tx.ClaimQueue(path, name, automatic)
		for _, env := range queue {
			got = append(got, env.Content)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("claim %s automatic=%v got %q, want %q", name, automatic, got, want)
	}
}

func assertMoveFenced(t *testing.T, store wsmailbox.Store, path, name string) {
	t.Helper()
	for _, auto := range []bool{false, true} {
		var q []wsmailbox.Envelope
		var err error
		switch {
		case path == "" && auto:
			q, err = store.ReplyQueueAutomatic(name)
		case path == "":
			q, err = store.ReplyQueue(name)
		case auto:
			_, _, q, err = store.NamedQueueAutomatic(path, name)
		default:
			_, _, q, err = store.NamedQueue(path, name)
		}
		if err != nil || len(q) != 0 {
			t.Fatalf("peek %s automatic=%v got %v, err %v", name, auto, q, err)
		}
		assertMoveClaim(t, store, path, name, auto)
	}
}

func sendMoveMail(t *testing.T, store wsmailbox.Store, path, name string, texts ...string) {
	t.Helper()
	if err := store.Update("send", func(tx *wsmailbox.Tx) error {
		for _, text := range texts {
			if err := tx.Enqueue(path, name, wsmailbox.Envelope{Content: text}, nil); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func moveMessages(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("message-%03d", i)
	}
	return out
}

func TestSessionMigrationReserveCapacity(t *testing.T) {
	for _, count := range []int{200, 201} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			stores, paths, reopen := migrationTestMailbox(t)
			store := paths.Store()
			path, err := paths.Machine()
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			src, dst := wsmailbox.ReplyID("source"), wsmailbox.ReplyID("target")
			op := src + ":" + dst
			if err := store.WithLock(path, func(named *wsmailbox.StoreFile) error {
				for _, owner := range []string{"source", "target", "other"} {
					named.Presence[owner] = wsmailbox.Presence{Name: owner, Owner: owner, Scope: wsmailbox.ScopeMachine}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			claims := []string{"same", "same"}
			queued := moveMessages(count - 5)
			sendMoveMail(t, store, "", src, queued...)
			sendMoveMail(t, store, path, "source", "owned")
			sendMoveMail(t, store, path, "target", "target named")
			sendMoveMail(t, store, path, "other", "foreign")
			if err := stores.CheckMoveMail(ctx, src, len(claims)); err != nil {
				t.Fatal(err)
			}
			if err := stores.CheckMoveMail(ctx, src, 200-len(queued)); !errors.Is(err, wsagent.ErrMoveMailCapacity) {
				t.Fatalf("preview ignored owned named inbox: %v", err)
			}
			// A destination arrival after preview can consume the last slot.
			sendMoveMail(t, store, "", dst, "tail")
			before, err := store.LoadReply()
			if err != nil {
				t.Fatal(err)
			}
			named, err := store.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			err = stores.ReserveMoveMail(ctx, op, src, dst, len(claims))
			if count == 201 {
				if !errors.Is(err, wsagent.ErrMoveMailCapacity) {
					t.Fatalf("reserve 201 = %v", err)
				}
				if err := stores.TransferMail(ctx, op, src, dst, claims); !errors.Is(err, wsagent.ErrMoveMailCapacity) {
					t.Fatalf("bare transfer 201 = %v", err)
				}
				if after, err := store.LoadReply(); err != nil || !reflect.DeepEqual(after, before) {
					t.Fatalf("reply state changed on refusal: %v", err)
				}
				if after, err := store.Load(path); err != nil || !reflect.DeepEqual(after, named) {
					t.Fatalf("named state changed on refusal: %v", err)
				}
				assertMoveClaim(t, store, "", src, true, queued...)
				assertMoveClaim(t, store, path, "source", false, "owned")
				assertMoveClaim(t, store, "", dst, false, "tail")
			} else {
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					for _, slot := range []struct{ path, name string }{{"", src}, {"", dst}, {path, "source"}, {path, "target"}} {
						assertMoveFenced(t, store, slot.path, slot.name)
						err := store.Update("race", func(tx *wsmailbox.Tx) error {
							return tx.Enqueue(slot.path, slot.name, wsmailbox.Envelope{Content: "excess"}, nil)
						})
						if !errors.Is(err, wsmailbox.ErrMoveMailCapacity) {
							t.Fatalf("over-cap send to %s = %v", slot.name, err)
						}
					}
					if err := stores.TransferMail(ctx, op, src, dst, claims); err != nil {
						t.Fatal(err)
					}
				}
				reopen()
				if err := stores.FenceMoveMail(op, dst); err != nil {
					t.Fatal(err)
				}
				if err := stores.ReserveMoveMail(ctx, op, src, dst, len(claims)); err != nil {
					t.Fatal(err)
				}
				if err := stores.TransferMail(ctx, op, src, dst, claims); err != nil {
					t.Fatal(err)
				}
				if err := stores.ClearMailReceipt(ctx, op); err != nil {
					t.Fatal(err)
				}
				assertMoveFenced(t, store, "", dst)
				assertMoveFenced(t, store, path, "target")
				sub := stores.mailbox.wake.Subscribe()
				defer sub.Close()
				if err := stores.ReleaseMoveMail(op, dst); err != nil {
					t.Fatal(err)
				}
				wstestutil.WaitSignal(t, "mailbox wake after last release", sub.Hard())
				want := slices.Concat(claims, queued, []string{"owned", "tail"})
				assertMoveClaim(t, store, "", dst, true, want...)
				assertMoveClaim(t, store, "", dst, false)
				assertMoveClaim(t, store, "", src, false)
				assertMoveClaim(t, store, path, "source", true)
			}
			assertMoveClaim(t, store, path, "target", false, "target named")
			assertMoveClaim(t, store, path, "other", true, "foreign")
		})
	}
}

func TestSessionMigrationEmptyReservedSweep(t *testing.T) {
	stores, paths, reopen := migrationTestMailbox(t)
	ctx, store := context.Background(), paths.Store()
	const op = "src:dst"
	if err := stores.ReserveMoveMail(ctx, op, "src", "dst", 0); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := stores.TransferMail(ctx, op, "src", "dst", nil); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := stores.MailReceiptIDs(ctx); err != nil || !slices.Equal(ids, []string{op}) {
		t.Fatalf("empty reserved sweep receipts = %v, err %v", ids, err)
	}
	sendMoveMail(t, store, "", "dst", "newer")
	sendMoveMail(t, store, "", "src", "late")
	assertMoveFenced(t, store, "", "src")
	if err := stores.ClearMailReceipt(ctx, op); err != nil {
		t.Fatal(err)
	}
	assertMoveFenced(t, store, "", "dst")
	if err := stores.ReleaseMoveMail(op, "dst"); err != nil {
		t.Fatal(err)
	}
	reopen()
	assertMoveClaim(t, store, "", "dst", false, "late", "newer")
	assertMoveClaim(t, store, "", "src", true)
}
