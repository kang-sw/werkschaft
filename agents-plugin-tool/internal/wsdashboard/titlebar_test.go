package wsdashboard

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestDesktopTitlebarUpdates(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	out, err := exec.Command(node, "testdata/titlebar.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("titlebar updates: %v: %s", err, out)
	}
}

func TestDesktopTitlebarFallbackTemplates(t *testing.T) {
	for _, name := range []string{"login-gate", "companion-rig-studio"} {
		raw, err := os.ReadFile("assets/" + name + ".tmpl")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`name="ws-unified-titlebar" content="1"`, `class="desktop-fallback"`, `class="tb-drag"`, `class="tb-caption-inset"`, `id="desktop-menu"`, `aria-label="Home"`, `id="desktop-caps"`, `data-cap="minimize"`, `data-cap="toggle-maximize"`, `data-cap="close"`} {
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s missing %s", name, want)
			}
		}
	}
}

// Native drag masks use geometry and DOM order, independently of stacking.
// Central ownership and empty leaves prevent a client control from silently
// becoming part of a native drag region when another asset adds a rule.
func TestDesktopTitlebarArchitecture(t *testing.T) {
	const owner = "dashboard-titlebar.css"
	const insetOwner = "dashboard-desktop-caps.js"
	writer := regexp.MustCompile(`setProperty\s*\(\s*["']--desktop-caption-inset["']`)
	writes, regions := 0, 0
	leafCounts := map[string]int{}
	err := filepath.WalkDir("assets", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(raw)
		lower := strings.ToLower(text)
		for _, forbidden := range []string{"no-drag", "desktop-drag-strip"} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("%s contains retired %q architecture", path, forbidden)
			}
		}
		if strings.Contains(lower, "app-region") {
			regions++
			if filepath.Base(path) != owner {
				t.Errorf("%s declares app-region outside %s", path, owner)
			}
		}
		count := len(writer.FindAllStringIndex(text, -1))
		writes += count
		if count > 0 && filepath.Base(path) != insetOwner {
			t.Errorf("%s writes caption inset outside %s", path, insetOwner)
		}
		if filepath.Ext(path) != ".tmpl" {
			return nil
		}
		doc, err := html.Parse(strings.NewReader(text))
		if err != nil {
			return err
		}
		var visit func(*html.Node)
		visit = func(n *html.Node) {
			if n.Type == html.ElementNode {
				for _, attr := range n.Attr {
					if attr.Key != "class" {
						continue
					}
					for _, class := range strings.Fields(attr.Val) {
						if class != "tb-drag" {
							continue
						}
						leafCounts[filepath.Base(path)]++
						// Even text/comment children would make the filler a
						// content container rather than an empty drag leaf.
						if n.FirstChild != nil {
							t.Errorf("%s: .tb-drag must be an empty leaf", path)
						}
					}
				}
			}
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				visit(child)
			}
		}
		visit(doc)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if regions != 1 {
		t.Errorf("app-region asset owners = %d, want exactly one", regions)
	}
	if writes != 1 {
		t.Errorf("caption inset writers = %d, want one shared writer", writes)
	}
	for name, want := range map[string]int{"dashboard.tmpl": 2, "login-gate.tmpl": 1, "companion-rig-studio.tmpl": 1} {
		if got := leafCounts[name]; got != want {
			t.Errorf("%s .tb-drag leaves = %d, want %d", name, got, want)
		}
	}
	for _, name := range []string{"dashboard-shell-host.js", "dashboard-shell-bridge.js", "login-gate.js", "dashboard-companion-rig-studio.js"} {
		raw, err := os.ReadFile("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "WsDesktopTitlebarInset.set(") {
			t.Errorf("%s must delegate to the shared caption inset writer", name)
		}
	}
}

// Local startup/error pages load desktop/ui directly, without dashboard
// assets. They retain one stylesheet and one inset writer for that package;
// this separate owner is intentional, rather than a third dashboard writer.
func TestDesktopLocalTitlebarArchitecture(t *testing.T) {
	writer := regexp.MustCompile(`setProperty\s*\(\s*["']--desktop-caption-inset["']`)
	regions, writes := 0, 0
	err := filepath.WalkDir("../../desktop/ui", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(raw)
		for _, forbidden := range []string{"no-drag", "desktop-drag-strip"} {
			if strings.Contains(strings.ToLower(text), forbidden) {
				t.Errorf("%s contains retired %q architecture", path, forbidden)
			}
		}
		// Exclude comments when auditing the local package, whose strip
		// controller explains the native property in a source comment.
		code := regexp.MustCompile(`(?s)/\*.*?\*/|(?m)//[^\n]*`).ReplaceAllString(text, "")
		if strings.Contains(strings.ToLower(code), "app-region") {
			regions++
			if filepath.Base(path) != "titlebar.css" {
				t.Errorf("%s declares native regions outside desktop/ui/titlebar.css", path)
			}
		}
		count := len(writer.FindAllStringIndex(code, -1))
		writes += count
		if count > 0 && filepath.Base(path) != "titlebar.js" {
			t.Errorf("%s writes inset outside desktop/ui/titlebar.js", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if regions != 1 || writes != 1 {
		t.Errorf("local desktop ownership: region assets=%d, inset writers=%d; want one each", regions, writes)
	}
}
