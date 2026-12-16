package main

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"ts3client/client"
	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice"
	"ts3client/voice/audio"
	"ts3client/voice/pipeline"
	vproto "ts3client/voice/protocol"
)

func formatVoiceDevices(cli *client.Client) string {
	vs := cli.VoiceStatus()
	caps, capErr := cli.ListCaptureDevices()
	plays, playErr := cli.ListPlaybackDevices()

	var b strings.Builder
	b.WriteString("Capture devices (Microphone):\n")
	writeDeviceList(&b, caps, capErr, vs.InputDevice.ID)
	b.WriteString("Playback devices (Speaker/Headphone):\n")
	writeDeviceList(&b, plays, playErr, vs.OutputDevice.ID)
	return strings.TrimRight(b.String(), "\n")
}

func writeDeviceList(b *strings.Builder, devs []audio.DeviceInfo, err error, activeID string) {
	if err != nil {
		fmt.Fprintf(b, "  (unavailable: %v)\n", err)
		return
	}
	if len(devs) == 0 {
		b.WriteString("  (none)\n")
		return
	}
	for i, d := range devs {
		mark := " "
		if activeID != "" && d.ID == activeID {
			mark = "*"
		}
		defTag := ""
		if d.IsDefault {
			defTag = " [default]"
		}
		fmt.Fprintf(b, " %s #%d  %s%s\n       id=%s\n", mark, i, d.Name, defTag, d.ID)
	}
}

func handleVoiceCommand(ctx context.Context, cli *client.Client, sess *sessionContext, rest string) (string, error) {
	sub, arg := cutFirstArg(rest)
	switch strings.ToLower(sub) {
	case "", "status":
		vs := cli.VoiceStatus()
		ts := cli.TransportStats()
		var b strings.Builder
		fmt.Fprintf(&b, "Voice Status (running=%v, talking=%v, whispering=%v):\n", vs.Running, vs.Talking, vs.Whispering)
		fmt.Fprintf(&b, "  Channel      : codec=%s quality=%d encrypted=%v\n", vs.ChannelCodec, vs.ChannelQuality, vs.ChannelEncrypted)
		fmt.Fprintf(&b, "  Input        : hw=%v muted=%v dev=%q (overruns=%d)\n",
			vs.InputHardware, vs.InputMuted, emptyOr(vs.InputDevice.Name, "none"), vs.CaptureOverruns)
		fmt.Fprintf(&b, "  Output       : hw=%v deafen=%v dev=%q vol=%.2f (underflows=%d)\n",
			vs.OutputHardware, vs.OutputMuted, emptyOr(vs.OutputDevice.Name, "none"), vs.MasterVolume, vs.PlaybackUnderflow)
		if vs.VADMode == storage.VADModeAuto {
			fmt.Fprintf(&b, "  CaptureMode  : %s (VAD=auto sens=%.2f nf=%.1f dBFS, hangover=%d ms, NS=%s, gain=%+.1fdB, DSP=%v)\n",
				vs.CaptureMode, vs.VADSensitivity, vs.NoiseFloorDB, vs.VADHangoverMs, vs.NoiseSuppression, vs.InputGainDB, vs.SpeechDSPEnabled)
		} else {
			fmt.Fprintf(&b, "  CaptureMode  : %s (VAD=manual thr=%.1f dBFS, hangover=%d ms, NS=%s, gain=%+.1fdB, DSP=%v)\n",
				vs.CaptureMode, vs.VADThresholdDB, vs.VADHangoverMs, vs.NoiseSuppression, vs.InputGainDB, vs.SpeechDSPEnabled)
		}
		fmt.Fprintf(&b, "  Whisper      : active=%v target=%s\n", vs.WhisperActive, formatWhisperTarget(vs.WhisperTarget))
		fmt.Fprintf(&b, "  InputLevel   : %s\n", formatLevelMeterForStatus(vs, vs.LastLevel))
		fmt.Fprintf(&b, "  Speech UDP   : tx=%d pkts (%d B) | rx=%d pkts (%d B)\n",
			ts.PacketsSentSpeech, ts.BytesSentSpeech, ts.PacketsRecvSpeech, ts.BytesRecvSpeech)
		fmt.Fprintf(&b, "  RX Pipeline  : decoders=%d talkers=%d played=%d lost=%d fec=%d plc=%d err=%d",
			vs.MixerStats.ActiveDecoders, vs.MixerStats.ActiveTalkers,
			vs.MixerStats.PacketsPlayed, vs.MixerStats.PacketsLost,
			vs.MixerStats.FECRecovered, vs.MixerStats.PLCCount, vs.MixerStats.DecodeErrors)
		return b.String(), nil

	case "start":
		if err := cli.StartVoice(ctx); err != nil {
			return "", err
		}
		vs := cli.VoiceStatus()
		return fmt.Sprintf("Voice started (inHW=%v %q, outHW=%v %q)",
			vs.InputHardware, emptyOr(vs.InputDevice.Name, "none"),
			vs.OutputHardware, emptyOr(vs.OutputDevice.Name, "none")), nil

	case "stop":
		if sess != nil {
			sess.cancelTimers()
		}
		if err := cli.StopVoice(ctx); err != nil {
			return "", err
		}
		return "Voice stopped (hardware reported disabled)", nil

	case "log":
		cur := sess != nil && sess.isVoiceLogEnabled()
		next, err := parseOnOff(arg, cur)
		if err != nil {
			return "", err
		}
		if sess != nil {
			sess.setVoiceLogEnabled(next)
		}
		return fmt.Sprintf("Voice talking logs=%v", next), nil

	case "ns", "denoise", "rnnoise":
		return handleVoiceNSCommand(cli, sess, arg)

	case "gain", "ingain":
		return handleVoiceGainCommand(cli, sess, arg)

	case "dsp", "agc":
		cur := cli.VoiceStatus().SpeechDSPEnabled
		next, err := parseOnOff(arg, cur)
		if err != nil {
			return "", fmt.Errorf("usage: /voice dsp [on|off]")
		}
		cli.SetSpeechDSP(next)
		if sess != nil && sess.Store != nil {
			_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
				cfg.Audio.SpeechDSPEnabled = next
				return nil
			})
		}
		if next {
			return "Voice TX Speech DSP=on (upward/downward slow AGC toward -24 dBFS, saved)", nil
		}
		return "Voice TX Speech DSP=off (downward ceiling only when NS is active, saved)", nil

	case "meter":
		return handleVoiceMeterCommand(cli, sess, arg)

	default:
		return "", fmt.Errorf("usage: /voice [status | start | stop | log [on|off] | ns [off|low|medium|high|on] | gain [<dB>|reset] | dsp [on|off] | meter [on|off|<seconds>|once]]")
	}
}

