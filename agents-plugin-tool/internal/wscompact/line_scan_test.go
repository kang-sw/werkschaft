package wscompact

import (
	"math/rand"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// Every lineScan returns exactly what its original ^-anchored regex's
// FindAllStringSubmatchIndex returns, over generated payloads mixing complete,
// broken, mid-line, adjacent and nested candidates.
func TestLineScanMatchesAnchoredRegex(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		scan lineScan
		re   *regexp.Regexp
	}{
		{"mail", mailBlockScan, mailBlockRE},
		{"wake", wakeBlockScan, wakeBlockRE},
		{"recent", recentEntryScan, recentEntryRE},
		{"envelope", envelopeScan, envelopeRE},
	}
	for i, tag := range protectedTags {
		cases = append(cases, struct {
			name string
			scan lineScan
			re   *regexp.Regexp
		}{tag, protectedTagScans[i], regexp.MustCompile(`(?ms)^` + protectedTagPattern(tag))})
	}
	fragments := []string{
		"\n", "x", " ", "text ", "<mail peer=\"a\">\n", "<mail>\n", "<mailx>\n", "\n</mail>", "</mail>\n",
		"<wake cause=\"mail\" mail-id=\"m1\">\n", "\n</wake>", "<wake>", "mail from id:a (label):\n",
		"(2026-12-13T00:00Z) mail from id:b:\n", "mail from x: [body-sha=" + strings.Repeat("a", 64) + "]\n",
		"say mail from ", "- id=k from=p at=t\n", "  body line\n", "- id=k from=p at=t body-sha=" + strings.Repeat("b", 64) + "\n",
		"<dialog>\n", "</dialog>", "\n</dialog>\n", "<dialogs>", "<task id=\"1\">", "\n</task>", "<session-state>\n",
		"</session-state>\n", "<tool-catalog hash=\"h\">\n", "</tool-catalog>", "<transcript>", "</transcript>\n",
		"<lead-summary>", "</lead-summary>", "<worker-summary>", "</worker-summary>", "<rereads>", "</rereads>",
		"<failed-tools>", "</failed-tools>",
	}
	rng := rand.New(rand.NewSource(2884))
	for n := 0; n < 3000; n++ {
		var b strings.Builder
		for k := rng.Intn(24); k >= 0; k-- {
			b.WriteString(fragments[rng.Intn(len(fragments))])
		}
		payload := b.String()
		for _, tc := range cases {
			want := tc.re.FindAllStringSubmatchIndex(payload, -1)
			if got := tc.scan.findAll(payload); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: payload %q\n got %v\nwant %v", tc.name, payload, got, want)
			}
		}
	}
}

// A large candidate-free payload costs the scanner one literal search, not an
// NFA walk: projecting a restore whose checkpoint carries a 1 MiB hint must
// not multiply regex passes over the hint.
func TestLineScanSkipsCandidateFreeText(t *testing.T) {
	t.Parallel()
	payload := "<task>\nT\n</task>\n<hint>\n" + strings.Repeat("o", 1<<20) + "\n</hint>\n"
	for i, scan := range protectedTagScans {
		got := scan.findAll(payload)
		if protectedTags[i] == "task" {
			if len(got) != 1 || payload[got[0][0]:got[0][1]] != "<task>\nT\n</task>" {
				t.Fatalf("task block = %v", got)
			}
		} else if got != nil {
			t.Fatalf("%s: unexpected %v", protectedTags[i], got)
		}
	}
	if got := new(MailProjection).Project(payload); got != payload {
		t.Fatal("projection changed a payload without mail")
	}
}
