package wsredact

import (
	"encoding/base64"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"unicode"
)

// syntheticBytes returns n reproducible pseudo-random bytes.
func syntheticBytes(seed int64, n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// syntheticBase64 returns n unpadded Base64 characters; n is a multiple of 4.
func syntheticBase64(seed int64, n int) string {
	return base64.StdEncoding.EncodeToString(syntheticBytes(seed, n/4*3))
}

// wrapLines breaks s into width-byte lines joined by sep.
func wrapLines(s string, width int, sep string) string {
	var lines []string
	for len(s) > width {
		lines = append(lines, s[:width])
		s = s[width:]
	}
	return strings.Join(append(lines, s), sep)
}

func omitted(n int) string { return fmt.Sprintf("[omitted: %d chars]", n) }

// assertNoPayload fails when out still holds any 128-byte window of payload.
func assertNoPayload(t *testing.T, out, payload string) {
	t.Helper()
	for i := 0; i+128 <= len(payload); i++ {
		if strings.Contains(out, payload[i:i+128]) {
			t.Fatalf("payload bytes %d..%d survive in %q", i, i+128, out)
		}
	}
}

func TestElideEncodedPayloadsElides(t *testing.T) {
	p := syntheticBase64(1, 1784)
	padded1 := base64.StdEncoding.EncodeToString(syntheticBytes(2, 200)) // 268 with one '='
	padded2 := base64.StdEncoding.EncodeToString(syntheticBytes(3, 199)) // 268 with two '='
	if !strings.HasSuffix(padded1, "=") || strings.HasSuffix(padded1, "==") || !strings.HasSuffix(padded2, "==") {
		t.Fatal("padding fixtures are wrong")
	}
	urlSafe := base64.RawURLEncoding.EncodeToString(syntheticBytes(4, 300))
	if !strings.ContainsAny(urlSafe, "-_") {
		t.Fatal("URL-safe fixture has no URL-safe byte")
	}
	jsonBase64 := base64.RawStdEncoding.EncodeToString([]byte(`{"id":"` + string(syntheticBase64(5, 200)) + `"}`))
	if !strings.HasPrefix(jsonBase64, "eyJ") {
		t.Fatal("JSON fixture does not start with eyJ")
	}
	zeros := base64.StdEncoding.EncodeToString(make([]byte, 300))
	ones := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("\xff", 300)))
	n := omitted(len(p))

	type testCase struct{ name, in, want string }
	cases := []testCase{
		{"whole text", p, n},
		{"mid-payload from byte 0", p[333:] + `","next":1}`, omitted(len(p)-333) + `","next":1}`},
		{"after a JSON key", `{"text":"` + p + `"}`, `{"text":"` + n + `"}`},
		{"minimum length", "x " + p[:128] + " y", "x " + omitted(128) + " y"},
		{"one padding", "a:" + padded1 + ";", "a:" + omitted(268) + ";"},
		{"two paddings", "a:" + padded2 + ";", "a:" + omitted(268) + ";"},
		{"key=payload", "key=" + padded2, "key=" + omitted(268)},
		{"three equals are not padding", p + "===", n + "==="},
		{"equals before a value is not padding", p + "=x", n + "=x"},
		{"URL-safe", "v " + urlSafe + ".", "v " + omitted(len(urlSafe)) + "."},
		{"zero-filled", `"` + zeros + `"`, `"` + omitted(len(zeros)) + `"`},
		{"0xFF-filled", `"` + ones + `"`, `"` + omitted(len(ones)) + `"`},
		{"zero-filled wrapped", wrapLines(zeros, 76, "\n"), omitted(len(zeros))},
		{"dot-less eyJ", "body " + jsonBase64, "body " + omitted(len(jsonBase64))},
		{"two payloads", padded2 + "\n" + p + " mid " + p, omitted(268) + "\n" + n + " mid " + n},
		{"padding ends a block", padded2[:264] + "==\n" + p, omitted(266) + "\n" + n},
		{"partial first line and short last line", p[:20] + "\n" + wrapLines(p[20:20+76*3+9], 76, "\n"), omitted(20 + 76*3 + 9)},
		{"eight-byte indent", wrapLines(p, 76, "\n \t \t \t \t"), n},
		{"short word on the next line joins", p + "\nnext words", omitted(len(p)+4) + " words"}, // Accepted limit.
		{"trailing break stays", p + "\n(next)", n + "\n(next)"},
		{"hex digest line does not join", p + "\n" + strings.Repeat("0123abcd", 8), n + "\n" + strings.Repeat("0123abcd", 8)},
	}
	for _, width := range []int{64, 76} {
		for name, sep := range map[string]string{
			"LF":                 "\n",
			"CRLF":               "\r\n",
			"escaped LF":         `\n`,
			"escaped CRLF":       `\r\n`,
			"double-escaped LF":  `\\n`,
			"double-escaped CR":  `\\r\\n`,
			"triple backslash":   `\\\n`,
			"four backslashes":   `\\\\r\\\\n`,
			"escaped and indent": `\n    `,
			"LF and tabs":        "\n\t\t",
		} {
			wrapped := wrapLines(p, width, sep)
			cases = append(cases,
				testCase{fmt.Sprintf("%d wrap %s", width, name), `"text":"` + wrapped + `"`, `"text":"` + n + `"`},
				testCase{fmt.Sprintf("%d wrap %s, leading break", width, name), `"` + sep + wrapped + `"`, `"` + sep + n + `"`},
			)
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ElideEncodedPayloads(tc.in)
			if got != tc.want {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
			assertNoPayload(t, got, p)
			if again := ElideEncodedPayloads(got); again != got {
				t.Fatalf("second pass changed %q to %q", got, again)
			}
		})
	}
}

