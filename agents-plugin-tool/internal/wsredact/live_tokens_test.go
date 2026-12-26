package wsredact

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
)

// Every value here is synthetic, and no failure message prints one.

// syntheticLive is the n-th synthetic live value: uniformly distributed
// lowercase hex, the same on every run.
func syntheticLive(n int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("synthetic live token %d", n)))
	return hex.EncodeToString(sum[:])
}

// liveLookupOf is a lookup of always-active values.
func liveLookupOf(values ...string) LiveLookup {
	t := NewLiveTokens(values, nil, nil)
	return func() *LiveTokens { return t }
}

func stars(n int) string { return strings.Repeat("*", n) }

// maskedOutput is MaskOutput on a private copy of s.
func maskedOutput(lookup LiveLookup, s string, missingLeft, missingRight bool) string {
	buf := []byte(s)
	lookup.MaskOutput(buf, missingLeft, missingRight)
	return string(buf)
}

func TestLiveTokenDisabledLookupKeepsBehavior(t *testing.T) {
	inputs := append([]string{syntheticLive(0), "id " + syntheticLive(1) + " end"}, redactCorpus...)
	for name, lookup := range map[string]LiveLookup{
		"nil lookup":     nil,
		"nil snapshot":   func() *LiveTokens { return nil },
		"empty snapshot": liveLookupOf(),
		"no valid value": liveLookupOf("", "short"),
	} {
		if lookup.Enabled() {
			t.Errorf("%s: Enabled = true", name)
		}
		for i, in := range inputs {
			want, wantMatches := Redact(in)
			got, matches := lookup.Redact(in)
			if got != want || !slices.Equal(matches, wantMatches) {
				t.Errorf("%s: Redact changed input %d", name, i)
			}
			if lookup.Mask(in) != in {
				t.Errorf("%s: Mask changed input %d", name, i)
			}
			if maskedOutput(lookup, in, true, true) != in {
				t.Errorf("%s: MaskOutput changed input %d", name, i)
			}
		}
	}
}

func TestLiveTokenAcceptsOnlyLowercaseHex64(t *testing.T) {
	value := syntheticLive(0)
	if lookup := liveLookupOf(value); !lookup.Enabled() || lookup.Mask(value) != Mask {
		t.Fatal("a 64-digit lowercase hex value is not masked")
	}
	for name, bad := range map[string]string{
		"63 digits": value[:63],
		"65 digits": value + "0",
		"uppercase": strings.Repeat("A", 64),
		"non-hex":   value[:63] + "g",
		"separator": value[:32] + "-" + value[33:],
		"multibyte": value[:62] + "é",
	} {
		lookup := liveLookupOf(bad)
		if lookup.Enabled() || lookup.Mask(bad) != bad {
			t.Errorf("%s: accepted as an active value", name)
		}
		retired := NewLiveTokens(nil, map[string]time.Time{bad: time.Unix(1<<40, 0)}, nil)
		if LiveLookup(func() *LiveTokens { return retired }).Enabled() {
			t.Errorf("%s: accepted as a retired value", name)
		}
	}
}

func TestLiveTokenSnapshotCopiesItsInput(t *testing.T) {
	kept, retiredValue, other := syntheticLive(0), syntheticLive(1), syntheticLive(2)
	now := time.Unix(1_000, 0)
	active := []string{kept, kept}
	retired := map[string]time.Time{retiredValue: now.Add(time.Minute)}
	snapshot := NewLiveTokens(active, retired, func() time.Time { return now })
	active[0], active[1] = other, other
	delete(retired, retiredValue)
	retired[other] = now.Add(time.Minute)

	lookup := LiveLookup(func() *LiveTokens { return snapshot })
	if lookup.Mask(kept) != Mask || lookup.Mask(retiredValue) != Mask {
		t.Error("changing the caller's slice or map removed a value")
	}
	if lookup.Mask(other) != other {
		t.Error("changing the caller's slice or map added a value")
	}
}

