package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"ts3client/service"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := runCLI(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "ts3cli: %v\n", err)
		}
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(1)
	}
}

func runCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cfgDir, rest, err := extractLeadingConfigDir(args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		switch strings.ToLower(rest[0]) {
		case "help":
			fmt.Fprintln(stdout, rootUsage)
			return nil
		case "devices", "audio-devices":
			return runDevicesCommand(ctx, cfgDir, rest[1:], stdout, stderr)
		case "identity", "id":
			return runIdentityCommand(ctx, cfgDir, rest[1:], stdout, stderr)
		case "bookmark", "bm":
			return runBookmarkCommand(ctx, cfgDir, rest[1:], stdout, stderr)
		case "settings", "config":
			return runSettingsCommand(ctx, cfgDir, rest[1:], stdout, stderr)
		case "connect":
			return runConnect(ctx, cfgDir, rest[1:], stdin, stdout, stderr)
		}
	}
	return runConnect(ctx, cfgDir, rest, stdin, stdout, stderr)
}

type parsedConnectArgs struct {
	ConfigDir string
	Req       service.ConnectReq
	Timeout   time.Duration
}

func parseConnectArgs(leadingConfigDir string, args []string, stderr io.Writer) (*parsedConnectArgs, error) {
	fs := flag.NewFlagSet("ts3cli", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, rootUsage)
		fmt.Fprintln(stderr, "\nConnect flags:")
		fs.PrintDefaults()
	}

	configDir := fs.String("config-dir", leadingConfigDir, "Local configuration directory override")
	bookmarkRef := fs.String("bookmark", "", "Connect using a saved bookmark ID or name")
	identityIDRef := fs.String("identity-id", "", "Connect using a stored local identity ID or name")
	ts3Identity := fs.String("identity", "", "One-off exported TS3 identity string (<offset>V<base64>)")
	ts3IdentityFile := fs.String("identity-file", "", "One-off TS3 exported identity .ini file path")
	ephemeral := fs.Bool("ephemeral", false, "Use a temporary in-memory identity without touching local storage")
	addr := fs.String("addr", "", "TS3 server address (host:port, default port 9987)")
	nick := fs.String("nick", "", "Nickname to use on the server (default GoTS3Client)")
	password := fs.String("password", "", "Server password (optional)")
	channel := fs.String("channel", "", "Default channel path or /<id> (optional)")
	channelPass := fs.String("channel-password", "", "Default channel password (optional)")
	token := fs.String("token", "", "Privilege key / token (optional)")
	secLevel := fs.Int("security-level", 0, "Minimum Hashcash security level when generating a new identity (0 uses settings default)")
	envFile := fs.String("env", "", "Optional local env file (e.g. .env.local) supplying TS3_TEST_* defaults")
	autoSub := fs.Bool("auto-subscribe", true, "Automatically subscribe to all channels after login")
	autoReconnect := fs.Bool("auto-reconnect", true, "Automatically reconnect on network timeout or server stop")
	timeout := fs.Duration("timeout", 20*time.Second, "Handshake and login timeout")
	debug := fs.Bool("debug", false, "Enable verbose transport/protocol debug logs")
	noAudio := fs.Bool("no-audio", false, "Disable local audio capture and playback hardware")
	inputDevice := fs.String("input-device", "", "Override audio capture device ID or name for this session")
	outputDevice := fs.String("output-device", "", "Override audio playback device ID or name for this session")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	explicitSources := 0
	if *ephemeral {
		explicitSources++
	}
	if strings.TrimSpace(*ts3Identity) != "" {
		explicitSources++
	}
	if strings.TrimSpace(*ts3IdentityFile) != "" {
		explicitSources++
	}
	if strings.TrimSpace(*identityIDRef) != "" {
		explicitSources++
	}
	if explicitSources > 1 {
		return nil, errors.New("flags -ephemeral, -identity-id, -identity, and -identity-file are mutually exclusive")
	}

	req := service.ConnectReq{
		BookmarkIDOrName: strings.TrimSpace(*bookmarkRef),
		IdentityIDOrName: strings.TrimSpace(*identityIDRef),
		IdentityString:   strings.TrimSpace(*ts3Identity),
		IdentityFilePath: strings.TrimSpace(*ts3IdentityFile),
		Ephemeral:        *ephemeral,
		MinSecurityLevel: *secLevel,
		TimeoutMs:        timeout.Milliseconds(),
		NoAudio:          *noAudio,
	}

	autoRec := *autoReconnect
	req.AutoReconnect = &autoRec

	// Load optional local env file (only fills fields not explicitly overridden by flags).
	if *envFile != "" {
		envVals, err := loadEnvFile(*envFile)
		if err != nil {
			return nil, fmt.Errorf("load env file %q: %w", *envFile, err)
		}
		if req.BookmarkIDOrName == "" {
			if v := envVals["TS3_TEST_ADDR"]; v != "" {
				req.Address = v
			}
			if v := envVals["TS3_TEST_PASSWORD"]; v != "" {
				pw := v
				req.ServerPassword = &pw
			}
			if v := envVals["TS3_TEST_CHANNEL"]; v != "" {
				ch := v
				req.DefaultChannel = &ch
			}
			if v := envVals["TS3_TEST_CHANNEL_PASSWORD"]; v != "" {
				cpw := v
				req.ChannelPassword = &cpw
			}
			if v := envVals["TS3_TEST_NICK"]; v != "" {
				req.Nickname = v
			}
		} else {
			// When combined with a bookmark, only supply empty address fallback if needed.
			if v := envVals["TS3_TEST_NICK"]; v != "" && !visited["nick"] {
				req.Nickname = v
			}
		}
	}

	// Explicit CLI flags override bookmark/env/settings defaults.
	if visited["addr"] {
		req.Address = *addr
	}
	if visited["nick"] {
		req.Nickname = *nick
	}
	if visited["password"] {
		v := *password
		req.ServerPassword = &v
	}
	if visited["channel"] {
		v := *channel
		req.DefaultChannel = &v
	}
	if visited["channel-password"] {
		v := *channelPass
		req.ChannelPassword = &v
	}
	if visited["token"] {
		v := *token
		req.DefaultToken = &v
	}
	if visited["auto-subscribe"] {
		v := *autoSub
		req.AutoSubscribeAll = &v
	}
	if visited["debug"] {
		v := *debug
		req.DebugPackets = &v
	}
	if visited["input-device"] {
		v := *inputDevice
		req.InputDevice = &v
	}
	if visited["output-device"] {
		v := *outputDevice
		req.OutputDevice = &v
	}

	if strings.TrimSpace(req.Address) == "" && strings.TrimSpace(req.BookmarkIDOrName) == "" {
		fs.Usage()
		return nil, errors.New("server address is required (specify -addr, -bookmark, or -env)")
	}

	return &parsedConnectArgs{
		ConfigDir: *configDir,
		Req:       req,
		Timeout:   *timeout,
	}, nil
}

