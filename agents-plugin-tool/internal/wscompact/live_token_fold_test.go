package wscompact

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsredact"
)

// foldCut is one oversized record whose preview cuts fall at known offsets.
// Every text is plain ASCII of one size, so its content does not move them.
type foldCut struct {
	limits     FoldLimits
	filler     string
	head, tail int // Bytes that the preview keeps on each side.
}

func newFoldCut(t *testing.T, limits FoldLimits) foldCut {
	t.Helper()
	c := foldCut{limits: limits, filler: strings.Repeat("w ", 4000)}
	_, p := c.render(t, newTestFoldInput("", c.filler))
	c.head, c.tail = len(p.Head), len(p.Tail)
	if c.head < 200 || c.tail < 200 || p.OmittedBytes < 200 {
		t.Fatalf("the fixture keeps %d and %d bytes and omits %d", c.head, c.tail, p.OmittedBytes)
	}
	return c
}

func (c foldCut) render(t *testing.T, in *FoldInput) (FoldWindow, foldPreview) {
	t.Helper()
	w, ok := in.NextLimits(0, c.limits)
	var p foldPreview
	if !ok || json.Unmarshal([]byte(w.Stream), &p) != nil || p.Type != "preview" {
		t.Fatal("the fixture record is not one preview")
	}
	return w, p
}

// text puts piece across the head cut and mirror across the tail cut, so that
// the preview keeps the first kept bytes of piece and the last kept of mirror.
func (c foldCut) text(piece, mirror string, kept int) string {
	at, end := c.head-kept, len(c.filler)-c.tail+kept
	return c.filler[:at] + piece + c.filler[at+len(piece):end-len(mirror)] + mirror + c.filler[end:]
}

// check renders a text with and without the lookup. Only the kept bytes at the
// cuts may differ, and only as wantHead and wantTail say.
func (c foldCut) check(t *testing.T, name, piece, mirror, wantHead, wantTail string, live wsredact.LiveLookup) FoldWindow {
	t.Helper()
	kept := len(wantHead)
	text := c.text(piece, mirror, kept)
	in := newTestFoldInput("", text)
	records := slices.Clone(in.records)
	plain, before := c.render(t, in)
	if !strings.HasSuffix(before.Head, piece[:kept]) || !strings.HasPrefix(before.Tail, mirror[len(mirror)-kept:]) {
		t.Fatalf("%s: the fixture does not cut %d bytes in", name, kept)
	}
	masked, got := c.render(t, in.WithLiveTokens(live))
	want := before
	want.Head = before.Head[:c.head-kept] + wantHead
	want.Tail = wantTail + before.Tail[kept:]
	if got != want {
		t.Errorf("%s, %d bytes kept: the preview is not the plain one with only the live digits masked", name, kept)
	}
	if len(masked.Stream) != len(plain.Stream) || masked.End != plain.End || masked.Windows != plain.Windows {
		t.Errorf("%s, %d bytes kept: the mask changed the window's size or plan", name, kept)
	}
	if again, _ := c.render(t, in); again != plain || in.live != nil || !slices.Equal(in.records, records) {
		t.Errorf("%s, %d bytes kept: the source input changed", name, kept)
	}
	return masked
}

func foldStars(n int) string { return strings.Repeat("*", n) }

// A preview cut can keep 1 to 63 digits of a value on either side. None stays
// readable under either budget, and a digest cut the same way is unchanged.
func TestLiveTokenFoldPreviewMasksEveryCut(t *testing.T) {
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	live := liveSurfaceLookup(token)
	for name, limits := range map[string]FoldLimits{
		"bytes":  {Bytes: 4000},
		"tokens": {Bytes: 1 << 20, Tokens: 1600},
	} {
		c := newFoldCut(t, limits)
		for kept := 1; kept < len(token); kept++ {
			c.check(t, name+" value", token, token, foldStars(kept), foldStars(kept), live)
			c.check(t, name+" digest", digest, digest, digest[:kept], digest[len(digest)-kept:], live)
			c.check(t, name+" value beside a digest", digest+token, token+digest,
				digest+foldStars(kept), foldStars(kept)+digest, live)
		}
	}
}

// A whole value that shares its hex run with a cut is masked there digit for
// digit: the final mask would shorten it to three bytes, or miss what the split
// value left of it. The other whole values stay for that final mask.
func TestLiveTokenFoldPreviewWholeValuesAtACut(t *testing.T) {
	token, other, digest := liveSurfaceValue("token"), liveSurfaceValue("other"), liveSurfaceValue("digest")
	const size, half = wsredact.LiveTokenSize, wsredact.LiveTokenSize / 2
	next := token[half:] + other[:half]     // Starts inside token and ends after it.
	previous := other[half:] + token[:half] // Starts before token and ends inside it.
	live := liveSurfaceLookup(token, next, previous)
	c := newFoldCut(t, FoldLimits{Bytes: 4000})

	for past := 1; past < half; past++ {
		w := c.check(t, "overlapping values", token+other[:half], other[half:]+token,
			foldStars(size+past), foldStars(size+past), live)
		if live.Mask(w.Stream) != w.Stream {
			t.Errorf("%d digits past a whole value: the final mask still finds a value", past)
		}
	}
	for kept := 1; kept < size; kept++ {
		c.check(t, "adjacent values", token+token, token+token, foldStars(size+kept), foldStars(size+kept), live)
	}

	apart := digest + " " + token + " w"
	mirror := "w " + token + " " + digest
	w := c.check(t, "values clear of the cut", apart+token, token+mirror, apart+foldStars(9), foldStars(9)+mirror, live)
	final := live.Mask(w.Stream)
	if liveSurfaceLeak(final, token) || strings.Count(final, digest+" "+wsredact.Mask+" w") != 1 ||
		strings.Count(final, "w "+wsredact.Mask+" "+digest) != 1 {
		t.Error("the final mask does not finish the whole values beside their digests")
	}
}

// Without a cut the stream and the plan are the input's own.
func TestLiveTokenFoldInputWithLiveTokensIsACopy(t *testing.T) {
	token := liveSurfaceValue("token")
	live := liveSurfaceLookup(token)
	if (*FoldInput)(nil).WithLiveTokens(live) != nil {
		t.Error("a nil input became an input")
	}
	in := newTestFoldInput("marker\n", "one "+token, "two "+token, "three "+token)
	limits := FoldLimits{Bytes: 200}
	plain := foldWindows(t, in, limits)
	if len(plain) < 2 {
		t.Fatal("the fixture needs more than one window")
	}
	if !slices.Equal(foldWindows(t, in.WithLiveTokens(live), limits), plain) || in.live != nil {
		t.Error("the lookup changed windows without a cut, or its source")
	}
	if !slices.Equal(foldWindows(t, in.WithLiveTokens(nil), limits), plain) {
		t.Error("a nil lookup changed the windows")
	}
}
