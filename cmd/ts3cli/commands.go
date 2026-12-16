package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"ts3client/book"
	"ts3client/client"
	"ts3client/protocol"
	"ts3client/storage"
)

const helpText = `Commands:
  /tree, /t                          Show ordered channel tree & online clients
  /join <id|name> [password]         Move to a channel by ID or name (quote names with spaces)
  /say <message>                     Send message to current channel (or type plain text)
  /server <message>                  Send message to server chat
  /pm <clid|nick> <message>          Send private message to a client
  /poke <clid|nick> <message>        Poke a client
  /nick <newName>                    Change your nickname
  /away [message]                    Set away status with optional message
  /back                              Clear away status
  /mute [on|off]                     Toggle or set microphone mute
  /deafen [on|off]                   Toggle or set speaker/output mute (also blocks local TX)
  /desc <text>                       Update your own client description
  /talk [message]                    Request talk power
  /untalk                            Cancel talk power request
  /sub [cid|all]                     Subscribe to a channel or all channels
  /unsub [cid|all]                   Unsubscribe from a channel or all channels
  /devices                           List active audio capture & playback devices
  /voice [status|start|stop|log on|off|ns off|low|medium|high|gain <dB>|dsp on|off|meter [on|off|<sec>|once]]
                                     Inspect/control voice engine, RNNoise denoise, TX gain, AGC, & live meter
  /input <deviceId|name|default>     Switch microphone capture device (saved to settings)
  /output <deviceId|name|default>    Switch speaker/headphone device (saved to settings)
  /mode <vad|ptt|continuous>         Switch microphone capture mode (saved to settings)
  /vad [auto [sens 0..1] [hangMs] | manual <dB> [hangMs] | <dB> [hangMs]]
                                     Configure Automatic (neural+SNR) or Manual VAD (saved)
  /ptt [on|off|<seconds>]            Toggle Push-To-Talk or transmit for <seconds> then auto-stop
  /vol [master <0..4>|user <clid|nick|uid> <0..4>|reset <clid|nick|uid>]
                                     Inspect or set master/per-user output volume (saved)
  /whisper, /w <client|channel|group ... | on|off|<seconds>|clear|status>
                                     Configure and trigger Whisper targets (NP=0 direct / NP=1 group)
  /bookmark save <name>              Save current connection settings as a local bookmark
  /info [server|channel <id|name>|client <id|name>|identity]
                                     Inspect detailed server/channel/client/identity state
  /help, /h                          Show this help
  /quit, /q                          Disconnect and exit`

// sessionContext holds local storage and connection metadata for REPL commands.
type sessionContext struct {
	Store            *storage.Store
	BookmarkName     string
	Address          string
	Nickname         string
	ServerPassword   string
	DefaultChannel   string
	ChannelPassword  string
	DefaultToken     string
	AutoSubscribeAll bool
	IdentityProfile  *storage.IdentityProfile // nil when ephemeral or one-off raw/file identity
	IdentityUID      string
	IdentityLevel    int
	IdentitySource   string // e.g. "stored", "ephemeral", "flag", "ini-file"

	voiceMu        sync.Mutex
	voiceLog       bool
	meterActive    bool
	meterTimer     *time.Timer
	lastMeterDraw  time.Time
	onMeterStopped func(reason string)
	pttActive      bool
	pttTimer       *time.Timer
	whisperTimer   *time.Timer
}

func (s *sessionContext) isVoiceLogEnabled() bool {
	if s == nil {
		return false
	}
	s.voiceMu.Lock()
	defer s.voiceMu.Unlock()
	return s.voiceLog
}

func (s *sessionContext) setVoiceLogEnabled(v bool) {
	if s == nil {
		return
	}
	s.voiceMu.Lock()
	s.voiceLog = v
	s.voiceMu.Unlock()
}

func (s *sessionContext) isMeterActive() bool {
	if s == nil {
		return false
	}
	s.voiceMu.Lock()
	defer s.voiceMu.Unlock()
	return s.meterActive
}

