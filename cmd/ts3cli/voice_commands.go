package main

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"ts3client/service"
)

func formatDeviceListResp(resp service.ListAudioDevicesResp, markActive bool) string {
	var b strings.Builder
	b.WriteString("Capture devices (Microphone):\n")
	activeIn := ""
	activeOut := ""
	if markActive {
		activeIn = resp.ActiveInputID
		activeOut = resp.ActiveOutputID
	}
	writeDeviceList(&b, resp.CaptureDevices, resp.CaptureError, activeIn, markActive)
	b.WriteString("Playback devices (Speaker/Headphone):\n")
	writeDeviceList(&b, resp.PlaybackDevices, resp.PlaybackError, activeOut, markActive)
	return strings.TrimRight(b.String(), "\n")
}

func writeDeviceList(b *strings.Builder, devs []service.AudioDeviceDTO, errMsg string, activeID string, markActive bool) {
	if errMsg != "" {
		fmt.Fprintf(b, "  (unavailable: %s)\n", errMsg)
		return
	}
	if len(devs) == 0 {
		b.WriteString("  (none)\n")
		return
	}
	for i, d := range devs {
		defTag := ""
		if d.IsDefault {
			defTag = " [default]"
		}
		if markActive {
			mark := " "
			if activeID != "" && d.ID == activeID {
				mark = "*"
			}
			fmt.Fprintf(b, " %s #%d  %s%s\n       id=%s\n", mark, i, d.Name, defTag, d.ID)
		} else {
			fmt.Fprintf(b, "  #%d  %s%s\n       id=%s\n", i, d.Name, defTag, d.ID)
		}
	}
}

