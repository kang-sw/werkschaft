package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Every value here is synthetic, and no failure message prints one.

func liveSurfaceValue(name string) string {
	sum := sha256.Sum256([]byte("synthetic dashboard surface " + name))
	return hex.EncodeToString(sum[:])
}

func liveSurfaceHost(values ...string) lockWakeLiveHost {
	return lockWakeLiveHost{live: wsredact.NewLiveTokens(values, nil, nil)}
}

// liveSurfaceLeak reports whether text holds the value or any 12 digits of it,
// which is what a cut through an unmasked value would leave.
func liveSurfaceLeak(text, value string) bool {
	for from := 0; from+12 <= len(value); from++ {
		if strings.Contains(text, value[from:from+12]) {
			return true
		}
	}
	return false
}

// liveSurfaceFiles is every byte stored under dir.
func liveSurfaceFiles(t *testing.T, dir string) string {
	t.Helper()
	var all strings.Builder
	if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		all.Write(raw)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return all.String()
}

// The daemon's own audit store takes the agent host's lookup.
func TestLiveTokenAuditStoreUsesTheAgentHost(t *testing.T) {
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	d := &Daemon{dir: t.TempDir(), agents: liveSurfaceHost(token)}
	d.openAudit(io.Discard)
	if d.audit == nil {
		t.Fatal("audit store did not open")
	}
	t.Cleanup(d.closeAudit)
	ctx := context.Background()
	ev, err := wsaudit.NewEnvelope("sess", "claude", time.Now(), wsaudit.KindToolResult)
	if err != nil {
		t.Fatal(err)
	}
	ev.Out = "digest " + digest + " value " + token
	if err := d.AuditSink().Append(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if err := d.AuditStore().Flush(ctx); err != nil {
		t.Fatal(err)
	}
	view, err := d.AuditStore().View(ctx, "sess")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Events) != 1 {
		t.Fatalf("events = %d, want 1", len(view.Events))
	}
	got := view.Events[0]
	if got.Out != "digest "+digest+" value "+wsredact.Mask {
		t.Error("the stored body is not the original with only the live value masked")
	}
	if len(got.Redactions) != 1 || got.Redactions[0].Rule != wsredact.RuleLiveToken {
		t.Errorf("redactions = %+v", got.Redactions)
	}
	stored := liveSurfaceFiles(t, d.dir)
	if liveSurfaceLeak(stored, token) {
		t.Error("the live value is on disk")
	}
	if !strings.Contains(stored, digest) {
		t.Error("the unrelated digest is not on disk")
	}
}

// liveTranscriptHost is the transcript fake that also names live values.
type liveTranscriptHost struct {
	transcriptTestHost
	live *wsredact.LiveTokens
}

func (h *liveTranscriptHost) LiveTokens() *wsredact.LiveTokens { return h.live }

func newLiveTranscriptDaemon(t *testing.T, values ...string) (*Daemon, *fixtureAudit) {
	t.Helper()
	recs := transcriptLineage()
	d, audit := newTranscriptDaemon(t, recs)
	d.agents = &liveTranscriptHost{
		transcriptTestHost: transcriptTestHost{fakeConvAgentHost{records: recs}},
		live:               wsredact.NewLiveTokens(values, nil, nil),
	}
	return d, audit
}

