//go:build browser

package wsdashboard

import "testing"

func TestShaderPackFeedClient(t *testing.T) {
	runNodeTestSuite(t, "testdata/shader-pack-feed.test.cjs")
}