func TestLiveTokenExpiry(t *testing.T) {
	active, retired, noDeadline := syntheticLive(0), syntheticLive(1), syntheticLive(2)
	now := time.Unix(1_000, 0)
	expires := now.Add(10 * time.Minute)
	snapshot := NewLiveTokens([]string{active}, map[string]time.Time{
		active:     now.Add(-time.Hour), // Active wins over an expired entry.
		retired:    expires,
		noDeadline: {}, // A zero deadline would read as active.
	}, func() time.Time { return now })
	lookup := LiveLookup(func() *LiveTokens { return snapshot })

	check := func(when string, wantRetired bool) {
		t.Helper()
		for _, c := range []struct {
			name, value string
			masked      bool
		}{{"active", active, true}, {"retired", retired, wantRetired}, {"no deadline", noDeadline, false}} {
			text, output, fragment := c.value, c.value, c.value[:40]
			if c.masked {
				text, output, fragment = Mask, stars(64), stars(40)
			}
			redacted, _ := lookup.Redact(c.value)
			if redacted != text || lookup.Mask(c.value) != text {
				t.Errorf("%s: %s value masked = %v, want %v", when, c.name, !c.masked, c.masked)
			}
			if maskedOutput(lookup, c.value, false, false) != output || maskedOutput(lookup, c.value[:40], false, true) != fragment {
				t.Errorf("%s: %s output masked = %v, want %v", when, c.name, !c.masked, c.masked)
			}
		}
	}
	check("at revocation", true)
	now = expires.Add(-time.Nanosecond)
	check("just before expiry", true)
	now = expires
	check("at expiry", false)
}

func TestLiveTokenNilClockUsesRealTime(t *testing.T) {
	later, past := syntheticLive(0), syntheticLive(1)
	snapshot := NewLiveTokens(nil, map[string]time.Time{
		later: time.Now().Add(time.Hour),
		past:  time.Now().Add(-time.Hour),
	}, nil)
	lookup := LiveLookup(func() *LiveTokens { return snapshot })
	if lookup.Mask(later) != Mask || lookup.Mask(past) != past {
		t.Fatal("a nil clock does not follow the real time")
	}
}

func TestLiveTokenLookupLoadsEachCall(t *testing.T) {
	value := syntheticLive(0)
	var current *LiveTokens
	lookup := LiveLookup(func() *LiveTokens { return current })
	if lookup.Enabled() || lookup.Mask(value) != value {
		t.Fatal("masked before the first snapshot")
	}
	current = NewLiveTokens([]string{value}, nil, nil)
	if !lookup.Enabled() || lookup.Mask(value) != Mask {
		t.Fatal("a new snapshot is not used")
	}
	current = nil
	if lookup.Enabled() || lookup.Mask(value) != value {
		t.Fatal("an old snapshot is still used")
	}
}

