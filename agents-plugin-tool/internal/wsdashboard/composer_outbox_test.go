package wsdashboard

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

// TestComposerHeldActsTemplate pins the live composer's heldacts template
// the outbox clones its buttons from: the held bubble's own steer and cancel
// markup, with an empty id for the client to fill.
func TestComposerHeldActsTemplate(t *testing.T) {
	f := startPageFixture(t)
	code, live := get(t, f.base+"/s/livesession?frame=1")
	if code != http.StatusOK {
		t.Fatalf("GET /s/livesession = %d", code)
	}
	m := regexp.MustCompile(`<template id="heldacts">(.*?)</template>`).FindStringSubmatch(live)
	if m == nil {
		t.Fatal("live composer has no heldacts template")
	}
	for _, want := range []string{`<button class="btn mini hsteer" data-steer=""`, `<button class="btn mini hcancel" data-cancel=""`} {
		if !strings.Contains(m[1], want) {
			t.Errorf("heldacts template lacks %s:\n%s", want, m[1])
		}
	}
}

func TestComposerHeldActsSteerCapability(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		f := startPageFixture(t, func(o *DaemonOptions) {
			o.Agents = bootstrapMetaHost{AgentHost: stubAgentHost{}, meta: AgentSessionMeta{CanSteer: &allowed}, found: true}
		})
		code, page := getLang(t, f.base+"/s/livesession?frame=1", "ko", "")
		if code != http.StatusOK {
			t.Fatalf("page = %d", code)
		}
		m := regexp.MustCompile(`<template id="heldacts">(.*?)</template>`).FindStringSubmatch(page)
		if m == nil {
			t.Fatal("missing heldacts")
		}
		label, title := wsi18n.Table("ko")["held.held"], wsi18n.Table("ko")["held.held.title"]
		if strings.TrimSpace(label) == "" || strings.TrimSpace(title) == "" {
			t.Fatal("held translations must be nonempty")
		}
		want := `<span class="heldtag" title="` + html.EscapeString(title) + `">` + html.EscapeString(label) + `</span>`
		if !strings.Contains(m[1], want) {
			t.Fatalf("allowed=%v missing localized held tag %s in %s", allowed, want, m[1])
		}
		if strings.Contains(m[1], `class="heldtag steertag"`) != allowed {
			t.Fatalf("allowed=%v steer tag mismatch: %s", allowed, m[1])
		}
		if strings.Contains(m[1], `data-steer=`) != allowed || !strings.Contains(m[1], `data-cancel=`) {
			t.Fatalf("allowed=%v heldacts=%s", allowed, m[1])
		}
	}
}
