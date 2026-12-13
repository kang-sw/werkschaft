package wsdashboard

import (
	"context"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wslive"
)

// ConvReadRequest.MaxBytesCeiling reaches the index: a window whose entries
// total more than 64 KiB is returned whole only under a ceiling, and a zero
// ceiling keeps the 64 KiB clamp.
func TestConvReadIndexedForwardsCeiling(t *testing.T) {
	ctx := context.Background()
	text := strings.Repeat("v", 60<<10)
	st := openProseStore(t,
		proseRec("0001-a", wslive.RingEntry{Kind: wslive.RingReply, Text: text}),
		proseRec("0002-b", wslive.RingEntry{Kind: wslive.RingReply, Text: text}),
		proseRec("0003-c", wslive.RingEntry{Kind: wslive.RingReply, Text: text}),
	)
	req := ConvReadRequest{ContextBefore: 1, HasBefore: true, ContextAfter: 1, HasAfter: true, MaxBytes: 4 << 20, MaxBytesCeiling: 4 << 20}
	res, err := convReadIndexed(ctx, st, "sess", "", "0002-b", req)
	if err != nil || res.WindowClipped || len(res.Entries) != 3 || res.TotalBytes != 3*len(text) {
		t.Fatalf("ceiling window = clipped %v, %d entries, %d bytes (%v)", res.WindowClipped, len(res.Entries), res.TotalBytes, err)
	}
	req.MaxBytesCeiling = 0
	res, err = convReadIndexed(ctx, st, "sess", "", "0002-b", req)
	if err != nil || !res.WindowClipped || res.TotalBytes != wsconvidx.MaxReadMaxBytes {
		t.Fatalf("default window = clipped %v, %d bytes (%v)", res.WindowClipped, res.TotalBytes, err)
	}
}
