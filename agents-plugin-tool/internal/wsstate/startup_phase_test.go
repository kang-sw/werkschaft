package wsstate

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestStartupObservabilityDelta(t *testing.T) {
	p := StartupPhase{started: time.Unix(0, 0), finished: time.Unix(0, 12000000), before: map[string]int64{"file_io_total": 5, "file_io_stat": 3, "file_io_open": 9}, after: map[string]int64{"file_io_site:test": 99, "file_io_total": 7, "file_io_stat": 5, "file_io_open": 1}}
	var b bytes.Buffer
	p.Log(&b, "dashboard", "test")
	if strings.Contains(b.String(), "file_io_site:") {
		t.Fatal("source sites must not inflate phase summaries")
	}
	for _, want := range []string{"phase=test ms=12 file_io_total=2", "file_io_stat=2", "file_io_open=0", "file_io_atomic_replace=0"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %s: %s", want, b.String())
		}
	}
}
