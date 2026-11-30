package wsdashboard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsusercmd"
)

// runBody posts /run for command id with the standard submission fields plus
// extra (the instance members under test).
func (f *usercmdFixture) runBody(id string, rev int64, sub string, extra map[string]any) (code int, body string, card composerCard) {
	req := map[string]any{"submission_id": sub, "revision": rev, "token": f.d.composer.token(), "source": wsusercmd.SourceUser}
	for k, v := range extra {
		req[k] = v
	}
	res := ucPost(f.d, "/s/livesession/user-commands/"+id+"/run", req)
	if res.Code == 200 || res.Code == 202 {
		_ = json.Unmarshal(res.Body.Bytes(), &card)
	}
	return res.Code, res.Body.String(), card
}

func (f *usercmdFixture) userCmd(t *testing.T, id string) wsusercmd.Command {
	t.Helper()
	for _, c := range f.list(t).Commands {
		if c.ID == id && c.Source == wsusercmd.SourceUser {
			return c
		}
	}
	t.Fatalf("user command %q is not listed", id)
	return wsusercmd.Command{}
}

func (f *usercmdFixture) newUserCmd(t *testing.T, id, line, prompt string) wsusercmd.Command {
	t.Helper()
	c, err := f.users.Create("livesession", wsusercmd.Input{ID: id, Label: "User " + id, Line: line, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestUserCommandRunTemplateIsUnchangedByTheInstanceMembers: a body without
// line, persist or prompt (what every older page sends) runs the saved
// template exactly as before, and the stored command stays as it was.
func TestUserCommandRunTemplateIsUnchangedByTheInstanceMembers(t *testing.T) {
	f := startUserCommandFixture(t)
	c := f.newUserCmd(t, "build", "make all", "keep this prompt")
	code, body, card := f.runBody("build", c.Revision, "tpl-run-0001", nil)
	if code != 202 || card.Command != "make all" || card.Persisted {
		t.Fatalf("template run: %d %s", code, body)
	}
	f.launches(t, 1)
	if got := f.svc.launches[0].Line; got != "make all" {
		t.Fatalf("launched %q, want the saved line", got)
	}
	if after := f.userCmd(t, "build"); after != c {
		t.Fatalf("template changed by a plain run: %+v -> %+v", c, after)
	}
}

// TestUserCommandRunInstanceLineLeavesTheTemplateUntouched: an instance line
// runs once without persist, and a prompt sent without persist is ignored.
func TestUserCommandRunInstanceLineLeavesTheTemplateUntouched(t *testing.T) {
	f := startUserCommandFixture(t)
	c := f.newUserCmd(t, "build", "make all", "saved prompt")
	code, body, card := f.runBody("build", c.Revision, "inst-run-0001", map[string]any{"line": "make all -j8", "prompt": "ignored without persist"})
	if code != 202 || card.Command != "make all -j8" || card.Persisted {
		t.Fatalf("instance run: %d %s", code, body)
	}
	f.launches(t, 1)
	if got := f.svc.launches[0].Line; got != "make all -j8" {
		t.Fatalf("launched %q, want the instance line", got)
	}
	if after := f.userCmd(t, "build"); after != c {
		t.Fatalf("instance run touched the template: %+v -> %+v", c, after)
	}
}

// TestUserCommandRunPersistWritesTheInstanceBack: persist writes the line (and
// the prompt, when sent) to the template once the run is admitted, bumps the
// revision, and the card says so; a retry never writes twice.
func TestUserCommandRunPersistWritesTheInstanceBack(t *testing.T) {
	f := startUserCommandFixture(t)
	c := f.newUserCmd(t, "build", "make all", "old prompt")
	extra := map[string]any{"line": "make all -j8", "prompt": "new prompt", "persist": true}
	code, body, card := f.runBody("build", c.Revision, "persist-run-001", extra)
	if code != 202 || !card.Persisted || card.Command != "make all -j8" {
		t.Fatalf("persist run: %d %s", code, body)
	}
	f.launches(t, 1)
	if got := f.svc.launches[0].Line; got != "make all -j8" {
		t.Fatalf("launched %q", got)
	}
	after := f.userCmd(t, "build")
	if after.Line != "make all -j8" || after.Prompt != "new prompt" || after.Revision == c.Revision || after.Label != c.Label {
		t.Fatalf("template after persist: %+v (was %+v)", after, c)
	}

	// A retry of the same submission maps to its card (persisted) without
	// running again or writing the template again.
	extra["retry"] = true
	code, body, card = f.runBody("build", c.Revision, "persist-run-001", extra)
	if code != 200 || !card.Persisted {
		t.Fatalf("retry: %d %s", code, body)
	}
	f.launches(t, 1)
	if again := f.userCmd(t, "build"); again != after {
		t.Fatalf("retry rewrote the template: %+v -> %+v", after, again)
	}

	// The same submission id with a different persist request is another command.
	code, _, _ = f.runBody("build", c.Revision, "persist-run-001", map[string]any{"line": "make all -j8"})
	if code != 409 {
		t.Fatalf("same id without persist = %d, want 409", code)
	}
}

// TestUserCommandRunPersistPromptOnlyAndNothingToWrite: persist with only a
// prompt saves the prompt and runs the saved line; persist with nothing to
// write runs the template and writes nothing.
func TestUserCommandRunPersistPromptOnlyAndNothingToWrite(t *testing.T) {
	f := startUserCommandFixture(t)
	c := f.newUserCmd(t, "build", "make all", "")
	code, body, card := f.runBody("build", c.Revision, "persist-prm-001", map[string]any{"prompt": "default instruction", "persist": true})
	if code != 202 || !card.Persisted || card.Command != "make all" {
		t.Fatalf("prompt-only persist: %d %s", code, body)
	}
	after := f.userCmd(t, "build")
	if after.Line != "make all" || after.Prompt != "default instruction" {
		t.Fatalf("template after prompt persist: %+v", after)
	}

	code, body, card = f.runBody("build", after.Revision, "persist-none-001", map[string]any{"persist": true})
	if code != 202 || card.Persisted {
		t.Fatalf("persist with nothing to write: %d %s", code, body)
	}
	if still := f.userCmd(t, "build"); still != after {
		t.Fatalf("nothing-to-write persist changed the template: %+v -> %+v", after, still)
	}
	f.launches(t, 2)
}

// TestUserCommandRunPersistRefusals: a stale revision runs and writes nothing
// (the refusal precedes the claim), and an invalid line or an oversized prompt
// is a synchronous 400 that burns no submission id.
func TestUserCommandRunPersistRefusals(t *testing.T) {
	f := startUserCommandFixture(t)
	old := f.newUserCmd(t, "build", "make all", "")
	if _, err := f.users.PatchIf("livesession", wsusercmd.SourceUser, "build", old.Revision, wsusercmd.Patch{Prompt: strPtr("moved on")}); err != nil {
		t.Fatal(err)
	}
	current := f.userCmd(t, "build")
	code, body, _ := f.runBody("build", old.Revision, "persist-old-001", map[string]any{"line": "make x", "persist": true})
	var l userCommandList
	if code != 409 || json.Unmarshal([]byte(body), &l) != nil || l.Error != "stale" {
		t.Fatalf("stale persist: %d %s", code, body)
	}
	if f.svc.launchCount() != 0 {
		t.Fatalf("a stale persist launched %d jobs", f.svc.launchCount())
	}
	if after := f.userCmd(t, "build"); after != current {
		t.Fatalf("a stale persist wrote the template: %+v -> %+v", current, after)
	}

	if code, _, _ := f.runBody("build", current.Revision, "persist-bad-001", map[string]any{"line": "   ", "persist": true}); code != 400 {
		t.Fatalf("blank line = %d, want 400", code)
	}
	huge := strings.Repeat("p", wsusercmd.MaxPrompt+1)
	if code, _, _ := f.runBody("build", current.Revision, "persist-bad-001", map[string]any{"prompt": huge, "persist": true}); code != 400 {
		t.Fatalf("oversized prompt = %d, want 400", code)
	}
	// Neither refusal burned the id: a valid persist with it runs.
	if code, body, card := f.runBody("build", current.Revision, "persist-bad-001", map[string]any{"line": "make y", "persist": true}); code != 202 || !card.Persisted {
		t.Fatalf("valid persist after refusals: %d %s", code, body)
	}
	f.launches(t, 1)
}

func strPtr(s string) *string { return &s }