func handleVoiceNSCommand(cli *client.Client, sess *sessionContext, arg string) (string, error) {
	tok := strings.ToLower(strings.TrimSpace(arg))
	if tok == "" || tok == "status" {
		return fmt.Sprintf("Voice Noise Suppression (RNNoise)=%s (options: off | low | medium | high)", cli.VoiceStatus().NoiseSuppression), nil
	}
	var level storage.NoiseSuppressionLevel
	switch tok {
	case "off", "0", "false", "no", "none":
		level = storage.NoiseSuppressionOff
	case "low", "light", "1":
		level = storage.NoiseSuppressionLow
	case "medium", "med", "default", "on", "true", "yes", "2":
		level = storage.NoiseSuppressionMedium
	case "high", "strong", "max", "3":
		level = storage.NoiseSuppressionHigh
	default:
		return "", fmt.Errorf("usage: /voice ns [off | low | medium | high | on | status]")
	}
	if err := cli.SetNoiseSuppression(level); err != nil {
		return "", err
	}
	if sess != nil && sess.Store != nil {
		_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.NoiseSuppression = level
			return nil
		})
	}
	if level == storage.NoiseSuppressionOff {
		return "Voice Noise Suppression (RNNoise)=off (raw microphone PCM, saved)", nil
	}
	return fmt.Sprintf("Voice Noise Suppression (RNNoise)=%s (80Hz HPF + neural denoiser + downward ceiling, saved)", level), nil
}

