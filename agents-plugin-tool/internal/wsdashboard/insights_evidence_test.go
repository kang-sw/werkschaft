package wsdashboard

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsredact"
)

func TestInsightsEvidenceQuoteBoundedRedaction(t *testing.T) {
	for _, text := range []string{
		"ordinary short quote", "  token=secret-value  ", "https://user:password@host/path?token=value",
		strings.Repeat("한🙂", insightsEvidenceQuoteRunes),
	} {
		want := []rune(wsredact.Secrets(strings.TrimSpace(text)))
		if len(want) > insightsEvidenceQuoteRunes {
			want = want[:insightsEvidenceQuoteRunes]
		}
		if got := insightsEvidenceQuote(text); got != string(want) {
			t.Fatalf("ordinary quote=%q want=%q", got, string(want))
		}
	}
	text := strings.Repeat("한🙂", 1<<18)
	input, head := insightsEvidenceRedactionInput(text)
	if len(input) > insightsEvidenceHeadBytes+insightsEvidenceLookaheadBytes || head > insightsEvidenceHeadBytes || !utf8.ValidString(input) || !utf8.ValidString(input[:head]) {
		t.Fatalf("unbounded or split input: bytes=%d head=%d", len(input), head)
	}
	if got := insightsEvidenceQuote(text); utf8.RuneCountInString(got) != insightsEvidenceQuoteRunes || !utf8.ValidString(got) {
		t.Fatal("large multibyte quote violated rune cap")
	}
}

func TestInsightsEvidenceQuoteCredentialCutoffs(t *testing.T) {
	// The long first assignment collapses so credentials at the raw byte
	// boundary would enter the displayed quote if lookahead were not excluded.
	prefixAt := func(at int) string { return "token=" + strings.Repeat("x", at-7) + " " }
	limit := insightsEvidenceHeadBytes + insightsEvidenceLookaheadBytes
	for name, secret := range map[string]string{
		"openai":        "sk-proj-" + strings.Repeat("Z", 80),
		"github":        "github_pat_" + strings.Repeat("Z", 80),
		"aws":           "AKIA" + strings.Repeat("Z", 80),
		"jwt":           "eyJ" + strings.Repeat("Z", 80) + ".payload.signature",
		"assignment":    "password=\"" + strings.Repeat("Z", limit) + "\"",
		"flag":          "--api-key \"" + strings.Repeat("Z", limit) + "\"",
		"authorization": "Authorization: Bearer " + strings.Repeat("Z", limit),
		"pem":           "-----BEGIN PRIVATE KEY-----" + strings.Repeat("Z", limit) + "-----END PRIVATE KEY-----",
		"url_query":     "https://host/?token=" + strings.Repeat("Z", limit),
	} {
		for _, at := range []int{insightsEvidenceQuoteRunes - 5, insightsEvidenceHeadBytes - 5, limit - 5} {
			t.Run(fmt.Sprintf("%s/%d", name, at), func(t *testing.T) {
				text := prefixAt(at) + secret + strings.Repeat(" tail", limit)
				got := insightsEvidenceQuote(text)
				if strings.Contains(got, "Z") || utf8.RuneCountInString(got) > insightsEvidenceQuoteRunes {
					t.Fatalf("credential fragment at cutoff: %q", got)
				}
			})
		}
	}
	// Userinfo is the rule with unbounded right context: '@' may be far past
	// the lookahead, including at either side of its exact cutoff.
	for _, at := range []int{limit - 1, limit, limit + 1, limit * 100} {
		text := "HTTPS://visible-secret" + strings.Repeat("Z", at-len("HTTPS://visible-secret")) + "@host/path"
		got := insightsEvidenceQuote(text)
		if strings.Contains(got, "visible-secret") || strings.Contains(got, "Z") || !strings.Contains(got, wsredact.Mask) {
			t.Fatalf("userinfo terminator at %d leaked: %q", at, got)
		}
	}
	// Even a credential starting just before the displayed rune cap must
	// retain enough context for the token's minimum length to match.
	text := strings.Repeat("a", insightsEvidenceQuoteRunes-5) + " sk-proj-" + strings.Repeat("Z", limit)
	if got := insightsEvidenceQuote(text); strings.Contains(got, "sk-") || strings.Contains(got, "Z") {
		t.Fatalf("rune boundary leaked token head: %q", got)
	}
}

func TestInsightsEvidenceCacheHysteresis(t *testing.T) {
	h := watermarkHost()
	now := time.Unix(1, 0)
	add := func(session string, n int, at time.Time) {
		records := make([]wslive.RingRecord, n)
		for i := range records {
			records[i] = wslive.RingRecord{Name: fmt.Sprintf("%05d", i), At: at, RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "quote"}}
		}
		rememberFullInsightsEvidence(h, wsinsights.Session{ID: session}, records)
	}
	add("old", 1, now)
	add("kept", insightsEvidenceCacheItems-1, now.Add(time.Hour))
	add("slack", insightsEvidenceCacheSlack, now.Add(2*time.Hour))
	if len(h.evidence) != insightsEvidenceCacheItems+insightsEvidenceCacheSlack || !h.evidenceHydrated["old"] || h.evidenceEpoch["old"] != 0 {
		t.Fatal("cache trimmed before its high watermark")
	}
	add("new", 1, now.Add(3*time.Hour))
	if len(h.evidence) != insightsEvidenceCacheItems || h.evidenceHydrated["old"] || h.evidenceEpoch["old"] != 1 || !h.evidenceHydrated["slack"] || !h.evidenceHydrated["new"] {
		t.Fatal("trim failed to clear only evicted sessions' hydration")
	}
	// Equal timestamps retain the lexically first source refs, deterministically.
	if _, ok := h.evidence["kept/03582"]; !ok {
		t.Fatal("trim discarded newest retained tie")
	}
	if _, ok := h.evidence["kept/03583"]; ok {
		t.Fatal("trim retained source ref past tie boundary")
	}
	epoch := h.evidenceEpoch["kept"]
	add("next", 1, now.Add(4*time.Hour))
	if len(h.evidence) != insightsEvidenceCacheItems+1 || h.evidenceEpoch["kept"] != epoch {
		t.Fatal("cache rebuilt again inside hysteresis window")
	}
}
