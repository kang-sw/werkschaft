package wsauditstore

import (
	"strings"
	"testing"
	"time"
)

func TestLimitsRawDefaultsAndConversion(t *testing.T) {
	l := DefaultLimits()
	if l.SessionBytes != 256*mib || l.TotalBytes != 10240*mib || l.RawBytes != 1024*mib || l.BodyBytes != 1024*kib || l.Retention != 180*24*time.Hour {
		t.Fatalf("defaults: %+v", l)
	}
	for _, raw := range []string{"", "32"} {
		values := map[string]string{KeyTotalCapMiB: "64", KeyRetentionDays: "7"}
		if raw != "" {
			values[KeyRawCapMiB] = raw
		}
		got, w := LimitsFromValues(values)
		want := int64(64 * mib)
		if raw != "" {
			want = 32 * mib
		}
		if len(w) != 0 || got.RawBytes != want || got.Retention != 7*24*time.Hour || got.TotalBytes != 64*mib || got.Validate() != nil {
			t.Fatalf("converted: %+v %v", got, w)
		}
	}
	if got := Keys(); got[len(got)-1] != KeyRawCapMiB {
		t.Fatal(got)
	}
}

func TestLimitsRawValidateClampAndEffective(t *testing.T) {
	for _, raw := range []int64{1, 10241 * mib} {
		l := DefaultLimits()
		l.RawBytes = raw
		if err := l.Validate(); err == nil || !strings.Contains(err.Error(), KeyRawCapMiB) {
			t.Fatalf("invalid RAW %d: %v", raw, err)
		}
		got, w := l.Clamp()
		want := l.TotalBytes
		if raw == 1 {
			want = (l.SegmentBytes() + mib - 1) / mib * mib
		}
		if len(w) != 1 || got.RawBytes != want || got.Validate() != nil {
			t.Fatalf("clamp: %+v %v", got, w)
		}
	}
	for _, raw := range []int64{0, 1024 * mib} {
		l := DefaultLimits()
		l.RawBytes = raw
		if got, w := l.Clamp(); got != l || len(w) != 0 {
			t.Fatalf("valid clamp: %+v %v", got, w)
		}
		want := raw
		if raw == 0 {
			want = l.TotalBytes
		}
		if l.EffectiveRawBytes() != want {
			t.Fatal(l)
		}
	}
	l := DefaultLimits()
	l.RawBytes = l.TotalBytes + 1
	if l.EffectiveRawBytes() != l.TotalBytes {
		t.Fatal(l)
	}
	// A valid fractional-byte cap below the rounded floor must stay unchanged.
	l = DefaultLimits()
	l.SessionBytes = 17 * mib
	l.BodyBytes = 4 * kib
	l.RawBytes = l.SegmentBytes()
	if got, w := l.Clamp(); got != l || len(w) != 0 {
		t.Fatalf("fractional clamp: %+v %v", got, w)
	}
}
