package wsauditstore

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func assertReadCachesEmpty(t *testing.T, s *Store) {
	t.Helper()
	pages, pageBytes, segs, segBytes := assertPageCacheAccounting(t, s)
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	if pages+pageBytes+segs+segBytes+s.reads.pageUse.Len()+s.reads.segmentUse.Len()+s.reads.calls.bytes+len(s.reads.calls.sessions) != 0 {
		t.Fatalf("cleared caches hold pages=%d/%d segments=%d/%d uses=%d/%d call index=%d", pages, pageBytes, segs, segBytes, s.reads.pageUse.Len(), s.reads.segmentUse.Len(), s.reads.calls.bytes)
	}
}

// A hit must protect an entry from the insertion that would otherwise evict it,
// at the entry cap and at the byte cap.
func TestSegmentCacheEvictsLeastRecentlyUsed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		bytes int
		fits  int
	}{
		{"entries", 1024, segmentCacheEntries},
		{"bytes", segmentCacheBytes / 4, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := windowStore(t)
			info := &sessionInfo{dir: "sess"}
			key := func(i int) pageSegmentKey {
				return pageSegmentKey{info: info, id: segmentIdentity{dir: "sess", seq: uint64(i), seal: int64(i)}, name: fmt.Sprint(i)}
			}
			for i := range tc.fits {
				s.cacheSegment(key(i), &pageSegment{bytes: tc.bytes}, 0)
			}
			if s.cachedSegment(key(0)) == nil {
				t.Fatal("oldest segment evicted below the cap")
			}
			s.cacheSegment(key(tc.fits), &pageSegment{bytes: tc.bytes}, 0)
			if s.cachedSegment(key(0)) == nil || s.cachedSegment(key(1)) != nil || s.cachedSegment(key(tc.fits)) == nil {
				t.Fatal("eviction ignored the last use")
			}
			assertPageCacheAccounting(t, s)
			s.clearPageReads(nil, true)
			assertReadCachesEmpty(t, s)
		})
	}
}

func TestPageCacheEvictsLeastRecentlyUsed(t *testing.T) {
	for _, tc := range []struct {
		name string
		body int
		fits int
	}{
		{"entries", 16, pageCacheEntries},
		{"bytes", 2200 << 10, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := windowStore(t)
			mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
			flush(t, s)
			info := s.sessions["sess"]
			rev, _ := s.segments.sessionFence("sess")
			fence := s.pageFence(info, rev)
			key := func(i int) pageKey { return pageKey{pageFence: fence, query: fmt.Sprint(i)} }
			page := EventPage{View: View{Events: []wsaudit.Envelope{{Out: strings.Repeat("p", tc.body)}}}}
			for i := range tc.fits {
				s.cachePage(key(i), page)
			}
			if _, ok := s.cachedPage(key(0)); !ok {
				t.Fatal("oldest page evicted below the cap")
			}
			s.cachePage(key(tc.fits), page)
			for i, want := range map[int]bool{0: true, 1: false, tc.fits: true} {
				if _, ok := s.cachedPage(key(i)); ok != want {
					t.Fatalf("page %d cached=%v want %v", i, ok, want)
				}
			}
			assertPageCacheAccounting(t, s)
			s.clearPageReads(info, false)
			assertReadCachesEmpty(t, s)
		})
	}
}
