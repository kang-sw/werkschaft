package wsagent

import (
	"encoding/hex"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// Generated, deterministic fixtures keep the historical failure examples small
// and offline. Distinct printable bytes also isolate the no-progress cap from
// repetition, entropy, and tag detection.
func degenerationDistinct(n int) string {
	r := rand.New(rand.NewSource(261216))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(33 + r.Intn(90))
	}
	return string(b)
}

func degenerationExactShortRepeat(token string) string {
	matched := degenerationShortRepeatMinMatch
	period := len(token)
	total := matched + period
	repeats := (total + period - 1) / period
	return strings.Repeat(token, repeats)[:total]
}

func degenerationHealthyCorpus(n int) string {
	var corpus strings.Builder
	corpus.Grow(n)
	r := rand.New(rand.NewSource(261218))
	words := []string{"stream", "boundary", "request", "distinct", "response", "history", "storage", "normal", "reasoning", "context", "window", "signal", "source", "adapter", "segment", "reopen", "policy", "healthy"}
	for corpus.Len() < n {
		var id [24]byte
		_, _ = r.Read(id[:])
		fmt.Fprintf(&corpus, "// decision %x: ", id[:8])
		for i := 0; i < 11; i++ {
			fmt.Fprintf(&corpus, "%s ", words[r.Intn(len(words))])
		}
		fmt.Fprintf(&corpus, "\nconst token_%x = %q\n", id[:6], hex.EncodeToString(id[:]))
		fmt.Fprintf(&corpus, "func step_%x(input string) string { return input + %q }\n", id[:5], words[r.Intn(len(words))])
	}
	return corpus.String()[:n]
}

func degenerationLowEntropy(n int) string {
	r := rand.New(rand.NewSource(261219))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + r.Intn(4))
	}
	return string(b)
}

func degenerationFeedChunks(d *degenerationDetector, s string, chunk int) *degenerationTrip {
	for start := 0; start < len(s); start += chunk {
		end := min(start+chunk, len(s))
		if trip := d.Feed(s[start:end]); trip != nil {
			return trip
		}
	}
	return nil
}

func degenerationCheckSample(t *testing.T, sample string) {
	t.Helper()
	if len(sample) > 128 || !utf8.ValidString(sample) {
		t.Fatalf("sample must be valid UTF-8 and <=128 bytes: %q (%d bytes)", sample, len(sample))
	}
	if strings.TrimSpace(sample) != sample || strings.Contains(sample, "  ") {
		t.Errorf("sample whitespace is not collapsed: %q", sample)
	}
	for _, r := range sample {
		if unicode.IsControl(r) || unicode.IsSpace(r) && r != ' ' {
			t.Errorf("sample contains control/uncollapsed whitespace U+%04X", r)
		}
	}
}

func TestDegenerationEveryShortPeriodThresholdAndChunkInvariant(t *testing.T) {
	for period := 1; period <= 64; period++ {
		t.Run(fmt.Sprintf("period-%d", period), func(t *testing.T) {
			pattern := make([]byte, period)
			for i := range pattern {
				pattern[i] = byte('!' + i)
			}
			wantBytes := 32 * period
			if period <= 4 {
				wantBytes = degenerationShortRepeatMinMatch + period
			}
			payload := strings.Repeat(string(pattern), (wantBytes+period-1)/period)[:wantBytes]
			for _, chunk := range []int{1, 2, 7, 31, 64, 257, len(payload)} {
				var d degenerationDetector
				if trip := degenerationFeedChunks(&d, payload[:len(payload)-1], chunk); trip != nil {
					t.Fatalf("chunk=%d: premature trip %+v", chunk, trip)
				}
				trip := d.Feed(payload[len(payload)-1:])
				if trip == nil || trip.signal != "repetition" || trip.bytes != wantBytes {
					t.Fatalf("chunk=%d: threshold trip = %+v", chunk, trip)
				}
				degenerationCheckSample(t, trip.sample)
				if again := d.Feed(payload); again != nil {
					t.Fatalf("latched detector emitted a second trip: %+v", again)
				}
				d.Reset()
				if got := d.Feed(payload); got == nil || got.bytes != trip.bytes || got.signal != trip.signal || got.sample != trip.sample {
					t.Fatalf("reset changed trip: %+v, want %+v", got, trip)
				}
			}
		})
	}
}

