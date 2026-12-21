package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DefaultAppDataParentDirName is the official TeamSpeak folder under the OS AppData/UserConfigDir.
	DefaultAppDataParentDirName = "TeamSpeak"

	// DefaultAppDataDirName is the WeSpeak configuration folder placed inside
	// the official TeamSpeak AppData directory (e.g. %APPDATA%\TeamSpeak\WeSpeak on Windows).
	DefaultAppDataDirName = "WeSpeak"

	// EnvConfigDir matches the core TS3CLIENT_CONFIG_DIR environment override.
	EnvConfigDir = "TS3CLIENT_CONFIG_DIR"

	// launchConfigFileName stores the persisted startup arguments / custom data directory
	// inside the default AppData folder so subsequent double-click launches automatically
	// boot with the user-selected configuration folder.
	launchConfigFileName = "launcher.json"
)

// userConfigDirFn is overridden in unit tests for deterministic path resolution.
var userConfigDirFn = os.UserConfigDir

// LaunchConfig persists user-selected startup arguments (such as -config-dir) in the
// default AppData folder so launching the executable without explicit CLI flags still
// boots using the chosen configuration directory.
type LaunchConfig struct {
	ConfigDir string   `json:"configDir,omitempty"`
	Args      []string `json:"args,omitempty"`
}

// DefaultAppDataDir returns the default WeSpeak configuration folder inside the user's
// AppData / UserConfigDir (e.g. %APPDATA%\TeamSpeak\WeSpeak on Windows).
func DefaultAppDataDir() (string, error) {
	base, err := userConfigDirFn()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(filepath.Clean(base), DefaultAppDataParentDirName, DefaultAppDataDirName), nil
}

// LaunchConfigPath returns the fixed bootstrap launcher config file path in the default AppData folder.
func LaunchConfigPath() (string, error) {
	defDir, err := DefaultAppDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(defDir, launchConfigFileName), nil
}

// LoadLaunchConfig reads the persisted launch config from the default AppData folder.
// Missing or unreadable files return an empty LaunchConfig without error.
func LoadLaunchConfig() LaunchConfig {
	p, err := LaunchConfigPath()
	if err != nil {
		return LaunchConfig{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return LaunchConfig{}
	}
	var cfg LaunchConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return LaunchConfig{}
	}
	cfg.ConfigDir = strings.TrimSpace(cfg.ConfigDir)
	if cfg.ConfigDir == "" {
		cfg.ConfigDir = extractConfigDirFromArgs(cfg.Args)
	}
	if cfg.ConfigDir != "" {
		cfg.ConfigDir = filepath.Clean(cfg.ConfigDir)
	}
	return cfg
}

// SaveLaunchConfigDir writes (or clears) the custom configuration directory and its
// equivalent -config-dir startup arguments into the AppData launcher config file.
func SaveLaunchConfigDir(dir string) (LaunchConfig, error) {
	defDir, err := DefaultAppDataDir()
	if err != nil {
		return LaunchConfig{}, err
	}
	p := filepath.Join(defDir, launchConfigFileName)

	trimmed := strings.TrimSpace(dir)
	var clean string
	if trimmed != "" {
		if abs, aerr := filepath.Abs(trimmed); aerr == nil {
			clean = filepath.Clean(abs)
		} else {
			clean = filepath.Clean(trimmed)
		}
	}

	// Clearing or selecting the default AppData folder removes the custom override.
	if clean == "" || sameCleanPath(clean, defDir) {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return LaunchConfig{}, err
		}
		return LaunchConfig{}, nil
	}

	if err := os.MkdirAll(defDir, 0o700); err != nil {
		return LaunchConfig{}, err
	}
	cfg := LaunchConfig{
		ConfigDir: clean,
		Args:      []string{"-config-dir", clean},
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return LaunchConfig{}, err
	}
	data = append(data, '\n')
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return LaunchConfig{}, err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return LaunchConfig{}, err
	}
	return cfg, nil
}

