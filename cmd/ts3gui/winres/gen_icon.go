//go:build ignore

package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"ts3client/cmd/ts3gui/internal/desktop"
)

func main() {
	out := filepath.Join("assets", "wespeak.ico")
	if len(os.Args) > 1 && os.Args[1] != "" {
		out = os.Args[1]
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		log.Fatalf("mkdir %s: %v", filepath.Dir(out), err)
	}
	data := desktop.AppIconPNG()
	if strings.EqualFold(filepath.Ext(out), ".ico") {
		data = desktop.AppIconICO()
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		log.Fatalf("write %s: %v", out, err)
	}
}
