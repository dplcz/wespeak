package sounds

import (
	"embed"

	"ts3client/internal/gui/sounds/packed"
)

//go:embed assets/*.wav.z
var assetsFS embed.FS

// Cue identifies an embedded official TeamSpeak 3 notification sound effect.
type Cue string

const (
	CueConnected                      Cue = "connected.wav"
	CueDisconnected                   Cue = "disconnected.wav"
	CueConnectionLost                 Cue = "connection_lost.wav"
	CueUserConnectedCurrentChannel    Cue = "neutral_connection_connected_currentchannel.wav"
	CueUserDisconnectedCurrentChannel Cue = "neutral_connection_disconnected_currentchannel.wav"
	CueUserLostCurrentChannel         Cue = "neutral_connection_connectionlost_currentchannel.wav"
	CueUserJoinedChannel              Cue = "neutral_switched_tocurrentchannel.wav"
	CueUserLeftChannel                Cue = "neutral_switched_awayfromcurrentchannel.wav"
	CueUserMovedToChannel             Cue = "neutral_moved_tocurrentchannel.wav"
	CueUserMovedFromChannel           Cue = "neutral_moved_awayfromcurrentchannel.wav"
	CueSelfSwitchedChannel            Cue = "channel_switched.wav"
	CueSelfMoved                      Cue = "you_were_moved.wav"
	CueSelfKickedChannel              Cue = "you_kicked_channel.wav"
	CueSelfKickedServer               Cue = "you_kicked_server.wav"
	CueMicMuted                       Cue = "mic_muted.wav"
	CueMicActivated                   Cue = "mic_activated.wav"
	CueSoundMuted                     Cue = "sound_muted.wav"
	CueSoundResumed                   Cue = "sound_resumed.wav"
	CueAwayActivated                  Cue = "away_activated.wav"
	CueAwayDeactivated                Cue = "away_deactivated.wav"
	CueMicClickOn                     Cue = "mic_click_on.wav"
	CueMicClickOff                    Cue = "mic_click_off.wav"
	CueChatInbound                    Cue = "chat_message_inbound.wav"
	CueChatOutbound                   Cue = "chat_message_outbound.wav"
	CuePoke                           Cue = "you_were_poked.wav"
	CueWhisperNotify                  Cue = "whisper_notify.wav"
	CueTalkPowerGranted               Cue = "talkpower_granted.wav"
	CueTalkPowerRevoked               Cue = "talkpower_revoked.wav"
	CueError                          Cue = "error.wav"
)

// AllCues returns every embedded notification cue for validation and testing.
func AllCues() []Cue {
	return []Cue{
		CueConnected,
		CueDisconnected,
		CueConnectionLost,
		CueUserConnectedCurrentChannel,
		CueUserDisconnectedCurrentChannel,
		CueUserLostCurrentChannel,
		CueUserJoinedChannel,
		CueUserLeftChannel,
		CueUserMovedToChannel,
		CueUserMovedFromChannel,
		CueSelfSwitchedChannel,
		CueSelfMoved,
		CueSelfKickedChannel,
		CueSelfKickedServer,
		CueMicMuted,
		CueMicActivated,
		CueSoundMuted,
		CueSoundResumed,
		CueAwayActivated,
		CueAwayDeactivated,
		CueMicClickOn,
		CueMicClickOff,
		CueChatInbound,
		CueChatOutbound,
		CuePoke,
		CueWhisperNotify,
		CueTalkPowerGranted,
		CueTalkPowerRevoked,
		CueError,
	}
}

// Load restores a WAV on a player cache miss, off the UI thread.
func Load(name string) ([]byte, error) {
	f, err := assetsFS.Open("assets/" + name + ".z")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return packed.Decode(f)
}

// Bytes returns the original PCM WAV bytes or nil for an unknown cue.
// Playback should use CueName so a cached cue does not need decoding again.
func Bytes(cue Cue) []byte {
	wav, _ := Load(string(cue))
	return wav
}
