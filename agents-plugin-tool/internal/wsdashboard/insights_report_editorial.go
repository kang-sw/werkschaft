package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Bounds apply before a reply can reach the renderer or file writer.
const (
	insightsEditorialVersion    = 2
	insightsEditorialReplyBytes = 64 << 10
	insightsEditorialTextRunes  = 1600
	insightsEditorialTitleRunes = 160
	insightsEditorialItems      = 8
	insightsEditorialCites      = 12
	insightsEvidencePerKind     = 12
	insightsEvidenceQuoteRunes  = 480
	insightsEvidencePackBytes   = 256 << 10
	insightsOutputCapTokens     = 8000
)

type insightsEvidence struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	SourceRef string `json:"source_ref"`
	Workspace string `json:"workspace"`
	Date      string `json:"date"`
	Time      string `json:"time"`
	Quote     string `json:"quote"`
}
type insightsEvidencePack struct {
	Snapshot InsightsOverview   `json:"snapshot"`
	Evidence []insightsEvidence `json:"evidence"`
	Metrics  map[string]string  `json:"metrics"`
}
type insightsPassage struct {
	Text     string                   `json:"text"`
	Warnings []insightsNumericWarning `json:"warnings,omitempty"`
	Cites    []string                 `json:"cites"`
}

// Additive T0 diagnostics, computed by the validator rather than trusted from the model.
type insightsNumericWarning struct {
	Code  string `json:"code"`
	Token string `json:"token"`
}
type insightsEditorialQuote struct {
	Text       string `json:"text"`
	EvidenceID string `json:"evidence_id"`
}
type insightsEditorialItem struct {
	Title   insightsPassage         `json:"title"`
	Body    insightsPassage         `json:"body"`
	Figures []insightsReportFigure  `json:"figures,omitempty"`
	Quote   *insightsEditorialQuote `json:"quote,omitempty"`
	Code    *insightsPassage        `json:"code,omitempty"`
}
type insightsEditorialSection struct {
	ID      string                  `json:"id"`
	Summary insightsPassage         `json:"summary"`
	Items   []insightsEditorialItem `json:"items"`
	// Loop and Underused belong to sections 03 and 06 respectively.
	Loop      []insightsPassage       `json:"loop,omitempty"`
	Underused []insightsEditorialItem `json:"underused,omitempty"`
}
type insightsEditorial struct {
	Sections []insightsEditorialSection `json:"sections"`
}
type insightsReportGeneration struct {
	Harness  string                       `json:"harness"`
	Model    string                       `json:"model"`
	Effort   string                       `json:"effort"`
	Language string                       `json:"language"`
	Tokens   *wsmeta.InsightsReportTokens `json:"tokens"`
}

func decodeInsightsEditorial(raw string, pack insightsEvidencePack) (*insightsEditorial, error) {
	if len(raw) > insightsEditorialReplyBytes {
		return nil, fmt.Errorf("editorial reply exceeds %d bytes", insightsEditorialReplyBytes)
	}
	var reply insightsEditorial
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&reply); err != nil {
		return nil, fmt.Errorf("editorial JSON: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("expected one editorial object")
	}
	if err := reply.validate(pack); err != nil {
		return nil, err
	}
	reply.annotateNumbers(pack)
	return &reply, nil
}

