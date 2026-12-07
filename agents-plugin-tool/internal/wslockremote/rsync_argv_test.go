package wslockremote

import (
	"reflect"
	"strings"
	"testing"
)

func TestValidateRsyncServerArgvAccept(t *testing.T) {
	cases := []struct {
		argv   []string
		sender bool
		path   string
	}{
		{strings.Fields("rsync --server --delete-before -g -l -o -p -D -r -t --dirs . tree/"), false, "tree/"},
		{strings.Fields("rsync --server --sender -g -l -o -p -D -r -t --dirs . tree/"), true, "tree/"},
		// GNU protocol capability suffix: table coverage pending live GNU acceptance.
		{strings.Fields("rsync --server -logDtpre.iLsfxCIvu --delete . tree/"), false, "tree/"},
		{strings.Fields("rsync --server --sender -logDtpre.iLsfxCIvu . tree/"), true, "tree/"},
		{[]string{"rsync", "--server", "-r", ".", "path with spaces"}, false, "path with spaces"},
	}
	for _, tt := range cases {
		got, err := ValidateRsyncServerArgv(tt.argv)
		if err != nil || got.Sender != tt.sender || got.Path != tt.path {
			t.Fatalf("%q: %+v %v", tt.argv, got, err)
		}
		start := 2
		if tt.sender {
			start++
		}
		if !reflect.DeepEqual(got.Options, tt.argv[start:len(tt.argv)-2]) {
			t.Fatalf("options: %q", got.Options)
		}
	}
}
func TestValidateRsyncServerArgvReject(t *testing.T) {
	for _, option := range []string{
		"--rsync-path=evil", "--rsync-path", "-e", "-essh", "--rsh", "--rsh=ssh",
		"--daemon", "--config", "--config=evil", "-M", "-Mevil", "--remote-option", "--remote-option=evil",
		"--files-from", "--files-from=evil", "--exclude-from=evil", "--include-from=evil",
		"--temp-dir=evil", "--partial-dir=evil", "--backup-dir=evil", "--compare-dest=evil", "--copy-dest=evil", "--link-dest=evil",
		"--log-file", "--log-file=evil", "--write-batch=evil", "--read-batch=evil", "--remove-source-files",
		"--sender", "--server", "-logDtpre.ssh", "-logDtprR", "--unknown",
	} {
		argv := []string{"rsync", "--server", "-r", option, ".", "tree"}
		if _, err := ValidateRsyncServerArgv(argv); err == nil {
			t.Fatalf("accepted %q", argv)
		}
	}
	for _, argv := range [][]string{
		nil, {"ssh", "--server", "-r", ".", "tree"}, {"rsync", "-r", ".", "tree"},
		{"rsync", "--server"}, {"rsync", "--server", "--sender"},
		{"rsync", "--server", "-r", "tree"}, {"rsync", "--server", "-r", "x", "tree"},
		{"rsync", "--server", "-r", ".", "tree", "extra"}, {"rsync", "--server", "-r", ".", ""},
		{"rsync", "--server", "-r", ".", "tree\n"}, {"rsync", "--server", "-r", ".", "tree\x00"},
	} {
		if _, err := ValidateRsyncServerArgv(argv); err == nil {
			t.Fatalf("accepted %q", argv)
		}
	}
}