// A run starting with n or r keeps its own letter; only an escape's is a break.
func TestElideEscapedBreakLetterIsNotPayload(t *testing.T) {
	p := "MII" + syntheticBase64(6, 400)
	for _, lead := range []string{`\n`, `\\n`, `\\\n`, `\r\n`, `\\r\\n`, `\r`, "\n", "\r\n"} {
		if got, want := ElideEncodedPayloads(`"`+lead+p+`"`), `"`+lead+omitted(len(p))+`"`; got != want {
			t.Errorf("after %q: got %q, want %q", lead, got, want)
		}
	}
	for _, letter := range []string{"n", "r"} {
		if got, want := ElideEncodedPayloads(`"`+letter+p+`"`), `"`+omitted(len(p)+1)+`"`; got != want {
			t.Errorf("payload starting with %q: got %q, want %q", letter, got, want)
		}
	}
}

func TestElideIndentPastTheLimitEndsTheBlock(t *testing.T) {
	p := syntheticBase64(7, 152)
	in := p[:76] + "\n" + strings.Repeat(" ", 9) + p[76:]
	if got := ElideEncodedPayloads(in); got != in {
		t.Fatalf("nine-space indent joined: %q", got)
	}
	in = p[:76] + "\n" + strings.Repeat(" ", 8) + p[76:]
	if got := ElideEncodedPayloads(in); got != omitted(152) {
		t.Fatalf("eight-space indent did not join: %q", got)
	}
}

func TestElideShortLinesDoNotJoin(t *testing.T) {
	in := wrapLines(syntheticBase64(8, 1200), 59, "\n")
	if got := ElideEncodedPayloads(in); got != in {
		t.Fatalf("59-byte lines joined: %q", got)
	}
	in = wrapLines(syntheticBase64(8, 1200), 60, "\n")
	if got := ElideEncodedPayloads(in); got != omitted(1200) {
		t.Fatalf("60-byte lines did not join: %q", got)
	}
}

