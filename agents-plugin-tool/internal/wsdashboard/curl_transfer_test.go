package wsdashboard

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// curlTransferDaemon serves e's store and source on daemon port 1.
func curlTransferDaemon(e *curlManagedEnv, network curlNetwork) *Daemon {
	return &Daemon{httpAuth: newHTTPAuth(e.store, e.source, 1, network, nil), endpoint: Endpoint{Port: 1}}
}

func curlTransferPrepare(t *testing.T, d *Daemon, session CurlSession, req CurlRequest) CurlTransfer {
	t.Helper()
	transfer, err := d.PrepareCurl(session, req)
	if err != nil || transfer.Check == nil || transfer.Run == nil {
		t.Fatalf("prepare: %v", err)
	}
	if err := transfer.Check(); err != nil {
		t.Fatalf("fresh check: %v", err)
	}
	return transfer
}

func TestCurlTransferPrepareIsInertAndRunsOnce(t *testing.T) {
	e := newCurlManagedEnv(t)
	e.store.link(wshttpauth.DefaultShared)
	rec := &curlManagedRecorder{}
	n := rec.network()
	lookup := n.lookup
	var lookups atomic.Int64
	n.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
		lookups.Add(1)
		return lookup(ctx, host)
	}
	d := curlTransferDaemon(e, n)
	req := CurlRequest{Domain: "openrouter", Path: "/api", Method: "POST", Headers: map[string]string{"X-Test": "original"},
		Body: "@file", Files: []CurlFile{{Path: "late.txt", As: "base64", Placeholder: "@file"}}, OutputPath: "out.json"}
	transfer := curlTransferPrepare(t, d, e.session, req)
	if e.source.calls.Load() != 0 || lookups.Load() != 0 || rec.count() != 0 {
		t.Fatal("preparation read a credential or used the network")
	}
	// The input did not exist at preparation, and the caller's map is its own.
	curlPut(t, filepath.Join(e.root, "late.txt"), "payload")
	req.Headers["X-Test"] = "changed"
	out, audit, err := transfer.Run(context.Background())
	curlManagedNoLeak(t, out, audit, err, e.source.secret)
	if err != nil || rec.count() != 1 || rec.last().Header.Get("X-Test") != "original" || rec.last().URL.Host != "openrouter.ai" ||
		e.source.calls.Load() != 1 || out.OutputPath != filepath.Join(e.root, "out.json") || audit.Host != "openrouter.ai" {
		t.Fatalf("run: %v (sent %d)", err, rec.count())
	}
	if _, _, err := transfer.Run(context.Background()); err == nil || rec.count() != 1 || e.source.calls.Load() != 1 {
		t.Fatalf("second run: %v (sent %d)", err, rec.count())
	}
}

