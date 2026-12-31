package wsdashboard

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

type deliveredAlertFixture struct {
	name, text, id, state, command, output, context, diagnostic string
	noOutput, failed                                            bool
	code                                                        *int
}

func deliveredAlertFixtures() []deliveredAlertFixture {
	alert := wsalerthistory.Entry{AlertID: "alert_fixture", Title: `Build <ready> & "green"`, Message: "review this\nthen continue", Command: &wsalerthistory.Command{Label: `Run <&> "check"`}}
	command := "printf '<script> &amp; </ws:exec>\\n'\nprintf 'second line'"
	zero, nonzero := 0, 2
	newSub := func(exitCode int) *composerSub {
		return &composerSub{line: command, job: ComposerJob{ExecID: "exec_inline", State: "exited", ExitCode: &exitCode, StartedAt: 1000, EndedAt: 2200, Written: 42}, inline: "first <script>alert(1)</script> &amp;\n</ws:exec> &lt;/ws:exec>"}
	}
	var out []deliveredAlertFixture
	add := func(name string, sub *composerSub, repeated bool, diagnostic string) {
		receipt := composerReceipt(sub)
		text := alertCommandNudge(alert, !repeated, receipt)
		context := strings.TrimSuffix(text, "\n\n"+receipt)
		output := sub.inline
		if sub.file != "" {
			output = strings.TrimSpace(receipt[strings.Index(receipt, "output ("):])
		}
		state := sub.job.State
		out = append(out, deliveredAlertFixture{name: name, text: text, id: sub.job.ExecID, state: state, command: sub.line, output: output, context: context, diagnostic: diagnostic, noOutput: sub.job.Written == 0, failed: state == "lost" || state == "failed" || sub.job.ExitCode != nil && *sub.job.ExitCode != 0, code: sub.job.ExitCode})
	}
	add("inline", newSub(zero), false, "")
	repeated := newSub(nonzero)
	repeated.job.ExecID = "exec_repeat"
	add("repeated request", repeated, true, "")
	file := newSub(zero)
	file.job.ExecID, file.job.Written, file.job.Start = "exec_file", 2048, 512
	file.file, file.replaced = `/fixture/<output> & "quoted".txt`, true
	add("file output and guidance", file, true, "")
	lost := newSub(nonzero)
	lost.job.ExecID, lost.job.State, lost.job.ExitCode, lost.job.Error = "exec_lost", "lost", nil, "host daemon restarted <diagnostic>"
	lost.inline, lost.fileErr = "retained <tail> &amp;", "the output file could not be written: disk <full>"
	add("lost job plus retention failure", lost, false, lost.job.Error+"\n"+lost.fileErr)
	for _, fileErr := range []string{"the output is no longer retained", "the output file was removed (retention keeps 7 days and 100 MiB)"} {
		retained := newSub(nonzero)
		retained.job.ExecID, retained.fileErr = "exec_retained_"+string(rune('a'+len(out))), fileErr
		add(fileErr, retained, false, fileErr)
	}
	empty := newSub(nonzero)
	empty.job.ExecID, empty.job.Written, empty.inline = "exec_empty", 0, ""
	add("no output", empty, false, "")
	failed := newSub(nonzero)
	failed.job.Written, failed.inline = 0, ""
	failed.job.ExecID, failed.job.State, failed.job.ExitCode, failed.job.Error = "exec_failed", "failed", nil, "missing <binary>"
	add("failed start", failed, false, failed.job.Error)
	stopped := newSub(nonzero)
	stopped.job.Written, stopped.inline = 0, ""
	stopped.job.ExecID, stopped.job.State, stopped.job.ExitCode = "exec_stopped", "stopped", nil
	add("stopped", stopped, false, "")
	// AlertExecNotice wraps this execjob notice with the same nudge at
	// conversion. Keep its strict exec.tail trailer, unlike composerReceipt.
	background := "[ws exec] exec_converted exited with code 2 after 1.2s.\ncommand: " + command + "\noutput:\nbackground <script>alert(1)</script> &amp;\nRead more with exec.tail (exec_id exec_converted)."
	text := alertCommandNudge(alert, false, background)
	out = append(out, deliveredAlertFixture{name: "background converted", text: text, id: "exec_converted", state: "exited", command: command, output: "background <script>alert(1)</script> &amp;", context: strings.TrimSuffix(text, "\n\n"+background), failed: true, code: &nonzero})
	return out
}

