package wshttpauth

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wssecret"
)

// testProtector is a fixed machine identity, so no test reads host identity
// and independent handles agree through the keyring file alone.
var testProtector = wssecret.MachineProtector(wssecret.ProtectorMachineID,
	func() string { return "fedcba9876543210fedcba9876543210" })

func init() {
	openKeyring = func(dir string) (*wssecret.Keyring, error) {
		return wssecret.OpenWithProtector(dir, testProtector)
	}
}

// fixture isolates host state and returns an auth directory under a daemon
// directory.
func fixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	tmp := filepath.Join(home, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(name, home)
	}
	t.Setenv("OPENROUTER_API_KEY", "")
	for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(name, tmp)
	}
	authDir := filepath.Join(home, "dashboard", "auth")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return authDir
}

// synth returns a fresh runtime-generated secret; no fixture value exists.
func synth(t *testing.T, label string) wscred.Secret {
	t.Helper()
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return wscred.NewSecret(label + "-" + hex.EncodeToString(b[:]))
}

// mustNotLeak fails, naming only what, when text carries any secret.
func mustNotLeak(t *testing.T, what, text string, secrets ...wscred.Secret) {
	t.Helper()
	for i, s := range secrets {
		if !s.IsZero() && strings.Contains(text, s.Reveal()) {
			t.Fatalf("%s carries synthetic secret #%d", what, i)
		}
	}
}

func noPurge(string) error { return nil }

const testSelfPort = 47123

func bearerSlot(name, target string) Slot {
	return Slot{Name: name, TargetURL: target, Method: Bearer, Visibility: ExplicitGrant}
}

