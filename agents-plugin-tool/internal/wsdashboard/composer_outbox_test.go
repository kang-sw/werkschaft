package wsdashboard

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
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
