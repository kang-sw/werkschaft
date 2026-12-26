package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const httpAuthTestRequester = "livesession"

func httpAuthTestRecipe() HTTPAuthRecipe {
	return HTTPAuthRecipe{
		TargetURL:  "https://API.example.test:8443/v1",
		Slot:       "example",
		AuthMethod: "bearer",
		Reason:     "call the example API for the release checklist",
	}
}

// httpAuthOutcomes decodes the requester's outcome mail strictly: each body
// must be exactly the five safe fields.
func httpAuthOutcomes(t *testing.T, d *Daemon, requester string) []httpAuthOutcome {
	t.Helper()
	var out []httpAuthOutcome
	for _, mail := range hireMails(t, d, requester) {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(mail.Content), &fields); err != nil {
			t.Fatalf("outcome mail is not one JSON object: %v", err)
		}
		if len(fields) != 5 {
			t.Fatalf("outcome mail has %d fields, want exactly 5: %s", len(fields), mail.Content)
		}
		dec := json.NewDecoder(bytes.NewReader([]byte(mail.Content)))
		dec.DisallowUnknownFields()
		var o httpAuthOutcome
		if err := dec.Decode(&o); err != nil {
			t.Fatalf("outcome mail: %v", err)
		}
		if mail.From != "" || mail.ReplyTo != "" || mail.Label != wsmailbox.SystemLabel {
			t.Fatalf("outcome mail envelope = %+v", mail)
		}
		out = append(out, o)
	}
	return out
}

func waitHTTPAuthOutcomes(t *testing.T, d *Daemon, requester string, n int) []httpAuthOutcome {
	t.Helper()
	var got []httpAuthOutcome
	wstestutil.Wait(t, "HTTP auth outcome mail", func() (bool, string) {
		got = httpAuthOutcomes(t, d, requester)
		return len(got) >= n, ""
	})
	if len(got) != n {
		t.Fatalf("outcome mails = %+v, want %d", got, n)
	}
	return got
}

// waitHTTPAuthDelivered waits for every decided request to be checkpointed
// as delivered, the causal barrier after which no further mail is sent.
func waitHTTPAuthDelivered(t *testing.T, d *Daemon) {
	t.Helper()
	wstestutil.Wait(t, "HTTP auth outcomes delivered", func() (bool, string) {
		rows, err := d.meta.HTTPAuthProposals(context.Background())
		if err != nil {
			return false, err.Error()
		}
		for _, r := range rows {
			if r.Status != HTTPAuthProposalPending && !r.Notified {
				return false, r.ID
			}
		}
		return true, ""
	})
}

func requestHTTPAuth(t *testing.T, d *Daemon, recipe HTTPAuthRecipe) string {
	t.Helper()
	res, err := d.RequestHTTPAuthSecret(httpAuthTestRequester, recipe)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if res.Status != HTTPAuthProposalPending || !strings.HasPrefix(res.RequestID, "har_") {
		t.Fatalf("request = %+v", res)
	}
	return res.RequestID
}

func TestHTTPAuthProposalBearerRecipeRedactionBoundaries(t *testing.T) {
	f := startPageFixture(t)
	valid := []struct {
		name   string
		mutate func(*HTTPAuthRecipe)
	}{
		{"explicit visibility", func(r *HTTPAuthRecipe) { r.Visibility = "explicit-grant" }},
		{"default visibility", func(r *HTTPAuthRecipe) { r.Visibility = "default-shared" }},
		{"reason first word", func(r *HTTPAuthRecipe) { r.Reason = "Summarize the API access needed for this task" }},
	}
	for i, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			recipe := httpAuthTestRecipe()
			recipe.Slot += strings.Repeat("-x", i+1)
			tc.mutate(&recipe)
			proposal, err := f.d.RequestHTTPAuthSecret(httpAuthTestRequester, recipe)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			if proposal.Status != HTTPAuthProposalPending {
				t.Fatalf("status = %q, want %q", proposal.Status, HTTPAuthProposalPending)
			}
		})
	}

	const bearerSecret = "superSecretBearerToken999"
	recipe := httpAuthTestRecipe()
	recipe.Reason = "use Bearer " + bearerSecret
	_, err := f.d.RequestHTTPAuthSecret(httpAuthTestRequester, recipe)
	if err == nil {
		t.Fatal("credential-shaped bearer recipe was accepted")
	}
	if strings.Contains(err.Error(), bearerSecret) || strings.Contains(err.Error(), "Bearer") {
		t.Fatal("refusal echoed credential-shaped bearer")
	}
}

