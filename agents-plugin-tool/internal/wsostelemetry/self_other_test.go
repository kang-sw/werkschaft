//go:build !windows && !linux && !darwin

package wsostelemetry

import "testing"

func TestSelfCollectorUnsupported(t *testing.T) {
	smokeSelfCollector(t, NewSelfCollector(), SelfCapabilities{})
}