const liveMeterRefreshInterval = 100 * time.Millisecond

type cliOutput struct {
	mu           sync.Mutex
	w            io.Writer
	meterDirty   bool
	lastMeterLen int
}

func (o *cliOutput) PrintLine(format string, args ...any) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.meterDirty {
		if o.lastMeterLen > 0 {
			fmt.Fprintf(o.w, "\r%s\r", strings.Repeat(" ", o.lastMeterLen))
		} else {
			fmt.Fprint(o.w, "\r")
		}
		o.meterDirty = false
		o.lastMeterLen = 0
	}
	fmt.Fprintf(o.w, format+"\n", args...)
}

func (o *cliOutput) PrintMeter(line string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	pad := ""
	if o.lastMeterLen > len(line) {
		pad = strings.Repeat(" ", o.lastMeterLen-len(line))
	}
	fmt.Fprintf(o.w, "\r%s%s", line, pad)
	o.meterDirty = true
	o.lastMeterLen = len(line)
}

func (o *cliOutput) FinishMeter(note string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.meterDirty {
		fmt.Fprint(o.w, "\n")
		o.meterDirty = false
		o.lastMeterLen = 0
	}
	if note != "" {
		fmt.Fprintf(o.w, "%s\n", note)
	}
}

func runConnect(ctx context.Context, leadingConfigDir string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	parsed, err := parseConnectArgs(leadingConfigDir, args, stderr)
	if err != nil {
		return err
	}

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:   parsed.ConfigDir,
		DebugWriter: stderr,
	})
	if err != nil {
		return err
	}
	defer func() { _ = app.Close() }()

	out := &cliOutput{w: stdout}
	printLine := out.PrintLine

	state := &replState{
		onMeterStopped: func(reason string) {
			out.FinishMeter(reason)
		},
	}

	evCh, unsub := app.Subscribe(256)
	defer unsub()

	evDone := make(chan struct{})
	go func() {
		defer close(evDone)
		for ev := range evCh {
			renderEvent(ev, app, state, out)
		}
	}()

	if parsed.Req.BookmarkIDOrName != "" {
		printLine("Connecting via bookmark %q...", parsed.Req.BookmarkIDOrName)
	} else {
		printLine("Connecting to server...")
	}

	connCtx, connCancel := context.WithTimeout(ctx, parsed.Timeout+10*time.Second)
	resp, err := app.Connection.Connect(connCtx, parsed.Req)
	connCancel()
	if err != nil {
		_ = app.Close()
		<-evDone
		var se *service.Error
		if errors.As(err, &se) && se.Code == service.ErrCodeHostMessageQuit {
			label := se.ServerName
			if label == "" {
				label = "server"
			}
			msg := strings.TrimSpace(se.HostMessage)
			if msg == "" {
				msg = "Server requested disconnect (modalquit)."
			}
			printLine("========================================\nDisconnected by %s (modalquit):\n%s\n========================================", label, msg)
		}
		return fmt.Errorf("connect failed: %w", err)
	}

	if resp.Identity.CreatedDefault && resp.Identity.Profile != nil {
		printLine("Created default identity %q (UID=%s, level=%d) in %s",
			resp.Identity.Profile.Name, resp.Identity.UID, resp.Identity.SecurityLevel, resp.Identity.ConfigDir)
	}

	printLine("Type /help for commands, plain text to chat in current channel, or /quit to exit.")

	quitCh := make(chan struct{})
	go func() {
		defer close(quitCh)
		scanner := bufio.NewScanner(stdin)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				if state.isMeterActive() {
					state.setMeterActive(false)
					printLine("Voice meter=off")
				}
				continue
			}
			cmdCtx, cmdCancel := context.WithTimeout(ctx, 10*time.Second)
			shouldQuit, respText, cmdErr := executeLineWithState(cmdCtx, app, state, line)
			cmdCancel()
			if respText != "" {
				printLine("%s", respText)
			}
			if cmdErr != nil {
				printLine("[error] %v", cmdErr)
			}
			if shouldQuit {
				return
			}
		}
	}()

	select {
	case <-ctx.Done():
		state.setMeterActive(false)
		out.FinishMeter("Signal received, disconnecting gracefully...")
	case <-quitCh:
		state.setMeterActive(false)
		out.FinishMeter("Disconnecting gracefully...")
	}

	state.cancelTimers()
	_, _ = app.Connection.Disconnect(context.Background(), service.DisconnectReq{Reason: "ts3cli exit"})
	_ = app.Close()
	<-evDone
	return nil
}

