package wstestutil

import (
	"embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

//go:embed testdata/testwait-baseline/*.tsv
var testwaitBaselineFS embed.FS

type testwaitLegacy struct {
	site                    testwaitSite
	category, owner, reason string
}

// Migration owners. The first three label pre-261214 rows; the 261214 child
// stems own the rows frozen by the unified wait ratchet per (3959).
var testwaitBaselineOwners = map[string]bool{
	"Phase 2":              true,
	"Phase 3":              true,
	"outside-scope legacy": true,
	"261214-refactor-hot-package-test-wait-migration":      true,
	"261214-refactor-legacy-go-testwait-baseline-burndown": true,
}

func readTestwaitBaseline(data string) ([]testwaitLegacy, error) {
	r := csv.NewReader(strings.NewReader(data))
	r.Comma = '\t'
	r.Comment = '#'
	r.FieldsPerRecord = 7
	// Call keys may contain string literals; fields are never quoted.
	r.LazyQuotes = true
	var entries []testwaitLegacy
	for {
		fields, err := r.Read()
		if err == io.EOF {
			return entries, nil
		}
		if err != nil {
			return nil, err
		}
		index, err := strconv.Atoi(fields[3])
		if err != nil || index < 1 {
			return nil, fmt.Errorf("invalid occurrence index %q", fields[3])
		}
		if fields[0] == "" || filepath.IsAbs(fields[0]) || strings.Contains(fields[0], "*") || !strings.HasSuffix(fields[0], "_test.go") || fields[1] == "" || fields[2] == "" {
			return nil, fmt.Errorf("baseline requires exact module-relative path, function and call: %v", fields[:3])
		}
		if fields[4] != "B" && fields[4] != "C" && fields[4] != "fixture" {
			return nil, fmt.Errorf("invalid category %q", fields[4])
		}
		if !testwaitBaselineOwners[fields[5]] {
			return nil, fmt.Errorf("invalid migration owner %q", fields[5])
		}
		if strings.TrimSpace(fields[6]) == "" {
			return nil, fmt.Errorf("missing baseline rationale")
		}
		entries = append(entries, testwaitLegacy{site: testwaitSite{Path: fields[0], Function: fields[1], Call: fields[2], Index: index}, category: fields[4], owner: fields[5], reason: fields[6]})
	}
}

func checkTestwaitRatchet(scan testwaitScan, baseline []testwaitLegacy) []string {
	errors := append([]string{}, scan.errors...)
	remaining := map[string]testwaitLegacy{}
	for _, entry := range baseline {
		key := entry.site.key()
		if _, exists := remaining[key]; exists {
			errors = append(errors, "duplicate legacy entry: "+key)
		}
		remaining[key] = entry
	}
	for _, site := range scan.sites {
		if site.Kind != "violation" {
			continue
		}
		if _, exists := remaining[site.key()]; exists {
			delete(remaining, site.key())
		} else {
			errors = append(errors, site.diagnostic())
		}
	}
	for key := range remaining {
		errors = append(errors, "unused legacy entry (remove it): "+key)
	}
	sort.Strings(errors)
	return errors
}

func TestTestwaitRatchet(t *testing.T) {
	scan, err := moduleTestwaitScan()
	if err != nil {
		t.Fatal(err)
	}
	var entries []testwaitLegacy
	paths, err := fs.Glob(testwaitBaselineFS, "testdata/testwait-baseline/*.tsv")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		data, err := testwaitBaselineFS.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := readTestwaitBaseline(string(data))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		entries = append(entries, parsed...)
	}
	for _, diagnostic := range checkTestwaitRatchet(scan, entries) {
		t.Error(diagnostic)
	}
	t.Logf("parsed %d test files once; %d exact legacy exceptions", scan.files, len(entries))
}

// Run with -v to review all calls, including unresolved durations. This reports
// migration evidence only; baseline maintenance is a reviewed source change.
func TestTestwaitInventory(t *testing.T) {
	scan, err := moduleTestwaitScan()
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range scan.errors {
		t.Error(err)
	}
	for _, site := range scan.sites {
		data, err := json.Marshal(site)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("testwait-site %s", data)
	}
}