func (s *sessionContext) setMeterActive(active bool) {
	if s == nil {
		return
	}
	s.voiceMu.Lock()
	if s.meterTimer != nil {
		s.meterTimer.Stop()
		s.meterTimer = nil
	}
	s.meterActive = active
	if active {
		s.lastMeterDraw = time.Time{}
	}
	s.voiceMu.Unlock()
}

func (s *sessionContext) startTimedMeter(dur time.Duration) {
	if s == nil {
		return
	}
	s.voiceMu.Lock()
	if s.meterTimer != nil {
		s.meterTimer.Stop()
		s.meterTimer = nil
	}
	s.meterActive = true
	s.lastMeterDraw = time.Time{}
	s.meterTimer = time.AfterFunc(dur, func() {
		s.voiceMu.Lock()
		wasActive := s.meterActive
		s.meterActive = false
		s.meterTimer = nil
		cb := s.onMeterStopped
		s.voiceMu.Unlock()
		if wasActive && cb != nil {
			cb("Voice meter stopped (timer expired).")
		}
	})
	s.voiceMu.Unlock()
}

func (s *sessionContext) shouldDrawMeter(now time.Time, interval time.Duration) bool {
	if s == nil {
		return false
	}
	s.voiceMu.Lock()
	defer s.voiceMu.Unlock()
	if !s.meterActive {
		return false
	}
	if !s.lastMeterDraw.IsZero() && now.Sub(s.lastMeterDraw) < interval {
		return false
	}
	s.lastMeterDraw = now
	return true
}

func (s *sessionContext) cancelTimers() {
	if s == nil {
		return
	}
	s.voiceMu.Lock()
	if s.meterTimer != nil {
		s.meterTimer.Stop()
		s.meterTimer = nil
	}
	if s.pttTimer != nil {
		s.pttTimer.Stop()
		s.pttTimer = nil
	}
	if s.whisperTimer != nil {
		s.whisperTimer.Stop()
		s.whisperTimer = nil
	}
	s.meterActive = false
	s.pttActive = false
	s.voiceMu.Unlock()
}

// splitArgs splits a command line into arguments supporting single/double quotes.
func splitArgs(s string) []string {
	var args []string
	var cur strings.Builder
	var quote rune
	inTok := false

	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inTok = true
		case r == ' ' || r == '\t':
			if inTok {
				args = append(args, cur.String())
				cur.Reset()
				inTok = false
			}
		default:
			cur.WriteRune(r)
			inTok = true
		}
	}
	if inTok {
		args = append(args, cur.String())
	}
	return args
}

// cutFirstArg extracts the first argument (respecting quotes) and returns the trimmed remainder.
func cutFirstArg(s string) (first, rest string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	if s[0] == '"' || s[0] == '\'' {
		q := s[0]
		if end := strings.IndexByte(s[1:], q); end >= 0 {
			return s[1 : 1+end], strings.TrimSpace(s[2+end:])
		}
	}
	idx := strings.IndexAny(s, " \t")
	if idx < 0 {
		return s, ""
	}
	return s[:idx], strings.TrimSpace(s[idx+1:])
}

func resolveChannel(b *book.Book, token string) (*book.Channel, error) {
	if id, err := strconv.ParseUint(token, 10, 64); err == nil {
		if ch, ok := b.Channel(protocol.ChannelId(id)); ok {
			return ch, nil
		}
		return nil, fmt.Errorf("channel #%d not found", id)
	}
	if ch, ok := b.ChannelByName(token); ok {
		return ch, nil
	}
	return nil, fmt.Errorf("channel %q not found", token)
}

func resolveClient(b *book.Book, token string) (*book.Client, error) {
	if id, err := strconv.ParseUint(token, 10, 16); err == nil {
		if cl, ok := b.Client(protocol.ClientId(id)); ok {
			return cl, nil
		}
		return nil, fmt.Errorf("client #%d not found", id)
	}
	if cl, ok := b.ClientByName(token); ok {
		return cl, nil
	}
	return nil, fmt.Errorf("client %q not found", token)
}

