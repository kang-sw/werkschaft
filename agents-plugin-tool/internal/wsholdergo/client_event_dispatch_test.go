package wsholdergo

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// ClientOptions.OnEvent and SetEventHandler dispatch decoded frames
// synchronously on the reader goroutine, bypassing the 32-frame Events buffer
// so high-volume bursts do not fail the shared connection with slow_consumer.
func TestClientSynchronousEventDispatcherBypassesSlowConsumer(t *testing.T) {
	ctx := testContext(t)
	for _, mode := range []string{"dial-option", "set-handler-drains-fifo"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			var seqs []uint64
			record := func(ev Event) {
				if ev.Op != "output" {
					return
				}
				mu.Lock()
				seqs = append(seqs, ev.Seq)
				mu.Unlock()
			}

			proc := newProcess()
			s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return proc, nil })})
			var opts []ClientOptions
			if mode == "dial-option" {
				opts = append(opts, ClientOptions{OnEvent: record})
			}
			c, err := Dial(ctx, s.Endpoint(), opts...)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()

			id, err := c.Reserve(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Spawn(ctx, fakeSpec(t, id)); err != nil {
				t.Fatal(err)
			}

			if mode == "set-handler-drains-fifo" {
				// Buffer a few frames in the default Events channel before
				// switching to the synchronous dispatcher and prove FIFO order.
				for i := 1; i <= 8; i++ {
					if _, err := proc.outWriter.Write([]byte(fmt.Sprintf("pre-%03d\n", i))); err != nil {
						t.Fatal(err)
					}
				}
				wstestutil.Wait(t, "initial frames buffered in Events", func() (bool, string) {
					return len(c.Events()) >= 8, fmt.Sprintf("buffered=%d", len(c.Events()))
				})
				c.SetEventHandler(record)
				for i := 9; i <= 120; i++ {
					if _, err := proc.outWriter.Write([]byte(fmt.Sprintf("post-%03d\n", i))); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				for i := 1; i <= 120; i++ {
					if _, err := proc.outWriter.Write([]byte(fmt.Sprintf("burst-%03d\n", i))); err != nil {
						t.Fatal(err)
					}
				}
			}

			wstestutil.Wait(t, "all 120 events dispatched synchronously", func() (bool, string) {
				mu.Lock()
				defer mu.Unlock()
				return len(seqs) == 120, fmt.Sprintf("received=%d clientErr=%v", len(seqs), c.Err())
			})
			if c.Err() != nil {
				t.Fatalf("synchronous dispatcher failed client: %v", c.Err())
			}
			mu.Lock()
			defer mu.Unlock()
			for i, seq := range seqs {
				if seq != uint64(i+1) {
					t.Fatalf("event order mismatch at %d: got seq %d (total %d)", i, seq, len(seqs))
				}
			}
		})
	}
}
