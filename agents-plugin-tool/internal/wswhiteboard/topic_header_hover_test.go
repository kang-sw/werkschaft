package wswhiteboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTopicHeaderActions(t *testing.T) {
	st := &State{}
	mustApply(t, st, topicXML("hover", "body"))
	out := render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "hover"}))
	wantAll(t, out, "wb-tbar-actions", "wb-tbar-toggle", "Topic actions")
	if strings.Index(out, "wb-tbar-actions") > strings.Index(out, "btn mini wb-topic-audit") {
		t.Fatal("audit outside action wrapper")
	}
}

func TestTopicHeaderHoverBrowser(t *testing.T) {
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE")
	}
	st := &State{}
	mustApply(t, st, topicXML("hover", "body"))
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	out := render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "hover"}))
	fixture := filepath.Join(t.TempDir(), "header.html")
	if err := os.WriteFile(fixture, []byte("<style>"+string(assets.CSS)+"</style>"+out), 0600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "close.js")
	closeJS, err := embeddedAsset("topic-close.js")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, closeJS, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/topic-header-hover.cjs", fixture, script)
	output, err := cmd.CombinedOutput()
	t.Logf("%s", output)
	if err != nil {
		t.Fatal(err)
	}
}