func TestElideDataURI(t *testing.T) {
	p := syntheticBase64(9, 1200)
	padded := base64.StdEncoding.EncodeToString(syntheticBytes(10, 31)) // 44 with two '='
	low := strings.Repeat("abcd", 8)
	eyJ := base64.StdEncoding.EncodeToString([]byte(`{"name":"synthetic value"}`))
	longHeader := func(n int) string { // a header of n bytes, "data:" through ","
		const head, tail = "data:image/png;name=", ";base64,"
		return head + strings.Repeat("x", n-len(head)-len(tail)) + tail
	}
	for _, tc := range []struct{ name, in, want string }{
		{"PNG", `<img src="data:image/png;base64,` + p + `">`, `<img src="data:image/png;base64,` + omitted(1200) + `">`},
		{"case-insensitive", "DATA:Image/PNG;BASE64," + p, "DATA:Image/PNG;BASE64," + omitted(1200)},
		{"parameters", "data:text/plain;charset=utf-8;base64," + padded, "data:text/plain;charset=utf-8;base64," + omitted(len(padded))},
		{"no MIME type", "data:;base64," + p, "data:;base64," + omitted(1200)},
		{"after an escape", `"\ndata:image/png;base64,` + p, `"\ndata:image/png;base64,` + omitted(1200)},
		{"32 without raw signature", "data:a/b;base64," + low, "data:a/b;base64," + omitted(32)},
		{"31", "data:a/b;base64," + low[:31], "data:a/b;base64," + low[:31]},
		{"starts with eyJ", "data:application/json;base64," + eyJ, "data:application/json;base64," + omitted(len(eyJ))},
		{"wrapped", "data:image/png;base64," + wrapLines(p, 76, `\r\n`), "data:image/png;base64," + omitted(1200)},
		{"128-byte header", longHeader(128) + low, longHeader(128) + omitted(32)},
		{"129-byte header", longHeader(129) + low, longHeader(129) + low},
		{"space in header", "data:image/png; x;base64," + low, "data:image/png; x;base64," + low},
		{"comma in header", "data:a,b;base64," + low, "data:a,b;base64," + low},
		{"not Base64", "data:text/plain," + low, "data:text/plain," + low},
		{"scheme suffix word is not data URI", "metadata:a/b;base64," + low, "metadata:a/b;base64," + low},
		{"payload line before it", p[:76] + "\n" + p[76:152] + "\ndata:a/b;base64," + low, omitted(152) + "\ndata:a/b;base64," + omitted(32)},
		{"two in a row", "data:a/b;base64," + low + " data:a/b;base64," + low, "data:a/b;base64," + omitted(32) + " data:a/b;base64," + omitted(32)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ElideEncodedPayloads(DoCredentials(tc.in))
			if got != tc.want {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
			assertNoPayload(t, got, p)
		})
	}
}

func TestElidePEMCertificateKeepsMarkers(t *testing.T) {
	const begin, end = "-----BEGIN CERTIFICATE-----", "-----END CERTIFICATE-----"
	body := base64.StdEncoding.EncodeToString(syntheticBytes(11, 901)) // two '='
	for name, br := range map[string]string{"real": "\n", "CRLF": "\r\n", "escaped": `\n`, "double-escaped": `\\n`, "one line": ""} {
		t.Run(name, func(t *testing.T) {
			lines := body
			if br != "" {
				lines = wrapLines(body, 64, br)
			}
			in := "cert: " + begin + br + lines + br + end + br + begin + br + lines + br + end
			one := begin + br + omitted(len(body)) + br + end
			got := ElideEncodedPayloads(DoCredentials(in))
			if want := "cert: " + one + br + one; got != want {
				t.Fatalf("got  %q\nwant %q", got, want)
			}
			assertNoPayload(t, got, body)
		})
	}
}

