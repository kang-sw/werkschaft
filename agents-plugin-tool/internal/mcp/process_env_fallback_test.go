package mcp

import (
	"os"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wspathenv"
)

func TestProcessEnvironmentFallback(t *testing.T) {
	t.Parallel()

	for _, env := range [][]string{{"PATH=/usr/bin:/bin", "K=value"}, {"PATH="}, {"K=value"}} {
		s := &Server{env: newProcEnv(env)}
		want := wspathenv.DarwinFallback(env)
		if got := s.Environ(); !reflect.DeepEqual(got, want) {
			t.Fatal("a lead's subprocess environment is not its own with the PATH fallback")
		}
		got := s.environ()
		got[0] = "mutated"
		if !reflect.DeepEqual(s.env.list, env) {
			t.Fatal("snapshot mutated")
		}
	}
	s := &Server{}
	if got, want := s.environ(), wspathenv.DarwinFallback(os.Environ()); !reflect.DeepEqual(got, want) {
		t.Fatal("the ambient environment is not the process's own with the PATH fallback")
	}
}
