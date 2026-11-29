package wsdashboard

import (
	"encoding/json"
	"strings"
	"testing"
)

// The optional title and subtitle on action=start ride the status, the SSE
// state push, and late-tab replay; both are sanitized and bounded, and callers
// that pass neither get the exact wire shape they always had.
func TestGuideMonitorTitleSubtitleStatusAndPush(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	h := newGuideHarness(t, d)
	tab := d.daemonBridge.newStream("tab-1", true, true)
	tab.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-1","visible":true,"focused":true,"active_route":"/s/a"}`)

	st := mustStart(t, h, "owner1", DaemonMonitorRequest{Title: "  Settings tour ", Subtitle: "Let's\u0007 look around\n"})
	if st.Title != "Settings tour" || st.Subtitle != "Let's look around" {
		t.Fatalf("status title/subtitle = %q / %q", st.Title, st.Subtitle)
	}
	pushes := drainPush(tab, DaemonGuideMonitorEvent)
	if len(pushes) != 1 {
		t.Fatalf("start push = %v", pushes)
	}
	var state struct {
		Active   bool `json:"active"`
		Monitors []struct {
			MonitorID string `json:"monitor_id"`
			Title     string `json:"title"`
			Subtitle  string `json:"subtitle"`
		} `json:"monitors"`
	}
	if err := json.Unmarshal([]byte(pushes[0]), &state); err != nil {
		t.Fatal(err)
	}
	if !state.Active || len(state.Monitors) != 1 || state.Monitors[0].MonitorID != st.MonitorID ||
		state.Monitors[0].Title != "Settings tour" || state.Monitors[0].Subtitle != "Let's look around" {
		t.Fatalf("pushed state = %s", pushes[0])
	}

	// A tab that registers later gets the same title in its replay.
	late := d.daemonBridge.newStream("tab-2", true, true)
	if got := drainPush(late, DaemonGuideMonitorEvent); len(got) != 1 || !strings.Contains(got[0], `"title":"Settings tour"`) {
		t.Fatalf("late replay = %v", got)
	}
	// status reports them too.
	if cur, err := h.reg.handle(DaemonMonitorRequest{Owner: "owner1", Action: "status"}); err != nil || cur.Title != "Settings tour" {
		t.Fatalf("status = %+v, %v", cur, err)
	}
}

func TestGuideMonitorTitleSubtitleAreBounded(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	h := newGuideHarness(t, d)
	// Runes, not bytes: multibyte text is cut on a rune boundary.
	st := mustStart(t, h, "owner1", DaemonMonitorRequest{
		Title:    strings.Repeat("가", guideTitleMaxRunes+40),
		Subtitle: strings.Repeat("나", guideSubtitleMaxRunes+40),
	})
	if n := len([]rune(st.Title)); n != guideTitleMaxRunes {
		t.Fatalf("title runes = %d, want %d", n, guideTitleMaxRunes)
	}
	if n := len([]rune(st.Subtitle)); n != guideSubtitleMaxRunes {
		t.Fatalf("subtitle runes = %d, want %d", n, guideSubtitleMaxRunes)
	}
	if guideTitleMaxRunes != 120 || guideSubtitleMaxRunes != 200 {
		t.Fatalf("limits changed: %d / %d", guideTitleMaxRunes, guideSubtitleMaxRunes)
	}
	if got := sanitizeGuideText("a\u0000b\u0007c", 10); got != "abc" {
		t.Fatalf("control characters survived: %q", got)
	}
	if got := sanitizeGuideText("   ", 10); got != "" {
		t.Fatalf("blank text = %q", got)
	}
	if got := sanitizeGuideText("  hello world  ", 5); got != "hello" {
		t.Fatalf("trimmed cut = %q", got)
	}
}

// Old callers that pass neither field keep the previous wire shape: no title or
// subtitle keys on the status or on the pushed state.
func TestGuideMonitorWithoutTitleKeepsLegacyShape(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	h := newGuideHarness(t, d)
	tab := d.daemonBridge.newStream("tab-1", true, true)
	tab.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-1","visible":true,"focused":true,"active_route":"/s/a"}`)
	drainPush(tab, DaemonGuideMonitorEvent)
	st := mustStart(t, h, "owner1", DaemonMonitorRequest{})
	if st.Title != "" || st.Subtitle != "" {
		t.Fatalf("untitled status = %+v", st)
	}
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), `"title"`) || strings.Contains(string(raw), `"subtitle"`) {
		t.Fatalf("untitled status carries title keys: %s", raw)
	}
	pushes := drainPush(tab, DaemonGuideMonitorEvent)
	if len(pushes) != 1 || strings.Contains(pushes[0], `"title"`) || strings.Contains(pushes[0], `"subtitle"`) {
		t.Fatalf("untitled push = %v", pushes)
	}
	// A subtitle without a title is dropped: it never shows alone.
	h3 := newGuideHarness(t, &Daemon{dir: t.TempDir()})
	if orphan := mustStart(t, h3, "owner3", DaemonMonitorRequest{Subtitle: "orphan subtitle"}); orphan.Subtitle != "" || orphan.Title != "" {
		t.Fatalf("orphan subtitle kept: %+v", orphan)
	}
	// A title-only start omits the subtitle key.
	h2 := newGuideHarness(t, &Daemon{dir: t.TempDir()})
	only := mustStart(t, h2, "owner2", DaemonMonitorRequest{Title: "Tour"})
	raw, _ = json.Marshal(only)
	if !strings.Contains(string(raw), `"title":"Tour"`) || strings.Contains(string(raw), `"subtitle"`) {
		t.Fatalf("title-only status = %s", raw)
	}
}