// ResolveGUIConfigDir determines the active configuration directory for WeSpeak GUI using:
// 1. Explicit -config-dir CLI flag
// 2. TS3CLIENT_CONFIG_DIR environment variable
// 3. Saved custom directory / startup args in %APPDATA%\TeamSpeak\WeSpeak\launcher.json
// 4. Default %APPDATA%\TeamSpeak\WeSpeak directory
func ResolveGUIConfigDir(cliFlag string) (dir string, source string, err error) {
	if trimmed := strings.TrimSpace(cliFlag); trimmed != "" {
		return filepath.Clean(trimmed), "flag", nil
	}
	if env := strings.TrimSpace(os.Getenv(EnvConfigDir)); env != "" {
		return filepath.Clean(env), "env", nil
	}
	if lc := LoadLaunchConfig(); lc.ConfigDir != "" {
		return lc.ConfigDir, "launcher", nil
	}
	defDir, err := DefaultAppDataDir()
	if err != nil {
		return "", "", err
	}
	return defDir, "default", nil
}

// LaunchArgsForDir formats the equivalent CLI launch flag string for display.
func LaunchArgsForDir(dir string) string {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return ""
	}
	clean := filepath.Clean(trimmed)
	if strings.ContainsAny(clean, " \t\"") {
		return fmt.Sprintf(`-config-dir "%s"`, clean)
	}
	return "-config-dir " + clean
}

// MigrateConfigFiles copies core configuration and identity files from fromDir to toDir
// without overwriting any files that already exist in toDir.
func MigrateConfigFiles(fromDir, toDir string) error {
	fromClean := filepath.Clean(strings.TrimSpace(fromDir))
	toClean := filepath.Clean(strings.TrimSpace(toDir))
	if toClean == "" || toClean == "." {
		return errors.New("目标目录无效")
	}
	if err := os.MkdirAll(toClean, 0o700); err != nil {
		return err
	}
	if fromClean == "" || fromClean == "." || sameCleanPath(fromClean, toClean) {
		return nil
	}

	files := []string{
		"identities.json",
		"bookmarks.json",
		"settings.json",
		prefsFileName,
	}
	for _, name := range files {
		src := filepath.Join(fromClean, name)
		dst := filepath.Join(toClean, name)
		if _, err := os.Stat(dst); err == nil {
			// Preserve existing file in destination directory.
			continue
		}
		raw, err := os.ReadFile(src)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		perm := os.FileMode(0o600)
		if name == "settings.json" || name == prefsFileName {
			perm = 0o644
		}
		if err := os.WriteFile(dst, raw, perm); err != nil {
			return err
		}
	}
	return nil
}