func TestDegenerationSignalsAndChunkInvariant(t *testing.T) {
	// Vary the text between tags so this tests the tag signal rather than
	// accidentally satisfying the short-period signal first.
	tags := degenerationDistinct(1152) // eighth closing tag ends at exactly 2 KiB
	for i := 0; i < 8; i++ {
		tags += degenerationDistinct(800)[i*100:(i+1)*100] + "</parameter>"
	}
	r := rand.New(rand.NewSource(7))
	lowEntropy := make([]byte, 4*1024)
	for i := range lowEntropy {
		lowEntropy[i] = byte('a' + r.Intn(4))
	}
	for _, tc := range []struct {
		name, payload, signal string
		at                    int
	}{
		{"broken closing tags", strings.Repeat("</parameter>", 400), "repetition", 32 * len("</parameter>")},
		{"Arabic conjunction", degenerationExactShortRepeat("و"), "repetition", degenerationShortRepeatMinMatch + len("و")},
		{"scattered broken tags", tags, "broken_tool_tag", len(tags)},
		{"low entropy", string(lowEntropy), "entropy_collapse", 4 * 1024},
		{"sustained compression", strings.Repeat(degenerationDistinct(257), 24), "entropy_collapse", 4 * 1024},
		{"no tool progress", degenerationDistinct(96 * 1024), "no_tool_progress", 96 * 1024},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reference *degenerationTrip
			for _, chunk := range []int{1, 3, 127, 512, 4093, len(tc.payload)} {
				var d degenerationDetector
				if trip := degenerationFeedChunks(&d, tc.payload[:tc.at-1], chunk); trip != nil {
					t.Fatalf("chunk=%d: premature trip %+v", chunk, trip)
				}
				got := degenerationFeedChunks(&d, tc.payload[tc.at-1:], chunk)
				if got == nil || got.signal != tc.signal || got.bytes != tc.at {
					t.Fatalf("chunk=%d: got %+v, want %s at %d", chunk, got, tc.signal, tc.at)
				}
				degenerationCheckSample(t, got.sample)
				if reference != nil && *got != *reference {
					t.Fatalf("chunk-dependent trip: %+v vs %+v", got, reference)
				}
				reference = got
			}
		})
	}
}

func degenerationNegativeFixtures() map[string]string {
	var code, table, payload, prose strings.Builder
	r := rand.New(rand.NewSource(29))
	words := []string{"stream", "boundary", "request", "distinct", "response", "history", "storage", "read", "write", "tool", "normal", "model", "window", "signal", "context", "source", "日本語", "한국어", "مرحبا", "café", "данные"}
	for i := 0; code.Len() < 6*1024; i++ {
		b := make([]byte, 48)
		_, _ = r.Read(b)
		id := hex.EncodeToString(b)
		fmt.Fprintf(&code, "func value%s() string { return %q }\n", id[:16], id[16:])
		fmt.Fprintf(&table, "| %d | %s | %s |\n", i, id[:48], id[48:])
		fmt.Fprintf(&payload, "{\"key\":%q,\"value\":%q},\n", id[:32], id[32:])
		for j := 0; j < 16; j++ {
			prose.WriteString(words[r.Intn(len(words))] + " ")
		}
		prose.WriteString(".\n")
	}
	distinct := degenerationDistinct(4 * 1024)
	duplicate := distinct[:3072] + distinct[512:1024] + distinct[3584:]
	return map[string]string{
		"Go source":                     code.String(),
		"Markdown table":                table.String(),
		"JSON":                          "[" + payload.String() + "{}]",
		"multi-script prose":            prose.String(),
		"two isolated tags in prose":    strings.Join(strings.Fields(prose.String())[:80], " ") + " </parameter> " + strings.Join(strings.Fields(prose.String())[80:200], " ") + " </tool_call> " + strings.Join(strings.Fields(prose.String())[200:], " "),
		"one duplicated 512-byte span":  duplicate,
		"31 repeats of 64-byte pattern": strings.Repeat(degenerationDistinct(64), 31),
		"markdown separator 160 dashes": strings.Repeat("-", 160),
		"equals code banner":            strings.Repeat("=", 160),
		"alignment spaces":              strings.Repeat(" ", 160),
		"box drawing run":               strings.Repeat("─", 64), // 192 UTF-8 bytes
		"hex zero padding":              "0x" + strings.Repeat("0", 190),
	}
}

