package wsdashboard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Built inside the actual aabd332e8 archive so both retained-ring operations
// and the degraded renderer come from that version, never a copied model.
const wrefOldConversationDriver = `package main
import (
 "encoding/json"
 "fmt"
 "os"
 "github.com/kang-sw/devenv/internal/wslive"
 "github.com/kang-sw/devenv/internal/wswhiteboard"
)
func main(){if err:=run();err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}}
func run()error{
 if len(os.Args)>2{
  if err:=wslive.AppendRing(os.Args[1],[]wslive.RingEntry{{Kind:wslive.RingReply,Text:os.Args[2]}});err!=nil{return err}
 }
 page,err:=wslive.ReadRingPage(os.Args[1],"",100);if err!=nil{return err}
 var rendered string
 for _,record:=range page.Records{rendered+=string(wswhiteboard.RenderText(record.Text,wswhiteboard.TextTargets{HTML:true}))}
 return json.NewEncoder(os.Stdout).Encode(struct{Page wslive.RingPage;HTML string}{page,rendered})
}`

func TestWrefConversationHistoricalCompatibility(t *testing.T) {
	source := os.Getenv("WS_WREF_COMPAT_SOURCE")
	if source == "" {
		t.Skip("set WS_WREF_COMPAT_SOURCE to actual aabd332e8 archive")
	}
	if testing.Short() {
		t.Skip("historical binary build and subprocess fixture")
	}
	driver, err := os.MkdirTemp(filepath.Join(source, "agents-plugin-tool", "internal", "wsdashboard"), "wref-compat-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(driver) })
	if err := os.WriteFile(filepath.Join(driver, "main.go"), []byte(wrefOldConversationDriver), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "old-conversation")
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Dir = driver
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("old build: %v\n%s", err, out)
	}
	type response struct {
		Page wslive.RingPage
		HTML string
	}
	old := func(dir string, appendSource ...string) response {
		t.Helper()
		out, err := exec.Command(binary, append([]string{dir}, appendSource...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("old run: %v\n%s", err, out)
		}
		var r response
		if err := json.Unmarshal(out, &r); err != nil {
			t.Fatalf("old decode: %v\n%s", err, out)
		}
		return r
	}
	const raw = dashboardWrefs + ` <ws:wref p="2">custom 한글 &amp; label</ws:wref> {{42}} {{p2}}`
	exact := func(page wslive.RingPage) {
		t.Helper()
		n := 0
		for _, r := range page.Records {
			if r.Kind == wslive.RingReply && r.Text == raw {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("exact retained lead reply count=%d: %+v", n, page)
		}
	}
	for _, origin := range []string{"old", "new"} {
		t.Run(origin+"-write", func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "ring")
			if origin == "old" {
				exact(old(dir, raw).Page)
			} else if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingReply, Text: raw}}); err != nil {
				t.Fatal(err)
			}
			first := old(dir)
			exact(first.Page)
			if strings.Contains(first.HTML, `class="wbref"`) {
				t.Fatal("old renderer unexpectedly understands new refs")
			}
			exact(old(dir, "unrelated retained append").Page)
			page, err := wslive.ReadRingPage(dir, "", 100)
			if err != nil {
				t.Fatal(err)
			}
			exact(page)
			for _, r := range page.Records {
				if r.Text == raw {
					render := replyMarkdown("", "compat", wswhiteboard.NewReferenceLookup(dashboardWrefState()))
					out := string(render.finished(r.Text, "", "", ""))
					checkDashboardWrefs(t, out)
					if !strings.Contains(out, "{{42}} {{p2}}") || !strings.Contains(out, "custom 한글 &amp; label") {
						t.Fatal(out)
					}
				}
			}
			t.Logf("aabd332e8 %s write -> actual old ReadRingPage/RenderText -> old AppendRing unrelated -> new ReadRingPage/render: exact lead reply source retained, all four chips restored, braces literal", origin)
		})
	}
}
