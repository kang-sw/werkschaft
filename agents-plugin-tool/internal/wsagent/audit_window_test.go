package wsagent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
)

type carryoverWindow struct {
	event         wsaudit.Envelope
	latest, views int
}

func (s *carryoverWindow) View(context.Context, string) (wsauditstore.View, error) {
	s.views++
	return wsauditstore.View{}, errors.New("whole view must not be used")
}
func (s *carryoverWindow) CurrentWindow(context.Context, string, wsauditstore.WindowReadLimits) (wsauditstore.CompactionWindow, error) {
	return wsauditstore.CompactionWindow{}, nil
}
func (s *carryoverWindow) LatestCompaction(context.Context, string) (wsaudit.Envelope, bool, error) {
	s.latest++
	return s.event, true, nil
}

func TestCompactionCarryoverUsesLatestWindowReader(t *testing.T) {
	t.Parallel()
	prior := &wscompact.LeadSummary{Prose: make([]string, len(wscompact.ProseFields()))}
	prior.Prose[0] = "structured prior"
	meta, ok := wscompact.EncodeCompactionSummaryMeta(prior)
	if !ok {
		t.Fatal("metadata encode failed")
	}
	reader := &carryoverWindow{event: wsaudit.Envelope{Kind: wsaudit.KindCompaction, Out: "<lead-summary>\n### User preferences and style\nlegacy prior\n</lead-summary>", Meta: map[string]any{wsaudit.MetaCompactionSummary: meta}}}
	r := &Runner{opts: Options{AuditWindow: reader, AuditViewer: reader}}
	got := r.loadPriorCompactionSummary(context.Background(), "sess")
	if !reflect.DeepEqual(got, prior) || reader.latest != 1 || reader.views != 0 {
		t.Fatal(got, reader)
	}
	reader.event.Meta = nil
	if got := r.loadPriorCompactionSummary(context.Background(), "sess"); got == nil || got.Prose[0] != "legacy prior" {
		t.Fatal(got)
	}
}

func TestCompactionAuditWindowDisabledIsTypedUnavailable(t *testing.T) {
	t.Parallel()
	for _, r := range []*Runner{nil, {}} {
		w, err := r.auditWindow().CurrentWindow(context.Background(), "sess", wsauditstore.WindowReadLimits{MaxRecords: 1})
		if w.Available || !errors.Is(err, ErrAuditUnavailable) {
			t.Fatal(w, err)
		}
		_, ok, err := r.auditWindow().LatestCompaction(context.Background(), "sess")
		if ok || !errors.Is(err, ErrAuditUnavailable) {
			t.Fatal(ok, err)
		}
		if got := r.loadPriorCompactionSummary(context.Background(), "sess"); got != nil {
			t.Fatal(got)
		}
	}
}
