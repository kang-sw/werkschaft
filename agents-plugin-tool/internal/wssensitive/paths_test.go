package wssensitive

import (
	"slices"
	"testing"
)

func TestHomeRelativeCoversGitForgeCLIs(t *testing.T) {
	got := HomeRelative()
	for _, want := range []string{".config/gh", ".config/glab-cli"} {
		if !slices.Contains(got, want) {
			t.Fatalf("HomeRelative() lacks %q", want)
		}
	}
}

func TestHomeRelativeReturnsFreshCopy(t *testing.T) {
	first := HomeRelative()
	first[0] = "mutated"
	if second := HomeRelative(); second[0] == "mutated" {
		t.Fatal("HomeRelative() shares its backing array between calls")
	}
}
