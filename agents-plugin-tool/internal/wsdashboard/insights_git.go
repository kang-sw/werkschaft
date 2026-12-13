package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsreview"
)

// A single local-only cat-file process supplies the review-track snapshot,
// commit graph, ticket archive trees, and ledger head dates. Interactive
// requests never call this reader. Objects are cached for this refresh only.
type insightsGitObject struct {
	id, kind string
	data     []byte
}
type insightsGitReader struct {
	input  io.WriteCloser
	output *bufio.Reader
	cache  map[string]insightsGitObject
}

var errInsightsMissingObject = errors.New("git object missing")

func (g *insightsGitReader) object(spec string) (insightsGitObject, error) {
	if v, ok := g.cache[spec]; ok {
		return v, nil
	}
	if strings.ContainsAny(spec, "\r\n") {
		return insightsGitObject{}, os.ErrInvalid
	}
	if _, err := io.WriteString(g.input, spec+"\n"); err != nil {
		return insightsGitObject{}, err
	}
	line, err := g.output.ReadString('\n')
	if err != nil {
		return insightsGitObject{}, err
	}
	fields := strings.Fields(line)
	if len(fields) == 2 && fields[1] == "missing" {
		return insightsGitObject{}, errInsightsMissingObject
	}
	if len(fields) != 3 {
		return insightsGitObject{}, fmt.Errorf("invalid git batch header %q", line)
	}
	n, err := strconv.Atoi(fields[2])
	if err != nil || n < 0 || n > 64<<20 {
		return insightsGitObject{}, fmt.Errorf("invalid git object size")
	}
	raw := make([]byte, n+1)
	if _, err = io.ReadFull(g.output, raw); err != nil {
		return insightsGitObject{}, err
	}
	if raw[n] != '\n' {
		return insightsGitObject{}, fmt.Errorf("invalid git batch terminator")
	}
	v := insightsGitObject{fields[0], fields[1], raw[:n]}
	g.cache[spec] = v
	return v, nil
}

type insightsCommit struct {
	id      string
	at      int64
	parents []string
	subject string
}

func (g *insightsGitReader) commit(spec string) (insightsCommit, error) {
	v, err := g.object(spec)
	if err != nil {
		return insightsCommit{}, err
	}
	if v.kind != "commit" {
		return insightsCommit{}, fmt.Errorf("expected commit for %q", spec)
	}
	c := insightsCommit{id: v.id}
	headers, message, _ := strings.Cut(string(v.data), "\n\n")
	for _, line := range strings.Split(headers, "\n") {
		if strings.HasPrefix(line, "parent ") {
			c.parents = append(c.parents, strings.TrimPrefix(line, "parent "))
		}
		if strings.HasPrefix(line, "committer ") {
			f := strings.Fields(line)
			if len(f) >= 3 {
				seconds, e := strconv.ParseInt(f[len(f)-2], 10, 64)
				if e != nil {
					return c, e
				}
				c.at = seconds * 1000
			}
		}
	}
	c.subject, _, _ = strings.Cut(message, "\n")
	return c, nil
}

func (g *insightsGitReader) donePaths(commit string) (map[string]bool, error) {
	out := map[string]bool{}
	v, err := g.object(commit + ":" + wsdoc.TicketsDir + "/.done")
	if errors.Is(err, errInsightsMissingObject) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if v.kind != "tree" {
		return nil, fmt.Errorf("ticket archive is not a tree")
	}
	hashBytes := len(v.id) / 2
	raw := v.data
	for len(raw) > 0 {
		zero := bytes.IndexByte(raw, 0)
		if zero < 0 || len(raw) < zero+1+hashBytes {
			return nil, fmt.Errorf("malformed git tree")
		}
		mode, name, ok := strings.Cut(string(raw[:zero]), " ")
		if !ok {
			return nil, fmt.Errorf("malformed git tree entry")
		}
		if mode != "40000" && strings.HasSuffix(name, ".md") {
			out[name] = true
		}
		// The hash bytes are consumed even though only archive membership matters.
		raw = raw[zero+1+hashBytes:]
	}
	return out, nil
}

