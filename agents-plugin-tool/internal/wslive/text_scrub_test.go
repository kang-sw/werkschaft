package wslive

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// legacyScrub is scrubber.scrub as it was before its pre-check: the parity
// reference for every scrub test.
func legacyScrub(s *scrubber, text string) string {
	if text == "" {
		return text
	}
	text = sessionKeyArg.ReplaceAllStringFunc(text, func(m string) string {
		sub := sessionKeyArg.FindStringSubmatch(m)
		if strings.EqualFold(sub[2], "id") {
			return m
		}
		return sub[1] + replyHandle(sub[2])
	})
	for _, key := range s.keys {
		if strings.Contains(text, key) {
			text = strings.ReplaceAll(text, key, replyHandle(key))
		}
	}
	return text
}

func scrubParity(t *testing.T, s *scrubber, text string) {
	t.Helper()
	if got, want := s.scrub(text), legacyScrub(s, text); got != want {
		t.Fatalf("scrub(%q)\n got %q\nwant %q", text, got, want)
	}
}

var scrubCases = []string{
	"",
	"plain observation text with no key at all",
	"session_key: alpha-beta",
	"session_key: id",
	"session_key: ID:abc",
	"sessionKey=alpha",
	`{"sessionKey":"alpha_beta-1","other":2}`,
	`{"session_key": 'quoted'}`,
	"SESSION_KEY : Mixed9",
	"Session_Key=\"x\" and session_key: y, sessionkey=z",
	"session_key:",
	"session_key: -leading-dash",
	"session_key: _under",
	"session__key: double",
	"session-key: dash",
	"session key: space",
	"sessionkey",
	"session",
	"key: value",
	"xsession_keyy: z",
	"session_key:\tTabbed",
	"session_key\n:\nnewline",
	"session_keysession_key: nested",
	"ſession_key: longs",
	"session_\u212aey: kelvin",
	"\u017fe\u017f\u017fion_\u212aey: both",
	"\u017fession_Key: longs-upper",
	"ſession",
	"\u212aelvin only",
	"résumé session_key: ünïcode",
	"session_key: abc\u017f\u212a",
	"\xffsession_key: bad\xfeutf8",
	"session_\xffkey: broken",
	"the own key own-session-key appears raw",
	"own-session-key session_key: own-session-key",
	"delegate dlg-key-1 and dlg-key-2 named",
	strings.Repeat("a", 4096) + "session_key: tail",
	strings.Repeat("session ", 200),
}

// TestScrubMatchesLegacy pins the pre-check and the single-pass replacement
// to the regexp-only scrub, byte for byte.
func TestScrubMatchesLegacy(t *testing.T) {
	s := &scrubber{}
	s.add("own-session-key")
	s.add("dlg-key-1")
	s.add("dlg-key-2")
	for _, text := range scrubCases {
		scrubParity(t, s, text)
		scrubParity(t, &scrubber{}, text)
	}
	if got := ScrubSessionKeys("session_key: abc"); got != "session_key: "+replyHandle("abc") {
		t.Fatalf("ScrubSessionKeys = %q", got)
	}
	if got := ScrubSessionKeys("session_key: id:xyz"); got != "session_key: id:xyz" {
		t.Fatalf("an id handle must stay: %q", got)
	}
}

// TestScrubRandomMatchesLegacy compares random texts built from the
// pattern's own pieces, case-flipped and folded, with the legacy scrub.
func TestScrubRandomMatchesLegacy(t *testing.T) {
	pieces := []string{"session", "SESSION", "Session", "ſession", "_", "key", "KEY", "Key", "\u212aey", "kEy",
		`"`, "'", " ", "\t", ":", "=", "id", "ID", "abc", "A9", "-", "_x", "ſ", "\u212a", "é", "\xff", ",", "own-key", "z"}
	s := &scrubber{}
	s.add("own-key")
	r := rand.New(rand.NewSource(7))
	for range 20_000 {
		var b strings.Builder
		for range r.Intn(12) {
			b.WriteString(pieces[r.Intn(len(pieces))])
		}
		scrubParity(t, s, b.String())
	}
}

// TestSessionKeyArgFolds pins the pre-check's premise: under (?i) the
// pattern's letters fold to no non-ASCII rune beyond U+017F (ſ) and U+212A
// (Kelvin sign), so a text without those runes and without an ASCII
// "session_?key" in any case holds no match.
func TestSessionKeyArgFolds(t *testing.T) {
	for _, letter := range "sessionkey" {
		re := regexp.MustCompile(`(?i)^` + string(letter) + `$`)
		for r := rune(utf8.RuneSelf); r <= utf8.MaxRune; r++ {
			if !utf8.ValidRune(r) || !re.MatchString(string(r)) {
				continue
			}
			if r != '\u017f' && r != '\u212a' {
				t.Fatalf("%q folds to %U, which the pre-check does not look for", letter, r)
			}
		}
	}
	for _, text := range []string{"function action", "sesion_key: x", "session-key: x", "session key: x", "\u212aelvin", "lon\u017f", "session_\u212aey: k", "\u017fession_key: s"} {
		if sessionKeyArg.MatchString(text) && !mayHoldSessionKeyArg(text) {
			t.Fatalf("pre-check missed %q", text)
		}
	}
	for _, text := range []string{"function action", "sesion_key: x", "plain"} {
		if mayHoldSessionKeyArg(text) {
			t.Fatalf("pre-check passed %q", text)
		}
	}
	// The folded spellings are real matches, which the fallback keeps.
	for _, text := range scrubCases[23:27] {
		if !sessionKeyArg.MatchString(text) || !mayHoldSessionKeyArg(text) {
			t.Fatalf("folded spelling %q: match %v, pre-check %v", text, sessionKeyArg.MatchString(text), mayHoldSessionKeyArg(text))
		}
	}
}

// FuzzScrubMatchesLegacy extends the parity check to fuzzed texts.
func FuzzScrubMatchesLegacy(f *testing.F) {
	for _, text := range scrubCases {
		f.Add(text)
	}
	s := &scrubber{}
	s.add("own-session-key")
	f.Fuzz(func(t *testing.T, text string) {
		scrubParity(t, s, text)
	})
}

var scrubBenchTexts = []string{
	"read: path: /Users/someone/project/internal/wslive/state.go, offset: 120, limit: 80",
	"exec.shell: cmd: go test ./internal/wslive/... -run TestScrub -count=1, cwd: agents-plugin-tool",
	"Running the focused tests now; the reducer change keeps every retained row identical.",
	"mailbox.send: content: report ready, session_key: lead-session-key-1234, to: id:abcdef",
}

// BenchmarkScrubberScrub scrubs typical tool previews and observation text,
// one carrying a named session key, with the session's own key known.
func BenchmarkScrubberScrub(b *testing.B) {
	s := &scrubber{}
	s.add("lead-session-key-1234")
	for _, mode := range []struct {
		name  string
		scrub func(string) string
	}{
		{"legacy", func(text string) string { return legacyScrub(s, text) }},
		{"current", s.scrub},
	} {
		b.Run(mode.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				for _, text := range scrubBenchTexts {
					_ = mode.scrub(text)
				}
			}
		})
	}
}
