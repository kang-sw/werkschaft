package wscompact

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"unsafe"
)

// mediaPayload returns deterministic standard base64 of n source bytes; it
// holds upper, lower and digit classes, '/' and '+', and no long repeats.
func mediaPayload(n int) string {
	raw := make([]byte, n)
	for i := range raw {
		raw[i] = byte(i*131 + i/7 + 17)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func mediaWrap(payload string, width int, sep string) string {
	var lines []string
	for len(payload) > width {
		lines = append(lines, payload[:width])
		payload = payload[width:]
	}
	return strings.Join(append(lines, payload), sep)
}

func mediaJSONSlash(s string) string { return strings.ReplaceAll(s, "/", `\/`) }

func mediaMarker(n int) string { return fmt.Sprintf("[binary/media omitted: ~%d bytes]", n) }

func TestStripTranscriptMediaStripsSpans(t *testing.T) {
	p := mediaPayload(1200) // 1600 payload bytes
	esc := mediaJSONSlash(p)
	if !strings.Contains(p, "/") || !strings.Contains(p, "+") {
		t.Fatal("fixture payload lacks '/' or '+'")
	}
	small := mediaPayload(225) // 300 payload bytes: data URL only
	pem := mediaPayload(1536)  // 2048 bytes = 32 full 64-column lines
	png := "data:image/png;base64," + small
	escPNG := `data:image\/png;base64,` + mediaJSONSlash(small)
	cases := []struct {
		name, in, want string
	}{
		{"raw", "prefix " + p + " suffix", "prefix " + mediaMarker(len(p)) + " suffix"},
		{"json-escaped-slash", `{"blob":"` + esc + `"}`, `{"blob":"` + mediaMarker(len(esc)) + `"}`},
		{"raw-lf-76", "begin\n" + mediaWrap(p, 76, "\n") + "\n(end)", "begin\n" + mediaMarker(len(mediaWrap(p, 76, "\n"))) + "\n(end)"},
		{"raw-crlf-64", "begin\r\n" + mediaWrap(p, 64, "\r\n") + "\r\n(end)", "begin\r\n" + mediaMarker(len(mediaWrap(p, 64, "\r\n"))) + "\r\n(end)"},
		{"json-lf-76", `{"out":"head\n` + mediaJSONSlash(mediaWrap(p, 76, `\n`)) + `\n"}`, `{"out":"head\n` + mediaMarker(len(mediaJSONSlash(mediaWrap(p, 76, `\n`)))) + `\n"}`},
		{"json-crlf-64", `{"out":"` + mediaJSONSlash(mediaWrap(p, 64, `\r\n`)) + `\r\n> tail"}`, `{"out":"` + mediaMarker(len(mediaJSONSlash(mediaWrap(p, 64, `\r\n`)))) + `\r\n> tail"}`},
		{"pem-footer-kept", "-----BEGIN CERTIFICATE-----\n" + mediaWrap(pem, 64, "\n") + "\n-----END CERTIFICATE-----\n", "-----BEGIN CERTIFICATE-----\n" + mediaMarker(len(mediaWrap(pem, 64, "\n"))) + "\n-----END CERTIFICATE-----\n"},
		{"data-url-in-json", `{"type":"image","source":"` + png + `","path":"/tmp/shot.png"}`, `{"type":"image","source":"` + mediaMarker(len(png)) + `","path":"/tmp/shot.png"}`},
		{"data-url-json-escaped", `{"source":"` + escPNG + `","w":1}`, `{"source":"` + mediaMarker(len(escPNG)) + `","w":1}`},
		{"data-url-case-insensitive", "see DATA:image/PNG;BASE64," + small + ".", "see " + mediaMarker(len("DATA:image/PNG;BASE64,"+small)) + "."},
		{"data-url-wrapped", "data:image/png;base64," + mediaWrap(p, 76, `\n`) + `\n`, mediaMarker(len("data:image/png;base64,"+mediaWrap(p, 76, `\n`))) + `\n`},
		{"multiple", `{"a":"` + png + `","b":"` + esc + `","c":"keep"}`, `{"a":"` + mediaMarker(len(png)) + `","b":"` + mediaMarker(len(esc)) + `","c":"keep"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripTranscriptMedia(tc.in); got != tc.want {
				t.Fatalf("strip:\n got %q\nwant %q", got, tc.want)
			}
			if !transcriptBinary(tc.in) {
				t.Fatal("transcriptBinary = false")
			}
		})
	}
}

func TestStripTranscriptMediaJoinRule(t *testing.T) {
	p := mediaPayload(1200)    // 1600 payload bytes, one line
	full := mediaPayload(1140) // 1520 bytes = 20 full 76-column lines
	if len(full)%76 != 0 {
		t.Fatal("fixture is not a multiple of 76")
	}
	png := "data:image/png;base64," + p
	wrapped := mediaWrap(p, 76, "\n") // short final line after >= 2 full lines
	cases := []struct {
		name, in, want string
	}{
		{"single-line-raw-lf-keeps-done", p + "\nDone", mediaMarker(len(p)) + "\nDone"},
		{"single-line-json-lf-keeps-done", p + `\nDone`, mediaMarker(len(p)) + `\nDone`},
		{"single-line-keeps-path", p + "\n/Users/x/src/main.go:12", mediaMarker(len(p)) + "\n/Users/x/src/main.go:12"},
		{"single-line-json-keeps-path", p + `\n/Users/x/src/main.go:12`, mediaMarker(len(p)) + `\n/Users/x/src/main.go:12`},
		{"data-url-single-line-keeps-done", png + "\nDone", mediaMarker(len(png)) + "\nDone"},
		{"wrapped-short-tail-joins", "a\n" + wrapped + "\nDone", "a\n" + mediaMarker(len(wrapped)) + "\nDone"},
		// Accepted residual: after >= 2 full-width lines a short next line is
		// indistinguishable from the wrapped tail, so "Done" is absorbed.
		{"wrapped-full-last-line-absorbs-next-short-line", mediaWrap(full, 76, "\n") + "\nDone", mediaMarker(len(mediaWrap(full, 76, "\n") + "\nDone"))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripTranscriptMedia(tc.in); got != tc.want {
				t.Fatalf("strip:\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestStripTranscriptMediaMarkerCountsRemovedBytes(t *testing.T) {
	run := mediaJSONSlash(mediaWrap(mediaPayload(900), 76, `\r\n`))
	in := "x " + run + " y"
	got := stripTranscriptMedia(in)
	want := fmt.Sprintf("x [binary/media omitted: ~%d bytes] y", len(run))
	if got != want || len(run) <= 1200 {
		t.Fatalf("got %q want %q (span %d bytes)", got, want, len(run))
	}
}

func TestStripTranscriptMediaLeavesNonMedia(t *testing.T) {
	var hashes, uuids, list, wide, jsonList strings.Builder
	for i := 0; i < 24; i++ {
		fmt.Fprintf(&hashes, "%064x\n%040x\n", uint64(i)*0x9e3779b97f4a7c15, uint64(i)*0xbf58476d1ce4e5b9)
		fmt.Fprintf(&uuids, "%08x-%04x-%04x-%04x-%012x\n", i*7919, i, i*3, i*5, i*104729)
	}
	for i := 0; list.Len() < 2048; i++ {
		name := fmt.Sprintf("TestFooBar%dCase%s", i, strings.Repeat("Qx", i%7))
		list.WriteString(name + "\n")
		jsonList.WriteString(name + `\n`)
	}
	for i := 0; wide.Len() < 4096; i++ {
		// Mixed-case identifiers with digits, 60+ wide but never uniform.
		fmt.Fprintf(&wide, "TestLongIdentifier%04dWith%s\n", i, strings.Repeat("Ab9", 14+i%9))
	}
	cases := []struct{ name, in string }{
		{"prose-base64", `Encode the screenshot as base64 and send it as "data:image/png;base64,<payload>" in the body.`},
		{"short-data-url", `{"img":"data:image/png;base64,` + mediaPayload(150) + `","alt":"tiny"}`},
		{"short-escaped-data-url", `{"img":"data:image\/png;base64,` + mediaJSONSlash(mediaPayload(150)) + `"}`},
		{"single-byte-fill", strings.Repeat("A", 2000)},
		{"mostly-single-byte", strings.Repeat("A", 1500) + "b1"},
		{"wrapped-single-byte-fill", mediaWrap(strings.Repeat("A", 2000)+"b1", 76, "\n")},
		{"hex-hashes", hashes.String()},
		{"uuids", uuids.String()},
		{"go-test-list", list.String() + "ok  \tpkg\t0.012s\n"},
		{"go-test-list-json", `{"stdout":"` + jsonList.String() + `"}`},
		{"wide-nonuniform-identifiers", wide.String()},
		{"short-base64", "token " + mediaPayload(600) + " end"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripTranscriptMedia(tc.in); unsafe.StringData(got) != unsafe.StringData(tc.in) || len(got) != len(tc.in) {
				t.Fatalf("non-media input changed:\n%q", got)
			}
			if transcriptBinary(tc.in) {
				t.Fatal("transcriptBinary = true")
			}
		})
	}
}
