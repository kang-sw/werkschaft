package wsconvidx

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestDisplayTextStripsOnlyReplySeparators(t *testing.T) {
	const raw = "first\n<ws:split/>\n```\n<ws:split/>\n```"
	rec := wslive.RingEntry{Kind: wslive.RingReply, Text: raw}
	if got := DisplayText(rec); got != "first\n```\n<ws:split/>\n```" {
		t.Errorf("reply display text = %q", got)
	}
	rec.Kind = wslive.RingUser
	if got := DisplayText(rec); got != raw {
		t.Errorf("user display text = %q", got)
	}
}
