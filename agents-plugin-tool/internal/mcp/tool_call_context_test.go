package mcp

import (
	"context"
	"github.com/kang-sw/devenv/internal/execjob"
	"testing"
)

func TestToolCallReasonSurvivesHarvest(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"summary", "toolSummary", "tool_summary"} {
		t.Run(key, func(t *testing.T) {
			args := map[string]any{"cmd": "echo ok", "session_key": "owner", key: "  verify the change  "}
			ctx := withToolCallContext(context.Background(), "exec.locked", args)
			s := &Server{}
			if refusal, ok := s.precheckToolArguments("exec.locked", args); !ok {
				t.Fatal(refusal)
			}
			if _, present := args[key]; present {
				t.Fatal("metadata reached handler arguments")
			}
			original := &execjob.LockSpec{Notice: "profile notice"}
			got := lockWithCallReason(ctx, original)
			if got.CallReason != "verify the change" || got.Notice != original.Notice || original.CallReason != "" {
				t.Fatalf("spec=%+v original=%+v", got, original)
			}
			nested := withToolCallContext(ctx, "exec.locked", map[string]any{"cmd": "echo nested"})
			if toolCallReason(nested) != "" || toolCallReason(ctx) != "verify the change" {
				t.Fatal("call contexts leaked")
			}
			if lockWithCallReason(ctx, nil) != nil {
				t.Fatal("unlocked launch gained a lock")
			}
		})
	}
}

func TestToolCallReasonPropertyOwnership(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"exec.locked", map[string]any{"summary": "  ", "toolSummary": " second ", "tool_summary": "third"}, "second"},
		{"exec.locked", map[string]any{"summary": false, "toolSummary": 42}, ""},
		{"compact", map[string]any{"summary": map[string]any{"state": "owned"}, "toolSummary": "description"}, "description"},
		{"compact", map[string]any{"summary": "legacy description"}, "legacy description"},
	} {
		ctx := withToolCallContext(context.Background(), tc.name, tc.args)
		if got := toolCallReason(ctx); got != tc.want {
			t.Fatalf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestToolCallReasonPrecedenceAndNormalization(t *testing.T) {
	ctx := withToolCallContext(context.Background(), "exec.locked", map[string]any{
		"cmd":         "echo ok",
		"session_key": "owner",
		"toolSummary": "  fallback\t\u200bsummary\x00line  ",
	})

	explicit := &execjob.LockSpec{CallReason: "  explicit\nreason\u200bhere  ", Notice: "keep"}
	got := lockWithCallReason(ctx, explicit)
	if got.CallReason != "explicit reason here" || got.Notice != "keep" || explicit.CallReason != "  explicit\nreason\u200bhere  " {
		t.Fatalf("explicit precedence: got=%+v original=%+v", got, explicit)
	}

	blank := &execjob.LockSpec{CallReason: " \t\n\u200b\ufeff "}
	got = lockWithCallReason(ctx, blank)
	if got.CallReason != "fallback summary line" {
		t.Fatalf("blank explicit fallback: got=%q want=%q", got.CallReason, "fallback summary line")
	}

	omitted := &execjob.LockSpec{}
	got = lockWithCallReason(ctx, omitted)
	if got.CallReason != "fallback summary line" {
		t.Fatalf("omitted explicit fallback: got=%q want=%q", got.CallReason, "fallback summary line")
	}

	emptyCtx := withToolCallContext(context.Background(), "exec.locked", map[string]any{"cmd": "echo ok"})
	got = lockWithCallReason(emptyCtx, &execjob.LockSpec{CallReason: " \u200b "})
	if got.CallReason != "" {
		t.Fatalf("both empty: got=%q want empty", got.CallReason)
	}
}
