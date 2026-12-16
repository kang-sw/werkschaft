//go:build timing

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// BenchmarkBoardSearch500 measures source-to-encoded-JSON, excluding HTTP,
// browser rendering and fixture creation. Cold means registry/SQLite admission,
// not a flushed OS filesystem cache. Run with -tags timing -benchtime=1x.
func BenchmarkBoardSearch500(b *testing.B) {
	root := b.TempDir()
	const key = "benchmark-board-search"
	stores := NewWhiteboardStores(filepath.Join(root, "dashboard"), nil)
	defer stores.Close()
	src := NewDashboardSessionSource(stores)
	src.store.cacheHome = root
	dirs, err := src.store.dirs()
	if err != nil {
		b.Fatal(err)
	}
	reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(key), Project: root}
	identity, err := json.Marshal(sessionKeyRecord{SchemaVersion: 2, Root: root, Scope: string(roleLead)})
	if err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(dirs.keyDir(key), 0755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(dirs.partPath(key, partKey), identity, 0600); err != nil {
		b.Fatal(err)
	}
	state := boardSearchBenchState()
	encoded, err := json.Marshal(state)
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("fixture topics=500 open=50 closed=450 items=%d history_entries=%d panels=%d serialized_bytes=%d", len(state.Items), state.EntrySeq, state.PanelCounter, len(encoded))
	fixtureBytes := len(encoded)
	db, err := wswhiteboard.CreateBoardDB(stores.boardDirForKey(key), state, wswhiteboard.BoardDBOptions{})
	if err != nil {
		b.Fatal(err)
	}
	if err := db.Close(); err != nil {
		b.Fatal(err)
	}
	state, encoded = nil, nil
	runtime.GC()
	if info, err := os.Stat(filepath.Join(stores.boardDirForKey(key), ".board.sqlite")); err == nil {
		b.Logf("fixture sqlite_bytes=%d", info.Size())
	} else {
		b.Fatal(err)
	}
	var stages, batches atomic.Int64
	stores.options.Observe = func(string) { stages.Add(1) }
	stores.search.observe = func(stage string) {
		if stage == "batch" {
			batches.Add(1)
		}
	}
	read := func(tb testing.TB, mode, query string) []byte {
		tb.Helper()
		raw, err := src.ReadBoardSearch(context.Background(), reg, mode, query)
		if err != nil {
			tb.Fatal(err)
		}
		return raw
	}
	clearCache := func() {
		stores.search.mu.Lock()
		clear(stores.search.entries)
		clear(stores.search.sessions)
		stores.search.lru.Init()
		stores.search.bytes = 0
		stores.search.schedule(time.Now())
		stores.search.mu.Unlock()
	}
	cold := func(tb testing.TB) {
		tb.Helper()
		clearCache()
		stores.mu.Lock()
		slot := stores.slots[stores.boardDirForKey(key)]
		stores.mu.Unlock()
		if slot != nil {
			slot.mu.Lock()
			err := slot.close()
			slot.mu.Unlock()
			if err != nil {
				tb.Fatal(err)
			}
		}
	}
	b.Log("limits cache_entries=128 cache_bytes=8388608 idle_seconds=45; process IO includes SQLite VFS, wrappers exclude it; RSS is working set, heap is unforced-GC action delta; no peak sampler")
	for _, mode := range []string{"quick", "board", "jump"} {
		query := "꿩쨟뾿"
		if mode == "jump" {
			query = "p42"
		}
		for _, phase := range []string{"cold_admission", "warm_uncached", "cached"} {
			b.Run(mode+"/"+phase, func(b *testing.B) {
				b.Logf("fixture topics=500 open=50 closed=450 items=2000 entries=35000 panels=1000 versions=3 serialized_bytes=%d; selective text query=꿩쨟뾿; Windows process counters available=%v", fixtureBytes, runtime.GOOS == "windows")
				read(b, mode, query)
				b.ResetTimer()
				b.StopTimer()
				var elapsed time.Duration
				var heap, rss int64
				var readOps, writeOps, otherOps, readBytes, writeBytes uint64
				var wrappers = map[string]int64{}
				var raw []byte
				var batchTotal, openTotal, stageTotal int64
				for i := 0; i < b.N; i++ {
					if phase == "cold_admission" {
						cold(b)
					} else if phase == "warm_uncached" {
						clearCache()
					}
					var before, after runtime.MemStats
					ioBefore := boardSearchBenchProcess(b)
					filesBefore := wsstate.FileIOCounters()
					bs, st := batches.Load(), stages.Load()
					var previousInstance uint64
					stores.peekHeldByReplyID(reg.ReplyID, func(db *wswhiteboard.BoardDB) { previousInstance = db.Instance() })
					runtime.ReadMemStats(&before)
					b.StartTimer()
					start := time.Now()
					raw = read(b, mode, query)
					elapsed += time.Since(start)
					b.StopTimer()
					runtime.ReadMemStats(&after)
					ioAfter := boardSearchBenchProcess(b)
					filesAfter := wsstate.FileIOCounters()
					heap += int64(after.HeapAlloc) - int64(before.HeapAlloc)
					rss += ioAfter.rss - ioBefore.rss
					readOps += ioAfter.readOps - ioBefore.readOps
					writeOps += ioAfter.writeOps - ioBefore.writeOps
					otherOps += ioAfter.otherOps - ioBefore.otherOps
					readBytes += ioAfter.readBytes - ioBefore.readBytes
					writeBytes += ioAfter.writeBytes - ioBefore.writeBytes
					for k, v := range filesAfter {
						if !strings.HasPrefix(k, "file_io_site:") {
							wrappers[k] += v - filesBefore[k]
						}
					}
					batchTotal += batches.Load() - bs
					stageTotal += stages.Load() - st
					stores.peekHeldByReplyID(reg.ReplyID, func(db *wswhiteboard.BoardDB) {
						if db.Instance() != previousInstance {
							openTotal++
						}
					})
				}
				var response wswhiteboard.BoardSearchResponse
				if err := json.Unmarshal(raw, &response); err != nil {
					b.Fatal(err)
				}
				if !response.Complete || len(response.Results) == 0 {
					b.Fatalf("unexpected response complete=%v hits=%d", response.Complete, len(response.Results))
				}
				if phase == "cached" && batchTotal != 0 {
					b.Fatalf("cached scan batches=%d", batchTotal)
				}
				if phase != "cold_admission" && (openTotal != 0 || stageTotal != 0) {
					b.Fatalf("warm board IO stages=%d opens=%d", stageTotal, openTotal)
				}
				n := float64(b.N)
				if runtime.GOOS == "windows" {
					for unit, value := range map[string]float64{"read-ops/op": float64(readOps) / n, "write-ops/op": float64(writeOps) / n, "other-ops/op": float64(otherOps) / n, "read-B/op": float64(readBytes) / n, "write-B/op": float64(writeBytes) / n} {
						b.ReportMetric(value, unit)
					}
				} else {
					b.Log("Windows IO counters unavailable; wrapper deltas below exclude direct OS calls and SQLite VFS; RSS sampled from /proc/self/statm outside action")
				}
				for unit, value := range map[string]float64{"action-ns/op": float64(elapsed.Nanoseconds()) / n, "heap-delta-B/op": float64(heap) / n, "rss-delta-B/op": float64(rss) / n, "batches/op": float64(batchTotal) / n, "board-admissions/op": float64(openTotal) / n} {
					b.ReportMetric(value, unit)
				}
				stores.search.mu.Lock()
				b.Logf("hits=%d response_bytes=%d cache_entries=%d cache_bytes=%d wrapper_deltas=%v board_io_stages=%d", len(response.Results), len(raw), len(stores.search.entries), stores.search.bytes, wrappers, stageTotal)
				stores.search.mu.Unlock()
			})
		}
	}
	b.Run("concurrent_update", func(b *testing.B) {
		b.StopTimer()
		var wait, total time.Duration
		for i := 0; i < b.N; i++ {
			clearCache()
			ctx, cancel := wstestutil.WaitContext(b)
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			var raw []byte
			var searchErr error
			stores.search.observe = func(stage string) {
				if stage == "batch" {
					once.Do(func() {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
						}
					})
				}
			}
			go func() { defer close(done); raw, searchErr = src.ReadBoardSearch(ctx, reg, "quick", "꿩쨟뾿") }()
			// Always join before the registry or temporary fixture can close.
			func() {
				defer func() { cancel(); wstestutil.WaitSignal(b, "search joined", done) }()
				wstestutil.WaitSignal(b, "scan released first ownership batch", entered)
				start := time.Now()
				err := stores.use(root, key, nil, true, func(slot *whiteboardSlot) error {
					wait += time.Since(start)
					out, problems, committed, err := slot.board.Apply(`<wb:topic name="topic-000"><wb:log>concurrent latencyneedle 꿩쨟뾿 update</wb:log></wb:topic>`, wswhiteboard.Env{Now: time.Date(2026, 12, 16, 0, 0, i, 0, time.UTC)}, nil)
					if err != nil {
						return err
					}
					if !committed || out.Accepted == 0 || len(problems) > 0 {
						return fmt.Errorf("apply accepted=%d committed=%v problems=%v", out.Accepted, committed, problems)
					}
					return nil
				})
				total += time.Since(start)
				close(release)
				if err != nil {
					b.Fatal(err)
				}
				wstestutil.WaitSignal(b, "search retry completed", done)
				if searchErr != nil {
					b.Fatal(searchErr)
				}
				var response wswhiteboard.BoardSearchResponse
				if err := json.Unmarshal(raw, &response); err != nil || !response.Complete {
					b.Fatalf("retry response err=%v complete=%v", err, response.Complete)
				}
			}()
		}
		stores.search.observe = nil
		b.ReportMetric(float64(wait.Nanoseconds())/float64(b.N), "update-admission-ns/op")
		b.ReportMetric(float64(total.Nanoseconds())/float64(b.N), "update-total-ns/op")
		b.ReportMetric(float64(total.Nanoseconds())/float64(b.N), "ns/op")
		b.Log("real BoardDB.Apply through registry; search paused outside locks at first batch; proves yield opportunity, not worst-case writer starvation or full MCP wb:update dispatch")
	})
	b.Run("batch_owned_scan", func(b *testing.B) {
		var maxHeld time.Duration
		var count int
		var instance, revision uint64
		stores.peekHeldByReplyID(reg.ReplyID, func(db *wswhiteboard.BoardDB) { instance, revision = db.Instance(), db.Revision() })
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			search := wswhiteboard.NewBoardSearch("quick", "꿩쨟뾿")
			err := wswhiteboard.ScanBoardSearch(context.Background(), instance, revision, func(fn func(*wswhiteboard.BoardDB)) bool {
				return stores.peekHeldByReplyID(reg.ReplyID, func(db *wswhiteboard.BoardDB) {
					start := time.Now()
					fn(db)
					held := time.Since(start)
					if held > maxHeld {
						maxHeld = held
					}
					count++
				})
			}, search)
			if err != nil {
				b.Fatal(err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(maxHeld.Nanoseconds()), "max-owned-callback-ns")
		b.ReportMetric(float64(count)/float64(b.N), "batches/op")
		b.Log("callback duration under slot.mu includes BoardDB extraction; excludes slot acquire/release bookkeeping; upper bound on b.mu extraction, not exact total slot lock hold")
	})
}

