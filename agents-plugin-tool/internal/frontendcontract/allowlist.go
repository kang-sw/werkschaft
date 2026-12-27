package frontendcontract

import (
	"bufio"
	"fmt"
	"io"
	"path"
	"strings"
)

// DebtCeiling is lowered whenever debt rows retire. Adapters do not consume it.
const DebtCeiling = 234

type Allowance struct{ Rule, File, Symbol, Kind, Reason, Retire string }

func (a Allowance) Key() string { return a.Rule + "\t" + a.File + "\t" + a.Symbol }

var rules = words("post-write-read raf scroll-listener scroll-listener-read read-phase-write read-phase-unresolved")

func ReadAllowlist(r io.Reader) ([]Allowance, error) {
	scanner := bufio.NewScanner(r)
	var out []Allowance
	seen := map[string]bool{}
	line := 0
	for scanner.Scan() {
		line++
		s := scanner.Text()
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		fields := strings.Split(s, "\t")
		if len(fields) != 6 {
			return nil, fmt.Errorf("allowlist:%d: want six tab-separated columns", line)
		}
		for _, f := range fields {
			if strings.TrimSpace(f) == "" || strings.ContainsAny(f, "*?") {
				return nil, fmt.Errorf("allowlist:%d: empty field or wildcard", line)
			}
		}
		a := Allowance{fields[0], fields[1], fields[2], fields[3], fields[4], fields[5]}
		if a.Rule == "post-write-read" && a.Kind != "adapter" {
			return nil, fmt.Errorf("allowlist:%d: post-write-read requires adapter kind", line)
		}
		if !rules[a.Rule] || (a.Kind != "adapter" && a.Kind != "debt") {
			return nil, fmt.Errorf("allowlist:%d: unknown rule or kind", line)
		}
		if path.Clean(a.File) != a.File || strings.HasPrefix(a.File, "/") || strings.HasPrefix(a.File, "../") || strings.Contains(a.File, "\\") {
			return nil, fmt.Errorf("allowlist:%d: file must be exact module-relative path", line)
		}
		if seen[a.Key()] {
			return nil, fmt.Errorf("allowlist:%d: duplicate %s", line, a.Key())
		}
		seen[a.Key()] = true
		out = append(out, a)
	}
	return out, scanner.Err()
}
func Validate(vs []Violation, as []Allowance, ceiling int) []string {
	used := map[string]bool{}
	entries := map[string]Allowance{}
	debt := 0
	for _, a := range as {
		entries[a.Key()] = a
		if a.Kind == "debt" {
			debt++
		}
	}
	var errors []string
	if debt != ceiling {
		errors = append(errors, fmt.Sprintf("debt rows %d differ from ceiling %d (lower the ceiling when retiring rows)", debt, ceiling))
	}
	reported := map[string]bool{}
	for _, v := range vs {
		if _, ok := entries[v.Key()]; ok {
			used[v.Key()] = true
		} else if key, ok := callerAllowance(v, entries); ok {
			used[key] = true
		} else if s := v.String(); !reported[s] {
			reported[s] = true
			errors = append(errors, s)
		}
	}
	for _, a := range as {
		if !used[a.Key()] {
			errors = append(errors, "stale allowlist row: "+a.Key())
		}
	}
	return errors
}

// callerAllowance matches the nearest caller row on the violation's scroll
// path: same rule and file, named, and never (top), so a (top) row cannot act
// as a file-wide exemption for helpers.
func callerAllowance(v Violation, entries map[string]Allowance) (string, bool) {
	for i := len(v.Callers) - 1; i >= 0; i-- {
		c := v.Callers[i]
		if c.File != v.File || c.Symbol == "" || c.Symbol == "(top)" {
			continue
		}
		key := v.Rule + "\t" + c.File + "\t" + c.Symbol
		if _, ok := entries[key]; ok {
			return key, true
		}
	}
	return "", false
}