func mustSave(t *testing.T, s *Store, slot Slot, m Material) Slot {
	t.Helper()
	got, err := s.Save(slot, m)
	if err != nil {
		t.Fatalf("Save(%s): %v", slot.Name, err)
	}
	return got
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// openFile opens the store file with the test keyring, independently of
// the store, and returns its plaintext.
func openFile(t *testing.T, authDir string) []byte {
	t.Helper()
	var outer map[string]json.RawMessage
	if err := json.Unmarshal(readFile(t, filepath.Join(authDir, FileName)), &outer); err != nil {
		t.Fatal(err)
	}
	if len(outer) != 2 || string(outer["schema_version"]) != "1" || outer["envelope"] == nil {
		t.Fatalf("outer members = %d, schema_version %s", len(outer), outer["schema_version"])
	}
	var env wssecret.Envelope
	if err := json.Unmarshal(outer["envelope"], &env); err != nil {
		t.Fatal(err)
	}
	k, err := wssecret.OpenWithProtector(authDir, testProtector)
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := k.Sealer(wssecret.PurposeHTTPAuth)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := sealer.OpenEnvelope(env, []byte(envelopeAAD))
	if err != nil {
		t.Fatalf("open with the http-auth purpose: %v", err)
	}
	if k, err := wssecret.OpenWithProtector(authDir, testProtector); err == nil {
		cred, _ := k.Sealer(wssecret.PurposeCredentials)
		if _, err := cred.OpenEnvelope(env, []byte(envelopeAAD)); !errors.Is(err, wssecret.ErrAuthFailed) {
			t.Fatalf("credentials purpose opened the http-auth envelope: %v", err)
		}
	}
	return plain
}

func TestStoreLifecycleSealsWholeDocument(t *testing.T) {
	authDir := fixture(t)
	s := New(authDir, testSelfPort, noPurge)
	list, err := s.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("empty List = %+v, %v", list, err)
	}
	if _, err := os.Stat(filepath.Join(authDir, wssecret.KeyringName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("List minted a keyring: %v", err)
	}
	secret := synth(t, "bearer")
	saved := mustSave(t, s, bearerSlot("jira-prod", "https://MyOrg.Atlassian.net/rest/api/"), Material{Value: secret})
	if !strings.HasPrefix(saved.ID, idPrefix) || len(saved.ID) != len(idPrefix)+32 {
		t.Fatalf("ID %q is not a random slot ID", saved.ID)
	}
	if saved.TargetURL != "https://myorg.atlassian.net/rest/api" {
		t.Fatalf("canonical target = %q", saved.TargetURL)
	}
	raw := readFile(t, filepath.Join(authDir, FileName))
	mustNotLeak(t, "store file", string(raw), secret)
	for _, plain := range []string{"jira-prod", "atlassian", "bearer"} {
		if bytes.Contains(raw, []byte(plain)) {
			t.Fatalf("store file carries metadata %q outside the envelope", plain)
		}
	}
	if !bytes.Contains(openFile(t, authDir), []byte(secret.Reveal())) {
		t.Fatal("sealed document does not hold the secret")
	}
	for _, name := range []string{FileName + ".staged", "credentials.json"} {
		if _, err := os.Stat(filepath.Join(authDir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s exists after save: %v", name, err)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(authDir, FileName))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("store file mode = %v, %v", info.Mode(), err)
		}
	}

	reopened := New(authDir, testSelfPort, noPurge)
	slot, m, gen, err := reopened.Lookup(saved.ID)
	if err != nil || gen != 1 || slot.Name != "jira-prod" || m.Value.Reveal() != secret.Reveal() {
		t.Fatalf("reopened Lookup: gen %d, name %q, value match %v, err %v", gen, slot.Name, m.Value.Reveal() == secret.Reveal(), err)
	}
	if _, _, _, err := reopened.Lookup("slt_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Lookup(missing) = %v", err)
	}
}

func TestStoreAllMethodsRoundTrip(t *testing.T) {
	authDir := fixture(t)
	s := New(authDir, testSelfPort, noPurge)
	exp := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := []struct {
		slot Slot
		m    Material
	}{
		{Slot{Name: "b", TargetURL: "https://a.example/", Method: Bearer, Field: "Authorization", Prefix: "Bearer "}, Material{Value: synth(t, "v")}},
		{Slot{Name: "h", TargetURL: "https://a.example/x", Method: Header, Field: "PRIVATE-TOKEN"}, Material{Value: synth(t, "v")}},
		{Slot{Name: "hp", TargetURL: "https://a.example/y", Method: Header, Field: "X-Api-Key", Prefix: "Key "}, Material{Value: synth(t, "v")}},
		{Slot{Name: "basic", TargetURL: "https://b.example/", Method: Basic}, Material{Username: synth(t, "u"), Password: synth(t, "p")}},
		{Slot{Name: "q", TargetURL: "https://c.example/", Method: Query, Field: "api_key"}, Material{Value: synth(t, "v")}},
		{Slot{Name: "m2m", TargetURL: "https://d.example/", Method: ClientCredentials, TokenEndpoint: "https://d.example/oauth/token", ClientID: "cid", Scopes: []string{"read"}}, Material{ClientSecret: synth(t, "cs")}},
		{Slot{Name: "default", TargetURL: "https://api.github.com/", GitHost: "github.com", APIHost: "api.github.com", Method: Device, ClientID: "Iv1.public"}, Material{AccessToken: synth(t, "at")}},
		{Slot{Name: "gl", TargetURL: "https://gitlab.example/api/v4", GitHost: "gitlab.example", APIHost: "gitlab.example", Method: PKCE, TokenEndpoint: "https://gitlab.example/oauth/token", ClientID: "app", ExpiresAt: exp}, Material{AccessToken: synth(t, "at"), RefreshToken: synth(t, "rt")}},
	}
	ids := make([]string, len(cases))
	for i, tc := range cases {
		ids[i] = mustSave(t, s, tc.slot, tc.m).ID
	}
	reopened := New(authDir, testSelfPort, noPurge)
	list, err := reopened.List()
	if err != nil || len(list) != len(cases) {
		t.Fatalf("List = %d slots, %v", len(list), err)
	}
	for i, tc := range cases {
		slot, m, _, err := reopened.Lookup(ids[i])
		if err != nil || !materialEqual(m, tc.m) || slot.Method != tc.slot.Method || slot.Visibility != ExplicitGrant {
			t.Fatalf("%s: method %q visibility %q material match %v err %v", tc.slot.Name, slot.Method, slot.Visibility, materialEqual(m, tc.m), err)
		}
		if tc.slot.Method == Bearer && (slot.Field != "" || slot.Prefix != "") {
			t.Fatalf("bearer defaults not normalized: %q %q", slot.Field, slot.Prefix)
		}
		if tc.slot.Method == PKCE && !slot.ExpiresAt.Equal(exp) {
			t.Fatalf("pkce expiry = %v", slot.ExpiresAt)
		}
		var buf strings.Builder
		fmt.Fprintf(&buf, "%v %+v %#v", m, m, m)
		js, _ := json.Marshal(slot)
		buf.Write(js)
		mustNotLeak(t, tc.slot.Name+" formatted", buf.String(), tc.m.Value, tc.m.Username, tc.m.Password, tc.m.ClientSecret, tc.m.AccessToken, tc.m.RefreshToken)
	}
}

func linkSlot(name, target string) Slot {
	return Slot{Name: name, TargetURL: target, Method: Bearer, Linked: true}
}

// sealFile writes plaintext as the store file of authDir, as another version
// holding the same keyring would.
func sealFile(t *testing.T, authDir, plaintext string) {
	t.Helper()
	k, err := wssecret.OpenWithProtector(authDir, testProtector)
	if err != nil && !errors.Is(err, wssecret.ErrAbsent) {
		t.Fatal(err)
	}
	if err := k.Ensure(); err != nil {
		t.Fatal(err)
	}
	sealer, err := k.Sealer(wssecret.PurposeHTTPAuth)
	if err != nil {
		t.Fatal(err)
	}
	env, err := sealer.SealEnvelope([]byte(plaintext), []byte(envelopeAAD))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(outerDoc{SchemaVersion: schemaVersion, Envelope: &env})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(authDir, FileName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// No slot is built in: the reserved ID is unknown to every call, and the name
// and alias it used to hold are free for an ordinary slot.
func TestStoreHasNoBuiltInOpenRouterSlot(t *testing.T) {
	s := New(fixture(t), testSelfPort, noPurge)
	if slot, _, _, err := s.Lookup(LinkedOpenRouterID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Lookup(reserved) = %+v, %v", slot, err)
	}
	if err := s.Delete(LinkedOpenRouterID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete(reserved) = %v", err)
	}
	if err := s.Rotate(LinkedOpenRouterID, 0, synth(t, "a"), wscred.Secret{}, time.Time{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Rotate(reserved) = %v", err)
	}
	reserved := bearerSlot("x", "https://openrouter.ai/")
	reserved.ID = LinkedOpenRouterID
	if _, err := s.Save(reserved, Material{Value: synth(t, "v")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Save(reserved) = %v", err)
	}
	own := bearerSlot("default", "https://openrouter.ai/api/v1")
	own.Alias = "openrouter"
	secret := synth(t, "v")
	saved := mustSave(t, s, own, Material{Value: secret})
	slot, m, _, err := s.Lookup(saved.ID)
	if err != nil || slot.Linked || m.Value.Reveal() != secret.Reveal() {
		t.Fatalf("ordinary openrouter.ai slot = %+v, %v", slot, err)
	}
}

func TestStoreLinkedSlotCreate(t *testing.T) {
	authDir := fixture(t)
	s := New(authDir, testSelfPort, noPurge)
	unlinked := bearerSlot("or", "https://openrouter.ai/")
	for name, tc := range map[string]struct {
		slot Slot
		m    Material
		want error
	}{
		"not asked to link": {unlinked, Material{}, ErrSecretRequired},
		"with a secret":     {linkSlot("or", "https://openrouter.ai/"), Material{Value: synth(t, "v")}, ErrReadOnly},
		"other secret":      {linkSlot("or", "https://openrouter.ai/"), Material{Password: synth(t, "p")}, ErrReadOnly},
		"other host":        {linkSlot("or", "https://evil.example/"), Material{}, ErrInvalid},
		"subdomain":         {linkSlot("or", "https://api.openrouter.ai/"), Material{}, ErrInvalid},
		"suffix host":       {linkSlot("or", "https://openrouter.ai.evil.example/"), Material{}, ErrInvalid},
		"userinfo":          {linkSlot("or", "https://openrouter.ai@evil.example/"), Material{}, ErrInvalid},
		"other port":        {linkSlot("or", "https://openrouter.ai:8443/"), Material{}, ErrInvalid},
		"plaintext":         {linkSlot("or", "http://openrouter.ai:443/"), Material{}, ErrInvalid},
		"other method":      {Slot{Name: "or", TargetURL: "https://openrouter.ai/", Method: Header, Field: "X-Key", Linked: true}, Material{}, ErrInvalid},
	} {
		if got, err := s.Save(tc.slot, tc.m); !errors.Is(err, tc.want) {
			t.Fatalf("%s: Save = %+v, %v; want %v", name, got, err, tc.want)
		}
	}
	if _, err := os.Stat(s.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a refused create wrote the store: %v", err)
	}

	cand := linkSlot("openrouter", "HTTPS://OpenRouter.ai:443/api/v1/")
	cand.Alias = "openrouter"
	if _, err := s.SaveIfGeneration(cand, Material{}, 1); !errors.Is(err, ErrStale) {
		t.Fatalf("create at a nonzero generation = %v", err)
	}
	saved, err := s.SaveIfGeneration(cand, Material{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Linked || !strings.HasPrefix(saved.ID, idPrefix) || saved.TargetURL != "https://openrouter.ai/api/v1" || saved.Visibility != ExplicitGrant {
		t.Fatalf("linked slot = %+v", saved)
	}
	if !s.Grantable(saved.ID) {
		t.Fatal("linked slot is not grantable")
	}
	// The flag needs no reload to be visible, and survives one.
	for name, st := range map[string]*Store{"live": s, "reopened": New(authDir, testSelfPort, noPurge)} {
		slot, m, gen, err := st.Lookup(saved.ID)
		if err != nil || !slot.Linked || !m.IsZero() || gen != 1 {
			t.Fatalf("%s Lookup = %+v gen %d, %v", name, slot, gen, err)
		}
		if list, err := st.List(); err != nil || len(list) != 1 || !list[0].Linked {
			t.Fatalf("%s List = %+v, %v", name, list, err)
		}
	}

	// Only members every reader of this schema version knows reach the disk.
	var doc struct {
		Slots []map[string]json.RawMessage `json:"slots"`
	}
	if err := json.Unmarshal(openFile(t, authDir), &doc); err != nil || len(doc.Slots) != 1 {
		t.Fatalf("sealed document: %d slots, %v", len(doc.Slots), err)
	}
	known := map[string]bool{"id": true, "slot": true, "alias": true, "target_url": true, "visibility": true,
		"auth_method": true, "expires_at": true, "generation": true, "secrets": true}
	for member := range doc.Slots[0] {
		if !known[member] {
			t.Fatalf("linked slot stores member %q", member)
		}
	}
	if got := string(doc.Slots[0]["secrets"]); got != "{}" {
		t.Fatal("linked slot stores a secret member")
	}
}

func TestStoreLinkedSlotEdit(t *testing.T) {
	authDir := fixture(t)
	s := New(authDir, testSelfPort, noPurge)
	saved := mustSave(t, s, linkSlot("openrouter", "https://openrouter.ai/api"), Material{})

	// A caller that does not know the flag keeps the link.
	plain := saved
	plain.Linked = false
	before := readFile(t, s.Path())
	for _, same := range []Slot{saved, plain} {
		if got := mustSave(t, s, same, Material{}); !got.Linked {
			t.Fatal("unchanged edit lost the link")
		}
	}
	if _, _, gen, _ := s.Lookup(saved.ID); gen != 1 || !bytes.Equal(before, readFile(t, s.Path())) {
		t.Fatalf("unchanged edit wrote or bumped: gen %d", gen)
	}

	for name, mutate := range map[string]func(*Slot){
		"host":   func(x *Slot) { x.TargetURL = "https://evil.example/api" },
		"port":   func(x *Slot) { x.TargetURL = "https://openrouter.ai:8443/api" },
		"method": func(x *Slot) { x.Method, x.Field = Header, "X-Key" },
		"query":  func(x *Slot) { x.Method, x.Field = Query, "key" },
	} {
		for _, from := range []Slot{saved, plain} {
			cand := from
			mutate(&cand)
			for _, m := range []Material{{}, {Value: synth(t, "v")}} {
				if _, err := s.Save(cand, m); !errors.Is(err, ErrReadOnly) {
					t.Fatalf("%s change (linked %v, secret %v) = %v", name, from.Linked, !m.IsZero(), err)
				}
			}
		}
	}
	scheme := saved
	scheme.TargetURL = "http://openrouter.ai:443/api"
	if _, err := s.Save(scheme, Material{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("scheme change = %v", err)
	}
	for _, from := range []Slot{saved, plain} {
		if _, err := s.Save(from, Material{Value: synth(t, "v")}); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("secret entry (linked %v) = %v", from.Linked, err)
		}
	}
	if err := s.Rotate(saved.ID, 1, synth(t, "a"), wscred.Secret{}, time.Time{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Rotate(linked) = %v", err)
	}
	if !bytes.Equal(before, readFile(t, s.Path())) {
		t.Fatal("a refused edit wrote the store")
	}

	// Narrowing, widening, and metadata need no secret; each is one generation.
	gen := uint64(1)
	for _, target := range []string{"https://openrouter.ai/api/v1", "https://openrouter.ai/", "https://openrouter.ai/other"} {
		cand := plain
		cand.TargetURL, cand.Alias, cand.Visibility = target, "openrouter", DefaultShared
		if _, err := s.SaveIfGeneration(cand, Material{}, gen+1); !errors.Is(err, ErrStale) {
			t.Fatalf("edit at a future generation = %v", err)
		}
		if _, err := s.SaveIfGeneration(cand, Material{}, gen); err != nil {
			t.Fatalf("path %s: %v", target, err)
		}
		gen++
		slot, m, got, err := s.Lookup(saved.ID)
		if err != nil || got != gen || !slot.Linked || !m.IsZero() || slot.TargetURL != target || slot.Alias != "openrouter" || slot.Visibility != DefaultShared {
			t.Fatalf("path %s: %+v gen %d, %v", target, slot, got, err)
		}
	}
	if slot, _, got, err := New(authDir, testSelfPort, noPurge).Lookup(saved.ID); err != nil || !slot.Linked || got != gen {
		t.Fatalf("reopened = %+v gen %d, %v", slot, got, err)
	}

	if err := s.DeleteIfGeneration(saved.ID, gen); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.Lookup(saved.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted linked slot = %v", err)
	}
}

func TestStoreOrdinarySlotIsNeverConverted(t *testing.T) {
	s := New(fixture(t), testSelfPort, noPurge)
	secret := synth(t, "v")
	saved := mustSave(t, s, bearerSlot("or", "https://openrouter.ai/api"), Material{Value: secret})
	cand := saved
	cand.Linked = true
	for _, m := range []Material{{}, {Value: synth(t, "v")}} {
		if _, err := s.Save(cand, m); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("link in place (secret %v) = %v", !m.IsZero(), err)
		}
	}
	slot, m, gen, err := s.Lookup(saved.ID)
	if err != nil || slot.Linked || gen != 1 || m.Value.Reveal() != secret.Reveal() {
		t.Fatalf("refused conversion changed the slot: %+v gen %d, %v", slot, gen, err)
	}
}

// Several linked slots may share the origin, each under its own name.
func TestStoreLinkedSlotsFollowOrdinaryConflicts(t *testing.T) {
	s := New(fixture(t), testSelfPort, noPurge)
	first := linkSlot("openrouter", "https://openrouter.ai/")
	first.Alias = "openrouter"
	mustSave(t, s, first, Material{})
	mustSave(t, s, linkSlot("second", "https://openrouter.ai/api"), Material{})
	aliased := linkSlot("third", "https://openrouter.ai/")
	aliased.Alias = "openrouter"
	for _, cand := range []Slot{linkSlot("openrouter", "https://openrouter.ai/api"), aliased} {
		if _, err := s.Save(cand, Material{}); !errors.Is(err, ErrConflict) {
			t.Fatalf("Save(%s) = %v, want ErrConflict", cand.Name, err)
		}
	}
}

// An empty Bearer slot is linked only on the linked origin, judged on the
// parsed target. Anywhere else reading it fails by name, other slots keep
// working, and the owner can repair or delete it.
func TestStoreEmptyBearerOutsideLinkedShape(t *testing.T) {
	authDir := fixture(t)
	secret := synth(t, "v")
	entry := func(id, name, target, secrets string) string {
		return fmt.Sprintf(`{"id":%q,"slot":%q,"target_url":%q,"visibility":"explicit-grant","auth_method":"bearer","generation":3,"secrets":%s}`, id, name, target, secrets)
	}
	sealFile(t, authDir, `{"slots":[`+strings.Join([]string{
		entry("slt_linked", "linked", "https://OpenRouter.ai:443/api", `{}`),
		entry("slt_good", "good", "https://good.example/", fmt.Sprintf(`{"value":%q}`, secret.Reveal())),
		entry("slt_host", "bad-host", "https://bad.example/", `{}`),
		entry("slt_port", "bad-port", "https://openrouter.ai:8443/", `{}`),
		entry("slt_scheme", "bad-scheme", "http://openrouter.ai:443/", `{}`),
		entry("slt_target", "bad-target", "https://u@openrouter.ai/", `{}`),
		entry("slt_other", "bad-other", "https://openrouter.ai/", fmt.Sprintf(`{"password":%q}`, secret.Reveal())),
	}, ",")+`]}`)
	s := New(authDir, testSelfPort, noPurge)
	if list, err := s.List(); err != nil || len(list) != 7 {
		t.Fatalf("List = %d slots, %v", len(list), err)
	}
	if slot, m, gen, err := s.Lookup("slt_linked"); err != nil || !slot.Linked || !m.IsZero() || gen != 3 {
		t.Fatalf("linked = %+v gen %d, %v", slot, gen, err)
	}
	if slot, m, _, err := s.Lookup("slt_good"); err != nil || slot.Linked || m.Value.Reveal() != secret.Reveal() {
		t.Fatalf("good = %+v, %v", slot, err)
	}
	for id, name := range map[string]string{"slt_host": "bad-host", "slt_port": "bad-port", "slt_scheme": "bad-scheme", "slt_target": "bad-target", "slt_other": "bad-other"} {
		slot, m, gen, err := s.Lookup(id)
		if !errors.Is(err, ErrNoSecret) || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), id) {
			t.Fatalf("Lookup(%s) = %v, want ErrNoSecret naming it", id, err)
		}
		if slot.ID != id || slot.Linked || !m.IsZero() || gen != 3 {
			t.Fatalf("Lookup(%s) = %+v gen %d", id, slot, gen)
		}
		mustNotLeak(t, id+" error", err.Error(), secret)
	}

	bad, _, gen, _ := s.Lookup("slt_host")
	if _, err := s.SaveIfGeneration(bad, Material{}, gen); !errors.Is(err, ErrSecretRequired) {
		t.Fatalf("unchanged edit of an empty slot = %v", err)
	}
	moved := bad
	moved.TargetURL = "https://openrouter.ai/"
	if _, err := s.SaveIfGeneration(moved, Material{}, gen); !errors.Is(err, ErrSecretRequired) {
		t.Fatalf("empty slot moved to the linked origin = %v", err)
	}
	moved.Linked = true
	if _, err := s.SaveIfGeneration(moved, Material{}, gen); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("empty slot linked in place = %v", err)
	}
	if _, err := s.SaveIfGeneration(bad, Material{Value: secret}, gen); err != nil {
		t.Fatalf("repair: %v", err)
	}
	if _, m, got, err := s.Lookup("slt_host"); err != nil || got != gen+1 || m.Value.Reveal() != secret.Reveal() {
		t.Fatalf("repaired slot: gen %d, %v", got, err)
	}
	if err := s.DeleteIfGeneration("slt_port", 3); err != nil {
		t.Fatalf("delete an empty slot: %v", err)
	}
}

// A sealed slot under the reserved ID, or with a member this schema version
// never had, refuses the whole document.
func TestStoreRejectsReservedSealedSlots(t *testing.T) {
	for name, slot := range map[string]string{
		"reserved id":  `{"id":"provider:openrouter","slot":"default","target_url":"https://openrouter.ai/","visibility":"default-shared","auth_method":"bearer","generation":1,"secrets":{}}`,
		"provider_ref": `{"id":"slt_a","slot":"a","target_url":"https://openrouter.ai/","visibility":"explicit-grant","auth_method":"bearer","provider_ref":"openrouter","generation":1,"secrets":{}}`,
		"linked":       `{"id":"slt_a","slot":"a","target_url":"https://openrouter.ai/","visibility":"explicit-grant","auth_method":"bearer","linked":true,"generation":1,"secrets":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			authDir := fixture(t)
			sealFile(t, authDir, `{"slots":[`+slot+`]}`)
			if list, err := New(authDir, testSelfPort, noPurge).List(); !errors.Is(err, wssecret.ErrAuthFailed) {
				t.Fatalf("List = %+v, %v", list, err)
			}
		})
	}
}

func TestStoreEditRules(t *testing.T) {
	authDir := fixture(t)
	s := New(authDir, testSelfPort, noPurge)
	secret := synth(t, "v")
	saved := mustSave(t, s, bearerSlot("svc", "https://svc.example/api"), Material{Value: secret})
	path := filepath.Join(authDir, FileName)

	before := readFile(t, path)
	same := mustSave(t, s, saved, Material{})
	if _, _, gen, _ := s.Lookup(saved.ID); gen != 1 || same.ID != saved.ID || !bytes.Equal(before, readFile(t, path)) {
		t.Fatalf("no-op edit wrote or bumped: gen %d", gen)
	}

	renamed := saved
	renamed.Name = "svc2"
	if _, err := s.Save(renamed, Material{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rename = %v", err)
	}
	unknown := saved
	unknown.ID = "slt_00000000000000000000000000000000"
	if _, err := s.Save(unknown, Material{Value: secret}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("edit unknown = %v", err)
	}
	for _, mutate := range []func(*Slot){
		func(x *Slot) { x.TargetURL = "https://evil.example/api" },
		func(x *Slot) { x.TargetURL = "https://svc.example/" },
		func(x *Slot) { x.Method, x.Field = Header, "X-Key" },
		func(x *Slot) { x.Method, x.Field = Query, "key" },
	} {
		cand := saved
		mutate(&cand)
		if _, err := s.Save(cand, Material{}); !errors.Is(err, ErrSecretRequired) {
			t.Fatalf("protected edit without secret = %v", err)
		}
	}

	aliased := saved
	aliased.Alias, aliased.Visibility = "svc", DefaultShared
	mustSave(t, s, aliased, Material{})
	slot, m, gen, err := s.Lookup(saved.ID)
	if err != nil || gen != 2 || slot.Alias != "svc" || m.Value.Reveal() != secret.Reveal() {
		t.Fatalf("alias edit: gen %d alias %q kept %v err %v", gen, slot.Alias, m.Value.Reveal() == secret.Reveal(), err)
	}
	moved := slot
	moved.TargetURL = "https://svc.example/v2"
	fresh := synth(t, "v")
	mustSave(t, s, moved, Material{Value: fresh})
	if _, m, gen, _ := s.Lookup(saved.ID); gen != 3 || m.Value.Reveal() != fresh.Reveal() {
		t.Fatalf("re-entered edit: gen %d", gen)
	}
	if _, err := s.Save(Slot{Name: "nosecret", TargetURL: "https://n.example/", Method: Bearer}, Material{}); !errors.Is(err, ErrSecretRequired) {
		t.Fatalf("create without material = %v", err)
	}
}

func TestStoreCollisionsNamesPerDomain(t *testing.T) {
	s := New(fixture(t), testSelfPort, noPurge)
	m := func() Material { return Material{Value: synth(t, "v")} }
	first := mustSave(t, s, Slot{Name: "default", Alias: "gh", TargetURL: "https://api.github.com/", Method: Bearer}, m())
	for _, tc := range []struct {
		slot Slot
		want error
	}{
		{Slot{Name: "default", TargetURL: "https://api.github.com/repos", Method: Bearer}, ErrConflict},
		{Slot{Name: "default", TargetURL: "https://API.GITHUB.COM:443/x", Method: Bearer}, ErrConflict},
		{Slot{Name: "other", Alias: "gh", TargetURL: "https://x.example/", Method: Bearer}, ErrConflict},
		{Slot{Name: "default", TargetURL: "https://api.github.com:8443/", Method: Bearer}, nil},
		{Slot{Name: "default", TargetURL: "https://gitlab.com/api/v4", Method: Bearer}, nil},
	} {
		_, err := s.Save(tc.slot, m())
		if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Fatalf("Save(%s %s) = %v, want %v", tc.slot.Name, tc.slot.TargetURL, err, tc.want)
		}
	}
	self := first
	self.Alias = "gh"
	if _, err := s.Save(self, Material{}); err != nil {
		t.Fatalf("an edit collides with itself: %v", err)
	}
}

func TestStoreDeletePurgesGrantsBeforeRemoval(t *testing.T) {
	authDir := fixture(t)
	var purged []string
	var s *Store
	fail := false
	s = New(authDir, testSelfPort, func(id string) error {
		// The data lock is free and the slot still exists while grants go.
		if _, _, _, err := s.Lookup(id); err != nil {
			return fmt.Errorf("slot gone before purge: %w", err)
		}
		purged = append(purged, id)
		if fail {
			return errors.New("grant store unavailable")
		}
		return nil
	})
	saved := mustSave(t, s, bearerSlot("x", "https://x.example/"), Material{Value: synth(t, "v")})
	fail = true
	if err := s.Delete(saved.ID); err == nil {
		t.Fatal("Delete succeeded although purge failed")
	}
	if _, _, _, err := s.Lookup(saved.ID); err != nil {
		t.Fatalf("slot removed after a failed purge: %v", err)
	}
	fail = false
	if err := s.Delete(saved.ID); err != nil {
		t.Fatal(err)
	}
	if len(purged) != 2 || purged[1] != saved.ID {
		t.Fatalf("purged = %q", purged)
	}
	if _, _, _, err := New(authDir, testSelfPort, noPurge).Lookup(saved.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted slot survives reload: %v", err)
	}
	if err := s.Delete(saved.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Delete = %v", err)
	}
	recreated := mustSave(t, s, bearerSlot("x", "https://x.example/"), Material{Value: synth(t, "v")})
	if recreated.ID == saved.ID {
		t.Fatal("recreated slot reused the deleted ID")
	}
	if err := New(authDir, testSelfPort, nil).Delete(recreated.ID); err == nil {
		t.Fatal("Delete without a purge hook succeeded")
	}
}

func TestStoreGrantableHidesPendingDeletion(t *testing.T) {
	authDir := fixture(t)
	var s *Store
	fail := false
	during := 0
	s = New(authDir, testSelfPort, func(id string) error {
		// A grant writer validating while purge runs must see no slot.
		if s.Grantable(id) {
			return errors.New("pending deletion still grantable")
		}
		if _, _, _, err := s.Lookup(id); err != nil {
			return fmt.Errorf("slot gone before purge: %w", err)
		}
		during++
		if fail {
			return errors.New("grant store unavailable")
		}
		return nil
	})
	saved := mustSave(t, s, bearerSlot("x", "https://x.example/"), Material{Value: synth(t, "v")})
	other := mustSave(t, s, bearerSlot("y", "https://y.example/"), Material{Value: synth(t, "w")})
	if !s.Grantable(saved.ID) || !s.Grantable(other.ID) {
		t.Fatal("stored slots not grantable")
	}
	if s.Grantable(LinkedOpenRouterID) || s.Grantable("") || s.Grantable(idPrefix+"missing") {
		t.Fatal("reserved, empty, or unknown slot grantable")
	}
	fail = true
	if err := s.Delete(saved.ID); err == nil {
		t.Fatal("Delete succeeded although purge failed")
	}
	if !s.Grantable(saved.ID) {
		t.Fatal("failed delete left the slot ungrantable")
	}
	fail = false
	if err := s.Delete(saved.ID); err != nil {
		t.Fatal(err)
	}
	if during != 2 {
		t.Fatalf("purge ran %d times", during)
	}
	if s.Grantable(saved.ID) || !s.Grantable(other.ID) {
		t.Fatal("deleted slot grantable or sibling lost")
	}
}

func TestStoreRotateCompareAndSwap(t *testing.T) {
	authDir := fixture(t)
	s := New(authDir, testSelfPort, noPurge)
	refresh := synth(t, "rt")
	pkce := mustSave(t, s, Slot{Name: "gl", TargetURL: "https://gitlab.example/api/v4", Method: PKCE, TokenEndpoint: "https://gitlab.example/oauth/token", ClientID: "app"},
		Material{AccessToken: synth(t, "at"), RefreshToken: refresh})
	_, _, gen, err := s.Lookup(pkce.ID)
	if err != nil {
		t.Fatal(err)
	}
	next := synth(t, "at")
	exp := time.Date(2027, 5, 1, 0, 0, 0, 0, time.FixedZone("x", 3600))
	if err := s.Rotate(pkce.ID, gen, next, wscred.Secret{}, exp); err != nil {
		t.Fatal(err)
	}
	slot, m, gen2, _ := New(authDir, testSelfPort, noPurge).Lookup(pkce.ID)
	if gen2 != gen+1 || m.AccessToken.Reveal() != next.Reveal() || m.RefreshToken.Reveal() != refresh.Reveal() || !slot.ExpiresAt.Equal(exp) {
		t.Fatalf("rotated: gen %d access %v refresh kept %v expiry %v", gen2, m.AccessToken.Reveal() == next.Reveal(), m.RefreshToken.Reveal() == refresh.Reveal(), slot.ExpiresAt)
	}
	if err := s.Rotate(pkce.ID, gen, synth(t, "at"), synth(t, "rt"), time.Time{}); !errors.Is(err, ErrStale) {
		t.Fatalf("stale Rotate = %v", err)
	}
	if err := s.Rotate(pkce.ID, gen2, wscred.Secret{}, wscred.Secret{}, time.Time{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Rotate without access = %v", err)
	}
	device := mustSave(t, s, Slot{Name: "default", TargetURL: "https://api.github.com/", Method: Device, ClientID: "Iv1.public"}, Material{AccessToken: synth(t, "at")})
	if err := s.Rotate(device.ID, 1, synth(t, "at"), wscred.Secret{}, time.Time{}); err != nil {
		t.Fatalf("non-expiring device rotate: %v", err)
	}
	if err := s.Rotate(device.ID, 2, synth(t, "at"), synth(t, "rt"), time.Time{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("device refresh without token endpoint = %v", err)
	}
	bearer := mustSave(t, s, bearerSlot("b", "https://b.example/"), Material{Value: synth(t, "v")})
	if err := s.Rotate(bearer.ID, 1, synth(t, "at"), wscred.Secret{}, time.Time{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Rotate(bearer) = %v", err)
	}
	if err := s.Rotate("slt_missing", 1, synth(t, "at"), wscred.Secret{}, time.Time{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Rotate(missing) = %v", err)
	}
}

// Concurrent rotations from one generation have exactly one winner, while
// concurrent readers always see a complete published slot.
func TestStoreConcurrentRotateSingleWinner(t *testing.T) {
	s := New(fixture(t), testSelfPort, noPurge)
	slot := mustSave(t, s, Slot{Name: "gl", TargetURL: "https://gitlab.example/api/v4", Method: PKCE, TokenEndpoint: "https://gitlab.example/oauth/token", ClientID: "app"},
		Material{AccessToken: synth(t, "at"), RefreshToken: synth(t, "rt")})
	const workers = 12
	tokens := make([]wscred.Secret, workers)
	for i := range tokens {
		tokens[i] = synth(t, "at")
	}
	start := make(chan struct{})
	errs := make([]error, workers)
	readErrs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = s.Rotate(slot.ID, 1, tokens[i], wscred.Secret{}, time.Time{})
		}()
		go func() {
			defer wg.Done()
			<-start
			for range 8 {
				got, m, gen, err := s.Lookup(slot.ID)
				if err != nil || got.ID != slot.ID || m.AccessToken.IsZero() || gen == 0 {
					readErrs[i] = errors.Join(err, errors.New("incomplete read"))
					return
				}
				if _, err := s.List(); err != nil {
					readErrs[i] = err
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	winners := 0
	for i := range workers {
		switch {
		case readErrs[i] != nil:
			t.Fatalf("reader %d: %v", i, readErrs[i])
		case errs[i] == nil:
			winners++
		case !errors.Is(errs[i], ErrStale):
			t.Fatalf("rotator %d: %v", i, errs[i])
		}
	}
	_, m, gen, _ := s.Lookup(slot.ID)
	if winners != 1 || gen != 2 {
		t.Fatalf("winners = %d, generation %d", winners, gen)
	}
	matched := 0
	for _, tok := range tokens {
		if m.AccessToken.Reveal() == tok.Reveal() {
			matched++
		}
	}
	if matched != 1 {
		t.Fatalf("stored access token matches %d rotations", matched)
	}
}

// Unopenable files fail closed: reads error, writes never replace the file,
// and reads never mint a keyring.
func TestStoreFailsClosedWithoutOverwrite(t *testing.T) {
	secret := synth(t, "v")
	seeded := func(t *testing.T) (string, string) {
		authDir := fixture(t)
		mustSave(t, New(authDir, testSelfPort, noPurge), bearerSlot("x", "https://x.example/"), Material{Value: secret})
		return authDir, filepath.Join(authDir, FileName)
	}
	keyring := func(authDir string) string { return filepath.Join(authDir, wssecret.KeyringName) }
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, authDir, path string)
		want  error
	}{
		{"keyring absent", func(t *testing.T, authDir, _ string) {
			if err := os.Remove(keyring(authDir)); err != nil {
				t.Fatal(err)
			}
		}, wssecret.ErrAbsent},
		{"foreign keyring", func(t *testing.T, authDir, _ string) {
			if err := os.Remove(keyring(authDir)); err != nil {
				t.Fatal(err)
			}
			k, _ := wssecret.OpenWithProtector(authDir, testProtector)
			if err := k.EnsureFor(wssecret.StoreHTTPAuth); err != nil {
				t.Fatal(err)
			}
		}, wssecret.ErrKeyMismatch},
		{"unreadable keyring", func(t *testing.T, authDir, _ string) {
			if err := os.WriteFile(keyring(authDir), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, wssecret.ErrKeyringUnreadable},
		{"tampered envelope", func(t *testing.T, _, path string) {
			raw := readFile(t, path)
			var outer map[string]any
			if err := json.Unmarshal(raw, &outer); err != nil {
				t.Fatal(err)
			}
			env := outer["envelope"].(map[string]any)
			env["nonce"] = "AAAAAAAAAAAAAAAA"
			out, _ := json.Marshal(outer)
			if err := os.WriteFile(path, out, 0o600); err != nil {
				t.Fatal(err)
			}
		}, wssecret.ErrAuthFailed},
		{"corrupt file", func(t *testing.T, _, path string) {
			if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, wssecret.ErrAuthFailed},
		{"newer schema", func(t *testing.T, _, path string) {
			if err := os.WriteFile(path, []byte(`{"schema_version":2,"envelope":{}}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authDir, path := seeded(t)
			tc.setup(t, authDir, path)
			before := readFile(t, path)
			keyBefore, _ := os.ReadFile(keyring(authDir))
			s := New(authDir, testSelfPort, noPurge)
			_, listErr := s.List()
			_, saveErr := s.Save(bearerSlot("y", "https://y.example/"), Material{Value: synth(t, "v")})
			for label, err := range map[string]error{"List": listErr, "Save": saveErr} {
				if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
					t.Fatalf("%s = %v, want %v", label, err, tc.want)
				}
				mustNotLeak(t, label+" error", err.Error(), secret)
			}
			if !bytes.Equal(before, readFile(t, path)) {
				t.Fatal("store file rewritten after a failed open")
			}
			keyAfter, _ := os.ReadFile(keyring(authDir))
			if !bytes.Equal(keyBefore, keyAfter) {
				t.Fatal("keyring changed (minted or replaced) after a failed open")
			}
		})
	}
}

// With no keyring and a sealed sibling store, the first save refuses to mint
// and writes nothing.
func TestStoreSaveRefusesMintBesideSealedSibling(t *testing.T) {
	authDir := fixture(t)
	creds := filepath.Join(authDir, "credentials.json")
	if err := os.WriteFile(creds, []byte(`{"schema_version":2,"envelope":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := New(authDir, testSelfPort, noPurge).Save(bearerSlot("x", "https://x.example/"), Material{Value: synth(t, "v")})
	if !errors.Is(err, wssecret.ErrMintRefused) {
		t.Fatalf("Save = %v, want ErrMintRefused", err)
	}
	for _, name := range []string{FileName, FileName + ".staged", wssecret.KeyringName} {
		if _, err := os.Stat(filepath.Join(authDir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s written despite the refusal: %v", name, err)
		}
	}
}

func TestStoreLeftoverStagedIsSuperseded(t *testing.T) {
	authDir := fixture(t)
	// A healthy keyring exists; without one, an unreadable .staged counts as
	// sealed and blocks the mint (TestStoreSealedStagedAloneBlocksMint).
	if k, err := wssecret.OpenWithProtector(authDir, testProtector); err != nil && !errors.Is(err, wssecret.ErrAbsent) {
		t.Fatal(err)
	} else if err := k.Ensure(); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(authDir, FileName+".staged")
	if err := os.WriteFile(staged, []byte("torn"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(authDir, testSelfPort, noPurge)
	saved := mustSave(t, s, bearerSlot("x", "https://x.example/"), Material{Value: synth(t, "v")})
	if _, err := os.Stat(staged); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("staged file survived: %v", err)
	}
	if _, _, _, err := New(authDir, testSelfPort, noPurge).Lookup(saved.ID); err != nil {
		t.Fatal(err)
	}
}

func TestStoreBoundedSlots(t *testing.T) {
	s := New(fixture(t), testSelfPort, noPurge)
	for i := range MaxSlots {
		mustSave(t, s, bearerSlot(fmt.Sprintf("s%d", i), "https://bound.example/"), Material{Value: synth(t, "v")})
	}
	if _, err := s.Save(bearerSlot("over", "https://bound.example/"), Material{Value: synth(t, "v")}); !errors.Is(err, ErrFull) {
		t.Fatalf("Save beyond MaxSlots = %v", err)
	}
	if list, _ := s.List(); len(list) != MaxSlots {
		t.Fatalf("List = %d", len(list))
	}
}

func TestStoreSecretValidationNeverQuotesSecret(t *testing.T) {
	s := New(fixture(t), testSelfPort, noPurge)
	bad := wscred.NewSecret(synth(t, "v").Reveal() + "\r\nX-Injected: 1")
	_, err := s.Save(bearerSlot("x", "https://x.example/"), Material{Value: bad})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("Save(CRLF secret) = %v", err)
	}
	mustNotLeak(t, "validation error", err.Error(), bad)
	big := wscred.NewSecret(strings.Repeat("a", maxSecretBytes+1))
	if _, err := s.Save(bearerSlot("x", "https://x.example/"), Material{Value: big}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Save(oversized secret) = %v", err)
	}
}

func TestResetPathsIncludeHTTPAuthGenerations(t *testing.T) {
	authDir := fixture(t)
	paths := wssecret.ResetPaths(authDir)
	want := map[string]bool{filepath.Join(authDir, FileName): false, filepath.Join(authDir, FileName+".staged"): false}
	for _, p := range paths {
		if _, ok := want[p]; ok {
			want[p] = true
		}
	}
	for p, seen := range want {
		if !seen {
			t.Fatalf("ResetPaths omits %s", p)
		}
	}
}

// A sealed .staged beside a missing primary and a missing keyring blocks the
// mint and is left byte-identical.
func TestStoreSealedStagedAloneBlocksMint(t *testing.T) {
	authDir := fixture(t)
	staged := filepath.Join(authDir, FileName+".staged")
	want := []byte(`{"schema_version":1,"envelope":{}}`)
	if err := os.WriteFile(staged, want, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := New(authDir, testSelfPort, noPurge).Save(bearerSlot("x", "https://x.example/"), Material{Value: synth(t, "v")})
	if !errors.Is(err, wssecret.ErrMintRefused) {
		t.Fatalf("Save = %v, want ErrMintRefused", err)
	}
	if !bytes.Equal(readFile(t, staged), want) {
		t.Fatal("sealed staged file changed")
	}
	for _, name := range []string{FileName, wssecret.KeyringName} {
		if _, err := os.Stat(filepath.Join(authDir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s written despite the refusal: %v", name, err)
		}
	}
}

// Torn staging beside an existing healthy keyring is superseded.
func TestStoreTornStagedSupersededWithHealthyKeyring(t *testing.T) {
	authDir := fixture(t)
	k, err := wssecret.OpenWithProtector(authDir, testProtector)
	if err != nil && !errors.Is(err, wssecret.ErrAbsent) {
		t.Fatal(err)
	}
	if err := k.Ensure(); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(authDir, FileName+".staged")
	if err := os.WriteFile(staged, []byte(`{"schema_version":1,"envelope":`), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := mustSave(t, New(authDir, testSelfPort, noPurge), bearerSlot("x", "https://x.example/"), Material{Value: synth(t, "v")})
	if _, err := os.Stat(staged); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("staged file survived: %v", err)
	}
	if _, _, _, err := New(authDir, testSelfPort, noPurge).Lookup(saved.ID); err != nil {
		t.Fatal(err)
	}
}

// Credential bytes that are not valid UTF-8 are refused, never rewritten.
func TestStoreRejectsInvalidUTF8Material(t *testing.T) {
	s := New(fixture(t), testSelfPort, noPurge)
	bad := wscred.NewSecret("tok-" + string([]byte{0xff, 0xfe}))
	_, err := s.Save(bearerSlot("x", "https://x.example/"), Material{Value: bad})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("Save = %v, want ErrInvalid", err)
	}
	mustNotLeak(t, "error", err.Error(), bad)
	if _, statErr := os.Stat(s.Path()); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("store written: %v", statErr)
	}
}

func TestStoreSaveAndDeleteIfGeneration(t *testing.T) {
	authDir := fixture(t)
	s := New(authDir, testSelfPort, noPurge)
	if _, err := s.SaveIfGeneration(bearerSlot("api", "https://api.example.test/v1"), Material{Value: synth(t, "v")}, 1); !errors.Is(err, ErrStale) {
		t.Fatalf("create with a nonzero generation = %v", err)
	}
	slot, err := s.SaveIfGeneration(bearerSlot("api", "https://api.example.test/v1"), Material{Value: synth(t, "v")}, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _, gen, err := s.Lookup(slot.ID)
	if err != nil || gen != 1 {
		t.Fatalf("generation after create = %d %v", gen, err)
	}
	edit := slot
	edit.Visibility = DefaultShared
	if _, err := s.SaveIfGeneration(edit, Material{}, gen+1); !errors.Is(err, ErrStale) {
		t.Fatalf("edit at a future generation = %v", err)
	}
	if _, err := s.SaveIfGeneration(edit, Material{}, gen); err != nil {
		t.Fatalf("edit at the current generation: %v", err)
	}
	// The edit bumped the generation: the old one is now stale for both.
	if _, err := s.SaveIfGeneration(slot, Material{}, gen); !errors.Is(err, ErrStale) {
		t.Fatalf("replayed edit = %v", err)
	}
	if err := s.DeleteIfGeneration(slot.ID, gen); !errors.Is(err, ErrStale) {
		t.Fatalf("stale delete = %v", err)
	}
	if got, _, _, err := s.Lookup(slot.ID); err != nil || got.Visibility != DefaultShared {
		t.Fatalf("stale calls changed the slot: %+v %v", got, err)
	}
	missing := bearerSlot("api", "https://api.example.test/v1")
	missing.ID = "slt_" + strings.Repeat("0", 32)
	if _, err := s.SaveIfGeneration(missing, Material{Value: synth(t, "v")}, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("edit of a missing slot = %v", err)
	}
	if err := s.DeleteIfGeneration(slot.ID, gen+1); err != nil {
		t.Fatalf("delete at the current generation: %v", err)
	}
	if _, _, _, err := s.Lookup(slot.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted slot still present: %v", err)
	}
}

func TestStoreNewWithKeyringUsesGivenHandle(t *testing.T) {
	authDir := fixture(t)
	// No keyring exists yet: the handle is returned with an absent-keyring
	// error, and the first save mints it through Ensure.
	k, _ := wssecret.OpenWithProtector(authDir, testProtector)
	if k == nil {
		t.Fatal("no keyring handle")
	}
	s := NewWithKeyring(authDir, testSelfPort, noPurge, k)
	slot := mustSave(t, s, bearerSlot("api", "https://api.example.test/v1"), Material{Value: synth(t, "v")})
	if got, _, _, err := New(authDir, testSelfPort, noPurge).Lookup(slot.ID); err != nil || got.ID != slot.ID {
		t.Fatalf("reopen: %+v %v", got, err)
	}
	if _, err := NewWithKeyring(authDir, testSelfPort, noPurge, nil).List(); err == nil {
		t.Fatal("nil keyring opened the sealed file")
	}
}
