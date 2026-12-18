package wsagent

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func degenerationAuditMarkers(events []auditEvent) int {
	n := 0
	for _, ev := range events {
		if ev.ev.Subkind == "degeneration_aborted" {
			n++
		}
	}
	return n
}

func TestPiRPCDegenerationAuditMapperThresholdParity(t *testing.T) {
	fixtures := []struct {
		name, payload, signal string
		at                    int
		types                 []string
	}{
		{name: "Arabic", payload: degenerationExactShortRepeat("و"), signal: degenerationSignalRepetition, at: degenerationShortRepeatMinMatch + len("و"), types: []string{"text_delta", "thinking_delta", "text_end"}},
		{name: "closing tags", payload: strings.Repeat("</parameter>", 400), signal: degenerationSignalRepetition, at: 32 * len("</parameter>"), types: []string{"text_delta", "thinking_delta", "text_end"}},
		{name: "low entropy", payload: degenerationLowEntropy(4 * 1024), signal: degenerationSignalEntropyCollapse, at: 4 * 1024, types: []string{"text_delta", "thinking_delta", "text_end"}},
		{name: "sustained collapse", payload: strings.Repeat(degenerationDistinct(257), 24), signal: degenerationSignalEntropyCollapse, at: 4 * 1024, types: []string{"text_delta", "thinking_delta", "text_end"}},
		{name: "text cap", payload: degenerationDistinct(degenerationNoProgressMax), signal: degenerationSignalNoProgress, at: degenerationNoProgressMax, types: []string{"text_delta", "text_end"}},
		{name: "thinking cap", payload: degenerationDistinct(degenerationThinkingNoProgressMax), signal: degenerationSignalNoProgress, at: degenerationThinkingNoProgressMax, types: []string{"thinking_delta"}},
	}
	for _, fixture := range fixtures {
		for _, typ := range fixture.types {
			name, payload := fixture.name, fixture.payload
			t.Run(name+"/"+typ, func(t *testing.T) {
				m := newPiRPCMapper("parity", "", true)
				a := newPiRPCAudit("s1", "")
				var mapperTrip, auditTrip *degenerationTrip
				markers := 0
				chunk := 4093 // Detector tests own 1-byte coverage; adapters use non-aligned chunks.
				if len(payload) >= degenerationThinkingNoProgressMax {
					chunk = 32749
				}
				if typ == "text_end" {
					chunk = len(payload)
				}
				for i := 0; i < len(payload); i += chunk {
					line := degenerationUpdate(t, typ, payload[i:min(i+chunk, len(payload))])
					// Audit sees the line first, with entirely independent state.
					recognized, carried, events := a.mapLine(line, time.Unix(1, 0))
					if !recognized || len(carried) != 0 {
						t.Fatalf("delta was not recognized: %t %+v", recognized, carried)
					}
					markers += degenerationAuditMarkers(events)
					trips := degenerationTrips(m.mapLine(line, nopReplies{}))
					if len(trips) > 0 {
						mapperTrip, auditTrip = trips[0], a.degeneration
						if auditTrip == nil || *mapperTrip != *auditTrip || markers != 1 || mapperTrip.signal != fixture.signal || mapperTrip.bytes != fixture.at {
							t.Fatalf("trip mismatch mapper=%+v audit=%+v markers=%d", mapperTrip, auditTrip, markers)
						}
						if mapperTrip == auditTrip {
							t.Fatal("mapper and audit share a trip pointer")
						}
						break
					}
					if a.degeneration != nil {
						t.Fatal("audit tripped before mapper")
					}
				}
				if mapperTrip == nil || auditTrip == nil {
					t.Fatal("positive fixture never tripped")
				}
			})
		}
	}
}

func TestPiRPCDegenerationAuditMapperBoundaryParity(t *testing.T) {
	for name, boundary := range degenerationResetBoundaries() {
		for _, typ := range []string{"text_delta", "thinking_delta"} {
			t.Run(name+"/"+typ, func(t *testing.T) {
				m := newPiRPCMapper("boundary", "", true)
				a := newPiRPCAudit("s1", "")
				prefix := degenerationUpdate(t, typ, strings.Repeat("ab", degenerationShortRepeatMinMatch/2))
				for i, line := range [][]byte{prefix, boundary, prefix, degenerationUpdate(t, typ, "ab")} {
					_, _, events := a.mapLine(line, time.Unix(1, 0))
					trips := degenerationTrips(m.mapLine(line, nopReplies{}))
					if i == 1 && typ == "thinking_delta" && (m.segments.thinking.noProgressMax != degenerationThinkingNoProgressMax || a.segments.thinking.noProgressMax != degenerationThinkingNoProgressMax) {
						t.Fatalf("boundary lost thinking cap: mapper=%d audit=%d", m.segments.thinking.noProgressMax, a.segments.thinking.noProgressMax)
					}
					want := 0
					if i == 3 {
						want = 1
					}
					if len(trips) != want || degenerationAuditMarkers(events) != want {
						t.Fatalf("line %d: mapper trips=%d audit markers=%d, want %d", i, len(trips), degenerationAuditMarkers(events), want)
					}
				}
				if a.degeneration == nil || m.degeneration == nil || *a.degeneration != *m.degeneration {
					t.Fatalf("boundary trip parity: mapper=%+v audit=%+v", m.degeneration, a.degeneration)
				}
			})
		}
	}
}

