//go:build ignore

// Run from the repository root:
//
//	go run ./scripts/pack_sounds.go -unpack internal/gui/sounds/assets build/wav
//	go run ./scripts/pack_sounds.go build/wav internal/gui/sounds/assets
package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"ts3client/internal/gui/sounds/packed"
)

func main() {
	unpack := flag.Bool("unpack", false, "restore original WAVs")
	flag.Parse()
	if flag.NArg() != 2 {
		log.Fatal("usage: pack_sounds [-unpack] inputDir outputDir")
	}
	pattern := "*.wav"
	if *unpack {
		pattern += ".z"
	}
	files, err := filepath.Glob(filepath.Join(flag.Arg(0), pattern))
	if err != nil || len(files) == 0 {
		log.Fatalf("no files matching %s in %s", pattern, flag.Arg(0))
	}
	if err := os.MkdirAll(flag.Arg(1), 0755); err != nil {
		log.Fatal(err)
	}
	for _, path := range files {
		in, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		name := filepath.Base(path)
		var out []byte
		if *unpack {
			out, err = packed.Decode(bytes.NewReader(in))
			name = strings.TrimSuffix(name, ".z")
		} else {
			out, err = packed.Encode(in)
			name += ".z"
		}
		if err != nil {
			log.Fatalf("%s: %v", path, err)
		}
		if err := os.WriteFile(filepath.Join(flag.Arg(1), name), out, 0644); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s: %d -> %d bytes\n", name, len(in), len(out))
	}
}
