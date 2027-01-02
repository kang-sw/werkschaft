package wsdashboard

import (
	"bytes"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"golang.org/x/net/html"
)

// These fixtures use the real producer for current requests and retained
// literal bytes for historical requests. Neither projection may rewrite them.
func TestDeliveredStampProjection(t *testing.T) {
	on, off := true, false
	topic := "review \"quoted\" \\ path <tag> &amp; >\nnext"
	request := func(kind string, state *bool) string {
		return (wsinbox.StagedAction{Kind: kind, Topic: topic, On: state}).RequestLine()
	}
	cases := []struct {
		name, text, kind, topic, state string
	}{
		{"current ON", request(wsinbox.ActionTopicRubberStamp, &on), wsinbox.ActionTopicRubberStamp, topic, "ON"},
		{"current OFF", request(wsinbox.ActionTopicRubberStamp, &off), wsinbox.ActionTopicRubberStamp, topic, "OFF"},
		{"rubber stamp nil state", request(wsinbox.ActionTopicRubberStamp, nil), wsinbox.ActionTopicRubberStamp, topic, ""},
		{"historical ON", `[User requested rubber-stamp ON for whiteboard topic "plan"]`, wsinbox.ActionTopicRubberStamp, "plan", "ON"},
		{"historical OFF", `[User requested rubber-stamp OFF for whiteboard topic "plan"]`, wsinbox.ActionTopicRubberStamp, "plan", "OFF"},
		{"historical manual OFF", `[User requested rubber-stamp OFF (return to manual approval) for whiteboard topic "plan"]`, wsinbox.ActionTopicRubberStamp, "plan", "OFF"},
	}
	unknown := `future "kind" for whiteboard topic <&>`
	for _, state := range []struct {
		name string
		on   *bool
		want string
	}{{"nil", nil, ""}, {"ON", &on, "ON"}, {"OFF", &off, "OFF"}} {
		cases = append(cases, struct{ name, text, kind, topic, state string }{
			"unknown kind " + state.name, request(unknown, state.on), unknown, topic, state.want,
		})
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := []deliveredStamp{{Kind: tc.kind, Topic: tc.topic, State: tc.state}}
			for _, wrapped := range []bool{false, true} {
				body := tc.text
				if wrapped {
					body = (wsinbox.Entry{Parts: []string{body}, SentAt: testNow.UnixMilli()}).Text()
				}
				entry := ConvEntry{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: body}, Key: "stamp"}
				before := entry.RingEntry
				entries := []ConvEntry{entry}
				splitUserEntries(entries, "", "")
				if !reflect.DeepEqual(entries[0].RingEntry, before) || entries[0].Key != "stamp" {
					t.Fatal("projection changed retained text, classification or key")
				}
				if len(entries[0].UserBlocks) != 1 {
					t.Fatalf("wrapped=%v blocks=%+v", wrapped, entries[0].UserBlocks)
				}
				block := entries[0].UserBlocks[0]
				if !reflect.DeepEqual(block.DeliveredStamps, want) || !block.StampsOnly || block.Text != "" {
					t.Fatalf("wrapped=%v block=%+v want=%+v", wrapped, block, want)
				}
				if countUserEntries(entries) != 0 || len(userBlockTexts(body)) != 0 {
					t.Fatal("capsule-only request counted or copied as a user bubble")
				}
				for _, lang := range []string{"en", "ko"} {
					raw := renderDeliveredStampEntry(t, assets, lang, entries[0])
					doc := parseHTMLDoc(t, raw)
					caps := deliveredStampNodes(doc, "delivered-stamp")
					if len(caps) != 1 || len(deliveredStampNodes(doc, "user")) != 0 {
						t.Fatalf("%s capsule-only SSR: %s", lang, raw)
					}
					if !hasClass(caps[0].Parent, "delivered-stamps") || !hasClass(caps[0], "rs-cap") {
						t.Fatalf("capsule escaped its dedicated row: %s", raw)
					}
					label := "entry.stamp.requested"
					if tc.kind != wsinbox.ActionTopicRubberStamp {
						label = "entry.action.requested"
						if hasClass(caps[0], "is-enable") || hasClass(caps[0], "is-disable") ||
							deliveredStampText(findByTag(caps[0], "code")) != tc.kind {
							t.Fatalf("unknown kind gained rubber-stamp semantics: %s", raw)
						}
					} else {
						if hasClass(caps[0], "is-enable") != (tc.state == "ON") || hasClass(caps[0], "is-disable") != (tc.state == "OFF") {
							t.Fatalf("rubber-stamp pose changed requested state: %s", raw)
						}
						if tc.state != "" {
							label += "." + strings.ToLower(tc.state)
						}
					}
					badge := deliveredStampText(findByClass(caps[0], "rs-cap-badge"))
					if !strings.HasPrefix(badge, wsi18n.T(lang, label)) ||
						(tc.kind != wsinbox.ActionTopicRubberStamp && !strings.HasSuffix(badge, tc.kind+stateSuffix(tc.state))) {
						t.Fatalf("%s localized kind/state missing: %q", lang, badge)
					}
					if got := deliveredStampText(findByClass(caps[0], "rs-cap-topic")); got != tc.topic {
						t.Fatalf("escaped topic=%q want=%q", got, tc.topic)
					}
				}
			}
		})
	}

	t.Run("adjacent prose and truncated tail", func(t *testing.T) {
		line := request(wsinbox.ActionTopicRubberStamp, &on)
		tail := strings.TrimSuffix(request(wsinbox.ActionTopicRubberStamp, &off), "]")
		raw := "  keep <literal> & spacing  \n" + line + "\n" + tail + "\nlast words"
		rest, stamps := projectDeliveredStamps(raw)
		want := "  keep <literal> & spacing  \n" + tail + "\nlast words"
		if rest != want || !reflect.DeepEqual(stamps, []deliveredStamp{{wsinbox.ActionTopicRubberStamp, topic, "ON"}}) {
			t.Fatalf("rest=%q stamps=%+v", rest, stamps)
		}
		if got := userBlockTexts(raw); !reflect.DeepEqual(got, []string{want}) {
			t.Fatalf("copy lost unmatched text: %#v", got)
		}
	})

	t.Run("strict negatives", func(t *testing.T) {
		line := request(wsinbox.ActionTopicRubberStamp, &on)
		for name, raw := range map[string]string{
			"casual mention":          "Please activate rubber-stamp ON for plan",
			"leading prose":           "I copied " + line,
			"trailing prose":          line + " please",
			"indent":                  " " + line,
			"CRLF":                    line + "\r\n",
			"truncated":               strings.TrimSuffix(line, "]"),
			"changed policy":          strings.Replace(line, "low-risk", "all", 1),
			"bad quote":               `[User requested rubber-stamp ON for whiteboard topic "bad\q"]`,
			"entity near match":       strings.Replace(line, "&lt;", "&#60;", 1),
			"spoof rubber kind":       `[User requested staged action "topic_rubber_stamp" ON for whiteboard topic "plan"]`,
			"malformed user envelope": "<ws:user>\n" + line + "\n</ws:user>",
		} {
			t.Run(name, func(t *testing.T) {
				rest, stamps := projectDeliveredStamps(raw)
				if rest != raw || len(stamps) != 0 {
					t.Fatalf("negative consumed text: rest=%q stamps=%+v", rest, stamps)
				}
				if got := userBlockTexts(raw); !reflect.DeepEqual(got, []string{raw}) {
					t.Fatalf("negative copy changed: %#v", got)
				}
			})
		}
	})

	t.Run("opaque chips", func(t *testing.T) {
		line := request(wsinbox.ActionTopicRubberStamp, &on)
		ref, err := wsinbox.TextRefBlock(1, "\n"+line+"\n")
		if err != nil {
			t.Fatal(err)
		}
		file, err := wsinbox.TextFileBlock(1, "notes.txt", filepath.Join(t.TempDir(), "notes.txt"), []byte("\n"+line+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		selection, err := wsinbox.SelectionBlock(wsinbox.Selection{
			Mentions: []wsinbox.Mention{{Topic: "plan", Text: "selected source"}}, Comment: "\n" + line + "\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		capture, err := wsinbox.CaptureBlock(wsinbox.Capture{Card: "image", Path: "/fixture/image.png", Rect: wsinbox.CaptureRect{Width: 20, Height: 10}, Raster: "image-removed", Note: "\n" + line + "\n"})
		if err != nil {
			t.Fatal(err)
		}
		for name, opaque := range map[string]string{
			"text reference": ref, "text file": file, "selection": selection, "capture": capture,
			"command":              wsinbox.FormatUserCommand(wsinbox.UserCommand{Cmd: "echo okay", Prompt: "\n" + line + "\n"}),
			"malformed attachment": "<textref broken>\n" + line,
			"malformed selection":  "<wb:selection broken>\n" + line,
			"malformed command":    "<ws:ucmd broken>\n" + line,
		} {
			t.Run(name, func(t *testing.T) {
				if rest, stamps := projectDeliveredStamps(opaque); rest != opaque || len(stamps) != 0 {
					t.Fatalf("opaque body parsed: %q %+v", rest, stamps)
				}
				raw := line + "\n" + opaque + "\nneighbor words"
				if rest, stamps := projectDeliveredStamps(raw); rest != opaque+"\nneighbor words" ||
					!reflect.DeepEqual(stamps, []deliveredStamp{{wsinbox.ActionTopicRubberStamp, topic, "ON"}}) {
					t.Fatalf("adjacent opaque bytes changed: %q %+v", rest, stamps)
				}
			})
		}
	})

	t.Run("mixed batch one key and copy parity", func(t *testing.T) {
		envelope := func(body string) string {
			return (wsinbox.Entry{Parts: []string{body}, SentAt: testNow.UnixMilli()}).Text()
		}
		raw := strings.Join([]string{
			envelope(request(wsinbox.ActionTopicRubberStamp, &on)),
			envelope("first user words"),
			envelope("before\n" + request(wsinbox.ActionTopicRubberStamp, &off) + "\nafter"),
			envelope(request(wsinbox.ActionTopicRubberStamp, nil)),
			envelope("last user words"),
		}, "\n\n")
		entries := []ConvEntry{{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: raw}, Key: "batch"}}
		before := entries[0].RingEntry
		splitUserEntries(entries, "", "")
		if !reflect.DeepEqual(entries[0].RingEntry, before) || len(entries[0].UserBlocks) != 5 || countUserEntries(entries) != 1 {
			t.Fatalf("batch identity/count changed: %+v", entries)
		}
		wantStamps := []int{1, 0, 1, 1, 0}
		for i, block := range entries[0].UserBlocks {
			if block.Key != "" || len(block.DeliveredStamps) != wantStamps[i] || block.StampsOnly != (i == 0 || i == 3) {
				t.Fatalf("block %d inherited another block's classification: %+v", i, block)
			}
		}
		copy := userBlockTexts(raw)
		wantCopy := []string{"first user words", "before\nafter", "last user words"}
		if !reflect.DeepEqual(copy, wantCopy) {
			t.Fatalf("copy=%#v want=%#v", copy, wantCopy)
		}
		out := renderDeliveredStampEntry(t, assets, "ko", entries[0])
		doc := parseHTMLDoc(t, out)
		root := findByClass(doc, "user-batch")
		bubbles := deliveredStampNodes(root, "bub")
		if root == nil || len(bubbles) != len(copy) || strings.Count(out, `data-entry="batch"`) != 1 ||
			len(deliveredStampNodes(root, "delivered-stamp")) != 3 {
			t.Fatalf("batch DOM/count/copy mismatch: %s", out)
		}
		for i, bubble := range bubbles {
			if !hasClass(bubble.Parent, "user") || bubble.Parent.Parent != root || deliveredStampText(bubble) != copy[i] {
				t.Fatalf("bubble %d lost direct sibling order/text: %s", i, out)
			}
		}
		for _, row := range deliveredStampNodes(root, "delivered-stamps") {
			if row.Parent != root {
				t.Fatalf("capsule row nested inside user bubble: %s", out)
			}
		}
	})

	t.Run("doubled voice marker", func(t *testing.T) {
		body := wsinbox.VoiceInputTag + "\nspoken text"
		raw := (wsinbox.Entry{VoiceInput: true, Parts: []string{body}, SentAt: testNow.UnixMilli()}).Text()
		entries := []ConvEntry{{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: raw}, Key: "voice"}}
		splitUserEntries(entries, "", "")
		if !entries[0].VoiceInput || entries[0].Text != body || len(entries[0].DeliveredStamps) != 0 ||
			!reflect.DeepEqual(userBlockTexts(raw), []string{body}) {
			t.Fatalf("second voice marker consumed or copy changed: %+v", entries[0])
		}
		doc := parseHTMLDoc(t, renderDeliveredStampEntry(t, assets, "en", entries[0]))
		if got := deliveredStampText(findByClass(doc, "bub")); got != body {
			t.Fatalf("second voice marker is not visible: %q", got)
		}
	})
}

func stateSuffix(state string) string {
	if state == "" {
		return ""
	}
	return " " + state
}

func renderDeliveredStampEntry(t *testing.T, assets *dashboardAssets, lang string, entry ConvEntry) string {
	t.Helper()
	var out bytes.Buffer
	if err := assets.templateFor(lang).ExecuteTemplate(&out, "entry", entry); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func deliveredStampNodes(root *html.Node, class string) []*html.Node {
	var nodes []*html.Node
	findHTMLNode(root, func(n *html.Node) bool {
		if n.Type == html.ElementNode && hasClass(n, class) {
			nodes = append(nodes, n)
		}
		return false
	})
	return nodes
}

func deliveredStampText(root *html.Node) string {
	if root == nil {
		return ""
	}
	var out strings.Builder
	findHTMLNode(root, func(n *html.Node) bool {
		if n.Type == html.TextNode {
			fmt.Fprint(&out, n.Data)
		}
		return false
	})
	return out.String()
}
