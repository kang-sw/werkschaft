package wsagent

import (
	"strconv"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// resolveLeadIdleTimeout snapshots scoped configuration once per process start.
func (c *conv) resolveLeadIdleTimeout(rec Record, def Profile) time.Duration {
	if !def.Lead || def.IdleTimeoutSeconds != nil {
		return def.IdleTimeout()
	}
	r := c.compactionResolver(rec)
	v, err := r.Get(rec.WSKey, wsconfig.ItemHostedLeadIdleTimeoutSeconds)
	if err != nil {
		return DefaultLeadIdleTimeout
	}
	seconds, err := strconv.ParseInt(v.Value, 10, 64)
	if err != nil || seconds < 0 || seconds > int64((1<<63-1)/time.Second) {
		return DefaultLeadIdleTimeout
	}
	return time.Duration(seconds) * time.Second
}
