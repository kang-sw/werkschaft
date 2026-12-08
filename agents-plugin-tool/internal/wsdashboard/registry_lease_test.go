package wsdashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRegistrationLeaseWarmWritesLocksAndExpiry(t *testing.T) {
	dir := t.TempDir()
	row := Registration{ReplyID: "leased", Project: "before"}
	if err := WriteRegistration(dir, row); err != nil {
		t.Fatal(err)
	}
	read := func(want string) {
		t.Helper()
		got, err := ReadRegistration(dir, row.ReplyID)
		if err != nil || got.Project != want {
			t.Fatalf("row=%+v %v want %s", got, err, want)
		}
	}
	read("before")
	stats, reads := registryIO("stat"), registryIO("read_file")
	for range 20 {
		read("before")
	}
	if s, r := registryIO("stat")-stats, registryIO("read_file")-reads; s != 0 || r != 0 {
		t.Fatalf("warm row stat=%d read=%d", s, r)
	}
	row.Project = "local"
	if err := WriteRegistration(dir, row); err != nil {
		t.Fatal(err)
	}
	read("local")
	external := func(project string) {
		t.Helper()
		row.Project = project
		raw, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		path := RegistrationPath(dir, row.ReplyID)
		if err := os.WriteFile(path+".external", raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".external", path); err != nil {
			t.Fatal(err)
		}
	}
	external("locked")
	unlock, err := LockRegistration(dir, row.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	read("locked")
	unlock()
	read("locked")
	external("expired")
	registrationCache.mu.Lock()
	path := RegistrationPath(dir, row.ReplyID)
	e := registrationCache.entries[path]
	e.checkedAt = time.Now().Add(-2 * time.Second)
	registrationCache.entries[path] = e
	registrationCache.mu.Unlock()
	read("expired")
	external("trylock")
	unlock, locked, err := TryLockRegistration(dir, row.ReplyID)
	if err != nil || !locked {
		t.Fatalf("lock %v %v", locked, err)
	}
	read("trylock")
	unlock()
	if err := RemoveRegistration(dir, row.ReplyID); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRegistration(dir, row.ReplyID); !os.IsNotExist(err) {
		t.Fatalf("remove=%v", err)
	}
}

func TestEndpointStatValidationAndAuthoritativeOwnership(t *testing.T) {
	dir := t.TempDir()
	ep := Endpoint{Port: 1234, Token: "first"}
	if err := writeEndpoint(dir, ep); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadEndpoint(dir); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()["file_io_stat"]
	for range 10 {
		if got, err := ReadEndpoint(dir); err != nil || got.Token != "first" {
			t.Fatalf("endpoint=%+v %v", got, err)
		}
	}
	if n := wsstate.FileIOCounters()["file_io_stat"] - before; n != 10 {
		t.Fatalf("standalone endpoint=%d stats, want 10", n)
	}
	ep.Token = "local"
	if err := writeEndpoint(dir, ep); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadEndpoint(dir); err != nil || got.Token != "local" {
		t.Fatalf("local endpoint=%+v %v", got, err)
	}
	ep.Token = "successor"
	raw, err := json.Marshal(ep)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, endpointFileName)
	if err := os.WriteFile(path+".external", raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".external", path); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadEndpoint(dir); err != nil || got.Token != "successor" {
		t.Fatalf("external successor not immediately visible: %+v %v", got, err)
	}
	removeEndpointIfOwned(dir, "local")
	if got, err := ReadEndpoint(dir); err != nil || got.Token != "successor" {
		t.Fatalf("removed successor=%+v %v", got, err)
	}
}
