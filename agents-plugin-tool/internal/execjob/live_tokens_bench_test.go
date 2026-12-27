package execjob

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wsredact"
)

// The job and the read are BenchmarkTailRunningJob32MiB/32MiB's, so its result
// is the cost without a lookup.
func BenchmarkLiveTokenTail(b *testing.B) {
	for _, bench := range []struct {
		name string
		live int
	}{{"empty", 0}, {"1024", 1024}} {
		b.Run(bench.name, func(b *testing.B) {
			values := make([]string, bench.live)
			for i := range values {
				sum := sha256.Sum256([]byte(fmt.Sprintf("synthetic live token %d", i)))
				values[i] = hex.EncodeToString(sum[:])
			}
			snapshot := wsredact.NewLiveTokens(values, nil, nil)
			r := NewOutputRings(RingOptions{RAMBytes: -1, IdleTTL: -1,
				LiveTokens: func() *wsredact.LiveTokens { return snapshot }})
			j := r.NewJob("bench")
			record := bytes.Repeat([]byte("x\n"), 64)
			for i := 0; i < 32<<20/len(record); i++ {
				r.Append(j, StreamStdout+Stream(i%2), record)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if got := j.Tail(StreamCombined, 65536); len(got.Data) != 65536 {
					b.Fatal(len(got.Data))
				}
			}
		})
	}
}
