package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wslive"
	"testing"
)

func renderIdleHistory(t *testing.T, ring []wslive.RingRecord, lang string) regionSet {
	t.Helper()
	now := testNow
	lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}
	v := buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", now),
		Snapshot: liveSnap(now, lead),
		Ring:     ring,
		Now:      now,
	})
	if lang != "" {
		v.Lang = lang
	}
	set, err := renderSessionRegions(v, newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	return set
}
