package wsxmlcmd

import "testing"

func TestWrefBodiesPreserveForeignNamespaceAndBoundaries(t *testing.T) {
	grammar := Grammar{Prefix: "wb:", LiteralCode: true, RefuseFieldOpenings: true, Commands: map[string]Spec{
		"panel": {Kind: Leaf}, "log": {Kind: Leaf}, "add": {Kind: Container, Fields: []string{"title", "option", "why", "recommend", "link"}},
	}}
	for _, token := range []string{`<ws:wref q="123"/>`, `<ws:wref p="p3">paired &amp; label</ws:wref>`} {
		input := `<wb:panel>` + token + `</wb:panel><wb:log>` + token + `</wb:log><wb:add><wb:title>` + token + `</wb:title><wb:option>` + token + `</wb:option><wb:why>` + token + `</wb:why><wb:recommend>a: ` + token + `</wb:recommend><wb:link>` + token + `</wb:link></wb:add><wb:log>tail</wb:log>`
		commands, problems := parse(grammar, input)
		if len(problems) != 0 || len(commands) != 4 {
			t.Fatalf("commands=%+v problems=%v", commands, problems)
		}
		if commands[0].Body != Decode(token) || commands[1].Body != Decode(token) || commands[3].Body != "tail" {
			t.Fatalf("leaf boundary changed: %+v", commands)
		}
		for _, field := range []string{"title", "option", "why", "recommend", "link"} {
			want := Decode(token)
			if field == "recommend" {
				want = "a: " + want
			}
			got := commands[2].FieldsOf("wb:" + field)
			if len(got) != 1 || got[0] != want {
				t.Errorf("%s=%q want %q", field, got, want)
			}
		}
	}
}
