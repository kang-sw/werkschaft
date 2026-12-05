package wsledger

import (
	"context"
	"errors"
	"testing"
)

type toolProbe struct {
	calls int
	fail  bool
}

func (r *toolProbe) RunGit(ctx context.Context, _ string, _ ...string) ([]byte, error) {
	r.calls++
	if r.fail {
		return nil, errors.New("missing git")
	}
	return []byte("git version 2.43.0\n"), nil
}
func TestToolCacheSharesSuccessAndRetriesFailures(t *testing.T) {
	cache := &ToolCache{}
	runner := &toolProbe{fail: true}
	lookups := 0
	look := func(string) (string, error) { lookups++; return "/tools/ssh-keygen", nil }
	env := []string{"PATH=/tools"}
	if _, err := cache.check(context.Background(), runner, ".", env, look); err == nil {
		t.Fatal("missing tool succeeded")
	}
	runner.fail = false
	for range 2 {
		path, err := cache.check(context.Background(), runner, ".", env, look)
		if err != nil || path != "/tools/ssh-keygen" {
			t.Fatalf("check=%s %v", path, err)
		}
	}
	if runner.calls != 2 || lookups != 1 {
		t.Fatalf("calls=%d lookups=%d", runner.calls, lookups)
	}
	if _, err := cache.check(context.Background(), runner, ".", []string{"PATH=/new"}, look); err != nil {
		t.Fatal(err)
	}
	if runner.calls != 3 || lookups != 2 {
		t.Fatalf("changed env calls=%d lookups=%d", runner.calls, lookups)
	}
}
