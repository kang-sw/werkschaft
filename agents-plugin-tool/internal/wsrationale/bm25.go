package wsrationale

import (
	"context"
	"math"
	"unicode"
	"unicode/utf8"
)

const (
	bm25K1 = 1.2
	bm25B  = 0.75
)

// tokenize lowercases and splits on any non-alphanumeric character, dropping
// tokens shorter than 2 characters.
func tokenize(s string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) >= 2 {
			out = append(out, string(cur))
		}
		cur = cur[:0]
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur = append(cur, unicode.ToLower(r))
			continue
		}
		flush()
	}
	flush()
	return out
}

// lowerAlnum maps an ASCII letter or digit to its lowercase form and every
// other byte to 0.
var lowerAlnum = func() (t [256]byte) {
	for c := 0; c < utf8.RuneSelf; c++ {
		if isASCIIAlnum(byte(c)) {
			t[c] = byte(unicode.ToLower(rune(c)))
		}
	}
	return t
}()

// nextToken scans s from pos for the next token tokenize would return. It
// returns the token, built in buf, and the position to continue from. An empty
// token means that s has no more. The token length bound counts runes, so one
// letter of several bytes is still dropped.
func nextToken(s string, pos int, buf []byte) (tok []byte, next int) {
	buf = buf[:0]
	runes := 0
	for pos < len(s) {
		if c := s[pos]; c < utf8.RuneSelf {
			pos++
			if lower := lowerAlnum[c]; lower != 0 {
				buf = append(buf, lower)
				runes++
				continue
			}
		} else {
			r, size := utf8.DecodeRuneInString(s[pos:])
			pos += size
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				buf = utf8.AppendRune(buf, unicode.ToLower(r))
				runes++
				continue
			}
		}
		if runes >= 2 {
			return buf, pos
		}
		buf, runes = buf[:0], 0
	}
	if runes < 2 {
		buf = buf[:0]
	}
	return buf, pos
}

// forEachToken calls fn with each token of s, in tokenize's order, until fn
// returns false. A token is valid only during its call. buf is scratch, and the
// possibly grown scratch is returned for reuse.
func forEachToken(s string, buf []byte, fn func(tok []byte) bool) []byte {
	for pos := 0; ; {
		buf, pos = nextToken(s, pos, buf)
		if len(buf) == 0 || !fn(buf) {
			return buf
		}
	}
}

// bm25 holds the corpus statistics needed to score any record against a query.
// IDF is computed over the whole scanned corpus, not a filtered subset.
type bm25 struct {
	idf   map[string]float64
	avgdl float64
}

// newBM25 builds corpus statistics over every record's ranking document: its
// text plus its commit subject or ticket title, both carried on Subject. The
// two never share a token, so they are scanned one after the other.
func newBM25(ctx context.Context, records []Record) (bm25, error) {
	if err := ctx.Err(); err != nil {
		return bm25{}, err
	}
	n := len(records)
	// Terms are numbered in first-seen order. df counts the records with a
	// term, and lastDoc is the last record counted for it.
	termID := map[string]int{}
	var df, lastDoc []int
	total := 0
	var doc, docLen int
	var ctxErr error
	visit := func(tok []byte) bool {
		if docLen%ctxCheckStride == 0 {
			if ctxErr = ctx.Err(); ctxErr != nil {
				return false
			}
		}
		docLen++
		id, ok := termID[string(tok)]
		switch {
		case !ok:
			termID[string(tok)] = len(df)
			df = append(df, 1)
			lastDoc = append(lastDoc, doc)
		case lastDoc[id] != doc:
			df[id]++
			lastDoc[id] = doc
		}
		return true
	}
	var buf []byte
	for i := range records {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return bm25{}, err
			}
		}
		doc, docLen = i, 0
		buf = forEachToken(records[i].Text, buf, visit)
		if ctxErr == nil {
			buf = forEachToken(records[i].Subject, buf, visit)
		}
		if ctxErr != nil {
			return bm25{}, ctxErr
		}
		total += docLen
	}
	idf := make(map[string]float64, len(termID))
	termIdx := 0
	for term, id := range termID {
		if termIdx%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return bm25{}, err
			}
		}
		termIdx++
		idf[term] = math.Log(1 + (float64(n)-float64(df[id])+0.5)/(float64(df[id])+0.5))
	}
	avgdl := 0.0
	if n > 0 {
		avgdl = float64(total) / float64(n)
	}
	return bm25{idf: idf, avgdl: avgdl}, nil
}

// score returns the BM25 score of one record's document against the query
// tokens.
func (b bm25) score(queryTokens []string, rec Record) float64 {
	if len(queryTokens) == 0 {
		return 0
	}
	// One count per query position, so a repeated query token adds its term
	// score once per repetition.
	var stack [16]int
	counts := stack[:]
	if len(queryTokens) > len(stack) {
		counts = make([]int, len(queryTokens))
	}
	var scratch [64]byte
	docLen := 0
	for _, field := range [...]string{rec.Text, rec.Subject} {
		tok := scratch[:0]
		for pos := 0; ; {
			tok, pos = nextToken(field, pos, tok)
			if len(tok) == 0 {
				break
			}
			docLen++
			for i, q := range queryTokens {
				if string(tok) == q {
					counts[i]++
				}
			}
		}
	}
	if docLen == 0 {
		return 0
	}
	dl := float64(docLen)
	var s float64
	for i, q := range queryTokens {
		f := float64(counts[i])
		if f == 0 {
			continue
		}
		idf := b.idf[q]
		denom := f + bm25K1*(1-bm25B+bm25B*dl/b.avgdl)
		s += idf * (f * (bm25K1 + 1)) / denom
	}
	return s
}