func TestPiRPCDegenerationAuditTextEndAndCounterParity(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines [][]byte
	}{
		{"empty delta permits fallback", [][]byte{
			degenerationUpdate(t, "text_delta", ""),
			degenerationUpdate(t, "text_end", degenerationExactShortRepeat("xy")),
		}},
		{"separate thinking counter", [][]byte{
			degenerationUpdate(t, "text_delta", strings.Repeat("ab", degenerationShortRepeatMinMatch/2)),
			degenerationUpdate(t, "thinking_delta", strings.Repeat("ab", degenerationShortRepeatMinMatch/2)),
			degenerationUpdate(t, "thinking_delta", "ab"),
		}},
		{"seen text ignores fallback until assistant start", [][]byte{
			degenerationUpdate(t, "text_delta", "safe"),
			degenerationUpdate(t, "text_end", degenerationExactShortRepeat("xy")),
			[]byte(`{"type":"message_start","message":{"role":"assistant"}}`),
			degenerationUpdate(t, "text_end", degenerationExactShortRepeat("xy")),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newPiRPCMapper("fallback-parity", "", true)
			a := newPiRPCAudit("s1", "")
			for i, line := range tc.lines {
				_, _, audit := a.mapLine(line, time.Unix(1, 0))
				trips := degenerationTrips(m.mapLine(line, nopReplies{}))
				want := 0
				if i == len(tc.lines)-1 {
					want = 1
				}
				if len(trips) != want || degenerationAuditMarkers(audit) != want {
					t.Fatalf("line %d: mapper=%d audit=%d want=%d", i, len(trips), degenerationAuditMarkers(audit), want)
				}
			}
		})
	}
}

func TestPiRPCDegenerationAuditMapperTripLatchParity(t *testing.T) {
	m := newPiRPCMapper("latch-parity", "", true)
	a := newPiRPCAudit("s1", "")
	failed := degenerationUpdate(t, "thinking_delta", degenerationExactShortRepeat("و"))
	mapBoth := func(line []byte, want int) {
		t.Helper()
		_, _, audit := a.mapLine(line, time.Unix(1, 0))
		trips := degenerationTrips(m.mapLine(line, nopReplies{}))
		if len(trips) != want || degenerationAuditMarkers(audit) != want {
			t.Fatalf("line %s: mapper=%d audit=%d want=%d", line, len(trips), degenerationAuditMarkers(audit), want)
		}
	}
	mapBoth(failed, 1)
	for _, boundary := range [][]byte{
		[]byte(`{"type":"message_start","message":{"role":"assistant"}}`),
		[]byte(`{"type":"message_end","message":null}`),
		[]byte(`{"type":"tool_execution_start"}`),
		[]byte(`{"type":"turn_end"}`),
		[]byte(`{"type":"agent_end"}`),
		[]byte(`{"type":"agent_start"}`), // not terminal evidence
		[]byte(`{"type":"agent_settled","aborted":true}`),
	} {
		mapBoth(boundary, 0)
		mapBoth(failed, 0)
		if a.degeneration == nil || m.degeneration == nil {
			t.Fatalf("trip cleared at %s", boundary)
		}
	}
	mapBoth([]byte(`{"type":"agent_start"}`), 0)
	mapBoth(failed, 1)
}

func TestPiRPCDegenerationAuditMapperNegativeParity(t *testing.T) {
	for name, payload := range degenerationNegativeFixtures() {
		for _, typ := range []string{"text_delta", "thinking_delta", "text_end"} {
			t.Run(name+"/"+typ, func(t *testing.T) {
				a := newPiRPCAudit("s1", "")
				m := newPiRPCMapper("negative-parity", "", true)
				line := degenerationUpdate(t, typ, payload)
				_, _, audit := a.mapLine(line, time.Unix(1, 0))
				if degenerationAuditMarkers(audit) != 0 || len(degenerationTrips(m.mapLine(line, nopReplies{}))) != 0 {
					t.Fatal("legitimate output tripped an adapter")
				}
			})
		}
	}
}

