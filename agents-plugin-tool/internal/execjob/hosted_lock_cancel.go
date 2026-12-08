package execjob

import (
	"context"
	"net"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Reserve an ephemeral loopback address before launching the controller. A
// competing bind makes the controller fail closed; the random capability only
// authorizes cancellation of this invocation. No files or new processes.
func newRemoteCancelEndpoint() (string, string, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", "", err
	}
	address := listener.Addr().String()
	err = listener.Close()
	return address, uuid.NewString(), err
}

func (h *Hosted) cancelRemoteAndWait(j *hostedJob, address, token string) error {
	h.mu.Lock()
	done := j.done
	h.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-done:
			cancel()
		case <-ctx.Done():
		}
	}()
	err := wslockremote.RequestCancel(ctx, address, token)
	h.mu.Lock()
	terminal := j.row.Terminal()
	h.mu.Unlock()
	if terminal {
		return nil
	}
	return err
}

// A holder omitted by the initial incomplete census may have reappeared before
// a stop, without an exec.write or reconciliation replay to restore metadata.
func (h *Hosted) refreshRemoteCancel(j *hostedJob) {
	h.mu.Lock()
	needed, holder := (j.row.LockProfile != "" || j.row.ProbeProfile != "") && j.remoteCancelAddress == "", j.row.HolderID
	h.mu.Unlock()
	if !needed {
		return
	}
	for _, info := range h.opts.Holders.List().Holders {
		if info.ID == holder {
			h.mu.Lock()
			stdinFromHolderLocked(j, info)
			h.mu.Unlock()
			return
		}
	}
}
