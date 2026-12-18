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
			t.Fatalf("got %q, want %q", got, want)
		}
		got := s.environ()
		got[0] = "mutated"
		if !reflect.DeepEqual(s.env.list, env) {
			t.Fatal("snapshot mutated")
		}
	}
	s := &Server{}
	if got, want := s.environ(), wspathenv.DarwinFallback(os.Environ()); !reflect.DeepEqual(got, want) {
		t.Fatalf("ambient got %q, want %q", got, want)
	}
}
