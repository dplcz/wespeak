//go:build !android && !ios

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"ts3client/client"
	"ts3client/internal/vlan"
)

type natProbeCLIArgs struct {
	cfg     vlan.NATProbeConfig
	timeout time.Duration
	jsonOut string
	showIP  bool
}

func parseNATProbeArgs(args []string, stderr io.Writer) (*natProbeCLIArgs, error) {
	def := vlan.DefaultNATProbeConfig()
	fs := flag.NewFlagSet("ts3vlan nat-probe", flag.ContinueOnError)
	fs.SetOutput(stderr)

	noSTUN := fs.Bool("no-stun", false, "Disable all external STUN DNS/UDP queries (pure local/IPv6/UPnP mode)")
	noUPnP := fs.Bool("no-upnp", false, "Disable UPnP IGD SSDP discovery")
	noNATPMP := fs.Bool("no-nat-pmp", false, "Disable NAT-PMP (RFC 6886) gateway query")
	noIPv6STUN := fs.Bool("no-ipv6-stun", false, "Skip STUN reachability test over global IPv6")
	testPortMap := fs.Bool("test-upnp-map", false, "Test UPnP/NAT-PMP AddPortMapping (300s lease) and immediately delete it")
	stunList := fs.String("stun", "", "Comma-separated custom STUN host:port servers (defaults to built-in list)")
	stunTimeout := fs.Duration("stun-timeout", def.STUNTimeout, "Per-server STUN UDP timeout")
	maxV4 := fs.Int("max-stun-v4", def.MaxSTUNServersIPv4, "Maximum distinct IPv4 STUN server IPs to sample sequentially")
	maxV6 := fs.Int("max-stun-v6", def.MaxSTUNServersIPv6, "Maximum distinct IPv6 STUN server IPs to sample")
	upnpTimeout := fs.Duration("upnp-timeout", def.UPnPTimeout, "SSDP / NAT-PMP discovery timeout")
	timeout := fs.Duration("timeout", 20*time.Second, "Overall NAT probe timeout")
	showIP := fs.Bool("show-ip", false, "Display raw public IP addresses (redacted by default)")
	jsonOut := fs.String("json", "", "Write JSON report to path, or '-' for stdout")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if *maxV4 <= 0 || *maxV4 > 10 {
		return nil, fmt.Errorf("-max-stun-v4 %d out of [1, 10]", *maxV4)
	}
	if *maxV6 <= 0 || *maxV6 > 6 {
		return nil, fmt.Errorf("-max-stun-v6 %d out of [1, 6]", *maxV6)
	}

	servers := def.STUNServers
	if strings.TrimSpace(*stunList) != "" {
		servers = splitCSV(*stunList)
		if len(servers) == 0 {
			return nil, errors.New("-stun list is empty")
		}
	}

	cfg := vlan.NATProbeConfig{
		EnableSTUN:         !*noSTUN,
		EnableUPnP:         !*noUPnP,
		EnableNATPMP:       !*noNATPMP,
		TestPortMap:        *testPortMap,
		EnableIPv6STUN:     !*noIPv6STUN,
		STUNServers:        servers,
		STUNTimeout:        *stunTimeout,
		MaxSTUNServersIPv4: *maxV4,
		MaxSTUNServersIPv6: *maxV6,
		UPnPTimeout:        *upnpTimeout,
	}
	return &natProbeCLIArgs{
		cfg:     cfg,
		timeout: *timeout,
		jsonOut: *jsonOut,
		showIP:  *showIP,
	}, nil
}

func runNATProbeCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	opts, err := parseNATProbeArgs(args, stderr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()

	report, probeErr := vlan.RunNATProbe(ctx, opts.cfg)
	if report != nil {
		summary := vlan.FormatNATProbeReport(report, opts.showIP)
		jsonView := report
		if !opts.showIP {
			jsonView = vlan.RedactNATProbeReport(report)
		}
		if opts.jsonOut == "-" {
			fmt.Fprintln(stderr, summary)
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(jsonView); err != nil {
				return err
			}
		} else {
			fmt.Fprint(stdout, summary)
			if opts.jsonOut != "" {
				data, err := json.MarshalIndent(jsonView, "", "  ")
				if err != nil {
					return err
				}
				if err := os.WriteFile(opts.jsonOut, data, 0o600); err != nil {
					return err
				}
			}
		}
	}
	return probeErr
}

