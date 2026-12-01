package wsdashboard

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestReplySplitTagsInRailAndDirector(t *testing.T) {
	dir := t.TempDir()
	reply := wslive.RingEntry{Kind: wslive.RingReply, Text: "<ws:split/>\nfirst\n<ws:split/>\nsecond"}
	if err := wslive.AppendRing(dir, []wslive.RingEntry{reply}); err != nil {
		t.Fatal(err)
	}
	if got := newRailMessages().last("self", 1, dir); got.Text != "first second" || got.User {
		t.Errorf("rail preview = %+v", got)
	}
	if got := companionDigestLine(wslive.RingRecord{RingEntry: reply}); got != "[reply] first" {
		t.Errorf("director digest = %q", got)
	}
}