func boardSearchBenchState() *wswhiteboard.State {
	st := &wswhiteboard.State{Seq: 100, Labels: map[string]string{}, CloseResults: map[string]string{}}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	prose := strings.Repeat("검색 기능 command palette latency and cancellation: retain historical decisions, bounded SQLite batches and Korean English fuzzy matching. ", 7)
	panel := strings.Repeat("## Implementation evidence\n검색 결과 and navigation preserve entry identities. Measure cache reuse and write contention.\n", 70)
	for i := 0; i < 500; i++ {
		topic := fmt.Sprintf("topic-%03d", i)
		st.Labels[topic] = fmt.Sprintf("Search architecture 검색 기능 %03d", i)
		if i >= 50 {
			st.ClosedTopics = append(st.ClosedTopics, topic)
			st.CloseResults[topic] = "Delivered implementation and verification."
		}
		doc := wswhiteboard.TopicDoc{Name: topic, Changed: 100, ChangedAt: base.Format(time.RFC3339)}
		for j := 0; j < 64; j++ {
			st.EntrySeq++
			e := wswhiteboard.Entry{ID: fmt.Sprintf("e%d", st.EntrySeq), Kind: wswhiteboard.EntryAgent, Text: fmt.Sprintf("Iteration %d topic %d: %s", j, i, prose), At: base.Add(time.Duration(i*64+j) * time.Minute).Format(time.RFC3339), Seq: j + 1}
			if j%8 == 0 {
				e.Role = wswhiteboard.EntryRoleReply
			}
			if j == 0 && i%10 == 0 {
				e.Text += " latencyneedle 꿩쨟뾿"
			}
			doc.Entries = append(doc.Entries, e)
		}
		for p := 0; p < 2; p++ {
			st.PanelCounter++
			for v := 0; v < 3; v++ {
				st.EntrySeq++
				doc.Entries = append(doc.Entries, wswhiteboard.Entry{ID: fmt.Sprintf("e%d", st.EntrySeq), Kind: wswhiteboard.EntryPanel, PanelID: fmt.Sprintf("p%d", st.PanelCounter), PanelName: fmt.Sprintf("design-%d", p), Recap: fmt.Sprintf("Design revision %d", v), Text: panel, At: base.Add(time.Duration(i*100+v) * time.Minute).Format(time.RFC3339), Seq: 70 + v})
			}
		}
		st.Topics = append(st.Topics, doc)
		for j := 0; j < 4; j++ {
			st.Counter++
			item := wswhiteboard.Item{ID: st.Counter, Class: wswhiteboard.ClassCheck, Topic: topic, Title: fmt.Sprintf("Verify cancellation %d", j), Status: wswhiteboard.StatusOpen, Changed: 100, ChangedAt: base.Format(time.RFC3339)}
			if i >= 50 {
				item.Status = wswhiteboard.StatusAnswered
				item.Answer = "Verified historical search and navigation."
				item.AnswerQuote = "Acceptance evidence"
				item.AnsweredAt = base.Format(time.RFC3339)
				st.SettleSeq++
				item.Settled = st.SettleSeq
			}
			st.Items = append(st.Items, item)
		}
	}
	return st
}

type boardSearchBenchCounters struct {
	rss                                                int64
	readOps, writeOps, otherOps, readBytes, writeBytes uint64
}
