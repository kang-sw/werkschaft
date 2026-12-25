package wsdirwatch

import (
	"errors"
	"testing"
)

func TestWatchSubtreeRejectsEmptyRootAndKeepsSentinelsDistinct(t *testing.T) {
	s, err := WatchSubtree("", func([]string) { t.Error("unexpected change") }, func(error) { t.Error("unexpected failure") })
	if err == nil || s != nil {
		t.Fatalf("WatchSubtree(\"\") = (%v, %v), want (nil, error)", s, err)
	}
	if errors.Is(err, ErrSubtreeUnsupported) || errors.Is(err, ErrSubtreeOverflow) {
		t.Fatalf("empty root error %v must be an argument error, not a sentinel", err)
	}
	if errors.Is(ErrSubtreeUnsupported, ErrSubtreeOverflow) || errors.Is(ErrSubtreeOverflow, ErrSubtreeUnsupported) {
		t.Fatal("ErrSubtreeUnsupported and ErrSubtreeOverflow must not match each other")
	}
	if !errors.Is(ErrSubtreeUnsupported, errors.ErrUnsupported) {
		t.Fatal("ErrSubtreeUnsupported must wrap errors.ErrUnsupported")
	}
}