func extractConfigDirFromArgs(args []string) string {
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		if arg == "-config-dir" || arg == "--config-dir" {
			if i+1 < len(args) {
				return strings.TrimSpace(args[i+1])
			}
		}
		if val, ok := strings.CutPrefix(arg, "-config-dir="); ok {
			return strings.TrimSpace(val)
		}
		if val, ok := strings.CutPrefix(arg, "--config-dir="); ok {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

func sameCleanPath(a, b string) bool {
	ca := filepath.Clean(strings.TrimSpace(a))
	cb := filepath.Clean(strings.TrimSpace(b))
	if ca == cb {
		return true
	}
	return strings.EqualFold(ca, cb)
}

// BeginHotkeyRecording enters interactive hotkey capture mode and notifies desktop capture listeners.
func (s *AppStore) BeginHotkeyRecording(kind string) {
	if s.RecordingHotkey == kind {
		return
	}
	s.RecordingHotkey = kind
	s.WaitForKeyRelease = true
	if s.PTTPressed {
		s.SetPTT(false)
	}
	if s.WhisperPressed {
		s.SetWhisperActive(false)
	}
	if s.OnRecordingHotkeyChanged != nil {
		s.OnRecordingHotkeyChanged(kind)
	}
}

// CancelHotkeyRecording exits interactive hotkey capture mode cleanly.
func (s *AppStore) CancelHotkeyRecording() {
	if s.RecordingHotkey == "" {
		return
	}
	s.RecordingHotkey = ""
	if s.OnRecordingHotkeyChanged != nil {
		s.OnRecordingHotkeyChanged("")
	}
}

// ChangeConfigDirFromDialog lets the user pick a custom configuration folder, migrates missing
// data files into it, persists the -config-dir startup config in AppData, and offers immediate restart.
func (s *AppStore) ChangeConfigDirFromDialog() {
	if s.OpenDirDialog == nil {
		return
	}
	curDir := s.App.ConfigDir()
	go func() {
		dir, err := s.OpenDirDialog("选择配置与数据存储目录")
		if err != nil {
			s.DispatchUI(func() { s.PushErrorToast(err) })
			return
		}
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		if err := MigrateConfigFiles(curDir, dir); err != nil {
			s.DispatchUI(func() {
				s.PushToast(ToastNotice{Title: "迁移配置文件失败", Description: err.Error(), Type: "error"})
			})
			return
		}
		cfg, err := SaveLaunchConfigDir(dir)
		if err != nil {
			s.DispatchUI(func() {
				s.PushToast(ToastNotice{Title: "保存启动配置失败", Description: err.Error(), Type: "error"})
			})
			return
		}
		targetDir := cfg.ConfigDir
		if targetDir == "" {
			if defDir, derr := DefaultAppDataDir(); derr == nil {
				targetDir = defDir
			}
		}
		s.DispatchUI(func() {
			s.ConfiguredLaunchDir = cfg.ConfigDir
			s.PushToast(ToastNotice{
				Title:       "已保存新的配置目录",
				Description: "后续启动将自动使用 " + targetDir,
				Type:        "success",
			})
			if s.RelaunchWithConfigDir != nil && !sameCleanPath(curDir, targetDir) {
				s.DeleteConfirm = DeleteConfirmState{
					Open:    true,
					Title:   "立即重启应用以切换目录？",
					Message: "新目录已写入默认启动配置（" + targetDir + "），原有配置已自动复制。是否立即重启 WeSpeak 使其生效？",
					Confirm: "立即重启",
					OnOK: func() {
						if rerr := s.RelaunchWithConfigDir(targetDir); rerr != nil {
							s.PushToast(ToastNotice{Title: "自动重启失败，请手动重新打开应用", Description: rerr.Error(), Type: "warning"})
						}
					},
				}
			}
		})
	}()
}

// ResetConfigDirToDefault clears the custom startup folder override so WeSpeak boots from the default AppData folder.
func (s *AppStore) ResetConfigDirToDefault() {
	curDir := s.App.ConfigDir()
	go func() {
		defDir, err := DefaultAppDataDir()
		if err != nil {
			s.DispatchUI(func() {
				s.PushToast(ToastNotice{Title: "获取默认目录失败", Description: err.Error(), Type: "error"})
			})
			return
		}
		if err := MigrateConfigFiles(curDir, defDir); err != nil {
			s.DispatchUI(func() {
				s.PushToast(ToastNotice{Title: "迁移配置文件失败", Description: err.Error(), Type: "error"})
			})
			return
		}
		if _, err := SaveLaunchConfigDir(""); err != nil {
			s.DispatchUI(func() {
				s.PushToast(ToastNotice{Title: "恢复默认目录失败", Description: err.Error(), Type: "error"})
			})
			return
		}
		s.DispatchUI(func() {
			s.ConfiguredLaunchDir = ""
			s.PushToast(ToastNotice{
				Title:       "已恢复默认 AppData 目录",
				Description: "下次启动将使用 " + defDir,
				Type:        "success",
			})
			if s.RelaunchWithConfigDir != nil && !sameCleanPath(curDir, defDir) {
				s.DeleteConfirm = DeleteConfirmState{
					Open:    true,
					Title:   "立即重启应用以恢复默认目录？",
					Message: "已清除自定义启动目录，下次启动将默认使用 " + defDir + "。是否立即重启生效？",
					Confirm: "立即重启",
					OnOK: func() {
						if rerr := s.RelaunchWithConfigDir(defDir); rerr != nil {
							s.PushToast(ToastNotice{Title: "自动重启失败，请手动重新打开应用", Description: rerr.Error(), Type: "warning"})
						}
					},
				}
			}
		})
	}()
}
