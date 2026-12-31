package mcp

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// prepareSession is one session shape the prepare palette is built for.
type prepareSession struct {
	mode   wsflowmode.ModeID
	worker bool
	// extras turns on every optional manual block: whiteboard, tracker, and
	// tier routing guidance.
	extras bool
}

func (c prepareSession) String() string {
	return fmt.Sprintf("%s/worker=%t/extras=%t", c.mode, c.worker, c.extras)
}

func prepareSessions() []prepareSession {
	var out []prepareSession
	for _, mode := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
		for _, worker := range []bool{false, true} {
			for _, extras := range []bool{false, true} {
				out = append(out, prepareSession{mode: mode, worker: worker, extras: extras})
			}
		}
	}
	return out
}

// open starts an isolated server and returns the session's key.
func (c prepareSession) open(t *testing.T) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	initGit(t, root)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", WorkflowMode: c.mode, Env: parallelMailboxEnv(t)})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))
	knob := "off"
	if c.extras {
		knob = "on"
		setPrepareConfig(t, s, key, wsconfig.ItemAgentTierRoutingGuidance, "Prefer small for lookups.")
	}
	setPrepareConfig(t, s, key, wsconfig.ItemWorkflowWhiteboardEnabled, knob)
	setPrepareConfig(t, s, key, wsconfig.ItemWorkflowTrackerEnabled, knob)
	if c.worker {
		worker, err := s.sessions.mint(root, roleDelegate, key)
		if err != nil {
			t.Fatal(err)
		}
		key = worker
	}
	return s, key
}

func setPrepareConfig(t *testing.T, s *Server, key, item, value string) {
	t.Helper()
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	if err := resolver.Set(item, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatalf("set %s: %v", item, err)
	}
}

func mustPreparePalette(t *testing.T, s *Server, key string) *PreparePalette {
	t.Helper()
	p, err := s.buildPreparePalette(key)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// partText is the full text of one rendered part.
func (p *PreparePalette) partText(id string) string { return p.Parts[id].Text }

func stripPreparePartMarkers(body string) string {
	var b strings.Builder
	for _, line := range strings.SplitAfter(body, "\n") {
		if !isPreparePartMarker(line) {
			b.WriteString(line)
		}
	}
	return b.String()
}

// TestPrepareCollectorKeepsManualBytes: a collected manual without its marker
// lines is the plain manual byte for byte, and the parts hold all its text.
func TestPrepareCollectorKeepsManualBytes(t *testing.T) {
	t.Parallel()
	for _, c := range prepareSessions() {
		if c.worker {
			continue
		}
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			s, key := c.open(t)
			entry, _ := s.lookupSession(key)
			root, err := s.resolveRsrcRoot("")
			if err != nil {
				t.Fatal(err)
			}
			render := func(parts *preparePartCollector) string {
				resolver := s.sessionResolver(key, builtinConfigDefaults())
				body, skeptical, err := s.renderManualBody(parts, root, key, true, s.sessionConfigOptions(key), &resolver)
				if err != nil {
					t.Fatal(err)
				}
				body, err = s.finishManualBody(body, key, entry.root, s.rootIsPlain(entry.root), skeptical, nil)
				if err != nil {
					t.Fatal(err)
				}
				return body
			}
			plain, collected := render(nil), render(&preparePartCollector{})
			if strings.Contains(plain, "\x00") {
				t.Fatal("plain manual carries a part marker")
			}
			if got := stripPreparePartMarkers(collected); got != plain {
				t.Fatalf("collected manual differs from the plain one: %d bytes, want %d", len(got), len(plain))
			}
			var joined strings.Builder
			for _, part := range splitCollectedParts(workflowManualPlaybookName, collected) {
				joined.WriteString(part.text)
			}
			noBreaks := strings.NewReplacer("\n", "")
			if noBreaks.Replace(joined.String()) != noBreaks.Replace(plain) {
				t.Fatal("parts do not hold the whole manual")
			}

			// The palette serves the text workflow_manual returns, minus the key.
			manual := toolText(t, keyedCall(t, s, 2, key, "workflow_manual", nil))
			p := mustPreparePalette(t, s, key)
			for id, text := range p.manualTexts() {
				if !strings.Contains(manual, text) {
					t.Errorf("workflow_manual does not contain part %s verbatim", id)
				}
			}
			if len(p.manualTexts()) < 10 {
				t.Fatalf("manual parts = %d", len(p.manualTexts()))
			}
			if _, ok := p.Parts[tierRoutingPartID]; ok != c.extras {
				t.Errorf("tier routing part present = %t, want %t", ok, c.extras)
			}
		})
	}
}

