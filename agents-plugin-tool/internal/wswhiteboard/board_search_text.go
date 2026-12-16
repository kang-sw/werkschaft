package wswhiteboard

import (
	"bytes"
	"context"
	"io"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	goldhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
	"golang.org/x/net/html"
)

func boardSearchTime(s string) int64 {
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return at.UnixMilli()
}

type boardSearchTextRenderer struct{ md goldmark.Markdown }

func newBoardSearchText() *boardSearchTextRenderer {
	// Match the board's visible Markdown dialect without resource, math or ws-view nodes.
	inlines := []util.PrioritizedValue{
		util.Prioritized(parser.NewCodeSpanParser(), 100),
		util.Prioritized(parser.NewLinkParser(), 200),
		util.Prioritized(parser.NewAutoLinkParser(), 300),
		util.Prioritized(parser.NewRawHTMLParser(), 400),
		util.Prioritized(NewCJKEmphasisParser(), 500),
	}
	return &boardSearchTextRenderer{md: goldmark.New(
		goldmark.WithParser(parser.NewParser(
			parser.WithBlockParsers(parser.DefaultBlockParsers()...),
			parser.WithInlineParsers(inlines...),
			parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
		)),
		goldmark.WithExtensions(extension.Table, DoubleTildeStrikethrough, extension.TaskList),
		goldmark.WithRendererOptions(goldhtml.WithUnsafe()),
	)}
}

func (r *boardSearchTextRenderer) add(ctx context.Context, search *BoardSearch, hit BoardSearchHit) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := search.prepare(ctx); err != nil {
		return err
	}
	if search.mode == "jump" && search.jumpScore(hit) <= 0 {
		return nil
	}
	var err error
	hit.Title, err = r.plain(ctx, hit.Title)
	if err != nil {
		return err
	}
	hit.Hint, err = r.plain(ctx, hit.Hint)
	if err != nil {
		return err
	}
	return search.Add(ctx, hit)
}

// Render Markdown without resource resolution, syntax assets, or page building.
// Tokenize only visible text: attributes, scripts, styles, hidden elements and
// iframe/mockup documents do not contribute search terms.
func (r *boardSearchTextRenderer) plain(ctx context.Context, source string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !strings.ContainsAny(source, "<&*_~[]!#`\n\r\\") {
		return strings.Join(strings.Fields(source), " "), ctx.Err()
	}
	var rendered bytes.Buffer
	if err := r.md.Convert([]byte(source), &rendered); err != nil {
		return "", err
	}
	z := html.NewTokenizer(&rendered)
	var out strings.Builder
	var stack []bool
	hidden := 0
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		tt := z.Next()
		if tt == html.ErrorToken {
			if err := z.Err(); err != io.EOF {
				return "", err
			}
			break
		}
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			skip := false
			switch t.Data {
			case "script", "style", "template", "iframe", "object", "head", "noscript":
				skip = true
			}
			for _, a := range t.Attr {
				style := strings.ToLower(strings.ReplaceAll(a.Val, " ", ""))
				if a.Key == "hidden" || a.Key == "aria-hidden" && a.Val == "true" || a.Key == "style" && (strings.Contains(style, "display:none") || strings.Contains(style, "visibility:hidden")) {
					skip = true
				}
			}
			void := tt == html.SelfClosingTagToken
			switch t.Data {
			case "area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr":
				void = true
			}
			if !void {
				stack = append(stack, skip)
				if skip {
					hidden++
				}
			}
			if hidden == 0 && !skip {
				switch t.Data {
				case "p", "div", "br", "li", "tr", "td", "th", "section", "article", "h1", "h2", "h3", "h4", "h5", "h6", "pre", "blockquote":
					out.WriteByte(' ')
				}
			}
		case html.EndTagToken:
			t := z.Token()
			if len(stack) > 0 {
				if stack[len(stack)-1] {
					hidden--
				}
				stack = stack[:len(stack)-1]
			}
			if hidden == 0 {
				switch t.Data {
				case "p", "div", "li", "tr", "td", "th", "section", "article", "h1", "h2", "h3", "h4", "h5", "h6", "pre", "blockquote":
					out.WriteByte(' ')
				}
			}
		case html.TextToken:
			if hidden == 0 {
				out.Write(z.Text())
			}
		}
	}
	return strings.Join(strings.Fields(out.String()), " "), ctx.Err()
}
