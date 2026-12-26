//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestCardOpenBrowser opens session cards through the daemon and checks the
// real session page: queued and live opens, reuse, focus and edited previews.
// WS_CARD_OPEN_SHOTS=<abs dir> also writes captures of both cards.
func TestCardOpenBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	wsdevassets.Revert()
	if _, err := generatedAssetFrom(nil, cardOpenModule); err != nil {
		t.Fatalf("build the frontend first: %v", err)
	}
	shots := os.Getenv("WS_CARD_OPEN_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_CARD_OPEN_SHOTS must be an absolute directory outside the repository")
	}

	f := startCardOpenFixture(t)
	var long strings.Builder
	for n := 1; n <= 200; n++ {
		fmt.Fprintf(&long, "line %d of the file\n", n)
	}
	for _, name := range []string{"queued.txt", "sub/live.txt", "edit.txt", "slow.txt", "near.txt", "narrow.txt"} {
		writeFile(t, filepath.Join(f.root, filepath.FromSlash(name)), long.String())
	}
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 4, Board: cardOpenBoard(t)})

	// control stands in for the agent's tool call; ?stream=new reports once per
	// page stream that the daemon serves it, and it alone.
	var served *cardOpenSub
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Has("stream") {
			f.d.cardOpens.mu.Lock()
			defer f.d.cardOpens.mu.Unlock()
			fresh := false
			if s := f.d.cardOpens.sessions["livesession"]; s != nil && len(s.subs) == 1 && s.subs[0] != served {
				served, fresh = s.subs[0], true
			}
			fmt.Fprint(w, fresh)
			return
		}
		line, _ := strconv.Atoi(q.Get("line"))
		res, err := f.d.OpenSessionCard(r.Context(), CardOpenRequest{ReplyID: "livesession",
			Kind: CardOpenKind(q.Get("kind")), Path: q.Get("path"), Line: line, Focus: q.Get("focus") == "true"})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": res.Status, "id": res.RequestID})
	}))
	defer control.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/card-open.browser.cjs", f.base, control.URL, shots)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium card open: %v", err)
	}
	if n := f.queued("livesession"); n != 0 {
		t.Errorf("%d requests still wait", n)
	}
}

// TestCardOpenQuery pins which pages take card opens: a local viewer's outer
// shell loads the handler too, but has no board; a worktree page no session.
func TestCardOpenQuery(t *testing.T) {
	src, _, ok := strings.Cut(mustAsset(t, "dashboard-stream-connect.js"), "  function connect(")
	if !ok {
		t.Fatal("connect not found")
	}
	code, _ := json.Marshal(src)
	runNode(t, "card-open query", "const src = "+string(code)+`;
const query = page => new Function("window", "root", "rid", "cardBoard", "lastBootId", src + "; return cardOpenQuery();")(
  { WsCardOpen: page.handler === false ? undefined : {} }, { getAttribute: () => "a&1" }, page.rid ?? "r1", page.board === false ? null : {}, page.boot ?? "");
for (const [name, page, want] of [
  ["session", {}, "&cardopen=a%261"],
  ["known boot", { boot: "b&1" }, "&cardopen=a%261&cardboot=b%261"],
  ["shell", { board: false }, ""],
  ["worktree", { rid: "" }, ""],
  ["no handler", { handler: false }, ""],
]) {
  const got = query(page);
  if (got !== want) console.log(name + ": " + JSON.stringify(got));
}`)
}

// cardOpenBoard is tall enough to scroll at every width the test uses.
func cardOpenBoard(t *testing.T) wswhiteboard.Regions {
	t.Helper()
	state := &wswhiteboard.State{Seq: 1}
	for n := 1; n <= 4; n++ {
		body := strings.Repeat("<p>A paragraph that gives the topic some height.</p>", 30)
		state.Topics = append(state.Topics, wswhiteboard.TopicDoc{Name: fmt.Sprintf("Topic%d", n), Body: body, Changed: 1})
	}
	regions, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
	if err != nil {
		t.Fatal(err)
	}
	return regions
}
