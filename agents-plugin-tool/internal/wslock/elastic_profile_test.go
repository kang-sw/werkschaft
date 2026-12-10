package wslock

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestElasticProfileDefaultsAndZeros(t *testing.T) {
	defaults := EffectiveElastic{6, 40, 16, 10 * time.Second, 20 * time.Second, 2, 8, 2, 85, 25}
	for _, tc := range []struct {
		name, block string
		want        EffectiveElastic
	}{
		{"defaults", "{\"max_slots\":6}", defaults},
		{"zeros", "{\"max_slots\":6,\"min_free_cpu_pct\":0,\"min_free_ram_gb\":0,\"cooldown_sec\":0,\"nice_step\":0}", EffectiveElastic{6, 0, 0, 10 * time.Second, 0, 0, 8, 2, 85, 25}},
		{"fractions", "{\"max_slots\":6,\"sample_window_sec\":1.25,\"cooldown_sec\":1.25}", EffectiveElastic{6, 40, 16, 1250 * time.Millisecond, 1250 * time.Millisecond, 2, 8, 2, 85, 25}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var e ElasticProfile
			if err := json.Unmarshal([]byte(tc.block), &e); err != nil {
				t.Fatal(err)
			}
			cfg, notice := (Profile{Lanes: map[string]LaneProfile{"default": {MaxConcurrent: 2, Elastic: &e}}}).EffectiveLane("default")
			if notice != "" || cfg.Elastic == nil || *cfg.Elastic != tc.want {
				t.Fatalf("got %+v, notice %q; want %+v", cfg.Elastic, notice, tc.want)
			}
		})
	}
}

func TestElasticProfileBounds(t *testing.T) {
	for _, tc := range []struct {
		field, member string
		value, want   any
	}{
		{"max_slots", "MaxSlots", 65, 64},
		{"min_free_cpu_pct", "MinFreeCPUPct", -1, float64(0)},
		{"min_free_cpu_pct", "MinFreeCPUPct", 101, float64(100)},
		{"min_free_ram_gb", "MinFreeRAMGB", -1, float64(0)},
		{"sample_window_sec", "SampleWindow", 0.25, time.Second},
		{"sample_window_sec", "SampleWindow", 0.5, time.Second},
		{"sample_window_sec", "SampleWindow", 0, 10 * time.Second},
		{"sample_window_sec", "SampleWindow", -1, 10 * time.Second},
		{"sample_window_sec", "SampleWindow", 1e10, 86400 * time.Second},
		{"cooldown_sec", "Cooldown", -1, time.Duration(0)},
		{"cooldown_sec", "Cooldown", 1e10, 86400 * time.Second},
		{"nice_step", "NiceStep", -1, 0}, {"nice_step", "NiceStep", 20, 19},
		{"win_base_cpu_weight", "WinBaseCPUWeight", 0, 1}, {"win_base_cpu_weight", "WinBaseCPUWeight", 10, 9},
		{"win_elastic_cpu_weight", "WinElasticCPUWeight", 0, 1}, {"win_elastic_cpu_weight", "WinElasticCPUWeight", 10, 9},
		{"win_burst_cpu_pct", "WinBurstCPUPct", 0, float64(1)}, {"win_burst_cpu_pct", "WinBurstCPUPct", 101, float64(100)},
		{"win_burst_hard_cap_pct", "WinBurstHardCapPct", 0, 1}, {"win_burst_hard_cap_pct", "WinBurstHardCapPct", 101, 100},
	} {
		t.Run(tc.field+"/"+fmt.Sprint(tc.value), func(t *testing.T) {
			values := map[string]any{"max_slots": 6, tc.field: tc.value}
			data, err := json.Marshal(values)
			if err != nil {
				t.Fatal(err)
			}
			var e ElasticProfile
			if err := json.Unmarshal(data, &e); err != nil {
				t.Fatal(err)
			}
			cfg, notice := (Profile{Lanes: map[string]LaneProfile{"default": {MaxConcurrent: 2, Elastic: &e}}}).EffectiveLane("default")
			if cfg.Elastic == nil {
				t.Fatal("elastic disabled")
			}
			got := reflect.ValueOf(*cfg.Elastic).FieldByName(tc.member).Interface()
			if got != tc.want || !strings.Contains(notice, "elastic."+tc.field+"=") {
				t.Fatalf("got %v, notice %q; want %v", got, notice, tc.want)
			}
		})
	}
	for _, slots := range []int{-1, 0, 1, 2} {
		cfg, notice := (Profile{Lanes: map[string]LaneProfile{"default": {MaxConcurrent: 2, Elastic: &ElasticProfile{MaxSlots: slots}}}}).EffectiveLane("default")
		if cfg.Elastic != nil || (notice != "") != (slots < 2) {
			t.Fatalf("slots %d: %+v, %q", slots, cfg, notice)
		}
	}
}

