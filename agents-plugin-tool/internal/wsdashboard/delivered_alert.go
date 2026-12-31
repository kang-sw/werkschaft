package wsdashboard

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

const alertReceiptPrefix = "[user ran from the dashboard] exec_id "

var (
	alertCommandHeader = regexp.MustCompile(`^\[ws call_user\] The user ran the command attached to your call_user alert [^\s();]+(?: \(label: [^\r\n]+\))?; its result follows\.$`)
	alertFileOutput    = regexp.MustCompile(`^output \(([0-9]+) bytes\) is in the file: .+$`)
	alertFileStart     = regexp.MustCompile(`^the file starts at byte ([1-9][0-9]*) of the output; earlier bytes were not retained\.$`)
	alertOutputTail    = regexp.MustCompile(`^(the output is no longer retained|the output file could not be written: .+|the output file was removed \(retention keeps 7 days and 100 MiB\)); output tail \(([0-9]+) bytes of ([0-9]+)\):$`)
)

// parseDeliveredAlert is display-only. The ring source is already the bare
// job ID: wsinbox.Entry.ExecNotice strips the trusted EventID's prefix and
// suffix before wsagent.execWakeEvent records it. Text alone cannot select
// this path, including legacy RingUser copies of a call_user receipt.
func parseDeliveredAlert(e wslive.RingEntry) (*ExecNoticeView, string, bool) {
	if e.Kind != wslive.RingWake || e.Cause != "background_exit" || e.Source == "" || strings.ContainsAny(e.Source, ": \t\r\n") {
		return nil, "", false
	}
	text, at := strings.TrimSpace(e.Text), ""
	if block, ok := wsinbox.ParseExecBlock(text); ok {
		if block.ID != e.Source {
			return nil, "", false
		}
		text, at = strings.TrimSpace(block.Body), block.At
	}
	lines := strings.Split(text, "\n")
	if !alertCommandHeader.MatchString(lines[0]) {
		return nil, "", false
	}
	// Alert labels, repeated requests and commands are opaque text. If they
	// quote another receipt, do not guess which completion the wrapper names.
	result := -1
	for i, line := range lines {
		if strings.HasPrefix(line, execNoticePrefix) || strings.HasPrefix(line, alertReceiptPrefix) {
			if result >= 0 {
				return nil, "", false
			}
			result = i
		}
	}
	if result < 2 || lines[result-1] != "" {
		return nil, "", false
	}
	if result > 2 {
		const repeated = "Your original request, repeated because your context may have changed since you sent it:"
		if result < 4 || lines[1] != repeated ||
			(!strings.HasPrefix(lines[2], "title: ") && !strings.HasPrefix(lines[2], "message: ")) {
			return nil, "", false
		}
	}
	var v *ExecNoticeView
	var ok bool
	if strings.HasPrefix(lines[result], execNoticePrefix) {
		v, ok = parseExecNotice(strings.Join(lines[result:], "\n"))
	} else {
		v, ok = parseAlertReceipt(lines[result:])
	}
	if !ok || v.ID != e.Source || v.State == "running" {
		return nil, "", false
	}
	v.Context = strings.Join(lines[:result-1], "\n")
	if v.CPUAdvisory != "" {
		v.Context += "\ncpu_advisory: " + v.CPUAdvisory
	}
	return v, at, true
}

// parseAlertReceipt reads composerReceipt's separate grammar, which has no
// exec.tail trailer. Keep the ordinary exec parser strict for its other callers.
func parseAlertReceipt(lines []string) (*ExecNoticeView, bool) {
	if len(lines) < 3 || !strings.HasPrefix(lines[0], alertReceiptPrefix) || !strings.HasPrefix(lines[1], execCmdPrefix) {
		return nil, false
	}
	v, ok := parseExecHeader(execNoticePrefix + strings.TrimPrefix(lines[0], alertReceiptPrefix))
	if !ok {
		return nil, false
	}
	output := -1
	for i := 2; i < len(lines); i++ {
		line := lines[i]
		if line == "output:" || line == "no output." || alertFileOutput.MatchString(line) || alertOutputTail.MatchString(line) {
			if output >= 0 {
				return nil, false
			}
			output = i
		}
	}
	if output < 0 {
		return nil, false
	}
	v.Command = strings.TrimPrefix(strings.Join(lines[1:output], "\n"), execCmdPrefix)
	if strings.TrimSpace(v.Command) == "" {
		return nil, false
	}
	v.Summary = execCommandSummary(v.Command, v.ID)
	switch line := lines[output]; {
	case line == "no output.":
		if output != len(lines)-1 {
			return nil, false
		}
		v.NoOutput = true
	case line == "output:":
		if output == len(lines)-1 {
			return nil, false
		}
		v.Output = strings.Join(lines[output+1:], "\n")
	case alertFileOutput.MatchString(line):
		if !validAlertFileOutput(lines[output:]) {
			return nil, false
		}
		// The retained file path, read guidance, byte offset and encoding note
		// all remain visible. Rendering never opens the referenced file.
		v.Output = strings.Join(lines[output:], "\n")
	default:
		parts := alertOutputTail.FindStringSubmatch(line)
		shown, shownOK := alertOutputCount(parts[2])
		total, totalOK := alertOutputCount(parts[3])
		if !shownOK || !totalOK || total == 0 {
			return nil, false
		}
		if v.ErrorText != "" {
			v.ErrorText += "\n"
		}
		v.ErrorText += parts[1]
		v.OutputShown, v.OutputTotal = shown, total
		v.Output = strings.Join(lines[output+1:], "\n")
	}
	return v, true
}

func validAlertFileOutput(lines []string) bool {
	parts := alertFileOutput.FindStringSubmatch(lines[0])
	count, ok := alertOutputCount(parts[1])
	if !ok || count == 0 || len(lines) < 2 || lines[1] != "read it with the ws fs read tool (offset and limit count lines; a line over 512 bytes is cut), or for long or single-line output by byte range through exec: head -c N FILE, tail -c N FILE, or tail -c +START FILE." {
		return false
	}
	i := 2
	if i < len(lines) {
		if start := alertFileStart.FindStringSubmatch(lines[i]); start != nil {
			offset, ok := alertOutputCount(start[1])
			if !ok || offset >= count {
				return false
			}
			i++
		}
	}
	if i < len(lines) && lines[i] == "the file is UTF-8 text: invalid bytes appear as U+FFFD and NUL bytes as U+2400." {
		i++
	}
	return i == len(lines)
}

func alertOutputCount(raw string) (int, bool) {
	n, err := strconv.Atoi(raw)
	return n, err == nil && n >= 0 && strconv.Itoa(n) == raw
}

// AlertWakeText retains the full diagnostics when a call_user completion is
// malformed, ambiguous, or mismatched and therefore stays a generic wake.
func (e ConvEntry) AlertWakeText() string {
	if e.Kind != wslive.RingWake || e.Cause != "background_exit" {
		return ""
	}
	text := strings.TrimSpace(e.Text)
	if block, ok := wsinbox.ParseExecBlock(text); ok {
		text = strings.TrimSpace(block.Body)
	}
	if strings.HasPrefix(text, "[ws call_user]") {
		return e.Text
	}
	return ""
}
