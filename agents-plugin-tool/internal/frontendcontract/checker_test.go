package frontendcontract_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	fc "github.com/kang-sw/devenv/internal/frontendcontract"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func root(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if ok && filepath.IsAbs(file) {
		return filepath.Clean(filepath.Join(filepath.Dir(file), "../.."))
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("module root not found")
		}
		dir = parent
	}
}
func TestFrontendSourceContract(t *testing.T) {
	start := time.Now()
	r := root(t)
	var units []fc.Unit
	db, err := wsdashboard.ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	wb, err := wswhiteboard.ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	for _, bundles := range []map[string][]wsdashboard.ScriptPart{db} {
		for name, parts := range bundles {
			u := fc.Unit{Name: "dashboard/" + name}
			for _, p := range parts {
				u.Parts = append(u.Parts, fc.Part{File: p.File, Body: p.Body})
			}
			units = append(units, u)
		}
	}
	for name, parts := range wb {
		u := fc.Unit{Name: "whiteboard/" + name}
		for _, p := range parts {
			u.Parts = append(u.Parts, fc.Part{File: p.File, Body: p.Body})
		}
		units = append(units, u)
	}
	all, files, err := fc.Sources(r, units)
	if err != nil {
		t.Fatal(err)
	}
	parseStart := time.Now()
	parsed, parseErrors := fc.ParseAll(all)
	for _, err := range parseErrors {
		t.Error(err)
	}
	parseElapsed := time.Since(parseStart)
	analysisStart := time.Now()
	violations := fc.AnalyzeAll(parsed)
	t.Logf("parse %s; analyze %s", parseElapsed, time.Since(analysisStart))
	data, err := os.Open(filepath.Join(r, "internal/frontendcontract/testdata/allowlist.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	allowances, err := fc.ReadAllowlist(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range fc.Validate(violations, allowances, fc.DebtCeiling) {
		t.Error(failure)
	}
	t.Logf("parsed %d authored files in %d bundles / %d total units; %d violation sites; %d allowances; scan %s", files, len(units), len(all), len(violations), len(allowances), time.Since(start))
}
func TestFrontendSourceContractFixtures(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(root(t), "internal/frontendcontract/testdata/fixtures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Name, File, Source, Rule string
		Parts                    []string
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			if f.File == "" {
				f.File = "fixture.js"
			}
			u := fc.Unit{Name: f.Name, Parts: []fc.Part{{File: f.File, Body: f.Source}}}
			for _, part := range f.Parts {
				u.Parts = append(u.Parts, fc.Part{File: "sibling.js", Body: part})
			}
			p, err := fc.Parse(u)
			if err != nil {
				t.Fatal(err)
			}
			vs := fc.Analyze(p)
			if f.Rule == "" {
				if len(vs) > 0 {
					t.Fatalf("wanted no violations: %v", vs)
				}
				return
			}
			for _, v := range vs {
				if v.Rule == f.Rule {
					return
				}
			}
			t.Fatalf("missing %s; got %v", f.Rule, vs)
		})
	}
}
func TestFrontendSourceContractAllowlist(t *testing.T) {
	valid := "raf\tx.js\tf\tdebt\tlegacy loop\tmigrate loop\n"
	cases := map[string]string{
		"duplicate":      valid + valid,
		"wildcard":       strings.Replace(valid, "\tf\t", "\t*\t", 1),
		"missing-reason": strings.Replace(valid, "legacy loop", "", 1),
		"missing-retire": strings.Replace(valid, "migrate loop", "", 1),
		"unknown-rule":   strings.Replace(valid, "raf", "other", 1),
		"unknown-kind":   strings.Replace(valid, "debt", "other", 1),
		"empty-symbol":   strings.Replace(valid, "\tf\t", "\t\t", 1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := fc.ReadAllowlist(strings.NewReader(input)); err == nil {
				t.Fatal("accepted invalid allowlist")
			}
		})
	}
	t.Run("stale", func(t *testing.T) {
		as, err := fc.ReadAllowlist(strings.NewReader(valid))
		if err != nil {
			t.Fatal(err)
		}
		if len(fc.Validate(nil, as, 1)) != 1 {
			t.Fatal("stale entry accepted")
		}
	})
	t.Run("ceiling", func(t *testing.T) {
		as, _ := fc.ReadAllowlist(strings.NewReader(valid))
		v := []fc.Violation{{Rule: "raf", File: "x.js", Symbol: "f"}}
		if len(fc.Validate(v, as, 0)) != 1 {
			t.Fatal("debt ceiling not enforced")
		}
		if len(fc.Validate(v, as, 1)) != 0 {
			t.Fatal("exact valid entry rejected")
		}
	})
}
