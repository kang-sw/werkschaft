package wslockremote

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteCancelEndpointWaitsForCompletion(t *testing.T) {
	reservation, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reservation.Addr().String()
	reservation.Close()
	token := "a-controller-specific-random-token"
	cancelled, complete, err := ListenCancel(address, token)
	if err != nil {
		t.Fatal(err)
	}
	defer complete()
	result := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { result <- RequestCancel(ctx, address, token) }()
	wstestutil.WaitSignal(t, "cancel endpoint accepted authenticated request", cancelled)
	select {
	case err := <-result:
		t.Fatalf("returned during active fetch: %v", err)
	default:
	}
	complete()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, time.Minute)))
	defer timer.Stop()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-timer.C:
		t.Fatal("completion not acknowledged")
	}
}

func TestRemoteCancelEndpointRejectsNonLoopback(t *testing.T) {
	for _, address := range []string{"0.0.0.0:8080", "example.com:8080", "127.0.0.1:0"} {
		if _, _, err := ListenCancel(address, "a-controller-specific-random-token"); err == nil {
			t.Fatalf("accepted %q", address)
		}
		if err := RequestCancel(context.Background(), address, "a-controller-specific-random-token"); err == nil {
			t.Fatalf("sent token to %q", address)
		}
	}
}
