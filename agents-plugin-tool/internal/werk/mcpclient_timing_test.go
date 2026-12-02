//go:build timing

package werk

import (
	"testing"
	"time"
)

func TestMCPRetryAfterDelayTiming(t *testing.T) {
	var firstAt, secondAt time.Time
	attempts := runPositiveRetryAfterCall(t, func(n int32) {
		if n == 1 {
			firstAt = time.Now()
			return
		}
		secondAt = time.Now()
	})
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
	if elapsed := secondAt.Sub(firstAt); elapsed < 900*time.Millisecond {
		t.Fatalf("retry delay = %v, expected >= 900ms honoring Retry-After: 1 rather than 250ms base backoff", elapsed)
	}
}