// Seven dashes are one boundary: none of them counts toward the run beside it.
func TestElideLongDashRunIsOneBoundary(t *testing.T) {
	p := syntheticBase64(12, 200)
	in := "-------" + p + "-------" + p + "----- tail"
	want := "-------" + omitted(200) + "-------" + omitted(200) + "----- tail"
	if got := ElideEncodedPayloads(in); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	in = p[:100] + "----" + p[100:] // Four dashes are URL-safe payload bytes.
	if got := ElideEncodedPayloads(in); got != omitted(204) {
		t.Fatalf("four dashes split the run: %q", got)
	}
}

func TestElideLeavesOrdinaryTextAlone(t *testing.T) {
	hexLines := func(width, count int) string {
		var lines []string
		for i := 0; i < count; i++ {
			lines = append(lines, fmt.Sprintf("%x", syntheticBytes(int64(100+i), width/2)))
		}
		return strings.Join(lines, "\n")
	}
	digests := hexLines(64, 6)
	uuid := func(seed int64) string {
		h := fmt.Sprintf("%x", syntheticBytes(seed, 16))
		return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
	}
	cases := map[string]string{
		"empty":                "",
		"git SHA":              "commit " + hexLines(40, 1),
		"git SHA list":         hexLines(40, 8),
		"long lowercase hex":   hexLines(512, 1),
		"digest list":          digests,
		"digest list, CRLF":    strings.ReplaceAll(digests, "\n", "\r\n"),
		"digest list, escaped": strings.ReplaceAll(digests, "\n", `\n`),
		"UUIDs":                uuid(1) + "\n" + uuid(2) + "\n" + uuid(3) + "," + uuid(4) + "," + uuid(5),
		"joined UUIDs":         uuid(6) + "_" + uuid(7) + "_" + uuid(8) + "_" + uuid(9),
		"short token":          syntheticBase64(13, 124) + "abc",
		"wrapped short token":  wrapLines(syntheticBase64(13, 124)+"abc", 76, "\n"),
		"lowercase identifier": strings.Repeat("very_long_lowercase_identifier_", 6),
		"four-letter-word CamelCase": strings.Repeat("ReadFileSendMailOpenDoorTakeNote", 5) +
			"\n" + strings.Repeat("LoadDataSaveUserMakeTestCopyText", 5),
		"Go test names": "TestDoSchemaStaticVersusDynamicSideEffectsKeepsEveryRefusalMessageVerbatimWhenTheOuterResponseBudgetIsExhaustedByATraceSummaryOrAWarning\n" +
			"TestBoardDBHoldsPrunedAfterSimulatedOlderBinaryWriteAndThenReopenedByTheNewestBinaryWithoutLosingAnyHeldItemOrItsOriginalPosition",
		"POSIX paths": "/Users/me/Projects/app/build/Debug/Products/Library/Frameworks/NetworkClient/Sources/Transport/HTTPConnection/ConnectionPoolManager/Implementation.swift:42\n" +
			"/Users/me/Library/Application/Support/Editor/User/workspaceStorage/extensions/language/server/resources/typescript/declarations/index",
		"Windows path":         `C:\Users\me\AppData\Local\Programs\Editor\resources\new\node_modules\release\extensions\language\server\nested\runtime\Implementation\Transport\Connection.cs`,
		"escaped Windows path": `C:\\Users\\me\\AppData\\Local\\Programs\\Editor\\resources\\new\\node_modules\\release\\extensions\\language\\server\\nested\\runtime\\Transport.cs`,
		"URL": "https://docs.example.com/en/latest/reference/configuration/advanced-settings/network/timeouts-and-retries/index.html" +
			"?section=retries&sort=descending&page=12&filter=connection-errors&highlight=exponential-backoff#Retry-Policy-Defaults",
		"URL path of 128 bytes": "https://example.com/projects/WebClient/documentation/Getting-Started/installation-guides/operating-systems/Linux/package-managers/troubleshooting/common-problems",
		"word list":             strings.Repeat("Alpha\nbravo\nCharlie\nDelta9\necho\n", 20),
		"path list":             strings.Repeat("internal/mcp/DoTool\ncmd/Main\nREADME\n", 20),
		"English prose":         strings.Repeat("The scan reads the whole text once, and keeps ordinary Words as they are.\n", 10),
		"Korean prose":          strings.Repeat("인코딩된 페이로드만 생략하고 일반 문장은 그대로 둡니다. ", 20),
		"Markdown rule":         strings.Repeat("-", 200) + "\nHeading\n" + strings.Repeat("=", 200),
		"seven-dash marker":     "-------BEGIN Section-------Heading-------END Section-------",
		"key=value":             strings.Repeat("NAME=value&Other=Thing===x;", 20),
		"backslashes":           strings.Repeat(`\`, 300) + "n" + strings.Repeat(`\\r`, 50),
	}
	for _, word := range []string{"Digests", "Total", "Done", "/Users/me/Projects/app/build"} {
		for _, br := range []string{"\n", `\n`} {
			list := word + "\n" + digests + "\n" + word
			cases["digest list around "+word+" "+br] = strings.ReplaceAll(list, "\n", br)
		}
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			if got := ElideEncodedPayloads(in); got != in {
				t.Fatalf("changed\n%q\nto\n%q", in, got)
			}
		})
	}
}

// Two all-upper and all-lower lines look mixed only once joined; no line
// passes alone, so the wrapped-block test keeps them.
func TestElideWrappedBlockNeedsAnEncodedLine(t *testing.T) {
	in := strings.Repeat("A1B2C3D4", 10) + "\n" + strings.Repeat("w1x2y3z4", 10)
	if got := ElideEncodedPayloads(in); got != in {
		t.Fatalf("got %q", got)
	}
	in = strings.ReplaceAll(in, "\n", "")
	if got := ElideEncodedPayloads(in); got != omitted(160) {
		t.Fatalf("same bytes on one line: got %q", got)
	}
}

func TestEncodedFillStreaksAreCountedSeparately(t *testing.T) {
	filler := strings.Repeat("x", 40)
	for in, want := range map[string]string{
		filler + strings.Repeat("A", 64) + filler:                           omitted(144),
		filler + strings.Repeat("/", 64) + filler:                           omitted(144),
		filler + strings.Repeat("A", 63) + filler:                           "",
		filler + strings.Repeat("A", 40) + strings.Repeat("/", 40) + filler: "",
		filler + strings.Repeat("x", 100):                                   "",
	} {
		if want == "" {
			want = in
		}
		if got := ElideEncodedPayloads(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// join must describe two runs exactly as scanRun describes their bytes read
// as one run.
func TestEncodedRunJoinMatchesOneScan(t *testing.T) {
	rng := rand.New(rand.NewSource(14))
	const alphabet = "AAAA//aZ0f+"
	for i := 0; i < 5000; i++ {
		b := make([]byte, 2+rng.Intn(12))
		for j := range b {
			b[j] = alphabet[rng.Intn(len(alphabet))]
		}
		s := string(b)
		cut := 1 + rng.Intn(len(s)-1)
		joined, _ := scanRun(s[:cut], 0)
		next, _ := scanRun(s[cut:], 0)
		joined.join(&next)
		if whole, _ := scanRun(s, 0); joined != whole {
			t.Fatalf("%q cut at %d: joined %+v, whole %+v", s, cut, joined, whole)
		}
	}
}

func TestDoCredentialsPrecedence(t *testing.T) {
	body := syntheticBase64(15, 1200)
	const begin, end = "-----BEGIN RSA PRIVATE KEY-----", "-----END RSA PRIVATE KEY-----"
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	head, claims, sig := b64(`{"alg":"none","typ":"JWT"}`), b64(`{"sub":"synthetic","n":1}`), b64(string(syntheticBytes(16, 120)))
	dotless := b64(`{"items":"` + syntheticBase64(17, 200) + `"}`)

	for _, tc := range []struct {
		name, in, want string
		credentials    string // Credentials' output; "" when it leaves in alone
	}{
		{name: "PEM private key", in: "key " + begin + "\n" + wrapLines(body, 64, "\n") + "\n" + end + " tail",
			want: "key " + begin + CredentialMask + end + " tail"},
		{name: "PEM private key, escaped", in: begin + `\n` + wrapLines(body, 64, `\n`) + `\n` + end,
			want: begin + CredentialMask + end},
		{name: "PEM private key, truncated", in: begin + "\n" + wrapLines(body, 64, "\n")[:500],
			want: begin + CredentialMask},
		{name: "JWT", in: "jwt " + head + "." + claims + "." + sig + " end", want: "jwt " + CredentialMask + " end"},
		{name: "JWT, truncated", in: "jwt " + head + "." + claims[:5], want: "jwt " + CredentialMask},
		{name: "JWT, cut at the dot", in: "jwt " + head + ".", want: "jwt " + CredentialMask},
		{name: "dot-less eyJ", in: "chunk " + dotless + " end", want: "chunk " + omitted(len(dotless)) + " end"},
		{name: "dot-less eyJ before a sentence", in: "chunk " + dotless + " end.", want: "chunk " + omitted(len(dotless)) + " end."},
		{name: "short dot-less eyJ", in: "chunk " + head, want: "chunk " + head},
		{name: "dot-less eyJ data URI", in: "data:application/json;base64," + head,
			want: "data:application/json;base64," + omitted(len(head))},
		{name: "token beside a payload", in: "Authorization: Bearer " + sig + "\n(" + body + ")",
			want:        "Authorization: Bearer " + CredentialMask + "\n(" + omitted(len(body)) + ")",
			credentials: "Authorization: Bearer " + CredentialMask + "\n(" + body + ")"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := ElideEncodedPayloads(DoCredentials(tc.in))
			if out != tc.want {
				t.Fatalf("got  %q\nwant %q", out, tc.want)
			}
			if again := ElideEncodedPayloads(DoCredentials(out)); again != out {
				t.Fatalf("second pass changed %q to %q", out, again)
			}
			credentials := tc.credentials
			if credentials == "" {
				credentials = tc.in
			}
			if got := Credentials(tc.in); got != credentials {
				t.Fatalf("Credentials: got %q, want %q", got, credentials)
			}
		})
	}
}

// DoCredentials extends Credentials: it masks active values and every shared
// credential shape the same way.
func TestDoCredentialsCoversCredentials(t *testing.T) {
	for _, tc := range loadCredentialFixture(t) {
		t.Run(tc.name, func(t *testing.T) {
			got := DoCredentials(tc.input, tc.active...)
			for _, name := range tc.leaked(got) {
				if !strings.Contains(tc.want, tc.values[name]) {
					t.Errorf("value %q leaked: %s", name, tc.conceal(got))
				}
			}
		})
	}
	if got := DoCredentials("a live-value b", "live-value"); got != "a "+CredentialMask+" b" {
		t.Errorf("active value: got %q", got)
	}
	names := map[string]int{}
	for _, ru := range doCredentialRules {
		names[ru.name]++
	}
	for _, want := range append([]rule{{name: "private_key_block"}, {name: ruleJWTDotted}}, credentialRules...) {
		if names[want.name] != 1 {
			t.Errorf("rule %s occurs %d times", want.name, names[want.name])
		}
	}
}

// Every prefilter only rejects text its regexp cannot match, wherever the
// near-miss fragments fall.
func TestDoCredentialRulePrerequisitesPreserveSpans(t *testing.T) {
	fragments := []string{
		"gh", "ghp_", "ghs_", "ghx_", "ggho_", "abcdefghijkl", "eyJ", "eyJabcdefghi", "eyJabcdefghij", ".", " ", "\n", "=", ": ", `"`,
		"Bearer", "bEARER ", "BEARE", "Authorization", "AUTHORIZATION", "authorizatio", "private-token", "PRIVATE_TOKEN", "Private-toKen",
		"-----BEGIN PRIVATE KEY-----", "-----END PRIVATE KEY-----", "PRIVATE KEY----", "\xff", "한",
	}
	rng := rand.New(rand.NewSource(18))
	inputs := append([]string(nil), fragments...)
	for i := 0; i < 5000; i++ {
		var b strings.Builder
		for n := 1 + rng.Intn(7); n > 0; n-- {
			b.WriteString(fragments[rng.Intn(len(fragments))])
		}
		inputs = append(inputs, b.String())
	}
	for _, ru := range doCredentialRules {
		t.Run(ru.name, func(t *testing.T) {
			for _, in := range inputs {
				if got, want := ru.spans(in), groupSpans(ru.re, in); fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("input %q: spans %v, want %v", in, got, want)
				}
			}
		})
	}
}

