//go:build browser

package wsdashboard

import "testing"

func TestComposerOutboxResilienceClient(t *testing.T) {
	runNodeTestSuite(t, "testdata/composer-outbox-resilience.test.cjs")
}

func TestSteerOutboxClient(t *testing.T) {
	runNodeTestSuite(t, "testdata/steer-outbox.test.cjs")
}
