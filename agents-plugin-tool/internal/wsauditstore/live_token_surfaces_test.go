package wsauditstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Every value here is synthetic, and no failure message prints one.

func liveSurfaceValue(name string) string {
	sum := sha256.Sum256([]byte("synthetic audit surface " + name))
	return hex.EncodeToString(sum[:])
}

func liveSurfaceLookup(values ...string) wsredact.LiveLookup {
	live := wsredact.NewLiveTokens(values, nil, nil)
	return func() *wsredact.LiveTokens { return live }
}

// storedLiveSurface is every byte the store keeps under root.
func storedLiveSurface(t *testing.T, root string) []byte {
	t.Helper()
	var all []byte
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		all = append(append(all, raw...), '\n')
		return err
	}))
	return all
}

// The model-seen bound follows the text through the mask: a bound before the
// value stays, one inside it moves to the end of the mask, one after it shifts.
func TestLiveTokenAuditMovesSeenBounds(t *testing.T) {
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	head := "é digest " + digest + " value "
	body := head + token + " tail of the body"
	masked := head + wsredact.Mask + " tail of the body"
	afterValue := len(head) + len(token)
	for _, c := range []struct {
		name string
		seen *int
		want *int
	}{
		{"unset", nil, nil},
		{"before", intp(5), intp(5)},
		{"at the start", intp(len(head)), intp(len(head))},
		{"inside", intp(len(head) + 20), intp(len(head) + len(wsredact.Mask))},
		{"at the end", intp(afterValue), intp(len(head) + len(wsredact.Mask))},
		{"after", intp(afterValue + 5), intp(len(head) + len(wsredact.Mask) + 5)},
		{"whole body", intp(len(body)), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			ev := testEnvelope(t, wsaudit.KindToolCall)
			ev.In, ev.Out = body, body
			ev.Seen = &wsaudit.SeenBounds{In: c.seen, Out: c.seen}
			got, err := prepare(ev, DefaultLimits(), liveSurfaceLookup(token))
			if err != nil {
				t.Fatal(err)
			}
			if got.In != masked || got.Out != masked {
				t.Error("a body is not the original with only the live value masked")
			}
			seen := got.Seen
			if seen == nil {
				seen = &wsaudit.SeenBounds{}
			}
			for field, bound := range map[string]*int{"in": seen.In, "out": seen.Out} {
				if (bound == nil) != (c.want == nil) || bound != nil && *bound != *c.want {
					t.Errorf("seen.%s = %s, want %s", field, showBound(bound), showBound(c.want))
				}
			}
			want := []wsaudit.Redaction{
				{Field: wsaudit.FieldIn, Offset: len(head), Rule: wsredact.RuleLiveToken, Length: len(token)},
				{Field: wsaudit.FieldOut, Offset: len(head), Rule: wsredact.RuleLiveToken, Length: len(token)},
			}
			if !slices.Equal(got.Redactions, want) {
				t.Errorf("redactions = %+v, want %+v", got.Redactions, want)
			}
		})
	}
}

func showBound(bound *int) string {
	if bound == nil {
		return "none"
	}
	return fmt.Sprint(*bound)
}

// The value is masked before the per-body cap, so a cut leaves no piece of it.
func TestLiveTokenAuditMasksBeforeTheBodyCap(t *testing.T) {
	token := liveSurfaceValue("token")
	lim := DefaultLimits()
	lim.BodyBytes = 8 * kib
	head := strings.Repeat("a", 4*1024-22) + " "
	ev := testEnvelope(t, wsaudit.KindToolResult)
	ev.Out = head + token + strings.Repeat(" b", 10*1024) + token
	got, err := prepare(ev, lim, liveSurfaceLookup(token))
	if err != nil {
		t.Fatal(err)
	}
	if got.StoredTrunc == nil || got.StoredTrunc.Out == nil {
		t.Fatal("the body was not cut")
	}
	for from := 0; from+8 <= len(token); from++ {
		if strings.Contains(got.Out, token[from:from+8]) {
			t.Fatalf("a piece of the live value from digit %d is stored", from)
		}
	}
	if len(got.Redactions) != 2 || got.Redactions[0].Offset != len(head) || !strings.HasSuffix(got.Out, " b"+wsredact.Mask) {
		t.Errorf("redactions = %+v", got.Redactions)
	}
}

// v0562Line is the event line of a segment as v0.56.2 decodes it, frozen here
// so that a new field or a new redaction shape fails this test.
type v0562Line struct {
	T     string            `json:"t"`
	ID    *wsaudit.SourceID `json:"id"`
	Event *v0562Envelope    `json:"e"`
}

type v0562Envelope struct {
	V          int              `json:"v"`
	ID         string           `json:"id"`
	Seq        uint64           `json:"seq"`
	Session    string           `json:"session"`
	At         string           `json:"at"`
	Harness    string           `json:"harness"`
	Kind       string           `json:"kind"`
	Subkind    string           `json:"subkind"`
	Turn       string           `json:"turn"`
	CallID     string           `json:"call_id"`
	ParentID   string           `json:"parent_id"`
	AgentID    string           `json:"agent_id"`
	ModelSeen  bool             `json:"model_seen"`
	In         string           `json:"in"`
	Out        string           `json:"out"`
	Meta       map[string]any   `json:"meta"`
	Raw        string           `json:"raw"`
	Redactions []v0562Redaction `json:"redactions"`
	Seen       *struct {
		In  *int `json:"in"`
		Out *int `json:"out"`
	} `json:"seen"`
	StoredTrunc json.RawMessage `json:"stored_trunc"`
}

