package wslock

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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

func TestProfileDefaultLaneNice(t *testing.T) {
	for _, tc := range []struct {
		goos string
		want int
	}{{"linux", 0}, {"darwin", 0}, {"windows", 10}} {
		t.Run(tc.goos, func(t *testing.T) {
			if got := defaultLaneNice(tc.goos); got != tc.want {
				t.Fatalf("defaultLaneNice(%q) = %d, want %d", tc.goos, got, tc.want)
			}
		})
	}
}

func TestProfileEffectiveLane(t *testing.T) {
	nativeNice := 0
	if runtime.GOOS == "windows" {
		nativeNice = 10
	}
	defaults := EffectiveConfig{
		MaxConcurrent: 1,
		CPUAffinity:   CPUAffinityAuto,
		Nice:          nativeNice,
		JobBreakaway:  false,
	}
	for _, tc := range []struct {
		name, data      string
		loadNotice      bool
		want            EffectiveConfig
		wantNotice      bool
		noticeSubstring string
	}{
		{"absent", "", false, defaults, false, ""},
		{"omitted_zero", `{"lanes":{"HEAVY":{}}}`, false, defaults, false, ""},
		{"exclusive", `{"lanes":{"HEAVY":{"max_concurrent":1}}}`, false, defaults, false, ""},
		{"multi_slot", `{"lanes":{"heavy":{"max_concurrent":4}}}`, false, EffectiveConfig{MaxConcurrent: 4, CPUAffinity: CPUAffinityAuto, Nice: nativeNice}, false, ""},
		{"max_slot_cap", `{"lanes":{"heavy":{"max_concurrent":64}}}`, false, EffectiveConfig{MaxConcurrent: 64, CPUAffinity: CPUAffinityAuto, Nice: nativeNice}, false, ""},
		{"over_slot_cap", `{"lanes":{"heavy":{"max_concurrent":65}}}`, false, EffectiveConfig{MaxConcurrent: MaxLaneSlots, CPUAffinity: CPUAffinityAuto, Nice: nativeNice}, true, "exceeds cap 64"},
		{"negative_slots", `{"lanes":{"heavy":{"max_concurrent":-3}}}`, false, defaults, true, "is invalid; clamping to 1"},
		{"affinity_all", `{"lanes":{"heavy":{"cpu_affinity":"all"}}}`, false, EffectiveConfig{MaxConcurrent: 1, CPUAffinity: CPUAffinityAll, Nice: nativeNice}, false, ""},
		{"affinity_p_cores", `{"lanes":{"heavy":{"cpu_affinity":"p_cores"}}}`, false, EffectiveConfig{MaxConcurrent: 1, CPUAffinity: CPUAffinityPCores, Nice: nativeNice}, false, ""},
		{"affinity_invalid", `{"lanes":{"heavy":{"cpu_affinity":"e_cores"}}}`, false, defaults, true, `cpu_affinity="e_cores" is invalid`},
		{"nice_zero_disabled", `{"lanes":{"heavy":{"nice":0}}}`, false, EffectiveConfig{MaxConcurrent: 1, CPUAffinity: CPUAffinityAuto, Nice: 0}, false, ""},
		{"nice_ten", `{"lanes":{"heavy":{"nice":10}}}`, false, EffectiveConfig{MaxConcurrent: 1, CPUAffinity: CPUAffinityAuto, Nice: 10}, false, ""},
		{"nice_custom", `{"lanes":{"heavy":{"nice":15}}}`, false, EffectiveConfig{MaxConcurrent: 1, CPUAffinity: CPUAffinityAuto, Nice: 15}, false, ""},
		{"nice_max", `{"lanes":{"heavy":{"nice":19}}}`, false, EffectiveConfig{MaxConcurrent: 1, CPUAffinity: CPUAffinityAuto, Nice: 19}, false, ""},
		{"nice_negative", `{"lanes":{"heavy":{"nice":-2}}}`, false, EffectiveConfig{MaxConcurrent: 1, CPUAffinity: CPUAffinityAuto, Nice: 0}, true, "nice=-2 is below 0"},
		{"nice_over_max", `{"lanes":{"heavy":{"nice":25}}}`, false, EffectiveConfig{MaxConcurrent: 1, CPUAffinity: CPUAffinityAuto, Nice: 19}, true, "nice=25 exceeds 19"},
		{"job_breakaway", `{"lanes":{"heavy":{"max_concurrent":2,"job_breakaway":true}}}`, false, EffectiveConfig{MaxConcurrent: 2, CPUAffinity: CPUAffinityAuto, Nice: nativeNice, JobBreakaway: true}, false, ""},
		{"reserved_max_cores", `{"lanes":{"heavy":{"max_concurrent":2,"max_cores":4}}}`, false, EffectiveConfig{MaxConcurrent: 2, CPUAffinity: CPUAffinityAuto, Nice: nativeNice}, true, "reserved resource controls"},
		{"reserved_priority", `{"lanes":{"heavy":{"max_concurrent":1,"priority":"low"}}}`, false, defaults, true, "reserved resource controls"},
		{"unknown_ignored", `{"future":true,"lanes":{"heavy":{"max_concurrent":3,"future":{"x":42}}}}`, false, EffectiveConfig{MaxConcurrent: 3, CPUAffinity: CPUAffinityAuto, Nice: nativeNice}, false, ""},
		{"malformed", `{"lanes":`, true, defaults, false, ""},
		{"wrong-shape", `{"lanes":{"heavy":{"max_concurrent":"two"}}}`, true, defaults, false, ""},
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
				t.Fatalf("load notice %q, wantLoadNotice=%v", notice, tc.loadNotice)
			}
			got, effNotice := p.EffectiveLane("HeAvY")
			if got != tc.want {
				t.Fatalf("EffectiveLane = %+v, want %+v", got, tc.want)
			}
			if (effNotice != "") != tc.wantNotice {
				t.Fatalf("EffectiveLane notice = %q, wantNotice=%v", effNotice, tc.wantNotice)
			}
			if tc.noticeSubstring != "" && !strings.Contains(effNotice, tc.noticeSubstring) {
				t.Fatalf("EffectiveLane notice %q missing %q", effNotice, tc.noticeSubstring)
			}
			if strings.Contains(effNotice, "Wave 1") {
				t.Fatalf("stale Wave 1 wording in notice %q", effNotice)
			}
			max, legacyNotice := p.Effective("HeAvY")
			if max != got.MaxConcurrent || legacyNotice != effNotice {
				t.Fatalf("Effective = (%d, %q), want (%d, %q)", max, legacyNotice, got.MaxConcurrent, effNotice)
			}
			otherCfg, otherNotice := p.EffectiveLane("other")
			if otherCfg != defaults || otherNotice != "" {
				t.Fatalf("unconfigured lane = (%+v, %q), want (%+v, \"\")", otherCfg, otherNotice, defaults)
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
	badCfg, badNotice := p.EffectiveLane("../bad")
	if badCfg != defaults || badNotice == "" {
		t.Fatalf("invalid lane = (%+v, %q), want defaults + error notice", badCfg, badNotice)
	}
}

func TestProfileResolveLane(t *testing.T) {
	for _, tc := range []struct {
		name, data, requested, lane string
		fallback, loadNotice        bool
	}{
		{"static", `{"lanes":{"default":{"max_concurrent":3,"nice":7,"cpu_affinity":"all","job_breakaway":true}}}`, "heavy", "default", true, false},
		{"elastic", `{"lanes":{"default":{"max_concurrent":2,"elastic":{"max_slots":6,"nice_step":3},"nice":7,"cpu_affinity":"p_cores","job_breakaway":true}}}`, "heavy", "default", true, false},
		{"declared", `{"lanes":{"default":{},"heavy":{"max_concurrent":4}}}`, "heavy", "heavy", false, false},
		{"case_alias", `{"lanes":{"DEFAULT":{},"HEAVY":{"max_concurrent":4}}}`, "HeAvY", "heavy", false, false},
		{"default", `{"lanes":{"default":{}}}`, "default", "default", false, false},
		{"default_undeclared", `{}`, "default", "default", false, false},
		{"missing", "", "heavy", "heavy", false, false},
		{"empty", `{}`, "heavy", "heavy", false, false},
		{"empty_lanes", `{"lanes":{}}`, "heavy", "heavy", false, false},
		{"malformed", `{"lanes":{"default":{}},`, "heavy", "heavy", false, true},
		{"wrong_shape", `{"lanes":{"default":{"max_concurrent":"two"}}}`, "heavy", "heavy", false, true},
		{"without_default", `{"lanes":{"light":{}}}`, "heavy", "heavy", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "profile.json")
			if tc.name != "missing" {
				if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			p, loadNotice := LoadProfile(path)
			if (loadNotice != "") != tc.loadNotice {
				t.Fatalf("load notice=%q", loadNotice)
			}
			res, notice := p.ResolveLane(tc.requested)
			if res.Lane != tc.lane || res.Fallback != tc.fallback || res.Requested != strings.ToLower(tc.requested) {
				t.Fatalf("resolution=%+v", res)
			}
			want, _ := p.EffectiveLane(tc.lane)
			if !reflect.DeepEqual(res.Config, want) {
				t.Fatalf("config=%+v want=%+v", res.Config, want)
			}
			if tc.fallback {
				if !strings.Contains(notice, `"heavy"`) || !strings.Contains(notice, `"default"`) {
					t.Fatal(notice)
				}
				capacity, base, affinity := 3, 3, CPUAffinityAll
				if tc.name == "elastic" {
					capacity, base, affinity = 6, 2, CPUAffinityPCores
				}
				if res.Config.Capacity() != capacity || res.Config.MaxConcurrent != base || res.Config.Nice != 7 || res.Config.CPUAffinity != affinity || !res.Config.JobBreakaway {
					t.Fatalf("config=%+v", res.Config)
				}
				if tc.name == "elastic" && (res.Config.Elastic == nil || res.Config.SlotNice(2) != 13) {
					t.Fatal(res.Config)
				}
			} else if notice != "" {
				t.Fatal(notice)
			}
		})
	}
}
