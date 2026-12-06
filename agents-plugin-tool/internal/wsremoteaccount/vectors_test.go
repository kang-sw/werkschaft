package wsremoteaccount

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"testing"
)

var updateVectors = flag.Bool("update", false, "regenerate deterministic account vectors")

type recordVector struct {
	Name       string          `json:"name"`
	Record     json.RawMessage `json:"record"`
	Canonical  string          `json:"canonical"`
	RecordID   string          `json:"record_id"`
	SigningKey string          `json:"signing_key"`
	Signature  string          `json:"signature"`
}
type enrollmentVector struct {
	Name         string     `json:"name"`
	Enrollment   Enrollment `json:"enrollment"`
	Canonical    string     `json:"canonical"`
	EnrollmentID string     `json:"enrollment_id"`
	SAS          string     `json:"sas"`
}
type entryVector struct {
	Seq      uint64 `json:"seq"`
	PrevHash string `json:"prev_hash"`
	RecordID string `json:"record_id"`
	Hash     string `json:"hash"`
}
type requestVector struct {
	Name       string         `json:"name"`
	SigningKey string         `json:"signing_key"`
	Method     string         `json:"method"`
	Path       string         `json:"path"`
	Body       string         `json:"body"`
	BodySHA256 string         `json:"body_sha256"`
	TS         int64          `json:"ts"`
	Nonce      string         `json:"nonce"`
	Canonical  string         `json:"canonical"`
	Headers    RequestHeaders `json:"headers"`
}
type refusalVector struct {
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	Error string          `json:"error"`
}
type appendVector struct {
	Name         string       `json:"name"`
	SignedRecord SignedRecord `json:"signed_record"`
	Seq          uint64       `json:"seq,omitempty"`
	Error        string       `json:"error,omitempty"`
	Existed      bool         `json:"existed"`
}
type rosterVector struct {
	Name     string         `json:"name"`
	RootKey  string         `json:"root_key"`
	Appends  []appendVector `json:"appends"`
	Subjects []Subject      `json:"subjects"`
}
type extendVector struct {
	Name    string  `json:"name"`
	RootKey string  `json:"root_key"`
	Base    []Entry `json:"base"`
	Entries []Entry `json:"entries"`
	Error   string  `json:"error,omitempty"`
	Head    Head    `json:"head"`
}
type accountVectors struct {
	Format      string             `json:"format"`
	Description string             `json:"description"`
	Keys        map[string]string  `json:"keys"`
	Records     []recordVector     `json:"records"`
	Enrollments []enrollmentVector `json:"enrollments"`
	EntryHashes []entryVector      `json:"entry_hashes"`
	Requests    []requestVector    `json:"requests"`
	Refusals    []refusalVector    `json:"refusals"`
	Rosters     []rosterVector     `json:"rosters"`
	Extends     []extendVector     `json:"extends"`
}

