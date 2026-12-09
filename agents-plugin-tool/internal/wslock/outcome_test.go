package wslock

import (
	"reflect"
	"testing"
)

const testDomain = "6f1c2a52-9d4e-4f0e-8a3b-2c1d0e9f8a7b"
const otherDomain = "0b7e3c1a-5d2f-4e6a-9c8b-1a2b3c4d5e6f"

func TestParseResultAcceptsTrailerWithLatePayloadLine(t *testing.T) {
	tail := []byte("build ok\n" + FormatResult(testDomain, OutcomeTimeout, TimeoutExitCode, nil) + "late flush\n")
	o, fs, ok := ParseResult(tail, testDomain, TimeoutExitCode)
	if !ok || o != OutcomeTimeout || fs != nil {
		t.Fatalf("ParseResult = %q %v %v", o, fs, ok)
	}
}

func TestParseResultRejectsExitMismatchWithoutFallback(t *testing.T) {
	tail := []byte(FormatResult(testDomain, OutcomePass, 0, nil) + FormatResult(testDomain, OutcomeFail, 3, nil))
	if o, _, ok := ParseResult(tail, testDomain, 0); ok {
		t.Fatalf("mismatched last trailer accepted as %q", o)
	}
}

func TestParseResultIgnoresForgedWrongDomain(t *testing.T) {
	tail := []byte(FormatResult(testDomain, OutcomeFail, 2, nil) + FormatResult(otherDomain, OutcomeTimeout, 2, nil))
	o, _, ok := ParseResult(tail, testDomain, 2)
	if !ok || o != OutcomeFail {
		t.Fatalf("ParseResult = %q %v", o, ok)
	}
	if _, _, ok := ParseResult([]byte(FormatResult(otherDomain, OutcomePass, 0, nil)), testDomain, 0); ok {
		t.Fatal("trailer for another domain accepted")
	}
}

func TestParseResultToleratesCRLFAndPartialLine(t *testing.T) {
	tail := []byte("no newline" + "ws-mcp lock[" + testDomain + "]: outcome=stopped exit=1\r\n")
	o, _, ok := ParseResult(tail, testDomain, 1)
	if !ok || o != OutcomeStopped {
		t.Fatalf("ParseResult = %q %v", o, ok)
	}
}

// Windows PowerShell 5.1 under -EncodedCommand writes `#< CLIXML` blocks with
// CP949 (non-UTF-8) bytes to stderr; the byte-oriented scan must still find
// the ASCII trailer after them.
func TestParseResultToleratesCLIXMLAndNonUTF8Stderr(t *testing.T) {
	cp949 := []byte{0xc7, 0xd1, 0xb1, 0xdb, 0xff, 0xfe, 0x80}
	var tail []byte
	tail = append(tail, "#< CLIXML\r\n<Objs Version=\"1.1.0.1\"><S S=\"Error\">"...)
	tail = append(tail, cp949...)
	tail = append(tail, "_x000D__x000A_</S></Objs>"...)
	tail = append(tail, cp949...)
	tail = append(tail, FormatResult(testDomain, OutcomeTimeout, TimeoutExitCode, &FetchStatus{State: FetchOK, Fetched: []string{"logs"}})...)
	tail = append(tail, cp949...)
	tail = append(tail, "\r\n"...)
	o, fs, ok := ParseResult(tail, testDomain, TimeoutExitCode)
	if !ok || o != OutcomeTimeout || fs == nil || fs.State != FetchOK {
		t.Fatalf("ParseResult = %q %+v %v", o, fs, ok)
	}
}

func TestParseResultSkipsMalformedTrailer(t *testing.T) {
	tail := []byte(FormatResult(testDomain, OutcomePass, 0, nil) + "ws-mcp lock[" + testDomain + "]: outcome=bogus exit=0\n")
	o, _, ok := ParseResult(tail, testDomain, 0)
	if !ok || o != OutcomePass {
		t.Fatalf("ParseResult = %q %v", o, ok)
	}
	if _, _, ok := ParseResult([]byte("plain output\n"), testDomain, 0); ok {
		t.Fatal("tail without trailer accepted")
	}
}

func TestParseResultReadsFetchStatus(t *testing.T) {
	want := &FetchStatus{State: FetchPartial, Fetched: []string{"logs"}, Missing: []string{"core.dmp"}}
	tail := []byte("out\n" + FormatResult(testDomain, OutcomeTimeout, TimeoutExitCode, want))
	o, fs, ok := ParseResult(tail, testDomain, TimeoutExitCode)
	if !ok || o != OutcomeTimeout || !reflect.DeepEqual(fs, want) {
		t.Fatalf("ParseResult = %q %+v %v", o, fs, ok)
	}
	skipped := FormatResult(testDomain, OutcomePass, 0, &FetchStatus{State: FetchSkipped})
	_, fs, ok = ParseResult([]byte(skipped), testDomain, 0)
	if !ok || fs == nil || fs.Fetched == nil || fs.Missing == nil || fs.State != FetchSkipped {
		t.Fatalf("skipped fetch = %+v %v", fs, ok)
	}
}

