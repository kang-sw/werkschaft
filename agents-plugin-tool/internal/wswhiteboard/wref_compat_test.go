package wswhiteboard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// Run only against a git archive of aabd332e8. The driver intentionally uses
// that archive's parser, SQLite store, loader and renderer, not a copied model.
const wrefHistoricalDriver = `package main
import (
 "encoding/json"
 "fmt"
 "os"
 "time"
 "github.com/kang-sw/devenv/internal/wswhiteboard"
)
func main() { if err:=run();err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)} }
func run() error {
 var initial *wswhiteboard.State
 if len(os.Args)>2 { initial=&wswhiteboard.State{} }
 board,err:=wswhiteboard.OpenBoardDB(os.Args[1],initial,wswhiteboard.BoardDBOptions{})
 if err!=nil{return err}
 defer board.Close()
 if len(os.Args)>2 {
  if err:=board.Update(func(s *wswhiteboard.State) error {
   _,problems:=wswhiteboard.Apply(s,os.Args[2],wswhiteboard.Env{Now:time.Date(2026,12,1,1,0,0,0,time.UTC)})
   if len(problems)>0{return fmt.Errorf("apply: %v",problems)}
   return nil
  });err!=nil{return err}
 }
 state:=board.State()
 regions,err:=wswhiteboard.RenderRegions(wswhiteboard.BuildView(state,wswhiteboard.ViewInput{ReplyID:"compat",Layout:wswhiteboard.LayoutFull}))
 if err!=nil{return err}
 return json.NewEncoder(os.Stdout).Encode(struct{State *wswhiteboard.State; HTML string}{state,string(regions.Board)})
}
`

type historicalBoardResponse struct {
	State *State
	HTML  string
}

func historicalBoard(t *testing.T) func(*testing.T, string, ...string) historicalBoardResponse {
	t.Helper()
	source := os.Getenv("WS_WREF_COMPAT_SOURCE")
	if source == "" {
		t.Skip("set WS_WREF_COMPAT_SOURCE to a git archive of aabd332e8")
	}
	if testing.Short() {
		t.Skip("historical binary build and subprocess fixture")
	}
	driver, err := os.MkdirTemp(filepath.Join(source, "agents-plugin-tool", "internal", "wswhiteboard"), "wref-compat-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(driver) })
	if err := os.WriteFile(filepath.Join(driver, "main.go"), []byte(wrefHistoricalDriver), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "old-wref")
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Dir = driver
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("old build: %v\n%s", err, out)
	}
	old := func(t *testing.T, dir string, command ...string) historicalBoardResponse {
		t.Helper()
		out, err := exec.Command(binary, append([]string{dir}, command...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("old run: %v\n%s", err, out)
		}
		var r historicalBoardResponse
		if err := json.Unmarshal(out, &r); err != nil {
			t.Fatalf("old decode: %v\n%s", err, out)
		}
		return r
	}
	return old
}

func TestWrefHistoricalCompatibility(t *testing.T) {
	old := historicalBoard(t)
	const refs = `<ws:wref q="123"/> <ws:wref p="1">panel 한글</ws:wref> <ws:wref topic="plan"/> <ws:wref e="1"/> {{123}} {{p1}}`
	command := `<wb:topic name="plan"><wb:panel recap="panel">` + refs + `</wb:panel><wb:log>log ` + refs + `</wb:log><wb:add id="123" class="technical"><wb:title>target</wb:title></wb:add><wb:add id="124" class="policy"><wb:title>title ` + refs + `</wb:title><wb:option>option ` + refs + `</wb:option><wb:option>other</wb:option><wb:why>why ` + refs + `</wb:why><wb:recommend>a: rec ` + refs + `</wb:recommend><wb:link>link ` + refs + `</wb:link></wb:add></wb:topic>`
	// Compare only the authored data under test. An unrelated update may append
	// its own topic and system events, but must preserve these source bytes.
	projection := func(s *State) any {
		type content struct {
			Item       Item
			Panel, Log string
		}
		var got content
		for _, item := range s.Items {
			if item.ID == 124 {
				got.Item = item
			}
		}
		for _, topic := range s.Topics {
			if topic.Name == "plan" {
				for _, entry := range topic.Entries {
					if entry.Kind == EntryPanel {
						got.Panel = entry.Text
					}
					if entry.Kind == EntryAgent {
						got.Log = entry.Text
					}
				}
			}
		}
		return got
	}
	checkNew := func(t *testing.T, s *State) {
		t.Helper()
		out := render(t, BuildView(s, ViewInput{ReplyID: "compat", Layout: LayoutFull}))
		wantAll(t, out, `data-wb-nav="item-123"`, `data-wb-nav="p1"`, `data-wb-nav="topic-706c616e"`, `data-wb-nav="e1"`, "{{123}} {{p1}}")
		for _, topic := range s.Topics {
			if topic.Name == "plan" {
				for _, entry := range topic.Entries {
					if entry.Kind == EntryPanel {
						wantAll(t, entry.Text, refs)
						doc := frameDocs(t, out)["entry:"+entry.ID]
						wantAll(t, doc, `data-wb-nav="item-123"`, `data-wb-nav="p1"`, "{{123}} {{p1}}")
					}
				}
			}
		}
	}
	for _, origin := range []string{"old", "new"} {
		t.Run(origin+"-write", func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "board")
			var initial *State
			if origin == "old" {
				initial = old(t, dir, command).State
			} else {
				b := openTestBoardDB(t, dir, &State{}, BoardDBOptions{})
				if err := b.Update(func(s *State) error { mustApply(t, s, command); return nil }); err != nil {
					t.Fatal(err)
				}
				initial = b.State()
				if err := b.Close(); err != nil {
					t.Fatal(err)
				}
			}
			want := projection(initial)
			first := old(t, dir)
			if !reflect.DeepEqual(projection(first.State), want) {
				t.Fatal("old load changed authored source")
			}
			wantNone(t, first.HTML, `class="wbref"`)
			update := old(t, dir, `<wb:topic name="unrelated"><wb:log>unrelated update</wb:log></wb:topic>`)
			if !reflect.DeepEqual(projection(update.State), want) {
				t.Fatal("old unrelated write lost source")
			}
			b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
			reopened := b.State()
			if !reflect.DeepEqual(projection(reopened), want) {
				t.Fatal("new reopen changed source")
			}
			checkNew(t, reopened)
			t.Logf("aabd332e8 %s parse/store/load/render -> old unrelated write -> new reopen: item JSON, log, separate panel body and brace text preserved; chips restored", origin)
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
