package wsdashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSessionRetentionPruneAndRail(t *testing.T) {
	if RegistryRetention != 180*24*time.Hour {
		t.Fatalf("default retention = %s", RegistryRetention)
	}
	defaultDays := int(RegistryRetention / (24 * time.Hour))
	for _, days := range []int{5, defaultDays, 365} {
		for _, requested := range []int{0, 7, defaultDays} {
			t.Run(fmt.Sprintf("policy%d/request%d", days, requested), func(t *testing.T) {
				reads := 0
				opts := DaemonOptions{Dir: t.TempDir(), Home: t.TempDir()}
				if days != defaultDays {
					opts.Config = &ConfigBackend{LoadSessionRetention: func() time.Duration { reads++; return time.Duration(days) * 24 * time.Hour }}
				}
				d, err := StartDaemon(opts)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { d.Close() })
				now := time.Now()
				for _, age := range []int{10, 31, 46, 181, 366} {
					reg := Registration{ReplyID: fmt.Sprintf("ended%03d", age), Project: "/tmp/p", EndedAt: stampFor(now.Add(-time.Duration(age) * 24 * time.Hour))}
					if err := WriteRegistration(d.dir, reg); err != nil {
						t.Fatal(err)
					}
				}
				// Omitted, old-client 7-day, and default-retention requests all respect the floor.
				body := `{}`
				if requested > 0 {
					body = fmt.Sprintf(`{"retention_ns":%d}`, time.Duration(requested)*24*time.Hour)
				}
				req := httptest.NewRequest(http.MethodPost, endpointURL(d.Endpoint(), MetaPrunePath), strings.NewReader(body))
				req.RemoteAddr = "127.0.0.1:12345"
				req.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
				res := httptest.NewRecorder()
				d.handleMetaPrune(res, req)
				if res.Code != http.StatusOK {
					t.Fatalf("prune status %d: %s", res.Code, res.Body.String())
				}
				for _, age := range []int{10, 31, 46, 181, 366} {
					_, err := os.Stat(SessionDir(d.dir, fmt.Sprintf("ended%03d", age)))
					if (age > max(days, requested)) != os.IsNotExist(err) {
						t.Errorf("age %d: stat %v (retention %d)", age, err, days)
					}
				}
				reg := Registration{ReplyID: "countdown", Harness: "claude", EndedAt: stampFor(now)}
				row := railRow(railInput{Session: Session{Registration: reg}, Retention: d.sessionRetention()}, false, now)
				if want := now.Truncate(time.Second).Add(time.Duration(days) * 24 * time.Hour).UnixMilli(); row.DeleteAt != want {
					t.Fatalf("deadline %d, want %d", row.DeleteAt, want)
				}
				// Re-seed and exercise the hourly policy independently of client input.
				for _, age := range []int{10, 31, 46, 181, 366} {
					reg := Registration{ReplyID: fmt.Sprintf("hourly%03d", age), Project: "/tmp/p", EndedAt: stampFor(now.Add(-time.Duration(age) * 24 * time.Hour))}
					if err := WriteRegistration(d.dir, reg); err != nil {
						t.Fatal(err)
					}
				}
				d.pruneSessionsTick(now)
				for _, age := range []int{10, 31, 46, 181, 366} {
					_, err := os.Stat(SessionDir(d.dir, fmt.Sprintf("hourly%03d", age)))
					if (age > days) != os.IsNotExist(err) {
						t.Errorf("hourly age %d: stat %v (retention %d)", age, err, days)
					}
				}
				if days != defaultDays && reads != 1 {
					t.Fatalf("retention config read %d times, want startup only", reads)
				}
			})
		}
	}
}