func parseOnOff(token string, current bool) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(token)) {
	case "":
		return !current, nil
	case "on", "1", "true", "yes":
		return true, nil
	case "off", "0", "false", "no":
		return false, nil
	default:
		return false, fmt.Errorf("expected on|off, got %q", token)
	}
}

func executeLine(ctx context.Context, cli *client.Client, line string) (shouldQuit bool, output string, err error) {
	return executeLineWithSession(ctx, cli, nil, line)
}

func executeLineWithSession(ctx context.Context, cli *client.Client, sess *sessionContext, line string) (shouldQuit bool, output string, err error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return false, "", nil
	}
	if !strings.HasPrefix(line, "/") {
		return false, "", cli.SendChannelMessage(ctx, line)
	}

	cmdWord, rest := cutFirstArg(line)
	switch strings.ToLower(cmdWord) {
	case "/help", "/h":
		return false, helpText, nil

	case "/quit", "/q", "/exit":
		return true, "", nil

	case "/tree", "/t":
		return false, strings.TrimRight(book.FormatChannelTree(cli.ChannelTree(), cli.OwnClientID()), "\n"), nil

	case "/join", "/j":
		args := splitArgs(rest)
		if len(args) == 0 {
			return false, "", fmt.Errorf("usage: /join <channelId|channelName> [password]")
		}
		pw := ""
		if len(args) >= 2 {
			pw = args[1]
		}
		if id, perr := strconv.ParseUint(args[0], 10, 64); perr == nil {
			if err := cli.JoinChannel(ctx, protocol.ChannelId(id), pw); err != nil {
				return false, "", err
			}
			enc, _ := cli.Book().IsChannelVoiceEncrypted(protocol.ChannelId(id))
			return false, fmt.Sprintf("Joined %s (voiceEncrypted=%v)", channelLabel(cli.Book(), protocol.ChannelId(id)), enc), nil
		}
		ch, err := cli.JoinChannelByName(ctx, args[0], pw)
		if err != nil {
			return false, "", err
		}
		enc, _ := cli.Book().IsChannelVoiceEncrypted(ch.Id)
		return false, fmt.Sprintf("Joined #%d(%s) (voiceEncrypted=%v)", ch.Id, ch.Name, enc), nil

	case "/say":
		if rest == "" {
			return false, "", fmt.Errorf("usage: /say <message>")
		}
		return false, "", cli.SendChannelMessage(ctx, rest)

	case "/server", "/s":
		if rest == "" {
			return false, "", fmt.Errorf("usage: /server <message>")
		}
		return false, "", cli.SendServerMessage(ctx, rest)

	case "/pm":
		targetTok, msg := cutFirstArg(rest)
		if targetTok == "" || msg == "" {
			return false, "", fmt.Errorf("usage: /pm <clid|nick> <message>")
		}
		cl, err := resolveClient(cli.Book(), targetTok)
		if err != nil {
			return false, "", err
		}
		return false, "", cli.SendPrivateMessage(ctx, cl.Id, msg)

	case "/poke":
		targetTok, msg := cutFirstArg(rest)
		if targetTok == "" {
			return false, "", fmt.Errorf("usage: /poke <clid|nick> <message>")
		}
		cl, err := resolveClient(cli.Book(), targetTok)
		if err != nil {
			return false, "", err
		}
		return false, "", cli.PokeClient(ctx, cl.Id, msg)

	case "/nick":
		if rest == "" {
			return false, "", fmt.Errorf("usage: /nick <newNickname>")
		}
		return false, "", cli.SetNickname(ctx, rest)

	case "/away":
		return false, "", cli.SetAway(ctx, true, rest)

	case "/back":
		return false, "", cli.SetAway(ctx, false, "")

	case "/mute":
		cur := false
		if me, ok := cli.Book().OwnClient(); ok {
			cur = me.InputMuted
		}
		next, err := parseOnOff(rest, cur)
		if err != nil {
			return false, "", err
		}
		if err := cli.SetInputMuted(ctx, next); err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("InputMuted=%v", next), nil

	case "/deafen":
		cur := false
		if me, ok := cli.Book().OwnClient(); ok {
			cur = me.OutputMuted
		}
		next, err := parseOnOff(rest, cur)
		if err != nil {
			return false, "", err
		}
		if err := cli.SetOutputMuted(ctx, next); err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("OutputMuted=%v", next), nil

	case "/desc":
		return false, "", cli.SetDescription(ctx, rest)

	case "/talk":
		return false, "", cli.RequestTalkPower(ctx, true, rest)

	case "/untalk":
		return false, "", cli.RequestTalkPower(ctx, false, "")

	case "/sub":
		if rest == "" || strings.EqualFold(rest, "all") {
			return false, "Subscribed to all channels", cli.SubscribeAll(ctx)
		}
		ch, err := resolveChannel(cli.Book(), rest)
		if err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Subscribed to #%d(%s)", ch.Id, ch.Name), cli.SubscribeChannel(ctx, ch.Id)

	case "/unsub":
		if strings.EqualFold(rest, "all") {
			return false, "Unsubscribed from all channels", cli.UnsubscribeAll(ctx)
		}
		if rest == "" {
			return false, "", fmt.Errorf("usage: /unsub <cid|name|all>")
		}
		ch, err := resolveChannel(cli.Book(), rest)
		if err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Unsubscribed from #%d(%s)", ch.Id, ch.Name), cli.UnsubscribeChannel(ctx, ch.Id)

	case "/bookmark", "/bm":
		action, name := cutFirstArg(rest)
		if !strings.EqualFold(action, "save") || name == "" {
			return false, "", fmt.Errorf("usage: /bookmark save <name>")
		}
		if sess == nil || sess.Store == nil {
			return false, "", fmt.Errorf("local storage is unavailable in this session")
		}
		host, port, err := storage.ParseHostPort(sess.Address, storage.DefaultPort)
		if err != nil {
			return false, "", err
		}
		curNick := sess.Nickname
		curChan := sess.DefaultChannel
		if me, ok := cli.Book().OwnClient(); ok {
			if me.Name != "" {
				curNick = me.Name
			}
			if ch, ok := cli.Book().Channel(me.Channel); ok && ch.Id != 0 {
				curChan = fmt.Sprintf("/%d", ch.Id)
			}
		}
		identID := ""
		if sess.IdentityProfile != nil {
			identID = sess.IdentityProfile.ID
		}
		saved, err := sess.Store.Bookmarks.Create(storage.Bookmark{
			Name:             name,
			Host:             host,
			Port:             port,
			ServerPassword:   sess.ServerPassword,
			DefaultChannel:   curChan,
			ChannelPassword:  sess.ChannelPassword,
			IdentityID:       identID,
			Nickname:         curNick,
			DefaultToken:     sess.DefaultToken,
			AutoSubscribeAll: sess.AutoSubscribeAll,
		})
		if err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Saved bookmark %q (id=%s)", saved.Name, saved.ID), nil

	case "/devices":
		return false, formatVoiceDevices(cli), nil

	case "/voice":
		out, err := handleVoiceCommand(ctx, cli, sess, rest)
		return false, out, err

	case "/input":
		dev := strings.TrimSpace(rest)
		if dev == "" {
			return false, "", fmt.Errorf("usage: /input <deviceId|name|default>")
		}
		if strings.EqualFold(dev, "default") {
			dev = ""
		}
		if err := cli.SetInputDevice(dev); err != nil {
			return false, "", err
		}
		if sess != nil && sess.Store != nil {
			_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
				cfg.Audio.InputDevice = dev
				return nil
			})
		}
		vs := cli.VoiceStatus()
		return false, fmt.Sprintf("Input device -> %q (hw=%v)", emptyOr(vs.InputDevice.Name, "default"), vs.InputHardware), nil

	case "/output":
		dev := strings.TrimSpace(rest)
		if dev == "" {
			return false, "", fmt.Errorf("usage: /output <deviceId|name|default>")
		}
		if strings.EqualFold(dev, "default") {
			dev = ""
		}
		if err := cli.SetOutputDevice(dev); err != nil {
			return false, "", err
		}
		if sess != nil && sess.Store != nil {
			_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
				cfg.Audio.OutputDevice = dev
				return nil
			})
		}
		vs := cli.VoiceStatus()
		return false, fmt.Sprintf("Output device -> %q (hw=%v)", emptyOr(vs.OutputDevice.Name, "default"), vs.OutputHardware), nil

	case "/mode":
		m := storage.CaptureMode(strings.ToLower(strings.TrimSpace(rest)))
		switch m {
		case storage.CaptureModeVAD, storage.CaptureModePTT, storage.CaptureModeContinuous:
		default:
			return false, "", fmt.Errorf("usage: /mode <vad|ptt|continuous>")
		}
		cli.SetCaptureMode(m)
		if sess != nil && sess.Store != nil {
			_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
				cfg.Audio.CaptureMode = m
				return nil
			})
		}
		return false, fmt.Sprintf("CaptureMode=%s", m), nil

	case "/vad":
		out, err := handleVADCommand(cli, sess, rest)
		return false, out, err

	case "/ptt":
		out, err := handlePTTCommand(cli, sess, rest)
		return false, out, err

	case "/vol", "/volume":
		out, err := handleVolumeCommand(cli, sess, rest)
		return false, out, err

	case "/whisper", "/w":
		out, err := handleWhisperCommand(cli, sess, rest)
		return false, out, err

	case "/info":
		return false, formatInfo(ctx, cli, sess, rest), nil

	default:
		return false, "", fmt.Errorf("unknown command %q (type /help)", cmdWord)
	}
}