func (e insightsEditorial) validate(pack insightsEvidencePack) error {
	if len(e.Sections) != 8 {
		return fmt.Errorf("editorial must contain eight sections")
	}
	ids := map[string]insightsEvidence{}
	for _, ev := range pack.Evidence {
		if _, ok := ids[ev.ID]; ok || ev.ID == "" {
			return fmt.Errorf("duplicate or empty evidence id")
		}
		if len(pack.Evidence) > 2*insightsEvidencePerKind || utf8.RuneCountInString(ev.Quote) > insightsEvidenceQuoteRunes {
			return fmt.Errorf("evidence exceeds limit")
		}
		for _, text := range []string{ev.ID, ev.Kind, ev.SourceRef, ev.Workspace, ev.Date, ev.Time} {
			if utf8.RuneCountInString(text) > 1024 {
				return fmt.Errorf("evidence field exceeds limit")
			}
		}
		ids[ev.ID] = ev
	}
	for i, section := range e.Sections {
		if section.ID != fmt.Sprintf("%02d", i+1) {
			return fmt.Errorf("editorial sections must be ordered 01–08")
		}
		if len(section.Items) > insightsEditorialItems || len(section.Underused) > insightsEditorialItems || len(section.Loop) > insightsEditorialItems {
			return fmt.Errorf("section %s exceeds item limit", section.ID)
		}
		if len(section.Loop) > 0 && section.ID != "03" || len(section.Underused) > 0 && section.ID != "06" {
			return fmt.Errorf("unexpected section fields in %s", section.ID)
		}
		if err := validateInsightsPassage(section.Summary, insightsEditorialTextRunes, pack.Snapshot, ids); err != nil {
			return fmt.Errorf("section %s: %w", section.ID, err)
		}
		for _, p := range section.Loop {
			if err := validateInsightsPassage(p, insightsEditorialTitleRunes, pack.Snapshot, ids); err != nil {
				return err
			}
		}
		items := append(append([]insightsEditorialItem{}, section.Items...), section.Underused...)
		for _, item := range items {
			if err := validateInsightsPassage(item.Title, insightsEditorialTitleRunes, pack.Snapshot, ids); err != nil {
				return err
			}
			if err := validateInsightsPassage(item.Body, insightsEditorialTextRunes, pack.Snapshot, ids); err != nil {
				return err
			}
			if item.Code != nil {
				if section.ID != "06" {
					return fmt.Errorf("copy block outside prescriptions")
				}
				if err := validateInsightsPassage(*item.Code, insightsEditorialTextRunes, pack.Snapshot, ids); err != nil {
					return err
				}
			}
			if len(item.Figures) > 4 {
				return fmt.Errorf("too many item figures")
			}
			for _, f := range item.Figures {
				if len(f.MetricKey) > 256 || utf8.RuneCountInString(f.Label) > insightsEditorialTitleRunes {
					return fmt.Errorf("figure exceeds field limit")
				}
				if len(insightsQuotedSpans(f.Label)) > 0 {
					return fmt.Errorf("quote in figure label")
				}
				if strings.IndexFunc(f.Label, unicode.IsDigit) >= 0 {
					return fmt.Errorf("untied number in figure label")
				}
				if _, ok := insightsReportMetric(pack.Snapshot, f.MetricKey); !ok {
					return fmt.Errorf("unknown metric key %q", f.MetricKey)
				}
			}
			if item.Quote != nil {
				if section.ID != "05" && section.ID != "08" {
					return fmt.Errorf("raw quote outside incidents or ending")
				}
				if err := validateInsightsQuote(item.Quote.Text, item.Quote.EvidenceID, ids); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Keep signs, fractional prefixes and exponents in the same numeric claim as
// grouping/decimal punctuation and date/time separators. Only exact renderer
// values qualify; alternative numeric representations are not inferred.
var insightsNumber = regexp.MustCompile(`[+\-−＋－]?(?:[\p{N}]+|[.,][\p{N}]+)(?:[.,:/–-][\p{N}]+)*(?:[eE][+\-−]?[\p{N}]+)?(?:%|％)?`)
var insightsQuotedSpan = regexp.MustCompile("\"[^\"]+\"|“[^”]+”|„[^“]+“|«[^»]+»|‘[^’]+’|「[^」]+」|『[^』]+』")

// ASCII apostrophes inside words are prose, while paired single quotes use
// the same grounding and privacy path as the other quotation delimiters.
func insightsQuotedSpans(text string) []string {
	spans := insightsQuotedSpan.FindAllString(text, -1)
	runes := []rune(text)
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }
	start := -1
	for i, r := range runes {
		if r != '\'' {
			continue
		}
		before := i > 0 && word(runes[i-1])
		after := i+1 < len(runes) && word(runes[i+1])
		if start < 0 {
			if !before {
				start = i
			}
		} else if !after {
			if i > start+1 {
				spans = append(spans, string(runes[start:i+1]))
			}
			start = -1
		}
	}
	return spans
}

func validateInsightsPassage(p insightsPassage, cap int, snapshot InsightsOverview, evidence map[string]insightsEvidence) error {
	if utf8.RuneCountInString(p.Text) > cap {
		return fmt.Errorf("narrative exceeds %d character limit", cap)
	}
	if len(p.Cites) > insightsEditorialCites {
		return fmt.Errorf("too many narrative citations")
	}
	allowed := map[string]bool{}
	quotes := map[string]insightsEvidence{}
	for _, cite := range p.Cites {
		if len(cite) > 256 {
			return fmt.Errorf("citation exceeds field limit")
		}
		if ev, ok := evidence[cite]; ok {
			quotes[cite] = ev
			allowed[ev.Date] = true
			allowed[ev.Time] = true
		} else if value, ok := insightsReportMetric(snapshot, cite); ok {
			allowed[value] = true
		} else {
			return fmt.Errorf("unknown evidence id or metric key %q", cite)
		}
	}
	text := p.Text
	// Inline quotations are grounded just like explicit raw quote fields. The
	// renderer marks their whole passage full-only to remove them from downloads.
	for _, span := range insightsQuotedSpans(text) {
		inner := strings.TrimFunc(span, func(r rune) bool { return strings.ContainsRune("\"'“”„«»‘’「」『』", r) })
		found := false
		for id := range quotes {
			if validateInsightsQuote(inner, id, evidence) == nil {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("quoted span is not in cited evidence")
		}
	}

	return nil
}
func validateInsightsQuote(text, id string, evidence map[string]insightsEvidence) error {
	ev, ok := evidence[id]
	if !ok {
		return fmt.Errorf("unknown evidence id %q", id)
	}
	normalized := strings.Join(strings.Fields(text), " ")
	if normalized == "" || utf8.RuneCountInString(text) > insightsEvidenceQuoteRunes || !strings.Contains(strings.Join(strings.Fields(ev.Quote), " "), normalized) {
		return fmt.Errorf("quote is not a substring of evidence %q", id)
	}
	return nil
}

// JSON round-trip redacts model strings without damaging JSON escape syntax.
func redactInsightsEditorial(e *insightsEditorial) *insightsEditorial {
	raw, _ := json.Marshal(e)
	var value any
	_ = json.Unmarshal(raw, &value)
	redactInsightsReportStrings(&value)
	raw, _ = json.Marshal(value)
	var cleaned insightsEditorial
	_ = json.NewDecoder(bytes.NewReader(raw)).Decode(&cleaned)
	return &cleaned
}
