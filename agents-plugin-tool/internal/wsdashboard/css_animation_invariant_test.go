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
		"wsdashboard/assets/dashboard-board-audit.css|.board-audit[data-state=\"running\"] .li, .wb-topic-audit[data-active] .i":                  "ws-step-rot",
		"wsdashboard/assets/dashboard-companion-messenger.css|.ws-cm-status-dot[data-state=\"buzz\"], .ws-cm-status-dot[data-state=\"approval\"]": "ws-led-blink",
		"wsdashboard/assets/dashboard-companion-rig-studio.css|.rs-save-pulse":                                                                    "rs-save-led",
		"wsdashboard/assets/dashboard-companion-rig-studio.css|.rs-spinner":                                                                       "rs-spin",
		"wsdashboard/assets/dashboard-composer.css|.ibadge.busy .istop":                                                                           "ws-step-rot",
		"wsdashboard/assets/dashboard-composer.css|.hud-node[data-state=\"permission\"] .ws-ring-trk":                                             "ws-led-blink",
		"wsdashboard/assets/dashboard-composer.css|.tt-cmp .d-now::before":                                                                        "ws-led-blink",
		"wsdashboard/assets/dashboard-conversation.css|.caret":                                                                                    "ws-caret-blink",
		"wsdashboard/assets/dashboard-ephemeral.css|.ep-ibtn.ep-spin .i":                                                                          "ws-step-rot",
		"wsdashboard/assets/dashboard-exec-hud.css|[data-st=\"stopping\"] .xring":                                                                 "ws-led-blink",
		"wsdashboard/assets/dashboard-exec-hud.css|.xp-dot[data-st=\"running\"]":                                                                  "ws-led-blink",
		"wsdashboard/assets/dashboard-exec-hud.css|.xbtn .xspinr":                                                                                 "ws-step-rot",
		"wsdashboard/assets/dashboard-exec-hud.css|.xout.live::after":                                                                             "ws-caret-blink",
		"wsdashboard/assets/dashboard-exec-hud.css|.xp-foot .xlive::before":                                                                       "ws-led-blink",
		"wsdashboard/assets/dashboard-git.css|.gwin .ia.busy .i":                                                                                  "ws-step-rot",
		"wsdashboard/assets/dashboard-git.css|.dskel i":                                                                                           "ws-led-dim",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-page .gact.busy .i":                                                                         "ws-step-rot",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-mode[data-mode=\"scanning\"] .gp-mode-dot":                                                  "ws-led-blink",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-scan[data-scan=\"busy\"] .gp-scan-prog":                                                     "ws-scan-sweep",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-scan[data-scan=\"busy\"] .gp-scan-ic .i":                                                    "ws-step-rot",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-page .wtsize.gp-wt-scan":                                                                    "ws-led-blink",
		"wsdashboard/assets/dashboard-holders.css|.hd-pop .hd-trace[data-on=\"true\"] .hd-tdot":                                                   "ws-led-blink",
		"wsdashboard/assets/dashboard-holders.css|.hd-pop .hd-ibtn.hd-spin .i":                                                                    "ws-step-rot",
		"wsdashboard/assets/dashboard-motion.css|.ws-ring-tail":                                                                                   "ws-ring-chase",
		"wsdashboard/assets/dashboard-motion.css|.ws-ring-head":                                                                                   "ws-ring-chase",
		"wsdashboard/assets/dashboard-motion.css|.spin":                                                                                           "ws-step-rot",
		"wsdashboard/assets/dashboard-onboarding.css|.wob-loading::before":                                                                        "ws-step-rot",
		"wsdashboard/assets/dashboard-onboarding.css|.wob-attempt-text::before":                                                                   "ws-led-blink",
		"wsdashboard/assets/dashboard-onboarding.css|.wob-pulse":                                                                                  "ws-led-blink",
		"wsdashboard/assets/dashboard-overview-agents.css|.d-ov-status-dot[data-spinning=\"true\"]::after":                                        "ws-step-rot",
		"wsdashboard/assets/dashboard-rail-popovers.css|.rhc-dot, .rhc-live i":                                                                    "ws-led-blink",
		"wsdashboard/assets/dashboard-rail.css|.rail .hb.perm":                                                                                    "ws-led-blink",
		"wsdashboard/assets/dashboard-settings-account.css|.acc-pi-prog-bar.is-indeterminate":                                                     "ws-scan-sweep",
		"wsdashboard/assets/dashboard-settings-tiers-graph.css|.tr-card.dragging .dz-ok":                                                          "ws-led-dim",
		"wsdashboard/assets/dashboard-settings-tiers-graph.css|.tr-card .rubber-path":                                                             "ws-edge-march",
		"wsdashboard/assets/dashboard-settings-tiers.css|.tr-card .skel i":                                                                        "ws-led-dim",
		"wsdashboard/assets/dashboard-settings-tiers.css|.tr-card .pulse":                                                                         "ws-led-blink",
		"wsdashboard/assets/dashboard-voice.css|.cvox[data-state=\"recording\"]::after":                                                           "ws-led-blink",
		"wsdashboard/assets/dashboard-voice.css|.cvox[data-state=\"transcribing\"]::after":                                                        "ws-led-blink",
		"wsdashboard/assets/dashboard-voice.css|[data-voice-span=\"listening\"]::before":                                                          "ws-led-blink",
		"wsdashboard/assets/dashboard-voice.css|.cvox-cap[data-state=\"recording\"] .cvox-dot":                                                    "ws-led-blink",
		"wsdashboard/assets/dashboard-voice.css|.cvox-cap[data-state=\"transcribing\"] .cvox-dot":                                                 "ws-led-blink",
		"wsdashboard/assets/dashboard-workpanel.css|.wp-act-btn:disabled .wp-ic":                                                                  "ws-step-rot",
		"wsdashboard/assets/dashboard-workpanel.css|:is(#bgal, #conv-right-group) .gal-dot.sys[data-sys=\"workpanel\"].wait::after":               "ws-led-blink",
		"wsdashboard/assets/dashboard.css|.pulse":                                                                                                 "ws-led-blink",
		"wsdashboard/assets/login-gate.css|.lg-spin":                                                                                              "lg-spin",
		"wsdashboard/assets/tracker.css|.tk .tk-qspin":                                                                                            "ws-step-rot",
		"wswhiteboard/assets/page-stream.css|.wb-history-placeholder > .wb-history-spin":                                                          "ws-step-rot",
		"wswhiteboard/assets/page-stream.css|.history-gap[data-loading] .gap-gutter::after":                                                       "ws-step-rot",
		"wswhiteboard/assets/page-stream.css|.entry-body[data-lazy][data-loading]::before":                                                        "ws-led-dim",
		"wswhiteboard/assets/page.css|.ws-spin-blocks > i":                                                                                        "ws-block-0",
		"wswhiteboard/assets/ws-view.css|.wsv-mmd-svg .wsv-edge-active":                                                                           "ws-edge-march",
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

				// Each asset with motion keeps a local reduced-motion guard covering
				// every remaining indicator, including pseudo-elements.
				reduce := strings.LastIndex(css, "@media (prefers-reduced-motion: reduce)")
				if reduce < 0 || !strings.Contains(strings.Join(strings.Fields(css[reduce:]), " "), selector) || (!strings.Contains(css[reduce:], "animation: none !important;") && !strings.Contains(css[reduce:], "animation-play-state: paused !important;")) {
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
	voice := strings.Contains(selector, ".cvox")
	activeVoice := strings.Contains(selector, `[data-state="recording"]`) || strings.Contains(selector, `[data-state="transcribing"]`)
	if voice && !activeVoice {
		return fmt.Errorf("%s: voice animation requires recording or transcribing", key)
	}
	if !regexp.MustCompile(`(?:steps\(\d+,\s*(?:end|start)\)|step-end)`).MatchString(value[1]) || regexp.MustCompile(`\b(?:linear|ease(?:-in(?:-out)?|-out)?)\b|cubic-bezier`).MatchString(value[1]) {
		return fmt.Errorf("%s: indicator must use discrete timing", key)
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
		{"idle voice", `.cvox[data-state="idle"]::after`, "animation: cvox-ring 1s infinite;", "cvox-ring", false},
		{"stepped spinner", ".busy", "animation: spin 1s steps(6,end) infinite;", "spin", true},
		{"recording voice", `.cvox[data-state="recording"]::after`, "animation: cvox-ring var(--T4) step-end infinite;", "cvox-ring", true},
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