func TestDegenerationPerStreamCapsAndChunkInvariant(t *testing.T) {
	for _, tc := range []struct {
		name, signal string
		max          int
		policy       int
	}{
		{name: "text", signal: degenerationSignalNoProgress, max: degenerationNoProgressMax, policy: 0},
		{name: "thinking", signal: degenerationSignalNoProgress, max: degenerationThinkingNoProgressMax, policy: degenerationThinkingNoProgressMax},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := degenerationDistinct(tc.max)
			for _, chunk := range []int{1, 127, len(payload)} {
				var d degenerationDetector
				d.noProgressMax = tc.policy
				if trip := degenerationFeedChunks(&d, payload[:tc.max-1], chunk); trip != nil {
					t.Fatalf("chunk=%d: cap-1 tripped %+v", chunk, trip)
				}
				trip := degenerationFeedChunks(&d, payload[tc.max-1:], chunk)
				if trip == nil || trip.signal != tc.signal || trip.bytes != tc.max {
					t.Fatalf("chunk=%d: cap trip=%+v, want %s at %d", chunk, trip, tc.signal, tc.max)
				}
			}
		})
	}
}

func TestDegenerationSegmentsThinkingPolicyInitializesAndSurvivesReset(t *testing.T) {
	var zero degenerationSegments
	if _, trip := zero.feed("thinking_delta", "seed", ""); trip != nil {
		t.Fatalf("seed thinking delta tripped: %+v", trip)
	}
	if zero.thinking.noProgressMax != degenerationThinkingNoProgressMax {
		t.Fatalf("zero-value thinking policy=%d, want %d", zero.thinking.noProgressMax, degenerationThinkingNoProgressMax)
	}
	zero.reset()
	if zero.thinking.noProgressMax != degenerationThinkingNoProgressMax {
		t.Fatalf("reset lost thinking policy=%d, want %d", zero.thinking.noProgressMax, degenerationThinkingNoProgressMax)
	}

	var resetBeforeFeed degenerationSegments
	resetBeforeFeed.reset()
	if _, trip := resetBeforeFeed.feed("thinking_delta", "seed", ""); trip != nil {
		t.Fatalf("post-reset seed thinking delta tripped: %+v", trip)
	}
	if resetBeforeFeed.thinking.noProgressMax != degenerationThinkingNoProgressMax {
		t.Fatalf("zero-value segment initialized after reset with policy=%d, want %d", resetBeforeFeed.thinking.noProgressMax, degenerationThinkingNoProgressMax)
	}
}

func TestDegenerationHealthyLongThinkingCorpusDoesNotTrip(t *testing.T) {
	payload := degenerationHealthyCorpus(192 * 1024)
	for _, chunk := range []int{1, 32749, len(payload)} {
		var segments degenerationSegments
		for start := 0; start < len(payload); start += chunk {
			end := min(start+chunk, len(payload))
			if _, trip := segments.feed("thinking_delta", payload[start:end], ""); trip != nil {
				t.Fatalf("chunk=%d: healthy thinking tripped %+v at %d bytes", chunk, trip, start)
			}
		}
	}
}

func TestDegenerationLegitimateOutputDoesNotTrip(t *testing.T) {
	for name, payload := range degenerationNegativeFixtures() {
		t.Run(name, func(t *testing.T) {
			for _, chunk := range []int{1, 11, 509, len(payload)} {
				var d degenerationDetector
				if trip := degenerationFeedChunks(&d, payload, chunk); trip != nil {
					t.Fatalf("chunk=%d: false trip %+v for %d bytes", chunk, trip, len(payload))
				}
			}
		})
	}
}

