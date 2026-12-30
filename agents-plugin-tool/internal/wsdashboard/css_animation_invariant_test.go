package wsdashboard

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Only active work indicators may repeat. Pin selectors as well as names so a
// spinner cannot silently become an idle decoration or voice default.
func TestCSSInfiniteAnimationBudget(t *testing.T) {
	allowed := map[string]string{
		// Active import step cue; removed when the step completes.
		"wsdashboard/assets/dashboard-claude-import.css|.ci-step-active .ci-step-dot": "ci-spin",
		// Active harness install cue; removed when the attempt is no longer running or cancelling.
		"wsdashboard/assets/dashboard-harness-install.css|.ws-install-spin": "ws-install-rotate",
		// Active host telemetry connection cue; removed when connecting ends.
		"wsdashboard/assets/dashboard-locks.css|.lk-m-pulse": "lk-m-pulse",
		// Active live file tracking cue on a preview card; removed when tracking stops.
		"wsdashboard/assets/dashboard-preview-track.css|.pv-refresh-btn[data-tracking=\"true\"] .pv-refresh-dot": "ws-wave8",
		// Owner-approved active alarm attention cue; removed on dismissal.
		"wsdashboard/assets/dashboard-user-alert.css|.d-ualert-alarm .d-ualert-badge::before":                                                         "d-ualert-pulse",
		"wswhiteboard/assets/page-bpc.css|.bpc-voice-pill[data-state=\"transcribing\"] .bpc-vdot, .bpc-voice-pill[data-state=\"refining\"] .bpc-vdot": "ws-step-rot",
		"wswhiteboard/assets/page-bpc.css|.bpc-mic[data-state=\"transcribing\"]::after, .bpc-mic[data-state=\"refining\"]::after":                     "ws-step-rot",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-page .wtsize.gp-wt-scan::before":                                                                "ws-step-rot",
		"wsdashboard/assets/dashboard-rail-tree.css|.rail .hb.perm::after":                                                                            "ws-perm-blink",
		"wsdashboard/assets/dashboard-voice.css|[data-voice-span=\"refining\"]::after":                                                                "ws-step-rot",
		"wsdashboard/assets/dashboard-voice.css|[data-voice-span=\"listening\"]::after":                                                               "ws-eq8",
		"wsdashboard/assets/dashboard-board-audit.css|.board-audit[data-state=\"running\"] .li":                                                       "ws-step-rot",
		// Transient busy-state cue; active only while `.busy` companion recovery is running, gated off under reduced-motion.
		"wsdashboard/assets/dashboard-companion.css|.ws-companion-recovery.busy .ws-companion-recovery-dot":                                       "ws-recovery-pulse",
		"wsdashboard/assets/dashboard-companion-messenger.css|.ws-cm-status-dot[data-state=\"buzz\"], .ws-cm-status-dot[data-state=\"approval\"]": "ws-wave8",
		"wsdashboard/assets/dashboard-companion-rig-studio.css|.rs-save-pulse":                                                                    "rs-spin",
		"wsdashboard/assets/dashboard-companion-rig-studio.css|.rs-spinner":                                                                       "rs-spin",
		"wsdashboard/assets/dashboard-composer.css|.ibadge.busy .istop":                                                                           "ws-step-rot",
		// Active background-job terminal cursor; dropped when the count returns to zero.
		"wsdashboard/assets/dashboard-composer-hud.css|.bgbadge.active .bg-cursor":                                                  "bg-term-cursor",
		"wsdashboard/assets/dashboard-composer.css|.tt-cmp .d-now::before":                                                          "ws-wave8",
		"wsdashboard/assets/dashboard-conversation.css|.caret":                                                                      "ws-caret-blink",
		"wsdashboard/assets/dashboard-ephemeral.css|.ep-ibtn.ep-spin .i":                                                            "ws-step-rot",
		"wsdashboard/assets/dashboard-exec-hud.css|.xp-dot[data-st=\"running\"]":                                                    "ws-step-rot",
		"wsdashboard/assets/dashboard-exec-hud.css|.xbtn .xspinr":                                                                   "ws-step-rot",
		"wsdashboard/assets/dashboard-exec-hud.css|.xout.live::after":                                                               "ws-caret-blink",
		"wsdashboard/assets/dashboard-exec-hud.css|.xp-foot .xlive::before":                                                         "ws-wave8",
		"wsdashboard/assets/dashboard-git.css|.gwin .ia.busy .i":                                                                    "ws-step-rot",
		"wsdashboard/assets/dashboard-git.css|.dskel i::after":                                                                      "ws-shimmer8-slide",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-page .gact.busy .i":                                                           "ws-step-rot",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-mode[data-mode=\"scanning\"] .gp-mode-dot":                                    "ws-step-rot",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-scan[data-scan=\"busy\"] .gp-scan-prog::after":                                "ws-scan-sweep",
		"wsdashboard/assets/dashboard-gitpage.css|.gp-scan[data-scan=\"busy\"] .gp-scan-ic .i":                                      "ws-step-rot",
		"wsdashboard/assets/dashboard-holders.css|.hd-pop .hd-trace[data-on=\"true\"] .hd-tdot":                                     "ws-wave8",
		"wsdashboard/assets/dashboard-holders.css|.hd-pop .hd-ibtn.hd-spin .i":                                                      "ws-step-rot",
		"wsdashboard/assets/dashboard-motion.css|.ws-ring-tail":                                                                     "ws-ring-chase",
		"wsdashboard/assets/dashboard-motion.css|.ws-ring-head":                                                                     "ws-ring-chase",
		"wsdashboard/assets/dashboard-motion.css|.hud-node[data-state=\"permission\"] .hud-ring":                                    "ws-perm-blink",
		"wsdashboard/assets/dashboard-motion.css|[data-st=\"stopping\"] .xring .ws-ring-permission":                                 "ws-ring-chase",
		"wsdashboard/assets/dashboard-motion.css|.spin":                                                                             "ws-step-rot",
		"wsdashboard/assets/dashboard-onboarding.css|.wob-loading::before":                                                          "ws-step-rot",
		"wsdashboard/assets/dashboard-onboarding.css|.wob-attempt-text::before":                                                     "ws-step-rot",
		"wsdashboard/assets/dashboard-onboarding.css|.wob-pulse":                                                                    "ws-step-rot",
		"wsdashboard/assets/dashboard-overview-agents.css|.d-ov-status-dot[data-spinning=\"true\"]::after":                          "ws-step-rot",
		"wsdashboard/assets/dashboard-rail-overlays.css|.rhc-dot, .rhc-live i":                                                      "ws-wave8",
		"wsdashboard/assets/dashboard-settings-account.css|.acc-pi-prog-bar.is-indeterminate::after":                                "ws-scan-sweep",
		"wsdashboard/assets/dashboard-settings-tiers-graph.css|.tr-card.dragging .dz-ok":                                            "ws-shimmer8",
		"wsdashboard/assets/dashboard-settings-tiers-graph.css|.tr-card .rubber-path":                                               "ws-edge-march",
		"wsdashboard/assets/dashboard-settings-tiers.css|.tr-card .skel i::after":                                                   "ws-shimmer8-slide",
		"wsdashboard/assets/dashboard-settings-tiers.css|.tr-card .pulse":                                                           "ws-step-rot",
		"wsdashboard/assets/dashboard-voice.css|.cvox[data-state=\"recording\"]::after":                                             "ws-eq8",
		"wsdashboard/assets/dashboard-voice.css|.cvox[data-state=\"transcribing\"]::after":                                          "ws-step-rot",
		"wsdashboard/assets/dashboard-voice.css|.cvox-cap[data-state=\"recording\"] .cvox-dot":                                      "ws-eq8",
		"wsdashboard/assets/dashboard-voice.css|.cvox-cap[data-state=\"transcribing\"] .cvox-dot":                                   "ws-step-rot",
		"wsdashboard/assets/dashboard-harness-selector.css|.lmenu-hero .lmenu-model-reload:disabled .i":                             "ws-step-rot",
		"wsdashboard/assets/dashboard-workpanel.css|.wp-act-btn:disabled .wp-ic":                                                    "ws-step-rot",
		"wsdashboard/assets/dashboard-workpanel.css|:is(#bgal, #conv-right-group) .gal-dot.sys[data-sys=\"workpanel\"].wait::after": "ws-perm-blink",
		"wsdashboard/assets/dashboard-status.css|.pulse":                                                                            "ws-step-rot",
		"wsdashboard/assets/login-gate.css|.lg-spin":                                                                                "lg-spin",
		"wsdashboard/assets/tracker.css|.tk .tk-job-spin":                                                                           "ws-step-rot",
		"wswhiteboard/assets/page-bpc.css|.bpc-mic[data-state=\"recording\"]::after":                                                "ws-eq8",
		"wswhiteboard/assets/page-bpc.css|.bpc-voice-pill[data-state=\"recording\"] .bpc-vdot":                                      "ws-eq8",
		"wswhiteboard/assets/page-stream.css|.wb-history-placeholder > .wb-history-spin":                                            "ws-step-rot",
		"wswhiteboard/assets/page-stream-paired.css|.history-gap[data-loading] .gap-gutter::after":                                  "ws-step-rot",
		"wswhiteboard/assets/page-stream-paired.css|.entry-body[data-lazy][data-loading]::before":                                   "ws-shimmer8",
		"wswhiteboard/assets/page.css|.ws-spin-blocks > i":                                                                          "ws-block-0",
		"wswhiteboard/assets/ws-view-canvas.css|.wsv-mmd-svg .wsv-edge-active":                                                      "ws-edge-march",
		"wsdashboard/assets/dashboard-composer-hud.css|.hud-node.xk[data-state=\"running\"] .xk-cur":                                "xk-cursor-blink",
	}

	sheets := map[string]string{}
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
			rel, err := filepath.Rel("..", path)
			if err != nil {
				return err
			}
			sheets[filepath.ToSlash(rel)] = stripMotionCSSComments(string(raw))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	central := sheets["wsdashboard/assets/dashboard-motion.css"] + sheets["wswhiteboard/assets/page.css"]
	var wsViewPaths []string
	for path := range sheets {
		if strings.HasPrefix(path, "wswhiteboard/assets/ws-view") && strings.HasSuffix(path, ".css") {
			wsViewPaths = append(wsViewPaths, path)
		}
	}
	sort.Strings(wsViewPaths)
	var wsViewParts []string
	for _, path := range wsViewPaths {
		wsViewParts = append(wsViewParts, sheets[path])
	}
	wsViewCSS := strings.Join(wsViewParts, "\n")
	dashboardCorePaths := []string{
		"wsdashboard/assets/dashboard.css",
		"wsdashboard/assets/dashboard-status.css",
		"wsdashboard/assets/dashboard-user-alert.css",
	}
	dashboardCoreSet := map[string]bool{}
	dashboardCoreParts := make([]string, 0, len(dashboardCorePaths))
	for _, path := range dashboardCorePaths {
		dashboardCoreSet[path] = true
		dashboardCoreParts = append(dashboardCoreParts, sheets[path])
	}
	dashboardCoreCSS := strings.Join(dashboardCoreParts, "\n")
	pageStreamPaths := []string{
		"wswhiteboard/assets/page-stream.css",
		"wswhiteboard/assets/page-stream-paired.css",
	}
	pageStreamSet := map[string]bool{}
	pageStreamParts := make([]string, 0, len(pageStreamPaths))
	for _, path := range pageStreamPaths {
		pageStreamSet[path] = true
		pageStreamParts = append(pageStreamParts, sheets[path])
	}
	pageStreamCSS := strings.Join(pageStreamParts, "\n")
	for path, css := range sheets {
		if err := checkRetiredMotionCSS(css); err != nil {
			t.Errorf("%s: %v", path, err)
		}
		for _, rule := range motionCSSRules(css) {
			if rule.keyframe {
				continue
			}
			// An override in another module can defeat a stepped shorthand.
			if err := checkMotionTimingOverride(rule.body); err != nil {
				t.Errorf("%s|%s: %v", path, rule.selector, err)
			}
			if !strings.Contains(rule.body, "infinite") {
				continue
			}
			key := path + "|" + rule.selector
			if err := checkInfiniteCSSRule(allowed, key, rule.selector, rule.body); err != nil {
				t.Error(err)
			}
			delete(allowed, key)
			guardCSS := css
			if strings.HasPrefix(path, "wswhiteboard/assets/ws-view") {
				guardCSS = wsViewCSS
			} else if dashboardCoreSet[path] {
				guardCSS = dashboardCoreCSS
			} else if pageStreamSet[path] {
				guardCSS = pageStreamCSS
			}
			if err := checkMotionCSSGuards(guardCSS, central, rule.selector); err != nil {
				t.Errorf("%s: %v", key, err)
			}
		}
	}
	for key := range allowed {
		t.Errorf("stale infinite animation allowance: %s", key)
	}
	for _, path := range []string{"wsdashboard/assets/dashboard-user-alert.css", "wswhiteboard/assets/page-stream-paired.css", "wsdashboard/assets/login-gate.css", "wsdashboard/assets/dashboard-companion-rig-studio.css"} {
		css := sheets[path]
		for _, guard := range []string{":is([hidden], [hidden] *)", ":is([hidden], [hidden] *)::before", ":is([hidden], [hidden] *)::after { animation: none !important; }"} {
			if !strings.Contains(css, guard) {
				t.Errorf("%s: missing hidden subtree guard %s", path, guard)
			}
		}
	}
}

// Keep nesting information: a selector elsewhere in a sheet is not proof that
// its reduced-motion rule actually suppresses that selector's animation.
type motionCSSRule struct {
	selector, body    string
	reduced, keyframe bool
}

func stripMotionCSSComments(css string) string {
	return regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
}

func motionCSSRules(css string) []motionCSSRule {
	type scope struct {
		prelude string
		start   int
		nested  bool
	}
	var stack []scope
	var rules []motionCSSRule
	mark, quote := 0, byte(0)
	for i := 0; i < len(css); i++ {
		c := css[i]
		if quote != 0 {
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		switch c {
		case '{':
			if len(stack) > 0 {
				stack[len(stack)-1].nested = true
			}
			stack = append(stack, scope{prelude: strings.Join(strings.Fields(css[mark:i]), " "), start: i + 1})
			mark = i + 1
		case '}':
			if len(stack) == 0 {
				continue
			}
			leaf := stack[len(stack)-1]
			if !leaf.nested {
				rule := motionCSSRule{selector: leaf.prelude, body: css[leaf.start:i]}
				for _, parent := range stack {
					rule.reduced = rule.reduced || strings.Contains(parent.prelude, "prefers-reduced-motion: reduce")
					rule.keyframe = rule.keyframe || strings.Contains(parent.prelude, "keyframes")
				}
				rules = append(rules, rule)
			}
			stack = stack[:len(stack)-1]
			mark = i + 1
		}
	}
	return rules
}

func splitMotionSelectors(selector string) []string {
	var parts []string
	start, depth := 0, 0
	for i, c := range selector {
		switch c {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(selector[start:i]))
				start = i + 1
			}
		}
	}
	return append(parts, strings.TrimSpace(selector[start:]))
}

