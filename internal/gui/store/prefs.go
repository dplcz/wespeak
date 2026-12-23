package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"ts3client/internal/gui/theme"
)

const (
	prefsFileName           = "gui_prefs.json"
	currentPrefsVersion     = 2
	DefaultChatHistoryLimit = 20
	MaxChatHistoryLimit     = 200
)

// GUIPrefs stores UI-only preferences separate from core storage.Settings.
type GUIPrefs struct {
	PrefsVersion         int        `json:"prefsVersion"`
	ThemeMode            theme.Mode `json:"themeMode"`
	MinimizeToTray       bool       `json:"minimizeToTray"`
	EnableSoundEffects   bool       `json:"enableSoundEffects"`
	SoundEffectsVolume   float64    `json:"soundEffectsVolume"`
	NotifyPoke           bool       `json:"notifyPoke"`
	NotifyPrivateMessage bool       `json:"notifyPrivateMessage"`
	ChatHistoryLimit     int        `json:"chatHistoryLimit"`
	WindowWidth          int        `json:"windowWidth"`
	WindowHeight         int        `json:"windowHeight"`
	LeftSplitWidth       float32    `json:"leftSplitWidth"`
	RightInspectorWidth  float32    `json:"rightInspectorWidth"`
	InspectorOpen        bool       `json:"inspectorOpen"`

	LastQuickAddress     string `json:"lastQuickAddress,omitempty"`
	LastQuickNickname    string `json:"lastQuickNickname,omitempty"`
	LastQuickIdentityID  string `json:"lastQuickIdentityId,omitempty"`
	AutoSubscribeOnQuick bool   `json:"autoSubscribeOnQuick"`
	AutoReconnectOnQuick bool   `json:"autoReconnectOnQuick"`

	ShowWindowHotkey   string `json:"showWindowHotkey,omitempty"`
	ToggleAwayHotkey   string `json:"toggleAwayHotkey,omitempty"`
	UpdateMirrorPrefix string `json:"updateMirrorPrefix,omitempty"`
}

// DefaultGUIPrefs returns the Calm Studio Dark-First defaults.
func DefaultGUIPrefs() GUIPrefs {
	return GUIPrefs{
		PrefsVersion:         currentPrefsVersion,
		ThemeMode:            theme.ModeDark,
		MinimizeToTray:       false,
		EnableSoundEffects:   true,
		SoundEffectsVolume:   0.80,
		NotifyPoke:           true,
		NotifyPrivateMessage: true,
		ChatHistoryLimit:     DefaultChatHistoryLimit,
		WindowWidth:          1200,
		WindowHeight:         760,
		LeftSplitWidth:       284,
		RightInspectorWidth:  296,
		InspectorOpen:        true,
		AutoSubscribeOnQuick: true,
		AutoReconnectOnQuick: true,
		ShowWindowHotkey:     "",
		ToggleAwayHotkey:     "",
		UpdateMirrorPrefix:   "",
	}
}

// LoadGUIPrefs loads gui_prefs.json from configDir, falling back to defaults.
func LoadGUIPrefs(configDir string) GUIPrefs {
	def := DefaultGUIPrefs()
	if configDir == "" {
		return def
	}
	raw, err := os.ReadFile(filepath.Join(configDir, prefsFileName))
	if err != nil {
		return def
	}
	p := def
	p.PrefsVersion = 0
	if err := json.Unmarshal(raw, &p); err != nil {
		return def
	}
	// Migrate legacy v0/v1 preferences that inherited MinimizeToTray=true by default so closing
	// the main window cleanly disconnects & exits unless the user explicitly opts into tray mode.
	if p.PrefsVersion < currentPrefsVersion {
		p.MinimizeToTray = false
		p.EnableSoundEffects = true
		if p.SoundEffectsVolume <= 0 {
			p.SoundEffectsVolume = def.SoundEffectsVolume
		}
		p.PrefsVersion = currentPrefsVersion
	}
	normalizePrefs(&p)
	return p
}

// SaveGUIPrefs atomically persists gui_prefs.json in configDir.
func SaveGUIPrefs(configDir string, p GUIPrefs) error {
	if configDir == "" {
		return nil
	}
	normalizePrefs(&p)
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	dst := filepath.Join(configDir, prefsFileName)
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func normalizePrefs(p *GUIPrefs) {
	if p.PrefsVersion < currentPrefsVersion {
		p.PrefsVersion = currentPrefsVersion
	}
	switch p.ThemeMode {
	case theme.ModeSystem, theme.ModeDark, theme.ModeLight:
	default:
		p.ThemeMode = theme.ModeDark
	}
	if p.SoundEffectsVolume < 0 {
		p.SoundEffectsVolume = 0
	} else if p.SoundEffectsVolume > 1.5 {
		p.SoundEffectsVolume = 1.5
	}
	if p.ChatHistoryLimit < 0 {
		p.ChatHistoryLimit = DefaultChatHistoryLimit
	} else if p.ChatHistoryLimit > MaxChatHistoryLimit {
		p.ChatHistoryLimit = MaxChatHistoryLimit
	}
	if p.WindowWidth < 860 {
		p.WindowWidth = 1200
	}
	if p.WindowHeight < 600 {
		p.WindowHeight = 760
	}
	if p.LeftSplitWidth < 220 || p.LeftSplitWidth > 420 {
		p.LeftSplitWidth = 284
	}
	if p.RightInspectorWidth < 240 || p.RightInspectorWidth > 420 {
		p.RightInspectorWidth = 296
	}
	p.UpdateMirrorPrefix = strings.TrimSpace(p.UpdateMirrorPrefix)
}
