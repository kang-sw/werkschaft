package wsdashboard

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestDefaultSessionNamePool(t *testing.T) {
	seen := map[string]bool{}
	for _, pool := range [][]string{defaultSessionFirstNames, defaultSessionLastNames} {
		if len(pool) != 100 || !slices.IsSorted(pool) {
			t.Fatal("pool must contain 100 sorted entries")
		}
		for _, name := range pool {
			if seen[name] || !regexp.MustCompile(`^[A-Z][a-z]+$`).MatchString(name) {
				t.Fatalf("invalid or repeated name %q", name)
			}
			seen[name] = true
		}
	}
	if !seen["Alex"] || !seen["Burgerman"] {
		t.Fatal("vetted names missing")
	}
}

func TestDefaultSessionNameCollisions(t *testing.T) {
	used := map[string]struct{}{}
	for _, first := range defaultSessionFirstNames {
		for _, last := range defaultSessionLastNames {
			name := first + " " + last
			if name != "Alex Burgerman" {
				used["  "+strings.ToUpper(name)+"  "] = struct{}{}
			}
		}
	}
	if got := generateDefaultSessionName(used); got != "Alex Burgerman" {
		t.Fatal(got)
	}
	used["Alex Burgerman"] = struct{}{}
	if got := generateDefaultSessionName(used); got == "" {
		t.Fatal("saturation must still return a name")
	}
}

func TestDefaultSessionNameDaemonPersistenceAndClear(t *testing.T) {
	f := startStoredRailFixture(t)
	label, err := f.d.InitializeLeadLabel("livesession", "", map[string]struct{}{})
	if err != nil || label == "" {
		t.Fatalf("initialize %q: %v", label, err)
	}
	if got := f.d.sessionLabel("livesession"); got != label {
		t.Fatalf("persisted %q, want %q", got, label)
	}
	f.d.index.Reread("livesession")
	f.waitLabel(t, "livesession", label)
	if code, _ := f.labelPost(t, "livesession", `{"label":"Renamed"}`); code != 200 {
		t.Fatal(code)
	}
	f.waitLabel(t, "livesession", "Renamed")
	if code, _ := f.labelPost(t, "livesession", `{"label":""}`); code != 200 {
		t.Fatal(code)
	}
	f.waitLabel(t, "livesession", "")
}
