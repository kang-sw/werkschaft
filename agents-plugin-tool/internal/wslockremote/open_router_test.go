package wslockremote

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestOpenRouterRepliesResetsAndCancellation(t *testing.T) {
	for _, mode := range []string{"opened", "reset", "cancel", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
			defer cancel()
			a, b := net.Pipe()
			nonce, _ := NewNonce()
			c, w := NewConn(a, a, nonce, ConnOptions{}), NewConn(b, b, nonce, ConnOptions{})
			defer c.Close()
			defer w.Close()
			_ = c.Start(ctx)
			_ = w.Start(ctx)
			router := NewOpenRouter(c)
			routed := make(chan struct{})
			go func() {
				defer close(routed)
				for m := range c.Controls() {
					router.Route(m)
				}
			}()
			defer func() { _ = c.Close(); wstestutil.WaitSignal(t, "router stopped", routed) }()
			result := make(chan error, 1)
			go func() { _, err := router.Open(ctx, "tar_push", nil, "tree"); result <- err }()
			timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
			defer timer.Stop()
			var m Control
			select {
			case m = <-w.Controls():
			case <-timer.C:
				t.Fatal("missing open")
			}
			if m.Kind != "tar_push" || m.Channel < FirstDynamicChannel || m.Path != "tree" {
				t.Fatalf("open=%+v", m)
			}
			switch mode {
			case "opened":
				_ = w.SendControl(Control{Type: ControlOpened, Channel: m.Channel})
			case "reset":
				w.Channel(m.Channel).Reset("rejected")
			case "cancel":
				cancel()
			case "disconnect":
				_ = w.Close()
			}
			var err error
			select {
			case err = <-result:
			case <-timer.C:
				t.Fatal("open did not complete")
			}
			if mode == "opened" && err != nil || mode != "opened" && err == nil {
				t.Fatalf("%s: %v", mode, err)
			}
			if mode == "reset" && !strings.Contains(err.Error(), "rejected") {
				t.Fatal(err)
			}
		})
	}
}