func TestHTTPAuthProposalRequestValidation(t *testing.T) {
	f := startPageFixture(t)
	now := time.Now()
	if err := WriteRegistration(f.dir, Registration{ReplyID: "childagent", Project: f.project, Harness: "claude",
		RegisteredAt: stampFor(now), HeartbeatAt: stampFor(now), Agent: true}); err != nil {
		t.Fatal(err)
	}
	const secret = "ghp_" + "0123456789abcdefghijklmnopqrstuvwxyzAB"
	mutate := func(fn func(*HTTPAuthRecipe)) HTTPAuthRecipe {
		r := httpAuthTestRecipe()
		fn(&r)
		return r
	}
	for _, tc := range []struct {
		name      string
		requester string
		recipe    HTTPAuthRecipe
		want      string
	}{
		{"unknown requester", "nobody", httpAuthTestRecipe(), "unknown requester"},
		{"child agent", "childagent", httpAuthTestRecipe(), "top-level lead"},
		{"token in reason", "", mutate(func(r *HTTPAuthRecipe) { r.Reason = "use " + secret }), "reason looks like"},
		{"assignment in reason", "", mutate(func(r *HTTPAuthRecipe) { r.Reason = "api_key=" + "s3cr3tvalue99" }), "reason looks like"},
		{"redacted reason", "", mutate(func(r *HTTPAuthRecipe) { r.Reason = "key is ***" }), "reason looks like"},
		{"redacted marker", "", mutate(func(r *HTTPAuthRecipe) { r.Prefix = "[REDACTED]" }), "prefix looks like"},
		{"url userinfo", "", mutate(func(r *HTTPAuthRecipe) { r.TargetURL = "https://user:" + "pw9@api.example.test/v1" }), "target_url looks like"},
		{"url query", "", mutate(func(r *HTTPAuthRecipe) { r.TargetURL = "https://api.example.test/v1?key=" + "v4lue" }), "target_url looks like"},
		{"dashboard token", "", mutate(func(r *HTTPAuthRecipe) { r.Reason = "token " + f.d.endpoint.Token }), "secret"},
		{"device flow", "", mutate(func(r *HTTPAuthRecipe) { r.AuthMethod = "oauth2_device" }), "interactive"},
		{"pkce flow", "", mutate(func(r *HTTPAuthRecipe) { r.AuthMethod = "oauth2_pkce" }), "interactive"},
		{"client credentials without endpoint", "", mutate(func(r *HTTPAuthRecipe) { r.AuthMethod = "oauth2_client_credentials" }), "token_endpoint"},
		{"missing reason", "", mutate(func(r *HTTPAuthRecipe) { r.Reason = " " }), "reason is required"},
		{"control reason", "", mutate(func(r *HTTPAuthRecipe) { r.Reason = "bell\a" }), "control"},
		{"long reason", "", mutate(func(r *HTTPAuthRecipe) { r.Reason = strings.Repeat("x", httpAuthProposalReasonMax+1) }), "at most"},
		{"malformed slot id", "", mutate(func(r *HTTPAuthRecipe) { r.TargetSlotID = "slt_nothex" }), "target_slot_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requester := tc.requester
			if requester == "" {
				requester = httpAuthTestRequester
			}
			_, err := f.d.RequestHTTPAuthSecret(requester, tc.recipe)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
			for _, leaked := range []string{secret, "s3cr3tvalue99", "pw9", "v4lue", f.d.endpoint.Token} {
				if strings.Contains(err.Error(), leaked) {
					t.Fatalf("refusal echoes the secret: %v", err)
				}
			}
		})
	}
	if pending, err := f.d.PendingHTTPAuthProposals(); err != nil || len(pending) != 0 {
		t.Fatalf("refusals left requests: %+v %v", pending, err)
	}

	// Client credentials needs no client ID from the lead; the owner adds it.
	cc := mutate(func(r *HTTPAuthRecipe) {
		r.AuthMethod, r.TokenEndpoint = "oauth2_client_credentials", "https://auth.example.test/oauth/token"
	})
	ccID := requestHTTPAuth(t, f.d, cc)
	// No existence oracle: any well-formed target_slot_id gets the same
	// pending acknowledgement, since no stored slot is consulted.
	a := requestHTTPAuth(t, f.d, mutate(func(r *HTTPAuthRecipe) { r.TargetSlotID = "slt_" + strings.Repeat("a", 32) }))
	b := requestHTTPAuth(t, f.d, mutate(func(r *HTTPAuthRecipe) { r.TargetSlotID = "slt_" + strings.Repeat("b", 32) }))
	if a == b {
		t.Fatalf("distinct targets share request %s", a)
	}
	// An identical pending request is deduplicated.
	if again := requestHTTPAuth(t, f.d, cc); again != ccID {
		t.Fatalf("duplicate request = %s, want %s", again, ccID)
	}
	pending, err := f.d.PendingHTTPAuthProposals()
	if err != nil || len(pending) != 3 {
		t.Fatalf("pending = %+v %v", pending, err)
	}
	p := pending[0]
	if p.ID != ccID || p.Domain != "api.example.test:8443" || p.Requester != httpAuthTestRequester ||
		p.Recipe.TargetURL == "" || p.Recipe.TokenEndpoint == "" || p.Recipe.Visibility == "" {
		t.Fatalf("canonical pending request = %+v", p)
	}
}

