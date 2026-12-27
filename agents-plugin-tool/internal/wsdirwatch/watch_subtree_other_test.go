//go:build !windows

package wsdirwatch

import (
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWatchSubtreeIsUnsupportedOffWindows(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	s, err := WatchSubtree(root, func([]string) { t.Error("unexpected change") }, func(error) { t.Error("unexpected failure") })
	if s != nil || !errors.Is(err, ErrSubtreeUnsupported) {
		t.Fatalf("WatchSubtree(%s) = (%v, %v), want (nil, ErrSubtreeUnsupported)", root, s, err)
	}
}
