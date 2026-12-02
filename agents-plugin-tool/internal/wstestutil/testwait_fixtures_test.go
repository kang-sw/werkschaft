package wstestutil

import (
	"fmt"
	"go/build/constraint"
	"strings"
	"testing"
)

func testwaitFixture(body string) string { return "package sample\nimport tm \"time\"\n" + body }

func TestTestwaitConstantAndImportFixtures(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"alias sleep", `func TestX(){ tm.Sleep(2*tm.Second) }`, "violation"},
		{"short after", `func TestX(){ <-tm.After(999*tm.Millisecond) }`, "violation"},
		{"boundary", `func TestX(){ <-tm.After(tm.Second) }`, "long-after"},
		{"long", `func TestX(){ <-tm.After(2*tm.Second) }`, "long-after"},
		{"zero", `func TestX(){ <-tm.After(0) }`, "violation"},
		{"negative", `func TestX(){ <-tm.After(-tm.Second) }`, "violation"},
		{"arithmetic", `const delay = (3*tm.Second)/4; func TestX(){ <-tm.After(delay) }`, "violation"},
		{"integer truncation", `const delay = tm.Second/3*3; func TestX(){ <-tm.After(delay) }`, "violation"},
		{"local", `func TestX(){const delay = tm.Second/2; <-tm.After(delay)}`, "violation"},
		{"nested local", `func TestX(){const a=tm.Second; {const b=a/2; <-tm.After(b)}}`, "violation"},
		{"implicit const", `const(a=tm.Second/2;b); func TestX(){ <-tm.After(b) }`, "violation"},
		{"iota", `const(a=(iota+1)*tm.Second/4;b); func TestX(){ <-tm.After(b) }`, "violation"},
		{"shift", `func TestX(){ const a = tm.Duration(1<<8)*tm.Millisecond; <-tm.After(a) }`, "violation"},
		{"float", `func TestX(){ <-tm.After(.5*tm.Second) }`, "violation"},
		{"parameter", `func wait(delay tm.Duration){ <-tm.After(delay) }`, "unresolved"},
		{"production constant", `func TestX(){ <-tm.After(productionDelay) }`, "unresolved"},
		{"shadowed constant", `const delay=tm.Second/2; func TestX(delay tm.Duration){ <-tm.After(delay) }`, "unresolved"},
		{"invalid arithmetic", `const delay=tm.Second/0; func TestX(){ <-tm.After(delay) }`, "unresolved"},
		{"cyclic", `const a=b; const b=a; func TestX(){ <-tm.After(a) }`, "unresolved"},
		{"shadowed time", `func TestX(tm interface{ Sleep(tm.Duration) }){tm.Sleep(0)}`, "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(testwaitFixture(tc.body))})
			if len(scan.errors) > 0 {
				t.Fatal(scan.errors)
			}
			if tc.want == "none" {
				if len(scan.sites) != 0 {
					t.Fatal(scan.sites)
				}
				return
			}
			if len(scan.sites) != 1 || scan.sites[0].Kind != tc.want {
				t.Fatalf("sites=%+v want %s", scan.sites, tc.want)
			}
		})
	}
	for _, source := range []string{
		"package sample\nimport \"time\"\nfunc TestX(){time.Sleep(0)}",
		"//go:build windows && heavy\n\npackage sample\nimport \"time\"\nfunc TestX(){time.Sleep(0)}",
	} {
		scan := scanTestwaitSources(map[string][]byte{"sample_windows_test.go": []byte(source)})
		if len(scan.sites) != 1 || scan.sites[0].Kind != "violation" {
			t.Fatalf("host/tag filtering concealed site: %+v", scan)
		}
	}
	for _, tags := range []string{"", "//go:build timing\n\n"} {
		scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(tags + "package sample\nimport . \"time\"\nfunc TestX(){Sleep(0)}")})
		if len(scan.errors) != 1 || !strings.Contains(scan.errors[0], "dot import") {
			t.Fatalf("dot import: %+v", scan)
		}
	}
}