func handleVoiceGainCommand(cli *client.Client, sess *sessionContext, arg string) (string, error) {
	tok := strings.ToLower(strings.TrimSpace(arg))
	if tok == "" || tok == "status" {
		return fmt.Sprintf("Voice TX InputGain=%+.1f dB (range: -24..+24 dB; usage: /voice gain <dB> | reset)", cli.VoiceStatus().InputGainDB), nil
	}
	var db float64
	if tok == "reset" || tok == "default" {
		db = 0.0
	} else {
		raw := strings.TrimSuffix(tok, "db")
		v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < -24.0 || v > 24.0 {
			return "", fmt.Errorf("invalid gain %q (want -24..+24 dB or reset)", arg)
		}
		db = v
	}
	cli.SetInputGainDB(db)
	if sess != nil && sess.Store != nil {
		_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
			cfg.Audio.InputGainDB = db
			return nil
		})
	}
	return fmt.Sprintf("Voice TX InputGain=%+.1f dB (saved)", db), nil
}

func handleVoiceMeterCommand(cli *client.Client, sess *sessionContext, arg string) (string, error) {
	tok := strings.TrimSpace(arg)
	vs := cli.VoiceStatus()
	snap := formatLevelMeterForStatus(vs, vs.LastLevel)
	markerHint := fmt.Sprintf("'|' = VAD %.1f dBFS", vs.VADThresholdDB)
	if vs.VADMode == storage.VADModeAuto {
		markerHint = fmt.Sprintf("auto sens=%.2f, '|' = dynamic SNR floor", vs.VADSensitivity)
	}

	switch strings.ToLower(tok) {
	case "once", "snap", "snapshot":
		return snap, nil
	case "off", "stop", "0", "false", "no":
		if sess != nil {
			sess.setMeterActive(false)
		}
		return "Voice meter=off", nil
	case "on", "start", "1", "true", "yes":
		if sess != nil {
			sess.setMeterActive(true)
		}
		return fmt.Sprintf("Voice meter=on (live refresh; press Enter or /voice meter off to stop; %s)\n%s", markerHint, snap), nil
	case "":
		// Toggle live meter on/off.
		if sess != nil && sess.isMeterActive() {
			sess.setMeterActive(false)
			return "Voice meter=off", nil
		}
		if sess != nil {
			sess.setMeterActive(true)
		}
		return fmt.Sprintf("Voice meter=on (live refresh; press Enter or /voice meter off to stop; %s)\n%s", markerHint, snap), nil
	default:
		// Timed live meter: e.g. "/voice meter 10"
		if secs, err := strconv.ParseFloat(tok, 64); err == nil && secs > 0 && secs <= 300 {
			if sess != nil {
				sess.startTimedMeter(time.Duration(secs * float64(time.Second)))
			}
			return fmt.Sprintf("Voice meter=on for %.1fs (press Enter or /voice meter off to stop; %s)\n%s", secs, markerHint, snap), nil
		}
		return "", fmt.Errorf("usage: /voice meter [on | off | <seconds> | once]")
	}
}