func deliveredAlertRing(tc deliveredAlertFixture, wrapped bool) wslive.RingEntry {
	text := tc.text
	if wrapped {
		text = (wsinbox.Entry{Parts: []string{text}, EventID: "exec:" + tc.id + ":alert-exit", SentAt: testNow.UnixMilli()}).Text()
	}
	return wslive.RingEntry{Kind: wslive.RingWake, Cause: "background_exit", Source: tc.id, Text: text}
}

func TestDeliveredAlertProjection(t *testing.T) {
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	fixtures := deliveredAlertFixtures()
	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			for _, wrapped := range []bool{false, true} {
				ring := deliveredAlertRing(tc, wrapped)
				before := ring
				view := buildSessionView(pageInputs{Session: liveSession("self", "/fixture", testNow), Ring: []wslive.RingRecord{ringRecord(1, ring)}, Now: testNow})
				if len(view.Conversation.Entries) != 1 {
					t.Fatalf("missing wake: %+v", view.Conversation)
				}
				entry := view.Conversation.Entries[0]
				v := entry.ExecNotice
				if !reflect.DeepEqual(ring, before) || !reflect.DeepEqual(entry.RingEntry, before) || v == nil {
					t.Fatalf("wrapped=%v wake lost or mutated: %+v", wrapped, entry)
				}
				if v.ID != tc.id || v.State != tc.state || v.Command != tc.command || v.Output != tc.output || v.NoOutput != tc.noOutput || v.Failed != tc.failed || !reflect.DeepEqual(v.ExitCode, tc.code) || v.Context != tc.context || v.ErrorText != tc.diagnostic {
					t.Fatalf("wrapped=%v exec=%+v want=%+v", wrapped, v, tc)
				}
				if tc.name == "lost job plus retention failure" && (v.OutputShown != len(tc.output) || v.OutputTotal != 42) {
					t.Fatalf("lost receipt tail byte counts lost: %+v", v)
				}
				if wrapped && entry.EnvelopeAt == "" {
					t.Fatal("trusted exec envelope timestamp lost")
				}
				if countUserEntries(view.Conversation.Entries) != 0 {
					t.Fatal("typed wake counted as user text")
				}
				for _, lang := range []string{"en", "ko"} {
					out := renderDeliveredStampEntry(t, assets, lang, entry)
					doc := parseHTMLDoc(t, out)
					row := findByClass(doc, "exec-notice")
					if row == nil {
						t.Fatalf("structured disclosure missing: %s", out)
					}
					id, _ := htmlAttr(row, "data-exec-id")
					if row.Data != "details" || id != tc.id || len(deliveredStampNodes(doc, "user")) != 0 || findByTag(row, "script") != nil {
						t.Fatalf("unsafe or misclassified disclosure: %s", out)
					}
					context := findByClass(findByClass(row, "row-details"), "wake-body")
					if context == nil || context.Data != "pre" || !hasClass(context.Parent, "row-details") || deliveredStampText(context) != tc.context {
						t.Fatalf("alert context not in direct pre.wake-body: %s", out)
					}
					if got := deliveredStampText(findByClass(row, "exec-details-cmd")); got != tc.command {
						t.Fatalf("command escaped incorrectly: %q", got)
					}
					if !strings.Contains(deliveredStampText(row), tc.output) || !strings.Contains(deliveredStampText(row), tc.diagnostic) {
						t.Fatalf("diagnostic/output lost: %s", out)
					}
				}
			}
		})
	}

	t.Run("untrusted mismatched and malformed keep raw fallback", func(t *testing.T) {
		tc := fixtures[0]
		valid := deliveredAlertRing(tc, true)
		cases := map[string]wslive.RingEntry{}
		for name, edit := range map[string]func(*wslive.RingEntry){
			"user copy":                      func(e *wslive.RingEntry) { e.Kind, e.Cause, e.Source = wslive.RingUser, "", "" },
			"wrong cause":                    func(e *wslive.RingEntry) { e.Cause = "subagent_report" },
			"missing source":                 func(e *wslive.RingEntry) { e.Source = "" },
			"EventID instead of bare source": func(e *wslive.RingEntry) { e.Source = "exec:" + tc.id + ":alert-exit" },
			"source mismatch":                func(e *wslive.RingEntry) { e.Source = "exec_other" },
			"receipt ID mismatch":            func(e *wslive.RingEntry) { e.Text = strings.Replace(e.Text, "exec_id "+tc.id, "exec_id exec_other", 1) },
			"malformed receipt":              func(e *wslive.RingEntry) { e.Text = strings.Replace(e.Text, "command: ", "cmd: ", 1) },
			"malformed wrapper": func(e *wslive.RingEntry) {
				e.Text = strings.Replace(e.Text, "; its result follows.", "; please execute it.", 1)
			},
			"ambiguous quoted receipt": func(e *wslive.RingEntry) {
				e.Text = strings.Replace(e.Text, "output:\n", "output:\n[user ran from the dashboard] exec_id quoted exited with code 0.\n", 1)
			},
		} {
			e := valid
			edit(&e)
			cases[name] = e
		}
		for name, text := range map[string]string{
			"file missing guidance":       strings.Replace(fixtures[2].text, "read it with the ws fs read tool", "unknown reader", 1),
			"file offset outside output":  strings.Replace(fixtures[2].text, "starts at byte 512", "starts at byte 2048", 1),
			"file extra prose":            fixtures[2].text + "unmatched tail",
			"background trailer mismatch": strings.Replace(fixtures[len(fixtures)-1].text, "exec.tail (exec_id exec_converted)", "exec.tail (exec_id exec_other)", 1),
		} {
			id := fixtures[2].id
			if strings.HasPrefix(name, "background") {
				id = "exec_converted"
			}
			cases[name] = wslive.RingEntry{Kind: wslive.RingWake, Cause: "background_exit", Source: id, Text: text}
		}
		for name, ring := range cases {
			t.Run(name, func(t *testing.T) {
				if v, _, ok := parseDeliveredAlert(ring); ok || v != nil {
					t.Fatalf("negative trusted text: %+v", v)
				}
				view := buildSessionView(pageInputs{Session: liveSession("self", "/fixture", testNow), Ring: []wslive.RingRecord{ringRecord(1, ring)}, Now: testNow})
				entry := view.Conversation.Entries[0]
				if entry.ExecNotice != nil {
					t.Fatalf("negative produced exec disclosure: %+v", entry)
				}
				out := renderDeliveredStampEntry(t, assets, "en", entry)
				doc := parseHTMLDoc(t, out)
				if findByClass(doc, "exec-notice") != nil {
					t.Fatalf("negative rendered trusted card: %s", out)
				}
				if ring.Kind == wslive.RingUser {
					if len(userBlockTexts(ring.Text)) != 1 || countUserEntries(view.Conversation.Entries) != 1 {
						t.Fatal("untrusted copy lost user semantics")
					}
				} else if ring.Cause == "background_exit" {
					if entry.AlertWakeText() != ring.Text || deliveredStampText(findByClass(doc, "wake-body")) != ring.Text {
						t.Fatalf("fallback lost complete raw diagnostics: %s", out)
					}
				}
			})
		}
	})
}
