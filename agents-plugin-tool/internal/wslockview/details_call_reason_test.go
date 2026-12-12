package wslockview

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/execjob"
	"strings"
	"testing"
)

func TestDetailsCallReason(t *testing.T) {
	p, _ := fixture(t)
	p.own["owned"] = execjob.LockMeta{CallReason: "verify fixtures", Command: "go test", Cwd: "/repo"}
	for _, domain := range []string{"owned", "external"} {
		d := p.details(domain)
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if domain == "owned" {
			if d.CallReason != "verify fixtures" || d.Command != "go test" || !strings.Contains(string(raw), `"call_reason":"verify fixtures"`) {
				t.Fatalf("details=%+v json=%s", d, raw)
			}
		} else if d.CallReason != "" || strings.Contains(string(raw), "call_reason") {
			t.Fatalf("external=%s", raw)
		}
	}
	p.own["owned"] = execjob.LockMeta{Command: "go test"}
	if got := p.details("owned").CallReason; got != "" {
		t.Fatalf("reason survived replacement: %q", got)
	}
}