func handleVADCommand(cli *client.Client, sess *sessionContext, rest string) (string, error) {
	args := splitArgs(rest)
	vs := cli.VoiceStatus()
	if len(args) == 0 || strings.EqualFold(args[0], "status") {
		if vs.VADMode == storage.VADModeAuto {
			return fmt.Sprintf("VAD mode=auto (sensitivity=%.2f, noiseFloor=%.1f dBFS, hangover=%d ms; manual fallback=%.1f dBFS)",
				vs.VADSensitivity, vs.NoiseFloorDB, vs.VADHangoverMs, vs.VADThresholdDB), nil
		}
		return fmt.Sprintf("VAD mode=manual (threshold=%.1f dBFS, hangover=%d ms; auto sensitivity=%.2f)",
			vs.VADThresholdDB, vs.VADHangoverMs, vs.VADSensitivity), nil
	}

	parseHangover := func(tok string) (int, error) {
		v, err := strconv.Atoi(tok)
		if err != nil || v < 0 || v > 5000 {
			return 0, fmt.Errorf("invalid hangoverMs %q (want 0..5000)", tok)
		}
		return v, nil
	}
	parseSensitivity := func(tok string) (float64, error) {
		raw := strings.TrimSuffix(strings.TrimSpace(tok), "%")
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return 0, fmt.Errorf("invalid sensitivity %q (want 0.0..1.0 or 0..100%%)", tok)
		}
		if v > 1.0 && v <= 100.0 {
			v /= 100.0
		}
		if v > 1.0 {
			return 0, fmt.Errorf("invalid sensitivity %q (want 0.0..1.0 or 0..100%%)", tok)
		}
		return v, nil
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "auto", "automatic", "hybrid":
		if len(args) > 3 {
			return "", fmt.Errorf("usage: /vad auto [sensitivity (0..1 or 0..100%%)] [hangoverMs (0..5000)]")
		}
		sens := vs.VADSensitivity
		hangMs := vs.VADHangoverMs
		if len(args) >= 2 {
			v, err := parseSensitivity(args[1])
			if err != nil {
				return "", err
			}
			sens = v
		}
		if len(args) == 3 {
			h, err := parseHangover(args[2])
			if err != nil {
				return "", err
			}
			hangMs = h
		}
		cli.SetVADMode(storage.VADModeAuto, sens)
		cli.SetVAD(vs.VADThresholdDB, time.Duration(hangMs)*time.Millisecond)
		if sess != nil && sess.Store != nil {
			_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
				cfg.Audio.VADMode = storage.VADModeAuto
				cfg.Audio.VADSensitivity = sens
				cfg.Audio.VADHangoverMs = hangMs
				return nil
			})
		}
		return fmt.Sprintf("VAD mode=auto (sensitivity=%.2f, hangover=%d ms)", sens, hangMs), nil

	case "manual", "gate":
		if len(args) < 2 || len(args) > 3 {
			return "", fmt.Errorf("usage: /vad manual <thresholdDB (-120..0)> [hangoverMs (0..5000)]")
		}
		thresh, err := strconv.ParseFloat(args[1], 64)
		if err != nil || math.IsNaN(thresh) || math.IsInf(thresh, 0) || thresh < -120 || thresh > 0 {
			return "", fmt.Errorf("invalid thresholdDB %q (want -120..0)", args[1])
		}
		hangMs := vs.VADHangoverMs
		if len(args) == 3 {
			h, err := parseHangover(args[2])
			if err != nil {
				return "", err
			}
			hangMs = h
		}
		cli.SetVADMode(storage.VADModeManual, vs.VADSensitivity)
		cli.SetVAD(thresh, time.Duration(hangMs)*time.Millisecond)
		if sess != nil && sess.Store != nil {
			_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
				cfg.Audio.VADMode = storage.VADModeManual
				cfg.Audio.VADThresholdDB = thresh
				cfg.Audio.VADHangoverMs = hangMs
				return nil
			})
		}
		return fmt.Sprintf("VAD mode=manual (threshold=%.1f dBFS, hangover=%d ms)", thresh, hangMs), nil

	default:
		// Shorthand: "/vad <thresholdDB> [hangoverMs]" switches to manual threshold gate.
		if len(args) > 2 {
			return "", fmt.Errorf("usage: /vad [auto [sens 0..1] [hangMs] | manual <dB> [hangMs] | <dB> [hangMs]]")
		}
		thresh, err := strconv.ParseFloat(args[0], 64)
		if err != nil || math.IsNaN(thresh) || math.IsInf(thresh, 0) || thresh < -120 || thresh > 0 {
			return "", fmt.Errorf("invalid thresholdDB %q (want -120..0, or use /vad auto)", args[0])
		}
		hangMs := vs.VADHangoverMs
		if len(args) == 2 {
			h, err := parseHangover(args[1])
			if err != nil {
				return "", err
			}
			hangMs = h
		}
		cli.SetVADMode(storage.VADModeManual, vs.VADSensitivity)
		cli.SetVAD(thresh, time.Duration(hangMs)*time.Millisecond)
		if sess != nil && sess.Store != nil {
			_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
				cfg.Audio.VADMode = storage.VADModeManual
				cfg.Audio.VADThresholdDB = thresh
				cfg.Audio.VADHangoverMs = hangMs
				return nil
			})
		}
		return fmt.Sprintf("VAD mode=manual (threshold=%.1f dBFS, hangover=%d ms)", thresh, hangMs), nil
	}
}

