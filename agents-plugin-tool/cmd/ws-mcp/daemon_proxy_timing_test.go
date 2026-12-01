//go:build heavy && timing

package main

import (
	"testing"
	"time"
)

func TestHostedMailboxNamedMailWakeLatency(t *testing.T) {
	testHostedNamedMail(t, func(start time.Time) {
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("named-mail wait returned %v after send; budget 3s", elapsed)
		}
	})
}