func TestCurlTransferRefusesEverySlotToNonLeads(t *testing.T) {
	e := newCurlManagedEnv(t)
	shared, explicit, _, aliased := httpAuthFixtureSlots(e.store, t)
	e.slot(wshttpauth.Slot{ID: "slt_one", Name: "single", TargetURL: "https://single.example/"}, curlManagedValue(httpAuthSecret(t, "")))
	linked := e.store.link(wshttpauth.DefaultShared)
	linked.TargetURL = "https://openrouter.ai/api"
	e.slot(linked, wshttpauth.Material{})
	// Grants must not matter.
	e.grants.set(explicit.ID, true)
	e.grants.set(aliased.ID, true)
	rec := &curlManagedRecorder{}
	d := curlTransferDaemon(e, rec.network())
	for name, gate := range map[string]func() bool{"nil": nil, "false": func() bool { return false }} {
		session := e.session
		session.ManagedAllowed = gate
		for _, req := range []CurlRequest{
			{Domain: "openrouter", Path: "/api"},
			{URL: "https://openrouter.ai/api"},
			{URL: "https://openrouter.ai/api", Slot: linked.ID},
			{URL: "https://openrouter.ai:444/api"},
			{URL: "https://openrouter.ai/outside"},
			{URL: "https://openrouter/outside"},
			{URL: "https://single.example/x"},
			{URL: "https://single.example/x", Slot: "single"},
			{URL: "https://api.example.com/v1/x"},
			{URL: "https://api.example.com/v1/x", Slot: shared.ID},
			{URL: "https://api.example.com/v1/x", Slot: explicit.Name},
			{URL: "https://jira/rest/x"},
			{URL: "https://jira/outside"},
			{URL: "http://jira/rest/x"},
			// A selector is refused alike whether or not it exists or matches.
			{URL: "https://other.example/", Slot: shared.Name},
			{URL: "https://other.example/", Slot: "missing"},
		} {
			_, err := d.PrepareCurl(session, req)
			if err == nil || err.Error() != errHTTPAuthLeadOnly.Error() {
				t.Fatalf("%s %s%s (slot %q): %v", name, req.URL, req.Domain, req.Slot, err)
			}
			if out, _, err := d.RunCurl(context.Background(), session, req); err == nil || err.Error() != errHTTPAuthLeadOnly.Error() || out.ManagedProvider != "" {
				t.Fatalf("%s RunCurl %s: %v", name, req.URL, err)
			}
		}
		if e.source.calls.Load() != 0 || rec.count() != 0 {
			t.Fatal("a refused slot read a credential or was sent")
		}
		// Ungoverned targets stay open, including beside a slot's path scope.
		for _, raw := range []string{"https://other.example/", "https://api.example.com/v2/x"} {
			transfer := curlTransferPrepare(t, d, session, CurlRequest{URL: raw})
			before := rec.count()
			if _, _, err := transfer.Run(context.Background()); err != nil || rec.count() != before+1 || rec.last().Header.Get("Authorization") != "" {
				t.Fatalf("%s unmanaged %s: %v", name, raw, err)
			}
		}
		rec.reqs = nil
	}
}

func TestCurlTransferRevocation(t *testing.T) {
	secret := httpAuthSecret(t, "")
	for _, linked := range []bool{false, true} {
		slot := wshttpauth.Slot{ID: "slt_p", Name: "private", TargetURL: "https://api.example.com/", Visibility: wshttpauth.ExplicitGrant}
		material := curlManagedValue(secret)
		if linked {
			slot, material = newHTTPAuthTestStore().link(wshttpauth.ExplicitGrant), wshttpauth.Material{}
		}
		for name, revoke := range map[string]func(*curlManagedEnv, *atomic.Bool){
			"lead":    func(_ *curlManagedEnv, lead *atomic.Bool) { lead.Store(false) },
			"session": func(e *curlManagedEnv, _ *atomic.Bool) { e.live.Store(false) },
			"grant":   func(e *curlManagedEnv, _ *atomic.Bool) { e.grants.set(slot.ID, false) },
			"edited":  func(e *curlManagedEnv, _ *atomic.Bool) { e.slot(slot, material) },
			// A vanished slot must not fall back to an unauthenticated send.
			"deleted": func(e *curlManagedEnv, _ *atomic.Bool) { e.store.remove(slot.ID) },
		} {
			for _, streaming := range []bool{false, true} {
				t.Run(name+"/linked="+strconv.FormatBool(linked)+"/streaming="+strconv.FormatBool(streaming), func(t *testing.T) {
					e := newCurlManagedEnv(t)
					e.slot(slot, material)
					e.grants.set(slot.ID, true)
					var lead atomic.Bool
					lead.Store(true)
					e.session.ManagedAllowed = lead.Load
					rec := &curlManagedRecorder{}
					rec.setReply(func(*http.Request) (*http.Response, error) {
						resp := curlTestResponse(http.StatusOK, "")
						resp.Body = io.NopCloser(&curlManagedRevokingReader{revoke: func() { revoke(e, &lead) }, data: "body"})
						return resp, nil
					})
					req := CurlRequest{URL: slot.TargetURL + "x", OutputPath: "out.bin"}
					transfer := curlTransferPrepare(t, curlTransferDaemon(e, rec.network()), e.session, req)
					wantSent := 1
					if !streaming {
						wantSent = 0
						revoke(e, &lead)
						if transfer.Check() == nil {
							t.Fatal("check missed the revocation")
						}
					}
					out, audit, err := transfer.Run(context.Background())
					curlManagedNoLeak(t, out, audit, err, secret, e.source.secret)
					if err == nil || rec.count() != wantSent || out.OutputPath != "" {
						t.Fatalf("revoked run: %v (sent %d)", err, rec.count())
					}
					if !streaming && e.source.calls.Load() != 0 {
						t.Fatal("a revoked transfer read the credential")
					}
					if checkErr := transfer.Check(); checkErr == nil {
						t.Fatal("check missed the revocation")
					} else if name == "lead" && (err.Error() != errHTTPAuthLeadOnly.Error() || checkErr.Error() != errHTTPAuthLeadOnly.Error()) {
						t.Fatalf("refusal: %v / %v", err, checkErr)
					}
					if _, statErr := os.Stat(filepath.Join(e.root, "out.bin")); !errors.Is(statErr, os.ErrNotExist) {
						t.Fatalf("revoked transfer published output: %v", statErr)
					}
					curlAssertNoStaging(t, e.root)
				})
			}
		}
	}
}

