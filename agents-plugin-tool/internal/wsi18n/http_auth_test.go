package wsi18n

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// httpAuthKeys is every HTTP auth UI key: the store, modal, and request
// panels, the controls' curl slots, the settings section, and the sign-in
// callback page. English decides the set, so a new key joins by itself.
func httpAuthKeys(t *testing.T) []string {
	t.Helper()
	var keys []string
	for k := range Table(Default) {
		if strings.HasPrefix(k, "js.http_auth.") || strings.HasPrefix(k, "http_auth.") ||
			strings.HasPrefix(k, "js.controls.curl_") ||
			strings.HasPrefix(k, "js.settings.") && strings.HasSuffix(k, ".http_auth") {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, want := range []string{
		"js.http_auth.modal.save", "js.http_auth.store.add", "js.http_auth.requests.title",
		"js.controls.curl_slots", "js.settings.section.http_auth", "js.settings.section_note.http_auth",
		"js.settings.search.panel.http_auth", "http_auth.callback.title",
	} {
		if !slices.Contains(keys, want) {
			t.Fatalf("HTTP auth key set lacks %q", want)
		}
	}
	return keys
}

// httpAuthLiterals are the parts of an HTTP auth text a reader must meet
// unchanged: schemes, header forms, tool, protocol, and product names.
var httpAuthLiterals = regexp.MustCompile(`https?://(?:<alias>/…)?|ws/curl|GitHub(?:\.com)?|GitLab|OpenRouter|Werkschaft|` +
	`AES-256-GCM|X-Api-Key|Authorization|Bearer|Basic|OAuth2?|PKCE|DNS|LLM|\?key=|"slot"`)

// Each locale's own table (Table has no English fallback) holds every HTTP
// auth text, translated, with its literals kept. A text of four or more words
// that equals the English one was copied, not translated; shorter ones may be
// product names or cognates.
func TestHTTPAuthKeysInEveryLocale(t *testing.T) {
	langs := Languages()
	if len(langs) != 11 {
		t.Fatalf("Languages() = %d locales, want 11", len(langs))
	}
	en, keys := Table(Default), httpAuthKeys(t)
	for _, lang := range langs {
		table := Table(lang.Code)
		for _, k := range keys {
			v := table[k]
			if strings.TrimSpace(v) == "" {
				t.Errorf("%s: key %q is missing or empty in its own table", lang.Code, k)
				continue
			}
			for _, literal := range httpAuthLiterals.FindAllString(en[k], -1) {
				if !strings.Contains(v, literal) {
					t.Errorf("%s: key %q lost the literal %q: %q", lang.Code, k, literal, v)
				}
			}
			if lang.Code != Default && v == en[k] && len(strings.Fields(v)) >= 4 {
				t.Errorf("%s: key %q is untranslated (%q)", lang.Code, k, v)
			}
		}
	}
}

// The texts the owner decides on (why GitHub.com device sign-in is off and
// what to use instead, the plaintext and secret-redirect warnings, the grant
// and visibility consequences, and single-use approval and delegation
// choices) are never left in English, and the disabled hint keeps saying more
// than the bare "not configured" error.
func TestHTTPAuthHintsAndWarningsInEveryLocale(t *testing.T) {
	const hint = "js.http_auth.modal.forge.github_unconfigured"
	keys := []string{
		hint,
		"js.http_auth.modal.err.github_oauth_app_unconfigured",
		"js.http_auth.modal.field.query_note",
		"js.http_auth.modal.mut.body",
		"js.http_auth.modal.mut.reuse_check",
		"js.http_auth.modal.optin.body",
		"js.http_auth.modal.optin.check",
		"js.http_auth.modal.trust_footer",
		"js.http_auth.modal.vis.lead_shared_warn",
		"js.http_auth.modal.vis.grant",
		"js.http_auth.modal.done.grant_failed",
		"js.controls.curl_collision_fix",
		"js.controls.curl_new_slots",
		"js.http_auth.approval.title",
		"js.http_auth.approval.hint",
		"js.http_auth.approval.label",
		"js.http_auth.approval.allow",
		"js.http_auth.approval.deny",
		"js.http_auth.approval.failed",
		"js.http_auth.delegation.label",
		"js.http_auth.delegation.help",
		"js.http_auth.delegation.failed",
		"js.http_auth.delegation.unavailable",
	}
	en := Table(Default)
	for _, lang := range Languages() {
		table := Table(lang.Code)
		for _, k := range keys {
			v := strings.TrimSpace(table[k])
			if v == "" || lang.Code != Default && v == en[k] {
				t.Errorf("%s: key %q is missing or untranslated (%q)", lang.Code, k, v)
			}
		}
		pat, off := table["js.http_auth.modal.forge.pat"], table["js.http_auth.modal.err.github_oauth_app_unconfigured"]
		if pat == "" || table[hint] == off || len(table[hint]) <= len(off) {
			t.Errorf("%s: disabled hint %q offers no alternative to %q", lang.Code, table[hint], off)
		}
	}
}
