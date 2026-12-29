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
	if !strings.Contains(stdout.String(), "ts3vlan probe") ||
		!strings.Contains(stdout.String(), "ts3vlan nat-probe") ||
		!strings.Contains(stdout.String(), "ts3vlan hw-probe") ||
		!strings.Contains(stdout.String(), "ts3vlan bench") ||
		!strings.Contains(stdout.String(), "ts3vlan fwd") {
		t.Fatalf("unexpected help output: %s", stdout.String())
	}
}

func TestParsePhase0P2PProbeArgs(t *testing.T) {
	var stderr bytes.Buffer
	natOpts, err := parseNATProbeArgs([]string{"-no-stun", "-stun=127.0.0.1:3478,127.0.0.2:3478", "-max-stun-v4=2", "-show-ip"}, &stderr)
	if err != nil {
		t.Fatalf("parseNATProbeArgs: %v", err)
	}
	if natOpts.cfg.EnableSTUN || !natOpts.showIP || natOpts.cfg.MaxSTUNServersIPv4 != 2 || len(natOpts.cfg.STUNServers) != 2 {
		t.Fatalf("unexpected natOpts: %+v", natOpts)
	}
	if _, err := parseNATProbeArgs([]string{"-max-stun-v4=99"}, &stderr); err == nil {
		t.Fatal("expected max-stun-v4 validation error")
	}

	hwOpts, err := parseHWProbeArgs([]string{"-addr=127.0.0.1:9987", "-packets=10", "-skip-mute-ref"}, &stderr)
	if err != nil {
		t.Fatalf("parseHWProbeArgs: %v", err)
	}
	if hwOpts.addr != "127.0.0.1:9987" || hwOpts.cfg.PacketsPerCase != 10 || hwOpts.cfg.IncludeMuteBaseline {
		t.Fatalf("unexpected hwOpts: %+v", hwOpts)
	}
	if _, err := parseHWProbeArgs([]string{}, &stderr); err == nil {
		t.Fatal("expected missing addr error")
	}
}

func TestParseRelaySpecsAndLoopbackValidation(t *testing.T) {
	e, err := parseExposeSpec("tcp:22:127.0.0.1:22")
	if err != nil || e.proto != "tcp" || e.port != 22 || e.target != "127.0.0.1:22" {
		t.Fatalf("unexpected expose spec: %+v err=%v", e, err)
	}
	e2, err := parseExposeSpec("udp:9001:echo")
	if err != nil || e2.proto != "udp" || e2.port != 9001 || e2.target != "echo" {
		t.Fatalf("unexpected udp echo spec: %+v err=%v", e2, err)
	}
	if _, err := parseExposeSpec("sctp:9001:echo"); err == nil {
		t.Fatal("expected unsupported proto error")
	}

	fw, err := parseForwardSpec("tcp:127.0.0.1:19000:10.244.1.42:9000")
	if err != nil || fw.proto != "tcp" || fw.listenAddr != "127.0.0.1:19000" || fw.peer != "10.244.1.42" || fw.remotePort != 9000 {
		t.Fatalf("unexpected forward spec: %+v err=%v", fw, err)
	}
	fw6, err := parseForwardSpec("udp:[::1]:19001:12:9001")
	if err != nil || fw6.proto != "udp" || fw6.listenAddr != "[::1]:19001" || fw6.peer != "12" || fw6.remotePort != 9001 {
		t.Fatalf("unexpected IPv6 forward spec: %+v err=%v", fw6, err)
	}
	if _, err := parseForwardSpec("tcp:127.0.0.1:19000:10.244.1.42:0"); err == nil {
		t.Fatal("expected port 0 error")
	}

	if err := validateLoopbackAddr("127.0.0.1:17777"); err != nil {
		t.Fatalf("expected loopback valid: %v", err)
	}
	if err := validateLoopbackAddr("[::1]:17777"); err != nil {
		t.Fatalf("expected IPv6 loopback valid: %v", err)
	}
	if err := validateLoopbackAddr("localhost:17777"); err != nil {
		t.Fatalf("expected localhost valid: %v", err)
	}
	if err := validateLoopbackAddr("0.0.0.0:17777"); err == nil {
		t.Fatal("expected non-loopback 0.0.0.0 rejected")
	}
	if err := validateLoopbackAddr("192.168.1.5:17777"); err == nil {
		t.Fatal("expected LAN IP rejected")
	}

	ports, err := parsePortList("4445, 25565, 27015")
	if err != nil || len(ports) != 3 || ports[0] != 4445 || ports[2] != 27015 {
		t.Fatalf("unexpected parsePortList: %v err=%v", ports, err)
	}
	if empty, err := parsePortList(""); err != nil || len(empty) != 0 {
		t.Fatalf("expected empty port list valid, got %v err=%v", empty, err)
	}
	if _, err := parsePortList("4445,0"); err == nil {
		t.Fatal("expected port 0 rejected")
	}
	if _, err := parsePortList("70000"); err == nil {
		t.Fatal("expected port >65535 rejected")
	}
}
