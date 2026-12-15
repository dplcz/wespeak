package main

import (
	"testing"

	"ts3client/book"
	"ts3client/protocol"
)

func TestSplitAndCutArgs(t *testing.T) {
	args := splitArgs(`"Voice Room" secret123`)
	if len(args) != 2 || args[0] != "Voice Room" || args[1] != "secret123" {
		t.Fatalf("unexpected splitArgs: %#v", args)
	}
	args = splitArgs(`饥`)
	if len(args) != 1 || args[0] != "饥" {
		t.Fatalf("unexpected unicode splitArgs: %#v", args)
	}

	first, rest := cutFirstArg(`"Alice Smith" hello world`)
	if first != "Alice Smith" || rest != "hello world" {
		t.Fatalf("unexpected cutFirstArg quoted: %q / %q", first, rest)
	}
	first, rest = cutFirstArg(`/pm 12 hi there`)
	if first != "/pm" || rest != "12 hi there" {
		t.Fatalf("unexpected cutFirstArg plain: %q / %q", first, rest)
	}
}

func TestParseOnOffAndResolvers(t *testing.T) {
	if v, err := parseOnOff("", false); err != nil || !v {
		t.Fatalf("toggle false -> want true, got %v err=%v", v, err)
	}
	if v, err := parseOnOff("off", true); err != nil || v {
		t.Fatalf("off -> want false, got %v err=%v", v, err)
	}
	if _, err := parseOnOff("maybe", false); err == nil {
		t.Fatal("expected error for invalid on/off token")
	}

	b := book.New()
	b.Apply(&protocol.ChannelList{ChannelId: 16, Name: "饥", IsUnencrypted: false})
	b.Apply(&protocol.ClientEnterView{ClientId: 7, TargetChannelId: 16, Name: "Alice"})

	if ch, err := resolveChannel(b, "16"); err != nil || ch.Name != "饥" {
		t.Fatalf("resolveChannel by id failed: %v %+v", err, ch)
	}
	if ch, err := resolveChannel(b, "饥"); err != nil || ch.Id != 16 {
		t.Fatalf("resolveChannel by name failed: %v %+v", err, ch)
	}
	if cl, err := resolveClient(b, "alice"); err != nil || cl.Id != 7 {
		t.Fatalf("resolveClient case-insensitive failed: %v %+v", err, cl)
	}
}