// manualTexts maps each workflow manual part to its text.
func (p *PreparePalette) manualTexts() map[string]string {
	out := map[string]string{}
	for _, id := range p.PartOrder {
		if !strings.Contains(id, "#") {
			out[id] = p.partText(id)
		}
	}
	return out
}

// TestPreparePlaybookSectionsAreVerbatim: playbook sections hold the text
// playbook.read returns, in order.
func TestPreparePlaybookSectionsAreVerbatim(t *testing.T) {
	t.Parallel()
	s, key := prepareSession{mode: wsflowmode.ModeWSFlow, worker: true}.open(t)
	p := mustPreparePalette(t, s, key)
	for _, name := range []string{"ticket-worker", "ticket-handler", "review-handler", "ops-runner"} {
		body := toolText(t, keyedCall(t, s, 2, key, "playbook.read", map[string]any{"name": name}))
		rest, sections := body, 0
		var last string
		for _, id := range p.PartOrder {
			if !strings.HasPrefix(id, name+"#") || id == last {
				continue
			}
			last = id
			_, after, ok := strings.Cut(rest, p.partText(id))
			if !ok {
				t.Fatalf("%s is not in playbook.read(%s) in order", id, name)
			}
			rest = after
			sections++
		}
		if sections < 2 {
			t.Errorf("%s has %d sections", name, sections)
		}
	}
}

func TestPrepareSplitPlaybookSections(t *testing.T) {
	t.Parallel()
	body := "intro\n\n# Title\n\ntext\n\n## Step One: go!\n```text\n## not a heading\n```\n#### deep\n\n## Step one go\nlast\n"
	var ids []string
	var texts []string
	for _, part := range splitPlaybookSections("pb", body) {
		ids = append(ids, part.id)
		texts = append(texts, part.text)
	}
	if want := []string{"pb#preamble", "pb#title", "pb#step-one-go", "pb#step-one-go-2"}; !slices.Equal(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	if want := "## Step One: go!\n```text\n## not a heading\n```\n#### deep"; texts[2] != want {
		t.Fatalf("fenced section = %q", texts[2])
	}
}

func TestPreparePartsRetainWholeText(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("한글🙂a", 3000) + "\n````\nlast\n"
	p := prepareTestPalette(0, 0)
	p.addPart("big", text)
	p.addPart("big", "ignored duplicate")
	if len(p.Parts) != 1 || !p.hasRule("big") || p.hasRule("big.1") || p.partText("big") != text {
		t.Fatal("whole part changed or split")
	}
	part := p.Parts["big"]
	if part.Hash != prepareContentHash(text) || part.ByteLen != len(text) {
		t.Fatal("part metadata changed")
	}
}

func TestPrepareAllRenderedPartsDeliverVerbatim(t *testing.T) {
	t.Parallel()
	for _, c := range prepareSessions() {
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			s, key := c.open(t)
			p := mustPreparePalette(t, s, key)
			if len(p.Parts) == 0 || len(p.PartOrder) != len(p.Parts) {
				t.Fatalf("parts = %d, order = %d", len(p.Parts), len(p.PartOrder))
			}
			for _, id := range p.PartOrder {
				part := p.Parts[id]
				if part.ByteLen != len(part.Text) || strings.TrimSpace(part.Text) == "" {
					t.Errorf("%s: ByteLen %d, text %d bytes", id, part.ByteLen, len(part.Text))
				}
				if strings.Contains(part.Text, "\x00") || strings.Contains(part.Text, key) {
					t.Errorf("%s carries a part marker or the session key", id)
				}
				ledger := newPrepareLedger(0, "")
				resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: prepareAllow([]string{id}, nil)})
				if len(resp.RulesVerbatim) != 1 || resp.RulesVerbatim[0].ID != id || resp.RulesVerbatim[0].Text != part.Text {
					t.Fatalf("%s was not delivered verbatim", id)
				}
			}
		})
	}
}
