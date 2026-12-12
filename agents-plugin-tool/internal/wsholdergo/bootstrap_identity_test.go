package wsholdergo

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

func TestHolderIdentityOptInOrdering(t *testing.T) {
	identity := holderBinary(t)
	root := t.TempDir()
	cmd := exec.CommandContext(integrationContext(t), identity.Path, "holder", "serve", "--kind=core", "--cache-dir="+root)
	cmd.Env = append(os.Environ(), bootstrapEnvironment+"=stdio-v1", bootstrapExpectedHash+"="+identity.Hash, bootstrapIdentityLine+"=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if err := wsexecidentity.Await(integrationContext(t), output, identity.Hash); err != nil {
		t.Fatal(err)
	}
	var record Record
	if err := json.NewDecoder(output).Decode(&record); err != nil {
		t.Fatal(err)
	}
	if err := record.Validate(""); err != nil {
		t.Fatal(err)
	}
	if record.PID != cmd.Process.Pid || record.BinaryHash != identity.Hash {
		t.Fatalf("unexpected record: %v", record)
	}
	input.Close()
	c, err := Attach(integrationContext(t), record)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	zero := int64(0)
	if _, err := c.Shutdown(integrationContext(t), ShutdownOptions{GraceMS: &zero}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestHolderIdentityMismatchNoState(t *testing.T) {
	identity := holderBinary(t)
	root := filepath.Join(t.TempDir(), "must-not-exist")
	cmd := exec.CommandContext(integrationContext(t), identity.Path, "holder", "serve", "--kind=pty", "--cache-dir="+root)
	cmd.Env = append(os.Environ(), bootstrapEnvironment+"=stdio-v1", bootstrapExpectedHash+"="+strings.Repeat("0", 64), bootstrapIdentityLine+"=1")
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.Output()
	if err == nil || len(out) != 0 {
		t.Fatalf("mismatch out=%q err=%v", out, err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("mismatch touched state: %v", err)
	}
}

func TestHolderIdentityPrepareHookReleasesBeforeReady(t *testing.T) {
	identity := holderBinary(t)
	root := t.TempDir()
	released := false
	client, err := EnsureHolder(integrationContext(t), EnsureOptions{CacheDir: root, Executable: identity, PrepareLaunch: func(_ context.Context) (ExecutableIdentity, func(), error) {
		return identity, func() { released = true }, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if !released {
		t.Fatal("publisher hook held through readiness")
	}
	zero := int64(0)
	if _, err := client.Shutdown(integrationContext(t), ShutdownOptions{GraceMS: &zero}); err != nil {
		t.Fatal(err)
	}
}
