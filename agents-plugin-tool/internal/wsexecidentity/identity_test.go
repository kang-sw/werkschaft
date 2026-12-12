package wsexecidentity

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestIdentityEnvironmentHelper(t *testing.T) {
	if os.Getenv("WS_IDENTITY_TEST_HELPER") != "1" {
		return
	}
	if err := VerifyEnvironment(os.Stdout); err != nil {
		os.Exit(19)
	}
	// The side effect must never happen after a failed hash check.
	os.Stdout.Write([]byte{1})
	os.Exit(0)
}

func TestIdentityEnvironmentOptInAndFailClosed(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sum, err := Hash(self)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, expected, want string
		success              bool
	}{
		{"legacy", "", string([]byte{1}), true},
		{"bound", sum, LinePrefix + sum + "\n" + string([]byte{1}), true},
		{"mismatch", strings.Repeat("0", 64), "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(self, "-test.run=^TestIdentityEnvironmentHelper$")
			for _, e := range os.Environ() {
				if !strings.HasPrefix(e, ExpectedEnvironment+"=") {
					cmd.Env = append(cmd.Env, e)
				}
			}
			cmd.Env = append(cmd.Env, "WS_IDENTITY_TEST_HELPER=1", ExpectedEnvironment+"="+tc.expected)
			out, err := cmd.Output()
			if (err == nil) != tc.success || string(out) != tc.want {
				t.Fatalf("out=%q err=%v", out, err)
			}
		})
	}
}

func TestIdentityLineLeavesReadinessUntouched(t *testing.T) {
	sum := strings.Repeat("a", 64)
	for _, tail := range []string{string([]byte{1}), "{\"schema\":1}\n"} {
		b := bytes.NewBufferString(LinePrefix + sum + "\n" + tail)
		if err := ReadLine(b, sum); err != nil {
			t.Fatal(err)
		}
		if b.String() != tail {
			t.Fatalf("tail=%q", b.String())
		}
	}
}

func TestIdentityAwaitCancellation(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Await(ctx, r, strings.Repeat("a", 64)); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestIdentityRejectsMissingAndWrongLine(t *testing.T) {
	for _, line := range []string{"", LinePrefix + strings.Repeat("b", 64) + "\n"} {
		if err := ReadLine(strings.NewReader(line), strings.Repeat("a", 64)); err == nil {
			t.Fatal("accepted unverified line")
		}
	}
	if err := ReadLine(strings.NewReader(""), ""); err != io.EOF {
		t.Fatal(err)
	}
}
