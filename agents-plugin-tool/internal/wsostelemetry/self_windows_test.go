//go:build windows

package wsostelemetry

import "testing"

func TestSelfCollectorWindows(t *testing.T) {
	smokeSelfCollector(t, NewSelfCollector(), SelfCapabilities{
		OSCPU: true, OSIOOps: true, OSIOOther: true, OSIOBytes: true,
		IOBytesKind: IOBytesTransfer, RSS: true,
	})
}