func TestElasticProfileTicketExample(t *testing.T) {
	const data = `
{"lanes":{"default":{"max_concurrent":2,"nice":5,"elastic":{
"max_slots":6,"min_free_cpu_pct":40,"min_free_ram_gb":16,"sample_window_sec":10,
"cooldown_sec":20,"nice_step":2,"win_base_cpu_weight":8,"win_elastic_cpu_weight":2,
"win_burst_cpu_pct":85,"win_burst_hard_cap_pct":25}}}}
`
	path := filepath.Join(t.TempDir(), "profile.json")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	p, notice := LoadProfile(path)
	if notice != "" {
		t.Fatal(notice)
	}
	cfg, notice := p.EffectiveLane("default")
	want := EffectiveElastic{6, 40, 16, 10 * time.Second, 20 * time.Second, 2, 8, 2, 85, 25}
	if notice != "" || cfg.MaxConcurrent != 2 || cfg.Nice != 5 || cfg.Elastic == nil || *cfg.Elastic != want {
		t.Fatalf("got %+v elastic %+v notice %q", cfg, cfg.Elastic, notice)
	}
}

func TestElasticProfileAliases(t *testing.T) {
	for _, elastic := range []*ElasticProfile{nil, {MaxSlots: 4}, {MaxSlots: 2}} {
		p := Profile{Lanes: map[string]LaneProfile{
			"DEFAULT": {MaxConcurrent: 1, Elastic: &ElasticProfile{MaxSlots: 6}},
			"default": {MaxConcurrent: 2, Elastic: elastic},
		}}
		cfg, notice := p.EffectiveLane("default")
		want := elastic != nil && elastic.MaxSlots > 2
		if notice != "" || (cfg.Elastic != nil) != want || cfg.MaxConcurrent != 2 {
			t.Fatalf("%+v %q", cfg, notice)
		}
		if want && cfg.Elastic.MaxSlots != 4 {
			t.Fatal(cfg.Elastic)
		}
	}
}

func TestElasticCapacityAndSlotNice(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cfg      EffectiveConfig
		capacity int
		want     []int
	}{
		{"step2", EffectiveConfig{MaxConcurrent: 2, Nice: 5, Elastic: &EffectiveElastic{MaxSlots: 6, NiceStep: 2}}, 6, []int{5, 7, 9, 11, 13, 15}},
		{"step1", EffectiveConfig{MaxConcurrent: 2, Nice: 5, Elastic: &EffectiveElastic{MaxSlots: 6, NiceStep: 1}}, 6, []int{5, 6, 7, 8, 9, 10}},
		{"step0", EffectiveConfig{MaxConcurrent: 2, Nice: 5, Elastic: &EffectiveElastic{MaxSlots: 6}}, 6, []int{5, 5, 5, 5, 5, 5}},
		{"cap", EffectiveConfig{MaxConcurrent: 2, Nice: 15, Elastic: &EffectiveElastic{MaxSlots: 6, NiceStep: 2}}, 6, []int{15, 17, 19, 19, 19, 19}},
		{"static", EffectiveConfig{MaxConcurrent: 2, Nice: 5}, 2, []int{5, 5, 5, 5, 5, 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.Capacity(); got != tc.capacity {
				t.Fatalf("capacity %d want %d", got, tc.capacity)
			}
			for slot, want := range tc.want {
				if got := tc.cfg.SlotNice(slot); got != want {
					t.Fatalf("slot %d nice %d want %d", slot, got, want)
				}
			}
		})
	}
}
