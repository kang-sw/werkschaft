package wsagent

import (
	"fmt"
	"math"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// These latches belong to the conversation loop and never survive a restart.
func (c *conv) nativeFallbackPercent() int {
	if c.compactNativeFallbackPercent >= 100 {
		return c.compactNativeFallbackPercent
	}
	return wsconfig.DefaultCompactionNativeFallbackPercent
}

func (c *conv) nativeFallbackPoint(window float64) float64 {
	hard := c.compactHard.Point(window)
	if math.IsInf(hard, 0) || hard <= 0 {
		return math.Inf(1)
	}
	return hard * float64(c.nativeFallbackPercent()) / 100
}

func (c *conv) aboveNativeFallback() bool {
	return c.compactUsageFresh && c.compactTokens >= c.nativeFallbackPoint(c.compactWindow)
}

func (c *conv) loadNativeFallbackPercent(r *wsconfig.Resolver) {
	v, _, err := r.Compaction(c.rec.WSKey, wsconfig.ItemCompactionNativeFallbackPercent, c.rec.Backend, "")
	if err == nil {
		c.compactNativeFallbackPercent, err = wsconfig.ParseNativeFallbackPercent(v.Value)
	}
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %s: %v\n", c.rec.ReplyID, wsconfig.ItemCompactionNativeFallbackPercent, err)
		c.compactNativeFallbackPercent = wsconfig.DefaultCompactionNativeFallbackPercent
	}
}
