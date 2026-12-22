package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"ts3client/service"
)

const helpText = `Commands:
  /tree, /t                          Show ordered channel tree & online clients
  /join <id|name> [password]         Move to a channel by ID or name (quote names with spaces)
  /say <message>                     Send message to current channel (or type plain text)
  /server <message>                  Send message to server chat
  /pm <clid|nick> <message>          Send private message to a client
  /poke <clid|nick> <message>        Poke a client
  /token, /privilegekey <key>        Redeem a privilege key on the current server
  /kickch <clid|nick> [reason]       Kick a client from their channel
  /kick <clid|nick> [reason]         Kick a client from the server
  /ban <clid|nick> [sec] [reason]    Ban a client (0 = permanent)
  /move <clid|nick> <cid|ch> [pw]    Move a client to another channel
  /grant <clid|nick> <on|off>        Grant or revoke channel talk power
  /mkch <name> [parentId]            Create a permanent channel or sub-channel
  /editch <cid|name> <field> <val>   Edit channel (name|topic|desc|pw|max|type|codec|quality)
  /delch <cid|name> [force]          Delete a channel
  /groups                            List server groups and channel groups
  /sgadd <clid|nick|dbid:N> <sgid>   Add a client to a server group
  /sgdel <clid|nick|dbid:N> <sgid>   Remove a client from a server group
  /cgset <clid|nick|dbid:N> <cgid> [cid]
                                     Set a client's channel group (defaults to current channel)
  /tokenlist                         List unused privilege keys
  /tokenadd <server|channel> <gid> [cid] [desc]
                                     Generate a new privilege key
  /tokendel <token>                  Delete an unused privilege key
  /serveredit <name|welcome|hostmsg|hostmode|pw|max|seclevel> <value>
                                     Edit virtual server properties
  /bans                              List active ban records
  /banadd <ip|name|uid> <val> [sec] [reason]
                                     Add a manual ban rule (0 = permanent)
  /bandel <banId>                    Remove a ban record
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
  /stats, /net [self|server|client <id|name>]
                                     Show Ping, packet loss, bandwidth (1s/1m), and RX voice telemetry
  /bookmark save <name>              Save current connection settings as a local bookmark
  /info [server|channel <id|name>|client <id|name>|identity|stats]
                                     Inspect detailed server/channel/client/identity/stats state
  /help, /h                          Show this help
  /quit, /q                          Disconnect and exit`

// replState holds purely presentation-level CLI timers and toggles (live meter, timed PTT/Whisper, voice logs).
type replState struct {
	mu             sync.Mutex
	voiceLog       bool
	meterActive    bool
	meterTimer     *time.Timer
	lastMeterDraw  time.Time
	onMeterStopped func(reason string)
	pttActive      bool
	pttTimer       *time.Timer
	whisperTimer   *time.Timer
}

func (s *replState) isVoiceLogEnabled() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.voiceLog
}

func (s *replState) setVoiceLogEnabled(v bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.voiceLog = v
	s.mu.Unlock()
}

func (s *replState) isMeterActive() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meterActive
}

func (s *replState) setMeterActive(active bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.meterTimer != nil {
		s.meterTimer.Stop()
		s.meterTimer = nil
	}
	s.meterActive = active
	if active {
		s.lastMeterDraw = time.Time{}
	}
	s.mu.Unlock()
}

func (s *replState) startTimedMeter(dur time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.meterTimer != nil {
		s.meterTimer.Stop()
		s.meterTimer = nil
	}
	s.meterActive = true
	s.lastMeterDraw = time.Time{}
	s.meterTimer = time.AfterFunc(dur, func() {
		s.mu.Lock()
		wasActive := s.meterActive
		s.meterActive = false
		s.meterTimer = nil
		cb := s.onMeterStopped
		s.mu.Unlock()
		if wasActive && cb != nil {
			cb("Voice meter stopped (timer expired).")
		}
	})
	s.mu.Unlock()
}