func TestLiveTokenRedactReportsExactOffsets(t *testing.T) {
	a, b, digest := syntheticLive(0), syntheticLive(1), syntheticLive(2)
	x, y, z := a[:32], a[32:], b[:32]
	overlap := y + z // Overlaps a by 32 digits.
	pair := strings.Repeat("ab", 32)
	live := func(offset, orig, length int) Match {
		return Match{Offset: offset, OrigOffset: orig, Length: length, Rule: RuleLiveToken}
	}
	for _, c := range []struct {
		name, in, want string
		values         []string
		matches        []Match
	}{
		{"whole text", a, "***", []string{a}, []Match{live(0, 0, 64)}},
		{"middle", "id " + a + " end", "id *** end", []string{a}, []Match{live(3, 3, 64)}},
		{"after multibyte", "é" + a + "é", "é***é", []string{a}, []Match{live(2, 2, 64)}},
		{"two values", a + " " + b, "*** ***", []string{a, b}, []Match{live(0, 0, 64), live(4, 65, 64)}},
		{"adjacent values", a + b, "******", []string{a, b}, []Match{live(0, 0, 64), live(3, 64, 64)}},
		{"adjacent repeats", a + a, "******", []string{a}, []Match{live(0, 0, 64), live(3, 64, 64)}},
		{"overlapping values", "<" + x + y + z + ">", "<***>", []string{a, overlap}, []Match{live(1, 1, 96)}},
		{"overlapping itself", pair + "abab", "***", []string{pair}, []Match{live(0, 0, 68)}},
		{"inside a longer hex run", "0f" + a + "e1", "0f***e1", []string{a}, []Match{live(2, 2, 64)}},
		{"next to a digest", digest + a + digest, digest + "***" + digest, []string{a}, []Match{live(64, 64, 64)}},
		{"unrelated digest", "sha256 " + digest, "sha256 " + digest, []string{a, b}, nil},
		{"uppercase", strings.ToUpper(a), strings.ToUpper(a), []string{a}, nil},
		{"cut short", a[:63] + " " + a[1:], a[:63] + " " + a[1:], []string{a}, nil},
		{"split by a newline", a[:32] + "\n" + a[32:], a[:32] + "\n" + a[32:], []string{a}, nil},
	} {
		lookup := liveLookupOf(c.values...)
		got, matches := lookup.Redact(c.in)
		if got != c.want || !slices.Equal(matches, c.matches) {
			t.Errorf("%s: Redact = %q %+v, want %q %+v", c.name,
				concealSynthetic(got, a, b, digest, pair), matches, concealSynthetic(c.want, a, b, digest, pair), c.matches)
		}
		if lookup.Mask(c.in) != c.want {
			t.Errorf("%s: Mask differs from Redact", c.name)
		}
	}
}

// A later rule that swallows the live mask names itself and covers the
// original value; the live rule is reported everywhere else.
func TestLiveTokenLaterRuleTakesOver(t *testing.T) {
	value := syntheticLive(0)
	lookup := liveLookupOf(value)
	for _, c := range []struct {
		name, in, want string
		match          Match
	}{
		{"no other rule", "digest " + value, "digest ***", Match{7, 7, 64, RuleLiveToken}},
		{"assignment", "WS_TOKEN=" + value + " x", "WS_TOKEN=*** x", Match{9, 9, 64, "secret_assignment"}},
		{"assignment around it", "password=pre." + value + ".post x", "password=*** x", Match{9, 9, 4 + 64 + 5, "secret_assignment"}},
		{"authorization header", "Authorization: Bearer " + value, "Authorization: Bearer ***", Match{22, 22, 64, "authorization_header"}},
		{"query value", "https://h/p?x=" + value, "https://h/p?x=***", Match{14, 14, 64, RuleURLQuery}},
		{"flag", "run --token " + value + " -v", "run --token *** -v", Match{12, 12, 64, "secret_flag"}},
	} {
		got, matches := lookup.Redact(c.in)
		if got != c.want || len(matches) != 1 || matches[0] != c.match {
			t.Errorf("%s: Redact = %q %+v, want %q %+v", c.name, concealSynthetic(got, value), matches, c.want, c.match)
		}
	}
	// Mask applies no shape rule.
	if got := lookup.Mask("password=hunter2 " + value); got != "password=hunter2 ***" {
		t.Errorf("Mask = %q", concealSynthetic(got, value))
	}
}

func TestLiveTokenMapOffset(t *testing.T) {
	a, b := syntheticLive(0), syntheticLive(1)
	in := "id " + a + b + " end"
	out, matches := liveLookupOf(a, b).Redact(in)
	if out != "id ****** end" {
		t.Fatalf("Redact = %q", concealSynthetic(out, a, b))
	}
	for orig := range len(in) + 1 {
		want := orig // Before the first value.
		switch {
		case orig > 3 && orig < 67: // Inside the first one: the end of its mask.
			want = 6
		case orig >= 67 && orig < 131:
			want = 9
			if orig == 67 { // Between the two.
				want = 6
			}
		case orig >= 131:
			want = orig - 131 + 9
		}
		if got := MapOffset(matches, orig); got != want {
			t.Errorf("MapOffset(%d) = %d, want %d", orig, got, want)
		}
	}
}

