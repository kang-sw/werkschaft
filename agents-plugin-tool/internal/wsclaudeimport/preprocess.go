package wsclaudeimport

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
)

type PreprocessOptions struct {
	LineCapBytes      int
	DigestBudgetBytes int
	PartMaxBytes      int64
}

// Preprocess streams a bounded prefix and retains only the goal and recent turns.
func Preprocess(ctx context.Context, r io.Reader, opts PreprocessOptions) (Preprocessed, error) {
	return preprocess(ctx, r, opts, MaxSourceBytes)
}
func preprocess(ctx context.Context, r io.Reader, o PreprocessOptions, max int64) (p Preprocessed, err error) {
	if o.LineCapBytes <= 0 {
		o.LineCapBytes = 4 << 20
	}
	if o.DigestBudgetBytes <= 0 {
		o.DigestBudgetBytes = DigestBudgetBytes
	}
	if o.PartMaxBytes <= 0 {
		o.PartMaxBytes = SnapshotPartMaxBytes
	}
	// The hash sees every byte the reader consumes; preprocessing reads to
	// EOF, so it covers exactly [0, SourceSize) in the same streaming pass.
	hash := sha256.New()
	br := bufio.NewReaderSize(io.TeeReader(io.LimitReader(r, max+1), hash), 32<<10)
	var recent []string
	used := 0
	goal := ""
	add := func(s string) {
		s = truncateBytes(strings.ToValidUTF8(s, ""), o.DigestBudgetBytes/4)
		if s == "" {
			return
		}
		p.Stats.Turns++
		recent = append(recent, s)
		used += len(s) + 1
		for used > o.DigestBudgetBytes/2 && len(recent) > 0 {
			used -= len(recent[0]) + 1
			recent[0] = ""
			recent = recent[1:]
			p.Stats.ElidedTurns++
		}
	}
	var start, length int64
	closePart := func() {
		if length > 0 {
			p.Parts = append(p.Parts, PartRange{start, length})
			if length > FSReadScanCapBytes {
				p.Caveats = append(p.Caveats, "A snapshot part exceeds 64 MiB; text reads cannot reach lines beyond its first 64 MiB.")
			}
			start += length
			length = 0
		}
	}
	for {
		var line []byte
		var n int64
		oversized := false
		var e error
		for {
			if err = ctx.Err(); err != nil {
				return
			}
			var chunk []byte
			chunk, e = br.ReadSlice('\n')
			n += int64(len(chunk))
			p.SourceSize += int64(len(chunk))
			if p.SourceSize > max {
				return p, ErrSourceTooLarge
			}
			if n > int64(o.LineCapBytes) {
				oversized = true
				line = nil
			} else if !oversized {
				line = append(line, chunk...)
			}
			if e != bufio.ErrBufferFull {
				break
			}
		}
		if n == 0 {
			if e != nil && e != io.EOF {
				return p, e
			}
			break
		}
		p.Stats.Records++
		if length > 0 && length+n > o.PartMaxBytes {
			closePart()
		}
		length += n
		if length >= o.PartMaxBytes {
			closePart()
		}
		if oversized {
			p.Stats.OversizedLines++
			p.Stats.SkippedBytes += n
			add(fmt.Sprintf("[record omitted: %d bytes]", n))
		} else {
			rec, ok := parseRecord(line)
			if ok {
				if p.SessionID == "" {
					p.SessionID = truncateBytes(rec.SessionID, 1024)
				}
				if p.Cwd == "" {
					p.Cwd = truncateBytes(rec.Cwd, 4096)
				}
				if !rec.IsSidechain && !rec.IsMeta {
					if rec.Type == "summary" && rec.Summary != "" {
						add("context: " + rec.Summary)
					}
					if rec.Type == "user" || rec.Type == "assistant" {
						var b, plain strings.Builder
						for _, x := range rec.Blocks {
							switch x.Kind {
							case "text":
								b.WriteString(x.Text)
								plain.WriteString(x.Text)
							case "tool_use":
								b.WriteString(x.Text + " " + x.Input)
							case "tool_result":
								b.WriteString(shortResult(x.Text))
							}
							b.WriteByte('\n')
						}
						text := strings.TrimSpace(b.String())
						if p.FirstPrompt == "" && rec.Type == "user" && !rec.IsLocalCommand && !rec.IsCompactSummary && strings.TrimSpace(plain.String()) != "" {
							p.FirstPrompt = truncateBytes(strings.TrimSpace(plain.String()), 16<<10)
							goal = truncateBytes("First user goal: "+p.FirstPrompt, o.DigestBudgetBytes/4)
						}
						if text != "" {
							add(rec.Type + ": " + text)
						}
					}
				}
			}
		}
		if e != nil {
			if e != io.EOF {
				return p, e
			}
			break
		}
	}
	closePart()
	marker := ""
	if p.Stats.ElidedTurns > 0 {
		marker = fmt.Sprintf("[... %d earlier turns elided ...]\n", p.Stats.ElidedTurns)
	}
	p.Digest = truncateBytes(strings.TrimSpace(goal+"\n"+marker+strings.Join(recent, "\n")), o.DigestBudgetBytes)
	p.Stats.KeptTurns = len(recent)
	copy(p.SourceSHA256[:], hash.Sum(nil))
	return p, nil
}
func shortResult(s string) string {
	if len(s) <= 2048 {
		return s
	}
	tail := len(s) - 768
	for tail < len(s) && s[tail]&0xc0 == 0x80 {
		tail++
	}
	return truncateBytes(s, 768) + fmt.Sprintf("\n[tool result: %d bytes; middle omitted]\n", len(s)) + s[tail:]
}