func TestAccountVectors(t *testing.T) {
	generated := generateVectors(t)
	output, err := json.MarshalIndent(generated, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	output = append(output, '\n')
	path := "testdata/account_vectors.json"
	if *updateVectors {
		if err = os.MkdirAll("testdata", 0755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, output, 0644); err != nil {
			t.Fatal(err)
		}
	}
	committed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(output, committed) {
		t.Fatal("account vectors differ; inspect the change, then run TestAccountVectors -update")
	}
	var v accountVectors
	if err = json.Unmarshal(committed, &v); err != nil {
		t.Fatal(err)
	}
	for _, c := range v.Records {
		t.Run("record/"+c.Name, func(t *testing.T) {
			var r Record
			if err := json.Unmarshal(c.Record, &r); err != nil {
				t.Fatal(err)
			}
			b, err := Canonical(r)
			if err != nil || string(b) != c.Canonical {
				t.Fatalf("canonical %s %v", b, err)
			}
			if rid(t, r) != c.RecordID {
				t.Fatal("record ID")
			}
			s := signed(t, c.SigningKey, r)
			if s.Sig != c.Signature {
				t.Fatal("signature")
			}
			if err := VerifySignature(key(c.SigningKey).Public().(ed25519.PublicKey), s); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, c := range v.Enrollments {
		t.Run("enrollment/"+c.Name, func(t *testing.T) {
			b, e := EnrollmentCanonical(c.Enrollment)
			id, _ := EnrollmentID(c.Enrollment)
			sas, _ := SAS(c.Enrollment)
			if e != nil || string(b) != c.Canonical || id != c.EnrollmentID || sas != c.SAS {
				t.Fatalf("enrollment: %s %s %v", id, sas, e)
			}
		})
	}
	for _, c := range v.EntryHashes {
		if EntryHash(c.Seq, c.PrevHash, c.RecordID) != c.Hash {
			t.Fatal("entry hash")
		}
	}
	for _, c := range v.Requests {
		t.Run("request/"+c.Name, func(t *testing.T) {
			if TokenHash(c.Body) != c.BodySHA256 || string(RequestCanonical(c.Method, c.Path, c.BodySHA256, c.TS, c.Nonce)) != c.Canonical {
				t.Fatal("canonical")
			}
			h, e := SignRequest(key(c.SigningKey), c.Method, c.Path, c.BodySHA256, c.TS, c.Nonce)
			if e != nil || h != c.Headers {
				t.Fatal("request signature")
			}
			if e = VerifyRequest(key(c.SigningKey).Public().(ed25519.PublicKey), c.Method, c.Path, c.BodySHA256, h); e != nil {
				t.Fatal(e)
			}
		})
	}
	for _, c := range v.Refusals {
		t.Run("refusal/"+c.Name, func(t *testing.T) {
			var r Record
			err := json.Unmarshal(c.Input, &r)
			if err == nil {
				_, err = Canonical(r)
			}
			if code(err) != c.Error {
				t.Fatalf("got %v want %s", err, c.Error)
			}
		})
	}
	for _, c := range v.Rosters {
		t.Run("roster/"+c.Name, func(t *testing.T) { checkRosterVector(t, c) })
	}
	for _, c := range v.Extends {
		t.Run("extend/"+c.Name, func(t *testing.T) {
			r, e := NewRoster(key(c.RootKey).Public().(ed25519.PublicKey))
			if e != nil {
				t.Fatal(e)
			}
			if e = r.Extend(c.Base); e != nil {
				t.Fatal(e)
			}
			before := r.Entries(0)
			e = r.Extend(c.Entries)
			if code(e) != c.Error || r.Head() != c.Head {
				t.Fatalf("Extend: %v head=%v want=%v", e, r.Head(), c.Head)
			}
			if e != nil && !reflect.DeepEqual(before, r.Entries(0)) {
				t.Fatal("failed Extend changed roster")
			}
		})
	}
	t.Logf("vectors: %d records, %d enrollments, %d hashes, %d requests, %d refusals, %d rosters, %d sync cases", len(v.Records), len(v.Enrollments), len(v.EntryHashes), len(v.Requests), len(v.Refusals), len(v.Rosters), len(v.Extends))
}
func checkRosterVector(t *testing.T, c rosterVector) *Roster {
	t.Helper()
	r, e := NewRoster(key(c.RootKey).Public().(ed25519.PublicKey))
	if e != nil {
		t.Fatal(e)
	}
	for _, step := range c.Appends {
		before := r.Head()
		entry, exists, e := r.Append(step.SignedRecord)
		if code(e) != step.Error || exists != step.Existed || (e == nil && entry.Seq != step.Seq) {
			t.Fatalf("%s: seq=%d existed=%v err=%v; want %+v", step.Name, entry.Seq, exists, e, step)
		}
		if (e != nil || exists) && r.Head() != before {
			t.Fatal("refusal/retry mutated head")
		}
	}
	if !reflect.DeepEqual(r.Subjects(), c.Subjects) {
		t.Fatalf("subjects:\n got %+v\nwant %+v", r.Subjects(), c.Subjects)
	}
	return r
}
func seedHex(name string) string { return hex.EncodeToString(key(name).Seed()) }