func formatLevelMeterForStatus(vs voice.EngineStatus, lvl pipeline.AudioLevel) string {
	if vs.VADMode == storage.VADModeAuto {
		nf := lvl.NoiseFloorDB
		if nf == 0 {
			nf = vs.NoiseFloorDB
		}
		if nf == 0 {
			nf = -65.0
		}
		dynThr := pipeline.AutoVADDynamicThresholdDB(nf, vs.VADSensitivity)
		return formatAutoLevelMeter(lvl.RMSDB, nf, dynThr, lvl.SpeechProb, lvl.Active, lvl.Whispering)
	}
	return formatLevelMeterWithThreshold(lvl.RMSDB, lvl.PeakDB, vs.VADThresholdDB, lvl.Active, lvl.Whispering)
}

func formatLevelMeter(rmsDB, peakDB float64, active bool) string {
	return formatLevelMeterWithThreshold(rmsDB, peakDB, math.NaN(), active, false)
}

func formatLevelBar(rmsDB, markerDB float64) string {
	const (
		width   = 24
		floorDB = -72.0
	)
	dbToCell := func(db float64) int {
		if db < floorDB {
			db = floorDB
		}
		if db > 0 {
			db = 0
		}
		c := int(math.Round(((db - floorDB) / (-floorDB)) * float64(width)))
		if c < 0 {
			c = 0
		}
		if c > width {
			c = width
		}
		return c
	}

	bars := dbToCell(rmsDB)
	thrIdx := -1
	if !math.IsNaN(markerDB) && !math.IsInf(markerDB, 0) {
		thrIdx = dbToCell(markerDB)
		if thrIdx >= width {
			thrIdx = width - 1
		}
	}

	var cells [width]byte
	for i := 0; i < width; i++ {
		if i < bars {
			cells[i] = '#'
		} else {
			cells[i] = ' '
		}
	}
	if thrIdx >= 0 {
		cells[thrIdx] = '|'
	}
	return string(cells[:])
}

func formatAutoLevelMeter(rmsDB, noiseFloorDB, dynThrDB, speechProb float64, active, whispering bool) string {
	state := "idle"
	switch {
	case active && whispering:
		state = "WHISP"
	case active:
		state = "TX"
	}
	return fmt.Sprintf("[%s] rms=%6.1f nf=%5.1f prob=%.2f (%s)",
		formatLevelBar(rmsDB, dynThrDB), rmsDB, noiseFloorDB, speechProb, state)
}

func formatLevelMeterWithThreshold(rmsDB, peakDB, vadThresholdDB float64, active, whispering bool) string {
	state := "idle"
	switch {
	case active && whispering:
		state = "WHISP"
	case active:
		state = "TX"
	}
	bar := formatLevelBar(rmsDB, vadThresholdDB)
	if !math.IsNaN(vadThresholdDB) && !math.IsInf(vadThresholdDB, 0) {
		return fmt.Sprintf("[%s] rms=%6.1f dBFS peak=%6.1f dBFS thr=%5.1f (%s)",
			bar, rmsDB, peakDB, vadThresholdDB, state)
	}
	return fmt.Sprintf("[%s] rms=%6.1f dBFS peak=%6.1f dBFS (%s)",
		bar, rmsDB, peakDB, state)
}

func handlePTTCommand(cli *client.Client, sess *sessionContext, rest string) (string, error) {
	tok := strings.TrimSpace(rest)

	// Cancel any existing PTT auto-release timer first.
	var curActive bool
	if sess != nil {
		sess.voiceMu.Lock()
		if sess.pttTimer != nil {
			sess.pttTimer.Stop()
			sess.pttTimer = nil
		}
		curActive = sess.pttActive
		sess.voiceMu.Unlock()
	}

	// Support timed PTT: e.g. "/ptt 3" or "/ptt 2.5"
	if tok != "" {
		if secs, err := strconv.ParseFloat(tok, 64); err == nil && secs > 0 && secs <= 300 {
			cli.SetPTT(true)
			dur := time.Duration(secs * float64(time.Second))
			if sess != nil {
				sess.voiceMu.Lock()
				sess.pttActive = true
				sess.pttTimer = time.AfterFunc(dur, func() {
					cli.SetPTT(false)
					sess.voiceMu.Lock()
					sess.pttActive = false
					sess.pttTimer = nil
					sess.voiceMu.Unlock()
				})
				sess.voiceMu.Unlock()
			}
			note := pttModeHint(cli)
			return fmt.Sprintf("PTT=on for %.1fs%s", secs, note), nil
		}
	}

	next, err := parseOnOff(tok, curActive)
	if err != nil {
		return "", fmt.Errorf("usage: /ptt [on|off|<seconds>]")
	}
	cli.SetPTT(next)
	if sess != nil {
		sess.voiceMu.Lock()
		sess.pttActive = next
		sess.voiceMu.Unlock()
	}
	if next {
		return fmt.Sprintf("PTT=on%s", pttModeHint(cli)), nil
	}
	return "PTT=off", nil
}