// History written before the value was known is raw on disk. A search masks it
// before it cuts the snippet, at both ends of the excerpt and at the head clip.
func TestLiveTokenTranscriptSearchMasksBeforeTheCut(t *testing.T) {
	ctx := context.Background()
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	d, audit := newLiveTranscriptDaemon(t, token)
	// The excerpt starts 256 bytes before the match and is
	// TranscriptSnippetMax long: a raw cut would halve both values.
	lead, tail := 256-32-len(digest)-len(" needle "), TranscriptSnippetMax-256-len("needle ")-32
	body := strings.Repeat("a ", 200) + token + strings.Repeat("b", lead) + digest + " needle " +
		strings.Repeat("c", tail) + token + strings.Repeat(" d", 200)
	ring := appendTranscriptRing(t, d.dir, "childone", wslive.RingEntry{Kind: wslive.RingReply, Text: body})
	audit.set("childone", wsauditstore.View{InventoryRevision: 1, Events: []wsaudit.Envelope{
		trAuditEv("live1", 1, ring.At.Add(time.Millisecond), wsaudit.KindToolCall, body, ""),
		trAuditEv("live2", 2, ring.At.Add(2*time.Millisecond), wsaudit.KindToolResult, "", body),
	}})
	search := func(req TranscriptSearchRequest) []TranscriptHit {
		t.Helper()
		req.CallerReplyID, req.CallerWSKey, req.TargetReplyID = "leadone", "lead-key-0001", "childone"
		resp, err := d.TranscriptSearch(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		for _, hit := range resp.Hits {
			if liveSurfaceLeak(hit.Snippet, token) {
				t.Errorf("%s %s: the snippet holds a piece of the live value", hit.Source, hit.ID)
			}
		}
		return resp.Hits
	}
	hits := search(TranscriptSearchRequest{Query: "needle"})
	if len(hits) != 3 {
		t.Fatalf("hits = %d, want 3", len(hits))
	}
	for _, hit := range hits {
		if !strings.Contains(hit.Snippet, digest+" needle ") {
			t.Errorf("%s %s: the snippet lost the unrelated digest", hit.Source, hit.ID)
		}
	}
	// Asking for the value itself shows no more of it.
	search(TranscriptSearchRequest{Query: token})
	search(TranscriptSearchRequest{Query: token[:20]})

	head := strings.Repeat("x", TranscriptSnippetMax-20) + token + strings.Repeat("y", 100)
	audit.set("childone", wsauditstore.View{InventoryRevision: 2, Events: []wsaudit.Envelope{
		trAuditEv("live3", 3, ring.At.Add(3*time.Millisecond), wsaudit.KindToolResult, "", head),
	}})
	hits = search(TranscriptSearchRequest{Sources: []string{TranscriptSourceAudit}})
	if len(hits) != 1 {
		t.Fatalf("head hits = %d, want 1", len(hits))
	}
	if !strings.HasPrefix(hits[0].Snippet, strings.Repeat("x", TranscriptSnippetMax-20)+wsredact.Mask) {
		t.Error("the head clip does not show the mask in place of the value")
	}
}

// A read pages over the masked body: the pages join to it, its size is the
// masked size, and no page ends inside a value.
func TestLiveTokenTranscriptReadPagesTheMaskedBody(t *testing.T) {
	ctx := context.Background()
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	d, audit := newLiveTranscriptDaemon(t, token)
	body := "digest " + digest + " " + strings.Repeat("value "+token+" ", 12) + "end"
	masked := strings.ReplaceAll(body, token, wsredact.Mask)
	ring := appendTranscriptRing(t, d.dir, "childone", wslive.RingEntry{Kind: wslive.RingReply, Text: body})
	audit.set("childone", wsauditstore.View{InventoryRevision: 1, Events: []wsaudit.Envelope{
		trAuditEv("live1", 1, ring.At.Add(time.Millisecond), wsaudit.KindToolResult, "", body),
	}})
	for source, id := range map[string]string{TranscriptSourceRing: ring.Name, TranscriptSourceAudit: "live1"} {
		t.Run(source, func(t *testing.T) {
			req := TranscriptReadRequest{CallerReplyID: "leadone", CallerWSKey: "lead-key-0001", TargetReplyID: "childone", Source: source}
			whole := req
			whole.ID = id
			resp, err := d.TranscriptRead(ctx, whole)
			if err != nil {
				t.Fatal(err)
			}
			if len(resp.Records) != 1 {
				t.Fatalf("records = %d, want 1", len(resp.Records))
			}
			text := resp.Records[0].Text
			if !strings.Contains(text, masked) || liveSurfaceLeak(text, token) {
				t.Error("the record is not the original with only the live value masked")
			}
			if resp.Records[0].Bytes != len(text) {
				t.Errorf("bytes = %d, want the masked size %d", resp.Records[0].Bytes, len(text))
			}

			req.Limit, req.MaxBytes = 1, 37
			var joined strings.Builder
			pages := 0
			for {
				resp, err := d.TranscriptRead(ctx, req)
				if err != nil {
					t.Fatal(err)
				}
				for _, rec := range resp.Records {
					if rec.Offset != joined.Len() || rec.Bytes != len(text) {
						t.Fatalf("page %d: offset %d of %d, want %d of %d", pages, rec.Offset, rec.Bytes, joined.Len(), len(text))
					}
					joined.WriteString(rec.Text)
				}
				if pages++; resp.NextCursor == "" || pages > len(text) {
					break
				}
				req.Cursor = resp.NextCursor
			}
			if pages < 2 {
				t.Errorf("pages = %d, want a paged read", pages)
			}
			if joined.String() != text {
				t.Error("the pages do not join to the whole record")
			}
		})
	}
}

// Both memo writes mask the text before they answer, cache or store it, in the
// metadata database and in the fallback file.
func TestLiveTokenMemosAreStoredMasked(t *testing.T) {
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	for _, withMeta := range []bool{true, false} {
		name := "fallback file"
		if withMeta {
			name = "metadata store"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			open := func(agents AgentHost) (*Daemon, func()) {
				t.Helper()
				d := &Daemon{dir: dir, agents: agents}
				if !withMeta {
					return d, func() {}
				}
				store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := store.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
					t.Fatal(err)
				}
				d.meta = store
				return d, func() { _ = store.Close() }
			}
			d, done := open(liveSurfaceHost(token))
			defer func() { done() }()
			check := func(step string, got GlobalMemo, all []GlobalMemo, want string) {
				t.Helper()
				if got.Text != want {
					t.Errorf("%s: the answer is not the text with only the live value masked", step)
				}
				if len(all) != 1 || all[0] != got {
					t.Errorf("%s: the list does not hold the answered memo alone", step)
				}
			}
			added := "add " + digest + " " + token
			memo, all, err := d.AddGlobalMemo(ctx, added, "")
			if err != nil {
				t.Fatal(err)
			}
			check("add", memo, all, "add "+digest+" "+wsredact.Mask)
			if liveSurfaceLeak(liveSurfaceFiles(t, dir), token) {
				t.Error("add: the live value is on disk")
			}

			want := "edit " + wsredact.Mask + " " + digest
			memo, all, err = d.EditGlobalMemo(ctx, memo.ID, "edit "+token+" "+digest)
			if err != nil {
				t.Fatal(err)
			}
			check("edit", memo, all, want)
			done()
			stored := liveSurfaceFiles(t, dir)
			if liveSurfaceLeak(stored, token) {
				t.Error("edit: the live value is on disk")
			}
			if !strings.Contains(stored, digest) {
				t.Error("edit: the unrelated digest is not on disk")
			}

			// What a restart loads is the masked memo.
			d, done = open(nil)
			var kept []string
			if withMeta {
				snap, err := d.meta.Load(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for _, row := range snap.GlobalMemos {
					var body GlobalMemo
					if err := json.Unmarshal(row.Body, &body); err != nil {
						t.Fatal(err)
					}
					kept = append(kept, body.Text)
				}
			} else {
				for _, stored := range d.GlobalMemos() {
					kept = append(kept, stored.Text)
				}
			}
			if len(kept) != 1 || kept[0] != want {
				t.Error("a restart does not load the masked memo alone")
			}
		})
	}
}