func TestCurlTransferNeverReroutesAnUnmanagedTarget(t *testing.T) {
	for name, slot := range map[string]wshttpauth.Slot{
		"target": {ID: "slt_new", Name: "new", TargetURL: "https://plain.example/"},
		"alias":  {ID: "slt_new", Name: "new", Alias: "plain.example", TargetURL: "https://elsewhere.example/"},
	} {
		for _, lead := range []bool{false, true} {
			for _, streaming := range []bool{false, true} {
				t.Run(name+"/lead="+strconv.FormatBool(lead)+"/streaming="+strconv.FormatBool(streaming), func(t *testing.T) {
					e := newCurlManagedEnv(t)
					e.session.ManagedAllowed = func() bool { return lead }
					secret := httpAuthSecret(t, "")
					govern := func() { e.slot(slot, curlManagedValue(secret)) }
					rec := &curlManagedRecorder{}
					rec.setReply(func(*http.Request) (*http.Response, error) {
						resp := curlTestResponse(http.StatusOK, "")
						resp.Body = io.NopCloser(&curlManagedRevokingReader{revoke: govern, data: "body"})
						return resp, nil
					})
					transfer := curlTransferPrepare(t, curlTransferDaemon(e, rec.network()), e.session, CurlRequest{URL: "https://plain.example/x", OutputPath: "out.bin"})
					wantSent := 1
					if !streaming {
						wantSent = 0
						govern()
					}
					out, audit, err := transfer.Run(context.Background())
					curlManagedNoLeak(t, out, audit, err, secret)
					checkErr := transfer.Check()
					if err == nil || checkErr == nil || rec.count() != wantSent || out.OutputPath != "" ||
						err.Error() != errHTTPAuthRerouted.Error() || checkErr.Error() != errHTTPAuthRerouted.Error() {
						t.Fatalf("governed target: %v / %v (sent %d)", err, checkErr, rec.count())
					}
					if _, statErr := os.Stat(filepath.Join(e.root, "out.bin")); !errors.Is(statErr, os.ErrNotExist) {
						t.Fatalf("published output: %v", statErr)
					}
				})
			}
		}
	}
}