func formatInfo(ctx context.Context, cli *client.Client, sess *sessionContext, rest string) string {
	kind, target := cutFirstArg(rest)
	switch strings.ToLower(kind) {
	case "", "server":
		_ = cli.RequestServerVariables(ctx)
		srv := cli.Server()
		var b strings.Builder
		fmt.Fprintf(&b, "Server: %s (id=%d)\n", srv.Name, srv.Id)
		fmt.Fprintf(&b, "  Version      : %s (%s)\n", srv.Version, srv.Platform)
		fmt.Fprintf(&b, "  UID          : %s\n", srv.Uid())
		fmt.Fprintf(&b, "  VoiceEncMode : %s\n", srv.CodecEncryptionMode)
		fmt.Fprintf(&b, "  MaxClients   : %d | Channels: %d | VisibleClients: %d | Ping: %s",
			srv.MaxClients, len(cli.Book().Channels()), len(cli.Book().Clients()), cli.PingRTT())
		if srv.OptionalData != nil {
			fmt.Fprintf(&b, "\n  Uptime       : %s | Online: %d | SecLevel: %d",
				srv.OptionalData.Uptime, srv.OptionalData.ClientCount, srv.OptionalData.NeededIdentitySecurityLevel)
		}
		return b.String()

	case "channel", "ch":
		var ch *book.Channel
		var err error
		if target == "" {
			me, ok := cli.Book().OwnClient()
			if !ok {
				return "Not in a channel"
			}
			ch, _ = cli.Book().Channel(me.Channel)
		} else {
			ch, err = resolveChannel(cli.Book(), target)
			if err != nil {
				return err.Error()
			}
		}
		if ch == nil {
			return "Channel not found"
		}
		_ = cli.RequestChannelDescription(ctx, ch.Id)
		if fresh, ok := cli.Book().Channel(ch.Id); ok {
			ch = fresh
		}
		enc, _ := cli.Book().IsChannelVoiceEncrypted(ch.Id)
		var b strings.Builder
		fmt.Fprintf(&b, "Channel #%d: %s (parent=#%d, order=#%d)\n", ch.Id, ch.Name, ch.Parent, ch.Order)
		fmt.Fprintf(&b, "  Type           : %s | Subscribed: %v\n", ch.ChannelType, ch.Subscribed)
		fmt.Fprintf(&b, "  Codec          : %s", ch.Codec)
		if ch.CodecQuality != nil {
			fmt.Fprintf(&b, " (quality=%d)", *ch.CodecQuality)
		}
		fmt.Fprintf(&b, "\n  VoiceEncrypted : %v", enc)
		if ch.IsUnencrypted != nil {
			fmt.Fprintf(&b, " (channel_codec_is_unencrypted=%v)", *ch.IsUnencrypted)
		}
		if ch.HasPassword != nil {
			fmt.Fprintf(&b, " | HasPassword: %v", *ch.HasPassword)
		}
		if ch.Topic != nil && *ch.Topic != "" {
			fmt.Fprintf(&b, "\n  Topic          : %s", *ch.Topic)
		}
		if ch.OptionalData != nil && ch.OptionalData.Description != "" {
			fmt.Fprintf(&b, "\n  Description    : %s", ch.OptionalData.Description)
		}
		return b.String()

	case "client", "cl":
		var cl *book.Client
		var err error
		if target == "" {
			cl, _ = cli.Book().OwnClient()
		} else {
			cl, err = resolveClient(cli.Book(), target)
			if err != nil {
				return err.Error()
			}
		}
		if cl == nil {
			return "Client not found"
		}
		_ = cli.RequestClientVariables(ctx, cl.Id)
		if fresh, ok := cli.Book().Client(cl.Id); ok {
			cl = fresh
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Client [%d]: %s (dbid=%d, channel=%s)\n", cl.Id, cl.Name, cl.DatabaseId, channelLabel(cli.Book(), cl.Channel))
		if cl.Uid != nil {
			fmt.Fprintf(&b, "  UID          : %s\n", *cl.Uid)
		}
		fmt.Fprintf(&b, "  TalkPower    : %d | Muted: in=%v out=%v | Away: %v\n",
			cl.TalkPower, cl.InputMuted, cl.OutputMuted, cl.IsAway())
		fmt.Fprintf(&b, "  ServerGroups : %v | ChannelGroup: %d", cl.ServerGroups.Slice(), cl.ChannelGroup)
		if cl.Description != "" {
			fmt.Fprintf(&b, "\n  Description  : %s", cl.Description)
		}
		if cl.OptionalData != nil {
			fmt.Fprintf(&b, "\n  Version      : %s (%s) | TotalConns: %d",
				cl.OptionalData.Version, cl.OptionalData.Platform, cl.OptionalData.ConnectionsTotal)
		}
		return b.String()

	case "identity", "id":
		if sess == nil {
			return "Identity metadata unavailable"
		}
		var b strings.Builder
		if sess.IdentityProfile != nil {
			fmt.Fprintf(&b, "Identity: %s (id=%s, default=%v, source=%s)\n",
				sess.IdentityProfile.Name, sess.IdentityProfile.ID, sess.IdentityProfile.IsDefault, sess.IdentitySource)
		} else {
			fmt.Fprintf(&b, "Identity: (%s)\n", emptyOr(sess.IdentitySource, "unknown"))
		}
		fmt.Fprintf(&b, "  UID           : %s\n", sess.IdentityUID)
		fmt.Fprintf(&b, "  SecurityLevel : %d", sess.IdentityLevel)
		if sess.Store != nil {
			fmt.Fprintf(&b, "\n  ConfigDir     : %s", sess.Store.Dir())
		}
		return b.String()

	default:
		return "usage: /info [server | channel <id|name> | client <id|name> | identity]"
	}
}
