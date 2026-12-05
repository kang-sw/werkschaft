package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsredact"
	"golang.org/x/net/html"
)

// Kept in a full-only hidden node so a restart can mask historical identities
// even when their sessions or workspaces have since aged out of the live index.
type insightsReportPrivacy struct {
	IDs   []string          `json:"ids"`
	Roots map[string]string `json:"roots"`
	Home  string            `json:"home"`
}

func redactInsightsReportStrings(v *any) {
	switch x := (*v).(type) {
	case string:
		*v = wsredact.Secrets(x)
	case []any:
		for i := range x {
			redactInsightsReportStrings(&x[i])
		}
	case map[string]any:
		for k, value := range x {
			redactInsightsReportStrings(&value)
			x[k] = value
		}
	}
}

var insightsAdditionalPath = regexp.MustCompile(`\s(?:[A-Za-z]:[\\/]|\\\\|/)`)

var insightsQuotedPath = regexp.MustCompile(`(["'])((?:[A-Za-z]:[\\/]|\\\\|/)[^"'\r\n]*)(["'])`)

var insightsAbsolutePath = regexp.MustCompile(`(^|[\s"'\x60\[=:>(])((?:[A-Za-z]:[\\/]|\\\\|/)[^\s"'\x60<>\x00\[\]{},;()]*)`)

func (p insightsReportPrivacy) mask(text string) string {
	// Replace longest roots/ids first so nested roots and overlapping identities
	// cannot partially reveal one another. Ordering is stable between downloads.
	keys := make([]string, 0, len(p.Roots))
	for root := range p.Roots {
		if root != "" {
			keys = append(keys, root)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	for _, root := range keys {
		label := p.Roots[root]
		if strings.HasPrefix(label, "/") || strings.Contains(label, ":") {
			label = insightsPathBase(label)
		}
		if label == "." || label == "/" || label == "" {
			label = "workspace"
		}
		text = strings.ReplaceAll(text, root, label)
		text = strings.ReplaceAll(text, strings.ReplaceAll(root, string(rune(92)), "/"), label)
		text = strings.ReplaceAll(text, strings.ReplaceAll(root, string(rune(92)), strings.Repeat(string(rune(92)), 2)), label)
	}
	if p.Home != "" {
		text = strings.ReplaceAll(text, p.Home, "~")
		text = strings.ReplaceAll(text, strings.ReplaceAll(p.Home, string(rune(92)), "/"), "~")
		text = strings.ReplaceAll(text, strings.ReplaceAll(p.Home, string(rune(92)), strings.Repeat(string(rune(92)), 2)), "~")
	}
	ids := append([]string(nil), p.IDs...)
	sort.Strings(ids)
	ordinal := map[string]string{}
	for _, id := range ids {
		if id != "" {
			if _, ok := ordinal[id]; !ok {
				ordinal[id] = fmt.Sprintf("[session-%d]", len(ordinal)+1)
			}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return len(ids[i]) > len(ids[j]) })
	for _, id := range ids {
		if id != "" {
			text = strings.ReplaceAll(text, id, ordinal[id])
		}
	}
	text = insightsQuotedPath.ReplaceAllStringFunc(text, func(match string) string {
		parts := insightsQuotedPath.FindStringSubmatch(match)
		// A quoted JSON string may be mixed prose with multiple paths or ids.
		// Preserve those pieces; the token pass below masks each path separately.
		if insightsAdditionalPath.MatchString(parts[2]) || strings.Contains(parts[2], "[session-") {
			return match
		}
		return parts[1] + insightsPathBase(parts[2]) + parts[3]
	})
	return insightsAbsolutePath.ReplaceAllStringFunc(text, func(match string) string {
		parts := insightsAbsolutePath.FindStringSubmatch(match)
		return parts[1] + insightsPathBase(parts[2])
	})

}

func insightsPathBase(p string) string {
	return path.Base(strings.TrimRight(strings.ReplaceAll(p, string(rune(92)), "/"), "/"))
}

func insightsNodeAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// Structural removal happens before masking. Never regex-delete HTML: nested
// personal quote nodes must leave neither hidden text nor attribute payloads.
func shareableInsightsReport(raw []byte) ([]byte, error) {
	root, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	var privacy insightsReportPrivacy
	var privacyErr error
	found := false
	var discover func(*html.Node)
	discover = func(n *html.Node) {
		for _, a := range n.Attr {
			if a.Key == "data-report-private" {
				found = true
				if n.FirstChild != nil {
					privacyErr = json.Unmarshal([]byte(n.FirstChild.Data), &privacy)
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			discover(child)
		}
	}
	discover(root)
	if !found || privacyErr != nil {
		return nil, fmt.Errorf("missing or invalid report privacy metadata")
	}
	var scrub func(*html.Node)
	scrub = func(n *html.Node) {
		for child := n.FirstChild; child != nil; {
			next := child.NextSibling
			if insightsNodeAttr(child, "data-variant") == "full-only" || child.Type == html.CommentNode {
				n.RemoveChild(child)
			} else {
				scrub(child)
			}
			child = next
		}
		if n.Type == html.TextNode && (n.Parent == nil || (n.Parent.Data != "script" && n.Parent.Data != "style")) {
			n.Data = privacy.mask(n.Data)
		}
		// Only template-owned code/style/CSP are exempt; masking these would break
		// JS selectors or the nonce. User text is never interpolated into them.
		if n.Type == html.ElementNode {
			for i, a := range n.Attr {
				if a.Key == "title" || a.Key == "aria-label" || a.Key == "data-copied" || a.Key == "data-manual" {
					n.Attr[i].Val = privacy.mask(a.Val)
				}
			}
		}
	}
	scrub(root)
	var out bytes.Buffer
	if err = html.Render(&out, root); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