// containsFold compares ASCII bytes only, so its words must hold no letter
// that a (?i) regexp also matches as a non-ASCII rune (k and s do).
func TestPrefilterWordsFoldOnlyWithinASCII(t *testing.T) {
	for _, word := range []string{"bearer", "authorization", "private"} {
		for _, letter := range word {
			for r := unicode.SimpleFold(letter); r != letter; r = unicode.SimpleFold(r) {
				if r > unicode.MaxASCII {
					t.Errorf("%q in %q folds to %q", letter, word, r)
				}
			}
		}
		for _, in := range []string{word, strings.ToUpper(word), "x" + word[:3] + strings.ToUpper(word[3:]) + "x", word[:1] + word} {
			if !containsFold(in, word) {
				t.Errorf("containsFold(%q, %q) = false", in, word)
			}
		}
		if containsFold(word[1:], word) || containsFold(word[:len(word)-1], word) || containsFold("", word) {
			t.Errorf("containsFold accepts part of %q", word)
		}
	}
}

func TestSanitizeNoMatchDoesNotAllocate(t *testing.T) {
	for name, in := range map[string]string{
		"JSON":      ordinaryJSON(16 << 10),
		"near miss": "ghost sk eyJabc PRIVATE KEY data:image/png,x " + strings.Repeat("Short words\n", 50),
	} {
		t.Run(name, func(t *testing.T) {
			if DoCredentials(in) != in || ElideEncodedPayloads(in) != in {
				t.Fatal("fixture has a match")
			}
			for fn, run := range map[string]func(){
				"ElideEncodedPayloads": func() { ElideEncodedPayloads(in) },
				"DoCredentials":        func() { DoCredentials(in) },
				"Credentials":          func() { Credentials(in) },
			} {
				if n := testing.AllocsPerRun(100, run); n != 0 {
					t.Errorf("%s: %v allocs", fn, n)
				}
			}
		})
	}
}

// ordinaryJSON returns about n bytes of JSON records with no credential or
// payload.
func ordinaryJSON(n int) string {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, `{"id": %d, "path": "internal/mcp/server_%d.go", "status": "Completed", "message": "The request finished without errors", "tags": ["alpha", "Beta"]},`+"\n", i, i%97)
	}
	b.WriteString("null]")
	return b.String()
}

func BenchmarkDoSanitize4MiB(b *testing.B) {
	const size = 4 << 20
	for _, input := range []struct{ name, text string }{
		{"base64", wrapLines(syntheticBase64(19, size/77*76), 76, "\n")},
		{"json", ordinaryJSON(size)},
	} {
		for _, fn := range []struct {
			name string
			run  func(string) string
		}{
			{"DoCredentials", func(s string) string { return DoCredentials(s) }},
			{"ElideEncodedPayloads", ElideEncodedPayloads},
			{"both", func(s string) string { return ElideEncodedPayloads(DoCredentials(s)) }},
		} {
			b.Run(input.name+"/"+fn.name, func(b *testing.B) {
				b.SetBytes(int64(len(input.text)))
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					fn.run(input.text)
				}
			})
		}
	}
}
