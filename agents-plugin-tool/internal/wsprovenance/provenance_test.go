package wsprovenance

import (
	"encoding/json"
	"testing"
)

func TestTrailerFixedOrderAndOmission(t *testing.T) {
	full := Provenance{
		Harness: "claude", Model: "opus", Provider: "anthropic", Effort: "high", Tier: "large",
		Playbook: "delegate-implementer", WT: "0123abcd", ReplyID: "r-secret", Branch: "impl/x",
		Kind: KindCommit, CreatedAt: "2026-12-10T00:00:00Z",
	}
	want := "WS-Agent: harness=claude model=opus effort=high tier=large playbook=delegate-implementer wt=0123abcd"
	if got := full.Trailer(); got != want {
		t.Fatalf("Trailer() = %q, want %q", got, want)
	}
	partial := Provenance{Model: "gpt", WT: "deadbeef", ReplyID: "r-secret", Branch: "main"}
	if got, want := partial.Trailer(), "WS-Agent: model=gpt wt=deadbeef"; got != want {
		t.Fatalf("partial Trailer() = %q, want %q", got, want)
	}
}

func TestTrailerEmptyWhenNoTrailerField(t *testing.T) {
	c := Provenance{Provider: "anthropic", ReplyID: "r", Branch: "b", Kind: KindMerge, CreatedAt: "t", Model: "  "}
	if got := c.Trailer(); got != "" {
		t.Fatalf("Trailer() = %q, want empty", got)
	}
}

func TestTrailerSanitizesValues(t *testing.T) {
	c := Provenance{Model: "a b\tc\nd"}
	if got, want := c.Trailer(), "WS-Agent: model=a_b_c_d"; got != want {
		t.Fatalf("Trailer() = %q, want %q", got, want)
	}
}

func TestCommitJSONOmitsEmpty(t *testing.T) {
	raw, err := json.Marshal(Provenance{Harness: "codex", Kind: KindCommit})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), `{"harness":"codex","kind":"commit"}`; got != want {
		t.Fatalf("json = %s, want %s", got, want)
	}
}
