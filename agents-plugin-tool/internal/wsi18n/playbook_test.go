package wsi18n

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestPlaybookDescriptions(t *testing.T) {
	roles, err := wsrsrc.TierRoles(os.DirFS("../../../agents-plugin-wsflow/rsrc"))
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 28 {
		t.Fatalf("roles = %d, want 28", len(roles))
	}
	en, ko := Table("en"), Table("ko")
	expected := map[string]bool{}
	for _, role := range roles {
		key := "js.tiers.playbook." + role.Role + ".description"
		expected[key] = true
		if role.Description == "" || en[key] != role.Description {
			t.Errorf("%s: English locale %q differs from metadata %q", key, en[key], role.Description)
		}
		if strings.TrimSpace(ko[key]) == "" || ko[key] == en[key] {
			t.Errorf("%s: Korean translation missing", key)
		}
	}
	for key := range en {
		if strings.HasPrefix(key, "js.tiers.playbook.") && strings.HasSuffix(key, ".description") && !expected[key] {
			t.Errorf("orphan playbook description key %s", key)
		}
	}
}
