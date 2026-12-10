package wslockremote

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBulkWindows(t *testing.T) {
	for _, push := range []bool{false, true} {
		name := "pull"
		if push {
			name = "push"
		}
		t.Run(name, func(t *testing.T) {
			c, w := pair(t, ConnOptions{})
			send, recv := w.Channel(16), c.Channel(16)
			if push {
				send, recv = c.Channel(16), w.Channel(16)
				send.raiseSendCap(DefaultBulkWindow)
				if err := recv.grantRecvWindow(DefaultBulkWindow); err != nil {
					t.Fatal(err)
				}
			} else {
				recv.reserveRecvWindow(DefaultBulkWindow)
				send.raiseSendWindow(DefaultBulkWindow)
			}
			payload := bytes.Repeat([]byte("b"), DefaultBulkWindow)
			done := make(chan error, 1)
			go func() { _, err := send.Write(payload); done <- err }()
			if err := result(t, "entire bulk write before any read", done); err != nil {
				t.Fatal(err)
			}
			got := make([]byte, len(payload))
			if _, err := io.ReadFull(recv, got); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(payload, got) {
				t.Fatal("payload mismatch")
			}
			if c.Err() != nil || w.Err() != nil {
				t.Fatalf("connection: %v / %v", c.Err(), w.Err())
			}
		})
	}
}

func TestBulkExcessCredit(t *testing.T) {
	for _, raised := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing-cap", true: "beyond-cap"}[raised], func(t *testing.T) {
			c, w := pair(t, ConnOptions{})
			ch := c.Channel(16)
			if raised {
				ch.raiseSendCap(DefaultBulkWindow)
			}
			var err error
			if raised {
				var b [4]byte
				binary.BigEndian.PutUint32(b[:], uint32(DefaultBulkWindow))
				err = w.send(frame{kind: FrameCredit, channel: 16, payload: b[:]})
			} else {
				err = w.Channel(16).grantRecvWindow(DefaultBulkWindow)
			}
			if err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "excess credit disconnect", c.Done())
			if !strings.Contains(c.Err().Error(), "excess credit") {
				t.Fatal(c.Err())
			}
		})
	}
}

func TestBulkRouterEarlyFrames(t *testing.T) {
	for _, push := range []bool{false, true} {
		t.Run(map[bool]string{false: "pull", true: "push"}[push], func(t *testing.T) {
			c, w := pair(t, ConnOptions{})
			r := NewOpenRouter(c)
			routed := make(chan struct{})
			go func() {
				defer close(routed)
				for m := range c.Controls() {
					r.Route(m)
				}
			}()
			t.Cleanup(func() { c.Close(); wstestutil.WaitSignal(t, "router stopped", routed) })
			worker := make(chan error, 1)
			go func() {
				m := <-w.Controls()
				ch := w.Channel(m.Channel)
				var err error
				if push {
					err = ch.grantRecvWindow(DefaultBulkWindow)
				} else {
					ch.raiseSendWindow(DefaultBulkWindow)
					_, err = ch.Write(bytes.Repeat([]byte("r"), DefaultBulkWindow))
				}
				if err == nil {
					err = w.SendControl(Control{Type: ControlTransferStats, Channel: m.Channel, Stats: &TransferStats{}})
				}
				if err == nil {
					err = w.SendControl(Control{Type: ControlOpened, Channel: m.Channel, Codec: CodecZstd, CodecLevel: "fastest", BulkWindow: DefaultBulkWindow})
				}
				worker <- err
			}()
			opts := OpenOptions{Stats: true}
			if push {
				opts.SendWindow = DefaultBulkWindow
			} else {
				opts.RecvWindow = DefaultBulkWindow
			}
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
			defer cancel()
			opened, err := r.OpenControlWithReply(ctx, Control{Kind: "tar_pull"}, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer opened.Release()
			if err := result(t, "early worker frames", worker); err != nil {
				t.Fatal(err)
			}
			if opened.Reply.Codec != CodecZstd || opened.Reply.CodecLevel != "fastest" || opened.Reply.BulkWindow != DefaultBulkWindow {
				t.Fatalf("%+v", opened.Reply)
			}
			result(t, "stats registered before open", opened.Stats)
			if !push {
				got := make([]byte, DefaultBulkWindow)
				if _, err := io.ReadFull(opened.Channel, got); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, bytes.Repeat([]byte("r"), len(got))) {
					t.Fatal("data mismatch")
				}
			}
			if c.Err() != nil {
				t.Fatal(c.Err())
			}
		})
	}
}

func TestBulkRouterStats(t *testing.T) {
	r := NewOpenRouter(nil)
	m := Control{Type: ControlTransferStats, Channel: 16, Stats: &TransferStats{}}
	if !r.Route(m) {
		t.Fatal("orphan unclaimed")
	}
	slot := make(chan TransferStats, 1)
	r.stats[16] = slot
	opened := &Opened{Stats: slot, release: func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.stats[16] == slot {
			delete(r.stats, 16)
		}
	}}
	if !r.Route(m) {
		t.Fatal("registered unclaimed")
	}
	result(t, "stats sample", opened.Stats)
	if !r.Route(m) {
		t.Fatal("duplicate unclaimed")
	}
	select {
	case <-slot:
		t.Fatal("duplicate delivered")
	default:
	}
	opened.Release()
	opened.Release()
	var absent *Opened
	absent.Release()
	if !r.Route(m) {
		t.Fatal("late unclaimed")
	}
	select {
	case <-slot:
		t.Fatal("late delivered")
	default:
	}
}

func TestBulkClamp(t *testing.T) {
	for _, tt := range []struct{ in, want int }{{-1, 0}, {0, 0}, {1, DefaultWindow}, {DefaultBulkWindow, DefaultBulkWindow}, {MaxBulkWindow + 1, MaxBulkWindow}} {
		if got := clampBulkWindow(tt.in); got != tt.want {
			t.Fatalf("%d: %d != %d", tt.in, got, tt.want)
		}
	}
}