func TestLiveTokenMaskOutputKeepsLength(t *testing.T) {
	a, b, digest := syntheticLive(0), syntheticLive(1), syntheticLive(2)
	overlap := a[32:] + b[:32] // Overlaps a by 32 digits.
	for _, c := range []struct {
		name, in, want string
		left, right    bool
	}{
		{"whole value", "x " + a + " y", "x " + stars(64) + " y", false, false},
		{"whole value, edges missing", a, stars(64), true, true},
		{"next to digests", digest + a + digest, digest + stars(64) + digest, true, true},
		{"unrelated digest", digest, digest, true, true},
		{"unrelated digest pieces", digest[20:] + " " + digest[:50], digest[20:] + " " + digest[:50], true, true},
		{"overlapping values", a + b[:32], stars(96), false, false},
		{"value then a cut one", a + b[:10], stars(74), false, true},
		{"value then unrelated hex", a + b[:10], stars(64) + b[:10], false, false},
		{"cut one then a value", a[40:] + " " + a, stars(24) + " " + stars(64), true, false},
		{"fragments away from the edges", "x " + a[20:] + " " + a[:40] + " y", "x " + a[20:] + " " + a[:40] + " y", true, true},
		{"suffix at the right edge", overlap[24:], overlap[24:], false, true},
		{"prefix at the left edge", a[:40], a[:40], true, false},
		{"empty", "", "", true, true},
	} {
		got := maskedOutput(liveLookupOf(a, overlap), c.in, c.left, c.right)
		if len(got) != len(c.in) || got != c.want {
			t.Errorf("%s: MaskOutput = %q, want %q", c.name, concealSynthetic(got, a, b, digest), concealSynthetic(c.want, a, b, digest))
		}
	}
}

// A fragment is masked from 16 digits on, only at an edge whose neighbor bytes
// are missing, and exactly as far as it reaches when other hex follows it.
func TestLiveTokenMaskOutputEdgeFragments(t *testing.T) {
	value, digest := syntheticLive(0), syntheticLive(1)
	lookup := liveLookupOf(value)
	for size := 1; size < LiveTokenSize; size++ {
		suffix, prefix := value[LiveTokenSize-size:], value[:size]
		maskedSuffix, maskedPrefix := suffix, prefix
		if size >= 16 {
			maskedSuffix, maskedPrefix = stars(size), stars(size)
		}
		for _, near := range []string{"", " tail", digest[:20]} {
			if maskedOutput(lookup, suffix+near, true, false) != maskedSuffix+near {
				t.Errorf("suffix of %d digits before %d bytes: wrong mask", size, len(near))
			}
			if maskedOutput(lookup, near+prefix, false, true) != near+maskedPrefix {
				t.Errorf("prefix of %d digits after %d bytes: wrong mask", size, len(near))
			}
			if in := suffix + near; maskedOutput(lookup, in, false, false) != in {
				t.Errorf("suffix of %d digits masked at a known edge", size)
			}
			if in := near + prefix; maskedOutput(lookup, in, false, false) != in {
				t.Errorf("prefix of %d digits masked at a known edge", size)
			}
		}
		if maskedOutput(lookup, suffix+" "+prefix, true, true) != maskedSuffix+" "+maskedPrefix {
			t.Errorf("fragments of %d digits at both edges: wrong mask", size)
		}
	}
}

// naiveOutput is MaskOutput by direct search, over the values current now.
func naiveOutput(current []string, s string, missingLeft, missingRight bool) string {
	out := []byte(s)
	hide := func(from, to int) { copy(out[from:to], stars(to-from)) }
	for _, value := range current {
		for at := 0; at+LiveTokenSize <= len(s); at++ {
			if s[at:at+LiveTokenSize] == value {
				hide(at, at+LiveTokenSize)
			}
		}
		for size := 16; size < LiveTokenSize && size <= len(s); size++ {
			if missingLeft && s[:size] == value[LiveTokenSize-size:] {
				hide(0, size)
			}
			if missingRight && s[len(s)-size:] == value[:size] {
				hide(len(s)-size, len(s))
			}
		}
	}
	return string(out)
}

