package wsinbox

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestClaimReadersInvalidateCachedNames(t *testing.T) {
	for _, reader := range []string{"names", "pending"} {
		t.Run(reader, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "inbox")
			read := func(committed []string) []string {
				t.Helper()
				if reader == "names" {
					names, err := ClaimNamesWithin(dir, time.Hour)
					if err != nil {
						t.Fatal(err)
					}
					return names
				}
				records, err := PendingClaimsWithin(dir, time.Hour, committed)
				if err != nil {
					t.Fatal(err)
				}
				var names []string
				for _, rec := range records {
					names = append(names, rec.Name)
				}
				return names
			}
			if got := read(nil); len(got) != 0 {
				t.Fatalf("initial claims = %v", got)
			}
			name, _ := send(t, dir, "claimed input")
			held, err := Held(dir)
			if err != nil {
				t.Fatal(err)
			}
			claimed, err := ClaimInputs(dir, held)
			if err != nil || len(claimed) != 1 {
				t.Fatalf("claim = %v, %v", claimed, err)
			}
			if got := read(nil); !slices.Equal(got, []string{name}) {
				t.Fatalf("after claim = %v", got)
			}
			if reader == "pending" {
				if got := read([]string{name}); len(got) != 0 {
					t.Fatalf("committed claims = %v", got)
				}
			}
			if err := AcknowledgeClaims(dir, []string{name}); err != nil {
				t.Fatal(err)
			}
			if got := read(nil); len(got) != 0 {
				t.Fatalf("after acknowledge = %v", got)
			}
			name, _ = send(t, dir, "discarded input")
			held, err = Held(dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ClaimInputs(dir, held); err != nil {
				t.Fatal(err)
			}
			if got := read(nil); !slices.Equal(got, []string{name}) {
				t.Fatalf("before discard = %v", got)
			}
			if err := DiscardClaims(dir); err != nil {
				t.Fatal(err)
			}
			if got := read(nil); len(got) != 0 {
				t.Fatalf("after discard = %v", got)
			}
		})
	}
}