type hwProbeCLIArgs struct {
	addr                   string
	serverPassword         string
	channel                string
	channelPassword        string
	nickTX                 string
	nickRX                 string
	secLevel               int
	allowCustomLicenseRoot bool
	timeout                time.Duration
	debug                  bool
	jsonOut                string
	cfg                    vlan.HWProbeConfig
}

func parseHWProbeArgs(args []string, stderr io.Writer) (*hwProbeCLIArgs, error) {
	def := vlan.DefaultHWProbeConfig()
	fs := flag.NewFlagSet("ts3vlan hw-probe", flag.ContinueOnError)
	fs.SetOutput(stderr)

	envFile := fs.String("env", "", "Optional local env file (e.g. .env.local) supplying TS3_TEST_* defaults")
	addr := fs.String("addr", "", "Self-hosted TS3 test server address (host:port)")
	password := fs.String("password", "", "Server password (optional)")
	channel := fs.String("channel", "", "Target channel name or path to join before probing (optional)")
	channelPass := fs.String("channel-password", "", "Target channel password (optional)")
	nickTX := fs.String("nick-tx", "", "TX probe bot nickname (default WeSpeakHWTX)")
	nickRX := fs.String("nick-rx", "", "RX probe bot nickname (default WeSpeakHWRX)")
	secLevel := fs.Int("security-level", 8, "Minimum Hashcash security level for ephemeral identities")
	allowCustomRoot := fs.Bool("allow-custom-license-root", false, "Allow custom/test license root key (never use on public servers)")
	timeout := fs.Duration("timeout", 90*time.Second, "Overall probe timeout")
	debug := fs.Bool("debug", false, "Enable verbose protocol logs")
	jsonOut := fs.String("json", "", "Write JSON report to path, or '-' for stdout")

	packets := fs.Int("packets", def.PacketsPerCase, "WVP0 frames sent per hardware-flag case")
	size := fs.Int("size", def.PacketSize, "WVP0 frame size in bytes (<=480)")
	interval := fs.Duration("interval", def.PacketInterval, "Spacing between packets inside each case")
	flagSettle := fs.Duration("flag-settle", def.FlagSettleWait, "Wait time after clientupdate before sending frames")
	rxSettle := fs.Duration("rx-settle", def.RxSettleWait, "Wait time after sending each case for trailing packets")
	skipMuteRef := fs.Bool("skip-mute-ref", false, "Skip muted reference rows")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	envVals, err := vlan.MergeLiveEnv(*envFile)
	if err != nil {
		return nil, fmt.Errorf("load env: %w", err)
	}
	pick := func(flagVal, flagName, envKey string) string {
		if visited[flagName] {
			return flagVal
		}
		if flagVal != "" {
			return flagVal
		}
		return envVals[envKey]
	}

	resolvedAddr := pick(*addr, "addr", "TS3_TEST_ADDR")
	if resolvedAddr == "" {
		return nil, errors.New("server address is required (-addr, -env, or TS3_TEST_ADDR)")
	}
	resolvedTX := pick(*nickTX, "nick-tx", "TS3_TEST_NICK")
	if resolvedTX == "" {
		resolvedTX = "WeSpeakHWTX"
	} else if !visited["nick-tx"] {
		resolvedTX += "_hwtx"
	}
	resolvedRX := pick(*nickRX, "nick-rx", "TS3_TEST_NICK_RX")
	if resolvedRX == "" {
		resolvedRX = "WeSpeakHWRX"
	}

	cfg := vlan.HWProbeConfig{
		PacketsPerCase:      *packets,
		PacketSize:          *size,
		PacketInterval:      *interval,
		FlagSettleWait:      *flagSettle,
		RxSettleWait:        *rxSettle,
		IncludeMuteBaseline: !*skipMuteRef,
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	ch := pick(*channel, "channel", "TS3_TEST_ENCRYPTED_CHANNEL")
	if ch == "" && !visited["channel"] {
		ch = envVals["TS3_TEST_CHANNEL"]
	}

	return &hwProbeCLIArgs{
		addr:                   resolvedAddr,
		serverPassword:         pick(*password, "password", "TS3_TEST_PASSWORD"),
		channel:                ch,
		channelPassword:        pick(*channelPass, "channel-password", "TS3_TEST_CHANNEL_PASSWORD"),
		nickTX:                 resolvedTX,
		nickRX:                 resolvedRX,
		secLevel:               *secLevel,
		allowCustomLicenseRoot: *allowCustomRoot,
		timeout:                *timeout,
		debug:                  *debug,
		jsonOut:                *jsonOut,
		cfg:                    cfg,
	}, nil
}

type clientHWEndpoint struct {
	*clientEndpoint
}

func (e *clientHWEndpoint) SetAudioHardware(ctx context.Context, inputEnabled, outputEnabled bool) error {
	return e.c.SetAudioHardware(ctx, inputEnabled, outputEnabled)
}

func (e *clientHWEndpoint) SetInputMuted(ctx context.Context, muted bool) error {
	return e.c.SetInputMuted(ctx, muted)
}

func (e *clientHWEndpoint) SetOutputMuted(ctx context.Context, muted bool) error {
	return e.c.SetOutputMuted(ctx, muted)
}

func runHWProbeCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	opts, err := parseHWProbeArgs(args, stderr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()

	logger := log.New(io.Discard, "", 0)
	if opts.debug {
		logger = log.New(stderr, "", log.LstdFlags)
	}

	makeClient := func(nick string) (*client.Client, error) {
		return client.New(client.Config{
			Address:                opts.addr,
			Nickname:               nick,
			ServerPassword:         opts.serverPassword,
			DefaultChannel:         opts.channel,
			ChannelPassword:        opts.channelPassword,
			MinSecurityLevel:       opts.secLevel,
			AllowCustomLicenseRoot: opts.allowCustomLicenseRoot,
			ConnectTimeout:         15 * time.Second,
			Logger:                 logger,
			DebugPackets:           opts.debug,
			AutoSubscribeAll:       client.Bool(true),
			Reconnect:              client.ReconnectConfig{Enabled: client.Bool(false)},
			Voice: client.VoiceConfig{
				Enabled:         true,
				DisableCapture:  true,
				DisablePlayback: true,
			},
		})
	}

	botTX, err := makeClient(opts.nickTX)
	if err != nil {
		return err
	}
	if err := botTX.Connect(ctx); err != nil {
		return fmt.Errorf("TX connect: %w", err)
	}
	defer botTX.Disconnect("ts3vlan hw-probe done")

	botRX, err := makeClient(opts.nickRX)
	if err != nil {
		return err
	}
	if err := botRX.Connect(ctx); err != nil {
		return fmt.Errorf("RX connect: %w", err)
	}
	defer botRX.Disconnect("ts3vlan hw-probe done")

	if opts.channel != "" {
		if _, err := botTX.JoinChannelByName(ctx, opts.channel, opts.channelPassword); err != nil {
			fmt.Fprintf(stderr, "ts3vlan: note: TX JoinChannelByName failed (%v); continuing in current channel\n", err)
		} else if _, err := botRX.JoinChannelByName(ctx, opts.channel, opts.channelPassword); err != nil {
			fmt.Fprintf(stderr, "ts3vlan: note: RX JoinChannelByName failed (%v); continuing in current channel\n", err)
		}
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, okA := botRX.Book().Client(botTX.OwnClientID())
		_, okB := botTX.Book().Client(botRX.OwnClientID())
		if okA && okB {
			break
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	epTX := &clientHWEndpoint{clientEndpoint: newClientEndpoint(botTX)}
	defer epTX.close()
	epRX := &clientHWEndpoint{clientEndpoint: newClientEndpoint(botRX)}
	defer epRX.close()

	report, probeErr := vlan.RunHWProbe(ctx, epTX, epRX, opts.cfg)
	if report != nil {
		summary := vlan.FormatHWProbeReport(report)
		if opts.jsonOut == "-" {
			fmt.Fprintln(stderr, summary)
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(report); err != nil {
				return err
			}
		} else {
			fmt.Fprint(stdout, summary)
			if opts.jsonOut != "" {
				data, err := json.MarshalIndent(report, "", "  ")
				if err != nil {
					return err
				}
				if err := os.WriteFile(opts.jsonOut, data, 0o600); err != nil {
					return err
				}
			}
		}
	}
	return probeErr
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
