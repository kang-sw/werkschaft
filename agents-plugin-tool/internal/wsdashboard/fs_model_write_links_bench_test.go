package wsdashboard

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
)

// BenchmarkModelFileWriteProtectionLinkBudget times the worst case of the
// multiply linked destination walk: a full write of an unrelated hard linked
// file outside a protected cache that holds exactly one entry more than the
// walk budget (the bulk directory is itself an entry), so every iteration spends the whole budget and then refuses. Each
// iteration's wsfs.Files.Write builds fresh guards; fixture setup and cleanup
// are excluded from the measurement. Run it opt-in, for example with
// -run '^$' -bench '^BenchmarkModelFileWriteProtectionLinkBudget$' -benchtime=1x.
func BenchmarkModelFileWriteProtectionLinkBudget(b *testing.B) {
	f := newModelWriteFixture(b)
	bulk := filepath.Join(f.conn, "bulk")
	if err := os.MkdirAll(bulk, 0o700); err != nil {
		b.Fatal(err)
	}
	// The cache root's only entry is bulk, which counts as one entry, so
	// exactly modelLinkWalkBudget files inside it make budget+1 entries.
	for i := 0; i < modelLinkWalkBudget; i++ {
		if err := os.WriteFile(filepath.Join(bulk, strconv.Itoa(i)), nil, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	destination := filepath.Join(f.work, "destination.txt")
	if err := os.WriteFile(destination, []byte("original"), 0o600); err != nil {
		b.Fatal(err)
	}
	if err := os.Link(destination, filepath.Join(f.work, "twin.txt")); err != nil {
		b.Skipf("hard link unsupported: %v", err)
	}
	raw, err := json.Marshal(map[string]string{"path": destination, "content": "changed"})
	if err != nil {
		b.Fatal(err)
	}
	files := modelWriteFiles(f.work, wsfs.AuthorityFull, f.opts(), 0, nil)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := files.Write(context.Background(), raw)
		if err == nil || !strings.Contains(err.Error(), "entry budget exhausted") {
			b.StopTimer()
			b.Fatalf("write = %v, want a budget exhaustion refusal", err)
		}
	}
	b.StopTimer()
}
