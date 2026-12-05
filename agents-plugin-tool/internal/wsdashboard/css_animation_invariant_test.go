package wsdashboard

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Only active work indicators may repeat. Pin selectors as well as names so a
// spinner cannot silently become an idle decoration or voice default.
func TestCSSInfiniteAnimationBudget(t *testing.T) {
	allowed := map[string]string{
		"wsdashboard/assets/dashboard-overview-agents.css|.d-ov-status-dot[data-spinning=\"true\"]::after":                       "d-ov-spin",
		"wsdashboard/assets/dashboard-board-audit.css|.board-audit[data-state=\"running\"] .li, .wb-topic-audit[data-active] .i": "board-audit-spin",
		"wsdashboard/assets/dashboard-companion-rig-studio.css|.rs-spinner":                                                      "rs-spin",
		"wsdashboard/assets/dashboard-composer.css|.ibadge.busy .istop":                                                          "dash-spin",
		"wsdashboard/assets/dashboard-ephemeral.css|.ep-ibtn.ep-spin .i":                                                         "ep-spin",
		"wsdashboard/assets/dashboard-exec-hud.css|.xbtn .xspinr":                                                                "xh-spinr",
		"wsdashboard/assets/dashboard-git.css|.gwin .ia.busy .i":                                                                 "gp-spin",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-page .gact.busy .i":                                                        "gp-spin",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-scan[data-scan=\"busy\"] .gp-scan-ic .i":                                   "gp-spin",
		"wsdashboard/assets/dashboard-holders.css|.hd-pop .hd-ibtn.hd-spin .i":                                                   "hd-spin",
		"wsdashboard/assets/dashboard-onboarding.css|.wob-loading::before":                                                       "wob-spin",
		"wsdashboard/assets/dashboard-voice.css|.cvox[data-state=\"recording\"]::after":                                          "cvox-ring",
		"wsdashboard/assets/dashboard-voice.css|[data-voice-span=\"listening\"]::before":                                         "cvox-span-pulse",
		"wsdashboard/assets/dashboard-voice.css|.cvox-cap[data-state=\"recording\"] .cvox-dot":                                   "cvox-pulse",
		"wsdashboard/assets/dashboard-workpanel.css|.wp-act-btn:disabled .wp-ic":                                                 "wp-spin",
		"wsdashboard/assets/dashboard.css|.spin":                                                                                 "dash-spin",
		"wsdashboard/assets/login-gate.css|.lg-spin":                                                                             "lg-spin",
		"wsdashboard/assets/tracker.css|.tk .tk-qspin":                                                                           "tk-qspin",
		"wswhiteboard/assets/page-bpc.css|.bpc-mic[data-state=\"recording\"]::after":                                                "bpc-mic-ring",
		"wswhiteboard/assets/page-bpc.css|.bpc-voice-pill[data-state=\"recording\"] .bpc-vdot":                                   "bpc-mic-pulse",
		"wswhiteboard/assets/page-stream.css|.wb-history-placeholder > .wb-history-spin":                                         "wb-history-spin",
		"wswhiteboard/assets/page-stream.css|.history-gap[data-loading] .gap-gutter::after":                                      "wb-history-spin",
	}
	comments := regexp.MustCompile(`(?s)/\*.*?\*/`)
	rules := regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
	for _, area := range []string{"wsdashboard", "wswhiteboard"} {
		err := filepath.WalkDir(filepath.Join("..", area, "assets"), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || filepath.Ext(path) != ".css" {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			css := comments.ReplaceAllString(string(raw), "")
			for _, rule := range rules.FindAllStringSubmatch(css, -1) {
				if !strings.Contains(rule[2], "infinite") {
					continue
				}
				selector := strings.Join(strings.Fields(rule[1]), " ")
				rel, err := filepath.Rel("..", path)
				if err != nil {
					return err
				}
				key := filepath.ToSlash(rel) + "|" + selector
				if err := checkInfiniteCSSRule(allowed, key, selector, rule[2]); err != nil {
					t.Error(err)
				}
				delete(allowed, key)

				// Each asset is also used independently; its own motion guard must cover
				// every remaining indicator, including pseudo-elements.
				reduce := strings.LastIndex(css, "@media (prefers-reduced-motion: reduce)")
				if reduce < 0 || !strings.Contains(strings.Join(strings.Fields(css[reduce:]), " "), selector) || !strings.Contains(css[reduce:], "animation: none !important;") {
					t.Errorf("%s: missing reduced-motion guard", key)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for key := range allowed {
		t.Errorf("stale infinite animation allowance: %s", key)
	}
	for _, path := range []string{"assets/dashboard.css", "../wswhiteboard/assets/page-stream.css"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, guard := range []string{":is([hidden], [hidden] *)", ":is([hidden], [hidden] *)::before", ":is([hidden], [hidden] *)::after { animation: none !important; }"} {
			if !strings.Contains(string(raw), guard) {
				t.Errorf("%s: missing hidden subtree guard %s", path, guard)
			}
		}
	}
}

func checkInfiniteCSSRule(allowed map[string]string, key, selector, body string) error {
	name, ok := allowed[key]
	if !ok {
		return fmt.Errorf("unapproved infinite animation: %s", key)
	}
	value := regexp.MustCompile(`animation:\s*([^;]+)`).FindStringSubmatch(body)
	if len(value) != 2 || len(strings.Fields(value[1])) == 0 || strings.Fields(value[1])[0] != name {
		return fmt.Errorf("%s: expected animation %s", key, name)
	}
	recording := (name == "cvox-ring" || name == "cvox-pulse" || name == "bpc-mic-ring" || name == "bpc-mic-pulse") && strings.Contains(selector, `[data-state="recording"]`) || name == "cvox-span-pulse" && selector == `[data-voice-span="listening"]::before`
	if (strings.HasPrefix(name, "cvox-") || strings.HasPrefix(name, "bpc-mic-")) && !recording {
		return fmt.Errorf("%s: voice animation requires active recording", key)
	}
	if !recording && !strings.Contains(value[1], "steps(6,end)") {
		return fmt.Errorf("%s: active spinner must use steps(6,end)", key)
	}
	return nil
}

func TestCSSInfiniteAnimationBudgetRejectsRegressions(t *testing.T) {
	for _, tc := range []struct {
		name, selector, body, allowed string
		valid                         bool
	}{
		{"ambient pulse", ".ambient", "animation: pulse 1s infinite;", "", false},
		{"unstepped spinner", ".busy", "animation: spin 1s linear infinite;", "spin", false},
		{"nonrecording voice", `.cvox[data-state="transcribing"]::after`, "animation: cvox-ring 1s infinite;", "cvox-ring", false},
		{"nonrecording bpc voice", `.bpc-mic[data-state="transcribing"]::after`, "animation: bpc-mic-ring 1s infinite;", "bpc-mic-ring", false},
		{"stepped spinner", ".busy", "animation: spin 1s steps(6,end) infinite;", "spin", true},
		{"recording voice", `.cvox[data-state="recording"]::after`, "animation: cvox-ring 1s infinite;", "cvox-ring", true},
		{"recording bpc voice", `.bpc-mic[data-state="recording"]::after`, "animation: bpc-mic-ring 1s infinite;", "bpc-mic-ring", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allowed := map[string]string{}
			if tc.allowed != "" {
				allowed[tc.selector] = tc.allowed
			}
			err := checkInfiniteCSSRule(allowed, tc.selector, tc.selector, tc.body)
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %v, error = %v", tc.valid, err)
			}
		})
	}
}