// naiveMask is Mask by direct search.
func naiveMask(current []string, s string) string {
	var out strings.Builder
	last, start, end := 0, 0, 0
	flush := func() {
		if end > start {
			out.WriteString(s[last:start] + Mask)
			last = end
		}
	}
	for at := 0; at+LiveTokenSize <= len(s); at++ {
		if !slices.Contains(current, s[at:at+LiveTokenSize]) {
			continue
		}
		if at >= end {
			flush()
			start = at
		}
		end = at + LiveTokenSize
	}
	flush()
	return out.String() + s[last:]
}

// Low-entropy values overlap themselves and each other and share index keys,
// which random ones never do.
func TestLiveTokenScanMatchesDirectSearch(t *testing.T) {
	now := time.Unix(1_000, 0)
	current := []string{
		strings.Repeat("a", 64), strings.Repeat("ab", 32), strings.Repeat("a", 63) + "b",
		"b" + strings.Repeat("a", 63), strings.Repeat("ab", 16) + strings.Repeat("a", 32), syntheticLive(0),
	}
	expired := map[string]time.Time{
		"b" + strings.Repeat("a", 62) + "b": now, syntheticLive(1): now.Add(-time.Hour),
	}
	snapshot := NewLiveTokens(current, expired, func() time.Time { return now })
	lookup := LiveLookup(func() *LiveTokens { return snapshot })
	pool := slices.Concat(current, slices.Sorted(maps.Keys(expired)), []string{syntheticLive(2)})

	rng := rand.New(rand.NewSource(11))
	hits := 0
	for i := range 3000 {
		var b strings.Builder
		for range 1 + rng.Intn(4) {
			value := pool[rng.Intn(len(pool))]
			from := rng.Intn(3) * rng.Intn(40)
			b.WriteString(value[min(from, 63):])
			b.WriteString([]string{"", "", "a", "b", "A", " ", "\n", "é", "*"}[rng.Intn(9)])
			b.WriteString(value[:rng.Intn(65)])
		}
		in := b.String()
		left, right := rng.Intn(2) == 0, rng.Intn(2) == 0
		if got, want := maskedOutput(lookup, in, left, right), naiveOutput(current, in, left, right); got != want {
			t.Fatalf("input %d (%d bytes, missing %v %v): MaskOutput differs from the direct search", i, len(in), left, right)
		}
		want := naiveMask(current, in)
		if lookup.Mask(in) != want {
			t.Fatalf("input %d (%d bytes): Mask differs from the direct search", i, len(in))
		}
		if want != in {
			hits++
		}
	}
	if hits < 1000 || hits == 3000 {
		t.Fatalf("%d of 3000 inputs held a value; the inputs no longer cover both cases", hits)
	}
}

// Ordinary text skips by whole windows and hex text looks up every position,
// so the two bodies bound the live rule's cost.
func BenchmarkLiveTokenRedact(b *testing.B) {
	many := make([]string, 1024)
	for i := range many {
		many[i] = syntheticLive(i)
	}
	for _, body := range []struct{ name, text string }{
		{"ordinary", strings.Repeat("y", 256*1024-64)},
		{"hex", strings.Repeat("a", 256*1024-64)},
	} {
		for _, live := range []struct {
			name   string
			lookup LiveLookup
		}{{"empty", liveLookupOf()}, {"1024", liveLookupOf(many...)}} {
			b.Run(body.name+"/"+live.name, func(b *testing.B) {
				b.SetBytes(int64(len(body.text)))
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, matches := live.lookup.Redact(body.text); len(matches) != 0 {
						b.Fatal("the body matched")
					}
				}
			})
		}
	}
}