func checkMotionCSSGuards(css, central, selector string) error {
	targets := splitMotionSelectors(selector)
	covers := func(source string, reduced bool) bool {
		for _, target := range targets {
			found := false
			for _, rule := range motionCSSRules(source) {
				if rule.keyframe || (reduced && !rule.reduced) || (!reduced && !strings.Contains(rule.selector, ":root[data-animation-paused]")) {
					continue
				}
				body := strings.Join(strings.Fields(rule.body), " ")
				valid := strings.Contains(body, "animation-play-state: paused") || (reduced && strings.Contains(body, "animation: none !important"))
				if reduced && strings.Contains(body, "animation-play-state: paused") && !strings.Contains(body, "animation-play-state: paused !important") {
					valid = false
				}
				normalized := regexp.MustCompile(`\[class~="([^"]+)"\]`).ReplaceAllString(rule.selector, ".$1")
				// The shared page sheet explicitly covers all elements and both pseudos.
				universal := strings.Contains(normalized, ":root[data-animation-paused] *")
				if valid && (universal || strings.Contains(normalized, target)) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	if !covers(css, true) {
		return fmt.Errorf("missing reduced-motion guard for %s", selector)
	}
	if !covers(css+"\n"+central, false) {
		return fmt.Errorf("missing :root[data-animation-paused] guard for %s", selector)
	}
	return nil
}

func checkMotionTimingOverride(body string) error {
	for _, match := range regexp.MustCompile(`(?:^|;)\s*animation-timing-function:\s*([^;]+)`).FindAllStringSubmatch(body, -1) {
		if !discreteMotionTiming(match[1]) {
			return fmt.Errorf("continuous animation-timing-function override: %s", match[1])
		}
	}
	return nil
}

func discreteMotionTiming(value string) bool {
	return regexp.MustCompile(`(?:steps\(\d+(?:,\s*(?:end|start|jump-end|jump-start))?\)|step-end)`).MatchString(value) &&
		!regexp.MustCompile(`\b(?:linear|ease(?:-in(?:-out)?|-out)?)\b|cubic-bezier`).MatchString(value)
}

// This helper is exercised with synthetic regressions as well as every shipped
// sheet. Combine declarations so splitting the size and mask across rules cannot
// resurrect the old per-node 64px compositor layer.
func checkRetiredMotionCSS(css string) error {
	css = stripMotionCSSComments(css)
	if retired := regexp.MustCompile(`\b(?:hud-spin|xh-spin|hbspin|sbn-breathe-soft|board-pill-sway|ws-led-blink|ws-led-dim|rs-save-led)\b`).FindString(css); retired != "" {
		return fmt.Errorf("retired animation %s", retired)
	}
	for _, host := range []string{".hud-ring", ".xring", ".hbr"} {
		var bodies string
		for _, rule := range motionCSSRules(css) {
			if strings.Contains(rule.selector, host) && regexp.MustCompile(`::?before`).MatchString(rule.selector) {
				bodies += rule.body
			}
		}
		if (strings.Contains(bodies, "conic-gradient") && regexp.MustCompile(`\b64px\b`).MatchString(bodies)) ||
			regexp.MustCompile(`(?:mask[^;]*:\s*[^;]*(?:xor|exclude))`).MatchString(bodies) {
			return fmt.Errorf("legacy conic/XOR ring layer on %s", host)
		}
	}
	return nil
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
	voice := strings.Contains(selector, ".cvox") || strings.Contains(selector, "[data-voice-span") || strings.Contains(selector, ".bpc-mic") || strings.Contains(selector, ".bpc-voice-pill")
	activeVoice := strings.Contains(selector, `[data-state="recording"]`) || strings.Contains(selector, `[data-state="transcribing"]`) || strings.Contains(selector, `[data-voice-span="listening"]`)
	activeVoice = (activeVoice || strings.Contains(selector, "refining")) && !strings.Contains(selector, "idle") && !strings.Contains(selector, "saturated")
	for _, part := range splitMotionSelectors(selector) {
		isVoicePart := strings.Contains(part, ".cvox") || strings.Contains(part, "[data-voice-span") || strings.Contains(part, ".bpc-mic") || strings.Contains(part, ".bpc-voice-pill")
		if isVoicePart && !(strings.Contains(part, `[data-state="recording"]`) || strings.Contains(part, `[data-state="transcribing"]`) || strings.Contains(part, `[data-voice-span="listening"]`) || strings.Contains(part, `[data-voice-span="refining"]`) || strings.Contains(part, `[data-state="refining"]`)) {
			activeVoice = false
		}
	}
	if voice && !activeVoice {
		return fmt.Errorf("%s: voice animation requires recording, transcribing or listening", key)
	}
	if !discreteMotionTiming(value[1]) {
		return fmt.Errorf("%s: indicator must use discrete timing", key)
	}
	if err := checkMotionTimingOverride(body); err != nil {
		return err
	}

	return nil
}

func TestCSSInfiniteAnimationBudgetRejectsRegressions(t *testing.T) {
	t.Run("legacy layers and retired keyframes", rejectLegacyMotionLayers)
	t.Run("missing pause and reduced guards", rejectMissingMotionGuards)
	for _, tc := range []struct {
		name, selector, body, allowed string
		valid                         bool
	}{
		{"ambient pulse", ".ambient", "animation: pulse 1s infinite;", "", false},
		{"unstepped spinner", ".busy", "animation: spin 1s linear infinite;", "spin", false},
		{"linear ring", ".ws-ring-head", "animation: ws-ring-chase 1s linear infinite;", "ws-ring-chase", false},
		{"bezier ring", ".ws-ring-tail", "animation: ws-ring-chase 1s cubic-bezier(0,0,1,1) infinite;", "ws-ring-chase", false},
		{"timing override", ".spin", "animation: ws-step-rot 1s steps(6) infinite; animation-timing-function: ease-in;", "ws-step-rot", false},
		{"rail sbn", ".rail .sbn", "animation: breathe 1s step-end infinite;", "", false},
		{"rail ebn", ".rail .ebn", "animation: breathe 1s step-end infinite;", "", false},
		{"attention", ".rs.attn", "animation: breathe 1s step-end infinite;", "", false},
		{"saturated voice", `.cvox[data-state="saturated"]::after`, "animation: ws-led-blink var(--T4) step-end infinite;", "ws-led-blink", false},
		{"idle span", `[data-voice-span="idle"]::before`, "animation: ws-led-blink var(--T4) step-end infinite;", "ws-led-blink", false},
		{"mixed voice", `.cvox[data-state="recording"]::after, .cvox[data-state="idle"]::after`, "animation: ws-led-blink var(--T4) step-end infinite;", "ws-led-blink", false},
		{"listening voice", `[data-voice-span="listening"]::before`, "animation: ws-led-blink var(--T4) step-end infinite;", "ws-led-blink", true},
		{"idle voice", `.cvox[data-state="idle"]::after`, "animation: cvox-ring 1s step-end infinite;", "cvox-ring", false},
		{"idle bpc voice", `.bpc-mic[data-state="idle"]::after`, "animation: ws-led-blink var(--T4) step-end infinite;", "ws-led-blink", false},
		{"unstepped bpc voice", `.bpc-mic[data-state="recording"]::after`, "animation: bpc-mic-ring 1s ease-out infinite;", "bpc-mic-ring", false},
		{"stepped spinner", ".busy", "animation: spin 1s steps(6,end) infinite;", "spin", true},
		{"recording voice", `.cvox[data-state="recording"]::after`, "animation: cvox-ring var(--T4) step-end infinite;", "cvox-ring", true},
		{"recording bpc voice", `.bpc-mic[data-state="recording"]::after`, "animation: ws-led-blink var(--T4) step-end infinite;", "ws-led-blink", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allowed := map[string]string{
				// Owner-approved active alarm attention cue; removed on dismissal.
				"wsdashboard/assets/dashboard-user-alert.css|.d-ualert-alarm .d-ualert-badge::before": "d-ualert-pulse"}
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

func rejectLegacyMotionLayers(t *testing.T) {
	for _, host := range []string{".hud-ring", ".xring", ".hbr"} {
		for _, body := range []string{
			"width: 64px; height: 64px; background: conic-gradient(red, blue);",
			"-webkit-mask-composite: xor;",
			"mask-composite: exclude;",
		} {
			t.Run(host+body, func(t *testing.T) {
				if err := checkRetiredMotionCSS(host + "::before {" + body + "}"); err == nil {
					t.Fatal("accepted legacy ring layer")
				}
			})
		}
	}
	for _, name := range []string{"hud-spin", "xh-spin", "hbspin", "sbn-breathe-soft", "board-pill-sway"} {
		if err := checkRetiredMotionCSS("@keyframes " + name + " { to { transform: rotate(1turn); } }"); err == nil {
			t.Errorf("accepted retired %s", name)
		}
	}
	if err := checkRetiredMotionCSS(".hud-ring::before { width: 64px; } .hud-ring::before { background: conic-gradient(red,blue); }"); err == nil {
		t.Error("accepted split legacy layer")
	}
	if err := checkRetiredMotionCSS(".hud-ring { width: 24px; } .ws-ring-head { animation: ws-ring-chase 1s steps(8) infinite; }"); err != nil {
		t.Fatal(err)
	}
}

func rejectMissingMotionGuards(t *testing.T) {
	active := ".spin { animation: ws-step-rot 1s steps(6) infinite; }"
	pause := ":root[data-animation-paused] .spin { animation-play-state: paused !important; }"
	reduce := "@media (prefers-reduced-motion: reduce) { .spin { animation-play-state: paused !important; } }"
	for _, tc := range []struct {
		name, css, central string
		valid              bool
	}{
		{"both guards", active + pause + reduce, "", true},
		{"central pause", active + reduce, pause, true},
		{"missing pause", active + reduce, "", false},
		{"missing reduce", active + pause, "", false},
		{"wrong reduced selector", active + pause + strings.ReplaceAll(reduce, ".spin", ".other"), "", false},
		{"guard outside media", active + pause + ".spin { animation-play-state: paused !important; } @media (prefers-reduced-motion: reduce) { .other { color: red; } }", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkMotionCSSGuards(tc.css, tc.central, ".spin")
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
		})
	}
	for _, timing := range []string{"linear", "ease", "ease-in", "ease-out", "ease-in-out", "cubic-bezier(0,0,1,1)"} {
		if err := checkMotionTimingOverride("animation-timing-function: " + timing + ";"); err == nil {
			t.Errorf("accepted override %s", timing)
		}
	}
}