func TestPiRPCDegenerationHealthyThinkingCorpusParity(t *testing.T) {
	payload := degenerationHealthyCorpus(192 * 1024)
	for _, chunk := range []int{32749, len(payload)} {
		t.Run(fmt.Sprintf("chunk-%d", chunk), func(t *testing.T) {
			m := newPiRPCMapper("healthy-thinking", "", true)
			a := newPiRPCAudit("s1", "")
			for start := 0; start < len(payload); start += chunk {
				end := min(start+chunk, len(payload))
				line := degenerationUpdate(t, "thinking_delta", payload[start:end])
				_, _, audit := a.mapLine(line, time.Unix(1, 0))
				if degenerationAuditMarkers(audit) != 0 || len(degenerationTrips(m.mapLine(line, nopReplies{}))) != 0 {
					t.Fatalf("healthy thinking tripped at %d bytes", start)
				}
			}
		})
	}
}

// The capture receives raw lines without any mapper, proving that its detector
// does not depend on a display event or runner callback to remove failed bodies.
func TestPiRPCDegenerationIndependentAuditCaptureAndReopen(t *testing.T) {
	for _, typ := range []string{"text_delta", "thinking_delta", "text_end"} {
		t.Run(typ, func(t *testing.T) {
			root := t.TempDir()
			sink := openStoreSink(t, root)
			a := newPiRPCAudit("s1", "")
			capture := newAuditCapture(&auditTap{
				Session: wsaudit.Session{ID: "s1", Class: wsaudit.SessionHostedChild}, Sink: sink,
			}, BackendPiRPC, "independent-degeneration", a, false)
			t.Cleanup(func() {
				capture.close()
				wstestutil.WaitSignal(t, "independent audit cleanup", capture.done)
			})
			failed := "FAILED_PAYLOAD_" + strings.Repeat("xy", 2048)
			seq := uint64(0)
			feed := func(line []byte) {
				t.Helper()
				seq++
				capture.lineWithEvidence(line, seq, false, piAbortEvidence{observed: true, replay: true})
			}
			feed([]byte(`{"type":"agent_start"}`))
			feed(degenerationUpdate(t, typ, failed))
			flush := func() []wsaudit.Envelope {
				t.Helper()
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				if err := capture.flushAccepted(ctx); err != nil {
					t.Fatal(err)
				}
				return storeEvents(t, sink)
			}
			degenerationAssertAuditClean(t, flush(), "FAILED_PAYLOAD", true)
			for _, line := range degenerationPostTripLines(t, failed) {
				feed(line)
			}
			feed([]byte(`{"type":"agent_settled","aborted":true}`))
			degenerationAssertAuditClean(t, flush(), "FAILED_PAYLOAD", true)
			// Settlement alone does not make a retry/error echo admissible.
			feed(degenerationLine(t, map[string]any{"type": "auto_retry_start", "errorMessage": failed, "attempt": 2}))
			degenerationAssertAuditClean(t, flush(), "FAILED_PAYLOAD", true)

			feed([]byte(`{"type":"agent_start"}`))
			feed([]byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"clean next attempt"}]}}`))
			before := flush()
			if got := find(before, ofKind(wsaudit.KindThinking)); len(got) != 1 || got[0].Out != "clean next attempt" {
				t.Fatalf("audit did not recover at next logical run: %+v", got)
			}
			capture.close()
			wstestutil.WaitSignal(t, "independent audit drained", capture.done)
			if err := sink.Close(); err != nil {
				t.Fatal(err)
			}
			reopened := openStoreSink(t, root)
			after := storeEvents(t, reopened)
			degenerationAssertAuditClean(t, after, "FAILED_PAYLOAD", true)
			if len(after) != len(before) {
				t.Fatalf("reopen changed audit event count: %d vs %d", len(after), len(before))
			}
		})
	}
}

func degenerationAssertAuditClean(t *testing.T, events []wsaudit.Envelope, failed string, wantMarker bool) {
	t.Helper()
	markers := 0
	for _, ev := range events {
		raw := string(degenerationLine(t, ev))
		if strings.Contains(raw, failed) || strings.Contains(raw, "Request aborted") ||
			ev.Kind == wsaudit.KindCompaction || ev.Subkind == "interrupted" ||
			ev.Meta["abort_attribution"] != nil {
			t.Fatalf("failed output/sample or compaction abort reached audit: %+v", ev)
		}
		if ev.Subkind == "degeneration_aborted" {
			markers++
			if ev.Kind != wsaudit.KindSystem || ev.Out != degenerationMarker {
				t.Fatalf("bad audit marker: %+v", ev)
			}
		}
	}
	want := 0
	if wantMarker {
		want = 1
	}
	if markers != want {
		t.Fatalf("audit markers=%d, want %d", markers, want)
	}
}

func TestPiRPCDegenerationAuditAndLiveFlushBeforeAfterAbortedMessageEnd(t *testing.T) {
	for _, typ := range []string{"text_delta", "thinking_delta", "text_end"} {
		t.Run(typ, func(t *testing.T) {
			sink := openStoreSink(t, t.TempDir())
			m := newPiRPCMapper("flush", "", true)
			m.abortIDs = map[string]struct{}{"daemon-owned-abort": {}}
			rig := newAuditRigWith(t, sink, "degeneration-flush", m, pirpcProtocol{})
			now := func() time.Time { return time.UnixMilli(1000) }
			writer := newLiveWriter(t.TempDir(), "degeneration-flush", BackendPiRPC, now, io.Discard)
			// A hosted cache avoids real stream timers; forced flushes below
			// exercise the same disk writer used by an actor's terminal flush.
			writer.setSlot(&cacheSlot{cache: &wsdashboard.SnapshotCache{}, dir: writer.dir})
			t.Cleanup(writer.stopStreamTimer)
			cursor := 0
			feed := func(line []byte) []Event {
				t.Helper()
				rig.kept(string(line))
				wstestutil.Wait(t, "mapper line applied", func() (bool, string) { return rig.displayLines() >= int(rig.seq), "waiting for LineEnd" })
				rig.mu.Lock()
				events := append([]Event(nil), rig.evs[cursor:]...)
				cursor = len(rig.evs)
				rig.mu.Unlock()
				for _, ev := range events {
					if ev.TurnStart {
						writer.apply(wslive.Event{Kind: wslive.KindTurnStart})
					}
					if ev.Live != nil {
						writer.apply(*ev.Live)
					}
					if ev.TurnEnd {
						writer.apply(wslive.Event{Kind: wslive.KindTurnEnd, Reason: ev.TurnReason})
					}
				}
				return events
			}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			assertClean := func() {
				t.Helper()
				if err := rig.p.flushAudit(ctx); err != nil {
					t.Fatal(err)
				}
				degenerationAssertAuditClean(t, storeEvents(t, sink), "FAILED_PAYLOAD", true)
				writer.flushSnapshot(snapshotFlushClose)
				snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(writer.dir))
				if err != nil {
					t.Fatal(err)
				}
				serialized := string(degenerationLine(t, snap))
				if strings.Contains(serialized, "FAILED_PAYLOAD") || strings.Contains(serialized, "Request aborted") {
					t.Fatalf("failed outstanding reply survived flush: %s", serialized)
				}
				records, err := wslive.ReadRingRecords(wslive.RingDir(writer.dir))
				if err != nil {
					t.Fatal(err)
				}
				replies := 0
				for _, record := range records {
					if strings.Contains(string(degenerationLine(t, record)), "FAILED_PAYLOAD") || record.Kind == wslive.RingCompact {
						t.Fatalf("failed payload/compaction reached conversation ring: %+v", record)
					}
					if record.Kind == wslive.RingReply {
						replies++
						if record.Text != degenerationMarker || record.Source == "" {
							t.Fatalf("bad conversation marker: %+v", record)
						}
					}
				}
				if replies != 1 {
					t.Fatalf("conversation marker count=%d, want 1", replies)
				}
			}
			feed([]byte(`{"type":"agent_start"}`))
			feed([]byte(`{"type":"message_start","message":{"role":"assistant"}}`))
			// Leave an outstanding failed prefix in live state even when the
			// actual trip is in thinking, to prove the marker replaces it.
			feed(degenerationUpdate(t, "text_delta", "FAILED_PAYLOAD_prefix "))
			if typ == "text_end" {
				// The fallback only applies to an assistant segment with no
				// text delta; retain a stale live reply across that boundary.
				feed([]byte(`{"type":"message_start","message":{"role":"assistant"}}`))
			}
			failed := "FAILED_PAYLOAD_" + strings.Repeat("xy", 2048)
			degenerationAssertTrip(t, filterDegenerationOutput(feed(degenerationUpdate(t, typ, failed))))
			assertClean() // no message_end or agent settlement has arrived
			for _, line := range degenerationPostTripLines(t, failed) {
				feed(line)
			}
			assertClean() // full aborted assistant/thinking bodies were attached
			settled := feed([]byte(`{"type":"agent_settled","aborted":true}`))
			for _, ev := range settled {
				if ev.TurnEnd && (ev.TurnError != "degeneration_aborted" || ev.TurnReason != "") {
					t.Fatalf("degeneration attributed to a normal/compaction abort: %+v", ev)
				}
			}
			assertClean()
			rig.p.finish(nil)
			wstestutil.WaitSignal(t, "flush audit drained", rig.p.audit.done)
			wstestutil.WaitSignal(t, "flush display drained", rig.evsDone)
		})
	}
}

func filterDegenerationOutput(events []Event) []Event {
	var out []Event
	for _, ev := range events {
		if ev.Live != nil && ev.Live.Kind == wslive.KindReply || ev.degeneration != nil {
			out = append(out, ev)
		}
	}
	return out
}
