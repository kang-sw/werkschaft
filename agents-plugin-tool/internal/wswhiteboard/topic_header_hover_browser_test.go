//go:build browser

package wswhiteboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTopicHeaderHoverBrowser(t *testing.T) {
	wstestutil.RequirePlaywright(t)
	st := &State{}
	mustApply(t, st, topicXML("hover", "body"))
	mustApply(t, st, topicXML("active", "body"))
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	out := render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "hover", RubberStamps: []string{"active"}}))
	fixture := filepath.Join(t.TempDir(), "header.html")
	if err := os.WriteFile(fixture, []byte("<style>"+string(assets.CSS)+"</style>"+string(assets.Sprite)+out), 0600); err != nil {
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

func TestStandaloneTopicFoldBrowser(t *testing.T) {
	wstestutil.RequirePlaywright(t)
	st := &State{}
	mustApply(t, st, `<wb:topic name="plain"><wb:log>Plain body</wb:log></wb:topic>`)
	mustApply(t, st, `<wb:topic name="badge"><wb:log>Badge body</wb:log><wb:state value="waiting"/></wb:topic>`)
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "standalone-fold"})
	page := "<!DOCTYPE html><html><head><style>" + string(assets.CSS) + "</style></head><body>" + string(assets.Sprite) + render(t, view) + "<script>" + string(wsi18n.Script("en")) + "</script><script>" + string(assets.AnswersScript) + "</script><script>(function(){" + string(assets.FormScript) + "})();</script></body></html>"
	file := filepath.Join(t.TempDir(), "standalone.html")
	if err := os.WriteFile(file, []byte(page), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/topic-standalone-fold.cjs", file).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}
