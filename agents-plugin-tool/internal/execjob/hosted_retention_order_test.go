package execjob

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
)

// Production accounting deliberately lists fields directly. Enumerating the
// schema here catches a newly added string, slice or tail omitted from that list.
func TestHostedRetentionAccountsEveryRowField(t *testing.T) {
	rowType := reflect.TypeFor[HostedJobRow]()
	for i := 0; i < rowType.NumField(); i++ {
		field := rowType.Field(i)
		switch field.Type.Kind() {
		case reflect.String, reflect.Slice:
		case reflect.Array:
			if field.Type.Elem().Kind() != reflect.String && field.Type.Elem().Kind() != reflect.Slice {
				continue
			}
		default:
			continue
		}
		t.Run(field.Name, func(t *testing.T) {
			j := &hostedJob{}
			before := residentJobMetadataBytes(j)
			value := reflect.ValueOf(&j.row).Elem().Field(i)
			var want int64
			switch value.Kind() {
			case reflect.String:
				value.SetString("payload")
				want = 7
			case reflect.Slice:
				if value.Type().Elem().Kind() != reflect.String {
					t.Fatal("account for the new slice type")
				}
				data := reflect.MakeSlice(value.Type(), 2, 5)
				data.Index(0).SetString("one")
				data.Index(1).SetString("two")
				value.Set(data)
				want = 5*int64(reflect.TypeFor[string]().Size()) + 6
			case reflect.Array:
				if value.Type().Elem() != reflect.TypeFor[[]byte]() {
					t.Fatal("account for the new array type")
				}
				for k := 0; k < value.Len(); k++ {
					value.Index(k).SetBytes(make([]byte, 3, 17))
					want += 17
				}
			}
			if got := residentJobMetadataBytes(j) - before; got != want {
				t.Fatalf("dynamic charge %d, want %d", got, want)
			}
		})
	}
}

// A quadratic reference ranks owners above the eligible floor by total
// share, then falls back to the globally oldest eligible job.
func TestHostedRetentionOwnerHeapOrder(t *testing.T) {
	for _, mode := range []string{"ordinary", "bytes", "count"} {
		t.Run(mode, func(t *testing.T) {
			fx := newHostedFixture(t, time.Second)
			fx.h.opts.MinOwnerRetained = 2
			fx.h.opts.Now = func() time.Time { return time.Unix(100, 0) }
			fx.h.opts.MaxHistoryJobs = 21
			for owner, count := range []int{3, 9, 17, 25, 40} {
				for i := 0; i < count; i++ {
					id := fmt.Sprintf("%d-%02d", owner, i)
					j := &hostedJob{row: HostedJobRow{ID: id, Owner: fmt.Sprint(owner), State: HostedExited, EndedAt: int64(i % 7), StartedAt: int64((i*3 + owner) % 5)}, out: fx.h.rings.NewJob(id)}
					if i == 0 {
						j.row.Notice = NoticePending
					}
					fx.h.jobs[id] = j
					fx.h.retentionRefreshLocked(j)
				}
			}
			fx.h.jobs["running"] = &hostedJob{row: HostedJobRow{ID: "running", Owner: "0", State: HostedRunning}, out: fx.h.rings.NewJob("")}
			fx.h.retentionRefreshLocked(fx.h.jobs["running"])
			if mode == "count" {
				fx.h.opts.MaxHistoryJobs = 8
			}
			if mode == "bytes" {
				fx.h.opts.MaxHistoryJobs = HostedMaxHistoryJobs
				fx.h.opts.MaxResidentBytes = 10 * fx.h.residentBytesLocked(fx.h.jobs["running"])
			}
			var used int64
			finished := 0
			shares, eligible := map[string]int{}, map[string]int{}
			var candidates []*hostedJob
			for _, j := range fx.h.jobs {
				used += fx.h.residentBytesLocked(j)
				if !j.row.Terminal() {
					continue
				}
				finished++
				shares[j.row.Owner]++
				if j.row.Notice != NoticePending {
					candidates = append(candidates, j)
					eligible[j.row.Owner]++
				}
			}
			older := func(a, b *hostedJob) bool {
				if a.row.EndedAt != b.row.EndedAt {
					return a.row.EndedAt < b.row.EndedAt
				}
				if a.endSeq != b.endSeq {
					return a.endSeq < b.endSeq
				}
				if a.row.StartedAt != b.row.StartedAt {
					return a.row.StartedAt < b.row.StartedAt
				}
				return a.row.ID < b.row.ID
			}
			var want []string
			for len(candidates) > 0 && (used > fx.h.opts.MaxResidentBytes || finished > fx.h.opts.MaxHistoryJobs) {
				victim, oldest := -1, 0
				for i, j := range candidates {
					if older(j, candidates[oldest]) {
						oldest = i
					}
					if eligible[j.row.Owner] <= fx.h.opts.MinOwnerRetained {
						continue
					}
					if victim < 0 || shares[j.row.Owner] > shares[candidates[victim].row.Owner] ||
						(shares[j.row.Owner] == shares[candidates[victim].row.Owner] && older(j, candidates[victim])) {
						victim = i
					}
				}
				if victim < 0 {
					victim = oldest
				}
				old := candidates[victim]
				want = append(want, old.row.ID)
				used -= fx.h.residentBytesLocked(old)
				finished--
				shares[old.row.Owner]--
				eligible[old.row.Owner]--
				candidates = append(candidates[:victim], candidates[victim+1:]...)
			}
			fx.h.pruneBeforeAdmit()
			got := fx.store.deleted
			for len(got) > 0 && len(want) > 0 && got[0] == want[0] {
				got, want = got[1:], want[1:]
			}
			if !slices.Equal(got, want) {
				t.Fatalf("evictions after %d matches: got %v, want %v", len(fx.store.deleted)-len(got), got, want)
			}
			assertRetentionIndex(t, fx.h)
		})
	}
}
