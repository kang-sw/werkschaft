package wshttpauth

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsprivfile"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The store file auth/http-auth.json is one whole-document envelope under the
// shared keyring (wssecret.PurposeHTTPAuth):
//
//	{"schema_version": 1, "envelope": {"alg": "A256GCM", "key_id": "...", "nonce": "...", "ciphertext": "..."}}
//
// The plaintext is {"slots": [...]}: each slot's metadata, its generation, and
// its secrets. Nothing is ever written unsealed. Writes stage FileName+".staged"
// and replace the file atomically; both names are in wssecret.ResetPaths.
const (
	// FileName is the store file's name inside the auth directory.
	FileName      = "http-auth.json"
	schemaVersion = 1
	envelopeAAD   = "werkschaft/http-auth.json/v1"

	// MaxSlots bounds the stored slots.
	MaxSlots       = 128
	maxFileBytes   = 1 << 20
	maxSecretBytes = 16 << 10
	idPrefix       = "slt_"
)

// Store errors. Messages name fields and fixed reasons, never secrets.
var (
	ErrNotFound = errors.New("wshttpauth: slot not found")
	// ErrReadOnly refuses a secret for a linked slot, a change of its origin
	// or method, and converting a slot to or from a linked one.
	ErrReadOnly = errors.New("wshttpauth: a linked slot takes no secret of its own and keeps its scheme, host, port, and method; delete and recreate the slot to link, unlink, or retarget it")
	// ErrNoSecret is a stored Bearer slot that holds no token and is not a
	// linked slot, so it has nothing to send.
	ErrNoSecret = fmt.Errorf("%w: a stored Bearer slot has no secret", ErrInvalid)
	// ErrSecretRequired refuses an edit that changes the target, method, or
	// injection without new secret material.
	ErrSecretRequired = errors.New("wshttpauth: changing the target, method, or injection requires entering the secret again")
	// ErrStale is a Rotate whose generation is no longer current.
	ErrStale = errors.New("wshttpauth: slot changed since it was read")
	// ErrFull refuses a slot beyond MaxSlots or a document beyond the size bound.
	ErrFull = errors.New("wshttpauth: store is full")
)

// openKeyring resolves the shared keyring for the auth directory. Tests
// replace it with an injected protector.
var openKeyring = wssecret.Open

type entry struct {
	slot       Slot
	material   Material
	generation uint64
}

// lacksSecret reports a Bearer entry without a token that is not linked. Save
// never writes one; a sealed document could still hold it.
func (e *entry) lacksSecret() bool {
	return e.slot.Method == Bearer && !e.slot.Linked && e.material.Value.IsZero()
}

// Store is the daemon-owned HTTP auth store for one auth directory; a
// process keeps exactly one per directory. It loads lazily, then serves
// every read from memory. Mutations are serialized; each writes the whole
// sealed document before it becomes visible, and nothing is written while the
// file cannot be opened.
type Store struct {
	authDir  string
	path     string
	selfPort int
	purge    func(id string) error

	// opMu serializes mutations. It is held across purge; mu is not.
	opMu sync.Mutex

	mu     sync.Mutex // guards loaded, slots and deleting; never held across purge or a write
	loaded bool
	slots  map[string]*entry // copy-on-write; published entries are immutable
	// deleting is the slot a Delete is purging; Grantable refuses it so a
	// grant validated after the purge began cannot outlive the slot.
	deleting string

	krMu            sync.Mutex // guards the keyring handle; taken after mu, never before
	keyringResolved bool
	keyring         *wssecret.Keyring
	keyringErr      error
}

// New returns the store for authDir (the directory holding credentials.json
// and the keyring). selfPort is the daemon's own port, refused as a target
// on loopback. purge removes a slot ID from every session grant list; Delete
// calls it before removing the slot and fails when it is nil or fails. purge
// must not call back into the store's mutators.
func New(authDir string, selfPort int, purge func(id string) error) *Store {
	authDir = filepath.Clean(authDir)
	return &Store{authDir: authDir, path: filepath.Join(authDir, FileName), selfPort: selfPort, purge: purge}
}

// NewWithKeyring is New with an already opened keyring handle instead of
// the shared wssecret.Open handle for authDir; a nil k fails every sealed
// read and write. Callers outside this package use it to run the store
// under a test protector (wssecret.OpenWithProtector).
func NewWithKeyring(authDir string, selfPort int, purge func(id string) error, k *wssecret.Keyring) *Store {
	s := New(authDir, selfPort, purge)
	s.keyringResolved, s.keyring = true, k
	if k == nil {
		s.keyringErr = errors.New("wshttpauth: no keyring handle")
	}
	return s
}

