package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/exec"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/components"
	"ts3client/internal/gui/desktop"
	"ts3client/internal/gui/sounds"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/internal/gui/views"
	"ts3client/service"
)

func main() {
	detachOwnConsole()

	// Tune GC headroom for a low-memory desktop client while still honoring explicit env overrides.
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(35)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(24 << 20)
	}

	configDir := flag.String("config-dir", "", "optional local configuration directory override")
	waitPID := flag.Int("wait-pid", 0, "optional previous process pid to wait for after in-app update")
	flag.Parse()

	if *waitPID > 0 {
		waitForParentExit(*waitPID, 10*time.Second)
	}
	cleanupStaleUpdateFiles()

	stopProf := startProfiling()

	resolvedConfigDir, _, err := store.ResolveGUIConfigDir(*configDir)
	if err != nil {
		log.Fatalf("ts3gui: failed to resolve config directory: %v", err)
	}

	svcApp, err := service.NewApp(service.AppOptions{
		ConfigDir: resolvedConfigDir,
		LoadSound: sounds.Load,
	})
	if err != nil {
		log.Fatalf("ts3gui: failed to initialize service app: %v", err)
	}

	st := store.NewAppStore(svcApp)
	st.Bootstrap()

	bridge := store.NewEventBridge(st)

	var (
		win         *mygo.Window
		popoutWin   *mygo.Window
		tray        *desktop.TrayController
		shortcuts   *desktop.ShortcutController
		netMon      *desktop.NetworkMonitor
		quitting    bool
		closingFlow bool
		readyToExit bool
		closeOnce   sync.Once
	)

	saveWindowSize := func() {
		if win != nil && !win.IsDestroyed() {
			w, h := win.Size()
			if w >= 860 && h >= 600 {
				st.Prefs.WindowWidth = w
				st.Prefs.WindowHeight = h
			}
		}
	}

	cleanup := func() {
		closeOnce.Do(func() {
			stopProf()
			// Detach UI/tray/hotkey callbacks first so teardown never posts late frames.
			st.IdentityQR = nil
			st.Dispatch = nil
			st.OnTrayDirty = nil
			st.OnHotkeysDirty = nil
			st.BindGlobalHotkey = nil
			st.GlobalHoldKey = nil
			st.OnRecordingHotkeyChanged = nil
			st.OnThemeDirty = nil
			st.OpenExternalURL = nil
			st.RelaunchWithConfigDir = nil
			st.RelaunchElevated = nil
			st.RelaunchAfterUpdate = nil
			st.QuitAfterUpdate = nil
			st.OnScreenActiveChanged = nil
			st.OpenScreenPopout = nil
			st.CloseScreenPopout = nil
			if popoutWin != nil && !popoutWin.IsDestroyed() {
				popoutWin.Destroy()
				popoutWin = nil
			}
			saveWindowSize()
			st.Shutdown()
			bridge.Stop()
			if netMon != nil {
				netMon.Close()
			}
			if shortcuts != nil {
				shortcuts.Close()
			}
			if tray != nil {
				tray.Destroy()
			}
			_ = svcApp.Close()
		})
	}

	shouldPlayDisconnectOnQuit := func() bool {
		return (st.IsSessionActive() || st.Session().Connecting) &&
			st.Prefs.EnableSoundEffects && st.Prefs.SoundEffectsVolume > 0
	}

	showWindow := func() {
		if win == nil || win.IsDestroyed() {
			return
		}
		st.SetWindowVisible(true)
		if win.IsMinimized() {
			win.Restore()
		}
		win.Show()
		win.Focus()
	}

	hideWindow := func() {
		if win == nil || win.IsDestroyed() {
			return
		}
		st.SetWindowVisible(false)
		win.Hide()
		time.AfterFunc(1*time.Second, func() {
			if !st.IsWindowVisible() {
				desktop.TrimMemoryOnHide()
			}
		})
	}

	toggleWindow := func() {
		if win == nil || win.IsDestroyed() {
			return
		}
		if win.IsVisible() && !win.IsMinimized() {
			hideWindow()
		} else {
			showWindow()
		}
	}

	// beginGracefulQuit runs the ordered user-initiated shutdown:
	// 1) Disconnect cleanly from TS3 server (awaiting UDP ACK)
	// 2) Play disconnected.wav to completion
	// 3) Tear down resources and close the window / exit process.
	beginGracefulQuit := func() {
		if readyToExit {
			mygo.App.Quit()
			return
		}
		if closingFlow {
			return
		}
		if !shouldPlayDisconnectOnQuit() {
			quitting = true
			readyToExit = true
			cleanup()
			mygo.App.Quit()
			return
		}

		quitting = true
		closingFlow = true
		// Dismiss private content on the UI thread before background disconnect.
		st.IdentityQR = nil
		saveWindowSize()
		st.Session().StatusBanner = "正在断开连接…"
		st.Bump()
		vol := st.Prefs.SoundEffectsVolume

		go func() {
			// Stop bridge & polling first so Disconnect does not trigger a duplicate sound cue.
			st.Shutdown()
			bridge.Stop()

			// Step 1: Disconnect from TS3 server first.
			discCtx, discCancel := context.WithTimeout(context.Background(), 3*time.Second)
			_, _ = svcApp.Connection.Disconnect(discCtx, service.DisconnectReq{Reason: "app shutdown"})
			discCancel()

			// Step 2: Play disconnect sound cue and wait for it to finish playing out.
			playCtx, playCancel := context.WithTimeout(context.Background(), 4*time.Second)
			_, _ = svcApp.AudioDevice.PlaySound(playCtx, service.PlaySoundReq{
				CueName:          string(sounds.CueDisconnected),
				Volume:           vol,
				IgnoreOutputMute: true,
				Wait:             true,
			})
			playCancel()

			// Step 3: Release remaining resources and close the window & app on the main thread.
			mygo.RunOnMain(func() {
				readyToExit = true
				cleanup()
				if win != nil && !win.IsDestroyed() {
					win.Destroy()
				}
				mygo.App.Quit()
			})
		}()
	}

	quitApp := func() {
		beginGracefulQuit()
	}

	applyThemeSource := func(mode theme.Mode) {
		var src mygo.ThemeSource
		switch mode {
		case theme.ModeDark:
			src = mygo.ThemeDark
		case theme.ModeLight:
			src = mygo.ThemeLight
		default:
			src = mygo.ThemeSystem
		}
		mygo.Theme.SetSource(src)
		if win != nil && !win.IsDestroyed() {
			win.SetWindowButtonsTheme(src)
		}
	}

	mygo.App.SetName("WeSpeak")
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e.SessionEnding {
			quitting = true
			readyToExit = true
			cleanup()
			return
		}
		if !readyToExit && shouldPlayDisconnectOnQuit() {
			e.PreventDefault()
			beginGracefulQuit()
			return
		}
		quitting = true
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		cleanup()
	})
	mygo.App.OnWindowAllClosed(func() {
		if readyToExit || quitting || !st.Prefs.MinimizeToTray {
			quitting = true
			readyToExit = true
			cleanup()
			mygo.App.Quit()
		}
	})

	mygo.App.WhenReady(func() {
		st.SystemDark = mygo.Theme.IsDark()
		applyThemeSource(st.Prefs.ThemeMode)

		win = mygo.NewWindow(mygo.WindowOptions{
			Title:          "WeSpeak",
			Width:          st.Prefs.WindowWidth,
			Height:         st.Prefs.WindowHeight,
			MinWidth:       860,
			MinHeight:      600,
			TitleBarStyle:  mygo.TitleBarHidden,
			TitleBarHeight: 48,
			Hidden:         true,
			Content: ui.View(func() {
				views.AppView(st)
			}),
		})
		_ = win.SetIcon(desktop.AppIconPNG())
		win.Show()
		applyThemeSource(st.Prefs.ThemeMode)

		st.Dispatch = func(fn func()) {
			if win == nil || win.IsDestroyed() {
				return
			}
			win.Update(fn)
		}
		st.OnThemeDirty = func(mode theme.Mode) {
			mygo.RunOnMain(func() { applyThemeSource(mode) })
		}
		st.NotifyDesktop = func(title, body string) {
			if !mygo.NotificationsSupported() {
				return
			}
			_ = mygo.NewNotification(mygo.NotificationOptions{
				Title: title,
				Body:  body,
			}).Show()
		}
		st.OpenFileDialog = func(title string, exts []string) (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent: win,
				Title:  title,
				Filters: []mygo.FileFilter{
					{Name: title, Extensions: exts},
				},
			})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		}
		st.SaveFileDialog = func(title, defaultName string, exts []string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent:      win,
				Title:       title,
				DefaultPath: defaultName,
				Filters: []mygo.FileFilter{
					{Name: "身份文件", Extensions: exts},
				},
			})
		}
		st.OpenDirDialog = func(title string) (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:    win,
				Title:     title,
				Directory: true,
			})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		}
		st.OpenFolder = func(path string) {
			_ = mygo.Shell.OpenPath(path)
		}
		st.OpenExternalURL = func(rawURL string) {
			if rawURL == "" {
				return
			}
			go func() {
				_ = mygo.Shell.OpenExternal(rawURL)
			}()
		}
		st.RelaunchWithConfigDir = func(dir string) error {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			var args []string
			if dir != "" {
				args = append(args, "-config-dir", dir)
			}
			cmd := exec.Command(exe, args...)
			if err := cmd.Start(); err != nil {
				return err
			}
			mygo.RunOnMain(beginGracefulQuit)
			return nil
		}
		if canRelaunchElevated() {
			st.RelaunchElevated = func() error {
				if err := relaunchElevated(resolvedConfigDir); err != nil {
					return err
				}
				mygo.RunOnMain(beginGracefulQuit)
				return nil
			}
		}
		st.RelaunchAfterUpdate = func(exePath string) error {
			args := []string{"-wait-pid", strconv.Itoa(os.Getpid())}
			if *configDir != "" {
				args = append(args, "-config-dir", *configDir)
			}
			return exec.Command(exePath, args...).Start()
		}
		st.QuitAfterUpdate = beginGracefulQuit

		hasGOGCEnv := os.Getenv("GOGC") != ""
		hasMemLimitEnv := os.Getenv("GOMEMLIMIT") != ""
		st.OnScreenActiveChanged = func(active bool) {
			if active {
				if !hasGOGCEnv {
					debug.SetGCPercent(75)
				}
				if !hasMemLimitEnv {
					debug.SetMemoryLimit(256 << 20)
				}
			} else {
				if !hasGOGCEnv {
					debug.SetGCPercent(35)
				}
				if !hasMemLimitEnv {
					debug.SetMemoryLimit(24 << 20)
				}
			}
		}
		st.OpenScreenPopout = func() {
			if popoutWin != nil && !popoutWin.IsDestroyed() {
				popoutWin.Show()
				popoutWin.Focus()
				return
			}
			pw := mygo.NewWindow(mygo.WindowOptions{
				Title:     "屏幕共享 - WeSpeak",
				Width:     960,
				Height:    580,
				MinWidth:  480,
				MinHeight: 320,
				Content: ui.View(func() {
					components.ScreenPopoutView(st)
				}),
			})
			_ = pw.SetIcon(desktop.AppIconPNG())
			pw.OnClosed(func() {
				if popoutWin == pw {
					popoutWin = nil
				}
				st.DispatchUI(func() {
					if st.Screen.PopoutOpen {
						st.Screen.PopoutOpen = false
						st.Bump()
					}
				})
			})
			popoutWin = pw
			pw.Show()
		}
		st.CloseScreenPopout = func() {
			if popoutWin != nil && !popoutWin.IsDestroyed() {
				pw := popoutWin
				popoutWin = nil
				pw.Destroy()
			}
		}

		win.OnClose(func(e *mygo.CloseEvent) {
			if readyToExit {
				return
			}
			if !quitting && st.Prefs.MinimizeToTray {
				e.PreventDefault()
				hideWindow()
				return
			}
			if closingFlow {
				e.PreventDefault()
				return
			}
			if shouldPlayDisconnectOnQuit() {
				e.PreventDefault()
				beginGracefulQuit()
				return
			}
			quitting = true
			readyToExit = true
			cleanup()
		})
		win.OnClosed(func() {
			if readyToExit || quitting || !st.Prefs.MinimizeToTray {
				quitting = true
				readyToExit = true
				cleanup()
				mygo.App.Quit()
			}
		})

		mygo.Theme.OnUpdated(func() {
			dark := mygo.Theme.IsDark()
			st.DispatchUI(func() {
				st.SystemDark = dark
			})
		})

		// Initialize system tray
		if t, terr := desktop.NewTrayController(st, showWindow, toggleWindow, quitApp); terr == nil {
			tray = t
			st.OnTrayDirty = func() {
				mygo.RunOnMain(func() {
					if tray != nil {
						tray.Sync()
					}
				})
			}
			tray.Sync()
		}

		// Initialize global toggle shortcuts + zero-CGO hold-key monitor
		shortcuts = desktop.NewShortcutController(st, toggleWindow)
		st.BindGlobalHotkey = shortcuts.BindGlobalHotkey
		st.GlobalHoldKey = shortcuts.GlobalHoldKey
		st.OnHotkeysDirty = func() {
			mygo.RunOnMain(func() {
				if shortcuts != nil {
					shortcuts.Sync()
				}
			})
		}
		st.OnRecordingHotkeyChanged = func(kind string) {
			if shortcuts != nil {
				shortcuts.SetRecordingKind(kind)
			}
		}
		shortcuts.Sync()

		// Start service event bridge and OS network-change monitor
		bridge.Start()
		netMon = desktop.NewNetworkMonitor(svcApp.ActiveEndpoints, svcApp.HandleNetworkChanged)
		netMon.Start()
	})

	if err := mygo.App.Run(); err != nil {
		cleanup()
		log.Fatalf("ts3gui: app exited with error: %v", err)
	}
	cleanup()
}