func TestTestwaitCrossFileAndPlatformConstants(t *testing.T) {
	for _, tc := range []struct{ name, second, want string }{
		{"shared", "", "violation"},
		{"same value", "const delay=500_000_000", "violation"},
		{"conflicting platform", "const delay=2*tm.Second", "unresolved"},
		{"unknown platform", "const delay=productionDelay", "unresolved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sources := map[string][]byte{
				"sample_windows_test.go": []byte(testwaitFixture("const delay=tm.Second/2")),
				"sample_test.go":         []byte(testwaitFixture("func TestX(){ <-tm.After(delay) }")),
			}
			if tc.second != "" {
				sources["sample_linux_test.go"] = []byte(testwaitFixture(tc.second))
			}
			scan := scanTestwaitSources(sources)
			if len(scan.errors) > 0 || len(scan.sites) != 1 || scan.sites[0].Kind != tc.want {
				t.Fatalf("scan=%+v", scan)
			}
		})
	}
	scan := scanTestwaitSources(map[string][]byte{
		"sample_test.go": []byte(testwaitFixture("const delay=tm.Second/2")),
		"other_test.go":  []byte("package sample_test\nimport \"time\"\nfunc TestX(){ <-time.After(delay) }"),
	})
	if len(scan.sites) != 1 || scan.sites[0].Kind != "unresolved" {
		t.Fatalf("external test package leaked constants: %+v", scan)
	}
}

func TestTestwaitTimingBuildImplication(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want bool
	}{
		{"timing", true}, {"heavy && timing", true}, {"windows && (heavy || long) && timing", true},
		{"timing || (timing && heavy)", true}, {"!(!timing)", true},
		{"heavy || timing", false}, {"!timing", false}, {"!heavy || timing", false},
		{"windows && heavy", false}, {"(timing && windows) || linux", false},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			expr, err := constraint.Parse("//go:build " + tc.expr)
			if err != nil {
				t.Fatal(err)
			}
			if got := requiresTiming(expr); got != tc.want {
				t.Fatalf("got %v", got)
			}
			scan := scanTestwaitSources(map[string][]byte{"sample_timing_test.go": []byte("//go:build " + tc.expr + "\n\n" + testwaitFixture("func TestX(){tm.Sleep(0)}"))})
			want := "violation"
			if tc.want {
				want = "timing"
			}
			if len(scan.sites) != 1 || scan.sites[0].Kind != want {
				t.Fatalf("scan=%+v", scan)
			}
		})
	}
	// A timing-looking filename alone has no exemption.
	scan := scanTestwaitSources(map[string][]byte{"sample_timing_test.go": []byte(testwaitFixture("func TestX(){tm.Sleep(0)}"))})
	if scan.sites[0].Kind != "violation" {
		t.Fatal(scan)
	}
	for _, tc := range []struct{ tags, want string }{
		{"// +build timing\n\n", "timing"},
		{"// +build heavy\n// +build timing\n\n", "timing"},
		{"// +build heavy timing\n\n", "violation"},
	} {
		scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(tc.tags + testwaitFixture("func TestX(){tm.Sleep(0)}"))})
		if len(scan.sites) != 1 || scan.sites[0].Kind != tc.want {
			t.Fatalf("legacy build expression: %+v", scan)
		}
	}
}

func TestTestwaitMarkersExemptExactlyOneAdjacentCall(t *testing.T) {
	for _, tc := range []struct {
		name, body                  string
		allowed, violations, errors int
	}{
		{"same line", "func TestX(){tm.Sleep(0) // testwait:allow child stays blocked until cancelled\n}", 1, 0, 0},
		{"preceding", "func TestX(){\n// testwait:allow child stays blocked until cancelled\ntm.Sleep(0)\n}", 1, 0, 0},
		{"one only", "func TestX(){\n// testwait:allow one fixture delay\ntm.Sleep(0);tm.Sleep(0)\n}", 1, 1, 0},
		{"empty", "func TestX(){\n// testwait:allow\ntm.Sleep(0)\n}", 0, 1, 1},
		{"blank gap", "func TestX(){\n// testwait:allow disconnected\n\ntm.Sleep(0)\n}", 0, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(testwaitFixture(tc.body))})
			allowed, violations := 0, 0
			for _, site := range scan.sites {
				if site.Kind == "allowed" {
					allowed++
				}
				if site.Kind == "violation" {
					violations++
				}
			}
			if allowed != tc.allowed || violations != tc.violations || len(scan.errors) != tc.errors {
				t.Fatalf("scan=%+v", scan)
			}
		})
	}
}