func handleVoiceCommand(ctx context.Context, app *service.App, state *replState, rest string) (string, error) {
	sub, arg := cutFirstArg(rest)
	switch strings.ToLower(sub) {
	case "", "status":
		vs, err := app.Voice.GetStatus(ctx, service.GetVoiceStatusReq{})
		if err != nil {
			return "", err
		}
		stats, statsErr := app.Connection.GetStats(ctx, service.GetConnectionStatsReq{})
		var b strings.Builder
		fmt.Fprintf(&b, "Voice Status (running=%v, talking=%v, whispering=%v):\n", vs.Running, vs.Talking, vs.Whispering)
		fmt.Fprintf(&b, "  Channel      : codec=%s quality=%d encrypted=%v\n", vs.ChannelCodec, vs.ChannelQuality, vs.ChannelEncrypted)
		fmt.Fprintf(&b, "  Input        : hw=%v muted=%v dev=%q (overruns=%d)\n",
			vs.InputHardware, vs.InputMuted, emptyOr(vs.InputDevice.Name, "none"), vs.VoiceRX.CaptureOverruns)
		fmt.Fprintf(&b, "  Output       : hw=%v deafen=%v dev=%q vol=%.2f (underflows=%d)\n",
			vs.OutputHardware, vs.OutputMuted, emptyOr(vs.OutputDevice.Name, "none"), vs.MasterVolume, vs.VoiceRX.PlaybackUnderflows)
		if vs.VADMode == service.VADModeAuto {
			fmt.Fprintf(&b, "  CaptureMode  : %s (VAD=auto sens=%.2f nf=%.1f dBFS, hangover=%d ms, NS=%s, gain=%+.1fdB, DSP=%v)\n",
				vs.CaptureMode, vs.VADSensitivity, vs.NoiseFloorDB, vs.VADHangoverMs, vs.NoiseSuppression, vs.InputGainDB, vs.SpeechDSPEnabled)
		} else {
			fmt.Fprintf(&b, "  CaptureMode  : %s (VAD=manual thr=%.1f dBFS, hangover=%d ms, NS=%s, gain=%+.1fdB, DSP=%v)\n",
				vs.CaptureMode, vs.VADThresholdDB, vs.VADHangoverMs, vs.NoiseSuppression, vs.InputGainDB, vs.SpeechDSPEnabled)
		}
		fmt.Fprintf(&b, "  Whisper      : active=%v target=%s\n", vs.WhisperActive, formatWhisperTarget(vs.WhisperTarget))
		fmt.Fprintf(&b, "  InputLevel   : %s\n", formatLevelMeterForStatus(vs, vs.LastLevel))
		if statsErr == nil {
			fmt.Fprintf(&b, "  Speech UDP   : tx=%d pkts (%d B, %s) | rx=%d pkts (%d B, %s)\n",
				stats.Local.PacketsSentSpeech, stats.Local.BytesSentSpeech, formatBytesPerSec(stats.Local.BandwidthSent1sSpeech),
				stats.Local.PacketsRecvSpeech, stats.Local.BytesRecvSpeech, formatBytesPerSec(stats.Local.BandwidthRecv1sSpeech))
		}
		fmt.Fprintf(&b, "  RX Pipeline  : decoders=%d talkers=%d played=%d lost=%d fec=%d plc=%d err=%d",
			vs.VoiceRX.ActiveDecoders, vs.VoiceRX.ActiveTalkers,
			vs.VoiceRX.PacketsPlayed, vs.VoiceRX.PacketsLost,
			vs.VoiceRX.FECRecovered, vs.VoiceRX.PLCCount, vs.VoiceRX.DecodeErrors)
		return b.String(), nil

	case "start":
		vs, err := app.Voice.Start(ctx, service.StartVoiceReq{})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Voice started (inHW=%v %q, outHW=%v %q)",
			vs.InputHardware, emptyOr(vs.InputDevice.Name, "none"),
			vs.OutputHardware, emptyOr(vs.OutputDevice.Name, "none")), nil

	case "stop":
		if state != nil {
			state.cancelTimers()
		}
		if _, err := app.Voice.Stop(ctx, service.StopVoiceReq{}); err != nil {
			return "", err
		}
		return "Voice stopped (hardware reported disabled)", nil

	case "log":
		cur := state != nil && state.isVoiceLogEnabled()
		next, err := parseOnOff(arg, cur)
		if err != nil {
			return "", err
		}
		if state != nil {
			state.setVoiceLogEnabled(next)
		}
		return fmt.Sprintf("Voice talking logs=%v", next), nil

	case "ns", "denoise", "rnnoise":
		return handleVoiceNSCommand(ctx, app, arg)

	case "gain", "ingain":
		return handleVoiceGainCommand(ctx, app, arg)

	case "dsp", "agc":
		enabled, err := parseOptionalOnOff(arg)
		if err != nil {
			return "", fmt.Errorf("usage: /voice dsp [on|off]")
		}
		vs, err := app.Voice.SetSpeechDSP(ctx, service.SetSpeechDSPReq{Enabled: enabled})
		if err != nil {
			return "", err
		}
		if vs.SpeechDSPEnabled {
			return "Voice TX Speech DSP=on (upward/downward slow AGC toward -24 dBFS, saved)", nil
		}
		return "Voice TX Speech DSP=off (downward ceiling only when NS is active, saved)", nil

	case "meter":
		return handleVoiceMeterCommand(ctx, app, state, arg)

	default:
		return "", fmt.Errorf("usage: /voice [status | start | stop | log [on|off] | ns [off|low|medium|high|on] | gain [<dB>|reset] | dsp [on|off] | meter [on|off|<seconds>|once]]")
	}
}

func handleVoiceNSCommand(ctx context.Context, app *service.App, arg string) (string, error) {
	tok := strings.ToLower(strings.TrimSpace(arg))
	if tok == "" || tok == "status" {
		vs, err := app.Voice.GetStatus(ctx, service.GetVoiceStatusReq{})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Voice Noise Suppression (RNNoise)=%s (options: off | low | medium | high)", vs.NoiseSuppression), nil
	}
	vs, err := app.Voice.SetNoiseSuppression(ctx, service.SetNoiseSuppressionReq{Level: tok})
	if err != nil {
		return "", err
	}
	if vs.NoiseSuppression == service.NoiseSuppressionOff {
		return "Voice Noise Suppression (RNNoise)=off (raw microphone PCM, saved)", nil
	}
	return fmt.Sprintf("Voice Noise Suppression (RNNoise)=%s (80Hz HPF + neural denoiser + downward ceiling, saved)", vs.NoiseSuppression), nil
}

