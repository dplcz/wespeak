package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"ts3client/book"
	"ts3client/client"
	"ts3client/internal/crypto"
	"ts3client/protocol"
	"ts3client/storage"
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
			return runDevicesCommand(stdout)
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

type connectPlan struct {
	Store            *storage.Store
	Bookmark         *storage.Bookmark
	IdentityProfile  *storage.IdentityProfile
	IdentityCreated  bool
	IdentitySource   string
	Identity         *crypto.Identity
	IdentityUID      string
	IdentityLevel    int
	Address          string
	Nickname         string
	ServerPassword   string
	DefaultChannel   string
	ChannelPassword  string
	DefaultToken     string
	MinSecurityLevel int
	AutoSubscribeAll bool
	AutoReconnect    bool
	Timeout          time.Duration
	Debug            bool
	NoAudio          bool
	AudioSettings    storage.AudioSettings
}

func resolveConnectPlan(ctx context.Context, leadingConfigDir string, args []string, stderr io.Writer) (*connectPlan, error) {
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
	nick := fs.String("nick", "", "Nickname to use on the server (default GoTS3CLI)")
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

	// Reject conflicting explicit identity sources.
	explicitIdSources := 0
	if *ephemeral {
		explicitIdSources++
	}
	if strings.TrimSpace(*ts3Identity) != "" {
		explicitIdSources++
	}
	if strings.TrimSpace(*ts3IdentityFile) != "" {
		explicitIdSources++
	}
	if strings.TrimSpace(*identityIDRef) != "" {
		explicitIdSources++
	}
	if explicitIdSources > 1 {
		return nil, errors.New("flags -ephemeral, -identity-id, -identity, and -identity-file are mutually exclusive")
	}

	st, err := storage.Open(storage.Options{Dir: *configDir})
	if err != nil {
		return nil, err
	}
	cfg, err := st.Settings.Load()
	if err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}

	plan := &connectPlan{
		Store:            st,
		MinSecurityLevel: cfg.DefaultMinSecurityLevel,
		AutoSubscribeAll: true,
		AutoReconnect:    *autoReconnect,
		Timeout:          *timeout,
		Debug:            cfg.Logging.DebugPackets,
		NoAudio:          *noAudio,
		AudioSettings:    cfg.Audio,
	}
	if plan.MinSecurityLevel <= 0 {
		plan.MinSecurityLevel = storage.DefaultMinSecurityLevel
	}

	// 1. Apply bookmark defaults if requested.
	var boundIdentityRef string
	if strings.TrimSpace(*bookmarkRef) != "" {
		bm, err := st.Bookmarks.Find(*bookmarkRef)
		if err != nil {
			return nil, fmt.Errorf("load bookmark %q: %w", *bookmarkRef, err)
		}
		plan.Bookmark = &bm
		plan.Address = bm.Address()
		plan.ServerPassword = bm.ServerPassword
		plan.DefaultChannel = bm.DefaultChannel
		plan.ChannelPassword = bm.ChannelPassword
		plan.DefaultToken = bm.DefaultToken
		plan.Nickname = bm.Nickname
		plan.AutoSubscribeAll = bm.AutoSubscribeAll
		boundIdentityRef = bm.IdentityID
	}

	// 2. Apply optional local env file (fills still-empty fields).
	if *envFile != "" {
		envVals, err := loadEnvFile(*envFile)
		if err != nil {
			return nil, fmt.Errorf("load env file %q: %w", *envFile, err)
		}
		if plan.Address == "" {
			plan.Address = envVals["TS3_TEST_ADDR"]
		}
		if plan.ServerPassword == "" {
			plan.ServerPassword = envVals["TS3_TEST_PASSWORD"]
		}
		if plan.DefaultChannel == "" {
			plan.DefaultChannel = envVals["TS3_TEST_CHANNEL"]
		}
		if plan.ChannelPassword == "" {
			plan.ChannelPassword = envVals["TS3_TEST_CHANNEL_PASSWORD"]
		}
		if plan.Nickname == "" {
			plan.Nickname = envVals["TS3_TEST_NICK"]
		}
	}

	// 3. Explicit CLI flags override bookmark/env/settings defaults.
	if visited["addr"] {
		plan.Address = *addr
	}
	if visited["nick"] {
		plan.Nickname = *nick
	}
	if visited["password"] {
		plan.ServerPassword = *password
	}
	if visited["channel"] {
		plan.DefaultChannel = *channel
	}
	if visited["channel-password"] {
		plan.ChannelPassword = *channelPass
	}
	if visited["token"] {
		plan.DefaultToken = *token
	}
	if visited["auto-subscribe"] {
		plan.AutoSubscribeAll = *autoSub
	}
	if visited["debug"] {
		plan.Debug = *debug
	}
	if visited["security-level"] && *secLevel > 0 {
		plan.MinSecurityLevel = *secLevel
	}
	if visited["identity-id"] {
		boundIdentityRef = strings.TrimSpace(*identityIDRef)
	}
	if visited["input-device"] {
		plan.AudioSettings.InputDevice = *inputDevice
	}
	if visited["output-device"] {
		plan.AudioSettings.OutputDevice = *outputDevice
	}

	if strings.TrimSpace(plan.Address) == "" {
		fs.Usage()
		return nil, errors.New("server address is required (specify -addr, -bookmark, or -env)")
	}

	// 4. Resolve identity according to priority:
	//    -identity > -identity-file > -ephemeral > -identity-id / bookmark identity > default persisted identity.
	switch {
	case strings.TrimSpace(*ts3Identity) != "":
		id, err := crypto.ImportTS3Identity(*ts3Identity)
		if err != nil {
			return nil, fmt.Errorf("import TS3 identity: %w", err)
		}
		plan.Identity = id
		plan.IdentitySource = "flag"

	case strings.TrimSpace(*ts3IdentityFile) != "":
		raw, err := os.ReadFile(*ts3IdentityFile)
		if err != nil {
			return nil, fmt.Errorf("read identity file %q: %w", *ts3IdentityFile, err)
		}
		parsed, err := storage.ParseTS3IdentityINI(raw)
		if err != nil {
			return nil, fmt.Errorf("parse identity file %q: %w", *ts3IdentityFile, err)
		}
		id, err := crypto.ImportTS3Identity(parsed.IdentityString)
		if err != nil {
			return nil, fmt.Errorf("decode identity file %q: %w", *ts3IdentityFile, err)
		}
		plan.Identity = id
		plan.IdentitySource = "ini-file"
		if plan.Nickname == "" && parsed.Nickname != "" {
			plan.Nickname = parsed.Nickname
		}

	case *ephemeral:
		id, err := crypto.GenerateIdentityContext(ctx, plan.MinSecurityLevel)
		if err != nil {
			return nil, fmt.Errorf("generate ephemeral identity: %w", err)
		}
		plan.Identity = id
		plan.IdentitySource = "ephemeral"

	case boundIdentityRef != "":
		prof, err := st.Identities.Find(boundIdentityRef)
		if err != nil {
			return nil, fmt.Errorf("resolve identity %q: %w", boundIdentityRef, err)
		}
		id, err := st.Identities.LoadCryptoIdentity(prof.ID)
		if err != nil {
			return nil, err
		}
		plan.IdentityProfile = &prof
		plan.Identity = id
		plan.IdentitySource = "stored"
		if plan.Nickname == "" && prof.DefaultNickname != "" {
			plan.Nickname = prof.DefaultNickname
		}

	default:
		prof, created, err := st.Identities.EnsureDefault(ctx, plan.MinSecurityLevel)
		if err != nil {
			return nil, fmt.Errorf("ensure default identity: %w", err)
		}
		id, err := st.Identities.LoadCryptoIdentity(prof.ID)
		if err != nil {
			return nil, err
		}
		plan.IdentityProfile = &prof
		plan.IdentityCreated = created
		plan.Identity = id
		plan.IdentitySource = "stored"
		if plan.Nickname == "" && prof.DefaultNickname != "" {
			plan.Nickname = prof.DefaultNickname
		}
	}

	uid, err := plan.Identity.UID()
	if err != nil {
		return nil, fmt.Errorf("compute identity UID: %w", err)
	}
	lvl, err := plan.Identity.SecurityLevel()
	if err != nil {
		return nil, fmt.Errorf("compute identity security level: %w", err)
	}
	plan.IdentityUID = uid
	plan.IdentityLevel = lvl

	if plan.Nickname == "" {
		plan.Nickname = "GoTS3CLI"
	}
	return plan, nil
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
	plan, err := resolveConnectPlan(ctx, leadingConfigDir, args, stderr)
	if err != nil {
		return err
	}

	out := &cliOutput{w: stdout}
	printLine := out.PrintLine

	if plan.IdentityCreated && plan.IdentityProfile != nil {
		printLine("Created default identity %q (UID=%s, level=%d) in %s",
			plan.IdentityProfile.Name, plan.IdentityUID, plan.IdentityLevel, plan.Store.Dir())
	}

	var logger *log.Logger
	if plan.Debug {
		logger = log.New(stderr, "[debug] ", log.LstdFlags|log.Lmicroseconds)
	} else {
		logger = log.New(io.Discard, "", 0)
	}

	audioCfg := plan.AudioSettings
	cli, err := client.New(client.Config{
		Address:          plan.Address,
		Nickname:         plan.Nickname,
		ServerPassword:   plan.ServerPassword,
		DefaultChannel:   plan.DefaultChannel,
		ChannelPassword:  plan.ChannelPassword,
		DefaultToken:     plan.DefaultToken,
		Identity:         plan.Identity,
		MinSecurityLevel: plan.MinSecurityLevel,
		ConnectTimeout:   plan.Timeout,
		Logger:           logger,
		DebugPackets:     plan.Debug,
		AutoSubscribeAll: client.Bool(plan.AutoSubscribeAll),
		Reconnect: client.ReconnectConfig{
			Enabled: client.Bool(plan.AutoReconnect),
		},
		Voice: client.VoiceConfig{
			Enabled:       !plan.NoAudio,
			AudioSettings: &audioCfg,
		},
	})
	if err != nil {
		return fmt.Errorf("init failed: %w", err)
	}

	sess := &sessionContext{
		Store:            plan.Store,
		Address:          plan.Address,
		Nickname:         plan.Nickname,
		ServerPassword:   plan.ServerPassword,
		DefaultChannel:   plan.DefaultChannel,
		ChannelPassword:  plan.ChannelPassword,
		DefaultToken:     plan.DefaultToken,
		AutoSubscribeAll: plan.AutoSubscribeAll,
		IdentityProfile:  plan.IdentityProfile,
		IdentityUID:      plan.IdentityUID,
		IdentityLevel:    plan.IdentityLevel,
		IdentitySource:   plan.IdentitySource,
	}
	if plan.Bookmark != nil {
		sess.BookmarkName = plan.Bookmark.Name
	}
	sess.onMeterStopped = func(reason string) {
		out.FinishMeter(reason)
	}

	evCh, unsub := cli.Subscribe(256)
	defer unsub()

	evDone := make(chan struct{})
	go func() {
		defer close(evDone)
		for ev := range evCh {
			renderEvent(ev, cli, sess, out)
		}
	}()

	idLabel := plan.IdentitySource
	if plan.IdentityProfile != nil {
		idLabel = fmt.Sprintf("stored %q", plan.IdentityProfile.Name)
	}
	if plan.Bookmark != nil {
		printLine("Connecting to bookmark %q as %q (%s, UID=%s, level=%d)...",
			plan.Bookmark.Name, plan.Nickname, idLabel, plan.IdentityUID, plan.IdentityLevel)
	} else {
		printLine("Connecting as %q (%s, UID=%s, level=%d)...",
			plan.Nickname, idLabel, plan.IdentityUID, plan.IdentityLevel)
	}

	connCtx, connCancel := context.WithTimeout(ctx, plan.Timeout+10*time.Second)
	err = cli.Connect(connCtx)
	connCancel()
	if err != nil {
		_ = cli.Close()
		<-evDone
		return fmt.Errorf("connect failed: %w", err)
	}

	if plan.Bookmark != nil {
		_ = plan.Store.Bookmarks.MarkConnected(plan.Bookmark.ID, time.Now())
	}

	printLine("Type /help for commands, plain text to chat in current channel, or /quit to exit.")

	quitCh := make(chan struct{})
	go func() {
		defer close(quitCh)
		scanner := bufio.NewScanner(stdin)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				if sess.isMeterActive() {
					sess.setMeterActive(false)
					printLine("Voice meter=off")
				}
				continue
			}
			cmdCtx, cmdCancel := context.WithTimeout(ctx, 10*time.Second)
			shouldQuit, resp, err := executeLineWithSession(cmdCtx, cli, sess, line)
			cmdCancel()
			if resp != "" {
				printLine("%s", resp)
			}
			if err != nil {
				printLine("[error] %v", err)
			}
			if shouldQuit {
				return
			}
		}
	}()

	select {
	case <-ctx.Done():
		sess.setMeterActive(false)
		out.FinishMeter("Signal received, disconnecting gracefully...")
	case <-quitCh:
		sess.setMeterActive(false)
		out.FinishMeter("Disconnecting gracefully...")
	}

	_ = cli.Disconnect("ts3cli exit")
	sess.cancelTimers()
	<-evDone
	return nil
}