func TestHTTPAuthProposalBounds(t *testing.T) {
	f := startPageFixture(t)
	now := time.Now()
	requesters := []string{"leada", "leadb", "leadc", "leadd"}
	for _, id := range requesters {
		register(t, f.dir, id, f.project, now)
	}
	recipe := func(i int) HTTPAuthRecipe {
		r := httpAuthTestRecipe()
		r.Slot = "slot" + string(rune('a'+i))
		return r
	}
	for i := range httpAuthProposalMaxPerRequester {
		requestHTTPAuth(t, f.d, recipe(i))
	}
	if _, err := f.d.RequestHTTPAuthSecret(httpAuthTestRequester, recipe(httpAuthProposalMaxPerRequester)); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("per-requester bound: %v", err)
	}
	for _, id := range requesters[:3] {
		for i := range httpAuthProposalMaxPerRequester {
			if _, err := f.d.RequestHTTPAuthSecret(id, recipe(i)); err != nil {
				t.Fatalf("%s request %d: %v", id, i, err)
			}
		}
	}
	if _, err := f.d.RequestHTTPAuthSecret("leadd", recipe(0)); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("total bound: %v", err)
	}
	// A decision frees its slot once the outcome is delivered.
	pending, err := f.d.PendingHTTPAuthProposals()
	if err != nil || len(pending) != httpAuthProposalMaxOpen {
		t.Fatalf("pending = %d %v", len(pending), err)
	}
	if _, err := f.d.RejectHTTPAuthProposal(pending[0].ID); err != nil {
		t.Fatal(err)
	}
	waitHTTPAuthDelivered(t, f.d)
	if _, err := f.d.RequestHTTPAuthSecret("leadd", recipe(0)); err != nil {
		t.Fatalf("request after a delivered decision: %v", err)
	}
}

