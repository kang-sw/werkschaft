package wsxmlcmd

import (
	"strings"
	"testing"
)

func TestHiddenExtras(t *testing.T) {
	g := Grammar{Prefix: "x:", Group: &Group{Name: "topic", Attr: "name", HiddenExtras: []string{"legacy"}}}
	p := &Problems{}
	cmds := Parse(p, g, `<x:topic name="work" legacy="yes"/>`)
	if len(p.List) != 0 || len(cmds) != 1 {
		t.Fatalf("%v %v", p, cmds)
	}
	if v, ok := cmds[0].Scope.Extra("legacy"); !ok || v != "yes" {
		t.Fatal(cmds)
	}
	p = &Problems{}
	Parse(p, g, `<x:topic name="work" typo="yes"/>`)
	if strings.Contains(strings.Join(p.List, " "), "legacy") {
		t.Fatal(p)
	}
}