func handleVoiceGainCommand(ctx context.Context, app *service.App, arg string) (string, error) {
	tok := strings.ToLower(strings.TrimSpace(arg))
	if tok == "" || tok == "status" {
		vs, err := app.Voice.GetStatus(ctx, service.GetVoiceStatusReq{})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Voice TX InputGain=%+.1f dB (range: -24..+24 dB; usage: /voice gain <dB> | reset)", vs.InputGainDB), nil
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
	vs, err := app.Voice.SetInputGain(ctx, service.SetInputGainReq{GainDB: db})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Voice TX InputGain=%+.1f dB (saved)", vs.InputGainDB), nil
}

func handleVoiceMeterCommand(ctx context.Context, app *service.App, state *replState, arg string) (string, error) {
	tok := strings.TrimSpace(arg)
	vs, err := app.Voice.GetStatus(ctx, service.GetVoiceStatusReq{})
	if err != nil {
		return "", err
	}
	snap := formatLevelMeterForStatus(vs, vs.LastLevel)
	markerHint := fmt.Sprintf("'|' = VAD %.1f dBFS", vs.VADThresholdDB)
	if vs.VADMode == service.VADModeAuto {
		markerHint = fmt.Sprintf("auto sens=%.2f, '|' = dynamic SNR floor", vs.VADSensitivity)
	}

	switch strings.ToLower(tok) {
	case "once", "snap", "snapshot":
		return snap, nil
	case "off", "stop", "0", "false", "no":
		if state != nil {
			state.setMeterActive(false)
		}
		return "Voice meter=off", nil
	case "on", "start", "1", "true", "yes":
		if state != nil {
			state.setMeterActive(true)
		}
		return fmt.Sprintf("Voice meter=on (live refresh; press Enter or /voice meter off to stop; %s)\n%s", markerHint, snap), nil
	case "":
		if state != nil && state.isMeterActive() {
			state.setMeterActive(false)
			return "Voice meter=off", nil
		}
		if state != nil {
			state.setMeterActive(true)
		}
		return fmt.Sprintf("Voice meter=on (live refresh; press Enter or /voice meter off to stop; %s)\n%s", markerHint, snap), nil
	default:
		if secs, err := strconv.ParseFloat(tok, 64); err == nil && secs > 0 && secs <= 300 {
			if state != nil {
				state.startTimedMeter(time.Duration(secs * float64(time.Second)))
			}
			return fmt.Sprintf("Voice meter=on for %.1fs (press Enter or /voice meter off to stop; %s)\n%s", secs, markerHint, snap), nil
		}
		return "", fmt.Errorf("usage: /voice meter [on | off | <seconds> | once]")
	}
}

func handleVADCommand(ctx context.Context, app *service.App, rest string) (string, error) {
	args := splitArgs(rest)
	vs, err := app.Voice.GetStatus(ctx, service.GetVoiceStatusReq{})
	if err != nil {
		return "", err
	}
	if len(args) == 0 || strings.EqualFold(args[0], "status") {
		if vs.VADMode == service.VADModeAuto {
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
		req := service.SetVADReq{Mode: service.VADModeAuto}
		if len(args) >= 2 {
			v, err := parseSensitivity(args[1])
			if err != nil {
				return "", err
			}
			req.Sensitivity = &v
		}
		if len(args) == 3 {
			h, err := parseHangover(args[2])
			if err != nil {
				return "", err
			}
			req.HangoverMs = &h
		}
		updated, err := app.Voice.SetVAD(ctx, req)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("VAD mode=auto (sensitivity=%.2f, hangover=%d ms)", updated.VADSensitivity, updated.VADHangoverMs), nil

	case "manual", "gate":
		if len(args) < 2 || len(args) > 3 {
			return "", fmt.Errorf("usage: /vad manual <thresholdDB (-120..0)> [hangoverMs (0..5000)]")
		}
		thresh, err := strconv.ParseFloat(args[1], 64)
		if err != nil || math.IsNaN(thresh) || math.IsInf(thresh, 0) || thresh < -120 || thresh > 0 {
			return "", fmt.Errorf("invalid thresholdDB %q (want -120..0)", args[1])
		}
		req := service.SetVADReq{Mode: service.VADModeManual, ThresholdDB: &thresh}
		if len(args) == 3 {
			h, err := parseHangover(args[2])
			if err != nil {
				return "", err
			}
			req.HangoverMs = &h
		}
		updated, err := app.Voice.SetVAD(ctx, req)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("VAD mode=manual (threshold=%.1f dBFS, hangover=%d ms)", updated.VADThresholdDB, updated.VADHangoverMs), nil

	default:
		if len(args) > 2 {
			return "", fmt.Errorf("usage: /vad [auto [sens 0..1] [hangMs] | manual <dB> [hangMs] | <dB> [hangMs]]")
		}
		thresh, err := strconv.ParseFloat(args[0], 64)
		if err != nil || math.IsNaN(thresh) || math.IsInf(thresh, 0) || thresh < -120 || thresh > 0 {
			return "", fmt.Errorf("invalid thresholdDB %q (want -120..0, or use /vad auto)", args[0])
		}
		req := service.SetVADReq{Mode: service.VADModeManual, ThresholdDB: &thresh}
		if len(args) == 2 {
			h, err := parseHangover(args[1])
			if err != nil {
				return "", err
			}
			req.HangoverMs = &h
		}
		updated, err := app.Voice.SetVAD(ctx, req)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("VAD mode=manual (threshold=%.1f dBFS, hangover=%d ms)", updated.VADThresholdDB, updated.VADHangoverMs), nil
	}
}

func formatLevelMeterForStatus(vs service.VoiceStatusDTO, lvl service.AudioLevelDTO) string {
	if vs.VADMode == service.VADModeAuto {
		nf := lvl.NoiseFloorDB
		if nf == 0 {
			nf = vs.NoiseFloorDB
		}
		if nf == 0 {
			nf = -65.0
		}
		dynThr := lvl.DynamicThresholdDB
		if dynThr == 0 {
			dynThr = vs.DynamicThresholdDB
		}
		return formatAutoLevelMeter(lvl.RMSDB, nf, dynThr, lvl.SpeechProb, lvl.Active, lvl.Whispering)
	}
	return formatLevelMeterWithThreshold(lvl.RMSDB, lvl.PeakDB, vs.VADThresholdDB, lvl.Active, lvl.Whispering)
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

func handlePTTCommand(ctx context.Context, app *service.App, state *replState, rest string) (string, error) {
	tok := strings.TrimSpace(rest)

	var curActive bool
	if state != nil {
		state.mu.Lock()
		if state.pttTimer != nil {
			state.pttTimer.Stop()
			state.pttTimer = nil
		}
		curActive = state.pttActive
		state.mu.Unlock()
	}

	if tok != "" {
		if secs, err := strconv.ParseFloat(tok, 64); err == nil && secs > 0 && secs <= 300 {
			vs, err := app.Voice.SetPTT(ctx, service.SetPTTReq{Active: true})
			if err != nil {
				return "", err
			}
			dur := time.Duration(secs * float64(time.Second))
			if state != nil {
				state.mu.Lock()
				state.pttActive = true
				state.pttTimer = time.AfterFunc(dur, func() {
					_, _ = app.Voice.SetPTT(context.Background(), service.SetPTTReq{Active: false})
					state.mu.Lock()
					state.pttActive = false
					state.pttTimer = nil
					state.mu.Unlock()
				})
				state.mu.Unlock()
			}
			return fmt.Sprintf("PTT=on for %.1fs%s", secs, pttModeHint(vs)), nil
		}
	}

	next, err := parseOnOff(tok, curActive)
	if err != nil {
		return "", fmt.Errorf("usage: /ptt [on|off|<seconds>]")
	}
	vs, err := app.Voice.SetPTT(ctx, service.SetPTTReq{Active: next})
	if err != nil {
		return "", err
	}
	if state != nil {
		state.mu.Lock()
		state.pttActive = next
		state.mu.Unlock()
	}
	if next {
		return fmt.Sprintf("PTT=on%s", pttModeHint(vs)), nil
	}
	return "PTT=off", nil
}

func pttModeHint(vs service.VoiceStatusDTO) string {
	if vs.CaptureMode != service.CaptureModePTT {
		return fmt.Sprintf(" (note: capture mode is %q; run /mode ptt to transmit via PTT)", vs.CaptureMode)
	}
	return ""
}

func handleVolumeCommand(ctx context.Context, app *service.App, rest string) (string, error) {
	args := splitArgs(rest)
	if len(args) == 0 {
		vs, err := app.Voice.GetStatus(ctx, service.GetVoiceStatusReq{})
		if err != nil {
			return "", err
		}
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
		vs, err := app.Voice.SetMasterVolume(ctx, service.SetMasterVolumeReq{Volume: v})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("MasterVolume=%.2f", vs.MasterVolume), nil

	case "user":
		if len(args) != 3 {
			return "", fmt.Errorf("usage: /vol user <clid|nick|uid> <0.0..4.0>")
		}
		v, err := parseVolumeArg(args[2])
		if err != nil {
			return "", err
		}
		req := service.SetUserVolumeReq{Volume: v}
		if id, perr := strconv.ParseUint(args[1], 10, 16); perr == nil {
			req.ClientID = uint16(id)
		} else {
			req.ClientName = args[1]
		}
		resp, err := app.Voice.SetUserVolume(ctx, req)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("UserVolume %s (uid=%s) = %.2f", resp.Label, resp.UID, resp.Volume), nil

	case "reset", "delete", "rm":
		if len(args) != 2 {
			return "", fmt.Errorf("usage: /vol reset <clid|nick|uid>")
		}
		req := service.DeleteUserVolumeReq{}
		if id, perr := strconv.ParseUint(args[1], 10, 16); perr == nil {
			req.ClientID = uint16(id)
		} else {
			req.ClientName = args[1]
		}
		resp, err := app.Voice.DeleteUserVolume(ctx, req)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("UserVolume reset to 1.00 for %s (uid=%s)", resp.Label, resp.UID), nil

	default:
		if len(args) == 1 {
			if v, err := parseVolumeArg(args[0]); err == nil {
				vs, err := app.Voice.SetMasterVolume(ctx, service.SetMasterVolumeReq{Volume: v})
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("MasterVolume=%.2f", vs.MasterVolume), nil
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

func handleWhisperCommand(ctx context.Context, app *service.App, state *replState, rest string) (string, error) {
	args := splitArgs(rest)
	if len(args) == 0 || strings.EqualFold(args[0], "status") {
		vs, err := app.Voice.GetStatus(ctx, service.GetVoiceStatusReq{})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Whisper active=%v | target=%s", vs.WhisperActive, formatWhisperTarget(vs.WhisperTarget)), nil
	}

	cancelWhisperTimer := func() {
		if state != nil {
			state.mu.Lock()
			if state.whisperTimer != nil {
				state.whisperTimer.Stop()
				state.whisperTimer = nil
			}
			state.mu.Unlock()
		}
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "client", "clients", "user", "users":
		if len(args) < 2 {
			return "", fmt.Errorf("usage: /whisper client <clid|nick> [clid|nick ...]")
		}
		req := service.SetWhisperTargetReq{Target: service.WhisperTargetDTO{GroupMode: false}}
		for _, tok := range args[1:] {
			if id, perr := strconv.ParseUint(tok, 10, 16); perr == nil {
				req.Target.ClientIDs = append(req.Target.ClientIDs, uint16(id))
			} else {
				req.ClientNames = append(req.ClientNames, tok)
			}
		}
		vs, err := app.Voice.SetWhisperTarget(ctx, req)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Whisper target set (NP=0 clients): %s (use /whisper on or /whisper <seconds>)", formatWhisperTarget(vs.WhisperTarget)), nil

	case "channel", "channels", "ch":
		if len(args) < 2 {
			return "", fmt.Errorf("usage: /whisper channel <cid|name> [cid|name ...]")
		}
		req := service.SetWhisperTargetReq{Target: service.WhisperTargetDTO{GroupMode: false}}
		for _, tok := range args[1:] {
			if id, perr := strconv.ParseUint(tok, 10, 64); perr == nil {
				req.Target.ChannelIDs = append(req.Target.ChannelIDs, id)
			} else {
				req.ChannelNames = append(req.ChannelNames, tok)
			}
		}
		vs, err := app.Voice.SetWhisperTarget(ctx, req)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Whisper target set (NP=0 channels): %s (use /whisper on or /whisper <seconds>)", formatWhisperTarget(vs.WhisperTarget)), nil

	case "group":
		if len(args) < 3 || len(args) > 4 {
			return "", fmt.Errorf("usage: /whisper group <servergroup|channelgroup|cc|all> <all|current|parent|allparent|family|complete|sub> [targetId]")
		}
		var targetID uint64
		if len(args) == 4 {
			v, err := strconv.ParseUint(args[3], 10, 64)
			if err != nil {
				return "", fmt.Errorf("invalid group targetId %q: %w", args[3], err)
			}
			targetID = v
		}
		vs, err := app.Voice.SetWhisperTarget(ctx, service.SetWhisperTargetReq{
			Target: service.WhisperTargetDTO{
				GroupMode:   true,
				GroupType:   args[1],
				GroupTarget: args[2],
				TargetID:    targetID,
			},
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Whisper target set (NP=1 group): %s (use /whisper on or /whisper <seconds>)", formatWhisperTarget(vs.WhisperTarget)), nil

	case "on", "start":
		cancelWhisperTimer()
		vs, err := app.Voice.SetWhisperActive(ctx, service.SetWhisperActiveReq{Active: true})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Whisper=on (%s)", formatWhisperTarget(vs.WhisperTarget)), nil

	case "off", "stop":
		cancelWhisperTimer()
		_, _ = app.Voice.SetWhisperActive(ctx, service.SetWhisperActiveReq{Active: false})
		return "Whisper=off", nil

	case "clear", "reset":
		cancelWhisperTimer()
		if _, err := app.Voice.ClearWhisper(ctx, service.ClearWhisperReq{}); err != nil {
			return "", err
		}
		return "Whisper target cleared", nil

	default:
		if secs, err := strconv.ParseFloat(args[0], 64); err == nil && secs > 0 && secs <= 300 {
			cancelWhisperTimer()
			vs, err := app.Voice.SetWhisperActive(ctx, service.SetWhisperActiveReq{Active: true})
			if err != nil {
				return "", err
			}
			dur := time.Duration(secs * float64(time.Second))
			if state != nil {
				state.mu.Lock()
				state.whisperTimer = time.AfterFunc(dur, func() {
					_, _ = app.Voice.SetWhisperActive(context.Background(), service.SetWhisperActiveReq{Active: false})
					state.mu.Lock()
					state.whisperTimer = nil
					state.mu.Unlock()
				})
				state.mu.Unlock()
			}
			return fmt.Sprintf("Whisper=on for %.1fs (%s)", secs, formatWhisperTarget(vs.WhisperTarget)), nil
		}
		return "", fmt.Errorf("usage: /whisper <client ... | channel ... | group ... | on | off | <seconds> | clear | status>")
	}
}

func formatWhisperTarget(t *service.WhisperTargetDTO) string {
	if t == nil {
		return "(none)"
	}
	if t.GroupMode {
		return fmt.Sprintf("group(type=%s, target=%s, id=%d)", t.GroupType, t.GroupTarget, t.TargetID)
	}
	var parts []string
	if len(t.ChannelIDs) > 0 {
		chParts := make([]string, len(t.ChannelIDs))
		for i, id := range t.ChannelIDs {
			chParts[i] = fmt.Sprintf("#%d", id)
		}
		parts = append(parts, "channels=["+strings.Join(chParts, ",")+"]")
	}
	if len(t.ClientIDs) > 0 {
		clParts := make([]string, len(t.ClientIDs))
		for i, id := range t.ClientIDs {
			clParts[i] = fmt.Sprintf("%d", id)
		}
		parts = append(parts, "clients=["+strings.Join(clParts, ",")+"]")
	}
	if len(parts) == 0 {
		return "(empty)"
	}
	return strings.Join(parts, " ")
}
