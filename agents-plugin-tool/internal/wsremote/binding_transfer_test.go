package wsremote

import (
	"sync"
	"testing"
)

// Both linearizations must honor OFF, including a request addressed to the
// predecessor that reached the store after the atomic transfer.
func TestTransferRemoteBindingHonorsConcurrentOff(t *testing.T) {
	for _, order := range []string{"off-first", "transfer-first", "concurrent"} {
		t.Run(order, func(t *testing.T) {
			s := openTest(t, t.TempDir(), options(newMailbox()))
			bind(t, s, "prior", RemoteBound)
			transfer := func() error { return s.TransferRemoteBinding("prior", "next") }
			off := func() error { return s.SetBinding("prior", Unbound) }
			switch order {
			case "off-first":
				if err := off(); err != nil {
					t.Fatal(err)
				}
				if err := transfer(); err != nil {
					t.Fatal(err)
				}
			case "transfer-first":
				if err := transfer(); err != nil {
					t.Fatal(err)
				}
				if err := off(); err != nil {
					t.Fatal(err)
				}
			default:
				var wg sync.WaitGroup
				start := make(chan struct{})
				errs := make(chan error, 2)
				for _, fn := range []func() error{transfer, off} {
					wg.Add(1)
					go func(fn func() error) { defer wg.Done(); <-start; errs <- fn() }(fn)
				}
				close(start)
				wg.Wait()
				close(errs)
				for err := range errs {
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if got, err := s.GetBinding("next"); err != nil || got != Unbound {
				t.Fatalf("next=%s err=%v", got, err)
			}
			rows, err := s.ListBindings()
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				if row.SessionReplyID == "prior" {
					t.Fatalf("orphan prior binding: %+v", row)
				}
			}
		})
	}
}

func TestTransferRemoteBindingDurableAndChained(t *testing.T) {
	dir := t.TempDir()
	opts := options(newMailbox())
	s := openTest(t, dir, opts)
	bind(t, s, "prior", RemoteBound)
	if err := s.TransferRemoteBinding("prior", "next"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetBinding("next"); err != nil || got != RemoteBound {
		t.Fatalf("next=%s err=%v", got, err)
	}
	if err := s.TransferRemoteBinding("next", "newest"); err != nil {
		t.Fatal(err)
	}
	if target := s.BindingTarget("prior"); target != "newest" {
		t.Fatal(target)
	}
	if err := s.SetBinding("prior", Unbound); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetBinding("newest"); got != Unbound {
		t.Fatal(got)
	}
	bind(t, s, "newest", RemoteBound)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, opts)
	rows, err := s.ListBindings()
	if err != nil || len(rows) != 1 || rows[0].SessionReplyID != "newest" || rows[0].Mode != RemoteBound {
		t.Fatalf("reopen=%+v err=%v", rows, err)
	}
}

func TestTransferRemoteBindingValidationAndNoOp(t *testing.T) {
	s := openTest(t, t.TempDir(), options(newMailbox()))
	if err := s.TransferRemoteBinding("same", "same"); err == nil {
		t.Fatal("self transfer accepted")
	}
	if err := s.TransferRemoteBinding("bad/id", "next"); err == nil {
		t.Fatal("invalid source accepted")
	}
	if err := s.TransferRemoteBinding("missing", "next"); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.ListBindings(); err != nil || len(rows) != 0 {
		t.Fatalf("missing migration wrote %+v: %v", rows, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.TransferRemoteBinding("prior", "next"); err != ErrClosed {
		t.Fatal(err)
	}
}
