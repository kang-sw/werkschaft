package wsdashboard

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func pageScripts(t *testing.T) (mention, dashboard string) {
	t.Helper()
	m, err := dashboardFS.ReadFile("assets/mention.js")
	if err != nil {
		t.Fatal(err)
	}
	d, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	return string(m), string(d)
}

// TestHeldCommandBubbleHasSteer pins the held command bubble: its typed
// line, the cancel control, and the steer control a held text message has,
// which sends the line as steered text (wsinbox.Steer).
func TestHeldCommandBubbleHasSteer(t *testing.T) {
	f := startPageFixture(t)
	f.withCommands(t, wslive.SlashCommand{Name: "compact", Source: "builtin"})
	text, _ := f.send(t, `{"text":"plain"}`)
	cmd, _ := f.send(t, `{"command":"compact","args":"keep <the> plan"}`)
	code, page := get(t, f.base+"/s/livesession?frame=1")
	if code != http.StatusOK {
		t.Fatalf("GET /s/livesession = %d", code)
	}
	bubble := regexp.MustCompile(`(?s)<div class="msg user held hcmd" data-entry="` + cmd + `"[^>]*>.*?</div></div>`).FindString(page)
	if bubble == "" {
		t.Fatalf("no held command bubble for %s:\n%s", cmd, page)
	}
	contains(t, "held command bubble", bubble, `<code class="cmdtyped">/compact keep &lt;the&gt; plan</code>`, `data-cancel="`+cmd+`"`, `data-steer="`+cmd+`"`)
	if !strings.Contains(page, `data-steer="`+text+`"`) {
		t.Error("the held text message lost its steer control")
	}
}

// TestCommandEntryShowsItsOutput pins the command ring entry: the typed
// line and the output with its whitespace, or the terminal note when the
// command showed no text.
func TestCommandEntryShowsItsOutput(t *testing.T) {
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingCommand, Command: "/context", Text: "  used <40%>\n  free 60%"}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingCommand, Command: "/config"}),
	}
	set, err := renderSessionRegions(historyView(ring, "", PageContent{}, sessionLookup{}), newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	html := string(set[regionEntries].HTML)
	out := regexp.MustCompile(`(?s)<div class="cmdrun" data-entry="` + ring[0].Name + `"[^>]*>.*?</pre></div>`).FindString(html)
	contains(t, "command with output", out, `<code>/context</code>`, `<pre class="cmdout">  used &lt;40%&gt;`+"\n"+`  free 60%</pre>`)
	lacks(t, "command with output", out, "cmdnote")
	none := regexp.MustCompile(`(?s)<div class="cmdrun" data-entry="` + ring[1].Name + `"[^>]*>.*?</div></div>`).FindString(html)
	contains(t, "command with no output", none, `<code>/config</code>`, `<div class="cmdnote">no text output: it opens in the terminal</div>`)
	lacks(t, "command with no output", none, "cmdout")
}

// TestCommandListReachesThePageOnlyWhenListed pins the cmds region: the
// snapshot's commands as data the picker reads (name, description, source,
// and layer when set), and nothing for a snapshot with no list.
func TestCommandListReachesThePageOnlyWhenListed(t *testing.T) {
	now := testNow
	view := func(cmds ...wslive.SlashCommand) string {
		snap := liveSnap(now, wslive.Lead{})
		snap.Commands = cmds
		set, err := renderSessionRegions(buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: snap, Now: now}), nil)
		if err != nil {
			t.Fatal(err)
		}
		r, ok := set[regionCmds]
		if !ok {
			t.Fatal("the live page has no cmds region")
		}
		return string(r.HTML)
	}
	if got := view(); got != "" {
		t.Errorf("a snapshot with no commands rendered %q", got)
	}
	got := view(wslive.SlashCommand{Name: "compact", Description: `Free "context"`, Source: "builtin"}, wslive.SlashCommand{Name: "deploy", Layer: wslive.LayerAgent})
	want := `<i data-name="compact" data-desc="Free &#34;context&#34;" data-src="builtin"></i><i data-name="deploy" data-layer="agent"></i>`
	if got != want {
		t.Errorf("cmds region = %s\nwant %s", got, want)
	}

	f := startPageFixture(t)
	_, page := get(t, f.base+"/s/livesession?frame=1")
	if !strings.Contains(page, `<div id="r-cmds" class="region r-cmds" data-region="cmds"`) || strings.Contains(page, `data-name="compact"`) {
		t.Error("the live page without a command list has data in its cmds region, or no region")
	}
	f.withCommands(t, wslive.SlashCommand{Name: "compact", Source: "builtin"})
	// The page's command picker follows bounded presentation freshness.
	clock := time.Now().Add(fileCacheValidationInterval)
	f.d.snapshots.files.mu.Lock()
	f.d.snapshots.files.now = func() time.Time { return clock }
	f.d.snapshots.files.mu.Unlock()
	_, page = get(t, f.base+"/s/livesession?frame=1")
	if !strings.Contains(page, `<i data-name="compact" data-src="builtin"></i>`) {
		t.Error("the live page does not carry the session's command list")
	}
}

// TestSwapReopensThePickerWhenTheListArrives: a session whose command list
// arrives after the page (a just-created hosted session) opens the picker
// for a / already waiting in the box, with no reload and no further key.
func TestSwapReopensThePickerWhenTheListArrives(t *testing.T) {
	_, dash := pageScripts(t)
	if !strings.Contains(dash, `if (name === "cmds" && slash) slash.sync();`) {
		t.Error("swap does not hand a new command list to the slash picker")
	}
}
