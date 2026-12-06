package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestAccountBootstrapOptionsAndSecretRedaction(t *testing.T) {
	const secret = "fixture-bootstrap-never-in-help"
	getenv := func(k string) string {
		if k == "ACCOUNT_BOOTSTRAP_TOKEN" {
			return secret
		}
		return ""
	}
	o, err := parseOptions(nil, getenv, &bytes.Buffer{})
	if err != nil || o.bootstrapToken != secret || o.token != "" {
		t.Fatalf("bootstrap-only configuration: %v", err)
	}
	o, err = parseOptions([]string{"-account-bootstrap-token", "override"}, getenv, &bytes.Buffer{})
	if err != nil || o.bootstrapToken != "override" {
		t.Fatalf("flag override: %v", err)
	}
	for _, args := range [][]string{{"-help"}, {"-unknown"}, {"-max-envelope-bytes", "bad"}, {"extra"}} {
		var output bytes.Buffer
		_, err := parseOptions(args, getenv, &output)
		if err == nil {
			t.Fatal("expected parse failure")
		}
		if strings.Contains(output.String(), secret) || strings.Contains(err.Error(), secret) {
			t.Fatal("bootstrap secret leaked")
		}
	}
}
