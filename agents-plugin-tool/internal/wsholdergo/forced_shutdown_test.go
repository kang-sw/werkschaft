package wsholdergo

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestForcedShutdownReturnsRetirementFailure(t *testing.T) {
	for _, failure := range []error{os.ErrPermission, refusal("incarnation_changed", "record changed; preserved")} {
		t.Run(failure.Error(), func(t *testing.T) {
			ready := make(chan struct{})
			s, err := NewService(Options{Endpoint: endpoint(), Hooks: Hooks{
				Ready:   func(context.Context, Endpoint) error { close(ready); return nil },
				Cleanup: func(context.Context, Endpoint) error { return failure },
			}})
			if err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			ended := make(chan struct{})
			var serveErr error
			go func() { serveErr = s.Serve(ctx, ln); close(ended) }()
			defer func() {
				cancel()
				wstestutil.WaitSignal(t, "forced service joined", ended)
			}()
			wstestutil.WaitSignal(t, "service ready", ready)
			client := testClient(t, s)
			// An ordinary conditional retirement must keep ownership and permit retry.
			result, err := s.Shutdown(testContext(t), ShutdownOptions{})
			code(t, err, "cleanup_failed")
			if result.ShuttingDown || s.State() != "draining" {
				t.Fatalf("ordinary shutdown lost ownership: %+v", result)
			}
			cancel()
			wstestutil.WaitSignal(t, "forced retirement reports error", ended)
			if !errors.Is(serveErr, failure) {
				t.Fatalf("Serve returned %v, want %v", serveErr, failure)
			}
			s.mu.Lock()
			retired, active, pending := s.retired, s.active, s.pending
			s.mu.Unlock()
			if retired || active != 0 || pending != 0 {
				t.Fatalf("retired=%v active=%d pending=%d", retired, active, pending)
			}
			// The authenticated transport is joined even though no record was retired.
			if _, err := client.List(testContext(t), ListOptions{}); err == nil {
				t.Fatal("transport still open")
			}
		})
	}
}