// ancestor checks reachability in the same cat-file process, including reset
// tips no longer reachable from the review track.
func (g *insightsGitReader) ancestor(old, new string) (bool, error) {
	seen := map[string]bool{}
	todo := []string{new}
	for len(todo) > 0 {
		key := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if key == old {
			return true, nil
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		c, err := g.commit(key)
		if err != nil {
			return false, err
		}
		todo = append(todo, c.parents...)
	}
	return false, nil
}

func readInsightsGit(parent context.Context, root string, s insightsProjectState) (result insightsProjectState, err error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	insightsFileOperation("review-policy-read")
	raw, e := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if e != nil && !os.IsNotExist(e) {
		return s, e
	}
	track := wsreview.ParseAgentsReviewPolicy(string(raw)).ReviewTrack
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, wsgit.Executable(), "-C", root, "cat-file", "--batch"))
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	stdin, e := cmd.StdinPipe()
	if e != nil {
		return s, e
	}
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return s, e
	}
	insightsFileOperation("git-spawn")
	if e = cmd.Start(); e != nil {
		return s, e
	}
	defer func() {
		_ = stdin.Close()
		if err != nil {
			cancel()
		}
		waitErr := cmd.Wait()
		if err == nil {
			err = waitErr
		}
	}()
	g := &insightsGitReader{input: stdin, output: bufio.NewReader(stdout), cache: map[string]insightsGitObject{}}
	if track == "" {
		insightsFileOperation("origin-head-read")
		symbolic, e := os.ReadFile(filepath.Join(root, ".git", "refs", "remotes", "origin", "HEAD"))
		if e != nil && !os.IsNotExist(e) {
			return s, e
		}
		if v := strings.TrimSpace(string(symbolic)); strings.HasPrefix(v, "ref: refs/remotes/origin/") {
			track = strings.TrimPrefix(v, "ref: refs/remotes/origin/")
		}
		if track == "" {
			for _, candidate := range []string{"main", "master"} {
				if _, e = g.commit("refs/heads/" + candidate); e == nil {
					track = candidate
					break
				}
				if !errors.Is(e, errInsightsMissingObject) {
					return s, e
				}
			}
		}
	}
	if track == "" {
		return s, fmt.Errorf("no review track")
	}
	head, e := g.commit("refs/heads/" + track)
	if e != nil {
		return s, e
	}
	s.track = track
	ledgerPath, _ := filepath.Rel(root, wsreview.LedgerPath(root))
	ledger, e := g.object(head.id + ":" + filepath.ToSlash(ledgerPath))
	if e == nil {
		s.hasLedger = true
		for _, line := range strings.Split(string(ledger.data), "\n") {
			entry, ok := wsreview.ParseLatest(line)
			if !ok || (entry.Verdict != "pass" && entry.Verdict != "concern" && entry.Verdict != "block") {
				continue
			}
			c, ce := g.commit(entry.Head)
			// An unreachable/missing old object is not a fabricated zero verdict.
			if ce != nil {
				return s, fmt.Errorf("ledger head %s: %w", entry.Head, ce)
			}
			s.ledger = append(s.ledger, insightsLedgerEvent{c.at, entry.Verdict})
		}
	} else if !errors.Is(e, errInsightsMissingObject) {
		return s, e
	}
	seen := map[string]bool{}
	todo := []string{head.id}
	oldest := s.until
	for len(todo) > 0 {
		if ctx.Err() != nil {
			return s, ctx.Err()
		}
		key := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[key] {
			continue
		}
		seen[key] = true
		c, ce := g.commit(key)
		if ce != nil {
			return s, ce
		}
		if c.at < s.since {
			continue
		}
		todo = append(todo, c.parents...)
		if c.at >= s.until {
			continue
		}
		oldest = min(oldest, c.at)
		lower := strings.ToLower(c.subject)
		ev := insightsProjectEvent{at: c.at, revert: strings.HasPrefix(c.subject, "Revert") || strings.HasPrefix(lower, "revert:"), hotfix: strings.Contains(lower, "hotfix")}
		current, ce := g.donePaths(c.id)
		if ce != nil {
			return s, ce
		}
		previous := map[string]bool{}
		if len(c.parents) > 0 {
			previous, ce = g.donePaths(c.parents[0])
			if ce != nil {
				return s, ce
			}
		}
		for path := range current {
			if !previous[path] {
				ev.done = append(ev.done, path)
			}
		}
		s.events = append(s.events, ev)
	}
	// Coverage begins at repository creation when the graph ends inside the
	// horizon; otherwise it begins at the requested retained cutoff.
	if len(seen) > 0 && oldest > s.since {
		hasOlder := false
		for key := range seen {
			c, ce := g.commit(key)
			if ce != nil {
				return s, ce
			}
			if c.at < s.since {
				hasOlder = true
				break
			}
		}
		if !hasOlder {
			s.since = oldest
		}
	}
	insightsFileOperation("track-reflog-read")
	reflog, e := os.ReadFile(filepath.Join(root, ".git", "logs", "refs", "heads", filepath.FromSlash(track)))
	if e == nil {
		s.reflog = true
		for _, line := range strings.Split(string(reflog), "\n") {
			header, message, ok := strings.Cut(line, "\t")
			if !ok || !strings.HasPrefix(message, "reset:") {
				continue
			}
			f := strings.Fields(header)
			if len(f) < 4 {
				continue
			}
			seconds, pe := strconv.ParseInt(f[len(f)-2], 10, 64)
			if pe != nil {
				return s, pe
			}
			at := seconds * 1000
			if at < s.since || at >= s.until || f[0] == f[1] {
				continue
			}
			forward, ae := g.ancestor(f[0], f[1])
			if ae != nil {
				return s, ae
			}
			if !forward {
				s.resets = append(s.resets, at)
			}
		}
	} else if !os.IsNotExist(e) {
		return s, e
	}
	return s, nil
}