func renderEvent(ev service.Event, app *service.App, state *replState, out *cliOutput) {
	printf := out.PrintLine
	switch e := ev.Payload.(type) {
	case service.ReadyEvent:
		tag := "Connected"
		if e.Reconnected {
			tag = "Reconnected"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "========================================\n")
		fmt.Fprintf(&b, "%s! Server: %s (%s %s)\n", tag, e.Server.Name, e.Server.Platform, e.Server.Version)
		fmt.Fprintf(&b, "  Server UID : %s | VoiceEncMode: %s\n", e.Server.UID, e.Server.VoiceEncryptionMode)
		if st, err := app.Connection.GetState(context.Background(), service.GetStateReq{}); err == nil && st.OwnClientID != 0 {
			uid := ""
			if st.Identity != nil {
				uid = st.Identity.UID
			}
			fmt.Fprintf(&b, "  You        : %s (clid=%d, uid=%s, channel=#%d, voiceEncrypted=%v)\n",
				st.OwnNickname, st.OwnClientID, uid, st.OwnChannelID, st.ChannelEncrypted)
		}
		if e.Server.WelcomeMessage != "" {
			fmt.Fprintf(&b, "  Welcome    : %s\n", e.Server.WelcomeMessage)
		}
		if e.Server.HostMessage != "" && (e.Server.HostMessageMode == "log" || e.Server.HostMessageMode == "modal") {
			fmt.Fprintf(&b, "  HostMsg    : [%s] %s\n", e.Server.HostMessageMode, e.Server.HostMessage)
		}
		if e.Server.AskForPrivilegekey {
			fmt.Fprintf(&b, "  Note       : Server is asking for a privilege key; run /token <key> to redeem one.\n")
		}
		if vs, err := app.Voice.GetStatus(context.Background(), service.GetVoiceStatusReq{}); err == nil {
			inName := "off"
			if vs.InputHardware {
				inName = emptyOr(vs.InputDevice.Name, "active")
			}
			outName := "off"
			if vs.OutputHardware {
				outName = emptyOr(vs.OutputDevice.Name, "active")
			}
			vadDesc := fmt.Sprintf("auto/%.2f", vs.VADSensitivity)
			if vs.VADMode != service.VADModeAuto {
				vadDesc = fmt.Sprintf("%.0fdB", vs.VADThresholdDB)
			}
			fmt.Fprintf(&b, "  Audio      : in=%q out=%q | mode=%s(%s/%dms ns=%s dsp=%v) | vol=%.2f | codec=%s(q=%d enc=%v)\n",
				inName, outName, vs.CaptureMode, vadDesc, vs.VADHangoverMs, vs.NoiseSuppression, vs.SpeechDSPEnabled,
				vs.MasterVolume, vs.ChannelCodec, vs.ChannelQuality, vs.ChannelEncrypted)
		}
		fmt.Fprintf(&b, "----------------------------------------\n")
		if snap, err := app.Channel.GetTree(context.Background(), service.GetChannelTreeReq{}); err == nil {
			fmt.Fprintf(&b, "%s", formatChannelTree(snap.Tree, snap.OwnClientID))
		}
		fmt.Fprintf(&b, "========================================")
		printf("%s", b.String())

	case service.ChannelAddedEvent:
		if !e.FromInitialList {
			printf("[channel+] #%d %s (parent=#%d)", e.Channel.ID, e.Channel.Name, e.Channel.ParentID)
		}

	case service.ChannelUpdatedEvent:
		if e.DescriptionChanged && e.Channel.Description != "" {
			printf("[channel~] #%d %s description updated", e.Channel.ID, e.Channel.Name)
		} else {
			printf("[channel~] #%d %s (enc=%v)", e.Channel.ID, e.Channel.Name, e.Channel.VoiceEncrypted)
		}

	case service.ChannelMovedEvent:
		printf("[channel>] #%d %s moved parent #%d -> #%d", e.Channel.ID, e.Channel.Name, e.OldParentID, e.NewParentID)

	case service.ChannelRemovedEvent:
		name := ""
		if e.Channel != nil {
			name = " " + e.Channel.Name
		}
		printf("[channel-] #%d%s deleted by %s", e.ChannelID, name, e.InvokerName)

	case service.ClientEnteredEvent:
		if st, err := app.Connection.GetState(context.Background(), service.GetStateReq{}); err == nil && st.Connected {
			printf("[+] [%d] %s entered #%d(%s)", e.Client.ID, e.Client.Name, e.Client.ChannelID, e.ChannelName)
		}

	case service.ClientLeftEvent:
		name := fmt.Sprintf("client#%d", e.ClientID)
		if e.Client != nil && e.Client.Name != "" {
			name = e.Client.Name
		}
		if e.ReasonMessage != "" {
			printf("[-] [%d] %s left (%s: %s)", e.ClientID, name, e.Reason, e.ReasonMessage)
		} else {
			printf("[-] [%d] %s left (%s)", e.ClientID, name, e.Reason)
		}

	case service.ClientMovedEvent:
		printf("[>] [%d] %s moved #%d(%s) -> #%d(%s)",
			e.Client.ID, e.Client.Name,
			e.FromChannelID, e.FromChannelName,
			e.ToChannelID, e.ToChannelName)

	case service.TextMessageEvent:
		scope := strings.ToUpper(e.TargetMode)
		printf("[%s] %s(%d): %s", scope, e.InvokerName, e.InvokerID, e.Message)

	case service.PokeEvent:
		printf("[POKE] %s(%d): %s", e.InvokerName, e.InvokerID, e.Message)

	case service.DisconnectedEvent:
		if !e.Voluntary {
			printf("[disconnected] reason=%s msg=%q willReconnect=%v err=%s",
				e.Reason, e.ReasonMessage, e.WillReconnect, e.Error)
		}

	case service.ReconnectingEvent:
		printf("[reconnecting] attempt=%d in %dms (last err: %s)", e.Attempt, e.DelayMs, e.Error)

	case service.ClientTalkingChangedEvent:
		if state != nil && state.isVoiceLogEnabled() {
			name := e.ClientName
			if name == "" {
				name = fmt.Sprintf("client#%d", e.ClientID)
			}
			switch {
			case e.Whispering:
				printf("[voice] [%d] %s started whispering", e.ClientID, name)
			case e.Talking:
				printf("[voice] [%d] %s started talking", e.ClientID, name)
			default:
				printf("[voice] [%d] %s stopped talking", e.ClientID, name)
			}
		}

	case service.AudioLevelEvent:
		if state != nil {
			ts := ev.At
			if ts.IsZero() {
				ts = time.Now()
			}
			if state.shouldDrawMeter(ts, liveMeterRefreshInterval) {
				vs, _ := app.Voice.GetStatus(context.Background(), service.GetVoiceStatusReq{})
				out.PrintMeter(formatLevelMeterForStatus(vs, e.Level))
			}
		}

	case service.VoiceDeviceEvent:
		if e.Error != "" {
			printf("[voice] %s device error (%s): %s", e.Kind, emptyOr(e.Device.Name, "default"), e.Error)
		}
	}
}

func loadEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	vals := make(map[string]string)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		vals[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return vals, sc.Err()
}
