package wsholder

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStopAllCountsDomainSurvivors(t *testing.T) {
	for _, fenced := range []bool{false, true} {
		t.Run(map[bool]string{false: "StopAll", true: "StopAllFenced"}[fenced], func(t *testing.T) {
			m := New(Options{Dir: t.TempDir()})
			defer m.Close()
			called := 0
			m.SetDomainSurvivors(func() []StopFailure {
				called++
				_ = m.List() // The hook must run outside the manager mutex.
				return []StopFailure{{Info: Info{ID: "ended-holder"}, LockDomain: "surviving-domain", Error: "non-empty or unknown domain"}}
			})
			var result StopAllResult
			if fenced {
				var release func()
				result, release = m.StopAllFenced()
				if !m.stopping {
					t.Fatal("launch fence was released before domain report")
				}
				release()
			} else {
				result = m.StopAll()
			}
			if called != 1 || len(result.Remaining) != 1 || result.Remaining[0].LockDomain != "surviving-domain" || m.stopping {
				t.Fatalf("called=%d stopping=%t result=%+v", called, m.stopping, result)
			}
			raw, err := json.Marshal(result)
			if err != nil || !strings.Contains(string(raw), `"lock_domain":"surviving-domain"`) {
				t.Fatalf("report=%s %v", raw, err)
			}
		})
	}
}
func TestDomainSurvivorRemovesStoppedClaim(t *testing.T) {
	result := StopAllResult{Stopped: []string{"clean", "ended-holder"}, Remaining: []StopFailure{}}
	result.AddDomainSurvivors([]StopFailure{{Info: Info{ID: "ended-holder"}, LockDomain: "domain"}})
	if len(result.Stopped) != 1 || result.Stopped[0] != "clean" || len(result.Remaining) != 1 {
		t.Fatalf("%+v", result)
	}
}