type v0562Redaction struct {
	Field  string `json:"field"`
	Offset int    `json:"offset"`
	Rule   string `json:"rule"`
	Length int    `json:"length"`
	Count  int    `json:"count"`
}

// validate is v0.56.2's Envelope.Validate over the fields a mask can change.
func (e *v0562Envelope) validate() error {
	if e.V != 1 || e.Session == "" || e.Harness == "" || e.At == "" || !wsaudit.Kind(e.Kind).Valid() {
		return errors.New("invalid envelope head")
	}
	if e.Kind != string(wsaudit.KindOther) && e.Raw != "" {
		return errors.New("mapped kind with a raw body")
	}
	if e.Seen != nil && (e.Seen.In != nil && *e.Seen.In < 0 || e.Seen.Out != nil && *e.Seen.Out < 0) {
		return errors.New("negative seen bound")
	}
	for i, r := range e.Redactions {
		mapped := e.Kind != string(wsaudit.KindOther)
		if r.Field != "in" && r.Field != "out" && (r.Field != "raw" || mapped) ||
			r.Offset < 0 || r.Length <= 0 || r.Rule == "" || r.Count < 0 {
			return fmt.Errorf("redactions[%d] is invalid", i)
		}
	}
	return nil
}

// Every way into a segment masks: one event, a batch, and a compaction record.
// What is on disk stays a v0.56.2 record.
func TestLiveTokenAuditStoreMasksEveryWritePath(t *testing.T) {
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	body := "digest " + digest + " value " + token + " end"
	masked := "digest " + digest + " value " + wsredact.Mask + " end"
	root := t.TempDir()
	s, _ := openTest(t, root, func(o *Options) { o.LiveTokens = liveSurfaceLookup(token) })
	ctx := context.Background()
	want := 0
	add := func(kind wsaudit.Kind) {
		t.Helper()
		ev := testEnvelope(t, kind)
		want++
		ev.ID = fmt.Sprintf("ev-%d", want)
		if kind == wsaudit.KindOther {
			ev.Raw = body
		} else {
			ev.In, ev.Out = body, body
			ev.Seen = &wsaudit.SeenBounds{Out: intp(len(body) - 2)}
		}
		if err := s.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	add(wsaudit.KindToolCall)
	flush(t, s)
	release := holdAuditWriter(t, s) // The next three wait and are written as one batch.
	add(wsaudit.KindToolResult)
	add(wsaudit.KindOther)
	add(wsaudit.KindSystemReminder)
	release()
	flush(t, s)
	add(wsaudit.KindCompaction)
	flush(t, s)

	events, err := s.Events(ctx, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != want {
		t.Fatalf("the store returned %d events, want %d", len(events), want)
	}
	for _, ev := range events {
		if ev.Kind == wsaudit.KindOther {
			if ev.Raw != masked {
				t.Errorf("%s: raw is not the masked line", ev.Kind)
			}
		} else if ev.In != masked || ev.Out != masked || ev.Seen == nil || ev.Seen.Out == nil || *ev.Seen.Out != len(masked)-2 {
			t.Errorf("%s: bodies or seen bound are not masked in step", ev.Kind)
		}
	}

	stored := storedLiveSurface(t, root)
	if bytes.Contains(stored, []byte(token)) {
		t.Error("the live value reached the disk")
	}
	old := 0
	for _, raw := range bytes.Split(stored, []byte("\n")) {
		var probe struct {
			T string `json:"t"`
		}
		if json.Unmarshal(raw, &probe) != nil || probe.T != lineEvent {
			continue
		}
		var rec v0562Line
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rec); err != nil || rec.Event == nil {
			t.Errorf("v0.56.2 cannot decode event line %d: %v", old, err)
			continue
		}
		old++
		if err := rec.Event.validate(); err != nil {
			t.Errorf("v0.56.2 refuses a %s record: %v", rec.Event.Kind, err)
		}
		if len(rec.Event.Redactions) == 0 {
			t.Errorf("%s: no redaction is recorded", rec.Event.Kind)
		}
		for _, r := range rec.Event.Redactions {
			if r.Rule != wsredact.RuleLiveToken || r.Length != len(token) {
				t.Errorf("%s: redaction = %+v", rec.Event.Kind, r)
			}
		}
	}
	if old != want {
		t.Errorf("found %d event lines on disk, want %d", old, want)
	}
}

// A store without a lookup, or with one that holds nothing, keeps a bare digest.
func TestLiveTokenAuditStoreWithoutValuesKeepsText(t *testing.T) {
	value := liveSurfaceValue("token")
	for name, live := range map[string]wsredact.LiveLookup{
		"no lookup":   nil,
		"no snapshot": func() *wsredact.LiveTokens { return nil },
		"no values":   liveSurfaceLookup(),
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := openTest(t, t.TempDir(), func(o *Options) { o.LiveTokens = live })
			ev := testEnvelope(t, wsaudit.KindToolResult)
			ev.Out = "sum " + value
			ev.Seen = &wsaudit.SeenBounds{Out: intp(10)}
			if err := s.Append(context.Background(), ev); err != nil {
				t.Fatal(err)
			}
			flush(t, s)
			got, ok, err := s.Event(context.Background(), "sess-1", ev.ID)
			if err != nil || !ok {
				t.Fatalf("read back: found %v, %v", ok, err)
			}
			if got.Out != ev.Out || len(got.Redactions) != 0 || got.Seen == nil || *got.Seen.Out != 10 {
				t.Error("a record changed without a live value")
			}
		})
	}
}
