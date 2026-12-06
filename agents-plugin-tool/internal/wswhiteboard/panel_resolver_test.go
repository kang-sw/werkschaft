package wswhiteboard

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPanelResolverReservationCoversBundleAndFailures(t *testing.T) {
	for _, kind := range []string{"bundle", "dotfile", "oversize", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			dir := writeMockupFixture(t, root, "mockup", map[string][]byte{
				"index.html": []byte("<!DOCTYPE html><html><body>snapshot</body></html>"),
				"app.css":    []byte("body{}"),
			})
			switch kind {
			case "dotfile":
				if err := os.WriteFile(filepath.Join(dir, ".secret"), []byte("hidden"), 0600); err != nil {
					t.Fatal(err)
				}
			case "oversize":
				if err := os.WriteFile(filepath.Join(dir, "app.css"), []byte(strings.Repeat("x", int(MockupMaxBundleBytes)+1)), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(filepath.Join(dir, "app.css"), filepath.Join(dir, "escape.css")); err != nil {
					t.Skip(err)
				}
			}
			held, released := false, false
			old := panelSrcBeforeOpen
			panelSrcBeforeOpen = func() {
				if !held {
					t.Error("source opened outside reservation")
				}
			}
			defer func() { panelSrcBeforeOpen = old }()
			env := Env{Now: time.Now(), SourceRoot: t.TempDir(), ResolvePanelSource: func(src string) (string, string, func(), error) {
				held = true
				return root, "mockup/index.html", func() {
					held = false
					released = true
				}, nil
			}}
			st := &State{}
			out, problems := Apply(st, fmt.Sprintf(`<wb:topic name="t"><wb:panel recap="snapshot" src="%s"/></wb:topic>`, filepath.ToSlash(filepath.Join(dir, "index.html"))), env)
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			if !released || held {
				t.Fatal("reservation leaked")
			}
			if kind == "bundle" {
				if len(problems) > 0 || len(out.MockupBundles) != 1 || out.MockupBundles[0].FileCount != 2 {
					t.Fatalf("snapshot: %v %+v", problems, out)
				}
			} else if len(problems) == 0 {
				t.Fatalf("unsafe bundle accepted: %s", kind)
			}
		})
	}
}
