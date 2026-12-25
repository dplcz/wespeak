//go:build !android && !ios

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseProbeArgsFromEnvAndFlags(t *testing.T) {
	tmp := t.TempDir()
	envPath := filepath.Join(tmp, "probe.env")
	content := "# test config\nTS3_TEST_ADDR=127.0.0.1:19987\nTS3_TEST_PASSWORD=secretpw\nTS3_TEST_ENCRYPTED_CHANNEL=lab\nTS3_TEST_NICK=ProbeUser\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}

	var stderr bytes.Buffer
	opts, err := parseProbeArgs([]string{"-env", envPath, "-codecs=4,5,255", "-rates=50,100", "-passthrough-size=440"}, &stderr)
	if err != nil {
		t.Fatalf("parseProbeArgs: %v", err)
	}
	if opts.addr != "127.0.0.1:19987" || opts.serverPassword != "secretpw" || opts.channel != "lab" {
		t.Fatalf("unexpected env values: addr=%q ch=%q", opts.addr, opts.channel)
	}
	if opts.nickTX != "ProbeUser_vtx" || opts.nickRX != "WeSpeakProbeRX" {
		t.Fatalf("unexpected nicks: tx=%q rx=%q", opts.nickTX, opts.nickRX)
	}
	if opts.allowCustomLicenseRoot {
		t.Fatal("allowCustomLicenseRoot must default to false")
	}
	if len(opts.cfg.Codecs) != 3 || opts.cfg.Codecs[2] != 255 {
		t.Fatalf("unexpected codecs: %+v", opts.cfg.Codecs)
	}
	if len(opts.cfg.Rates) != 2 || opts.cfg.Rates[1] != 100 {
		t.Fatalf("unexpected rates: %+v", opts.cfg.Rates)
	}
	if opts.cfg.PassthroughSize != 440 {
		t.Fatalf("unexpected passthrough size: %d", opts.cfg.PassthroughSize)
	}
}

func TestParseProbeArgsValidationErrors(t *testing.T) {
	var stderr bytes.Buffer
	if _, err := parseProbeArgs([]string{}, &stderr); err == nil {
		t.Fatal("expected missing addr error")
	}
	if _, err := parseProbeArgs([]string{"-addr=127.0.0.1:9987", "-passthrough-size=481"}, &stderr); err == nil {
		t.Fatal("expected oversized passthrough error")
	}
	if _, err := parseProbeArgs([]string{"-addr=127.0.0.1:9987", "-codecs=300"}, &stderr); err == nil {
		t.Fatal("expected invalid codec error")
	}
	var stdout bytes.Buffer
	if err := run(t.Context(), []string{"help"}, &stdout, &stderr); err != nil {
		t.Fatalf("help failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "ts3vlan probe") {
		t.Fatalf("unexpected help output: %s", stdout.String())
	}
}
