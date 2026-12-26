package execjob

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsredact"
)

// liveValue is a synthetic credential, or a digest no lookup knows.
func liveValue(seed string) string {
	sum := sha256.Sum256([]byte("synthetic exec " + seed))
	return hex.EncodeToString(sum[:])
}

func liveLookup(values ...string) wsredact.LiveLookup {
	snapshot := wsredact.NewLiveTokens(values, nil, nil)
	return func() *wsredact.LiveTokens { return snapshot }
}

// stars is s with the bytes in each [from, to) pair masked.
func stars(s string, ranges ...int) string {
	b := []byte(s)
	for i := 0; i < len(ranges); i += 2 {
		for k := ranges[i]; k < ranges[i+1]; k++ {
			b[k] = '*'
		}
	}
	return string(b)
}

// edgeStars is stars for a value's fragment at an edge with nothing beyond it:
// one shorter than 16 digits stays.
func edgeStars(s string, from, to int) string {
	if to-from < 16 {
		return s
	}
	return stars(s, from, to)
}

func wantLive(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func wantLiveSlice(t *testing.T, what string, got Slice, start, end int, want string) {
	t.Helper()
	wantLive(t, what, string(got.Data), want)
	if got.Start != int64(start) || got.End != int64(end) || len(got.Data) != end-start {
		t.Errorf("%s: offsets [%d, %d) with %d bytes, want [%d, %d)", what, got.Start, got.End, len(got.Data), start, end)
	}
}

// liveMiss is a cold store whose first chunk cannot be read while miss is set.
type liveMiss struct {
	ColdOutputStore
	miss atomic.Bool
}

func (s *liveMiss) LoadChunk(k ChunkKey) (ColdChunk, bool, error) {
	if k.Start == 0 && s.miss.Load() {
		return ColdChunk{}, false, nil
	}
	return s.ColdOutputStore.LoadChunk(k)
}

// TestLiveTokenRingReadsAtEveryBoundary: a value split 1 to 63 bytes before a
// chunk edge, which is also the edge of each read, is masked on both sides in
// every reader, from RAM and from the cold store. The digest next to it and
// every offset stay, and so do the kept bytes.
func TestLiveTokenRingReadsAtEveryBoundary(t *testing.T) {
	const at = 256
	token, digest := liveValue("ring"), liveValue("digest")
	for _, cold := range []bool{false, true} {
		t.Run(fmt.Sprintf("cold=%v", cold), func(t *testing.T) {
			opts := RingOptions{ChunkBytes: at, HeadChunks: 8, TailChunks: 8, RAMBytes: -1, IdleTTL: -1, LiveTokens: liveLookup(token)}
			fault := &liveMiss{}
			if cold {
				store, _, _ := coldFixture(t)
				fault.ColdOutputStore = store
				opts.RAMBytes = 1
				opts.Hydrate = func(id string) (ColdHydration, error) {
					metas, err := store.ChunkMetas(id)
					return ColdHydration{Metas: metas}, err
				}
			}
			var r *OutputRings
			if cold {
				r = spillRings(t, fault, opts)
			} else {
				r = NewOutputRings(opts)
			}
			for k := 1; k < 64; k++ {
				pad := strings.Repeat("z", at-k-3) + "가"
				body := pad + token + "\n" + digest + "\n" + strings.Repeat("y", 300)
				want := stars(body, at-k, at-k+64)
				j := r.NewJob(fmt.Sprintf("job-%d", k))
				r.Append(j, StreamStdout, []byte(body))
				r.Seal(j)
				r.Flush()
				for _, s := range []Stream{StreamCombined, StreamStdout} {
					name := fmt.Sprintf("split %d %s ", k, s)
					wantLiveSlice(t, name+"read before", j.Read(s, 0, at), 0, at, want[:at])
					wantLiveSlice(t, name+"read after", j.Read(s, at, 4000), at, len(body), want[at:])
					wantLiveSlice(t, name+"tail", j.Tail(s, len(body)-at), at, len(body), want[at:])
					wantLive(t, name+"tail lines", j.TailLines(s, 2), want[strings.Index(body, digest):]+"\n")
					wantLive(t, name+"all tail lines", j.TailLines(s, 9), want+"\n")
					// The pattern names the value's own digits: matching is raw.
					found := j.Search(s, regexp.MustCompile("^"+token[k:]+"$"), at, 1, 4000)
					if len(found.Lines) != 2 || found.MatchesTotal != 1 || !found.Lines[0].Match || found.Lines[0].Start != at {
						t.Fatalf("%ssearch = %d lines, %d matches", name, len(found.Lines), found.MatchesTotal)
					}
					for _, line := range found.Lines {
						wantLive(t, name+"search", line.Text, want[line.Start:line.End])
					}
					grep, err := j.Grep(s, digest, 1, 1, 5, false)
					if err != nil || len(grep.Matches) != 1 {
						t.Fatalf("%sgrep = %d matches, %v", name, len(grep.Matches), err)
					}
					m := grep.Matches[0]
					wantLive(t, name+"grep", strings.Join(append(append(m.Before, m.Text), m.After...), "\n"), want)
				}
				if !cold {
					wantLiveSlice(t, "resident tail", j.TailResident(StreamCombined, len(body)-at), at, len(body), want[at:])
				}
				var merged strings.Builder
				for from := int64(0); from < int64(len(body)); {
					read := j.ReadSegments(from, 97, false)
					for _, segment := range read.Segments {
						merged.Write(segment.Data)
					}
					if read.Start != from || read.End <= from {
						t.Fatalf("segments moved: [%d, %d) from %d", read.Start, read.End, from)
					}
					from = read.End
				}
				wantLive(t, "segments", merged.String(), want)
				wantLive(t, "kept bytes", string(j.rawTail(StreamCombined, 4000, false).Data), body)

				if cold {
					// Without the chunk before the read, its part of the value is
					// an edge fragment. The read itself stays where it was, and
					// is masked whole once the chunk loads again.
					fault.miss.Store(true)
					short := edgeStars(body, at, at-k+64)
					wantLiveSlice(t, "read beside a failed chunk", j.Read(StreamCombined, at, 200), at, at+200, short[at:at+200])
					wantLive(t, "tail lines beside a failed chunk", j.TailLines(StreamCombined, 9), short[at:]+"\n")
					fault.miss.Store(false)
					wantLiveSlice(t, "read after recovery", j.Read(StreamCombined, at, 200), at, at+200, want[at:at+200])
				}
			}
		})
	}
}

// TestLiveTokenRingSplitByTheOtherStream: combined reads mask a value one
// stream wrote around the other's bytes, and only that value.
func TestLiveTokenRingSplitByTheOtherStream(t *testing.T) {
	token, other, digest := liveValue("stdout"), liveValue("stderr"), liveValue("digest")
	r := NewOutputRings(RingOptions{RAMBytes: -1, IdleTTL: -1, LiveTokens: liveLookup(token, other)})
	for k := 1; k < 64; k++ {
		j := r.NewJob(fmt.Sprintf("job-%d", k))
		// The written bytes start and end in hex digits, like the value itself.
		between := "0f " + digest[:20] + " f0"
		r.Append(j, StreamStdout, []byte("out "+token[:k]))
		r.Append(j, StreamStderr, []byte(between))
		r.Append(j, StreamStdout, []byte(token[k:]+" end\n"))
		body := "out " + token[:k] + between + token[k:] + " end\n"
		cut, rest := 4+k, 4+k+len(between)
		want := stars(body, 4, cut, rest, rest+64-k)
		name := fmt.Sprintf("split %d ", k)
		wantLiveSlice(t, name+"tail", j.Tail(StreamCombined, 4000), 0, len(body), want)
		// Every read that ends or starts among the other stream's bytes.
		for _, at := range []int{cut, cut + 1, rest - 1, rest} {
			wantLiveSlice(t, name+"read before", j.Read(StreamCombined, 0, int64(at)), 0, at, want[:at])
			wantLiveSlice(t, name+"read after", j.Read(StreamCombined, int64(at), 4000), at, len(body), want[at:])
		}
		wantLive(t, name+"tail lines", j.TailLines(StreamCombined, 1), want)
		found := j.Search(StreamCombined, regexp.MustCompile("end"), -1, 0, 4000)
		if len(found.Lines) != 1 || found.MatchesTotal != 1 || !found.Lines[0].Match {
			t.Fatalf("%ssearch = %d lines, %d matches", name, len(found.Lines), found.MatchesTotal)
		}
		wantLive(t, name+"search", found.Lines[0].Text+"\n", want)
		segments := j.ReadSegments(0, 4000, false).Segments
		if len(segments) != 3 || segments[1].Stream != StreamStderr {
			t.Fatalf("%ssegments = %d", name, len(segments))
		}
		wantLive(t, name+"stderr segment", string(segments[1].Data), between)
		wantLive(t, name+"segments", flatten(segments), want)
		wantLive(t, name+"stdout", string(j.Tail(StreamStdout, 4000).Data), "out "+strings.Repeat("*", 64)+" end\n")
	}

	// Two values written in turns, 7 bytes at a time.
	j := r.NewJob("turns")
	r.Append(j, StreamStdout, []byte("a "))
	for at := 0; at < 64; at += 7 {
		r.Append(j, StreamStdout, []byte(token[at:min(64, at+7)]))
		r.Append(j, StreamStderr, []byte(other[at:min(64, at+7)]))
	}
	r.Append(j, StreamStdout, []byte(" z"))
	wantLiveSlice(t, "values in turns", j.Tail(StreamCombined, 4000), 0, 132, "a "+strings.Repeat("*", 128)+" z")
	for at := 2; at < 130; at++ {
		wantLiveSlice(t, "read inside values in turns", j.Read(StreamCombined, int64(at), 1), at, at+1, "*")
	}
}

// TestLiveTokenRingEdges: where the bytes beside a read are gone or not
// written yet, a fragment of 16 digits or more is masked.
func TestLiveTokenRingEdges(t *testing.T) {
	token, digest := liveValue("edge"), liveValue("digest")
	r := NewOutputRings(RingOptions{ChunkBytes: 256, HeadChunks: 1, TailChunks: 1, RAMBytes: -1, IdleTTL: -1, LiveTokens: liveLookup(token)})
	for k := 1; k < 64; k++ {
		left := 64 - k // what remains of the value after k bytes
		tail := token[k:] + " " + digest
		masked := edgeStars(tail, 0, left)

		// The first k bytes left the ring with their chunk.
		evicted := r.NewJob(fmt.Sprintf("evicted-%d", k))
		r.Append(evicted, StreamStdout, []byte(strings.Repeat("z", 512-k)+token+" "+digest))
		end := 512 + len(tail)
		sl := evicted.Tail(StreamCombined, 4000)
		if sl.Evicted != 512 {
			t.Fatalf("evicted before %d, want 512", sl.Evicted)
		}
		wantLiveSlice(t, fmt.Sprintf("evicted %d", k), sl, 512, end, masked)
		wantLiveSlice(t, "read at the evicted start", evicted.Read(StreamStdout, 512, 4000), 512, end, masked)
		if lines := evicted.Search(StreamCombined, regexp.MustCompile(digest), 512, 0, 4000).Lines; len(lines) != 1 {
			t.Fatalf("evicted search = %d lines", len(lines))
		} else {
			wantLive(t, "evicted search", lines[0].Text, masked)
		}
		wantLive(t, "evicted tail lines", evicted.TailLines(StreamCombined, 1), masked+"\n")

		// Only the stored tail is left.
		stored := r.NewJob(fmt.Sprintf("stored-%d", k))
		r.Restore(stored, [3]int64{1000, 1000, 0}, []byte(tail), nil, []byte(tail))
		wantLiveSlice(t, "stored tail", stored.Tail(StreamCombined, 4000), 1000-len(tail), 1000, masked)
		sl = r.maskStored(previewSlice(StreamStdout, []byte(tail), 1000))
		wantLiveSlice(t, "stored preview", sl, 1000-len(tail), 1000, masked)

		// The value is still being written: what is shown first is a fragment,
		// what a reader continues with is masked against the bytes before it.
		growing := r.NewJob(fmt.Sprintf("growing-%d", k))
		r.Append(growing, StreamStdout, []byte("x "+token[:k]))
		sl = growing.Tail(StreamCombined, 4000)
		wantLiveSlice(t, "growing end", sl, 0, 2+k, edgeStars("x "+token[:k], 2, 2+k))
		read := growing.ReadSegments(0, 4000, true)
		wantLive(t, "growing segments", flatten(read.Segments), string(sl.Data))
		r.Append(growing, StreamStdout, []byte(tail[:left]))
		wantLiveSlice(t, "grown", growing.Read(StreamCombined, sl.End, 4000), 2+k, 66, strings.Repeat("*", left))
	}
}

// TestLiveTokenRingLineFragments: an over-long line is cut every 1 MiB, and a
// value across that cut or across the tail's own cap is masked on both sides.
func TestLiveTokenRingLineFragments(t *testing.T) {
	token := liveValue("fragment")
	for _, k := range []int{1, 16, 63} {
		r := NewOutputRings(RingOptions{RAMBytes: -1, IdleTTL: -1, LiveTokens: liveLookup(token)})
		j := r.NewJob("line")
		body := strings.Repeat("z", searchLineFragment-k) + token + strings.Repeat("y", 100)
		r.Append(j, StreamStdout, []byte(body))
		lines := j.SearchWithin(StreamCombined, regexp.MustCompile("z|y"), -1, 0, 4<<20, 4<<20).Lines
		if len(lines) != 2 || lines[0].End != searchLineFragment || lines[1].Start != searchLineFragment {
			t.Fatalf("split %d: %d fragments", k, len(lines))
		}
		want := stars(body, searchLineFragment-k, searchLineFragment-k+64)
		if lines[0].Text+lines[1].Text != want {
			t.Errorf("split %d: search fragments are not masked as one value", k)
		}
		capped := r.NewJob("cap")
		body = strings.Repeat("z", 100) + token + strings.Repeat("y", searchLineFragment-1-(64-k))
		r.Append(capped, StreamStdout, []byte(body))
		want = stars(body, 100, 164)[100+k:] + "\n"
		if got := capped.TailLines(StreamCombined, 1); got != want {
			t.Errorf("split %d: the capped tail is not masked (%d bytes, want %d)", k, len(got), len(want))
		}
	}
}

// TestLiveTokenRingFollowsTheSnapshot: masking happens at the read. Output
// that arrives after a revocation is masked until the retention ends, stored
// output is masked once its value is published, and without a lookup, or with
// one that has no snapshot, reads are as before.
func TestLiveTokenRingFollowsTheSnapshot(t *testing.T) {
	token := liveValue("snapshot")
	now := time.Unix(1000, 0)
	var current atomic.Pointer[wsredact.LiveTokens]
	r := NewOutputRings(RingOptions{RAMBytes: -1, IdleTTL: -1, LiveTokens: current.Load})
	j := r.NewJob("late")
	body := "value " + token + "\n"
	r.Append(j, StreamStdout, []byte(body))
	read := func(what string, masked bool) {
		t.Helper()
		want := body
		if masked {
			want = strings.ReplaceAll(body, token, strings.Repeat("*", 64))
		}
		wantLive(t, what, string(j.Tail(StreamCombined, 4000).Data), want)
	}
	read("no snapshot", false)
	current.Store(wsredact.NewLiveTokens([]string{token}, nil, nil))
	read("published after the output", true)
	current.Store(wsredact.NewLiveTokens(nil, map[string]time.Time{token: now.Add(10 * time.Minute)}, func() time.Time { return now }))
	r.Append(j, StreamStdout, []byte(body))
	body += body
	read("output after the revocation", true)
	now = now.Add(10 * time.Minute)
	read("after the retention", false)

	plain := NewOutputRings(RingOptions{RAMBytes: -1, IdleTTL: -1})
	j = plain.NewJob("plain")
	plain.Append(j, StreamStdout, []byte(body))
	read("no lookup", false)
}
