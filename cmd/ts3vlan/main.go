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
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ts3client/client"
	"ts3client/internal/vlan"
)

const usageText = `ts3vlan — experimental FEAT-029 channel VLAN runner (Phase 0–3)

Usage:
  ts3vlan probe     [flags]   Run Phase 0 black-box probe (plugincmd + VoiceWhisper NP=0)
  ts3vlan nat-probe [flags]   Run FEAT-031 Phase 0 standalone NAT / UPnP / NAT-PMP / IPv6 probe
  ts3vlan hw-probe  [flags]   Run FEAT-031/030 Phase 0 client_*_hardware=0 VoiceWhisper matrix probe
  ts3vlan on        [flags]   Start persistent VLAN node (REPL + optional -voice / -expose / -fwd / -tun / -ctl)
  ts3vlan off    [flags]   Disable VLAN (and tear down TUN) on a running node (-ctl)
  ts3vlan status [flags]   Query status, peers, voice, relay, and TUN stats (-ctl)
  ts3vlan retry  [flags]   Reset P2P backoff and retry direct connection (-ctl)
  ts3vlan ping   [flags]   Run WVL1 DataPing RTT check (via -ctl or standalone -addr/-env)
  ts3vlan bench  [flags]   Run DataPing 440B vs 1280B benchmark (via -ctl, standalone, or -pair)
  ts3vlan fwd    [flags]   Manage local TCP/UDP port forward (via -ctl or standalone -addr/-env)
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "ts3vlan: %v\n", err)
		os.Exit(1)
	}
}

type probeCLIArgs struct {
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
	cfg                    vlan.ProbeConfig
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 {
		switch strings.ToLower(args[0]) {
		case "help", "-h", "--help":
			fmt.Fprint(stdout, usageText)
			return nil
		case "probe":
			args = args[1:]
		case "nat-probe":
			return runNATProbeCmd(ctx, args[1:], stdout, stderr)
		case "hw-probe":
			return runHWProbeCmd(ctx, args[1:], stdout, stderr)
		case "on":
			return runNodeCmd(ctx, args[1:], stdout, stderr)
		case "off":
			return runOffCmd(ctx, args[1:], stdout, stderr)
		case "status":
			return runStatusCmd(ctx, args[1:], stdout, stderr)
		case "retry":
			return runRetryCmd(ctx, args[1:], stdout, stderr)
		case "ping":
			return runPingCmd(ctx, args[1:], stdout, stderr)
		case "bench":
			return runBenchCmd(ctx, args[1:], stdout, stderr)
		case "fwd":
			return runFwdCmd(ctx, args[1:], stdout, stderr)
		default:
			if !strings.HasPrefix(args[0], "-") {
				return fmt.Errorf("unknown subcommand %q\n\n%s", args[0], usageText)
			}
		}
	}

	opts, err := parseProbeArgs(args, stderr)
	if err != nil {
		return err
	}
	return runProbe(ctx, opts, stdout, stderr)
}

func parseProbeArgs(args []string, stderr io.Writer) (*probeCLIArgs, error) {
	def := vlan.DefaultProbeConfig()
	fs := flag.NewFlagSet("ts3vlan probe", flag.ContinueOnError)
	fs.SetOutput(stderr)

	envFile := fs.String("env", "", "Optional local env file (e.g. .env.local) supplying TS3_TEST_* defaults")
	addr := fs.String("addr", "", "Self-hosted TS3 test server address (host:port)")
	password := fs.String("password", "", "Server password (optional)")
	channel := fs.String("channel", "", "Target channel name or path to join before probing (optional)")
	channelPass := fs.String("channel-password", "", "Target channel password (optional)")
	nickTX := fs.String("nick-tx", "", "TX probe bot nickname (default WeSpeakProbeTX)")
	nickRX := fs.String("nick-rx", "", "RX probe bot nickname (default WeSpeakProbeRX)")
	secLevel := fs.Int("security-level", 8, "Minimum Hashcash security level for ephemeral identities")
	allowCustomRoot := fs.Bool("allow-custom-license-root", false, "Allow custom/test license root key (never use on public servers)")
	timeout := fs.Duration("timeout", 90*time.Second, "Overall probe timeout")
	debug := fs.Bool("debug", false, "Enable verbose protocol logs")
	jsonOut := fs.String("json", "", "Write JSON report to path, or '-' for stdout")

	pluginSizes := fs.String("plugin-sizes", "256,512,1024,1200", "Comma-separated plugincmd JSON sizes in bytes")
	pluginBurst := fs.Int("plugin-burst", def.PluginBurst, "Number of rapid-fire 1024B plugincmd messages to probe antiflood")
	pluginSpacing := fs.Duration("plugin-spacing", def.PluginSpacing, "Delay between sequential plugincmd size probes")
	ptCount := fs.Int("passthrough-count", def.PassthroughCount, "Number of 480B binary passthrough frames")
	ptSize := fs.Int("passthrough-size", def.PassthroughSize, "Passthrough frame size in bytes (<=480)")
	minCount := fs.Int("min-frame-count", def.MinFrameCount, "Number of 26B minimum-size frames")
	codecs := fs.String("codecs", "4,5,6,254,255", "Comma-separated Codec byte values to test")
	codecPkts := fs.Int("codec-packets", def.CodecPackets, "Frames sent per codec value")
	codecSize := fs.Int("codec-size", def.CodecFrameSize, "Frame size in bytes for codec matrix")
	rates := fs.String("rates", "50,100,250,500", "Comma-separated PPS ladder tiers")
	rateDur := fs.Duration("rate-duration", def.RateDuration, "Duration per PPS ladder tier")
	rateSize := fs.Int("rate-size", def.RateFrameSize, "Frame size in bytes for rate ladder")
	rateCodec := fs.Int("rate-codec", 0, "Codec byte for rate ladder (0 uses channel codec)")
	rateCooldown := fs.Duration("rate-cooldown", def.RateCooldown, "Cooldown gap between rate tiers")
	settle := fs.Duration("settle", def.SettleWait, "Wait time after each TX burst for trailing UDP packets")

	skipPlugin := fs.Bool("skip-plugincmd", false, "Skip plugincmd control-plane probe")
	skipPT := fs.Bool("skip-passthrough", false, "Skip VoiceWhisper binary passthrough probe")
	skipCodecs := fs.Bool("skip-codecs", false, "Skip Codec field matrix probe")
	skipRates := fs.Bool("skip-rates", false, "Skip PPS rate ladder probe")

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
		resolvedTX = "WeSpeakProbeTX"
	} else if !visited["nick-tx"] {
		resolvedTX += "_vtx"
	}
	resolvedRX := pick(*nickRX, "nick-rx", "TS3_TEST_NICK_RX")
	if resolvedRX == "" {
		resolvedRX = "WeSpeakProbeRX"
	}

	pSizes, err := parseIntList(*pluginSizes)
	if err != nil {
		return nil, fmt.Errorf("-plugin-sizes: %w", err)
	}
	codecVals, err := parseUint8List(*codecs)
	if err != nil {
		return nil, fmt.Errorf("-codecs: %w", err)
	}
	rateVals, err := parseIntList(*rates)
	if err != nil {
		return nil, fmt.Errorf("-rates: %w", err)
	}
	if *rateCodec < 0 || *rateCodec > 255 {
		return nil, fmt.Errorf("-rate-codec %d out of [0, 255]", *rateCodec)
	}

	cfg := vlan.ProbeConfig{
		SkipPluginCmd:    *skipPlugin,
		SkipPassthrough:  *skipPT,
		SkipCodecs:       *skipCodecs,
		SkipRates:        *skipRates,
		PluginSizes:      pSizes,
		PluginSpacing:    *pluginSpacing,
		PluginBurst:      *pluginBurst,
		PluginWait:       def.PluginWait,
		PassthroughCount: *ptCount,
		PassthroughSize:  *ptSize,
		MinFrameCount:    *minCount,
		Codecs:           codecVals,
		CodecPackets:     *codecPkts,
		CodecFrameSize:   *codecSize,
		Rates:            rateVals,
		RateDuration:     *rateDur,
		RateFrameSize:    *rateSize,
		RateCodec:        uint8(*rateCodec),
		RateCooldown:     *rateCooldown,
		SettleWait:       *settle,
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	ch := pick(*channel, "channel", "TS3_TEST_ENCRYPTED_CHANNEL")
	if ch == "" && !visited["channel"] {
		ch = envVals["TS3_TEST_CHANNEL"]
	}

	return &probeCLIArgs{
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

func runProbe(ctx context.Context, opts *probeCLIArgs, stdout, stderr io.Writer) error {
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
	defer botTX.Disconnect("ts3vlan phase0 probe done")

	botRX, err := makeClient(opts.nickRX)
	if err != nil {
		return err
	}
	if err := botRX.Connect(ctx); err != nil {
		return fmt.Errorf("RX connect: %w", err)
	}
	defer botRX.Disconnect("ts3vlan phase0 probe done")

	if opts.channel != "" {
		if _, err := botTX.JoinChannelByName(ctx, opts.channel, opts.channelPassword); err != nil {
			fmt.Fprintf(stderr, "ts3vlan: note: TX JoinChannelByName failed (%v); continuing in current channel\n", err)
		} else if _, err := botRX.JoinChannelByName(ctx, opts.channel, opts.channelPassword); err != nil {
			fmt.Fprintf(stderr, "ts3vlan: note: RX JoinChannelByName failed (%v); continuing in current channel\n", err)
		}
	}

	// Mark audio hardware active so ts3server relays VoiceWhisper packets cleanly.
	_ = botTX.SetAudioHardware(ctx, true, true)
	_ = botRX.SetAudioHardware(ctx, true, true)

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

	epTX := newClientEndpoint(botTX)
	defer epTX.close()
	epRX := newClientEndpoint(botRX)
	defer epRX.close()

	report, probeErr := vlan.RunPhase0Probe(ctx, epTX, epRX, opts.cfg)
	if report != nil {
		summary := vlan.FormatProbeReport(report)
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

func parseIntList(s string) ([]int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		v, err := strconv.Atoi(p)
		if err != nil {
			return nil, fmt.Errorf("invalid integer %q", p)
		}
		out = append(out, v)
	}
	return out, nil
}

func parseUint8List(s string) ([]uint8, error) {
	ints, err := parseIntList(s)
	if err != nil {
		return nil, err
	}
	out := make([]uint8, len(ints))
	for i, v := range ints {
		if v < 0 || v > 255 {
			return nil, fmt.Errorf("value %d out of [0, 255]", v)
		}
		out[i] = uint8(v)
	}
	return out, nil
}
