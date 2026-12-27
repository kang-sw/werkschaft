// Package wscomputeruse runs the daemon-owned gotto-hando desktop controller.
package wscomputeruse

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type parsedArgs struct {
	args       []string
	timeout    time.Duration
	standalone bool
}

// validate mirrors gotto-hando's exact-token option arity before looking for
// the destination. A value that happens to read "local" is not a destination.
func validate(args []string) (parsedArgs, error) {
	p := parsedArgs{timeout: 300 * time.Second}
	if len(args) < 1 || len(args) > 64 {
		return p, fmt.Errorf("args must contain 1-64 strings")
	}
	total := 0
	for _, a := range args {
		total += len(a)
		if len(a) > 64*1024 || strings.ContainsRune(a, 0) {
			return p, fmt.Errorf("argument exceeds 64 KiB or contains NUL")
		}
	}
	if total > 256*1024 {
		return p, fmt.Errorf("args exceed 256 KiB")
	}
	standalone := func(a string) bool {
		switch a {
		case "--help", "--help-macos", "--help-windows", "--help-remote", "--version":
			return true
		}
		return false
	}
	if len(args) == 1 && standalone(args[0]) {
		p.args = append([]string(nil), args...)
		p.standalone = true
		return p, nil
	}
	destSet, line, file, special := false, false, false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--bridge", "--remote-bin", "--expect-version", "--inline-captures", "--out", "--cancel-on-stdin-eof":
			return p, fmt.Errorf("option %s is managed or forbidden by Computer Use", a)
		case "-f", "--file", "--delay", "--timeout":
			i++
			if i == len(args) {
				return p, fmt.Errorf("option %s requires a value", a)
			}
			v := args[i]
			if a == "--timeout" {
				d, err := parseDuration(v)
				if err != nil {
					return p, err
				}
				p.timeout = d
				continue
			}
			if a == "-f" || a == "--file" {
				if v == "-" || v == "" {
					return p, fmt.Errorf("stdin sequence files are not supported")
				}
				file = true
			}
			p.args = append(p.args, a, v)
			continue
		case "--ping", "--request-perms":
			special = true
		case "-k", "--keep-going", "--jsonl", "--check", "--ir", "--cap-on-error", "-q", "--quiet":
		default:
			if strings.HasPrefix(a, "-") && a != "-" {
				return p, fmt.Errorf("unknown or non-standalone option: %s", a)
			}
			if !destSet {
				if a != "local" {
					return p, fmt.Errorf("Computer Use supports only destination local")
				}
				destSet = true
			} else if strings.TrimSpace(a) != "" {
				line = true
			}
		}
		p.args = append(p.args, a)
	}
	if !destSet {
		return p, fmt.Errorf("Computer Use requires destination local")
	}
	if !line && !file && !special {
		return p, fmt.Errorf("local requires a line, file, --ping, or --request-perms; stdin sequences are not supported")
	}
	return p, nil
}

func parseDuration(raw string) (time.Duration, error) { return parseOptionDuration("--timeout", raw) }

// parseOptionDuration parses gotto-hando's DUR grammar (no suffix = ms, `ms`,
// or `s`) under the 540s cap, naming option in errors.
func parseOptionDuration(option, raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	mult := 1.0
	if strings.HasSuffix(s, "ms") {
		s = strings.TrimSuffix(s, "ms")
	} else if strings.HasSuffix(s, "s") {
		s = strings.TrimSuffix(s, "s")
		mult = 1000
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0, fmt.Errorf("invalid %s duration %q", option, raw)
	}
	ms := math.Round(f * mult)
	if ms > 540000 {
		return 0, fmt.Errorf("%s exceeds 540s cap", option)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func effectiveTimeout(ctx context.Context, p parsedArgs, codeMode bool) (time.Duration, string, error) {
	return timeoutAt(ctx, p, codeMode, time.Now())
}

func timeoutAt(ctx context.Context, p parsedArgs, codeMode bool, now time.Time) (time.Duration, string, error) {
	d := p.timeout
	if codeMode {
		if end, ok := ctx.Deadline(); ok {
			budget := end.Sub(now) - 15*time.Second
			if budget < 5*time.Second {
				return 0, "", fmt.Errorf("remaining ws/do budget is below 5s after 15s cleanup reserve")
			}
			if d > budget {
				return budget, fmt.Sprintf("[timeout clamped to %s by remaining ws/do budget]\n", budget), nil
			}
		}
	}
	return d, "", nil
}