func TestHTTPAuthProposalRestartSaveChangedMethod(t *testing.T) {
	wake := &hireWakeCounter{}
	f := startPageFixture(t, func(o *DaemonOptions) { o.MailWake = wake })
	id := requestHTTPAuth(t, f.d, httpAuthTestRecipe())
	f.d.Close()

	d := restartHiringFixture(t, f, DaemonOptions{MailWake: wake})
	pending, err := d.PendingHTTPAuthProposals()
	if err != nil || len(pending) != 1 || pending[0].ID != id || pending[0].SaveInterrupted {
		t.Fatalf("pending after restart = %+v %v", pending, err)
	}
	calls := 0
	got, err := d.DecideHTTPAuthProposal(id, func(p HTTPAuthProposal) (string, error) {
		calls++
		if p.ID != id || p.Recipe.Slot != "example" || p.Domain != "api.example.test:8443" {
			t.Errorf("save received %+v", p)
		}
		// The attempt is durable before the save runs.
		rows, err := d.meta.HTTPAuthProposals(context.Background())
		if err != nil || len(rows) != 1 || !rows[0].SaveAttempted || rows[0].Status != HTTPAuthProposalPending {
			t.Errorf("rows during save = %+v %v", rows, err)
		}
		return "header", nil // the owner changed the method
	})
	if err != nil || got.Status != HTTPAuthProposalSaved || got.SavedMethod != "header" {
		t.Fatalf("decide = %+v %v", got, err)
	}
	outcomes := waitHTTPAuthOutcomes(t, d, httpAuthTestRequester, 1)
	want := httpAuthOutcome{RequestID: id, Status: "saved", Domain: "api.example.test:8443", Slot: "example", AuthMethod: "header"}
	if outcomes[0] != want {
		t.Fatalf("outcome = %+v, want %+v", outcomes[0], want)
	}
	if wake.n.Load() < 1 {
		t.Fatal("outcome mail did not wake the requester's mailbox")
	}
	// A duplicate decision is refused without running the save or mailing.
	if _, err := d.DecideHTTPAuthProposal(id, func(HTTPAuthProposal) (string, error) {
		calls++
		return "bearer", nil
	}); !errors.Is(err, ErrHTTPAuthProposalSettled) {
		t.Fatalf("duplicate decide = %v", err)
	}
	if _, err := d.RejectHTTPAuthProposal(id); !errors.Is(err, ErrHTTPAuthProposalSettled) {
		t.Fatalf("reject after save = %v", err)
	}
	if _, err := d.RejectHTTPAuthProposal("har_missing"); !errors.Is(err, ErrHTTPAuthProposalNotFound) {
		t.Fatalf("reject unknown = %v", err)
	}
	waitHTTPAuthDelivered(t, d)
	if calls != 1 {
		t.Fatalf("save ran %d times", calls)
	}
	if pending, _ := d.PendingHTTPAuthProposals(); len(pending) != 0 {
		t.Fatalf("settled request still pending: %+v", pending)
	}
	// Settled exactly once across another restart.
	d.Close()
	d2 := restartHiringFixture(t, f, DaemonOptions{})
	waitHTTPAuthDelivered(t, d2)
	if outcomes := httpAuthOutcomes(t, d2, httpAuthTestRequester); len(outcomes) != 1 {
		t.Fatalf("outcomes after second restart = %+v", outcomes)
	}
}

func TestHTTPAuthProposalFailedSaveKeepsPendingThenReject(t *testing.T) {
	f := startPageFixture(t)
	id := requestHTTPAuth(t, f.d, httpAuthTestRecipe())
	saveErr := errors.New("store unavailable")
	if _, err := f.d.DecideHTTPAuthProposal(id, func(HTTPAuthProposal) (string, error) { return "", saveErr }); !errors.Is(err, saveErr) {
		t.Fatalf("failed save = %v", err)
	}
	pending, err := f.d.PendingHTTPAuthProposals()
	if err != nil || len(pending) != 1 || pending[0].Status != HTTPAuthProposalPending || pending[0].SaveInterrupted {
		t.Fatalf("after failed save = %+v %v", pending, err)
	}
	// An unknown reported method keeps the attempt visible as interrupted,
	// and that survives a restart.
	if _, err := f.d.DecideHTTPAuthProposal(id, func(HTTPAuthProposal) (string, error) { return "magic", nil }); err == nil {
		t.Fatal("unknown method accepted")
	}
	f.d.Close()
	d := restartHiringFixture(t, f, DaemonOptions{})
	pending, err = d.PendingHTTPAuthProposals()
	if err != nil || len(pending) != 1 || !pending[0].SaveInterrupted {
		t.Fatalf("interrupted save after restart = %+v %v", pending, err)
	}
	got, err := d.RejectHTTPAuthProposal(id)
	if err != nil || got.Status != HTTPAuthProposalCancelled || got.SaveInterrupted {
		t.Fatalf("reject = %+v %v", got, err)
	}
	outcomes := waitHTTPAuthOutcomes(t, d, httpAuthTestRequester, 1)
	want := httpAuthOutcome{RequestID: id, Status: "cancelled", Domain: "api.example.test:8443", Slot: "example", AuthMethod: "bearer"}
	if outcomes[0] != want {
		t.Fatalf("outcome = %+v, want %+v", outcomes[0], want)
	}
}

