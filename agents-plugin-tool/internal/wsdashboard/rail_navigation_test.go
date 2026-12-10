package wsdashboard

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

func TestRailHomeButtonLocalized(t *testing.T) {
	f := startPageFixture(t)
	for _, lang := range wsi18n.Languages() {
		for _, path := range []string{"/", "/s/livesession"} {
			code, html := getLang(t, f.base+path, lang.Code, "")
			if code != http.StatusOK {
				t.Fatalf("%s %s = %d", lang.Code, path, code)
			}
			label := wsi18n.T(lang.Code, "rail.home")
			homeBtn := `<button type="button" class="bot-btn rail-home" title="` + label + `" aria-label="` + label + `"><svg class="i li" aria-hidden="true"><use href="#l-house"/></svg><span class="bot-lbl">` + label + `</span></button>`
			if !strings.Contains(html, homeBtn) || !strings.Contains(html, `id="l-house"`) {
				t.Errorf("%s %s lacks the translated Home button or its existing house sprite", lang.Code, path)
			}
			// Shell-framed pages place Home, global settings, and #gear in the
			// bottom-left bar, #talert in bottom-center, and .usage-toggle in
			// bottom-right, retiring .rfoot from the rail and .tcen from .top.
			botIdx := strings.Index(html, `<footer class="shell-bottom" id="shell-bottom"`)
			if botIdx < 0 {
				t.Fatalf("%s %s lacks #shell-bottom", lang.Code, path)
			}
			bot := html[botIdx:]
			if end := strings.Index(bot, `</footer>`); end >= 0 {
				bot = bot[:end]
			}
			homePos := strings.Index(bot, homeBtn)
			memoLabel := wsi18n.T(lang.Code, "rail.memo")
			memoPos := strings.Index(bot, `class="bot-btn memo-count" id="memo-trigger" title="`+memoLabel+`"`)
			cfgPos := strings.Index(bot, `class="bot-btn r-config-global"`)
			gearPos := strings.Index(bot, `class="bot-btn settings-toggle" id="gear"`)
			if homePos < 0 || memoPos < 0 || cfgPos < 0 || gearPos < 0 || !(homePos < memoPos && memoPos < cfgPos && cfgPos < gearPos) {
				t.Errorf("%s %s: bottom-left bar order must be Home, Memo, global settings, then #gear: %s", lang.Code, path, bot)
			}
			if !strings.Contains(bot, `<div class="bot-center" id="slot-bot-center"><span class="talert" id="talert" hidden></span></div>`) {
				t.Errorf("%s %s: bottom-center lacks #talert slot: %s", lang.Code, path, bot)
			}
			if !strings.Contains(bot, `<div class="bot-right" id="slot-bot-right"><button type="button" class="usage-toggle"`) {
				t.Errorf("%s %s: bottom-right lacks .usage-toggle: %s", lang.Code, path, bot)
			}
			top := html[strings.Index(html, `<div class="top`):]
			top = top[:strings.Index(top, `<div class="dbody">`)]
			if strings.Contains(top, `usage-toggle`) || strings.Contains(top, `id="talert"`) {
				t.Errorf("%s %s: shell topbar must no longer contain usage-toggle or #talert: %s", lang.Code, path, top)
			}
			if strings.Contains(html, `<div class="rfoot">`) {
				t.Errorf("%s %s: shell-framed rail must retire .rfoot", lang.Code, path)
			}
		}
	}
}
