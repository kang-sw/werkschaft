package wsauditstore

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// This diagnostic pins the recovery contract a dormant seal gate must account
// for: recoverHistoryTail deliberately omits identities preceding its newest
// complete header. Checking only its retained set cannot authorize freezing
// all of the session's RAW segments.
func TestDormantSealCoverageColdTailOmitsOlderIdentities(t *testing.T) {
	for _, keyed := range []bool{false, true} {
		t.Run(fmt.Sprintf("keyed=%v", keyed), func(t *testing.T) {
			s, clock, _ := retentionFixture(t)
			first := sourced("sess", 1, wsaudit.KindToolResult)
			first.id.Seq = 50 // above the finalized boundary, despite being older
			if keyed {
				first.id = wsaudit.SourceID{Source: "holder:1", Key: "synthesized"}
			}
			mustAppend(t, s, first)
			flush(t, s)
			windowWriter(t, s, func() error {
				s.sessions["sess"].ring.forceRotate = true
				return nil
			})
			mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
			if err := s.Finalize(context.Background(), "sess", "holder:1", 2); err != nil {
				t.Fatal(err)
			}
			flush(t, s)
			windowWriter(t, s, func() error {
				info := s.sessions["sess"]
				if len(info.ring.segs) != 2 || !info.ring.led.isRetained(first.id) {
					return fmt.Errorf("fixture must retain older identity in two RAW segments")
				}
				if first.id.Covered(info.ring.led.bounds[first.id.Source]) {
					return fmt.Errorf("older identity unexpectedly covered")
				}
				if !s.unloadRing(info, false, clock.Now(), nil) {
					return fmt.Errorf("fixture did not unload")
				}
				tail := s.recoverHistoryTail(info, filepath.Join(s.opts.Root, info.dir))
				if tail == nil {
					return fmt.Errorf("tail recovery failed")
				}
				defer tail.retire()
				if len(tail.segs) != 2 {
					return fmt.Errorf("tail must account both RAW segments")
				}
				if tail.led.isRetained(first.id) {
					return fmt.Errorf("tail recovery unexpectedly replays older segment")
				}
				if len(tail.led.retained) != 1 {
					return fmt.Errorf("expected only newest segment identity, got %d", len(tail.led.retained))
				}
				for id := range tail.led.retained {
					if !id.Covered(tail.led.bounds[id.Source]) {
						return fmt.Errorf("newest identity unexpectedly uncovered")
					}
				}
				t.Log("cold tail gate would pass; older RAW identity is uncovered and invisible")
				return nil
			})
		})
	}
}