func pttModeHint(cli *client.Client) string {
	mode := cli.VoiceStatus().CaptureMode
	if mode != storage.CaptureModePTT {
		return fmt.Sprintf(" (note: capture mode is %q; run /mode ptt to transmit via PTT)", mode)
	}
	return ""
}

func handleVolumeCommand(cli *client.Client, sess *sessionContext, rest string) (string, error) {
	args := splitArgs(rest)
	if len(args) == 0 {
		vs := cli.VoiceStatus()
		return fmt.Sprintf("MasterVolume=%.2f (usage: /vol master <0..4> | /vol user <clid|nick|uid> <0..4> | /vol reset <clid|nick|uid>)", vs.MasterVolume), nil
	}

	switch strings.ToLower(args[0]) {
	case "master":
		if len(args) != 2 {
			return "", fmt.Errorf("usage: /vol master <0.0..4.0>")
		}
		v, err := parseVolumeArg(args[1])
		if err != nil {
			return "", err
		}
		cli.SetMasterVolume(v)
		if sess != nil && sess.Store != nil {
			_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
				cfg.Audio.MasterVolume = v
				return nil
			})
		}
		return fmt.Sprintf("MasterVolume=%.2f", v), nil

	case "user":
		if len(args) != 3 {
			return "", fmt.Errorf("usage: /vol user <clid|nick|uid> <0.0..4.0>")
		}
		v, err := parseVolumeArg(args[2])
		if err != nil {
			return "", err
		}
		uid, label, err := resolveClientUID(cli, args[1])
		if err != nil {
			return "", err
		}
		cli.SetUserVolume(uid, v)
		if sess != nil && sess.Store != nil {
			_, _ = sess.Store.Settings.SetUserVolume(uid, v)
		}
		return fmt.Sprintf("UserVolume %s (uid=%s) = %.2f", label, uid, v), nil

	case "reset", "delete", "rm":
		if len(args) != 2 {
			return "", fmt.Errorf("usage: /vol reset <clid|nick|uid>")
		}
		uid, label, err := resolveClientUID(cli, args[1])
		if err != nil {
			return "", err
		}
		cli.DeleteUserVolume(uid)
		if sess != nil && sess.Store != nil {
			_, _ = sess.Store.Settings.DeleteUserVolume(uid)
		}
		return fmt.Sprintf("UserVolume reset to 1.00 for %s (uid=%s)", label, uid), nil

	default:
		// Shorthand: "/vol 1.2" sets master volume directly.
		if len(args) == 1 {
			if v, err := parseVolumeArg(args[0]); err == nil {
				cli.SetMasterVolume(v)
				if sess != nil && sess.Store != nil {
					_, _ = sess.Store.Settings.Update(func(cfg *storage.Settings) error {
						cfg.Audio.MasterVolume = v
						return nil
					})
				}
				return fmt.Sprintf("MasterVolume=%.2f", v), nil
			}
		}
		return "", fmt.Errorf("usage: /vol [master <0..4> | user <clid|nick|uid> <0..4> | reset <clid|nick|uid>]")
	}
}

func parseVolumeArg(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 4.0 {
		return 0, fmt.Errorf("invalid volume %q (want 0.0..4.0)", s)
	}
	return v, nil
}

