package wsdo

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCallBudgetContextCarrier(t *testing.T) {
	if _, ok := CallBudgetFrom(context.Background()); ok {
		t.Fatal("direct context reported a ws/do budget")
	}
	//nolint:staticcheck // nil ctx is part of the documented contract.
	if _, ok := CallBudgetFrom(nil); ok {
		t.Fatal("nil context reported a ws/do budget")
	}
	ctx := WithCallBudget(context.Background(), CallBudget{})
	b, ok := CallBudgetFrom(ctx)
	if !ok || b.Max() != DefaultCallPayloadBytes || b.MaxPayloadBytes != DefaultCallPayloadBytes {
		t.Fatalf("zero budget did not normalize: %+v %v", b, ok)
	}
	if DefaultCallBudget().Max() != 4<<20 || DefaultLimits().MaxStringBytes != DefaultCallPayloadBytes {
		t.Fatal("inner ceiling and Goja string ceiling must both be 4 MiB")
	}
}

func TestCallBudgetClampAndFits(t *testing.T) {
	b := CallBudget{MaxPayloadBytes: 100}
	for in, want := range map[int]int{-1: 100, 0: 100, 1: 1, 100: 100, 101: 100, 1 << 30: 100} {
		if got := b.Clamp(in); got != want {
			t.Fatalf("Clamp(%d)=%d want %d", in, got, want)
		}
	}
	if !b.Fits(100) || b.Fits(101) {
		t.Fatal("Fits boundary")
	}
}

func TestCallBudgetExceededMessage(t *testing.T) {
	b := DefaultCallBudget()
	err := b.Exceeded("fs.read", 5<<20, "offset/limit, or max_bytes for a truncated slice")
	if !errors.Is(err, ErrPayloadCeiling) {
		t.Fatal(err)
	}
	for _, want := range []string{"fs.read: ", "payload of 5242880 bytes", "4194304 bytes (4 MiB)", "nothing was returned", "offset/limit, or max_bytes"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%q missing %q", err, want)
		}
	}
	streamed := b.Exceeded("web.fetch", -1, "")
	for _, want := range []string{"more than 4194304 bytes", "no chunking arguments"} {
		if !strings.Contains(streamed.Error(), want) {
			t.Fatalf("%q missing %q", streamed, want)
		}
	}
}
