package wsrsrc

import "testing"

func TestPlaybookMailboxDefaultsAndOptOut(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{"", true}, {"---\nkind: render\n---\n", true},
		{"---\nmailbox: true\n---\n", true}, {"---\nmailbox: false\n---\n", false},
	} {
		fm, _ := parseFrontmatter(tc.header + "Body\n")
		if got := metaFromFrontmatter(fm).Mailbox; got != tc.want {
			t.Errorf("%q: mailbox=%v, want %v", tc.header, got, tc.want)
		}
	}
}