func resolveClientUID(cli *client.Client, token string) (uid string, label string, err error) {
	if cl, rerr := resolveClient(cli.Book(), token); rerr == nil {
		if cl.Uid != nil && string(*cl.Uid) != "" {
			return string(*cl.Uid), fmt.Sprintf("[%d] %s", cl.Id, cl.Name), nil
		}
		return "", "", fmt.Errorf("client [%d] %s has no UID in view", cl.Id, cl.Name)
	}
	// Fallback: treat token directly as a TS3 UID string.
	tok := strings.TrimSpace(token)
	if tok == "" {
		return "", "", fmt.Errorf("empty client reference")
	}
	return tok, tok, nil
}

func handleWhisperCommand(cli *client.Client, sess *sessionContext, rest string) (string, error) {
	args := splitArgs(rest)
	if len(args) == 0 || strings.EqualFold(args[0], "status") {
		vs := cli.VoiceStatus()
		return fmt.Sprintf("Whisper active=%v | target=%s", vs.WhisperActive, formatWhisperTarget(vs.WhisperTarget)), nil
	}

	cancelWhisperTimer := func() {
		if sess != nil {
			sess.voiceMu.Lock()
			if sess.whisperTimer != nil {
				sess.whisperTimer.Stop()
				sess.whisperTimer = nil
			}
			sess.voiceMu.Unlock()
		}
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "client", "clients", "user", "users":
		if len(args) < 2 {
			return "", fmt.Errorf("usage: /whisper client <clid|nick> [clid|nick ...]")
		}
		ids := make([]protocol.ClientId, 0, len(args)-1)
		names := make([]string, 0, len(args)-1)
		for _, tok := range args[1:] {
			cl, err := resolveClient(cli.Book(), tok)
			if err != nil {
				return "", err
			}
			ids = append(ids, cl.Id)
			names = append(names, fmt.Sprintf("[%d]%s", cl.Id, cl.Name))
		}
		target := &vproto.WhisperTarget{
			GroupMode: false,
			ClientIDs: ids,
		}
		if err := cli.SetWhisperTarget(target); err != nil {
			return "", err
		}
		return fmt.Sprintf("Whisper target set (NP=0 clients): %s (use /whisper on or /whisper <seconds>)", strings.Join(names, ", ")), nil

	case "channel", "channels", "ch":
		if len(args) < 2 {
			return "", fmt.Errorf("usage: /whisper channel <cid|name> [cid|name ...]")
		}
		ids := make([]protocol.ChannelId, 0, len(args)-1)
		names := make([]string, 0, len(args)-1)
		for _, tok := range args[1:] {
			ch, err := resolveChannel(cli.Book(), tok)
			if err != nil {
				return "", err
			}
			ids = append(ids, ch.Id)
			names = append(names, fmt.Sprintf("#%d(%s)", ch.Id, ch.Name))
		}
		target := &vproto.WhisperTarget{
			GroupMode:  false,
			ChannelIDs: ids,
		}
		if err := cli.SetWhisperTarget(target); err != nil {
			return "", err
		}
		return fmt.Sprintf("Whisper target set (NP=0 channels): %s (use /whisper on or /whisper <seconds>)", strings.Join(names, ", ")), nil

	case "group":
		if len(args) < 3 || len(args) > 4 {
			return "", fmt.Errorf("usage: /whisper group <servergroup|channelgroup|cc|all> <all|current|parent|allparent|family|complete|sub> [targetId]")
		}
		gt, err := parseGroupWhisperType(args[1])
		if err != nil {
			return "", err
		}
		ta, err := parseGroupWhisperTarget(args[2])
		if err != nil {
			return "", err
		}
		var targetID uint64
		if len(args) == 4 {
			v, err := strconv.ParseUint(args[3], 10, 64)
			if err != nil {
				return "", fmt.Errorf("invalid group targetId %q: %w", args[3], err)
			}
			targetID = v
		} else if gt == vproto.GroupWhisperServerGroup || gt == vproto.GroupWhisperChannelGroup {
			return "", fmt.Errorf("%s requires a numeric targetId", gt)
		}
		target := &vproto.WhisperTarget{
			GroupMode:   true,
			GroupType:   gt,
			GroupTarget: ta,
			TargetID:    targetID,
		}
		if err := cli.SetWhisperTarget(target); err != nil {
			return "", err
		}
		return fmt.Sprintf("Whisper target set (NP=1 group): %s (use /whisper on or /whisper <seconds>)", formatWhisperTarget(target)), nil

	case "on", "start":
		cancelWhisperTimer()
		if err := cli.SetWhisperActive(true); err != nil {
			return "", err
		}
		vs := cli.VoiceStatus()
		return fmt.Sprintf("Whisper=on (%s)", formatWhisperTarget(vs.WhisperTarget)), nil

	case "off", "stop":
		cancelWhisperTimer()
		_ = cli.SetWhisperActive(false)
		return "Whisper=off", nil

	case "clear", "reset":
		cancelWhisperTimer()
		cli.ClearWhisper()
		return "Whisper target cleared", nil

	default:
		// Timed whisper: "/whisper 5" activates whisper for 5 seconds then automatically stops + sends EOS.
		if secs, err := strconv.ParseFloat(args[0], 64); err == nil && secs > 0 && secs <= 300 {
			cancelWhisperTimer()
			if err := cli.SetWhisperActive(true); err != nil {
				return "", err
			}
			dur := time.Duration(secs * float64(time.Second))
			if sess != nil {
				sess.voiceMu.Lock()
				sess.whisperTimer = time.AfterFunc(dur, func() {
					_ = cli.SetWhisperActive(false)
					sess.voiceMu.Lock()
					sess.whisperTimer = nil
					sess.voiceMu.Unlock()
				})
				sess.voiceMu.Unlock()
			}
			vs := cli.VoiceStatus()
			return fmt.Sprintf("Whisper=on for %.1fs (%s)", secs, formatWhisperTarget(vs.WhisperTarget)), nil
		}
		return "", fmt.Errorf("usage: /whisper <client ... | channel ... | group ... | on | off | <seconds> | clear | status>")
	}
}

