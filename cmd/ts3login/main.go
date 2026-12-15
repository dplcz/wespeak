package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"ts3client/internal/command"
	"ts3client/internal/crypto"
	"ts3client/transport"
)

func main() {
	addr := flag.String("addr", "", "TS3 server address (host:port, default port 9987)")
	nick := flag.String("nick", "GoTS3Bot", "Nickname to use on the server")
	password := flag.String("password", "", "Server password (optional)")
	channel := flag.String("channel", "", "Default channel path or /<id> (optional)")
	channelPass := flag.String("channel-password", "", "Default channel password (optional)")
	token := flag.String("token", "", "Privilege key / token (optional)")
	secLevel := flag.Int("security-level", 8, "Minimum Hashcash identity security level when generating a fresh identity")
	ts3Identity := flag.String("identity", "", "Optional exported TS3 identity string (<offset>V<base64>)")
	curveMode := flag.String("curve-mode", "edwards", "Curve25519 key exchange mode: edwards | montgomery | hybrid")
	noCompress := flag.Bool("no-compress", false, "Disable outgoing QuickLZ compression (use packet fragmentation instead)")
	debug := flag.Bool("debug", false, "Enable verbose packet/command debug logging")
	timeout := flag.Duration("timeout", 20*time.Second, "Handshake & login timeout")
	stay := flag.Duration("stay", 0, "Auto-disconnect after duration (0 = stay connected until Ctrl+C)")
	flag.Parse()

	if *addr == "" {
		fmt.Fprintln(os.Stderr, "Usage: ts3login -addr <host:port> [-nick GoTS3Bot] [-password ...] [-security-level 8] [-debug]")
		flag.PrintDefaults()
		os.Exit(2)
	}

	logger := log.New(os.Stdout, "", log.LstdFlags|log.Lmicroseconds)

	var id *crypto.Identity
	var err error
	if *ts3Identity != "" {
		id, err = crypto.ImportTS3Identity(*ts3Identity)
		if err != nil {
			logger.Fatalf("failed to import TS3 identity: %v", err)
		}
	}

	var mode crypto.SharedSecretMode
	switch strings.ToLower(*curveMode) {
	case "edwards":
		mode = crypto.SharedSecretEdwards
	case "montgomery":
		mode = crypto.SharedSecretMontgomery
	case "hybrid":
		mode = crypto.SharedSecretEdwardsPubMontgomeryShared
	default:
		logger.Fatalf("unknown -curve-mode %q (want edwards|montgomery|hybrid)", *curveMode)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	disconnectCh := make(chan error, 1)

	cfg := transport.Config{
		Address:          *addr,
		Nickname:         *nick,
		ServerPassword:   *password,
		DefaultChannel:   *channel,
		ChannelPassword:  *channelPass,
		DefaultToken:     *token,
		Identity:         id,
		MinSecurityLevel:   *secLevel,
		SharedSecretMode:   mode,
		DisableOutCompress: *noCompress,
		ConnectTimeout:     *timeout,
		Logger:           logger,
		DebugPackets:     *debug,
		OnCommand: func(cmd *command.Command) {
			switch cmd.Name {
			case "channellist":
				for _, r := range cmd.Rows {
					logger.Printf("[channel] cid=%d parent=%d name=%q topic=%q",
						r.GetInt("cid"), r.GetInt("cpid"), r.GetString("channel_name"), r.GetString("channel_topic"))
				}
			case "channellistfinished":
				logger.Printf("[channel] --- channel list complete ---")
			case "notifycliententerview":
				for _, r := range cmd.Rows {
					logger.Printf("[client+] clid=%d cid=%d nick=%q uid=%s type=%d",
						r.GetInt("clid"), r.GetInt("ctid"), r.GetString("client_nickname"),
						r.GetString("client_unique_identifier"), r.GetInt("client_type"))
				}
			case "notifyclientleftview":
				for _, r := range cmd.Rows {
					logger.Printf("[client-] clid=%d reason=%d msg=%q",
						r.GetInt("clid"), r.GetInt("reasonid"), r.GetString("reasonmsg"))
				}
			case "notifyclientmoved":
				for _, r := range cmd.Rows {
					logger.Printf("[move] clid=%d -> cid=%d reason=%d",
						r.GetInt("clid"), r.GetInt("ctid"), r.GetInt("reasonid"))
				}
			case "notifytextmessage":
				r := cmd.First()
				logger.Printf("[chat] mode=%d from=%q(%d): %s",
					r.GetInt("targetmode"), r.GetString("invokername"), r.GetInt("invokerid"), r.GetString("msg"))
			case "error":
				r := cmd.First()
				if r.GetInt("id") != 0 {
					logger.Printf("[error] id=%d msg=%q extra=%q", r.GetInt("id"), r.GetString("msg"), r.GetString("extra_msg"))
				}
			}
		},
		OnDisconnect: func(derr error) {
			select {
			case disconnectCh <- derr:
			default:
			}
		},
	}

	logger.Printf("Connecting to TS3 server %s as %q...", *addr, *nick)
	client, err := transport.Dial(ctx, cfg)
	if err != nil {
		logger.Fatalf("Login failed: %v", err)
	}

	info := client.ServerInfo()
	logger.Printf("========================================")
	logger.Printf("LOGIN SUCCESS! Check your official TS3 client now.")
	logger.Printf("  Server  : %s (%s %s)", info.ServerName, info.Platform, info.Version)
	logger.Printf("  Nickname: %s (clid=%d)", info.AcceptedNickname, info.ClientID)
	if info.WelcomeMessage != "" {
		logger.Printf("  Welcome : %s", info.WelcomeMessage)
	}
	logger.Printf("Type a line and press Enter to send channel chat, or press Ctrl+C to disconnect.")
	logger.Printf("========================================")

	// Optional interactive channel chat from stdin when attached to a terminal.
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "/raw ") {
				if err := client.SendCommand(strings.TrimPrefix(line, "/raw ")); err != nil {
					logger.Printf("send raw failed: %v", err)
				}
				continue
			}
			if err := client.SendTextMessage(2, 0, line); err != nil {
				logger.Printf("send message failed: %v", err)
			}
		}
	}()

	var timerCh <-chan time.Time
	if *stay > 0 {
		t := time.NewTimer(*stay)
		defer t.Stop()
		timerCh = t.C
	}

	select {
	case <-ctx.Done():
		logger.Printf("Disconnecting gracefully...")
		_ = client.Disconnect("Go TS3 client test finished")
	case <-timerCh:
		logger.Printf("Stay duration (%s) elapsed, disconnecting gracefully...", *stay)
		_ = client.Disconnect("Go TS3 client test finished")
	case derr := <-disconnectCh:
		logger.Printf("Disconnected by network/server: %v", derr)
		_ = client.Close()
	}
}