func TestTestwaitRatchetFixtures(t *testing.T) {
	input := testwaitFixture("func TestX(){tm.Sleep(0); tm.Sleep(0)}")
	scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(input)})
	var baseline []testwaitLegacy
	for _, site := range scan.sites {
		line := fmt.Sprintf("%s\tB\tPhase 2\tcompletion synchronization\n", site.key())
		entries, err := readTestwaitBaseline(line)
		if err != nil {
			t.Fatal(err)
		}
		baseline = append(baseline, entries...)
	}
	if len(scan.sites) != 2 || scan.sites[1].Index != 2 {
		t.Fatal(scan)
	}
	if errors := checkTestwaitRatchet(scan, baseline); len(errors) != 0 {
		t.Fatal(errors)
	}
	if errors := checkTestwaitRatchet(scan, baseline[:1]); len(errors) != 1 || !strings.Contains(errors[0], "#2") {
		t.Fatalf("new duplicate not caught: %v", errors)
	}
	if errors := checkTestwaitRatchet(scan, append(baseline, baseline[0])); len(errors) != 1 || !strings.Contains(errors[0], "duplicate legacy") {
		t.Fatal(errors)
	}
	if errors := checkTestwaitRatchet(testwaitScan{}, baseline); len(errors) != 2 {
		t.Fatalf("stale exceptions accepted: %v", errors)
	}
	// Same-line insertion is caught without line-number keys or count budgets.
	inserted := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(strings.Replace(input, "tm.Sleep(0);", "tm.Sleep(1);tm.Sleep(0);", 1))})
	if errors := checkTestwaitRatchet(inserted, baseline); len(errors) != 1 || !strings.Contains(errors[0], "sample_test.go:3: TestX: tm.Sleep(1)") {
		t.Fatal(errors)
	}
	for _, bad := range []string{
		"sample_test.go\tTestX\ttm.Sleep(0)\t0\tB\tPhase 2\treason\n",
		"*_test.go\tTestX\ttm.Sleep(0)\t1\tB\tPhase 2\treason\n",
		"sample_test.go\tTestX\ttm.Sleep(0)\t1\tB\tPhase 2\t\n",
	} {
		if _, err := readTestwaitBaseline(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	// Importable helper implementation is outside the _test.go scan and never
	// needs an unused baseline entry. Its isolation is separately AST-enforced.
	for _, entry := range baseline {
		if !strings.HasSuffix(entry.site.Path, "_test.go") {
			t.Fatal(entry)
		}
	}
}

func TestTestwaitRepeatedInitAndModuleScanContract(t *testing.T) {
	scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(testwaitFixture("func init(){tm.Sleep(0)};func init(){tm.Sleep(0)}"))})
	if len(scan.sites) != 2 || scan.sites[0].Index != 1 || scan.sites[1].Index != 2 {
		t.Fatalf("init occurrences: %+v", scan)
	}
	first, err := moduleTestwaitScan()
	if err != nil {
		t.Fatal(err)
	}
	second, err := moduleTestwaitScan()
	if err != nil {
		t.Fatal(err)
	}
	if first.files == 0 || len(first.sites) == 0 || &first.sites[0] != &second.sites[0] {
		t.Fatal("module sources were not cached once per test process")
	}
	for _, site := range first.sites {
		if !strings.HasSuffix(site.Path, "_test.go") {
			t.Fatalf("non-test support source needs no exception: %+v", site)
		}
	}
}
