package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBusyOwnerSocketRetryBound(t *testing.T) {
	for _, recover := range []bool{false, true} {
		t.Run(fmt.Sprint(recover), func(t *testing.T) {
			clock := newClock()
			var calls atomic.Int32
			done := make(chan struct{})
			var got *Client
			var err error
			expected := &Client{}
			go func() {
				got, err = retryBusyOwnerAttach(context.Background(), clock, syscall.ECONNREFUSED, func() (*Client, error) {
					n := calls.Add(1)
					if recover && n == 2 {
						return expected, nil
					}
					return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
				})
				close(done)
			}()
			limit := int32(3)
			if recover {
				limit = 2
			}
			for i := int32(0); i < limit; i++ {
				wstestutil.Wait(t, "retry armed", func() (bool, string) { return clock.count() == 1 && calls.Load() == i, fmt.Sprint(calls.Load()) })
				clock.Advance(100 * time.Millisecond)
			}
			wstestutil.WaitSignal(t, "retries completed", done)
			if recover {
				if err != nil || got != expected {
					t.Fatalf("recovery: %p %v", got, err)
				}
			} else if !errors.Is(err, syscall.ECONNREFUSED) || got != nil {
				t.Fatalf("dial error lost: %v", err)
			}
			if calls.Load() != limit || clock.count() != 0 {
				t.Fatalf("calls=%d timers=%d", calls.Load(), clock.count())
			}
		})
	}
}

func TestBusyOwnerRetryCancellationPreservesDialError(t *testing.T) {
	clock := newClock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, err := retryBusyOwnerAttach(ctx, clock, syscall.ECONNREFUSED, func() (*Client, error) {
		t.Fatal("cancelled retry dialed")
		return nil, nil
	})
	if c != nil || !errors.Is(err, context.Canceled) || !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("cancellation lost cause: client=%v err=%v", c, err)
	}
	if clock.count() != 0 {
		t.Fatalf("retry leaked timers: %d", clock.count())
	}
}
