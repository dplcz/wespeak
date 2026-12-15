package main

import (
	"bufio"
	"context"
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
)

func main() {
	addr := flag.String("addr", "", "TS3 server address (host:port, default port 9987)")
	nick := flag.String("nick", "", "Nickname to use on the server (default GoTS3CLI)")
	password := flag.String("password", "", "Server password (optional)")
	channel := flag.String("channel", "", "Default channel path or /<id> (optional)")
	channelPass := flag.String("channel-password", "", "Default channel password (optional)")
	token := flag.String("token", "", "Privilege key / token (optional)")
	ts3Identity := flag.String("identity", "", "Exported TS3 identity string (<offset>V<base64>, optional)")
	secLevel := flag.Int("security-level", 8, "Minimum Hashcash security level when generating a new identity")
	envFile := flag.String("env", "", "Optional local env file (e.g. .env.local) supplying TS3_TEST_* defaults")
	autoSub := flag.Bool("auto-subscribe", true, "Automatically subscribe to all channels after login")
	autoReconnect := flag.Bool("auto-reconnect", true, "Automatically reconnect on network timeout or server stop")
	timeout := flag.Duration("timeout", 20*time.Second, "Handshake and login timeout")
	debug := flag.Bool("debug", false, "Enable verbose transport/protocol debug logs")
	flag.Parse()

	cfgAddr := *addr
	cfgNick := *nick
	cfgPass := *password
	cfgChan := *channel
	cfgChanPass := *channelPass

	if *envFile != "" {
		envVals, err := loadEnvFile(*envFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ts3cli: failed to load env file %q: %v\n", *envFile, err)
			os.Exit(1)
		}
		if cfgAddr == "" {
			cfgAddr = envVals["TS3_TEST_ADDR"]
		}
		if cfgPass == "" {
			cfgPass = envVals["TS3_TEST_PASSWORD"]
		}
		if cfgChan == "" {
			cfgChan = envVals["TS3_TEST_CHANNEL"]
		}
		if cfgChanPass == "" {
			cfgChanPass = envVals["TS3_TEST_CHANNEL_PASSWORD"]
		}
		if cfgNick == "" {
			cfgNick = envVals["TS3_TEST_NICK"]
		}
	}

	if cfgNick == "" {
		cfgNick = "GoTS3CLI"
	}
	if cfgAddr == "" {
		fmt.Fprintln(os.Stderr, "Usage: ts3cli -addr <host:port> [-nick GoTS3CLI] [-password ...] [-channel ...] [-env .env.local]")
		flag.PrintDefaults()
		os.Exit(2)
	}

	var id *crypto.Identity
	var err error
	if *ts3Identity != "" {
		id, err = crypto.ImportTS3Identity(*ts3Identity)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ts3cli: failed to import TS3 identity: %v\n", err)
			os.Exit(1)
		}
	}

	var outMu sync.Mutex
	printLine := func(format string, args ...any) {
		outMu.Lock()
		defer outMu.Unlock()
		fmt.Fprintf(os.Stdout, format+"\n", args...)
	}

	var logger *log.Logger
	if *debug {
		logger = log.New(os.Stderr, "[debug] ", log.LstdFlags|log.Lmicroseconds)
	} else {
		logger = log.New(io.Discard, "", 0)
	}

	cli, err := client.New(client.Config{
		Address:          cfgAddr,
		Nickname:         cfgNick,
		ServerPassword:   cfgPass,
		DefaultChannel:   cfgChan,
		ChannelPassword:  cfgChanPass,
		DefaultToken:     *token,
		Identity:         id,
		MinSecurityLevel: *secLevel,
		ConnectTimeout:   *timeout,
		Logger:           logger,
		DebugPackets:     *debug,
		AutoSubscribeAll: client.Bool(*autoSub),
		Reconnect: client.ReconnectConfig{
			Enabled: client.Bool(*autoReconnect),
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "ts3cli: init failed: %v\n", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	evCh, unsub := cli.Subscribe(256)
	defer unsub()

	// Start real-time event printer before Connect so ReadyEvent is captured cleanly.
	evDone := make(chan struct{})
	go func() {
		defer close(evDone)
		for ev := range evCh {
			renderEvent(ev, cli, printLine)
		}
	}()

	printLine("Connecting as %q...", cfgNick)
	connCtx, connCancel := context.WithTimeout(ctx, *timeout+10*time.Second)
	err = cli.Connect(connCtx)
	connCancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ts3cli: connect failed: %v\n", err)
		_ = cli.Close()
		<-evDone
		os.Exit(1)
	}

	printLine("Type /help for commands, plain text to chat in current channel, or /quit to exit.")

	quitCh := make(chan struct{})
	go func() {
		defer close(quitCh)
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			cmdCtx, cmdCancel := context.WithTimeout(ctx, 10*time.Second)
			shouldQuit, out, err := executeLine(cmdCtx, cli, line)
			cmdCancel()
			if out != "" {
				printLine("%s", out)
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
		printLine("Signal received, disconnecting gracefully...")
	case <-quitCh:
		printLine("Disconnecting gracefully...")
	}

	_ = cli.Disconnect("ts3cli exit")
	<-evDone
}

func renderEvent(ev client.Event, cli *client.Client, printf func(string, ...any)) {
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
			fmt.Fprintf(&b, "  You        : %s (clid=%d, channel=#%d, voiceEncrypted=%v)\n",
				me.Name, me.Id, me.Channel, cli.IsCurrentChannelVoiceEncrypted())
		}
		if e.Server.WelcomeMessage != "" {
			fmt.Fprintf(&b, "  Welcome    : %s\n", e.Server.WelcomeMessage)
		}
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
