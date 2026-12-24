package wscompact

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wslive"
)

var flatMediaMarkerRE = regexp.MustCompile(`\[binary/media omitted: ~\d+ bytes\]`)

func flatMediaFixture() (FlattenInput, string, string) {
	raw := mediaPayload(1200)  // >= 1024 B raw base64 run
	small := mediaPayload(225) // 300 B payload: data URL only
	dataURL := "data:image/png;base64," + small
	t0 := fixedFlatTime(1)
	t1 := fixedFlatTime(2)
	args := `{"path":"/tmp/shot.png","image":"` + dataURL + `","keep":"yes"}`
	out := "result prose before " + raw + " after"
	in := FlattenInput{
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "a-user", Seq: 1, At: t0, Kind: wsaudit.KindUser, Out: "look: " + raw + " end"},
			{ID: "a-asst", Seq: 2, At: t0, Kind: wsaudit.KindAssistantText, Out: "saw " + raw + " done"},
			{ID: "a-call", Seq: 3, At: t0, Kind: wsaudit.KindToolCall, Subkind: "Read", CallID: "c1", In: args},
			{ID: "a-res", Seq: 4, At: t1, Kind: wsaudit.KindToolResult, Subkind: "Read", CallID: "c1", Out: out},
			{ID: "a-sys", Seq: 5, At: t1, Kind: wsaudit.KindSystem, Subkind: "synthetic_user", In: "in " + raw, Meta: map[string]any{"note": "m " + raw, "id": "meta-id"}},
		},
		Ring: []wslive.RingRecord{
			{Name: "r-mail.json", At: t0, RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "lead", Title: "hi", Text: "mail " + raw + " x"}},
			{Name: "r-wake.json", At: t0, RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Source: "mailbox", Caption: "woke", Text: "wake " + dataURL + " x"}},
			{Name: "r-cmd.json", At: t1, RingEntry: wslive.RingEntry{Kind: wslive.RingCommand, Command: "/status", Text: "cmd " + raw + " x"}},
			{Name: "r-notice.json", At: t1, RingEntry: wslive.RingEntry{Kind: wslive.RingNotice, Notice: &wslive.Notice{Kind: "info", Text: "note " + raw + " x"}}},
		},
	}
	return in, raw, dataURL
}

func flatMediaTexts(in FlattenInput) map[string]string {
	m := map[string]string{}
	for _, ev := range FlattenSpan(in).Events() {
		m[ev.ID] = ev.Text
	}
	return m
}

func TestFlattenSpanStripMediaStripsBodies(t *testing.T) {
	in, raw, dataURL := flatMediaFixture()
	in.StripMedia = true
	got := flatMediaTexts(in)
	for id, text := range got {
		if !flatMediaMarkerRE.MatchString(text) {
			t.Errorf("%s: no media marker in %q", id, text)
		}
		if strings.Contains(text, raw[:200]) || strings.Contains(text, dataURL[30:230]) {
			t.Errorf("%s: base64 retained", id)
		}
	}
	if len(got) != len(in.Audit)+len(in.Ring) {
		t.Fatalf("events = %d", len(got))
	}
	for _, want := range []struct{ id, sub string }{
		{"a-user", "look: "}, {"a-asst", "saw "}, {"a-res", "result prose before "},
		{"a-call", `{\"path\":\"/tmp/shot.png\"`}, {"a-call", `\"keep\":\"yes\"}`}, {"a-call", `"tool":"Read"`},
		{"a-sys", `"id":"meta-id"`}, {"a-sys", `"subkind":"synthetic_user"`},
		{"r-mail.json", `peer="lead"`}, {"r-wake.json", `caption="woke"`}, {"r-cmd.json", `cmd="/status"`},
		{"r-notice.json", `"kind":"info"`}, {"r-notice.json", "note "},
	} {
		if !strings.Contains(got[want.id], want.sub) {
			t.Errorf("%s missing %q in %q", want.id, want.sub, got[want.id])
		}
	}
	// Tool-result body_bytes keeps the raw byte accounting.
	var res struct {
		BodyBytes int `json:"body_bytes"`
		CallID    string
		ID        string `json:"id"`
		Redacted  bool   `json:"redacted"`
	}
	if err := json.Unmarshal([]byte(got["a-res"]), &res); err != nil {
		t.Fatal(err)
	}
	if want := len("result prose before " + raw + " after"); res.BodyBytes != want || res.ID != "a-res" || res.Redacted {
		t.Fatalf("result = %+v, want body_bytes %d", res, want)
	}
}

func TestFlattenSpanStripMediaOffMatchesRenderAuditText(t *testing.T) {
	in, raw, _ := flatMediaFixture()
	got := flatMediaTexts(in)
	for _, ev := range in.Audit {
		if want := RenderAuditText(ev, nil); got[ev.ID] != want {
			t.Errorf("%s: flatten %q != RenderAuditText %q", ev.ID, got[ev.ID], want)
		}
	}
	for id, text := range got {
		if flatMediaMarkerRE.MatchString(text) {
			t.Errorf("%s: unexpected marker without StripMedia", id)
		}
	}
	if !strings.Contains(got["a-user"], raw) || !strings.Contains(got["r-mail.json"], raw) {
		t.Fatal("base64 not retained without StripMedia")
	}
	// RenderAuditText never strips, even for spans a stripping flatten would.
	if strings.Contains(RenderAuditText(in.Audit[0], nil), "[binary/media omitted") {
		t.Fatal("RenderAuditText stripped media")
	}
}

func TestFlattenSpanStripMediaNestedRingFields(t *testing.T) {
	raw := mediaPayload(1200)
	in := FlattenInput{Ring: []wslive.RingRecord{
		{Name: "r-tools.json", At: fixedFlatTime(1), RingEntry: wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Batches: []wslive.ToolBatch{{CallArgs: []wslive.ToolCallArgs{{ID: "call-1", Name: "Read", ArgsPreview: "p " + raw}}}},
		}}},
		{Name: "r-deny.json", At: fixedFlatTime(2), RingEntry: wslive.RingEntry{Kind: wslive.RingPermissionDenied, PermissionDenial: &wslive.PermissionDenial{
			Tool: "Bash", Message: "msg " + raw, Reason: "why " + raw,
		}}},
	}, StripMedia: true}
	got := flatMediaTexts(in)
	for id, text := range got {
		if !flatMediaMarkerRE.MatchString(text) || strings.Contains(text, raw[:200]) {
			t.Errorf("%s not stripped: %q", id, text)
		}
	}
	for _, sub := range []string{`"id":"call-1"`, `"name":"Read"`} {
		if !strings.Contains(got["r-tools.json"], sub) {
			t.Errorf("tools missing %q in %q", sub, got["r-tools.json"])
		}
	}
	in.StripMedia = false
	for id, text := range flatMediaTexts(in) {
		if !strings.Contains(text, raw[:200]) {
			t.Errorf("%s: base64 not retained without StripMedia", id)
		}
	}
}