func (s *replState) shouldDrawMeter(now time.Time, interval time.Duration) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.meterActive {
		return false
	}
	if !s.lastMeterDraw.IsZero() && now.Sub(s.lastMeterDraw) < interval {
		return false
	}
	s.lastMeterDraw = now
	return true
}

func (s *replState) cancelTimers() {
	if s == nil {
		return
	}
	s.mu.Lock()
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
	s.mu.Unlock()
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

func parseOptionalOnOff(token string) (*bool, error) {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return nil, nil
	}
	v, err := parseOnOff(tok, false)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func executeLine(ctx context.Context, app *service.App, line string) (shouldQuit bool, output string, err error) {
	return executeLineWithState(ctx, app, nil, line)
}

func executeLineWithState(ctx context.Context, app *service.App, state *replState, line string) (shouldQuit bool, output string, err error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return false, "", nil
	}
	if !strings.HasPrefix(line, "/") {
		_, err = app.Chat.SendChannelMessage(ctx, service.SendChannelMessageReq{Message: line})
		return false, "", err
	}

	cmdWord, rest := cutFirstArg(line)
	switch strings.ToLower(cmdWord) {
	case "/help", "/h":
		return false, helpText, nil

	case "/quit", "/q", "/exit":
		return true, "", nil

	case "/tree", "/t":
		snap, err := app.Channel.GetTree(ctx, service.GetChannelTreeReq{})
		if err != nil {
			return false, "", err
		}
		return false, strings.TrimRight(formatChannelTree(snap.Tree, snap.OwnClientID), "\n"), nil

	case "/join", "/j":
		args := splitArgs(rest)
		if len(args) == 0 {
			return false, "", fmt.Errorf("usage: /join <channelId|channelName> [password]")
		}
		req := service.JoinChannelReq{}
		if len(args) >= 2 {
			req.Password = args[1]
		}
		if id, perr := strconv.ParseUint(args[0], 10, 64); perr == nil {
			req.ChannelID = id
		} else {
			req.ChannelName = args[0]
		}
		resp, err := app.Channel.Join(ctx, req)
		if err != nil {
			return false, "", err
		}
		label := fmt.Sprintf("#%d", resp.Channel.ID)
		if resp.Channel.Name != "" {
			label = fmt.Sprintf("#%d(%s)", resp.Channel.ID, resp.Channel.Name)
		}
		return false, fmt.Sprintf("Joined %s (voiceEncrypted=%v)", label, resp.Channel.VoiceEncrypted), nil

	case "/say":
		if rest == "" {
			return false, "", fmt.Errorf("usage: /say <message>")
		}
		_, err = app.Chat.SendChannelMessage(ctx, service.SendChannelMessageReq{Message: rest})
		return false, "", err

	case "/server", "/s":
		if rest == "" {
			return false, "", fmt.Errorf("usage: /server <message>")
		}
		_, err = app.Chat.SendServerMessage(ctx, service.SendServerMessageReq{Message: rest})
		return false, "", err

	case "/pm":
		targetTok, msg := cutFirstArg(rest)
		if targetTok == "" || msg == "" {
			return false, "", fmt.Errorf("usage: /pm <clid|nick> <message>")
		}
		req := service.SendPrivateMessageReq{Message: msg}
		if id, perr := strconv.ParseUint(targetTok, 10, 16); perr == nil {
			req.TargetClientID = uint16(id)
		} else {
			req.TargetClientName = targetTok
		}
		_, err = app.Chat.SendPrivateMessage(ctx, req)
		return false, "", err

	case "/poke":
		targetTok, msg := cutFirstArg(rest)
		if targetTok == "" {
			return false, "", fmt.Errorf("usage: /poke <clid|nick> <message>")
		}
		req := service.PokeClientReq{Message: msg}
		if id, perr := strconv.ParseUint(targetTok, 10, 16); perr == nil {
			req.TargetClientID = uint16(id)
		} else {
			req.TargetClientName = targetTok
		}
		_, err = app.Chat.PokeClient(ctx, req)
		return false, "", err

	case "/token", "/privilegekey":
		if rest == "" {
			return false, "", fmt.Errorf("usage: /token <privilegeKey>")
		}
		if _, err := app.Connection.UsePrivilegeKey(ctx, service.UsePrivilegeKeyReq{Token: rest}); err != nil {
			return false, "", err
		}
		return false, "Privilege key redeemed.", nil

	case "/kickch", "/kick":
		targetTok, reason := cutFirstArg(rest)
		if targetTok == "" {
			return false, "", fmt.Errorf("usage: %s <clid|nick> [reason]", cmdWord)
		}
		scope := "server"
		if strings.EqualFold(cmdWord, "/kickch") {
			scope = "channel"
		}
		req := service.KickClientReq{Scope: scope, Reason: reason}
		if id, perr := strconv.ParseUint(targetTok, 10, 16); perr == nil {
			req.TargetClientID = uint16(id)
		} else {
			req.TargetClientName = targetTok
		}
		if _, err := app.Channel.KickClient(ctx, req); err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Kicked %s (%s).", targetTok, scope), nil

	case "/ban":
		targetTok, rem := cutFirstArg(rest)
		if targetTok == "" {
			return false, "", fmt.Errorf("usage: /ban <clid|nick> [durationSec] [reason]")
		}
		var dur int64
		reason := rem
		if tok2, tail := cutFirstArg(rem); tok2 != "" {
			if parsed, perr := strconv.ParseInt(tok2, 10, 64); perr == nil && parsed >= 0 {
				dur = parsed
				reason = tail
			}
		}
		req := service.BanClientReq{DurationSec: dur, Reason: reason}
		if id, perr := strconv.ParseUint(targetTok, 10, 16); perr == nil {
			req.TargetClientID = uint16(id)
		} else {
			req.TargetClientName = targetTok
		}
		if _, err := app.Channel.BanClient(ctx, req); err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Banned %s (duration=%ds).", targetTok, dur), nil

	case "/move":
		targetTok, rem := cutFirstArg(rest)
		chTok, pw := cutFirstArg(rem)
		if targetTok == "" || chTok == "" {
			return false, "", fmt.Errorf("usage: /move <clid|nick> <cid|channelName> [password]")
		}
		req := service.MoveClientReq{Password: pw}
		if id, perr := strconv.ParseUint(targetTok, 10, 16); perr == nil {
			req.TargetClientID = uint16(id)
		} else {
			req.TargetClientName = targetTok
		}
		if cid, perr := strconv.ParseUint(chTok, 10, 64); perr == nil {
			req.ChannelID = cid
		} else {
			req.ChannelName = chTok
		}
		if _, err := app.Channel.MoveClient(ctx, req); err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Moved %s -> %s.", targetTok, chTok), nil

	case "/grant":
		targetTok, flagTok := cutFirstArg(rest)
		if targetTok == "" || flagTok == "" {
			return false, "", fmt.Errorf("usage: /grant <clid|nick> <on|off>")
		}
		granted, perr := parseOnOff(flagTok, false)
		if perr != nil {
			return false, "", perr
		}
		req := service.SetClientTalkPowerReq{Granted: granted}
		if id, perr := strconv.ParseUint(targetTok, 10, 16); perr == nil {
			req.TargetClientID = uint16(id)
		} else {
			req.TargetClientName = targetTok
		}
		if _, err := app.Channel.SetClientTalkPower(ctx, req); err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("TalkPowerGranted=%v for %s.", granted, targetTok), nil

	case "/mkch":
		name, parentTok := cutFirstArg(rest)
		if name == "" {
			return false, "", fmt.Errorf("usage: /mkch <name> [parentId]")
		}
		req := service.CreateChannelReq{Name: name}
		if parentTok != "" {
			pid, perr := strconv.ParseUint(parentTok, 10, 64)
			if perr != nil {
				return false, "", fmt.Errorf("invalid parentId %q", parentTok)
			}
			req.ParentID = pid
		}
		if _, err := app.Channel.CreateChannel(ctx, req); err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Created channel %q.", name), nil

	case "/editch":
		chTok, rem := cutFirstArg(rest)
		field, val := cutFirstArg(rem)
		if chTok == "" || field == "" {
			return false, "", fmt.Errorf("usage: /editch <cid|name> <name|topic|desc|pw|max|type|codec|quality> <value>")
		}
		var chID uint64
		if cid, perr := strconv.ParseUint(chTok, 10, 64); perr == nil {
			chID = cid
		} else {
			info, cerr := app.Channel.GetChannel(ctx, service.GetChannelReq{ChannelName: chTok})
			if cerr != nil {
				return false, "", cerr
			}
			chID = info.Channel.ID
		}
		req := service.EditChannelReq{ChannelID: chID}
		switch strings.ToLower(field) {
		case "name":
			req.Name = &val
		case "topic":
			req.Topic = &val
		case "desc", "description":
			req.Description = &val
		case "pw", "password":
			req.Password = &val
		case "max", "maxclients":
			n, perr := strconv.ParseInt(val, 10, 32)
			if perr != nil {
				return false, "", fmt.Errorf("invalid maxclients %q", val)
			}
			v := int32(n)
			req.MaxClients = &v
		case "type":
			req.ChannelType = &val
		case "codec":
			req.Codec = &val
		case "quality":
			q, perr := strconv.ParseUint(val, 10, 8)
			if perr != nil {
				return false, "", fmt.Errorf("invalid quality %q", val)
			}
			v := uint8(q)
			req.CodecQuality = &v
		default:
			return false, "", fmt.Errorf("unknown channel field %q", field)
		}
		if _, err := app.Channel.EditChannel(ctx, req); err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Updated channel #%d (%s).", chID, field), nil

	case "/delch":
		chTok, flagTok := cutFirstArg(rest)
		if chTok == "" {
			return false, "", fmt.Errorf("usage: /delch <cid|name> [force]")
		}
		req := service.DeleteChannelReq{Force: strings.EqualFold(flagTok, "force")}
		if cid, perr := strconv.ParseUint(chTok, 10, 64); perr == nil {
			req.ChannelID = cid
		} else {
			req.ChannelName = chTok
		}
		if _, err := app.Channel.DeleteChannel(ctx, req); err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Deleted channel %s.", chTok), nil

	case "/groups":
		out, err := handleGroupsCommand(ctx, app)
		return false, out, err

	case "/sgadd":
		out, err := handleServerGroupAssign(ctx, app, rest, true)
		return false, out, err

	case "/sgdel":
		out, err := handleServerGroupAssign(ctx, app, rest, false)
		return false, out, err

	case "/cgset":
		out, err := handleChannelGroupAssign(ctx, app, rest)
		return false, out, err

	case "/tokenlist":
		out, err := handleTokenListCommand(ctx, app)
		return false, out, err

	case "/tokenadd":
		out, err := handleTokenAddCommand(ctx, app, rest)
		return false, out, err

	case "/tokendel":
		out, err := handleTokenDelCommand(ctx, app, rest)
		return false, out, err

	case "/serveredit":
		out, err := handleServerEditCommand(ctx, app, rest)
		return false, out, err

	case "/bans":
		out, err := handleBanListCommand(ctx, app)
		return false, out, err

	case "/banadd":
		out, err := handleBanAddCommand(ctx, app, rest)
		return false, out, err

	case "/bandel":
		out, err := handleBanDelCommand(ctx, app, rest)
		return false, out, err

	case "/nick":
		if rest == "" {
			return false, "", fmt.Errorf("usage: /nick <newNickname>")
		}
		nick := rest
		_, err = app.Connection.UpdateProfile(ctx, service.UpdateProfileReq{Nickname: &nick})
		return false, "", err

	case "/away":
		_, err = app.Connection.SetAway(ctx, service.SetAwayReq{Away: true, Message: rest})
		return false, "", err

	case "/back":
		_, err = app.Connection.SetAway(ctx, service.SetAwayReq{Away: false})
		return false, "", err

	case "/mute":
		muted, perr := parseOptionalOnOff(rest)
		if perr != nil {
			return false, "", perr
		}
		vs, err := app.Voice.SetInputMuted(ctx, service.SetMuteReq{Muted: muted})
		if err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("InputMuted=%v", vs.InputMuted), nil

	case "/deafen":
		muted, perr := parseOptionalOnOff(rest)
		if perr != nil {
			return false, "", perr
		}
		vs, err := app.Voice.SetOutputMuted(ctx, service.SetMuteReq{Muted: muted})
		if err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("OutputMuted=%v", vs.OutputMuted), nil

	case "/desc":
		desc := rest
		_, err = app.Connection.UpdateProfile(ctx, service.UpdateProfileReq{Description: &desc})
		return false, "", err

	case "/talk":
		_, err = app.Connection.RequestTalkPower(ctx, service.RequestTalkPowerReq{Request: true, Message: rest})
		return false, "", err

	case "/untalk":
		_, err = app.Connection.RequestTalkPower(ctx, service.RequestTalkPowerReq{Request: false})
		return false, "", err

	case "/sub":
		req := service.SubscribeChannelReq{}
		if rest == "" || strings.EqualFold(rest, "all") {
			req.All = true
		} else if id, perr := strconv.ParseUint(rest, 10, 64); perr == nil {
			req.ChannelID = id
		} else {
			req.ChannelName = rest
		}
		resp, err := app.Channel.Subscribe(ctx, req)
		if err != nil {
			return false, "", err
		}
		if resp.All {
			return false, "Subscribed to all channels", nil
		}
		return false, fmt.Sprintf("Subscribed to #%d(%s)", resp.ChannelID, resp.ChannelName), nil

	case "/unsub":
		if rest == "" {
			return false, "", fmt.Errorf("usage: /unsub <cid|name|all>")
		}
		req := service.UnsubscribeChannelReq{}
		if strings.EqualFold(rest, "all") {
			req.All = true
		} else if id, perr := strconv.ParseUint(rest, 10, 64); perr == nil {
			req.ChannelID = id
		} else {
			req.ChannelName = rest
		}
		resp, err := app.Channel.Unsubscribe(ctx, req)
		if err != nil {
			return false, "", err
		}
		if resp.All {
			return false, "Unsubscribed from all channels", nil
		}
		return false, fmt.Sprintf("Unsubscribed from #%d(%s)", resp.ChannelID, resp.ChannelName), nil

	case "/bookmark", "/bm":
		action, name := cutFirstArg(rest)
		if !strings.EqualFold(action, "save") || name == "" {
			return false, "", fmt.Errorf("usage: /bookmark save <name>")
		}
		saved, err := app.Bookmark.SaveCurrentSession(ctx, service.SaveCurrentSessionBookmarkReq{Name: name})
		if err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Saved bookmark %q (id=%s)", saved.Name, saved.ID), nil

	case "/devices":
		resp, err := app.AudioDevice.ListDevices(ctx, service.ListAudioDevicesReq{})
		if err != nil {
			return false, "", err
		}
		return false, formatDeviceListResp(resp, true), nil

	case "/voice":
		out, err := handleVoiceCommand(ctx, app, state, rest)
		return false, out, err

	case "/input":
		dev := strings.TrimSpace(rest)
		if dev == "" {
			return false, "", fmt.Errorf("usage: /input <deviceId|name|default>")
		}
		resp, err := app.AudioDevice.SetInputDevice(ctx, service.SetAudioDeviceReq{DeviceID: dev})
		if err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Input device -> %q (hw=%v)", emptyOr(resp.Device.Name, "default"), resp.Hardware), nil

	case "/output":
		dev := strings.TrimSpace(rest)
		if dev == "" {
			return false, "", fmt.Errorf("usage: /output <deviceId|name|default>")
		}
		resp, err := app.AudioDevice.SetOutputDevice(ctx, service.SetAudioDeviceReq{DeviceID: dev})
		if err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("Output device -> %q (hw=%v)", emptyOr(resp.Device.Name, "default"), resp.Hardware), nil

	case "/mode":
		m := strings.ToLower(strings.TrimSpace(rest))
		switch m {
		case service.CaptureModeVAD, service.CaptureModePTT, service.CaptureModeContinuous:
		default:
			return false, "", fmt.Errorf("usage: /mode <vad|ptt|continuous>")
		}
		vs, err := app.Voice.SetCaptureMode(ctx, service.SetCaptureModeReq{Mode: m})
		if err != nil {
			return false, "", err
		}
		return false, fmt.Sprintf("CaptureMode=%s", vs.CaptureMode), nil

	case "/vad":
		out, err := handleVADCommand(ctx, app, rest)
		return false, out, err

	case "/ptt":
		out, err := handlePTTCommand(ctx, app, state, rest)
		return false, out, err

	case "/vol", "/volume":
		out, err := handleVolumeCommand(ctx, app, rest)
		return false, out, err

	case "/whisper", "/w":
		out, err := handleWhisperCommand(ctx, app, state, rest)
		return false, out, err

	case "/stats", "/net":
		out, err := handleStatsCommand(ctx, app, rest)
		return false, out, err

	case "/info":
		out, err := formatInfo(ctx, app, rest)
		return false, out, err

	default:
		return false, "", fmt.Errorf("unknown command %q (type /help)", cmdWord)
	}
}