func TestCurlTransferAdmitsConcurrentTokenRefresh(t *testing.T) {
	e := newCurlManagedEnv(t)
	first, second, third := httpAuthSecret(t, ""), httpAuthSecret(t, ""), httpAuthSecret(t, "")
	slot := e.slot(wshttpauth.Slot{ID: "slt_dev", Name: "device", TargetURL: "https://api.example.com/", Method: wshttpauth.Device},
		wshttpauth.Material{AccessToken: wscred.NewSecret(first)})
	rotate := func(generation uint64, token string) {
		if err := e.store.Rotate(slot.ID, generation, wscred.NewSecret(token), wscred.Secret{}, time.Time{}); err != nil {
			t.Error(err)
		}
	}
	rec := &curlManagedRecorder{}
	rec.setReply(func(*http.Request) (*http.Response, error) {
		rotate(2, third)
		return curlTestResponse(http.StatusOK, "{}"), nil
	})
	transfer := curlTransferPrepare(t, curlTransferDaemon(e, rec.network()), e.session, CurlRequest{URL: "https://api.example.com/x"})
	rotate(1, second)
	if err := transfer.Check(); err != nil {
		t.Fatalf("refresh before run: %v", err)
	}
	out, audit, err := transfer.Run(context.Background())
	curlManagedNoLeak(t, out, audit, err, first, second, third)
	if err != nil || rec.last().Header.Get("Authorization") != "Bearer "+second {
		t.Fatalf("run after refresh: %v", err)
	}
	if err := transfer.Check(); err != nil {
		t.Fatalf("refresh in flight: %v", err)
	}
}

func TestCurlTransferLoopback(t *testing.T) {
	e := newCurlManagedEnv(t)
	e.session.ManagedAllowed = nil
	var hits atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		io.WriteString(w, "local")
	}))
	defer server.Close()
	d := curlTransferDaemon(e, curlTestNetwork())
	out, _, err := curlTransferPrepare(t, d, e.session, CurlRequest{URL: server.URL}).Run(context.Background())
	if err != nil || out.Body != "local" || hits.Load() != 1 {
		t.Fatalf("ordinary loopback: %+v %v", out, err)
	}
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if d.endpoint.Port, err = strconv.Atoi(u.Port()); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"127.0.0.1", "0.0.0.0", "localhost"} {
		transfer, err := d.PrepareCurl(e.session, CurlRequest{URL: "http://" + host + ":" + u.Port()})
		if err == nil {
			_, _, err = transfer.Run(context.Background())
		}
		if err == nil || hits.Load() != 1 {
			t.Fatalf("daemon port reached through %s: %v", host, err)
		}
	}
}

func TestCurlTransferDeadline(t *testing.T) {
	e := newCurlManagedEnv(t)
	entered := make(chan struct{}, 1)
	var remaining atomic.Int64
	d := curlTransferDaemon(e, curlFakeNetwork(func(r *http.Request) (*http.Response, error) {
		deadline, _ := r.Context().Deadline()
		remaining.Store(int64(time.Until(deadline)))
		if r.URL.Path == "/fast" {
			return curlTestResponse(http.StatusOK, "{}"), nil
		}
		entered <- struct{}{}
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	run := func(ctx context.Context, req CurlRequest) error {
		t.Helper()
		_, _, err := curlTransferPrepare(t, d, e.session, req).Run(ctx)
		return err
	}
	// Zero selects the default; the maximum is accepted.
	for seconds, limit := range map[float64]time.Duration{0: 60 * time.Second, 300: 300 * time.Second} {
		if err := run(context.Background(), CurlRequest{URL: "https://example.test/fast", TimeoutSec: seconds}); err != nil {
			t.Fatal(err)
		}
		if got := time.Duration(remaining.Load()); got > limit || got <= limit/2 {
			t.Fatalf("timeout_sec %v left %v", seconds, got)
		}
	}
	// Both the request's own deadline and the runner's classify as a timeout.
	short, cancelShort := wstestutil.ShortTimeoutContext(t, 10*time.Millisecond)
	defer cancelShort()
	for name, err := range map[string]error{
		"request": run(context.Background(), CurlRequest{URL: "https://example.test/", TimeoutSec: 0.01}),
		"runner":  run(short, CurlRequest{URL: "https://example.test/"}),
	} {
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			t.Fatalf("%s deadline: %v", name, err)
		}
	}
	for len(entered) > 0 {
		<-entered
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	transfer := curlTransferPrepare(t, d, e.session, CurlRequest{URL: "https://example.test/"})
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		_, _, err = transfer.Run(ctx)
	}()
	wstestutil.WaitSignal(t, "request sent", entered)
	cancel()
	wstestutil.WaitSignal(t, "canceled transfer", done)
	if !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timed out") {
		t.Fatalf("cancel: %v", err)
	}
}