func parseGroupWhisperType(tok string) (vproto.GroupWhisperType, error) {
	switch strings.ToLower(strings.TrimSpace(tok)) {
	case "servergroup", "sg", "0":
		return vproto.GroupWhisperServerGroup, nil
	case "channelgroup", "cg", "1":
		return vproto.GroupWhisperChannelGroup, nil
	case "cc", "channelcommander", "commander", "2":
		return vproto.GroupWhisperChannelCommander, nil
	case "all", "allclients", "3":
		return vproto.GroupWhisperAllClients, nil
	default:
		return 0, fmt.Errorf("unknown group whisper type %q (want servergroup|channelgroup|cc|all)", tok)
	}
}

func parseGroupWhisperTarget(tok string) (vproto.GroupWhisperTarget, error) {
	switch strings.ToLower(strings.TrimSpace(tok)) {
	case "all", "allchannels", "0":
		return vproto.GroupWhisperTargetAllChannels, nil
	case "current", "currentchannel", "1":
		return vproto.GroupWhisperTargetCurrentChannel, nil
	case "parent", "parentchannel", "2":
		return vproto.GroupWhisperTargetParentChannel, nil
	case "allparent", "allparentchannel", "3":
		return vproto.GroupWhisperTargetAllParentChannel, nil
	case "family", "channelfamily", "4":
		return vproto.GroupWhisperTargetChannelFamily, nil
	case "complete", "completechannelfamily", "5":
		return vproto.GroupWhisperTargetCompleteChannelFamily, nil
	case "sub", "subchannels", "6":
		return vproto.GroupWhisperTargetSubchannels, nil
	default:
		return 0, fmt.Errorf("unknown group whisper scope %q (want all|current|parent|allparent|family|complete|sub)", tok)
	}
}

func formatWhisperTarget(t *vproto.WhisperTarget) string {
	if t == nil {
		return "(none)"
	}
	if t.GroupMode {
		if t.GroupType == vproto.GroupWhisperServerGroup || t.GroupType == vproto.GroupWhisperChannelGroup {
			return fmt.Sprintf("NP=1 %s(%d) @ %s", t.GroupType, t.TargetID, t.GroupTarget)
		}
		return fmt.Sprintf("NP=1 %s @ %s", t.GroupType, t.GroupTarget)
	}
	return fmt.Sprintf("NP=0 channels=%v clients=%v", t.ChannelIDs, t.ClientIDs)
}