func renderEvent(ev client.Event, cli *client.Client, sess *sessionContext, out *cliOutput) {
	printf := out.PrintLine
	switch e := ev.(type) {
	case client.ReadyEvent:
		tag := "Connected"
		if e.Reconnected {
			tag = "Reconnected"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "========================================\n")
		fmt.Fprintf(&b, "%s! Server: %s (%s %s)\n", tag, e.Server.Name, e.Server.Platform, e.Server.Version)
		fmt.Fprintf(&b, "  Server UID : %s | VoiceEncMode: %s\n", e.Server.Uid(), e.Server.CodecEncryptionMode)
		if me, ok := cli.Book().OwnClient(); ok {
			uid := sess.IdentityUID
			if me.Uid != nil && string(*me.Uid) != "" {
				uid = string(*me.Uid)
			}
			fmt.Fprintf(&b, "  You        : %s (clid=%d, uid=%s, channel=#%d, voiceEncrypted=%v)\n",
				me.Name, me.Id, uid, me.Channel, cli.IsCurrentChannelVoiceEncrypted())
		}
		if e.Server.WelcomeMessage != "" {
			fmt.Fprintf(&b, "  Welcome    : %s\n", e.Server.WelcomeMessage)
		}
		vs := cli.VoiceStatus()
		inName := "off"
		if vs.InputHardware {
			inName = emptyOr(vs.InputDevice.Name, "active")
		}
		outName := "off"
		if vs.OutputHardware {
			outName = emptyOr(vs.OutputDevice.Name, "active")
		}
		vadDesc := fmt.Sprintf("auto/%.2f", vs.VADSensitivity)
		if vs.VADMode != storage.VADModeAuto {
			vadDesc = fmt.Sprintf("%.0fdB", vs.VADThresholdDB)
		}
		fmt.Fprintf(&b, "  Audio      : in=%q out=%q | mode=%s(%s/%dms dsp=%v) | vol=%.2f | codec=%s(q=%d enc=%v)\n",
			inName, outName, vs.CaptureMode, vadDesc, vs.VADHangoverMs, vs.SpeechDSPEnabled,
			vs.MasterVolume, vs.ChannelCodec, vs.ChannelQuality, vs.ChannelEncrypted)
		fmt.Fprintf(&b, "----------------------------------------\n")
		fmt.Fprintf(&b, "%s========================================", book.FormatChannelTree(cli.ChannelTree(), cli.OwnClientID()))
		printf("%s", b.String())

	case client.ChannelAddedEvent:
		if !e.FromInitialList && e.Channel != nil {
			printf("[channel+] #%d %s (parent=#%d)", e.Channel.Id, e.Channel.Name, e.Channel.Parent)
		}

	case client.ChannelUpdatedEvent:
		if e.Channel != nil {
			enc, _ := cli.Book().IsChannelVoiceEncrypted(e.Channel.Id)
			if e.DescriptionChanged && e.Channel.OptionalData != nil {
				printf("[channel~] #%d %s description updated", e.Channel.Id, e.Channel.Name)
			} else {
				printf("[channel~] #%d %s (enc=%v)", e.Channel.Id, e.Channel.Name, enc)
			}
		}

	case client.ChannelMovedEvent:
		if e.Channel != nil {
			printf("[channel>] #%d %s moved parent #%d -> #%d", e.Channel.Id, e.Channel.Name, e.OldParent, e.NewParent)
		}

	case client.ChannelRemovedEvent:
		name := ""
		if e.Channel != nil {
			name = " " + e.Channel.Name
		}
		printf("[channel-] #%d%s deleted by %s", e.ChannelID, name, e.InvokerName)

	case client.ClientEnteredEvent:
		if e.Client != nil && cli.State() == client.StateConnected {
			printf("[+] [%d] %s entered %s", e.Client.Id, e.Client.Name, channelLabel(cli.Book(), e.Client.Channel))
		}

	case client.ClientLeftEvent:
		name := fmt.Sprintf("client#%d", e.ClientID)
		if e.Client != nil {
			name = e.Client.Name
		}
		if e.ReasonMessage != "" {
			printf("[-] [%d] %s left (%s: %s)", e.ClientID, name, e.Reason, e.ReasonMessage)
		} else {
			printf("[-] [%d] %s left (%s)", e.ClientID, name, e.Reason)
		}

	case client.ClientMovedEvent:
		if e.Client != nil {
			printf("[>] [%d] %s moved %s -> %s",
				e.Client.Id, e.Client.Name,
				channelLabel(cli.Book(), e.FromChannel),
				channelLabel(cli.Book(), e.ToChannel))
		}

	case client.TextMessageEvent:
		scope := strings.ToUpper(e.TargetMode.String())
		printf("[%s] %s(%d): %s", scope, e.InvokerName, e.InvokerID, e.Message)

	case client.PokeEvent:
		printf("[POKE] %s(%d): %s", e.InvokerName, e.InvokerID, e.Message)

	case client.DisconnectedEvent:
		if !e.Voluntary {
			printf("[disconnected] reason=%s msg=%q willReconnect=%v err=%v",
				e.Reason, e.ReasonMessage, e.WillReconnect, e.Err)
		}

	case client.ReconnectingEvent:
		printf("[reconnecting] attempt=%d in %s (last err: %v)", e.Attempt, e.Delay, e.Err)

	case client.ClientTalkingChangedEvent:
		if sess != nil && sess.isVoiceLogEnabled() {
			name := fmt.Sprintf("client#%d", e.ClientID)
			if cl, ok := cli.Book().Client(e.ClientID); ok {
				name = cl.Name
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

	case client.AudioLevelEvent:
		if sess != nil {
			ts := e.Timestamp()
			if ts.IsZero() {
				ts = time.Now()
			}
			if sess.shouldDrawMeter(ts, liveMeterRefreshInterval) {
				vs := cli.VoiceStatus()
				out.PrintMeter(formatLevelMeterForStatus(vs, e.Level))
			}
		}

	case client.VoiceDeviceEvent:
		if e.Err != nil {
			printf("[voice] %s device error (%s): %v", e.Kind, emptyOr(e.Device.Name, "default"), e.Err)
		}
	}
}

func channelLabel(b *book.Book, cid protocol.ChannelId) string {
	if ch, ok := b.Channel(cid); ok {
		return fmt.Sprintf("#%d(%s)", cid, ch.Name)
	}
	return fmt.Sprintf("#%d", cid)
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
