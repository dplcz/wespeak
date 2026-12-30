package storage

import (
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// CaptureMode selects how microphone transmission is triggered.
type CaptureMode string

const (
	CaptureModeVAD        CaptureMode = "vad"
	CaptureModePTT        CaptureMode = "ptt"
	CaptureModeContinuous CaptureMode = "continuous"
)

// VADMode selects how Voice Activity Detection determines when speech is active.
type VADMode string

const (
	// VADModeAuto combines Opus's neural SpeechDetector with adaptive noise-floor SNR tracking
	// (matching TeamSpeak 3's Automatic / Hybrid VAD so distant quiet microphones trigger naturally).
	VADModeAuto VADMode = "auto"
	// VADModeManual triggers strictly on a fixed absolute dBFS threshold (classic Volume Gate).
	VADModeManual VADMode = "manual"
)

// NoiseSuppressionLevel controls the pure-Go RNNoise neural noise suppressor strength on OpusVoice channels.
type NoiseSuppressionLevel string

const (
	NoiseSuppressionOff    NoiseSuppressionLevel = "off"
	NoiseSuppressionLow    NoiseSuppressionLevel = "low"
	NoiseSuppressionMedium NoiseSuppressionLevel = "medium"
	NoiseSuppressionHigh   NoiseSuppressionLevel = "high"
)

// AudioSettings stores input/output device preferences, capture/VAD parameters, and volume memory.
type AudioSettings struct {
	InputDevice      string                `json:"input_device,omitempty"`
	OutputDevice     string                `json:"output_device,omitempty"`
	CaptureMode      CaptureMode           `json:"capture_mode"`
	VADMode          VADMode               `json:"vad_mode"`
	VADSensitivity   float64               `json:"vad_sensitivity"`
	VADThresholdDB   float64               `json:"vad_threshold_db"`
	VADHangoverMs    int                   `json:"vad_hangover_ms"`
	NoiseSuppression NoiseSuppressionLevel `json:"noise_suppression"`
	InputGainDB      float64               `json:"input_gain_db"`
	SpeechDSPEnabled bool                  `json:"speech_dsp_enabled"`
	EchoCancellation bool                  `json:"echo_cancellation"`
	MasterVolume     float64               `json:"master_volume"`
	UserVolumes      map[string]float64    `json:"user_volumes,omitempty"`
}

// HotkeySettings stores keybinding names for push-to-talk, mute toggles, whisper, and custom actions.
type HotkeySettings struct {
	PushToTalk       string            `json:"push_to_talk,omitempty"`
	ToggleInputMute  string            `json:"toggle_input_mute,omitempty"`
	ToggleOutputMute string            `json:"toggle_output_mute,omitempty"`
	Whisper          string            `json:"whisper,omitempty"`
	Custom           map[string]string `json:"custom,omitempty"`
}

// LoggingSettings stores local logging verbosity and optional file output preferences.
type LoggingSettings struct {
	Level        string `json:"level"`
	DebugPackets bool   `json:"debug_packets"`
	FilePath     string `json:"file_path,omitempty"`
}

// BluetoothAudioSettings stores preferences for hosting a local Bluetooth A2DP Sink
// receiver so paired phones can stream media audio through the PC's headphones.
type BluetoothAudioSettings struct {
	LastDeviceID   string `json:"last_device_id,omitempty"`
	LastDeviceName string `json:"last_device_name,omitempty"`
	AutoConnect    bool   `json:"auto_connect,omitempty"`
	AutoWakeRoute  bool   `json:"auto_wake_route"`
	WakeRouteMode  string `json:"wake_route_mode,omitempty"`
	WakeDelayMs    int    `json:"wake_delay_ms,omitempty"`
}

// VLANSettings stores local preferences for the experimental channel VLAN feature.
// Nothing here is persisted to the TS3 server; risk acceptance and auto-enable default to false.
type VLANSettings struct {
	AcceptedRisk            bool   `json:"accepted_risk,omitempty"`
	AutoEnableOnVLANChannel bool   `json:"auto_enable_on_vlan_channel,omitempty"`
	AllowJumbo              bool   `json:"allow_jumbo,omitempty"`
	BroadcastPorts          string `json:"broadcast_ports,omitempty"`
	WintunPath              string `json:"wintun_path,omitempty"`
	WintunSHA256            string `json:"wintun_sha256,omitempty"`
	AllowUnsignedWintun     bool   `json:"allow_unsigned_wintun,omitempty"`
	P2PAcceptedPrivacyRisk  bool   `json:"p2p_accepted_privacy_risk,omitempty"`
	P2PEnabled              bool   `json:"p2p_enabled,omitempty"`
	P2PEnableSTUN           bool   `json:"p2p_enable_stun"`
	P2PEnableUPnP           bool   `json:"p2p_enable_upnp"`
	P2PCustomSTUNServers    string `json:"p2p_custom_stun_servers,omitempty"`
}

// ScreenShareSettings stores minimal persisted preferences for FEAT-030 screen sharing.
type ScreenShareSettings struct {
	DefaultPreset  string `json:"default_preset,omitempty"`
	DecodeMode     string `json:"decode_mode,omitempty"`
	HideCursor     bool   `json:"hide_cursor,omitempty"`
	OpenH264Path   string `json:"openh264_path,omitempty"`
	OpenH264SHA256 string `json:"openh264_sha256,omitempty"`
}

// Settings holds persisted application-wide preferences.
type Settings struct {
	SchemaVersion           int                    `json:"schema_version"`
	Audio                   AudioSettings          `json:"audio"`
	Hotkeys                 HotkeySettings         `json:"hotkeys"`
	Logging                 LoggingSettings        `json:"logging"`
	BluetoothAudio          BluetoothAudioSettings `json:"bluetooth_audio"`
	VLAN                    VLANSettings           `json:"vlan"`
	ScreenShare             ScreenShareSettings    `json:"screen_share"`
	DefaultMinSecurityLevel int                    `json:"default_min_security_level"`
}

// defaultNoiseSuppression prefers Android's hardware AEC/NS from VOICE_COMMUNICATION
// by default to avoid unnecessary CPU load and heating on mobile devices.
func defaultNoiseSuppression() NoiseSuppressionLevel {
	if runtime.GOOS == "android" {
		return NoiseSuppressionOff
	}
	return NoiseSuppressionMedium
}

// DefaultSettings returns a fresh Settings populated with recommended defaults.
func DefaultSettings() Settings {
	return Settings{
		SchemaVersion: CurrentSchemaVersion,
		Audio: AudioSettings{
			CaptureMode:      CaptureModeVAD,
			VADMode:          VADModeAuto,
			VADSensitivity:   0.5,
			VADThresholdDB:   -45.0,
			VADHangoverMs:    500,
			NoiseSuppression: defaultNoiseSuppression(),
			InputGainDB:      0.0,
			SpeechDSPEnabled: false,
			EchoCancellation: false,
			MasterVolume:     1.0,
			UserVolumes:      map[string]float64{},
		},
		Hotkeys: HotkeySettings{
			Custom: map[string]string{},
		},
		Logging: LoggingSettings{
			Level:        "info",
			DebugPackets: false,
		},
		BluetoothAudio: BluetoothAudioSettings{
			AutoWakeRoute: true,
			WakeRouteMode: "session",
			WakeDelayMs:   250,
		},
		VLAN: VLANSettings{
			P2PEnableSTUN: true,
			P2PEnableUPnP: true,
		},
		ScreenShare: ScreenShareSettings{
			DefaultPreset: "medium",
			DecodeMode:    "auto",
		},
		DefaultMinSecurityLevel: DefaultMinSecurityLevel,
	}
}

// Clone returns a deep copy of Settings so callers cannot mutate shared maps accidentally.
func (s Settings) Clone() Settings {
	cp := s
	cp.Audio.UserVolumes = make(map[string]float64, len(s.Audio.UserVolumes))
	maps.Copy(cp.Audio.UserVolumes, s.Audio.UserVolumes)
	cp.Hotkeys.Custom = make(map[string]string, len(s.Hotkeys.Custom))
	maps.Copy(cp.Hotkeys.Custom, s.Hotkeys.Custom)
	return cp
}

// Validate normalizes and checks all Settings fields.
func (s *Settings) Validate() error {
	if s.SchemaVersion == 0 {
		s.SchemaVersion = CurrentSchemaVersion
	}

	s.Audio.CaptureMode = CaptureMode(strings.ToLower(strings.TrimSpace(string(s.Audio.CaptureMode))))
	switch s.Audio.CaptureMode {
	case CaptureModeVAD, CaptureModePTT, CaptureModeContinuous:
	default:
		return fmt.Errorf("%w: unsupported capture_mode %q (want vad|ptt|continuous)", ErrInvalidArgument, s.Audio.CaptureMode)
	}

	s.Audio.VADMode = VADMode(strings.ToLower(strings.TrimSpace(string(s.Audio.VADMode))))
	if s.Audio.VADMode == "" {
		s.Audio.VADMode = VADModeAuto
	}
	switch s.Audio.VADMode {
	case VADModeAuto, VADModeManual:
	default:
		return fmt.Errorf("%w: unsupported vad_mode %q (want auto|manual)", ErrInvalidArgument, s.Audio.VADMode)
	}
	if math.IsNaN(s.Audio.VADSensitivity) || math.IsInf(s.Audio.VADSensitivity, 0) || s.Audio.VADSensitivity < 0 || s.Audio.VADSensitivity > 1.0 {
		return fmt.Errorf("%w: vad_sensitivity %.2f out of range [0.0, 1.0]", ErrInvalidArgument, s.Audio.VADSensitivity)
	}

	if math.IsNaN(s.Audio.VADThresholdDB) || math.IsInf(s.Audio.VADThresholdDB, 0) || s.Audio.VADThresholdDB < -120 || s.Audio.VADThresholdDB > 0 {
		return fmt.Errorf("%w: vad_threshold_db %.2f out of range [-120, 0]", ErrInvalidArgument, s.Audio.VADThresholdDB)
	}
	if s.Audio.VADHangoverMs < 0 || s.Audio.VADHangoverMs > 5000 {
		return fmt.Errorf("%w: vad_hangover_ms %d out of range [0, 5000]", ErrInvalidArgument, s.Audio.VADHangoverMs)
	}
	s.Audio.NoiseSuppression = NoiseSuppressionLevel(strings.ToLower(strings.TrimSpace(string(s.Audio.NoiseSuppression))))
	if s.Audio.NoiseSuppression == "" {
		s.Audio.NoiseSuppression = defaultNoiseSuppression()
	}
	switch s.Audio.NoiseSuppression {
	case NoiseSuppressionOff, NoiseSuppressionLow, NoiseSuppressionMedium, NoiseSuppressionHigh:
	default:
		return fmt.Errorf("%w: unsupported noise_suppression %q (want off|low|medium|high)", ErrInvalidArgument, s.Audio.NoiseSuppression)
	}
	if math.IsNaN(s.Audio.InputGainDB) || math.IsInf(s.Audio.InputGainDB, 0) || s.Audio.InputGainDB < -24.0 || s.Audio.InputGainDB > 24.0 {
		return fmt.Errorf("%w: input_gain_db %.2f out of range [-24, 24]", ErrInvalidArgument, s.Audio.InputGainDB)
	}
	if err := validateVolume("master_volume", s.Audio.MasterVolume); err != nil {
		return err
	}
	if s.Audio.UserVolumes == nil {
		s.Audio.UserVolumes = map[string]float64{}
	}
	for uid, vol := range s.Audio.UserVolumes {
		if strings.TrimSpace(uid) == "" {
			return fmt.Errorf("%w: empty uid in user_volumes", ErrInvalidArgument)
		}
		if err := validateVolume("user_volumes["+uid+"]", vol); err != nil {
			return err
		}
	}

	if s.Hotkeys.Custom == nil {
		s.Hotkeys.Custom = map[string]string{}
	}

	s.Logging.Level = strings.ToLower(strings.TrimSpace(s.Logging.Level))
	switch s.Logging.Level {
	case "error", "warn", "info", "debug":
	default:
		return fmt.Errorf("%w: unsupported logging.level %q (want error|warn|info|debug)", ErrInvalidArgument, s.Logging.Level)
	}

	s.BluetoothAudio.LastDeviceID = strings.TrimSpace(s.BluetoothAudio.LastDeviceID)
	s.BluetoothAudio.LastDeviceName = strings.TrimSpace(s.BluetoothAudio.LastDeviceName)
	s.BluetoothAudio.WakeRouteMode = strings.ToLower(strings.TrimSpace(s.BluetoothAudio.WakeRouteMode))
	if s.BluetoothAudio.WakeRouteMode == "" {
		s.BluetoothAudio.WakeRouteMode = "session"
	}
	switch s.BluetoothAudio.WakeRouteMode {
	case "session", "global", "none":
	default:
		return fmt.Errorf("%w: unsupported bluetooth_audio.wake_route_mode %q (want session|global|none)", ErrInvalidArgument, s.BluetoothAudio.WakeRouteMode)
	}
	if s.BluetoothAudio.WakeDelayMs == 0 {
		s.BluetoothAudio.WakeDelayMs = 250
	}
	if s.BluetoothAudio.WakeDelayMs < 0 || s.BluetoothAudio.WakeDelayMs > 5000 {
		return fmt.Errorf("%w: bluetooth_audio.wake_delay_ms %d out of range [0, 5000]", ErrInvalidArgument, s.BluetoothAudio.WakeDelayMs)
	}

	s.VLAN.BroadcastPorts = strings.TrimSpace(s.VLAN.BroadcastPorts)
	if s.VLAN.BroadcastPorts != "" {
		for _, raw := range strings.Split(s.VLAN.BroadcastPorts, ",") {
			tok := strings.TrimSpace(raw)
			if tok == "" {
				continue
			}
			n, err := strconv.Atoi(tok)
			if err != nil || n < 1 || n > 65535 {
				return fmt.Errorf("%w: invalid vlan.broadcast_ports entry %q (want 1..65535)", ErrInvalidArgument, tok)
			}
		}
	}
	s.VLAN.WintunPath = strings.TrimSpace(s.VLAN.WintunPath)
	s.VLAN.WintunSHA256 = strings.TrimSpace(s.VLAN.WintunSHA256)
	if s.VLAN.WintunSHA256 != "" {
		norm := strings.ToLower(strings.TrimPrefix(s.VLAN.WintunSHA256, "sha256:"))
		norm = strings.ReplaceAll(norm, " ", "")
		norm = strings.ReplaceAll(norm, "-", "")
		if len(norm) != 64 {
			return fmt.Errorf("%w: vlan.wintun_sha256 must be 64 hex chars", ErrInvalidArgument)
		}
		if _, err := hex.DecodeString(norm); err != nil {
			return fmt.Errorf("%w: invalid vlan.wintun_sha256 hex: %v", ErrInvalidArgument, err)
		}
		s.VLAN.WintunSHA256 = norm
	}
	s.VLAN.P2PCustomSTUNServers = strings.TrimSpace(s.VLAN.P2PCustomSTUNServers)
	if s.VLAN.P2PCustomSTUNServers != "" {
		for _, raw := range strings.Split(s.VLAN.P2PCustomSTUNServers, ",") {
			tok := strings.TrimSpace(raw)
			if tok == "" {
				continue
			}
			host, portStr, err := net.SplitHostPort(tok)
			if err != nil || strings.TrimSpace(host) == "" {
				return fmt.Errorf("%w: invalid vlan.p2p_custom_stun_servers entry %q (want host:port)", ErrInvalidArgument, tok)
			}
			port, err := strconv.Atoi(portStr)
			if err != nil || port < 1 || port > 65535 {
				return fmt.Errorf("%w: invalid port in vlan.p2p_custom_stun_servers entry %q", ErrInvalidArgument, tok)
			}
		}
	}

	s.ScreenShare.DefaultPreset = strings.ToLower(strings.TrimSpace(s.ScreenShare.DefaultPreset))
	switch s.ScreenShare.DefaultPreset {
	case "", "low", "medium", "high":
		if s.ScreenShare.DefaultPreset == "" {
			s.ScreenShare.DefaultPreset = "medium"
		}
	default:
		return fmt.Errorf("%w: unsupported screen_share.default_preset %q (want low|medium|high)", ErrInvalidArgument, s.ScreenShare.DefaultPreset)
	}
	s.ScreenShare.DecodeMode = strings.ToLower(strings.TrimSpace(s.ScreenShare.DecodeMode))
	switch s.ScreenShare.DecodeMode {
	case "", "auto", "hw", "sw":
		if s.ScreenShare.DecodeMode == "" {
			s.ScreenShare.DecodeMode = "auto"
		}
	default:
		return fmt.Errorf("%w: unsupported screen_share.decode_mode %q (want auto|hw|sw)", ErrInvalidArgument, s.ScreenShare.DecodeMode)
	}
	s.ScreenShare.OpenH264Path = strings.TrimSpace(s.ScreenShare.OpenH264Path)
	s.ScreenShare.OpenH264SHA256 = strings.TrimSpace(s.ScreenShare.OpenH264SHA256)

	if s.DefaultMinSecurityLevel < 0 || s.DefaultMinSecurityLevel > 64 {
		return fmt.Errorf("%w: default_min_security_level %d out of range [0, 64]", ErrInvalidArgument, s.DefaultMinSecurityLevel)
	}
	return nil
}

func validateVolume(name string, vol float64) error {
	if math.IsNaN(vol) || math.IsInf(vol, 0) || vol < 0 || vol > 4.0 {
		return fmt.Errorf("%w: %s %.2f out of range [0, 4.0]", ErrInvalidArgument, name, vol)
	}
	return nil
}

// SettingsStore manages application settings in settings.json with atomic writes.
type SettingsStore struct {
	mu   sync.RWMutex
	path string
}

func newSettingsStore(path string) *SettingsStore {
	return &SettingsStore{path: path}
}

func (s *SettingsStore) loadUnlocked() (Settings, error) {
	// Seed with defaults so missing fields from older schema versions get sane defaults.
	cfg := DefaultSettings()
	exists, err := readJSONFile(s.path, &cfg)
	if err != nil {
		return Settings{}, err
	}
	if !exists {
		return cfg, nil
	}
	if cfg.Audio.UserVolumes == nil {
		cfg.Audio.UserVolumes = map[string]float64{}
	}
	if cfg.Hotkeys.Custom == nil {
		cfg.Hotkeys.Custom = map[string]string{}
	}
	if err := cfg.Validate(); err != nil {
		return Settings{}, err
	}
	return cfg.Clone(), nil
}

// Load reads settings.json, returning DefaultSettings() if the file does not yet exist.
func (s *SettingsStore) Load() (Settings, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadUnlocked()
}

// Save validates and atomically writes cfg to settings.json (mode 0644).
func (s *SettingsStore) Save(cfg Settings) error {
	cp := cfg.Clone()
	cp.SchemaVersion = CurrentSchemaVersion
	if err := cp.Validate(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	return writeJSONAtomic(s.path, cp, settingsFilePerm)
}

// Update performs an atomic read-modify-write update of settings.json.
func (s *SettingsStore) Update(fn func(*Settings) error) (Settings, error) {
	if fn == nil {
		return Settings{}, fmt.Errorf("%w: update callback is nil", ErrInvalidArgument)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.loadUnlocked()
	if err != nil {
		return Settings{}, err
	}
	if err := fn(&cfg); err != nil {
		return Settings{}, err
	}
	cfg.SchemaVersion = CurrentSchemaVersion
	if err := cfg.Validate(); err != nil {
		return Settings{}, err
	}
	if err := writeJSONAtomic(s.path, cfg, settingsFilePerm); err != nil {
		return Settings{}, err
	}
	return cfg.Clone(), nil
}

// Reset overwrites settings.json with DefaultSettings().
func (s *SettingsStore) Reset() (Settings, error) {
	def := DefaultSettings()
	if err := s.Save(def); err != nil {
		return Settings{}, err
	}
	return def, nil
}

// SetUserVolume persists an individual volume multiplier (0.0..4.0) for a client UID.
func (s *SettingsStore) SetUserVolume(uid string, volume float64) (Settings, error) {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return Settings{}, fmt.Errorf("%w: uid is required", ErrInvalidArgument)
	}
	if err := validateVolume("volume", volume); err != nil {
		return Settings{}, err
	}
	return s.Update(func(cfg *Settings) error {
		cfg.Audio.UserVolumes[uid] = volume
		return nil
	})
}

// DeleteUserVolume removes a saved per-user volume override for a client UID.
func (s *SettingsStore) DeleteUserVolume(uid string) (Settings, error) {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return Settings{}, fmt.Errorf("%w: uid is required", ErrInvalidArgument)
	}
	return s.Update(func(cfg *Settings) error {
		delete(cfg.Audio.UserVolumes, uid)
		return nil
	})
}
