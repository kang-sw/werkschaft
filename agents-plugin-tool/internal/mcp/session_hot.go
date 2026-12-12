package mcp

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Promotion precedes registration locks: taking a lock can itself create hot.
// Older daemons have no promotion route; their 404 must permit legacy writes.
type sessionHotOptions struct {
	endpoint wsdashboard.EndpointProvider
	debug    func(string, map[string]any)
}

func ensureHotSession(ctx context.Context, dir, replyID string, options ...sessionHotOptions) error {
	var opts sessionHotOptions
	if len(options) > 0 {
		opts = options[0]
	}
	if _, err := os.Stat(wsdashboard.SessionDir(dir, replyID)); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err := wsdashboard.RequestSessionPromote(ctx, nil, dir, replyID, opts.endpoint)
	if errors.Is(err, wsdashboard.ErrDaemonUnavailable) {
		if opts.debug != nil {
			opts.debug("dashboard.promote_unavailable", map[string]any{"reply_id": replyID, "error": err.Error()})
		}
		return nil
	}
	return err
}
