package wswhiteboard

import (
	"bytes"
	"testing"

	"github.com/yuin/goldmark"
)

func TestDoubleTildeStrikethrough(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "single tilde", in: "~a~", want: "<p>~a~</p>\n"},
		{name: "double tilde", in: "~~a~~", want: "<p><del>a</del></p>\n"},
		{name: "numeric ranges", in: "10~20분 and 100%~119%", want: "<p>10~20분 and 100%~119%</p>\n"},
		{name: "triple tilde", in: "text ~~~a~~~", want: "<p>text ~~~a~~~</p>\n"},
		{name: "mixed range", in: "~10~20~", want: "<p>~10~20~</p>\n"},
		{name: "spaced range", in: "10~20분 ~ 30분", want: "<p>10~20분 ~ 30분</p>\n"},
		{name: "adjacent range", in: "~~old~~ and 10~20분", want: "<p><del>old</del> and 10~20분</p>\n"},
	}

	md := goldmark.New(goldmark.WithExtensions(DoubleTildeStrikethrough))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got bytes.Buffer
			if err := md.Convert([]byte(tt.in), &got); err != nil {
				t.Fatal(err)
			}
			if got.String() != tt.want {
				t.Fatalf("rendered %q as %q", tt.in, got.String())
			}
		})
	}
}