func TestOutcomePrecedence(t *testing.T) {
	cases := []struct{ cur, next, want string }{
		{"", OutcomeFail, OutcomeFail},
		{OutcomeFail, OutcomeFenced, OutcomeFenced},
		{OutcomeFenced, OutcomeStopped, OutcomeFenced},
		{OutcomeStopped, OutcomeTimeout, OutcomeTimeout},
		{OutcomeCancelled, OutcomePass, OutcomeCancelled},
		{OutcomeTimeout, OutcomeFenced, OutcomeTimeout},
		{OutcomePass, "unknown", OutcomePass},
	}
	for _, c := range cases {
		if got := MergeOutcome(c.cur, c.next); got != c.want {
			t.Errorf("MergeOutcome(%q, %q) = %q, want %q", c.cur, c.next, got, c.want)
		}
	}
	if OutcomeFromExit(0) != OutcomePass || OutcomeFromExit(TimeoutExitCode) != OutcomeFail {
		t.Fatal("OutcomeFromExit")
	}
}

func TestValidateTimeoutSec(t *testing.T) {
	for _, ok := range []int64{0, 1, MaxTimeoutSec} {
		if err := ValidateTimeoutSec(ok); err != nil {
			t.Errorf("ValidateTimeoutSec(%d) = %v", ok, err)
		}
	}
	for _, bad := range []int64{-1, MaxTimeoutSec + 1} {
		if ValidateTimeoutSec(bad) == nil {
			t.Errorf("ValidateTimeoutSec(%d) accepted", bad)
		}
	}
}

func TestReleasedOutcomeIsNeutral(t *testing.T) {
	if !ValidOutcome(OutcomeReleased) {
		t.Fatal("released invalid")
	}
	for _, richer := range []string{OutcomePass, OutcomeFail, OutcomeStopped, OutcomeCancelled, OutcomeTimeout, OutcomeFenced} {
		if MergeOutcome(OutcomeReleased, richer) != richer || MergeOutcome(richer, OutcomeReleased) != richer {
			t.Fatal(richer)
		}
	}
}

func TestGuardOutcomesAndExitCodesT0(t *testing.T) {
	if GuardBlockedExitCode != 75 || GuardTerminatedExitCode != 76 {
		t.Fatalf("guard exit codes = (%d, %d), want (75, 76)", GuardBlockedExitCode, GuardTerminatedExitCode)
	}
	if GuardReasonBlocked != "guard_blocked" || GuardReasonTerminated != "guard_terminated" {
		t.Fatalf("guard reasons = (%q, %q)", GuardReasonBlocked, GuardReasonTerminated)
	}
	if !ValidOutcome(OutcomeFail) || !ValidOutcome(OutcomeFenced) {
		t.Fatal("fail or fenced unexpectedly invalid")
	}
	if OutcomeRank(OutcomeFenced) <= OutcomeRank(OutcomeStopped) ||
		OutcomeRank(OutcomeFenced) <= OutcomeRank(OutcomeCancelled) ||
		OutcomeRank(OutcomeFenced) <= OutcomeRank(OutcomeFail) {
		t.Fatalf("unexpected fenced rank: fenced=%d stopped=%d cancelled=%d fail=%d",
			OutcomeRank(OutcomeFenced), OutcomeRank(OutcomeStopped), OutcomeRank(OutcomeCancelled), OutcomeRank(OutcomeFail))
	}

	blockedTail := []byte(FormatResult(testDomain, OutcomeFail, GuardBlockedExitCode, nil))
	if o, _, ok := ParseResult(blockedTail, testDomain, GuardBlockedExitCode); !ok || o != OutcomeFail {
		t.Fatalf("blocked ParseResult = (%q, %v), want (%q, true)", o, ok, OutcomeFail)
	}
	termTail := []byte(FormatResult(testDomain, OutcomeFenced, GuardTerminatedExitCode, nil))
	if o, _, ok := ParseResult(termTail, testDomain, GuardTerminatedExitCode); !ok || o != OutcomeFenced {
		t.Fatalf("terminated ParseResult = (%q, %v), want (%q, true)", o, ok, OutcomeFenced)
	}
}
