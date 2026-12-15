package wsdashboard

import (
	"encoding/base64"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestRailHistoryCursorRoundTrip(t *testing.T) {
	want := wsmeta.CatalogCursor{BucketDate: "20261214", ArchiveActivity: 1765700000123, ReplyID: "jollyamberotter"}
	tok := encodeRailHistoryCursor(want)
	got, err := decodeRailHistoryCursor(tok)
	if err != nil || got == nil || *got != want {
		t.Fatalf("round trip = %+v, %v; want %+v", got, err, want)
	}
	if first, err := decodeRailHistoryCursor(""); first != nil || err != nil {
		t.Fatalf("empty token = %+v, %v; want first page", first, err)
	}
}

func TestRailHistoryCursorRejectsMalformed(t *testing.T) {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for name, tok := range map[string]string{
		"not base64":   "%%%",
		"padded":       base64.URLEncoding.EncodeToString([]byte("v1:20261214:1:jollyamberotter")) + "==",
		"wrong ver":    enc("v2:20261214:1:jollyamberotter"),
		"bad bucket":   enc("v1:20261340:1:jollyamberotter"),
		"bad activity": enc("v1:20261214:x:jollyamberotter"),
		"bad id":       enc("v1:20261214:1:../etc"),
		"extra field":  enc("v1:20261214:1:jollyamberotter:x"),
	} {
		if c, err := decodeRailHistoryCursor(tok); err == nil {
			t.Errorf("%s: decode(%q) = %+v, want error", name, tok, c)
		}
	}
}

func TestRailHistoryLimitAndSince(t *testing.T) {
	for raw, want := range map[string]int{"": railHistoryDefaultLimit, "0": 1, "-5": 1, "7": 7, "999": railHistoryMaxLimit} {
		if got, err := parseRailHistoryLimit(raw); err != nil || got != want {
			t.Errorf("limit %q = %d, %v; want %d", raw, got, err, want)
		}
	}
	if _, err := parseRailHistoryLimit("ten"); err == nil {
		t.Error("non-numeric limit accepted")
	}
	if got, err := parseRailHistorySince("42"); err != nil || got != 42 {
		t.Errorf("since 42 = %d, %v", got, err)
	}
	for _, raw := range []string{"", "-1", "x"} {
		if _, err := parseRailHistorySince(raw); err == nil {
			t.Errorf("since %q accepted", raw)
		}
	}
}
