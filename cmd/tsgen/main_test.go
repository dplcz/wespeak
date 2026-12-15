package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestParseTOML(t *testing.T) {
	src := `
# Comment
fields = [
	{ map="cid", ts="cid", pretty="ChannelId", type="ChannelId" },
	{ map="client_servergroups", ts="client_servergroups", pretty="ServerGroups", type="ServerGroupId", mod="array" },
]

[[enum]]
name = "LogLevel"
variants = [
	{ name="Error", doc="Bad \"stuff\"", value=1 },
	{ name="Warning", doc="Maybe bad" },
]
`
	doc, err := parseTOML(src)
	if err != nil {
		t.Fatalf("parseTOML failed: %v", err)
	}
	fields, ok := doc["fields"].([]any)
	if !ok || len(fields) != 2 {
		t.Fatalf("expected 2 fields, got %#v", doc["fields"])
	}
	enums, ok := doc["enum"].([]any)
	if !ok || len(enums) != 1 {
		t.Fatalf("expected 1 enum, got %#v", doc["enum"])
	}
	e0 := enums[0].(map[string]any)
	if e0["name"] != "LogLevel" {
		t.Fatalf("unexpected enum name: %v", e0["name"])
	}
	vars := e0["variants"].([]any)
	v0 := vars[0].(map[string]any)
	if v0["doc"] != `Bad "stuff"` || v0["value"] != int64(1) {
		t.Fatalf("unexpected variant 0: %#v", v0)
	}
}

func TestGeneratorIdempotent(t *testing.T) {
	specDir := filepath.Join("..", "..", "tsdeclarations")
	if _, err := os.Stat(filepath.Join(specDir, "Messages.toml")); err != nil {
		t.Skipf("tsdeclarations not present at %s: %v", specDir, err)
	}

	dir1 := t.TempDir()
	dir2 := t.TempDir()
	if err := run(specDir, dir1, "protocol"); err != nil {
		t.Fatalf("run 1 failed: %v", err)
	}
	if err := run(specDir, dir2, "protocol"); err != nil {
		t.Fatalf("run 2 failed: %v", err)
	}

	files := []string{"enums_gen.go", "errors_gen.go", "permissions_gen.go", "messages_gen.go"}
	for _, name := range files {
		b1, err := os.ReadFile(filepath.Join(dir1, name))
		if err != nil {
			t.Fatalf("read %s from dir1: %v", name, err)
		}
		b2, err := os.ReadFile(filepath.Join(dir2, name))
		if err != nil {
			t.Fatalf("read %s from dir2: %v", name, err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatalf("non-deterministic output for %s", name)
		}
		// Also verify checked-in protocol/*_gen.go matches freshly generated output!
		checkedIn, err := os.ReadFile(filepath.Join("..", "..", "protocol", name))
		if err != nil {
			t.Fatalf("read checked-in protocol/%s: %v", name, err)
		}
		if !bytes.Equal(b1, checkedIn) {
			t.Fatalf("protocol/%s is out of date with tsdeclarations (run go generate ./protocol)", name)
		}
	}

	bdir1 := t.TempDir()
	bdir2 := t.TempDir()
	if err := runBook(specDir, bdir1, "book"); err != nil {
		t.Fatalf("runBook 1 failed: %v", err)
	}
	if err := runBook(specDir, bdir2, "book"); err != nil {
		t.Fatalf("runBook 2 failed: %v", err)
	}
	bookFiles := []string{"models_gen.go", "sync_gen.go"}
	for _, name := range bookFiles {
		b1, err := os.ReadFile(filepath.Join(bdir1, name))
		if err != nil {
			t.Fatalf("read %s from bdir1: %v", name, err)
		}
		b2, err := os.ReadFile(filepath.Join(bdir2, name))
		if err != nil {
			t.Fatalf("read %s from bdir2: %v", name, err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatalf("non-deterministic output for book/%s", name)
		}
		checkedIn, err := os.ReadFile(filepath.Join("..", "..", "book", name))
		if err != nil {
			t.Fatalf("read checked-in book/%s: %v", name, err)
		}
		if !bytes.Equal(b1, checkedIn) {
			t.Fatalf("book/%s is out of date with tsdeclarations (run go generate ./book)", name)
		}
	}
}