func holdHTTPAuthMailRing(t *testing.T, d *Daemon) *flock.Flock {
	t.Helper()
	cache, err := wsstate.CacheRoot(wsstate.Options{CacheHome: filepath.Dir(d.dir)})
	if err != nil {
		t.Fatal(err)
	}
	ringDir := filepath.Join(cache, wsmailbox.RingDirName)
	if err := os.MkdirAll(ringDir, 0o755); err != nil {
		t.Fatal(err)
	}
	holder := flock.New(filepath.Join(ringDir, "lock"))
	if locked, err := holder.TryLock(); err != nil || !locked {
		t.Fatalf("hold the mailbox ring: %v %v", locked, err)
	}
	t.Cleanup(func() { _ = holder.Unlock() })
	return holder
}

func httpAuthRow(t *testing.T, d *Daemon, id string) (status string, notified bool) {
	t.Helper()
	rows, err := d.meta.HTTPAuthProposals(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID == id {
			return r.Status, r.Notified
		}
	}
	t.Fatalf("request %s missing from %+v", id, rows)
	return "", false
}

func waitHTTPAuthMailFailure(t *testing.T, logw *syncBuffer, id string) {
	t.Helper()
	wstestutil.Wait(t, "failed outcome delivery", func() (bool, string) {
		return strings.Contains(logw.String(), "mail HTTP auth outcome "+id), ""
	})
}

func TestHTTPAuthProposalMailRetry(t *testing.T) {
	logw := &syncBuffer{}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Log = logw })
	first := requestHTTPAuth(t, f.d, httpAuthTestRecipe())
	second := httpAuthTestRecipe()
	second.Slot = "other"
	secondID := requestHTTPAuth(t, f.d, second)

	// In-process retry: after a failed delivery the loop backs off and
	// retries without a further decision.
	holder := holdHTTPAuthMailRing(t, f.d)
	if _, err := f.d.RejectHTTPAuthProposal(first); err != nil {
		t.Fatal(err)
	}
	waitHTTPAuthMailFailure(t, logw, first)
	if status, notified := httpAuthRow(t, f.d, first); status != HTTPAuthProposalCancelled || notified {
		t.Fatalf("outcome after failed delivery = %s notified=%v", status, notified)
	}
	if err := holder.Unlock(); err != nil {
		t.Fatal(err)
	}
	waitHTTPAuthOutcomes(t, f.d, httpAuthTestRequester, 1)
	waitHTTPAuthDelivered(t, f.d)

	// Restart retry: an outcome decided while mail fails is redelivered from
	// disk by the next daemon.
	holder = holdHTTPAuthMailRing(t, f.d)
	if _, err := f.d.DecideHTTPAuthProposal(secondID, func(HTTPAuthProposal) (string, error) { return "bearer", nil }); err != nil {
		t.Fatal(err)
	}
	waitHTTPAuthMailFailure(t, logw, secondID)
	f.d.Close()
	restartLog := &syncBuffer{}
	d := restartHiringFixture(t, f, DaemonOptions{Log: restartLog})
	waitHTTPAuthMailFailure(t, restartLog, secondID)
	if status, notified := httpAuthRow(t, d, secondID); status != HTTPAuthProposalSaved || notified {
		t.Fatalf("outcome after restart = %s notified=%v", status, notified)
	}
	if err := holder.Unlock(); err != nil {
		t.Fatal(err)
	}
	outcomes := waitHTTPAuthOutcomes(t, d, httpAuthTestRequester, 2)
	if outcomes[1].RequestID != secondID || outcomes[1].Status != "saved" || outcomes[1].Slot != "other" || outcomes[1].AuthMethod != "bearer" {
		t.Fatalf("redelivered outcome = %+v", outcomes[1])
	}
	waitHTTPAuthDelivered(t, d)
}
