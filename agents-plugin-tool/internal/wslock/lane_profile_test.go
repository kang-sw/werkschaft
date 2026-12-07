package wslock

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLaneValidation(t *testing.T) {
	for _, tc := range []struct {
		lane, want string
		valid      bool
	}{
		{"", "default", false}, {"default", "default", true}, {"HEAVY", "heavy", true},
		{"a-b_c.d9", "a-b_c.d9", true}, {strings.Repeat("a", 64), strings.Repeat("a", 64), true},
		{strings.Repeat("a", 65), "", false}, {".", "", false}, {"..", "", false},
		{".hidden", "", false}, {"../escape", "", false}, {"a/b", "", false}, {"a\\b", "", false},
		{"a:b", "", false}, {"a b", "", false}, {"a.", "", false}, {"a ", "", false},
		{"Å", "", false}, {"K", "", false}, {"a\n", "", false},
		{"CON", "", false}, {"con.txt", "", false}, {"PrN.log", "", false},
		{"AUX", "", false}, {"nul", "", false}, {"COM1.ext", "", false},
		{"com9", "", false}, {"LPT1", "", false}, {"lpt9.out", "", false},
		{"com0", "com0", true}, {"com10", "com10", true}, {"lpt10", "lpt10", true},
	} {
		t.Run(tc.lane, func(t *testing.T) {
			if got := ValidateLane(tc.lane) == nil; got != tc.valid {
				t.Fatalf("ValidateLane(%q) valid=%v", tc.lane, got)
			}
			normalized, err := NormalizeLane(tc.lane)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("normalized unsafe lane %q", normalized)
				}
				if _, err := LaneDir(t.TempDir(), tc.lane); err == nil {
					t.Fatal("unsafe lane path accepted")
				}
			} else if err != nil || normalized != tc.want {
				t.Fatalf("got %q, %v", normalized, err)
			}
		})
	}
	for _, prefix := range []string{"COM", "LPT"} {
		for digit := '1'; digit <= '9'; digit++ {
			for _, suffix := range []string{"", ".txt"} {
				if ValidateLane(prefix+string(digit)+suffix) == nil {
					t.Fatal("device name accepted", prefix, digit, suffix)
				}
			}
		}
	}
}

func TestLaneDirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	lanes, err := ListLanes(root)
	if err != nil || len(lanes) != 0 {
		t.Fatal(lanes, err)
	}
	for _, name := range []string{"heavy", "light", ".tmp", "con", "bad lane"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "valid-file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	lanes, err = ListLanes(root)
	if err != nil || !reflect.DeepEqual(lanes, []string{"heavy", "light"}) {
		t.Fatal(lanes, err)
	}
	dir, err := LaneDir(root, "HEAVY")
	if err != nil || dir != filepath.Join(root, "heavy") {
		t.Fatal(dir, err)
	}
	dir, err = LaneDir(root, "")
	if err != nil || dir != filepath.Join(root, "default") {
		t.Fatal(dir, err)
	}
}

func TestProfileWaveOne(t *testing.T) {
	for _, tc := range []struct {
		name, data                  string
		loadNotice, effectiveNotice bool
	}{
		{"absent", "", false, false},
		{"exclusive", `{"lanes":{"HEAVY":{"max_concurrent":1}}}`, false, false},
		{"concurrent", `{"lanes":{"heavy":{"max_concurrent":2}}}`, false, true},
		{"cores", `{"lanes":{"heavy":{"max_concurrent":1,"max_cores":4}}}`, false, true},
		{"unknown", `{"future":true,"lanes":{"heavy":{"max_concurrent":1,"future":{"x":42},"priority":"low"}}}`, false, false},
		{"malformed", `{"lanes":`, true, false},
		{"wrong-shape", `{"lanes":{"heavy":{"max_concurrent":"two"}}}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "profile.json")
			if tc.name != "absent" {
				if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			p, notice := LoadProfile(path)
			if (notice != "") != tc.loadNotice {
				t.Fatalf("load notice %q", notice)
			}
			max, notice := p.Effective("HeAvY")
			if max != 1 || (notice != "") != tc.effectiveNotice {
				t.Fatalf("effective %d, %q", max, notice)
			}
			max, notice = p.Effective("other")
			if max != 1 || notice != "" {
				t.Fatal("unconfigured lane", max, notice)
			}
			if tc.loadNotice && p.Lanes != nil {
				t.Fatal("malformed profile retained partial configuration", p)
			}
		})
	}
	p, notice := LoadProfile(t.TempDir()) // A directory cannot be read as a profile.
	if p.Lanes != nil || notice == "" {
		t.Fatal("unreadable profile did not use defaults", p, notice)
	}
}
