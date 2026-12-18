package wsdashboard

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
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

func TestDefaultSessionNameSaturationAndBounds(t *testing.T) {
	used := map[string]struct{}{}
	for _, first := range defaultSessionFirstNames {
		for _, last := range defaultSessionLastNames {
			used[labelKey(first+" "+last)] = struct{}{}
		}
	}
	got := generateDefaultSessionName(used)
	if got == "" {
		t.Fatal("saturated default name is empty")
	}
	if _, exists := used[labelKey(got)]; exists {
		t.Fatalf("saturated default collided with active label: %q", got)
	}
	for n := 2; n <= 5; n++ {
		used[labelKey("Ada Ainsworth "+strconv.Itoa(n))] = struct{}{}
	}
	got = generateDefaultSessionName(used)
	if got != "Ada Ainsworth 6" {
		t.Fatalf("saturated suffix = %q, want Ada Ainsworth 6", got)
	}
	long := strings.Repeat("x", maxLabelRunes)
	longUsed := map[string]struct{}{labelKey(long): {}}
	bounded := UniqueSessionLabel(long, longUsed)
	if bounded == long || utf8.RuneCountInString(bounded) > maxLabelRunes || !strings.HasSuffix(bounded, " 2") {
		t.Fatalf("bounded collision = %q (runes=%d)", bounded, utf8.RuneCountInString(bounded))
	}
	if _, exists := longUsed[labelKey(bounded)]; exists {
		t.Fatalf("bounded collision repeated active label: %q", bounded)
	}
	if unique := UniqueSessionLabel("  Keep Me  ", map[string]struct{}{}); unique != "Keep Me" {
		t.Fatalf("unique explicit label = %q, want Keep Me", unique)
	}
}

func newLabelDaemon(t *testing.T, labels map[string]string, ids ...string) *Daemon {
	t.Helper()
	dir := t.TempDir()
	for _, id := range ids {
		if err := os.MkdirAll(SessionDir(dir, id), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return &Daemon{dir: dir, labels: labels}
}

func TestInitializeLeadLabelDedupSelfHistoricalAndConcurrent(t *testing.T) {
	t.Run("explicit collision and case insensitive", func(t *testing.T) {
		d := newLabelDaemon(t, map[string]string{"live": "Alpha"}, "new1", "new2", "new3")
		active := map[string]struct{}{"live": {}}
		got, err := d.InitializeLeadLabel("new1", "alpha", active)
		if err != nil || got != "alpha 2" {
			t.Fatalf("case-insensitive collision = %q err=%v, want alpha 2", got, err)
		}
		active["new1"] = struct{}{}
		got, err = d.InitializeLeadLabel("new2", "Alpha", active)
		if err != nil || got != "Alpha 3" {
			t.Fatalf("second collision = %q err=%v, want Alpha 3", got, err)
		}
		active["new2"] = struct{}{}
		got, err = d.InitializeLeadLabel("new3", "Unique Explicit", active)
		if err != nil || got != "Unique Explicit" {
			t.Fatalf("unique explicit = %q err=%v", got, err)
		}
	})

	t.Run("self excluded", func(t *testing.T) {
		d := newLabelDaemon(t, map[string]string{"self": "Alpha", "other": "Beta"}, "self")
		active := map[string]struct{}{"self": {}, "other": {}}
		got, err := d.InitializeLeadLabel("self", "alpha", active)
		if err != nil || got != "alpha" {
			t.Fatalf("self label = %q err=%v, want alpha", got, err)
		}
	})

	t.Run("historical labels ignored", func(t *testing.T) {
		d := newLabelDaemon(t, map[string]string{"old": "Historical"}, "new")
		got, err := d.InitializeLeadLabel("new", "Historical", map[string]struct{}{"live": {}})
		if err != nil || got != "Historical" {
			t.Fatalf("historical cache label = %q err=%v, want Historical", got, err)
		}
		f := startStoredRailFixture(t)
		if err := f.d.setSessionLabel("livesession", "Indexed Live"); err != nil {
			t.Fatal(err)
		}
		got, err = f.d.InitializeLeadLabel("newlive", "indexed live", map[string]struct{}{})
		if err != nil || got != "indexed live 2" {
			t.Fatalf("live indexed collision = %q err=%v, want indexed live 2", got, err)
		}
		reg := register(t, f.dir, "endedsession", f.project, time.Now())
		reg.EndedAt = stampFor(time.Now())
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
		if err := f.d.setSessionLabel("endedsession", "Ended Historical"); err != nil {
			t.Fatal(err)
		}
		f.d.index.Refresh()
		got, err = f.d.InitializeLeadLabel("newended", "Ended Historical", map[string]struct{}{})
		if err != nil || got != "Ended Historical" {
			t.Fatalf("ended indexed label = %q err=%v, want Ended Historical", got, err)
		}
	})

	t.Run("concurrent reservation", func(t *testing.T) {
		const n = 8
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("conc%d", i)
		}
		d := newLabelDaemon(t, map[string]string{}, ids...)
		active := map[string]struct{}{}
		for _, id := range ids {
			active[id] = struct{}{}
		}
		results, errs := make([]string, n), make([]error, n)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range ids {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				results[i], errs[i] = d.InitializeLeadLabel(ids[i], "Shared", active)
			}(i)
		}
		close(start)
		wg.Wait()
		seen := map[string]string{}
		for i, label := range results {
			if errs[i] != nil || label == "" {
				t.Fatalf("concurrent label %d = %q err=%v", i, label, errs[i])
			}
			key := labelKey(label)
			if prev, ok := seen[key]; ok {
				t.Fatalf("concurrent duplicate labels %q and %q", prev, label)
			}
			seen[key] = label
		}
	})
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
