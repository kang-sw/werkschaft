package wsagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCompanionHandoffMailOpenWitnessRestagesClaims(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart=%v", restart), func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			f.begin(t)
			mail := newFakeMail()
			f.c.do(func() { f.r.opts.Mail = mail })
			dst := stageCompanionHeldTarget(t, f.r, f.id)
			mail.deliver(f.c.record().WSKey, "claimed before witness")
			f.c.do(f.c.mailChanged)
			dst.do(func() {
				if err := dst.update(func(rec *Record) {
					rec.Mail = append(rec.Mail, "target own suffix")
				}); err != nil {
					t.Error(err)
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := f.r.CommitCompanionHandoff(ctx, f.id, dst.id, nil, cancel); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if rec := companionHeldRecord(t, f.c); rec.ClosedAt != "" || rec.CompanionHandoffTarget != dst.id {
				t.Fatalf("publication veto lost open witness: %+v", rec)
			}
			r, source := f.r, f.c
			if restart {
				r = restartCompanionHeldFixture(t, f)
				var err error
				source, err = r.open(f.id)
				if err != nil {
					t.Fatal(err)
				}
			}
			// Between the witness and a failed/canceled close, the source can
			// still claim mail. Restaging the open source must replace its old
			// accepted prefix, preserving these claims and the target's suffix.
			mail.deliver(source.record().WSKey, "claimed after open witness")
			source.do(func() {
				source.mailChanged()
				if got := strings.Join(source.record().Mail, "\n"); !strings.Contains(got, "claimed after open witness") {
					t.Errorf("source did not reach claim barrier: %q", got)
				}
			})
			published := 0
			if err := r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, func() { published++ }); err != nil {
				t.Fatal(err)
			}
			if published != 1 {
				t.Fatalf("retry publications=%d", published)
			}
			wstestutil.Wait(t, "open witness retry delivers all claimed mail once", func() (bool, string) {
				starts, _, _ := f.b.snapshot()
				if len(starts) != 2 {
					return false, fmt.Sprintf("starts=%d", len(starts))
				}
				sends, _ := f.b.latest().sent()
				text := strings.Join(sends, "\n")
				for _, marker := range []string{"claimed before witness", "claimed after open witness", "target own suffix"} {
					if strings.Count(text, marker) != 1 {
						return false, fmt.Sprintf("sends=%q", sends)
					}
				}
				return true, ""
			})
			if err := r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, func() { published++ }); err != nil {
				t.Fatal(err)
			}
			if published != 1 {
				t.Fatal("completed handoff replayed publication")
			}
		})
	}
}