// Path returns the store file path.
func (s *Store) Path() string { return s.path }

// List returns every slot's metadata by target and name. It never returns
// secrets.
func (s *Store) List() ([]Slot, error) {
	cur, err := s.current()
	if err != nil {
		return nil, err
	}
	return sortedSlots(cur), nil
}

func sortedSlots(cur map[string]*entry) []Slot {
	out := make([]Slot, 0, len(cur))
	for _, e := range cur {
		out = append(out, e.slot.clone())
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.TargetURL != b.TargetURL {
			return a.TargetURL < b.TargetURL
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	return out
}

// Lookup returns a slot's metadata, its secrets, and its generation (bumped
// by every Save edit and Rotate). A linked slot returns zero material; its
// key is resolved through wscred. A Bearer slot that has no token and is not
// linked fails with ErrNoSecret; its metadata and generation still come back,
// so the owner can enter the secret again or delete it.
func (s *Store) Lookup(id string) (Slot, Material, uint64, error) {
	cur, err := s.current()
	if err != nil {
		return Slot{}, Material{}, 0, err
	}
	e := cur[id]
	if e == nil {
		return Slot{}, Material{}, 0, ErrNotFound
	}
	if e.lacksSecret() {
		return e.slot.clone(), Material{}, e.generation, fmt.Errorf("%w: slot %q (%s); enter its secret again or delete it", ErrNoSecret, e.slot.Name, id)
	}
	return e.slot.clone(), e.material, e.generation, nil
}

// Save creates a slot (empty ID; a random ID is assigned) or edits the slot
// with the same ID and name. Material is required on create. On edit, zero
// material keeps the stored secrets only while the target, plaintext opt-in,
// method, injection, token endpoint, and client ID are unchanged; otherwise
// it fails with ErrSecretRequired. An edit that changes nothing writes
// nothing. It returns the saved, canonicalized slot.
//
// A create with Linked set and zero material stores a linked slot; its target
// must be on the linked origin with the Bearer method. Editing a linked slot
// keeps it linked whether or not the caller sets Linked, and may change its
// path freely; a secret, another origin or method, or setting Linked on an
// ordinary slot fails with ErrReadOnly.
func (s *Store) Save(slot Slot, m Material) (Slot, error) {
	return s.save(slot, m, nil)
}

// SaveIfGeneration is Save bound to the generation a caller read: an edit
// proceeds only while the slot's generation still equals generation
// (otherwise ErrStale, or ErrNotFound once it is gone), and a create (empty
// ID) requires generation 0. The check and the write happen under one
// mutation lock, so no Save, Rotate, or Delete can slip between them.
func (s *Store) SaveIfGeneration(slot Slot, m Material, generation uint64) (Slot, error) {
	return s.save(slot, m, &generation)
}

func (s *Store) save(slot Slot, m Material, expect *uint64) (Slot, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	cur, err := s.current()
	if err != nil {
		return Slot{}, err
	}
	if expect != nil {
		switch old := cur[slot.ID]; {
		case slot.ID == "":
			if *expect != 0 {
				return Slot{}, ErrStale
			}
		case old == nil:
			return Slot{}, ErrNotFound
		case old.generation != *expect:
			return Slot{}, ErrStale
		}
	}
	cand := slot.clone()
	if err := validateSlot(&cand, s.selfPort); err != nil {
		return Slot{}, err
	}
	gen := uint64(1)
	if cand.ID == "" {
		if len(cur) >= MaxSlots {
			return Slot{}, ErrFull
		}
		switch {
		case cand.Linked && !m.IsZero():
			return Slot{}, ErrReadOnly
		case cand.Linked && !linkedShape(cand, m):
			return Slot{}, invalid("linked_provider", "requires a bearer slot on "+linkedScheme+"://"+linkedHost)
		case !cand.Linked && m.IsZero():
			return Slot{}, ErrSecretRequired
		}
		if cand.ID, err = newID(cur); err != nil {
			return Slot{}, err
		}
	} else {
		old := cur[cand.ID]
		if old == nil {
			return Slot{}, ErrNotFound
		}
		if cand.Name != old.slot.Name {
			return Slot{}, invalid("slot", "is immutable; delete and recreate the slot to rename it")
		}
		switch {
		case old.slot.Linked:
			if !linkedShape(cand, m) {
				return Slot{}, ErrReadOnly
			}
			cand.Linked = true
		case cand.Linked:
			return Slot{}, ErrReadOnly
		case m.IsZero():
			if old.lacksSecret() || protectedChanged(old.slot, cand) {
				return Slot{}, ErrSecretRequired
			}
			m = old.material
			cand.ExpiresAt = old.slot.ExpiresAt // the expiry belongs to the kept token
		}
		if slotEqual(old.slot, cand) && materialEqual(old.material, m) {
			return old.slot.clone(), nil
		}
		gen = old.generation + 1
	}
	if !cand.Linked {
		if err := validateMaterial(cand, m); err != nil {
			return Slot{}, err
		}
	}
	cand.ExpiresAt = cand.ExpiresAt.UTC()
	if err := conflict(cand, sortedSlots(cur)); err != nil {
		return Slot{}, err
	}
	next := copyEntries(cur)
	next[cand.ID] = &entry{slot: cand, material: m, generation: gen}
	if err := s.commit(next); err != nil {
		return Slot{}, err
	}
	return cand.clone(), nil
}

// Delete purges id from every session grant list, then removes the slot.
// A failed purge leaves the slot in place. The data lock is not held while
// purge runs.
func (s *Store) Delete(id string) error {
	return s.deleteSlot(id, nil)
}

// DeleteIfGeneration is Delete bound to the generation a caller read: it
// fails with ErrStale, purging nothing, unless the slot's generation still
// equals generation when the mutation lock is taken.
func (s *Store) DeleteIfGeneration(id string, generation uint64) error {
	return s.deleteSlot(id, &generation)
}

func (s *Store) deleteSlot(id string, expect *uint64) error {
	if s.purge == nil {
		return errors.New("wshttpauth: no session grant purge is configured; refusing to delete")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	cur, err := s.current()
	if err != nil {
		return err
	}
	if cur[id] == nil {
		return ErrNotFound
	}
	if expect != nil && cur[id].generation != *expect {
		return ErrStale
	}
	// Publish the pending deletion before purge takes the grant writers'
	// lock, so no grant validated after this point can name id.
	s.mu.Lock()
	s.deleting = id
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.deleting = ""
		s.mu.Unlock()
	}()
	if err := s.purge(id); err != nil {
		return fmt.Errorf("wshttpauth: purge session grants before delete: %w", err)
	}
	next := copyEntries(cur)
	delete(next, id)
	return s.commit(next)
}

// Grantable reports whether id names a stored slot a session may be granted:
// present and not being deleted. It takes only the data lock (never the
// mutation lock), so a grant writer may call it while Delete's purge waits
// for that writer.
func (s *Store) Grantable(id string) bool {
	if _, err := s.current(); err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slots[id] != nil && s.deleting != id
}

// Rotate replaces an interactive OAuth slot's access token (and its refresh
// token when refresh is non-zero) and expiry, only if generation is still
// current; otherwise it fails with ErrStale and changes nothing. A zero
// expires means the token does not expire.
func (s *Store) Rotate(id string, generation uint64, access, refresh wscred.Secret, expires time.Time) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	cur, err := s.current()
	if err != nil {
		return err
	}
	e := cur[id]
	if e == nil {
		return ErrNotFound
	}
	if e.slot.Method != Device && e.slot.Method != PKCE {
		return invalid("auth_method", "does not hold rotatable tokens")
	}
	if e.generation != generation {
		return ErrStale
	}
	if access.IsZero() {
		return invalid("access_token", "is required")
	}
	m := e.material
	m.AccessToken = access
	if !refresh.IsZero() {
		m.RefreshToken = refresh
	}
	slot := e.slot.clone()
	slot.ExpiresAt = expires.UTC()
	if err := validateMaterial(slot, m); err != nil {
		return err
	}
	next := copyEntries(cur)
	next[id] = &entry{slot: slot, material: m, generation: e.generation + 1}
	return s.commit(next)
}

// protectedChanged reports a change to anything that decides where a kept
// secret is sent or how it is presented.
func protectedChanged(a, b Slot) bool {
	return a.TargetURL != b.TargetURL || a.AllowHTTPPlaintext != b.AllowHTTPPlaintext ||
		a.Method != b.Method || a.Field != b.Field || a.Prefix != b.Prefix ||
		a.TokenEndpoint != b.TokenEndpoint || a.ClientID != b.ClientID
}

func slotEqual(a, b Slot) bool {
	if len(a.Scopes) != len(b.Scopes) || !a.ExpiresAt.Equal(b.ExpiresAt) {
		return false
	}
	for i := range a.Scopes {
		if a.Scopes[i] != b.Scopes[i] {
			return false
		}
	}
	a.Scopes, b.Scopes = nil, nil
	a.ExpiresAt, b.ExpiresAt = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

func materialEqual(a, b Material) bool {
	return a.Value.Reveal() == b.Value.Reveal() && a.Username.Reveal() == b.Username.Reveal() &&
		a.Password.Reveal() == b.Password.Reveal() && a.ClientSecret.Reveal() == b.ClientSecret.Reveal() &&
		a.AccessToken.Reveal() == b.AccessToken.Reveal() && a.RefreshToken.Reveal() == b.RefreshToken.Reveal()
}

func copyEntries(cur map[string]*entry) map[string]*entry {
	next := make(map[string]*entry, len(cur)+1)
	for id, e := range cur {
		next[id] = e
	}
	return next
}

func newID(cur map[string]*entry) (string, error) {
	var b [16]byte
	for range 4 {
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		id := idPrefix + hex.EncodeToString(b[:])
		if cur[id] == nil {
			return id, nil
		}
	}
	return "", errors.New("wshttpauth: could not allocate a slot ID")
}

// current returns the published slots, loading the file on first use. A
// failed load is retried on the next call and publishes nothing.
func (s *Store) current() (map[string]*entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return s.slots, nil
	}
	slots, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	s.slots, s.loaded = slots, true
	return slots, nil
}

// commit seals and writes next, then publishes it. On any failure the file
// and the published slots are unchanged.
func (s *Store) commit(next map[string]*entry) error {
	data, err := s.seal(next)
	if err != nil {
		return err
	}
	if err := s.writeFile(data); err != nil {
		return fmt.Errorf("wshttpauth: write %s: %w", s.path, err)
	}
	s.mu.Lock()
	s.slots = next
	s.mu.Unlock()
	return nil
}

func (s *Store) recoveryError(err error) error {
	return wssecret.RecoveryError("the HTTP auth file "+s.path, err)
}

func (s *Store) keyringHandle() (*wssecret.Keyring, error) {
	s.krMu.Lock()
	defer s.krMu.Unlock()
	if !s.keyringResolved {
		s.keyringResolved = true
		s.keyring, s.keyringErr = openKeyring(s.authDir)
	}
	if s.keyring == nil {
		if s.keyringErr == nil {
			s.keyringErr = errors.New("wshttpauth: no keyring handle")
		}
		return nil, s.keyringErr
	}
	return s.keyring, nil
}

func (s *Store) malformed(what string) error {
	return s.recoveryError(fmt.Errorf("the HTTP auth file %s %s; it is left untouched: %w", s.path, what, wssecret.ErrAuthFailed))
}

// outerDoc is the on-disk file.
type outerDoc struct {
	SchemaVersion int                `json:"schema_version"`
	Envelope      *wssecret.Envelope `json:"envelope"`
}

// diskDoc is the sealed plaintext. Secrets are plain strings here only;
// wscred.Secret refuses to marshal its value.
type diskDoc struct {
	Slots []diskEntry `json:"slots"`
}

type diskEntry struct {
	Slot
	Generation uint64      `json:"generation"`
	Secrets    diskSecrets `json:"secrets"`
}

type diskSecrets struct {
	Value        string `json:"value,omitempty"`
	Username     string `json:"username,omitempty"`
	Password     string `json:"password,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

// loadLocked reads and opens the file. It never writes and never mints a
// keyring. A missing file is an empty store.
func (s *Store) loadLocked() (map[string]*entry, error) {
	raw, err := readBounded(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]*entry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("wshttpauth: read %s: %w", s.path, err)
	}
	var outer outerDoc
	if decodeStrict(raw, &outer) != nil {
		return nil, s.malformed("is not a sealed HTTP auth document")
	}
	if outer.SchemaVersion > schemaVersion {
		return nil, fmt.Errorf("wshttpauth: the HTTP auth file %s was written by a newer ws version (schema %d); update ws: it is left untouched", s.path, outer.SchemaVersion)
	}
	if outer.SchemaVersion != schemaVersion || outer.Envelope == nil {
		return nil, s.malformed("has an unsupported schema_version or no envelope")
	}
	k, err := s.keyringHandle()
	if err != nil {
		return nil, s.recoveryError(err)
	}
	sealer, err := k.Sealer(wssecret.PurposeHTTPAuth)
	if err != nil {
		return nil, s.recoveryError(err)
	}
	plain, err := sealer.OpenEnvelope(*outer.Envelope, []byte(envelopeAAD))
	if err != nil {
		return nil, s.recoveryError(err)
	}
	defer clear(plain)
	var doc diskDoc
	if decodeStrict(plain, &doc) != nil {
		return nil, s.malformed("opened, but its sealed document is not of the expected shape")
	}
	if len(doc.Slots) > MaxSlots {
		return nil, s.malformed("holds more slots than this version allows")
	}
	out := make(map[string]*entry, len(doc.Slots))
	for _, d := range doc.Slots {
		if d.ID == "" || d.ID == LinkedOpenRouterID || d.Generation == 0 || out[d.ID] != nil {
			return nil, s.malformed("holds an invalid or repeated slot")
		}
		e := &entry{
			slot: d.Slot.clone(),
			material: Material{
				Value: wscred.NewSecret(d.Secrets.Value), Username: wscred.NewSecret(d.Secrets.Username),
				Password: wscred.NewSecret(d.Secrets.Password), ClientSecret: wscred.NewSecret(d.Secrets.ClientSecret),
				AccessToken: wscred.NewSecret(d.Secrets.AccessToken), RefreshToken: wscred.NewSecret(d.Secrets.RefreshToken),
			},
			generation: d.Generation,
		}
		e.slot.Linked = linkedShape(e.slot, e.material)
		out[d.ID] = e
	}
	return out, nil
}

// readBounded reads a regular file of at most maxFileBytes.
func readBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, errors.New("file is too large")
	}
	return data, nil
}

// decodeStrict decodes exactly one JSON value with no unknown members.
// Callers map its error to fixed text, since JSON errors can quote content.
func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data")
	}
	return nil
}

// seal returns the sealed file bytes for slots. It may mint the keyring, but
// only through Ensure, which probes every sealed store including this one:
// current() judges only the primary file, so a sealed .staged left beside a
// missing primary and a missing keyring must still refuse the mint.
func (s *Store) seal(slots map[string]*entry) ([]byte, error) {
	k, err := s.keyringHandle()
	if err == nil {
		err = k.Ensure()
	}
	var sealer *wssecret.Sealer
	if err == nil {
		sealer, err = k.Sealer(wssecret.PurposeHTTPAuth)
	}
	if err != nil {
		return nil, fmt.Errorf("wshttpauth: seal the HTTP auth file: %w", s.recoveryError(err))
	}
	doc := diskDoc{Slots: make([]diskEntry, 0, len(slots))}
	for _, slot := range sortedSlots(slots) {
		e := slots[slot.ID]
		m := e.material
		doc.Slots = append(doc.Slots, diskEntry{Slot: e.slot, Generation: e.generation, Secrets: diskSecrets{
			Value: m.Value.Reveal(), Username: m.Username.Reveal(), Password: m.Password.Reveal(),
			ClientSecret: m.ClientSecret.Reveal(), AccessToken: m.AccessToken.Reveal(), RefreshToken: m.RefreshToken.Reveal(),
		}})
	}
	plain, err := json.Marshal(doc)
	if err != nil {
		return nil, errors.New("wshttpauth: encode the HTTP auth document")
	}
	defer clear(plain)
	if len(plain) > maxFileBytes/2 {
		return nil, ErrFull
	}
	env, err := sealer.SealEnvelope(plain, []byte(envelopeAAD))
	if err != nil {
		return nil, fmt.Errorf("wshttpauth: seal the HTTP auth file: %w", err)
	}
	data, err := json.MarshalIndent(outerDoc{SchemaVersion: schemaVersion, Envelope: &env}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// writeFile stages data owner-only beside the file and replaces the file
// atomically. A leftover staged file is sealed and superseded, so it is
// removed first; the staged file never survives a failed write.
func (s *Store) writeFile(data []byte) (err error) {
	if err := os.MkdirAll(s.authDir, 0o700); err != nil {
		return err
	}
	staged := s.path + ".staged"
	if err := os.Remove(staged); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := wsprivfile.CreateExclusive(staged)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(staged)
		}
	}()
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		return err
	}
	if err := wsstate.AtomicReplaceFile(staged, s.path); err != nil {
		return err
	}
	syncDir(s.authDir)
	return nil
}

func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