func formatInfo(ctx context.Context, app *service.App, rest string) (string, error) {
	kind, target := cutFirstArg(rest)
	switch strings.ToLower(kind) {
	case "", "server":
		info, err := app.Connection.GetServerInfo(ctx, service.GetServerInfoReq{Refresh: true})
		if err != nil {
			return "", err
		}
		srv := info.Server
		var b strings.Builder
		fmt.Fprintf(&b, "Server: %s (id=%d)\n", srv.Name, srv.ID)
		fmt.Fprintf(&b, "  Version      : %s (%s)\n", srv.Version, srv.Platform)
		fmt.Fprintf(&b, "  UID          : %s\n", srv.UID)
		fmt.Fprintf(&b, "  VoiceEncMode : %s\n", srv.VoiceEncryptionMode)
		fmt.Fprintf(&b, "  MaxClients   : %d | Channels: %d | VisibleClients: %d | Ping: %.1fms",
			srv.MaxClients, srv.ChannelCount, srv.VisibleClientCount, srv.PingMs)
		if srv.UptimeMs != nil && srv.OnlineClients != nil && srv.NeededSecurityLevel != nil {
			fmt.Fprintf(&b, "\n  Uptime       : %s | Online: %d | SecLevel: %d",
				formatMillisDuration(*srv.UptimeMs), *srv.OnlineClients, *srv.NeededSecurityLevel)
		}
		if st, serr := app.Connection.GetStats(ctx, service.GetConnectionStatsReq{}); serr == nil {
			fmt.Fprintf(&b, "\n  Traffic (1s) : TX %s | RX %s | PingDev: %.1fms",
				formatBytesPerSec(st.Local.BandwidthSent1sTotal),
				formatBytesPerSec(st.Local.BandwidthRecv1sTotal),
				st.Local.PingDeviationMs)
		}
		return b.String(), nil

	case "channel", "ch":
		req := service.GetChannelReq{RefreshDescription: true}
		if target != "" {
			if id, perr := strconv.ParseUint(target, 10, 64); perr == nil {
				req.ChannelID = id
			} else {
				req.ChannelName = target
			}
		}
		detail, err := app.Channel.GetChannel(ctx, req)
		if err != nil {
			return "", err
		}
		ch := detail.Channel
		var b strings.Builder
		fmt.Fprintf(&b, "Channel #%d: %s (parent=#%d, order=#%d)\n", ch.ID, ch.Name, ch.ParentID, ch.Order)
		fmt.Fprintf(&b, "  Type           : %s | Subscribed: %v\n", ch.ChannelType, ch.Subscribed)
		fmt.Fprintf(&b, "  Codec          : %s (quality=%d)\n", ch.Codec, ch.CodecQuality)
		fmt.Fprintf(&b, "  VoiceEncrypted : %v", ch.VoiceEncrypted)
		if ch.IsUnencrypted != nil {
			fmt.Fprintf(&b, " (channel_codec_is_unencrypted=%v)", *ch.IsUnencrypted)
		}
		fmt.Fprintf(&b, " | HasPassword: %v", ch.HasPassword)
		if ch.Topic != "" {
			fmt.Fprintf(&b, "\n  Topic          : %s", ch.Topic)
		}
		if ch.Description != "" {
			fmt.Fprintf(&b, "\n  Description    : %s", ch.Description)
		}
		return b.String(), nil

	case "client", "cl":
		req := service.GetClientReq{RefreshVariables: true, RefreshConnectionInfo: true}
		if target != "" {
			if id, perr := strconv.ParseUint(target, 10, 16); perr == nil {
				req.ClientID = uint16(id)
			} else {
				req.ClientName = target
			}
		}
		detail, err := app.Channel.GetClient(ctx, req)
		if err != nil {
			return "", err
		}
		cl := detail.Client
		var b strings.Builder
		fmt.Fprintf(&b, "Client [%d]: %s (dbid=%d, channel=#%d(%s))\n", cl.ID, cl.Name, cl.DatabaseID, cl.ChannelID, detail.ChannelName)
		if cl.UID != "" {
			fmt.Fprintf(&b, "  UID          : %s\n", cl.UID)
		}
		fmt.Fprintf(&b, "  TalkPower    : %d | Muted: in=%v out=%v | Away: %v\n",
			cl.TalkPower, cl.InputMuted, cl.OutputMuted, cl.IsAway)
		fmt.Fprintf(&b, "  ServerGroups : %v | ChannelGroup: %d", cl.ServerGroups, cl.ChannelGroupID)
		if cl.Description != "" {
			fmt.Fprintf(&b, "\n  Description  : %s", cl.Description)
		}
		if cl.Version != "" {
			fmt.Fprintf(&b, "\n  Version      : %s (%s) | TotalConns: %d",
				cl.Version, cl.Platform, cl.ConnectionsTotal)
		}
		if detail.ConnectionStats != nil {
			cs := detail.ConnectionStats
			pingStr := "n/a"
			if cs.PingMs != nil {
				pingStr = fmt.Sprintf("%.1fms", *cs.PingMs)
			}
			fmt.Fprintf(&b, "\n  Connection   : Ping=%s | C2S Loss=%.2f%% | Idle=%s",
				pingStr, cs.C2SPacketlossTotal*100, formatMillisDuration(cs.IdleMs))
		}
		return b.String(), nil

	case "identity", "id":
		st, err := app.Connection.GetState(ctx, service.GetStateReq{})
		if err != nil {
			return "", err
		}
		if st.Identity == nil {
			return "Identity metadata unavailable", nil
		}
		var b strings.Builder
		if st.Identity.Profile != nil {
			fmt.Fprintf(&b, "Identity: %s (id=%s, default=%v, source=%s)\n",
				st.Identity.Profile.Name, st.Identity.Profile.ID, st.Identity.Profile.IsDefault, st.Identity.Source)
		} else {
			fmt.Fprintf(&b, "Identity: (%s)\n", emptyOr(st.Identity.Source, "unknown"))
		}
		fmt.Fprintf(&b, "  UID           : %s\n", st.Identity.UID)
		fmt.Fprintf(&b, "  SecurityLevel : %d", st.Identity.SecurityLevel)
		if st.ConfigDir != "" {
			fmt.Fprintf(&b, "\n  ConfigDir     : %s", st.ConfigDir)
		}
		return b.String(), nil

	case "stats", "net":
		return handleStatsCommand(ctx, app, target)

	default:
		return "usage: /info [server | channel <id|name> | client <id|name> | identity | stats]", nil
	}
}
