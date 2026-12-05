package wsinsights

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

var passLine = regexp.MustCompile(`^clean(?: with [0-9]+ minor remaining)?: \S(?:.*\S)?$`)
var fixLine = regexp.MustCompile(`^non-clean: [0-9]+ critical/important: \S(?:.*\S)?$`)

func reviewVerdict(text string) string {
	lines := strings.Split(text, "\n")
	line := ""
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			line = strings.TrimSuffix(lines[i], "\r")
			break
		}
	}
	if passLine.MatchString(line) {
		return "PASS"
	}
	if fixLine.MatchString(line) {
		return "NEEDS_FIX"
	}
	return ""
}

// Match only the fixed first-line runner header, never an output tail, quoted
// message, or a verdict copied into mail. Accept the prefix alone in fixtures
// and legacy notices, and the current "[ws exec] <id> " envelope in production.
func execOutcome(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	if strings.HasPrefix(line, "[ws exec] ") {
		_, line, _ = strings.Cut(strings.TrimPrefix(line, "[ws exec] "), " ")
	}
	for _, prefix := range []string{"exited with code ", "was ended by signal "} {
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			end := 0
			for end < len(rest) && ((rest[end] >= '0' && rest[end] <= '9') || (end == 0 && rest[end] == '-')) {
				end++
			}
			if end == 0 || (end < len(rest) && rest[end] != ' ' && rest[end] != '.') {
				return "unknown"
			}
			n, err := strconv.Atoi(rest[:end])
			if err != nil {
				return "unknown"
			}
			if prefix == "exited with code " && n == 0 {
				return "ok"
			}
			return "failed"
		}
	}
	if strings.HasPrefix(line, "failed to start: ") || strings.HasPrefix(line, "was lost: ") {
		return "failed"
	}
	if line == "was stopped" || strings.HasPrefix(line, "was stopped.") || strings.HasPrefix(line, "was stopped after ") {
		return "ok"
	}
	return "unknown"
}

// No text heuristic or tool failure count implies a failed turn. These are
// explicit provider reasons; cancellation/stop and unknown reasons stay out.
func turnFailed(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "error", "failed", "failure", "api_error", "provider_error", "model_error", "login", "usage_limit", "rate_limit", "rate_limit_error":
		return true
	}
	return false
}

func inputKind(text string) (voice, answer bool) {
	blocks, ok := wsinbox.ParseUserMessages(text)
	if !ok {
		return false, strings.HasPrefix(text, "<wb:answers")
	}
	for _, b := range blocks {
		body := b.Text
		if b.At != "" || (len(blocks) == 1 && !strings.Contains(text, "<ws:user")) {
			v, rest := wsinbox.ParseVoiceInput(body)
			voice = voice || v
			body = rest
		}
		answer = answer || strings.HasPrefix(body, "<wb:answers")
	}
	return
}

func toolBuckets(s Session, at int64, summary *wslive.ToolSummary) []ToolBucket {
	byName := map[string]ToolBucket{}
	add := func(name string, calls, failed, unknown int64) {
		name = strings.TrimSpace(name)
		b := byName[name]
		b.ToolKey = ToolKey{FloorDay(at), s.Workspace, s.Harness, name}
		b.Calls += calls
		b.Failed += failed
		b.UnattributedFailures += unknown
		byName[name] = b
	}
	for _, t := range summary.Tools {
		add(t.Name, int64(t.Calls), 0, 0)
	}
	if summary.OtherCalls > 0 {
		add("", int64(summary.OtherCalls), 0, 0)
	}
	var attributed int64
	for _, batch := range summary.Batches {
		var known int64
		for _, call := range batch.CallArgs {
			if call.Failed {
				add(call.Name, 0, 1, 0)
				known++
				attributed++
			}
		}
		// A single-name batch can attribute every failed call even if the
		// legacy summary has no per-call records. Mixed batches cannot.
		if len(batch.Names) == 1 && int64(batch.Failed) > known {
			n := int64(batch.Failed) - known
			add(batch.Names[0], 0, n, 0)
			attributed += n
		}
	}
	if int64(summary.Failed) > attributed {
		add("", 0, 0, int64(summary.Failed)-attributed)
	}
	out := make([]ToolBucket, 0, len(byName))
	for _, b := range byName {
		out = append(out, b)
	}
	return out
}