func TestDegenerationHotStreamHasNoAllocations(t *testing.T) {
	// Exercise ring wrap, entropy/compression scans, and Reset without a trip.
	payload := degenerationDistinct(16 * 1024)
	var d degenerationDetector
	var unexpected *degenerationTrip
	if got := testing.AllocsPerRun(10, func() {
		d.Reset()
		for i := 0; i < len(payload); i += 17 {
			if trip := d.Feed(payload[i:min(i+17, len(payload))]); trip != nil {
				unexpected = trip
			}
		}
	}); got != 0 || unexpected != nil {
		t.Fatalf("hot stream: allocations=%v, trip=%+v", got, unexpected)
	}
}

func TestDegenerationSampleSanitization(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"controls and whitespace", " \talpha\r\n\x00\x07beta\u0085\u2003γ\x7f ", "alpha beta γ"},
		{"invalid UTF8", "ok\xff\xfe中\xe2\x82", "ok��中�"},
		{"CSI", "before\x1b[31mred\x1b[0m after", "beforered after"},
		{"OSC BEL", "a\x1b]0;private title\x07b", "ab"},
		{"OSC ST", "a\x1b]8;;https://example.test\x1b\\b", "ab"},
		{"DCS ST", "a\x1bPprivate\x1b\\b", "ab"},
		{"OSC UTF8 continuation is not ST", "a\x1b]0;Üprivate\x07b", "ab"},
		{"DCS UTF8 continuation is not ST", "a\x1bPÜprivate\x1b\\b", "ab"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, chunk := range []int{1, 3, len(tc.input)} {
				var d degenerationDetector
				if trip := degenerationFeedChunks(&d, tc.input, chunk); trip != nil {
					t.Fatalf("unexpected trip: %+v", trip)
				}
				got := d.sanitizedSample()
				if got != tc.want {
					t.Fatalf("chunk=%d: sample=%q, want %q", chunk, got, tc.want)
				}
				degenerationCheckSample(t, got)
			}
		})
	}

	t.Run("UTF8 truncation", func(t *testing.T) {
		var d degenerationDetector
		payload := strings.Repeat("日本語 café 한국어 ", 10)
		_ = d.Feed(payload[:200])
		sample := d.sanitizedSample()
		degenerationCheckSample(t, sample)
		if len(sample) < 124 || !strings.HasPrefix(payload, sample) {
			t.Fatalf("unexpected truncated sample %q (%d bytes)", sample, len(sample))
		}
	})
}

func TestDegenerationSampleAcrossRetainedWindow(t *testing.T) {
	for _, tc := range []struct{ name, open, close string }{
		{"OSC BEL", "\x1b]0;", "\x07"},
		{"OSC ST", "\x1b]8;;", "\x1b\\"},
		{"DCS ST", "\x1bP", "\x1b\\"},
		{"CSI", "\x1b[", "m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hidden := degenerationDistinct(12 * 1024)
			if tc.name == "CSI" {
				r := rand.New(rand.NewSource(11))
				b := make([]byte, len(hidden))
				for i := range b {
					b[i] = byte('0' + r.Intn(10))
				}
				hidden = string(b)
			}
			payload := tc.open + hidden + tc.close + "visible 中 end"
			for _, chunk := range []int{1, 137, len(payload)} {
				var d degenerationDetector
				if trip := degenerationFeedChunks(&d, payload, chunk); trip != nil {
					t.Fatalf("unexpected trip: %+v", trip)
				}
				if got := d.sanitizedSample(); got != "visible 中 end" {
					t.Fatalf("chunk=%d: leaked an escape payload across ring wrap: %q", chunk, got)
				}
			}
		})
	}

	t.Run("ring starts inside a rune", func(t *testing.T) {
		prefix := degenerationDistinct(8191)
		suffix := "中" + degenerationDistinct(8190)
		var d degenerationDetector
		if trip := degenerationFeedChunks(&d, prefix+suffix, 7); trip != nil {
			t.Fatal(trip)
		}
		sample := d.sanitizedSample()
		degenerationCheckSample(t, sample)
		if !strings.HasPrefix(suffix[3:], sample) {
			t.Fatalf("split ring-start rune corrupted sample: %q", sample)
		}
	})
}
