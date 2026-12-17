//go:build ignore

package main

import (
	"log"
	"os"
	"path/filepath"

	"ts3client/cmd/ts3gui/internal/desktop"
)

func main() {
	out := filepath.Join("cmd", "ts3gui", "winres", "icon.png")
	if len(os.Args) > 1 && os.Args[1] != "" {
		out = os.Args[1]
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		log.Fatalf("mkdir %s: %v", filepath.Dir(out), err)
	}
	if err := os.WriteFile(out, desktop.AppIconPNG(), 0o644); err != nil {
		log.Fatalf("write %s: %v", out, err)
	}
}
